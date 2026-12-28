# An application of Líf

Read the [AGENTS.md](https://github.com/Ragnagrok/lif/blob/main/AGENTS.md) of Líf first.

```sh
export DATABASE_URL=postgres://postgres:secret@127.0.0.1:5432/app PORT=8080
hago run Lif.hgo schema      # after changing Migrations.hgo: writes Schema.hgo from it
hago verify                  # after each change: lays out, checks and tests
hago build Server.hgo -o bin/server
bin/server                   # makes the tables, serves and works
```
