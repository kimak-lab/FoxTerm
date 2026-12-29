package orgs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

// Pretend is a directory whose token nobody has checked.
func Pretend(org, token string) Directed { return Directed{org, proof.Hash(token)} }

// Break makes everybody an Owner of every organization, as far as this package knows.
func (s *Service) Break() {
	s.role = func(context.Context, pgx.Tx, string, string) (string, api.Role, error) { return "", api.Owner, nil }
}
