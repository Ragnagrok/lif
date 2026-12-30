<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo.svg">
  <img src="docs/logo-light.svg" alt="" width="120">
</picture>

# Líf

A backend framework for [Hago](https://hago.ragnagrok.com), in a functional style: what Laravel Go solves, the resources
declared in code of Encore, and programs that go on after a crash. In the Edda, Líf is who lives through Ragnarök.
[Its page](https://hago.ragnagrok.com/lif) shows it, with a process to kill.

It is an experiment: one application is written with it, and nothing runs on it. [docs/design.md](docs/design.md) says why it
is as it is, and what each trial showed.

## What there is

| Module | |
| --- | --- |
| `Lif.Migration`, `Lif.Schema`, `Lif.Commands` | migrations, which say what the tables are, and `Schema.hgo`, written from them |
| `Lif.Sql` | queries and transactions with types; a transaction has no IO, so it is serializable and runs again by itself |
| `Lif.Endpoint` | a request of an API said once: from that it is read, with all that is wrong at once, answered, and described in a page and in OpenAPI |
| `Lif.Queue`, `Lif.Mail` | work for later, written in the transaction that asks for it |
| `Lif.Flow` | what takes long, written from beginning to end: it goes on after a crash from where it was |
| `Lif.Ask` | asking another service for something that it does once for each key, and telling a no from a "not now" |
| `Lif.Watch`, `Lif.Alarm` | a page of the server, behind your own check, that shows the work in the background, says what is wrong first, and commands it; and who is told when there is too much |
| `Lif.Live` | what changes reaches the browsers that look at it, from whichever server: told if the transaction ends well, and never left with something old |
| `Lif.Cache` | what is asked for often and is dear, kept in memory until a transaction says that it changed |
| `Lif.Schedule` | what is done at its hour, once, by one of the servers, also if nobody was there then |
| `Lif.Safe` | passwords, secrets, sessions and limits |
| `Lif.OpenId` | signing in with Google, or another that speaks OpenID Connect: who comes back is known by the provider's number for them, and not by their email |
| `Lif.Words`, `Lif.Spelling` | what people read, each in their language: the text in the program is the key, and a test finds what is not translated |
| `Lif.Money`, `Lif.Clock` | exact amounts, which a page can use too, and days as they are in a zone |

The server, the typed calls between a page and it, and logs are those of Hago and Vef.

## An application

It needs [`hago`](https://github.com/Ragnagrok/hago) on the `PATH`, Go 1.27 or later, and a Postgres.

```sh
go run github.com/Ragnagrok/lif/cmd/lif@latest new shop   # an application of notes, to change into yours
```

The `README.md` that it writes has its commands. [AGENTS.md](AGENTS.md) is the guide, for people and for agents; from an application, `go run github.com/Ragnagrok/lif/cmd/lif guide` prints that of the version it uses.

## The examples

[examples/boxoffice](examples/boxoffice) is a small server whose orders are flows. [examples/giftcards](examples/giftcards) is a platform on which merchants sell gift cards, vouchers and discounts through a
channel, and redeem them at the counter: products and their lots of codes, payouts with their invoices, a team with roles, an
API with keys, the coupons of a shop, the platform's own staff, and the portal of all that, in [Vef](https://hago.ragnagrok.com/vef).

It wants a Postgres, and `hago` and `vef` beside this repository. From `examples/giftcards`:

```sh
export DATABASE_URL=postgres://... SECRET=$(openssl rand -hex 32)
hago run Demo.hgo                                   # the tables, and a merchant with months of sales
vef web portal -i . -base / -o web                  # the portal
hago run Server.hgo all 8080                        # the server and its worker
```

`ana@example.com` runs the merchant and `demo12345` is everyone's password; `Demo.hgo` has the others. With no `SMTP_URL`, mails
are read in the platform's screen of mails. What is done in the background (periods that close, sheets, codes, mails) is seen and
commanded at `/trabajo` by who works in the platform, who gets a mail if it is late. What a system can ask with a key is at `/docs/partner`, a page that is
written from the requests themselves (`Rest.hgo`, `Reference.hgo`). With `OPENID_CLIENT` and `OPENID_SECRET` those who
work in the platform may come in with their Google account, once they link it in "Equipo" (`OPENID_ISSUER` and `OPENID_NAME` for another provider). With `TEST=1` the installation says that it is one for trying.

[deploy](examples/giftcards/deploy) has it in production: an image, two servers behind a proxy, a worker, a Postgres and its copies, how to go to
another version with no stop, and how to go back to a moment.

What is outside is played by the example itself: the shop (`FakeShop.hgo`, which speaks as Tiendanube's API does), the channel and
the bank, whose transfers a person writes down. The portal, the mails, the sheets and what the API
answers are in Spanish, Portuguese and English (`en.txt`, `pt.txt`).

## Its checks

`DATABASE_URL=postgres://... ./check.sh` runs all that there is, in databases that it makes and drops, in a minute or so. One by one, from `examples/giftcards`:

```sh
hago test PeriodsTest.hgo                           # periods: no day is left out, none is in two
hago run -i . tries/Till.hgo                        # the counter, on an empty database
hago run -i . tries/Money.hgo                       # 1200 things in any order, and the sums made again after each
hago run -i . tries/Web.hgo http://localhost:8080   # the calls and the API, on the demonstration
node tries/portal.cjs http://localhost:8080         # the portal, in a browser, with Playwright
node tries/portal-staff.cjs http://localhost:8080   # and what the platform's staff does
```
