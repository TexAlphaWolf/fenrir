package logs

import (
	"sync"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// CachedMessage is what Fenrir remembers of a message so it can show it after an edit or deletion.
// It lives only in memory: nothing here is written to disk.
type CachedMessage struct {
	ID          snowflake.ID
	GuildID     snowflake.ID
	ChannelID   snowflake.ID
	AuthorID    snowflake.ID
	AuthorName  string
	Content     string
	Attachments []string // file names
	CreatedAt   time.Time
}

// MessageCache keeps recent messages for a limited time, up to a limited number.
type MessageCache struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	now   func() time.Time
	items map[snowflake.ID]*CachedMessage
	order []snowflake.ID // oldest first; may hold IDs already removed
}

// NewMessageCache creates a cache holding at most max messages, each for at most ttl.
func NewMessageCache(max int, ttl time.Duration) *MessageCache {
	return &MessageCache{max: max, ttl: ttl, now: time.Now, items: map[snowflake.ID]*CachedMessage{}}
}

// Put stores or replaces a message.
func (c *MessageCache) Put(m CachedMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.items[m.ID]; !exists {
		c.order = append(c.order, m.ID)
	}
	c.items[m.ID] = &m
	c.evict()
}

// Get returns a copy of a cached message.
func (c *MessageCache) Get(id snowflake.ID) (CachedMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.items[id]
	if !ok || c.now().Sub(m.CreatedAt) > c.ttl {
		return CachedMessage{}, false
	}
	return *m, true
}

// Remove forgets a message and returns it.
func (c *MessageCache) Remove(id snowflake.ID) (CachedMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.items[id]
	if !ok {
		return CachedMessage{}, false
	}
	delete(c.items, id)
	if c.now().Sub(m.CreatedAt) > c.ttl {
		return CachedMessage{}, false
	}
	return *m, true
}

// ForgetGuild drops every message of a server, for example when its logs are turned off.
func (c *MessageCache) ForgetGuild(guildID snowflake.ID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, m := range c.items {
		if m.GuildID == guildID {
			delete(c.items, id)
		}
	}
}

// Len is the number of messages held.
func (c *MessageCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

// Expire drops messages older than the time limit.
func (c *MessageCache) Expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evict()
}

// evict removes the oldest entries while there are too many or they are too old. Caller holds mu.
func (c *MessageCache) evict() {
	now := c.now()
	i := 0
	for ; i < len(c.order); i++ {
		id := c.order[i]
		m, ok := c.items[id]
		if !ok {
			continue // already removed
		}
		if len(c.items) <= c.max && now.Sub(m.CreatedAt) <= c.ttl {
			break
		}
		delete(c.items, id)
	}
	if i > 0 {
		c.order = append(c.order[:0:0], c.order[i:]...)
	}
	// Compact when deleted messages leave too many stale IDs behind.
	if len(c.order) > 2*c.max+16 {
		live := make([]snowflake.ID, 0, len(c.items))
		for _, id := range c.order {
			if _, ok := c.items[id]; ok {
				live = append(live, id)
			}
		}
		c.order = live
	}
}
