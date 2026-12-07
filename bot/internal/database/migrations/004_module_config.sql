-- Fenrir schema v4 (Beta5): per-server configuration of AutoMod, logs and welcome,
-- stored as one JSON document per module so new options need no new migration.
CREATE TABLE module_config (
    guild_id   INTEGER NOT NULL,
    module     TEXT    NOT NULL,
    config     TEXT    NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (guild_id, module)
);
