package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/gitx"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// Options say what to export and where from.
type Options struct {
	Repo    string // checkout top level; its .trail/id names the project
	Home    string // Trails home holding <id>/trail.db
	Apply   bool   // write; without it nothing in the repo or the home changes
	NoHistory bool // leave the versions table out; by default each entry's earlier versions go to .trail/history/entry/<id>.jsonl
	Now     func() time.Time
}

// Held is an entry, with the reason, that was not written.
type Held struct{ ID, Why string }

// Count is a named number.
type Count struct {
	Name string
	N    int
}

// Report is what a run found and did.
type Report struct {
	DB, Backup, Branch string
	Schema             int
	Applied            bool
	Found              int
	Written            []string // entry ids newly written, or that would be
	Present            int      // already in .trail/entries, byte for byte
	Differs            []string // in .trail/entries and different; left alone
	Held               []Held   // the format cannot hold them
	OtherBranch        []Held   // staged on a branch this checkout is not on
	ConfirmLines       int
	Rebuilt            int
	Diffs              []Diff
	Problems           []doc.Problem
	Moved              Moved
	NewSigns, NewTags  int
	Unholdable         []string
	StoreFlipped       bool
	StoreAlready       bool
	Marked             bool   // this run wrote the marker under the home that says the project moved to files
	Marker             string // that marker's path
	Dropped            []Count
	Wrote              []string // repo-relative paths written by --apply
}

// Blocked is true when the files do not give back what the database holds; nothing is written then.
func (r *Report) Blocked() bool { return len(r.Diffs) > 0 || len(r.Problems) > 0 }

// Incomplete is true while the files do not hold every entry the database does: one is held back or staged elsewhere, or a file already under .trail/entries has other text than the database and the store is not yet files (afterwards a hand-edited entry is the normal state).
func (r *Report) Incomplete() bool {
	return len(r.Held)+len(r.OtherBranch) > 0 || (len(r.Differs) > 0 && !r.StoreAlready)
}

var errNoDB = errors.New("no database")

// testHook runs on the staged tree before it is read back; tests use it to corrupt a file or stop the run.
var testHook func(stage string) error

