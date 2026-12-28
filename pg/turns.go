package pg

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Many who write the same row undo each other's work, each time that one of them ends. So
// when two have met at a row there is a line for it, for a while: who comes to that row takes
// a place, and begins its transaction when it is its turn, with no connection taken while it
// waits. It is of this process; those of others meet, and are tried again.
type turns struct {
	base  *Base
	mu    sync.Mutex
	lines map[string]*line
	some  atomic.Int32

	writers sync.Map       // the first statements of the transactions that write
	met     map[string]int // how many times each row was in one that met another
	since   time.Time
}

type line struct {
	until time.Time
	taken bool
	wait  []waiter
}

type waiter struct {
	turn  chan *link // nil, or where to go on
	alone bool       // it needs more than this line
}

const staysHot = 2 * time.Second

func (ts *turns) heat(key string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.at(key)
}

// The row that has been in most of the transactions that met others lately, of those of one
// that did now: where they meet, if they are many. "" when there is none in two.
func (ts *turns) common(keys []string) string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.met == nil || time.Since(ts.since) > staysHot {
		ts.met, ts.since = map[string]int{}, time.Now()
	}
	best, most := "", 1
	for i, key := range keys {
		if slices.Contains(keys[:i], key) {
			continue
		}
		ts.met[key]++
		if ts.met[key] > most {
			best, most = key, ts.met[key]
		}
	}
	return best
}

func (ts *turns) hot(key string) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	l := ts.lines[key]
	if l == nil {
		return false
	}
	if l.taken || time.Now().Before(l.until) {
		return true
	}
	delete(ts.lines, key)
	ts.some.Add(-1)
	return false
}

// Takes a place in each line, one after the other, and waits for its turn. It may be given
// the transaction to go on in.
func (ts *turns) take(ctx context.Context, keys []string) (*link, error) {
	var l *link
	for i, key := range keys {
		ts.mu.Lock()
		at := ts.at(key)
		if !at.taken {
			at.taken = true
			ts.mu.Unlock()
			continue
		}
		mine := waiter{make(chan *link, 1), len(keys) > 1}
		at.wait = append(at.wait, mine)
		ts.mu.Unlock()
		select {
		case l = <-mine.turn:
		case <-ctx.Done():
			ts.mu.Lock()
			j := slices.Index(at.wait, mine)
			if j >= 0 {
				at.wait = slices.Delete(at.wait, j, j+1)
			}
			ts.mu.Unlock()
			if j < 0 { // it was given at the same time
				if l := <-mine.turn; l != nil {
					ts.base.follow(key, l)
				} else {
					ts.give(keys[i : i+1])
				}
			}
			ts.give(keys[:i])
			return nil, ctx.Err()
		}
	}
	return l, nil
}

// The line of a row, which is there for a while from now. With ts.mu.
func (ts *turns) at(key string) *line {
	if ts.lines == nil {
		ts.lines = map[string]*line{}
	}
	l := ts.lines[key]
	if l == nil {
		l = &line{}
		ts.lines[key] = l
		ts.some.Add(1)
	}
	l.until = time.Now().Add(staysHot)
	return l
}

func (ts *turns) give(keys []string) {
	if len(keys) == 0 {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, key := range keys {
		if l := ts.lines[key]; l != nil && !ts.next(l, nil) {
			l.taken = false
		}
	}
}

func (ts *turns) next(l *line, on *link) bool {
	if len(l.wait) == 0 || on != nil && l.wait[0].alone {
		return false
	}
	next := l.wait[0]
	l.wait = l.wait[1:]
	l.until = time.Now().Add(staysHot)
	next.turn <- on
	return true
}

// Whether somebody waits who can go on in another's transaction.
func (ts *turns) waited(key string) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	l := ts.lines[key]
	return l != nil && len(l.wait) > 0 && !l.wait[0].alone
}

// Gives the turn, and the transaction to go on in, to who is next, if there is one.
func (ts *turns) pass(key string, on *link) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	l := ts.lines[key]
	return l != nil && ts.next(l, on)
}

// The row that a statement is about, as "events.id=7": its table, and the first column that
// has to be equal to a value. "" if it is not of one table, or has none.
func rowOf(sql string, args []string) string {
	var table, rest string
	sql = strings.TrimPrefix(sql, "with it as (")
	switch {
	case strings.HasPrefix(sql, "update "):
		table, rest, _ = strings.Cut(sql[7:], " ")
	case strings.HasPrefix(sql, "delete from "):
		table, rest, _ = strings.Cut(sql[12:], " ")
	case strings.HasPrefix(sql, "select "):
		_, from, _ := strings.Cut(sql, " from ")
		table, rest, _ = strings.Cut(from, " ")
	default:
		return ""
	}
	_, where, there := strings.Cut(rest, " where ")
	if !there || strings.Contains(rest[:len(rest)-len(where)], " join ") {
		return ""
	}
	i := strings.Index(where, " = $")
	if i < 0 {
		return ""
	}
	column := where[strings.LastIndexAny(where[:i], " (.")+1 : i]
	n := 0
	for _, c := range where[i+4:] {
		if c < '0' || c > '9' {
			break
		}
		n = 10*n + int(c-'0')
	}
	if n < 1 || n > len(args) {
		return ""
	}
	return table + "." + column + args[n-1]
}
