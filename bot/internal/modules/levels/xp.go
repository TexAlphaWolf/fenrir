package levels

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// XP rules for Beta1: messages only. Voice time, images and reactions come later.
const (
	MessageCooldown = 60 * time.Second
	minMessageXP    = 15
	maxMessageXP    = 25
)

// XPToNextLevel is how much XP level n needs to reach level n+1: 5n² + 50n + 100.
func XPToNextLevel(level int) int64 {
	n := int64(level)
	return 5*n*n + 50*n + 100
}

// Progress describes where a total XP amount sits.
type Progress struct {
	Level    int   // current level
	Current  int64 // XP earned inside the current level
	Required int64 // XP needed to finish the current level
	Total    int64 // lifetime XP
}

// ProgressFromXP converts lifetime XP into a level and progress inside it.
func ProgressFromXP(total int64) Progress {
	if total < 0 {
		total = 0
	}
	level, remaining := 0, total
	for remaining >= XPToNextLevel(level) {
		remaining -= XPToNextLevel(level)
		level++
	}
	return Progress{Level: level, Current: remaining, Required: XPToNextLevel(level), Total: total}
}

// Member is a row of member_xp.
type Member struct {
	UserID   snowflake.ID
	XP       int64
	Messages int64
}

// Store reads and writes member XP.
type Store struct {
	db  *sql.DB
	now func() time.Time
	xp  func() int64
}

// NewStore creates a store backed by db.
func NewStore(db *sql.DB) *Store {
	return &Store{
		db:  db,
		now: time.Now,
		xp:  func() int64 { return int64(minMessageXP + rand.IntN(maxMessageXP-minMessageXP+1)) },
	}
}

// AwardMessage counts a message and gives XP if the cooldown has passed.
// It returns the progress before and after, so callers can detect a level-up.
func (s *Store) AwardMessage(ctx context.Context, guildID, userID snowflake.ID) (before, after Progress, awarded bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var xp, lastAt int64
	err = tx.QueryRowContext(ctx, `SELECT xp, last_xp_at FROM member_xp WHERE guild_id = ? AND user_id = ?`,
		int64(guildID), int64(userID)).Scan(&xp, &lastAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return
	}
	before = ProgressFromXP(xp)

	now := s.now().Unix()
	gain := int64(0)
	if now-lastAt >= int64(MessageCooldown/time.Second) {
		gain = s.xp()
		awarded = true
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO member_xp (guild_id, user_id, xp, messages, last_xp_at) VALUES (?, ?, ?, 1, ?)
		ON CONFLICT (guild_id, user_id) DO UPDATE SET
			xp = xp + ?,
			messages = messages + 1,
			last_xp_at = CASE WHEN ? > 0 THEN ? ELSE last_xp_at END`,
		int64(guildID), int64(userID), gain, now, gain, gain, now)
	if err != nil {
		return
	}
	if err = tx.Commit(); err != nil {
		return
	}
	after = ProgressFromXP(xp + gain)
	return
}

// Get returns a member's XP and their rank in the server (1 = first). Rank is 0 when they have no XP yet.
func (s *Store) Get(ctx context.Context, guildID, userID snowflake.ID) (member Member, rank int, err error) {
	member.UserID = userID
	err = s.db.QueryRowContext(ctx, `SELECT xp, messages FROM member_xp WHERE guild_id = ? AND user_id = ?`,
		int64(guildID), int64(userID)).Scan(&member.XP, &member.Messages)
	if errors.Is(err, sql.ErrNoRows) {
		return member, 0, nil
	}
	if err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) + 1 FROM member_xp WHERE guild_id = ? AND xp > ?`,
		int64(guildID), member.XP).Scan(&rank)
	return
}

// Top returns the members with the most XP in a server.
func (s *Store) Top(ctx context.Context, guildID snowflake.ID, limit int) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, xp, messages FROM member_xp
		WHERE guild_id = ? AND xp > 0
		ORDER BY xp DESC, user_id ASC LIMIT ?`, int64(guildID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Member
	for rows.Next() {
		var m Member
		var id int64
		if err = rows.Scan(&id, &m.XP, &m.Messages); err != nil {
			return nil, err
		}
		m.UserID = snowflake.ID(id)
		out = append(out, m)
	}
	return out, rows.Err()
}
