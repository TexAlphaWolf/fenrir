package tts

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultVoice is used until a member picks one. Fenrir speaks with "Fenrir".
const DefaultVoice = "am_fenrir"

// knownVoices are the English voices of Kokoro v1.0, used until the TTS service answers.
var knownVoices = []string{
	"af_alloy", "af_aoede", "af_bella", "af_heart", "af_jessica", "af_kore", "af_nicole",
	"af_nova", "af_river", "af_sarah", "af_sky",
	"am_adam", "am_echo", "am_eric", "am_fenrir", "am_liam", "am_michael", "am_onyx",
	"am_puck", "am_santa",
	"bf_alice", "bf_emma", "bf_isabella", "bf_lily",
	"bm_daniel", "bm_fable", "bm_george", "bm_lewis",
}

// voiceLabel turns "bm_george" into "George · UK male".
func voiceLabel(id string) string {
	prefix, name, ok := strings.Cut(id, "_")
	if !ok || len(prefix) != 2 || name == "" {
		return id
	}
	accent := map[byte]string{'a': "US", 'b': "UK"}[prefix[0]]
	gender := map[byte]string{'f': "female", 'm': "male"}[prefix[1]]
	label := strings.ToUpper(name[:1]) + name[1:]
	if accent != "" && gender != "" {
		label += " · " + accent + " " + gender
	}
	return label
}

// voiceList keeps the voices offered by the TTS service, refreshed now and then.
type voiceList struct {
	fetch func(ctx context.Context) ([]string, error)

	mu        sync.Mutex
	voices    []string
	fetchedAt time.Time
}

const voiceRefresh = 10 * time.Minute

// All returns the current voice IDs, sorted with Fenrir's own voice first.
func (l *voiceList) All(ctx context.Context) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.voices == nil || time.Since(l.fetchedAt) > voiceRefresh {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if voices, err := l.fetch(ctx); err == nil && len(voices) > 0 {
			l.voices = voices
		} else if l.voices == nil {
			l.voices = knownVoices
		}
		l.fetchedAt = time.Now()
	}
	out := append([]string(nil), l.voices...)
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i] == DefaultVoice) != (out[j] == DefaultVoice) {
			return out[i] == DefaultVoice
		}
		return out[i] < out[j]
	})
	return out
}

// Has reports whether id is an available voice.
func (l *voiceList) Has(ctx context.Context, id string) bool {
	for _, v := range l.All(ctx) {
		if v == id {
			return true
		}
	}
	return false
}

// Search returns up to limit voices whose ID or label contains query.
func (l *voiceList) Search(ctx context.Context, query string, limit int) []string {
	query = strings.ToLower(strings.TrimSpace(query))
	var out []string
	for _, v := range l.All(ctx) {
		if query == "" || strings.Contains(strings.ToLower(v+" "+voiceLabel(v)), query) {
			out = append(out, v)
			if len(out) == limit {
				break
			}
		}
	}
	return out
}
