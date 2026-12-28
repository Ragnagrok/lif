# The stack

Go, with Laravel for Go. Before writing anything read [AGENTS.md](AGENTS.md), and the skills in `.agents/skills` that it says; the framework's documentation is in the module, where the
skill `writing-laravel-go-apps` finds it. What is here is what `laravel new --go` makes. There is no frontend to write: only the API is asked for.

```sh
export PATH=/home/sawa/.cache/lif-bench/bin:$PATH    # laravel; .env has DATABASE_URL=@DATABASE@
go vet ./... && go test ./...
./run build && ./run start                           # the server, with its PORT and the rest
```

`run` may be changed. The database is yours alone, to develop and to test with. Another way in is `podman exec lif-bench-pg psql -U postgres DATABASE`.
