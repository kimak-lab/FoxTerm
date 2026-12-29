package bootstrap

import "testing"

func TestRefuseOrganizations(t *testing.T) {
	for _, c := range []struct{ on, inSession, ok bool }{{true, false, true}, {false, false, false}, {true, true, false}, {false, true, false}} {
		if err := refuseOrganizations(c.on, c.inSession); (err == nil) != c.ok {
			t.Error(c, err)
		}
	}
}