// Run exports the project of o.Repo. The caller has made sure no server holds the home.
func Run(ctx context.Context, o Options) (*Report, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	repo, err := filepath.Abs(o.Repo)
	if err != nil {
		return nil, err
	}
	id, err := store.ReadID(repo)
	if err != nil {
		return nil, fmt.Errorf("%w: run `trails register` in the repo first", err)
	}
	if st, _ := index.LoadSettings(repo); st.Format > doc.Format {
		return nil, fmt.Errorf(".trail/settings.yml says format %d, newer than this Trails (format %d): nothing is written; update Trails", st.Format, doc.Format)
	}
	dbPath := filepath.Join(o.Home, id, "trail.db")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("%w: %s does not exist, so there is nothing to export for this repo", errNoDB, dbPath)
	}
	src, err := Read(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	rep := &Report{DB: dbPath, Schema: src.Schema, Found: len(src.Entries)}
	rep.Branch, _, _ = gitx.Out(ctx, repo, "symbolic-ref", "--short", "HEAD")

	out := map[string][]Link{}
	for _, l := range src.Links {
		out[l.From] = append(out[l.From], l)
	}
	ck := &Checks{Checker: anchor.Checker{Repo: repo}}

	walked := fileHashes(ctx, ck, src)
	run := o.Now().UTC().Format(time.RFC3339) // names this export in every line it writes

	planned, err := planMapFile(repo, src)
	if err != nil {
		return nil, err
	}
	rep.NewSigns, rep.NewTags, rep.Unholdable = planned.NewSigns, planned.NewTags, planned.Unholdable
	signs, err := signNames(planned.Text)
	if err != nil {
		return nil, err
	}

	files := map[string]*built{}
	written := map[string]bool{}
	for _, e := range src.Entries {
		if e.StagedBranch != "" && e.StagedBranch != rep.Branch {
			rep.OtherBranch = append(rep.OtherBranch, Held{e.ID, "staged on branch " + e.StagedBranch + ", export again on that branch"})
			continue
		}
		if e.Sign != "root" && !signs[e.Sign] {
			rep.Held = append(rep.Held, Held{e.ID, "its sign " + fmt.Sprintf("%q", e.Sign) + " is not one map.md can name (the id must be the slug of the sign's title, and the sign must exist)"})
			continue
		}
		b, why := tryBuild(ctx, ck, e, out[e.ID], run)
		if why != "" {
			rep.Held = append(rep.Held, Held{e.ID, why})
			continue
		}
		files[e.ID] = b
		written[e.ID] = true
	}

	rep.Dropped = dropped(src, written, !o.NoHistory)
	if walked > 0 {
		rep.Dropped = append(rep.Dropped, Count{"folder anchors that no longer held, kept with their old hash as walk: (not recomputed)", walked})
	}

	trail := filepath.Join(repo, ".trail")
	sf, _ := os.ReadFile(filepath.Join(trail, "settings.yml"))
	newSettings, flip := withStoreFiles(sf)
	flip = flip && len(rep.Held)+len(rep.OtherBranch) == 0
	pending := planned.Changed || flip
	for id := range files {
		if _, err := os.Stat(filepath.Join(trail, "entries", id+".md")); err != nil {
			pending = true
		}
		if len(files[id].Confirm) > 0 {
			if _, err := os.Stat(filepath.Join(trail, "confirm", "entry", id+".jsonl")); err != nil {
				pending = true
			}
		}
	}
	// A backup is for a run that changes something; one that finds everything in place leaves the home alone.
	if o.Apply && pending {
		rep.Backup, err = backup(ctx, dbPath, filepath.Join(o.Home, id), o.Now(), len(src.Entries))
		if err != nil {
			return nil, fmt.Errorf("the backup failed, nothing was written: %w", err)
		}
	}
	var stage string
	if o.Apply {
		stage = filepath.Join(repo, ".trail.new")
		if err := os.RemoveAll(stage); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(stage, 0o755); err != nil {
			return nil, err
		}
	} else if stage, err = os.MkdirTemp("", "trails-export-"); err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	if err := stageFiles(stage, src, files, planned, !o.NoHistory, run); err != nil {
		return nil, err
	}
	if testHook != nil {
		if err := testHook(stage); err != nil {
			return nil, err
		}
	}
	rb, err := Rebuild(stage)
	if err != nil {
		return nil, err
	}
	rep.Rebuilt, rep.Problems = len(rb.Rows), rb.Problems
	byID := map[string]Entry{}
	for _, e := range src.Entries {
		byID[e.ID] = e
	}
	ids := make([]string, 0, len(files))
	for id := range files {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rep.Diffs = append(rep.Diffs, compareEntry(ctx, ck, byID[id], rb.Rows[id], &rep.Moved)...)
	}
	for id := range rb.Rows {
		if !written[id] {
			rep.Diffs = append(rep.Diffs, Diff{id, "file that was not written"})
		}
	}
	rep.Diffs = append(rep.Diffs, compareLinks(src, rb, written)...)
	if md, err := os.ReadFile(filepath.Join(stage, "map.md")); err == nil {
		ds, err := compareMap(md, src.Signs, src.Tags)
		if err != nil {
			return nil, err
		}
		rep.Diffs = append(rep.Diffs, ds...)
	}

	for _, id := range ids {
		cur, err := os.ReadFile(filepath.Join(trail, "entries", id+".md"))
		switch {
		case err != nil:
			rep.Written = append(rep.Written, id)
		case bytes.Equal(cur, files[id].Entry):
			rep.Present++
		default:
			rep.Differs = append(rep.Differs, id)
		}
		if _, err := os.Stat(filepath.Join(trail, "confirm", "entry", id+".jsonl")); err != nil {
			rep.ConfirmLines += bytes.Count(files[id].Confirm, []byte("\n"))
		}
	}
	_, flipNeeded := withStoreFiles(sf)
	rep.StoreAlready = !flipNeeded
	if since, moved := store.Moved(o.Home, id); o.Apply && moved {
		if back := putBack(src, rep.Written, since); len(back) > 0 || planned.Changed {
			return nil, fmt.Errorf("nothing is written: this project's map moved to files at %s and its files have moved on. Applying would put back %d entries the files no longer have (%s) and %d signs or tags map.md no longer names, which could undo a prune, a rename or a deletion made since. Only entries the database took after that time may come back; copy what you need from the dry run by hand", since, len(back), strings.Join(back, ", "), planned.NewSigns+planned.NewTags)
		}
	}
	if !o.Apply || rep.Blocked() {
		return rep, nil
	}

	// Rename into place: entries, confirmations and history by id, never over a file that is there; the map, then the setting last.
	put := func(sub, name string) error {
		from := filepath.Join(stage, sub, name)
		to := filepath.Join(trail, sub, name)
		if _, err := os.Stat(to); err == nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
		rep.Wrote = append(rep.Wrote, filepath.ToSlash(filepath.Join(".trail", sub, name)))
		return nil
	}
	for _, sub := range []string{"entries", "confirm/entry", "history/entry"} {
		ents, _ := os.ReadDir(filepath.Join(stage, sub))
		for _, f := range ents {
			if err := put(sub, f.Name()); err != nil {
				return rep, err
			}
		}
	}
	// The record of this run lists the confirmation lines it put in place, so a line added later that claims the export is not counted.
	var placed []doc.Confirm
	for _, w := range rep.Wrote {
		if strings.HasPrefix(w, ".trail/confirm/entry/") {
			b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(w)))
			if err != nil {
				return rep, err
			}
			lg, _ := doc.ParseLog(w, b, doc.Format)
			placed = append(placed, lg.Confirms...)
		}
	}
	if len(placed) > 0 {
		rec, err := doc.ExportRecord(run, placed)
		if err != nil {
			return rep, err
		}
		if err := appendFile(filepath.Join(trail, "exports.jsonl"), rec); err != nil {
			return rep, err
		}
		rep.Wrote = append(rep.Wrote, doc.ExportsPath)
	}
	if attrs, changed := WithGitAttributes(trail); changed {
		if err := replaceFile(filepath.Join(trail, ".gitattributes"), attrs); err != nil {
			return rep, err
		}
		rep.Wrote = append(rep.Wrote, ".trail/.gitattributes")
	}
	if planned.Changed {
		if err := replaceFile(filepath.Join(trail, "map.md"), []byte(planned.Text)); err != nil {
			return rep, err
		}
		rep.Wrote = append(rep.Wrote, ".trail/map.md")
	}
	if flip && !rep.Incomplete() {
		if err := replaceFile(filepath.Join(trail, "settings.yml"), newSettings); err != nil {
			return rep, err
		}
		rep.StoreFlipped = true
		rep.Wrote = append(rep.Wrote, ".trail/settings.yml")
	}
	// The marker comes after the store line: a run killed between them leaves a checkout that says files, which a server or the next run marks; the other order would leave every checkout read-only with no branch to merge.
	// It is written again when this run wrote something, so the time it names is the last export that brought the database's writes into the files.
	rep.Marker = store.MovedPath(o.Home, id)
	_, marked := store.Moved(o.Home, id)
	if (rep.StoreFlipped || rep.StoreAlready) && (!marked || len(rep.Wrote) > 0) {
		if err := store.MarkMoved(o.Home, id, run); err != nil {
			return rep, err
		}
		rep.Marked = true
	}
	rep.Applied = true
	return rep, nil
}

