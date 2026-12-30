package pg

import "testing"

func TestRowOf(t *testing.T) {
	for _, c := range []struct{ sql, row, wrote string }{
		{"select e.name from events e where e.id = $1::bigint", "events.id=7", ""},
		{"select e.name from events e where (e.id = $1::bigint and e.free > $2::bigint)", "events.id=7", ""},
		{"select name from events where id = $1", "events.id=7", ""},
		{"update stock set n = $2 where (stock.shop = $1::bigint and stock.item = $3::text)", "stock.shop,item=7=9", "stock.shop,item=7=9"},
		{"update stock set n = $2 where stock.shop = $1 and stock.n > $2 and stock.item = $3", "stock.shop=7", "stock.shop=7"},
		{"update events set free = $2 where events.id = $1::bigint and events.free > $2", "events.id=7", "events.id=7"},
		{"insert into stock (shop) values ($1)", "", "stock."},
		{"delete from stock", "", "stock."},
		{"select 1 from a x join b y on x.b = y.id where x.id = $1", "", ""},
		{"with x as (select 1) select 1", "", ""},
		{"select * from events where id = $4", "", ""},
	} {
		args := []string{"=7", "=8", "=9"}
		if row := rowOf(c.sql, args); row != c.row {
			t.Errorf("%s: %q", c.sql, row)
		}
		if wrote := writeOf(c.sql, args); wrote != c.wrote {
			t.Errorf("%s writes %q", c.sql, wrote)
		}
	}
}

// Two meet twice: where is there a line?
func TestCommon(t *testing.T) {
	for _, c := range []struct {
		name         string
		about, wrote []string
		line         string
	}{
		{"nobody writes what they read", []string{"shops.id=1"}, []string{"things."}, ""},
		{"others write other shops", []string{"shops.id=1"}, []string{"shops.id=2"}, ""},
		{"there are new shops", []string{"shops.id=1"}, []string{"shops."}, ""},
		{"it is written", []string{"shops.id=1"}, []string{"shops.id=1"}, "shops.id=1"},
		{"the orders of an event, and a new one", []string{"shops.id=2", "events.id=1", "orders.event=1"}, []string{"orders."}, "events.id=1"},
		{"the orders of an event, and one is cancelled", []string{"orders.event=1"}, []string{"orders.id=5"}, "orders.event=1"},
	} {
		ts := &turns{}
		if first := ts.common(c.about, c.wrote); first != "" {
			t.Errorf("%s: a line for one alone, %q", c.name, first)
		}
		if line := ts.common(c.about, c.wrote); line != c.line {
			t.Errorf("%s: %q", c.name, line)
		}
	}
}
