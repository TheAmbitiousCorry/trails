// Package export writes an old project database out as files under .trail/ and proves, by reading the files back, that nothing it keeps was lost.
//
// This file is the reader. It uses raw SQL and its own driver handle, not internal/store, because it has to read databases written by every earlier schema, staged columns included, long after the staged machinery is gone from the server.
package export

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// Anchor is one anchors row.
type Anchor struct {
	Type        string
	Path        string // path_or_url
	Start, End  int
	Hash        string
	FetchedAt   string
	LastChecked string
	OK          bool
	Extra       string
	FileHash    string // the hash as a file carries it, with its kind (sha256:, tracked:, walk:); set by fileHashes before anything is built
}

// Link is one links row.
type Link struct {
	From, To, Relation string
}

// Session is an agent session that confirmed an entry, with the time of its first confirmation.
type Session struct {
	ID, At string
}

// Version is one versions row.
type Version struct {
	Body, Title, ReadWhen, AnchorsJSON, Actor, At string
}

// Entry is one entries row with everything that hangs off it.
type Entry struct {
	ID, Sign, Kind, Title, ReadWhen string
	BodyJSON                        string
	BodySchema                      int
	Tags                            []string
	Tier, TierBeforeStale           string
	PromotedBy, SupersededBy        string
	DistinctReason                  string
	DecidedBy, DecidedAt            string
	CreatedAt, UpdatedAt            string

	StagedBranch, StagesOver, StagedBase string

	Aliases  []string
	Anchors  []Anchor
	Versions []Version

	AgentConfirms []Session // distinct agent sessions with an ok confirm, earliest first
	UserConfirmAt string    // time of the latest human confirm, or ""
}

// Sign is one signs row.
type Sign struct {
	ID, Parent, Title string
	Position          int
}

// Tag is one tags row.
type Tag struct {
	ID, Description string
	Defined         bool
}

// Source is everything the export reads from one database.
type Source struct {
	Schema  int
	Entries []Entry
	Links   []Link
	Signs   []Sign
	Tags    []Tag

	// Counts of what the files will not hold, by name.
	Counts map[string]int
}

// openReadOnly opens the database without ever writing to its file.
func openReadOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

type schema struct {
	db   *sql.DB
	cols map[string]map[string]bool
}

func loadSchema(ctx context.Context, db *sql.DB) (*schema, error) {
	s := &schema{db: db, cols: map[string]map[string]bool{}}
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return nil, err
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		tables = append(tables, n)
	}
	rows.Close()
	for _, t := range tables {
		r, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, t)
		if err != nil {
			return nil, err
		}
		m := map[string]bool{}
		for r.Next() {
			var n string
			if err := r.Scan(&n); err != nil {
				r.Close()
				return nil, err
			}
			m[n] = true
		}
		r.Close()
		s.cols[t] = m
	}
	return s, nil
}

func (s *schema) has(table string) bool { return s.cols[table] != nil }

// col is the column name when the table has it, else the SQL literal fallback, so one query reads every schema version.
func (s *schema) col(table, name, fallback string) string {
	if s.cols[table][name] {
		return "COALESCE(" + name + ", " + fallback + ")"
	}
	return fallback
}

// Read loads the database at path. It never writes to it.
func Read(ctx context.Context, path string) (*Source, error) {
	db, err := openReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return readFrom(ctx, db)
}

