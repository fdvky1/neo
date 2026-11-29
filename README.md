# neo

A WhatsApp bot written in Go on top of [whatsmeow](https://github.com/tulir/whatsmeow).
It downloads social media, builds stickers, quotes messages, runs group
auto-replies, and keeps a record of the chats it sees — all in one binary,
with an admin dashboard powered by an embedded [PocketBase](https://pocketbase.io).

## Features

| Command | Aliases | What it does |
| --- | --- | --- |
| `/help` | `?`, `h`, `menu` | Lists every command |
| `/guide` | `panduan`, `cara`, `usage` | Full usage guide for one command |
| `/ping` | `test`, `tes`, `p` | Response time |
| `/youtube` | `yt`, `ytdl` | Download YouTube video or audio |
| `/tiktok` | `tt`, `tk` | TikTok video or photo without watermark |
| `/instagram` | `ig` | Instagram photo or video |
| `/facebook` | `fb` | Facebook video or audio |
| `/sticker` | `s`, `stiker` | Photo/video → sticker, with optional audio from the video |
| `/quote` | `q`, `qc` | Sticker of a quoted chat message |
| `/filter` | `f` | Keyword auto-replies in groups (`add`, `del`, `list`) |

Prefixes are `!`, `/` and `.`. `/filter` is group-only.

The bot also records every group it is in (`wa_groups`) and everyone who runs
a command (`wa_users`) — phone-number JID, LID and push name — so the data is
browsable and editable in the dashboard.

## Quick start with Docker

The published image is `ghcr.io/fdvky1/neo:latest`.

```bash
mkdir -p data
cp .env.example .env      # then edit it: at least PB_ADMIN_PASSWORD
docker compose up -d
docker logs -f neo        # scan the QR code with WhatsApp
```

That is it. `docker-compose.yml` in this repo uses the published image, keeps
`./data` on a volume, and publishes the dashboard on port 8090.

### Without Compose

```bash
docker run -d --name neo \
  --restart unless-stopped \
  -v "$PWD/data:/app/data" \
  -p 8090:8090 \
  -e SESSION_PATH=/app/data/session.db \
  -e PB_DATA_DIR=/app/data/pb \
  -e PB_HTTP_ADDR=0.0.0.0:8090 \
  -e PB_ADMIN_EMAIL=admin@example.com \
  -e PB_ADMIN_PASSWORD=change-me \
  ghcr.io/fdvky1/neo:latest
```

Then `docker logs -f neo` and scan the QR code. The session is saved in
`data/session.db`, so the QR only appears once.

To upgrade:

```bash
docker compose pull && docker compose up -d
```

## Dashboard

Once `PB_HTTP_ADDR` is set, PocketBase's admin UI is available at
`http://localhost:8090/_/`. Log in with `PB_ADMIN_EMAIL` /
`PB_ADMIN_PASSWORD` (the account is created on first start).

Collections:

| Collection | Fields | Notes |
| --- | --- | --- |
| `wa_users` | `jid`, `lid`, `push_name` | Everyone who has run a command |
| `wa_groups` | `jid`, `lid`, `name` | Every group the bot is in |
| `filters` | `group_id`, `key`, `content` | Auto-replies, unique per group + key |

`wa_users` and `wa_groups` are prefixed because PocketBase reserves `users`
for its own auth collection.

> **The dashboard has full read/write access to every JID and phone number the
> bot has seen.** Never expose it to the internet without TLS and a reverse
> proxy. Binding `127.0.0.1:8090` and proxying from there is the safe default.

## Configuration

All values come from the environment; `.env` is loaded automatically when the
process starts (Docker Compose reads it too). See `.env.example`.

| Variable | Default | Meaning |
| --- | --- | --- |
| `SESSION_PATH` | — (required) | WhatsApp session store, e.g. `./data/session.db` |
| `PB_DATA_DIR` | `pb_data` | PocketBase data directory (`data.db`, logs, settings) |
| `PB_HTTP_ADDR` | empty (disabled) | Dashboard listen address, e.g. `0.0.0.0:8090` |
| `PB_ADMIN_EMAIL` | empty | Seeds the first superuser |
| `PB_ADMIN_PASSWORD` | empty | Password for that superuser |
| `MONO_BASEURL` | `https://mono.fdvky.me/api/v1` | Backend for the download commands |
| `MONO_API_KEY` | empty | Key for that backend — see below |
| `QUOTE_URL` | empty | Quote renderer URL — see below |
| `STICKER_NAME` | `Bot` | Default sticker pack name |
| `STICKER_PUBLISHER` | `Bot` | Default sticker publisher |

Both `SESSION_PATH` and `PB_DATA_DIR` must live on a volume. Without one you
will re-scan the QR code and lose collected data on every redeploy.

### Getting a Mono API key

The download commands (`/youtube`, `/tiktok`, `/instagram`, `/facebook`) go
through [mono.fdvky.me](https://mono.fdvky.me/). Create an account there, copy
the API key from your account page (or regenerate it), and put it in
`MONO_API_KEY`. Without a key those four commands fail; everything else
(`/ping`, `/sticker`, `/quote`, `/filter`, `/help`) works without it.

### Running quote-api

[LyoSU/quote-api](https://github.com/LyoSU/quote-api) serves `/quote`. Set
`QUOTE_URL` to its `/generate` endpoint, e.g.
`http://quote-api:3000/generate`. Leave it empty and `/quote` replies that the
feature is not configured.

## Build from source

Requirements: Go 1.27+, `libvips` (and `pkg-config` finding it), plus `ffmpeg`
at runtime for media conversion.

```bash
# macOS
brew install vips ffmpeg pkg-config libarchive

# Debian/Ubuntu
sudo apt install libvips-dev pkg-config ffmpeg
```

```bash
go mod download
go run .          # or: go build -o neo . && ./neo
```

`main.go` prints a QR code on first run; scan it with WhatsApp and the session
is stored at `SESSION_PATH`.

Container build:

```bash
docker build -t neo .
```

## Project layout

```
api/        Mono API client (downloads, KBBI, thesaurus)
cmds/       Commands: download, general, group, media, misc, minigame
context/    Per-message context: reply, send, download, upload
core/       Command registry, middleware, permission checks
database/   PocketBase app, collections, tracking, filters
helper/     Sticker EXIF, media conversion (vips + ffmpeg)
util/       Message parsing helpers
```
