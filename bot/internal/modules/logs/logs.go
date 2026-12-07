// Package logs posts what happens in a server (edited and deleted messages, members joining,
// leaving and changing, voice activity) in a log channel chosen by the admins.
package logs

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

const (
	cacheSize      = 10000
	cacheTTL       = 24 * time.Hour
	deleteBatchFor = 2 * time.Second // deletions within this time in one channel become one entry
	fieldLimit     = 1000
	newAccountAge  = 7 * 24 * time.Hour
	colorEdit      = 0xE9B44C
	colorDelete    = 0xE5534B
	colorJoin      = 0x5CB87A
	colorLeave     = 0xE9864C
	colorMember    = 0x4FB3BF
	colorVoice     = 0x8C7AE6
)

// Category is a group of events that can be logged.
type Category string

const (
	CatMessages Category = "messages"
	CatMembers  Category = "members"
	CatVoice    Category = "voice"
)

// Categories lists every log category.
var Categories = []Category{CatMessages, CatMembers, CatVoice}

// Config is a server's log setup.
type Config struct {
	ChannelID snowflake.ID      `json:"channel_id"`
	Off       map[Category]bool `json:"off"` // categories turned off; all are on by default
}

func (c Config) on(cat Category) bool { return c.ChannelID != 0 && !c.Off[cat] }

// Module implements core.EventModule and core.Closer.
type Module struct {
	app    *core.App
	config *core.ModuleConfig[Config]
	cache  *MessageCache
	stop   chan struct{}

	mu      sync.Mutex
	pending map[snowflake.ID]*deleteBatch // per channel
}

type deleteBatch struct {
	guildID snowflake.ID
	msgs    []CachedMessage
}

// New creates the logs module.
func New(app *core.App) *Module {
	m := &Module{
		app:     app,
		config:  core.NewModuleConfig(app.DB, "logs", func() Config { return Config{Off: map[Category]bool{}} }),
		cache:   NewMessageCache(cacheSize, cacheTTL),
		stop:    make(chan struct{}),
		pending: map[snowflake.ID]*deleteBatch{},
	}
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-m.stop:
				return
			case <-t.C:
				m.cache.Expire()
			}
		}
	}()
	return m
}

func (m *Module) Name() string         { return "logs" }
func (m *Module) Toggleable() bool     { return true }
func (m *Module) DefaultEnabled() bool { return true } // nothing is logged until a channel is chosen
func (m *Module) Close()               { close(m.stop) }

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	d := func(key string) string { return tr.T("en", key) }
	l := tr.Localizations
	var choices []discord.ApplicationCommandOptionChoiceString
	for _, c := range Categories {
		key := "logs.cat." + string(c)
		choices = append(choices, discord.ApplicationCommandOptionChoiceString{Name: d(key), NameLocalizations: l(key), Value: string(c)})
	}
	return []discord.ApplicationCommandCreate{discord.SlashCommandCreate{
		Name: "logs", Description: d("cmd.logs.desc"), DescriptionLocalizations: l("cmd.logs.desc"),
		DefaultMemberPermissions: omit.NewPtr(discord.PermissionManageGuild), Contexts: core.GuildOnlyContexts,
		Options: []discord.ApplicationCommandOption{
			discord.ApplicationCommandOptionSubCommand{Name: "channel", Description: d("cmd.logs.channel.desc"), DescriptionLocalizations: l("cmd.logs.channel.desc"),
				Options: []discord.ApplicationCommandOption{discord.ApplicationCommandOptionChannel{
					Name: "channel", Description: d("cmd.logs.channel.channel"), DescriptionLocalizations: l("cmd.logs.channel.channel"),
					ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText},
				}}},
			discord.ApplicationCommandOptionSubCommand{Name: "category", Description: d("cmd.logs.category.desc"), DescriptionLocalizations: l("cmd.logs.category.desc"),
				Options: []discord.ApplicationCommandOption{
					discord.ApplicationCommandOptionString{Name: "category", Description: d("cmd.logs.category.category"), DescriptionLocalizations: l("cmd.logs.category.category"), Required: true, Choices: choices},
					discord.ApplicationCommandOptionBool{Name: "enabled", Description: d("cmd.logs.category.enabled"), DescriptionLocalizations: l("cmd.logs.category.enabled"), Required: true},
				}},
			discord.ApplicationCommandOptionSubCommand{Name: "status", Description: d("cmd.logs.status.desc"), DescriptionLocalizations: l("cmd.logs.status.desc")},
		},
	}}
}

