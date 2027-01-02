package orgs

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/login"
	"foxterm/server/internal/store"
)

const (
	logPage   = 100
	maxResult = 100
	maxID     = 64
	// maxHostLog is how many entries a host can add to the log of an organization in a day, so that nobody fills the disk.
	maxHostLog = 5000
	// hostLogTime is how old something can be that a host tells: it may have had no connection for a while.
	hostLogTime = 7 * 24 * time.Hour
	forgetEvery = time.Hour
	forgetMost  = 5000 // at once, so that nobody waits for long
)

// What the server writes into the log itself. None of them is in api.HostEvents.
const (
	orgCreate        = "organization-create"
	memberJoin       = "member-join"
	memberRole       = "member-role"
	memberRemove     = "member-remove"
	memberLeave      = "member-leave"
	invitationCreate = "invitation-create"
	invitationCancel = "invitation-cancel"
	invitationRefuse = "invitation-refuse"
	invitationAccept = "invitation-approve"
	deviceAdd        = "device-add"
	deviceRevoke     = "device-revoke"
	groupCreate      = "group-create"
	groupRename      = "group-rename"
	groupChange      = "group-change"
	groupDelete      = "group-delete"
	policyChange     = "policy-change"
	restoreReview    = "restore-review"
	restoreConfirm   = "restore-confirm"
	wikiForever      = "wiki-delete-forever"
	wikiRevision     = "wiki-delete-revision"
	boardCreate      = "board-create"
	boardDelete      = "board-delete"
	issueForever     = "issue-delete-forever"
	commentDelete    = "issue-comment-delete" // of somebody else
	imageDelete      = "issue-image-delete"
	directoryOn      = "directory-on"
	directoryToken   = "directory-token"
	directoryOff     = "directory-off"
	// The rest is by the directory itself. What it does with members and groups has the names above.
	directoryAdd     = "directory-user-add"     // somebody with this address may join
	directoryAddress = "directory-user-address" // and now with another one
	directoryEnd     = "directory-user-end"     // nobody with it may join any more
	directoryConnect = "directory-user-connect" // a member is somebody in the directory
	directoryRefuse  = "directory-refuse"       // it has tried to remove an Owner
	// key-change is written by store.SetKey, and api.WikiExport, api.WikiImport, and api.BoardExport are what an app tells.
)

// entry is what write_log in the database gets. It adds who has done it, with which device, and when.
type entry struct {
	Event   string `json:"event"`
	Result  string `json:"result"`
	Subject string `json:"subject"`
	Role    string `json:"role"`
	// People are the persons that it is about. They may see it too.
	People []string `json:"people,omitempty"`
	// Gone is the ID of a member who is none any more, and GonePerson who that was.
	Gone       string `json:"gone,omitempty"`
	GonePerson string `json:"gone_person,omitempty"`
}

// note writes an entry into the log, in the transaction of what it is about. Never give it a secret, a link, or a path.
func note(ctx context.Context, tx pgx.Tx, w Who, org string, e entry) error {
	if e.Result == "" {
		e.Result = "ok"
	}
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if w.directory {
		_, err = tx.Exec(ctx, "SELECT write_directory_log($1, $2::jsonb, $3)", org, string(body), e.Event == directoryRefuse)
	} else {
		_, err = tx.Exec(ctx, "SELECT write_log($1, $2, $3::jsonb)", org, w.Device, string(body))
	}
	return err
}

// noteEverywhere is for what concerns a person in all of their organizations. The order is the same everywhere, so that two
// of these never wait for each other.
func noteEverywhere(ctx context.Context, tx pgx.Tx, w Who, e entry) error {
	rows, err := tx.Query(ctx, "SELECT org FROM members WHERE person = $1 ORDER BY org", w.Person)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, org := range list {
		if err := note(ctx, tx, w, org, e); err != nil {
			return err
		}
	}
	return nil
}

// Log returns entries with an ID below before, or the newest ones if it is 0. Members see what they did, and what was about
// them or their computers. The database checks that again.
func (s *Service) Log(ctx context.Context, w Who, org string, before int64, limit int) (out []api.LogEntry, err error) {
	if limit == 0 {
		limit = logPage
	}
	if before < 0 || limit < 0 {
		return nil, fail(api.CodeInvalid, "The request makes no sense.")
	}
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, role api.Role) error {
		rows, err := tx.Query(ctx, `SELECT id, time, event, result, person, email, device, host, owner, subject, project, role FROM log
			WHERE org = $1 AND ($2 = 0 OR id < $2) AND ($3 OR $4 = ANY (people)) ORDER BY id DESC LIMIT $5`, org, before, role != api.Member, w.Person, min(limit, api.MaxLogPage))
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.LogEntry])
		return err
	})
	return out, err
}

// Told writes down what the device that asks tells about its guests. All of it is written, or nothing.
func (s *Service) Told(ctx context.Context, w Who, org string, events []api.HostEvent) error {
	if len(events) > api.MaxEvents {
		return fail(api.CodeInvalid, "The request makes no sense.")
	}
	now := time.Now()
	events = slices.Clone(events)
	for i := range events {
		e := &events[i]
		if !slices.Contains(api.HostEvents, e.Event) || !plain(e.ID) || !plain(e.Member) || !plain(e.Device) {
			return fail(api.CodeInvalid, "The request makes no sense.")
		}
		// The clock of the host can be wrong, and it must not write into the past of others.
		if e.Time = e.Time.UTC(); e.Time.After(now) {
			e.Time = now.UTC()
		} else if from := now.Add(-hostLogTime); e.Time.Before(from) {
			e.Time = from.UTC()
		}
		e.Result = result(e.Result)
		if !plain(e.Project) || strings.ContainsAny(e.Project, `/\`) {
			e.Project = ""
		}
		if e.Role != "" && !slices.Contains(roles, e.Role) {
			e.Role = ""
		}
	}
	list, err := json.Marshal(events)
	if err != nil {
		return err
	}
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		if len(events) == 0 {
			return nil
		}
		var ok bool
		err := tx.QueryRow(ctx, "SELECT write_host_log($1, $2, $3::jsonb, $4)", org, w.Device, string(list), maxHostLog).Scan(&ok)
		if store.Is(err, store.Denied) {
			return errNotFound
		} else if err == nil && !ok {
			return fail(api.CodeLimit, "This computer has told the organization too much today.")
		}
		return err
	})
	return err
}

// plain says whether this can be an ID.
func plain(s string) bool { return s != "" && len(s) <= maxID && login.Line(s) == s }

// result cleans what a host says about how something went. It must not have a path, so words with a slash are left out.
func result(s string) string {
	words := strings.Fields(login.Line(s))
	for i, w := range words {
		if strings.ContainsAny(w, `/\`) {
			words[i] = "…"
		}
	}
	return short(strings.Join(words, " "), maxResult)
}

func short(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return strings.TrimSpace(string(r[:most-1])) + "…"
	}
	return s
}

// Forget removes entries of the log that are older than this many days, from time to time until ctx ends. 0 keeps them.
func (s *Service) Forget(ctx context.Context, days int, failed func(error)) {
	if days <= 0 {
		return
	}
	t := time.NewTicker(forgetEvery)
	defer t.Stop()
	for {
		if err := s.forget(ctx, days); err != nil && ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) forget(ctx context.Context, days int) error {
	for {
		var n int
		if err := s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT forget_log($1, $2)", days, forgetMost).Scan(&n)
		}); err != nil || n < forgetMost {
			return err
		}
	}
}
