// Package signs computes a sign from its children and owns the fan-out cap. Nothing here is stored: a sign is a view.
package signs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

const MaxDepth = 3

type LookRequest struct {
	SignID   string
	EntryID  string
	Tag      string
	Kind     string
	Within   string
	Depth    int
	TaskType string
}

// Edge is one row of a sign. Type is sign, entry, group (several entries of one kind) or folded.
type Edge struct {
	Type     string   `json:"type"`
	ID       string   `json:"id,omitempty"`
	Title    string   `json:"title"`
	ReadWhen string   `json:"read_when,omitempty"`
	Scent    []string `json:"scent,omitempty"`
	Tier     string   `json:"tier,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	// State is where a plan, roadmap item or decision stands: live, finished, "now #10"; empty for an entry.
	State       string `json:"state,omitempty"`
	WordCount   int    `json:"word_count,omitempty"`
	ChildCount  int    `json:"child_count,omitempty"`
	StaleCount  int    `json:"stale_count,omitempty"`
	MatchCount  int    `json:"match_count,omitempty"`
	MemberCount int    `json:"member_count,omitempty"`
	Folded      bool   `json:"folded,omitempty"`
	FoldedCount int    `json:"folded_count,omitempty"`
	Children    *View  `json:"children,omitempty"`
}

// View is a sign as an agent sees it. Lines is set on the top-level view only.
type View struct {
	SignID  string `json:"sign_id,omitempty"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Parent  string `json:"parent,omitempty"`
	Virtual bool   `json:"virtual,omitempty"`
	Edges   []Edge `json:"edges"`
	Lines   int    `json:"lines,omitempty"`
}

// Look returns the sign named by the request, or a virtual sign when Tag or Kind is set.
func Look(ctx context.Context, db *sql.DB, req LookRequest) (View, error) {
	if req.Depth == 0 {
		req.Depth = 1
	}
	if req.Depth < 1 || req.Depth > MaxDepth {
		return View{}, &trail.Refusal{Rule: "depth_cap", Fix: "depth is 1 to 3; look at one sign, then descend"}
	}
	p, err := load(ctx, db)
	if err != nil {
		return View{}, err
	}
	limit, err := FanOutCap(ctx, db)
	if err != nil {
		return View{}, err
	}
	v, err := p.look(req, limit)
	if err != nil {
		return View{}, err
	}
	if err := fillStale(&v, func(sign string) (int, error) { return anchor.StaleCount(ctx, db, sign) }); err != nil {
		return View{}, err
	}
	return sized(v), nil
}

// SignSpec is a sign of a map that does not live in the database; the first one with no parent is the root.
type SignSpec struct{ ID, ParentID, Title string }

// EntrySpec is a live entry of such a map. Text is its plain text, one paragraph a line.
type EntrySpec struct {
	ID, SignID, Kind, Title, ReadWhen string
	Tags                              []string
	Text                              string
}

// Snapshot is a whole map handed over in memory, for a checkout whose map is its own .trail/ files. Tier and Stale are asked only for what the view shows: Tier for an entry shown as an edge, Stale for a sign shown as an edge, so a call pays for the anchors it displays.
type Snapshot struct {
	Signs   []SignSpec
	Entries []EntrySpec
	Cap     int
	Tier    func(entryID string) string
	Stale   func(signID string) int
}

// LookFrom is Look over a snapshot, with the same view, rules and refusals.
func LookFrom(req LookRequest, s Snapshot) (View, error) {
	if req.Depth == 0 {
		req.Depth = 1
	}
	if req.Depth < 1 || req.Depth > MaxDepth {
		return View{}, &trail.Refusal{Rule: "depth_cap", Fix: "depth is 1 to 3; look at one sign, then descend"}
	}
	p := &project{signs: map[string]*signRow{}, kids: map[string][]string{}, bySign: map[string][]*entryRow{}, df: map[string]int{}}
	for _, sp := range s.Signs {
		p.signs[sp.ID] = &signRow{sp.ID, sp.ParentID, sp.Title}
		if sp.ParentID != "" {
			p.kids[sp.ParentID] = append(p.kids[sp.ParentID], sp.ID)
		}
	}
	for _, es := range s.Entries {
		e := &entryRow{ID: es.ID, SignID: es.SignID, Kind: es.Kind, Title: es.Title, ReadWhen: es.ReadWhen, Tags: es.Tags, Text: es.Text}
		e.Words = len(strings.Fields(e.Text))
		e.terms = countTerms(e.Text)
		for t := range e.terms {
			p.df[t]++
		}
		p.entries = append(p.entries, e)
		p.bySign[e.SignID] = append(p.bySign[e.SignID], e)
	}
	p.tier = s.Tier
	limit := s.Cap
	if limit < 1 {
		limit = defaultFanOutCap
	}
	v, err := p.look(req, limit)
	if err != nil {
		return View{}, err
	}
	if err := fillStale(&v, func(sign string) (int, error) { return s.Stale(sign), nil }); err != nil {
		return View{}, err
	}
	return sized(v), nil
}

