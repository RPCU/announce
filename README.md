# Announcements

Messages for the top of a homepage: planned maintenance, outages, news.

- Presets fill in the common ones; any message can be saved as a preset.
- A message can have a start and an end. It leaves the homepage by itself, and
  can be shown ahead of its start.
- Messages can go to a Discord channel too, through a webhook:
  posted when they show, edited when they change or end.
- Writing needs a sign-in (OpenID Connect) and the admin group.
- `GET /feed` gives the messages to show, without a sign-in:

```json
{
  "messages": [
    {
      "kind": "maintenance",
      "title": "…",
      "body": "…",
      "link": "",
      "when": "Until 17:00 (Paris time)"
    }
  ]
}
```

`kind` is `info`, `maintenance` or `outage`; the worst comes first. RPCU's
homepage reads it with a Glance `custom-api` widget.

One static Go binary, standard library only, and one JSON file for the data.
Run a single replica.

## Settings

| Variable                      | Default               | Description                                                            |
| ----------------------------- | --------------------- | ---------------------------------------------------------------------- |
| `ANNOUNCE_PUBLIC_URL`         | required              | Address of the page, `https://…`. Sign-in returns to `/auth/callback`. |
| `ANNOUNCE_OIDC_ISSUER`        | required              | OpenID Connect provider.                                               |
| `ANNOUNCE_OIDC_CLIENT_ID`     | required              |                                                                        |
| `ANNOUNCE_OIDC_CLIENT_SECRET` | required              | Also encrypts the sessions: changing it signs everyone out.            |
| `ANNOUNCE_ADMIN_GROUP`        | required              | Value of the `groups` claim that may write.                            |
| `ANNOUNCE_DISCORD_WEBHOOK`    |                       | Discord webhook. Empty: admins set it in the page.                     |
| `ANNOUNCE_TIMEZONE`           | `Europe/Paris`        | Time zone of the dates.                                                |
| `ANNOUNCE_DATA_FILE`          | `/data/announce.json` |                                                                        |
| `ANNOUNCE_LISTEN_PORT`        | `8080`                |                                                                        |
| `ANNOUNCE_DEMO`               | `false`               | Made-up messages in memory, no sign-in.                                |

## Development

```sh
devenv shell -- go run .   # demo data, http://127.0.0.1:8080
devenv shell -- go test ./...
```
