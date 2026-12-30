# The data layer

Not decided until it says so here. What was tried first is in the history (`spike`, commit 28d187d); what came of it is in `Lif`.

## The migrations say what the tables are

As in Laravel for PHP: a migration makes a table, and the program's types do not have to look like it. (The first design
took the table from a record of the program. A renamed column was then one dropped and one added, an index or the moving
of rows had no place, and the model had the shape of its table.)

```haskell
migration "2026_12_28_lots" $
  create "lots" $ do
    identity
    foreignId "product_id" "products"
    string "expiry_kind"
    nullable (integer "expiry_days")
    nullable (timestamp "expires_at")
```

A migration is a value, a list of SQL, so it can be shown, and compared with what ran: one that was edited after it ran
is refused. Those that are pending run all or none, and servers that start at once take turns. A migration cannot use a
model, or the schema below, which are today's and not of its day.

## The schema is generated

`lif schema` runs the migrations in a schema of their own inside a transaction, reads Postgres's catalog, undoes it all, and
writes `Schema.hgo`. Any Postgres will do, and what is in it does not matter. `lif check` says whether the file is the one that the
migrations make, for CI.

For each table there is a record over `f` with its columns and their types (`Codes Expr` is a row of expressions), a type of its
own for its id (`CodesId`, which is also the type of a foreign key to it), and its name for a query, `codes`. Nobody writes or
changes it, and the compiler has nothing new: `deriving (Table)` is not needed.

A column that is renamed, dropped or added breaks at compile time each place that has to change.

## A model has the shape the program wants

A query is a monad, and what it takes of each row an Applicative (`Row`), so its columns are known before it runs. It makes any
type: three columns may be one sum, two tables one record, and a table several models. `refine` is for what not every row is.

```haskell
data Expiry = Never | DaysAfterSale Int | On Time

readExpiry l = refine expiryOf ((,,) <$> col l.expiryKind <*> col l.expiryDays <*> col l.expiresAt)

held token = do
  c <- from codes
  l <- from lots
  where_ (c.value .== val token .&& c.lotId .== l.id)
  pure (Held <$> col c.id <*> col c.branch <*> col c.soldAt <*> col c.balance <*> readExpiry l)
```

There and back is written by hand, and a property says that what is saved comes back the same. For a table that is just its
model, the generator can write a plain record and its reader (`ProductsRow`, `readProducts`), if asked.

An insert gives every column, or does not compile. A query names its tables: without that, `c.id` could be of any of them.

## A transaction has no IO in it

`Tx e a` reads, writes and refuses with an `e`, which undoes it all. There is no way to put `IO` in it. So running it
again is always safe, so it runs `serializable`, and again by itself when Postgres asks for it. No program writes a lock.

For that Postgres writes down what each one read, in a room that it takes when it starts, and with a hundred connections it is small: of 1,920
transactions that read thirty rows here and there of eight tables, 32 at once, 1,878 failed with `out of shared memory`, and 1,540 with
`max_pred_locks_per_transaction` at 256 and not 64. So that is one more reason to go again, and all of them end, in 1.3 s, or in 1.0 s with 256: a
server with many reads that are dear wants it so.
What has to happen outside (a mail, a coupon in a shop) is a job, written in the same transaction.

## A transaction takes few trips

What takes long in a small transaction is not what Postgres does: it is to go there and come back, and to write to the disk at
the end. Nobody has to write a program for that (`Lif/Talk.hgo`, `pg/`):

- **A statement goes when its answer is needed.** An `insert`, an `enqueue`, an `update` whose count nobody reads wait for the next one that
  somebody reads, or for the end, and go with it. A line of `do` with no name says that nobody reads it, since `>>` is a method of `Monad`. The first error is told, as if
  each had been waited for.
- **What does not depend on each other goes at once:** `(,) <$> select a <*> select b`, and `traverse` over a list, are one trip.
- **`begin` goes with the first statement, and `commit` with the last,** if what they give is known to be right. The time, once a program has asked for it, comes with `begin`, and so do the
  ids that the same kind of transaction used the last time, so an `insertGet` of an id is not waited for either.
