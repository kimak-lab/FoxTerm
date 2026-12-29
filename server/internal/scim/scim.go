// Package scim is what the directory of a company talks to, such as Okta or Microsoft Entra ID: SCIM 2.0, as in RFC 7643 and
// RFC 7644. It only translates. What a directory may do is decided in package orgs.
package scim

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"foxterm/protocol/api"
	"foxterm/server/internal/orgs"
)

// MaxBody is enough for a group with all the users that an organization can have.
const MaxBody = 2 << 20

type Options struct {
	URL  string
	Orgs *orgs.Service
	Log  *slog.Logger
	// Stranger is asked before the answer to somebody without a good token, and Known before the one to the directory of an
	// organization. They say whether there were not too many requests.
	Stranger func(*http.Request) bool
	Known    func(org string) bool
	// BodyTime is how long a request may take to arrive.
	BodyTime time.Duration
}

type server struct {
	Options
	mux   *http.ServeMux
	turns turns
}

// New answers everything below orgs.DirectoryPath.
func New(o Options) http.Handler {
	s := &server{Options: o, mux: http.NewServeMux(), turns: turns{all: make(chan struct{}, maxAtOnce), of: map[string]*turn{}}}
	for pattern, h := range s.routes() {
		method, path, _ := strings.Cut(pattern, " ")
		s.mux.HandleFunc(method+" "+orgs.DirectoryPath+"{org}"+path, func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, h) })
	}
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !s.Stranger(r) {
			s.fail(w, r, errLimit)
			return
		}
		s.fail(w, r, &problem{http.StatusNotFound, "", "This server does not know this request. It has Users and Groups, without bulk requests."})
	})
	return s.mux
}

// answer is a status and what is sent with it, which can be nothing.
type answer struct {
	status   int
	body     any
	location string
}

type request struct {
	*http.Request
	by   orgs.Directed
	body []byte
}

type handler func(request) (answer, error)

func (s *server) routes() map[string]handler {
	return map[string]handler{
		"GET /ServiceProviderConfig": s.config,
		"GET /ResourceTypes":         s.types,
		"GET /ResourceTypes/{id}":    s.oneType,
		"GET /Schemas":               s.schemas,
		"GET /Schemas/{id}":          s.oneSchema,
		"GET /Users":                 s.users,
		"POST /Users":                s.addUser,
		"GET /Users/{id}":            s.user,
		"PUT /Users/{id}":            s.putUser,
		"PATCH /Users/{id}":          s.patchUser,
		"DELETE /Users/{id}":         s.deleteUser,
		"GET /Groups":                s.groups,
		"POST /Groups":               s.addGroup,
		"GET /Groups/{id}":           s.group,
		"PUT /Groups/{id}":           s.putGroup,
		"PATCH /Groups/{id}":         s.patchGroup,
		"DELETE /Groups/{id}":        s.deleteGroup,
	}
}

