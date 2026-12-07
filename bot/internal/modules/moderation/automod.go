package moderation

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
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
	noticeLifetime  = 6 * time.Second  // how long the "message removed" notice stays
	noticeCooldown  = 10 * time.Second // at most one notice per member in this time
	snippetLength   = 300
	maxTimeoutMins  = 40320 // 28 days
	spamPruneEvery  = time.Minute
	automodDeadline = 10 * time.Second
)

// AutoMod deletes messages that break a server's rules and, if the server wants, warns or
// times out the author. It shares cases and the mod-log with the moderation module.
type AutoMod struct {
	app     *core.App
	mod     *Module
	config  *core.ModuleConfig[AutoModConfig]
	spam    *SpamTracker
	stop    chan struct{}
	mu      sync.Mutex
	noticed map[spamKey]time.Time
}

// NewAutoMod creates the AutoMod module on top of the moderation module.
func NewAutoMod(app *core.App, mod *Module) *AutoMod {
	a := &AutoMod{
		app:     app,
		mod:     mod,
		config:  core.NewModuleConfig(app.DB, "automod", defaultAutoModConfig),
		spam:    NewSpamTracker(),
		stop:    make(chan struct{}),
		noticed: map[spamKey]time.Time{},
	}
	go a.prune()
	return a
}

func (a *AutoMod) Name() string         { return "automod" }
func (a *AutoMod) Toggleable() bool     { return true }
func (a *AutoMod) DefaultEnabled() bool { return true } // every filter starts off, so nothing happens until set up
func (a *AutoMod) Close()               { close(a.stop) }

func (a *AutoMod) prune() {
	t := time.NewTicker(spamPruneEvery)
	defer t.Stop()
	for {
		select {
		case <-a.stop:
			return
		case now := <-t.C:
			a.spam.Prune(now, time.Minute)
			a.mu.Lock()
			for k, at := range a.noticed {
				if now.Sub(at) > noticeCooldown {
					delete(a.noticed, k)
				}
			}
			a.mu.Unlock()
		}
	}
}

// ---------------------------------------------------------------- commands

