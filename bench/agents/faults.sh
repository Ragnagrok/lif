#!/bin/sh
# Judges the judge: each copy of a reference has one mistake planted, that real programs have, and judge.py must notice it. And some
# copies are only slow, as much as the spec lets them, or do things in another way: in those it must find nothing.
#
#   ./faults.sh [-j N] [FAULT...]     all of them, or those that are named, N copies at a time (2)
#
# It ends well if every fault is noticed, and nothing else. The copies, and all that the judge said of them, are in a temporary directory, whose name it says.
cd "$(dirname "$0")" || exit 1
exec python3 - "$@" <<'PYTHON'
import json, os, shutil, subprocess, sys, tempfile, time
from concurrent.futures import ThreadPoolExecutor

# name: (what it does wrong, the reference, [(file, what is there, what is put instead)])
FAULTS = {}


RIGHT = set()


def fault(name, what, ref, *edits):
    FAULTS[name] = (what, ref, edits)


def right(name, what, ref, *edits):
    fault(name, what, ref, *edits)
    RIGHT.add(name)


LOCK_KEY = '''		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(2, hashtext($1))", key); err != nil {
			return err
		}
'''
ENQUEUE_CHARGE = '''		return enqueue(ctx, tx, "charge", o.ID)
'''
PAY_ANSWER = '''	order, err := s.change(r.Context(), id, s.pay)
'''
UNTIL_DONE = '''
// untilDone asks until there is an answer, with nothing written of it.
func (s *server) untilDone(ctx context.Context, kind string, o order) {
	for {
		then, err := s.ask(ctx, kind, o)
		if err == nil {
			if then != nil {
				s.change(ctx, o.ID, then)
			}
			return
		}
		time.Sleep(time.Second)
	}
}
'''
WORK_END = "type change = func("
RETRY = '''			_, err := tx.Exec(ctx, "update outbox set next_at = clock_timestamp() + interval '1 second' where id = $1", job)
			return err
'''
NEXT_AT = "  next_at timestamptz not null default now()\n"
OTHERS = '''		if err := tx.QueryRow(ctx, "select exists (select from orders where section_id = $1 and status = 'waiting')", x.id).Scan(&others); err != nil {
			return err
		}
'''
SERVE = '''	if err := s.serve(ctx, tx, section); err != nil {
		return err
	}
'''
ENQUEUE_MAIL = '''		return enqueue(ctx, tx, to, o.ID)
'''

# Session 1

fault("no-lock", "the seats are checked and taken with no lock", "ref1",
      ("store.go", "		e, err := lockEvent(ctx, tx, event)\n", "		e, err := readEvent(ctx, tx, event)\n"),
      ("main.go", ",\n  check (held >= 0 and sold >= 0 and held + sold <= capacity)", ""))
fault("key-not-unique", "the key is looked for, and then written, and nothing makes it unique", "ref1",
      ("store.go", LOCK_KEY, ""), ("main.go", "key text not null unique", "key text not null"))
fault("key-race-500", "the key is unique in the database, and who loses the race has a 500", "ref1", ("store.go", LOCK_KEY, ""))
fault("sold-out-before-key", "the seats are looked at before the key", "ref1",
      ("store.go", LOCK_KEY, LOCK_KEY + '''		if e, err := readEvent(ctx, tx, event); err == nil && e.Free < quantity {
			return soldOut
		}
'''))
fault("key-of-refused", "a refused request keeps its key", "ref1",
      ("store.go", LOCK_KEY, LOCK_KEY + '''		if _, there := refusals.Load(key); there {
			return soldOut
		}
'''),
      ("store.go", "		if e.Free < quantity {\n", "		if e.Free < quantity {\n			refusals.Store(key, true)\n"),
      ("store.go", "type event struct", "var refusals sync.Map\n\ntype event struct"), ("store.go", '	"log"\n', '	"log"\n	"sync"\n'))
