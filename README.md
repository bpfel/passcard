# passcard

A self-hosted digital business card with tiered access.

- **Card**: a public, minimal page about one person, at their own address, in several languages.
- **Owner app** (`/owner/`): an installable PWA, signed in with passkeys only. It shows the Contact Card and the Card link as QR codes, and works offline.
- **Full** tier: contact details and the CV (a page, or the PDF if there is one), only for holders of a **Pass**. A Pass is a personal, revocable link (`/p/…`), labeled by the Owner. Every device and visit is logged.
- **Terms** (optional): a short agreement of your own that visitors accept before a Pass opens anything, with proof of who agreed to which wording. See [docs/content-format.md](docs/content-format.md#terms).
- **Access Requests**: visitors ask for Full access with a reason, name, company and email. The email is confirmed by magic link; the Owner approves in the app, which emails a Pass. A decline sends nothing.
- **Messages**: a "talk to the developer" contact form, and a privacy page.
- **Spam protection without third parties**: a proof-of-work check in the browser (about a second, no cookies), a honeypot field and rate limits.
- **Push notifications** to the Owner app (new requests, messages, a Pass opened on a new device, sign-ins to the Owner app, new passkeys) and an email reminder for requests waiting more than 48 hours.
- **Retention**: unconfirmed requests go after a day, declined or ignored ones after 90 days, Messages after 12 months.
- **Stats** in the Owner app: daily page views (Public and Full), pages, languages, referring sites, the Access Request funnel, and a feed of Pass activity. Counters are cookieless daily totals with no IP or visitor id. Bots and link previews are counted apart, and they never use up a Pass.
- **Pass logs** record time, device and, optionally, a rough place from a local GeoIP database. They are deleted 90 days after the Pass is revoked or expires. You get a push when an *application* Pass is looked at again after 12 quiet hours.
- **Backups**: a copy of the database every day, the last 14 kept. See [Backups](#backups).
- **Extras**: a place for anything personal. Put your own static pages next to your content, and the Card links to them, for everyone or for Pass holders only. Personal content belongs in a private repository of your own; this one holds only the engine and a small example. See [docs/extras.md](docs/extras.md).

Go and SQLite in a single binary. No third-party scripts, fonts or trackers. Public pages run no JavaScript, except a small spam check of their own on the request and contact forms; the Owner app and extras run only their own.

## Run the example

```sh
docker build -t passcard .
docker run --rm -p 127.0.0.1:8080:8080 -e PASSCARD_BASE_URL=http://localhost:8080 \
  -v "$PWD/example/content:/content:ro" -v passcard-data:/data passcard
# open http://localhost:8080
# Owner app: http://localhost:8080/owner/; the setup code is in the data volume:
docker run --rm -v passcard-data:/data alpine cat /data/setup-code.txt
```

Or with Go 1.27+:

```sh
PASSCARD_CONTENT=example/content PASSCARD_DATA=/tmp/passcard PASSCARD_LISTEN=127.0.0.1:8080 go run ./cmd/passcard
```

## Your own card

1. Copy `example/content/` into a **private** repository and make it yours ([content format](docs/content-format.md)). To proofread its texts in both languages side by side, use the [text editor](tools/edit-texts/README.md).
2. Run the container with your content directory mounted read-only at `/content`, behind a TLS-terminating reverse proxy (Caddy, nginx). Bind it to `127.0.0.1` only.

One installation serves one person. There are no accounts or multi-tenancy.

## Configuration

| Variable | Default | |
|---|---|---|
| `PASSCARD_BASE_URL` | `http://localhost:8080` | Public origin. Must be `https://` except on localhost. Used for passkeys, QR codes and links. |
| `PASSCARD_CONTENT` | `/content` | Content directory (mount read-only). |
| `PASSCARD_DATA` | `/data` | Database and setup code (a volume). |
| `PASSCARD_LISTEN` | `:8080` | Listen address. |
| `PASSCARD_SMTP_HOST`, `_PORT`, `_USER`, `_PASS`, `_FROM` | port `587` | Outgoing mail (STARTTLS required). Without it, Access Requests are refused. |
| `PASSCARD_OWNER_EMAIL` | | Where reminders about waiting requests go. Empty: no reminders. |
| `PASSCARD_GEOIP_DB` | | Optional MaxMind-format database (GeoLite2 or DB-IP Lite, city or country) for rough places in Pass logs. Looked up locally only. |
| `PASSCARD_DEV` | | `1` logs mail instead of sending it when no SMTP server is set. |

## Owner sign-in

There are no passwords. On first start the server writes a one-time **setup code** to `$PASSCARD_DATA/setup-code.txt`. Open `/owner/`, enter it, and create a passkey. You then get **10 recovery codes**, shown once; print them.

- A recovery code signs every device out and lets you register a passkey on a new device.
- Add more passkeys (laptop, second phone) under Passkeys.

`passcard healthcheck` exits 0 if the server answers on `/healthz`, for container health checks in an image with no shell. `passcard check` validates a content directory and exits, for CI in your content repository.

## Passes

- Create Passes in the Owner app: manual, *in person* (expires 30 days after creation), or *application* (never expires; revoke by hand). The Pass page shows the link and QR, its devices and its log. A Pass can also name a company, which [extras](docs/extras.md#who-is-looking) can show.
- **Offline Passes**: the app keeps 5 unlabeled Passes ready. A Contact Card with *Include Pass* uses the first one. A pooled Pass leaves the pool on first use (or when you label it) and then lasts 30 days; label it afterwards.
- Opening a Pass link sets a device cookie (HttpOnly, Secure, SameSite=Lax). Full is checked on every request, so revoking or expiry takes effect immediately.
- Pass tokens are stored so the Owner can show the QR again. Protect the data volume like any other secret.

## Backups

Once a day the server writes a complete copy of its database to `$PASSCARD_DATA/backups/passcard-YYYY-MM-DD.sqlite3` and deletes all but the newest 14. They are on the same disk as the original, so copy them somewhere else now and then:

```sh
docker cp <container>:/data/backups ./passcard-backups
```

To restore, stop the server, delete `passcard.sqlite3-wal` and `passcard.sqlite3-shm`, put a copy in place of `passcard.sqlite3` (owned by user 10001), and start it again. A copy holds the same secrets as the database: Pass links, names and messages. Keep it private.

## Security

- Strict CSP: `default-src 'none'`, same-origin styles and images only. No scripts on public pages except the forms' own spam check; the Owner app allows only its own same-origin script.
- Owner: passkeys only, with user verification. Session tokens are stored hashed; cookies are `__Host-`, HttpOnly, Secure and SameSite=Strict. State changes require a same-origin `Origin`. Setup, recovery and passkey attempts are rate-limited per IP.
- Tests fail if a page loads anything from another origin, contains a `<script>`, or shows Full-only content.
- The container image is `scratch` with a non-root user. Run it with a read-only root filesystem.

Report vulnerabilities privately through GitHub's "Report a vulnerability" on this repository.

## License

[MIT](LICENSE)

Fonts: [IBM Plex](https://github.com/IBM/plex) by IBM, under the [SIL Open Font License](internal/web/static/plex-license.txt), served by the site itself.
