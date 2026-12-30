// Package pg is what Lif needs of Postgres: every value goes and comes as text.
package pg

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DB is a database: its connections, and who waits for what in it.
type DB = *Base

type Base struct {
	*pgxpool.Pool
	turns   turns
	ids     ids
	owns    owns
	hub     *hub
	moments sync.Map     // the first statements of the transactions that ask for their time
	ending  atomic.Int64 // how long a commit takes, in nanoseconds, more or less
	hushed  atomic.Bool  // what is tried again is not said: it is a test of that
	sayMu   sync.Mutex
	said    map[string]*saying
	begins  sync.Map // what the flows of each queue wait for first, by who does them here
}

func Open(ctx context.Context, url string) (DB, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(url, "pool_max_conns") {
		config.MaxConns = mostConns
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	config.ConnConfig.RuntimeParams["datestyle"] = "ISO"
	config.ConnConfig.RuntimeParams["default_transaction_isolation"] = "read committed"
	config.ConnConfig.RuntimeParams["jit"] = "off" // it is for reports of minutes
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		return nil, err
	}
	b := &Base{Pool: pool}
	b.turns.base, b.hub = b, newHub(b)
	return b, nil
}

// Sometimes says whether something is to be said, once in a minute for each: how many times it was not since the
// last that it was, or -1 if it is not to be said now either.
func Sometimes(b DB, what string) int {
	b.sayMu.Lock()
	defer b.sayMu.Unlock()
	last := b.said[what]
	if last != nil && time.Since(last.at) < time.Minute {
		last.unsaid++
		return -1
	}
	if b.said == nil {
		b.said = map[string]*saying{}
	}
	b.said[what] = &saying{at: time.Now()}
	if last == nil {
		return 0
	}
	return last.unsaid
}

type saying struct {
	at     time.Time
	unsaid int
}

func Hush(b DB)        { b.hushed.Store(true) }
func Hushed(b DB) bool { return b.hushed.Load() }

// Tx is a transaction, as a talk with Postgres. What is sent is kept until an answer is
// needed, and goes then all at once: many statements take one trip. It has no
// connection before its first trip, so one that refuses first takes none.
type Tx = *Talk

type Talk struct {
	base  *Base
	ctx   context.Context
	loose bool // each statement sees what there is then, and not all what there was at first
	try   int

	*link  // nil before its first trip
	stop   func() bool
	begun  bool      // there is a begin, which a loose one that only reads does not need
	todo   []*Answer // not sent yet
	sent   []*Answer // sent, and not read
	moment *Answer
	ids    map[string]*fresh
	failed error // the first error: Postgres does nothing after it
	broke  bool  // it was Postgres who said it, or the way to it
	dead   bool  // and nothing of the transaction is left
	unsure bool  // it was the way to it

	keys    []string // what it has the turn for, in order
	want    string   // and what it would need it for
	about   []string // the rows its statements are about
	writes  []string // and those that it writes, as writeOf says them
	first   string   // its first statement, by which one of its kind is known
	passed  string   // a row with a line that it read without a turn
	wrote   bool
	once    bool // it has a key, by which it is seen if it was done
	again   bool // something was done already, it seems: once has to look first
	careful bool
	own     map[string]*own // the rows it inserted, by table, column and id
	owned   int
	changed []string // what it says that it changed
	plain   bool     // it reads them as any other
}

// Answer is what a statement gives, when it is waited for.
type Answer struct {
	sql  string
	args []string
	pure bool // it only reads, and has no other effect
	once bool // if its row was there, what it is for was done before
	own  bool // it reads a row that the transaction inserted, by its place
	must bool // it divides by zero if the transaction is not to go on
	new  bool // it is prepared on the way
	name string
	rows [][]string
	done bool
	err  error
}

// known is what a connection has seen: the statements it has prepared.
type known struct {
	names map[string]string
	made  int
	index int // whether indexes are preferred: 1 yes, 0 no, -1 not known
}

