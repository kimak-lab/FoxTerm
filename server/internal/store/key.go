package store

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"

	"github.com/jackc/pgx/v5"
)

// SetKey tells the database that an organization has another key. root and statement are from the signer. The list of
// revocations is signed again then. Doing it twice does no harm.
func SetKey(ctx context.Context, owner, org string, root, statement []byte) error {
	x, err := x509.ParseCertificate(root)
	if err != nil || x.Subject.CommonName != org || x.CheckSignatureFrom(x) != nil {
		return errors.New("this is not the key of the organization")
	}
	c, err := connect(ctx, owner)
	if err != nil {
		return err
	}
	defer c.Close(context.WithoutCancel(ctx))
	return pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
		var old []byte
		if err := tx.QueryRow(ctx, "SELECT root FROM organizations WHERE id = $1 FOR UPDATE", org).Scan(&old); errors.Is(err, pgx.ErrNoRows) {
			return errors.New("there is no such organization in the database")
		} else if err != nil {
			return err
		}
		if bytes.Equal(old, root) {
			return nil
		}
		result := "ok"
		if len(statement) == 0 {
			result = "leaked"
		}
		_, err := tx.Exec(ctx, `WITH o AS (UPDATE organizations SET root = $2, statement = $3, signed = NULL, signed_epoch = 0, signed_number = 0, logged = logged + 1 WHERE id = $1 RETURNING id, logged)
			INSERT INTO log (org, id, event, result) SELECT id, logged, 'key-change', $4 FROM o`, org, root, statement, result)
		return err
	})
}
