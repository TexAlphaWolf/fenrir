// Package settings provides /config: server language, modules and the bot's per-server identity.
package settings

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/omit"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

const (
	maxAvatarBytes = 8 << 20 // 8 MiB, Discord's avatar limit
	maxBioLength   = 190
	maxNickLength  = 32
	userLanguage   = "user"
)

// Module implements core.Module.
type Module struct {
	app  *core.App
	http *http.Client
}

// New creates the settings module.
func New(app *core.App) *Module {
	return &Module{app: app, http: &http.Client{Timeout: 15 * time.Second}}
}

func (m *Module) Name() string         { return "settings" }
func (m *Module) Toggleable() bool     { return false }
func (m *Module) DefaultEnabled() bool { return true }

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	desc := func(key string) (string, map[discord.Locale]string) { return tr.T("en", key), tr.Localizations(key) }

	langChoices := []discord.ApplicationCommandOptionChoiceString{{
		Name: tr.T("en", "config.language.user_choice"), NameLocalizations: tr.Localizations("config.language.user_choice"), Value: userLanguage,
	}}
	for _, lang := range tr.Languages() {
		langChoices = append(langChoices, discord.ApplicationCommandOptionChoiceString{Name: tr.T(lang, "language.name"), Value: lang})
	}

	var moduleChoices []discord.ApplicationCommandOptionChoiceString
	for _, mod := range m.app.Modules() {
		if mod.Toggleable() {
			moduleChoices = append(moduleChoices, discord.ApplicationCommandOptionChoiceString{Name: mod.Name(), Value: mod.Name()})
		}
	}

	d, dl := desc("cmd.config.desc")
	langD, langDL := desc("cmd.config.language.desc")
	langOptD, langOptDL := desc("cmd.config.language.value")
	modD, modDL := desc("cmd.config.module.desc")
	modNameD, modNameDL := desc("cmd.config.module.name")
	modEnD, modEnDL := desc("cmd.config.module.enabled")
	modsD, modsDL := desc("cmd.config.modules.desc")
	idD, idDL := desc("cmd.config.identity.desc")
	nickD, nickDL := desc("cmd.config.identity.nickname")
	bioD, bioDL := desc("cmd.config.identity.bio")
	avD, avDL := desc("cmd.config.identity.avatar")
	resetD, resetDL := desc("cmd.config.identity.reset")
	casesD, casesDL := desc("cmd.config.cases.desc")
	casesOptD, casesOptDL := desc("cmd.config.cases.expire_days")
	minDays, maxDays := 0, 3650
	logD, logDL := desc("cmd.config.modlog.desc")
	logChD, logChDL := desc("cmd.config.modlog.channel")

	maxNick, maxBio := maxNickLength, maxBioLength
	perms := discord.PermissionManageGuild

	return []discord.ApplicationCommandCreate{
		discord.SlashCommandCreate{
			Name:                     "config",
			Description:              d,
			DescriptionLocalizations: dl,
			DefaultMemberPermissions: omit.NewPtr(perms),
			Contexts:                 core.GuildOnlyContexts,
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{
					Name: "language", Description: langD, DescriptionLocalizations: langDL,
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionString{Name: "value", Description: langOptD, DescriptionLocalizations: langOptDL, Required: true, Choices: langChoices},
					},
				},
				discord.ApplicationCommandOptionSubCommand{
					Name: "module", Description: modD, DescriptionLocalizations: modDL,
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionString{Name: "name", Description: modNameD, DescriptionLocalizations: modNameDL, Required: true, Choices: moduleChoices},
						discord.ApplicationCommandOptionBool{Name: "enabled", Description: modEnD, DescriptionLocalizations: modEnDL, Required: true},
					},
				},
				discord.ApplicationCommandOptionSubCommand{
					Name: "modules", Description: modsD, DescriptionLocalizations: modsDL,
				},
				discord.ApplicationCommandOptionSubCommand{
					Name: "cases", Description: casesD, DescriptionLocalizations: casesDL,
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionInt{
							Name: "expire_days", Description: casesOptD, DescriptionLocalizations: casesOptDL,
							Required: true, MinValue: &minDays, MaxValue: &maxDays,
						},
					},
				},
				discord.ApplicationCommandOptionSubCommand{
					Name: "modlog", Description: logD, DescriptionLocalizations: logDL,
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionChannel{
							Name: "channel", Description: logChD, DescriptionLocalizations: logChDL,
							ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews},
						},
					},
				},
				discord.ApplicationCommandOptionSubCommand{
					Name: "identity", Description: idD, DescriptionLocalizations: idDL,
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionString{Name: "nickname", Description: nickD, DescriptionLocalizations: nickDL, MaxLength: &maxNick},
						discord.ApplicationCommandOptionString{Name: "bio", Description: bioD, DescriptionLocalizations: bioDL, MaxLength: &maxBio},
						discord.ApplicationCommandOptionAttachment{Name: "avatar", Description: avD, DescriptionLocalizations: avDL},
						discord.ApplicationCommandOptionBool{Name: "reset", Description: resetD, DescriptionLocalizations: resetDL},
					},
				},
			},
		},
	}
}

