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

## On Vercel

It fits there whole, with a Postgres of its Marketplace, and sleeps while nobody comes: `all`, the server and its worker in one container.
`vercel/prepare.sh` leaves in `out/vercel` what is sent, after `build.sh`:

```sh
./build.sh vercel && vercel/prepare.sh && cd out/vercel
vercel project create cards && vercel link --project cards
vercel integration add neon --billing-plan free_v3 --meta region=iad1 --meta auth=false -e production --no-env-pull
openssl rand -hex 32 | vercel env add SECRET -e production --type secret
openssl rand -hex 32 | vercel env add CRON_SECRET -e production --type secret
vercel env add ADDRESS -e production --value https://cards.example.com   # and so PORT 8080, CONNECTIONS 10, and TEST 1 if it is to be tried
vercel deploy --prod
```

- **It goes straight to Postgres** (`DATABASE_URL_UNPOOLED`), as a pooler does not let a connection listen, and Líf's do. So each server opens
  few, `CONNECTIONS`, for there may be several.
- **What the portal is made of is kept by Vercel's network** (`headers` in `vercel.json`), by name: `idioma.js` is of each person.
- **While it sleeps nothing is done:** letters, closings and what is tried again wait for somebody to come, or for `GET /despierto`, once a day,
  that asks for `CRON_SECRET`. Where that is not enough the worker is a Daemon, `work`, which is paid by the hour.
- **A request has at most 4.5 MB** there, so the largest sheets and files, that the portal takes up to 5 and 8, do not go in.
- `vercel/demo.sh` puts the demonstration's data, and takes away all that there is.

## It was tried

`tries/production.sh 180 8 1 2` has people who buy cards and spend them by parts for three hours, while versions change, servers die
and Postgres stops, dies or does not answer. At the end each card has to have what its owner remembers.