// EdgeCountFrom is the number of edges signID holds for the cap in a snapshot.
func EdgeCountFrom(s Snapshot, signID string) int {
	p := &project{signs: map[string]*signRow{}, kids: map[string][]string{}, bySign: map[string][]*entryRow{}}
	for _, sp := range s.Signs {
		p.signs[sp.ID] = &signRow{sp.ID, sp.ParentID, sp.Title}
		if sp.ParentID != "" {
			p.kids[sp.ParentID] = append(p.kids[sp.ParentID], sp.ID)
		}
	}
	for _, es := range s.Entries {
		e := &entryRow{ID: es.ID, SignID: es.SignID, Kind: es.Kind, Title: es.Title, Tags: es.Tags}
		p.bySign[e.SignID] = append(p.bySign[e.SignID], e)
	}
	return len(p.units(signID))
}

func sized(v View) View {
	b, _ := json.MarshalIndent(v, "", "  ")
	v.Lines = strings.Count(string(b), "\n") + 1
	return v
}

// look resolves the request against the tree in memory.
func (p *project) look(req LookRequest, limit int) (View, error) {
	if req.Tag != "" || req.Kind != "" {
		return p.virtual(req, limit)
	}
	id := req.SignID
	if id == "" && req.EntryID != "" {
		for _, e := range p.entries {
			if e.ID == req.EntryID {
				id = e.SignID
			}
		}
		if id == "" {
			return View{}, &trail.Refusal{Rule: "unknown_entry", Fix: "entry ids come from a sign; check the id"}
		}
	}
	if id == "" {
		for sid, s := range p.signs {
			if s.ParentID == "" {
				id = sid
				break
			}
		}
	}
	if p.signs[id] == nil {
		return View{}, &trail.Refusal{Rule: "unknown_sign", Fix: "sign ids come from the orient view or a sign's edges; check the id"}
	}
	return p.view(id, req.Depth, req.TaskType), nil
}

// summaryLine is the first paragraph of the summary entry directly under the sign, else the sign's title.
func (p *project) summaryLine(signID string) (string, *entryRow) {
	for _, e := range p.bySign[signID] {
		if e.Kind == "summary" {
			return firstParagraph(e.Text, p.signs[signID].Title), e
		}
	}
	return p.signs[signID].Title, nil
}

// firstParagraph is the one rule for a summary line, shared by look and the path a read carries.
func firstParagraph(text, title string) string {
	line, _, _ := strings.Cut(text, "\n")
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	return title
}

func (p *project) view(signID string, depth int, taskType string) View {
	s := p.signs[signID]
	summary, _ := p.summaryLine(signID)
	v := View{SignID: s.ID, Title: s.Title, Summary: summary, Edges: []Edge{}}
	if par := p.signs[s.ParentID]; par != nil {
		v.Parent = par.Title
	}

	type candidate struct {
		edge    Edge
		members []*entryRow
	}
	var cands []candidate
	for _, k := range p.kids[signID] {
		e := p.signEdge(k)
		if depth > 1 {
			child := p.view(k, depth-1, taskType)
			e.Children = &child
		}
		cands = append(cands, candidate{e, p.subtree(k)})
	}
	byKind := map[string][]*entryRow{}
	var kinds []string
	for _, e := range p.bySign[signID] {
		if _, ok := byKind[e.Kind]; !ok {
			kinds = append(kinds, e.Kind)
		}
		byKind[e.Kind] = append(byKind[e.Kind], e)
	}
	for _, kind := range kinds {
		ms := byKind[kind]
		if len(ms) == 1 {
			cands = append(cands, candidate{entryEdge(p, ms[0]), ms})
			continue
		}
		cands = append(cands, candidate{Edge{
			Type: "group", Kind: kind, Title: fmt.Sprintf("%d %s", len(ms), kindName(kind)),
			ReadWhen: fmt.Sprintf("look(kind: %s, within: %s) lists them", kind, signID),
			Scent:    p.scent(ms), MemberCount: len(ms),
		}, ms})
	}

	folded := 0
	for _, c := range cands {
		if taskType != "" && !anyTagged(c.members, taskType) {
			folded++
			continue
		}
		v.Edges = append(v.Edges, c.edge)
	}
	if folded > 0 {
		v.Edges = append(v.Edges, Edge{
			Type: "folded", Folded: true, FoldedCount: folded,
			Title: fmt.Sprintf("%d more edges outside %s", folded, taskType),
		})
	}
	return v
}