func (m *Module) Register(r handler.Router) {
	r.Route("/config", func(r handler.Router) {
		r.Command("/language", m.language)
		r.Command("/module", m.module)
		r.Command("/modules", m.modules)
		r.Command("/identity", m.identity)
		r.Command("/modlog", m.modlog)
		r.Command("/cases", m.caseExpiry)
	})
}

func (m *Module) language(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	value := e.SlashCommandInteractionData().String("value")
	if value == userLanguage {
		value = ""
	}
	if value != "" && !m.app.I18n.Has(value) {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	if err := m.app.Settings.SetLanguage(e.Ctx, guildID, value); err != nil {
		m.app.Log.Error("set language", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	if value == "" {
		return core.Ephemeral(e, m.app.T(e, "config.language.user"))
	}
	// Reply in the newly chosen language.
	return core.Ephemeral(e, m.app.I18n.T(value, "config.language.set", i18n.Vars{"language": m.app.I18n.T(value, "language.name")}))
}

func (m *Module) module(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	name, enabled := data.String("name"), data.Bool("enabled")

	mod, ok := m.app.Module(name)
	if !ok || !mod.Toggleable() {
		return m.app.ErrorEmbed(e, m.app.T(e, "config.module.unknown", i18n.Vars{"module": name}))
	}
	if err := m.app.Settings.SetModuleEnabled(e.Ctx, *e.GuildID(), name, enabled); err != nil {
		m.app.Log.Error("set module", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	key := "config.module.disabled"
	if enabled {
		key = "config.module.enabled"
	}
	return core.Ephemeral(e, m.app.T(e, key, i18n.Vars{"module": name}))
}

func (m *Module) modules(e *handler.CommandEvent) error {
	lang := m.app.EventLang(e)
	var b strings.Builder
	for _, mod := range m.app.Modules() {
		if !mod.Toggleable() {
			continue
		}
		enabled, err := m.app.Settings.ModuleEnabled(e.Ctx, *e.GuildID(), mod.Name(), mod.DefaultEnabled())
		if err != nil {
			return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
		}
		icon := m.app.Emojis.Get("fenrir_offline")
		if enabled {
			icon = m.app.Emojis.Get("fenrir_online")
		}
		fmt.Fprintf(&b, "%s **%s** — %s\n", icon, mod.Name(), m.app.I18n.T(lang, "module."+mod.Name()+".desc"))
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{Title: m.app.Emojis.Get("fenrir_settings") + " " + m.app.I18n.T(lang, "config.modules.title"), Description: b.String(), Color: core.ColorPrimary}},
		Flags:  discord.MessageFlagEphemeral,
	})
}

// modlog sets the channel where moderation actions are posted; without a channel it turns the log off.
// Before saving, Fenrir posts a first message there, so a channel it cannot write in is caught now
// rather than silently later.
func (m *Module) modlog(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	ch, ok := e.SlashCommandInteractionData().OptChannel("channel")
	if !ok {
		if err := m.app.Settings.SetModLogChannel(e.Ctx, guildID, 0); err != nil {
			m.app.Log.Error("set modlog", slog.Any("err", err))
			return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
		}
		return core.Ephemeral(e, m.app.T(e, "config.modlog.off"))
	}

	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	reply := func(text string) error {
		_, err := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
		return err
	}
	channel := fmt.Sprintf("<#%d>", ch.ID)
	locale := e.Locale()
	if gl := e.GuildLocale(); gl != nil {
		locale = *gl
	}
	lang := m.app.Lang(e.Ctx, e.GuildID(), locale)
	if _, err := e.Client().Rest.CreateMessage(ch.ID, discord.MessageCreate{
		Content:         m.app.I18n.T(lang, "config.modlog.hello", i18n.Vars{"user": e.User().Mention()}),
		AllowedMentions: &discord.AllowedMentions{},
	}); err != nil {
		m.app.Log.Info("modlog channel not writable", slog.String("channel", ch.ID.String()), slog.Any("err", err))
		return reply(m.app.Emojis.Get("fenrir_warning") + " " + m.app.T(e, "config.modlog.no_access", i18n.Vars{"channel": channel}))
	}
	if err := m.app.Settings.SetModLogChannel(e.Ctx, guildID, ch.ID); err != nil {
		m.app.Log.Error("set modlog", slog.Any("err", err))
		return reply(m.app.T(e, "common.error"))
	}
	return reply(m.app.T(e, "config.modlog.set", i18n.Vars{"channel": channel}))
}

// caseExpiry sets after how many days moderation cases delete themselves (0 = never).
func (m *Module) caseExpiry(e *handler.CommandEvent) error {
	days := e.SlashCommandInteractionData().Int("expire_days")
	if err := m.app.Settings.SetCaseExpiryDays(e.Ctx, *e.GuildID(), days); err != nil {
		m.app.Log.Error("set case expiry", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	if days == 0 {
		return core.Ephemeral(e, m.app.T(e, "config.cases.never"))
	}
	return core.Ephemeral(e, m.app.T(e, "config.cases.set", i18n.Vars{"days": days}))
}

// identity changes how the bot appears in this server only (nickname, bio, avatar).
func (m *Module) identity(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	guildID := *e.GuildID()

	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	reply := func(text string) error {
		_, err := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
		return err
	}

	var update discord.CurrentMemberUpdate
	changed := false

	if data.Bool("reset") {
		empty := ""
		update.Nick = &empty
		update.Bio = &empty
		update.Avatar = omit.New[*discord.Icon](nil)
		changed = true
	} else {
		if nick, ok := data.OptString("nickname"); ok {
			update.Nick = &nick
			changed = true
		}
		if bio, ok := data.OptString("bio"); ok {
			update.Bio = &bio
			changed = true
		}
		if att, ok := data.OptAttachment("avatar"); ok {
			icon, err := m.downloadIcon(e.Ctx, att)
			if err != nil {
				m.app.Log.Warn("avatar download failed", slog.Any("err", err))
				return reply(m.app.T(e, "config.identity.bad_avatar"))
			}
			update.Avatar = omit.New(icon)
			changed = true
		}
	}

	if !changed {
		return reply(m.app.T(e, "config.identity.nothing"))
	}
	if _, err := e.Client().Rest.UpdateCurrentMember(guildID, update); err != nil {
		m.app.Log.Warn("update current member failed", slog.Any("err", err))
		return reply(m.app.T(e, "config.identity.failed"))
	}
	return reply(m.app.T(e, "config.identity.done"))
}

func (m *Module) downloadIcon(ctx context.Context, att discord.Attachment) (*discord.Icon, error) {
	if att.Size > maxAvatarBytes {
		return nil, fmt.Errorf("avatar too large: %d bytes", att.Size)
	}
	var iconType discord.IconType
	contentType := ""
	if att.ContentType != nil {
		contentType = strings.ToLower(*att.ContentType)
	}
	switch {
	case strings.HasPrefix(contentType, "image/png"):
		iconType = discord.IconTypePNG
	case strings.HasPrefix(contentType, "image/jpeg"):
		iconType = discord.IconTypeJPEG
	case strings.HasPrefix(contentType, "image/webp"):
		iconType = discord.IconTypeWEBP
	case strings.HasPrefix(contentType, "image/gif"):
		iconType = discord.IconTypeGIF
	default:
		return nil, fmt.Errorf("unsupported content type %q", contentType)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, att.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download avatar: status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxAvatarBytes {
		return nil, fmt.Errorf("avatar too large")
	}
	return discord.NewIconRaw(iconType, raw), nil
}
