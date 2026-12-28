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

// Begin starts a transaction, serializable unless it is a loose one. One that has
// already met others waits for its turn first: those that have go one by one, and
// so they do not meet each other again.
func Begin(ctx context.Context, db DB, loose bool, try int) (Tx, error) {
	if loose {
		return db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	}
	serializable := pgx.TxOptions{IsoLevel: pgx.Serializable}
	if try < turnFrom {
		return db.BeginTx(ctx, serializable)
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	// before the transaction, which sees the database as it is when it begins
	if _, err = conn.Exec(ctx, "select pg_advisory_lock($1::int, 0)", turnClass); err == nil {
		var tx pgx.Tx
		if tx, err = conn.BeginTx(ctx, serializable); err == nil {
			return &turn{tx, conn}, nil
		}
	}
	leave(conn)
	return nil, err
}

const (
	turnClass = 7165
	turnFrom  = 3
)

// The transaction of one that has the turn, which it gives when it ends.
type turn struct {
	pgx.Tx
	conn *pgxpool.Conn
}

func (t *turn) Commit(ctx context.Context) error {
	defer leave(t.conn)
	return t.Tx.Commit(ctx)
}

func (t *turn) Rollback(ctx context.Context) error {
	defer leave(t.conn)
	return t.Tx.Rollback(ctx)
}

// Postgres takes the turn from who loses the connection, so if it cannot be given
// the connection is closed.
func leave(conn *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, "select pg_advisory_unlock_all()"); err != nil {
		_ = conn.Conn().Close(ctx)
	}
	conn.Release()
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
