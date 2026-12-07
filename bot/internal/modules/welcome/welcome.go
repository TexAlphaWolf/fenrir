// Package welcome greets new members, says goodbye when they leave and gives roles automatically.
package welcome

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

const (
	maxMessageLength = 1000
	colorWelcome     = 0x4FB3BF
	colorGoodbye     = 0xE9864C
)

// Config is a server's welcome setup. Empty messages mean "use the default text".
type Config struct {
	ChannelID   snowflake.ID   `json:"channel_id"`
	JoinOn      bool           `json:"join_on"`
	LeaveOn     bool           `json:"leave_on"`
	JoinMessage string         `json:"join_message"`
	LeaveMsg    string         `json:"leave_message"`
	AutoRoles   []snowflake.ID `json:"auto_roles"`
}

// Module implements core.EventModule.
type Module struct {
	app    *core.App
	config *core.ModuleConfig[Config]
}

// New creates the welcome module.
func New(app *core.App) *Module {
	return &Module{app: app, config: core.NewModuleConfig(app.DB, "welcome", func() Config { return Config{JoinOn: true, LeaveOn: true} })}
}

func (m *Module) Name() string         { return "welcome" }
func (m *Module) Toggleable() bool     { return true }
func (m *Module) DefaultEnabled() bool { return true } // nothing happens until a channel or role is set

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	d := func(key string) string { return tr.T("en", key) }
	l := tr.Localizations
	maxLen := maxMessageLength
	sub := func(name, key string, opts ...discord.ApplicationCommandOption) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionSubCommand{Name: name, Description: d(key), DescriptionLocalizations: l(key), Options: opts}
	}
	msgOpts := func(prefix string) []discord.ApplicationCommandOption {
		return []discord.ApplicationCommandOption{
			discord.ApplicationCommandOptionBool{Name: "enabled", Description: d(prefix + ".enabled"), DescriptionLocalizations: l(prefix + ".enabled"), Required: true},
			discord.ApplicationCommandOptionString{Name: "text", Description: d("cmd.welcome.text"), DescriptionLocalizations: l("cmd.welcome.text"), MaxLength: &maxLen},
		}
	}
	return []discord.ApplicationCommandCreate{discord.SlashCommandCreate{
		Name: "welcome", Description: d("cmd.welcome.desc"), DescriptionLocalizations: l("cmd.welcome.desc"),
		DefaultMemberPermissions: omit.NewPtr(discord.PermissionManageGuild), Contexts: core.GuildOnlyContexts,
		Options: []discord.ApplicationCommandOption{
			sub("channel", "cmd.welcome.channel.desc", discord.ApplicationCommandOptionChannel{
				Name: "channel", Description: d("cmd.welcome.channel.channel"), DescriptionLocalizations: l("cmd.welcome.channel.channel"),
				ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews},
			}),
			sub("join", "cmd.welcome.join.desc", msgOpts("cmd.welcome.join")...),
			sub("leave", "cmd.welcome.leave.desc", msgOpts("cmd.welcome.leave")...),
			sub("autorole", "cmd.welcome.autorole.desc", discord.ApplicationCommandOptionRole{
				Name: "role", Description: d("cmd.welcome.autorole.role"), DescriptionLocalizations: l("cmd.welcome.autorole.role"),
			}),
			sub("test", "cmd.welcome.test.desc"),
			sub("status", "cmd.welcome.status.desc"),
		},
	}}
}

func (m *Module) Register(r handler.Router) {
	guard := func(h handler.CommandHandler) handler.CommandHandler { return m.app.RequireModule(m, h) }
	r.Route("/welcome", func(r handler.Router) {
		r.Command("/channel", guard(m.setChannel))
		r.Command("/join", guard(m.setJoin))
		r.Command("/leave", guard(m.setLeave))
		r.Command("/autorole", guard(m.autorole))
		r.Command("/test", guard(m.test))
		r.Command("/status", guard(m.status))
	})
}

// ---------------------------------------------------------------- templates

// Vars are the placeholders a welcome or goodbye message may use.
type Vars struct {
	Mention, Name, Server string
	Count                 int
}

// Render fills {user}, {username}, {server} and {count} in a message.
func Render(template string, v Vars) string {
	return strings.NewReplacer(
		"{user}", v.Mention,
		"{username}", v.Name,
		"{server}", v.Server,
		"{count}", fmt.Sprint(v.Count),
	).Replace(template)
}

