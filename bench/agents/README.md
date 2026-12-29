# The same server, written by agents, with Líf and with Laravel Go

A box office that sells tickets ([SPEC-1.md](SPEC-1.md)), whose payments and mails fail, and which is killed in the middle; and then, by other
agents, sections and a waiting list on the data that there is ([SPEC-2.md](SPEC-2.md)). What is asked is whether it is right when things go
wrong, and what that costs.

## Said before any run (2026-12-28)

- Three chains of two sessions with each framework, all with Claude Opus 5.6, the same prompt, at the same time.
- `judge.py` is written by an agent that has the specifications only: it does not know which frameworks are compared. It passes with a reference
  in plain Go, and has to find the mistakes planted in it.
- What is counted: the checks that pass, by kind; the tokens (`cost.py` of Hago's `bench/agents`), the turns and the time.
- A check that fails is looked at by hand before it is counted: if the specification allowed what the program does, the judge is corrected and all are judged again.
- What is known to be uneven. Who wrote the specification wrote Líf, and while writing it added what Líf lacked for any server like this one: tests with a database, a guide, a
  template, `trying`, and that the jobs of a process that dies pass at once to the others. Agents know Go, and nobody has seen Líf. Laravel Go is a beta (0.7.0), with much more documentation.
- `base/` has what each run begins with: `laravel new --go`, and Líf's template.

## What came out (2026-12-28)

**All twelve are right.** Each session was judged with three seeds: 177 of 177 checks after the first, 271 of 271 after the second, for the six chains. So the difference is in
what it costs, and in what is left written. The averages of three chains:

| | Líf, 1 | Laravel Go, 1 | Líf, 2 | Laravel Go, 2 |
| --- | --- | --- | --- | --- |
| cost, in thousands of tokens of input | 710 | 1536 | 570 | 786 |
| turns | 22 | 35 | 16 | 19 |
| minutes | 17 | 19 | 11 | 12 |
| lines of the program, without its tests | 541 | 1278 | 757 | 1724 |
| read of documentation and of the framework, in KB | 72 | 430 | 54 | 164 |

- **Líf costs less than half to begin, and a quarter less to go on.** Most of it is what is read: one guide that says all, against a framework to look for things in. That is a
  merit of the guide and of there being less, as much as of the language. No chain of one costs as much as any of the other, but they are three, of one task, by who wrote Líf.
- **It is not faster to make:** the minutes are almost the same, since they go in writing and in trying things for real.
- **Laravel's servers answer faster.** Many buying seats of one event, on this machine, in orders a second (`plain` is what a chain of Líf wrote, with its locks taken out):

| | one client | a hundred | four hundred |
| --- | --- | --- | --- |
| Laravel Go, the three | 1200 to 1600 | 1800 to 4200 | 1800 to 4300 |
| Líf as it was, `plain` | 605 | 443 | 457 |
| Líf now, `plain` | 1068 | 872 | 688 |
| Líf now, with the locks | 1009 | 1312 | 1377 |

- **Neither queue was used as it comes by all.** The three of Laravel wrote a table of their own: its queue pushes a job after the commit, so a kill in between loses it. One of Líf
  did too, for what idle workers cost.

## The speed again, 2026-12-28

Líf's engine was made again after that: statements that wait for nobody go in one trip, those who write the same row go
together, and a job begins when it is written. `examples/boxoffice`, which is by who makes Líf, against the program that
one of the three agents wrote with Laravel Go. Orders in a second (and orders read, in the last row), the middle of five rounds in turns:

| | Líf | Laravel Go | Líf, no disk | Laravel Go, no disk |
| --- | --- | --- | --- | --- |
| one buyer | 521 | 587 | 1353 | 2678 |
| 100 buyers of one event | 2373 | 809 | 1967 | 8584 |
| 400 buyers of one event | 2391 | 808 | 2004 | 8344 |
| 100 buyers of 100 events | 7858 | 4100 | 9465 | 19334 |
| 100 readers | 43545 | 56860 | 28235 | 45021 |

- **With a Postgres that waits for its disk,** as one with orders in it has to, Líf sells two or three times as much when there are many
  buyers. Of a hundred in one event, 99 of 100 purchases took less than 49 ms, and 360 ms in Laravel Go. Those who wait
  for the same row are done in one commit, and the disk is what costs.
- **Without it** (`fsync=off`), Laravel Go sells two to four times as much: Líf takes from 1.6 to 2.2 times the processor for an order.
- One buyer alone, and who reads, are faster in Laravel Go in both.
- It is one machine, where other things ran, and the rounds with the disk are uneven: Laravel's with 100 events went from 1575 to 4408,
  and Líf's from 7203 to 8916.

## And again, 2026-12-29

Three changes: a flow that begins by waiting is written so by who starts it, a transaction that only read ends with its last answer, and the ids of a table are asked for without looking for its sequence each time, which it was meant to
do and did not. The same two programs, five rounds in turns, the middle of them:

| | Líf | Laravel Go | Líf, no disk | Laravel Go, no disk |
| --- | --- | --- | --- | --- |
| one buyer | 507 | 561 | 1858 | 3029 |
| 100 buyers of one event | 2422 | 764 | 2233 | 8340 |
| 400 buyers of one event | 2305 | 769 | 2243 | 8524 |
| 100 buyers of 100 events | 8713 | 4018 | 13074 | 18663 |
| 100 readers | 75758 | 54995 | 64231 | 47691 |

- **Who reads is faster in Líf now.** An order takes the server from the same processor to a third more, and not twice.
- **One buyer alone is still slower,** by a tenth with the disk and by 40% without it: the order is written in three trips, and in Laravel Go in two statements that its program joined by hand.
- **Many of one event without a disk** are a quarter of Laravel Go's: they go one behind the other, and each waits for Postgres twice in its turn.
- With the disk one round of each was far below the rest (one buyer: 101 and 74), so the middle says more than the mean.

## What it changed

- The three chains of Líf left its serializable transactions for `loosely` and locks written by hand, since a crowd on one row was slow. It was not needed to be right: one of
  them with plain transactions and no locks passes everything, with Líf as it was too. Now a crowd takes turns, and statements are prepared once, which nearly doubles what one client gets.
- Idle workers cost what one does: 128 asked 646 times a second, and now 6.
- A database that goes away for a moment is waited for.
- In Hago: `refuse`, how a server's own errors look; `atomicModifyIORef`; and an import of what a module does not have says what it has.

## What to keep in mind

All twelve began in a directory of Hago's, whose guide was so in the context of those of Laravel too, and two of Líf's compared their copy of that guide with the original, which
they had been told not to read; neither changes what is compared. What is not known: a person's time, or a team's; a larger application; what other models do; and what happens after ten changes and not one. The runs, with what each agent wrote, are not in the
repository.

## Again, with Líf as it is after that: said before the runs (2026-12-28)

Three chains of Líf only, with the same specifications, prompt, model and judge. Between the two there is `Flow` with its section of the guide, and what is said above that changed. The example whose orders are
flows is not in what they are given, and the guide's own flow is a trial of a service, not an order. What is asked: do they find `Flow` and use it, is it still right, and what does it cost. The guide is longer by
4 KB, so a run that does not use `Flow` should cost a little more; one that does should write less code. Those of Laravel Go are not run again, and the numbers of the two days are of the same model.

### What came out

**The six sessions are right:** 177 of 177 with one seed after the first (one chain with another too), and 271 of 271 with two seeds after the second. The averages of three chains; the lines are counted
anew and the same way for the two of Líf, without tests nor `Schema.hgo`:

| | Líf before, 1 | Líf now, 1 | Líf before, 2 | Líf now, 2 |
| --- | --- | --- | --- | --- |
| cost, in thousands of tokens of input | 710 | 566 | 570 | 573 |
| turns | 22 | 16 | 16 | 15 |
| minutes | 17 | 10 | 11 | 12 |
| lines of the program | 550 | 499 | 769 | 694 |

- **To begin costs a fifth less, and to change it the same.** What went are the locks: the three of before left the transactions that need none, and now the three keep them for all that a request writes.
- **Nobody used `Flow`,** so this says nothing of what it is worth. The three saw it and gave the same reasons: the guide said that a job is enough for one thing apart, and a charge, a refund and a mail looked like that;
  the state had to be in the order's row, so a flow seemed a second copy of it; and they feared a thousand orders whose time ends at once. That last one is not so (3000 in 2.6 s). The guide
  was corrected between the two sessions, but the second one goes on with a program made of jobs, and nobody wrote it again for that. The first session with the guide of today has not been run.
- **What the three still wrote by hand** is a loop that looks for what is late, in one statement, with its lock.

What it changed: two `work` in one program took each other's jobs for lost, which an agent saw by reading; a new constructor changed a migration that had run, and there is `nowOneOf`, which the three used in the
second session; and what they looked for in the sources is in the guide.

The second session began with Líf and its guide corrected so, and the first one without that.
