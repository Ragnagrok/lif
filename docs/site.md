# Líf

Líf makes servers in Hago that go on after a crash: tables, transactions, work for later and
processes that take weeks, over a Postgres and nothing else. The program is one binary, and
who writes it says what has to happen, and not what to do if the machine dies in the middle.

In the Edda, *Líf* is who lives through Ragnarök, hidden in the wood of the tree. It is *life*, too.

## A process from beginning to end

An order that is held for ten minutes, until somebody pays it:

```haskell
purchase :: Int -> Flow ()
purchase n = within 600 (await paid) >>= \case
  Nothing -> step "expire" (expire n)
  Just card -> do
    answer <- outside "charge" (\key -> charge key card)
    step "charged" (charged n answer)
    pause 86400
    step "remind" (enqueue mails n)
```

It reads as if nothing could go wrong. What it does for that:

- **`step` is done once.** It is a transaction, and its result is saved in it.
- **`outside` asks others until they answer,** with the same key each time, so that a payment asked for
  twice is one.
- **`await` and `pause` take no memory.** Whoever waits is a row in a table, for ten minutes or for a year.
- **If the process dies, another goes on from there.** The function runs again from its beginning,
  and what already has a result is not done again.

Two things can go at once, and the rest waits for both:

```haskell
(answer, courier) <- both (outside "charge" (\key -> charge key card))
                          (within 600 (await accepted))
```

`forEach` does the same for a list, and `firstOf` goes on with the first to end: the delivery, or that the buyer cancelled it.

Going on after a crash needs the function to do the same with the same results. In other languages it is a
rule to remember: no clock, no network and nothing random between the steps. Here a `Flow` has no
`IO` but in `outside`, so breaking it does not compile.

## A transaction has no IO

```haskell
sell :: Int -> Int -> Tx Problem Order
sell item quantity = do
  (name, stock) <- selectOr NoSuchItem $ do
    i <- from items
    where_ (i.id .== val (ItemsId item))
    pure ((,) <$> col i.name <*> col i.stock)
  sold <- soldOf item
  refuseWhen (sold + quantity > stock) SoldOut
  insertOrder item name quantity
```

`Tx Problem Order` gives an order, or refuses with a `Problem` and undoes it all. There is no way to
send a mail in it, or to ask another server, so running it again is always safe. That is why
Líf runs it as if it were alone in the database (`serializable`), and again when it was not: nobody
writes a lock, and two people do not buy the last seat.

Two hundred tills used the same gift card at once, with money for a hundred. A hundred passed. The same
program, with the transactions that Postgres gives if nothing is said, let two hundred through.

What is asked twice, because the answer was lost on the way, is done once:

```haskell
buy key new = once OtherRequest key new (placed new) >>= order
```

## Work for later

A job is written in the transaction that asks for it, so there is no order without its mail, nor a
mail of an order that was undone. There is no other program to install for it:

```haskell
pay n = do
  update orders (\o -> [o.status .= tag Paid]) (\o -> o.id .== val (OrdersId n))
  enqueue mails n

main = race_ (work db 100 handlers) (serve address (api db))
```

When a process dies, the rest take its jobs at once. What fails is tried again, each time later,
and `keep` does what has its hour, as closing the day at nine, once among all the servers.

### Seeing it

Some pages of the server show what goes on: what is wrong first, in words and with a button for what can be done
about it, and then the queues with their last hour, what failed and why, each flow with its steps, what is
planned, and the mails. It is where to pause a queue, try again what failed, or forget it.

```haskell
serve address (watch db "/work" staff ++ api db)      -- staff is your own check, asked at each request
```

A job begins some three milliseconds after the transaction that asked for it. A queue can have a limit, so many at the
same time or in a minute, among all the servers. And `alarms` tells whom you say, once when it begins and once when it
ends, that something is late or fails too much.

## What changes reaches who is looking

A page that shows how many seats are left goes on by itself when somebody buys one, whichever server they are in:

```haskell
sold :: Topic Int
sold = topic "sold"

buy event = do ...; changed sold event                 -- in the transaction

route "GET /events/{id}/live" (\r -> ... pure (following db [about sold n] (left n)))
```

It is told if the transaction ends well, and not if it is undone. What is told is which thing changed, and who looks at it is
given what there is now: so a browser that was away for a while is not left with something old. Who may look is asked again each time,
and ends when they may not any more. All the browsers of a server take one connection of Postgres.

And what is dear to know is kept in memory until that same thing changes:

```haskell
kept <- remembering db 60 (\n -> [about sold n]) (always db . left)      -- when the program begins
remembered kept n                                                       -- each time it is asked for
```

A thousand who ask at once for what is not there have it made once. A key of another type does not compile.

It costs next to nothing to who writes. Forty clients that inserted a row each made some 5,200 transactions in a second, and
some 5,300 that told of it. With a `NOTIFY` in each, which is the plain way to do it in Postgres, they were 430.

## A request is said once

```haskell
endpoint "POST /orders" "Place an order"
  (NewOrder <$> inBody "event" (int 1 1000000) "Which event"
            <*> inBody "email" email "Where the tickets go"
            <*> ifGiven (inBody "note" (text 200) "For who is at the door"))
  sampleOrder
  (\who new -> transaction db (place who new))
```