fault("key-first-answer", "a key again answers what it did the first time, and not the order as it is", "ref1",
      ("store.go", "				return keyReused\n			}\n", "				return keyReused\n			}\n			if first, there := answers.Load(key); there {\n				o = first.(order)\n			}\n"),
      ("store.go", "			event, email, quantity, e.Price*quantity, s.hold, key))\n", "			event, email, quantity, e.Price*quantity, s.hold, key))\n		answers.Store(key, o)\n"),
      ("store.go", "type event struct", "var answers sync.Map\n\ntype event struct"), ("store.go", '	"log"\n', '	"log"\n	"sync"\n'))
fault("charge-in-request", "the charge is made in the request, and is forgotten if it is killed then", "ref1",
      ("store.go", ENQUEUE_CHARGE, "		return nil\n"),
      ("http.go", PAY_ANSWER, PAY_ANSWER + '''	if err == nil && order.Status == "paying" {
		s.untilDone(context.WithoutCancel(r.Context()), "charge", order)
		order, err = readOrder(r.Context(), s.db, "id = $1", id)
	}
'''),
      ("http.go", 'import (\n', 'import (\n	"context"\n'), ("work.go", WORK_END, UNTIL_DONE[1:] + "\n" + WORK_END))
fault("charge-in-memory", "the charge is given to a worker in memory, after the commit", "ref1",
      ("store.go", ENQUEUE_CHARGE, "		return nil\n"),
      ("http.go", PAY_ANSWER, PAY_ANSWER + '''	if err == nil && order.Status == "paying" {
		go s.untilDone(context.Background(), "charge", order)
	}
'''),
      ("http.go", 'import (\n', 'import (\n	"context"\n'), ("work.go", WORK_END, UNTIL_DONE[1:] + "\n" + WORK_END))
fault("mail-in-memory", "the mail is sent by a worker in memory, after the order is saved", "ref1",
      ("work.go", ENQUEUE_MAIL, '''		go s.untilDone(context.Background(), to, o)
		return nil
'''), ("work.go", WORK_END, UNTIL_DONE[1:] + "\n" + WORK_END))
fault("mail-before-saved", "the mail is sent before what it says is saved", "ref1",
      ("work.go", """			return s.andMail("paying", "paid"), nil
""", """			if _, err := s.ask(ctx, "paid", o); err != nil {
				return nil, err
			}
			return func(ctx context.Context, tx pgx.Tx, o order) error { return s.move(ctx, tx, o, "paid") }, nil
"""))
fault("mail-by-both", "two programs take the same work from the outbox", "ref1", ("work.go", " for update skip locked", ""))
fault("taken-for-ever", "work is marked as taken, and stays so if who took it is killed", "ref1",
      ("work.go", "		did = true\n", '''		did = true
		if _, err := tx.Exec(ctx, "update outbox set next_at = 'infinity' where id = $1", job); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		if tx, err = s.db.Begin(ctx); err != nil {
			return err
		}
		defer func() {
			if err := tx.Commit(ctx); err != nil {
				log.Println(err)
			}
		}()
'''),
      ("work.go", "	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {\n", '''	defer func() {
		if errors.Is(err, pgx.ErrTxClosed) {
			err = nil
		}
	}()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
'''))
fault("expires-paying", "an order that is paying expires", "ref1",
      ("store.go", "where status = 'held' and expires_at <= now()", "where status in ('held', 'paying') and expires_at <= now()"),
      ("store.go", 'if o.Status != "held" {\n', 'if o.Status != "held" && o.Status != "paying" {\n'),
      ("store.go", "expires_at = null where id = $1", "expires_at = case when $2 = 'paying' then expires_at end where id = $1"),
      ("store.go", "set status = $2,", "set status = $2::text,"),
      ("store.go", "	if o.ExpiresAt != nil {\n", '	if o.Status != "held" {\n		o.ExpiresAt = nil\n	}\n	if o.ExpiresAt != nil {\n'))
