# passcard

A self-hosted digital business card that shows little to everyone and more to the people you choose.

- **What it does:** a public Card at your own address. Contact details, CV and your own extra pages only for holders of a **Pass**, a personal link you can revoke. Visitors without one can ask for access. You approve, revoke and see who looked from the **Owner app** on your phone.
- **How:** one Go binary with SQLite, run as a container behind your HTTPS proxy. Your words and pictures live in a content folder, read-only and kept in a private repository of your own. You sign in with passkeys only. No third-party scripts, fonts or trackers.

## Try it

```sh
docker build -t passcard .
docker run --rm -p 127.0.0.1:8080:8080 -e PASSCARD_BASE_URL=http://localhost:8080 \
  -v "$PWD/example/content:/content:ro" -v passcard-data:/data passcard
# http://localhost:8080, Owner app at /owner/ with the code from:
docker run --rm -v passcard-data:/data alpine cat /data/setup-code.txt
```

Or with Go 1.27+: `PASSCARD_CONTENT=example/content PASSCARD_DATA=/tmp/passcard PASSCARD_LISTEN=127.0.0.1:8080 go run ./cmd/passcard`

**[Read more](READMORE.md):** features, your own card, configuration, sign-in, Passes, backups, security. Content: [format](docs/content-format.md), [extras](docs/extras.md).

Report vulnerabilities privately through GitHub's "Report a vulnerability" on this repository.

## License

[MIT](LICENSE). Fonts: [IBM Plex](https://github.com/IBM/plex) by IBM, under the [SIL Open Font License](internal/web/static/plex-license.txt), served by the site itself.
