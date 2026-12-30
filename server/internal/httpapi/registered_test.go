package httpapi_test

import (
	"testing"

	"foxterm/protocol/api"
	"foxterm/server/internal/testkit"
)

func TestOnlyWhoIsRegistered(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	invite := func(name string, role api.Role) api.Invitation {
		return do[api.Invitation](t, rani, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: name + "@example.com", Role: role})
	}
	s.Refused(t, testkit.Verified("budi"))
	s.Refused(t, map[string]any{"sub": "nobody", "name": "Nobody"})

	// Invited twice: the newest counts, and nothing is left to join. Capital letters are no other address.
	invite("budi", api.Member)
	i := invite("Budi", api.Admin)
	budi := s.SignIn(t, "budi")
	if d := details(t, budi, org); d.Role != api.Admin || len(d.Invitations) != 0 {
		t.Error("joined by signing in:", d.Role, d.Invitations)
	}
	want(t, "the link is used up", budi.Do(ctx, "POST", api.PathAccept, api.InvitationRequest{Secret: i.Link}, nil), api.CodeNotFound)
	s.SignIn(t, "budi") // a member can, on another computer

	// What is taken back registers nobody, and neither does what was for another address.
	i = invite("sari", api.Member)
	s.Refused(t, testkit.Verified("ali"))
	want(t, "cancel", rani.Do(ctx, "DELETE", path(api.PathOneInvitation, org, i.ID), nil, nil), "")
	s.Refused(t, testkit.Verified("sari"))

	want(t, "remove", rani.Do(ctx, "DELETE", path(api.PathMember, org, details(t, budi, org).Member), nil, nil), "")
	s.Refused(t, testkit.Verified("budi"))

	// An address that nobody has verified waits for an Admin.
	invite("eve", api.Member)
	eve := s.SignInAs(t, unverified("eve", "eve"))
	if len(me(t, eve).Organizations) != 0 {
		t.Error("in without a verified address")
	}
	waiting := details(t, rani, org).Invitations
	if len(waiting) != 1 || waiting[0].Waiting == nil {
		t.Fatal("not waiting:", waiting)
	}
	want(t, "approve", rani.Do(ctx, "POST", path(api.PathApprove, org, waiting[0].ID), nil, nil), "")
	if d := details(t, eve, org); d.Role != api.Member {
		t.Error(d.Role)
	}
}