What it takes, one of what it gives, and what it does. From that the request is read, with all that is wrong
said at once and by field; answered; and described, in a page to read with the `curl` to copy, and in OpenAPI for other programs.
A field cannot be in the reference and not in the program. The example is of the type that is given, or it does not compile.

## The tables are the database's

A migration says what a table is, and Líf writes from it a module with its types. The types of the
program do not have to look like it: three columns can be one type, or two tables.

```haskell
migration "2027_01_01_shop" $
  create "items" $ do
    identity
    string "name"
    money "price"
    integer "stock"
    unique ["name"]
```

A column that is renamed or dropped breaks at compile time each place that used it. One that is
left out of an insert does not compile either.

## Trying what goes wrong

A test has a database of its own, which is gone when it ends. `pass` makes the time go by, and
`survives` runs the test again and again, killing who does the work at a different step each time:

```haskell
paidOnce :: Property
paidOnce = survives migrations $ \db work -> do
  always db (buy 7)
  work handlers
  always db (pay 7 "a card")
  work handlers
  (=== ["order-7/charge"]) <$> chargesOf db
```

The property has to be right every time. It takes seconds, with no server and no waiting. The flows and
the queue of Líf are tested so, and fourteen mistakes planted in them were all found.

## Its pages

The page can be written in Hago too, with [Vef](https://hago.ragnagrok.com/en/vef). Server and page
share a module that says which calls there are, so one that is missing does not compile.
[`examples/giftcards`](https://github.com/Ragnagrok/lif/tree/main/examples/giftcards) is a whole
application so: merchants who sell gift cards, the counter that redeems them, payouts and their
invoices, a team with roles, an API with keys, and the portal.

## Against Laravel Go

Six agents wrote the same server, a box office: seats that are held for ten minutes, charges, refunds,
mails, and processes that are killed in the middle. Three had Líf and three Laravel Go. Then each
one was changed: sections with their prices, and a line for who waits. The averages of three:

| | Líf | Laravel Go |
| --- | --- | --- |
| to write it, in thousands of tokens | 566 | 1,536 |
| to change it | 573 | 786 |
| lines of the program at the end | 700 | 1,700 |

All of them passed every check, so what Líf gives here is less to write and to read. They are few, of one task, made by
who makes Líf, and Líf's agents had a version of it that had been corrected after a first round. None of them used
`Flow`, which they saw: they wrote it with jobs.

And the speed, of Líf's example of a box office against what one of those agents wrote with Laravel Go, over a Postgres that
waits for its disk:

| in a second | Líf | Laravel Go |
| --- | --- | --- |
| orders, 100 buyers of 100 events | 8,700 | 4,000 |
| orders, 400 buyers of one event | 2,300 | 770 |
| orders, one buyer | 510 | 560 |
| orders read, 100 at once | 76,000 | 55,000 |

Líf does together the purchases that wait for the same row, with one write to the disk. With a Postgres that does not
wait for the disk that is worth nothing, and Laravel Go sells from 1.4 to 3.8 times as much.
[How it was measured](https://github.com/Ragnagrok/lif/blob/main/bench/agents/README.md).

## What there is

| Module | |
| --- | --- |
| `Lif.Migration`, `Lif.Schema`, `Lif.Commands` | migrations, and the types that come from them |
| `Lif.Sql` | queries and transactions |
| `Lif.Endpoint` | the requests of an API, that read, answer and describe themselves |
| `Lif.Queue`, `Lif.Mail` | work for later |
| `Lif.Flow` | processes that take long |
| `Lif.Schedule` | what is done at its hour |
| `Lif.Live` | what changes reaches the browsers that look at it |
| `Lif.Cache` | what is asked for often and is dear, kept until it changes |
| `Lif.Watch`, `Lif.Alarm` | the pages that show all that and command it, and who is told when it goes wrong |
| `Lif.Safe` | passwords, secrets, sessions and limits |
| `Lif.OpenId` | signing in with Google, or another that speaks OpenID Connect |
| `Lif.Money`, `Lif.Clock` | exact amounts, and days as they are in a zone |
| `Lif.Test` | tests with a database, and with crashes |

The server over HTTP, JSON and the logs are those of
[Hago's library](https://hago.ragnagrok.com/en/guide/http-servers).

## What there is not

Líf is young, and nobody has a business on it yet. It works with Postgres only. It is for
the API: it has neither templates nor a panel of administration, and what people see is made with
[Vef](https://hago.ragnagrok.com/en/vef) or with whatever one likes. The way in with Google was tried against a
provider of its own, that says the wrong thing in sixteen ways, and not yet against the real one.

## Using it

It needs [`hago`](https://hago.ragnagrok.com/en#install), Go 1.27 or later, and a Postgres:

```sh
go run github.com/Ragnagrok/lif/cmd/lif@latest new shop
cd shop
docker run -d --name shop-pg -e POSTGRES_PASSWORD=secret -p 127.0.0.1:5432:5432 postgres:18
export DATABASE_URL=postgres://postgres:secret@127.0.0.1:5432/postgres PORT=8080
hago run Server.hgo
```

That is a server of notes, with its table, its job and its tests, to change into yours.
[`AGENTS.md`](https://github.com/Ragnagrok/lif/blob/main/AGENTS.md) is the guide, one page for people and
for agents, and [`docs/design.md`](https://github.com/Ragnagrok/lif/blob/main/docs/design.md) says why Líf is
as it is and what each trial showed.