func (m *Module) Register(r handler.Router) {
	r.Route("/logs", func(r handler.Router) {
		r.Command("/channel", m.app.RequireModule(m, m.setChannel))
		r.Command("/category", m.app.RequireModule(m, m.setCategory))
		r.Command("/status", m.app.RequireModule(m, m.status))
	})
}

// ---------------------------------------------------------------- commands

func (m *Module) setChannel(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	ch, ok := e.SlashCommandInteractionData().OptChannel("channel")
	if !ok {
		if _, err := m.config.Update(e.Ctx, guildID, func(c *Config) { c.ChannelID = 0 }); err != nil {
			return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
		}
		m.cache.ForgetGuild(guildID)
		return core.Ephemeral(e, m.app.T(e, "logs.off"))
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	reply := func(text string) error {
		_, err := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
		return err
	}
	channel := fmt.Sprintf("<#%d>", ch.ID)
	if _, err := e.Client().Rest.CreateMessage(ch.ID, discord.MessageCreate{
		Content:         m.app.Emojis.Get("fenrir_log") + " " + m.app.I18n.T(m.lang(e.Ctx, guildID), "logs.hello", i18n.Vars{"user": e.User().Mention()}),
		AllowedMentions: &discord.AllowedMentions{},
	}); err != nil {
		return reply(m.app.Emojis.Get("fenrir_warning") + " " + m.app.T(e, "config.modlog.no_access", i18n.Vars{"channel": channel}))
	}
	if _, err := m.config.Update(e.Ctx, guildID, func(c *Config) { c.ChannelID = ch.ID }); err != nil {
		return reply(m.app.T(e, "common.error"))
	}
	return reply(m.app.Emojis.Get("fenrir_log") + " " + m.app.T(e, "logs.set", i18n.Vars{"channel": channel}))
}

func (m *Module) setCategory(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	cat := Category(data.String("category"))
	on := data.Bool("enabled")
	if _, err := m.config.Update(e.Ctx, *e.GuildID(), func(c *Config) {
		if c.Off == nil {
			c.Off = map[Category]bool{}
		}
		if on {
			delete(c.Off, cat)
		} else {
			c.Off[cat] = true
		}
	}); err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	if !on && cat == CatMessages {
		m.cache.ForgetGuild(*e.GuildID())
	}
	key := "logs.cat_off"
	if on {
		key = "logs.cat_on"
	}
	name := m.app.I18n.T(m.app.EventLang(e), "logs.cat."+string(cat))
	return core.Ephemeral(e, m.app.T(e, key, i18n.Vars{"category": name}))
}

func (m *Module) status(e *handler.CommandEvent) error {
	cfg, err := m.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	tr := m.app.I18n
	var b strings.Builder
	if cfg.ChannelID == 0 {
		b.WriteString(tr.T(lang, "logs.status.no_channel") + "\n\n")
	} else {
		b.WriteString(tr.T(lang, "logs.status.channel", i18n.Vars{"channel": fmt.Sprintf("<#%d>", cfg.ChannelID)}) + "\n\n")
	}
	for _, c := range Categories {
		state := m.app.Emojis.Get("fenrir_online")
		if cfg.Off[c] {
			state = m.app.Emojis.Get("fenrir_offline")
		}
		fmt.Fprintf(&b, "%s **%s** · %s\n", state, tr.T(lang, "logs.cat."+string(c)), tr.T(lang, "logs.cat_desc."+string(c)))
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{Title: m.app.Emojis.Get("fenrir_log") + " " + tr.T(lang, "logs.status.title"), Description: b.String(), Color: core.ColorPrimary}},
		Flags:  discord.MessageFlagEphemeral,
	})
}

