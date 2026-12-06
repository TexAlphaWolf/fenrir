package core

import (
	"log/slog"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
)

// LogInteractions logs one line per command: which command, who, where, how long, and any error.
// Unlike disgo's built-in logger it never prints the interaction token, which would let
// anyone reading the logs answer as Fenrir for 15 minutes.
func LogInteractions(log *slog.Logger) handler.Middleware {
	return func(next handler.Handler) handler.Handler {
		return func(e *handler.InteractionEvent) error {
			name := interactionName(e.Interaction)
			if name == "" {
				// Autocomplete fires on every keystroke: too noisy to log.
				return next(e)
			}

			started := time.Now()
			err := next(e)

			attrs := []any{
				slog.String("command", name),
				slog.String("user", e.User().ID.String()),
				slog.Duration("took", time.Since(started).Round(time.Millisecond)),
			}
			if guildID := e.GuildID(); guildID != nil {
				attrs = append(attrs, slog.String("guild", guildID.String()))
			}
			if err != nil {
				log.Error("command failed", append(attrs, slog.Any("err", err))...)
				return err
			}
			log.Info("command", attrs...)
			return nil
		}
	}
}

// interactionName returns "/tts say" for slash commands and the custom ID for buttons and menus.
func interactionName(i discord.Interaction) string {
	switch it := i.(type) {
	case discord.ApplicationCommandInteraction:
		if data, ok := it.Data.(discord.SlashCommandInteractionData); ok {
			return "/" + strings.ReplaceAll(data.CommandPath()[1:], "/", " ")
		}
		return it.Data.CommandName()
	case discord.ComponentInteraction:
		return "component:" + it.Data.CustomID()
	case discord.ModalSubmitInteraction:
		return "modal:" + it.Data.CustomID
	default:
		return ""
	}
}