- **One that wrote nothing ends with its last answer,** also if its reader may refuse, as `selectOr` does: there is nothing to undo. So to read an order is one trip and not two, and a server gives 70% more of them.
- **What refuses in Postgres is not waited for.** `updateOr e` divides by zero if it changed nothing, so nothing after it is done, and the end is an error that is told as `e`.
- **`once` does it, and then writes its key.** If the key was there Postgres undoes it all, and the next try begins by looking. Most requests are not asked twice.
- **The bookkeeping of flows and jobs does not wait for the disk:** if Postgres dies at once, what was lost is done again. What a `step` did, and what `outside` gave, do wait.

A purchase of the box office went from ten trips to three.

## What it wrote itself, it reads by its place

To insert an order and then read it by its id is what everybody writes. But in a `serializable` transaction Postgres keeps which page of the index was read to find it: the last one, where everybody
else inserts theirs. So all the purchases of a moment were in each other's way, of whatever event they were: 7000 transactions undone for 6000 orders, and one of a hundred buyers waited half a second. Now the insert leaves in a
setting of the transaction where the row is (its `ctid`), and the read goes there, for which Postgres keeps nothing (`pg/own.go`). If something moved the row, as a trigger, there is nothing in that place, and the transaction is tried again
with the read as it was written. `tries/Own.hgo` tries it: none is undone.

## Those who want the same row go together

When two transactions meet at a row, there is a line for that row for two seconds: who comes to it takes a place, and waits with no connection. It is known by the table and the columns
that are compared with a value, so nobody else waits. And the one that ends its work, if there is somebody next, does not commit: the next goes on in the same transaction behind a
savepoint, and so on, for some milliseconds, four times what a commit takes. The last one commits for all, and only then is each told that it was done. What one refuses or gets wrong is undone alone. If the end fails, none was done and each
is tried again. So a hundred who buy the same thing write to the disk a few times, and not a hundred.

Postgres says at which row two met if both wrote it, and not if one read what the other wrote. Then it is the row that has been in most of those that met lately, **if what they wrote may have changed it**: that row, or another of its table that was found
by other columns, as a new order does with the sum of the orders of an event. Until 2026-12-30 it was any row that they had in common, and a warehouse that all the movements read, to say that there is none, and nobody writes, had them all one by one for as long
as they came: thirty that take 0.1 s took 3 (`tries/LineTest.hgo`). An agent found it.

The lines are of a process. Those of several servers meet in Postgres, and one that has met others six times takes a turn there.

One that lost its connection when the end was already sent does not know if it was done. It says so, unless it had a key of `once` or had only read: those look, and go on. `tries/Line.hgo` has 150 clients
at three rows, where some refuse, fail, leave in the middle or ask twice, and Postgres closes their connection now and then: who was told that it was done is there once, and who was told that not is not. It found two mistakes in this, and the two that were put there on purpose to try it.

## `once`

`once key tx` keeps the answer with what it did. A client that lost the answer asks again and gets the same one.

## What the trial showed (2026-12-27, Postgres 18)

| | |
| --- | --- |
| 200 tills at once on a card for 100 redemptions | 100 pass, 100 are refused, it adds up |
| The same program, `read committed` | 200 pass: twice the card's money |
| 60 requests, a third of the answers lost, asked again, with `once` | 60 redemptions |
| The same without it | 92 redemptions |
| IO in a transaction, a wrong type, a column left out, one that is not there, a NULL not looked at | do not compile |

And of the migrations and the generator, with four tables:

| | |
| --- | --- |
| `lif schema` | 0.04 s, and the database is left as it was |
| Eight `lif migrate` at once on an empty database | each migration runs once |
| A renamed column | four errors, one for each place that used it; the rows are kept |
| A new column that cannot be null | an error at each of the two inserts |
| An old migration edited; a type Hago has not; the second of two migrations wrong | refused; refused by its name; none of the two |
| A mistake planted in the translation of a model | found by the property, in two tries |

Not tried: how fast it is with many tables and many conflicts, outer joins and aggregates, a process killed in the middle of a
transaction. What is known to be missing: only five types of column; a migration that works with no rows and fails with
those there are is only seen when it runs; what cannot be in a transaction (`create index concurrently`); an update does not
check that a model's translation was used.

## Work on everything is a job for each

A transaction that reads what everybody writes is undone by any of them. `tries/Money.hgo` found it: one that looked for the payments
to take as received, of all the merchants, met those who were selling two hundred times, and gave up. So what is planned for a day only
writes a job for each merchant and each payout, with the hour it was planned for, and each job is a small transaction.

