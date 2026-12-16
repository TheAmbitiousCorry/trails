// Package filesview answers what a reader needs of a checkout whose map is its own .trail/ files and that no single caller owns: whether an entry's anchors hold in that checkout now, the tier a reader sees, the entry's prerequisites, which entries show on signs and under which sign. The MCP and the browser both read through it, so the two never disagree about an entry. A Reader serves one call, holds the checkout's index locked while it lives and never touches the network: a url anchor is shown and not checked.
package filesview

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/drift"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/search"
	"github.com/TheAmbitiousCorry/trails/internal/signs"
)

// Reader reads one checkout's index for one call.
type Reader struct {
	Ix      *index.Index
	Checker anchor.Checker
	Root    string // the root sign's title
	// Private is this machine's private notes, served as `private:<id>` (mapwrite.ServedNotes). Only the MCP's serving path sets it, and only search, look and read look at it: the index never holds them, so nothing that counts, checks, lists or covers sees one.
	Private []*doc.Doc
	tiers   map[*doc.Doc]string
}

// New is a Reader over ix. checker must resolve paths in the checkout ix describes.
func New(ix *index.Index, checker anchor.Checker, root string) *Reader {
	return &Reader{Ix: ix, Checker: checker, Root: root, tiers: map[*doc.Doc]string{}}
}

// ToCheck is the anchor package's form of a committed anchor.
func ToCheck(a doc.Anchor) anchor.Anchor {
	x := anchor.Anchor{Type: a.Type, PathOrURL: a.Path, RangeStart: a.Start, RangeEnd: a.End, Hash: a.Hash}
	switch a.Type {
	case "url":
		x.PathOrURL = a.Value
	case "commit":
		x.PathOrURL, x.Hash = "", a.Value
	case "transcript":
		x.PathOrURL, x.Extra = "", a.Value
	case "produced_by":
		x.PathOrURL, x.Hash = a.ProducedBy["cmd"], a.ProducedBy["head"]
	}
	return x
}

// Check is each anchor of d with OK set to whether it holds in this checkout now, and the ones that do not. An anchor with no hash (written by hand) or of a kind from a newer format is shown and not checked, and so is a url anchor: it needs the network, and a Reader runs while the checkout's index is locked, so one slow page would stall every call in that checkout.
func (r *Reader) Check(ctx context.Context, d *doc.Doc) (all, failed []anchor.Anchor) {
	for _, a := range d.Anchors {
		x := ToCheck(a)
		ok := true
		_, hashed := doc.HashKinds[a.Type]
		if !a.Unchecked && !(hashed && a.Hash == "") && a.Type != "url" {
			held, err := r.Checker.Check(ctx, x)
			ok = held && err == nil
		}
		x.OK = ok
		if !ok {
			failed = append(failed, x)
		}
		all = append(all, x)
	}
	return all, failed
}

// Tier is what a reader sees for a document: "" for one that is not an entry or decision, dormant, stale when an anchor fails now, else what the committed confirmation lines say.
func (r *Reader) Tier(ctx context.Context, d *doc.Doc) string {
	if doc.UnitOf(d).Kind == "" {
		return ""
	}
	if doc.IsPrivate(d) {
		return "provisional"
	}
	if t, ok := r.tiers[d]; ok {
		return t
	}
	t := r.Ix.Trust(d).Tier()
	if d.Dormant {
		t = "dormant"
	} else if _, failed := r.Check(ctx, d); len(failed) > 0 {
		t = "stale"
	}
	r.tiers[d] = t
	return t
}

// Drift is why d, which someone confirmed, may no longer say what the code says: the findings of drift.Check against what its newest holding confirmation saw. It is nil for a unit nobody confirmed, for a dormant one and for a document that is not an entry or decision. It never changes Tier.
func (r *Reader) Drift(ctx context.Context, d *doc.Doc) []drift.Finding {
	if doc.UnitOf(d).Kind == "" || d.Dormant {
		return nil
	}
	t := r.Ix.Trust(d)
	if !t.Held {
		return nil
	}
	return drift.Check(ctx, r.Checker, drift.Default, d.Anchors, t.Seen)
}

// Resolve is Ix.Resolve plus the private notes: `private:<id>` names this machine's note and a bare id the committed entry, never the other way.
func (r *Reader) Resolve(ref string) (*doc.Doc, *doc.Section, error) {
	if strings.HasPrefix(ref, doc.PrivatePrefix) {
		for _, d := range r.Private {
			if d.ID == ref {
				return d, nil, nil
			}
		}
		return nil, nil, fmt.Errorf("there is no private note %s on this machine", ref)
	}
	return r.Ix.Resolve(ref)
}

// PrivateOn is the private notes anchored on p (relative to the checkout, clean). look(path) names them; they never count as coverage.
func (r *Reader) PrivateOn(p string) []*doc.Doc {
	var out []*doc.Doc
	for _, d := range r.Private {
		if index.AnchoredOn(d, p) {
			out = append(out, d)
		}
	}
	return out
}

// Chain is d's prerequisites from its requires links, transitively, depth first with the earliest first. A link to an entry the checkout lacks is skipped; trails check reports it.
func (r *Reader) Chain(d *doc.Doc) []*doc.Doc {
	visited := map[string]bool{d.ID: true}
	var out []*doc.Doc
	var visit func(cur *doc.Doc)
	visit = func(cur *doc.Doc) {
		for _, id := range cur.Links["requires"] {
			if visited[id] {
				continue
			}
			visited[id] = true
			x, _, err := r.Ix.Resolve(id)
			if err != nil || x.Dir != "entries" || x.Broken {
				continue
			}
			visit(x)
			out = append(out, x)
		}
	}
	if d.Dir == "entries" {
		visit(d)
	}
	return out
}