func (m *Module) lang(ctx context.Context, guildID snowflake.ID) string {
	if lang, err := m.app.Settings.Language(ctx, guildID); err == nil && lang != "" {
		return lang
	}
	return i18n.Fallback
}

func (m *Module) vars(caches cache.Caches, guildID snowflake.ID, u discord.User) Vars {
	v := Vars{Mention: u.Mention(), Name: u.EffectiveName(), Server: guildID.String()}
	if g, ok := caches.Guild(guildID); ok {
		v.Server, v.Count = g.Name, g.MemberCount
	}
	return v
}

func (m *Module) joinEmbed(lang string, cfg Config, u discord.User, v Vars) discord.Embed {
	text := cfg.JoinMessage
	if text == "" {
		text = m.app.I18n.T(lang, "welcome.default_join")
	}
	return discord.Embed{
		Description: Render(text, v),
		Color:       colorWelcome,
		Thumbnail:   &discord.EmbedResource{URL: u.EffectiveAvatarURL()},
		Footer:      &discord.EmbedFooter{Text: m.app.I18n.T(lang, "welcome.footer_count", i18n.Vars{"count": v.Count})},
	}
}

func (m *Module) leaveEmbed(lang string, cfg Config, u discord.User, v Vars) discord.Embed {
	text := cfg.LeaveMsg
	if text == "" {
		text = m.app.I18n.T(lang, "welcome.default_leave")
	}
	return discord.Embed{Description: Render(text, v), Color: colorGoodbye, Thumbnail: &discord.EmbedResource{URL: u.EffectiveAvatarURL()}}
}

// ---------------------------------------------------------------- commands

func (m *Module) setChannel(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	ch, ok := e.SlashCommandInteractionData().OptChannel("channel")
	if !ok {
		if _, err := m.config.Update(e.Ctx, guildID, func(c *Config) { c.ChannelID = 0 }); err != nil {
			return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
		}
		return core.Ephemeral(e, m.app.T(e, "welcome.channel_off"))
	}
	channel := fmt.Sprintf("<#%d>", ch.ID)
	// Check that Fenrir can post there, without leaving a message behind.
	if perms, known := m.channelPerms(e.Client(), guildID, ch.ID); known && !perms.Has(discord.PermissionViewChannel|discord.PermissionSendMessages|discord.PermissionEmbedLinks) {
		return m.app.ErrorEmbed(e, m.app.T(e, "welcome.no_access", i18n.Vars{"channel": channel}))
	}
	if _, err := m.config.Update(e.Ctx, guildID, func(c *Config) { c.ChannelID = ch.ID }); err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	return core.Ephemeral(e, m.app.Emojis.Get("fenrir_wave")+" "+m.app.T(e, "welcome.channel_set", i18n.Vars{"channel": channel}))
}

// channelPerms works out Fenrir's permissions in a channel from the cache.
func (m *Module) channelPerms(client *bot.Client, guildID, channelID snowflake.ID) (discord.Permissions, bool) {
	self, ok := client.Caches.SelfMember(guildID)
	if !ok {
		return 0, false
	}
	ch, ok := client.Caches.Channel(channelID)
	if !ok {
		return 0, false
	}
	return client.Caches.MemberPermissionsInChannel(ch, self), true
}

func (m *Module) setMessage(e *handler.CommandEvent, join bool) error {
	data := e.SlashCommandInteractionData()
	on := data.Bool("enabled")
	text, hasText := data.OptString("text")
	text = strings.TrimSpace(strings.ReplaceAll(text, `\n`, "\n"))
	cfg, err := m.config.Update(e.Ctx, *e.GuildID(), func(c *Config) {
		if join {
			c.JoinOn = on
			if hasText {
				c.JoinMessage = text
			}
		} else {
			c.LeaveOn = on
			if hasText {
				c.LeaveMsg = text
			}
		}
	})
	if err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	kind := "leave"
	if join {
		kind = "join"
	}
	key := "welcome." + kind + "_off"
	if on {
		key = "welcome." + kind + "_on"
	}
	reply := m.app.Emojis.Get("fenrir_wave") + " " + m.app.T(e, key)
	if on && cfg.ChannelID == 0 {
		reply += "\n" + m.app.Emojis.Get("fenrir_info") + " " + m.app.T(e, "welcome.need_channel")
	}
	return core.Ephemeral(e, reply)
}

func (m *Module) setJoin(e *handler.CommandEvent) error  { return m.setMessage(e, true) }
func (m *Module) setLeave(e *handler.CommandEvent) error { return m.setMessage(e, false) }

