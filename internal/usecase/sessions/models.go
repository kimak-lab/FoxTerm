package sessions

import (
	"context"
	"fmt"

	"foxterm/internal/domain/session"
)

// Models asks an AI CLI which models the user can choose.
func (m *Manager) Models(ctx context.Context, kind session.Kind) ([]session.Model, error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	if !kind.IsAgent() {
		return nil, session.ErrUnknownKind(kind)
	}
	m.mu.Lock()
	options := m.cfg.Options
	m.mu.Unlock()
	models, err := m.cfg.Programs.Models(ctx, options, kind)
	if err != nil {
		return nil, fmt.Errorf("Cannot get the models from %s: %w", kind.Label(), err)
	}
	out := []session.Model{}
	for _, x := range models {
		// Anything else would be rejected when the terminal is opened.
		if session.ValidModel(x.ID) {
			out = append(out, x)
		}
	}
	return out, nil
}
