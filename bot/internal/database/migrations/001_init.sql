-- Fenrir schema v1 (Beta1)
-- Discord IDs (snowflakes) are stored as INTEGER: they always fit in a signed 64-bit value.

-- Per-server settings.
CREATE TABLE guild_settings (
    guild_id   INTEGER PRIMARY KEY,
    language   TEXT,                         -- NULL = follow each user's Discord language
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

-- Modules switched on or off per server. A missing row means "use the module default".
CREATE TABLE guild_modules (
    guild_id INTEGER NOT NULL,
    module   TEXT    NOT NULL,
    enabled  INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    PRIMARY KEY (guild_id, module)
);

-- Levels: experience earned per member per server.
CREATE TABLE member_xp (
    guild_id   INTEGER NOT NULL,
    user_id    INTEGER NOT NULL,
    xp         INTEGER NOT NULL DEFAULT 0,
    messages   INTEGER NOT NULL DEFAULT 0,
    last_xp_at INTEGER NOT NULL DEFAULT 0,   -- unix seconds of the last message that gave XP
    PRIMARY KEY (guild_id, user_id)
);
CREATE INDEX idx_member_xp_ranking ON member_xp (guild_id, xp DESC);

-- Text-to-speech preferences per member per server.
CREATE TABLE tts_preferences (
    guild_id INTEGER NOT NULL,
    user_id  INTEGER NOT NULL,
    voice    TEXT    NOT NULL,
    speed    REAL    NOT NULL DEFAULT 1.0,
    PRIMARY KEY (guild_id, user_id)
);
