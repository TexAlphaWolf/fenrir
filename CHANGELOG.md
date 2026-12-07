# Changelog

## v1.0.0-beta.5

### Added
- **AutoMod** (`/automod`): filters for spam, server invites, links (with allowed websites), banned words
  (with `*` wildcards), mass mentions and excessive capitals. Edited messages are checked too.
  Punishment: delete only, delete and warn, or delete and time out; optional timeout every N warnings.
  Staff (Manage Messages, Manage Server, Administrator), chosen roles and channels are ignored.
  Every action goes to the mod-log with the message. `/automod test` checks a text without acting,
  `/automod staff` lets AutoMod check staff too, so admins can try it with their own account.
- **Server logs** (`/logs`): edited and deleted messages (bulk deletions become one entry with a text file),
  joins (with a warning for accounts younger than 7 days), leaves, nickname and role changes, voice activity.
- **Welcome** (`/welcome`): welcome and goodbye messages with `{user}`, `{username}`, `{server}`, `{count}`,
  preview with `/welcome test`, and an automatic role (choosing a new one replaces the old one),
  given after Membership Screening when the server uses it.
- Clear message at startup when the privileged intents are not enabled in the Developer Portal.

### Changed
- Fenrir now needs the **Server Members** and **Message Content** privileged intents, and the **Manage Roles** permission
  (new invite permission integer `1099850443782`).

## v1.0.0-beta.4

### Changed
- Cases are now kept only for warnings, timeouts and bans, and numbered **per member and per type**
  (Warning #1, #2… · Timeout #1… · Ban #1…). Kicks, unbans, lifted timeouts and purges go to the mod-log only.
  Existing Beta3 history is migrated.
- `/warnings` shows a member's history grouped by type.
- Temporary bans are tracked separately, so deleting a case never leaves someone banned forever.

### Added
- Cases expire automatically: `/config cases expire_days` (default 90 days, 0 = never).
- `/cases view`, `/cases delete` (later cases are renumbered), `/cases reset` for a member and
  `/cases reset-all` for the whole server, with a confirmation button.
- `/config modlog` now posts a first message in the channel and explains which permissions are missing if it can't.

### Fixed
- "1 cases" and other singular/plural texts.
- `/purge` with a user now says that member has no recent messages, instead of mentioning the 14-day limit.

### Removed
- `/case`, replaced by `/cases view`.

## v1.0.0-beta.3

### Added
- Moderation module: `/ban` (permanent or temporary, optional message clean-up), `/unban`, `/kick`, `/timeout`, `/untimeout`, `/warn`, `/warnings`, `/case`, `/purge`.
- Numbered moderation cases per server, stored in the database.
- Temporary bans are lifted automatically, also after a restart.
- Members get a DM explaining the action and the reason.
- `/config modlog` to post every case in a channel.
- Role hierarchy checks: nobody can act on members at or above their own role or Fenrir's.

## v1.0.0-beta.2

### Added
- Fenrir's own application emojis in replies (upload them in Developer Portal → Emojis; standard emojis are used for any that are missing).
- `/tts voice` now lists all 28 English Kokoro voices, with search as you type.
- `.gitattributes`, so line endings are the same on Windows and Linux.

### Changed
- Command logs now show only the command, user, server, duration and errors. Interaction tokens are no longer written to the logs.

### Fixed
- A wrong `DEV_GUILD_ID` (for example the Application ID) or an invalid token now produces a clear message, and Fenrir waits instead of restarting in a loop until Discord rate-limits it.

## v1.0.0-beta.1

First test release.

### Added
- Modular core: modules with their own commands and events, switchable per server.
- Per-server settings stored in SQLite, with embedded migrations.
- Translations: English, Italian and German, following each member's Discord language or a server-wide choice.
- `/config language`, `/config module`, `/config modules`, `/config identity` (nickname, bio and avatar per server).
- `/ping` and `/about`.
- Levels: XP for messages with a 60-second cooldown, level-up messages, `/rank` with a rendered rank card, `/leaderboard`.
- Text-to-speech in voice channels with Kokoro English voices: `/tts join`, `leave`, `say`, `skip`, `voice`, `speed`.
- DAVE end-to-end encrypted voice through libdave.
- Docker Compose setup for the bot and the TTS service, and GitHub Actions CI.
- Privacy Policy, Terms of Service and app icon.
