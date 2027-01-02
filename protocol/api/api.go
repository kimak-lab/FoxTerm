// Package api has the requests and answers between the app and a server. All of it is JSON over HTTP/3, or HTTPS where UDP
// is blocked. The server checks who asks with the package proof.
//
// Names, addresses, and all other text come from other people. Show them as text.
package api

import (
	"time"

	"foxterm/protocol/revocation"
)

// Version is the one of the addresses below. A server says in Server which ones it has.
const Version = 1

// Addresses. The parts in braces are IDs.
const (
	PathServer = "/v1/server" // GET: Server, without signing in

	PathSignIn = "/login"    // a page for the browser, with the parameters of SignIn
	PathToken  = "/v1/token" // POST TokenRequest: Token. The proof has no token yet

	PathMe     = "/v1/me"           // GET: Me. DELETE: sign out this device
	PathDevice = "/v1/devices/{id}" // DELETE: revoke a device of one's own

	PathOperator        = "/v1/operator"                                     // POST ClaimRequest: become the first operator, once
	PathOperatorOrgs    = "/v1/operator/organizations"                       // GET: []Organization. POST NewOrganization: Invitation
	PathOperatorOwner   = "/v1/operator/organizations/{org}/owner"           // POST InviteRequest: Invitation, as long as nobody has joined
	PathInvitation      = "/v1/invitation"                                   // POST InvitationRequest: InvitationInfo
	PathAccept          = "/v1/invitation/accept"                            // POST InvitationRequest: Accepted
	PathInvite          = "/invite"                                          // a page for the browser. The secret is after the #, so that no log has it
	PathOrg             = "/v1/organizations/{org}"                          // GET: OrganizationDetails. DELETE: for Owners
	PathOperatorConfirm = "/v1/operator/organizations/{org}/confirmed"       // POST: the Owners are the right ones after a restore
	PathReviewed        = "/v1/organizations/{org}/reviewed"                 // POST: an Owner has looked at the members after a restore
	PathInvitations     = "/v1/organizations/{org}/invitations"              // POST InviteRequest: Invitation
	PathOneInvitation   = "/v1/organizations/{org}/invitations/{id}"         // DELETE: cancel, or refuse who waits
	PathApprove         = "/v1/organizations/{org}/invitations/{id}/approve" // POST: let in who waits
	PathMember          = "/v1/organizations/{org}/members/{id}"             // PATCH ChangeMember. DELETE: remove, or leave
	PathMemberDevice    = "/v1/organizations/{org}/members/{id}/devices"     // GET: []Device
	PathRevocations     = "/v1/organizations/{org}/revocations"              // GET: revocation.Signed
	PathMissed          = "/v1/organizations/{org}/missed"                   // POST revocation.Signed: one from before the server was restored
	PathCertificates    = "/v1/organizations/{org}/certificates"             // POST: Certificates, for the key that asks
	PathHost            = "/v1/organizations/{org}/host"                     // PUT HostReport: about the device that asks
	PathHosts           = "/v1/organizations/{org}/hosts"                    // GET: []Host, those that share something with who asks
	PathTicket          = "/v1/organizations/{org}/relay"                    // POST TicketRequest: Ticket, to connect over the internet
	PathGroups          = "/v1/organizations/{org}/groups"                   // POST GroupRequest: Group, for Owners and Admins
	PathGroup           = "/v1/organizations/{org}/groups/{id}"              // PUT GroupRequest: Group. DELETE. The same
	PathPolicy          = "/v1/organizations/{org}/policy"                   // GET: Policy, for every member. PUT Policy, for Owners and Admins
	PathLog             = "/v1/organizations/{org}/log"                      // GET LogEntry list, the newest first, with ParamBefore and ParamLimit. POST []HostEvent
	PathWatch           = "/v1/watch"                                        // POST Versions: Versions, once they are not the same, or after a while
)

