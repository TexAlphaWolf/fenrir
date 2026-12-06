package tts

import (
	"context"
	"errors"
	"testing"
)

func TestVoiceLabel(t *testing.T) {
	for id, want := range map[string]string{
		"am_fenrir":  "Fenrir · US male",
		"bf_emma":    "Emma · UK female",
		"weird":      "weird",
		"zz_unknown": "Unknown",
	} {
		if got := voiceLabel(id); got != want {
			t.Errorf("voiceLabel(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestVoiceListFallsBackAndSearches(t *testing.T) {
	l := &voiceList{fetch: func(context.Context) ([]string, error) { return nil, errors.New("down") }}
	ctx := context.Background()

	all := l.All(ctx)
	if len(all) != len(knownVoices) || all[0] != DefaultVoice {
		t.Fatalf("fallback list: %d voices, first %q", len(all), all[0])
	}
	if !l.Has(ctx, "bm_george") || l.Has(ctx, "xx_nobody") {
		t.Fatal("Has is wrong")
	}
	if got := l.Search(ctx, "uk female", 25); len(got) != 4 {
		t.Fatalf("search 'uk female' = %v", got)
	}
	if got := l.Search(ctx, "", 25); len(got) != 25 {
		t.Fatalf("empty search should return the 25-choice maximum, got %d", len(got))
	}
}

func TestVoiceListUsesService(t *testing.T) {
	l := &voiceList{fetch: func(context.Context) ([]string, error) { return []string{"bm_george", "am_fenrir"}, nil }}
	if got := l.All(context.Background()); len(got) != 2 || got[0] != "am_fenrir" {
		t.Fatalf("got %v", got)
	}
}
