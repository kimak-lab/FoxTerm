package sessions

import (
	"slices"
	"testing"

	"foxterm/internal/domain/session"
)

func TestModes(t *testing.T) {
	shop, docs := &project{id: "shop"}, &project{id: "docs"}
	m := &Manager{sessions: []*record{
		{project: shop, spec: spec{Name: "api", Kind: session.Claude, PermissionMode: "bypassPermissions"}},
		{project: docs, spec: spec{Name: "other", Kind: session.Codex}},
		{project: shop, spec: spec{Name: "sh", Kind: session.Shell}},
	}}
	if got := m.Modes("shop"); !slices.Equal(got, []Mode{{"api", session.Claude, "bypassPermissions"}, {"sh", session.Shell, ""}}) {
		t.Errorf("%+v", got)
	}
	if got := m.Modes("none"); got == nil || len(got) != 0 {
		t.Errorf("%+v", got)
	}
}