// LiveEntries are the entry files that show on signs: parsed, not dormant, oldest first as the database orders them.
func (r *Reader) LiveEntries() []*doc.Doc {
	var out []*doc.Doc
	for _, d := range r.Ix.Docs() {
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

// Known is the sign ids of map.md plus the root.
func (r *Reader) Known() map[string]bool {
	known := map[string]bool{"root": true}
	for _, si := range r.Ix.SignList() {
		known[si.ID] = true
	}
	return known
}

// SignOf is the sign an entry hangs under: the root for one with no sign or a sign map.md does not list (trails check reports that).
func (r *Reader) SignOf(d *doc.Doc, known map[string]bool) string {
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

// Snapshot is the checkout's map as the signs package takes it: the signs and the live entries.
func (fr *Reader) Snapshot(ctx context.Context) (signs.Snapshot, map[string]*doc.Doc) {
	return fr.snapshot(ctx, false)
}

// SnapshotForLook is SnapshotWithDocuments plus the private notes, each under its sign as an entry named `private:<id>`: what look shows. The counts of session_start and the coverage calls never take this one.
func (fr *Reader) SnapshotForLook(ctx context.Context) (signs.Snapshot, map[string]*doc.Doc) {
	s, byID := fr.snapshot(ctx, true)
	known := fr.Known()
	for _, d := range fr.Private {
		byID[d.ID] = d
		s.Entries = append(s.Entries, signs.EntrySpec{ID: d.ID, SignID: fr.SignOf(d, known), Kind: d.Kind, Title: d.Title, ReadWhen: d.ReadWhen,
			Tags: append([]string{}, d.Tags...), Text: paragraphs(d.Body)})
	}
	return s, byID
}

// SnapshotWithDocuments is Snapshot plus the live decisions, each as an entry of the kind signs.DocumentsKind under its sign and keyed by its ref (decision:<id>), so a sign shows them as one edge. Plans and roadmap items hang under no sign.
func (fr *Reader) SnapshotWithDocuments(ctx context.Context) (signs.Snapshot, map[string]*doc.Doc) {
	return fr.snapshot(ctx, true)
}

func (fr *Reader) snapshot(ctx context.Context, withDocs bool) (signs.Snapshot, map[string]*doc.Doc) {
	s := signs.Snapshot{Signs: []signs.SignSpec{{ID: "root", Title: fr.Root}}}
	known := map[string]bool{"root": true}
	for _, si := range fr.Ix.SignList() {
		s.Signs = append(s.Signs, signs.SignSpec{ID: si.ID, ParentID: si.Parent, Title: si.Title})
		known[si.ID] = true
	}
	byID := map[string]*doc.Doc{}
	signOf := map[string]string{}
	for _, d := range fr.LiveEntries() {
		sign := fr.SignOf(d, known)
		byID[d.ID] = d
		signOf[d.ID] = sign
		s.Entries = append(s.Entries, signs.EntrySpec{ID: d.ID, SignID: sign, Kind: d.Kind, Title: d.Title, ReadWhen: d.ReadWhen,
			Tags: append([]string{}, d.Tags...), Text: paragraphs(d.Body)})
	}
	if withDocs {
		for _, d := range fr.Ix.Typed("decisions") {
			if d.Broken || fr.Ix.State(d) != "live" {
				continue
			}
			byID[d.Ref()] = d
			s.Entries = append(s.Entries, signs.EntrySpec{ID: d.Ref(), SignID: fr.SignOf(d, known), Kind: signs.DocumentsKind, Title: d.Title, ReadWhen: d.ReadWhen,
				Tags: []string{}, Text: paragraphs(d.Words)})
		}
	}
	parent := map[string]string{}
	for _, sp := range s.Signs {
		parent[sp.ID] = sp.ParentID
	}
	s.Tier = func(id string) string {
		if d := byID[id]; d != nil {
			return fr.Tier(ctx, d)
		}
		return ""
	}
	s.Stale = func(sign string) int {
		n := 0
		for _, e := range s.Entries {
			for cur := e.SignID; cur != ""; cur = parent[cur] {
				if cur == sign {
					if fr.Tier(ctx, byID[e.ID]) == "stale" {
						n++
					}
					break
				}
			}
		}
		return n
	}
	s.Cap = fr.Ix.Settings.FanOutCap
	return s, byID
}

// SearchHits are the good matches of query across entries, plans, roadmap items, decisions and the sections of the docs folders, best first, at most limit, as the database's search shapes a hit. A dormant entry is never one. A section or plan has no tier and an empty sign path; its id is the ref `read` takes.
func (r *Reader) SearchHits(ctx context.Context, query string, limit int) []search.Hit {
	out := []search.Hit{}
	all, err := r.Ix.SearchWith(query, "", r.Private)
	if err != nil {
		return out
	}
	known := r.Known()
	for _, h := range all {
		if !h.Good || len(out) >= limit {
			continue
		}
		d := h.Doc
		if d.Dir == "entries" && (d.Dormant || d.Broken) {
			continue
		}
		hit := search.Hit{EntryID: h.Ref(), Title: d.Title, ReadWhen: d.ReadWhen, Kind: d.Kind, SignPath: []string{}}
		if h.Section != nil {
			hit.Title = strings.TrimSpace(h.Section.Heading)
			hit.Kind = "spec"
		}
		if hit.Kind == "" {
			hit.Kind = "spec"
		}
		if d.Dir == "entries" {
			hit.Tier = r.Tier(ctx, d)
			for _, st := range r.Ix.SignPath(r.SignOf(d, known), r.Root) {
				hit.SignPath = append(hit.SignPath, st.Title)
			}
		}
		out = append(out, hit)
	}
	return out
}
