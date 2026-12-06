package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"testing"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"

	"github.com/TexAlphaWolf/fenrir/internal/config"
	"github.com/TexAlphaWolf/fenrir/internal/core"
	"github.com/TexAlphaWolf/fenrir/internal/database"
	"github.com/TexAlphaWolf/fenrir/internal/i18n"
)

var commandName = regexp.MustCompile(`^[-_\p{L}\p{N}]{1,32}$`)

// TestCommandsAreValid checks every slash command against Discord's limits,
// so a typo fails here instead of at startup.
func TestCommandsAreValid(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tr, err := i18n.New()
	if err != nil {
		t.Fatal(err)
	}
	app := core.NewApp(config.Config{TTSURL: "http://127.0.0.1:1"}, db, tr, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	modules := buildModules(app)
	defer func() {
		for _, m := range modules {
			if c, ok := m.(core.Closer); ok {
				c.Close()
			}
		}
	}()

	seen := map[string]bool{}
	for _, m := range modules {
		for _, cmd := range m.Commands() {
			slash, ok := cmd.(discord.SlashCommandCreate)
			if !ok {
				continue
			}
			if !commandName.MatchString(slash.Name) {
				t.Errorf("invalid command name %q", slash.Name)
			}
			if seen[slash.Name] {
				t.Errorf("command %q defined twice", slash.Name)
			}
			seen[slash.Name] = true
			checkDescription(t, slash.Name, slash.Description, slash.DescriptionLocalizations)
			if len(slash.Options) > 25 {
				t.Errorf("%s has %d options; Discord allows 25", slash.Name, len(slash.Options))
			}
			if _, err := json.Marshal(slash); err != nil {
				t.Errorf("%s does not encode: %v", slash.Name, err)
			}
		}
	}
	for _, want := range []string{"ping", "about", "config", "rank", "leaderboard", "tts"} {
		if !seen[want] {
			t.Errorf("command %q is missing", want)
		}
	}
}

func checkDescription(t *testing.T, name, desc string, loc map[discord.Locale]string) {
	t.Helper()
	if n := utf8.RuneCountInString(desc); n == 0 || n > 100 {
		t.Errorf("%s: description has %d characters", name, n)
	}
	for l, d := range loc {
		if n := utf8.RuneCountInString(d); n == 0 || n > 100 {
			t.Errorf("%s (%s): description has %d characters", name, l, n)
		}
	}
}
