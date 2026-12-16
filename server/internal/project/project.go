// Package project holds the projects one server serves: each owns a store, a repo path and a sweep, and the registry finds one by id or by session.
package project

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"sync"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// Project is everything one project owns while the server runs.
type Project struct {
	ID    string
	Store *store.Store

	fetch anchor.Fetcher
	home  string // the Trails home, where the moved marker lives
	mu    sync.RWMutex
	paths []string
	// late is the last count of map writes the database took after the export, at lateSince; see countLate.
	late      int
	lateSince string
	// ancestors caches ancestry results keyed by (landing, HEAD); see Project.contains.
	ancestors sync.Map
	// idx holds one index per checkout that read from its files.
	idx indexes
	// hookSeen holds the ids of the hook events recorded lately.
	hookSeen seenIDs
	// drainMu keeps two drains of the pending file from applying the same drain file at once.
	drainMu sync.Mutex
	// hookMu makes the check for a recorded hook event and its write one step.
	hookMu sync.Mutex
	// sweeping serialises the periodic sweep and a forced one.
	sweeping sync.Mutex
}

func newProject(st *store.Store, paths []string, home string) *Project {
	return &Project{ID: st.ProjectID, Store: st, paths: paths, home: home, fetch: anchor.NewFetch(&net.Resolver{})}
}

func (p *Project) DB() *sql.DB { return p.Store.DB }

// Repo is the primary checkout, the one anchors resolve against. Read it per call: a later open of the same id can replace it.
func (p *Project) Repo() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.paths) == 0 {
		return ""
	}
	return p.paths[0]
}

// Paths lists every checkout bound to the project, primary first.
func (p *Project) Paths() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.paths...)
}

func (p *Project) setPaths(paths []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paths = paths
}

// Checker is an anchor checker for the project's current repo.
func (p *Project) Checker() anchor.Checker {
	return anchor.Checker{Repo: p.Repo(), Fetcher: p.fetch, Paths: p.Paths()}
}

// Title is the root sign's title.
func (p *Project) Title(ctx context.Context) (string, error) {
	var t string
	err := p.DB().QueryRowContext(ctx, `SELECT title FROM signs WHERE parent_id IS NULL`).Scan(&t)
	return t, err
}

// OpenSession finds the most recently started session for an agent runtime's own session id, and when it started. A session the sweep closed for idle time is opened again: its agent is calling. One the runtime's end event closed stays closed until the agent calls session_start.
func (p *Project) OpenSession(ctx context.Context, runtimeID string) (id, startedAt string, found bool, err error) {
	if runtimeID == "" {
		return "", "", false, nil
	}
	err = p.DB().QueryRowContext(ctx, `SELECT id, started_at FROM sessions WHERE runtime_session_id = ? AND (ended_at IS NULL OR ended_by = 'timeout') ORDER BY started_at DESC, rowid DESC LIMIT 1`, runtimeID).Scan(&id, &startedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err == nil {
		_, err = trail.Reopen(ctx, p.DB(), id)
	}
	return id, startedAt, err == nil, err
}

// SetFetcher replaces what url anchors are fetched with; tests use it to count and stall fetches.
func (p *Project) SetFetcher(f anchor.Fetcher) { p.fetch = f }
