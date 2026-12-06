-- Fenrir schema v3 (Beta4): cases numbered per member and per type, expiring cases,
-- temporary bans tracked on their own.

-- Only warnings, timeouts and bans are kept. Each member has their own numbering per type:
-- Warning #1, #2… · Timeout #1… · Ban #1…  Numbers close up when a case is deleted.
CREATE TABLE cases (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    guild_id         INTEGER NOT NULL,
    target_id        INTEGER NOT NULL,
    action           TEXT    NOT NULL CHECK (action IN ('warn', 'timeout', 'ban')),
    number           INTEGER NOT NULL,
    moderator_id     INTEGER NOT NULL,
    reason           TEXT    NOT NULL DEFAULT '',
    duration_seconds INTEGER,
    created_at       INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (guild_id, target_id, action, number)
);
CREATE INDEX idx_cases_created ON cases (guild_id, created_at);

-- Temporary bans waiting to be lifted. Separate from cases, so deleting a case
-- never leaves someone banned forever.
CREATE TABLE tempbans (
    guild_id   INTEGER NOT NULL,
    user_id    INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (guild_id, user_id)
);
CREATE INDEX idx_tempbans_expiry ON tempbans (expires_at);

-- Carry over the Beta3 history.
INSERT INTO cases (guild_id, target_id, action, number, moderator_id, reason, duration_seconds, created_at)
SELECT guild_id, target_id, action,
       ROW_NUMBER() OVER (PARTITION BY guild_id, target_id, action ORDER BY created_at, id),
       moderator_id, reason, duration_seconds, created_at
FROM mod_cases
WHERE action IN ('warn', 'timeout', 'ban');

INSERT OR REPLACE INTO tempbans (guild_id, user_id, expires_at)
SELECT guild_id, target_id, MAX(expires_at)
FROM mod_cases
WHERE action = 'ban' AND resolved = 0 AND expires_at IS NOT NULL
GROUP BY guild_id, target_id;

DROP TABLE mod_cases;

-- Days after which cases delete themselves. NULL = default (90), 0 = never.
ALTER TABLE guild_settings ADD COLUMN case_expiry_days INTEGER;