const (
	mostKnown = 1000
	mostArgs  = 60 // one with more, as an insert of many rows, is not kept
)

// A transaction waits for the disk when it ends, and its connection with it: with as many as
// processors, as pgx has it, there is little for them to do. Three servers with these
// fit in a Postgres as it comes, which has room for a hundred.
const mostConns = 32

const (
	patience  = 4 * time.Second
	turnClass = 7165
	turnFrom  = 6
)

// Begin says that there will be a transaction. One that is tried again says which
// was the one before, whose turns it keeps.
func Begin(ctx context.Context, db DB, loose bool, before Tx) (Tx, error) {
	t := &Talk{base: db, ctx: ctx, loose: loose, try: 1}
	if before == nil {
		return t, nil
	}
	t.try, t.again, t.plain = before.try+1, before.again, before.plain
	t.keys, before.keys = before.keys, nil
	if before.want == "" || slices.Contains(t.keys, before.want) {
		return t, nil
	}
	keys := append(slices.Clone(t.keys), before.want)
	slices.Sort(keys) // all in the same order, so that no two wait for each other
	t.giveTurns()
	l, err := db.turns.take(ctx, keys)
	if err != nil {
		return nil, err
	}
	t.keys = keys
	if l != nil {
		t.board(l)
	}
	return t, nil
}

// First is no transaction: the one before of a first try.
func First() Tx { return nil }

// Know keeps how the flows of a queue begin, and Beginning asks for it: nothing if nobody does them here.
func Know(db DB, queue string, begins func(string) []string) { db.begins.Store(queue, begins) }

func Beginning(t Tx, queue, input string) []string {
	if f, ok := t.base.begins.Load(queue); ok {
		return f.(func(string) []string)(input)
	}
	return nil
}

// Wrote says if there is something to undo.
func Wrote(t Tx) bool { return t.wrote }

func Tries(t Tx) int { return t.try }

// Again says if something that is done once was found done.
func Again(t Tx) bool { return t.again }

// Done says that it was, so the next try has to look first.
func Done(t Tx) { t.again = true; t.fail(errors.New("!it was done before")) }

func (t *Talk) giveTurns() {
	t.base.turns.give(t.keys)
	t.keys = nil
}

// Send leaves a statement to be sent, whose answer may never be asked for.
func Send(t Tx, pure bool, text *Text) *Answer {
	a := &Answer{sql: string(text.sql), args: text.args, pure: pure}
	if t.failed == nil && !t.loose {
		t.line(a)
		if !t.plain && pure {
			t.readsOwn(a)
		} else if !t.plain {
			t.insertsOwn(a)
		}
	}
	t.wrote = t.wrote || !pure
	if t.failed == nil {
		t.todo = append(t.todo, a)
	}
	return a
}

// SendOnce is Send of an insert that nobody did before: if its row is there, the
// transaction is undone, and tried again by one that knows it.
func SendOnce(t Tx, text *Text) *Answer {
	a := Send(t, false, text)
	a.once, t.once = true, true
	return a
}

// SendMust is Send of one that divides by zero if there is no use in going on. It is
// Postgres who sees it, so nobody waits for it.
func SendMust(t Tx, text *Text) *Answer {
	a := Send(t, false, text)
	a.must = true
	return a
}

// Text is a statement that is being written, with its values.
type Text struct {
	sql   []byte
	args  []string
	types []string
	at    map[[2]string]int // where each is, if they are many
}

func NewText() *Text { return &Text{sql: make([]byte, 0, 256)} }

func (t *Text) Write(s string) { t.sql = append(t.sql, s...) }

