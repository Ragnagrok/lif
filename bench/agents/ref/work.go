package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
)

// work does what is in the outbox, one after another, for ever.
func (s *server) work(ctx context.Context) {
	for {
		did, err := s.job(ctx)
		if err != nil {
			log.Println("outbox", err)
		}
		if !did {
			select {
			case <-s.poke:
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
}

// job takes one from the outbox, and keeps it locked while it asks: if the program is killed, it is free again. What the answer
// changes is saved with the end of the job.
func (s *server) job(ctx context.Context) (did bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var job, id int64
		var kind string
		err := tx.QueryRow(ctx, "select id, kind, order_id from outbox where next_at <= now() order by next_at limit 1 for update skip locked").
			Scan(&job, &kind, &id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		did = true
		o, err := readOrder(ctx, tx, "o.id = $1", id)
		if err != nil {
			return err
		}
		then, err := s.ask(ctx, kind, o)
		if err != nil {
			_, err := tx.Exec(ctx, "update outbox set next_at = clock_timestamp() + interval '1 second' where id = $1", job)
			return err
		}
		if then != nil {
			if err := s.changeIn(ctx, tx, id, then, &o); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "delete from outbox where id = $1", job)
		return err
	})
	return did, err
}

type change = func(context.Context, pgx.Tx, order) error

// ask tells a service what a job says. It gives what to do to the order then.
func (s *server) ask(ctx context.Context, kind string, o order) (change, error) {
	reference := fmt.Sprint("order-", o.ID)
	switch kind {
	case "charge":
		var answer struct{ Status string }
		if err := s.post(ctx, s.payments+"/charges", map[string]any{"reference": reference, "amount": o.Total}, &answer); err != nil {
			return nil, err
		}
		switch answer.Status {
		case "approved":
			return s.andMail("paying", "paid"), nil
		case "declined":
			return func(ctx context.Context, tx pgx.Tx, o order) error {
				return s.move(ctx, tx, o, "declined")
			}, nil
		}
		return nil, fmt.Errorf("a charge that is %q", answer.Status)
	case "refund":
		if err := s.post(ctx, s.payments+"/refunds", map[string]any{"reference": reference}, nil); err != nil {
			return nil, err
		}
		return s.andMail("refunding", "refunded"), nil
	}
	e, err := readEvent(ctx, s.db, o.Event)
	if err != nil {
		return nil, err
	}
	subject := "Your tickets for " + e.Name
	switch kind {
	case "refunded":
		subject = "Your money for " + e.Name
	case "held":
		subject = "There are seats for you, for " + e.Name
	}
	return nil, s.post(ctx, s.mail+"/messages", map[string]any{"reference": fmt.Sprint(kind, "-", o.ID), "to": o.Email, "subject": subject}, nil)
}

// andMail takes the order from a state to another, whose name is the mail's.
func (s *server) andMail(from, to string) change {
	return func(ctx context.Context, tx pgx.Tx, o order) error {
		if o.Status != from {
			return fmt.Errorf("the order %d is %s, and not %s", o.ID, o.Status, from)
		}
		if err := s.move(ctx, tx, o, to); err != nil {
			return err
		}
		return enqueue(ctx, tx, to, o.ID)
	}
}

func (s *server) post(ctx context.Context, url string, body, answer any) error {
	sent, err := json.Marshal(body)
	if err != nil {
		return err
	}
	res, err := s.client.Post(url, "application/json", bytes.NewReader(sent))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("%s answered %d", url, res.StatusCode)
	}
	if answer == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(answer)
}
