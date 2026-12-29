// Package relay copies streams between two computers that cannot reach each other. It cannot read them: the computers run
// TLS inside, and check each other's certificates.
//
// It is a process of its own, without the database and without any key of an organization. The API gives the computers
// tickets, and says every few seconds which connections have to end.
package relay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ticketTime is how long a ticket is good for. A connection that has begun goes on.
const ticketTime = time.Minute

// Pair is what a ticket and a connection are about. Client is empty for the connection of the host itself.
type Pair struct {
	Org    string `json:"org"`
	Host   string `json:"host"`
	Client string `json:"client"`
}

// device is who may use the ticket.
func (p Pair) device() string {
	if p.Client != "" {
		return p.Client
	}
	return p.Host
}

type ticket struct {
	Pair
	Until int64 `json:"until"`
}

// Secret is what the API and the relay both know, and nobody else.
type Secret string

// mark is another one for each purpose, so that nothing made for one is good for the other.
func (s Secret) mark(purpose, text string) []byte {
	m := hmac.New(sha256.New, []byte(s))
	m.Write([]byte(purpose + "\x00" + text))
	return m.Sum(nil)
}

var b64 = base64.RawURLEncoding.Strict()

// Ticket is for the API, which has checked that the pair may connect.
func (s Secret) Ticket(p Pair, now time.Time) string {
	body, _ := json.Marshal(ticket{p, now.Add(ticketTime).Unix()}) // only text and a number
	text := b64.EncodeToString(body)
	return text + "." + b64.EncodeToString(s.mark("ticket", text))
}

var errTicket = errors.New("the ticket is not good")

func (s Secret) open(text string, now time.Time) (Pair, error) {
	body, mark, _ := strings.Cut(text, ".")
	got, err := b64.DecodeString(mark)
	if err != nil || !hmac.Equal(got, s.mark("ticket", body)) {
		return Pair{}, errTicket
	}
	var t ticket
	raw, err := b64.DecodeString(body)
	if err != nil || json.Unmarshal(raw, &t) != nil || t.Org == "" || t.Host == "" || t.Host == t.Client || now.Unix() > t.Until {
		return Pair{}, errTicket
	}
	return t.Pair, nil
}

// token is what the relay shows to the API.
func (s Secret) token() string { return b64.EncodeToString(s.mark("relay", "")) }

// IsRelay says whether an Authorization header is the one of the relay.
func (s Secret) IsRelay(header string) bool {
	return hmac.Equal([]byte(header), []byte("Bearer "+s.token()))
}

// PathCheck is where the API answers the relay.
const PathCheck = "/v1/relay/check"

// Check is what the relay asks, and tells.
type Check struct {
	Pairs []Pair `json:"pairs"`
	// Bytes is how much was copied since the last time, by organization.
	Bytes map[string]int64 `json:"bytes"`
}

// Checked has the places in Pairs of those that have to end.
type Checked struct {
	End []int `json:"end"`
}
