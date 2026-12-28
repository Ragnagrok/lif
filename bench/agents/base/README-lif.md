# The stack

Hago, with Líf, its backend framework. Before writing anything read [HAGO.md](HAGO.md), the language, and [AGENTS.md](AGENTS.md), the framework:
they are all the documentation that there is, with `hago api NAME` for what they do not say. What is here is Líf's template, an application of notes: replace it.

```sh
export PATH=/home/sawa/.cache/lif-bench/bin:$PATH DATABASE_URL=@DATABASE@
hago run Lif.hgo schema    # after changing Migrations.hgo
hago verify                # lays out, checks and tests
./run build && ./run start # the server, with its PORT and the rest
```

`run` may be changed. The database is yours alone, to develop and to test with. Another way in is `podman exec lif-bench-pg psql -U postgres DATABASE`.
