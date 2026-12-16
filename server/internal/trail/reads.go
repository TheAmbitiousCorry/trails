package trail

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/search"
)

// keyLayout is a time with nine fraction digits: strings of it compare as times, which the RFC 3339 text the sender wrote does not (".1Z" sorts after ".123Z").
const keyLayout = "2006-01-02T15:04:05.000000000"

// TimeKey is the comparable form of a sender's time; "" when it does not parse.
func TimeKey(at string) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return ""
	}
	return t.UTC().Format(keyLayout)
}

// AtKey is the SQL that gives the column the same form as TimeKey.
func AtKey(col string) string {
	frac := "rtrim(substr(" + col + ", 20), 'Z')"
	return "(substr(" + col + ", 1, 19) || substr(CASE WHEN " + frac + " = '' THEN '.' ELSE " + frac + " END || '000000000', 1, 10))"
}

// ReadFloor is the time from which a session's reads count, as a TimeKey, "" when all of them do. Reads before the session's latest mark are history only; and a session whose runtime does not report a compaction has a read lifetime (read_lifetime_hours, 0 turns it off), after which a read no longer counts.
func ReadFloor(ctx context.Context, db *sql.DB, sessionID string) (string, error) {
	var mark sql.NullString
	var reports bool
	err := db.QueryRowContext(ctx, `SELECT (SELECT at FROM marks WHERE session_id = sessions.id ORDER BY `+AtKey("at")+` DESC LIMIT 1), reports_compaction FROM sessions WHERE id = ?`, sessionID).Scan(&mark, &reports)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	floor := TimeKey(mark.String)
	if !reports {
		hours, err := search.Setting(ctx, db, "read_lifetime_hours")
		if err != nil {
			return "", err
		}
		if hours > 0 {
			if k := time.Now().UTC().Add(-time.Duration(hours * float64(time.Hour))).Format(keyLayout); k > floor {
				floor = k
			}
		}
	}
	return floor, nil
}

// readsAfter is the SQL condition on an events column set that keeps what happened after the floor.
func readsAfter(floor string) (string, []any) {
	if floor == "" {
		return "", nil
	}
	return " AND " + AtKey("at") + " > ?", []any{floor}
}

// RecordMark notes that the runtime compacted or cleared the agent's context at the time its hook sent. A mark within five seconds of the last one is the same compaction told twice (two hooks fire for one). A compaction report also tells that this runtime reports them; a clear tells nothing of the kind, so a runtime that reports only clears keeps its read lifetime.
func RecordMark(ctx context.Context, db *sql.DB, sessionID, at, kind string) error {
	key := TimeKey(at)
	if key == "" {
		return fmt.Errorf("mark time %q is not RFC 3339", at)
	}
	rows, err := db.QueryContext(ctx, `SELECT at FROM marks WHERE session_id = ?`, sessionID)
	if err != nil {
		return err
	}
	var near bool
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			rows.Close()
			return err
		}
		a, _ := time.Parse(time.RFC3339Nano, at)
		b, _ := time.Parse(time.RFC3339Nano, other)
		if d := a.Sub(b); d < 5*time.Second && d > -5*time.Second {
			near = true
		}
	}
	rows.Close()
	if near {
		return nil
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO marks (session_id, at, kind) VALUES (?, ?, ?)`, sessionID, at, kind); err != nil {
		return err
	}
	if kind != "compact" {
		return nil
	}
	_, err = db.ExecContext(ctx, `UPDATE sessions SET reports_compaction = 1 WHERE id = ?`, sessionID)
	return err
}

// recapMax is how many of the entries an agent had read a recap names.
const recapMax = 30

// TakeRecap is what an agent is told after its context was compacted or cleared, once per mark: its current task and the titles and ids of what it had read before the mark, newest first, at most recapMax with a count of the rest, never the texts. It is "" when no mark waits. Taking it marks it sent. A checkout whose map is its own files passes titlesOf, which names the targets (at most recapMax, newest first) from the files as they are now; its answer replaces the database's, which may be old or have no row, and a target it does not name shows as a bare id.
func TakeRecap(ctx context.Context, db *sql.DB, sessionID string, titlesOf func(targets []string) map[string]string) (string, error) {
	var markID int64
	var markAt string
	err := db.QueryRowContext(ctx, `SELECT id, at FROM marks WHERE session_id = ? AND recap_sent = 0 ORDER BY `+AtKey("at")+` DESC LIMIT 1`, sessionID).Scan(&markID, &markAt)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var task string
	var seq int
	if err := db.QueryRowContext(ctx, `SELECT task, seq FROM tasks WHERE session_id = ? ORDER BY id DESC LIMIT 1`, sessionID).Scan(&task, &seq); err != nil && err != sql.ErrNoRows {
		return "", err
	}
	rows, err := db.QueryContext(ctx, `SELECT r.target, COALESCE(e.title, '') FROM events r LEFT JOIN entries e ON e.id = r.target
		WHERE r.session_id = ? AND r.tool = 'read' AND r.result = 'ok' AND `+AtKey("r.at")+` <= ?
		GROUP BY r.target ORDER BY MAX(r.id) DESC`, sessionID, TimeKey(markAt))
	if err != nil {
		return "", err
	}
	var ids, titles []string
	total := 0
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			rows.Close()
			return "", err
		}
		total++
		if total <= recapMax {
			ids, titles = append(ids, id), append(titles, title)
		}
	}
	rows.Close()
	if titlesOf != nil {
		byID := titlesOf(ids)
		for i, id := range ids {
			titles[i] = byID[id]
		}
	}
	named := make([]string, len(ids))
	for i, id := range ids {
		named[i] = id
		if titles[i] != "" {
			named[i] = id + " (" + titles[i] + ")"
		}
	}
	text := fmt.Sprintf("Trails: your context was compacted or cleared. Your session is %s and your current task is %d: %q.", sessionID, seq, task)
	if total == 0 {
		text += " You had read nothing yet."
	} else {
		text += " You had read, newest first: " + strings.Join(named, ", ")
		if total > recapMax {
			text += fmt.Sprintf(", and %d more", total-recapMax)
		}
		text += ". Those reads no longer count: read again what you need, a read serves its prerequisites again and confirm needs a read after this point. Their texts are not repeated here."
	}
	_, err = db.ExecContext(ctx, `UPDATE marks SET recap_sent = 1 WHERE session_id = ? AND id <= ?`, sessionID, markID)
	return text, err
}

