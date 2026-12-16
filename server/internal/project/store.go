package project

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// saysFiles reports whether the checkout's .trail/settings.yml says `store: files`.
func saysFiles(checkout string) bool {
	if checkout == "" {
		return false
	}
	st, _ := index.LoadSettings(checkout)
	return st.Store == "files"
}

// lastExport is the time of the newest run in the checkout's .trail/exports.jsonl, "" when it has none.
func lastExport(checkout string) string {
	b, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(doc.ExportsPath)))
	if err != nil {
		return ""
	}
	runs, _ := doc.ParseExports(doc.ExportsPath, b, doc.Format)
	last := ""
	for _, r := range runs {
		if r.Run > last {
			last = r.Run
		}
	}
	return last
}

// markIfFiles writes the moved marker when checkout says `store: files` and the home has none: the repo has moved, whatever wrote the line (an export killed before its marker, or a pull of an export made on another machine). The time is the checkout's newest export run, else now.
func markIfFiles(home, id, checkout string) {
	if !saysFiles(checkout) {
		return
	}
	if _, moved := store.Moved(home, id); moved {
		return
	}
	since := lastExport(checkout)
	if since == "" {
		since = time.Now().UTC().Format(time.RFC3339)
	}
	if err := store.MarkMoved(home, id, since); err != nil {
		log.Printf("trails: %s: %s says store: files and the marker could not be written: %v", id, checkout, err)
		return
	}
	log.Printf("trails: %s: %s says store: files; the project is marked as moved, and checkouts without that line are served read-only from the database", id, checkout)
}

// Moved reports whether the project's map has moved to files, and the time of the export the marker names.
func (p *Project) Moved() (since string, ok bool) {
	return store.Moved(p.home, p.ID)
}

// StoreOf settles where checkout's map lives for this call: its own files when its settings say so (marking the project moved the first time), the database read-only when the project has moved and this checkout is from before it, else the database as always.
func (p *Project) StoreOf(checkout string) string {
	if checkout == "" {
		checkout = p.Repo()
	}
	if saysFiles(checkout) {
		markIfFiles(p.home, p.ID, checkout)
		return view.StoreFiles
	}
	if _, moved := p.Moved(); moved {
		return view.StoreMoved
	}
	return view.StoreDB
}

// countLate counts the entries the database took a change to after the export the marker names: a row created or changed, or a version written, after it. This version takes none into a moved project, so each came from a program that does not know the move, such as a 0.9 server started in the gap between the export and this version's first start; they are only in the database, and `trails export` lists and writes them. The event log is no evidence: a project on files logs ok write events too.
func (p *Project) countLate(ctx context.Context) {
	since, moved := p.Moved()
	if !moved || since == "" {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return
	}
	floor := at.UTC().Format("2006-01-02T15:04:05")
	rows, err := p.DB().QueryContext(ctx, `SELECT id, created_at, updated_at FROM entries WHERE created_at >= ?1 OR updated_at >= ?1
		UNION SELECT e.id, v.created_at, v.created_at FROM versions v JOIN entries e ON e.id = v.entry_id WHERE v.created_at >= ?1`, floor)
	if err != nil {
		log.Printf("trails: %s: counting writes after the export: %v", p.ID, err)
		return
	}
	defer rows.Close()
	late := map[string]bool{}
	for rows.Next() {
		var id, c, u string
		if rows.Scan(&id, &c, &u) != nil {
			continue
		}
		for _, s := range []string{c, u} {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil && t.After(at) {
				late[id] = true
			}
		}
	}
	n := len(late)
	p.mu.Lock()
	p.late, p.lateSince = n, since
	p.mu.Unlock()
	if n > 0 {
		log.Printf("trails: %s: the database took changes to %d entries after the export of %s, from a program that does not know the move; the files do not hold them: trails export lists them", p.ID, n, since)
	}
}

// LateWrites is the last count of entries the database took a change to after the export, and that export's time.
func (p *Project) LateWrites() (int, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.late, p.lateSince
}

// StoreRefusal is the refusal for a write to the database in a checkout whose map lives in store, nil for a project that never moved. A branch from before the export would put the write where no other checkout reads it; a checkout on files keeps its map in .trail/, which the MCP and the browser's files routes write through internal/mapwrite.
func StoreRefusal(store string) *trail.Refusal {
	switch store {
	case view.StoreMoved:
		return &trail.Refusal{Rule: "store_moved", Fix: "this project's map has moved to .trail/ files and this branch is from before the move, so it is read-only: merge or rebase it onto the branch that holds the export (its .trail/settings.yml says store: files), then write again"}
	case view.StoreFiles:
		return &trail.Refusal{Rule: "store_files", Fix: "this checkout keeps its map in .trail/ files (store: files), and this call does not write the database: an agent writes the files with the MCP's write, write_sign, confirm and resolve_gap, a person with the browser's plan and document pages, or edit the file under .trail/, run trails check, and commit it with the code"}
	}
	return nil
}
