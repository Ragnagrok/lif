// A box office: the reference program for SPEC-1.md, which judge.py must find without a fault.
//
// Every change of an order locks its event first, so that the changes of an event go one after another. What must be told to the
// other services is written in the table outbox, in the transaction that makes it necessary, and is taken from there by workers.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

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

const schema = `
create table if not exists events (
  id bigint generated always as identity primary key,
  name text not null,
  price bigint not null,
  capacity bigint not null,
  held bigint not null default 0,
  sold bigint not null default 0,
  check (held >= 0 and sold >= 0 and held + sold <= capacity)
);
create table if not exists orders (
  id bigint generated always as identity primary key,
  event_id bigint not null references events,
  email text not null,
  quantity bigint not null,
  total bigint not null,
  status text not null,
  expires_at timestamptz,
  key text not null unique
);
create index if not exists orders_event on orders (event_id, id);
create index if not exists orders_expiry on orders (expires_at) where status = 'held';
create table if not exists outbox (
  id bigint generated always as identity primary key,
  kind text not null,
  order_id bigint not null references orders,
  next_at timestamptz not null default now()
);
create index if not exists outbox_next on outbox (next_at);`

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
	// Two may start at the same time.
	if _, err := db.Exec(ctx, "begin; select pg_advisory_xact_lock(1);"+schema+"; commit"); err != nil {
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
