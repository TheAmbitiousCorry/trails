package filesview

import (
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// Document is what a read of a plan, roadmap item or decision adds to the entry shape: where it stands, what only its kind has, and its typed links from both ends. The MCP's read and the browser's plan and roadmap pages both serve it.
type Document struct {
	State     string `json:"state"`
	Lane      string `json:"lane,omitempty"`
	Rank      int    `json:"rank,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Why       string `json:"why,omitempty"`
	DecidedBy string `json:"decided_by,omitempty"`
	DecidedAt string `json:"decided_at,omitempty"`
	Words     string `json:"words,omitempty"`
	Steps     []Step `json:"steps,omitempty"`
	Links     []Link `json:"links,omitempty"`
}

// Step is one task line of a plan; ID is what plan_step takes.
type Step struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Done  bool   `json:"done"`
	Check string `json:"check"`
}

// Link is one typed link. A link the document writes keeps its key (replaces, roadmap, plan, changes, supersedes); one another document writes to it comes under the inverse key (replaced_by, superseded_by, changed_by) with Derived true.
type Link struct {
	Rel     string `json:"rel"`
	Target  string `json:"target"`
	Derived bool   `json:"derived,omitempty"`
	Title   string `json:"title,omitempty"`
	State   string `json:"state,omitempty"`
}

// Typed reports whether d is a plan, roadmap item or decision.
func Typed(d *doc.Doc) bool { return d.Dir == "plans" || d.Dir == "roadmap" || d.Dir == "decisions" }

// DocumentOf is d's Document, nil for anything that is not a plan, roadmap item or decision.
func DocumentOf(ix *index.Index, d *doc.Doc) *Document {
	if !Typed(d) {
		return nil
	}
	out := &Document{State: ix.State(d), Lane: d.Lane, Rank: d.Rank, Outcome: d.Outcome, Why: d.Why, DecidedBy: d.DecidedBy, DecidedAt: d.DecidedAt, Words: d.Words}
	for _, s := range d.Steps {
		out.Steps = append(out.Steps, Step{ID: s.ID(), Text: s.Text, Done: s.Done, Check: s.Check})
	}
	for _, r := range ix.Related(d) {
		l := Link{Rel: r.Key, Target: r.Target, Derived: r.Derived}
		if r.Doc != nil {
			l.Title, l.State = r.Doc.Title, ix.Label(r.Doc)
		}
		out.Links = append(out.Links, l)
	}
	return out
}
