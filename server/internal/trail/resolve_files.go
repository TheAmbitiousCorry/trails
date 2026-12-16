package trail

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/search"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// GapFiles is a checkout whose entries are .trail/ files, as resolve_gap needs it.
type GapFiles interface {
	Exists(ctx context.Context, id string) (bool, error)
	Covers(ctx context.Context, id, query string) (bool, error)
	AddAlias(ctx context.Context, id, alias string) error
}

// ResolveGapFiles is ResolveGap for a checkout on files: the gap is in the database, the entry in the files. Fill needs an entry this session wrote (an accepted write event, since files keep no versions table), merge adds the gap's query as an alias in the entry's file, and another session's gap needs an entry that covers its query, within gap_close_cap. Dismiss touches no entry and is ResolveGap's.
func ResolveGapFiles(ctx context.Context, db *sql.DB, sessionID string, r Resolution, f GapFiles) error {
	if r.Action != "fill" && r.Action != "merge" {
		return ResolveGap(ctx, db, sessionID, r)
	}
	var state, opener string
	var query sql.NullString
	err := db.QueryRowContext(ctx, `SELECT state, query, session_id FROM gaps WHERE id = ?`, r.GapID).Scan(&state, &query, &opener)
	if errors.Is(err, sql.ErrNoRows) {
		return &Refusal{Rule: "unknown_gap", Fix: "gap ids come from the session_end refusal or from coverage; fill or merge another session's gap, dismiss only your own"}
	}
	if err != nil {
		return err
	}
	if state != "open" {
		return &Refusal{Rule: "gap_closed", Fix: "this gap is already resolved"}
	}
	target := strings.TrimSpace(r.TargetID)
	ok, err := f.Exists(ctx, target)
	if err != nil {
		return err
	}
	if !ok {
		return &Refusal{Rule: "unknown_entry", Fix: "fill or merge needs entry_id: the id of an existing entry that answers the query"}
	}
	if opener != sessionID {
		covers, err := f.Covers(ctx, target, query.String)
		if err != nil {
			return err
		}
		if !covers {
			return &Refusal{Rule: "gap_mismatch", Fix: "this gap belongs to another session and the entry does not cover its query: its title, read_when and body must hold at least search_threshold of the query's content terms; pick an entry that answers it, or write one"}
		}
		limit, err := search.Setting(ctx, db, "gap_close_cap")
		if err != nil {
			return err
		}
		cur, err := CurrentTask(ctx, db, sessionID)
		if err != nil {
			return err
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gaps WHERE resolved_by = ? AND session_id != ? AND resolved_task_id = ?`, sessionID, sessionID, cur).Scan(&n); err != nil {
			return err
		}
		if float64(n) >= limit {
			return &Refusal{Rule: "gap_close_cap", Fix: "this task has closed as many of other sessions' gaps as it may; leave the rest for the next session"}
		}
	}
	if r.Action == "fill" {
		var wrote int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ? AND tool = 'write' AND target = ? AND result = 'ok'`, sessionID, target).Scan(&wrote); err != nil {
			return err
		}
		if wrote == 0 {
			return &Refusal{Rule: "fill_target", Fix: "fill needs entry_id: an entry this session wrote; write the entry first, then resolve the gap with its id"}
		}
	} else if err := f.AddAlias(ctx, target, query.String); err != nil {
		return err
	}
	cur, err := CurrentTask(ctx, db, sessionID)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE gaps SET state = 'resolved', resolution = ?, target_id = NULLIF(?,''), reason = NULL, resolved_at = ?, resolved_by = ?, resolved_task_id = ? WHERE id = ?`,
		r.Action, target, store.Now(), sessionID, cur, r.GapID)
	return err
}
