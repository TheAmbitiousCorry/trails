package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/search"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// forceAfter is the stop-check call that closes a session the agent never ended.
const forceAfter = 3

// registerAPI mounts the project and hook endpoints; they are plain JSON so a shell script with curl can call them.
func registerAPI(mux *http.ServeMux, reg *project.Registry, addr string) {
	mux.Handle("GET /api/projects", guard(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := []projectRow{}
		for _, p := range reg.List() {
			row, err := rowOf(r.Context(), p)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			out = append(out, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{"projects": out})
	})))
	mux.Handle("POST /api/projects", guard(addr, registerProject(reg)))
	mux.Handle("POST /api/hook-event", guard(addr, hookEvent(reg)))
	mux.Handle("/api/pre-read", guard(addr, hookJSONMiss(reg, preReadReply{Decision: decisionUnmapped}, preRead, preReadMiss)))
	mux.Handle("/api/off-trail", guard(addr, hookJSON(reg, struct{}{}, offTrail)))
	mux.Handle("/api/edited", guard(addr, hookJSON(reg, editedReply{Entries: []signpost{}}, edited)))
	mux.Handle("/api/recap", guard(addr, hookJSON(reg, map[string]string{"recap": ""}, recapFor)))
	mux.Handle("/api/stop-check", guard(addr, hookJSON(reg, map[string]bool{"open": false}, stopCheck)))
}

type projectRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// projectRow is a listed project with the counts the browser's project list shows.
type projectRow struct {
	projectRef
	Entries      int `json:"entries"`
	OpenSessions int `json:"open_sessions"`
	OpenGaps     int `json:"open_gaps"`
}

