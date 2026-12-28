package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type seats struct {
	Capacity int64 `json:"capacity"`
	Held     int64 `json:"held"`
	Sold     int64 `json:"sold"`
	Free     int64 `json:"free"`
}

type section struct {
	id    int64
	Name  string `json:"name"`
	Price int64  `json:"price"`
	seats
}

type event struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	seats
	Sections []section `json:"sections"`
}

type order struct {
	ID        int64      `json:"id"`
	Event     int64      `json:"event"`
	Section   string     `json:"section"`
	Email     string     `json:"email"`
	Quantity  int64      `json:"quantity"`
	Total     int64      `json:"total"`
	Status    string     `json:"status"`
	ExpiresAt *time.Time `json:"expires_at"`
	section   int64
	wait      bool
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

func (s *server) makeEvent(ctx context.Context, name string, sections []askedSection) (e event, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var id int64
		if err := tx.QueryRow(ctx, "insert into events (name) values ($1) returning id", name).Scan(&id); err != nil {
			return err
		}
		for i, x := range sections {
			_, err := tx.Exec(ctx, "insert into sections (event_id, position, name, price, capacity) values ($1, $2, $3, $4, $5)", id, i, *x.Name, *x.Price, *x.Capacity)
			if err != nil {
				return err
			}
		}
		e, err = readEvent(ctx, tx, id)
		return err
	})
	return e, err
}

func (s *server) setPrice(ctx context.Context, event int64, name string, price int64) (e event, err error) {
	done, err := s.db.Exec(ctx, "update sections set price = $3 where event_id = $1 and name = $2", event, name, price)
	if err != nil {
		return e, err
	}
	if done.RowsAffected() == 0 {
		return e, notFound
	}
	return readEvent(ctx, s.db, event)
}

func readEvent(ctx context.Context, q querier, id int64) (e event, err error) {
	rows, err := q.Query(ctx, `select e.id, e.name, s.id, s.name, s.price, s.capacity, s.held, s.sold
		from events e join sections s on s.event_id = e.id where e.id = $1 order by s.position`, id)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	for rows.Next() {
		var x section
		if err := rows.Scan(&e.ID, &e.Name, &x.id, &x.Name, &x.Price, &x.Capacity, &x.Held, &x.Sold); err != nil {
			return e, err
		}
		x.Free = x.Capacity - x.Held - x.Sold
		e.Capacity, e.Held, e.Sold, e.Free = e.Capacity+x.Capacity, e.Held+x.Held, e.Sold+x.Sold, e.Free+x.Free
		e.Sections = append(e.Sections, x)
	}
	if err := rows.Err(); err != nil {
		return e, err
	}
	if len(e.Sections) == 0 {
		return e, notFound
	}
	return e, nil
}

func lockSection(ctx context.Context, tx pgx.Tx, id int64) (x section, err error) {
	err = tx.QueryRow(ctx, "select id, name, price, capacity, held, sold, capacity - held - sold from sections where id = $1 for update", id).
		Scan(&x.id, &x.Name, &x.Price, &x.Capacity, &x.Held, &x.Sold, &x.Free)
	return x, orNotFound(err)
}

const selectOrder = `select o.id, o.event_id, o.section_id, s.name, o.email, o.quantity, o.total, o.status, o.expires_at, o.wait
	from orders o join sections s on s.id = o.section_id where `

