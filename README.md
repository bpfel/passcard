# passcard

A self-hosted digital business card with tiered access.

- **Card**: a public, minimal page about one person, at their own address, in several languages.
- **CV**: the public summary of their career.
- *Coming:* a private **Full** tier behind revocable personal **Passes**, access requests, QR sharing, an Owner PWA, and a small game.

Go and SQLite in a single binary. No third-party scripts, fonts or trackers, and no JavaScript on the public pages so far.

## Run the example

```sh
docker build -t passcard .
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/example/content:/content:ro" passcard
# open http://127.0.0.1:8080
```

Or with Go 1.27+:

```sh
PASSCARD_CONTENT=example/content PASSCARD_LISTEN=127.0.0.1:8080 go run ./cmd/passcard
```

## Your own card

1. Copy `example/content/` into a **private** repository and make it yours ([content format](docs/content-format.md)).
2. Draw an avatar as a text grid and convert it: `tools/pixel2svg.py avatar.txt -o avatar.svg --png preview.png`.
3. Run the container with your content directory mounted read-only at `/content`, behind a TLS-terminating reverse proxy (Caddy, nginx). Bind it to `127.0.0.1` only.

One installation serves one person. There are no accounts or multi-tenancy.

## Configuration

| Variable | Default | |
|---|---|---|
| `PASSCARD_CONTENT` | `/content` | Content directory. |
| `PASSCARD_LISTEN` | `:8080` | Listen address. |

`passcard healthcheck` exits 0 if the server answers on `/healthz`, for container health checks in an image with no shell.

## Security

- Strict CSP: `default-src 'none'`, same-origin styles and images only, no scripts.
- Tests fail if a page loads anything from another origin, contains a `<script>`, or shows Full-only content.
- The container image is `scratch` with a non-root user. Run it with a read-only root filesystem.

Report vulnerabilities privately through GitHub's "Report a vulnerability" on this repository.

## License

[MIT](LICENSE)