func rowOf(ctx context.Context, p *project.Project) (projectRow, error) {
	ref, err := refOf(ctx, p)
	if err != nil {
		return projectRow{}, err
	}
	row := projectRow{projectRef: ref}
	err = p.DB().QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM entries WHERE tier != 'dormant'),
		(SELECT COUNT(*) FROM sessions WHERE ended_at IS NULL),
		(SELECT COUNT(*) FROM gaps WHERE state = 'open')`).Scan(&row.Entries, &row.OpenSessions, &row.OpenGaps)
	if err == nil && p.StoreOf("") == view.StoreFiles {
		// The primary checkout keeps its map in files: its entries are the files' (trails status counts them).
		err = p.Index("", func(ix *index.Index) error {
			row.Entries = 0
			for _, d := range ix.Docs() {
				if d.Dir == "entries" && !d.Broken && !d.Dormant {
					row.Entries++
				}
			}
			return nil
		})
	}
	return row, err
}

func refOf(ctx context.Context, p *project.Project) (projectRef, error) {
	t, err := p.Title(ctx)
	return projectRef{p.ID, t}, err
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// registerProject opens the repo named in the body and replies its id and title; a runtime_session_id in the body is remembered for that project.
// An id bound to another live repo is a 409 id_bound unless the body sets move.
// It never writes into the repo: any local process can reach the port, so only a repo that already holds .trail/id is accepted.
func registerProject(reg *project.Registry) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			http.Error(w, "body must be a JSON object", http.StatusBadRequest)
			return
		}
		repo := str(in, "repo")
		if !filepath.IsAbs(repo) {
			http.Error(w, "repo must be an absolute path", http.StatusBadRequest)
			return
		}
		if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
			http.Error(w, "repo is not a directory", http.StatusBadRequest)
			return
		}
		open := reg.Open
		if move, _ := in["move"].(bool); move {
			open = reg.OpenMove
		}
		p, err := open(repo)
		var bound *project.IDBound
		if errors.As(err, &bound) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "id_bound", "fix": bound.Error()})
			return
		}
		if errors.Is(err, store.ErrNoID) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "not_opted_in", "fix": "run `trails register` in the repo to create .trail/id and register it"})
			return
		}
		var ref projectRef
		if err == nil {
			ref, err = refOf(r.Context(), p)
		}
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		reg.RememberRuntime(str(in, "runtime_session_id"), p.ID)
		if b, _ := in["reports_compaction"].(bool); b {
			reg.RuntimeReportsCompaction(str(in, "runtime_session_id"))
		}
		writeJSON(w, http.StatusOK, ref)
	})
}

// hookJSON serves a hook endpoint. The body's project names the project and its runtime_session_id is looked up there; without project the registry looks across all projects.
// An unmatched session gets the empty reply, which is what a hook that never fails a turn expects; an unknown project is a 404.
func hookJSON(reg *project.Registry, empty any, h func(context.Context, *project.Project, string, map[string]any) (any, error)) http.Handler {
	return hookJSONMiss(reg, empty, h, nil)
}

// hookJSONMiss is hookJSON for an endpoint that still answers when no session matches: miss gets the project the body named, nil when it named none.
func hookJSONMiss(reg *project.Registry, empty any, h func(context.Context, *project.Project, string, map[string]any) (any, error), miss func(context.Context, *project.Project, map[string]any) (any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var in map[string]any
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			http.Error(w, "body must be a JSON object", http.StatusBadRequest)
			return
		}
		var p *project.Project
		var sid string
		var found bool
		var err error
		if id := str(in, "project"); id != "" {
			var ok bool
			if p, ok = reg.ByID(id); !ok {
				http.Error(w, "project_unknown", http.StatusNotFound)
				return
			}
			sid, _, found, err = p.OpenSession(r.Context(), str(in, "runtime_session_id"))
		} else {
			p, sid, found, err = reg.ByRuntime(r.Context(), str(in, "runtime_session_id"))
		}
		var out any = empty
		switch {
		case err != nil:
		case found:
			out, err = h(reg.Place(r.Context(), p, trail.Call{SessionID: sid}), p, sid, in)
		case miss != nil:
			mctx := r.Context()
			if p != nil {
				bv := p.BaseViewer(mctx)
				bv.Store = p.StoreOf("")
				mctx = view.With(mctx, bv)
			}
			out, err = miss(mctx, p, in)
		}
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
}

func str(in map[string]any, key string) string {
	s, _ := in[key].(string)
	return strings.TrimSpace(s)
}

const (
	decisionChecked    = "checked"
	decisionTurnedBack = "turned_back"
	decisionUnstarted  = "unstarted"
	decisionUnmapped   = "unmapped"
)

// maxSignposts caps the entries a pre-read reply lists; total still counts them all.
const maxSignposts = 8

// preReadReply is the answer to a hook that asks before a native read. The entry fields are set for checked, turned_back and unstarted;
// entries lists the anchoring entries by id (at most maxSignposts), and entry_id and read_when repeat the first of them.
type preReadReply struct {
	Decision string     `json:"decision"`
	EntryID  string     `json:"entry_id,omitempty"`
	ReadWhen string     `json:"read_when,omitempty"`
	Entries  []signpost `json:"entries,omitempty"`
	Total    int        `json:"total,omitempty"`
}

// signpostReply fills the entry fields of a pre-read reply from anchors, which must be sorted by id and non-empty.
func signpostReply(decision string, anchors []signpost) preReadReply {
	entries := anchors
	if len(entries) > maxSignposts {
		entries = entries[:maxSignposts]
	}
	return preReadReply{Decision: decision, EntryID: anchors[0].EntryID, ReadWhen: anchors[0].ReadWhen, Entries: entries, Total: len(anchors)}
}

// preRead decides whether a native read may go through. A read of a path an entry anchors is checked once the session has read at least one of the entries anchoring it, and turned back otherwise.
// Every call records an off_trail event with the decision as its result, except a turned_back on a path the session was already turned back from.
func preRead(ctx context.Context, st *project.Project, sid string, in map[string]any) (any, error) {
	p := str(in, "path")
	if p == "" {
		return preReadReply{Decision: decisionUnmapped}, nil
	}
	rel := repoRelative(st.Paths(), p)
	scope, err := coverScope(ctx, st)
	if err != nil {
		return nil, err
	}
	anchors, err := anchoringFor(ctx, st, scope, rel)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(anchors, func(i, j int) bool { return anchors[i].EntryID < anchors[j].EntryID })
	reply := preReadReply{Decision: decisionUnmapped}
	shown := "[]"
	if len(anchors) > 0 {
		reply.Decision = decisionTurnedBack
		for _, a := range anchors {
			read, err := trail.ReadAtAnyDepth(ctx, st.DB(), sid, a.EntryID)
			if err != nil {
				return nil, err
			}
			if read {
				reply.Decision = decisionChecked
				break
			}
		}
		reply = signpostReply(reply.Decision, anchors)
		ids := make([]string, 0, len(reply.Entries))
		for _, e := range reply.Entries {
			ids = append(ids, e.EntryID)
		}
		b, _ := json.Marshal(ids)
		shown = string(b)
	}
	if reply.Decision == decisionTurnedBack {
		seen, err := trail.TurnedBackSince(ctx, st.DB(), sid, rel)
		if err != nil {
			return nil, err
		}
		if seen {
			return reply, nil
		}
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, result, shown_json) VALUES (?, ?, 'off_trail', ?, ?, ?)`, sid, store.Now(), rel, reply.Decision, shown); err != nil {
		return nil, err
	}
	return reply, nil
}

