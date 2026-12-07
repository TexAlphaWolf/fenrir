package logs

import (
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

func TestMessageCache(t *testing.T) {
	now := time.Now()
	c := NewMessageCache(3, time.Hour)
	c.now = func() time.Time { return now }
	for i := 1; i <= 4; i++ {
		c.Put(CachedMessage{ID: snowflake.ID(i), GuildID: 9, Content: "m", CreatedAt: now})
	}
	if c.Len() != 3 {
		t.Fatalf("len %d", c.Len())
	}
	if _, ok := c.Get(1); ok {
		t.Fatal("oldest message should be evicted")
	}
	if m, ok := c.Remove(4); !ok || m.ID != 4 {
		t.Fatal("remove")
	}
	if _, ok := c.Get(4); ok {
		t.Fatal("removed message still there")
	}

	// Edits replace content without adding a second entry.
	c.Put(CachedMessage{ID: 2, GuildID: 9, Content: "edited", CreatedAt: now})
	if m, _ := c.Get(2); m.Content != "edited" || c.Len() != 2 {
		t.Fatalf("edit: %+v len %d", m, c.Len())
	}

	// Expired messages are not returned and are dropped.
	now = now.Add(2 * time.Hour)
	if _, ok := c.Get(2); ok {
		t.Fatal("expired message returned")
	}
	c.Expire()
	if c.Len() != 0 {
		t.Fatalf("expire left %d", c.Len())
	}

	c.Put(CachedMessage{ID: 10, GuildID: 1, CreatedAt: now})
	c.Put(CachedMessage{ID: 11, GuildID: 2, CreatedAt: now})
	c.ForgetGuild(1)
	if _, ok := c.Get(10); ok || c.Len() != 1 {
		t.Fatal("forget guild")
	}
}

func TestMessageCacheStaysBounded(t *testing.T) {
	c := NewMessageCache(10, time.Hour)
	for i := 0; i < 1000; i++ {
		c.Put(CachedMessage{ID: snowflake.ID(i), CreatedAt: time.Now()})
		if i%2 == 0 {
			c.Remove(snowflake.ID(i))
		}
	}
	if c.Len() > 10 || len(c.order) > 2*10+16 {
		t.Fatalf("len %d order %d", c.Len(), len(c.order))
	}
}

func TestRoleDiff(t *testing.T) {
	added, removed := RoleDiff([]snowflake.ID{1, 2, 3}, []snowflake.ID{2, 3, 4, 5})
	if len(added) != 2 || added[0] != 4 || len(removed) != 1 || removed[0] != 1 {
		t.Fatalf("added %v removed %v", added, removed)
	}
}

func TestCategoriesDefaultOn(t *testing.T) {
	cfg := Config{}
	if cfg.on(CatMessages) {
		t.Fatal("nothing is logged without a channel")
	}
	cfg.ChannelID = 5
	cfg.Off = map[Category]bool{CatVoice: true}
	if !cfg.on(CatMessages) || cfg.on(CatVoice) {
		t.Fatal("categories")
	}
}
