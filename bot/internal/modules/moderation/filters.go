package moderation

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/disgoorg/snowflake/v2"
)

// Filter is one AutoMod rule.
type Filter string

const (
	FilterSpam     Filter = "spam"
	FilterInvites  Filter = "invites"
	FilterLinks    Filter = "links"
	FilterWords    Filter = "words"
	FilterMentions Filter = "mentions"
	FilterCaps     Filter = "caps"
)

// Filters lists every AutoMod filter, in the order they are checked and shown.
var Filters = []Filter{FilterSpam, FilterInvites, FilterLinks, FilterWords, FilterMentions, FilterCaps}

// Punishment is what AutoMod does beyond deleting the message.
type Punishment string

const (
	PunishDelete  Punishment = "delete"  // delete only
	PunishWarn    Punishment = "warn"    // delete + warning case
	PunishTimeout Punishment = "timeout" // delete + timeout case
)

// AutoModConfig is a server's AutoMod setup, stored as JSON. New fields must keep
// sensible zero values or be set in defaultAutoModConfig, which fills missing fields.
type AutoModConfig struct {
	Enabled        map[Filter]bool `json:"enabled"`
	SpamMessages   int             `json:"spam_messages"`
	SpamSeconds    int             `json:"spam_seconds"`
	MaxMentions    int             `json:"max_mentions"`
	Words          []string        `json:"words"`
	AllowedDomains []string        `json:"allowed_domains"`
	Punishment     Punishment      `json:"punishment"`
	TimeoutMinutes int             `json:"timeout_minutes"`
	EscalateAfter  int             `json:"escalate_after"` // every N-th warning also times out; 0 = off
	EscalateMins   int             `json:"escalate_minutes"`
	CheckStaff     bool            `json:"check_staff"` // also check members with Manage Messages, Manage Server or Administrator
	ExemptRoles    []snowflake.ID  `json:"exempt_roles"`
	ExemptChannels []snowflake.ID  `json:"exempt_channels"`
}

func defaultAutoModConfig() AutoModConfig {
	return AutoModConfig{
		Enabled:        map[Filter]bool{},
		SpamMessages:   5,
		SpamSeconds:    8,
		MaxMentions:    5,
		Punishment:     PunishDelete,
		TimeoutMinutes: 10,
		EscalateMins:   60,
	}
}

// AnyEnabled reports whether at least one filter is on.
func (c AutoModConfig) AnyEnabled() bool {
	for _, on := range c.Enabled {
		if on {
			return true
		}
	}
	return false
}

// MessageInput is what the content filters look at.
type MessageInput struct {
	Content  string
	Mentions int // users + roles + @everyone/@here
}

const (
	capsMinLetters = 10
	capsRatio      = 0.7
	maxWords       = 100
	maxDomains     = 50
	maxWordLength  = 50
)

var (
	inviteRe = regexp.MustCompile(`(?i)(discord\.gg|discord(?:app)?\.com/invite|dsc\.gg)/[a-z0-9-]+`)
	linkRe   = regexp.MustCompile(`(?i)\bhttps?://[^\s<>]+|\bwww\.[^\s<>]+`)
)

// CheckContent returns the first content filter the message breaks ("" if none).
// Spam is checked separately because it depends on earlier messages.
func CheckContent(cfg AutoModConfig, m MessageInput) Filter {
	on := cfg.Enabled
	switch {
	case on[FilterInvites] && inviteRe.MatchString(m.Content):
		return FilterInvites
	case on[FilterLinks] && hasForbiddenLink(m.Content, cfg.AllowedDomains):
		return FilterLinks
	case on[FilterWords] && MatchWord(m.Content, cfg.Words) != "":
		return FilterWords
	case on[FilterMentions] && cfg.MaxMentions > 0 && m.Mentions > cfg.MaxMentions:
		return FilterMentions
	case on[FilterCaps] && TooManyCaps(m.Content):
		return FilterCaps
	}
	return ""
}

