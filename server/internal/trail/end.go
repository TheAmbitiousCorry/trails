package trail

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"path"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/search"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// OpenGapRow is one unresolved gap as session_end lists it.
type OpenGapRow struct {
	ID    int64
	Query string
}

// EndCounts is what the task that was closed did, and its number in the session.
type EndCounts struct {
	Task                    int
	Reads, Writes, Confirms int
}

// OpenGaps lists the unresolved gaps of the session's current task, oldest first, with those of earlier tasks that never passed their check (see CheckFloor).
func OpenGaps(ctx context.Context, db *sql.DB, sessionID string) ([]OpenGapRow, error) {
	floor, err := CheckFloor(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(query, paths_json, '') FROM gaps WHERE session_id = ? AND state = 'open' AND COALESCE(task_id, 0) > ? ORDER BY id`, sessionID, floor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpenGapRow
	for rows.Next() {
		var g OpenGapRow
		if err := rows.Scan(&g.ID, &g.Query); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

type writtenEntry struct {
	id, readWhen string
}

// writtenThisSession lists the live entries the session wrote a version of, in entry id order.
func writtenThisSession(ctx context.Context, db *sql.DB, sessionID string) ([]writtenEntry, error) {
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.read_when FROM entries e
		WHERE e.tier != 'dormant' AND e.superseded_by IS NULL
			AND EXISTS (SELECT 1 FROM versions v WHERE v.entry_id = e.id AND v.actor = ?)
		ORDER BY e.id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []writtenEntry
	for rows.Next() {
		var w writtenEntry
		if err := rows.Scan(&w.id, &w.readWhen); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// fillCandidates are the written entries whose read_when shares a content term with the gap query. They are suggestions; nothing closes the gap.
func fillCandidates(query string, written []writtenEntry) []string {
	terms := map[string]bool{}
	for _, t := range search.ContentTerms(query) {
		terms[t] = true
	}
	var ids []string
	for _, w := range written {
		for _, t := range search.ContentTerms(w.readWhen) {
			if terms[t] {
				ids = append(ids, w.id)
				break
			}
		}
	}
	return ids
}

// EditedEntry is a live entry anchored to a file the session edited and has since neither written nor confirmed.
type EditedEntry struct {
	ID, Path string
}

// UnconfirmedEdits lists the edited and unresolved entries of the session's current task, and of earlier tasks that never passed their check, that the Viewer in ctx is shown, in entry id order. An entry is unresolved when the latest ok edit event on a path it anchors is newer than the latest ok write, scores or confirm event that targets it.
func UnconfirmedEdits(ctx context.Context, db *sql.DB, scope anchor.Scope, sessionID string) ([]EditedEntry, error) {
	floor, err := CheckFloor(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT e.id, a.type, a.path_or_url, ed.id, ed.target,
			COALESCE((SELECT MAX(r.id) FROM events r WHERE r.session_id = ed.session_id AND r.target = e.id AND r.result = 'ok' AND r.tool IN ('write', 'write_scores', 'confirm')), 0)
		FROM events ed, anchors a JOIN entries e ON e.id = a.entry_id
		WHERE ed.session_id = ? AND ed.tool = 'edit' AND ed.result = 'ok' AND COALESCE(ed.task_id, 0) > ?
			AND a.type IN ('file', 'range', 'dir') AND e.tier != 'dormant' AND e.superseded_by IS NULL
		ORDER BY e.id, ed.id`, sessionID, floor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	latest := map[string]struct {
		edit int64
		path string
	}{}
	resolved := map[string]int64{}
	var order []string
	viewer := view.From(ctx)
	for rows.Next() {
		var id, typ, ap, target string
		var editID, resolvedID int64
		if err := rows.Scan(&id, &typ, &ap, &editID, &target, &resolvedID); err != nil {
			return nil, err
		}
		if !viewer.Sees(id) {
			continue
		}
		ap = strings.TrimSuffix(path.Clean(ap), "/")
		if !scope.Covers(anchor.Live{Type: typ, Path: ap}, target) {
			continue
		}
		resolved[id] = resolvedID
		if cur, seen := latest[id]; !seen {
			order = append(order, id)
		} else if cur.edit > editID {
			continue
		}
		latest[id] = struct {
			edit int64
			path string
		}{editID, target}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []EditedEntry
	for _, id := range order {
		if latest[id].edit > resolved[id] {
			out = append(out, EditedEntry{id, latest[id].path})
		}
	}
	return out, nil
}

// UnconfirmedEditsOf is UnconfirmedEdits for a project whose live entries are not in the database: live is their file, range and dir anchors, read from the checkout's files by the caller.
func UnconfirmedEditsOf(ctx context.Context, db *sql.DB, scope anchor.Scope, sessionID string, live []anchor.Live) ([]EditedEntry, error) {
	floor, err := CheckFloor(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, target FROM events WHERE session_id = ? AND tool = 'edit' AND result = 'ok' AND COALESCE(task_id, 0) > ? ORDER BY id`, sessionID, floor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type edit struct {
		id     int64
		target string
	}
	latest := map[string]edit{}
	for rows.Next() {
		var e edit
		if err := rows.Scan(&e.id, &e.target); err != nil {
			return nil, err
		}
		for _, l := range live {
			if scope.Covers(anchor.Live{Type: l.Type, Path: l.Path}, e.target) {
				latest[l.EntryID] = e
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []EditedEntry
	for id, e := range latest {
		var resolved int64
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM events WHERE session_id = ? AND target = ? AND result = 'ok' AND tool IN ('write', 'write_scores', 'confirm')`, sessionID, id).Scan(&resolved); err != nil {
			return nil, err
		}
		if e.id > resolved {
			out = append(out, EditedEntry{id, e.target})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// EndTask closes the session's current task for the agent, or refuses with its open gaps and edited entries listed. It never closes the session. A task already closed is reported, not changed.
func EndTask(ctx context.Context, db *sql.DB, scope anchor.Scope, sessionID string) (EndCounts, error) {
	return EndTaskWith(ctx, db, sessionID, func() ([]EditedEntry, error) { return UnconfirmedEdits(ctx, db, scope, sessionID) })
}

// EndTaskWith is EndTask with the edited entries read by the caller: a project whose map is .trail/ files finds them there, since its database holds no live entries.
func EndTaskWith(ctx context.Context, db *sql.DB, sessionID string, unconfirmed func() ([]EditedEntry, error)) (EndCounts, error) {
	gaps, err := OpenGaps(ctx, db, sessionID)
	if err != nil {
		return EndCounts{}, err
	}
	if len(gaps) > 0 {
		written, err := writtenThisSession(ctx, db, sessionID)
		if err != nil {
			return EndCounts{}, err
		}
		parts := make([]string, len(gaps))
		for i, g := range gaps {
			parts[i] = fmt.Sprintf("gap %d: %q", g.ID, g.Query)
			if ids := fillCandidates(g.Query, written); len(ids) > 0 {
				parts[i] += "; fill candidates: " + strings.Join(ids, ", ")
			}
		}
		return EndCounts{}, &Refusal{Rule: "gaps_open", Fix: "resolve each with resolve_gap (gap_id as an integer, action fill, merge or dismiss; entry_id for fill or merge, reason for dismiss), then call session_end again. " + strings.Join(parts, "; ")}
	}
	edits, err := unconfirmed()
	if err != nil {
		return EndCounts{}, err
	}
	if len(edits) > 0 {
		parts := make([]string, len(edits))
		for i, e := range edits {
			parts[i] = fmt.Sprintf("%s (%s)", e.ID, e.Path)
		}
		return EndCounts{}, &Refusal{Rule: "unconfirmed_edits", Fix: "re-read each entry, then write it with the change or confirm it unchanged, and call session_end again. " + strings.Join(parts, "; ")}
	}
	return CloseTask(ctx, db, sessionID, "agent")
}

// CloseTask ends the session's current task without the gap and edit checks, and returns its counts. EndTask calls it once the checks pass; a session in a checkout that cannot write calls it directly, since only a write could settle what the checks ask for, and the stop hook calls it with by "forced". The task is settled either way: the next one does not inherit what is open. The session stays open.
func CloseTask(ctx context.Context, db *sql.DB, sessionID, by string) (EndCounts, error) {
	cur, err := CurrentTask(ctx, db, sessionID)
	if err != nil {
		return EndCounts{}, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE tasks SET ended_at = COALESCE(ended_at, ?), ended_by = COALESCE(ended_by, ?), settled = 1 WHERE id = ?`, store.Now(), by, cur); err != nil {
		return EndCounts{}, err
	}
	var c EndCounts
	// A write refused as verified that left the linked copy of a verified entry has the words it wrote in shown_json (text:<hash>); a refusal that wrote nothing has none.
	err = db.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM tasks WHERE id = ?), 0),
		COALESCE(SUM(tool = 'read' AND result = 'ok'), 0),
		COALESCE(SUM(tool = 'write' AND (result = 'ok' OR result = 'refused:verified' AND instr(COALESCE(shown_json, ''), '"text:') > 0)), 0),
		COALESCE(SUM(tool = 'confirm' AND result = 'ok'), 0)
		FROM events WHERE session_id = ? AND task_id = ?`, cur, sessionID, cur).Scan(&c.Task, &c.Reads, &c.Writes, &c.Confirms)
	return c, err
}
