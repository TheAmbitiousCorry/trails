package mcp

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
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
		checker := anchor.Checker{Repo: ix.Root, Fetcher: base.Fetcher, Paths: base.Paths}
		root := filepath.Base(p.Repo())
		r := filesview.New(ix, checker, root)
		// every session of the project on this machine reads the same notes, the primary's and a worktree's alike; the index never holds them
		r.Private, _ = mapwrite.ServedNotes(filesEnv(ctx, p))
		return fn(&filesReader{Reader: r, ix: ix, checker: checker, root: root})
	})
}

// lookFiles is look for a checkout whose map is its own files: the same view and rules as signs.Look, over map.md and the entry files.
func lookFiles(ctx context.Context, p *project.Project, in lookIn) (any, error) {
	if in.Path != "" {
		var out pathOut
		err := withFiles(ctx, p, func(fr *filesReader) error {
			var err error
			out, err = lookPath(ctx, fr, in.Path)
			return err
		})
		if err != nil {
			return nil, err
		}
		out.Store = storeNote(ctx, p, true)
		out.Lines = countLines(out)
		return out, nil
	}
	var v signs.View
	err := withFiles(ctx, p, func(fr *filesReader) error {
		if virtual, ok := fr.virtualRoot(in); ok {
			v = virtual
			return nil
		}
		snap, _ := fr.SnapshotForLook(ctx)
		var err error
		v, err = signs.LookFrom(signs.LookRequest{SignID: in.SignID, EntryID: in.EntryID, Tag: in.Tag, Kind: in.Kind,
			Within: in.Within, Depth: in.Depth, TaskType: in.TaskType}, snap)
		if err == nil && in.SignID == "" && in.EntryID == "" && in.Tag == "" && in.Kind == "" {
			v.Edges = append(v.Edges, fr.virtualRootEdges()...)
			v.Lines = 0
			v = withLines(v)
		}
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
		snap, byID := fr.SnapshotWithDocuments(ctx)
		o.RootSign = signRef{ID: "root", Title: fr.root}
		o.EdgeCount = signs.EdgeCountFrom(snap, "root")
		for _, e := range snap.Entries {
			if e.Kind != signs.DocumentsKind {
				o.EntryCount++
			}
		}
		for _, t := range fr.ix.Tags() {
			o.Tags = append(o.Tags, tagDef{ID: t.ID, Description: t.Description})
		}
		for _, d := range byID {
			if fr.Tier(ctx, d) == "stale" {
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

// searchFiles is search over the checkout's files, see filesview.Reader.SearchHits. A miss opens a gap as it does anywhere.
func searchFiles(ctx context.Context, p *project.Project, in searchIn, limit int) (searchOut, error) {
	out := searchOut{Hits: []searchHit{}}
	err := withFiles(ctx, p, func(fr *filesReader) error {
		read, err := trail.FullReadIDs(ctx, p.DB(), in.SessionID)
		if err != nil {
			return err
		}
		for _, h := range fr.SearchHits(ctx, in.Query, limit) {
			hit := searchHit{Hit: h}
			if d, _, err := fr.Resolve(h.EntryID); err == nil && typedDir(d) {
				hit.State, hit.Vouch = fr.ix.Label(d), fr.ix.Vouch(d)
			} else if err == nil && d.Dir == "entries" {
				for _, c := range fr.Chain(d) {
					hit.Requires = append(hit.Requires, prereqRef{entryRef: entryRef{c.ID, c.Title, fr.Tier(ctx, c), c.ReadWhen}, Read: read[c.ID]})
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
	for _, d := range fr.LiveEntries() {
		sign := fr.SignOf(d, known)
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

// recapTitles names what an agent had read from the files of checkout (the primary when empty), for trail.TakeRecap: entries, plans, roadmap items, decisions and spec sections, whatever Resolve finds, by the title they carry now. A section shows as the document's title, a colon and its heading.
func recapTitles(p *project.Project, checkout string) func([]string) map[string]string {
	return func(targets []string) map[string]string {
		out := map[string]string{}
		_ = p.Index(checkout, func(ix *index.Index) error {
			for _, t := range targets {
				d, sec, err := ix.Resolve(t)
				if err != nil || d == nil || d.Title == "" {
					continue
				}
				out[t] = d.Title
				if sec != nil && sec.Heading != "" {
					out[t] += ": " + sec.Heading
				}
			}
			return nil
		})
		return out
	}
}