// CanAssign explains why a role can't be given automatically ("" when it can).
func CanAssign(role discord.Role, guildID snowflake.ID, fenrirTop int, fenrirPerms discord.Permissions) string {
	switch {
	case role.ID == guildID:
		return "welcome.role_everyone"
	case role.Managed:
		return "welcome.role_managed"
	case !fenrirPerms.Has(discord.PermissionManageRoles):
		return "welcome.role_no_permission"
	case role.Position >= fenrirTop:
		return "welcome.role_too_high"
	case role.Permissions.Has(discord.PermissionAdministrator):
		return "welcome.role_admin"
	}
	return ""
}

// autorole sets the role new members get, replacing the previous one. Without a role it turns auto-roles off.
func (m *Module) autorole(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	reply := func(text string) error {
		return e.CreateMessage(discord.MessageCreate{Content: m.app.Emojis.Get("fenrir_role") + " " + text, Flags: discord.MessageFlagEphemeral, AllowedMentions: &discord.AllowedMentions{}})
	}
	cfg, err := m.config.Get(e.Ctx, guildID)
	if err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	previous := roleList(cfg.AutoRoles)

	role, ok := e.SlashCommandInteractionData().OptRole("role")
	if !ok {
		if len(cfg.AutoRoles) == 0 {
			return reply(m.app.T(e, "welcome.role_none"))
		}
		if _, err = m.config.Update(e.Ctx, guildID, func(c *Config) { c.AutoRoles = nil }); err != nil {
			return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
		}
		return reply(m.app.T(e, "welcome.role_cleared", i18n.Vars{"role": previous}))
	}

	mention := fmt.Sprintf("<@&%d>", role.ID)
	if len(cfg.AutoRoles) == 1 && cfg.AutoRoles[0] == role.ID {
		return reply(m.app.T(e, "welcome.role_already", i18n.Vars{"role": mention}))
	}
	caches := e.Client().Caches
	self, ok := caches.SelfMember(guildID)
	if !ok {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	top := 0
	for _, r := range caches.MemberRoles(self) {
		top = max(top, r.Position)
	}
	if key := CanAssign(role, guildID, top, caches.MemberPermissions(self)); key != "" {
		return m.app.ErrorEmbed(e, m.app.T(e, key, i18n.Vars{"role": mention}))
	}
	if _, err = m.config.Update(e.Ctx, guildID, func(c *Config) { c.AutoRoles = []snowflake.ID{role.ID} }); err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	if previous == "" {
		return reply(m.app.T(e, "welcome.role_added", i18n.Vars{"role": mention}))
	}
	return reply(m.app.T(e, "welcome.role_replaced", i18n.Vars{"old": previous, "role": mention}))
}

func roleList(ids []snowflake.ID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("<@&%d>", id)
	}
	return strings.Join(parts, " ")
}

// test shows the welcome and goodbye messages as they would look for the member using the command.
func (m *Module) test(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	cfg, err := m.config.Get(e.Ctx, guildID)
	if err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.lang(e.Ctx, guildID)
	v := m.vars(e.Client().Caches, guildID, e.User())
	return e.CreateMessage(discord.MessageCreate{
		Content:         m.app.T(e, "welcome.test_note"),
		Embeds:          []discord.Embed{m.joinEmbed(lang, cfg, e.User(), v), m.leaveEmbed(lang, cfg, e.User(), v)},
		Flags:           discord.MessageFlagEphemeral,
		AllowedMentions: &discord.AllowedMentions{},
	})
}

