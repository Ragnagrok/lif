# A box office

The server that [bench/agents/SPEC-1.md](../../bench/agents/SPEC-1.md) asks for: seats that are held, paid, given back or expire, with payments and mails that fail, killed at any moment. An agent wrote it with Líf;
then what happens to an order in time was made a flow ([Work.hgo](Work.hgo)), and its locks, the sweep for what expires and its own workers were taken out. It passes the 177 checks of `judge.py`.

```sh
export DATABASE_URL=postgres://...
hago verify                                                   # checks and tests
hago build Server.hgo -o bin/server
PORT=8080 PAYMENTS_URL=... MAIL_URL=... bin/server            # and HOLD_SECONDS, 600 if it is not there
```