// fillStale sets every sign edge's stale count from the anchor package, the one owner of what stale means.
func fillStale(v *View, count func(sign string) (int, error)) error {
	for i := range v.Edges {
		e := &v.Edges[i]
		if e.Type == "sign" {
			n, err := count(e.ID)
			if err != nil {
				return err
			}
			e.StaleCount = n
		}
		if e.Children != nil {
			if err := fillStale(e.Children, count); err != nil {
				return err
			}
		}
	}
	return nil
}

func anyTagged(es []*entryRow, tag string) bool {
	for _, e := range es {
		if hasTag(e.Tags, tag) {
			return true
		}
	}
	return false
}

func entryEdge(p *project, e *entryRow) Edge {
	return Edge{Type: "entry", ID: e.ID, Title: e.Title, ReadWhen: e.ReadWhen, Scent: p.scent([]*entryRow{e}),
		Tier: p.tierOf(e), Kind: e.Kind, WordCount: e.Words}
}

func (p *project) signEdge(id string) Edge {
	sub := p.subtree(id)
	e := Edge{Type: "sign", ID: id, Title: p.signs[id].Title, Scent: p.scent(sub),
		ChildCount: len(p.kids[id]) + len(p.bySign[id])}
	if _, sum := p.summaryLine(id); sum != nil {
		e.Tier, e.ReadWhen = p.tierOf(sum), sum.ReadWhen
	}
	return e
}

func (p *project) virtual(req LookRequest, limit int) (View, error) {
	if req.Within != "" && p.signs[req.Within] == nil {
		return View{}, &trail.Refusal{Rule: "unknown_sign", Fix: "within takes a sign id from the orient view or a sign's edges"}
	}
	var query []string
	if req.Tag != "" {
		query = append(query, "tag "+req.Tag)
	}
	if req.Kind != "" {
		query = append(query, "kind "+req.Kind)
	}
	var matches []*entryRow
	for _, e := range p.entries {
		if (req.Tag != "" && !hasTag(e.Tags, req.Tag)) || (req.Kind != "" && e.Kind != req.Kind) {
			continue
		}
		if req.Within != "" && !p.inSubtree(e.SignID, req.Within) {
			continue
		}
		matches = append(matches, e)
	}
	q := strings.Join(query, ", ")
	if req.Within != "" {
		q += " within " + p.signs[req.Within].Title
	}
	v := View{Title: q, Virtual: true, Edges: []Edge{},
		Summary: fmt.Sprintf("%d %s matching %s", len(matches), plural(len(matches), "entry", "entries"), q)}
	if req.Within != "" {
		v.Parent = p.signs[req.Within].Title
	}

	// A within query always lists its matches: the group edge's read_when promises them.
	if len(matches) <= limit || req.Within != "" {
		for _, e := range matches {
			v.Edges = append(v.Edges, entryEdge(p, e))
		}
		return v, nil
	}
	count := map[string]int{}
	var homes []string
	for _, e := range matches {
		if count[e.SignID] == 0 {
			homes = append(homes, e.SignID)
		}
		count[e.SignID]++
	}
	sort.SliceStable(homes, func(i, j int) bool { return count[homes[i]] > count[homes[j]] })
	for _, h := range homes {
		e := p.signEdge(h)
		e.MatchCount = count[h]
		v.Edges = append(v.Edges, e)
	}
	return v, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