A job of `doing` is done and crossed out in one transaction: once. One of `telling` goes outside, and is done once at least, with the
same number each time.

## A key belongs to what is done, and not to the try

`once` is worth what its key is. The portal made one for each request: a till that lost the answer of a partial redemption, and pressed
again, would have redeemed twice. The key is made when the person starts, by chance, and is forgotten when an answer comes.

## What the example showed (2026-12-28)

| | |
| --- | --- |
| `tries/Money.hgo`: 12 merchants at once, 1200 sales, periods closed, invoices, payments, rejections and changes of commission in any order | every sum is right after each, and what was agreed does not change |
| The same with a mistake planted (a due that a rejection forgets, a commission that is not made again, a day less of waiting) | the three are found |
| `tries/Till.hgo`, `tries/Web.hgo` | 25 and 33 checks pass |
| `tries/portal.cjs`: eleven people at once, one with a network that loses an answer | eleven pass |
| The worker away for two days | what was planned is done, and nothing twice |

What it found wrong, in what was thought finished: a right password counted against the limit of wrong ones; a file that said it was a
PDF and was not; two purchases with one reference, made of the clock; a chart that failed because Postgres takes two equal parameters for
different ones; and several mistakes of Hago's compiler, corrected there.

What is known to be missing: the page weighs 3.1 MB, compressed, the first time (2 MB built by TinyGo 0.45, `vef web -tinygo`, and `tries/portal.cjs` goes well with it too); nobody has measured it with many merchants.

## `Flow`

What takes long is written from beginning to end, and goes on after a crash. Each result is saved, and who goes on runs the function again with those there are. That asks of the function to do always the same with the same results,
which others leave to discipline (no clock, no network, nothing random): here it has no way to do otherwise, since `Flow` has no IO but in `outside`, whose result is saved.

- **A flow is a job** of the queue, one at a time, so it has what jobs have: many workers, and those of a process that dies pass to the others at once. While it waits it is a row, with the hour at which it wakes.
- **`step` is done once** since its result is saved in its transaction. Two that go on with the same flow, one of them thought dead, cannot both save a step: each looks if the job is still its own.
- **Its time is that of its results,** and not of when somebody came to do it: `within 600` counts from when the step before was saved, or from its start. A server that was away for ten minutes does not give ten more.
- **What was told wins over the time that ended,** if nobody had looked yet: who told it was answered that it was.
- **One that begins by waiting is written so by who starts it.** Most do, as an order that waits for its payment. To take its job, read it, write that it waits and let it go was half of what an order cost to the box
  office. With no IO in it, a flow can be looked at up to where it waits without doing any of it, so `start` writes its first `within` and what it awaits, in its own statement. It is `work` that knows the function of a flow,
  so where nobody does them in the program that starts it, it is a job as before. `beginsWaiting` compares both, in nine ways to begin.
- **Líf's own transactions in it are not serializable:** they lock the job. As serializable they met those of the program for nothing: a hundred buyers at once got 89 orders in a second, and now 534.

| | |
| --- | --- |
| `examples/boxoffice`, whose orders are flows, in the hands of `bench/agents/judge.py` | the 177 checks pass, with four seeds |
| `tries/FlowTest.hgo`: who does it is killed at each step | 18 tests pass; 14 mistakes planted, when they were 15, in `Flow` and in the queue are all noticed |
| `tries/away.sh`: the database away for two seconds, with 60 flows and 500 jobs | each step and each job is done once, and none is left |

| 3000 orders of one event whose time ends in the same moment, each a transaction that writes the event's row | 2.6 s until the last, with 20 connections |

- **Who does jobs is each `work`, and not the process.** One that lost the database for a moment lets go of what it does not know that it took; with one number for the process, two `work` took
  each other's for lost. An agent that read the code found it. What stops lets go of its jobs too, though its program goes on.

A flow that waits for others starts them in a step, and each does `tell` to it. Not there: one that goes round for ever, since each time that it wakes it
reads all its results: some 8 ms for each thousand.

## Parts of a flow at the same time (2026-12-29)

`both`, `forEach` and `firstOf` are the whole of it. `<*>` goes on being one after the other: flows that are waiting in a database count on it.

