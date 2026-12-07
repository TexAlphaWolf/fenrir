# Fenrir Privacy Policy

_Last updated: 7 December 2026 (AutoMod, server logs, welcome)_

This policy explains what data the Fenrir Discord bot ("Fenrir") stores, why, and how you can have it removed.
Fenrir is an open-source project run by TexAlphaWolf, based in Italy. Its full source code is public at
<https://github.com/TexAlphaWolf/fenrir>, so you can check exactly what it does.

## What Fenrir stores

| Data | Why | When |
|---|---|---|
| Server ID, chosen language, enabled modules | To apply each server's settings | When an admin uses `/config` |
| Your user ID, XP total, number of messages counted, time of your last XP gain | To run the levels system (`/rank`, `/leaderboard`) | When you send messages in a server where the levels module is on |
| If you are warned, timed out or banned: your user ID, the action, the moderator's user ID (or Fenrir's, for AutoMod), the reason and the duration | To keep a moderation history (`/warnings`) that the server's staff can check | When a moderator or AutoMod warns, times out or bans you |
| Server settings for AutoMod, logs and welcome: channel and role IDs, banned words, allowed websites, welcome texts | To apply each server's choices | When an admin uses `/automod`, `/logs` or `/welcome` |
| Your user ID, chosen voice and reading speed | To remember your text-to-speech preferences | When you use `/tts voice` or `/tts speed` |

## What Fenrir does not store

- **The content of your messages, on disk.** Fenrir reads messages only to apply AutoMod (if the server turned it on) and to show
  edited or deleted messages in the server's log channel (if the server turned message logs on). For the logs, the text of recent
  messages is kept **in memory only, for at most 24 hours**, and is gone when Fenrir restarts. It is never written to the database.
  When AutoMod or the logs act on a message, its text is posted in that server's staff channel, where Discord keeps it like any other message.
- **Text-to-speech text and audio.** Text sent with `/tts say` is turned into audio on Fenrir's own server. Fenrir posts the text in the channel so everyone can see who said it, but keeps no copy of its own; the audio is played once and discarded.
- **Voice channel audio.** Fenrir joins voice channels deafened: it does not receive, record or transcribe anyone's voice.

Fenrir does not sell, share or use your data for advertising, and it does not send it to third-party AI or analytics services.

## Where the data is kept

Data is stored in a database on hardware operated by the developer in the European Union. Discord itself handles
your data under [Discord's Privacy Policy](https://discord.com/privacy).

## How long it is kept

Moderation cases are deleted automatically after 90 days, or after the period the server chose (a server can also keep them, or delete them at any time). Kicks, unbans and message purges are not stored by Fenrir; they are only posted in the server's mod-log channel, if it has one. Server settings and XP are kept while Fenrir is in the server. When Fenrir is removed from a server, its data
for that server can be deleted on request (automatic clean-up is planned for a future release).

## Your rights

Under the GDPR you can ask to see, correct or delete the data Fenrir holds about you. To do so, open an issue at
<https://github.com/TexAlphaWolf/fenrir/issues> (do not post personal data there; you will be contacted privately)
or contact the developer through the server where you use Fenrir.

## Changes

If this policy changes, the new version will be published at this address with a new date.