// preReadMiss answers a read whose runtime id matches no open session. When the body's project holds a live entry anchoring the path the reply is unstarted, so the hook can send the agent to session_start;
// nothing is recorded, as there is no session to record on.
func preReadMiss(ctx context.Context, p *project.Project, in map[string]any) (any, error) {
	path := str(in, "path")
	if p == nil || path == "" {
		return preReadReply{Decision: decisionUnmapped}, nil
	}
	scope, err := coverScope(ctx, p)
	if err != nil {
		return nil, err
	}
	anchors, err := anchoringFor(ctx, p, scope, repoRelative(p.Paths(), path))
	if err != nil {
		return nil, err
	}
	if len(anchors) == 0 {
		return preReadReply{Decision: decisionUnmapped}, nil
	}
	sort.SliceStable(anchors, func(i, j int) bool { return anchors[i].EntryID < anchors[j].EntryID })
	return signpostReply(decisionUnstarted, anchors), nil
}

type signpost struct {
	EntryID  string `json:"entry_id"`
	ReadWhen string `json:"read_when"`
}

func offTrail(ctx context.Context, st *project.Project, sid string, in map[string]any) (any, error) {
	p := str(in, "path")
	if p == "" {
		return struct{}{}, nil
	}
	rel := repoRelative(st.Paths(), p)
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, result) VALUES (?, ?, 'off_trail', ?, 'ok')`, sid, store.Now(), rel); err != nil {
		return nil, err
	}
	scope, err := coverScope(ctx, st)
	if err != nil {
		return nil, err
	}
	sp, found, err := anchoredFor(ctx, st, scope, rel)
	if err != nil || !found {
		return struct{}{}, err
	}
	return sp, nil
}

type editedReply struct {
	Entries []signpost `json:"entries"`
}

// edited records an edit event and replies with every live entry whose file, range or dir anchor covers the path.
func edited(ctx context.Context, st *project.Project, sid string, in map[string]any) (any, error) {
	reply := editedReply{Entries: []signpost{}}
	p := str(in, "path")
	if p == "" {
		return reply, nil
	}
	rel := repoRelative(st.Paths(), p)
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, result) VALUES (?, ?, 'edit', ?, 'ok')`, sid, store.Now(), rel); err != nil {
		return nil, err
	}
	scope, err := coverScope(ctx, st)
	if err != nil {
		return nil, err
	}
	all, err := anchoringFor(ctx, st, scope, rel)
	if err != nil {
		return nil, err
	}
	reply.Entries = append(reply.Entries, all...)
	return reply, nil
}

