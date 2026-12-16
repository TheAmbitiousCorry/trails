package mcp

import (
	"context"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/signs"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// documentOut is what a read of a plan, roadmap item or decision adds to the entry shape: where it stands, what only its kind has, and its typed links from both ends.
type documentOut struct {
	State     string    `json:"state"`
	Lane      string    `json:"lane,omitempty"`
	Rank      int       `json:"rank,omitempty"`
	Outcome   string    `json:"outcome,omitempty"`
	Why       string    `json:"why,omitempty"`
	DecidedBy string    `json:"decided_by,omitempty"`
	DecidedAt string    `json:"decided_at,omitempty"`
	Words     string    `json:"words,omitempty"`
	Steps     []stepOut `json:"steps,omitempty"`
	Links     []linkOut `json:"links,omitempty"`
}

// stepOut is one task line of a plan; id is what plan_step takes.
type stepOut struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Done  bool   `json:"done"`
	Check string `json:"check"`
}

// linkOut is one typed link. A link the document writes keeps its key (replaces, roadmap, plan, changes, supersedes); one another document writes to it comes under the inverse key (replaced_by, superseded_by, changed_by) with derived true.
type linkOut struct {
	Rel     string `json:"rel"`
	Target  string `json:"target"`
	Derived bool   `json:"derived,omitempty"`
	Title   string `json:"title,omitempty"`
	State   string `json:"state,omitempty"`
}

func typedDir(d *doc.Doc) bool { return d.Dir == "plans" || d.Dir == "roadmap" || d.Dir == "decisions" }

func (fr *filesReader) document(d *doc.Doc) *documentOut {
	if !typedDir(d) {
		return nil
	}
	out := &documentOut{State: fr.ix.State(d), Lane: d.Lane, Rank: d.Rank, Outcome: d.Outcome, Why: d.Why, DecidedBy: d.DecidedBy, DecidedAt: d.DecidedAt, Words: d.Words}
	for _, s := range d.Steps {
		out.Steps = append(out.Steps, stepOut{ID: s.ID(), Text: s.Text, Done: s.Done, Check: s.Check})
	}
	for _, r := range fr.ix.Related(d) {
		l := linkOut{Rel: r.Key, Target: r.Target, Derived: r.Derived}
		if r.Doc != nil {
			l.Title, l.State = r.Doc.Title, fr.ix.Label(r.Doc)
		}
		out.Links = append(out.Links, l)
	}
	return out
}

// pathHit is one document that names a path, in the words trails look --path prints.
type pathHit struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	State    string `json:"state,omitempty"`
	ReadWhen string `json:"read_when,omitempty"`
	Names    string `json:"names,omitempty"`
	// Steps is a plan's progress, for a plan that is live or waiting.
	Steps string `json:"steps,omitempty"`
	// Decided and Words belong to a decision; Vouch says no owner confirmed it.
	DecidedBy string `json:"decided_by,omitempty"`
	DecidedAt string `json:"decided_at,omitempty"`
	Words     string `json:"words,omitempty"`
	Vouch     string `json:"vouch,omitempty"`
	Tier      string `json:"tier,omitempty"`
	Heading   string `json:"heading,omitempty"`
	Folder    bool   `json:"folder,omitempty"`
}

type pathOut struct {
	Path      string    `json:"path"`
	Summary   string    `json:"summary"`
	Plans     []pathHit `json:"plans"`
	Decisions []pathHit `json:"decisions"`
	Entries   []pathHit `json:"entries"`
	Sections  []pathHit `json:"sections"`
	Store     string    `json:"store,omitempty"`
	Lines     int       `json:"lines"`
}

