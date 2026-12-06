// Package tts reads text aloud in a voice channel, in English, using the Kokoro TTS service.
package tts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
	"github.com/TexAlphaWolf/fenrir/internal/ttsclient"
)

const (
	maxTextLength = 300
	idleTimeout   = 10 * time.Minute
	joinTimeout   = 15 * time.Second
	minSpeed      = 0.5
	maxSpeed      = 2.0
)

// session is Fenrir's presence in one server's voice channel.
type session struct {
	conn      voice.Conn
	player    *player
	channelID snowflake.ID
	lastUsed  time.Time
}

// Module implements core.Module and core.Closer.
type Module struct {
	app    *core.App
	client *ttsclient.Client

	mu       sync.Mutex
	sessions map[snowflake.ID]*session

	voices *voiceList
	stop   chan struct{}
}

// New creates the TTS module and starts the idle watcher.
func New(app *core.App) *Module {
	m := &Module{
		app:      app,
		client:   ttsclient.New(app.Config.TTSURL),
		sessions: map[snowflake.ID]*session{},
		stop:     make(chan struct{}),
	}
	m.voices = &voiceList{fetch: m.client.Voices}
	go m.leaveIdle()
	return m
}

func (m *Module) Name() string         { return "tts" }
func (m *Module) Toggleable() bool     { return true }
func (m *Module) DefaultEnabled() bool { return true }

func (m *Module) Commands() []discord.ApplicationCommandCreate {
	tr := m.app.I18n
	d := func(key string) string { return tr.T("en", key) }
	l := tr.Localizations

	maxLen, minS, maxS := maxTextLength, minSpeed, maxSpeed

	return []discord.ApplicationCommandCreate{
		discord.SlashCommandCreate{
			Name:                     "tts",
			Description:              d("cmd.tts.desc"),
			DescriptionLocalizations: l("cmd.tts.desc"),
			Contexts:                 core.GuildOnlyContexts,
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionSubCommand{Name: "join", Description: d("cmd.tts.join.desc"), DescriptionLocalizations: l("cmd.tts.join.desc")},
				discord.ApplicationCommandOptionSubCommand{Name: "leave", Description: d("cmd.tts.leave.desc"), DescriptionLocalizations: l("cmd.tts.leave.desc")},
				discord.ApplicationCommandOptionSubCommand{
					Name: "say", Description: d("cmd.tts.say.desc"), DescriptionLocalizations: l("cmd.tts.say.desc"),
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionString{Name: "text", Description: d("cmd.tts.say.text"), DescriptionLocalizations: l("cmd.tts.say.text"), Required: true, MaxLength: &maxLen},
					},
				},
				discord.ApplicationCommandOptionSubCommand{Name: "skip", Description: d("cmd.tts.skip.desc"), DescriptionLocalizations: l("cmd.tts.skip.desc")},
				discord.ApplicationCommandOptionSubCommand{
					Name: "voice", Description: d("cmd.tts.voice.desc"), DescriptionLocalizations: l("cmd.tts.voice.desc"),
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionString{Name: "voice", Description: d("cmd.tts.voice.voice"), DescriptionLocalizations: l("cmd.tts.voice.voice"), Required: true, Autocomplete: true},
					},
				},
				discord.ApplicationCommandOptionSubCommand{
					Name: "speed", Description: d("cmd.tts.speed.desc"), DescriptionLocalizations: l("cmd.tts.speed.desc"),
					Options: []discord.ApplicationCommandOption{
						discord.ApplicationCommandOptionFloat{Name: "value", Description: d("cmd.tts.speed.value"), DescriptionLocalizations: l("cmd.tts.speed.value"), Required: true, MinValue: &minS, MaxValue: &maxS},
					},
				},
			},
		},
	}
}

func (m *Module) Register(r handler.Router) {
	r.Route("/tts", func(r handler.Router) {
		r.Command("/join", m.app.RequireModule(m, m.join))
		r.Command("/leave", m.app.RequireModule(m, m.leave))
		r.Command("/say", m.app.RequireModule(m, m.say))
		r.Command("/skip", m.app.RequireModule(m, m.skip))
		r.Command("/voice", m.app.RequireModule(m, m.setVoice))
		r.Autocomplete("/voice", m.voiceAutocomplete)
		r.Command("/speed", m.app.RequireModule(m, m.setSpeed))
	})
}

