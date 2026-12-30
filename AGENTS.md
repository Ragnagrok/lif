# Líf, for who writes a server with it

Líf is a backend framework for [Hago](https://github.com/Ragnagrok/hago/blob/main/AGENTS.md), whose page is to be read first: Hago looks
like Haskell and is strict. This one says all that a server needs of Líf, with every name; `hago api Lif.Sql` lists the rest.
`go run github.com/Ragnagrok/lif/cmd/lif@latest new DIR` writes an application to begin with, that of [template](template): tables, transactions, an API over HTTP, a job and tests.
[examples/boxoffice](examples/boxoffice) is a whole one, small: what is held for ten minutes, paid, cancelled and given back, with a bank and mails that fail. Read it before one of that kind.

## The commands

```sh
hago run Lif.hgo schema               # after changing Migrations.hgo: writes Schema.hgo. DATABASE_URL is any Postgres, left as it was
hago verify                           # after each change: lays out, checks every file and runs the tests, which use DATABASE_URL too
hago build Server.hgo -o bin/server   # the program. Not hago verify -o: there are two, this and Lif.hgo, the commands
```

## Tables

`Migrations.hgo` is a list of migrations, each a value; `migrate db migrations` runs those that had not run, all or none, and two servers
that start at once take turns. One that has run is never changed: another is written, also to move what is in the rows.

```haskell
migrations =
  [ migration "2027_01_01_shop" $ do
      create "items" $ do
        identity                          -- the column id
        string "name"
        money "price"                     -- exact, Lif.Money; integer is good for cents
        integer "stock"
        unique ["name"]
      create "orders" $ do
        identity
        foreignId "item_id" "items"       -- the table it points to is made before
        integer "quantity"
        oneOfThese "status" [Placed, Paid]   -- the constructors of a type, that have no fields. When there is one more:
        nullable (timestamp "paid_at")
        check "not_empty" "quantity > 0"
      index "orders" ["item_id", "status"]
  , migration "2027_02_01_notes" $ do
      add "orders" (nullable (string "note"))
      statement "update orders set note = 'old' where paid_at is null"   -- any SQL
      statement "alter table orders alter note set not null"
      nowOneOf "orders" "status" [Placed, Paid, Cancelled]               -- and above it goes on saying the two there were
  ]
```

There are also `boolean`, `json`, `renameColumn table old new` and `dropColumn table name`. `lif schema` makes of them, in `Schema.hgo`, a type for each
table (`Orders`), its name for a query (`orders`) and a type for its id (`OrdersId`, a newtype of `Int`). A column `item_id` is the field `itemId`.
`Schema.hgo` is not written by hand. A model of the program is a type of its own, with the shape that the program wants.

## Queries

`Tx e a` is a transaction that gives an `a` or refuses with an `e`, which undoes it all.

```haskell
sell :: Int -> Int -> Tx Problem Order
sell item quantity = do
  (name, stock) <- selectOr NoSuchItem $ do          -- the first row, or a refusal; selectOne gives a Maybe, select a list
    i <- from items
    where_ (i.id .== val (ItemsId item))
    pure ((,) <$> col i.name <*> col i.stock)        -- what is read of a row: an Applicative
  sold <- fromMaybe 0 <$> selectOne (do
    o <- from orders
    where_ (o.itemId .== val (ItemsId item) .&& o.status ./= tag Cancelled)
    pure (col (sumOf o.quantity)))
  refuseWhen (sold + quantity > stock) SoldOut       -- or: when (...) (refuse SoldOut)
  OrdersId n <- insertGet (Orders {id = fresh, itemId = val (ItemsId item), quantity = val quantity, status = tag Placed, paidAt = val Nothing, note = val ""})
    (\o -> col o.id)
  pure (Order {id = n, name, quantity})
```

- **Write no lock.** A transaction is serializable: it runs as if it were alone, and runs again by itself when it was not. What is read
  and then decided, as above, is right with a thousand at once and with several servers. `transaction db tx :: IO (Either e a)`; `always db tx` is for one that
  refuses nothing.
- **If the database goes away** (it starts again, or has no connections left) a transaction waits some seconds for it and begins again, so nobody is told. Only one that was lost
  while it ended fails, since it may have been done.
- **There is no IO in it,** since it may run again. The time is `moment`, the same all through a transaction. What is random is made before and
  given to it. What happens outside is a job.
- **A transaction that touches few rows is fast.** One that reads what everybody writes meets them all: give the query a `where_` that an `index` has,
  and keep in the row what is asked for at every moment (as how many are left) if hundreds write to it at once.
- **A crowd that writes one row goes together, and nothing is to be done about it:** they wait in a line, and are written to the disk many at once. `loosely db tx` is a read committed transaction, where what is read
  has to be locked by hand (`select ... for update`) before it is decided with: it is not needed for that.
- **What does not depend on each other goes in one trip** if it is said together: `(a, b) <- (,) <$> selectOr NotFound qa <*> select qb`, `traverse` for a list. What gives nothing that is read (`insert`, `enqueue`,
  `_ <- update ...`) is not waited for. So do not join by hand, or write a statement that does it all, to save trips.
- **What there may be none left of** is `updateOr SoldOut events (\e -> [e.free .= e.free .- val n]) (\e -> e.id .== val i .&& e.free .>= val n)`: it refuses if it changed nothing.
- **Expressions:** `val x` is a value and `tag Placed` a constructor; `.==`, `./=`, `.<`, `.<=`, `.>`, `.>=`, `.&&`, `.||`, `not_`, `.+`, `.-`, `isNull`,
  `isThere`, `orElse e other` (coalesce), `oneOf e [a, b]` (`Lif.Endpoint` has another `oneOf`: hide one in a module with both), `lower`, `contains e "text"`. A column that may be null is an `Expr (Maybe a)`: compare it with `some e`, or
  with `val (Just x)`.
- **Rows:** `col e` reads one, `tagged o.status` what `tag` wrote (the type derives `Read`, `Show`), `refine :: (a -> Maybe b) -> Row a -> Row b` makes of it what not every row is.
- **A query:** `from`, `where_`, `whenJust_ m (\x -> condition)`, `ascending e`, `descending e`, `page size skip`, `groupBy_ e`, with `countAll`, `countOf e`, `sumOf e` (of an `Int`), `totalOf e` (of `Money`),
  `latest e`, `earliest e` and `only aggregate condition`. Two `from` are a join, whose condition goes in `where_`. `j <- leftJoin items (\i -> i.id .== o.itemId)` is read with `joined j (\i -> col i.name)`, a
  `Maybe`. `exists (do { ... })` and `sub (do { ... pure countAll })` are a query inside another, and give an expression: `n <- sub (...)`.
- **An id says which row it is, and not which came first:** some are asked for ahead of time, and lost if the process dies, so there are gaps, and of two rows of the same second the later may have the smaller. What is "the latest" is so by a column of time.
- **To change:** `insert row`, `insertAll rows`, `insertGet row (\r -> col r.id)`; `update orders (\o -> [o.status .= tag Paid, o.paidAt .= val (Just now)]) (\o -> o.id .== val n)` and
  `delete orders (\o -> ...)` give how many rows they changed. `Data.Json` has a `.=` too: hide one of them (`import Lif.Sql hiding ((.=))`).
- **What has no word here** is `sql [T "select ... where id = ", P (put n)] :: Tx e [[Raw]]`. A `Raw` is a value as Postgres wrote it, or NULL, and `get :: Raw -> Maybe a` reads it: `[[n, at]] | Just n' <- get n -> ...`; one that may be null, as a `Maybe` inside: `get at :: Maybe (Maybe Time)`.
- **A `unique` that another transaction got to first** makes this one run again, and then the query that looks first finds the row: say it with a `refuse` there, and it is never a 500.
- **`attempt tx`** gives an `Either` and goes on; **`refusing f tx`** changes what it refuses with.

## An API

A request is said once, with `Lif.Endpoint`: what it takes, one of what it gives, and what it does. From that it is read, answered and described.

```haskell
api :: DB -> [Route]
api db = serving shop (requests db) ++ reference shop (requests db)       -- reference: GET /api/docs, a page, and GET /api/openapi.json
  where shop = (apiOf "Shop" (whoAsks db) refused) {at = "/api", bearer = True, about = "What is said above all."}

whoAsks :: DB -> Request -> IO (Either Lif.Endpoint.Problem Person)       -- if anyone may: \_ -> pure (Right ())

refused :: Problem -> Lif.Endpoint.Problem                                -- each refusal of a Tx
refused = \case
  NoSuchItem -> problem 404 "no_such_item" "There is no such item."       -- the status, a code for a program, a text for a person
  SoldOut -> problem 409 "sold_out" "There are not so many left."

requests :: DB -> [Endpoint Person Problem]
requests db =
  [ (endpoint "POST /orders" "Place an order"
      (New <$> inBody "item" (int 1 maxBound) "Its number"
           <*> inBody "quantity" (int 1 100) "How many"
           <*> ifGiven (inBody "note" (text 200) "For who packs it"))     -- a Maybe
      (Order {id = 7, name = "bread", quantity = 2})                      -- the example, of the same type as what is given
      (\who new -> transaction db (place who new))) {status = 201, tag = "Orders", about = "More, if it is needed."}
  , endpoint "GET /orders/{id}" "See an order" (inPath "id" (int 1 maxBound) "Its number") example (\who n -> transaction db (order who n))
  ]
```

- **Where:** `inPath`, `inQuery`, `inHeader`, `inBody`. **What:** `text most`, `anyText most` (also an empty one), `int least most`, `bool`, `money`, `day`, `instant`, `email`,
  `oneOf [("open", Open)]`, `listOf most value`, `group (Line <$> inBody ...)` for an object inside, `json most`; and of one's own, `fmap ItemsId (int 1 maxBound)`, and
  `where' (Because (say "It has a space.")) ok (text 20)`, with `say` of `Lif.Words`. `like "SKU-1" (text 20)` changes the example.
- **To change something:** `ifChanged (inBody "cap" money "The most")` is Nothing if it was not sent, and `Just Nothing` if it is `null`, which takes away what there was; `ifGiven` takes both for Nothing, and in an address or a header an empty one too: `?q=` is as if it were not there.
- **What is wrong** is answered with 422 and all of it at once, by field; with 404 if it is the address; and a handler that fails, with 500, its reason only to the log. It is `{"status", "code", "title", "errors"}`, as RFC 9457 has it;
  `written = Just (\request problem -> ...)` in the `Api` gives it another shape or, since each `Wrong` is a value, another language.
- **A file that is sent** is `aFile "sheet" "What was counted" :: Takes File`: the body, or the file with that name in a form. `f.content` is its bytes, for `rowsOf` of `Lif.Sheet`; keep it in a row (`bytea` has no word: a `text`, or its rows) and let jobs do it by parts, each of which
  enqueues the next in its transaction. A body has ten megabytes at most, unless `serveWith (defaultSettings {maxBody = ...})` says another thing.
- **`mistakes (requests db) === []`** is a test to have: it finds an `{id}` that nobody takes, a request that is there twice and an example that would be refused.
- **More to say:** `(problem 429 "wait" "Too many.") {more = ["seconds" .= n]}` adds a member to what is answered, and `adding = \who response -> ...` in the `Api`, a header to all that is answered to who is known.
- `status = 204` answers nothing. `givingFile pattern title takes (File {name = "all.csv", kind = "text/csv", content}) act` gives a file. `givingLive "GET /events/{id}/live" title takes example (\who n -> pure (Right (following db [about sold n] (left n))))`
  gives a stream (see Live), with its place in the reference. A page is a `route` of Hago's, beside these.
  `giving pattern title takes` with `(Data (toJson example))`, whose function gives a `Data json` or a `Download file`, is for an address that gives the one or the other (`?as=xlsx`).
- **Who may, by what they are,** is `(endpoint ...) {may = \who -> if who.role == Manager then Nothing else Just NotYours}`: it is asked before what they sent is read, so who may not is refused with that and not with a 422. What depends on the row is a `refuse` in the transaction.

## Once

`once other key request action` is `action` for the first request with that key, and what that one gave for those that come later, also when they come at the same time.
With another request it refuses with `other`. Nothing else is needed for two that come at once. The answer is kept, so give one that does not change, as an id, and read the rest again. It is kept for ever: `forgetKeys db 90`, in `IO`, takes away those of ninety days ago, and a key that was forgotten is a new one.

```haskell
buy key new = once OtherRequest key new (placed new) >>= order
```

## Work for later

A job is written in the transaction that asks for it, so it is there if that ends well, and not if it does not. It survives a crash: when a process dies, the others, or itself when it starts again, take
its jobs within a second or so.

```haskell
charge :: Queue Int
charge = queue "charge"

pay n = do
  ...
  enqueue charge n                  -- in a transaction; enqueueAt time charge n is for later

handlers db =
  [ trying Nothing 5 (telling charge $ \key n -> ask (payments ++ "/charges") key (object ["order" .= n]) >>= \case   -- outside: again until it is a Right
      Right (Did answer) -> Right () <$ always db (charged n answer)
      Right (Wont status why) -> Right () <$ always db (declined n why)
      Left why -> pure (Left why))
  , doing expire (\n -> ...)        -- in the database alone, a Tx String (): done once, in the transaction that crosses it out
  ]

main = race_ (work db 100 (handlers db)) (serve address (api db))   -- a hundred at once, until the server is asked to stop
```

- **How many at once:** as many as calls may be waiting for others at a time. One that waits holds its place and nothing else, so hundreds cost little. What is slow does not hold up the rest if it has a `work` of its own:
  `concurrently_ (work db 100 slow) (work db 20 others)`.
- **When:** who does jobs is told when one is written, and begins it some two milliseconds after the commit, or within 0.2 seconds, or a second at the very most, if nobody could tell. Between two tries go the wait and what the call takes.
- **To ask another service** is `ask url key what` of `Lif.Ask`: a `POST` of JSON, with `key` as its `Idempotency-Key`. It is a `Left`, to be asked again, if in ten seconds there is no answer, or if that is a 5xx, 408, 425 or 429; `Right (Did json)` if it did it; and
  `Right (Wont status why)` if it says no, which it would say again, so the program decides. `post` and `send` of `Network.HTTP` are for the rest, and have no limit of time: `timeout 3000000 (post ...)` of `System.Timeout`, which is a `Maybe`.

- `telling` is done **at least once**: if the process dies after the work and before crossing it out, it is done again, with the same `key`, which no other job has. So what it changes in the database
  looks first whether it was changed.
- One that fails is tried again after 1, 2, 4... seconds, up to an hour, eight times. `trying (Just 3) 60 handler` says other tries and another longest wait, in seconds; `Nothing`, that it never gives up. One that has run
  for five minutes is stopped. The one that failed the last time stays in `lif_jobs`, with `failed_at` and `why`.
- **At an hour:** `keep db [planned "close" (daily 9) (\at -> ...)]` runs for ever, beside `work`, and does a transaction each day at 9 UTC, once among all the servers. `daily 9` is a function from a time to the next
  one, `addSeconds 60` is every minute, and those that passed while nobody was there are done one by one. A plan that concerns many rows enqueues a job for each. What has an
  hour of its own, as the 23:00 of each zone, is a job of `enqueueAt`, that writes the next one in its transaction: with `trying Nothing 60`, since one that is given up after its eight tries would write no more.

- **One for many:** `enqueueOnce "stock" recount n` writes it if none with that key waits, and says whether it did. The one that waits begins after this transaction ends, so it sees what this one wrote. One that is being done
  already does not count, since it may have looked before.
- **To tell others how much there is of something,** each time that it changes, and that the last that they are told is right: `enqueueOnce sku stock sku` in each transaction that changes it, and the handler `oneOfEach (telling stock ...)`, which never does two with the same
  key at once, reads how much there is **when it does it**, and tells that. A thousand changes in a moment are a few calls. What is told is how it is and not what happened, so let its `Idempotency-Key` be another if it is another: made of a `moment` read with it, and not of `key`, or a second try with a
  new amount would be taken for the first.
- **What another side bears:** `atOnce 4 handler` is at most four at the same time, and `paced 10 1 handler` at most ten begun in each second, among all the processes. A failed try counts as one. They go together, as in `atOnce 4 (paced 10 1 (telling charge ...))`.
- **To be known by people:** `charge = labelled (\n -> "order " ++ show n) (queue "charge")` gives each a name in `Lif.Watch`, and `secret (queue "...")` hides what its jobs are given (`secretFlows` for flows). Its label and
  why it failed are shown.
- **To command it from the program,** in a `Tx`: `pauseQueue charge`, `resumeQueue charge`, `failedJobs charge` (each number and why), `retryJob number`, `retryFailed charge`, `forgetJob number`, `forgetFailed charge`,
  `cancelJob number` for one that waits. For flows, `jobsOf trials` is their queue, and `wake trials n` makes one that waits to be tried again go on now.

## Seeing it

`Lif.Watch` is some pages of the server: what is wrong and what to do about it, the queues with their last hour, the processes, what failed, each job and each flow with its steps, what is planned, and the mails. It is also where to pause, try
again, forget and cancel.

```haskell
serve address (watch db "/work" staff ++ api db)

staff :: Request -> IO Bool                    -- your own check, asked at each request: this page shows and commands everything
staff r = ...                                  -- who has signed in, and works here
```

- Every `work` counts what it does: nothing has to be turned on. What was done is kept for a week, a hundred thousand jobs at most; what failed, until somebody tries it again or forgets it.
- **Behind a proxy** that changes `Host`, a browser of before 2023 cannot use its buttons; the others say by themselves that the request is of the same site.
- **An alarm** is told once when it begins and once when it ends, after a whole minute with nothing too much, in a transaction and by one of the servers:

```haskell
alarms db                                                            -- of Lif.Alarm: runs for ever, beside work
  [ alarm "charges are late" (waitsOver charge 60) tellUs            -- one that is due has waited over 60 seconds
  , alarm "charges fail" (failsOver charge 20 5) tellUs              -- over 20 tries failed in five minutes
  , alarm "no stock" (noStock :: Tx String (Maybe String)) tellUs ]  -- or whatever you look at: what is wrong, if it is

tellUs = \case
  Began what -> mail (Mail {to = "ana@example.com", subject = what, body = ""})
  Ended since -> mail (Mail {to = "ana@example.com", subject = "It is well again", body = "It was not since " ++ show since})
```

  If it is the mails that fail (`failsOver mailing 20 5`), another way has to say it: a job that does a `post`. `alarmsNow db [...]` looks once, for a test.

## What takes long

A `Flow` is a process from beginning to end: a trial of a service that waits for a card for two weeks, subscribes who gives one, and says goodbye to who does not. If who is at it dies, another goes on from where it
was, today or in a month. **Use it for whatever has a life:** it waits for somebody with a limit of time, and then asks others and goes on with what they say. Written as jobs, that is a job for each part, each looking first whether its turn has gone, and
something that goes round looking for what is late; as a flow it is one function, read from top to bottom. That its state is a column too, for who asks, is no reason against it: the request changes the column and tells the flow, or a step
does. A job is for one thing apart, as a mail.

```haskell
trials :: Flows Int                             -- a kind of flow, and what each is given: an id, and it reads the rest
trials = flows "trial"

card :: Signal String
card = signal "card"

trial :: Int -> Flow ()
trial n = within (14 * 86400) (await card) >>= \case             -- seconds, from what was before it, or from its start
  Nothing -> step "close" (closeAccount n)                         -- a Tx String a, done once
  Just number -> do
    plan <- outside "subscribe" (\key -> subscribe key number)     -- key -> IO (Either String a), until it is a Right
    step "subscribed" (keepPlan n plan)
    pause 86400
    step "welcome" (enqueue mails n)

signUp n = insertAccount n >> start trials n    -- in a transaction. For what it was started with before, it does nothing, and is False
giveCard n number = tell trials n card number   -- in a transaction. False if there is none, or it has ended

handlers = [flowing trials trial]               -- for work, with the others
```

- **What has a result is not done again.** Who goes on with a flow runs its function from the beginning, and each step that was done gives what it gave. So there is no IO in a flow but in `outside`, and the time,
  the tables and what is random are read in a step: `now <- step "now" moment`.
- `step` is saved in its own transaction. `outside` is done **at least once**, and `key` is the same each time, for the other side to know it (`ask url key what`, of `Lif.Ask`). It is of that step of that flow alone: another database with the same ids has others, so no reference of your own is needed. A step that is refused and an `outside` that gives a `Left` are tried
  again after 1, 2, 4... seconds, up to an hour, or up to `longest 5 (...)`. A flow never gives up by itself: `within 60 (outside ...)` does, and gives `Nothing`.
- What may be refused and is an answer is `step "sell" (attempt (sell n))`, an `Either`. `refusing show tx` makes of any transaction one of `String`.
- Signals are kept until they are awaited, in their order. To wait for one of several things, make them one signal with a type of several constructors (`deriving (ToJson, FromJson)`).
- **Parts at the same time:** `(paid, who) <- both (charge n) (within 600 (await courier))`; `forEach ids (\i -> ...)`, with a list that a step gave; and `firstOf (await cancelled) (deliver n)`, an `Either`, whose other part begins no step
  more, though the one that it is in ends. One that waits or fails does not stop the rest, and `within` around them all gives them all up. Steps may have the same names in several parts, and get other keys; but a signal is awaited by one part alone, as
  `signal ("answer " ++ show i)`, or the flow stops there and `troubled` says it. At most sixteen `outside` of a flow go at once. `forM`, `traverse` and `<*>` go in order.
- **To change a flow when there are some going:** what they did has to stay the same, by name and order; what comes after may change. One that does not fit waits, with nothing lost, and `troubled` says which and why. If it
  has to be another, give the kind another name, and leave the old one until it has none.
- **Many at once:** three thousand whose time ends in the same moment, and which write to one row, are done in 2.6 seconds. Two thousand steps in one flow are read in some 20 ms each time that it wakes.
- **What is left of one that ended** is its row, so that `start` for the same does nothing: `forgetFlows db trials 90`, in `IO`, takes away those that ended ninety days ago.
- **When it ends:** a flow that waits for what may never come, as a cancellation, is some rows for as long as it does, and costs nothing else. Give it an end if there is one: `within (30 * 86400) (await cancelled)`.
- **A flow that waits for others:** a step starts them, with `start`, and the last step of each does `tell` to the first, which does an `await` for each.
- **In tests,** `pass db 600` makes the time go by, and `survives migrations (\db work -> ...)` is `onDatabase` run again and again, with who does `work (handlers db)` killed at each step: the property has to be right in all. What will be tried again is written to the log only in the run where nobody is killed.
  `withService (\path before -> if before == 0 then ActsAndFails else Acts) (\bank -> ...)` is another service, at `bank.url`: it `Acts`, `ActsAndFails`, `Fails` or `Refuses 402`, by the path and how many times it was asked the same; and `bank.done` is what it did, once for each key.

## Live

What a page shows can go on by itself while somebody looks at it. A transaction says **what** changed, and not what it is now; who follows it reads it again.

```haskell
sold :: Topic Int                               -- a kind of thing that changes, and what says which one
sold = topic "sold"

buy event = do ...; changed sold event          -- in a transaction: it is told if that ends well, and when it does

route "GET /events/{id}/live" $ \r -> do
  ...                                           -- who may not is answered as in any request, with a withStatus 403
  pure (following db [about sold n] (mayRead r >> left n))      -- server-sent events: what this Tx gives, as JSON
```

- **The browser** opens it with `new EventSource("/events/1/live")`, and each `message` has the whole state: at first, and after each change if it is not the same. So one that was away, or comes back, has nothing old
  and nothing to ask for. The browser comes back by itself if the connection is lost, but not from a 403: try again after some seconds. In HTTP/1 it has six connections with a server for all its tabs, so close it while `document.hidden`.
- **The transaction begins with whether who asks may still read it.** When it refuses, the stream ends. It is made again each half minute too, with no change.
- A process has one connection that listens, on top of those of its pool, while somebody follows something. Many changes in a moment are read together, five times in a second at most by each one who follows: for a crowd that looks at the same thing, `followingRemembered` of `Lif.Cache` makes it once for all.
- `follow db [about sold n] tx (\x -> ...)` is the same with no browser. `examples/giftcards` has it whole: `livesOf` in `Answers.hgo`, and `followed` in `portal/Browser.hgo`, which is a `Sub` of Vef.

## Asked often, and dear

`Lif.Cache` keeps a value in the memory of the process until what it depends on changes, or for so many seconds.

```haskell
main = do
  left' <- remembering db 60 (\n -> [about sold n]) (always db . left)    -- made once, when the program begins: seconds, what it depends on, how it is made
  serve address (api db left')

remembered left' n                              -- IO: made if it is not there, by one for all those who ask at once
```

- It is forgotten when a transaction that said `changed sold n` ends well: at once in the same process, and in some milliseconds, or a second at the very most, in the others. With `const []` it is by time alone.
- `followingRemembered left' n (mayRead r)` is `following` for what is remembered: with a crowd, each change is read once and not once for each one. `mayRead r` is still asked for each one; `pure ()` if everybody may. All of what is remembered is told, as JSON, so remember what they may see, and not an `Either` with why it was refused.
- **The key says all that the value depends on:** whose it is, the language, the day. What is made has to read nothing else, so give it the key and not the seat of who asks: who may see it is looked at before, in each request.
- A failure is given to all who were waiting, and is not kept. At most ten thousand keys are.
- It is for what takes tens of milliseconds and is asked again and again. A query by its key does not need it, and what is kept is not to be written back: a transaction reads the tables.

## Telling people

There is no module for it: a table of the application, a mail, and a topic, in the transaction of what caused it.

```haskell
inform :: UsersId -> Say -> Say -> Tx e ()
inform user subject body = do
  now <- moment
  insert (Notices {id = fresh, userId = val user, subject = val (keep subject), body = val (keep body), at = val now, readAt = val Nothing})
  changed noticed user                          -- the page that shows them goes on by itself
  who <- selectOne (do { u <- from users; where_ (u.id .== val user .&& u.mails); pure ((,) <$> col u.email <*> col u.lang) })
  forM_ who (\(to, lang) -> mail (Mail {to, subject = inLang (langNamed lang) subject, body = inLang (langNamed lang) body}))
```

`keep` writes a `Say` in no language yet, so it is read, with `recall`, in the one that its reader has that day; `inLang` is the application's (`Words.hgo` in the example). The mail goes by the queue, and is not sent if the transaction does not end well.
Another way to reach them is one more line: `enqueue pushes ...`. Codes and invitations are not notices: send them with `mail`. `tell` in `examples/giftcards/Access.hgo` tells all of a role, and `Notices.hgo` and `portal/Inbox.hgo` are the list, with what is unread.

## In production

`hago build Server.hgo -o server` is one file that needs nothing else, but the directories that it serves (`CGO_ENABLED=0` for an image with nothing in it). [examples/giftcards/deploy](examples/giftcards/deploy) is a whole one to copy: an image, two servers behind a proxy, a worker, a Postgres and its copies, `update.sh` and `restore.sh`.

- **Another version with no stop:** `[ready db, ...]` (`Lif.Ready`) among the routes, for the proxy to look at `/ready` each second, and `serveWith defaultSettings {stopDelay = 3000000}`: after SIGTERM it says there that it is leaving, and goes on until the proxy gives it no more. Then the other server.
  `serve` and `serveWith` listen to SIGTERM, and `serveOn` does not. `race_ (work db 4 handlers) (serveWith ...)` ends the work with the server; what it left half done goes to another.
- **The tables are changed first, and by themselves:** a program that only does `migrate db migrations`, before the servers are begun. It may be done while others work: it waits for a table for a second at most, and tries again, so nobody stops behind it. There are servers of the version before on the new tables for a while: only
  add, what is `nullable` or has a default (`column "seen" "boolean" " default false"`), and take away what is not used in the version after.
- **Who asks again has to ask for the same,** with a key and `once`: a server that dies leaves requests without an answer, and nobody knows which were done.

## The rest

- **Connections:** `?pool_max_conns=20` in the address of the database says how many each server opens, at most; if not, 32. Postgres comes with room for a hundred in all.
  The address is that of Postgres itself, and not of a pooler (pgbouncer, or Neon's `DATABASE_URL`: theirs is `DATABASE_URL_UNPOOLED`): through one, nobody can listen.
- **Text from outside** that has the character zero is refused by Postgres, and the transaction fails: `S.elem '\0' text` is to be looked at with what else makes it invalid.
- **HTTP** is Hago's: `Network.HTTP.Server` (`route "GET /items/{id}" handler`, `pathValue`, `queryParam`, `header`, `json`, `withStatus`), and `Network.HTTP` to ask others. A url that a user wrote (their shop, their webhook) is asked with `sendOutside`, which does not go to the network of the servers, and with a `timeout`; what it answers, or why it failed, is not to be shown as it came. The routes are a list, so `answer (api db) (request "GET" "/items/1")` tries
  them with no network. What the server answers by itself (404, 405, 413 for a body of more than 10 MB, 500 when a handler fails, whose reason goes to standard error) is text:
  `serveWith (defaultSettings {refuse = \status why -> ...}) address (api db)` makes it JSON, so there is no need to `try` each handler. `Data.Json` reads and writes (`deriving (ToJson, FromJson)`, `decode`, `encode`); a field that is not there is an error, and a `Maybe` one is `Nothing`.
- `Lif.Safe`: `hashPassword`, `checkPassword`, `token letterDigits 20`, `seal` and `unseal`, `signIn now token who` (for thirty days, and only the hash is kept), `signedIn token` (a `Maybe` of who), `signOut`, and `limited db key most seconds`.
- `Lif.OpenId`, to come in with Google or another that speaks OpenID Connect: `p = google client secret "https://.../google/back"` (for another, `p {issuer = "https://..."}`). A route sends them, `toSignIn db p r "/orders"`, a `Left` if the provider does not
  answer, and that of the callback has `cameBack db p r :: IO (String, Came)`: the path where they were going, and `Known n who` (sign in the account `n`, with `signIn`), `Unknown who`, or `Failed why`.
  - **Who it is, is `who.issuer` and `who.subject`,** which are linked to a number of yours. The email is not: it may pass to another person. `who.email` is there only if the provider says that it is theirs. **Never look for the account by it.**
  - **An account that exists is linked by who is in it already:** a route of `POST` with `toLink db p r n "/profile"`, that comes back as `Linked n who`, or `Taken n who` if it is another account's. One made for an `Unknown who` is linked in its transaction, `link who n`. Also `linked n` and `unlink issuer n`.
  - **Only those of a company:** `claim "hd" who == Just "example.com"`, looked at when they come back. If a page has a `Content-Security-Policy`, its `form-action` has to let the provider in, or the form leads nowhere.
  - **In tests,** `oidc/pretend` is a provider, which can be told to be wrong: `tries/OpenIdTest.hgo`. It was not tried with the real Google.
- `Lif.Mail` goes by SMTP (for a service of mails with an API of its own, it is a job with `ask`): `mail (Mail {to, subject, body})` in a transaction, and the handler `mails (Just (url, from))`, or `mailsAs page (Just (url, from))`, whose `page :: Mail -> String` gives the HTML that goes beside the text; `lif_mail` has each, with `sent_at` when it went. `Lif.Clock`: days in a zone, a text as "2027-03-21": `dayAt zone time`, `startOf zone day`, `endOf`, `addDays day n`, `addMonths day n`, `daysBetween`, `workingDays n day`, `weekdayOf day` (1 is Monday, 7 Sunday; `weekday` of `Data.Time` is 0 for Sunday), `formatIn zone "15:04" time`, `parseIn`, `isZone`. `Lif.Money`: exact amounts.
- `Lif.Sheet`: `rowsOf bytes` is the rows of an `.xlsx`, or of a CSV as Excel writes it (whichever its separator and its encoding), or why it cannot be read; `book title rows` is an `.xlsx`, and `csv rows` a text that Excel opens, or `csvIn "en" rows` where it is in English.
- `Lif.Pdf`: `document title parts` is an A4 document of its parts (`Title`, `Says`, `Facts`, `Table columns rows`, `Sums`), as an invoice is; it is bytes, for `bytes "application/pdf"` or a file.
- `Lif.Words`: what people read, each in their language. `say "Hola"` and `saying "Vendiste {n:una tarjeta|{n} tarjetas} de {shop}" [("n", Count n), ("shop", As name)]` are a `Say`, which is a text not yet in a language, and travels in JSON; a refusal, a mail or a column of a sheet has one. `inWords (wordsFrom "en" catalogue)` says it, where who reads is known. A catalogue is a file (`foreign import go embed "en.txt" english :: String`) with each text and below it `= ` and the same in that language. `Price`, `Points` and `Dated` are written as each language does; `keep` and `recall` have a `Say` in a column. A page can use it too.
- `Lif.Spelling`: `said reading more catalogues` is what the sources say and a catalogue lacks, what it has and nobody says, and where the places differ, for a test that wants it empty (`examples/giftcards/CatalogueTest.hgo`).
- **Tests:** `onDatabase migrations (\db -> ...)` of `Lif.Test` gives each property tables of its own, and they are gone when it ends; `drain db handlers` does the jobs there are. What happens at once is tried with
  `mapConcurrently`.

```haskell
nobodyBuysWhatIsNotThere :: Property
nobodyBuysWhatIsNotThere = onDatabase migrations $ \db -> do
  always db (insert (Items {id = fresh, name = val "bread", price = val (units 2), stock = val 3}))
  rs <- mapConcurrently (\_ -> transaction db (sell 1 1)) [1 .. 20]
  pure (length [() | Right _ <- rs] === 3)
```
