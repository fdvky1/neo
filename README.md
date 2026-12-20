# neo

A WhatsApp bot written in Go on top of [whatsmeow](https://github.com/tulir/whatsmeow).
It downloads social media, builds stickers, quotes messages, runs group
auto-replies, and keeps a record of the chats it sees — all in one binary,
with an admin dashboard powered by an embedded [PocketBase](https://pocketbase.io).

## Run it

```bash
mkdir -p data
cp .env.example .env      # then edit it: at least PB_ADMIN_PASSWORD
docker compose up -d
```

Open `http://localhost:8090/_/`, log in with `PB_ADMIN_EMAIL` /
`PB_ADMIN_PASSWORD`, go to **Bot** and press **Start**. If no device is paired
yet, the QR to scan appears on that page. The session is saved in `data/`, so
the QR is only needed once: Start and Stop are remembered across restarts.

Without Compose, run the same image with `SESSION_PATH`, `PB_DATA_DIR`,
`PB_HTTP_ADDR`, `PB_ADMIN_EMAIL` and `PB_ADMIN_PASSWORD` set and `./data`
mounted. Upgrade with `docker compose pull && docker compose up -d`.

> **The dashboard has full read/write access to every JID and phone number the
> bot has seen.** Never expose it to the internet without TLS and a reverse
> proxy. Binding `127.0.0.1:8090` and proxying from there is the safe default.

## Commands

| Command | Aliases | What it does |
| --- | --- | --- |
| `/help` | `?`, `h`, `menu` | Lists every command |
| `/guide` | `panduan`, `cara`, `usage` | Full usage guide for one command |
| `/ping` | `test`, `tes`, `p` | Response time |
| `/youtube` | `yt`, `ytdl`, `ytmp3`, `ytmp4` | Download YouTube video/audio, or browse and download a playlist |
| `/ytsearch` | `yts`, `youtubesearch` | Search YouTube and pick a result to download |
| `/download` | `dl`, `unduh`, `mp3`, `mp4` | Detect the link and route it to the right downloader; `mp3` converts to audio |
| `/playlist` | `ytplaylist`, `yta`, `playlistdl` | Download every video on a playlist page |
| `/tiktok` | `tt`, `tk` | TikTok video or photo without watermark |
| `/instagram` | `ig` | Instagram photo or video |
| `/facebook` | `fb` | Facebook video or audio |
| `/sticker` | `s`, `stiker`, `sa` | Photo/video → sticker, with optional audio from the video |
| `/meme` | `mim` | Top/bottom text over a photo |
| `/quote` | `q`, `qc` | Sticker of a quoted chat message |
| `/afk` | `brb` | Mark yourself away with a reason (bare `brb <text>` works too) |
| `/filter` | `f` | Keyword auto-replies in groups (`add`, `del`, `list`) |
| `/enable` | `on`, `aktifkan` | Turns group features on: `welcome`, `leave`, `antirevoke`, or `both` (admin only) |
| `/disable` | `off`, `matikan` | Turns group features off (admin only) |
| `/set` | `atur`, `setting` | Changes the welcome/leave text (admin only) |
| `/status` | `stat` | Shows which features are on in this group |
| `/broadcast` | `bc` | One message to every recorded chat; `-g` for groups only. Bot account only |

Prefixes are `!`, `/` and `.`. `/filter`, `/enable`, `/disable`, `/set` and
`/status` are group-only; `/enable`, `/disable` and `/set` also require group
admin. Every downloader accepts `--doc` / `-d` to send the result as a document.

Replying `audio` or `mp3` to the YouTube format list skips the format code and
downloads the best playable audio (m4a, then mp3).

`/sticker`'s `sa` alias always asks for audio: a replied/sent video becomes a
sound sticker, while text or a non-video reply falls back to `/quote`.

### YouTube playlists

Send `/yt <playlist link>` (or `/playlist <link>`) and the bot shows the first
10 videos. Reply `next` / `prev` to page through, then `mp3` to download the
page's audio (sent as a document) or `mp4` to download the videos (sent as
videos), or `cancel` to stop. Videos are fetched one at a time with a 2-second
pause between downloads to avoid rate limits. A link that names a single video
(`v=…` / `youtu.be/…`) still opens the normal format picker even when it also
carries a `list=` parameter.

### Anti-revoke

`/enable antirevoke` makes the bot re-send any message a member deletes, with a
note naming who deleted it. Remembered messages live in the session SQLite
store (whatsmeow's retry buffer) for an hour, so they survive a restart.

### AFK

`/afk <reason>` — or simply typing `brb <reason>` — marks you away. Anyone who
mentions or replies to you gets your reason automatically, and your next
message clears the state with a welcome-back note.

### Greetings

`/enable welcome` posts a card when someone joins, `/enable leave` when someone
leaves, and `/enable both` for both; `/disable` takes the same arguments. The
text is the card's caption and supports `%number%`/`%user%` (the member's
number) and `%subject%` (the group name). Start it with `@%number%` to mention
the member. The card shows the member's push name when WhatsApp knows it, and
falls back to the phone number otherwise.

```text
/set welcome Halo @%number%, selamat datang di *%subject%*! 👋
/set leave Selamat jalan @%number% 👋
```

Cards are drawn in pure Go from embedded backgrounds and fonts (`x/image`),
so there is no canvas, cairo or external renderer to install. A failed avatar
lookup falls back to a placeholder, and a failed upload falls back to the text
alone.


## Dashboard

`http://localhost:8090/_/` is PocketBase's admin UI. Besides the collections
(`wa_users`, `wa_groups`, `filters`, `settings`), it has a **Bot** tab with the
Start/Stop/Log out controls, the pairing QR, the bot's name, status text and
profile picture, and a broadcast form. State is pushed over PocketBase's
realtime channel, so the page updates itself.

Broadcasting sends one text to every group and user in the database, with a
2-second gap per chat and a longer pause whenever WhatsApp starts rate limiting.
The section only appears while WhatsApp is connected. The **Groups only**
checkbox matches `/broadcast -g`; the draft and the checkbox are saved, so a
reload keeps them.

## Configuration

All values come from the environment; `.env` is loaded automatically. See
`.env.example` for the full list.

| Variable | Default | Meaning |
| --- | --- | --- |
| `SESSION_PATH` | — (required) | WhatsApp session store, e.g. `./data/session.db` |
| `PB_DATA_DIR` | `pb_data` | PocketBase data directory (`data.db`, logs, settings) |
| `PB_HTTP_ADDR` | empty (disabled) | Dashboard listen address, e.g. `0.0.0.0:8090` |
| `PB_ADMIN_EMAIL` | empty | Seeds the first superuser |
| `PB_ADMIN_PASSWORD` | empty | Password for that superuser |
| `MONO_BASEURL` | `https://mono.fdvky.me/api/v1` | Backend for the download commands |
| `MONO_API_KEY` | empty | Key for that backend ([mono.fdvky.me](https://mono.fdvky.me/)); without it the four download commands fail |
| `QUOTE_URL` | empty | [quote-api](https://github.com/LyoSU/quote-api) `/generate` endpoint; empty disables `/quote` |
| `STICKER_NAME` | `Bot` | Default sticker pack name |
| `STICKER_PUBLISHER` | `Bot` | Default sticker publisher |

Both `SESSION_PATH` and `PB_DATA_DIR` must live on a volume, or you re-scan the
QR and lose collected data on every redeploy.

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
go run .          # or: go build -o neo . && ./neo
```

The bot starts stopped; open the dashboard and press **Start** to pair.
`docker build -t neo .` builds the container image.

## Project layout

```
api/        Mono API client (downloads, picker sessions)
antirevoke/ Resends messages a member deletes
bot/        WhatsApp client lifecycle: start, stop, logout, pairing QR
cmds/       Commands: download, general, group, media, misc, minigame
context/    Per-message context: reply, send, download, upload, unwrap
core/       Command registry, middleware, permission checks
database/   PocketBase app, collections, tracking, filters, greetings, AFK
greeting/   Welcome/leave card rendering and sending
helper/     Sticker EXIF, media conversion (vips + ffmpeg)
msgcache/   Message cache for anti-revoke (session SQLite store)
web/        Admin UI extension and /api/bot routes
```