- **It is one job still, and not one for each part.** All the parts run in the process that has it, each in a thread; when none can go on, the job is let go until the first of what they wait for. So who waits takes no
  memory, and there is no parent to tell nor child to be lost. In exchange a flow is in one process at a time, and what one part is told while another is outside is heeded when that call ends: a part looks, before it begins a step, whether
  another may go on, and then they all stop and the flow is taken again. When the job is let go, what was told in between is looked for with the job locked, as `tell` locks it: without that it was lost.
- **Each part has its own places.** A row says its part, `3.1` for the first of step 3, and the order among those of the same part is what a flow of one part had. The step of a `both` is a row too, with how many parts there are, written before they begin:
  a program that has something else there, or a list of another length, stops, and does not do again what was done.
- **A key says the part:** `order-7.1f0c9a3b:3.1/charge`, and `order-7.1f0c9a3b/charge` is still that of the flow itself. No name that somebody gives to a step makes two equal.
- **A signal that two parts wait for stops the flow.** Which of them had it would be by chance. It is seen when both have asked for it, now or in an earlier run, so a test that goes through there finds it.
- **What is decided is saved.** Which was the first, and that a `within` ended with parts in it, is written when all have stopped. Otherwise what is told later would change it, and the parts that were left would go on when the flow is read again.
- **Nothing is cut in the middle.** The other part of `firstOf` ends what it was doing, since a call that is cut may have been done. If both ended, it is the left one.
- **The time** of a `within` in a part counts from what was before the `both`; after it, from the last part to end.
- **How long it waits to try again** is counted for the flow and not for each part: when one goes on, what failed in another begins again with one second. So it waits less than it would alone, and never more.
- **One transaction at a time,** since each locks the job: what goes at once is what is outside, and at most sixteen of it. They take turns, in a channel: with an `MVar`, which gives none, a part of quick steps did all of them before the other had looked at what it was told.

| | |
| --- | --- |
| `tries/PartsTest.hgo`: who does it is killed at each step, with all its parts | 18 tests pass. Of twenty planted mistakes three went unseen the first time, and have a test now |
| A database that the version of before left, with its own program, and this one going on with it | the same calls, keys and results as if that version had gone on |
| A thousand flows of three steps; to read two thousand steps, with none at the same time | as before: 0.2 s, and 10 ms |
| `forEach` over a thousand, with a call of 20 ms in each | 1.3 s, of which 1.25 are the calls, sixteen at a time |
| A thousand parts that called and now wait; to read them each time that it wakes | 1.1 s, and 0.15 s |

## Signing in with an account of elsewhere (2026-12-29)

`Lif.OpenId` is the code flow of OpenID Connect with PKCE, as two functions: one that sends who asks to the provider, and one for the route where they come back.

- **The cryptography is not ours.** The signature, the keys and their rotation, the issuer, the audience and the time are checked by `go-oidc`, and the exchange is of `golang.org/x/oauth2`. Written here are what they leave to who calls them (the
  nonce, that there is a subject, `azp` and a token for several audiences) and the limits: https but in the same machine, ten seconds, a megabyte, no redirects.
- **State, nonce and PKCE are not options,** since who forgets one would not know. What is kept is a row for ten minutes, that who comes back deletes: it is good once. It has hashes of the state and of a cookie, so it is of no use to who reads the
  table, and an address that somebody else is made to open does nothing without the cookie of who left.
- **Who it is, is the issuer and the subject.** To find an account by its email lets in who has that address today, or who made an account with it before its owner came. So the module does not do it, gives no email that the provider does not say is
  theirs, and says `Unknown`: the application chooses between making an account and saying how to link one.
- **To link is for who is in,** and what is linked does not pass to another account by asking for it from there: that is `Taken`.
- **Where they go after is a path of this site,** or the first page. It is kept here, and does not go through the provider.
- **Why it failed is for the log.** Who asks only knows that it did.
- **No token is kept.** It is to know who somebody is, not to ask the provider for their calendar: that is another thing, with secrets to keep and renew.

| | |
| --- | --- |
| `tries/OpenIdTest.hgo`, against `oidc/pretend`, a provider of our own that shares no code with what checks it | 8 tests pass. Sixteen things that it may say wrong let nobody in, though their account is known. Of twenty-one planted mistakes one went unseen the first time, an answer of one provider taken for that of another, and has a test now |
| `go test ./oidc` | the keys are asked for again when one signs that was not there, and not for each token; what is redirected, too large or without https is refused |

It was not tried with the real Google, for which one needs an account of theirs: what is known of it is what its pages say. Not there: to sign out at the provider too, and to be told by it that somebody did.

