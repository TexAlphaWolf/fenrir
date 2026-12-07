package moderation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// Action is a moderation action.
type Action string

const (
	ActionBan       Action = "ban"
	ActionUnban     Action = "unban"
	ActionKick      Action = "kick"
	ActionTimeout   Action = "timeout"
	ActionUntimeout Action = "untimeout"
	ActionWarn      Action = "warn"
	ActionPurge     Action = "purge"
	ActionAutoMod   Action = "automod" // a message removed by AutoMod; mod-log only
)

// Numbered reports whether an action is kept as a numbered case.
// The others (kick, unban, untimeout, purge) only go to the mod-log.
func (a Action) Numbered() bool {
	return a == ActionWarn || a == ActionTimeout || a == ActionBan
}

// NumberedActions are the case types, in the order they are shown.
var NumberedActions = []Action{ActionWarn, ActionTimeout, ActionBan}

// DefaultExpiryDays is how long cases live when a server has not chosen.
const DefaultExpiryDays = 90

// Case is one moderation action. Number is set only for numbered actions:
// it counts per member and per type (Warning #2 is the member's second warning).
type Case struct {
	ID          int64
	GuildID     snowflake.ID
	TargetID    snowflake.ID
	Action      Action
	Number      int
	ModeratorID snowflake.ID
	Reason      string
	Duration    time.Duration
	ExpiresAt   time.Time // temporary bans only, for display
	CreatedAt   time.Time
}

// ErrCaseNotFound is returned when a member has no case with that type and number.
var ErrCaseNotFound = errors.New("case not found")

// Cases stores numbered cases and pending temporary bans.
type Cases struct {
	db  *sql.DB
	now func() time.Time
}

// NewCases creates the store.
func NewCases(db *sql.DB) *Cases { return &Cases{db: db, now: time.Now} }

// Create saves a numbered case with the member's next number for that type.
// Unnumbered actions are returned unchanged and not stored.
func (s *Cases) Create(ctx context.Context, c Case) (Case, error) {
	c.CreatedAt = s.now()
	if !c.Action.Numbered() {
		return c, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit

	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM cases
		WHERE guild_id = ? AND target_id = ? AND action = ?`,
		int64(c.GuildID), int64(c.TargetID), string(c.Action)).Scan(&c.Number); err != nil {
		return c, err
	}
	var duration sql.NullInt64
	if c.Duration > 0 {
		duration = sql.NullInt64{Int64: int64(c.Duration / time.Second), Valid: true}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO cases
		(guild_id, target_id, action, number, moderator_id, reason, duration_seconds, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		int64(c.GuildID), int64(c.TargetID), string(c.Action), c.Number, int64(c.ModeratorID), c.Reason, duration, c.CreatedAt.Unix())
	if err != nil {
		return c, err
	}
	if c.ID, err = res.LastInsertId(); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

const caseColumns = `id, guild_id, target_id, action, number, moderator_id, reason, duration_seconds, created_at`

func scanCase(row interface{ Scan(...any) error }) (Case, error) {
	var (
		c                  Case
		guild, target, mod int64
		action             string
		duration           sql.NullInt64
		created            int64
	)
	if err := row.Scan(&c.ID, &guild, &target, &action, &c.Number, &mod, &c.Reason, &duration, &created); err != nil {
		return c, err
	}
	c.GuildID, c.TargetID, c.ModeratorID = snowflake.ID(guild), snowflake.ID(target), snowflake.ID(mod)
	c.Action = Action(action)
	if duration.Valid {
		c.Duration = time.Duration(duration.Int64) * time.Second
	}
	c.CreatedAt = time.Unix(created, 0)
	return c, nil
}

// Get returns one case of a member.
func (s *Cases) Get(ctx context.Context, guildID, userID snowflake.ID, action Action, number int) (Case, error) {
	c, err := scanCase(s.db.QueryRowContext(ctx, `SELECT `+caseColumns+` FROM cases
		WHERE guild_id = ? AND target_id = ? AND action = ? AND number = ?`,
		int64(guildID), int64(userID), string(action), number))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrCaseNotFound
	}
	return c, err
}

// ForUser returns every case of a member, grouped by type, each group oldest first.
func (s *Cases) ForUser(ctx context.Context, guildID, userID snowflake.ID) (map[Action][]Case, int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+caseColumns+` FROM cases
		WHERE guild_id = ? AND target_id = ? ORDER BY action, number`, int64(guildID), int64(userID))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := map[Action][]Case{}
	total := 0
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, 0, err
		}
		out[c.Action] = append(out[c.Action], c)
		total++
	}
	return out, total, rows.Err()
}

// Delete removes one case and closes up the numbers of the member's later cases of that type.
func (s *Cases) Delete(ctx context.Context, guildID, userID snowflake.ID, action Action, number int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.ExecContext(ctx, `DELETE FROM cases WHERE guild_id = ? AND target_id = ? AND action = ? AND number = ?`,
		int64(guildID), int64(userID), string(action), number)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCaseNotFound
	}
	if err = renumber(ctx, tx, guildID, userID, action); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteUser removes all cases of a member and returns how many there were.
func (s *Cases) DeleteUser(ctx context.Context, guildID, userID snowflake.ID) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM cases WHERE guild_id = ? AND target_id = ?`, int64(guildID), int64(userID))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// CountGuild returns how many cases a server has.
func (s *Cases) CountGuild(ctx context.Context, guildID snowflake.ID) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cases WHERE guild_id = ?`, int64(guildID)).Scan(&n)
	return n, err
}

// DeleteGuild removes every case of a server and returns how many there were.
func (s *Cases) DeleteGuild(ctx context.Context, guildID snowflake.ID) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM cases WHERE guild_id = ?`, int64(guildID))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// DeleteExpired removes cases older than each server's expiry and renumbers what is left.
// It returns how many cases were deleted.
func (s *Cases) DeleteExpired(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	const expired = `SELECT c.id FROM cases c LEFT JOIN guild_settings g ON g.guild_id = c.guild_id
		WHERE COALESCE(g.case_expiry_days, ?) > 0
		  AND c.created_at < ? - COALESCE(g.case_expiry_days, ?) * 86400`
	now := s.now().Unix()

	type group struct {
		guild, user snowflake.ID
		action      Action
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT guild_id, target_id, action FROM cases WHERE id IN (`+expired+`)`,
		DefaultExpiryDays, now, DefaultExpiryDays)
	if err != nil {
		return 0, err
	}
	var groups []group
	for rows.Next() {
		var g, u int64
		var a string
		if err = rows.Scan(&g, &u, &a); err != nil {
			rows.Close()
			return 0, err
		}
		groups = append(groups, group{snowflake.ID(g), snowflake.ID(u), Action(a)})
	}
	rows.Close()
	if len(groups) == 0 {
		return 0, nil
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM cases WHERE id IN (`+expired+`)`, DefaultExpiryDays, now, DefaultExpiryDays)
	if err != nil {
		return 0, err
	}
	for _, g := range groups {
		if err = renumber(ctx, tx, g.guild, g.user, g.action); err != nil {
			return 0, err
		}
	}
	n, _ := res.RowsAffected()
	return int(n), tx.Commit()
}

