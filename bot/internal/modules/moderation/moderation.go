// Package moderation provides ban, kick, timeout, warn and purge, a per-member case history
// (warnings, timeouts and bans, numbered per member and type) and a mod-log.
package moderation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

const (
	maxReasonLength   = 400
	maxTimeout        = 28 * 24 * time.Hour // Discord's limit
	casesPerTypeShown = 8
	bulkDeleteMaxAge  = 14 * 24 * time.Hour // Discord refuses bulk deletes of older messages
	tempbanInterval   = 30 * time.Second
	expiryInterval    = time.Hour

	resetAllConfirm = "/cases-reset-all/confirm"
	resetAllCancel  = "/cases-reset-all/cancel"
)

// Colours of case embeds.
var actionColors = map[Action]int{
	ActionBan:       0xE5534B,
	ActionUnban:     0x5CB87A,
	ActionKick:      0xE9864C,
	ActionTimeout:   0xE9B44C,
	ActionUntimeout: 0x5CB87A,
	ActionWarn:      0xE9B44C,
	ActionPurge:     0x4FB3BF,
	ActionAutoMod:   0x4FB3BF,
}

// Emojis shown next to each action.
var actionEmojis = map[Action]string{
	ActionBan:       "fenrir_ban",
	ActionUnban:     "fenrir_unlock",
	ActionKick:      "fenrir_kick",
	ActionTimeout:   "fenrir_timeout",
	ActionUntimeout: "fenrir_unlock",
	ActionWarn:      "fenrir_warn",
	ActionPurge:     "fenrir_trash",
	ActionAutoMod:   "fenrir_shield",
}

// Module implements core.Module and core.Closer.
type Module struct {
	app   *core.App
	cases *Cases
	stop  chan struct{}
}

// New creates the moderation module and starts the background jobs
// (lifting temporary bans, deleting expired cases).
func New(app *core.App) *Module {
	m := &Module{app: app, cases: NewCases(app.DB), stop: make(chan struct{})}
	go m.background()
	return m
}

func (m *Module) Name() string         { return "moderation" }
func (m *Module) Toggleable() bool     { return true }
func (m *Module) DefaultEnabled() bool { return true }

