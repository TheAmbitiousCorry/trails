package signs

import "github.com/TheAmbitiousCorry/trails/internal/trail"

// DocumentsKind is the one kind under which a sign's spec, plan, roadmap and decision documents count, so they are a single edge however many there are.
const DocumentsKind = "documents"

// FileSign is one sign of a checkout's .trail/map.md: its id, its parent's id ("" for the root) and its title.
type FileSign struct{ ID, Parent, Title string }

// FileEntry is one live entry file of a checkout: its id, sign, kind and tags. Dormant and superseded entries are off signs and are not given.
type FileEntry struct {
	ID, Sign, Kind string
	Tags           []string
}

// FileTree is a checkout's sign tree and live entries as its files hold them, so the fan-out cap and the split proposal apply the database's one rule (unitsOf, proposeSplit) to a map kept in files.
type FileTree struct{ p *project }

// NewFileTree builds the tree; signs must include the root, whose Parent is "".
func NewFileTree(signs []FileSign, entries []FileEntry) *FileTree {
	p := &project{signs: map[string]*signRow{}, kids: map[string][]string{}, bySign: map[string][]*entryRow{}, df: map[string]int{}}
	for _, s := range signs {
		p.signs[s.ID] = &signRow{ID: s.ID, ParentID: s.Parent, Title: s.Title}
		if s.Parent != "" {
			p.kids[s.Parent] = append(p.kids[s.Parent], s.ID)
		}
	}
	for _, e := range entries {
		r := &entryRow{ID: e.ID, SignID: e.Sign, Kind: e.Kind, Tags: e.Tags}
		p.entries = append(p.entries, r)
		p.bySign[e.Sign] = append(p.bySign[e.Sign], r)
	}
	return &FileTree{p: p}
}

// Has reports whether the tree holds the sign.
func (t *FileTree) Has(sign string) bool { return t.p.signs[sign] != nil }

// Edges is the number of edges sign holds for the cap.
func (t *FileTree) Edges(sign string) int { return len(t.p.units(sign)) }

// AddsEdge reports whether one more entry of kind under sign adds an edge: a kind not there yet, or the second summary, since a lone summary is the sign's own description.
func (t *FileTree) AddsEdge(sign, kind string) bool {
	n := 0
	for _, e := range t.p.bySign[sign] {
		if e.Kind == kind {
			n++
		}
	}
	if kind == "summary" {
		return n == 1
	}
	return n == 0
}

// CheckAdd refuses with split this fork when one more edge under sign would exceed limit, proposing groups as CheckFanOut does.
func (t *FileTree) CheckAdd(sign string, limit int) *trail.Refusal {
	us := t.p.units(sign)
	if len(us)+1 <= limit {
		return nil
	}
	return &trail.Refusal{Rule: "split this fork", Fix: t.p.proposeSplit(us, limit, "this sign already has")}
}

// CheckCreate is write_sign's cap check: the parent as it will stand after the move plus the new sign, and the new sign over what moves into it.
func (t *FileTree) CheckCreate(parent string, move map[string]bool, limit int) *trail.Refusal {
	var movedEntries, leftEntries []*entryRow
	for _, e := range t.p.bySign[parent] {
		if move[e.ID] {
			movedEntries = append(movedEntries, e)
		} else {
			leftEntries = append(leftEntries, e)
		}
	}
	var leftKids, movedKids []string
	for _, k := range t.p.kids[parent] {
		if move[k] {
			movedKids = append(movedKids, k)
		} else {
			leftKids = append(leftKids, k)
		}
	}
	if after := len(t.p.unitsOf(leftKids, leftEntries)) + 1; after > limit {
		return &trail.Refusal{Rule: "split this fork", Fix: t.p.proposeSplit(t.p.units(parent), limit, "this sign already has")}
	}
	if own := t.p.unitsOf(movedKids, movedEntries); len(own) > limit {
		return &trail.Refusal{Rule: "split this fork", Fix: t.p.proposeSplit(own, limit, "the new sign would hold")}
	}
	return nil
}