// coverScope is anchor.Scope for the project: dir anchors are measured against the checkout the Viewer in ctx reads from, the primary when it names none.
func coverScope(ctx context.Context, p *project.Project) (anchor.Scope, error) {
	max, err := search.Setting(ctx, p.DB(), "coverage_dir_max")
	if err != nil {
		return anchor.Scope{}, err
	}
	repo := view.From(ctx).Checkout
	if repo == "" {
		repo = p.Repo()
	}
	return anchor.Scope{Tracked: anchor.NewLazyTracked(ctx, repo), DirMax: int(max)}, nil
}

// anchoringEntries lists every live entry the Viewer in ctx is shown that covers rel (anchor.Covers), oldest first.
func anchoringEntries(ctx context.Context, db *sql.DB, scope anchor.Scope, rel string) ([]signpost, error) {
	live, err := anchor.LiveAnchors(ctx, db)
	if err != nil {
		return nil, err
	}
	return coveringOf(live, scope, rel), nil
}

// anchoringFor is anchoringEntries for the call's own map: the checkout's files when it keeps its map there, else the database.
func anchoringFor(ctx context.Context, p *project.Project, scope anchor.Scope, rel string) ([]signpost, error) {
	if !onFiles(ctx) {
		return anchoringEntries(ctx, p.DB(), scope, rel)
	}
	var live []anchor.Live
	if err := withFiles(ctx, p, func(fr *filesReader) error { live = fr.coverSource(ctx, false).live; return nil }); err != nil {
		return nil, err
	}
	return coveringOf(live, scope, rel), nil
}

func coveringOf(live []anchor.Live, scope anchor.Scope, rel string) []signpost {
	seen := map[string]bool{}
	var out []signpost
	for _, a := range live {
		if !seen[a.EntryID] && scope.Covers(a, rel) {
			seen[a.EntryID] = true
			out = append(out, signpost{a.EntryID, a.ReadWhen})
		}
	}
	return out
}

// repoRelative reports p relative to the first bound checkout that contains it, else as given.
func repoRelative(repos []string, p string) string {
	if filepath.IsAbs(p) {
		for _, repo := range repos {
			if rel, err := filepath.Rel(repo, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel)
			}
		}
		return p
	}
	return path.Clean(filepath.ToSlash(p))
}

// anchoredEntry returns the live entry that covers rel (anchor.Covers); a file or range match beats a dir, and the deepest dir wins.
func anchoredEntry(ctx context.Context, db *sql.DB, scope anchor.Scope, rel string) (signpost, bool, error) {
	live, err := anchor.LiveAnchors(ctx, db)
	if err != nil {
		return signpost{}, false, err
	}
	sp, ok := deepestCover(live, scope, rel)
	return sp, ok, nil
}

// anchoredFor is anchoredEntry for the call's own map, see anchoringFor.
func anchoredFor(ctx context.Context, p *project.Project, scope anchor.Scope, rel string) (signpost, bool, error) {
	if !onFiles(ctx) {
		return anchoredEntry(ctx, p.DB(), scope, rel)
	}
	var live []anchor.Live
	if err := withFiles(ctx, p, func(fr *filesReader) error { live = fr.coverSource(ctx, false).live; return nil }); err != nil {
		return signpost{}, false, err
	}
	sp, ok := deepestCover(live, scope, rel)
	return sp, ok, nil
}

func deepestCover(live []anchor.Live, scope anchor.Scope, rel string) (signpost, bool) {
	var best signpost
	bestLen := -1
	for _, a := range live {
		if !scope.Covers(a, rel) {
			continue
		}
		if a.Type != "dir" {
			return signpost{a.EntryID, a.ReadWhen}, true
		}
		if len(a.Path) > bestLen {
			best, bestLen = signpost{a.EntryID, a.ReadWhen}, len(a.Path)
		}
	}
	return best, bestLen >= 0
}

