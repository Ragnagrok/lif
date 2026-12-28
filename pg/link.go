package pg

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A connection while it is of a transaction, or of some that go together.
//
// Postgres writes to the disk at the end of each transaction, and those of the same row
// wait for each other's: some hundreds in a second, however fast the rest is. So where there
// is a line, one that did its work does not end: who is next goes on in the same
// transaction, behind a savepoint. The last one ends it for all, and only then is each
// told that it was done. For Postgres they are one, so if it does not end well none was done,
// and each is tried again.
type link struct {
	conn  *pgxpool.Conn
	known *known
	pipe  *pgconn.Pipeline
	all   bool // it has the turn of all, in the database

	cancel context.CancelFunc // for one that others may go on in
	open   bool               // there is a begin in it
	since  time.Time
	time   *Answer    // the time of the transaction, if it was asked for
	saved  bool       // there is a savepoint
	with   []chan end // those that did their work, and wait for the end
}

type end struct {
	err    error
	unsure bool
}

// The most that go together: Postgres keeps so many savepoints at hand.
const mostTogether = 60

// The transaction goes on in l.
func (t *Talk) board(l *link) {
	t.link, t.moment = l, l.time
	if l.cancel != nil {
		t.stop = context.AfterFunc(t.ctx, l.cancel)
	}
}

func (t *Talk) leave() {
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	t.link = nil
}

// Begins behind those that went before.
func (t *Talk) join() {
	if t.saved {
		t.say(&Answer{sql: "release savepoint lif"})
	}
	t.saved = true
	t.say(&Answer{sql: "savepoint lif"})
}

// Its work is done: if there is somebody next in its line, who goes on in the same
// transaction, it waits for its end. It says if it was so.
func (t *Talk) share() bool {
	if t.link == nil || len(t.keys) != 1 || !t.base.fits(t.link) || !t.base.turns.waited(t.keys[0]) {
		return false
	}
	t.flush(false)
	t.readAll()
	if t.failed != nil {
		return false
	}
	if t.moment != nil && t.moment.done {
		t.link.time = t.moment
	}
	l, ended := t.link, make(chan end, 1)
	l.with = append(l.with, ended)
	stop := t.stop
	if stop != nil {
		stop()
	}
	if !t.base.turns.pass(t.keys[0], l) {
		l.with = l.with[:len(l.with)-1]
		if stop != nil {
			t.stop = context.AfterFunc(t.ctx, l.cancel)
		}
		return false
	}
	t.link, t.stop, t.keys = nil, nil, nil
	t.leaveIds()
	e := <-ended
	if e.err != nil {
		t.unsure = e.unsure
		t.fail(e.err)
		t.lost()
	}
	return true
}

func (b *Base) fits(l *link) bool {
	long := min(max(4*time.Duration(b.ending.Load()), 5*time.Millisecond), 50*time.Millisecond)
	return l.cancel != nil && !l.all && l.open && len(l.with) < mostTogether && time.Since(l.since) < long
}

func (b *Base) ended(since time.Time) {
	b.ending.Store((7*b.ending.Load() + int64(time.Since(since))) / 8)
}

// Nobody is at l now: who is next goes on in it, or it ends.
func (b *Base) follow(key string, l *link) {
	if b.fits(l) && b.turns.pass(key, l) {
		return
	}
	before := time.Now()
	err := l.run("commit")
	switch {
	case err == nil:
		b.ended(before)
		l.known.index = 1
		l.tell(end{})
	case isPg(err) && !away(err):
		l.tell(end{err, false})
	default:
		l.tell(end{err, true})
	}
	l.close()
	b.turns.give([]string{key})
}

func (l *link) tell(e end) {
	if e.err != nil {
		e.err = errors.New("!" + strings.TrimPrefix(e.err.Error(), "!"))
	}
	for _, one := range l.with {
		one <- e
	}
	l.with = nil
}

// Runs a statement alone, also after another that failed.
func (l *link) run(sql string) error {
	l.pipe.SendPipelineSync()
	l.pipe.SendQueryParams(sql, nil, nil, nil, nil)
	l.pipe.SendPipelineSync()
	if err := l.pipe.Flush(); err != nil {
		return err
	}
	for {
		r, err := l.pipe.GetResults()
		if err != nil {
			return err
		}
		if reader, ok := r.(*pgconn.ResultReader); ok {
			if _, err := reader.Close(); err != nil {
				return err
			}
			_, err = l.pipe.GetResults() // the sync
			return err
		}
		if r == nil {
			return errors.New("the connection has no more answers")
		}
	}
}

// Gives the connection, with nothing left to read in it.
func (l *link) close() {
	if l.cancel != nil {
		defer l.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := l.pipe.Close(); err != nil && !isPg(err) {
		_ = l.conn.Conn().Close(ctx)
	}
	if l.all {
		// Postgres takes the turn from who loses the connection, so if it cannot be given
		// the connection is closed
		if _, err := l.conn.Exec(ctx, "select pg_advisory_unlock_all()"); err != nil {
			_ = l.conn.Conn().Close(ctx)
		}
	}
	l.conn.Release()
}
