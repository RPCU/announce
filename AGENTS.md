# AGENTS.md

- Go, standard library only. No build step for the page: plain CSS and one
  JavaScript module in `web/static`, embedded.
- `internal/message` has the rules (what shows and when, presets) and the JSON
  file, `internal/discord` the Discord posts, `internal/auth` the sign-in, `internal/server` the page, API and feed.

## Check

```sh
devenv shell -- bash -c 'gofumpt -l . && go vet ./... && go test -race ./...'
```

## Rules

- `/feed` is public: only what shows right now, never who wrote it or what is
  planned. Every other route goes through `private` (admins only) and is in
  `TestAdminsOnly`.
- atlas' Glance widget (`clusters/production/glance/glance.yml`) reads the
  feed's fields: change both together.
- The Discord webhook is a secret in the data file: never in a reply, a log or an
  error. Only Discord's own addresses are accepted. Posts tag nobody.
- Links must be `https://`: they end up on a public page.
- One replica: the data is one file. During an update the new process waits for
  the old one (`message.Lock`).
- OpenChoreo alerts on any `ERROR` log line: use Warn unless the app stops.
- The CSP allows no inline script or style. Texts go through `textContent`.
- The palette is the RPCU homepage's. Check dark, light and mobile.
- `workload.yaml` has no `visibility: external` on purpose, it would publish a
  public address. Its port must match `ANNOUNCE_LISTEN_PORT`.
- Pushing to `main` builds `zot.rpcu.io/public/announce:<8-char SHA>`.
  Promotion to `public`, the production cluster, is manual. See hestia.