// ---------------------------------------------------------------- events

func (m *Module) Listeners() []bot.EventListener {
	return []bot.EventListener{
		bot.NewListenerFunc(m.onMessage),
		bot.NewListenerFunc(m.onEdit),
		bot.NewListenerFunc(m.onDelete),
		bot.NewListenerFunc(m.onJoin),
		bot.NewListenerFunc(m.onLeave),
		bot.NewListenerFunc(m.onMemberUpdate),
		bot.NewListenerFunc(m.onVoiceJoin),
		bot.NewListenerFunc(m.onVoiceMove),
		bot.NewListenerFunc(m.onVoiceLeave),
	}
}

func (m *Module) lang(ctx context.Context, guildID snowflake.ID) string {
	if lang, err := m.app.Settings.Language(ctx, guildID); err == nil && lang != "" {
		return lang
	}
	return i18n.Fallback
}

// active returns the config if the category should be logged in this server.
func (m *Module) active(guildID snowflake.ID, cat Category) (Config, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if on, err := m.app.Settings.ModuleEnabled(ctx, guildID, m.Name(), m.DefaultEnabled()); err != nil || !on {
		return Config{}, false
	}
	cfg, err := m.config.Get(ctx, guildID)
	if err != nil {
		return Config{}, false
	}
	return cfg, cfg.on(cat)
}