func readFrom(ctx context.Context, db *sql.DB) (*Source, error) {
	sc, err := loadSchema(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("read the database: %w", err)
	}
	if !sc.has("entries") || !sc.has("signs") {
		return nil, errors.New("this is not a Trails database: it has no entries or signs table")
	}
	src := &Source{Counts: map[string]int{}}
	if sc.has("schema_version") {
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&src.Schema)
	}
	if latest, err := store.LatestSchema(); err != nil {
		return nil, err
	} else if src.Schema > latest {
		return nil, fmt.Errorf("the database is at schema %d, newer than this binary (%d): it may keep columns where this reader does not look, so nothing is exported", src.Schema, latest)
	}

	q := `SELECT id, sign_id, kind, title, read_when, body_json, body_schema, tags_json, tier, ` +
		sc.col("entries", "tier_before_stale", "''") + `, ` + sc.col("entries", "promoted_by", "''") + `, ` + sc.col("entries", "superseded_by", "''") + `, ` +
		sc.col("entries", "distinct_reason", "''") + `, ` + sc.col("entries", "decided_by", "''") + `, ` + sc.col("entries", "decided_at", "''") + `, created_at, updated_at, ` +
		sc.col("entries", "staged_branch", "''") + `, ` + sc.col("entries", "stages_over", "''") + `, ` + sc.col("entries", "staged_base_name", "''") +
		` FROM entries ORDER BY id`
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read entries: %w", err)
	}
	byID := map[string]*Entry{}
	for rows.Next() {
		var e Entry
		var tags string
		if err := rows.Scan(&e.ID, &e.Sign, &e.Kind, &e.Title, &e.ReadWhen, &e.BodyJSON, &e.BodySchema, &tags, &e.Tier, &e.TierBeforeStale, &e.PromotedBy, &e.SupersededBy,
			&e.DistinctReason, &e.DecidedBy, &e.DecidedAt, &e.CreatedAt, &e.UpdatedAt, &e.StagedBranch, &e.StagesOver, &e.StagedBase); err != nil {
			rows.Close()
			return nil, err
		}
		if tags != "" {
			if err := json.Unmarshal([]byte(tags), &e.Tags); err != nil {
				rows.Close()
				return nil, fmt.Errorf("entry %s: tags_json is not a list: %w", e.ID, err)
			}
		}
		src.Entries = append(src.Entries, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range src.Entries {
		byID[src.Entries[i].ID] = &src.Entries[i]
	}

	if sc.has("entry_aliases") {
		if err := each(ctx, db, `SELECT entry_id, read_when FROM entry_aliases ORDER BY rowid`, func(r *sql.Rows) error {
			var id, rw string
			if err := r.Scan(&id, &rw); err != nil {
				return err
			}
			if e := byID[id]; e != nil {
				e.Aliases = append(e.Aliases, rw)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read aliases: %w", err)
		}
	}
	if sc.has("anchors") {
		q := `SELECT entry_id, type, COALESCE(path_or_url, ''), COALESCE(range_start, 0), COALESCE(range_end, 0), COALESCE(hash, ''), COALESCE(fetched_at, ''), ` +
			sc.col("anchors", "last_checked_at", "''") + `, ok, ` + sc.col("anchors", "extra", "''") + ` FROM anchors ORDER BY id`
		if err := each(ctx, db, q, func(r *sql.Rows) error {
			var id string
			var a Anchor
			var ok int
			if err := r.Scan(&id, &a.Type, &a.Path, &a.Start, &a.End, &a.Hash, &a.FetchedAt, &a.LastChecked, &ok, &a.Extra); err != nil {
				return err
			}
			a.OK = ok != 0
			if e := byID[id]; e != nil {
				e.Anchors = append(e.Anchors, a)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read anchors: %w", err)
		}
	}
	if sc.has("links") {
		if err := each(ctx, db, `SELECT from_id, to_id, relation FROM links ORDER BY rowid`, func(r *sql.Rows) error {
			var l Link
			if err := r.Scan(&l.From, &l.To, &l.Relation); err != nil {
				return err
			}
			src.Links = append(src.Links, l)
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read links: %w", err)
		}
	}
	if sc.has("versions") {
		if err := each(ctx, db, `SELECT entry_id, body_json, title, read_when, anchors_json, actor, created_at FROM versions ORDER BY id`, func(r *sql.Rows) error {
			var id string
			var v Version
			if err := r.Scan(&id, &v.Body, &v.Title, &v.ReadWhen, &v.AnchorsJSON, &v.Actor, &v.At); err != nil {
				return err
			}
			if e := byID[id]; e != nil {
				e.Versions = append(e.Versions, v)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read versions: %w", err)
		}
	}
	if sc.has("events") {
		// The sessions that confirmed an entry: two distinct agent sessions promote it, a human alone does.
		if err := each(ctx, db, `SELECT target, session_id, MIN(at) FROM events WHERE tool = 'confirm' AND result = 'ok' GROUP BY target, session_id ORDER BY target, MIN(at), session_id`, func(r *sql.Rows) error {
			var target, sess, at string
			if err := r.Scan(&target, &sess, &at); err != nil {
				return err
			}
			e := byID[target]
			if e == nil {
				return nil
			}
			if sess == "user" {
				e.UserConfirmAt = at
			} else {
				e.AgentConfirms = append(e.AgentConfirms, Session{sess, at})
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read confirmations: %w", err)
		}
		// the latest human confirm, not the earliest
		if err := each(ctx, db, `SELECT target, MAX(at) FROM events WHERE tool = 'confirm' AND result = 'ok' AND session_id = 'user' GROUP BY target`, func(r *sql.Rows) error {
			var target, at string
			if err := r.Scan(&target, &at); err != nil {
				return err
			}
			if e := byID[target]; e != nil {
				e.UserConfirmAt = at
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read confirmations: %w", err)
		}
	}

	if err := each(ctx, db, `SELECT id, COALESCE(parent_id, ''), title, position FROM signs ORDER BY position, id`, func(r *sql.Rows) error {
		var s Sign
		if err := r.Scan(&s.ID, &s.Parent, &s.Title, &s.Position); err != nil {
			return err
		}
		src.Signs = append(src.Signs, s)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read signs: %w", err)
	}
	if sc.has("tags") {
		if err := each(ctx, db, `SELECT id, description, defined FROM tags ORDER BY id`, func(r *sql.Rows) error {
			var t Tag
			var d int
			if err := r.Scan(&t.ID, &t.Description, &d); err != nil {
				return err
			}
			t.Defined = d != 0
			src.Tags = append(src.Tags, t)
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read tags: %w", err)
		}
	}

	// What the files will not hold, counted so the owner can sign it off.
	for _, c := range []struct{ name, table, where string }{
		{"events", "events", ""},
		{"sessions", "sessions", ""},
		{"gaps", "gaps", ""},
		{"versions (history rows)", "versions", ""},
		{"freed ids (the ids table)", "ids", ""},
		{"settings overrides (the settings table; they stay local)", "settings", ""},
	} {
		if !sc.has(c.table) {
			continue
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+c.table).Scan(&n); err != nil {
			return nil, err
		}
		src.Counts[c.name] = n
	}
	sort.SliceStable(src.Entries, func(i, j int) bool { return src.Entries[i].ID < src.Entries[j].ID })
	return src, nil
}

func each(ctx context.Context, db *sql.DB, q string, f func(*sql.Rows) error) error {
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// trimSlash is a directory anchor's path without its trailing slash, the form both sides compare in.
func trimSlash(p string) string { return strings.TrimSuffix(p, "/") }
