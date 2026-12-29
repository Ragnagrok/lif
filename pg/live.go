package pg

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// What a transaction says that it changed is a row of lif_changes, which is there if the
// transaction ends well and not if it does not. Who follows it has an ear, and all the ears of a
// process have one connection, which looks for the rows that were not there the last
// time. It is told when to look, but not of every row: see changed, in Lif.Live.
//
// What this process changed its own ears hear as soon as the transaction ends, and not by
// the database.
type hub struct {
	base   *Base
	mu     sync.Mutex
	ears   map[string]map[*Ear]struct{}
	count  int
	runs   bool // somebody listens to the database, or is trying to
	hears  bool // and nothing can be missed now
	closed chan struct{}
	number int64 // which process a row is of

	old   string // what there was to be seen a while ago: what was there then, everybody saw
	oldAt time.Time
}

// Ear is told that something about its keys changed, or that it may have.
type Ear struct {
	hub  *hub
	keys []string
	rung atomic.Bool
	wake chan struct{}
}

var errNobody = errors.New("nobody listens")

const (
	// between two looks, however many changes there are
	betweenLooks = 10 * time.Millisecond
	// how long the connection stays with nobody to listen for
	lingers = 10 * time.Second
	sweeps  = time.Minute
)

func newHub(b *Base) *hub {
	return &hub{base: b, ears: map[string]map[*Ear]struct{}{}, closed: make(chan struct{}), number: rand.Int64()}
}

// Close ends the connections, and what listens.
func (b *Base) Close() {
	b.hub.mu.Lock()
	select {
	case <-b.hub.closed:
	default:
		close(b.hub.closed)
	}
	b.hub.mu.Unlock()
	b.Pool.Close()
}

