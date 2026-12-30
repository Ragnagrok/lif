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

	writers sync.Map                   // the first statements of the transactions that write
	met     map[string]int             // how many times each row was in one that met another
	wrote   map[string]map[string]bool // and what those wrote, by its table: the rows, and by which columns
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
// that did now: where they meet, if they are many. "" when there is none in two. It is only one
// that what was written changes: at one that they all read, and nobody writes, they do not meet,
// and a line for it would stop them all for nothing.
func (ts *turns) common(about, wrote []string) string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.met == nil || time.Since(ts.since) > staysHot {
		ts.met, ts.wrote, ts.since = map[string]int{}, map[string]map[string]bool{}, time.Now()
	}
	for _, key := range wrote {
		table, columns := columnsOf(key)
		if ts.wrote[table] == nil {
			ts.wrote[table] = map[string]bool{}
		}
		ts.wrote[table][columns] = true
		if columns != "" {
			ts.wrote[table][key] = true
		}
	}
	best, most := "", 1
	for i, key := range about {
		if slices.Contains(about[:i], key) {
			continue
		}
		ts.met[key]++
		if ts.met[key] > most && ts.changes(key) {
			best, most = key, ts.met[key]
		}
	}
	// who sums the orders of the event 7 looked at the event 7 before, and there it is known a trip earlier
	for _, key := range about {
		if best != "" && ts.met[key] >= most && valuesOf(key) == valuesOf(best) {
			return key
		}
	}
	return best
}

func valuesOf(key string) string {
	_, values, _ := strings.Cut(key, "=")
	return values
}

// Whether what was written may have changed what is read by this key: that row, or some of the
// table that were looked for by other columns, as an order of an event does with the sum of its
// orders. Another row, by the same columns, does not; nor a new one, to who reads one by its id.
func (ts *turns) changes(key string) bool {
	table, columns := columnsOf(key)
	if ts.wrote[table][key] {
		return true
	}
	for other := range ts.wrote[table] {
		if !strings.Contains(other, "=") && other != columns && (other != "" || columns != "id") {
			return true
		}
	}
	return false
}

// Of "stock.shop,item=7=9", stock and "shop,item"; of "stock.", which is what an insert writes, "".
func columnsOf(key string) (table, columns string) {
	table, rest, _ := strings.Cut(key, ".")
	columns, _, _ = strings.Cut(rest, "=")
	return table, columns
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

// The row that a statement is about, as "events.id=7", or "stock.shop,item=7=9": its table, and
// the first column that has to be equal to a value, with those that follow it. "" if it is not of
// one table, or has none.
func rowOf(sql string, args []string) string {
	table, rest := tableOf(sql)
	_, where, there := strings.Cut(rest, " where ")
	if table == "" || !there || strings.Contains(rest[:len(rest)-len(where)], " join ") {
		return ""
	}
	i := strings.Index(where, " = $")
	if i < 0 {
		return ""
	}
	columns, values := "", ""
	for {
		n, k := 0, i+4
		for ; k < len(where) && where[k] >= '0' && where[k] <= '9'; k++ {
			n = 10*n + int(where[k]-'0')
		}
		if n < 1 || n > len(args) {
			return ""
		}
		if columns != "" {
			columns += ","
		}
		columns += where[strings.LastIndexAny(where[:i], " (.")+1 : i]
		values += args[n-1]
		// the next one, if there is nothing in the middle but its type and the end of a parenthesis
		if strings.HasPrefix(where[k:], "::") {
			for k += 2; k < len(where) && (where[k] >= 'a' && where[k] <= 'z' || where[k] >= '0' && where[k] <= '9'); k++ {
			}
		}
		where = strings.TrimLeft(where[k:], ")")
		if columns == "id" || !strings.HasPrefix(where, " and ") { // an id says which row by itself
			break
		}
		where = where[5:]
		i = strings.Index(where, " = $")
		if i < 0 || strings.Contains(strings.TrimLeft(where[:i], "("), " ") {
			break
		}
	}
	return table + "." + columns + values
}

// What a statement writes, as rowOf says it; "stock." if it is not known which rows, or if they are new.
func writeOf(sql string, args []string) string {
	table, _ := tableOf(sql)
	if strings.HasPrefix(strings.TrimPrefix(sql, "with it as ("), "select ") {
		return "" // one that was written by hand is sent as if it wrote
	}
	if key := rowOf(sql, args); key != "" {
		return key
	}
	if table == "" {
		return ""
	}
	return table + "."
}

// The table of a statement, and what follows its name.
func tableOf(sql string) (table, rest string) {
	sql = strings.TrimPrefix(sql, "with it as (")
	switch {
	case strings.HasPrefix(sql, "update "):
		sql = sql[7:]
	case strings.HasPrefix(sql, "delete from "):
		sql = sql[12:]
	case strings.HasPrefix(sql, "insert into "):
		sql = sql[12:]
	case strings.HasPrefix(sql, "select "):
		_, sql, _ = strings.Cut(sql, " from ")
	default:
		return "", ""
	}
	i := strings.IndexAny(sql, " (")
	if i < 0 {
		return sql, ""
	}
	return sql[:i], sql[i:]
}