In the example it is for those who work in the platform, and only if it is configured. Nobody is found by their email, though it is the same: each links theirs from "Equipo", being in, and who is taken out of the team loses it.

## The work in the background, seen (2026-12-28)

`Lif.Watch` and `Lif.Alarm` read what `Lif.Queue`, `Lif.Flow`, `Lif.Schedule` and `Lif.Mail` write as they go. There is no other store and no process that collects: what is shown is what there is in the tables.

- **A job begins when it is written.** Who does jobs listens (`LISTEN`), and still looks: 10, 40 and 150 ms after it found none, and then each second. One due later wakes them at its time.
- **Not every job tells.** Postgres keeps the commits of all those that `NOTIFY` in a line, one after another, each with its write to the disk. Forty clients that inserted a row each made 6197 transactions in a second, 293 if each
  notified, and 7520 if only the one that got a lock, `pg_try_advisory_xact_lock`, did. So that is done: of many that write jobs of a queue at the same time, one tells, and the looks find what the others wrote.
- **What was done is counted in memory,** and each `work` writes it once in a second, in one statement. All are counted, by minute and queue; of those that ended well, 500 in a second are kept one by one. Who is killed loses the
  last second of it. What failed is not in that: it stays in `lif_jobs`.
- **Who is there** holds a lock of its session, so who dies is gone when its connection is, with no heart to beat and no time to wait for.
- **`paced` keeps the last hours at which one began,** in the row of its queue, and takes each job with its turn: in no second there are more than those said, also between two. `atOnce` counts those in hand with that row locked.
- **`enqueueOnce` holds the job it finds** until its transaction ends, so that it does not begin without seeing what was written.
- **The page is written by the server,** in a type where a text cannot be HTML. What changes something is a `POST` that the browser says is of the same site (`Sec-Fetch-Site`, and `Origin` if it does not say). It says no scripts or styles but its own.
  It asks for itself again every three seconds, unless somebody is writing in it or about to forget something.

| | Before | Now |
| --- | --- | --- |
| From the commit to the start of a job, with nothing else to do | half in 94 and 109 ms, nine of ten in 187 | half in 2.8 and 2.9 ms, nine of ten in 4 |
| The same with ten clients writing jobs | half in 87 and 109 ms, nine of ten in 192 | half in 3.5 and 6 ms, nine of ten in 11 |
| Transactions in a second of a `work` with nothing to do, however many its workers | 6 | 4 |
| Empty jobs done in a second, 64 at once, the middle of ten | 7100 and 5300 | 5500 and 5600 |
| Jobs written in a second by 20 clients, one in each transaction, while they are done | 69,000 and 6900 | 29,000 and 27,000 |

Before is the same engine without this. Two rounds of each, in turns, on a machine that others were using a lot, with `fsync` off: the jobs done in a second were fewer in one round and more in the other, and to write them as fast as one can costs more, which is what telling takes.
Counting what was done costs nothing that could be seen: `tries/Queue.hgo` with 30,000 jobs took 6.2 to 9.1 s of Postgres's processor, and 5.6 to 10.7 s with the counting taken out.

With a million jobs waiting, the first page is made in 0.1 s and the list of jobs in 0.3 s: Postgres read the whole table, in 2.5 s, until it was told not to.

`tries/QueueTest.hgo` and `tries/WatchTest.hgo` are 37 tests. Of the fourteen mistakes planted in the queue, the page and the alarms, four went unseen the first time: three have a test now, and the fourth, to look
only each second, is seen by measuring and not by a test. To measure again after a change found another, that
no test had: `greatest(10, null)` is 10, so workers with nothing to do looked a hundred times in a second. `bench/agents/judge.py` passes its 177 checks with this queue.

Not there: the steps of a flow that ended, which go with it; `enqueue` does not say the number of the job.

## A request is said once (2026-12-28)

The API of the example had each request written twice, once to do it and once to tell it, until it was made a value that does both. `Lif.Endpoint` is that value, for any application.

- **What it takes is an applicative,** as what a query reads is: `Takes a` has the inputs, to be told, and the function that reads them. It is not a monad, since then what is read later could depend on what was read
  before, and nobody could say what the request takes without asking it. It is also why all that is wrong is said at once.