// Value writes the number of a value, and its type: "" if it is not said, and then the
// number is of it alone.
func (t *Text) Value(v, kind string) {
	n := 0
	switch {
	case kind == "":
	case t.at != nil:
		n = t.at[[2]string{v, kind}]
	default:
		for i, w := range t.args {
			if w == v && t.types[i] == kind {
				n = i + 1
				break
			}
		}
	}
	if n == 0 {
		t.args, t.types = append(t.args, v), append(t.types, kind)
		n = len(t.args)
		if t.at != nil {
			t.at[[2]string{v, kind}] = n
		} else if n == 20 {
			t.at = map[[2]string]int{}
			for i, w := range t.args {
				t.at[[2]string{w, t.types[i]}] = i + 1
			}
		}
	}
	t.sql = append(strconv.AppendInt(append(t.sql, '$'), int64(n), 10), kind...)
}

// Looks if the statement is about a row that has a line, and if so there is no more to do
// here but go to it. One that only reads needs no turn; so a kind of transaction that has
// not been seen to write goes on, until it writes.
func (t *Talk) line(a *Answer) {
	turns := &t.base.turns
	if t.first == "" {
		t.first = a.sql
	}
	if !a.pure && !t.wrote {
		if _, there := turns.writers.Load(t.first); !there {
			turns.writers.Store(t.first, true)
		}
		if t.passed != "" {
			t.goTo(t.passed)
			return
		}
	}
	if !a.pure && len(t.writes) < 50 {
		if wrote := writeOf(a.sql, a.args); wrote != "" {
			t.writes = append(t.writes, wrote)
		}
	}
	key := rowOf(a.sql, a.args)
	if key == "" {
		return
	}
	if len(t.about) < 50 {
		t.about = append(t.about, key)
	}
	if turns.some.Load() == 0 || slices.Contains(t.keys, key) || !turns.hot(key) {
		return
	}
	if !t.wrote {
		if _, writes := turns.writers.Load(t.first); !writes {
			t.passed = key
			return
		}
	}
	t.goTo(key)
}

func (t *Talk) goTo(key string) {
	t.want, t.failed = key, errors.New("!there is a line for "+key)
}

// Await gives the rows, each value "=" and its text, or "" for NULL.
func Await(t Tx, a *Answer) ([][]string, error) {
	if !a.done && t.failed == nil {
		t.flush(false)
		for !a.done && t.failed == nil {
			t.read()
		}
	}
	if a.done {
		return a.rows, nil
	}
	if a.err != nil {
		return nil, a.err
	}
	return nil, t.failed
}

// Moment is the time of the transaction. Where one of a kind asked for it, those that come
// after bring it with their first trip.
func Moment(t Tx) *Answer {
	if t.moment == nil {
		t.base.moments.Store(t.first, true)
		t.moment = &Answer{sql: moment}
		if t.failed == nil {
			t.todo = append(t.todo, t.moment)
		}
	}
	return t.moment
}

func (t *Talk) asksTime() bool {
	_, asks := t.base.moments.Load(t.first)
	return asks
}

const moment = "select transaction_timestamp()"

// Careful says if what comes after a part that may refuse has to wait for it, and
// gives what it said before: inside attempt, what was not to be done is not undone.
func Careful(t Tx, now bool) bool {
	before := t.careful
	t.careful = now
	return before
}

func IsCareful(t Tx) bool { return t.careful }

func (t *Talk) fail(err error) {
	if t.failed == nil {
		t.failed = err
	}
}

// Sends what was left, and asks for all the answers, or for all until the end.
func (t *Talk) flush(end bool) {
	if t.link == nil {
		if err := t.connect(); err != nil {
			t.fail(err)
			return
		}
	}
	if len(t.todo) == 0 && !end {
		return
	}
	reads := t.onlyReads()
	if !t.begun && !reads && !(end && t.loose) {
		t.begin()
	}
	for _, a := range t.todo {
		t.say(a)
	}
	t.todo = nil
	if end || reads {
		t.pipe.SendPipelineSync()
	} else {
		t.pipe.SendFlushRequest()
	}
	if err := t.pipe.Flush(); err != nil {
		t.broke = true
		t.fail(t.told(err, nil))
	}
}

func (t *Talk) index() int {
	if t.loose {
		return 0
	}
	return 1
}