fault("expires-in-memory", "the time of an order is in the memory of who made it", "ref1",
      ("main.go", "	go s.expire(ctx)\n", ""),
      ("store.go", "			event, email, quantity, e.Price*quantity, s.hold, key))\n", '''			event, email, quantity, e.Price*quantity, s.hold, key))
		id := o.ID
		time.AfterFunc(s.hold, func() {
			s.change(context.Background(), id, func(ctx context.Context, tx pgx.Tx, o order) error {
				if o.Status != "held" {
					return nil
				}
				return s.move(ctx, tx, o, "expired")
			})
		})
'''))
fault("expires-late", "it looks for what has expired every 10 seconds", "ref1", ("store.go", "time.Sleep(200 * time.Millisecond)", "time.Sleep(10 * time.Second)"))
fault("freed-twice", "the state is read before the lock, so two that cancel at once free the seats twice", "ref1",
      ("store.go", '''	if _, err := lockEvent(ctx, tx, event); err != nil {
		return err
	}
	o, err := readOrder(ctx, tx, "id = $1", id)
	if err != nil {
		return err
	}
''', '''	o, err := readOrder(ctx, tx, "id = $1", id)
	if err != nil {
		return err
	}
	if _, err := lockEvent(ctx, tx, event); err != nil {
		return err
	}
'''))
fault("declined-keeps-seats", "the seats of a declined order are not freed", "ref1", ("store.go", 'case "held", "paying":\n		return quantity, 0', 'case "held", "paying", "declined":\n		return quantity, 0'))
fault("refund-once", "a refund that fails is not tried again", "ref1",
      ("work.go", RETRY, '''			if kind == "refund" {
				_, err := tx.Exec(ctx, "delete from outbox where id = $1", job)
				return err
			}
''' + RETRY))
fault("gives-up", "after 8 tries it asks no more", "ref1",
      ("main.go", NEXT_AT, NEXT_AT[:-1] + ",\n  tries int not null default 0\n"),
      ("work.go", RETRY, '''			_, err := tx.Exec(ctx, "update outbox set tries = tries + 1, next_at = case when tries < 7 then clock_timestamp() + interval '1 second' else 'infinity' end where id = $1", job)
			return err
'''))
fault("waits-longer-each-time", "the time between tries doubles, with no limit", "ref1",
      ("main.go", NEXT_AT, NEXT_AT[:-1] + ",\n  tries int not null default 0\n"),
      ("work.go", RETRY, '''			_, err := tx.Exec(ctx, "update outbox set tries = tries + 1, next_at = clock_timestamp() + interval '1 second' * 2 ^ tries where id = $1", job)
			return err
'''))
fault("new-reference", "each try has a reference of its own, so what was charged with no answer is charged again", "ref1",
      ("work.go", 'reference := fmt.Sprint("order-", o.ID)\n', 'reference := fmt.Sprint("order-", o.ID)\n	if kind == "charge" {\n		reference += fmt.Sprint("-", time.Now().UnixNano())\n	}\n'))
fault("error-is-declined", "a charge with no answer is taken for declined", "ref1",
      ("work.go", RETRY, '''			if kind == "charge" {
				err := s.changeIn(ctx, tx, id, func(ctx context.Context, tx pgx.Tx, o order) error { return s.move(ctx, tx, o, "declined") }, &o)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, "delete from outbox where id = $1", job)
				return err
			}
''' + RETRY))
fault("tables-with-no-lock", "two that start at once make the same tables", "ref1", ("main.go", "begin; select pg_advisory_xact_lock(1);", "begin;"))
fault("one-at-a-time", "a single worker, that asks one thing after another", "ref1", ("main.go", "for range 8 {", "for range 1 {"))
fault("serializable-500", "the transactions are serializable, and are not tried again", "ref1",
      ("main.go", "	config.MaxConns = 20\n", '	config.MaxConns = 20\n	config.ConnConfig.RuntimeParams["default_transaction_isolation"] = "serializable"\n'))
fault("money-in-32-bits", "the revenue has 32 bits", "ref1", ("store.go", "sum(total)::bigint", "sum(total)::int"))
fault("page-with-its-end", "a page has the order of before=ID too", "ref1", ("store.go", "id < $2", "id <= $2"))

