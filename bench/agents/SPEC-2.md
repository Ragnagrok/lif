# What changes

The box office is in use: the database that this version finds has the events and orders of the one before, in any state, and none is lost or
changes its answer but as it says here. The one before is stopped before this one starts, perhaps in the middle of something.

## Sections

An event has sections, each with its price and its capacity. `POST /events` takes them, from 1 to 20, with names of 1 to 50 characters
that are different in an event:

```json
{"name": "Hamlet", "sections": [{"name": "stalls", "price": 4000, "capacity": 200}, {"name": "gallery", "price": 1500, "capacity": 100}]}
```

With `price` and `capacity` as before, it has one section, `general`. So have the events that there are already. With both ways at once it
is `invalid`.

An event is answered with its sections, in the order they were given. Its own `price` is gone, and the rest are the sums:

```json
{"id": 1, "name": "Hamlet", "capacity": 300, "held": 2, "sold": 0, "free": 298, "sections": [
  {"name": "stalls", "price": 4000, "capacity": 200, "held": 2, "sold": 0, "free": 198},
  {"name": "gallery", "price": 1500, "capacity": 100, "held": 0, "sold": 0, "free": 100}]}
```

An order has a `section`, in what is sent and in what is answered. It may be left out when the event has only one. One that the event does not
have is `invalid`.

`PATCH /events/ID/sections/NAME` with `{"price": 4500}` changes the price for the orders to come, and answers 200 with the event. The orders that there
are keep their total.

## To wait

An order that is sent with `"wait": true`, when there are not enough seats, waits: it is answered 201, with the status `waiting` and
`expires_at` null. It holds no seats.

When seats of its section are free, for whatever reason, the orders that wait take them **in the order in which they came.** The first one
that does not fit is waited for: none passes before it. Within 2 seconds, the order that takes its seats becomes `held`, with its time from
then, and a mail goes with the reference `held-7`.

While there are orders waiting in a section, a new one does not pass before them, even if it would fit: it waits too, or is `sold_out` if it did
not ask to wait.

Its total is that of the price when it was made. One that is `waiting` can be cancelled, and cannot be paid.

## The report

It counts the `waiting` too, and says the `revenue` of each section as well: `"sections": {"stalls": 8000, "gallery": 0}`.