func (t *Talk) begin() {
	t.begun = true
	defer t.askIds()
	if t.open {
		t.join()
		return
	}
	t.open, t.since = true, time.Now()
	if index := t.index(); t.known.index != index {
		// Postgres keeps apart who writes where another read. If it reads the whole of a
		// small table for one row, that is anywhere in it, and all are in each other's way:
		// so an index costs next to nothing where that matters.
		t.known.index = -1
		t.say(&Answer{sql: []string{"set random_page_cost = 1.1", "set random_page_cost = 0.1"}[index]})
	}
	if t.loose {
		t.say(&Answer{sql: "begin isolation level read committed"})
	} else {
		t.say(&Answer{sql: "begin isolation level serializable"})
	}
	if t.moment == nil && !t.loose && t.asksTime() {
		t.moment = &Answer{sql: moment}
		t.say(t.moment)
	}
}

func (t *Talk) say(a *Answer) {
	name, there := t.known.names[a.sql]
	if len(a.args) <= mostArgs && !there {
		t.known.made++
		name = fmt.Sprintf("lif%d", t.known.made)
		t.known.names[a.sql] = name
		a.new = true
		t.pipe.SendPrepare(name, a.sql, nil)
	}
	a.name = name
	values := make([][]byte, len(a.args))
	for i, v := range a.args {
		if strings.HasPrefix(v, "=") {
			values[i] = []byte(v[1:])
		}
	}
	if len(a.args) > mostArgs {
		t.pipe.SendQueryParams(a.sql, values, nil, nil, nil)
	} else {
		t.pipe.SendQueryPrepared(name, values, nil, nil)
	}
	t.sent = append(t.sent, a)
}

// Reads the next answer.
func (t *Talk) read() {
	if len(t.sent) == 0 {
		t.fail(errors.New("the answer of a statement that was not sent"))
		return
	}
	a := t.sent[0]
	t.sent = t.sent[1:]
	err := t.answer(a)
	if err == nil && a.own && len(a.rows) == 0 {
		t.moved(a)
		return
	}
	if err == nil {
		a.done = true
		return
	}
	// what was to be prepared after this was not
	for _, b := range append([]*Answer{a}, t.sent...) {
		if b.new {
			delete(t.known.names, b.sql)
		}
	}
	t.sent = nil
	t.broke = true
	a.err = t.told(err, a)
	t.fail(a.err)
	if a.must && strings.HasPrefix(a.err.Error(), "?") {
		a.err = errors.New("?" + a.err.Error()) // of all, it was this one
	}
}

func (t *Talk) answer(a *Answer) error {
	if a.new {
		if _, err := t.results(); err != nil {
			return err
		}
		a.new = false
	}
	r, err := t.results()
	if err != nil {
		return err
	}
	reader, ok := r.(*pgconn.ResultReader)
	if !ok {
		return fmt.Errorf("an answer that was not expected: %T", r)
	}
	a.rows = [][]string{}
	for reader.NextRow() {
		values := reader.Values()
		row := make([]string, len(values))
		for i, v := range values {
			if v != nil {
				row[i] = "=" + string(v)
			}
		}
		a.rows = append(a.rows, row)
	}
	_, err = reader.Close()
	return err
}

func (t *Talk) results() (any, error) {
	for {
		r, err := t.pipe.GetResults()
		if _, sync := r.(*pgconn.PipelineSync); sync && err == nil {
			continue
		}
		return r, err
	}
}

