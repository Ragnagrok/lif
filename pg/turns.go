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
	wait  []chan struct{}
}

const staysHot = 2 * time.Second

func (ts *turns) heat(key string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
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

func (ts *turns) take(ctx context.Context, keys []string) error {
	for i, key := range keys {
		ts.heat(key)
		ts.mu.Lock()
		l := ts.lines[key]
		if l == nil { // it went cold right now
			l = &line{until: time.Now().Add(staysHot)}
			ts.lines[key] = l
			ts.some.Add(1)
		}
		if !l.taken {
			l.taken = true
			ts.mu.Unlock()
			continue
		}
		mine := make(chan struct{})
		l.wait = append(l.wait, mine)
		ts.mu.Unlock()
		select {
		case <-mine:
		case <-ctx.Done():
			ts.mu.Lock()
			gone := false
			for j, w := range l.wait {
				if w == mine {
					l.wait = append(l.wait[:j], l.wait[j+1:]...)
					gone = true
					break
				}
			}
			ts.mu.Unlock()
			if !gone { // it was given at the same time
				ts.give(keys[i : i+1])
			}
			ts.give(keys[:i])
			return ctx.Err()
		}
	}
	return nil
}

func (ts *turns) give(keys []string) {
	if len(keys) == 0 {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, key := range keys {
		l := ts.lines[key]
		if l == nil {
			continue
		}
		if len(l.wait) > 0 {
			next := l.wait[0]
			l.wait = l.wait[1:]
			l.until = time.Now().Add(staysHot)
			close(next)
		} else {
			l.taken = false
		}
	}
}

// The row that a statement is about, as "events.id=7": its table, and the first column that
// has to be equal to a value. "" if it is not of one table, or has none.
func rowOf(sql string, args []string) string {
	var table, rest string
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
