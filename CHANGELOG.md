# Changelog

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
