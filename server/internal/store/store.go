// Package store is the database. Every transaction says who it is for, and PostgreSQL hides everything else, see
// migrations/001.sql.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Scope is what a transaction may see. Each field is a proof that somebody has given: never fill in one from a request
// that was not checked, apart from Org and Invitation, which the database checks itself.
type Scope struct {
	Person string // who asks
	Org    string // the organization that this is about. It counts only if Person is in it
	Login  string // who the provider says that somebody is, while they sign in
	Token  string // the hash of the token of a device
	// Invitation is the hash of the secret of one.
	Invitation string
	// Directory is the hash of the token of the directory of Org.
	Directory string
}

type Store struct{ pool *pgxpool.Pool }

const queryTimeout = 10 * time.Second

// Open refuses a role that could get around the rules, and a database of another version.
func Open(ctx context.Context, address string) (*Store, error) {
	c, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, fmt.Errorf("the address of the database makes no sense: %w", hidden(err))
	}
	// Without these, one request could hold a connection or a row for as long as it likes.
	c.ConnConfig.RuntimeParams["statement_timeout"] = fmt.Sprint(queryTimeout.Milliseconds())
	c.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = fmt.Sprint((2 * queryTimeout).Milliseconds())
	c.ConnConfig.RuntimeParams["application_name"] = "foxterm-server"
	pool, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		return nil, hidden(err)
	}
	s := &Store{pool}
	if err := s.Check(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// hidden drops the address of the database from an error: it has a password in it.
func hidden(err error) error {
	var c *pgconn.ConnectError
	var p *pgconn.ParseConfigError
	switch {
	case errors.As(err, &c):
		if u := c.Unwrap(); u != nil {
			return fmt.Errorf("cannot connect to the database: %w", u)
		}
		return errors.New("cannot connect to the database")
	case errors.As(err, &p):
		return errors.New("it must be like postgres://USER:PASSWORD@HOST/DATABASE")
	}
	return err
}

func (s *Store) Close() { s.pool.Close() }

// Check says whether the database is the one that this program needs.
func (s *Store) Check(ctx context.Context) error {
	if err := checkRole(ctx, s.pool); err != nil {
		return err
	}
	var v int
	if err := s.pool.QueryRow(ctx, "SELECT max(version) FROM schema_version").Scan(&v); err != nil {
		return fmt.Errorf("the database is not set up: run foxterm-server migrate (%w)", hidden(err))
	}
	if want := latest(); v != want {
		return fmt.Errorf("the database has version %d and this program needs %d: run foxterm-server migrate of this version", v, want)
	}
	return nil
}

func checkRole(ctx context.Context, pool *pgxpool.Pool) error {
	var user string
	var above bool
	err := pool.QueryRow(ctx, `SELECT current_user, EXISTS (SELECT FROM pg_roles
		WHERE pg_has_role(current_user, oid, 'MEMBER') AND (rolsuper OR rolbypassrls OR rolcreaterole))`).Scan(&user, &above)
	if err != nil {
		return hidden(err)
	}
	if above {
		return fmt.Errorf("the role %s of FOXTERM_DATABASE can see the data of all organizations at once: use one of its own, which foxterm-server migrate makes", user)
	}
	// An owner is not held back by the rules, and can turn them off.
	var table string
	err = pool.QueryRow(ctx, `SELECT c.relname FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
		AND c.relname <> 'schema_version' AND (pg_has_role(current_user, c.relowner, 'MEMBER') OR NOT c.relrowsecurity
			AND has_table_privilege(current_user, c.oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE')) LIMIT 1`).Scan(&table)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return hidden(err)
	}
	return fmt.Errorf("the table %s does not keep organizations apart for the role %s: run foxterm-server migrate, and do not use its role in FOXTERM_DATABASE", table, user)
}

// In runs fn in a transaction that sees what scope allows. All of scope is set each time, so nothing is left over from
// another request on the same connection.
func (s *Store) In(ctx context.Context, scope Scope, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT set_config('foxterm.person', $1, true), set_config('foxterm.org', $2, true), set_config('foxterm.login', $3, true),
			set_config('foxterm.token', $4, true), set_config('foxterm.invitation', $5, true), set_config('foxterm.directory', $6, true)`,
			scope.Person, scope.Org, scope.Login, scope.Token, scope.Invitation, scope.Directory)
		if err != nil {
			return err
		}
		return fn(tx)
	})
}

// Is reports whether PostgreSQL has refused something because of this constraint or rule, such as "23505" for one that is
// already there.
func Is(err error, code string) bool {
	var p *pgconn.PgError
	return errors.As(err, &p) && p.Code == code
}

const (
	Duplicate = "23505"
	Denied    = "42501"
)

// Ping says whether the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }
