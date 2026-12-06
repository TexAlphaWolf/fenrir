// Package general provides basic commands that are always available.
package general

import (
	"fmt"
	"runtime"
	"time"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

// RepositoryURL is shown in /about.
const RepositoryURL = "https://github.com/TexAlphaWolf/fenrir"

// Module implements core.Module.
type Module struct {
	app *core.App
}

// New creates the general module.
func New(app *core.App) *Module { return &Module{app: app} }

func (m *Module) Name() string         { return "general" }
func (m *Module) Toggleable() bool     { return false }
func (m *Module) DefaultEnabled() bool { return true }

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	return []discord.ApplicationCommandCreate{
		discord.SlashCommandCreate{
			Name:                     "ping",
			Description:              tr.T("en", "cmd.ping.desc"),
			DescriptionLocalizations: tr.Localizations("cmd.ping.desc"),
		},
		discord.SlashCommandCreate{
			Name:                     "about",
			Description:              tr.T("en", "cmd.about.desc"),
			DescriptionLocalizations: tr.Localizations("cmd.about.desc"),
		},
	}
}

func (m *Module) Register(r handler.Router) {
	r.Command("/ping", m.ping)
	r.Command("/about", m.about)
}

func (m *Module) ping(e *handler.CommandEvent) error {
	latency := e.Client().Gateway.Latency().Round(time.Millisecond)
	return e.CreateMessage(discord.MessageCreate{
		Content: m.app.T(e, "ping.reply", i18n.Vars{"latency": latency.String()}),
	})
}

func (m *Module) about(e *handler.CommandEvent) error {
	lang := m.app.EventLang(e)
	tr := m.app.I18n
	uptime := time.Since(m.app.StartedAt).Round(time.Second)

	embed := discord.Embed{
		Title:       m.app.Emojis.Get("fenrir") + " Fenrir",
		Description: tr.T(lang, "about.description"),
		Color:       core.ColorPrimary,
		Fields: []discord.EmbedField{
			{Name: tr.T(lang, "about.version"), Value: m.app.Version, Inline: ptr(true)},
			{Name: tr.T(lang, "about.uptime"), Value: uptime.String(), Inline: ptr(true)},
			{Name: tr.T(lang, "about.servers"), Value: fmt.Sprint(e.Client().Caches.GuildsLen()), Inline: ptr(true)},
			{Name: tr.T(lang, "about.stack"), Value: fmt.Sprintf("Go %s · disgo %s", runtime.Version()[2:], disgo.Version), Inline: ptr(true)},
			{Name: tr.T(lang, "about.license"), Value: "AGPL-3.0", Inline: ptr(true)},
			{Name: tr.T(lang, "about.source"), Value: RepositoryURL},
		},
	}
	return e.CreateMessage(discord.MessageCreate{Embeds: []discord.Embed{embed}})
}

func ptr[T any](v T) *T { return &v }
