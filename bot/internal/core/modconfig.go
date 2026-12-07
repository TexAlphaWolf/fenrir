package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"

	"github.com/disgoorg/snowflake/v2"
)

// ModuleConfig stores a module's per-server settings as JSON, with a cache in front.
// T is the module's settings struct; New returns its defaults.
type ModuleConfig[T any] struct {
	db     *sql.DB
	module string
	New    func() T

	mu    sync.RWMutex
	cache map[snowflake.ID]T
}

// NewModuleConfig creates a store for one module.
func NewModuleConfig[T any](db *sql.DB, module string, defaults func() T) *ModuleConfig[T] {
	return &ModuleConfig[T]{db: db, module: module, New: defaults, cache: map[snowflake.ID]T{}}
}

// Get returns the server's settings, or the defaults when it never saved any.
// Fields added in later versions keep their default value.
func (c *ModuleConfig[T]) Get(ctx context.Context, guildID snowflake.ID) (T, error) {
	c.mu.RLock()
	v, ok := c.cache[guildID]
	c.mu.RUnlock()
	if ok {
		return v, nil
	}

	v = c.New()
	var raw string
	err := c.db.QueryRowContext(ctx, `SELECT config FROM module_config WHERE guild_id = ? AND module = ?`,
		int64(guildID), c.module).Scan(&raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return v, err
	default:
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return c.New(), err
		}
	}
	c.mu.Lock()
	c.cache[guildID] = v
	c.mu.Unlock()
	return v, nil
}

// Update loads the settings, lets change modify them and saves the result.
func (c *ModuleConfig[T]) Update(ctx context.Context, guildID snowflake.ID, change func(*T)) (T, error) {
	current, err := c.Get(ctx, guildID)
	if err != nil {
		return current, err
	}
	// Work on a deep copy, so slices shared with the cached value are never modified in place.
	raw, err := json.Marshal(current)
	if err != nil {
		return current, err
	}
	v := c.New()
	if err = json.Unmarshal(raw, &v); err != nil {
		return current, err
	}
	change(&v)
	if raw, err = json.Marshal(v); err != nil {
		return v, err
	}
	if _, err = c.db.ExecContext(ctx, `
		INSERT INTO module_config (guild_id, module, config) VALUES (?, ?, ?)
		ON CONFLICT (guild_id, module) DO UPDATE SET config = excluded.config, updated_at = unixepoch()`,
		int64(guildID), c.module, string(raw)); err != nil {
		return v, err
	}
	c.mu.Lock()
	c.cache[guildID] = v
	c.mu.Unlock()
	return v, nil
}