// userChannel returns the voice channel the user is in, from the gateway cache.
func userChannel(e *handler.CommandEvent) (snowflake.ID, bool) {
	state, ok := e.Client().Caches.VoiceState(*e.GuildID(), e.User().ID)
	if !ok || state.ChannelID == nil {
		return 0, false
	}
	return *state.ChannelID, true
}

func (m *Module) updateReply(e *handler.CommandEvent, text string) error {
	_, err := e.UpdateInteractionResponse(discord.MessageUpdate{Content: &text})
	return err
}

func (m *Module) join(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	channelID, ok := userChannel(e)
	if !ok {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.not_in_voice"))
	}
	// Joining takes a few seconds (voice gateway + DAVE handshake).
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}

	if _, err := m.connect(guildID, channelID); err != nil {
		m.app.Log.Error("voice join failed", slog.String("guild", guildID.String()), slog.Any("err", err))
		return m.updateReply(e, m.app.T(e, "tts.join_failed"))
	}
	return m.updateReply(e, m.app.T(e, "tts.joined", i18n.Vars{"channel": fmt.Sprintf("<#%d>", channelID)}))
}

// connect opens a voice connection, or moves the existing one to channelID.
func (m *Module) connect(guildID, channelID snowflake.ID) (*session, error) {
	m.mu.Lock()
	existing := m.sessions[guildID]
	m.mu.Unlock()
	if existing != nil && existing.channelID == channelID {
		return existing, nil
	}
	if existing != nil {
		m.disconnect(guildID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), joinTimeout)
	defer cancel()

	conn := m.app.Client.VoiceManager.CreateConn(guildID)
	if err := conn.Open(ctx, channelID, false, true); err != nil {
		conn.Close(context.Background())
		return nil, err
	}
	p := &player{}
	conn.SetOpusFrameProvider(p)

	s := &session{conn: conn, player: p, channelID: channelID, lastUsed: time.Now()}
	m.mu.Lock()
	m.sessions[guildID] = s
	m.mu.Unlock()
	return s, nil
}

func (m *Module) disconnect(guildID snowflake.ID) bool {
	m.mu.Lock()
	s := m.sessions[guildID]
	delete(m.sessions, guildID)
	m.mu.Unlock()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.player.Skip()
	s.conn.Close(ctx)
	return true
}

func (m *Module) leave(e *handler.CommandEvent) error {
	if !m.disconnect(*e.GuildID()) {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.not_connected"))
	}
	return e.CreateMessage(discord.MessageCreate{Content: m.app.T(e, "tts.left")})
}

func (m *Module) skip(e *handler.CommandEvent) error {
	m.mu.Lock()
	s := m.sessions[*e.GuildID()]
	m.mu.Unlock()
	if s == nil {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.not_connected"))
	}
	s.player.Skip()
	return core.Ephemeral(e, m.app.T(e, "tts.skipped"))
}

func (m *Module) say(e *handler.CommandEvent) error {
	guildID := *e.GuildID()
	text := strings.TrimSpace(e.SlashCommandInteractionData().String("text"))
	if text == "" {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.empty"))
	}

	channelID, inVoice := userChannel(e)
	if !inVoice {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.not_in_voice"))
	}

	m.mu.Lock()
	s := m.sessions[guildID]
	m.mu.Unlock()
	if s != nil && s.channelID != channelID {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.other_channel", i18n.Vars{"channel": fmt.Sprintf("<#%d>", s.channelID)}))
	}

	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}

	// Join automatically if Fenrir is not in a voice channel yet.
	if s == nil {
		var err error
		if s, err = m.connect(guildID, channelID); err != nil {
			m.app.Log.Error("voice join failed", slog.Any("err", err))
			return m.updateReply(e, m.app.T(e, "tts.join_failed"))
		}
	}

	voiceID, speed, err := m.preferences(e.Ctx, guildID, e.User().ID)
	if err != nil {
		m.app.Log.Error("tts preferences", slog.Any("err", err))
	}

	started := time.Now()
	frames, err := m.client.Synthesize(e.Ctx, ttsclient.Request{Text: text, Voice: voiceID, Speed: speed})
	if err != nil {
		m.app.Log.Error("tts synthesize", slog.Any("err", err))
		return m.updateReply(e, m.app.T(e, "tts.service_error"))
	}
	m.app.Log.Debug("tts synthesized",
		slog.Int("chars", len(text)), slog.Int("frames", len(frames)), slog.Duration("took", time.Since(started)))

	if !s.player.Enqueue(frames) {
		return m.updateReply(e, m.app.T(e, "tts.queue_full"))
	}
	m.mu.Lock()
	s.lastUsed = time.Now()
	m.mu.Unlock()

	// Post what is being read, so everyone in the channel can see who said it.
	reply := fmt.Sprintf("%s %s: %s", m.app.Emojis.Get("fenrir_mic"), e.User().Mention(), text)
	_, err = e.UpdateInteractionResponse(discord.MessageUpdate{Content: &reply, AllowedMentions: &discord.AllowedMentions{}})
	return err
}