- **The schema is not derived from a type.** `email :: String` says nothing of its limits nor of what it is for, and an annotation on each field would be a language inside the language. The type of the program stays as the program wants it.
- **The answer is told by an example,** which has the type of what is given: it cannot have another shape. What an example cannot tell is what a `null` may be, and that a list with nothing in it has something.
- **What is wrong is a value,** `Wrong`, and not a text: an application with three languages, or with a shape for its errors that was agreed before, writes them itself. The box office does.
- **In an address all is a text,** and a number there is one; in a body `"1"` is not `1`. The first version took it, and the test of what was agreed for the box office found it.
- **What the types do not see** is in `mistakes`, for a test: an `{id}` that nobody takes is one.
- **The page is of the server,** as those of `Lif.Watch`, with nothing from elsewhere. It has no form to try a request, but the `curl` to copy: whoever wants more gives `openapi.json` to the tool that they use.
- **The example is on it since 2026-12-29,** with its 51 requests, three languages, keys that only read, five roles, a limit for each person and a shape for its errors that is not Líf's. It lacked five things, which `Lif.Endpoint` has now: a text of the
  application that is said in the language of who asks, `null` told apart from what was not sent, something more in a problem, a header in all that is answered, and a file. What is its own stays with it: who may ask each one, and the page, which is in Spanish.

## What changes reaches who looks at it (2026-12-29)

`Lif.Live` tells the browsers that something changed, over `LISTEN` and `NOTIFY`, with server-sent events.

- **What is told is a row of `lif_changes`,** written in the transaction that changes it, so it is told if and only if that commits. `NOTIFY` only says that it is time to look, and one of many transactions says it, as in the queue. A notification
  that carried what changed would have to go in each one, and those are ended one by one.
- **None is missed for being slow.** Rows are not found by a number that grows, since the transaction with the lower number may end later. Each has its transaction's, `pg_current_xact_id()`, and who listens reads those that it sees now and were not
  in the snapshot of the last time (`pg_visible_in_snapshot`). A row is taken away when a snapshot of a minute ago had it, which who listens did look at: one that has not looked for half a minute says that all changed.
- **What goes to the browser is the state, and not the change.** There is no number of the last event to come back with, nor a history to keep for who does. It costs a read for each one who looks, at most five times in a second, which are of
  the database: with a crowd on one thing it is `followingRemembered`, of `Lif.Cache`, which reads it once in each process. In exchange who may read it is asked each time, in the same transaction.
- **While nobody listens, all is taken as changed.** When the connection is lost and when it is there again every follower reads once more, so nothing depends on what was told in between.
- **In the same process** it does not go through the database: who changed it rings when its transaction ends.
- **What a `Topic a` carries** is an `a` for who tells and for who follows. It says which one, in the text of its JSON.

| Transactions in a second, 40 clients that insert a row each, with a disk that is waited for; the middle of five rounds in turns, and the least and the most | |
| --- | --- |
| nothing told | 5209 (5164 to 13,215) |
| `pg_notify` in each | 430 (311 to 860) |
| `changed`, all of the same thing | 5305 (4531 to 13,147) |
| `changed`, each of its own | 5212 (4016 to 10,604) |

The machine was in use, hence the distance; in each round, those that notify are the few hundred. From the commit to being heard in another process, half in 0.3 ms and nine of ten in 1.3 ms with nothing else going on, and 1.5 and 4.6 ms with ten clients
that change other things.

In the example a merchant's sales, their first page and the counter's go on by themselves. It is one topic, `moved`, for all that counts in them: that a card of another product was sold makes these pages read again for nothing, and one topic for each
thing would be one to forget in the next screen.

### With many who look (2026-12-29)

`bench/live` has so many readers of streams look at counters that change, half in each of two servers of one database, and says how late is what each sees and whether all end with what there is. The readers, the servers and the
Postgres (`fsync` off) are in one machine, which was in use.

| Two servers | Processors, both | Memory, each | Late, half and 99 of 100 |
| --- | --- | --- | --- |
| 1000 look at 200 counters, 100 changes in a second | 0.13 | 57 MB | 0.3 ms, 0.9 ms |
| the same, with nginx in front | 0.13 | 50 MB | 0.7 ms, 11 ms |
| 4000 look at one, 20 changes in a second, `following` | 1.25 | 194 MB | 177 ms, 204 ms |
| the same, `followingRemembered` | 0.53 | 155 MB | 177 ms, 205 ms |

