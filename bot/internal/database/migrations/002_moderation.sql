-- Fenrir schema v2 (Beta3): moderation cases and the mod-log channel.

-- Every moderation action is a case, numbered per server (#1, #2, ...).
CREATE TABLE mod_cases (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    guild_id         INTEGER NOT NULL,
    case_number      INTEGER NOT NULL,
    action           TEXT    NOT NULL,   -- ban, unban, kick, timeout, untimeout, warn, purge
    target_id        INTEGER NOT NULL,
    moderator_id     INTEGER NOT NULL,
    reason           TEXT    NOT NULL DEFAULT '',
    duration_seconds INTEGER,            -- timeouts and temporary bans
    expires_at       INTEGER,            -- unix seconds; set for temporary bans
    resolved         INTEGER NOT NULL DEFAULT 0 CHECK (resolved IN (0, 1)), -- temporary ban already lifted
    created_at       INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (guild_id, case_number)
);
CREATE INDEX idx_mod_cases_target ON mod_cases (guild_id, target_id);
CREATE INDEX idx_mod_cases_expiry ON mod_cases (action, resolved, expires_at);

-- Channel where Fenrir posts every moderation case (NULL = off).
ALTER TABLE guild_settings ADD COLUMN modlog_channel_id INTEGER;
