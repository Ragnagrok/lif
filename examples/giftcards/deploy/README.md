# In production

A Postgres, two servers behind a proxy that has its certificate by itself (Caddy), a worker, and a copy of all that is written.
It wants a machine with Docker, and a name that leads to it. For more than a machine, the same image goes in any other place that
asks `/ready` and stops with SIGTERM.

```sh
cat >deploy/.env <<END
TAG=1
ADDRESS=https://regalos.example.com
POSTGRES_PASSWORD=$(openssl rand -hex 24)
SECRET=$(openssl rand -hex 32)
END
deploy/build.sh 1                             # the image giftcards:1, with hago and vef on the PATH
cd deploy
docker compose run --rm migrate               # the tables
docker compose up -d
```

`compose.yml` says what else may be in `.env`: the mail (`SMTP_URL`, `MAIL_FROM`), who signs in with Google, where the copies go
(`BACKUP`). `SECRET` signs and seals, so without it what is sealed in the database cannot be read: keep it, and the copies, somewhere else too.

## Another version

`deploy/build.sh 2`, and `./update.sh 2`. It changes the tables, then one server, and when that one answers, the other. Nobody notices:
the one that is to stop says so at `/ready`, goes on for three seconds (`STOP_DELAY`) until the proxy gives it no more, and ends what it
had. If the new one does not answer, all goes back to what there was. `./update.sh 1` goes back too.

For a moment there are servers of both versions on the same tables, so a migration only adds what the one before can do without: a column
with a default or `nullable`. What is not used any more is taken away in the next one.

## The copies

Each day there is one of all, that is read after it is made, and what is written after it is copied within a minute (`archive_timeout`). They
are in `BACKUP`, `./backup` if nothing is said, which has to go to another machine too, with whatever copies files.

```sh
./restore.sh                                  # after the disk was lost: the last that was copied
./restore.sh '2027-01-15 13:05:00Z'           # as it was at that moment, before somebody deleted what they should not
```

What there was is put aside and not deleted, and it says where. `docker compose exec backup bash /backup.sh now` makes a copy now.

## It was tried

`tries/production.sh 180 8 1 2` has people who buy cards and spend them by parts for three hours, while versions change, servers die
and Postgres stops, dies or does not answer. At the end each card has to have what its owner remembers.
