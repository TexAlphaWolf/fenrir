package moderation

import (
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/snowflake/v2"
)

// Rank is where a member stands in a server's role hierarchy.
type Rank struct {
	Owner   bool
	TopRole int // position of the member's highest role; 0 = only @everyone
}

// Outranks reports whether a can moderate b: the owner beats everyone,
// nobody can act on the owner, otherwise a's highest role must be strictly above b's.
func (a Rank) Outranks(b Rank) bool {
	switch {
	case b.Owner:
		return false
	case a.Owner:
		return true
	default:
		return a.TopRole > b.TopRole
	}
}

// rankOf works out a member's rank from the cached roles of the server.
func rankOf(caches cache.Caches, guildID, userID snowflake.ID, roleIDs []snowflake.ID) Rank {
	r := Rank{}
	if guild, ok := caches.Guild(guildID); ok && guild.OwnerID == userID {
		r.Owner = true
	}
	for _, id := range roleIDs {
		if role, ok := caches.Role(guildID, id); ok && role.Position > r.TopRole {
			r.TopRole = role.Position
		}
	}
	return r
}
