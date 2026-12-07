// Command fenrir runs the Fenrir Discord bot.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/handler/middleware"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave/golibdave"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"

	"github.com/TexAlphaWolf/fenrir/internal/config"
	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/database"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
	"github.com/TexAlphaWolf/fenrir/internal/modules/general"
	"github.com/TexAlphaWolf/fenrir/internal/modules/levels"
	"github.com/TexAlphaWolf/fenrir/internal/modules/logs"
	"github.com/TexAlphaWolf/fenrir/internal/modules/moderation"
	"github.com/TexAlphaWolf/fenrir/internal/modules/settings"
	"github.com/TexAlphaWolf/fenrir/internal/modules/tts"
	"github.com/TexAlphaWolf/fenrir/internal/modules/welcome"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := run(ctx)
	var cfgErr *configError
	switch {
	case err == nil:
	case errors.As(err, &cfgErr):
		// Restarting cannot fix a configuration mistake: it only hammers Discord until it
		// rate-limits us. Stay up, explain what to fix, and wait to be stopped.
		slog.Error("Fenrir cannot start because of its configuration", slog.String("problem", cfgErr.Error()))
		slog.Error("fix .env, then run: docker compose up -d --force-recreate bot")
		<-ctx.Done()
	default:
		slog.Error("fenrir stopped", slog.Any("err", err))
		os.Exit(1)
	}
}

// configError is a problem the user must fix in .env or in the Developer Portal.
type configError struct{ msg string }

func (e *configError) Error() string { return e.msg }

// explainDiscordError turns common Discord API errors at startup into configuration errors.
func explainDiscordError(err error, cfg config.Config) error {
	var restErr *rest.Error
	if !errors.As(err, &restErr) {
		return err
	}
	if restErr.Response != nil && restErr.Response.StatusCode == http.StatusUnauthorized {
		return &configError{"DISCORD_TOKEN was refused by Discord: reset it in Developer Portal > Bot and paste the new one in .env"}
	}
	if restErr.Code == rest.JSONErrorCodeMissingAccess && cfg.DevGuildID != 0 {
		return &configError{fmt.Sprintf("Fenrir is not in the server %s set as DEV_GUILD_ID: invite it with the link in the README, or check the server ID", cfg.DevGuildID)}
	}
	return err
}

// buildModules creates every feature module. Add new modules here.
func buildModules(app *core.App) []core.Module {
	mod := moderation.New(app)
	modules := []core.Module{
		general.New(app),
		settings.New(app),
		mod,
		moderation.NewAutoMod(app, mod),
		logs.New(app),
		welcome.New(app),
		levels.New(app),
		tts.New(app),
	}
	app.SetModules(modules)
	return modules
}

func run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return &configError{err.Error()}
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("starting Fenrir", slog.String("version", version), slog.String("disgo", disgo.Version))

	db, err := database.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	tr, err := i18n.New()
	if err != nil {
		return fmt.Errorf("load translations: %w", err)
	}

	app := core.NewApp(cfg, db, tr, log, version)

	modules := buildModules(app)

	router := handler.New()
	router.Use(middleware.Go) // handle each interaction in its own goroutine
	router.Use(core.LogInteractions(log))

	var commands []discord.ApplicationCommandCreate
	listeners := []bot.EventListener{router}
	for _, m := range modules {
		commands = append(commands, m.Commands()...)
		m.Register(router)
		if em, ok := m.(core.EventModule); ok {
			listeners = append(listeners, em.Listeners()...)
		}
	}

	// fatal receives errors that stop the bot after the gateway has opened.
	fatal := make(chan error, 1)

	client, err := disgo.New(cfg.Token,
		bot.WithLogger(log),
		bot.WithGatewayConfigOpts(
			gateway.WithIntents(
				gateway.IntentGuilds,
				gateway.IntentGuildMessages,
				gateway.IntentGuildVoiceStates,
				// Privileged: AutoMod and message logs read messages, welcome and logs need member events.
				gateway.IntentMessageContent,
				gateway.IntentGuildMembers,
			),
			gateway.WithCloseHandler(func(_ gateway.Gateway, err error, _ bool) {
				select {
				case fatal <- explainGatewayClose(err):
				default:
				}
			}),
		),
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds, cache.FlagChannels, cache.FlagRoles, cache.FlagVoiceStates, cache.FlagMembers)),
		// DAVE end-to-end encryption, required by Discord for voice since March 2026.
		bot.WithVoiceManagerConfigOpts(voice.WithDaveSessionCreateFunc(golibdave.NewSession)),
		// Each event runs in its own goroutine: a slow Discord call in one module (AutoMod deleting a
		// message, a log post) must not hold up every other event behind it.
		bot.WithEventManagerConfigOpts(bot.WithAsyncEventsEnabled()),
		bot.WithEventListeners(listeners...),
		bot.WithEventListenerFunc(func(e *events.Ready) {
			log.Info("connected to Discord", slog.String("user", e.User.Username), slog.Int("guilds", len(e.Guilds)))
		}),
	)
	if err != nil {
		return fmt.Errorf("create discord client: %w", err)
	}
	app.Client = client

	if cfg.SyncCommands {
		var guilds []snowflake.ID
		scope := "globally (may take up to an hour to appear)"
		if cfg.DevGuildID != 0 {
			guilds = []snowflake.ID{cfg.DevGuildID}
			scope = "in dev guild " + cfg.DevGuildID.String()
		}
		if err = handler.SyncCommands(client, commands, guilds); err != nil {
			return explainDiscordError(fmt.Errorf("sync commands: %w", err), cfg)
		}
		log.Info("slash commands synced", slog.Int("count", len(commands)), slog.String("scope", scope))
	}

	if n, err := app.Emojis.Load(client.Rest, client.ApplicationID); err != nil {
		log.Warn("could not load application emojis, using standard ones", slog.Any("err", err))
	} else {
		log.Info("application emojis loaded", slog.Int("count", n))
	}

	if err = client.OpenGateway(ctx); err != nil {
		return fmt.Errorf("open gateway: %w", err)
	}
	log.Info("Fenrir is running, press Ctrl+C to stop")

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-fatal:
	}
	log.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, m := range modules {
		if c, ok := m.(core.Closer); ok {
			c.Close()
		}
	}
	client.Close(shutdownCtx)
	if errors.Is(shutdownCtx.Err(), context.DeadlineExceeded) {
		log.Warn("shutdown timed out")
	}
	return runErr
}

// explainGatewayClose turns a gateway close that can't be retried into a clear message.
func explainGatewayClose(err error) error {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) && closeErr.Code == gateway.CloseEventCodeDisallowedIntent.Code {
		return &configError{"Discord refused the privileged intents. In the Developer Portal open Bot → Privileged Gateway Intents, " +
			"turn on SERVER MEMBERS INTENT and MESSAGE CONTENT INTENT, save, then restart Fenrir"}
	}
	return fmt.Errorf("gateway closed: %w", err)
}
