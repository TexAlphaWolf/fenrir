package levels

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"github.com/TexAlphaWolf/fenrir/internal/database"
)

func TestProgressFromXP(t *testing.T) {
	cases := []struct {
		xp      int64
		level   int
		current int64
	}{
		{0, 0, 0},
		{99, 0, 99},
		{100, 1, 0},   // level 0 needs 100
		{254, 1, 154}, // level 1 needs 155
		{255, 2, 0},
		{-5, 0, 0},
	}
	for _, c := range cases {
		p := ProgressFromXP(c.xp)
		if p.Level != c.level || p.Current != c.current {
			t.Errorf("xp %d: got level %d (+%d), want level %d (+%d)", c.xp, p.Level, p.Current, c.level, c.current)
		}
		if p.Required != XPToNextLevel(p.Level) {
			t.Errorf("xp %d: required %d, want %d", c.xp, p.Required, XPToNextLevel(p.Level))
		}
	}
}

func TestAwardMessageCooldownAndRanking(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := time.Unix(1_800_000_000, 0)
	s := NewStore(db)
	s.now = func() time.Time { return now }
	s.xp = func() int64 { return 60 }

	const guild, alice, bob = 1, 10, 20

	_, after, awarded, err := s.AwardMessage(ctx, guild, alice)
	if err != nil || !awarded || after.Total != 60 {
		t.Fatalf("first message: awarded=%v total=%d err=%v", awarded, after.Total, err)
	}

	// Within the cooldown: counted, but no XP.
	now = now.Add(30 * time.Second)
	_, after, awarded, _ = s.AwardMessage(ctx, guild, alice)
	if awarded || after.Total != 60 {
		t.Fatalf("message inside cooldown gave XP: total=%d", after.Total)
	}

	// After the cooldown: XP again, and a level-up past 100.
	now = now.Add(MessageCooldown)
	before, after, awarded, _ := s.AwardMessage(ctx, guild, alice)
	if !awarded || after.Total != 120 || before.Level != 0 || after.Level != 1 {
		t.Fatalf("after cooldown: awarded=%v total=%d levels %d→%d", awarded, after.Total, before.Level, after.Level)
	}

	if _, _, _, err = s.AwardMessage(ctx, guild, bob); err != nil {
		t.Fatal(err)
	}

	member, rank, err := s.Get(ctx, guild, alice)
	if err != nil || rank != 1 || member.XP != 120 || member.Messages != 3 {
		t.Fatalf("alice: rank=%d xp=%d messages=%d err=%v", rank, member.XP, member.Messages, err)
	}
	if _, rank, _ = s.Get(ctx, guild, bob); rank != 2 {
		t.Fatalf("bob rank = %d, want 2", rank)
	}
	if _, rank, _ = s.Get(ctx, guild, 99); rank != 0 {
		t.Fatalf("unknown member rank = %d, want 0", rank)
	}

	top, err := s.Top(ctx, guild, 10)
	if err != nil || len(top) != 2 || top[0].UserID != alice {
		t.Fatalf("top = %+v, err=%v", top, err)
	}
}

func TestRenderCard(t *testing.T) {
	avatar := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			avatar.Set(x, y, color.RGBA{R: uint8(x), G: 90, B: uint8(y), A: 255})
		}
	}
	png, err := RenderPNG(Card{
		Name: "A very long display name that should be shortened", Avatar: avatar,
		Level: 12, Rank: 3, Current: 640, Required: 1000,
		RankLabel: "RANK", LevelLabel: "LEVEL",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != CardWidth || cfg.Height != CardHeight {
		t.Fatalf("card is %dx%d", cfg.Width, cfg.Height)
	}

	// No avatar and no rank must still render.
	if _, err = RenderPNG(Card{Name: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestFormatInt(t *testing.T) {
	for n, want := range map[int64]string{999: "999", 9999: "9999", 12345: "12.3K", 20000: "20K", 1_250_000: "1.2M", 3_000_000: "3M"} {
		if got := formatInt(n); got != want {
			t.Errorf("formatInt(%d) = %q, want %q", n, got, want)
		}
	}
}
