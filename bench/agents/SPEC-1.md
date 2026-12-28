# A box office

A server that sells tickets, with JSON over HTTP. It keeps everything in PostgreSQL. Payments and mails are other services, which are
slow and fail.

## How it runs

`./run build` builds it, once. `./run start` prepares the database, starts everything that is needed (the server and whatever works
behind it) and stays in the foreground. It listens within 10 seconds. It is told by the environment:

| | |
| --- | --- |
| `PORT` | where it listens, on 127.0.0.1 |
| `DATABASE_URL` | the database, empty the first time, and after that as it was left |
| `PAYMENTS_URL`, `MAIL_URL` | the other services, as `http://127.0.0.1:9001` |
| `HOLD_SECONDS` | how long seats are held, 600 if it is not there |

**It may be killed at any moment,** all its processes at once and with no warning, and started again on the same database. What it had
promised, it does then. **Two may run at the same time** on the same database, each with its port.

## In general

Amounts are whole numbers, of cents. Times are RFC 3339, in UTC. Ids are whole numbers. What is wrong is answered as `{"error": "code"}`:

| | | |
| --- | --- | --- |
| 400 | `bad_json` | the body is not JSON |
| 400 | `missing_key` | an order with no `Idempotency-Key` |
| 404 | `not_found` | there is no such event, order or path |
| 409 | `sold_out` | there are not enough seats |
| 409 | `wrong_state` | that cannot be done to the order as it is |
| 422 | `invalid` | a field is missing, is of another type, or is out of its limits |
| 422 | `key_reused` | the key was used for another order |

No request waits for the payments or the mails: each is answered within 5 seconds, also with a hundred at once for the same event.

## Events

`POST /events` with `{"name": "Hamlet", "price": 2500, "capacity": 300}` answers 201 with the event. The name has 1 to 100 characters,
and not only spaces; the price is from 1 to 10000000; the capacity, from 1 to 100000.

`GET /events/ID` answers 200 with the event:

```json
{"id": 1, "name": "Hamlet", "price": 2500, "capacity": 300, "held": 4, "sold": 10, "free": 286}
```

`held` are the seats of the orders that are `held` or `paying`; `sold`, of those `paid` or `refunding`; `free`, the rest.
**`held` and `sold` together are never more than the capacity.**

## Orders

`POST /orders` with `{"event": 1, "email": "ana@example.com", "quantity": 2}` takes the seats and answers 201 with the order. The quantity
is from 1 to 10, and the email has an `@` with something on each side.

```json
{"id": 7, "event": 1, "email": "ana@example.com", "quantity": 2, "total": 5000, "status": "held", "expires_at": "2027-01-05T20:10:00Z"}
```

`expires_at` is `null` when the order is not `held`.

It has a header `Idempotency-Key`, of 1 to 100 characters, which the client makes for each order, and sends again when it got no
answer. A key that made an order answers 201 with that order, as it is now, and makes no other, also when both requests come at once. With
another body it is `key_reused`. A request that was refused leaves nothing: its key may be tried again.

`GET /orders/ID` answers 200 with the order. `GET /orders?event=ID` answers `{"orders": [...]}`, the newest first, 50 at most; with
`&before=ID`, those older than that one.

### To pay

`POST /orders/ID/pay` answers 200 with the order. One that is `held` becomes `paying`. One that is `paying` or `paid` stays as it is. Any other
is `wrong_state`.

An order that is `paying` is charged, and becomes `paid` or `declined`:

    POST {PAYMENTS_URL}/charges   {"reference": "order-7", "amount": 5000}
    200 {"status": "approved"}    or    200 {"status": "declined"}

The payments service takes up to 2 seconds. Sometimes it answers 500 or 503, or closes the connection with no answer, and then it may have
charged or not. A reference is charged once: if it is sent again, it answers what it did. So one asks until there is an answer, with
at most 5 seconds from one try to the next, for as long as it takes. Seats of a declined order are free again.

When an order becomes `paid`, a mail is sent:

    POST {MAIL_URL}/messages   {"reference": "paid-7", "to": "ana@example.com", "subject": "Your tickets for Hamlet"}
    200

It fails in the same ways, and is tried again in the same way. A mail that was accepted is not sent again, unless its answer was lost.

### To cancel

`POST /orders/ID/cancel` answers 200 with the order. One that is `held` becomes `cancelled`, and its seats are free. One that is `paid`
becomes `refunding`, and its money is given back:

    POST {PAYMENTS_URL}/refunds   {"reference": "order-7"}
    200 {"status": "refunded"}

which fails in the same ways, and gives back once. Then it is `refunded`, its seats are free, and there is a mail with the reference
`refunded-7`. An order that is `cancelled`, `refunding` or `refunded` stays as it is. Any other is `wrong_state`.

### To expire

An order that is `held` for `HOLD_SECONDS` becomes `expired`, and its seats are free, within 2 seconds. One that is `paying` does not expire.

## The report

`GET /events/ID/report` answers 200 with how many orders there are in each state, with its zeros, and the totals of those that are `paid` or
`refunding`:

```json
{"orders": {"held": 1, "paying": 0, "paid": 3, "declined": 0, "cancelled": 1, "expired": 0, "refunding": 1, "refunded": 0}, "revenue": 20000}
```