func (a *AutoMod) Commands() []discord.ApplicationCommandCreate {
	tr := a.app.I18n
	d := func(key string) string { return tr.T("en", key) }
	l := tr.Localizations
	sub := func(name, key string, opts ...discord.ApplicationCommandOption) discord.ApplicationCommandOptionSubCommand {
		return discord.ApplicationCommandOptionSubCommand{Name: name, Description: d(key), DescriptionLocalizations: l(key), Options: opts}
	}
	group := func(name, key string, subs ...discord.ApplicationCommandOptionSubCommand) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionSubCommandGroup{Name: name, Description: d(key), DescriptionLocalizations: l(key), Options: subs}
	}
	intOpt := func(name, key string, required bool, lo, hi int) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionInt{Name: name, Description: d(key), DescriptionLocalizations: l(key), Required: required, MinValue: &lo, MaxValue: &hi}
	}
	strOpt := func(name, key string, maxLen int) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionString{Name: name, Description: d(key), DescriptionLocalizations: l(key), Required: true, MaxLength: &maxLen}
	}

	var filterChoices []discord.ApplicationCommandOptionChoiceString
	for _, f := range Filters {
		key := "automod.filter." + string(f)
		filterChoices = append(filterChoices, discord.ApplicationCommandOptionChoiceString{Name: d(key), NameLocalizations: l(key), Value: string(f)})
	}
	var punishChoices []discord.ApplicationCommandOptionChoiceString
	for _, p := range []Punishment{PunishDelete, PunishWarn, PunishTimeout} {
		key := "automod.punish." + string(p)
		punishChoices = append(punishChoices, discord.ApplicationCommandOptionChoiceString{Name: d(key), NameLocalizations: l(key), Value: string(p)})
	}

	return []discord.ApplicationCommandCreate{discord.SlashCommandCreate{
		Name: "automod", Description: d("cmd.automod.desc"), DescriptionLocalizations: l("cmd.automod.desc"),
		DefaultMemberPermissions: omit.NewPtr(discord.PermissionManageGuild), Contexts: core.GuildOnlyContexts,
		Options: []discord.ApplicationCommandOption{
			sub("status", "cmd.automod.status.desc"),
			sub("test", "cmd.automod.test.desc", strOpt("text", "cmd.automod.test.text", 2000)),
			sub("staff", "cmd.automod.staff.desc",
				discord.ApplicationCommandOptionBool{Name: "check", Description: d("cmd.automod.staff.check"), DescriptionLocalizations: l("cmd.automod.staff.check"), Required: true},
			),
			sub("filter", "cmd.automod.filter.desc",
				discord.ApplicationCommandOptionString{Name: "filter", Description: d("cmd.automod.filter.filter"), DescriptionLocalizations: l("cmd.automod.filter.filter"), Required: true, Choices: filterChoices},
				discord.ApplicationCommandOptionBool{Name: "enabled", Description: d("cmd.automod.filter.enabled"), DescriptionLocalizations: l("cmd.automod.filter.enabled"), Required: true},
			),
			sub("spam", "cmd.automod.spam.desc",
				intOpt("messages", "cmd.automod.spam.messages", true, 3, 20),
				intOpt("seconds", "cmd.automod.spam.seconds", true, 2, 60),
			),
			sub("mentions", "cmd.automod.mentions.desc", intOpt("max", "cmd.automod.mentions.max", true, 2, 50)),
			sub("punishment", "cmd.automod.punishment.desc",
				discord.ApplicationCommandOptionString{Name: "type", Description: d("cmd.automod.punishment.type"), DescriptionLocalizations: l("cmd.automod.punishment.type"), Required: true, Choices: punishChoices},
				intOpt("timeout_minutes", "cmd.automod.minutes", false, 1, maxTimeoutMins),
			),
			sub("escalation", "cmd.automod.escalation.desc",
				intOpt("warnings", "cmd.automod.escalation.warnings", true, 0, 20),
				intOpt("timeout_minutes", "cmd.automod.minutes", false, 1, maxTimeoutMins),
			),
			group("words", "cmd.automod.words.desc",
				sub("add", "cmd.automod.words.add", strOpt("word", "cmd.automod.words.word", maxWordLength)),
				sub("remove", "cmd.automod.words.remove", strOpt("word", "cmd.automod.words.word", maxWordLength)),
				sub("list", "cmd.automod.words.list"),
			),
			group("links", "cmd.automod.links.desc",
				sub("allow", "cmd.automod.links.allow", strOpt("domain", "cmd.automod.links.domain", 100)),
				sub("remove", "cmd.automod.links.remove", strOpt("domain", "cmd.automod.links.domain", 100)),
			),
			group("exempt", "cmd.automod.exempt.desc",
				sub("role", "cmd.automod.exempt.role", discord.ApplicationCommandOptionRole{Name: "role", Description: d("cmd.automod.exempt.role"), DescriptionLocalizations: l("cmd.automod.exempt.role"), Required: true}),
				sub("channel", "cmd.automod.exempt.channel", discord.ApplicationCommandOptionChannel{Name: "channel", Description: d("cmd.automod.exempt.channel"), DescriptionLocalizations: l("cmd.automod.exempt.channel"), Required: true}),
			),
		},
	}}
}

func (a *AutoMod) Register(r handler.Router) {
	guard := func(h handler.CommandHandler) handler.CommandHandler { return a.app.RequireModule(a, h) }
	r.Route("/automod", func(r handler.Router) {
		r.Command("/status", guard(a.status))
		r.Command("/test", guard(a.test))
		r.Command("/staff", guard(a.setStaff))
		r.Command("/filter", guard(a.setFilter))
		r.Command("/spam", guard(a.setSpam))
		r.Command("/mentions", guard(a.setMentions))
		r.Command("/punishment", guard(a.setPunishment))
		r.Command("/escalation", guard(a.setEscalation))
		r.Command("/words/add", guard(a.wordsAdd))
		r.Command("/words/remove", guard(a.wordsRemove))
		r.Command("/words/list", guard(a.wordsList))
		r.Command("/links/allow", guard(a.linksAllow))
		r.Command("/links/remove", guard(a.linksRemove))
		r.Command("/exempt/role", guard(a.exemptRole))
		r.Command("/exempt/channel", guard(a.exemptChannel))
	})
}

