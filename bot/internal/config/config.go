// Package config loads Fenrir's runtime settings from environment variables.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// Config holds every setting Fenrir needs at startup.
type Config struct {
	// Token is the Discord bot token.
	Token string
	// DevGuildID, when set, registers slash commands only in that guild so
	// changes show up instantly while developing. Leave empty in production
	// to register them globally.
	DevGuildID snowflake.ID
	// DatabasePath is the SQLite database file.
	DatabasePath string
	// TTSURL is the base URL of the text-to-speech service.
	TTSURL string
	// LogLevel is one of debug, info, warn, error.
	LogLevel slog.Level
	// SyncCommands controls whether slash commands are pushed to Discord at startup.
	SyncCommands bool
}

// Load reads the configuration from the environment.
func Load() (Config, error) {
	cfg := Config{
		Token:        strings.TrimSpace(os.Getenv("DISCORD_TOKEN")),
		DatabasePath: getEnv("DATABASE_PATH", "data/fenrir.db"),
		TTSURL:       strings.TrimRight(getEnv("TTS_URL", "http://localhost:8000"), "/"),
		SyncCommands: true,
	}

	if cfg.Token == "" {
		return cfg, errors.New("DISCORD_TOKEN is not set")
	}

	appID, err := ApplicationIDFromToken(cfg.Token)
	if err != nil {
		return cfg, fmt.Errorf("DISCORD_TOKEN does not look like a bot token: copy it again from Developer Portal > Bot > Reset Token")
	}

	if raw := strings.TrimSpace(os.Getenv("DEV_GUILD_ID")); raw != "" {
		id, err := snowflake.Parse(raw)
		if err != nil {
			return cfg, fmt.Errorf("DEV_GUILD_ID is not a valid ID: %w", err)
		}
		if id == appID {
			return cfg, errors.New("DEV_GUILD_ID is set to Fenrir's Application ID, not to a server ID: " +
				"in Discord enable Developer Mode, right-click your test server and choose Copy Server ID")
		}
		cfg.DevGuildID = id
	}

	if raw := os.Getenv("SYNC_COMMANDS"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return cfg, fmt.Errorf("SYNC_COMMANDS must be true or false: %w", err)
		}
		cfg.SyncCommands = v
	}

	if err := cfg.LogLevel.UnmarshalText([]byte(getEnv("LOG_LEVEL", "info"))); err != nil {
		return cfg, fmt.Errorf("LOG_LEVEL: %w", err)
	}

	return cfg, nil
}

// ApplicationIDFromToken reads the bot's ID from the first part of its token,
// which is the ID encoded in base64.
func ApplicationIDFromToken(token string) (snowflake.ID, error) {
	part, _, ok := strings.Cut(token, ".")
	if !ok || part == "" {
		return 0, errors.New("malformed token")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(part, "="))
	if err != nil {
		return 0, err
	}
	return snowflake.Parse(string(raw))
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