// lookPath is look(path) for a checkout on files: the plans (live first, a finished or replaced one marked as such), the decisions, the live entries anchored there and the sections of the plain docs that mention the file or its folder. It is the answer of `trails look --path`, from the same index.
func lookPath(ctx context.Context, fr *filesReader, raw string) (pathOut, error) {
	rel, err := checkoutRel(fr.ix.Root, raw)
	if err != nil {
		return pathOut{}, err
	}
	h := fr.ix.LookPath(rel)
	out := pathOut{Path: rel, Plans: []pathHit{}, Decisions: []pathHit{}, Entries: []pathHit{}, Sections: []pathHit{}}
	for _, d := range h.Plans {
		hit := pathHit{ID: d.Ref(), Title: d.Title, State: fr.ix.State(d), ReadWhen: d.ReadWhen, Names: fr.ix.NamesPath(d, rel)}
		if hit.State == "live" || hit.State == "waiting" {
			hit.Steps = stepsLine(d)
		}
		out.Plans = append(out.Plans, hit)
	}
	for _, d := range h.Decisions {
		out.Decisions = append(out.Decisions, pathHit{ID: d.Ref(), Title: d.Title, State: fr.ix.State(d), ReadWhen: d.ReadWhen, Names: fr.ix.NamesPath(d, rel),
			DecidedBy: d.DecidedBy, DecidedAt: d.DecidedAt, Words: strings.Join(strings.Fields(d.Words), " "), Vouch: fr.ix.Vouch(d)})
	}
	for _, d := range h.Entries {
		if d.Dormant || d.Broken {
			continue
		}
		out.Entries = append(out.Entries, pathHit{ID: d.ID, Title: d.Title, ReadWhen: d.ReadWhen, Tier: fr.Tier(ctx, d)})
	}
	for _, sh := range h.Sections {
		out.Sections = append(out.Sections, pathHit{ID: sh.Doc.ID + "#" + sh.Section.ID, Title: sh.Doc.Title, Heading: strings.TrimSpace(sh.Section.Heading),
			Names: sh.Via, Folder: sh.Via != rel && sh.Via != rel+"/"})
	}
	if n := len(out.Plans) + len(out.Decisions) + len(out.Entries) + len(out.Sections); n == 0 {
		out.Summary = "nothing names " + rel
	} else {
		out.Summary = plural(n, "document names", "documents name") + " " + rel + ": read the ones that match your task"
	}
	return out, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// checkoutRel is a path as the checkout names it: relative to its top, clean, never leading out of it.
func checkoutRel(root, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if filepath.IsAbs(s) {
		r, err := filepath.Rel(root, s)
		if err != nil {
			return "", &trail.Refusal{Rule: "unsafe_path", Fix: s + " is not inside this checkout"}
		}
		s = r
	}
	s = path.Clean(filepath.ToSlash(s))
	if s == ".." || strings.HasPrefix(s, "../") || s == "" {
		return "", &trail.Refusal{Rule: "unsafe_path", Fix: raw + " is not inside this checkout; give a path relative to its top"}
	}
	return s, nil
}

// stepsLine is "1 of 3 steps done; next: <the first step still open>".
func stepsLine(d *doc.Doc) string {
	if len(d.Steps) == 0 {
		return "no steps"
	}
	done, next := 0, ""
	for _, s := range d.Steps {
		if s.Done {
			done++
		} else if next == "" {
			next = s.Text
		}
	}
	out := strconv.Itoa(done) + " of " + strconv.Itoa(len(d.Steps)) + " steps done"
	if next != "" {
		if r := []rune(next); len(r) > 80 {
			next = string(r[:80]) + "..."
		}
		out += "; next: " + next
	}
	return out
}

// virtualRoots are the two places plans and roadmap items hang, outside the root's edge count. A sign of map.md with the same id wins, so a project that has a "Plans" sign still reaches it.
const (
	plansRoot   = "plans"
	roadmapRoot = "roadmap"
)

func (fr *filesReader) virtualRootEdges() []signs.Edge {
	var out []signs.Edge
	for _, r := range []struct{ id, dir, title string }{{plansRoot, "plans", "Plans"}, {roadmapRoot, "roadmap", "Roadmap"}} {
		if n := len(fr.ix.Typed(r.dir)); n > 0 && !fr.Known()[r.id] {
			out = append(out, signs.Edge{Type: "sign", ID: r.id, Title: r.title, ChildCount: n,
				ReadWhen: "look(sign_id: " + r.id + ") lists them; they are outside the root's edge count"})
		}
	}
	return out
}

// virtualRoot is look(sign_id: plans) and look(sign_id: roadmap): every plan, live first, or every roadmap item by lane and rank, each with where it stands.
func (fr *filesReader) virtualRoot(in lookIn) (signs.View, bool) {
	dir := map[string]string{plansRoot: "plans", roadmapRoot: "roadmap"}[in.SignID]
	if dir == "" || in.EntryID != "" || in.Tag != "" || in.Kind != "" || fr.Known()[in.SignID] {
		return signs.View{}, false
	}
	title := map[string]string{"plans": "Plans", "roadmap": "Roadmap"}[dir]
	v := signs.View{SignID: in.SignID, Title: title, Parent: fr.root, Edges: []signs.Edge{}}
	for _, d := range fr.ix.Typed(dir) {
		v.Edges = append(v.Edges, signs.Edge{Type: "entry", ID: d.Ref(), Title: d.Title, ReadWhen: firstOf(d.ReadWhen, d.Outcome), Kind: d.Kind, State: fr.ix.Label(d)})
	}
	v.Summary = plural(len(v.Edges), title+" item", title+" items") + ": read one with read(entry_id)"
	return withLines(v), true
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func withLines(v signs.View) signs.View {
	v.Lines = 0
	v.Lines = countLines(v)
	return v
}
