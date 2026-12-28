# An application of notes

To begin with, and to change into yours. It is written in [Hago](https://hago.ragnagrok.com) with [Líf](https://hago.ragnagrok.com/en/lif), and wants a Postgres:

```sh
docker run -d --name app-pg -e POSTGRES_PASSWORD=secret -p 127.0.0.1:5432:5432 postgres:18
export DATABASE_URL=postgres://postgres:secret@127.0.0.1:5432/postgres PORT=8080
hago run Server.hgo          # makes the tables, serves and works
curl -d '{"body": "bread"}' localhost:8080/notes
```

| | |
| --- | --- |
| `Migrations.hgo` | what the tables are. After changing it, `hago run Lif.hgo schema` writes `Schema.hgo` |
| `Notes.hgo` | what the application does, in transactions |
| `Api.hgo` | that over HTTP: what each request takes and gives. `localhost:8080/docs` is a page of it, and `/openapi.json` the same for other programs |
| `Server.hgo` | the program: the server, and the work that is left for later |
| `NotesTest.hgo` | the tests, each in a database of its own |

`hago verify` lays out, checks and tests everything; with `DATABASE_URL`, since the tests want one. `hago build Server.hgo -o bin/server` makes the program to take elsewhere, a single file.
