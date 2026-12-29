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
	seqs  map[string]string // the sequence of a table, which takes Postgres longer to find than to use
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
	none   bool   // the column has no sequence
	seq    string // the sequence it was asked of, if it was known
}

const (
	mostIds = 200
	// older ones would put what is new among what is old
	idsLast = time.Second
	nextIds = "select nextval(s), s from (select pg_get_serial_sequence($1, $2)::text s offset 0) q, generate_series(1, $3::bigint)"
	// nothing, and not an error, if it is not there any more
	nextOf = "select nextval(to_regclass($1)) from generate_series(1, $2::bigint)"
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
		t.base.ids.arrived(key, f)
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
		if f.seq = b.seqs[key]; f.seq != "" {
			f.answer = &Answer{sql: nextOf, args: []string{"=" + f.seq, "=" + strconv.Itoa(n)}}
		} else {
			f.answer = &Answer{sql: nextIds, args: []string{"=" + table, "=" + column, "=" + strconv.Itoa(n)}}
		}
		t.say(f.answer)
	}
}

// The ids that it asked for came.
func (b *ids) arrived(key string, f *fresh) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.arrive(key, f)
}

func (b *ids) arrive(key string, f *fresh) {
	rows := f.answer.rows
	f.answer = nil
	for _, row := range rows {
		if row[0] != "" {
			f.have = append(f.have, row[0])
		}
	}
	switch {
	case len(rows) == 0:
	case rows[0][0] == "" && f.seq != "":
		delete(b.seqs, key)
	case rows[0][0] == "":
		f.none = true
	case f.seq == "":
		b.seqs[key] = strings.TrimPrefix(rows[0][1], "=")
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
		b.used, b.spare, b.seqs = map[string]map[string]int{}, map[string][]spare{}, map[string]string{}
	}
	used := b.used[t.first]
	if used == nil {
		used = map[string]int{}
		b.used[t.first] = used
	}
	now := time.Now()
	for key, f := range t.ids {
		if f.answer != nil && f.answer.done {
			b.arrive(key, f)
		}
		// one that refused before its inserts says nothing of how many there are
		switch {
		case f.none:
			used[key] = -1
		case f.wanted != 0 && used[key] >= 0:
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