func (s *server) serve(w http.ResponseWriter, r *http.Request, h handler) {
	// Before the rest of the request is read. What h does checks the token again, in its own transaction.
	by, err := s.enter(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Time{}) // it may have to wait for others
	done, ok := s.turns.enter(r.Context(), by.Org())
	_ = c.SetReadDeadline(time.Now().Add(s.BodyTime))
	if !ok {
		s.fail(w, r, errLimit)
		return
	}
	defer done()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if _, large := errors.AsType[*http.MaxBytesError](err); large {
		s.fail(w, r, &problem{http.StatusRequestEntityTooLarge, "", "The request is too large. Send fewer members at once."})
		return
	} else if err != nil {
		s.fail(w, r, errSyntax)
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	if id := r.PathValue("id"); !clean(id) {
		s.fail(w, r, errNotFound)
		return
	}
	done, ok = s.turns.one(r.Context())
	if !ok {
		s.fail(w, r, errLimit)
		return
	}
	defer done()
	a, err := h(request{r, by, body})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if a.location != "" {
		w.Header().Set("Location", a.location)
	}
	s.send(w, a.status, a.body)
}

func (s *server) enter(r *http.Request) (orgs.Directed, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	org := r.PathValue("org")
	err := error(errToken)
	var by orgs.Directed
	if strings.EqualFold(scheme, "Bearer") && token != "" && len(r.Header.Values("Authorization")) == 1 && clean(org) {
		by, err = s.Orgs.ForDirectory(r.Context(), org, token)
	}
	if e, ok := errors.AsType[*api.Error](err); err != nil && ok && e.Code == api.CodeSignedOut || err == errToken {
		if !s.Stranger(r) {
			return by, errLimit
		}
		return by, errToken
	} else if err != nil {
		return by, err
	}
	if !s.Known(org) {
		return by, errLimit
	}
	return by, nil
}

// clean says whether PostgreSQL can compare with this.
func clean(s string) bool { return !strings.ContainsRune(s, 0) && strings.ToValidUTF8(s, "") == s }

func (s *server) send(w http.ResponseWriter, status int, body any) {
	if body == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// problem is an error in the words of SCIM.
type problem struct {
	status int
	kind   string // scimType, or empty
	detail string
}

func (p *problem) Error() string { return p.detail }

func invalid(kind, detail string) error { return &problem{http.StatusBadRequest, kind, detail} }

var (
	errToken    = &problem{http.StatusUnauthorized, "", "The token is missing or wrong. An Owner of the organization makes a new one in FoxTerm."}
	errLimit    = &problem{http.StatusTooManyRequests, "", "Too many requests. Wait a moment."}
	errNotFound = &problem{http.StatusNotFound, "", "There is no such resource."}
	errSyntax   = &problem{http.StatusBadRequest, "invalidSyntax", "The request makes no sense."}
)

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	p, ok := errors.AsType[*problem](err)
	if e, known := errors.AsType[*api.Error](err); !ok && known {
		p = &problem{http.StatusConflict, "", e.Message}
		switch e.Code {
		case api.CodeInvalid:
			p.status, p.kind = http.StatusBadRequest, "invalidValue"
		case api.CodeSignedOut:
			p = errToken
		case api.CodeForbidden:
			p.status = http.StatusForbidden
		case api.CodeNotFound:
			p = errNotFound
		case api.CodeLimit:
			p.status = http.StatusTooManyRequests
		}
		if orgs.DirectoryTaken(err) {
			p.kind = "uniqueness"
		}
	} else if !ok {
		// Never what was sent, which has names and addresses.
		if r.Context().Err() == nil {
			s.Log.Error("a request of a directory failed", "method", r.Method, "path", r.URL.Path, "error", err)
		}
		p = &problem{http.StatusInternalServerError, "", "The server has a problem. Whoever runs it finds more in its log."}
	}
	switch p.status {
	case http.StatusUnauthorized:
		w.Header().Set("WWW-Authenticate", "Bearer")
	case http.StatusTooManyRequests:
		w.Header().Set("Retry-After", "5")
	}
	body := object{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, "status": strconv.Itoa(p.status), "detail": p.detail}
	if p.kind != "" {
		body["scimType"] = p.kind
	}
	s.send(w, p.status, body)
}

type object map[string]any

func (s *server) address(by orgs.Directed, parts ...string) string {
	out := s.URL + orgs.DirectoryPath + url.PathEscape(by.Org())
	for _, p := range parts {
		out += "/" + url.PathEscape(p)
	}
	return out
}

func meta(kind, location string) object { return object{"resourceType": kind, "location": location} }

func list(all, start int, page []object) answer {
	if page == nil {
		page = []object{}
	}
	return answer{status: http.StatusOK, body: object{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		"totalResults": all, "startIndex": start, "itemsPerPage": len(page), "Resources": page}}
}

// find reads the filter and the page of a request, which counts from 1.
func find(r request) (f orgs.DirectoryFind, start int, err error) {
	q := r.URL.Query()
	number := func(name string, or int) int {
		n, e := strconv.Atoi(q.Get(name))
		if q.Get(name) == "" {
			return or
		} else if e != nil {
			err = invalid("invalidValue", name+" is not a number.")
		}
		return n
	}
	start = min(max(number("startIndex", 1), 1), 1<<30)
	f = orgs.DirectoryFind{Skip: start - 1, Limit: number("count", orgs.MaxDirectoryPage)}
	if err == nil && q.Get("filter") != "" {
		f.By, f.Value, err = filter(q.Get("filter"))
	}
	return f, start, err
}

// only leaves out what the parameters attributes and excludedAttributes say. Both name whole attributes here: whoever asks for a
// part of one gets all of it.
func only(r request, o object) object {
	names := func(param string) map[string]bool {
		out := map[string]bool{}
		for _, n := range strings.Split(r.URL.Query().Get(param), ",") {
			if n = short(n); n != "" {
				out[n] = true
			}
		}
		return out
	}
	want, not := names("attributes"), names("excludedAttributes")
	for name := range o {
		if name == "id" || name == "schemas" {
			continue
		}
		wanted := len(want) == 0
		for n := range want {
			n, _, _ = strings.Cut(n, ".")
			wanted = wanted || n == strings.ToLower(name)
		}
		if !wanted || not[strings.ToLower(name)] {
			delete(o, name)
		}
	}
	return o
}
