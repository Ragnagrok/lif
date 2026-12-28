package pg

import (
	"context"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Who does jobs is alive to the others while it has a lock with its number, which
// Postgres lets go of as soon as the connection that took it ends. By that connection
// it is told too that there are jobs: see bell, in Lif.Queue.
const aliveClass = 7164

type Life struct {
	sync.Mutex
	db     DB
	conn   *pgx.Conn
	number int32
	seen   time.Time
}

// Born gives a life with no number yet.
func Born(db DB) *Life { return &Life{db: db} }

// Die lets go of its number, so what it had passes to the others.
func Die(a *Life) {
	a.Lock()
	defer a.Unlock()
	if a.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.conn.Close(ctx)
		a.conn = nil
	}
}

// Alive gives its number, and takes another one if its connection was lost.
func Alive(a *Life) (int, error) {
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
	conn, err := pgx.ConnectConfig(ctx, a.db.Config().ConnConfig)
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
			var channel string
			err := conn.QueryRow(ctx, "select left('lif ' || current_schema(), 63)").Scan(&channel)
			if err == nil {
				_, err = conn.Exec(ctx, "listen "+pgx.Identifier{channel}.Sanitize())
			}
			if err != nil {
				_ = conn.Close(ctx)
				return 0, err
			}
			a.conn, a.number, a.seen = conn, n, time.Now()
			return int(n), nil
		}
	}
}

// Rest waits for so many milliseconds, or until it is told of a job of one of those
// queues, and says whether it was. If the connection is lost it is not told, and Alive
// takes another.
func Rest(ctx context.Context, a *Life, milliseconds int, queues []string) (bool, error) {
	a.Lock()
	defer a.Unlock()
	until, cancel := context.WithTimeout(ctx, time.Duration(milliseconds)*time.Millisecond)
	defer cancel()
	for a.conn != nil {
		told, err := a.conn.WaitForNotification(until)
		if err == nil {
			a.seen = time.Now()
			if slices.Contains(queues, told.Payload) {
				// who asks for jobs now sees all that it was told of until now
				for err == nil {
					ready, enough := context.WithTimeout(ctx, 50*time.Microsecond)
					_, err = a.conn.WaitForNotification(ready)
					enough()
				}
				return true, ctx.Err()
			}
			continue
		}
		if a.conn.IsClosed() {
			a.conn = nil
			break
		}
		if until.Err() != nil {
			return false, ctx.Err()
		}
	}
	<-until.Done()
	return false, ctx.Err()
}

var began = time.Now()

// Machine and Process say where this program runs, and Age for how many seconds.
func Machine() string {
	name, err := os.Hostname()
	if err != nil {
		return "?"
	}
	return name
}

func Process() int { return os.Getpid() }

func Age() int { return int(time.Since(began).Seconds()) }
