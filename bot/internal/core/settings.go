package core

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/disgoorg/snowflake/v2"
)

// Settings stores per-server configuration with a small in-memory cache,
// so hot paths (every message, every command) do not hit the database.
type Settings struct {
	db *sql.DB

	mu       sync.RWMutex
	language map[snowflake.ID]string
	modules  map[snowflake.ID]map[string]bool
}

// NewSettings creates a settings store on top of db.
func NewSettings(db *sql.DB) *Settings {
	return &Settings{
		db:       db,
		language: map[snowflake.ID]string{},
		modules:  map[snowflake.ID]map[string]bool{},
	}
}

// Language returns the language forced for a server, or "" when users keep their own.
func (s *Settings) Language(ctx context.Context, guildID snowflake.ID) (string, error) {
	s.mu.RLock()
	lang, ok := s.language[guildID]
	s.mu.RUnlock()
	if ok {
		return lang, nil
	}

	var value sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT language FROM guild_settings WHERE guild_id = ?`, int64(guildID)).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	s.mu.Lock()
	s.language[guildID] = value.String
	s.mu.Unlock()
	return value.String, nil
}

// SetLanguage forces a language for a server; "" goes back to each user's own language.
func (s *Settings) SetLanguage(ctx context.Context, guildID snowflake.ID, lang string) error {
	value := sql.NullString{String: lang, Valid: lang != ""}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO guild_settings (guild_id, language) VALUES (?, ?)
		ON CONFLICT (guild_id) DO UPDATE SET language = excluded.language, updated_at = unixepoch()`,
		int64(guildID), value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.language[guildID] = lang
	s.mu.Unlock()
	return nil
}

// ModuleEnabled reports whether a module is on in a server, using def when the server never chose.
func (s *Settings) ModuleEnabled(ctx context.Context, guildID snowflake.ID, module string, def bool) (bool, error) {
	s.mu.RLock()
	if mods, ok := s.modules[guildID]; ok {
		enabled, set := mods[module]
		s.mu.RUnlock()
		if !set {
			return def, nil
		}
		return enabled, nil
	}
	s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx, `SELECT module, enabled FROM guild_modules WHERE guild_id = ?`, int64(guildID))
	if err != nil {
		return def, err
	}
	defer rows.Close()

	mods := map[string]bool{}
	for rows.Next() {
		var name string
		var enabled bool
		if err = rows.Scan(&name, &enabled); err != nil {
			return def, err
		}
		mods[name] = enabled
	}
	if err = rows.Err(); err != nil {
		return def, err
	}

	s.mu.Lock()
	s.modules[guildID] = mods
	s.mu.Unlock()

	if enabled, set := mods[module]; set {
		return enabled, nil
	}
	return def, nil
}

// SetModuleEnabled switches a module on or off in a server.
func (s *Settings) SetModuleEnabled(ctx context.Context, guildID snowflake.ID, module string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO guild_modules (guild_id, module, enabled) VALUES (?, ?, ?)
		ON CONFLICT (guild_id, module) DO UPDATE SET enabled = excluded.enabled`,
		int64(guildID), module, enabled)
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.modules, guildID) // reloaded on next read
	s.mu.Unlock()
	return nil
}