// recapFor tells the agent what it had read before its context was compacted or cleared, once per mark.
func recapFor(ctx context.Context, st *project.Project, sid string, in map[string]any) (any, error) {
	var titles func([]string) map[string]string
	if st.StoreOf("") == view.StoreFiles {
		titles = recapTitles(st, "")
	}
	text, err := trail.TakeRecap(ctx, st.DB(), sid, titles)
	return map[string]string{"recap": text}, err
}

type gapRef struct {
	ID    int64  `json:"id"`
	Query string `json:"query"`
}

type stopReply struct {
	Open      bool      `json:"open"`
	SessionID string    `json:"session_id"`
	Task      string    `json:"task"`
	Blocks    int       `json:"blocks"`
	Forced    bool      `json:"forced,omitempty"`
	Gaps      []gapRef  `json:"gaps"`
	Edits     []editRef `json:"edits"`
}

type editRef struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// stopCheck answers the runtime's stop hook for the session's current task. A turn is held only while the task holds open gaps or edited entries that nobody settled, so a stop to ask the user something, with nothing unresolved, passes and is not counted; the hook may hold a turn at most twice, and the third call closes the task as forced: its gaps stay in the queue and the next task does not inherit them. The session is never closed here.
func stopCheck(ctx context.Context, st *project.Project, sid string, in map[string]any) (any, error) {
	cur, err := trail.CurrentTask(ctx, st.DB(), sid)
	if err != nil {
		return nil, err
	}
	var blocks int
	var task string
	if err := st.DB().QueryRowContext(ctx, `SELECT blocks, task FROM tasks WHERE id = ?`, cur).Scan(&blocks, &task); err != nil {
		return nil, err
	}
	scope, err := coverScope(ctx, st)
	if err != nil {
		return nil, err
	}
	found, err := trail.OpenGaps(ctx, st.DB(), sid)
	if err != nil {
		return nil, err
	}
	pending, err := trail.UnconfirmedEdits(ctx, st.DB(), scope, sid)
	if err != nil {
		return nil, err
	}
	gaps, edits := []gapRef{}, []editRef{}
	for _, g := range found {
		gaps = append(gaps, gapRef{g.ID, g.Query})
	}
	for _, e := range pending {
		edits = append(edits, editRef{e.ID, e.Path})
	}
	// Only open gaps or edited entries hold a turn: an agent that stops to ask its user something mid-task, with nothing unresolved, is let through and the stop is not counted.
	if len(gaps) == 0 && len(edits) == 0 {
		return stopReply{SessionID: sid, Task: task, Blocks: blocks, Gaps: gaps, Edits: edits}, nil
	}
	if blocks >= forceAfter {
		return stopReply{SessionID: sid, Task: task, Blocks: blocks, Forced: true, Gaps: []gapRef{}, Edits: []editRef{}}, nil
	}
	if err := st.DB().QueryRowContext(ctx, `UPDATE tasks SET blocks = blocks + 1 WHERE id = ? RETURNING blocks`, cur).Scan(&blocks); err != nil {
		return nil, err
	}
	if blocks >= forceAfter {
		if _, err := trail.CloseTask(ctx, st.DB(), sid, "forced"); err != nil {
			return nil, err
		}
		return stopReply{SessionID: sid, Task: task, Blocks: blocks, Forced: true, Gaps: []gapRef{}, Edits: []editRef{}}, nil
	}
	return stopReply{Open: true, SessionID: sid, Task: task, Blocks: blocks, Gaps: gaps, Edits: edits}, nil
}

// hookEvent records one event of `trails hook` or the CLI's read; the format is in adapters.md.
func hookEvent(reg *project.Registry) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e hookevent.Event
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, hookevent.MaxBytes)).Decode(&e); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_event", "fix": "the body must be one JSON object, see adapters.md"})
			return
		}
		if err := e.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_event", "fix": err.Error()})
			return
		}
		res, err := reg.ApplyHookEvent(r.Context(), e)
		if errors.Is(err, project.ErrProjectUnknown) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "project_unknown", "fix": "run trails register in the repo"})
			return
		}
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}