// Addresses of the relay, which is another program at another address, see Ticket. Each is a POST that becomes a connection:
// with a status of 200 over HTTP/3, and as an upgrade to RelayProtocol over HTTP/1.1. The ticket is the token of the
// proof, see the package proof.
const (
	PathRelayHost   = "/v1/relay/host"   // for a host. It gets lines: HeaderJoin for a client that waits, or empty ones
	PathRelayJoin   = "/v1/relay/join"   // for a host, with HeaderJoin: the connection to that client
	PathRelayClient = "/v1/relay/client" // the connection to the host in the ticket

	// PathRelayAddress is for both, and only over HTTP/3: the answer has the address that the packets come from in
	// HeaderAddress. With it, two computers can try to connect directly.
	PathRelayAddress = "/v1/relay/address"

	RelayProtocol = "foxterm-relay"
	HeaderJoin    = "Foxterm-Join"
	HeaderAddress = "Foxterm-Address"

	// RelayBeat is how often both ends of PathRelayHost send a line, and RelayDead is when they give up.
	RelayBeat = 5 * time.Second
	RelayDead = 15 * time.Second
)

// The parameters of PathLog: only entries with a smaller ID, and how many of them.
const (
	ParamBefore = "before"
	ParamLimit  = "limit"
	MaxLogPage  = 500
	MaxEvents   = 100 // in one POST
)

// Role is what a member may do in the organization. It says nothing about projects.
type Role string

const (
	Owner  Role = "owner"
	Admin  Role = "admin"
	Member Role = "member"
)

func (r Role) Valid() bool { return r == Owner || r == Admin || r == Member }

// Server says what is running there.
type Server struct {
	Versions []int `json:"versions"`
	// Release is the version of the program, and Source is where its code is. The license of the server gives everyone who
	// uses it a right to that.
	Release string `json:"release"`
	Source  string `json:"source"`
	// Provider is who people sign in with, such as accounts.google.com.
	Provider string `json:"provider"`
	// Relay says whether computers can connect over the internet with this server.
	Relay bool `json:"relay,omitempty"`
	// Wiki says whether organizations have a wiki here. Older servers do not.
	Wiki bool `json:"wiki,omitempty"`
	// Boards says the same about boards.
	Boards bool `json:"boards,omitempty"`
}

// The parameters of PathSignIn. The server sends the browser back to Redirect with ParamCode and ParamState.
const (
	ParamChallenge = "code_challenge" // the hash of the verifier, as in RFC 7636
	ParamKey       = "dpop_jkt"       // the thumbprint of the key of the device, as in RFC 9449
	ParamRedirect  = "redirect_uri"   // http://127.0.0.1:PORT/signed-in
	ParamState     = "state"
	ParamDevice    = "device" // the name that the user sees
	ParamSystem    = "system" // linux, windows, or darwin
	ParamCode      = "code"

	RedirectPath = "/signed-in"
)

type TokenRequest struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
}

// Token is good for the key that has asked for it, until the device is revoked or not used for a long time.
type Token struct {
	Token string `json:"token"`
}

type Person struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Device struct {
	ID     string `json:"id"` // the thumbprint of its key
	Name   string `json:"name"`
	System string `json:"system"`
	// This is the one that asks.
	This  bool      `json:"this,omitempty"`
	Added time.Time `json:"added"`
	Seen  time.Time `json:"seen"`
}

// Me is what a person may know about themselves.
type Me struct {
	Person        Person         `json:"person"`
	Devices       []Device       `json:"devices"`
	Organizations []Organization `json:"organizations"`
	// Operator may make organizations on this server. Claimable is set as long as there is no operator.
	Operator  bool `json:"operator,omitempty"`
	Claimable bool `json:"claimable,omitempty"`
}

// ClaimRequest has the code from the log of the server.
type ClaimRequest struct {
	Code string `json:"code"`
}

type Organization struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Members int       `json:"members,omitempty"` // only in OrganizationDetails
	Created time.Time `json:"created"`
	// Member and Role are the ones of who asks. An operator who is not a member has none.
	Member string `json:"member,omitempty"`
	Role   Role   `json:"role,omitempty"`
	// Restored is only for operators, as long as they have to confirm the Owners after a backup was restored.
	Restored *Restored `json:"restored,omitempty"`
	// Relayed is only for operators: how many bytes the relay has copied for it in this month, in UTC. With RelayLimit, it is
	// off for the organization once there are that many.
	Relayed    int64 `json:"relayed,omitempty"`
	RelayLimit int64 `json:"relayLimit,omitempty"`
}

