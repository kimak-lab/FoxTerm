package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

const listenAgain = time.Second

// Listen calls fn with the ID of an organization or a person about which something may be different, until ctx ends. It calls
// it with "" after a gap in which something may have been missed.
func (s *Store) Listen(ctx context.Context, fn func(id string)) {
	for ctx.Err() == nil {
		_ = s.listen(ctx, fn) // the database is gone, which every request notices too
		select {
		case <-time.After(listenAgain):
		case <-ctx.Done():
		}
	}
}

func (s *Store) listen(ctx context.Context, fn func(string)) error {
	// A connection of its own: one of the pool would be missing there.
	c := s.pool.Config().ConnConfig
	conn, err := pgx.ConnectConfig(ctx, c)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err := conn.Exec(ctx, "LISTEN foxterm"); err != nil {
		return err
	}
	fn("")
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		fn(n.Payload)
	}
}