The 200 ms are the five times in a second that one is told at most. `followingRemembered` also takes from the database a read for each one at each time, some 20,000 in a second here.

**With one of the two servers killed** (`kill -9`) in the middle and back after two seconds, and nginx in front with nothing set but the two addresses and `proxy_connect_timeout`: the 500 who were on it had it again after 0.3 s, and 0.5 s at the most, on the other one; none of the 900 changes failed;
and all of the thousand ended with what there is. Most of that is the wait of the trial's reader, 0.1 to 0.5 s: the `EventSource` of a browser waits some seconds before it asks again. Without a proxy, those whose server was killed wait until it is back.

What this does not say: nothing of a network that is slow or loses things, of more than two servers, of more than some seconds, nor of real browsers, which were tried a few at a time.

Not there: what is sent is all the state, and not what is different; and a WebSocket, since what the browser says goes in its requests.

## What is dear is kept in memory (2026-12-29)

`Lif.Cache` keeps values in the memory of each process, and forgets them by what `Lif.Live` hears.

- **In memory, and not in a row.** Postgres is there anyway, and a row would be one for all the servers. But a row is a trip and JSON to be read, and it would be written at each change and swept; and what `Lif.Live` tells was already there to forget by.

| The numbers of a merchant, in a second, and the middle of five; `fsync` off | asked by one | by 32 at once |
| --- | --- | --- |
| kept in memory | 2,700,000 | 1,860,000 |
| kept in a row, as JSON of 2.4 KB | 9,600 | 78,500 |
| made, of 279 sales | 164, 6 ms each | |
| made, of 100,000 sales | 1.2, 830 ms each | |

A thousand who ask at once with nothing kept are answered in 9 ms with the few sales, and in one second with the many: it is made once. Without it, 32 at once that made it of the few had an `out of shared memory` from Postgres, which keeps a lock for what each
serializable transaction reads.

- **The types say what is in it.** A cache is a value made once, with the type of its keys and of what it keeps, and there is no table of texts from which something could be read as another type, nor a version to change when that type does: a
  new program begins with nothing.
- **It is not a second truth.** What it depends on is a list of the topics that transactions already tell, so there is nothing to call to forget it, nor something to forget to call that is not also a page left with something old.
- **It listens before it reads,** so what changes in the middle rings, and what was read is given to those who waited and not kept. Who asks after a change that ended never gets what was read before it: if that is still being made, they wait
  for the next, which is one for all. While nobody hears (the connection was lost, or is not there yet) nothing is kept.
- **It is made in a thread of its own,** and who asked first may leave: the others still wait for it.
- **Each process makes its own,** once for each change. With ten servers that is ten times, which is still not once for each request.

In the example they are the numbers of a merchant, a dozen queries over all that it sold. `numbers` took the seat of who asks, and now takes what it depends on, `Whose`, which is also the key: the type says that they are the same for whoever may see them.

Not there: to keep it when the process ends, a size in bytes, and to give the old one while the new one is made.

## Two who did not know it wrote an application each (2026-12-30)

Two agents were given a task and the guide, and nothing else: appointments that are held, paid, reminded and given back, and expenses that two people approve, paid by a bank. Both chose a `Flow` by themselves, had it right in some fifteen
minutes, and then killed their servers 83 and 130 times: 3,759 appointments and 276 transfers were as the bank said, none twice and none lost. What they stumbled on was changed:

- **A key says which database too.** `outside` gave `order-7/charge`. A database that is made again, or brought back from a copy, or a second one that asks the same bank, gives the same ids: the bank would take a new charge for one that it had
  done, answer that it did, and nobody would be charged. Both saw it, by reading the source. Now a flow has eight characters by chance, written when it starts, and a job the moment when it was written. A flow that began before that goes on with the
  key that it had. While old and new programs run together, one that a new program starts and an old one goes on with has the old key, and if it changes hands in the middle of an `outside`, both: so do not leave the two together for long.
- **`telling` gives the key** and not the number of the job, which had the same fault.
- **To ask another service was the same ten lines in both,** and in the example: `Lif.Ask`. A 4xx is an answer, `Wont`: one of the two would have asked again for ever for what the bank would always refuse.
- **So was the bank of their tests:** `withService`, in `Lif.Test`, does each thing once for each key, and fails before or after it.
- **The values of `sql` are `Raw`.** They were a `String` with a sign before it, and whoever wrote `S.length` or `== "7"` of one was wrong, and it compiled.
- **An endpoint can be a stream,** `givingLive`, and says **who may** before it reads what was sent.
- **What is tried again is not said by a test that kills in each place:** eighty lines hid the one that mattered.