// update changes the config and answers with a confirmation (or an error).
func (a *AutoMod) update(e *handler.CommandEvent, change func(*AutoModConfig), key string, vars i18n.Vars) error {
	if _, err := a.config.Update(e.Ctx, *e.GuildID(), change); err != nil {
		a.app.Log.Error("save automod config", slog.Any("err", err))
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	return core.Ephemeral(e, a.app.Emojis.Get("fenrir_shield")+" "+a.app.T(e, key, vars))
}

func (a *AutoMod) filterName(lang string, f Filter) string {
	return a.app.I18n.T(lang, "automod.filter."+string(f))
}

func (a *AutoMod) status(e *handler.CommandEvent) error {
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	lang := a.app.EventLang(e)
	tr := a.app.I18n
	var b strings.Builder
	for _, f := range Filters {
		state := a.app.Emojis.Get("fenrir_offline")
		if cfg.Enabled[f] {
			state = a.app.Emojis.Get("fenrir_online")
		}
		detail := ""
		switch f {
		case FilterSpam:
			detail = tr.T(lang, "automod.status.spam", i18n.Vars{"messages": cfg.SpamMessages, "seconds": cfg.SpamSeconds})
		case FilterMentions:
			detail = tr.T(lang, "automod.status.mentions", i18n.Vars{"max": cfg.MaxMentions})
		case FilterWords:
			detail = tr.T(lang, "automod.status.words", i18n.Vars{"count": len(cfg.Words)})
		case FilterLinks:
			if len(cfg.AllowedDomains) > 0 {
				detail = tr.T(lang, "automod.status.domains", i18n.Vars{"domains": "`" + strings.Join(cfg.AllowedDomains, "`, `") + "`"})
			}
		}
		fmt.Fprintf(&b, "%s **%s**", state, a.filterName(lang, f))
		if detail != "" {
			b.WriteString(" · " + detail)
		}
		b.WriteString("\n")
	}

	punish := tr.T(lang, "automod.punish."+string(cfg.Punishment))
	if cfg.Punishment == PunishTimeout {
		punish += " (" + FormatDuration(time.Duration(cfg.TimeoutMinutes)*time.Minute) + ")"
	}
	escalation := tr.T(lang, "automod.status.escalation_off")
	if cfg.EscalateAfter > 0 {
		escalation = tr.T(lang, "automod.status.escalation", i18n.Vars{"warnings": cfg.EscalateAfter, "duration": FormatDuration(time.Duration(cfg.EscalateMins) * time.Minute)})
	}
	exempt := tr.T(lang, "automod.status.none")
	var ex []string
	for _, id := range cfg.ExemptRoles {
		ex = append(ex, fmt.Sprintf("<@&%d>", id))
	}
	for _, id := range cfg.ExemptChannels {
		ex = append(ex, fmt.Sprintf("<#%d>", id))
	}
	if len(ex) > 0 {
		exempt = strings.Join(ex, " ")
	}

	staffNote := tr.T(lang, "automod.status.staff_exempt")
	if cfg.CheckStaff {
		staffNote = tr.T(lang, "automod.status.staff_checked")
	}
	return e.CreateMessage(discord.MessageCreate{
		Embeds: []discord.Embed{{
			Title:       a.app.Emojis.Get("fenrir_shield") + " " + tr.T(lang, "automod.status.title"),
			Description: b.String(),
			Color:       core.ColorPrimary,
			Fields: []discord.EmbedField{
				{Name: tr.T(lang, "automod.status.punishment"), Value: punish, Inline: ptr(true)},
				{Name: tr.T(lang, "automod.status.escalation_title"), Value: escalation, Inline: ptr(true)},
				{Name: tr.T(lang, "automod.status.exempt"), Value: exempt + "\n" + staffNote},
			},
		}},
		Flags:           discord.MessageFlagEphemeral,
		AllowedMentions: &discord.AllowedMentions{},
	})
}

// test shows which filter would catch a text, without deleting or punishing anything.
// Spam can't be tested this way because it depends on how fast messages arrive.
func (a *AutoMod) test(e *handler.CommandEvent) error {
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	text := e.SlashCommandInteractionData().String("text")
	f := CheckContent(cfg, MessageInput{Content: text})
	if f == "" {
		return core.Ephemeral(e, a.app.Emojis.Get("fenrir_paw_check")+" "+a.app.T(e, "automod.test_pass"))
	}
	reply := a.app.Emojis.Get("fenrir_shield") + " " + a.app.T(e, "automod.test_caught", i18n.Vars{"filter": a.filterName(a.app.EventLang(e), f)})
	if f == FilterWords {
		reply += " (||" + MatchWord(text, cfg.Words) + "||)"
	}
	return core.Ephemeral(e, reply)
}

func (a *AutoMod) setStaff(e *handler.CommandEvent) error {
	check := e.SlashCommandInteractionData().Bool("check")
	key := "automod.staff_exempt"
	if check {
		key = "automod.staff_checked"
	}
	return a.update(e, func(c *AutoModConfig) { c.CheckStaff = check }, key, nil)
}

func (a *AutoMod) setFilter(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	f := Filter(data.String("filter"))
	on := data.Bool("enabled")
	key := "automod.filter_off"
	if on {
		key = "automod.filter_on"
		if f == FilterWords {
			if cfg, err := a.config.Get(e.Ctx, *e.GuildID()); err == nil && len(cfg.Words) == 0 {
				key = "automod.filter_on_no_words"
			}
		}
	}
	return a.update(e, func(c *AutoModConfig) {
		if c.Enabled == nil {
			c.Enabled = map[Filter]bool{}
		}
		c.Enabled[f] = on
	}, key, i18n.Vars{"filter": a.filterName(a.app.EventLang(e), f)})
}

func (a *AutoMod) setSpam(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	msgs, secs := data.Int("messages"), data.Int("seconds")
	return a.update(e, func(c *AutoModConfig) { c.SpamMessages, c.SpamSeconds = msgs, secs },
		"automod.spam_set", i18n.Vars{"messages": msgs, "seconds": secs})
}

func (a *AutoMod) setMentions(e *handler.CommandEvent) error {
	max := e.SlashCommandInteractionData().Int("max")
	return a.update(e, func(c *AutoModConfig) { c.MaxMentions = max }, "automod.mentions_set", i18n.Vars{"max": max})
}

func (a *AutoMod) setPunishment(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	p := Punishment(data.String("type"))
	mins, hasMins := data.OptInt("timeout_minutes")
	lang := a.app.EventLang(e)
	cfg, err := a.config.Update(e.Ctx, *e.GuildID(), func(c *AutoModConfig) {
		c.Punishment = p
		if hasMins {
			c.TimeoutMinutes = mins
		}
	})
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	text := a.app.I18n.T(lang, "automod.punishment_set", i18n.Vars{"punishment": a.app.I18n.T(lang, "automod.punish."+string(p))})
	if p == PunishTimeout {
		text += " (" + FormatDuration(time.Duration(cfg.TimeoutMinutes)*time.Minute) + ")"
	}
	return core.Ephemeral(e, a.app.Emojis.Get("fenrir_shield")+" "+text)
}

func (a *AutoMod) setEscalation(e *handler.CommandEvent) error {
	data := e.SlashCommandInteractionData()
	n := data.Int("warnings")
	mins, hasMins := data.OptInt("timeout_minutes")
	cfg, err := a.config.Update(e.Ctx, *e.GuildID(), func(c *AutoModConfig) {
		c.EscalateAfter = n
		if hasMins {
			c.EscalateMins = mins
		}
	})
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	if n == 0 {
		return core.Ephemeral(e, a.app.Emojis.Get("fenrir_shield")+" "+a.app.T(e, "automod.escalation_off"))
	}
	return core.Ephemeral(e, a.app.Emojis.Get("fenrir_shield")+" "+a.app.T(e, "automod.escalation_set",
		i18n.Vars{"warnings": n, "duration": FormatDuration(time.Duration(cfg.EscalateMins) * time.Minute)}))
}

func normalizeWord(w string) string {
	return strings.ToLower(strings.Join(strings.Fields(w), " "))
}

func (a *AutoMod) wordsAdd(e *handler.CommandEvent) error {
	w := normalizeWord(e.SlashCommandInteractionData().String("word"))
	if strings.Trim(w, "* ") == "" {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.word_invalid"))
	}
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	if slices.Contains(cfg.Words, w) {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.word_exists"))
	}
	if len(cfg.Words) >= maxWords {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.word_limit", i18n.Vars{"max": maxWords}))
	}
	key := "automod.word_added"
	if !cfg.Enabled[FilterWords] {
		key = "automod.word_added_off"
	}
	return a.update(e, func(c *AutoModConfig) { c.Words = append(c.Words, w) }, key, i18n.Vars{"word": "||" + w + "||"})
}

func (a *AutoMod) wordsRemove(e *handler.CommandEvent) error {
	w := normalizeWord(e.SlashCommandInteractionData().String("word"))
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	if !slices.Contains(cfg.Words, w) {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.word_missing"))
	}
	return a.update(e, func(c *AutoModConfig) {
		c.Words = slices.DeleteFunc(c.Words, func(x string) bool { return x == w })
	}, "automod.word_removed", i18n.Vars{"word": "||" + w + "||"})
}

func (a *AutoMod) wordsList(e *handler.CommandEvent) error {
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	if len(cfg.Words) == 0 {
		return core.Ephemeral(e, a.app.T(e, "automod.words_empty"))
	}
	spoilered := make([]string, len(cfg.Words))
	for i, w := range cfg.Words {
		spoilered[i] = "||" + w + "||"
	}
	return core.Ephemeral(e, a.app.T(e, "automod.words_title", i18n.Vars{"count": len(cfg.Words)})+"\n"+strings.Join(spoilered, " · "))
}

func (a *AutoMod) linksAllow(e *handler.CommandEvent) error {
	domain := NormalizeDomain(e.SlashCommandInteractionData().String("domain"))
	if domain == "" {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.domain_invalid"))
	}
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	if len(cfg.AllowedDomains) >= maxDomains && !slices.Contains(cfg.AllowedDomains, domain) {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.domain_limit", i18n.Vars{"max": maxDomains}))
	}
	return a.update(e, func(c *AutoModConfig) {
		if !slices.Contains(c.AllowedDomains, domain) {
			c.AllowedDomains = append(c.AllowedDomains, domain)
		}
	}, "automod.domain_allowed", i18n.Vars{"domain": domain})
}

func (a *AutoMod) linksRemove(e *handler.CommandEvent) error {
	domain := NormalizeDomain(e.SlashCommandInteractionData().String("domain"))
	cfg, err := a.config.Get(e.Ctx, *e.GuildID())
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	if !slices.Contains(cfg.AllowedDomains, domain) {
		return a.app.ErrorEmbed(e, a.app.T(e, "automod.domain_missing"))
	}
	return a.update(e, func(c *AutoModConfig) {
		c.AllowedDomains = slices.DeleteFunc(c.AllowedDomains, func(x string) bool { return x == domain })
	}, "automod.domain_removed", i18n.Vars{"domain": domain})
}

// toggleID adds id to the list, or removes it if it is already there. It reports whether it was added.
func toggleID(list *[]snowflake.ID, id snowflake.ID) bool {
	if slices.Contains(*list, id) {
		*list = slices.DeleteFunc(*list, func(x snowflake.ID) bool { return x == id })
		return false
	}
	*list = append(*list, id)
	return true
}

func (a *AutoMod) exemptRole(e *handler.CommandEvent) error {
	role := e.SlashCommandInteractionData().Role("role")
	var added bool
	_, err := a.config.Update(e.Ctx, *e.GuildID(), func(c *AutoModConfig) { added = toggleID(&c.ExemptRoles, role.ID) })
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	key := "automod.exempt_removed"
	if added {
		key = "automod.exempt_added"
	}
	return a.exemptReply(e, key, fmt.Sprintf("<@&%d>", role.ID))
}

func (a *AutoMod) exemptChannel(e *handler.CommandEvent) error {
	ch := e.SlashCommandInteractionData().Channel("channel")
	var added bool
	_, err := a.config.Update(e.Ctx, *e.GuildID(), func(c *AutoModConfig) { added = toggleID(&c.ExemptChannels, ch.ID) })
	if err != nil {
		return a.app.ErrorEmbed(e, a.app.T(e, "common.error"))
	}
	key := "automod.exempt_removed"
	if added {
		key = "automod.exempt_added"
	}
	return a.exemptReply(e, key, fmt.Sprintf("<#%d>", ch.ID))
}

func (a *AutoMod) exemptReply(e *handler.CommandEvent, key, target string) error {
	return e.CreateMessage(discord.MessageCreate{
		Content:         a.app.Emojis.Get("fenrir_shield") + " " + a.app.T(e, key, i18n.Vars{"target": target}),
		Flags:           discord.MessageFlagEphemeral,
		AllowedMentions: &discord.AllowedMentions{},
	})
}

// ---------------------------------------------------------------- checking messages

func (a *AutoMod) Listeners() []bot.EventListener {
	return []bot.EventListener{
		bot.NewListenerFunc(func(e *events.GuildMessageCreate) { a.check(e.Client(), e.GuildID, e.Message) }),
		bot.NewListenerFunc(func(e *events.GuildMessageUpdate) {
			// Edits are checked too, so a message can't be cleaned first and changed later.
			if e.Message.Content != e.OldMessage.Content || e.OldMessage.ID == 0 {
				a.checkContentOnly(e.Client(), e.GuildID, e.Message)
			}
		}),
	}
}

// load returns the config when AutoMod should look at this message at all.
func (a *AutoMod) load(client *bot.Client, guildID snowflake.ID, msg discord.Message) (AutoModConfig, bool) {
	if msg.Author.Bot || msg.Author.System || msg.WebhookID != nil || msg.Member == nil {
		return AutoModConfig{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if on, err := a.app.Settings.ModuleEnabled(ctx, guildID, a.Name(), a.DefaultEnabled()); err != nil || !on {
		return AutoModConfig{}, false
	}
	cfg, err := a.config.Get(ctx, guildID)
	if err != nil || !cfg.AnyEnabled() {
		return cfg, false
	}
	return cfg, !a.exempt(client, guildID, msg, cfg)
}

// exempt reports whether the author or channel is outside AutoMod.
func (a *AutoMod) exempt(client *bot.Client, guildID snowflake.ID, msg discord.Message, cfg AutoModConfig) bool {
	var parent snowflake.ID
	if ch, ok := client.Caches.Channel(msg.ChannelID); ok {
		if th, ok := ch.(discord.GuildThread); ok && th.ParentID() != nil {
			parent = *th.ParentID()
		}
	}
	member := *msg.Member
	member.User = msg.Author
	member.GuildID = guildID
	return IsExempt(cfg, client.Caches.MemberPermissions(member), member.RoleIDs, msg.ChannelID, parent)
}

// IsExempt decides who AutoMod skips: staff with Manage Messages, Manage Server or Administrator
// (unless the server checks staff too), exempt roles, and exempt channels with their threads.
func IsExempt(cfg AutoModConfig, perms discord.Permissions, roles []snowflake.ID, channelID, parentID snowflake.ID) bool {
	if slices.Contains(cfg.ExemptChannels, channelID) || (parentID != 0 && slices.Contains(cfg.ExemptChannels, parentID)) {
		return true
	}
	staff := perms.Has(discord.PermissionAdministrator) || perms.Has(discord.PermissionManageMessages) || perms.Has(discord.PermissionManageGuild)
	if staff && !cfg.CheckStaff {
		return true
	}
	for _, id := range roles {
		if slices.Contains(cfg.ExemptRoles, id) {
			return true
		}
	}
	return false
}

func mentionCount(msg discord.Message) int {
	n := len(msg.Mentions) + len(msg.MentionRoles)
	if msg.MentionEveryone {
		n++
	}
	return n
}

func (a *AutoMod) check(client *bot.Client, guildID snowflake.ID, msg discord.Message) {
	cfg, ok := a.load(client, guildID, msg)
	if !ok {
		return
	}
	if cfg.Enabled[FilterSpam] {
		burst := a.spam.Add(guildID, msg.Author.ID, SpamMessage{ChannelID: msg.ChannelID, MessageID: msg.ID, At: msg.CreatedAt},
			cfg.SpamMessages, time.Duration(cfg.SpamSeconds)*time.Second)
		if burst != nil {
			a.act(client, guildID, msg, cfg, FilterSpam, burst)
			return
		}
	}
	if f := CheckContent(cfg, MessageInput{Content: msg.Content, Mentions: mentionCount(msg)}); f != "" {
		a.act(client, guildID, msg, cfg, f, []SpamMessage{{ChannelID: msg.ChannelID, MessageID: msg.ID}})
	}
}

func (a *AutoMod) checkContentOnly(client *bot.Client, guildID snowflake.ID, msg discord.Message) {
	cfg, ok := a.load(client, guildID, msg)
	if !ok {
		return
	}
	cfg.Enabled = maps.Clone(cfg.Enabled)
	cfg.Enabled[FilterMentions] = false // edits don't ping anyone again
	if f := CheckContent(cfg, MessageInput{Content: msg.Content}); f != "" {
		a.act(client, guildID, msg, cfg, f, []SpamMessage{{ChannelID: msg.ChannelID, MessageID: msg.ID}})
	}
}

// act deletes the messages, tells the member and applies the server's punishment.
func (a *AutoMod) act(client *bot.Client, guildID snowflake.ID, msg discord.Message, cfg AutoModConfig, f Filter, msgs []SpamMessage) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), automodDeadline)
	defer cancel()
	a.app.Log.Info("automod match", slog.String("guild", guildID.String()), slog.String("user", msg.Author.ID.String()),
		slog.String("filter", string(f)), slog.Int("messages", len(msgs)),
		slog.Duration("since_sent", started.Sub(msg.CreatedAt).Round(time.Millisecond)))
	lang := a.mod.guildLang(ctx, guildID)
	tr := a.app.I18n
	user := msg.Author
	filterName := a.filterName(lang, f)
	reason := tr.T(lang, "automod.case_reason", i18n.Vars{"filter": filterName})
	audit := rest.WithReason("Fenrir AutoMod: " + string(f))

	a.deleteMessages(client, msgs, audit)
	a.app.Log.Info("automod deleted", slog.Duration("took", time.Since(started).Round(time.Millisecond)))
	a.notice(client, guildID, msg.ChannelID, user, tr.T(lang, "automod.notice", i18n.Vars{"user": user.Mention(), "filter": filterName}))

	snippet := msg.Content
	if f == FilterSpam {
		snippet = tr.T(lang, "automod.spam_snippet", i18n.Vars{"count": len(msgs)})
	} else if len([]rune(snippet)) > snippetLength {
		snippet = string([]rune(snippet)[:snippetLength]) + "…"
	}
	extra := []discord.EmbedField{
		{Name: tr.T(lang, "automod.field.channel"), Value: fmt.Sprintf("<#%d>", msg.ChannelID), Inline: ptr(true)},
		{Name: tr.T(lang, "automod.field.filter"), Value: filterName, Inline: ptr(true)},
	}
	if strings.TrimSpace(snippet) != "" {
		extra = append(extra, discord.EmbedField{Name: tr.T(lang, "automod.field.message"), Value: quote(snippet)})
	}

	base := Case{GuildID: guildID, TargetID: user.ID, ModeratorID: client.ApplicationID, Reason: reason}
	switch cfg.Punishment {
	case PunishWarn:
		base.Action = ActionWarn
		saved, err := a.mod.cases.Create(ctx, base)
		if err != nil {
			a.app.Log.Error("automod warn", slog.Any("err", err))
			return
		}
		a.mod.dm(ctx, client, guildID, user.ID, "mod.dm.warn", i18n.Vars{"reason": reason})
		a.mod.postModLog(ctx, saved, extra...)
		if cfg.EscalateAfter > 0 && saved.Number%cfg.EscalateAfter == 0 {
			a.timeout(ctx, client, guildID, user.ID, time.Duration(cfg.EscalateMins)*time.Minute,
				tr.T(lang, "automod.escalation_reason", i18n.Vars{"count": saved.Number}), nil)
		}
	case PunishTimeout:
		a.timeout(ctx, client, guildID, user.ID, time.Duration(cfg.TimeoutMinutes)*time.Minute, reason, extra)
	default:
		base.Action = ActionAutoMod
		base.CreatedAt = time.Now()
		a.mod.postModLog(ctx, base, extra...)
	}
	a.app.Log.Info("automod done", slog.String("punishment", string(cfg.Punishment)), slog.Duration("took", time.Since(started).Round(time.Millisecond)))
}

