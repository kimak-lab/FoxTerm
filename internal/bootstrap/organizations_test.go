package bootstrap

import "testing"

func TestRefuseOrganizations(t *testing.T) {
	if refuseOrganizations(false) != nil || refuseOrganizations(true) == nil {
		t.Error("only an AI session is refused")
	}
}

func TestNeedsOrganization(t *testing.T) {
	t.Setenv("FOXTERM_DEV_LOCK", "")
	if !needsOrganization("0.15.0") || needsOrganization(DevVersion) {
		t.Error("only a development build is open")
	}
	t.Setenv("FOXTERM_DEV_LOCK", "1")
	if !needsOrganization("0.15.0") || !needsOrganization(DevVersion) {
		t.Error("this only locks more")
	}
	if (*team)(nil).refused() == nil {
		t.Error("open before anything is known")
	}
}