A third one, the same day, was given something unlike any example: the stock of several warehouses, with sheets of 50,000 rows, streams, closings at 23:00 of each zone and shops that are told how much there is. It took 43 minutes, and four trials with 92 `kill -9`
in all, also in the middle of the sheets: what there was agreed with what each client had been told, and the shops with it, for 50,001 products. A sheet of 50,000 rows took some 9 to 13 seconds. What it found:

- **A line at a row that nobody writes,** told above in its place.
- **Of each, one at a time,** is `oneOfEach`: it had to be written by hand with three columns. Who takes such jobs has the row of the queue meanwhile, as with `atOnce`, and passes over one whose key is being done, or is due before it.
- **A file that is sent** had no word: `aFile`. Nor an address that gives JSON or a file: `giving`.
- **What is kept for ever is said, and there is a way to forget it.** It is not done alone: a key of `once` that is forgotten is a request that would be done again, and how long that may be is of the application.
- **What will be tried again** is written to the log once in a minute for each queue, with how many were not said. A service that failed one time in three wrote 27,000 lines.

## In production (2026-12-30)

The example was put as one would have it: an image, two servers behind a proxy (Caddy), a worker, a Postgres and its copies, in
`examples/giftcards/deploy`. It was made first with nothing new in Líf, and measured, with `tries/People.hgo`: thirty people who buy cards and spend them by
parts, ask again with the same reference when there is no answer, and compare at the end what each card has with what they remember.

| Going to another version, with people buying | lost, of some 7,400 to 11,800 requests | the longest until its answer |
| --- | --- | --- |
| three times, and the servers die at SIGTERM | 12 | 6.6 s |
| four times, and they end what they had | 4 | 5.3 s |
| five times, with `stopDelay` and `ready` | 0 | 0.25 s |

None was charged twice in any of them, and no card was wrong: what was lost is an answer. The two of the middle were left because the proxy sent something by a connection that was being closed, and a POST cannot be sent
again without knowing. That is why who leaves has to say so before it does. The seconds of the longest were of the names of containers, that are not known while they are made again: `deploy` has them by number.

- **`migrate` while others work** made all who came after it wait for whoever was reading the table: 3.7 s behind a query of four. Now it waits for one second, lets them go on, and tries again.
- **What can happen to it, 17 times in four minutes** (a new version, a server, the worker or Postgres killed, Postgres begun again or frozen for twenty seconds, the proxy begun again): 3,352 cards and 16,741 requests, 28 asked for again, none
  wrong. In another try Postgres was left frozen for four minutes, by mistake: all went on by themselves when it came back.
- **The copies were used,** which is the only way to know that they are: all the balances were set to zero and the database was taken back to the second before, in 15 s; and its disk was deleted, and it came back whole in 5 s. The first time
  it did so with nobody at the door, since the proxy had not been begun: that would have been found on the worst day.

## Telling people is a recipe

It was to be a module, `Lif.Notify`, and it was left with nothing in it. What it would need to know is the table of the people, how each one chose to be told, in which language they read and in what place: all of it the application's. What is left is
an `insert`, a `mail` and a `changed`, which already go in the transaction of what caused them, by the queue, and to the page that is open. AGENTS.md has it in ten lines.

In the example `tell` was what sent a mail to those of a role. Its twenty uses did not change: now each one is also in the portal, unread until they read it, in the language that they have then, and by mail if they did not say no. Who has no portal any
more, as their account was closed, gets it by mail always.

## The example: a platform of gift cards

Stores sell gift cards, vouchers and discounts through channels, and redeem them at the counter.

1. **Counter.** Products, lots, codes; validate, verify the document, confirm; the API with its keys, scopes, limit and errors.
2. **Lots.** Extend, shorten, replace, annul; reserve and sell; alerts of stock; import and export of sheets.
3. **Money.** Commission kept at the sale; payouts by period, currency and kind; invoices, reopening, receipt after ten working days.
4. **Outside.** Channels, coupons in a shop with their webhooks, mail, files.
5. **Portal.** Sign-up and approval, five roles and their branches, metrics, in Vef. In Spanish, English and Portuguese.
