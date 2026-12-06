package moderation

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var unitDurations = map[string]time.Duration{
	"s": time.Second,
	"m": time.Minute,
	"h": time.Hour,
	"d": 24 * time.Hour,
	"w": 7 * 24 * time.Hour,
}

// ErrBadDuration is returned for text that is not a duration like 30m, 2h or 1d12h.
var ErrBadDuration = errors.New("bad duration")

// ParseDuration reads durations the way moderators type them: 10m, 2h, 7d, 1w, 1d12h.
func ParseDuration(text string) (time.Duration, error) {
	text = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(text), " ", ""))
	if text == "" {
		return 0, ErrBadDuration
	}
	var total time.Duration
	for text != "" {
		i := 0
		for i < len(text) && unicode.IsDigit(rune(text[i])) {
			i++
		}
		if i == 0 || i == len(text) {
			return 0, ErrBadDuration
		}
		n, err := strconv.Atoi(text[:i])
		if err != nil {
			return 0, ErrBadDuration
		}
		unit, ok := unitDurations[text[i:i+1]]
		if !ok {
			return 0, ErrBadDuration
		}
		total += time.Duration(n) * unit
		if total > 10*365*24*time.Hour {
			return 0, ErrBadDuration
		}
		text = text[i+1:]
	}
	if total <= 0 {
		return 0, ErrBadDuration
	}
	return total, nil
}

// FormatDuration writes a duration compactly: 1d 12h, 45m, 2w.
func FormatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	parts := []struct {
		unit string
		size time.Duration
	}{{"w", 7 * 24 * time.Hour}, {"d", 24 * time.Hour}, {"h", time.Hour}, {"m", time.Minute}}
	var out []string
	for _, p := range parts {
		if n := d / p.size; n > 0 {
			out = append(out, fmt.Sprintf("%d%s", n, p.unit))
			d -= n * p.size
		}
	}
	return strings.Join(out, " ")
}