// fileHashes gives every hashed anchor the hash a file carries, saying what it is. A file, range or url hash is the same sha256 the database holds, now written sha256:. A folder hash is recomputed as tracked: (the files git tracks, so an untracked or ignored file never moves it) only when the database's hash still holds against the checkout; one that no longer holds keeps its value as walk:, the old meaning, and is reported like any anchor the repo has moved past. It returns how many folder hashes were kept as walk:.
func fileHashes(ctx context.Context, ck *Checks, src *Source) int {
	walked := 0
	for i := range src.Entries {
		for j := range src.Entries[i].Anchors {
			a := &src.Entries[i].Anchors[j]
			if _, hashed := doc.HashKinds[a.Type]; !hashed || a.Hash == "" {
				continue
			}
			if a.Type != "dir" {
				a.FileHash = "sha256:" + a.Hash
				continue
			}
			legacy := anchor.Anchor{Type: "dir", PathOrURL: a.Path, Hash: a.Hash}
			if ok, err := ck.Checker.Check(ctx, legacy); ok && err == nil {
				if h, err := ck.Checker.FileHash(ctx, legacy); err == nil {
					a.FileHash = h
					continue
				}
			}
			a.FileHash = "walk:" + a.Hash
			walked++
		}
	}
	return walked
}

func planMapFile(repo string, src *Source) (*mapPlan, error) {
	cur, err := os.ReadFile(filepath.Join(repo, ".trail", "map.md"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return planMap(cur, src.Signs, src.Tags)
}

// tryBuild renders an entry and proves its own file gives its columns back; the reason it cannot is returned instead.
func tryBuild(ctx context.Context, ck *Checks, e Entry, links []Link, run string) (*built, string) {
	if !regexp.MustCompile(`^[a-z0-9-]{1,80}$`).MatchString(e.ID) {
		return nil, "its id is not 1 to 80 characters of a-z, 0-9 and -"
	}
	b, err := build(e, links, run)
	if err != nil {
		return nil, err.Error()
	}
	var lines []doc.Confirm
	if len(b.Confirm) > 0 {
		lg, _ := doc.ParseLog(".trail/confirm/entry/"+e.ID+".jsonl", b.Confirm, doc.Format)
		lines = lg.Confirms
	}
	rec, _ := doc.ExportRecord(run, lines)
	runs, _ := doc.ParseExports(doc.ExportsPath, rec, doc.Format)
	row, ps := rowOf(".trail/entries/"+e.ID+".md", b.Entry, lines, doc.ExportOK(runs))
	var errs []string
	seen := map[string]bool{}
	for _, p := range ps {
		if p.Severity == doc.Error && !seen[p.Rule+p.Msg] {
			seen[p.Rule+p.Msg] = true
			errs = append(errs, fmt.Sprintf("%s (line %d, rule %s)", p.Msg, p.Line, p.Rule))
		}
	}
	if len(errs) > 0 {
		return nil, strings.Join(errs, "; ")
	}
	var moved Moved
	var fields []string
	for _, d := range compareEntry(ctx, ck, e, row, &moved) {
		fields = append(fields, d.Field)
	}
	if len(fields) > 0 {
		return nil, "the file does not give back: " + strings.Join(fields, ", ")
	}
	return b, ""
}

func stageFiles(stage string, src *Source, files map[string]*built, mp *mapPlan, history bool, run string) error {
	w := func(rel string, b []byte) error {
		p := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, b, 0o644)
	}
	var all []doc.Confirm
	for id, b := range files {
		if err := w("entries/"+id+".md", b.Entry); err != nil {
			return err
		}
		if len(b.Confirm) > 0 {
			if err := w("confirm/entry/"+id+".jsonl", b.Confirm); err != nil {
				return err
			}
			lg, _ := doc.ParseLog(".trail/confirm/entry/"+id+".jsonl", b.Confirm, doc.Format)
			all = append(all, lg.Confirms...)
		}
	}
	if len(all) > 0 {
		rec, err := doc.ExportRecord(run, all)
		if err != nil {
			return err
		}
		if err := w("exports.jsonl", rec); err != nil {
			return err
		}
	}
	if err := w("map.md", []byte(mp.Text)); err != nil {
		return err
	}
	if history {
		for _, e := range src.Entries {
			if files[e.ID] == nil || len(e.Versions) == 0 {
				continue
			}
			var buf bytes.Buffer
			for _, v := range e.Versions {
				body, err := markdown.ToMarkdown(json.RawMessage(v.Body))
				if err != nil {
					body = v.Body
				}
				line, err := doc.MarshalLine(doc.History{UnitRaw: "entry:" + e.ID, At: v.At, Actor: v.Actor, Title: v.Title, ReadWhen: v.ReadWhen, Anchors: historyAnchors(v.AnchorsJSON), Body: strings.TrimSpace(body)})
				if err != nil {
					return err
				}
				buf.Write(line)
			}
			if err := w("history/entry/"+e.ID+".jsonl", buf.Bytes()); err != nil {
				return err
			}
		}
	}
	return nil
}

var (
	storeLine  = regexp.MustCompile(`(?m)^store:.*$`)
	formatLine = regexp.MustCompile(`(?m)^format:`)
)

// withStoreFiles returns settings.yml with `store: files`, and `format: 1` first when it has no format line, and whether that changed anything.
func withStoreFiles(cur []byte) ([]byte, bool) {
	if len(cur) == 0 {
		return []byte(fmt.Sprintf("format: %d\nstore: files\n", doc.Format)), true
	}
	orig := cur
	if !formatLine.Match(cur) {
		cur = append([]byte(fmt.Sprintf("format: %d\n", doc.Format)), cur...)
	}
	if storeLine.Match(cur) {
		out := storeLine.ReplaceAll(cur, []byte("store: files"))
		return out, !bytes.Equal(out, orig)
	}
	out := cur
	if !bytes.HasSuffix(out, []byte("\n")) {
		out = append(append([]byte{}, out...), '\n')
	}
	return append(append([]byte{}, out...), []byte("store: files\n")...), true
}

// WithGitAttributes is .trail/.gitattributes with every line of doc.GitAttributes, so git merges the append-only files by union; a line already there, and any other line, stays as it is. It reports whether that changes the file.
func WithGitAttributes(trail string) ([]byte, bool) {
	cur, _ := os.ReadFile(filepath.Join(trail, ".gitattributes"))
	have := map[string]bool{}
	for _, l := range strings.Split(string(cur), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	out := cur
	changed := false
	for _, l := range strings.Split(strings.TrimSpace(doc.GitAttributes), "\n") {
		if have[l] {
			continue
		}
		if len(out) > 0 && !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, '\n')
		}
		out = append(append([]byte{}, out...), l+"\n"...)
		changed = true
	}
	return out, changed
}

