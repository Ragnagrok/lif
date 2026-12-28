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
What has to happen outside (a mail, a coupon in a shop) is a job, written in the same transaction.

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

## The example: a platform of gift cards

Stores sell gift cards, vouchers and discounts through channels, and redeem them at the counter.

1. **Counter.** Products, lots, codes; validate, verify the document, confirm; the API with its keys, scopes, limit and errors.
2. **Lots.** Extend, shorten, replace, annul; reserve and sell; alerts of stock; import and export of sheets.
3. **Money.** Commission kept at the sale; payouts by period, currency and kind; invoices, reopening, receipt after ten working days.
4. **Outside.** Channels, coupons in a shop with their webhooks, mail, files.
5. **Portal.** Sign-up and approval, five roles and their branches, metrics, three languages, in Vef.