// NewEar hears of these keys from now on, until it is told to Leave.
func NewEar(db DB, keys []string) *Ear {
	h := db.hub
	e := &Ear{hub: h, keys: keys, wake: make(chan struct{}, 1)}
	if len(keys) == 0 { // nothing would ring it
		return e
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range keys {
		if h.ears[k] == nil {
			h.ears[k] = map[*Ear]struct{}{}
		}
		h.ears[k][e] = struct{}{}
	}
	h.count++
	if !h.runs {
		h.runs = true
		go h.run()
	}
	if !h.hears {
		e.ring()
	}
	return e
}

func Leave(e *Ear) {
	h := e.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(e.keys) == 0 {
		return
	}
	for _, k := range e.keys {
		delete(h.ears[k], e)
		if len(h.ears[k]) == 0 {
			delete(h.ears, k)
		}
	}
	e.keys = nil
	h.count--
}

func (e *Ear) ring() {
	e.rung.Store(true)
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Rung says if something may have changed since it was told to Listen.
func Rung(e *Ear) bool { return e.rung.Load() }

// Listen is said before what may change is read. What changed before does not matter then; but
// while nobody hears for it, it stays rung.
func Listen(e *Ear) {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	select {
	case <-e.wake:
	default:
	}
	e.rung.Store(len(e.keys) > 0 && !e.hub.hears)
}

// Wait waits until it is rung, or for so many milliseconds, and says if it was.
func Wait(ctx context.Context, e *Ear, milliseconds int) (bool, error) {
	enough := time.NewTimer(time.Duration(milliseconds) * time.Millisecond)
	defer enough.Stop()
	select {
	case <-e.wake:
		return true, nil
	case <-enough.C:
		return false, nil
	case <-e.hub.closed:
		return false, errors.New("the database was closed")
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Changed is said in a transaction. False if it had been said in it already.
func Changed(t Tx, what string) bool {
	if slices.Contains(t.changed, what) {
		return false
	}
	t.changed = append(t.changed, what)
	return true
}

// Whose is the number of this process, for its rows.
func Whose(t Tx) int { return int(t.base.hub.number) }

func (h *hub) ring(what []string) {
	if len(what) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range what {
		for e := range h.ears[k] {
			e.ring()
		}
	}
}

// From now on it hears, or does not. What there was in between nobody told, so it may be
// anything.
func (h *hub) turn(hears bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hears = hears
	for _, es := range h.ears {
		for e := range es {
			e.ring()
		}
	}
}

func (h *hub) run() {
	pause := 100 * time.Millisecond
	for {
		began := time.Now()
		err := h.listen()
		h.turn(false)
		if errors.Is(err, errNobody) {
			h.mu.Lock()
			if h.count == 0 || h.isClosed() {
				h.runs = false
				h.mu.Unlock()
				return
			}
			h.mu.Unlock()
			continue
		}
		if time.Since(began) > 10*time.Second {
			pause = 100 * time.Millisecond
		}
		select {
		case <-h.closed:
		case <-time.After(pause):
		}
		pause = min(2*pause, 2*time.Second)
	}
}

func (h *hub) isClosed() bool {
	select {
	case <-h.closed:
		return true
	default:
		return false
	}
}

func soon() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func (h *hub) listen() error {
	if h.isClosed() {
		return errNobody
	}
	ctx, cancel := soon()
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, h.base.Config().ConnConfig)
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := soon()
		defer cancel()
		_ = conn.Close(ctx)
	}()
	var channel, seen string
	// which is also how it is called in pg_stat_activity
	if err := conn.QueryRow(ctx, "select set_config('application_name', left('lif live ' || current_schema(), 63), false)").Scan(&channel); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "listen "+pgx.Identifier{channel}.Sanitize()); err != nil {
		return err
	}
	// what is seen now was there before anybody that is rung after this reads
	if err := conn.QueryRow(ctx, "select pg_current_snapshot()::text").Scan(&seen); err != nil {
		return err
	}
	h.turn(true)
	misses, quiet, looked := 0, time.Now(), time.Now().Round(0)
	for {
		h.mu.Lock()
		if h.count > 0 {
			quiet = time.Now()
		}
		h.mu.Unlock()
		if h.isClosed() || time.Since(quiet) > lingers {
			return errNobody
		}
		nap := time.Second
		if misses < 3 {
			nap = []time.Duration{10, 40, 150}[misses] * time.Millisecond
		}
		told, err := h.nap(conn, nap)
		if err != nil {
			return err
		}
		if left := betweenLooks - time.Since(looked); left > 0 {
			time.Sleep(left)
			// what it was told of until now it will see
			for err == nil {
				var ready context.Context
				ready, enough := context.WithTimeout(context.Background(), 50*time.Microsecond)
				_, err = conn.WaitForNotification(ready)
				enough()
			}
			if conn.IsClosed() {
				return err
			}
		}
		// by the clock of the wall: a machine that slept does not know what was swept
		if time.Now().Round(0).Sub(looked) > sweeps/2 {
			return errors.New("it did not look for too long")
		}
		looked = time.Now().Round(0)
		what, now, err := look(conn, seen, h.number)
		if err != nil {
			return err
		}
		seen = now
		h.ring(what)
		if told || len(what) > 0 {
			misses = 0
		} else {
			misses++
		}
		Sweep(h.base)
	}
}

// Waits to be told that there is something, or so long.
func (h *hub) nap(conn *pgx.Conn, long time.Duration) (bool, error) {
	until, cancel := context.WithTimeout(context.Background(), long)
	defer cancel()
	_, err := conn.WaitForNotification(until)
	if err == nil {
		return true, nil
	}
	if conn.IsClosed() || until.Err() == nil {
		return false, err
	}
	return false, nil
}

// The changes that are seen now and were not in what was seen before, but those of this
// process; and what is seen now.
func look(conn *pgx.Conn, seen string, me int64) ([]string, string, error) {
	ctx, cancel := soon()
	defer cancel()
	var text, now string
	err := conn.QueryRow(ctx, `select coalesce((select json_agg(distinct what) from lif_changes where tx >= pg_snapshot_xmin($1::text::pg_snapshot)
		and not pg_visible_in_snapshot(tx, $1::text::pg_snapshot) and origin <> $2), '[]')::text, pg_current_snapshot()::text`, seen, me).Scan(&text, &now)
	if err != nil {
		return nil, "", err
	}
	var what []string
	err = json.Unmarshal([]byte(text), &what)
	return what, now, err
}

// Sweep takes away, once in a minute, the changes that were there a minute ago.
func Sweep(db DB) {
	h := db.hub
	h.mu.Lock()
	old := h.old
	if time.Since(h.oldAt) < sweeps {
		h.mu.Unlock()
		return
	}
	h.oldAt = time.Now()
	h.mu.Unlock()
	ctx, cancel := soon()
	defer cancel()
	var now string
	if db.QueryRow(ctx, "select pg_current_snapshot()::text").Scan(&now) != nil {
		return
	}
	h.mu.Lock()
	h.old = now
	h.mu.Unlock()
	if old != "" {
		_, _ = db.Exec(ctx, "delete from lif_changes where tx < pg_snapshot_xmax($1::text::pg_snapshot) and pg_visible_in_snapshot(tx, $1::text::pg_snapshot)", old)
	}
}
