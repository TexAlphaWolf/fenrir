// Package levels gives members XP for being active and shows it on a rank card.
package levels

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg" // avatar decoding
	_ "image/png"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

const leaderboardSize = 10

// Module implements core.EventModule.
type Module struct {
	app   *core.App
	store *Store
	http  *http.Client
}

// New creates the levels module.
func New(app *core.App) *Module {
	return &Module{app: app, store: NewStore(app.DB), http: &http.Client{Timeout: 10 * time.Second}}
}

func (m *Module) Name() string         { return "levels" }
func (m *Module) Toggleable() bool     { return true }
func (m *Module) DefaultEnabled() bool { return true }

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	return []discord.ApplicationCommandCreate{
		discord.SlashCommandCreate{
			Name:                     "rank",
			Description:              tr.T("en", "cmd.rank.desc"),
			DescriptionLocalizations: tr.Localizations("cmd.rank.desc"),
			Contexts:                 core.GuildOnlyContexts,
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionUser{
					Name:                     "user",
					Description:              tr.T("en", "cmd.rank.user"),
					DescriptionLocalizations: tr.Localizations("cmd.rank.user"),
				},
			},
		},
		discord.SlashCommandCreate{
			Name:                     "leaderboard",
			Description:              tr.T("en", "cmd.leaderboard.desc"),
			DescriptionLocalizations: tr.Localizations("cmd.leaderboard.desc"),
			Contexts:                 core.GuildOnlyContexts,
		},
	}
}

func (m *Module) Register(r handler.Router) {
	r.Command("/rank", m.app.RequireModule(m, m.rank))
	r.Command("/leaderboard", m.app.RequireModule(m, m.leaderboard))
}

func (m *Module) Listeners() []bot.EventListener {
	return []bot.EventListener{bot.NewListenerFunc(m.onMessage)}
}

// onMessage gives XP for messages. It needs only the Guild Messages intent:
// Fenrir never reads message content for levels.
func (m *Module) onMessage(e *events.GuildMessageCreate) {
	if e.Message.Author.Bot || e.Message.Author.System || e.Message.WebhookID != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	enabled, err := m.app.Settings.ModuleEnabled(ctx, e.GuildID, m.Name(), m.DefaultEnabled())
	if err != nil || !enabled {
		return
	}

	before, after, awarded, err := m.store.AwardMessage(ctx, e.GuildID, e.Message.Author.ID)
	if err != nil {
		m.app.Log.Error("award xp", slog.Any("err", err))
		return
	}
	if !awarded || after.Level <= before.Level {
		return
	}

	lang := i18n.Fallback
	if forced, err := m.app.Settings.Language(ctx, e.GuildID); err == nil && forced != "" {
		lang = forced
	}
	text := m.app.I18n.T(lang, "levels.level_up", i18n.Vars{"user": e.Message.Author.Mention(), "level": after.Level})
	if _, err = e.Client().Rest.CreateMessage(e.ChannelID, discord.MessageCreate{
		Content:         text,
		AllowedMentions: &discord.AllowedMentions{Users: []snowflake.ID{e.Message.Author.ID}},
	}); err != nil {
		m.app.Log.Warn("level up message", slog.Any("err", err))
	}
}

func (m *Module) rank(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	user := e.User()
	if u, ok := data.OptUser("user"); ok {
		user = u
	}
	if user.Bot {
		return m.app.ErrorEmbed(e, m.app.T(e, "levels.no_bots"))
	}

	// Rendering and downloading the avatar can take longer than Discord's 3 second limit.
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}

	member, rank, err := m.store.Get(e.Ctx, *e.GuildID(), user.ID)
	if err != nil {
		m.app.Log.Error("get xp", slog.Any("err", err))
		return m.fail(e)
	}
	progress := ProgressFromXP(member.XP)

	name := user.EffectiveName()
	if resolved, ok := data.OptMember("user"); ok && resolved.Nick != nil && *resolved.Nick != "" {
		name = *resolved.Nick
	} else if user.ID == e.User().ID && e.Member() != nil && e.Member().Nick != nil && *e.Member().Nick != "" {
		name = *e.Member().Nick
	}

	lang := m.app.EventLang(e)
	png, err := RenderPNG(Card{
		Name:       name,
		Avatar:     m.fetchAvatar(e.Ctx, user),
		Level:      progress.Level,
		Rank:       rank,
		Current:    progress.Current,
		Required:   progress.Required,
		RankLabel:  strings.ToUpper(m.app.I18n.T(lang, "levels.card.rank")),
		LevelLabel: strings.ToUpper(m.app.I18n.T(lang, "levels.card.level")),
	})
	if err != nil {
		m.app.Log.Error("render rank card", slog.Any("err", err))
		return m.fail(e)
	}

	_, err = e.UpdateInteractionResponse(discord.MessageUpdate{
		Files: []*discord.File{discord.NewFile("rank.png", m.app.I18n.T(lang, "levels.card.alt", i18n.Vars{"user": name, "level": progress.Level}), bytes.NewReader(png))},
	})
	return err
}

func (m *Module) leaderboard(e *handler.CommandEvent) error {
	top, err := m.store.Top(e.Ctx, *e.GuildID(), leaderboardSize)
	if err != nil {
		m.app.Log.Error("leaderboard", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	if len(top) == 0 {
		return core.Ephemeral(e, m.app.I18n.T(lang, "levels.leaderboard.empty"))
	}

	medals := []string{m.app.Emojis.Get("fenrir_wolf_alpha") + "🥇", "🥈", "🥉"}
	var b strings.Builder
	for i, member := range top {
		pos := fmt.Sprintf("`#%d`", i+1)
		if i < len(medals) {
			pos = medals[i]
		}
		p := ProgressFromXP(member.XP)
		fmt.Fprintf(&b, "%s <@%d> — %s\n", pos, member.UserID,
			m.app.I18n.T(lang, "levels.leaderboard.row", i18n.Vars{"level": p.Level, "xp": formatInt(member.XP)}))
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{
			Title:       m.app.I18n.T(lang, "levels.leaderboard.title"),
			Description: b.String(),
			Color:       core.ColorPrimary,
		}},
		AllowedMentions: &discord.AllowedMentions{}, // show mentions without pinging anyone
	})
}

func (m *Module) fail(e *handler.CommandEvent) error {
	text := m.app.T(e, "common.error")
	_, err := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
	return err
}

// fetchAvatar downloads the user's avatar; on any error the card is drawn without it.
func (m *Module) fetchAvatar(ctx context.Context, user discord.User) image.Image {
	url := user.EffectiveAvatarURL(discord.WithSize(256), discord.WithFormat(discord.FileFormatPNG))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := m.http.Do(req)
	if err != nil {
		m.app.Log.Debug("avatar download", slog.Any("err", err))
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	img, _, err := image.Decode(resp.Body)
	if err != nil {
		m.app.Log.Debug("avatar decode", slog.Any("err", err))
		return nil
	}
	return img
}