// appendFile adds a line to an append-only file, creating it when it is missing; the line goes after a newline so it never joins the last one.
func appendFile(path string, line []byte) error {
	cur, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(cur) > 0 && !bytes.HasSuffix(cur, []byte("\n")) {
		line = append([]byte("\n"), line...)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// replaceFile writes next to the target and renames, so a reader never sees half a file.
func replaceFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// backupHook runs after the copy is written and before it is checked and renamed; tests use it to look at the partial file.
var backupHook func(partial string)

// backup writes a consistent copy of the database beside it. It is never deleted by anything in this program. The copy is written in a private folder under a name that is not a backup's, and renamed only when it is complete and has the entries it should, so a run killed half way leaves nothing that looks like a backup.
func backup(ctx context.Context, dbPath, dir string, now time.Time, entries int) (string, error) {
	stale, _ := filepath.Glob(filepath.Join(dir, ".backup-*"))
	for _, s := range stale {
		os.RemoveAll(s)
	}
	base := "trail.db.pre-files-" + now.UTC().Format("20060102T150405Z")
	dst := filepath.Join(dir, base)
	for n := 2; ; n++ {
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(dir, fmt.Sprintf("%s-%d", base, n))
	}
	work, err := os.MkdirTemp(dir, ".backup-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	if err := os.Chmod(work, 0o700); err != nil {
		return "", err
	}
	part := filepath.Join(work, "trail.db")
	db, err := openReadOnly(dbPath)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", part); err != nil {
		return "", err
	}
	if err := os.Chmod(part, 0o600); err != nil {
		return "", err
	}
	if backupHook != nil {
		backupHook(part)
	}
	cp, err := openReadOnly(part)
	if err != nil {
		return "", err
	}
	var n int
	err = cp.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries`).Scan(&n)
	cp.Close()
	if err != nil || n != entries {
		return "", fmt.Errorf("the backup holds %d entries, the database %d", n, entries)
	}
	if err := os.Rename(part, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// dropped counts what the files do not hold, for the owner to sign off.
func dropped(src *Source, written map[string]bool, history bool) []Count {
	c := map[string]int{}
	for k, v := range src.Counts {
		if v > 0 && !(history && strings.HasPrefix(k, "versions")) {
			c[k] = v
		}
	}
	for _, e := range src.Entries {
		if e.UpdatedAt != e.CreatedAt {
			c["entries whose updated_at is not kept (it is computed)"]++
		}
		if e.StagesOver != "" || e.StagedBase != "" {
			c["entries with staged provenance columns (stages_over, staged_base_name)"]++
		}
		if baseTier(e) != "verified" && (len(e.AgentConfirms) > 0 || e.UserConfirmAt != "") {
			c["entries with a confirmation that did not verify them (one agent session so far; the line is not kept)"]++
		}
		if e.PromotedBy != "" && baseTier(e) != "verified" {
			c["entries with promoted_by but no verified tier"]++
		}
		if baseTier(e) == "verified" && !promotersRecoverable(e) && e.PromotedBy != "" {
			c["verified entries whose promoting sessions are gone from events (promoted_by not kept)"]++
		}
		for _, a := range e.Anchors {
			if a.LastChecked != "" {
				c["anchors with a last_checked_at (the check is run again)"]++
			}
			if a.FetchedAt != "" && a.Type != "url" {
				c["anchors with a fetched_at on a non-url anchor"]++
			}
			if a.Type != "range" && (a.Start != 0 || a.End != 0) {
				c["non-range anchors with stray range numbers"]++
			}
		}
	}
	for _, t := range src.Tags {
		if !t.Defined {
			c["undefined tags (the vocabulary lists defined tags only)"]++
		}
	}
	c["root sign titles (map.md has no title for the root)"]++
	var out []Count
	for k, v := range c {
		out = append(out, Count{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Print writes the report the way `trails export` shows it.
func (r *Report) Print(w io.Writer) {
	mode := "dry run, nothing was written"
	if r.Applied {
		mode = "applied"
	} else if r.Blocked() {
		mode = "blocked, nothing was written"
	}
	fmt.Fprintf(w, "trails export (%s)\n", mode)
	fmt.Fprintf(w, "database: %s (schema %d)\n", r.DB, r.Schema)
	if r.Backup != "" {
		fmt.Fprintf(w, "backup: %s\n", r.Backup)
	}
	fmt.Fprintf(w, "entries found: %d\n", r.Found)
	verb := "to write"
	if r.Applied {
		verb = "written"
	}
	fmt.Fprintf(w, "  %s: %d\n", verb, len(r.Written))
	fmt.Fprintf(w, "  already in .trail/entries, same bytes: %d\n", r.Present)
	fmt.Fprintf(w, "  in .trail/entries and different, left alone: %d\n", len(r.Differs))
	for _, id := range r.Differs {
		fmt.Fprintf(w, "    %s\n", id)
	}
	fmt.Fprintf(w, "  held back, the format cannot hold them: %d\n", len(r.Held))
	for _, h := range r.Held {
		fmt.Fprintf(w, "    %s: %s\n", h.ID, h.Why)
	}
	fmt.Fprintf(w, "  staged on another branch, not written here: %d\n", len(r.OtherBranch))
	for _, h := range r.OtherBranch {
		fmt.Fprintf(w, "    %s: %s\n", h.ID, h.Why)
	}
	fmt.Fprintf(w, "confirmation lines %s: %d\n", verb, r.ConfirmLines)
	fmt.Fprintf(w, "map.md: %d new signs, %d new tags\n", r.NewSigns, r.NewTags)
	for _, u := range r.Unholdable {
		fmt.Fprintf(w, "  map.md cannot name %s\n", u)
	}
	fmt.Fprintf(w, "rebuilt from the files: %d entries, %d differences\n", r.Rebuilt, len(r.Diffs)+len(r.Problems))
	for _, d := range r.Diffs {
		fmt.Fprintf(w, "  difference %s\n", d)
	}
	for _, p := range r.Problems {
		fmt.Fprintf(w, "  problem %s\n", p)
	}
	if r.Moved.Anchors > 0 || r.Moved.Entries > 0 {
		fmt.Fprintf(w, "changed in the repo since the server last checked: %d anchors, %d entries (the files carry the state the repo has now)\n", r.Moved.Anchors, r.Moved.Entries)
	}
	fmt.Fprintln(w, "dropped on purpose, for the owner to sign off:")
	for _, d := range r.Dropped {
		fmt.Fprintf(w, "  %d %s\n", d.N, d.Name)
	}
	switch {
	case r.Applied && r.StoreFlipped:
		fmt.Fprintln(w, "wrote store: files to .trail/settings.yml; commit .trail/ with the code")
	case r.Applied && len(r.Differs) > 0 && len(r.Held)+len(r.OtherBranch) == 0:
		fmt.Fprintln(w, "store: files was NOT written: the files listed above hold other text than the database; delete one to take the database's version, or keep it and set store: files by hand, then run again")
	case r.Applied && r.Incomplete():
		fmt.Fprintln(w, "store: files was NOT written: entries are still only in the database; fix them and run again")
	case r.Applied && r.StoreAlready:
		fmt.Fprintln(w, "store: files was already set")
	}
	if r.Marked {
		fmt.Fprintf(w, "marked the project as moved to files on this machine: %s (a checkout without store: files is served read-only from the database)\n", r.Marker)
	}
	switch {
	case !r.Applied && !r.Blocked():
		fmt.Fprintln(w, "run again with --apply to back the database up and write these files")
	}
}

// putBack is the entries among written whose files are gone although the database took no change to them after the export at since: they are there because the files dropped them, not because a program that did not know the move wrote them.
func putBack(src *Source, written []string, since string) []string {
	at, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return written
	}
	after := func(s string) bool { t, err := time.Parse(time.RFC3339Nano, s); return err == nil && t.After(at) }
	late := map[string]bool{}
	for _, e := range src.Entries {
		if after(e.CreatedAt) || after(e.UpdatedAt) {
			late[e.ID] = true
		}
		for _, v := range e.Versions {
			if after(v.At) {
				late[e.ID] = true
			}
		}
	}
	var out []string
	for _, id := range written {
		if !late[id] {
			out = append(out, id)
		}
	}
	return out
}