// Close stops the background jobs.
func (m *Module) Close() { close(m.stop) }

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	d := func(key string) string { return tr.T("en", key) }
	l := tr.Localizations
	perm := func(p discord.Permissions) omit.Omit[*discord.Permissions] { return omit.NewPtr(p) }

	maxReason := maxReasonLength
	minPurge, maxPurge, minNumber := 1, 100, 1

	userOpt := func(key string) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionUser{Name: "user", Description: d(key), DescriptionLocalizations: l(key), Required: true}
	}
	reasonOpt := func(required bool) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionString{Name: "reason", Description: d("cmd.mod.opt.reason"), DescriptionLocalizations: l("cmd.mod.opt.reason"), Required: required, MaxLength: &maxReason}
	}
	durationOpt := func(key string, required bool) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionString{Name: "duration", Description: d(key), DescriptionLocalizations: l(key), Required: required, MaxLength: ptr(12)}
	}
	var typeChoices []discord.ApplicationCommandOptionChoiceString
	for _, a := range NumberedActions {
		key := "mod.action." + string(a)
		typeChoices = append(typeChoices, discord.ApplicationCommandOptionChoiceString{Name: d(key), NameLocalizations: l(key), Value: string(a)})
	}
	typeOpt := discord.ApplicationCommandOptionString{Name: "type", Description: d("cmd.cases.type"), DescriptionLocalizations: l("cmd.cases.type"), Required: true, Choices: typeChoices}
	numberOpt := discord.ApplicationCommandOptionInt{Name: "number", Description: d("cmd.cases.number"), DescriptionLocalizations: l("cmd.cases.number"), Required: true, MinValue: &minNumber}

	var deleteChoices []discord.ApplicationCommandOptionChoiceString
	for _, c := range []struct{ key, value string }{
		{"mod.del.none", "0"}, {"mod.del.1h", "3600"}, {"mod.del.6h", "21600"},
		{"mod.del.24h", "86400"}, {"mod.del.3d", "259200"}, {"mod.del.7d", "604800"},
	} {
		deleteChoices = append(deleteChoices, discord.ApplicationCommandOptionChoiceString{Name: d(c.key), NameLocalizations: l(c.key), Value: c.value})
	}

	cmd := func(name string, p discord.Permissions, opts ...discord.ApplicationCommandOption) discord.SlashCommandCreate {
		key := "cmd." + name + ".desc"
		return discord.SlashCommandCreate{
			Name: name, Description: d(key), DescriptionLocalizations: l(key),
			DefaultMemberPermissions: perm(p), Contexts: core.GuildOnlyContexts, Options: opts,
		}
	}
	sub := func(name, key string, opts ...discord.ApplicationCommandOption) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionSubCommand{Name: name, Description: d(key), DescriptionLocalizations: l(key), Options: opts}
	}

	return []discord.ApplicationCommandCreate{
		cmd("ban", discord.PermissionBanMembers,
			userOpt("cmd.ban.user"), reasonOpt(false), durationOpt("cmd.ban.duration", false),
			discord.ApplicationCommandOptionString{Name: "delete_messages", Description: d("cmd.ban.delete"), DescriptionLocalizations: l("cmd.ban.delete"), Choices: deleteChoices},
		),
		cmd("unban", discord.PermissionBanMembers, userOpt("cmd.unban.user"), reasonOpt(false)),
		cmd("kick", discord.PermissionKickMembers, userOpt("cmd.kick.user"), reasonOpt(false)),
		cmd("timeout", discord.PermissionModerateMembers, userOpt("cmd.timeout.user"), durationOpt("cmd.timeout.duration", true), reasonOpt(false)),
		cmd("untimeout", discord.PermissionModerateMembers, userOpt("cmd.untimeout.user"), reasonOpt(false)),
		cmd("warn", discord.PermissionModerateMembers, userOpt("cmd.warn.user"), reasonOpt(true)),
		cmd("warnings", discord.PermissionModerateMembers, userOpt("cmd.warnings.user")),
		cmd("cases", discord.PermissionModerateMembers,
			sub("view", "cmd.cases.view.desc", userOpt("cmd.cases.user"), typeOpt, numberOpt),
			sub("delete", "cmd.cases.delete.desc", userOpt("cmd.cases.user"), typeOpt, numberOpt),
			sub("reset", "cmd.cases.reset.desc", userOpt("cmd.cases.user")),
			sub("reset-all", "cmd.cases.resetall.desc"),
		),
		cmd("purge", discord.PermissionManageMessages,
			discord.ApplicationCommandOptionInt{Name: "amount", Description: d("cmd.purge.amount"), DescriptionLocalizations: l("cmd.purge.amount"), Required: true, MinValue: &minPurge, MaxValue: &maxPurge},
			discord.ApplicationCommandOptionUser{Name: "user", Description: d("cmd.purge.user"), DescriptionLocalizations: l("cmd.purge.user")},
		),
	}
}

func (m *Module) Register(r handler.Router) {
	guard := func(h handler.CommandHandler) handler.CommandHandler { return m.app.RequireModule(m, h) }
	r.Command("/ban", guard(m.ban))
	r.Command("/unban", guard(m.unban))
	r.Command("/kick", guard(m.kick))
	r.Command("/timeout", guard(m.timeout))
	r.Command("/untimeout", guard(m.untimeout))
	r.Command("/warn", guard(m.warn))
	r.Command("/warnings", guard(m.warnings))
	r.Route("/cases", func(r handler.Router) {
		r.Command("/view", guard(m.casesView))
		r.Command("/delete", guard(m.casesDelete))
		r.Command("/reset", guard(m.casesReset))
		r.Command("/reset-all", guard(m.casesResetAll))
	})
	r.ButtonComponent(resetAllConfirm, m.resetAllConfirmed)
	r.ButtonComponent(resetAllCancel, m.resetAllCancelled)
	r.Command("/purge", guard(m.purge))
}

// ---------------------------------------------------------------- shared steps

// target is the member an action is about.
type target struct {
	user   discord.User
	member *discord.ResolvedMember // nil when the user is not in the server
}

func (m *Module) readTarget(e *handler.CommandEvent) target {
	data := e.SlashCommandInteractionData()
	t := target{user: data.User("user")}
	if member, ok := data.OptMember("user"); ok {
		t.member = &member
	}
	return t
}