// A connection. If there is no way to the database (it is starting again, or has no room
// for one more) it tries for some seconds: nothing is done yet.
func (t *Talk) connect() error {
	until := time.Now().Add(patience)
	for pause := 20 * time.Millisecond; ; pause = min(2*pause, 500*time.Millisecond) {
		conn, err := t.base.Acquire(t.ctx)
		if err == nil && !t.loose && t.try >= turnFrom {
			// before the transaction, which sees the database as it is when it begins
			if _, err = conn.Exec(t.ctx, "select pg_advisory_lock($1::int, 0)", turnClass); err != nil {
				_ = conn.Conn().Close(t.ctx)
				conn.Release()
			}
		}
		if err == nil {
			data := conn.Conn().PgConn().CustomData()
			k, ok := data["lif"].(*known)
			if !ok {
				k = &known{names: map[string]string{}}
				data["lif"] = k
			}
			if len(k.names) > mostKnown {
				if err := conn.Conn().DeallocateAll(t.ctx); err != nil {
					_ = conn.Conn().Close(t.ctx)
					conn.Release()
					return t.told(err, nil)
				}
				k.names = map[string]string{}
			}
			l := &link{conn: conn, known: k, all: !t.loose && t.try >= turnFrom}
			ctx := t.ctx
			if len(t.keys) == 1 {
				// others may go on in it, whose ends are not this one's
				ctx, l.cancel = context.WithCancel(context.WithoutCancel(ctx))
			}
			l.pipe = conn.Conn().PgConn().StartPipeline(ctx)
			t.board(l)
			return nil
		}
		if t.ctx.Err() != nil || !away(err) || time.Now().Add(pause).After(until) {
			return err
		}
		select {
		case <-t.ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

func away(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		// too many clients; it is stopping, was stopped, or is starting
		return slices.Contains([]string{"53300", "57P01", "57P02", "57P03"}, pe.Code)
	}
	return true // the connection was lost
}

// What went wrong, with the statement where it did. An error that is worth another try
// starts with "!": none of the transaction was done.
func (t *Talk) told(err error, at *Answer) error {
	if t.ctx.Err() != nil {
		t.unsure, t.dead = true, true
		return err
	}
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		t.unsure, t.dead = true, true
		return errors.New("!" + err.Error())
	}
	switch pe.Code {
	case "40001", "40P01":
		t.dead = true
		if !t.loose {
			t.met(pe, at)
		}
		return errors.New("!" + pe.Message)
	case "53200":
		// There is no room to write down what each one read, with many at once that read much.
		// When they go alone there is; if there is not even so, it is an error.
		if t.try < 10*turnFrom {
			t.dead = true
			return errors.New("!" + pe.Message)
		}
	case "23505", "23P01":
		// It may be of one that ended after this began, whose row this one could not see when
		// it looked. The next try sees it; and if there it is as well, it is an error.
		if !t.again && (!t.loose || at != nil && at.once) {
			t.again = true
			return errors.New("!" + pe.Message)
		}
	case "22012":
		if at != nil && at.must {
			return errors.New("?" + pe.Message)
		}
	case "0A000":
		// a table changed after the statement was prepared
		if at != nil && strings.HasPrefix(pe.Message, "cached plan") {
			delete(t.known.names, at.sql)
			return errors.New("!" + pe.Message)
		}
	}
	if away(err) {
		t.dead = true
		// one that is told to stop may say so after it wrote the end, and before it says that
		t.unsure = at == nil || at.sql == "commit"
		return errors.New("!" + pe.Message)
	}
	what := pe.Message
	if pe.ConstraintName != "" {
		what += " (" + pe.ConstraintName + ")"
	}
	if at != nil {
		what += Where(at)
	}
	return errors.New(what)
}

// It met another: at a row that both wrote, or in what one read and the other wrote. If
// it is known at which row, there is a line for it from now on.
func (t *Talk) met(pe *pgconn.PgError, at *Answer) {
	if at != nil && strings.Contains(pe.Message, "concurrent") {
		if key := rowOf(at.sql, at.args); key != "" {
			t.want = key
			t.base.turns.heat(key)
			return
		}
	}
	if key := t.base.turns.common(t.about, t.writes); key != "" && !slices.Contains(t.keys, key) {
		t.want = key
		t.base.turns.heat(key)
	}
}

// Whether all it has done is to read, with no transaction for it.
func (t *Talk) onlyReads() bool {
	return t.loose && !t.begun && !slices.ContainsFunc(t.todo, func(a *Answer) bool { return !a.pure })
}

// Commit sends what is left with the end, waits for all, and says what went wrong with
// any of them. After an error it has to be told to End, or to Begin again.
func Commit(t Tx) error {
	err := t.commit()
	if err == nil || t.unsure {
		t.base.hub.ring(t.changed)
	}
	return err
}

func (t *Talk) commit() error {
	switch {
	case t.failed != nil:
	case t.link == nil && len(t.todo) == 0: // it did nothing
	case t.onlyReads() && len(t.todo) == 0:
	case t.loose && !t.begun:
		// what goes at once needs no begin nor commit
		t.flush(true)
		t.readAll()
		if t.failed == nil {
			if _, err := t.pipe.GetResults(); err != nil {
				t.broke = true
				t.fail(t.told(err, nil))
			}
		}
		t.lost()
	default:
		if t.share() {
			return t.failed
		}
		if t.failed != nil {
			break
		}
		if t.link != nil && len(t.with) > 0 && t.stop != nil {
			t.stop() // the end is of all: that this one leaves does not matter
		}
		before := time.Now()
		t.todo = append(t.todo, &Answer{sql: "commit"})
		t.flush(true)
		t.readAll()
		if t.failed == nil {
			t.base.ended(before)
			t.known.index = t.index()
			t.begun, t.open = false, false
		}
		if t.link != nil {
			t.tell(end{t.failed, t.unsure})
		}
		t.lost()
	}
	if t.failed != nil {
		return t.failed
	}
	End(t)
	return nil
}

func (t *Talk) readAll() {
	for len(t.sent) > 0 && !t.broke {
		t.read()
	}
}

// What was sent with the end and had no answer may have been done. One that only read is
// tried again, and one with a key too: it looks first.
func (t *Talk) lost() {
	t.again = t.again || t.unsure && t.once
	if t.failed != nil && t.unsure && t.wrote && !t.once {
		t.failed = fmt.Errorf("the connection was lost while the transaction ended, and it may have been done or not: %s", strings.TrimPrefix(t.failed.Error(), "!"))
	}
}

// Refuse ends one that refuses. If it wrote it is undone. If it only read, it ends as the
// others: what it read is only sure if Postgres says so.
func Refuse(t Tx) error {
	t.changed = nil
	if !t.loose && t.link != nil && t.failed == nil && (!t.wrote || len(t.with) > 0) {
		t.todo = nil
		t.readAll()
		if t.wrote && t.begun && t.failed == nil {
			if err := t.run("rollback to savepoint lif"); err != nil {
				t.fail(t.told(err, nil))
			}
		}
		return Commit(t)
	}
	End(t)
	return nil
}

// End leaves the transaction: what was not committed is undone. Its turns are given.
func End(t Tx) {
	t.undo()
	t.giveTurns()
}

// Pause undoes it, and waits a little before it is tried again: longer each time, and never
// the same for two that met. One that goes to a line waits there. It keeps its turns.
func Pause(t Tx) {
	t.undo()
	if t.want == "" && !t.again {
		time.Sleep(time.Duration(rand.Int64N(int64(min(t.try, 10)) * int64(2*time.Millisecond))))
	}
}

func (t *Talk) undo() {
	t.todo = nil
	if t.link == nil {
		return
	}
	t.readAll() // to know what is prepared
	t.leaveIds()
	l := t.link
	t.leave()
	if len(l.with) > 0 && !t.dead {
		if t.begun {
			t.dead = l.run("rollback to savepoint lif") != nil
		}
		if !t.dead {
			t.base.follow(t.keys[0], l)
			t.keys = nil
			return
		}
	}
	if l.open && !t.unsure {
		_ = l.run("rollback")
	}
	l.tell(end{errors.New("!one that it went with met another"), false})
	l.close()
}

func isPg(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe)
}

// Where says the statement of an answer, for an error.
func Where(a *Answer) string {
	return "\nin: " + a.sql[:min(len(a.sql), 600)]
}
