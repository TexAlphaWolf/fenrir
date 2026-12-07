<p align="center"><img src="assets/fenrir-banner.png" alt="Fenrir, a wolf in front of the moon and mountains"></p>

# Fenrir

A guardian wolf for your Discord server: moderation, security, levels and voice, in one open-source bot.

> **Status: Beta 5.** The core of v1.0.0 is complete: moderation, AutoMod, server logs, welcome messages
> and auto-roles, levels with rank cards and English text-to-speech. Security features (anti-raid, anti-nuke)
> and social commands arrive in the next releases.

## Features

- **Modular core**: every feature is a module that server admins can turn on and off.
- **Per-server identity**: each server can give Fenrir its own nickname, bio and avatar.
- **Languages**: English, Italian and German. Fenrir follows each member's Discord language, or a language forced by the server.
- **Levels**: members earn XP for chatting (with an anti-spam cooldown), level up, and get a rendered rank card and a leaderboard.
- **Moderation**: ban (permanent or temporary), unban, kick, timeout, warn, purge. Warnings, timeouts and bans are kept per member and numbered per type (Warning #1, #2… · Timeout #1… · Ban #1…), expire after a configurable time and can be deleted or reset. Members get a DM, every action can be posted to a mod-log channel, and Fenrir respects the role hierarchy.
- **AutoMod**: removes spam, invites to other servers, links (with an allow-list), banned words, mass mentions and shouting. It can also warn or time out, and time out automatically every N warnings. Staff, chosen roles and channels are ignored (staff can be checked too, to test it).
- **Server logs**: edited and deleted messages (a purge becomes one entry with a file), members joining and leaving, nickname and role changes, voice channel activity.
- **Welcome**: welcome and goodbye messages with placeholders, and a role given automatically (after Membership Screening, if the server uses it).
- **Text-to-speech**: Fenrir joins your voice channel and reads text aloud with natural English voices (Kokoro). Voice is end-to-end encrypted with Discord's DAVE protocol.
- **Privileged intents**: Fenrir needs **Message Content** (AutoMod, message logs) and **Server Members** (welcome, auto-roles, member logs). Message text is only kept in memory, for at most 24 hours, and only in servers that turned message logs on.

## Architecture

```
┌──────────────────────┐   HTTP (internal)   ┌──────────────────────────┐
│  bot  (Go, disgo)    │ ──────────────────▶ │  tts  (Python, FastAPI)  │
│  modules · SQLite    │ ◀────────────────── │  Kokoro → Ogg/Opus       │
│  voice + DAVE        │     Opus packets    └──────────────────────────┘
└──────────┬───────────┘
           │ gateway + voice
           ▼
        Discord
```

- **bot/**: the Discord bot in Go, built on [disgo](https://github.com/disgoorg/disgo). Voice encryption uses [godave](https://github.com/disgoorg/godave), Go bindings to Discord's [libdave](https://github.com/discord/libdave).
- **tts/**: a small text-to-speech service around [Kokoro](https://github.com/thewh1teagle/kokoro-onnx). It returns 48 kHz Opus in 20 ms frames, so the bot forwards packets to Discord without re-encoding.

Both run as Docker containers; the TTS service is reachable only from the bot.

## Quick start (Docker)

You need [Docker](https://docs.docker.com/get-docker/) with Compose.

1. Create an application in the [Discord Developer Portal](https://discord.com/developers/applications), open **Bot** and copy the token.
2. In **Bot → Privileged Gateway Intents**, turn on **Server Members Intent** and **Message Content Intent**.
3. Invite the bot with the `bot` and `applications.commands` scopes and these permissions: View Channels, Send Messages, Embed Links, Attach Files, Read Message History, Connect, Speak,
   Change Nickname, Kick Members, Ban Members, Moderate Members, Manage Messages, Manage Roles (permission integer `1099850443782`).
   Put Fenrir's role above the roles it should be able to moderate or give.
4. Configure and start:

```bash
cp .env.example .env      # then put your token (and test server ID) in .env
docker compose up -d --build
docker compose logs -f
```

Optional: upload the images in `assets/emoji/` in *Developer Portal → Emojis* and Fenrir uses them in its replies (it falls back to standard emojis otherwise).

The first start downloads the Kokoro model (about 340 MB), so text-to-speech becomes available a few minutes after the bot comes online.

## Commands

| Command | What it does |
|---|---|
| `/ping` | Shows the gateway latency |
| `/about` | Version, uptime and links |
| `/config language` | Forces a language for the server, or lets members use their own |
| `/config module` | Turns a module on or off |
| `/config modules` | Lists the modules and their state |
| `/config identity` | Changes Fenrir's nickname, bio or avatar in this server only |
| `/config modlog [channel]` | Posts every moderation action in a channel (no channel = off); Fenrir checks it can write there |
| `/config cases <expire_days>` | Deletes cases automatically after N days (0 = never, default 90) |
| `/ban <user> [reason] [duration] [delete_messages]` | Bans a member; with a duration (e.g. `7d`) the ban lifts itself |
| `/unban <user> [reason]` | Lifts a ban |
| `/kick <user> [reason]` | Removes a member (they can rejoin) |
| `/timeout <user> <duration> [reason]` · `/untimeout` | Discord timeout, up to 28 days |
| `/warn <user> <reason>` | Formal warning, sent to the member by DM |
| `/warnings <user>` | A member's warnings, timeouts and bans |
| `/cases view` · `/cases delete <user> <type> <number>` | Shows or deletes one case; later ones are renumbered |
| `/cases reset <user>` · `/cases reset-all` | Deletes all cases of a member, or of the whole server (with confirmation, needs Manage Server) |
| `/purge <amount> [user]` | Deletes up to 100 recent messages (newer than 14 days) |
| `/automod status` | Shows the filters, punishment and exemptions |
| `/automod filter <filter> <on/off>` | Spam, invites, links, banned words, mentions, capitals (all off at first) |
| `/automod test <text>` | Shows which filter would remove a text, without acting |
| `/automod staff <check>` | Also check staff (handy for testing with your own account) |
| `/automod spam` · `/automod mentions` | Spam limit (messages in seconds, default 5 in 8) and maximum mentions |
| `/automod words add/remove/list` | Banned words; `*` matches word parts (`idiot*`) |
| `/automod links allow/remove` | Websites allowed when the links filter is on |
| `/automod punishment` · `/automod escalation` | Delete only, warn or time out; timeout every N warnings |
| `/automod exempt role/channel` | Roles and channels AutoMod ignores (run again to remove) |
| `/logs channel [channel]` | Channel for server logs (no channel = off); Fenrir checks it can write there |
| `/logs category <category> <on/off>` · `/logs status` | Messages, members, voice |
| `/welcome channel [channel]` | Where welcome and goodbye messages go |
| `/welcome join` · `/welcome leave` | Turns them on or off, with your own text: `{user}` `{username}` `{server}` `{count}` |
| `/welcome autorole [role]` | The role new members get; a new one replaces the old one, empty = none |
| `/welcome test` · `/welcome status` | Preview and settings |
| `/rank [user]` | Shows a rank card |
| `/leaderboard` | Shows the ten most active members |
| `/tts join` · `/tts leave` | Brings Fenrir into your voice channel, or sends it away |
| `/tts say <text>` | Reads text aloud (English) |
| `/tts skip` | Stops reading and clears the queue |
| `/tts voice` · `/tts speed` | Picks your voice (28 English voices, search as you type) and reading speed |

`/config`, `/automod`, `/logs` and `/welcome` are visible only to members with **Manage Server**, and moderation commands only to members with the matching permission (Ban, Kick, Moderate Members or Manage Messages). Admins can change this in *Server Settings → Integrations*.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `DISCORD_TOKEN` | — | Bot token (required) |
| `DEV_GUILD_ID` | — | Register commands only in this server, instantly. Leave empty for global commands |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `SYNC_COMMANDS` | `true` | Push slash commands to Discord at startup |
| `DATABASE_PATH` | `data/fenrir.db` (`/app/data/fenrir.db` in Docker) | SQLite database file |
| `TTS_URL` | `http://localhost:8000` (`http://tts:8000` in Docker) | TTS service address |
| `KOKORO_MODEL` | `fp32` | `fp32` (best quality) or `int8` (smaller, less RAM) |

## Development

The bot uses cgo for SQLite and libdave, so the easiest way to build it anywhere is Docker.
To work on it directly you need Go 1.26 or later, a C compiler and libdave
(see [godave's install scripts](https://github.com/disgoorg/godave#libdave-installation)).

```bash
cd bot
go vet ./...
go test ./...
go run ./cmd/fenrir
```

The TTS service needs Python 3.13 and ffmpeg:

```bash
cd tts
python -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt -r requirements-dev.txt
python -m pytest -q
uvicorn app.main:app --port 8000
```

### Project layout

```
bot/
  cmd/fenrir/          entry point
  internal/core/       shared app context, module contract, per-server settings
  internal/database/   SQLite + embedded migrations
  internal/i18n/       translations (locales/*.json)
  internal/audio/      Ogg/Opus packet reader
  internal/ttsclient/  client for the TTS service
  internal/modules/    general, settings, moderation (+ AutoMod), logs, welcome, levels, tts
tts/
  app/                 FastAPI service, Kokoro engine, text cleanup
```

Adding a feature means adding a module under `internal/modules/` and listing it in `buildModules`.

## Versioning

Test releases are tagged `vX.Y.Z-beta.N` from the `dev` branch; stable releases are tagged from `main`.
See [CHANGELOG.md](CHANGELOG.md).

## Privacy and terms

See the [Privacy Policy](PRIVACY.md) and [Terms of Service](TERMS.md).

## License

Fenrir is free software under the [GNU Affero General Public License v3.0](LICENSE).
If you run a modified version of Fenrir for other people, you must share your changes under the same license.
