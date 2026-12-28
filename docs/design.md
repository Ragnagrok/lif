# The data layer

Not decided until it says so here. What was tried is in [`spike`](../spike).

## A table is a record over `f`

As `deriving (Calls)` does with what a server answers. `Code Expr` is a row of expressions: columns, or what is put in them.

```haskell
data Code f = Code
  { value :: f String, branch :: f (Maybe String), expires :: f (Maybe Int), balance :: f Int
  } deriving (Table)
```

`deriving (Table)` is the one change to the compiler; the trial has by hand the instance it would write. The table's
definition in SQL comes of the same record, so a migration is the difference between two of them.

## What is read is an Applicative

A query is a monad, and what it takes of each row an Applicative (`Row`), so its columns are known before it runs. It
makes a type of the program's own, with a sum where there is one. There are no models, and no query hidden behind a field.

```haskell
found <- select $ do
  c <- from
  where_ (c.value .== val token)
  pure (Held <$> col c.branch <*> col c.expires <*> col c.balance)
```

An insert gives every column, or does not compile.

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

Not tried: how fast it is with many tables and many conflicts, joins and aggregates, long rows, a process killed in the
middle of a transaction.

## The example: a platform of gift cards

Stores sell gift cards, vouchers and discounts through channels, and redeem them at the counter.

1. **Counter.** Products, lots, codes; validate, verify the document, confirm; the API with its keys, scopes, limit and errors.
2. **Lots.** Extend, shorten, replace, annul; reserve and sell; alerts of stock; import and export of sheets.
3. **Money.** Commission kept at the sale; payouts by period, currency and kind; invoices, reopening, receipt after ten working days.
4. **Outside.** Channels, coupons in a shop with their webhooks, mail, files.
5. **Portal.** Sign-up and approval, five roles and their branches, metrics, three languages, in Vef.
