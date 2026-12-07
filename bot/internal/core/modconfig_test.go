package core

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/TexAlphaWolf/fenrir/internal/database"
)

type testConfig struct {
	On    bool     `json:"on"`
	Words []string `json:"words"`
	Added int      `json:"added"`
}

func TestModuleConfig(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := NewModuleConfig(db, "test", func() testConfig { return testConfig{On: true, Added: 7} })
	v, err := store.Get(ctx, 1)
	if err != nil || !v.On || v.Added != 7 {
		t.Fatalf("defaults: %+v %v", v, err)
	}
	if _, err = store.Update(ctx, 1, func(c *testConfig) { c.On = false; c.Words = append(c.Words, "a") }); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Get(ctx, 1)
	_, _ = store.Update(ctx, 1, func(c *testConfig) { c.Words[0] = "changed" })
	if before.Words[0] != "a" {
		t.Fatal("Update must not modify values returned earlier")
	}

	// A fresh store reads from the database; fields missing in old JSON keep defaults.
	if _, err = db.Exec(`UPDATE module_config SET config = '{"on":false,"words":["x"]}' WHERE guild_id = 1`); err != nil {
		t.Fatal(err)
	}
	fresh := NewModuleConfig(db, "test", func() testConfig { return testConfig{On: true, Added: 7} })
	v, _ = fresh.Get(ctx, 1)
	if v.On || len(v.Words) != 1 || v.Added != 7 {
		t.Fatalf("reloaded: %+v", v)
	}
}