func (m *Module) setVoice(e *handler.CommandEvent) error {
	voiceID := e.SlashCommandInteractionData().String("voice")
	if !m.voices.Has(e.Ctx, voiceID) {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.unknown_voice"))
	}
	_, speed, err := m.preferences(e.Ctx, *e.GuildID(), e.User().ID)
	if err == nil {
		err = m.savePreferences(e.Ctx, *e.GuildID(), e.User().ID, voiceID, speed)
	}
	if err != nil {
		m.app.Log.Error("save tts voice", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	return core.Ephemeral(e, m.app.T(e, "tts.voice_set", i18n.Vars{"voice": voiceLabel(voiceID)}))
}

// voiceAutocomplete suggests voices as the member types (Discord shows up to 25).
func (m *Module) voiceAutocomplete(e *handler.AutocompleteEvent) error {
	query := e.Data.Focused().String()
	ids := m.voices.Search(e.Ctx, query, 25)
	choices := make([]discord.AutocompleteChoice, 0, len(ids))
	for _, id := range ids {
		choices = append(choices, discord.AutocompleteChoiceString{Name: voiceLabel(id), Value: id})
	}
	return e.AutocompleteResult(choices)
}

func (m *Module) setSpeed(e *handler.CommandEvent) error {
	speed := e.SlashCommandInteractionData().Float("value")
	if speed < minSpeed || speed > maxSpeed {
		return m.app.ErrorEmbed(e, m.app.T(e, "tts.bad_speed"))
	}
	voiceID, _, err := m.preferences(e.Ctx, *e.GuildID(), e.User().ID)
	if err == nil {
		err = m.savePreferences(e.Ctx, *e.GuildID(), e.User().ID, voiceID, speed)
	}
	if err != nil {
		m.app.Log.Error("save tts speed", slog.Any("err", err))
		return m.app.ErrorEmbed(e, m.app.T(e, "common.error"))
	}
	return core.Ephemeral(e, m.app.T(e, "tts.speed_set", i18n.Vars{"speed": fmt.Sprintf("%.2gx", speed)}))
}

func (m *Module) preferences(ctx context.Context, guildID, userID snowflake.ID) (string, float64, error) {
	voiceID, speed := DefaultVoice, 1.0
	err := m.app.DB.QueryRowContext(ctx, `SELECT voice, speed FROM tts_preferences WHERE guild_id = ? AND user_id = ?`,
		int64(guildID), int64(userID)).Scan(&voiceID, &speed)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultVoice, 1.0, nil
	}
	if err != nil {
		return DefaultVoice, 1.0, err
	}
	if !m.voices.Has(ctx, voiceID) {
		voiceID = DefaultVoice
	}
	return voiceID, speed, nil
}

func (m *Module) savePreferences(ctx context.Context, guildID, userID snowflake.ID, voiceID string, speed float64) error {
	_, err := m.app.DB.ExecContext(ctx, `
		INSERT INTO tts_preferences (guild_id, user_id, voice, speed) VALUES (?, ?, ?, ?)
		ON CONFLICT (guild_id, user_id) DO UPDATE SET voice = excluded.voice, speed = excluded.speed`,
		int64(guildID), int64(userID), voiceID, speed)
	return err
}

// leaveIdle disconnects from voice channels where nothing was said for idleTimeout.
func (m *Module) leaveIdle() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			var idle []snowflake.ID
			m.mu.Lock()
			for guildID, s := range m.sessions {
				if time.Since(s.lastUsed) > idleTimeout && !s.player.Busy() {
					idle = append(idle, guildID)
				}
			}
			m.mu.Unlock()
			for _, guildID := range idle {
				m.app.Log.Info("leaving idle voice channel", slog.String("guild", guildID.String()))
				m.disconnect(guildID)
			}
		}
	}
}

// Close leaves every voice channel; called on shutdown.
func (m *Module) Close() {
	close(m.stop)
	m.mu.Lock()
	ids := make([]snowflake.ID, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.disconnect(id)
	}
}
