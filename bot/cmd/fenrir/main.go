// Command fenrir runs the Fenrir Discord bot.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave/golibdave"
	"github.com/disgoorg/snowflake/v2"

	"github.com/TexAlphaWolf/fenrir/internal/config"
	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/database"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
	"github.com/TexAlphaWolf/fenrir/internal/modules/general"
	"github.com/TexAlphaWolf/fenrir/internal/modules/levels"
	"github.com/TexAlphaWolf/fenrir/internal/modules/settings"
	"github.com/TexAlphaWolf/fenrir/internal/modules/tts"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("fenrir stopped", slog.Any("err", err))
		os.Exit(1)
	}
}

// buildModules creates every feature module. Add new modules here.
func buildModules(app *core.App) []core.Module {
	modules := []core.Module{
		general.New(app),
		settings.New(app),
		levels.New(app),
		tts.New(app),
	}
	app.SetModules(modules)
	return modules
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("starting Fenrir", slog.String("version", version), slog.String("disgo", disgo.Version))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
	router.Use(middleware.Logger)

	var commands []discord.ApplicationCommandCreate
	listeners := []bot.EventListener{router}
	for _, m := range modules {
		commands = append(commands, m.Commands()...)
		m.Register(router)
		if em, ok := m.(core.EventModule); ok {
			listeners = append(listeners, em.Listeners()...)
		}
	}

	client, err := disgo.New(cfg.Token,
		bot.WithLogger(log),
		bot.WithGatewayConfigOpts(
			// No privileged intents are needed for Beta1.
			gateway.WithIntents(
				gateway.IntentGuilds,
				gateway.IntentGuildMessages,
				gateway.IntentGuildVoiceStates,
			),
		),
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds, cache.FlagChannels, cache.FlagVoiceStates)),
		// DAVE end-to-end encryption, required by Discord for voice since March 2026.
		bot.WithVoiceManagerConfigOpts(voice.WithDaveSessionCreateFunc(golibdave.NewSession)),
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
			return fmt.Errorf("sync commands: %w", err)
		}
		log.Info("slash commands synced", slog.Int("count", len(commands)), slog.String("scope", scope))
	}

	if err = client.OpenGateway(ctx); err != nil {
		return fmt.Errorf("open gateway: %w", err)
	}
	log.Info("Fenrir is running, press Ctrl+C to stop")

	<-ctx.Done()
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
	return nil
}
