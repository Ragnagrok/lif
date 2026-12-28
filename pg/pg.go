// Package pg is what Lif needs of Postgres: every value goes and comes as text.
package pg

import (
	"context"
	"errors"
	"math/rand/v2"
	"strings"
	"time"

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
	return pgxpool.NewWithConfig(context.Background(), config)
}

// Begin starts a transaction, serializable unless it is a loose one.
func Begin(ctx context.Context, db DB, loose bool) (Tx, error) {
	level := pgx.Serializable
	if loose {
		level = pgx.ReadCommitted
	}
	return db.BeginTx(ctx, pgx.TxOptions{IsoLevel: level})
}

// An error that is worth another try starts with "!".
func told(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "40001", "40P01":
			return errors.New("!" + pe.Message)
		}
		if pe.ConstraintName != "" {
			return errors.New(pe.Message + " (" + pe.ConstraintName + ")")
		}
	}
	return err
}

func Commit(ctx context.Context, tx Tx) error { return told(tx.Commit(ctx)) }
func Rollback(tx Tx)                          { _ = tx.Rollback(context.Background()) }

// Wait is a little longer each time, and never the same for two that collide.
func Wait(try int) {
	time.Sleep(time.Duration(rand.Int64N(int64(min(try, 10)) * int64(4*time.Millisecond))))
}

// Run gives the rows, each value "=" and its text, or "" for NULL.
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
