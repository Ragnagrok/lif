// Package pg is what Lif needs of Postgres: every value goes and comes as text.
package pg

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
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

// Begin starts a transaction. If there is no way to the database (it is starting
// again, or has no connections left) it tries for some seconds: nothing is done yet.
func Begin(ctx context.Context, db DB, loose bool, try int) (Tx, error) {
	until := time.Now().Add(patience)
	for pause := 20 * time.Millisecond; ; pause = min(2*pause, 500*time.Millisecond) {
		tx, err := begin(ctx, db, loose, try)
		if err == nil || ctx.Err() != nil || !away(err) || time.Now().Add(pause).After(until) {
			return tx, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(pause):
		}
	}
}

const patience = 4 * time.Second

func away(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		// too many clients; it is stopping, was stopped, or is starting
		return slices.Contains([]string{"53300", "57P01", "57P02", "57P03"}, pe.Code)
	}
	return true // the connection was lost
}

// A transaction is serializable unless it is a loose one. One that has already met
// others waits for its turn first: those that have go one by one, and so they do not
// meet each other again.
func begin(ctx context.Context, db DB, loose bool, try int) (Tx, error) {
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
		case "0A000":
			// a table changed after the statement was prepared; pgx has forgotten it by now
			if strings.HasPrefix(pe.Message, "cached plan") {
				return errors.New("!" + pe.Message)
			}
		}
		if pe.ConstraintName != "" {
			return errors.New(pe.Message + " (" + pe.ConstraintName + ")")
		}
	}
	return err
}

func Commit(ctx context.Context, tx Tx) error {
	conn := tx.Conn()
	err := tx.Commit(ctx)
	if lost(ctx, conn, err) {
		return fmt.Errorf("the connection was lost while the transaction ended, and it may have been done or not: %w", err)
	}
	return told(err)
}

// The connection was lost, with nothing said by Postgres.
func lost(ctx context.Context, conn *pgx.Conn, err error) bool {
	var pe *pgconn.PgError
	return err != nil && ctx.Err() == nil && !errors.As(err, &pe) && conn.IsClosed()
}

func Rollback(tx Tx) { _ = tx.Rollback(context.Background()) }

// Wait is a little longer each time, and never the same for two that collide.
func Wait(try int) {
	time.Sleep(time.Duration(rand.Int64N(int64(min(try, 10)) * int64(4*time.Millisecond))))
}

// Run gives the rows, each value "=" and its text, or "" for NULL. A statement is
// prepared the first time that a connection has it, so Postgres reads it once.
func Run(ctx context.Context, tx Tx, sql string, args []string) ([][]string, error) {
	params := make([]any, len(args)+1)
	params[0] = pgx.QueryResultFormats{pgx.TextFormatCode}
	for i, a := range args {
		if strings.HasPrefix(a, "=") {
			params[i+1] = a[1:]
		}
	}
	res, err := tx.Query(ctx, sql, params...)
	rows := [][]string{}
	if err == nil {
		for res.Next() {
			values := res.RawValues()
			row := make([]string, len(values))
			for j, v := range values {
				if v != nil {
					row[j] = "=" + string(v)
				}
			}
			rows = append(rows, row)
		}
		err = res.Err()
	}
	if lost(ctx, tx.Conn(), err) {
		return nil, errors.New("!" + err.Error()) // none of the transaction was done
	}
	if err != nil {
		return nil, told(err)
	}
	return rows, nil
}