// builtinDomains are always allowed: Discord itself and the GIF services of its picker.
var builtinDomains = []string{"discord.com", "discord.gg", "discordapp.com", "discordapp.net", "tenor.com", "giphy.com"}

// hasForbiddenLink reports whether the text has a link to a domain that is not allowed.
// Allowing "example.com" also allows its subdomains. Discord's own domains are always fine.
func hasForbiddenLink(text string, allowed []string) bool {
	for _, raw := range linkRe.FindAllString(text, -1) {
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return true
		}
		host := strings.ToLower(u.Hostname())
		if !domainAllowed(host, builtinDomains) && !domainAllowed(host, allowed) {
			return true
		}
	}
	return false
}

func domainAllowed(host string, allowed []string) bool {
	for _, d := range allowed {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// NormalizeDomain turns "https://www.Example.com/x" into "example.com". It returns "" if it is not a domain.
func NormalizeDomain(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	if !strings.Contains(host, ".") || strings.ContainsAny(host, " _") {
		return ""
	}
	return host
}

// MatchWord returns the banned word or phrase found in the text, ignoring case and the punctuation
// around it. A trailing or leading * matches word parts: "idiot*" catches "idiots".
func MatchWord(text string, words []string) string {
	tokens := tokenize(text)
	if len(tokens) == 0 {
		return ""
	}
	joined := " " + strings.Join(tokens, " ") + " "
	for _, w := range words {
		pattern := strings.Join(tokenize(strings.Trim(w, "*")), " ")
		if pattern == "" {
			continue
		}
		prefix, suffix := strings.HasPrefix(w, "*"), strings.HasSuffix(w, "*")
		switch {
		case prefix && suffix:
			if strings.Contains(joined, pattern) {
				return w
			}
		case suffix:
			if strings.Contains(joined, " "+pattern) {
				return w
			}
		case prefix:
			if strings.Contains(joined, pattern+" ") {
				return w
			}
		default:
			if strings.Contains(joined, " "+pattern+" ") {
				return w
			}
		}
	}
	return ""
}

// tokenize lowercases the text and splits it into words of letters and digits.
func tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// TooManyCaps reports whether a message is mostly shouting.
func TooManyCaps(s string) bool {
	letters, upper := 0, 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		}
	}
	return letters >= capsMinLetters && float64(upper) >= capsRatio*float64(letters)
}

// ---------------------------------------------------------------- spam

type spamKey struct{ guild, user snowflake.ID }

// SpamMessage is a message remembered by the spam tracker, so all of a burst can be deleted.
type SpamMessage struct {
	ChannelID, MessageID snowflake.ID
	At                   time.Time
}

// SpamTracker counts recent messages per member. It keeps only the last few seconds.
type SpamTracker struct {
	mu   sync.Mutex
	seen map[spamKey][]SpamMessage
}

// NewSpamTracker creates an empty tracker.
func NewSpamTracker() *SpamTracker { return &SpamTracker{seen: map[spamKey][]SpamMessage{}} }

// Add records a message. When the member has sent limit messages (or more) within window,
// it returns the whole burst (and forgets it, so the next message starts a new count).
func (t *SpamTracker) Add(guildID, userID snowflake.ID, msg SpamMessage, limit int, window time.Duration) []SpamMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := spamKey{guildID, userID}
	recent := t.seen[key][:0:0]
	for _, m := range t.seen[key] {
		if msg.At.Sub(m.At) < window {
			recent = append(recent, m)
		}
	}
	recent = append(recent, msg)
	if limit > 0 && len(recent) >= limit {
		delete(t.seen, key)
		return recent
	}
	t.seen[key] = recent
	return nil
}

// Prune forgets members who have been quiet for longer than maxAge.
func (t *SpamTracker) Prune(now time.Time, maxAge time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, msgs := range t.seen {
		if len(msgs) == 0 || now.Sub(msgs[len(msgs)-1].At) > maxAge {
			delete(t.seen, k)
		}
	}
}
