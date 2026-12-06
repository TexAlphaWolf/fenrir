// Package i18n holds Fenrir's translations and picks the right language for each reply.
//
// Translations live in locales/<lang>.json as flat "key": "text" pairs.
// Placeholders are written as {name} and filled with Vars.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/disgoorg/disgo/discord"
)

//go:embed locales/*.json
var localeFiles embed.FS

// Fallback is used when a key or a language is missing.
const Fallback = "en"

// Vars fills {placeholders} in a translation.
type Vars map[string]any

// Translator looks up translated strings.
type Translator struct {
	messages map[string]map[string]string

	// Emoji turns an {e:name} token into an emoji. Set it once at startup,
	// before any translation is used; when nil, tokens are removed.
	Emoji func(name string) string
}

// New loads every embedded locale file.
func New() (*Translator, error) {
	t := &Translator{messages: map[string]map[string]string{}}
	entries, err := fs.ReadDir(localeFiles, "locales")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		lang := strings.TrimSuffix(entry.Name(), ".json")
		raw, err := localeFiles.ReadFile("locales/" + entry.Name())
		if err != nil {
			return nil, err
		}
		msgs := map[string]string{}
		if err = json.Unmarshal(raw, &msgs); err != nil {
			return nil, fmt.Errorf("locale %s: %w", entry.Name(), err)
		}
		t.messages[lang] = msgs
	}
	if _, ok := t.messages[Fallback]; !ok {
		return nil, fmt.Errorf("fallback locale %q is missing", Fallback)
	}
	return t, nil
}

// Languages returns the available language codes, sorted.
func (t *Translator) Languages() []string {
	langs := make([]string, 0, len(t.messages))
	for lang := range t.messages {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	return langs
}

// Has reports whether lang is available.
func (t *Translator) Has(lang string) bool {
	_, ok := t.messages[lang]
	return ok
}

// T returns the translation of key in lang, falling back to English and then to the key itself.
func (t *Translator) T(lang, key string, vars ...Vars) string {
	text, ok := t.messages[lang][key]
	if !ok {
		if text, ok = t.messages[Fallback][key]; !ok {
			text = key
		}
	}
	for _, v := range vars {
		for name, value := range v {
			text = strings.ReplaceAll(text, "{"+name+"}", fmt.Sprint(value))
		}
	}
	return t.emojis(text)
}

// emojis replaces {e:name} tokens, for example {e:fenrir_success}.
func (t *Translator) emojis(text string) string {
	for {
		start := strings.Index(text, "{e:")
		if start < 0 {
			return text
		}
		end := strings.IndexByte(text[start:], '}')
		if end < 0 {
			return text
		}
		name := text[start+3 : start+end]
		emoji := ""
		if t.Emoji != nil {
			emoji = t.Emoji(name)
		}
		text = text[:start] + emoji + text[start+end+1:]
		if emoji == "" {
			// Drop the space that followed the missing emoji.
			text = text[:start] + strings.TrimPrefix(text[start:], " ")
		}
	}
}

// FromLocale maps a Discord locale (for example "it" or "en-GB") to one of our languages.
func (t *Translator) FromLocale(locale discord.Locale) string {
	code := strings.ToLower(strings.SplitN(string(locale), "-", 2)[0])
	if t.Has(code) {
		return code
	}
	return Fallback
}

// discordLocales maps our languages to the Discord locales used for command localizations.
var discordLocales = map[string][]discord.Locale{
	"it": {discord.LocaleItalian},
	"de": {discord.LocaleGerman},
}

// Localizations returns Discord command localizations of key for every non-English language.
// Use it for NameLocalizations / DescriptionLocalizations in command definitions.
func (t *Translator) Localizations(key string) map[discord.Locale]string {
	out := map[discord.Locale]string{}
	for lang, locales := range discordLocales {
		text, ok := t.messages[lang][key]
		if !ok {
			continue
		}
		for _, l := range locales {
			out[l] = text
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
