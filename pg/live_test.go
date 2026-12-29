package pg

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// What everybody saw goes a minute later, and what somebody has not ended yet, however old it
// is, stays until it was seen.
func TestSweep(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL says no Postgres")
	}
	ctx := context.Background()
	open := func(url string) DB {
		db, err := Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	whole := open(url)
	defer whole.Close()
	sign := "?"
	if strings.Contains(url, "?") {
		sign = "&"
	}
	db := open(url + sign + "search_path=lif_test_sweep")
	defer db.Close()
	do := func(sql string) {
		t.Helper()
		if _, err := whole.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	left := func() (n int) {
		if err := db.QueryRow(ctx, "select count(*) from lif_changes").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	do("drop schema if exists lif_test_sweep cascade")
	do("create schema lif_test_sweep")
	defer do("drop schema lif_test_sweep cascade")
	do("create table lif_test_sweep.lif_changes (what text not null, origin bigint not null, tx xid8 not null default pg_current_xact_id())")
	add := "insert into lif_test_sweep.lif_changes (what, origin) values ('a', 1)"
	slow, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := slow.Exec(ctx, add); err != nil {
		t.Fatal(err)
	}
	do(add)
	later := func() { db.hub.oldAt = time.Now().Add(-2 * sweeps); Sweep(db) }
	later()
	if n := left(); n != 1 {
		t.Fatalf("the first time it takes nothing away, and there are %d", n)
	}
	if err := slow.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	do(add)
	later()
	if n := left(); n != 2 {
		t.Fatalf("one was there a minute ago, and two are left, and not %d", n)
	}
	Sweep(db)
	if n := left(); n != 2 {
		t.Fatalf("it is not a minute yet, and there are %d", n)
	}
	later()
	if n := left(); n != 0 {
		t.Fatalf("all were there a minute ago, and %d are left", n)
	}
}
