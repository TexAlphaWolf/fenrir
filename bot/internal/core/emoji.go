package core

import (
	"sync"

	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// fallbackEmojis are used when an application emoji has not been uploaded
// in the Developer Portal, so replies never show a broken emoji.
var fallbackEmojis = map[string]string{
	"fenrir":            "🐺",
	"fenrir_success":    "✅",
	"fenrir_error":      "❌",
	"fenrir_warning":    "⚠️",
	"fenrir_info":       "ℹ️",
	"fenrir_wolf_happy": "🐺",
	"fenrir_online":     "🟢",
	"fenrir_offline":    "🔴",
	"fenrir_level_up":   "🎉",
	"fenrir_trophy":     "🏆",
	"fenrir_tts_on":     "🔊",
	"fenrir_tts_off":    "⏹️",
	"fenrir_wave":       "👋",
	"fenrir_mic":        "🗣️",
	"fenrir_settings":   "⚙️",
	"fenrir_wolf_alpha": "👑",
	"fenrir_ban":        "🔨",
	"fenrir_kick":       "👢",
	"fenrir_timeout":    "⏳",
	"fenrir_warn":       "⚠️",
	"fenrir_unlock":     "🔓",
	"fenrir_trash":      "🗑️",
	"fenrir_log":        "📋",
	"fenrir_paw_check":  "✅",
	"fenrir_shield":     "🛡️",
	"fenrir_edit":       "✏️",
	"fenrir_role":       "🏷️",
	"fenrir_headphones": "🎧",
	"fenrir_paw_prints": "🐾",
}

// Emojis holds Fenrir's application emojis (uploaded in Developer Portal → Emojis).
type Emojis struct {
	mu       sync.RWMutex
	mentions map[string]string
}

// NewEmojis creates an empty registry: every lookup uses the fallback until Load runs.
func NewEmojis() *Emojis {
	return &Emojis{mentions: map[string]string{}}
}

// Load fetches the application's emojis from Discord. It returns how many were found.
func (e *Emojis) Load(client rest.Applications, appID snowflake.ID) (int, error) {
	list, err := client.GetApplicationEmojis(appID)
	if err != nil {
		return 0, err
	}
	mentions := make(map[string]string, len(list))
	for _, emoji := range list {
		if emoji.Name != "" {
			mentions[emoji.Name] = emoji.Mention()
		}
	}
	e.mu.Lock()
	e.mentions = mentions
	e.mu.Unlock()
	return len(mentions), nil
}

// Get returns the emoji called name, ready to put in a message, or its Unicode fallback.
func (e *Emojis) Get(name string) string {
	e.mu.RLock()
	mention, ok := e.mentions[name]
	e.mu.RUnlock()
	if ok {
		return mention
	}
	return fallbackEmojis[name]
}
