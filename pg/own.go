package pg

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// One that inserts a row, as an order, and then reads it by its id, is in the way of all
// who insert one at the same time: Postgres keeps that it read the page of the index
// where the id is, which is the last one, where the others write. So the two are said in
// another way, by where the row is in the table: the insert leaves it in a setting of the
// transaction, and the read takes it from there. What a transaction reads of its own rows,
// Postgres does not keep.
//
// The row is not there any more if something changed it since, as a trigger. Then the
// transaction is tried again, and reads as it was written.
type own struct {
	answer *Answer
	name   string // of the setting, once the insert is to leave it
}

// By the first statement of a transaction and the table, whether it reads what it
// inserts, when that was seen too late to say the insert so.
type owns struct{ sync.Map }

const mostOwn = 8

func (t *Talk) insertsOwn(a *Answer) {
	// as insertGet writes it, with an id that it had: insert into orders (id, email)
	// overriding system value values ($1::bigint, $2::text)
	rest, ok := strings.CutPrefix(a.sql, "insert into ")
	table, rest, ok1 := strings.Cut(rest, " (")
	columns, rest, ok2 := strings.Cut(rest, ") overriding system value values (")
	if !ok || !ok1 || !ok2 || !strings.HasPrefix(rest, "$1::bigint") {
		return
	}
	column, _, _ := strings.Cut(columns, ",")
	if t.own == nil {
		t.own = map[string]*own{}
	}
	o := &own{answer: a}
	t.own[table+"."+column+a.args[0]] = o
	if _, reads := t.base.owns.Load(t.first + "\n" + table); reads {
		t.leaves(o)
	}
}

// Makes the insert leave where its row is, if it is not too late.
func (t *Talk) leaves(o *own) bool {
	if o.name != "" {
		return true
	}
	if t.owned >= mostOwn || len(o.answer.args) >= mostArgs-1 {
		return false
	}
	t.owned++
	o.name = fmt.Sprintf("lif.own%d", t.owned)
	o.answer.args = append(o.answer.args, "="+o.name)
	o.answer.sql = fmt.Sprintf("with new as (%s returning ctid) select set_config($%d::text, ctid::text, true) from new", o.answer.sql, len(o.answer.args))
	return true
}

func (t *Talk) readsOwn(a *Answer) {
	if len(t.own) == 0 {
		return
	}
	// only from one table, and by nothing but its id: select t0.email from orders t0 where
	// (t0.id = $1::bigint)
	i := strings.LastIndex(a.sql, " from ")
	if i < 0 {
		return
	}
	table, rest, ok := strings.Cut(a.sql[i+len(" from "):], " t0 where (t0.")
	column, rest, ok1 := strings.Cut(rest, " = $")
	number, ok2 := strings.CutSuffix(rest, "::bigint)")
	n, err := strconv.Atoi(number)
	if !ok || !ok1 || !ok2 || err != nil || n < 1 || n > len(a.args) {
		return
	}
	o := t.own[table+"."+column+a.args[n-1]]
	if o == nil {
		return
	}
	if o.name == "" && !slices.Contains(t.todo, o.answer) {
		t.base.owns.Store(t.first+"\n"+table, true)
		return
	}
	if t.leaves(o) {
		a.args = append(a.args, "="+o.name)
		a.sql += fmt.Sprintf(" and t0.ctid = nullif(current_setting($%d::text, true), '')::tid", len(a.args))
		a.own = true
	}
}

// A row that is not where it was left.
func (t *Talk) moved(a *Answer) {
	t.plain = true
	a.err = errors.New("!a row that it inserted is not where it was")
	t.fail(a.err)
}