func (a *AutoMod) deleteMessages(client *bot.Client, msgs []SpamMessage, audit rest.RequestOpt) {
	byChannel := map[snowflake.ID][]snowflake.ID{}
	for _, m := range msgs {
		byChannel[m.ChannelID] = append(byChannel[m.ChannelID], m.MessageID)
	}
	for channelID, ids := range byChannel {
		var err error
		if len(ids) == 1 {
			err = client.Rest.DeleteMessage(channelID, ids[0], audit)
		} else {
			err = client.Rest.BulkDeleteMessages(channelID, ids, audit)
		}
		if err != nil {
			a.app.Log.Warn("automod delete", slog.String("channel", channelID.String()), slog.Any("err", err))
		}
	}
}

// notice posts a short message in the channel that deletes itself after a few seconds.
func (a *AutoMod) notice(client *bot.Client, guildID, channelID snowflake.ID, user discord.User, text string) {
	key := spamKey{guildID, user.ID}
	a.mu.Lock()
	if time.Since(a.noticed[key]) < noticeCooldown {
		a.mu.Unlock()
		return
	}
	a.noticed[key] = time.Now()
	a.mu.Unlock()

	sent, err := client.Rest.CreateMessage(channelID, discord.MessageCreate{
		Content:         a.app.Emojis.Get("fenrir_shield") + " " + text,
		AllowedMentions: &discord.AllowedMentions{Users: []snowflake.ID{user.ID}},
	})
	if err != nil {
		return
	}
	time.AfterFunc(noticeLifetime, func() { _ = client.Rest.DeleteMessage(channelID, sent.ID) })
}

