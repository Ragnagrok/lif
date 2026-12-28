package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type event struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Price    int64  `json:"price"`
	Capacity int64  `json:"capacity"`
	Held     int64  `json:"held"`
	Sold     int64  `json:"sold"`
	Free     int64  `json:"free"`
}

type order struct {
	ID        int64      `json:"id"`
	Event     int64      `json:"event"`
	Email     string     `json:"email"`
	Quantity  int64      `json:"quantity"`
	Total     int64      `json:"total"`
	Status    string     `json:"status"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// A querier is the pool, or a transaction.
type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound
	}
	return err
}

func (s *server) makeEvent(ctx context.Context, name string, price, capacity int64) (e event, err error) {
	var id int64
	err = s.db.QueryRow(ctx, "insert into events (name, price, capacity) values ($1, $2, $3) returning id", name, price, capacity).Scan(&id)
	if err != nil {
		return e, err
	}
	return readEvent(ctx, s.db, id)
}

const selectEvent = "select id, name, price, capacity, held, sold, capacity - held - sold from events where id = $1"

func readEvent(ctx context.Context, q querier, id int64) (e event, err error) {
	err = q.QueryRow(ctx, selectEvent, id).Scan(&e.ID, &e.Name, &e.Price, &e.Capacity, &e.Held, &e.Sold, &e.Free)
	return e, orNotFound(err)
}

func lockEvent(ctx context.Context, tx pgx.Tx, id int64) (e event, err error) {
	err = tx.QueryRow(ctx, selectEvent+" for update", id).Scan(&e.ID, &e.Name, &e.Price, &e.Capacity, &e.Held, &e.Sold, &e.Free)
	return e, orNotFound(err)
}

const selectOrder = "select id, event_id, email, quantity, total, status, expires_at from orders where "

func scanOrder(row pgx.Row) (o order, err error) {
	err = row.Scan(&o.ID, &o.Event, &o.Email, &o.Quantity, &o.Total, &o.Status, &o.ExpiresAt)
	if o.ExpiresAt != nil {
		utc := o.ExpiresAt.UTC()
		o.ExpiresAt = &utc
	}
	return o, orNotFound(err)
}

func readOrder(ctx context.Context, q querier, where string, args ...any) (order, error) {
	return scanOrder(q.QueryRow(ctx, selectOrder+where, args...))
}

func readOrders(ctx context.Context, q querier, event, before int64) ([]order, error) {
	rows, err := q.Query(ctx, selectOrder+"event_id = $1 and id < $2 order by id desc limit 50", event, before)
	if err != nil {
		return nil, err
	}
	orders := []order{}
	defer rows.Close()
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		orders = append(orders, o)
	}
	return orders, rows.Err()
}

func (s *server) makeOrder(ctx context.Context, key string, event int64, email string, quantity int64) (o order, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The same key, at once: the second waits here for the first.
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(2, hashtext($1))", key); err != nil {
			return err
		}
		o, err = readOrder(ctx, tx, "key = $1", key)
		if err == nil {
			if o.Event != event || o.Email != email || o.Quantity != quantity {
				return keyReused
			}
			return nil
		}
		if err != notFound {
			return err
		}
		e, err := lockEvent(ctx, tx, event)
		if err != nil {
			return err
		}
		if e.Free < quantity {
			return soldOut
		}
		if _, err := tx.Exec(ctx, "update events set held = held + $2 where id = $1", event, quantity); err != nil {
			return err
		}
		o, err = scanOrder(tx.QueryRow(ctx, `insert into orders (event_id, email, quantity, total, status, expires_at, key)
			values ($1, $2, $3, $4, 'held', now() + $5, $6)
			returning id, event_id, email, quantity, total, status, expires_at`,
			event, email, quantity, e.Price*quantity, s.hold, key))
		return err
	})
	return o, err
}

// change does something to an order, with its event locked.
func (s *server) change(ctx context.Context, id int64, f func(context.Context, pgx.Tx, order) error) (o order, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return s.changeIn(ctx, tx, id, f, &o)
	})
	select {
	case s.poke <- struct{}{}:
	default:
	}
	return o, err
}

func (s *server) changeIn(ctx context.Context, tx pgx.Tx, id int64, f func(context.Context, pgx.Tx, order) error, after *order) error {
	var event int64
	if err := tx.QueryRow(ctx, "select event_id from orders where id = $1", id).Scan(&event); err != nil {
		return orNotFound(err)
	}
	if _, err := lockEvent(ctx, tx, event); err != nil {
		return err
	}
	o, err := readOrder(ctx, tx, "id = $1", id)
	if err != nil {
		return err
	}
	if err := f(ctx, tx, o); err != nil {
		return err
	}
	*after, err = readOrder(ctx, tx, "id = $1", id)
	return err
}

// seats says how many an order in a state holds, and how many it has bought.
func seats(status string, quantity int64) (held, sold int64) {
	switch status {
	case "held", "paying":
		return quantity, 0
	case "paid", "refunding":
		return 0, quantity
	}
	return 0, 0
}

// move takes an order to another state, with its seats.
func (s *server) move(ctx context.Context, tx pgx.Tx, o order, to string) error {
	held, sold := seats(o.Status, o.Quantity)
	willHold, willSell := seats(to, o.Quantity)
	if _, err := tx.Exec(ctx, "update events set held = held + $2, sold = sold + $3 where id = $1", o.Event, willHold-held, willSell-sold); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "update orders set status = $2, expires_at = null where id = $1", o.ID, to)
	return err
}

func enqueue(ctx context.Context, tx pgx.Tx, kind string, id int64) error {
	_, err := tx.Exec(ctx, "insert into outbox (kind, order_id) values ($1, $2)", kind, id)
	return err
}

func (s *server) pay(ctx context.Context, tx pgx.Tx, o order) error {
	switch o.Status {
	case "paying", "paid":
		return nil
	case "held":
		if err := s.move(ctx, tx, o, "paying"); err != nil {
			return err
		}
		return enqueue(ctx, tx, "charge", o.ID)
	}
	return wrongState
}

func (s *server) cancel(ctx context.Context, tx pgx.Tx, o order) error {
	switch o.Status {
	case "cancelled", "refunding", "refunded":
		return nil
	case "held":
		return s.move(ctx, tx, o, "cancelled")
	case "paid":
		if err := s.move(ctx, tx, o, "refunding"); err != nil {
			return err
		}
		return enqueue(ctx, tx, "refund", o.ID)
	}
	return wrongState
}

// expire looks, a few times in a second, for the orders whose time has passed.
func (s *server) expire(ctx context.Context) {
	for {
		rows, err := s.db.Query(ctx, "select id from orders where status = 'held' and expires_at <= now() order by expires_at limit 200")
		if err == nil {
			var ids []int64
			ids, err = pgx.CollectRows(rows, pgx.RowTo[int64])
			for _, id := range ids {
				_, err := s.change(ctx, id, func(ctx context.Context, tx pgx.Tx, o order) error {
					if o.Status != "held" {
						return nil
					}
					return s.move(ctx, tx, o, "expired")
				})
				if err != nil {
					log.Println("expire", id, err)
				}
			}
		}
		if err != nil {
			log.Println("expire", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

type report struct {
	Orders  map[string]int64 `json:"orders"`
	Revenue int64            `json:"revenue"`
}

func (s *server) report(ctx context.Context, id int64) (report, error) {
	r := report{Orders: map[string]int64{"held": 0, "paying": 0, "paid": 0, "declined": 0, "cancelled": 0, "expired": 0, "refunding": 0, "refunded": 0}}
	if _, err := readEvent(ctx, s.db, id); err != nil {
		return r, err
	}
	rows, err := s.db.Query(ctx, "select status, count(*), sum(total)::bigint from orders where event_id = $1 group by status", id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n, total int64
		if err := rows.Scan(&status, &n, &total); err != nil {
			return r, err
		}
		r.Orders[status] = n
		if status == "paid" || status == "refunding" {
			r.Revenue += total
		}
	}
	return r, rows.Err()
}
