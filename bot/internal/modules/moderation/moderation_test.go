package moderation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
	_ "github.com/mattn/go-sqlite3"

	"github.com/TexAlphaWolf/fenrir/internal/database"
)

func TestOutranks(t *testing.T) {
	owner, admin, mod, member := Rank{Owner: true, TopRole: 1}, Rank{TopRole: 10}, Rank{TopRole: 5}, Rank{}
	cases := []struct {
		a, b Rank
		want bool
	}{
		{owner, admin, true},
		{admin, owner, false},
		{admin, mod, true},
		{mod, admin, false},
		{mod, mod, false}, // same top role: not allowed
		{mod, member, true},
		{owner, owner, false},
	}
	for i, c := range cases {
		if got := c.a.Outranks(c.b); got != c.want {
			t.Errorf("case %d: %+v outranks %+v = %v, want %v", i, c.a, c.b, got, c.want)
		}
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func numbers(t *testing.T, s *Cases, guild, user snowflake.ID, action Action) []int {
	t.Helper()
	byType, _, err := s.ForUser(context.Background(), guild, user)
	if err != nil {
		t.Fatal(err)
	}
	var out []int
	for _, c := range byType[action] {
		out = append(out, c.Number)
	}
	return out
}

func TestNumberingIsPerMemberAndPerType(t *testing.T) {
	ctx := context.Background()
	s := NewCases(openDB(t))
	const guild, alice, bob, mod = 1, 10, 20, 99

	add := func(user snowflake.ID, a Action) Case {
		c, err := s.Create(ctx, Case{GuildID: guild, TargetID: user, Action: a, ModeratorID: mod})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := add(alice, ActionWarn); c.Number != 1 {
		t.Fatalf("first warning = #%d", c.Number)
	}
	if c := add(alice, ActionWarn); c.Number != 2 {
		t.Fatalf("second warning = #%d", c.Number)
	}
	if c := add(alice, ActionTimeout); c.Number != 1 {
		t.Fatalf("timeouts count separately from warnings, got #%d", c.Number)
	}
	if c := add(bob, ActionWarn); c.Number != 1 {
		t.Fatalf("each member has their own numbers, got #%d", c.Number)
	}
	if c := add(alice, ActionKick); c.Number != 0 || c.ID != 0 {
		t.Fatalf("kicks are not stored: %+v", c)
	}
	if _, total, _ := s.ForUser(ctx, guild, alice); total != 3 {
		t.Fatalf("alice has %d cases, want 3", total)
	}
}

func TestDeleteRenumbersAndResets(t *testing.T) {
	ctx := context.Background()
	s := NewCases(openDB(t))
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { now = now.Add(time.Minute); return now }
	const guild, alice, bob, mod = 1, 10, 20, 99

	for i := 0; i < 3; i++ {
		if _, err := s.Create(ctx, Case{GuildID: guild, TargetID: alice, Action: ActionWarn, ModeratorID: mod, Reason: fmt.Sprint("w", i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(ctx, guild, alice, ActionWarn, 1); err != nil {
		t.Fatal(err)
	}
	if got := numbers(t, s, guild, alice, ActionWarn); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("after deleting #1 numbers are %v, want [1 2]", got)
	}
	c, err := s.Get(ctx, guild, alice, ActionWarn, 1)
	if err != nil || c.Reason != "w2" {
		t.Fatalf("old #2 should now be #1: %+v %v", c, err)
	}
	if err = s.Delete(ctx, guild, alice, ActionWarn, 7); !errors.Is(err, ErrCaseNotFound) {
		t.Fatalf("deleting a missing case: %v", err)
	}
	if next, _ := s.Create(ctx, Case{GuildID: guild, TargetID: alice, Action: ActionWarn, ModeratorID: mod}); next.Number != 3 {
		t.Fatalf("next warning = #%d, want 3", next.Number)
	}

	_, _ = s.Create(ctx, Case{GuildID: guild, TargetID: bob, Action: ActionBan, ModeratorID: mod})
	if n, err := s.DeleteUser(ctx, guild, alice); err != nil || n != 3 {
		t.Fatalf("reset alice: %d %v", n, err)
	}
	if c, _ := s.Create(ctx, Case{GuildID: guild, TargetID: alice, Action: ActionWarn, ModeratorID: mod}); c.Number != 1 {
		t.Fatalf("after a reset numbering starts again, got #%d", c.Number)
	}
	if n, _ := s.CountGuild(ctx, guild); n != 2 {
		t.Fatalf("guild has %d cases, want 2", n)
	}
	if n, err := s.DeleteGuild(ctx, guild); err != nil || n != 2 {
		t.Fatalf("reset all: %d %v", n, err)
	}
}

func TestExpiryFollowsServerSetting(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	s := NewCases(db)
	start := time.Unix(1_800_000_000, 0)
	now := start
	s.now = func() time.Time { return now }
	const shortGuild, foreverGuild, defaultGuild, alice, mod = 1, 2, 3, 10, 99

	if _, err := db.Exec(`INSERT INTO guild_settings (guild_id, case_expiry_days) VALUES (?, 7), (?, 0)`, shortGuild, foreverGuild); err != nil {
		t.Fatal(err)
	}
	for _, g := range []snowflake.ID{shortGuild, foreverGuild, defaultGuild} {
		for i := 0; i < 2; i++ {
			if _, err := s.Create(ctx, Case{GuildID: g, TargetID: alice, Action: ActionWarn, ModeratorID: mod}); err != nil {
				t.Fatal(err)
			}
			now = now.Add(24 * time.Hour) // second warning one day later
		}
		now = start
	}

	now = start.Add(7*24*time.Hour + 12*time.Hour) // first warning expired in shortGuild only
	if n, err := s.DeleteExpired(ctx); err != nil || n != 1 {
		t.Fatalf("expired after 7.5 days: %d %v", n, err)
	}
	if got := numbers(t, s, shortGuild, alice, ActionWarn); fmt.Sprint(got) != "[1]" {
		t.Fatalf("remaining warning should be renumbered to #1, got %v", got)
	}

	now = start.Add(91 * 24 * time.Hour)
	if n, _ := s.DeleteExpired(ctx); n != 2 {
		t.Fatalf("after 91 days: deleted %d, want 2 (default 90 days in defaultGuild)", n)
	}
	now = start.Add(100 * 24 * time.Hour)
	_, _ = s.DeleteExpired(ctx)
	if got := numbers(t, s, shortGuild, alice, ActionWarn); len(got) != 0 {
		t.Fatalf("shortGuild should be empty, has %v", got)
	}
	if got := numbers(t, s, foreverGuild, alice, ActionWarn); len(got) != 2 {
		t.Fatalf("cases never expire in foreverGuild, has %v", got)
	}
}

func TestTempbans(t *testing.T) {
	ctx := context.Background()
	s := NewCases(openDB(t))
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	const guild, alice, bob = 1, 10, 20

	if err := s.AddTempban(ctx, guild, alice, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_ = s.AddTempban(ctx, guild, bob, now.Add(time.Hour))
	if due, _ := s.DueTempbans(ctx); len(due) != 0 {
		t.Fatal("nothing is due yet")
	}
	_ = s.RemoveTempban(ctx, guild, bob) // manual unban
	now = now.Add(2 * time.Hour)
	due, err := s.DueTempbans(ctx)
	if err != nil || len(due) != 1 || due[0].UserID != alice {
		t.Fatalf("due: %+v %v", due, err)
	}
}

func TestMigrationKeepsBeta3History(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate a Beta3 database: migrations 1-2 and some cases.
	for _, f := range []string{"001_init.sql", "002_moderation.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "database", "migrations", f))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL DEFAULT (unixepoch()));
		INSERT INTO schema_migrations (version) VALUES (1), (2);
		INSERT INTO mod_cases (guild_id, case_number, action, target_id, moderator_id, reason, created_at) VALUES
			(1, 1, 'warn', 10, 99, 'first', 100), (1, 2, 'kick', 10, 99, '', 110),
			(1, 3, 'warn', 10, 99, 'second', 120), (1, 4, 'timeout', 10, 99, '', 130);
		INSERT INTO mod_cases (guild_id, case_number, action, target_id, moderator_id, reason, expires_at, created_at)
			VALUES (1, 5, 'ban', 20, 99, 'temp', 99999999999, 140);`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewCases(db)
	if got := numbers(t, s, 1, 10, ActionWarn); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("migrated warnings %v", got)
	}
	if _, total, _ := s.ForUser(ctx, 1, 10); total != 3 {
		t.Fatalf("kick should not be migrated; total %d", total)
	}
	var pending int
	_ = db.QueryRow(`SELECT COUNT(*) FROM tempbans`).Scan(&pending)
	if pending != 1 {
		t.Fatalf("pending tempban not migrated: %d", pending)
	}
}
