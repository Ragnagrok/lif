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