// timeout times the member out and records the case. Fenrir must rank above the member.
func (a *AutoMod) timeout(ctx context.Context, client *bot.Client, guildID, userID snowflake.ID, d time.Duration, reason string, extra []discord.EmbedField) {
	if d <= 0 {
		return
	}
	if d > maxTimeout {
		d = maxTimeout
	}
	until := time.Now().Add(d)
	if _, err := client.Rest.UpdateMember(guildID, userID, discord.MemberUpdate{CommunicationDisabledUntil: omit.New(&until)},
		rest.WithReason("Fenrir AutoMod: "+reason)); err != nil {
		a.app.Log.Warn("automod timeout", slog.String("user", userID.String()), slog.Any("err", err))
		return
	}
	saved, err := a.mod.cases.Create(ctx, Case{
		GuildID: guildID, TargetID: userID, ModeratorID: client.ApplicationID,
		Action: ActionTimeout, Reason: reason, Duration: d,
	})
	if err != nil {
		a.app.Log.Error("automod timeout case", slog.Any("err", err))
		return
	}
	a.mod.dm(ctx, client, guildID, userID, "mod.dm.timeout", i18n.Vars{"reason": reason, "duration": FormatDuration(d)})
	a.mod.postModLog(ctx, saved, extra...)
}

// quote shows user text safely inside an embed field.
func quote(s string) string {
	s = strings.ReplaceAll(s, "```", "`​``")
	return "```\n" + s + "\n```"
}
