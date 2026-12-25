# neo

A WhatsApp bot written in Rust using [whatsapp-rust](https://github.com/oxidezap/whatsapp-rust). It downloads media, creates stickers, manages group features, and includes an embedded Axum admin dashboard with SQLite persistence.

## Requirements

- Docker and Docker Compose, or Rust (edition 2024 / stable)
- `ffmpeg` on `PATH` for audio/video/sticker conversion

## Run

```sh
cp .env.example .env
# Set PB_ADMIN_PASSWORD in .env
mkdir -p data
docker compose up -d
```

Open <http://localhost:8090/_/>, sign in with `PB_ADMIN_EMAIL` and `PB_ADMIN_PASSWORD`, then select **Start**. Scan the QR code if prompted. Keep `data/` mounted to preserve the WhatsApp session and bot data.

To run from source, install Rust and `ffmpeg`, then run:

```sh
cargo run --release
```

The bot starts stopped. Open the dashboard and press **Start** to pair it.

## Commands

The bot accepts `!`, `/`, or `.` as a prefix. Run `/help` for the full list and `/guide <command>` for usage details. Downloads require `MONO_API_KEY`; `/quote` requires `QUOTE_URL`.

| Command | What it does |
| --- | --- |
| `/download` | Downloads supported YouTube, Facebook, TikTok, or Instagram links; accepts `--doc` / `-d` |
| `/ytsearch` | Searches YouTube and downloads a selected result |
| `/playlist` | Browses and downloads a YouTube playlist one page at a time |
| `/sticker` | Creates stickers from photos or videos; `-a` adds video audio |
| `/meme` | Adds top and bottom text to a photo |
| `/quote` | Creates a quote sticker |
| `/afk` | Marks you away until your next message |
| `/filter` | Manages group keyword auto-replies |
| `/enable`, `/disable` | Toggles group welcome, leave, and anti-revoke features (admins) |
| `/set`, `/status` | Changes greeting text and checks group feature status |
| `/broadcast` | Sends a message to recorded chats; `-g` targets groups only (bot account) |
| `/ping` | Shows response time |

## Configuration

`.env` is loaded automatically. See [`.env.example`](.env.example) for all options.

| Variable | Purpose |
| --- | --- |
| `SESSION_PATH` | WhatsApp session database; keep it on persistent storage |
| `PB_DATA_DIR` | Bot SQLite data directory (`neo.db`); keep it on persistent storage |
| `PB_HTTP_ADDR` | Dashboard address; empty disables the dashboard |
| `PB_ADMIN_EMAIL`, `PB_ADMIN_PASSWORD` | Initial dashboard admin credentials |
| `MONO_BASEURL`, `MONO_API_KEY` | Backend used by download commands |
| `QUOTE_URL` | Optional quote API endpoint |
| `STICKER_NAME`, `STICKER_PUBLISHER` | Default sticker metadata |

**Security:** The dashboard can read and modify stored chat IDs and phone numbers. Do not expose it publicly without TLS and a reverse proxy. Use a strong admin password.

## License

Licensed under the [GNU General Public License v3.0](LICENSE).
