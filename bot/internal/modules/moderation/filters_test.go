package moderation

import (
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

func snowflakeID(i int) snowflake.ID { return snowflake.ID(i) }

func on(filters ...Filter) AutoModConfig {
	cfg := defaultAutoModConfig()
	for _, f := range filters {
		cfg.Enabled[f] = true
	}
	return cfg
}

func TestInvites(t *testing.T) {
	cfg := on(FilterInvites)
	for _, s := range []string{"join discord.gg/abc123", "https://discord.com/invite/xyz", "DISCORDAPP.COM/INVITE/Q"} {
		if CheckContent(cfg, MessageInput{Content: s}) != FilterInvites {
			t.Errorf("%q not caught", s)
		}
	}
	if CheckContent(cfg, MessageInput{Content: "discord is great"}) != "" {
		t.Error("false positive")
	}
}

func TestLinks(t *testing.T) {
	cfg := on(FilterLinks)
	cfg.AllowedDomains = []string{"youtube.com"}
	cases := map[string]bool{
		"see https://evil.example/x":          true,
		"www.scam.net":                        true,
		"https://www.youtube.com/watch?v=1":   false,
		"https://music.youtube.com/x":         false,
		"https://youtube.com.evil.io/":        true,
		"https://cdn.discordapp.com/a.png":    false,
		"https://tenor.com/view/wolf-gif-123": false,
		"no links here, just a sentence. ok.": false,
	}
	for s, want := range cases {
		if got := CheckContent(cfg, MessageInput{Content: s}) == FilterLinks; got != want {
			t.Errorf("%q: got %v want %v", s, got, want)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	for in, want := range map[string]string{"https://www.YouTube.com/x": "youtube.com", "twitch.tv": "twitch.tv", "hello": "", "": ""} {
		if got := NormalizeDomain(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}

func TestMatchWord(t *testing.T) {
	words := []string{"idiot*", "bad word", "*fail"}
	cases := map[string]string{
		"you IDIOT!":           "idiot*",
		"idiots everywhere":    "idiot*",
		"that's a Bad   Word.": "bad word",
		"epicfail":             "*fail",
		"badwording":           "",
		"radiotelescope":       "",
		"nice":                 "",
	}
	for s, want := range cases {
		if got := MatchWord(s, words); got != want {
			t.Errorf("%q: %q want %q", s, got, want)
		}
	}
	if MatchWord("ass", []string{"ass"}) != "ass" || MatchWord("class", []string{"ass"}) != "" {
		t.Error("whole-word match broken")
	}
}

func TestMentionsAndCaps(t *testing.T) {
	cfg := on(FilterMentions, FilterCaps)
	if CheckContent(cfg, MessageInput{Content: "hi", Mentions: 6}) != FilterMentions {
		t.Error("mentions")
	}
	if CheckContent(cfg, MessageInput{Content: "hi", Mentions: 5}) != "" {
		t.Error("5 mentions are allowed")
	}
	if CheckContent(cfg, MessageInput{Content: "WHY IS NOBODY ANSWERING ME"}) != FilterCaps {
		t.Error("caps")
	}
	if CheckContent(cfg, MessageInput{Content: "OK LOL"}) != "" || CheckContent(cfg, MessageInput{Content: "I like NASA and the ESA a lot"}) != "" {
		t.Error("caps false positive")
	}
}

func TestFiltersOffByDefault(t *testing.T) {
	cfg := defaultAutoModConfig()
	if cfg.AnyEnabled() || CheckContent(cfg, MessageInput{Content: "discord.gg/x HTTPS://EVIL.COM SHOUTING", Mentions: 50}) != "" {
		t.Error("a fresh server must not be filtered")
	}
}

func TestSpamTracker(t *testing.T) {
	tr := NewSpamTracker()
	start := time.Now()
	// Discord lets a member send about 5 messages every 5 seconds, so 5 in 8 seconds must be reachable.
	for i := 0; i < 4; i++ {
		if b := tr.Add(1, 2, SpamMessage{MessageID: 100 + snowflakeID(i), At: start.Add(time.Duration(i) * 1200 * time.Millisecond)}, 5, 8*time.Second); b != nil {
			t.Fatalf("burst too early at %d", i)
		}
	}
	burst := tr.Add(1, 2, SpamMessage{MessageID: 200, At: start.Add(6 * time.Second)}, 5, 8*time.Second)
	if len(burst) != 5 {
		t.Fatalf("burst = %d messages", len(burst))
	}
	// After a burst the count restarts, and slow messages never trigger.
	for i := 0; i < 10; i++ {
		if b := tr.Add(1, 2, SpamMessage{At: start.Add(time.Minute + time.Duration(i)*3*time.Second)}, 5, 8*time.Second); b != nil {
			t.Fatal("slow messages flagged as spam")
		}
	}
	// Other members are counted separately.
	if b := tr.Add(1, 3, SpamMessage{At: start}, 5, 5*time.Second); b != nil {
		t.Fatal("separate members")
	}
	tr.Prune(start.Add(time.Hour), time.Minute)
	if len(tr.seen) != 0 {
		t.Fatal("prune")
	}
}

func TestIsExempt(t *testing.T) {
	cfg := defaultAutoModConfig()
	cfg.ExemptRoles = []snowflake.ID{50}
	cfg.ExemptChannels = []snowflake.ID{70}
	owner := discord.PermissionsAll
	member := discord.PermissionSendMessages

	if !IsExempt(cfg, owner, nil, 1, 0) || !IsExempt(cfg, discord.PermissionManageMessages, nil, 1, 0) {
		t.Error("staff must be skipped by default")
	}
	if IsExempt(cfg, member, nil, 1, 0) {
		t.Error("members must be checked")
	}
	if !IsExempt(cfg, member, []snowflake.ID{50}, 1, 0) || !IsExempt(cfg, member, nil, 70, 0) || !IsExempt(cfg, member, nil, 99, 70) {
		t.Error("exempt role, channel or thread of an exempt channel")
	}
	cfg.CheckStaff = true
	for _, perms := range []discord.Permissions{owner, discord.PermissionManageMessages, discord.PermissionManageGuild, discord.PermissionAdministrator} {
		if IsExempt(cfg, perms, nil, 1, 0) {
			t.Errorf("staff with %d must be checked when CheckStaff is on", perms)
		}
	}
}
