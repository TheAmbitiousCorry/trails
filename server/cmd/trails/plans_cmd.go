package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// typedDoc reports a plan, roadmap item or decision.
func typedDoc(d *doc.Doc) bool {
	return d.Dir == "plans" || d.Dir == "roadmap" || d.Dir == "decisions"
}

// stateTag is the bracketed state a list prints after a title: [live], [waiting], [finished], [replaced by plan:x], [superseded by decision:y], or the lane and rank of a roadmap item. A document that is not live never prints without it.
func stateTag(ix *index.Index, d *doc.Doc) string {
	s := ix.State(d)
	switch s {
	case "replaced":
		if by := relTargets(ix, d, "replaced_by"); by != "" {
			return "[replaced by " + by + "]"
		}
	case "superseded":
		if by := relTargets(ix, d, "superseded_by"); by != "" {
			return "[superseded by " + by + vouch(ix, d) + "]"
		}
	case "":
		return ""
	}
	return "[" + ix.Label(d) + vouch(ix, d) + "]"
}

// vouch is "; recorded by an agent, not confirmed by the owner" for a decision no owner's line confirms, to put inside a bracket.
func vouch(ix *index.Index, d *doc.Doc) string {
	if v := ix.Vouch(d); v != "" {
		return "; " + v
	}
	return ""
}

// relTargets joins the targets of every link of d under key, so a plan two plans replaced names both.
func relTargets(ix *index.Index, d *doc.Doc, key string) string {
	var out []string
	for _, r := range ix.Related(d) {
		if r.Key == key {
			out = append(out, r.Target)
		}
	}
	return strings.Join(out, ", ")
}

// stepsLine is "1 of 2 done; next: <the first step still open>".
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
	out := fmt.Sprintf("%d of %d steps done", done, len(d.Steps))
	if next != "" {
		out += "; next: " + clip(next, 80)
	}
	return out
}

// typeLabel is what a search hit prints for its size: the kind and where it stands.
func typeLabel(ix *index.Index, d *doc.Doc) string {
	kind := map[string]string{"plans": "plan", "roadmap": "roadmap", "decisions": "decision"}[d.Dir]
	return kind + ", " + ix.Label(d) + vouch(ix, d)
}

// relLines prints the typed links of a document, written and derived, one per line.
func relLines(ix *index.Index, d *doc.Doc, derivedOnly bool) []string {
	var out []string
	for _, r := range ix.Related(d) {
		if derivedOnly && !r.Derived {
			continue
		}
		out = append(out, r.String())
	}
	return out
}

// typedHead is the lines `trails outline` prints for a plan, roadmap item or decision under its title, and the same for a plain file's links.
func typedHead(ix *index.Index, d *doc.Doc) string {
	var b strings.Builder
	switch d.Dir {
	case "plans":
		fmt.Fprintf(&b, "  status: %s\n  steps: %s\n", ix.State(d), stepsLine(d))
	case "roadmap":
		fmt.Fprintf(&b, "  lane: %s, rank %d\n  outcome: %s\n  why: %s\n", d.Lane, d.Rank, d.Outcome, d.Why)
	case "decisions":
		fmt.Fprintf(&b, "  status: %s\n  decided by %s on %s\n  words: %s\n", ix.State(d), d.DecidedBy, d.DecidedAt, clip(strings.Join(strings.Fields(d.Words), " "), 300))
		if v := ix.Vouch(d); v != "" {
			fmt.Fprintf(&b, "  %s\n", v)
		}
	}
	for _, l := range relLines(ix, d, false) {
		fmt.Fprintf(&b, "  %s\n", l)
	}
	return b.String()
}

// lookList prints the plans, roadmap items or decisions the way `trails look plans|roadmap|decisions` shows them. It returns false for any other word.
func lookList(ix *index.Index, what string, stdout io.Writer) bool {
	var b strings.Builder
	switch what {
	case "plans":
		ds := ix.Typed("plans")
		if len(ds) == 0 {
			fmt.Fprintln(stdout, "no plans: they are files in .trail/plans/")
			return true
		}
		last := ""
		for _, d := range ds {
			if s := ix.State(d); s != last {
				fmt.Fprintf(&b, "%s\n", s)
				last = s
			}
			tail := stepsLine(d)
			if ix.State(d) == "replaced" || ix.State(d) == "finished" {
				tail = strings.TrimPrefix(stateTag(ix, d), "[")
				tail = strings.TrimSuffix(tail, "]")
				if tail == "finished" {
					tail = "finished, " + stepsLine(d)
				}
			}
			fmt.Fprintf(&b, "  %s  %s  (%s)\n    read_when: %s\n", d.Ref(), d.Title, tail, clip(d.ReadWhen, 160))
		}
	case "roadmap":
		ds := ix.Typed("roadmap")
		if len(ds) == 0 {
			fmt.Fprintln(stdout, "no roadmap items: they are files in .trail/roadmap/")
			return true
		}
		count := map[string]int{}
		for _, d := range ds {
			count[d.Lane]++
		}
		last := ""
		for _, d := range ds {
			if d.Lane != last {
				last = d.Lane
				switch d.Lane {
				case "now":
					fmt.Fprintf(&b, "now %d of %d\n", count["now"], ix.Settings.RoadmapNowCap)
				case "next":
					fmt.Fprintf(&b, "next %d of %d\n", count["next"], ix.Settings.RoadmapNextCap)
				case "later":
					fmt.Fprintf(&b, "later %d\n", count["later"])
				default:
					fmt.Fprintf(&b, "not in a lane (%q is not now, next or later; trails check names the file) %d\n", d.Lane, count[d.Lane])
				}
			}
			plan := ""
			for _, r := range ix.Related(d) {
				if r.Key == "plan" && r.Doc != nil {
					plan = fmt.Sprintf("  %s (%s)", r.Target, ix.State(r.Doc))
				}
			}
			fmt.Fprintf(&b, "  %d  %s  %s: %s%s\n", d.Rank, d.Ref(), d.Title, clip(d.Outcome, 120), plan)
		}
	case "decisions":
		ds := ix.Typed("decisions")
		if len(ds) == 0 {
			fmt.Fprintln(stdout, "no decisions: they are files in .trail/decisions/")
			return true
		}
		for _, d := range ds {
			fmt.Fprintf(&b, "%s  %s  %s\n  decided by %s on %s: %s\n", d.Ref(), d.Title, stateTag(ix, d), d.DecidedBy, d.DecidedAt, clip(strings.Join(strings.Fields(d.Words), " "), 160))
		}
	default:
		return false
	}
	out := b.String()
	if len(out) > searchBudget {
		cut := strings.LastIndex(out[:searchBudget-120], "\n")
		out = out[:cut+1] + "... the rest does not fit: trails search <words> finds one\n"
	}
	io.WriteString(stdout, out)
	return true
}
