package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/signs"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// filesMode reports whether the browser's checkout, the primary unless the page's selector names another bound one, keeps its map in its own .trail/ files; its read pages then come from there, and filesRoutes write them.
func (a *api) filesMode() bool { return a.proj != nil && a.proj.StoreOf(a.checkout) == view.StoreFiles }

// withFiles runs fn on the primary checkout's index, locked while it runs.
func (a *api) withFiles(fn func(*filesview.Reader) error) error {
	return a.proj.Index(a.checkout, func(ix *index.Index) error {
		base := a.proj.Checker()
		return fn(filesview.New(ix, anchor.Checker{Repo: ix.Root, Fetcher: base.Fetcher, Paths: base.Paths}, filepath.Base(a.proj.Repo())))
	})
}

type problemRow struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Msg      string `json:"msg"`
}

// problems lists what is wrong with the primary checkout's .trail/ files: a file that does not parse is named with its path and line while the rest of the map still loads. A project whose map is in the database has none.
func (a *api) problems(r *http.Request) (any, error) {
	out := map[string]any{"problems": []problemRow{}, "errors": 0, "warnings": 0}
	if !a.filesMode() {
		return out, nil
	}
	rows := []problemRow{}
	nerr, nwarn := 0, 0
	err := a.withFiles(func(fr *filesview.Reader) error {
		for _, p := range fr.Ix.Problems() {
			rows = append(rows, problemRow{p.Path, p.Line, p.Rule, string(p.Severity), p.Msg})
			if p.Severity == doc.Error {
				nerr++
			} else {
				nwarn++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out["problems"], out["errors"], out["warnings"] = rows, nerr, nwarn
	return out, nil
}

// modified is when the entry's file last changed on disk, as the other pages write a time; a file that cannot be read has none. The file's hash is the etag, not a time.
func (a *api) modified(d *doc.Doc) string {
	fi, err := os.Stat(filepath.Join(a.checkout, filepath.FromSlash(d.Path)))
	if err != nil {
		return ""
	}
	return fi.ModTime().UTC().Format(time.RFC3339)
}

func (a *api) reads30d(ctx context.Context, id string) int {
	var n int
	a.st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE tool = 'read' AND result = 'ok' AND target = ? AND at >= ?`, id, since30()).Scan(&n)
	return n
}

// signEntryOf is an entry file as the browser lists it on a sign.
func (a *api) signEntryOf(ctx context.Context, fr *filesview.Reader, d *doc.Doc) signEntry {
	all, _ := fr.Check(ctx, d)
	if all == nil {
		all = []anchor.Anchor{}
	}
	tags := append([]string{}, d.Tags...)
	return signEntry{ID: d.ID, Title: d.Title, Kind: d.Kind, Tier: fr.Tier(ctx, d), ReadWhen: d.ReadWhen, Tags: tags, Body: d.Body,
		ChainLength: len(fr.Chain(d)), Anchors: all, Reads30d: a.reads30d(ctx, d.ID), UpdatedAt: a.modified(d)}
}

// mapFromFiles is the sign list and entry rows of the primary checkout for the map page.
func (a *api) mapFromFiles(ctx context.Context) ([]mapSign, []mapEntryRow, error) {
	var ss []mapSign
	var es []mapEntryRow
	err := a.withFiles(func(fr *filesview.Reader) error {
		known := fr.Known()
		ss = append(ss, mapSign{"root", "", fr.Root})
		for _, si := range fr.Ix.SignList() {
			ss = append(ss, mapSign{si.ID, si.Parent, si.Title})
		}
		for _, d := range fr.LiveEntries() {
			es = append(es, mapEntryRow{mapEntry: mapEntry{ID: d.ID, Title: d.Title, Kind: d.Kind, Tier: fr.Tier(ctx, d), Reads: a.reads30d(ctx, d.ID)},
				signID: fr.SignOf(d, known), tags: append([]string{}, d.Tags...)})
		}
		return nil
	})
	return ss, es, err
}

func (a *api) searchFiles(ctx context.Context, q string) (any, error) {
	hits := []any{}
	err := a.withFiles(func(fr *filesview.Reader) error {
		for _, h := range fr.SearchHits(ctx, q, 10) {
			hits = append(hits, h)
		}
		return nil
	})
	return map[string]any{"q": q, "hits": hits, "miss": len(hits) == 0}, err
}

func (a *api) tagsFiles(ctx context.Context) (any, error) {
	list := []tagRow{}
	err := a.withFiles(func(fr *filesview.Reader) error {
		uses := map[string]int{}
		for _, d := range fr.LiveEntries() {
			for _, t := range d.Tags {
				uses[t]++
			}
		}
		defined := map[string]string{}
		for _, t := range fr.Ix.Tags() {
			defined[t.ID] = t.Description
			list = append(list, tagRow{ID: t.ID, Description: t.Description, Defined: true, Uses: uses[t.ID]})
		}
		for t, n := range uses {
			if _, ok := defined[t]; !ok {
				list = append(list, tagRow{ID: t, Uses: n})
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Defined != list[j].Defined {
				return !list[i].Defined
			}
			if list[i].Uses != list[j].Uses {
				return list[i].Uses > list[j].Uses
			}
			return list[i].ID < list[j].ID
		})
		return nil
	})
	return map[string]any{"tags": list}, err
}

func (a *api) signFiles(ctx context.Context, id string) (any, error) {
	var out map[string]any
	err := a.withFiles(func(fr *filesview.Reader) error {
		snap, _ := fr.Snapshot(ctx)
		v, err := signs.LookFrom(signs.LookRequest{SignID: id, Depth: 1}, snap)
		var ref *trail.Refusal
		if errors.As(err, &ref) {
			return notFound("unknown sign")
		}
		if err != nil {
			return err
		}
		path := []pathStep{}
		for _, st := range fr.Ix.SignPath(id, fr.Root) {
			path = append(path, pathStep{st.ID, st.Title})
		}
		var openGaps int
		a.st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gaps WHERE state = 'open' AND sign_id = ?`, id).Scan(&openGaps)
		known := fr.Known()
		groups := []*kindGroup{}
		byKind := map[string]*kindGroup{}
		for _, d := range fr.LiveEntries() {
			if fr.SignOf(d, known) != id {
				continue
			}
			g := byKind[d.Kind]
			if g == nil {
				g = &kindGroup{Kind: d.Kind, Entries: []signEntry{}}
				byKind[d.Kind] = g
				groups = append(groups, g)
			}
			g.Entries = append(g.Entries, a.signEntryOf(ctx, fr, d))
		}
		sort.SliceStable(groups, func(i, j int) bool {
			oi, iok := kindOrder[groups[i].Kind]
			oj, jok := kindOrder[groups[j].Kind]
			if iok != jok {
				return iok
			}
			return oi < oj
		})
		out = map[string]any{"view": v, "path": path, "stale": snap.Stale(id), "open_gaps": openGaps, "groups": groups}
		return nil
	})
	return out, err
}

func (a *api) entryFiles(ctx context.Context, id string) (any, error) {
	var out map[string]any
	err := a.withFiles(func(fr *filesview.Reader) error {
		d, _, err := fr.Ix.Resolve(id)
		if err != nil || d.Dir != "entries" || d.Broken {
			return notFound("unknown entry")
		}
		known := fr.Known()
		sign := fr.SignOf(d, known)
		e := a.signEntryOf(ctx, fr, d)
		path := []pathStep{}
		for _, st := range fr.Ix.SignPath(sign, fr.Root) {
			path = append(path, pathStep{st.ID, st.Title})
		}
		chain := []string{}
		for _, c := range fr.Chain(d) {
			chain = append(chain, c.ID)
		}
		link := func(rel string, o *doc.Doc) linkRow {
			return linkRow{Relation: rel, ID: o.ID, Title: o.Title, Tier: fr.Tier(ctx, o)}
		}
		links, backlinks := []linkRow{}, []linkRow{}
		seeAlso := []string{}
		for _, rel := range []string{"requires", "supersedes", "see_also", "conflicts_with"} {
			for _, oid := range d.Links[rel] {
				if o, _, err := fr.Ix.Resolve(oid); err == nil && o.Dir == "entries" && !o.Broken {
					links = append(links, link(rel, o))
					if rel == "see_also" {
						seeAlso = append(seeAlso, o.ID)
					}
				}
			}
		}
		for _, o := range fr.Ix.Docs() {
			if o.Dir != "entries" || o.ID == d.ID || o.Broken {
				continue
			}
			for _, rel := range []string{"requires", "supersedes", "see_also", "conflicts_with"} {
				for _, oid := range o.Links[rel] {
					if oid != d.ID {
						continue
					}
					if rel == "see_also" || rel == "conflicts_with" {
						links = append(links, link(rel, o))
						if rel == "see_also" {
							seeAlso = append(seeAlso, o.ID)
						}
					} else {
						backlinks = append(backlinks, link(rel, o))
					}
				}
			}
		}
		forms := make([]anchorForm, 0, len(e.Anchors))
		for _, x := range e.Anchors {
			forms = append(forms, formOf(x))
		}
		requires := append([]string{}, d.Links["requires"]...)
		out = map[string]any{
			"entry": e, "etag": d.Hash, "text": doc.UnitHash(d), "staged": nil, "staged_copies": []stagedCopy{}, "requires": requires, "see_also": seeAlso,
			"form_anchors": forms, "sign_id": sign, "path": path, "created_at": d.Created, "superseded_by": "", "promoted_by": "",
			"decided_by": d.DecidedBy, "decided_at": d.DecidedAt, "chain": chain, "versions": []versionRow{}, "links": links, "backlinks": backlinks,
		}
		return nil
	})
	return out, err
}