// Restored is what an operator has to know then: an Owner who was removed after the backup is one again, and could say
// alone that all is well.
type Restored struct {
	Reviewed bool        `json:"reviewed"` // by one of these Owners
	Owners   []OwnerInfo `json:"owners"`
}

type OwnerInfo struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// NewOrganization makes an organization, and an invitation for its Owner.
type NewOrganization struct {
	Name  string `json:"name"`
	Owner string `json:"owner"` // the email address
}

type OrganizationDetails struct {
	Organization
	List []MemberInfo `json:"list"`
	// Review is set after a backup of the server was restored: members and devices that were removed after it was made are
	// back. An Owner has to look at them.
	Review bool `json:"review,omitempty"`
	// Confirm is set until an operator has confirmed the Owners too.
	Confirm bool    `json:"confirm,omitempty"`
	Groups  []Group `json:"groups"`
	Policy  Policy  `json:"policy"`
	// Invitations are only for Owners and Admins.
	Invitations []Invitation `json:"invitations,omitempty"`
}

type MemberInfo struct {
	ID      string    `json:"id"` // a new one each time that a person joins
	Name    string    `json:"name"`
	Email   string    `json:"email"`
	Role    Role      `json:"role"`
	Joined  time.Time `json:"joined"`
	Devices int       `json:"devices"`
	// Person is the ID of the person, which stays the same, as in Issue.Assignee. A server without boards does not send it.
	Person string `json:"person,omitempty"`
	// NewestDevice lets Admins notice a device that was added.
	NewestDevice time.Time `json:"newestDevice,omitzero"`
}

// Group is a name for some members, so that a project can be shared with all of them. When somebody joins or leaves one,
// their certificates end, and the next ones have the new groups.
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"` // IDs, sorted
	// Directory says that it comes from the directory of the company. Only that changes or deletes it, see Directory.
	Directory bool `json:"directory,omitempty"`
}

type GroupRequest struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// Policy is what an organization asks of the computers of its members. Each can only allow less than what the owner of a
// computer has chosen, never more. A changed app could ignore it: it prevents mistakes, not bad intentions.
type Policy struct {
	// MaxRole is the highest role in a project, which is viewer, proposer, or full. Empty is no limit.
	MaxRole string `json:"maxRole,omitempty"`
	// MaxDays is how long something can be shared, or 0.
	MaxDays int `json:"maxDays,omitempty"`
	// ConfirmAgents makes agents ask the user before they send a prompt in a project that is shared here.
	ConfirmAgents bool `json:"confirmAgents,omitempty"`
	// NoScreens keeps members from sharing their screens here.
	NoScreens bool `json:"noScreens,omitempty"`
	// NoWikiAgents keeps agents from the wiki: what they read goes to the company that runs their model. It is always sent. An
	// app that does not is too old to know of it, and then the server leaves it as it is.
	NoWikiAgents bool `json:"noWikiAgents"`
}

// LogEntry is something that has happened in an organization. It never has what is on a screen, what somebody has typed, a
// path, or the name of a project, which the server does not know. Owners and Admins see all of them, and others only what
// they did or what was about them or their computers.
type LogEntry struct {
	ID     int64     `json:"id"`
	Time   time.Time `json:"time"`
	Event  string    `json:"event"`
	Result string    `json:"result"`
	// Person and Email are who has done it, and Device with which computer, as they were called then. For the directory of the
	// company, Person is "the directory", and the others are empty.
	Person string `json:"person"`
	Email  string `json:"email"`
	Device string `json:"device"`
	// Host is the computer that it happened on, and Owner whose it is, for what a host has reported.
	Host  string `json:"host,omitempty"`
	Owner string `json:"owner,omitempty"`
	// Subject is what else it is about, such as the name of the member or group that was changed.
	Subject string `json:"subject,omitempty"`
	Project string `json:"project,omitempty"` // its ID
	Role    string `json:"role,omitempty"`
}

// HostEvent is what a host tells about a member who uses it. The host is the device that sends it.
type HostEvent struct {
	// ID is random, so that one that is sent again is not there twice.
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Event   string    `json:"event"`
	Result  string    `json:"result"`
	Member  string    `json:"member"`
	Device  string    `json:"device"`
	Project string    `json:"project,omitempty"`
	Role    string    `json:"role,omitempty"`
}

