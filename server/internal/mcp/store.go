package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// The store notes every answer of a moved project carries, so an agent knows where it came from.
const (
	noteMoved    = "database, read-only: this branch predates the move of the map to .trail/ files"
	noteFiles    = "files: this checkout's .trail/"
	noteNotFiles = "database as at the export: this tool does not read .trail/ files yet"
)

// storeNote is the call's `store` field: "" for a project that never moved, so its answers are what they always were. fromFiles is true for a tool that answered from the checkout's own files.
func storeNote(ctx context.Context, p *project.Project, fromFiles bool) string {
	var note string
	switch view.From(ctx).Store {
	case view.StoreDB:
		return ""
	case view.StoreMoved:
		note = noteMoved
	case view.StoreFiles:
		note = noteNotFiles
		if fromFiles {
			note = noteFiles
		}
	}
	if n, since := p.LateWrites(); n > 0 {
		what := fmt.Sprintf("changes to %d entries", n)
		if n == 1 {
			what = "a change to 1 entry"
		}
		note += fmt.Sprintf("; the database took %s after the export of %s from a program that does not know the move, and the files do not hold them: trails export lists them", what, since)
	}
	return note
}

// writeGuard refuses a write to the database for a checkout of a moved project; see project.StoreRefusal.
func writeGuard(ctx context.Context) error {
	if r := project.StoreRefusal(view.From(ctx).Store); r != nil {
		return r
	}
	return nil
}

// withStore adds the store note to look's open-schema view; with no note the view is returned as it is.
func withStore(v any, note string) any {
	if note == "" {
		return v
	}
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return v
	}
	m["store"] = note
	if n, ok := m["lines"].(float64); ok {
		m["lines"] = int(n) + 1
	}
	return m
}

// recordedFailures is the entry's anchors whose last recorded check failed, read without checking again or writing anything.
func recordedFailures(ctx context.Context, db *sql.DB, id string) ([]anchor.Anchor, error) {
	as, err := anchor.Load(ctx, db, id)
	if err != nil {
		return nil, err
	}
	var failed []anchor.Anchor
	for _, a := range as {
		if !a.OK {
			failed = append(failed, a)
		}
	}
	return failed, nil
}
