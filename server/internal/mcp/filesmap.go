package mcp

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/signs"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// onFiles reports whether the call's checkout keeps its map in its own .trail/ files.
func onFiles(ctx context.Context) bool { return view.From(ctx).Store == view.StoreFiles }

// withFiles runs fn on the call's checkout's index, with its checker and tier memo. The index is locked while fn runs, so fn never touches the network and never waits on anything but the disk and git.
func withFiles(ctx context.Context, p *project.Project, fn func(fr *filesReader) error) error {
	return p.Index(view.From(ctx).Checkout, func(ix *index.Index) error {
		base := p.Checker()
		fr := &filesReader{ix: ix, checker: anchor.Checker{Repo: ix.Root, Fetcher: base.Fetcher, Paths: base.Paths}, root: filepath.Base(p.Repo()), tiers: map[*doc.Doc]string{}}
		return fn(fr)
	})
}

// liveEntries are the entry files that show on signs: parsed, not dormant, oldest first as the database orders them.
func (fr *filesReader) liveEntries() []*doc.Doc {
	var out []*doc.Doc
	for _, d := range fr.ix.Docs() {
		if d.Dir == "entries" && !d.Broken && !d.Dormant {
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Created != out[j].Created {
			return out[i].Created < out[j].Created
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// signOf is the sign an entry hangs under: the root for one with no sign or a sign map.md does not list (trails check reports that).
func (fr *filesReader) signOf(d *doc.Doc, known map[string]bool) string {
	if d.Sign == "" || !known[d.Sign] {
		return "root"
	}
	return d.Sign
}

// paragraphs is a body as plain lines, one paragraph a line, the form a sign's summary line and scent are cut from.
func paragraphs(body string) string {
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n") {
		if f := strings.Join(strings.Fields(p), " "); f != "" {
			out = append(out, f)
		}
	}
	return strings.Join(out, "\n")
}

// snapshot is the checkout's map as the signs package takes it.
func (fr *filesReader) snapshot(ctx context.Context) (signs.Snapshot, map[string]*doc.Doc) {
	s := signs.Snapshot{Signs: []signs.SignSpec{{ID: "root", Title: fr.root}}}
	known := map[string]bool{"root": true}
	for _, si := range fr.ix.SignList() {
		s.Signs = append(s.Signs, signs.SignSpec{ID: si.ID, ParentID: si.Parent, Title: si.Title})
		known[si.ID] = true
	}
	byID := map[string]*doc.Doc{}
	signOf := map[string]string{}
	for _, d := range fr.liveEntries() {
		sign := fr.signOf(d, known)
		byID[d.ID] = d
		signOf[d.ID] = sign
		s.Entries = append(s.Entries, signs.EntrySpec{ID: d.ID, SignID: sign, Kind: d.Kind, Title: d.Title, ReadWhen: d.ReadWhen,
			Tags: append([]string{}, d.Tags...), Text: paragraphs(d.Body)})
	}
	parent := map[string]string{}
	for _, sp := range s.Signs {
		parent[sp.ID] = sp.ParentID
	}
	s.Tier = func(id string) string {
		if d := byID[id]; d != nil {
			return fr.tier(ctx, d)
		}
		return ""
	}
	s.Stale = func(sign string) int {
		n := 0
		for _, e := range s.Entries {
			for cur := e.SignID; cur != ""; cur = parent[cur] {
				if cur == sign {
					if fr.tier(ctx, byID[e.ID]) == "stale" {
						n++
					}
					break
				}
			}
		}
		return n
	}
	s.Cap = fr.ix.Settings.FanOutCap
	return s, byID
}

// lookFiles is look for a checkout whose map is its own files: the same view and rules as signs.Look, over map.md and the entry files.
func lookFiles(ctx context.Context, p *project.Project, in lookIn) (any, error) {
	var v signs.View
	err := withFiles(ctx, p, func(fr *filesReader) error {
		snap, _ := fr.snapshot(ctx)
		var err error
		v, err = signs.LookFrom(signs.LookRequest{SignID: in.SignID, EntryID: in.EntryID, Tag: in.Tag, Kind: in.Kind,
			Within: in.Within, Depth: in.Depth, TaskType: in.TaskType}, snap)
		return err
	})
	if err != nil {
		return nil, err
	}
	return withStore(v, storeNote(ctx, p, true)), nil
}

// orientFiles is the orient block of session_start from the checkout's files: the root and its edges, the live entries, the tags map.md defines, the stale count from the anchors as they are now, and the first problem a file has. Gaps are local state and come from the database.
func orientFiles(ctx context.Context, p *project.Project) (orient, error) {
	o := orient{Tags: []tagDef{}, HowToWalk: howToWalk}
	var problem string
	err := withFiles(ctx, p, func(fr *filesReader) error {
		snap, byID := fr.snapshot(ctx)
		o.RootSign = signRef{ID: "root", Title: fr.root}
		o.EdgeCount = signs.EdgeCountFrom(snap, "root")
		o.EntryCount = len(snap.Entries)
		for _, t := range fr.ix.Tags() {
			o.Tags = append(o.Tags, tagDef{ID: t.ID, Description: t.Description})
		}
		for _, d := range byID {
			if fr.tier(ctx, d) == "stale" {
				o.StaleCount++
			}
		}
		if ps := fr.ix.Problems(); len(ps) > 0 {
			errs := 0
			for _, pr := range ps {
				if pr.Severity == doc.Error {
					errs++
				}
			}
			first := ps[0]
			for _, pr := range ps {
				if pr.Severity == doc.Error {
					first = pr
					break
				}
			}
			problem = fmt.Sprintf("%d problems in .trail/ files (%d errors), the first %s: run trails check", len(ps), errs, first.String())
		}
		return nil
	})
	if err != nil {
		return o, err
	}
	if err := p.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM gaps WHERE state = 'open'`).Scan(&o.OpenGaps); err != nil {
		return o, err
	}
	full, err := trail.GapsFull(ctx, p.DB())
	if err != nil {
		return o, err
	}
	var notes []string
	if full {
		notes = append(notes, "Open gaps are at the cap. A search miss is still logged but opens no gap until some are resolved.")
	}
	if o.StaleCount > 0 || o.OpenGaps > 0 {
		notes = append(notes, fmt.Sprintf("%d stale, %d open gaps: the trails:navigate skill works through them", o.StaleCount, o.OpenGaps))
	}
	if problem != "" {
		notes = append(notes, problem)
	}
	o.Notice = strings.Join(notes, "; ")
	return o, nil
}

// searchFiles is search over the checkout's files: entries, plans, roadmap items, decisions and the sections of the docs folders, ranked by the index, only the good matches shown. A miss opens a gap as it does anywhere.
func searchFiles(ctx context.Context, p *project.Project, in searchIn, limit int) (searchOut, error) {
	out := searchOut{Hits: []searchHit{}}
	err := withFiles(ctx, p, func(fr *filesReader) error {
		all, err := fr.ix.Search(in.Query, "")
		if err != nil {
			return nil
		}
		read, err := trail.FullReadIDs(ctx, p.DB(), in.SessionID)
		if err != nil {
			return err
		}
		known := map[string]bool{"root": true}
		for _, si := range fr.ix.SignList() {
			known[si.ID] = true
		}
		for _, h := range all {
			if !h.Good || len(out.Hits) >= limit {
				continue
			}
			d := h.Doc
			if d.Dir == "entries" && (d.Dormant || d.Broken) {
				continue
			}
			hit := searchHit{}
			hit.EntryID, hit.Title, hit.ReadWhen, hit.Kind = h.Ref(), d.Title, d.ReadWhen, d.Kind
			hit.SignPath = []string{}
			if h.Section != nil {
				hit.Title = strings.TrimSpace(h.Section.Heading)
				hit.Kind = "spec"
			}
			if hit.Kind == "" {
				hit.Kind = "spec"
			}
			if d.Dir == "entries" {
				hit.Tier = fr.tier(ctx, d)
				for _, st := range fr.ix.SignPath(fr.signOf(d, known), fr.root) {
					hit.SignPath = append(hit.SignPath, st.Title)
				}
				for _, c := range fr.chain(d) {
					hit.Requires = append(hit.Requires, prereqRef{entryRef: entryRef{c.ID, c.Title, fr.tier(ctx, c), c.ReadWhen}, Read: read[c.ID]})
				}
			}
			out.Hits = append(out.Hits, hit)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	ids := make([]string, len(out.Hits))
	for i, h := range out.Hits {
		ids[i] = h.EntryID
	}
	trail.SetShown(ctx, ids)
	if len(out.Hits) == 0 {
		out.Miss = true
		if _, err := trail.OpenGap(ctx, p.DB(), in.SessionID, in.Query); err != nil {
			return out, err
		}
		trail.SetResult(ctx, "miss")
	}
	out.Store = storeNote(ctx, p, true)
	out.Lines = countLines(out)
	return out, nil
}

// coverSource is what coverage and unmapped read of a checkout on files: the signs of map.md, the file, range and dir anchors of its live entries, and the code a live or waiting plan or a live decision says it changes (a `code:` link: a folder when written with a slash or an existing directory, else a file). The stale list, filled when withStale, is the entries whose anchors fail now, with the failed ones named. A section of a plain file names no code in a form that counts; `trails look --path` finds the ones that mention a path.
func (fr *filesReader) coverSource(ctx context.Context, withStale bool) *coverSource {
	t := signTree{root: "root", parent: map[string]string{"root": ""}, title: map[string]string{"root": fr.root}}
	known := map[string]bool{"root": true}
	for _, si := range fr.ix.SignList() {
		t.parent[si.ID], t.title[si.ID] = si.Parent, si.Title
		known[si.ID] = true
	}
	src := &coverSource{tree: t}
	for _, d := range fr.liveEntries() {
		sign := fr.signOf(d, known)
		for _, a := range d.Anchors {
			switch a.Type {
			case "file", "range", "dir":
				ap := strings.TrimSuffix(path.Clean(a.Path), "/")
				src.live = append(src.live, anchor.Live{EntryID: d.ID, ReadWhen: d.ReadWhen, SignID: sign, Type: a.Type, Path: ap, CreatedAt: d.Created})
				src.placed = append(src.placed, coveredAnchor{ap, sign})
			}
		}
		if !withStale {
			continue
		}
		if _, failed := fr.check(ctx, d); len(failed) > 0 {
			labels := make([]string, len(failed))
			for i, f := range failed {
				labels[i] = f.Label()
			}
			titles := make([]string, 0, 4)
			for _, st := range fr.ix.SignPath(sign, fr.root) {
				titles = append(titles, st.Title)
			}
			src.stale = append(src.stale, coverageStale{ID: d.ID, Title: d.Title, Sign: sign, SignPath: titles, FailedAnchors: labels})
		}
	}
	for _, dir := range []string{"plans", "decisions"} {
		for _, d := range fr.ix.Typed(dir) {
			if st := fr.ix.State(d); st != "live" && st != "waiting" {
				continue
			}
			for _, r := range d.Refs {
				if r.Key != "changes" || r.Kind != "code" {
					continue
				}
				typ, p := "file", path.Clean(r.ID)
				if fi, err := os.Stat(filepath.Join(fr.ix.Root, filepath.FromSlash(p))); strings.HasSuffix(r.ID, "/") || err == nil && fi.IsDir() {
					typ = "dir"
				}
				src.live = append(src.live, anchor.Live{EntryID: d.Ref(), ReadWhen: d.ReadWhen, SignID: "root", Type: typ, Path: p, CreatedAt: d.Created})
			}
		}
	}
	return src
}
