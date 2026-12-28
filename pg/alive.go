package pg

import (
	"context"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// A process is alive to the others while it has a lock with its number, which
// Postgres lets go of as soon as the connection that took it ends.
const aliveClass = 7164

type alive struct {
	sync.Mutex
	conn   *pgx.Conn
	number int32
	seen   time.Time
}

var lives sync.Map // DB -> *alive

// Alive gives the number of this process in a database, and takes another one
// if its connection was lost.
func Alive(db DB) (int, error) {
	v, _ := lives.LoadOrStore(db, &alive{})
	a := v.(*alive)
	a.Lock()
	defer a.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if a.conn != nil {
		if time.Since(a.seen) < 2*time.Second {
			return int(a.number), nil
		}
		if a.conn.Ping(ctx) == nil {
			a.seen = time.Now()
			return int(a.number), nil
		}
		_ = a.conn.Close(ctx)
		a.conn = nil
	}
	conn, err := pgx.ConnectConfig(ctx, db.Config().ConnConfig)
	if err != nil {
		return 0, err
	}
	for {
		n := rand.Int32()
		var mine bool
		if err := conn.QueryRow(ctx, "select pg_try_advisory_lock($1::int, $2::int)", int32(aliveClass), n).Scan(&mine); err != nil {
			_ = conn.Close(ctx)
			return 0, err
		}
		if mine {
			a.conn, a.number, a.seen = conn, n, time.Now()
			return int(n), nil
		}
	}
}
