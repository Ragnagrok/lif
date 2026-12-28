// Package pg is the little of Postgres that Lif needs: every value goes and comes as text.
package pg

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DB = *pgxpool.Pool
type Tx = pgx.Tx

func Open(ctx context.Context, url string) (DB, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	config.ConnConfig.RuntimeParams["datestyle"] = "ISO"
	return pgxpool.NewWithConfig(ctx, config)
}

func Begin(ctx context.Context, db DB) (Tx, error) {
	return db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
}

// An error that is worth another try starts with "!".
func told(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (pe.Code == "40001" || pe.Code == "40P01") {
		return errors.New("!" + pe.Message)
	}
	return err
}

func Commit(ctx context.Context, tx Tx) error { return told(tx.Commit(ctx)) }
func Rollback(tx Tx)                          { _ = tx.Rollback(context.Background()) }

// A value is "=" and its text, or "" for NULL; a row is one after another.
func Run(ctx context.Context, tx Tx, sql string, args []string) ([][]string, error) {
	params := make([][]byte, len(args))
	for i, a := range args {
		if strings.HasPrefix(a, "=") {
			params[i] = []byte(a[1:])
		}
	}
	res := tx.Conn().PgConn().ExecParams(ctx, sql, params, nil, nil, nil).Read()
	if res.Err != nil {
		return nil, told(res.Err)
	}
	rows := make([][]string, len(res.Rows))
	for i, r := range res.Rows {
		rows[i] = make([]string, len(r))
		for j, v := range r {
			if v != nil {
				rows[i][j] = "=" + string(v)
			}
		}
	}
	return rows, nil
}
