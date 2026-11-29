# Deploy notes

## Environment

| Var | Required | Meaning |
| --- | --- | --- |
| `SESSION_PATH` | yes | WhatsApp session store, e.g. `data/session.db` |
| `PB_DATA_DIR` | no | PocketBase data directory (default `pb_data`). Holds `data.db`, logs, settings. |
| `PB_HTTP_ADDR` | no | Dashboard listen address, e.g. `0.0.0.0:8090`. Unset = no dashboard. |
| `PB_ADMIN_EMAIL` / `PB_ADMIN_PASSWORD` | no | Creates the first superuser if missing. Change the password after first login. |
| `LEGACY_DB_PATH` | no | Old GORM `bot.db`. Imported once into the `filters` collection if they are empty. |

`PB_DATA_DIR` and `SESSION_PATH` must both be on a volume, or logins and
collected data are lost on every redeploy.

## Dashboard

`http://<host>:8090/_/` is PocketBase's admin UI over the `wa_users`,
`wa_groups` and `filters` collections. It has full read/write access to every
JID and phone number the bot has seen — never expose it publicly without TLS
and a reverse proxy. Prefer binding `127.0.0.1:8090` and proxying from there.

Superuser credentials come from `PB_ADMIN_EMAIL`/`PB_ADMIN_PASSWORD` on first
start only; after that the record lives in `data.db`.

## Collections

Created automatically on first run and never touched again, so edits made in
the dashboard survive restarts:

- `wa_users` — `jid`, `lid`, `push_name` of everyone who ran a command.
- `wa_groups` — `jid`, `lid`, `name` of every group the bot is in.
- `filters` — `group_id`, `key`, `content` auto-replies (unique per group+key).

`wa_users`/`wa_groups` are prefixed because PocketBase reserves `users` for its
own auth collection.
