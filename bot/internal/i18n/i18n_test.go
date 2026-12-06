package i18n

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"
)

func TestEveryLanguageHasEveryKey(t *testing.T) {
	tr, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for lang, msgs := range tr.messages {
		for key := range tr.messages[Fallback] {
			if _, ok := msgs[key]; !ok {
				t.Errorf("%s is missing key %q", lang, key)
			}
		}
		for key := range msgs {
			if _, ok := tr.messages[Fallback][key]; !ok {
				t.Errorf("%s has key %q that English does not have", lang, key)
			}
		}
	}
}

func TestCommandDescriptionsFitDiscordLimit(t *testing.T) {
	tr, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for lang, msgs := range tr.messages {
		for key, text := range msgs {
			if strings.HasPrefix(key, "cmd.") && utf8.RuneCountInString(text) > 100 {
				t.Errorf("%s %q is %d characters; Discord allows 100", lang, key, utf8.RuneCountInString(text))
			}
		}
	}
}

func TestTranslateAndFallback(t *testing.T) {
	tr, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if got := tr.T("it", "levels.level_up", Vars{"user": "@tex", "level": 3}); !strings.Contains(got, "@tex") || !strings.Contains(got, "3") {
		t.Fatalf("placeholders not filled: %q", got)
	}
	if got := tr.T("xx", "tts.left"); got != tr.T("en", "tts.left") {
		t.Fatalf("unknown language should fall back to English, got %q", got)
	}
	if got := tr.T("en", "no.such.key"); got != "no.such.key" {
		t.Fatalf("missing key should return the key, got %q", got)
	}
	if got := tr.FromLocale(discord.LocaleEnglishGB); got != "en" {
		t.Fatalf("en-GB maps to %q", got)
	}
	if got := tr.FromLocale(discord.LocaleItalian); got != "it" {
		t.Fatalf("it maps to %q", got)
	}
	if got := tr.FromLocale(discord.LocaleJapanese); got != Fallback {
		t.Fatalf("ja maps to %q", got)
	}
}

func TestEmojiTokens(t *testing.T) {
	tr, err := New()
	if err != nil {
		t.Fatal(err)
	}
	// Without an emoji source the token and its space disappear.
	if got := tr.T("en", "tts.left"); strings.Contains(got, "{e:") || strings.HasPrefix(got, " ") {
		t.Fatalf("token not removed cleanly: %q", got)
	}
	tr.Emoji = func(name string) string {
		if name == "fenrir_wave" {
			return "<:fenrir_wave:123>"
		}
		return ""
	}
	if got := tr.T("en", "tts.left"); !strings.HasPrefix(got, "<:fenrir_wave:123> ") {
		t.Fatalf("emoji not inserted: %q", got)
	}
}