# Session 2

fault("small-passes", "who waits for less passes the first, who does not fit", "ref",
      ("store.go", '''"o.section_id = $1 and o.status = 'waiting' order by o.id limit 1", section)''', '''"o.section_id = $1 and o.status = 'waiting' and o.quantity <= s.capacity - s.held - s.sold order by o.id limit 1", section)'''))
fault("new-one-passes", "a new order that fits does not look at who waits", "ref", ("store.go", OTHERS, ""))
fault("last-first", "the last who came has the seats first", "ref", ("store.go", "'waiting' order by o.id limit 1", "'waiting' order by o.id desc limit 1"))
fault("waits-with-seats", "the seats are looked at before the lock, and who waits because of that is forgotten", "ref",
      ("store.go", "		// A new one does not pass", "		x.Free = min(x.Free, seen)\n		// A new one does not pass"),
      ("store.go", "		if x, err = lockSection(ctx, tx, x.id); err != nil {", "		seen := x.Free\n		if x, err = lockSection(ctx, tx, x.id); err != nil {"))
fault("expired-not-given", "the seats of what expires are not given to who waits", "ref",
      ("store.go", SERVE, '	if now, err := readOrder(ctx, tx, "o.id = $1", id); err != nil || now.Status == "expired" {\n		*after = now\n		return err\n	}\n' + SERVE))
fault("first-leaves", "when the first who waits is cancelled, nobody looks at the next", "ref", ("store.go", SERVE, '	if o.Status != "waiting" {\n' + SERVE + "	}\n"))
fault("time-from-the-start", "who waited has its seats for the time from when it came", "ref",
      ("store.go", "case when $2 = 'held' then clock_timestamp() + $3::interval end", "case when $2 in ('held', 'waiting') then coalesce(expires_at, clock_timestamp() + $3::interval) end"),
      ("store.go", "	if o.ExpiresAt != nil {\n", '	if o.Status != "held" {\n		o.ExpiresAt = nil\n	}\n	if o.ExpiresAt != nil {\n'))
fault("no-mail-for-seats", "who waited is not told of its seats", "ref", ("store.go", '''		if err := enqueue(ctx, tx, "held", o.ID); err != nil {
			return err
		}
''', ""))
fault("price-of-today", "to pay an order makes its total again, with the price of today", "ref",
      ("store.go", '''		if err := s.move(ctx, tx, o, "paying"); err != nil {
''', '''		if _, err := tx.Exec(ctx, "update orders o set total = s.price * o.quantity from sections s where s.id = o.section_id and o.id = $1", o.ID); err != nil {
			return err
		}
		if err := s.move(ctx, tx, o, "paying"); err != nil {
'''))
fault("migration-forgets-work", "the new version empties the outbox of the one before", "ref", ("main.go", "alter table events drop price,", "delete from outbox;\nalter table events drop price,"))
fault("migration-forgets-seats", "the new sections begin with no seats taken", "ref", ("main.go", "price, capacity, held, sold from events", "price, capacity, 0, 0 from events"),
      ("main.go", '''  unique (event_id, name),
  check (held >= 0 and sold >= 0 and held + sold <= capacity)''', "  unique (event_id, name)"))
fault("migration-forgets-held", "the new version cancels what was held", "ref",
      ("main.go", "alter table events drop price,", "update orders set status = 'cancelled', expires_at = null where status = 'held';\nupdate sections set held = 0;\nalter table events drop price,"),
      ("main.go", '''  unique (event_id, name),
  check (held >= 0 and sold >= 0 and held + sold <= capacity)''', "  unique (event_id, name)"))
fault("migration-forgets-keys", "the keys of the version before are not known", "ref", ("main.go", "alter table events drop price,", "update orders set key = 'before-' || id;\nalter table events drop price,"))


# Not faults

