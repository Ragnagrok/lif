// A box office: the reference program for SPEC-2.md, which judge.py must find without a fault.
//
// Every change of an order locks its section first, so that the changes of a section go one after another, and their ids are in the
// order in which they came. What must be told to the
// other services is written in the table outbox, in the transaction that makes it necessary, and is taken from there by workers.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type server struct {
	db       *pgxpool.Pool
	hold     time.Duration
	payments string
	mail     string
	client   *http.Client
	poke     chan struct{} // there may be something in the outbox
}

// The tables of the version before, which this one may find, and what it does to them. Both are done once.
const before = `
create table events (
  id bigint generated always as identity primary key,
  name text not null,
  price bigint not null,
  capacity bigint not null,
  held bigint not null default 0,
  sold bigint not null default 0,
  check (held >= 0 and sold >= 0 and held + sold <= capacity)
);
create table orders (
  id bigint generated always as identity primary key,
  event_id bigint not null references events,
  email text not null,
  quantity bigint not null,
  total bigint not null,
  status text not null,
  expires_at timestamptz,
  key text not null unique
);
create index orders_event on orders (event_id, id);
create index orders_expiry on orders (expires_at) where status = 'held';
create table outbox (
  id bigint generated always as identity primary key,
  kind text not null,
  order_id bigint not null references orders,
  next_at timestamptz not null default now()
);
create index outbox_next on outbox (next_at);`

const withSections = `
create table sections (
  id bigint generated always as identity primary key,
  event_id bigint not null references events,
  position bigint not null,
  name text not null,
  price bigint not null,
  capacity bigint not null,
  held bigint not null default 0,
  sold bigint not null default 0,
  unique (event_id, name),
  check (held >= 0 and sold >= 0 and held + sold <= capacity)
);
insert into sections (event_id, position, name, price, capacity, held, sold)
  select id, 0, 'general', price, capacity, held, sold from events order by id;
alter table events drop price, drop capacity, drop held, drop sold;
alter table orders add section_id bigint references sections, add wait boolean not null default false;
update orders o set section_id = s.id from sections s where s.event_id = o.event_id;
alter table orders alter section_id set not null;
create index orders_waiting on orders (section_id, id) where status = 'waiting';`

func prepare(ctx context.Context, db *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// Two may start at the same time.
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(1)"); err != nil {
			return err
		}
		for _, step := range []struct{ table, sql string }{{"events", before}, {"sections", withSections}} {
			var done bool
			if err := tx.QueryRow(ctx, "select to_regclass($1) is not null", step.table).Scan(&done); err != nil {
				return err
			}
			if !done {
				if _, err := tx.Exec(ctx, step.sql); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func main() {
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	config.MaxConns = 20
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		log.Fatal(err)
	}
	if err := prepare(ctx, db); err != nil {
		log.Fatal(err)
	}
	hold := 600
	if n, err := strconv.Atoi(os.Getenv("HOLD_SECONDS")); err == nil {
		hold = n
	}
	s := &server{
		db:       db,
		hold:     time.Duration(hold) * time.Second,
		payments: os.Getenv("PAYMENTS_URL"),
		mail:     os.Getenv("MAIL_URL"),
		client:   &http.Client{Timeout: 4 * time.Second},
		poke:     make(chan struct{}, 1),
	}
	for range 8 {
		go s.work(ctx)
	}
	go s.expire(ctx)
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), s.routes()))
}
