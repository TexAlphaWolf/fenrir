package core

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/config"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

// Brand colours used in embeds.
const (
	ColorPrimary = 0x4FB3BF // glacier teal
	ColorError   = 0xE5534B
)

// App is the shared context handed to every module.
type App struct {
	Config    config.Config
	DB        *sql.DB
	I18n      *i18n.Translator
	Log       *slog.Logger
	Settings  *Settings
	Emojis    *Emojis
	Version   string
	StartedAt time.Time

	// Client is set once the Discord client is built, before the gateway opens.
	Client *bot.Client

	modules []Module
}

// NewApp builds the shared context.
func NewApp(cfg config.Config, db *sql.DB, tr *i18n.Translator, log *slog.Logger, version string) *App {
	app := &App{
		Config:    cfg,
		DB:        db,
		I18n:      tr,
		Log:       log,
		Settings:  NewSettings(db),
		Emojis:    NewEmojis(),
		Version:   version,
		StartedAt: time.Now(),
	}
	tr.Emoji = app.Emojis.Get
	return app
}

// SetModules records the loaded modules (used by /config and the enable guard).
func (a *App) SetModules(mods []Module) { a.modules = mods }

// Modules returns the loaded modules.
func (a *App) Modules() []Module { return a.modules }

// Module returns a loaded module by name.
func (a *App) Module(name string) (Module, bool) {
	for _, m := range a.modules {
		if m.Name() == name {
			return m, true
		}
	}
	return nil, false
}

// Lang picks the reply language: the server's forced language if any, otherwise the user's Discord language.
func (a *App) Lang(ctx context.Context, guildID *snowflake.ID, userLocale discord.Locale) string {
	if guildID != nil {
		if lang, err := a.Settings.Language(ctx, *guildID); err == nil && lang != "" {
			return lang
		}
	}
	return a.I18n.FromLocale(userLocale)
}

// EventLang is Lang for an interaction.
func (a *App) EventLang(e *handler.CommandEvent) string {
	return a.Lang(e.Ctx, e.GuildID(), e.Locale())
}

// T translates key for the user of an interaction.
func (a *App) T(e *handler.CommandEvent, key string, vars ...i18n.Vars) string {
	return a.I18n.T(a.EventLang(e), key, vars...)
}

// Ephemeral replies with a message only the user can see.
func Ephemeral(e *handler.CommandEvent, content string) error {
	return e.CreateMessage(discord.MessageCreate{Content: content, Flags: discord.MessageFlagEphemeral})
}

// ErrorEmbed replies with a red, private embed.
func (a *App) ErrorEmbed(e *handler.CommandEvent, text string) error {
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{Description: a.Emojis.Get("fenrir_warning") + " " + text, Color: ColorError}},
		Flags:  discord.MessageFlagEphemeral,
	})
}

// RequireModule wraps a handler so it only runs when the module is enabled in the server.
func (a *App) RequireModule(m Module, h handler.CommandHandler) handler.CommandHandler {
	return func(e *handler.CommandEvent) error {
		guildID := e.GuildID()
		if guildID == nil {
			return a.ErrorEmbed(e, a.T(e, "common.guild_only"))
		}
		enabled, err := a.Settings.ModuleEnabled(e.Ctx, *guildID, m.Name(), m.DefaultEnabled())
		if err != nil {
			a.Log.Error("module check failed", slog.String("module", m.Name()), slog.Any("err", err))
			return a.ErrorEmbed(e, a.T(e, "common.error"))
		}
		if !enabled {
			return a.ErrorEmbed(e, a.T(e, "common.module_disabled", i18n.Vars{"module": m.Name()}))
		}
		return h(e)
	}
}

// GuildOnlyContexts limits a command to servers.
var GuildOnlyContexts = []discord.InteractionContextType{discord.InteractionContextTypeGuild}