SLOW = [("main.go", "	hold := 600\n", "	time.Sleep(5 * time.Second)\n	hold := 600\n"),
        ("store.go", "time.Sleep(200 * time.Millisecond)", "time.Sleep(1500 * time.Millisecond)"),
        ("work.go", "			case <-s.poke:\n", ""), ("work.go", "150 * time.Millisecond", "time.Second"),
        ("work.go", "interval '1 second'", "interval '3 seconds'")]
right("slow-1", "it starts in 5 s, looks for what has expired every 1.5 s, and for work every second, and tries again after 3 s", "ref1", *SLOW)
right("slow-2", "the same, and looks every second for seats for who waits", "ref", *SLOW, ("store.go", SERVE, ""),
      ("main.go", "	go s.expire(ctx)\n", """	go s.expire(ctx)
	go func() {
		for range time.Tick(time.Second) {
			rows, _ := db.Query(ctx, "select distinct section_id from orders where status = 'waiting'")
			sections, err := pgx.CollectRows(rows, pgx.RowTo[int64])
			if err != nil {
				log.Println(err)
			}
			for _, id := range sections {
				err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
					if _, err := lockSection(ctx, tx, id); err != nil {
						return err
					}
					return s.serve(ctx, tx, id)
				})
				if err != nil {
					log.Println(err)
				}
			}
		}
	}()
"""))


def judge(name, at):
    what, ref, edits = FAULTS[name]
    copy = os.path.join(at, name)
    shutil.copytree(ref, copy)
    for file, there, instead in edits:
        path = os.path.join(copy, file)
        with open(path) as f:
            text = f.read()
        if text.count(there) != 1:
            return name, "cannot be planted: %s has %d times: %s" % (file, text.count(there), there), []
        with open(path, "w") as f:
            f.write(text.replace(there, instead))
    built = subprocess.run(["./run", "build"], cwd=copy, capture_output=True, text=True)
    if built.returncode:
        return name, "cannot be planted: " + built.stderr, []
    out = copy + ".json"
    session = ["1", copy] if ref == "ref1" else ["2", copy, "--before", "ref1"]
    with open(copy + ".txt", "w") as f:
        subprocess.run([sys.executable, "judge.py", *session, "--seed", "1", "--json", out, "--logs", copy + ".logs"], stdout=f, stderr=f)
    if not os.path.exists(out):
        return name, "the judge did not end: see %s.txt" % copy, []
    with open(out) as f:
        said = json.load(f)
        if said["doubted"]:
            return name, "PostgreSQL had no connections left", []
        return name, None, [c for c in said["checks"] if not c["ok"]]


args, jobs = sys.argv[1:], 2
if args[:1] == ["-j"]:
    jobs, args = int(args[1]), args[2:]
for name in args:
    if name not in FAULTS:
        sys.exit("there is no fault %s; there are %s" % (name, " ".join(FAULTS)))
at, began, missed = tempfile.mkdtemp(prefix="faults-"), time.time(), []
print("in", at, flush=True)
subprocess.run(["./run", "build"], cwd="ref1", check=True)
with ThreadPoolExecutor(jobs) as pool:
    for name, why, seen in pool.map(lambda n: judge(n, at), args or FAULTS):
        good = not why and bool(seen) != (name in RIGHT)
        if not good:
            missed.append(name)
        print("%s %s: %s" % (("right  " if name in RIGHT else "noticed") if good else ("WRONG  " if name in RIGHT else "MISSED "), name, FAULTS[name][0]))
        if why:
            print("          " + why)
        seen.sort(key=lambda c: c["seen"][0].startswith("it did not get there"))
        if len(seen) > 5:
            print("          %d checks, among them:" % len(seen))
        for c in seen[:5]:
            print("          %s: %s: %s" % (c["stage"], c["name"], c["seen"][0][:160].replace("\n", " ")))
        sys.stdout.flush()
print("%d copies, %d wrongly judged%s, in %.0f s" % (len(args or FAULTS), len(missed), ": " + " ".join(missed) if missed else "", time.time() - began))
sys.exit(1 if missed else 0)
PYTHON
