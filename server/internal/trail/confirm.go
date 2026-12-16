package trail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// unreadFix names the only read that counts: a shell `trails read` clears the hooks' read gate but records no words, so it cannot back a confirmation.
const unreadFix = "read it in this session with the MCP read tool at depth full (a trails read at the shell does not count for confirm), check it against its anchors, then confirm"

// agentPromotion is how many distinct agents must confirm a provisional entry to verify it; sessions sharing a runtime id are one agent (see Peers).
const agentPromotion = 2

// ConfirmResult is the entry's tier after a confirm and how many distinct agent sessions have confirmed it.
type ConfirmResult struct {
	Tier      string
	Confirmed int
}

// Confirm records the session's confirmation of an entry and promotes it to verified once two distinct sessions have confirmed.
// The caller must have read the entry at full in this session and must not be the session that wrote it.
// A confirm attests the body against the files as they are now, so it re-anchors the entry first: a stale entry whose anchors resolve again is restored before the confirmation counts, and an entry with an anchor that does not resolve is refused with rule stale.
func Confirm(ctx context.Context, db *sql.DB, c anchor.Checker, sessionID, entryID string) (ConfirmResult, error) {
	var tier string
	var author sql.NullString
	err := db.QueryRowContext(ctx, `SELECT tier, (SELECT actor FROM versions WHERE entry_id = entries.id ORDER BY id LIMIT 1) FROM entries WHERE id = ?`, entryID).Scan(&tier, &author)
	if errors.Is(err, sql.ErrNoRows) {
		return ConfirmResult{}, &Refusal{Rule: "unknown_entry", Fix: "entry ids come from a sign or a read; check the id"}
	}
	if err != nil {
		return ConfirmResult{}, err
	}
	peers, err := Peers(ctx, db, sessionID)
	if err != nil {
		return ConfirmResult{}, err
	}
	if slices.Contains(peers, author.String) {
		return ConfirmResult{}, &Refusal{Rule: "self", Fix: "a session cannot confirm an entry it wrote; leave it for another session or a human"}
	}
	seen, err := ReadAtFull(ctx, db, sessionID, entryID)
	if err != nil {
		return ConfirmResult{}, err
	}
	if !seen {
		return ConfirmResult{}, &Refusal{Rule: "unread", Fix: unreadFix}
	}
	if err := reanchor(ctx, db, c, entryID); err != nil {
		return ConfirmResult{}, err
	}
	if tier, err = currentTier(ctx, db, entryID); err != nil {
		return ConfirmResult{}, err
	}
	// The recorder marks this call's own event 'pending' until the handler returns, so the caller is added by hand. Sessions of one runtime count as one agent.
	var n int
	err = db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM (
			SELECT `+agentOf+` FROM events WHERE tool = 'confirm' AND target = ? AND result = 'ok' AND session_id != 'user'
			UNION SELECT `+agentOf+`)`, "events.session_id", "events.session_id", "?", "?"), entryID, sessionID, sessionID).Scan(&n)
	if err != nil {
		return ConfirmResult{}, err
	}
	if tier == "provisional" && n >= agentPromotion {
		if _, err := db.ExecContext(ctx, `UPDATE entries SET tier = 'verified', promoted_by = 'agents', updated_at = ? WHERE id = ? AND tier = 'provisional'`, store.Now(), entryID); err != nil {
			return ConfirmResult{}, err
		}
		tier = "verified"
	}
	return ConfirmResult{Tier: tier, Confirmed: n}, nil
}

// ConfirmHuman is the browser's confirm: a human promotes a provisional entry alone, after the same re-anchoring as Confirm. The click vouches for the words the page showed, so version, the WordsVersion the page carried, must still be the entry's: another version is words_changed and an empty one bad_approval, and nothing changes. The comparison is made before the anchors are re-checked and again in the statement that promotes, so a write between the two cannot be promoted.
func ConfirmHuman(ctx context.Context, db *sql.DB, c anchor.Checker, entryID, version string) (string, error) {
	var tier string
	err := db.QueryRowContext(ctx, `SELECT tier FROM entries WHERE id = ?`, entryID).Scan(&tier)
	if errors.Is(err, sql.ErrNoRows) {
		return "", &Refusal{Rule: "unknown_entry", Fix: "entry ids come from a sign or a read; check the id"}
	}
	if err != nil {
		return "", err
	}
	if version == "" {
		return "", &Refusal{Rule: "bad_approval", Fix: "an approval names the version of the words the person read; reload the page and approve again"}
	}
	changed := &Refusal{Rule: "words_changed", Fix: entryID + " changed since this page was opened; read the current words, then approve them if they are right"}
	if WordsVersion(ctx, db, entryID) != version {
		return "", changed
	}
	if err := reanchor(ctx, db, c, entryID); err != nil {
		return "", err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if WordsVersion(ctx, tx, entryID) != version {
		return "", changed
	}
	if err := tx.QueryRowContext(ctx, `SELECT tier FROM entries WHERE id = ?`, entryID).Scan(&tier); err != nil {
		return "", err
	}
	if tier == "provisional" {
		// the version is part of the statement's condition, so a write that lands between the check above and this update is not promoted
		n, perr := strconv.ParseInt(strings.TrimPrefix(version, "v"), 10, 64)
		if perr != nil {
			return "", changed
		}
		res, err := tx.ExecContext(ctx, `UPDATE entries SET tier = 'verified', promoted_by = 'user', updated_at = ? WHERE id = ? AND tier = 'provisional' AND COALESCE((SELECT MAX(id) FROM versions WHERE entry_id = ?), 0) = ?`,
			store.Now(), entryID, entryID, n)
		if err != nil {
			return "", err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return "", changed
		}
		tier = "verified"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, result) VALUES ('user', ?, 'confirm', ?, 'ok')`, store.Now(), entryID); err != nil {
		return "", err
	}
	return tier, tx.Commit()
}

// reanchor re-resolves the entry's anchors and refuses with rule stale, naming each one, when any does not resolve.
func reanchor(ctx context.Context, db *sql.DB, c anchor.Checker, entryID string) error {
	failed, err := anchor.Reattach(ctx, db, c, entryID)
	if err != nil || len(failed) == 0 {
		return err
	}
	labels := make([]string, len(failed))
	for i, a := range failed {
		labels[i] = a.Label()
	}
	return &Refusal{Rule: "stale", Fix: "these anchors do not resolve: " + strings.Join(labels, "; ") + "; restore the source or correct the anchors with write, then confirm"}
}

func currentTier(ctx context.Context, db *sql.DB, entryID string) (string, error) {
	var tier string
	err := db.QueryRowContext(ctx, `SELECT tier FROM entries WHERE id = ?`, entryID).Scan(&tier)
	return tier, err
}

// WordsVersion is the version of an entry's words a page carries and ConfirmHuman compares: the id of its newest version, which every change to its title, read_when, body or anchors adds and nothing else does. v0 is an entry with no version yet, such as the one a new project starts with.
func WordsVersion(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, entryID string) string {
	var id sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MAX(id) FROM versions WHERE entry_id = ?`, entryID).Scan(&id); err != nil {
		return ""
	}
	return "v" + strconv.FormatInt(id.Int64, 10)
}
