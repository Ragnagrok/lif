package pg

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// An insert whose id is used after it, as in the rows of an order, has to be waited for. So
// the ids that a kind of transaction used the last time are asked for with its first trip,
// and then its inserts say their own. Those left over are for who comes next.
type ids struct {
	mu    sync.Mutex
	used  map[string]map[string]int // by the first statement of the transaction, how many of each table
	spare map[string][]spare
}

type spare struct {
	id    string
	since time.Time
}

// Those of a table that a transaction has asked for, and how many it wanted.
type fresh struct {
	answer *Answer
	have   []string
	wanted int
}

const (
	mostIds = 200
	// older ones would put what is new among what is old
	idsLast = time.Second
	nextIds = "select nextval(pg_get_serial_sequence($1, $2)) from generate_series(1, $3::bigint)"
)

// Fresh gives an id for a row of a table, or "" if the insert has to be waited for.
func Fresh(t Tx, table, column string) string {
	if t.loose {
		return ""
	}
	key := table + " " + column
	if t.ids == nil {
		t.ids = map[string]*fresh{}
	}
	f := t.ids[key]
	if f == nil {
		f = &fresh{}
		t.ids[key] = f
	}
	f.wanted++
	if f.answer != nil && f.answer.done {
		for _, row := range f.answer.rows {
			if row[0] != "" { // the column has no sequence
				f.have = append(f.have, row[0])
			}
		}
		f.answer = nil
	}
	if len(f.have) == 0 {
		return ""
	}
	id := f.have[0]
	f.have = f.have[1:]
	return id
}

// Asks for those that it used the last time. It is of the first trip.
func (t *Talk) askIds() {
	if t.loose || t.first == "" {
		return
	}
	b := &t.base.ids
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, n := range b.used[t.first] {
		if n <= 0 {
			continue
		}
		f := &fresh{}
		if t.ids == nil {
			t.ids = map[string]*fresh{}
		} else if t.ids[key] != nil {
			continue
		}
		t.ids[key] = f
		left := b.spare[key]
		for len(left) > 0 && n > 0 {
			if time.Since(left[0].since) < idsLast {
				f.have = append(f.have, left[0].id)
				n--
			}
			left = left[1:]
		}
		if b.spare[key] = left; n == 0 {
			continue
		}
		table, column, _ := strings.Cut(key, " ")
		f.answer = &Answer{sql: nextIds, args: []string{"=" + table, "=" + column, "=" + strconv.Itoa(n)}}
		t.say(f.answer)
	}
}

// Keeps how many it used, and those that it did not.
func (t *Talk) leaveIds() {
	if t.ids == nil {
		return
	}
	b := &t.base.ids
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used == nil {
		b.used, b.spare = map[string]map[string]int{}, map[string][]spare{}
	}
	used := b.used[t.first]
	if used == nil {
		used = map[string]int{}
		b.used[t.first] = used
	}
	now := time.Now()
	for key, f := range t.ids {
		if f.answer != nil && f.answer.done {
			for _, row := range f.answer.rows {
				if row[0] != "" {
					f.have = append(f.have, row[0])
				}
			}
			if len(f.answer.rows) > 0 && f.answer.rows[0][0] == "" {
				f.wanted = -1
			}
		}
		// one that refused before its inserts says nothing of how many there are
		if f.wanted != 0 && used[key] >= 0 {
			used[key] = min(f.wanted, mostIds)
		}
		for _, id := range f.have {
			if len(b.spare[key]) < mostIds {
				b.spare[key] = append(b.spare[key], spare{id, now})
			}
		}
	}
	t.ids = nil
}