func (m *Module) post(guildID, channelID snowflake.ID, embed discord.Embed, files ...*discord.File) {
	if m.app.Client == nil {
		return
	}
	now := time.Now()
	embed.Timestamp = &now
	if _, err := m.app.Client.Rest.CreateMessage(channelID, discord.MessageCreate{
		Embeds: []discord.Embed{embed}, Files: files, AllowedMentions: &discord.AllowedMentions{},
	}); err != nil {
		m.app.Log.Warn("log post failed", slog.String("guild", guildID.String()), slog.String("channel", channelID.String()), slog.Any("err", err))
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func block(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return "```\n" + strings.ReplaceAll(clip(s, fieldLimit), "```", "`​``") + "\n```"
}

func authorOf(u discord.User) *discord.EmbedAuthor {
	return &discord.EmbedAuthor{Name: u.Username, IconURL: u.EffectiveAvatarURL()}
}

func toCached(guildID snowflake.ID, msg discord.Message) CachedMessage {
	c := CachedMessage{
		ID: msg.ID, GuildID: guildID, ChannelID: msg.ChannelID, AuthorID: msg.Author.ID,
		AuthorName: msg.Author.Username, Content: msg.Content, CreatedAt: msg.CreatedAt,
	}
	for _, a := range msg.Attachments {
		c.Attachments = append(c.Attachments, a.Filename)
	}
	return c
}

func (m *Module) onMessage(e *events.GuildMessageCreate) {
	if e.Message.Author.Bot || e.Message.WebhookID != nil {
		return
	}
	cfg, ok := m.active(e.GuildID, CatMessages)
	if !ok || e.ChannelID == cfg.ChannelID {
		return
	}
	m.cache.Put(toCached(e.GuildID, e.Message))
}

func (m *Module) onEdit(e *events.GuildMessageUpdate) {
	if e.Message.Author.Bot || e.Message.WebhookID != nil {
		return
	}
	cfg, ok := m.active(e.GuildID, CatMessages)
	if !ok || e.ChannelID == cfg.ChannelID {
		return
	}
	old, known := m.cache.Get(e.MessageID)
	updated := toCached(e.GuildID, e.Message)
	if known {
		updated.CreatedAt = old.CreatedAt
	}
	m.cache.Put(updated)
	if !known || old.Content == e.Message.Content {
		return // unknown before, or only an embed preview changed
	}
	lang := m.lang(context.Background(), e.GuildID)
	tr := m.app.I18n
	m.post(e.GuildID, cfg.ChannelID, discord.Embed{
		Author:      authorOf(e.Message.Author),
		Description: m.app.Emojis.Get("fenrir_edit") + " " + tr.T(lang, "logs.msg.edited", i18n.Vars{"user": e.Message.Author.Mention(), "channel": fmt.Sprintf("<#%d>", e.ChannelID), "link": e.Message.JumpURL()}),
		Color:       colorEdit,
		Fields: []discord.EmbedField{
			{Name: tr.T(lang, "logs.field.before"), Value: block(old.Content)},
			{Name: tr.T(lang, "logs.field.after"), Value: block(e.Message.Content)},
		},
		Footer: &discord.EmbedFooter{Text: tr.T(lang, "logs.footer.ids", i18n.Vars{"user": e.Message.Author.ID, "message": e.MessageID})},
	})
}

// onDelete collects deletions per channel for a moment, so a purge becomes one entry instead of a hundred.
func (m *Module) onDelete(e *events.GuildMessageDelete) {
	msg, ok := m.cache.Remove(e.MessageID)
	if !ok {
		return // not seen (bots, too old, or logs were off): nothing useful to show
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, exists := m.pending[e.ChannelID]; exists {
		b.msgs = append(b.msgs, msg)
		return
	}
	m.pending[e.ChannelID] = &deleteBatch{guildID: e.GuildID, msgs: []CachedMessage{msg}}
	channelID := e.ChannelID
	time.AfterFunc(deleteBatchFor, func() { m.flushDeletes(channelID) })
}

func (m *Module) flushDeletes(channelID snowflake.ID) {
	m.mu.Lock()
	b := m.pending[channelID]
	delete(m.pending, channelID)
	m.mu.Unlock()
	if b == nil || len(b.msgs) == 0 {
		return
	}
	cfg, ok := m.active(b.guildID, CatMessages)
	if !ok {
		return
	}
	lang := m.lang(context.Background(), b.guildID)
	tr := m.app.I18n
	channel := fmt.Sprintf("<#%d>", channelID)

	if len(b.msgs) == 1 {
		msg := b.msgs[0]
		fields := []discord.EmbedField{{Name: tr.T(lang, "logs.field.content"), Value: block(msg.Content)}}
		if len(msg.Attachments) > 0 {
			fields = append(fields, discord.EmbedField{Name: tr.T(lang, "logs.field.attachments"), Value: clip(strings.Join(msg.Attachments, "\n"), fieldLimit)})
		}
		m.post(b.guildID, cfg.ChannelID, discord.Embed{
			Description: m.app.Emojis.Get("fenrir_trash") + " " + tr.T(lang, "logs.msg.deleted", i18n.Vars{"user": fmt.Sprintf("<@%d>", msg.AuthorID), "channel": channel}),
			Color:       colorDelete,
			Fields:      fields,
			Footer:      &discord.EmbedFooter{Text: tr.T(lang, "logs.footer.ids", i18n.Vars{"user": msg.AuthorID, "message": msg.ID})},
		})
		return
	}

	slices.SortFunc(b.msgs, func(x, y CachedMessage) int { return x.CreatedAt.Compare(y.CreatedAt) })
	var text bytes.Buffer
	for _, msg := range b.msgs {
		fmt.Fprintf(&text, "[%s] %s (%d): %s", msg.CreatedAt.UTC().Format("2006-01-02 15:04:05"), msg.AuthorName, msg.AuthorID, msg.Content)
		if len(msg.Attachments) > 0 {
			fmt.Fprintf(&text, " [%s]", strings.Join(msg.Attachments, ", "))
		}
		text.WriteString("\n")
	}
	m.post(b.guildID, cfg.ChannelID, discord.Embed{
		Description: m.app.Emojis.Get("fenrir_trash") + " " + tr.T(lang, "logs.msg.bulk", i18n.Vars{"count": len(b.msgs), "channel": channel}),
		Color:       colorDelete,
	}, discord.NewFile(fmt.Sprintf("deleted-%d.txt", channelID), "", &text))
}

func (m *Module) onJoin(e *events.GuildMemberJoin) {
	cfg, ok := m.active(e.GuildID, CatMembers)
	if !ok {
		return
	}
	u := e.Member.User
	lang := m.lang(context.Background(), e.GuildID)
	tr := m.app.I18n
	created := u.CreatedAt()
	desc := m.app.Emojis.Get("fenrir_wave") + " " + tr.T(lang, "logs.member.joined", i18n.Vars{"user": u.Mention()})
	if time.Since(created) < newAccountAge {
		desc += "\n" + m.app.Emojis.Get("fenrir_warning") + " " + tr.T(lang, "logs.member.new_account")
	}
	fields := []discord.EmbedField{{Name: tr.T(lang, "logs.field.created"), Value: fmt.Sprintf("<t:%d:R>", created.Unix()), Inline: ptr(true)}}
	if g, ok := e.Client().Caches.Guild(e.GuildID); ok {
		fields = append(fields, discord.EmbedField{Name: tr.T(lang, "logs.field.members"), Value: fmt.Sprint(g.MemberCount), Inline: ptr(true)})
	}
	m.post(e.GuildID, cfg.ChannelID, discord.Embed{
		Author: authorOf(u), Description: desc, Color: colorJoin, Fields: fields,
		Footer: &discord.EmbedFooter{Text: tr.T(lang, "logs.footer.user", i18n.Vars{"user": u.ID})},
	})
}

func (m *Module) onLeave(e *events.GuildMemberLeave) {
	cfg, ok := m.active(e.GuildID, CatMembers)
	if !ok || e.User.ID == e.Client().ApplicationID {
		return
	}
	lang := m.lang(context.Background(), e.GuildID)
	tr := m.app.I18n
	var fields []discord.EmbedField
	if !e.Member.JoinedAt.IsZero() {
		fields = append(fields, discord.EmbedField{Name: tr.T(lang, "logs.field.joined"), Value: fmt.Sprintf("<t:%d:R>", e.Member.JoinedAt.Unix()), Inline: ptr(true)})
	}
	if roles := roleMentions(e.Member.RoleIDs); roles != "" {
		fields = append(fields, discord.EmbedField{Name: tr.T(lang, "logs.field.roles"), Value: roles})
	}
	m.post(e.GuildID, cfg.ChannelID, discord.Embed{
		Author:      authorOf(e.User),
		Description: m.app.Emojis.Get("fenrir_paw_prints") + " " + tr.T(lang, "logs.member.left", i18n.Vars{"user": e.User.Mention(), "name": e.User.Username}),
		Color:       colorLeave, Fields: fields,
		Footer: &discord.EmbedFooter{Text: tr.T(lang, "logs.footer.user", i18n.Vars{"user": e.User.ID})},
	})
}

func roleMentions(ids []snowflake.ID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("<@&%d>", id)
	}
	return clip(strings.Join(parts, " "), fieldLimit)
}

// RoleDiff returns the roles in after but not before, and in before but not after.
func RoleDiff(before, after []snowflake.ID) (added, removed []snowflake.ID) {
	for _, id := range after {
		if !slices.Contains(before, id) {
			added = append(added, id)
		}
	}
	for _, id := range before {
		if !slices.Contains(after, id) {
			removed = append(removed, id)
		}
	}
	return added, removed
}

func nick(m discord.Member) string {
	if m.Nick != nil && *m.Nick != "" {
		return *m.Nick
	}
	return ""
}

func (m *Module) onMemberUpdate(e *events.GuildMemberUpdate) {
	if e.OldMember.User.ID == 0 {
		return // not cached before: no way to tell what changed
	}
	cfg, ok := m.active(e.GuildID, CatMembers)
	if !ok {
		return
	}
	lang := m.lang(context.Background(), e.GuildID)
	tr := m.app.I18n
	u := e.Member.User
	footer := &discord.EmbedFooter{Text: tr.T(lang, "logs.footer.user", i18n.Vars{"user": u.ID})}

	if before, after := nick(e.OldMember), nick(e.Member); before != after {
		none := tr.T(lang, "logs.member.no_nick")
		if before == "" {
			before = none
		}
		if after == "" {
			after = none
		}
		m.post(e.GuildID, cfg.ChannelID, discord.Embed{
			Author:      authorOf(u),
			Description: m.app.Emojis.Get("fenrir_edit") + " " + tr.T(lang, "logs.member.nick", i18n.Vars{"user": u.Mention()}),
			Color:       colorMember,
			Fields: []discord.EmbedField{
				{Name: tr.T(lang, "logs.field.before"), Value: clip(before, 100), Inline: ptr(true)},
				{Name: tr.T(lang, "logs.field.after"), Value: clip(after, 100), Inline: ptr(true)},
			},
			Footer: footer,
		})
	}

	added, removed := RoleDiff(e.OldMember.RoleIDs, e.Member.RoleIDs)
	if len(added)+len(removed) > 0 {
		var fields []discord.EmbedField
		if len(added) > 0 {
			fields = append(fields, discord.EmbedField{Name: tr.T(lang, "logs.field.roles_added"), Value: roleMentions(added)})
		}
		if len(removed) > 0 {
			fields = append(fields, discord.EmbedField{Name: tr.T(lang, "logs.field.roles_removed"), Value: roleMentions(removed)})
		}
		m.post(e.GuildID, cfg.ChannelID, discord.Embed{
			Author:      authorOf(u),
			Description: m.app.Emojis.Get("fenrir_role") + " " + tr.T(lang, "logs.member.roles", i18n.Vars{"user": u.Mention()}),
			Color:       colorMember, Fields: fields, Footer: footer,
		})
	}
}

func (m *Module) voice(guildID snowflake.ID, member discord.Member, key string, vars i18n.Vars) {
	if member.User.Bot {
		return
	}
	cfg, ok := m.active(guildID, CatVoice)
	if !ok {
		return
	}
	vars["user"] = member.User.Mention()
	lang := m.lang(context.Background(), guildID)
	m.post(guildID, cfg.ChannelID, discord.Embed{
		Author:      authorOf(member.User),
		Description: m.app.Emojis.Get("fenrir_headphones") + " " + m.app.I18n.T(lang, key, vars),
		Color:       colorVoice,
		Footer:      &discord.EmbedFooter{Text: m.app.I18n.T(lang, "logs.footer.user", i18n.Vars{"user": member.User.ID})},
	})
}

func chanMention(id *snowflake.ID) string {
	if id == nil {
		return "?"
	}
	return fmt.Sprintf("<#%d>", *id)
}

func (m *Module) onVoiceJoin(e *events.GuildVoiceJoin) {
	m.voice(e.VoiceState.GuildID, e.Member, "logs.voice.joined", i18n.Vars{"channel": chanMention(e.VoiceState.ChannelID)})
}

func (m *Module) onVoiceMove(e *events.GuildVoiceMove) {
	m.voice(e.VoiceState.GuildID, e.Member, "logs.voice.moved", i18n.Vars{"from": chanMention(e.OldVoiceState.ChannelID), "to": chanMention(e.VoiceState.ChannelID)})
}

func (m *Module) onVoiceLeave(e *events.GuildVoiceLeave) {
	m.voice(e.VoiceState.GuildID, e.Member, "logs.voice.left", i18n.Vars{"channel": chanMention(e.OldVoiceState.ChannelID)})
}

func ptr[T any](v T) *T { return &v }