// renumber makes a member's cases of one type count 1, 2, 3… again, oldest first.
func renumber(ctx context.Context, tx *sql.Tx, guildID, userID snowflake.ID, action Action) error {
	// Two steps, so the unique (…, number) index never sees a duplicate in between.
	if _, err := tx.ExecContext(ctx, `UPDATE cases SET number = -number
		WHERE guild_id = ? AND target_id = ? AND action = ?`, int64(guildID), int64(userID), string(action)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE cases SET number = (
			SELECT COUNT(*) FROM cases older
			WHERE older.guild_id = cases.guild_id AND older.target_id = cases.target_id AND older.action = cases.action
			  AND (older.created_at < cases.created_at OR (older.created_at = cases.created_at AND older.id <= cases.id))
		)
		WHERE guild_id = ? AND target_id = ? AND action = ?`, int64(guildID), int64(userID), string(action))
	return err
}

// ---------------------------------------------------------------- temporary bans

// Tempban is a ban waiting to be lifted.
type Tempban struct {
	GuildID   snowflake.ID
	UserID    snowflake.ID
	ExpiresAt time.Time
}

// AddTempban schedules a ban to be lifted.
func (s *Cases) AddTempban(ctx context.Context, guildID, userID snowflake.ID, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tempbans (guild_id, user_id, expires_at) VALUES (?, ?, ?)
		ON CONFLICT (guild_id, user_id) DO UPDATE SET expires_at = excluded.expires_at`,
		int64(guildID), int64(userID), expiresAt.Unix())
	return err
}

// RemoveTempban cancels a scheduled unban (after a manual unban or a permanent ban).
func (s *Cases) RemoveTempban(ctx context.Context, guildID, userID snowflake.ID) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tempbans WHERE guild_id = ? AND user_id = ?`, int64(guildID), int64(userID))
	return err
}

// DueTempbans returns the bans whose time is up.
func (s *Cases) DueTempbans(ctx context.Context) ([]Tempban, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT guild_id, user_id, expires_at FROM tempbans
		WHERE expires_at <= ? ORDER BY expires_at LIMIT 50`, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tempban
	for rows.Next() {
		var g, u, exp int64
		if err = rows.Scan(&g, &u, &exp); err != nil {
			return nil, err
		}
		out = append(out, Tempban{snowflake.ID(g), snowflake.ID(u), time.Unix(exp, 0)})
	}
	return out, rows.Err()
}