// checkTarget refuses actions on yourself, on Fenrir, and on anyone ranked at or above you or Fenrir.
// It replies with the reason and returns false when the action must not go ahead.
func (m *Module) checkTarget(e *handler.CommandEvent, t target, needMember bool) (bool, error) {
	guildID := *e.GuildID()
	switch {
	case t.user.ID == e.User().ID:
		return false, m.app.ErrorEmbed(e, m.app.T(e, "mod.err.self"))
	case t.user.ID == e.Client().ApplicationID:
		return false, m.app.ErrorEmbed(e, m.app.T(e, "mod.err.fenrir"))
	case t.member == nil && needMember:
		return false, m.app.ErrorEmbed(e, m.app.T(e, "mod.err.not_member"))
	case t.member == nil:
		return true, nil
	}

	caches := e.Client().Caches
	targetRank := rankOf(caches, guildID, t.user.ID, t.member.RoleIDs)

	var modRoles []snowflake.ID
	if mod := e.Member(); mod != nil {
		modRoles = mod.RoleIDs
	}
	if !rankOf(caches, guildID, e.User().ID, modRoles).Outranks(targetRank) {
		return false, m.app.ErrorEmbed(e, m.app.T(e, "mod.err.above_you"))
	}

	self, err := e.Client().Rest.GetMember(guildID, e.Client().ApplicationID)
	if err != nil {
		m.app.Log.Warn("could not read Fenrir's own roles", slog.Any("err", err))
		return false, m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	if !rankOf(caches, guildID, e.Client().ApplicationID, self.RoleIDs).Outranks(targetRank) {
		return false, m.app.ErrorEmbed(e, m.app.T(e, "mod.err.above_fenrir"))
	}
	return true, nil
}

func (m *Module) reason(e *handler.CommandEvent) string {
	if r, ok := e.SlashCommandInteractionData().OptString("reason"); ok {
		return strings.TrimSpace(r)
	}
	return ""
}

// auditReason is what Discord shows in the server's audit log.
func auditReason(e *handler.CommandEvent, reason string) rest.RequestOpt {
	text := fmt.Sprintf("%s (%s) via Fenrir", e.User().Username, e.User().ID)
	if reason != "" {
		text = reason + " | " + text
	}
	if len(text) > 512 {
		text = text[:512]
	}
	return rest.WithReason(text)
}

// guildLang is the language for messages that are not replies (DMs, mod-log).
func (m *Module) guildLang(ctx context.Context, guildID snowflake.ID) string {
	if lang, err := m.app.Settings.Language(ctx, guildID); err == nil && lang != "" {
		return lang
	}
	return i18n.Fallback
}

// label is "Warning #2", or just "Kick" for actions without a number.
func (m *Module) label(lang string, c Case) string {
	name := m.app.I18n.T(lang, "mod.action."+string(c.Action))
	if c.Action.Numbered() && c.Number > 0 {
		return fmt.Sprintf("%s #%d", name, c.Number)
	}
	return name
}

// notify sends the member a private message about the action taken by a moderator.
func (m *Module) notify(e *handler.CommandEvent, userID snowflake.ID, key string, vars i18n.Vars) {
	m.dm(e.Ctx, e.Client(), *e.GuildID(), userID, key, vars)
}

// dm sends a member a private message about an action. Failures are ignored:
// many people do not accept DMs from server members, and bots never do.
func (m *Module) dm(ctx context.Context, client *bot.Client, guildID, userID snowflake.ID, key string, vars i18n.Vars) {
	lang := m.guildLang(ctx, guildID)
	serverName := guildID.String()
	if guild, ok := client.Caches.Guild(guildID); ok {
		serverName = guild.Name
	}
	vars["server"] = serverName
	if vars["reason"] == "" {
		vars["reason"] = m.app.I18n.T(lang, "mod.no_reason")
	}
	dm, err := client.Rest.CreateDMChannel(userID)
	if err != nil {
		return
	}
	if _, err = client.Rest.CreateMessage(dm.ID(), discord.MessageCreate{Content: m.app.I18n.T(lang, key, vars)}); err != nil {
		m.app.Log.Debug("moderation DM not delivered", slog.String("user", userID.String()))
	}
}

// failed explains a Discord error to the moderator, after the reply was deferred.
func (m *Module) failed(e *handler.CommandEvent, err error) error {
	key := "common.error"
	var restErr *rest.Error
	if errors.As(err, &restErr) && restErr.Code == rest.JSONErrorCodeLackPermissionsToPerformAction {
		key = "mod.err.missing_permission"
	} else {
		m.app.Log.Error("moderation action failed", slog.Any("err", err))
	}
	text := m.app.Emojis.Get("fenrir_warning") + " " + m.app.T(e, key)
	_, uerr := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
	return uerr
}

// record saves the case (warnings, timeouts and bans only), answers the moderator and posts to the mod-log.
func (m *Module) record(e *handler.CommandEvent, c Case) error {
	c.GuildID = *e.GuildID()
	c.ModeratorID = e.User().ID
	saved, err := m.cases.Create(e.Ctx, c)
	if err != nil {
		m.app.Log.Error("save case", slog.Any("err", err))
		return m.failed(e, err)
	}
	saved.ExpiresAt = c.ExpiresAt

	_, err = e.UpdateInteractionResponse(discord.MessageUpdate{
		Embeds:          &[]discord.Embed{m.summaryEmbed(m.app.EventLang(e), saved)},
		AllowedMentions: &discord.AllowedMentions{},
	})
	m.postModLog(e.Ctx, saved)
	return err
}

// summaryEmbed is the short public confirmation after an action.
func (m *Module) summaryEmbed(lang string, c Case) discord.Embed {
	tr := m.app.I18n
	vars := i18n.Vars{"user": fmt.Sprintf("<@%d>", c.TargetID), "duration": FormatDuration(c.Duration)}
	key := "mod.done." + string(c.Action)
	if c.Action == ActionBan && c.Duration > 0 {
		key = "mod.done.tempban"
	}
	desc := m.app.Emojis.Get(actionEmojis[c.Action]) + " " + tr.T(lang, key, vars)
	if c.Reason != "" {
		desc += "\n" + tr.T(lang, "mod.field.reason") + ": " + c.Reason
	}
	embed := discord.Embed{Description: desc, Color: actionColors[c.Action]}
	if c.Action.Numbered() {
		embed.Footer = &discord.EmbedFooter{Text: tr.T(lang, "mod.footer.numbered", i18n.Vars{"label": m.label(lang, c)})}
	}
	return embed
}

// caseEmbed is the full record of an action, used in the mod-log and by /cases view.
func (m *Module) caseEmbed(lang string, c Case) discord.Embed {
	tr := m.app.I18n
	reason := c.Reason
	if reason == "" {
		reason = tr.T(lang, "mod.no_reason")
	}
	var fields []discord.EmbedField
	if c.TargetID != 0 {
		fields = append(fields, discord.EmbedField{Name: tr.T(lang, "mod.field.user"), Value: fmt.Sprintf("<@%d>\n`%d`", c.TargetID, c.TargetID), Inline: ptr(true)})
	}
	fields = append(fields, discord.EmbedField{Name: tr.T(lang, "mod.field.moderator"), Value: fmt.Sprintf("<@%d>", c.ModeratorID), Inline: ptr(true)})
	if c.Duration > 0 {
		fields = append(fields, discord.EmbedField{Name: tr.T(lang, "mod.field.duration"), Value: FormatDuration(c.Duration), Inline: ptr(true)})
	}
	if !c.ExpiresAt.IsZero() {
		fields = append(fields, discord.EmbedField{Name: tr.T(lang, "mod.field.expires"), Value: fmt.Sprintf("<t:%d:R>", c.ExpiresAt.Unix()), Inline: ptr(true)})
	}
	fields = append(fields, discord.EmbedField{Name: tr.T(lang, "mod.field.reason"), Value: reason})

	created := c.CreatedAt
	return discord.Embed{
		Title:     m.app.Emojis.Get(actionEmojis[c.Action]) + " " + m.label(lang, c),
		Color:     actionColors[c.Action],
		Fields:    fields,
		Timestamp: &created,
	}
}

// postModLog posts a case in the server's mod-log channel. Extra fields are shown but never stored.
func (m *Module) postModLog(ctx context.Context, c Case, extra ...discord.EmbedField) {
	channelID, err := m.app.Settings.ModLogChannel(ctx, c.GuildID)
	if err != nil || channelID == 0 || m.app.Client == nil {
		return
	}
	embed := m.caseEmbed(m.guildLang(ctx, c.GuildID), c)
	embed.Fields = append(embed.Fields, extra...)
	if _, err = m.app.Client.Rest.CreateMessage(channelID, discord.MessageCreate{
		Embeds:          []discord.Embed{embed},
		AllowedMentions: &discord.AllowedMentions{},
	}); err != nil {
		m.app.Log.Warn("mod-log post failed", slog.String("channel", channelID.String()), slog.Any("err", err))
	}
}

// ---------------------------------------------------------------- actions

func (m *Module) ban(e *handler.CommandEvent) error {
	t := m.readTarget(e)
	if ok, err := m.checkTarget(e, t, false); !ok {
		return err
	}
	data := e.SlashCommandInteractionData()

	var duration time.Duration
	if raw, ok := data.OptString("duration"); ok {
		d, err := ParseDuration(raw)
		if err != nil {
			return m.app.ErrorEmbed(e, m.app.T(e, "mod.err.duration"))
		}
		duration = d
	}
	var deleteFor time.Duration
	if raw, ok := data.OptString("delete_messages"); ok {
		var secs int
		_, _ = fmt.Sscan(raw, &secs)
		deleteFor = time.Duration(secs) * time.Second
	}

	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	reason := m.reason(e)

	// Message first: after the ban Fenrir may no longer share a server with them.
	if t.member != nil {
		key, vars := "mod.dm.ban", i18n.Vars{"reason": reason}
		if duration > 0 {
			key, vars["duration"] = "mod.dm.tempban", FormatDuration(duration)
		}
		m.notify(e, t.user.ID, key, vars)
	}

	if err := e.Client().Rest.AddBan(*e.GuildID(), t.user.ID, deleteFor, auditReason(e, reason)); err != nil {
		return m.failed(e, err)
	}

	c := Case{Action: ActionBan, TargetID: t.user.ID, Reason: reason, Duration: duration}
	var err error
	if duration > 0 {
		c.ExpiresAt = time.Now().Add(duration)
		err = m.cases.AddTempban(e.Ctx, *e.GuildID(), t.user.ID, c.ExpiresAt)
	} else {
		err = m.cases.RemoveTempban(e.Ctx, *e.GuildID(), t.user.ID) // a permanent ban replaces a temporary one
	}
	if err != nil {
		m.app.Log.Error("schedule tempban", slog.Any("err", err))
	}
	return m.record(e, c)
}

func (m *Module) unban(e *handler.CommandEvent) error {
	t := m.readTarget(e)
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	reason := m.reason(e)
	if err := e.Client().Rest.DeleteBan(*e.GuildID(), t.user.ID, auditReason(e, reason)); err != nil {
		var restErr *rest.Error
		if errors.As(err, &restErr) && restErr.Code == rest.JSONErrorCodeUnknownBan {
			text := m.app.Emojis.Get("fenrir_info") + " " + m.app.T(e, "mod.err.not_banned")
			_, uerr := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
			return uerr
		}
		return m.failed(e, err)
	}
	if err := m.cases.RemoveTempban(e.Ctx, *e.GuildID(), t.user.ID); err != nil {
		m.app.Log.Warn("remove tempban", slog.Any("err", err))
	}
	return m.record(e, Case{Action: ActionUnban, TargetID: t.user.ID, Reason: reason})
}

func (m *Module) kick(e *handler.CommandEvent) error {
	t := m.readTarget(e)
	if ok, err := m.checkTarget(e, t, true); !ok {
		return err
	}
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	reason := m.reason(e)
	m.notify(e, t.user.ID, "mod.dm.kick", i18n.Vars{"reason": reason})
	if err := e.Client().Rest.RemoveMember(*e.GuildID(), t.user.ID, auditReason(e, reason)); err != nil {
		return m.failed(e, err)
	}
	return m.record(e, Case{Action: ActionKick, TargetID: t.user.ID, Reason: reason})
}

func (m *Module) timeout(e *handler.CommandEvent) error {
	t := m.readTarget(e)
	if ok, err := m.checkTarget(e, t, true); !ok {
		return err
	}
	duration, err := ParseDuration(e.SlashCommandInteractionData().String("duration"))
	if err != nil || duration > maxTimeout {
		return m.app.ErrorEmbed(e, m.app.T(e, "mod.err.timeout_duration"))
	}
	if err = e.DeferCreateMessage(false); err != nil {
		return err
	}
	reason := m.reason(e)
	until := time.Now().Add(duration)
	if _, err = e.Client().Rest.UpdateMember(*e.GuildID(), t.user.ID,
		discord.MemberUpdate{CommunicationDisabledUntil: omit.New(&until)}, auditReason(e, reason)); err != nil {
		return m.failed(e, err)
	}
	m.notify(e, t.user.ID, "mod.dm.timeout", i18n.Vars{"reason": reason, "duration": FormatDuration(duration)})
	return m.record(e, Case{Action: ActionTimeout, TargetID: t.user.ID, Reason: reason, Duration: duration})
}

func (m *Module) untimeout(e *handler.CommandEvent) error {
	t := m.readTarget(e)
	if ok, err := m.checkTarget(e, t, true); !ok {
		return err
	}
	if t.member.CommunicationDisabledUntil == nil || t.member.CommunicationDisabledUntil.Before(time.Now()) {
		return m.app.ErrorEmbed(e, m.app.T(e, "mod.err.not_timed_out"))
	}
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	reason := m.reason(e)
	if _, err := e.Client().Rest.UpdateMember(*e.GuildID(), t.user.ID,
		discord.MemberUpdate{CommunicationDisabledUntil: omit.New[*time.Time](nil)}, auditReason(e, reason)); err != nil {
		return m.failed(e, err)
	}
	return m.record(e, Case{Action: ActionUntimeout, TargetID: t.user.ID, Reason: reason})
}

func (m *Module) warn(e *handler.CommandEvent) error {
	t := m.readTarget(e)
	if ok, err := m.checkTarget(e, t, true); !ok {
		return err
	}
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	reason := m.reason(e)
	m.notify(e, t.user.ID, "mod.dm.warn", i18n.Vars{"reason": reason})
	return m.record(e, Case{Action: ActionWarn, TargetID: t.user.ID, Reason: reason})
}

func (m *Module) purge(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	amount := data.Int("amount")
	filter, byUser := data.OptUser("user")
	channelID := e.Channel().ID()

	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	msgs, err := e.Client().Rest.GetMessages(channelID, 0, 0, 0, 100)
	if err != nil {
		return m.failed(e, err)
	}
	cutoff := time.Now().Add(-bulkDeleteMaxAge + time.Minute)
	var ids []snowflake.ID
	for _, msg := range msgs {
		if len(ids) == amount {
			break
		}
		if msg.InteractionMetadata != nil && msg.InteractionMetadata.ID == e.ID() {
			continue // this command's own "thinking…" reply
		}
		if byUser && msg.Author.ID != filter.ID {
			continue
		}
		if msg.ID.Time().Before(cutoff) {
			break // older messages cannot be bulk-deleted
		}
		ids = append(ids, msg.ID)
	}

	switch len(ids) {
	case 0:
		text := m.app.Emojis.Get("fenrir_info") + " " + m.app.T(e, "mod.purge.none")
		if byUser {
			text = m.app.Emojis.Get("fenrir_info") + " " + m.app.T(e, "mod.purge.none_user", i18n.Vars{"user": filter.Mention()})
		}
		_, err = e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text, AllowedMentions: &discord.AllowedMentions{}})
		return err
	case 1:
		err = e.Client().Rest.DeleteMessage(channelID, ids[0], auditReason(e, ""))
	default:
		err = e.Client().Rest.BulkDeleteMessages(channelID, ids, auditReason(e, ""))
	}
	if err != nil {
		return m.failed(e, err)
	}

	c := Case{GuildID: *e.GuildID(), Action: ActionPurge, ModeratorID: e.User().ID, CreatedAt: time.Now(),
		Reason: m.app.I18n.T(m.guildLang(e.Ctx, *e.GuildID()), "mod.purge.reason", i18n.Vars{"count": len(ids), "channel": fmt.Sprintf("<#%d>", channelID)})}
	if byUser {
		c.TargetID = filter.ID
	}
	m.postModLog(e.Ctx, c)

	text := m.app.Emojis.Get("fenrir_trash") + " " + m.plural(m.app.EventLang(e), "mod.purge.done", len(ids))
	_, err = e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
	return err
}

