package orgs_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/login"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/testkit"
)

// Somebody signs in on two computers while the directory turns them off and changes their groups. Whatever comes first, nobody
// who is off stays a member. Who is off before the first sign-in is not invited anymore, and is refused.
func TestDirectoryAtOnce(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	d, _ := turnOn(t, s, rani, org)
	team, err := s.Orgs.AddDirectoryGroup(ctx, d, orgs.DirectoryGroup{Name: "Team"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	joined := 0
	for i := range 25 {
		address := fmt.Sprintf("p%d@example.com", i)
		u, err := s.Orgs.AddDirectoryUser(ctx, d, orgs.DirectoryUser{UserName: address, Active: true})
		if err != nil {
			t.Fatal(err)
		}
		var all sync.WaitGroup
		var off atomic.Bool // or about to be
		do := func(fn func() error) {
			all.Go(func() {
				if err := fn(); err != nil {
					t.Error(err)
				}
			})
		}
		for n := range 2 {
			do(func() error {
				_, err := s.Orgs.SignIn(ctx, login.Result{Who: login.Person{Login: address, Name: address, Email: address, Verified: true}, Key: fmt.Sprint(address, n), Device: "PC", System: "linux"})
				if refused := (*api.Error)(nil); errors.As(err, &refused) && refused.Code == api.CodeForbidden && off.Load() {
					return nil
				}
				return err
			})
		}
		do(func() error {
			_, err := s.Orgs.ChangeDirectoryGroup(ctx, d, team.ID, func(g *orgs.DirectoryGroup) error { g.Members[u.ID] = ""; return nil })
			return err
		})
		do(func() error {
			time.Sleep(time.Duration(i) * time.Millisecond) // so that each of them is first sometimes
			off.Store(true)
			_, err := s.Orgs.ChangeDirectoryUser(ctx, d, u.ID, func(u *orgs.DirectoryUser) error { u.Active = false; return nil })
			return err
		})
		all.Wait()
		var left, was int
		if err := db.QueryRow(ctx, "SELECT (SELECT count(*) FROM members m JOIN persons p ON p.id = m.person WHERE p.email = $1), (SELECT count(*) FROM log WHERE event = 'member-join' AND subject = $1)", address).Scan(&left, &was); err != nil || left != 0 || was > 1 {
			t.Errorf("%s: %d members are left, and %d have joined, %v", address, left, was, err)
		}
		joined += was
	}
	t.Logf("%d of 25 have joined before they were off", joined)
}