func (m *Module) status(e *handler.CommandEvent) error {
	cfg, err := m.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	tr := m.app.I18n
	onOff := func(on bool) string {
		if on {
			return m.app.Emojis.Get("fenrir_online") + " " + tr.T(lang, "welcome.status.on")
		}
		return m.app.Emojis.Get("fenrir_offline") + " " + tr.T(lang, "welcome.status.off")
	}
	channel := tr.T(lang, "welcome.status.none")
	if cfg.ChannelID != 0 {
		channel = fmt.Sprintf("<#%d>", cfg.ChannelID)
	}
	roles := tr.T(lang, "welcome.status.none")
	if len(cfg.AutoRoles) > 0 {
		parts := make([]string, len(cfg.AutoRoles))
		for i, id := range cfg.AutoRoles {
			parts[i] = fmt.Sprintf("<@&%d>", id)
		}
		roles = strings.Join(parts, " ")
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{
			Title: m.app.Emojis.Get("fenrir_wave") + " " + tr.T(lang, "welcome.status.title"),
			Color: core.ColorPrimary,
			Fields: []discord.EmbedField{
				{Name: tr.T(lang, "welcome.status.channel"), Value: channel, Inline: ptr(true)},
				{Name: tr.T(lang, "welcome.status.join"), Value: onOff(cfg.JoinOn), Inline: ptr(true)},
				{Name: tr.T(lang, "welcome.status.leave"), Value: onOff(cfg.LeaveOn), Inline: ptr(true)},
				{Name: tr.T(lang, "welcome.status.roles"), Value: roles},
				{Name: tr.T(lang, "welcome.status.placeholders"), Value: "`{user}` `{username}` `{server}` `{count}`"},
			},
		}},
		Flags:           discord.MessageFlagEphemeral,
		AllowedMentions: &discord.AllowedMentions{},
	})
}

// ---------------------------------------------------------------- events

func (m *Module) Listeners() []bot.EventListener {
	return []bot.EventListener{bot.NewListenerFunc(m.onJoin), bot.NewListenerFunc(m.onUpdate), bot.NewListenerFunc(m.onLeave)}
}

func (m *Module) load(guildID snowflake.ID) (Config, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if on, err := m.app.Settings.ModuleEnabled(ctx, guildID, m.Name(), m.DefaultEnabled()); err != nil || !on {
		return Config{}, false
	}
	cfg, err := m.config.Get(ctx, guildID)
	return cfg, err == nil
}

func (m *Module) onJoin(e *events.GuildMemberJoin) {
	if e.Member.User.Bot {
		return
	}
	cfg, ok := m.load(e.GuildID)
	if !ok {
		return
	}
	// With Membership Screening, roles are given once the member accepts the rules (see onUpdate).
	if !e.Member.Pending {
		m.giveRoles(e.Client(), e.GuildID, e.Member.User.ID, cfg)
	}
	if cfg.ChannelID == 0 || !cfg.JoinOn {
		return
	}
	lang := m.lang(context.Background(), e.GuildID)
	v := m.vars(e.Client().Caches, e.GuildID, e.Member.User)
	if _, err := e.Client().Rest.CreateMessage(cfg.ChannelID, discord.MessageCreate{
		Content:         e.Member.User.Mention(),
		Embeds:          []discord.Embed{m.joinEmbed(lang, cfg, e.Member.User, v)},
		AllowedMentions: &discord.AllowedMentions{Users: []snowflake.ID{e.Member.User.ID}},
	}); err != nil {
		m.app.Log.Warn("welcome message", slog.String("guild", e.GuildID.String()), slog.Any("err", err))
	}
}

func (m *Module) onUpdate(e *events.GuildMemberUpdate) {
	if !e.OldMember.Pending || e.Member.Pending || e.Member.User.Bot {
		return
	}
	if cfg, ok := m.load(e.GuildID); ok {
		m.giveRoles(e.Client(), e.GuildID, e.Member.User.ID, cfg)
	}
}

func (m *Module) giveRoles(client *bot.Client, guildID, userID snowflake.ID, cfg Config) {
	for _, roleID := range cfg.AutoRoles {
		if err := client.Rest.AddMemberRole(guildID, userID, roleID, rest.WithReason("Fenrir auto-role")); err != nil {
			m.app.Log.Warn("auto-role", slog.String("guild", guildID.String()), slog.String("role", roleID.String()), slog.Any("err", err))
		}
	}
}

func (m *Module) onLeave(e *events.GuildMemberLeave) {
	if e.User.Bot {
		return
	}
	cfg, ok := m.load(e.GuildID)
	if !ok || cfg.ChannelID == 0 || !cfg.LeaveOn {
		return
	}
	lang := m.lang(context.Background(), e.GuildID)
	v := m.vars(e.Client().Caches, e.GuildID, e.User)
	v.Mention = "**" + e.User.EffectiveName() + "**" // they left: a mention would show as an unknown user
	if _, err := e.Client().Rest.CreateMessage(cfg.ChannelID, discord.MessageCreate{
		Embeds: []discord.Embed{m.leaveEmbed(lang, cfg, e.User, v)}, AllowedMentions: &discord.AllowedMentions{},
	}); err != nil {
		m.app.Log.Warn("goodbye message", slog.String("guild", e.GuildID.String()), slog.Any("err", err))
	}
}

func ptr[T any](v T) *T { return &v }