// HostEvents are the only ones that a host may send.
var HostEvents = []string{"guest-connect", "guest-disconnect", "guest-approve", "guest-watch", "guest-unwatch", "draft-ask", "draft-send",
	"control-take", "control-give", "control-take-over", "start", "open", "remove", "confirm", "screen-watch", "screen-control", "screen-leave"}

type InviteRequest struct {
	Email string `json:"email"`
	Role  Role   `json:"role"`
}

type ChangeMember struct {
	Role Role `json:"role"`
}

type Invitation struct {
	ID      string    `json:"id"`
	Org     string    `json:"org"`
	Email   string    `json:"email"`
	Role    Role      `json:"role"`
	Expires time.Time `json:"expires"`
	// Link is only in the answer to who has made the invitation. The server does not keep it.
	Link string `json:"link,omitempty"`
	// Waiting is who has opened the invitation without a verified address. An Owner or Admin decides.
	Waiting *Waiting `json:"waiting,omitempty"`
	// Directory says that nobody was invited: the directory of the company knows the address, and Waiting has signed in with it.
	// PathApprove and PathOneInvitation decide about it too. Expires is zero.
	Directory bool `json:"directory,omitempty"`
}

// Waiting is what the provider says about a person, which nobody has checked.
type Waiting struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Provider string `json:"provider"`
}

type InvitationRequest struct {
	Secret string `json:"secret"`
}

// InvitationInfo is what whoever has the link sees before they accept.
type InvitationInfo struct {
	Organization string    `json:"organization"`
	Role         Role      `json:"role"`
	Expires      time.Time `json:"expires"`
}

type Accepted struct {
	// Organization is empty as long as an Admin has to decide.
	Organization string `json:"organization,omitempty"`
	Waiting      bool   `json:"waiting,omitempty"`
}

// Certificates are for one device. They are good for a day, and there are new ones at any time.
type Certificates struct {
	// Root is what the certificates of others are checked with. Statement is what the root before it says about it, if there
	// was one, see cert.Follow.
	Root      []byte `json:"root"`
	Statement []byte `json:"statement,omitempty"`
	// Client is to connect to others, and Host to let others connect.
	Client  []byte            `json:"client"`
	Host    []byte            `json:"host"`
	Revoked revocation.Signed `json:"revoked"`
	Policy  Policy            `json:"policy"`
}

// HostReport is how the others find a computer. It gives nobody any access: that is only decided on the host.
type HostReport struct {
	Addresses []string `json:"addresses"`
	Port      int      `json:"port"`
	Shares    []Share  `json:"shares"`
	// Relay says that the owner allows connections over the internet, through the relay.
	Relay bool `json:"relay,omitempty"`
	// Own says that the relay may also carry connections of the other computers of the same person. Then there can be nothing
	// in Shares, and no port.
	Own bool `json:"own,omitempty"`
}

// ShareScreen is a Share.Project for the screen of the computer. No project has this ID.
const ShareScreen = "#screen"

// TicketRequest asks for a way to the relay: as a host if Host is empty, and otherwise to that one.
type TicketRequest struct {
	Host string `json:"host,omitempty"`
}

// Ticket is good for a minute, for one organization, and only for the key that has asked.
type Ticket struct {
	URL    string `json:"url"`
	Ticket string `json:"ticket"`
	// NoScreens asks hosts not to send their screens through the relay, because that is a lot of traffic.
	NoScreens bool `json:"noScreens,omitempty"`
}

// Share is a project that a member, or everybody in a group, may use. The server does not learn its name.
type Share struct {
	Member  string `json:"member,omitempty"`
	Group   string `json:"group,omitempty"` // instead of Member
	Project string `json:"project"`         // its ID
}

type Host struct {
	Device string `json:"device"` // the thumbprint of its key, which its certificate must have
	Name   string `json:"name"`
	System string `json:"system"`
	// Member is whose computer it is.
	Member    string   `json:"member"`
	Person    string   `json:"person"`
	Email     string   `json:"email"`
	Addresses []string `json:"addresses"`
	Port      int      `json:"port"`
	Relay     bool     `json:"relay,omitempty"`
	// Own is HostReport.Own. Only another computer of the same person is told.
	Own bool `json:"own,omitempty"`
}