func scanOrder(row pgx.Row) (o order, err error) {
	err = row.Scan(&o.ID, &o.Event, &o.section, &o.Section, &o.Email, &o.Quantity, &o.Total, &o.Status, &o.ExpiresAt, &o.wait)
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
	rows, err := q.Query(ctx, selectOrder+"o.event_id = $1 and o.id < $2 order by o.id desc limit 50", event, before)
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

// choose gives the section that was asked for, which may be left out if there is only one.
func choose(e event, name *string) (section, error) {
	if name == nil && len(e.Sections) == 1 {
		return e.Sections[0], nil
	}
	for _, x := range e.Sections {
		if name != nil && x.Name == *name {
			return x, nil
		}
	}
	return section{}, invalid
}

func (s *server) makeOrder(ctx context.Context, key string, asked order, name *string) (o order, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The same key, at once: the second waits here for the first.
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(2, hashtext($1))", key); err != nil {
			return err
		}
		o, err = readOrder(ctx, tx, "o.key = $1", key)
		if err == nil {
			same := o.Event == asked.Event && o.Email == asked.Email && o.Quantity == asked.Quantity && o.wait == asked.wait
			if !same || (name != nil && *name != o.Section) {
				return keyReused
			}
			return nil
		}
		if err != notFound {
			return err
		}
		e, err := readEvent(ctx, tx, asked.Event)
		if err != nil {
			return err
		}
		x, err := choose(e, name)
		if err != nil {
			return err
		}
		if x, err = lockSection(ctx, tx, x.id); err != nil {
			return err
		}
		// A new one does not pass before those that wait.
		var others bool
		if err := tx.QueryRow(ctx, "select exists (select from orders where section_id = $1 and status = 'waiting')", x.id).Scan(&others); err != nil {
			return err
		}
		status := "held"
		if others || x.Free < asked.Quantity {
			if !asked.wait {
				return soldOut
			}
			status = "waiting"
		}
		var id int64
		err = tx.QueryRow(ctx, `insert into orders (event_id, section_id, email, quantity, total, status, key, wait)
			values ($1, $2, $3, $4, $5, 'new', $6, $7) returning id`,
			asked.Event, x.id, asked.Email, asked.Quantity, x.Price*asked.Quantity, key, asked.wait).Scan(&id)
		if err != nil {
			return err
		}
		if o, err = readOrder(ctx, tx, "o.id = $1", id); err != nil {
			return err
		}
		if err := s.move(ctx, tx, o, status); err != nil {
			return err
		}
		o, err = readOrder(ctx, tx, "o.id = $1", id)
		return err
	})
	return o, err
}

// change does something to an order, with its section locked. Then those that wait take the seats that are free.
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
	var section int64
	if err := tx.QueryRow(ctx, "select section_id from orders where id = $1", id).Scan(&section); err != nil {
		return orNotFound(err)
	}
	if _, err := lockSection(ctx, tx, section); err != nil {
		return err
	}
	o, err := readOrder(ctx, tx, "o.id = $1", id)
	if err != nil {
		return err
	}
	if err := f(ctx, tx, o); err != nil {
		return err
	}
	if err := s.serve(ctx, tx, section); err != nil {
		return err
	}
	*after, err = readOrder(ctx, tx, "o.id = $1", id)
	return err
}

// serve gives the seats that are free to those that wait, in the order in which they came, until one does not fit.
func (s *server) serve(ctx context.Context, tx pgx.Tx, section int64) error {
	for {
		o, err := readOrder(ctx, tx, "o.section_id = $1 and o.status = 'waiting' order by o.id limit 1", section)
		if err == notFound {
			return nil
		}
		if err != nil {
			return err
		}
		x, err := lockSection(ctx, tx, section)
		if err != nil {
			return err
		}
		if x.Free < o.Quantity {
			return nil
		}
		if err := s.move(ctx, tx, o, "held"); err != nil {
			return err
		}
		if err := enqueue(ctx, tx, "held", o.ID); err != nil {
			return err
		}
	}
}

// takes says how many seats an order in a state holds, and how many it has bought.
func takes(status string, quantity int64) (held, sold int64) {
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
	held, sold := takes(o.Status, o.Quantity)
	willHold, willSell := takes(to, o.Quantity)
	if _, err := tx.Exec(ctx, "update sections set held = held + $2, sold = sold + $3 where id = $1", o.section, willHold-held, willSell-sold); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `update orders set status = $2::text, expires_at = case when $2 = 'held' then clock_timestamp() + $3::interval end
		where id = $1`, o.ID, to, s.hold)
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
	case "held", "waiting":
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
	Orders   map[string]int64 `json:"orders"`
	Revenue  int64            `json:"revenue"`
	Sections map[string]int64 `json:"sections"`
}

func (s *server) report(ctx context.Context, id int64) (report, error) {
	r := report{Sections: map[string]int64{}, Orders: map[string]int64{
		"waiting": 0, "held": 0, "paying": 0, "paid": 0, "declined": 0, "cancelled": 0, "expired": 0, "refunding": 0, "refunded": 0}}
	e, err := readEvent(ctx, s.db, id)
	if err != nil {
		return r, err
	}
	for _, x := range e.Sections {
		r.Sections[x.Name] = 0
	}
	rows, err := s.db.Query(ctx, `select s.name, o.status, count(*), sum(o.total)::bigint
		from orders o join sections s on s.id = o.section_id where o.event_id = $1 group by s.name, o.status`, id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, status string
		var n, total int64
		if err := rows.Scan(&name, &status, &n, &total); err != nil {
			return r, err
		}
		r.Orders[status] += n
		if status == "paid" || status == "refunding" {
			r.Revenue += total
			r.Sections[name] += total
		}
	}
	return r, rows.Err()
}