// plural picks key.one or key.other and fills {count}.
func (m *Module) plural(lang, key string, count int) string {
	form := ".other"
	if count == 1 {
		form = ".one"
	}
	return m.app.I18n.T(lang, key+form, i18n.Vars{"count": count})
}

// ---------------------------------------------------------------- case history

func (m *Module) warnings(e *handler.CommandEvent) error {
	user := e.SlashCommandInteractionData().User("user")
	guildID := *e.GuildID()
	byType, total, err := m.cases.ForUser(e.Ctx, guildID, user.ID)
	if err != nil {
		m.app.Log.Error("case history", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	tr := m.app.I18n
	if total == 0 {
		return core.Ephemeral(e, m.app.Emojis.Get("fenrir_paw_check")+" "+tr.T(lang, "mod.history.clean", i18n.Vars{"user": user.Mention()}))
	}

	var fields []discord.EmbedField
	for _, action := range NumberedActions {
		list := byType[action]
		if len(list) == 0 {
			continue
		}
		var b strings.Builder
		start := 0
		if len(list) > casesPerTypeShown {
			start = len(list) - casesPerTypeShown
			fmt.Fprintf(&b, "*%s*\n", tr.T(lang, "mod.history.older", i18n.Vars{"count": start}))
		}
		for _, c := range list[start:] {
			reason := c.Reason
			if reason == "" {
				reason = "*" + tr.T(lang, "mod.no_reason") + "*"
			}
			extra := ""
			if c.Duration > 0 {
				extra = " · " + FormatDuration(c.Duration)
			}
			fmt.Fprintf(&b, "`#%d` %s%s · <t:%d:R>\n", c.Number, reason, extra, c.CreatedAt.Unix())
		}
		fields = append(fields, discord.EmbedField{
			Name:  fmt.Sprintf("%s %s (%d)", m.app.Emojis.Get(actionEmojis[action]), tr.T(lang, "mod.plural."+string(action)), len(list)),
			Value: b.String(),
		})
	}

	days, _ := m.app.Settings.CaseExpiryDays(e.Ctx, guildID, DefaultExpiryDays)
	footer := tr.T(lang, "mod.history.expiry", i18n.Vars{"days": days})
	if days == 0 {
		footer = tr.T(lang, "mod.history.no_expiry")
	}
	embed := discord.Embed{
		Title:  m.app.Emojis.Get("fenrir_log") + " " + tr.T(lang, "mod.history.title", i18n.Vars{"user": user.EffectiveName()}),
		Color:  core.ColorPrimary,
		Fields: fields,
		Footer: &discord.EmbedFooter{Text: footer},
	}
	return e.CreateMessage(discord.MessageCreate{Embeds: []discord.Embed{embed}, Flags: discord.MessageFlagEphemeral})
}

// caseArgs reads user, type and number from /cases view and /cases delete.
func caseArgs(e *handler.CommandEvent) (discord.User, Action, int) {
	data := e.SlashCommandInteractionData()
	return data.User("user"), Action(data.String("type")), data.Int("number")
}

func (m *Module) notFound(e *handler.CommandEvent, user discord.User, action Action, number int) error {
	lang := m.app.EventLang(e)
	label := m.label(lang, Case{Action: action, Number: number})
	return m.app.ErrorEmbed(e, m.app.I18n.T(lang, "mod.err.no_case", i18n.Vars{"user": user.Mention(), "label": label}))
}

func (m *Module) casesView(e *handler.CommandEvent) error {
	user, action, number := caseArgs(e)
	c, err := m.cases.Get(e.Ctx, *e.GuildID(), user.ID, action, number)
	if errors.Is(err, ErrCaseNotFound) {
		return m.notFound(e, user, action, number)
	}
	if err != nil {
		m.app.Log.Error("get case", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{m.caseEmbed(m.app.EventLang(e), c)},
		Flags:  discord.MessageFlagEphemeral,
	})
}

func (m *Module) casesDelete(e *handler.CommandEvent) error {
	user, action, number := caseArgs(e)
	err := m.cases.Delete(e.Ctx, *e.GuildID(), user.ID, action, number)
	if errors.Is(err, ErrCaseNotFound) {
		return m.notFound(e, user, action, number)
	}
	if err != nil {
		m.app.Log.Error("delete case", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	label := m.label(lang, Case{Action: action, Number: number})
	m.app.Log.Info("case deleted", slog.String("guild", e.GuildID().String()), slog.String("user", user.ID.String()), slog.String("case", label), slog.String("by", e.User().ID.String()))
	return core.Ephemeral(e, m.app.Emojis.Get("fenrir_trash")+" "+m.app.I18n.T(lang, "mod.cases.deleted", i18n.Vars{"label": label, "user": user.Mention()}))
}

func (m *Module) casesReset(e *handler.CommandEvent) error {
	user := e.SlashCommandInteractionData().User("user")
	n, err := m.cases.DeleteUser(e.Ctx, *e.GuildID(), user.ID)
	if err != nil {
		m.app.Log.Error("reset cases", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	if n == 0 {
		return core.Ephemeral(e, m.app.Emojis.Get("fenrir_paw_check")+" "+m.app.I18n.T(lang, "mod.history.clean", i18n.Vars{"user": user.Mention()}))
	}
	m.app.Log.Info("member cases reset", slog.String("guild", e.GuildID().String()), slog.String("user", user.ID.String()), slog.Int("count", n), slog.String("by", e.User().ID.String()))
	text := m.app.I18n.T(lang, "mod.cases.reset", i18n.Vars{"user": user.Mention(), "cases": m.plural(lang, "mod.count.cases", n)})
	return core.Ephemeral(e, m.app.Emojis.Get("fenrir_trash")+" "+text)
}

// canManageServer reports whether the member has Manage Server (needed to wipe the whole history).
func canManageServer(member *discord.ResolvedMember) bool {
	return member != nil && member.Permissions.Has(discord.PermissionManageGuild)
}

func (m *Module) casesResetAll(e *handler.CommandEvent) error {
	if !canManageServer(e.Member()) {
		return m.app.ErrorEmbed(e, m.app.T(e, "mod.err.manage_guild"))
	}
	n, err := m.cases.CountGuild(e.Ctx, *e.GuildID())
	if err != nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	lang := m.app.EventLang(e)
	tr := m.app.I18n
	if n == 0 {
		return core.Ephemeral(e, m.app.Emojis.Get("fenrir_info")+" "+tr.T(lang, "mod.cases.empty"))
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{
			Description: m.app.Emojis.Get("fenrir_warning") + " " + tr.T(lang, "mod.cases.resetall.confirm", i18n.Vars{"cases": m.plural(lang, "mod.count.cases", n)}),
			Color:       core.ColorError,
		}},
		Components: []discord.LayoutComponent{discord.NewActionRow(
			discord.NewDangerButton(tr.T(lang, "mod.cases.resetall.yes"), resetAllConfirm),
			discord.NewSecondaryButton(tr.T(lang, "mod.cases.resetall.no"), resetAllCancel),
		)},
		Flags: discord.MessageFlagEphemeral,
	})
}

func (m *Module) resetAllConfirmed(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	lang := m.app.Lang(e.Ctx, e.GuildID(), e.Locale())
	tr := m.app.I18n
	if e.GuildID() == nil || !canManageServer(e.Member()) {
		text := tr.T(lang, "mod.err.manage_guild")
		return e.UpdateMessage(discord.MessageUpdate{Content: &text, Embeds: &[]discord.Embed{}, Components: &[]discord.LayoutComponent{}})
	}
	n, err := m.cases.DeleteGuild(e.Ctx, *e.GuildID())
	text := m.app.Emojis.Get("fenrir_trash") + " " + tr.T(lang, "mod.cases.resetall.done", i18n.Vars{"cases": m.plural(lang, "mod.count.cases", n)})
	if err != nil {
		m.app.Log.Error("reset all cases", slog.Any("err", err))
		text = tr.T(lang, "common.error")
	} else {
		m.app.Log.Info("all cases reset", slog.String("guild", e.GuildID().String()), slog.Int("count", n), slog.String("by", e.User().ID.String()))
	}
	return e.UpdateMessage(discord.MessageUpdate{Content: &text, Embeds: &[]discord.Embed{}, Components: &[]discord.LayoutComponent{}})
}

func (m *Module) resetAllCancelled(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	text := m.app.Emojis.Get("fenrir_paw_check") + " " + m.app.I18n.T(m.app.Lang(e.Ctx, e.GuildID(), e.Locale()), "mod.cases.resetall.cancelled")
	return e.UpdateMessage(discord.MessageUpdate{Content: &text, Embeds: &[]discord.Embed{}, Components: &[]discord.LayoutComponent{}})
}

// ---------------------------------------------------------------- background jobs

func (m *Module) background() {
	tempbans := time.NewTicker(tempbanInterval)
	expiry := time.NewTicker(expiryInterval)
	defer tempbans.Stop()
	defer expiry.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-tempbans.C:
			if m.app.Client != nil {
				m.liftDueTempbans()
			}
		case <-expiry.C:
			m.deleteExpiredCases()
		}
	}
}

// liftDueTempbans unbans members whose temporary ban is over, even after a restart.
func (m *Module) liftDueTempbans() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	due, err := m.cases.DueTempbans(ctx)
	if err != nil {
		m.app.Log.Error("load due tempbans", slog.Any("err", err))
		return
	}
	for _, tb := range due {
		reason := m.app.I18n.T(m.guildLang(ctx, tb.GuildID), "mod.tempban_expired")
		err := m.app.Client.Rest.DeleteBan(tb.GuildID, tb.UserID, rest.WithReason(reason))
		var restErr *rest.Error
		if err != nil && !(errors.As(err, &restErr) && restErr.Code == rest.JSONErrorCodeUnknownBan) {
			m.app.Log.Warn("lift tempban", slog.String("user", tb.UserID.String()), slog.Any("err", err))
			continue // try again on the next tick
		}
		if err = m.cases.RemoveTempban(ctx, tb.GuildID, tb.UserID); err != nil {
			m.app.Log.Error("remove tempban", slog.Any("err", err))
			continue
		}
		m.postModLog(ctx, Case{
			GuildID: tb.GuildID, Action: ActionUnban, TargetID: tb.UserID,
			ModeratorID: m.app.Client.ApplicationID, Reason: reason, CreatedAt: time.Now(),
		})
		m.app.Log.Info("temporary ban lifted", slog.String("guild", tb.GuildID.String()), slog.String("user", tb.UserID.String()))
	}
}

func (m *Module) deleteExpiredCases() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n, err := m.cases.DeleteExpired(ctx)
	if err != nil {
		m.app.Log.Error("delete expired cases", slog.Any("err", err))
		return
	}
	if n > 0 {
		m.app.Log.Info("expired cases deleted", slog.Int("count", n))
	}
}

func ptr[T any](v T) *T { return &v }