// Versions has something for each organization that is different after every change that matters to who asks.
type Versions struct {
	Organizations map[string]string `json:"organizations"`
	// Wiki has something for each organization that is different after every change of its wiki. It is apart from
	// Organizations, because nothing else has to be asked for again then. The answer only has it if the request does, even if
	// that is empty: an older app does not hear of a wiki.
	Wiki map[string]string `json:"wiki,omitzero"`
	// Boards is the same for the boards of each organization.
	Boards map[string]string `json:"boards,omitzero"`
	// Bots is different after every change of the bots of the person and their chats. As with Wiki, the answer only has it if the
	// request does. It is nil from a server that does not keep bots.
	Bots *string `json:"bots,omitempty"`
}

// Addresses for the directory of a company, such as Okta or Microsoft Entra ID, which says who may be a member. All are for
// Owners. The directory itself calls the address in Directory, over SCIM.
const (
	PathDirectory      = "/v1/organizations/{org}/directory"       // GET: Directory. POST: Directory with a Token: turn it on. DELETE: turn it off
	PathDirectoryToken = "/v1/organizations/{org}/directory/token" // POST: Directory with a new Token. The old one ends at once
)

// Directory is how members and groups come from the directory of a company. Whoever it knows becomes a member once they sign
// in with that address. When it is turned off, members and groups stay, and belong to FoxTerm again.
type Directory struct {
	On bool `json:"on"`
	// URL and Token are for the settings of the directory. Token is only in the answer to who has made it: the server does not
	// keep it.
	URL   string `json:"url,omitempty"`
	Token string `json:"token,omitempty"`
	// NoToken is set after a backup of the server was restored. The directory changes nothing until there is a new token.
	NoToken bool `json:"noToken,omitempty"`
	// Maker is the name of the Owner who has made the token. It is empty if they are no Owner any more: then make a new one,
	// because they may still know it.
	Maker  string    `json:"maker,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	Called time.Time `json:"called,omitzero"` // when the directory has called last, within a minute
	// Users is how many people the directory lets in, and Joined how many of them are members. Groups is how many groups it has.
	Users  int `json:"users,omitempty"`
	Joined int `json:"joined,omitempty"`
	Groups int `json:"groups,omitempty"`
	// Apart are members with the address of somebody in the directory, which does not manage them, because nobody has verified that
	// the address is theirs. When they leave the company, an Owner or Admin has to remove them.
	Apart []Apart `json:"apart,omitempty"`
}

// Apart is a member who may be somebody in the directory. There are at most 100 in a Directory.
type Apart struct {
	Member string `json:"member"` // the ID
	Name   string `json:"name"`
	Email  string `json:"email"`
	// Inactive says that they are turned off in the directory, so they have probably left.
	Inactive bool `json:"inactive,omitempty"`
}

// Error is the body of every answer that is not a success.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	// Revoked is for CodeSignedOut: the person has signed out this device, or has removed it from another one. Otherwise it may
	// only have been away for too long.
	Revoked bool `json:"revoked,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// Code lets the app decide what to do. Treat one that you do not know like its HTTP status.
type Code string

const (
	CodeInvalid   Code = "invalid"    // 400: the request makes no sense
	CodeSignedOut Code = "signed_out" // 401: sign in again
	CodeClock     Code = "clock"      // 401: the clock of the computer is wrong
	CodeForbidden Code = "forbidden"  // 403
	CodeNotFound  Code = "not_found"  // 404: also for what the one who asks may not know about
	CodeLastOwner Code = "last_owner" // 409: an organization needs an Owner
	CodeConflict  Code = "conflict"   // 409: such as a member who is invited again
	CodeStale     Code = "stale"      // 409: somebody else has changed the page of a wiki, or that part of an issue, since
	CodeMoved     Code = "moved"      // 409: another computer holds the chat with a bot
	CodeBusy      Code = "busy"       // 409: the bot works there
	CodeSilent    Code = "silent"     // 409: the bot has worked there, but that computer does not say anything anymore
	CodeFull      Code = "full"       // 409: there is no more room for bots
	CodeLimit     Code = "limit"      // 429: too many requests, see Retry-After
	CodeReview    Code = "review"     // 409: an Owner or an operator has to look at the members after a restore
	CodeInternal  Code = "internal"   // 500
)
