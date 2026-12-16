package index

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// typed reports a plan, roadmap item or decision.
func typed(d *doc.Doc) bool {
	return d.Dir == "plans" || d.Dir == "roadmap" || d.Dir == "decisions"
}

// namespace is what a document is called in a link: the declared kind, so a file in the wrong folder still takes its kind's name and clashes with the real one. entry for any of the five entry kinds; "" for a file whose kind could not be read or a plain file.
func namespace(d *doc.Doc) string {
	// Everything under entries/ is an entry, an exported database entry of kind decision included; only the other folders take their namespace from the kind, so a file in the wrong one clashes with its namesake.
	if d.Dir == "entries" && d.Kind != "" {
		return "entry"
	}
	switch d.Kind {
	case "plan", "roadmap", "decision":
		return d.Kind
	case "":
		return ""
	}
	if d.Dir == "entries" {
		return "entry"
	}
	return ""
}

func key(d *doc.Doc) string { return namespace(d) + ":" + d.ID }

// Rel is one typed link seen from a document: one it writes (Out), or one another document writes to it, named by the inverse key (derived, never typed in this document).
type Rel struct {
	Key     string // replaces, roadmap, plan, changes, supersedes, or an inverse: replaced_by, superseded_by, changed_by
	Out     bool
	Derived bool
	Target  string   // the other end as a reference, or a path for code
	Doc     *doc.Doc // the other document, nil for code or a dangling link
}

func (r Rel) String() string {
	s := r.Key + " " + r.Target
	if r.Derived {
		s += " (derived)"
	}
	return s
}

var inverse = map[string]string{"replaces": "replaced_by", "supersedes": "superseded_by", "roadmap": "plan", "plan": "roadmap", "changes": "changed_by"}

// view is everything computed across files, rebuilt after a refresh changes something.
type view struct {
	byKey map[string]*doc.Doc // namespace:id, the first document by folder order
	clash map[*doc.Doc]bool   // the documents held back by id_clash
	out   map[*doc.Doc][]Rel
	in    map[*doc.Doc][]Rel
	plain map[string]*doc.Doc

	confirms []doc.Confirm          // every confirmation line on this checkout
	runs     []doc.ExportRun        // every export run in exports.jsonl
	exportOK func(doc.Confirm) bool // whether exports.jsonl lists a line that claims an export
}

func (ix *Index) view() *view {
	if ix.cache != nil {
		return ix.cache
	}
	v := &view{byKey: map[string]*doc.Doc{}, clash: map[*doc.Doc]bool{}, out: map[*doc.Doc][]Rel{}, in: map[*doc.Doc][]Rel{}, plain: map[string]*doc.Doc{}}
	ix.cache = v
	for _, lg := range ix.Logs() {
		v.confirms = append(v.confirms, lg.Confirms...)
	}
	for _, f := range ix.files {
		v.runs = append(v.runs, f.runs...)
	}
	v.exportOK = doc.ExportOK(v.runs)
	docs := ix.Docs()
	for _, d := range docs {
		switch {
		case d.Dir == "docs":
			v.plain[d.ID] = d
		case namespace(d) == "":
		case v.byKey[key(d)] == nil:
			v.byKey[key(d)] = d
		default:
			v.clash[d] = true
		}
	}
	for _, d := range docs {
		if !typed(d) || v.clash[d] {
			continue
		}
		for _, r := range d.Refs {
			target, tdoc := ix.resolveRef(v, r)
			if tdoc == d {
				continue // a link to itself derives nothing
			}
			v.out[d] = append(v.out[d], Rel{Key: r.Key, Out: true, Target: target, Doc: tdoc})
			if tdoc != nil {
				v.in[tdoc] = append(v.in[tdoc], Rel{Key: inverse[r.Key], Derived: true, Target: d.Ref(), Doc: d})
			}
		}
	}
	return v
}

// resolveRef finds what a link points at. It returns the link as a reference string and the document, nil for code, a dangling link or a section that is not there.
func (ix *Index) resolveRef(v *view, r doc.Ref) (string, *doc.Doc) {
	switch r.Kind {
	case "code":
		return r.String(), nil
	case "spec":
		d := v.plain[path.Clean(r.ID)]
		if d == nil {
			d = v.plain[path.Clean(r.ID)+".md"]
		}
		if d != nil && r.Frag != "" && d.Section(r.Frag) == nil {
			d = nil
		}
		return r.String(), d
	}
	d := v.byKey[r.Kind+":"+r.ID]
	if d != nil && r.Frag != "" && d.Section(r.Frag) == nil {
		d = nil
	}
	return r.String(), d
}

// Related lists the typed links of a document from both ends: the ones it writes, then the ones other documents write to it under the inverse key (replaced_by, superseded_by, changed_by, and plan or roadmap when only the other end typed it). A link both ends type shows once.
func (ix *Index) Related(d *doc.Doc) []Rel {
	v := ix.view()
	out := append([]Rel(nil), v.out[d]...)
	for _, r := range v.in[d] {
		dup := false
		for _, o := range out {
			dup = dup || (o.Key == r.Key && o.Doc == r.Doc)
		}
		if !dup {
			out = append(out, r)
		}
	}
	return out
}

// State is where a document stands: a plan's status (replaced as soon as another plan replaces it, whatever the file says), a decision's live or superseded, a roadmap item's lane. "" for anything else.
func (ix *Index) State(d *doc.Doc) string {
	v := ix.view()
	switch d.Dir {
	case "plans":
		for _, r := range v.in[d] {
			if r.Key == "replaced_by" {
				return "replaced"
			}
		}
		if d.Status == "" {
			return "unknown"
		}
		return d.Status
	case "decisions":
		for _, r := range v.in[d] {
			if r.Key == "superseded_by" {
				return "superseded"
			}
		}
		return "live"
	case "roadmap":
		return d.Lane
	}
	return ""
}

// Label is State with the rank of a roadmap item, what a list and a search hit print after the kind.
func (ix *Index) Label(d *doc.Doc) string {
	if d.Dir == "roadmap" {
		return fmt.Sprintf("%s #%d", d.Lane, d.Rank)
	}
	return ix.State(d)
}

var stateOrder = map[string]int{"live": 0, "waiting": 1, "finished": 2, "replaced": 3, "superseded": 3}

func (ix *Index) stateRank(d *doc.Doc) int {
	if n, ok := stateOrder[ix.State(d)]; ok {
		return n
	}
	return 4
}

// factor scales a search score by how alive the document is: a plan that is live outranks a finished one with the same words.
func (ix *Index) factor(d *doc.Doc) float64 {
	switch ix.State(d) {
	case "waiting":
		return 0.9
	case "finished":
		return 0.6
	case "replaced", "superseded":
		return 0.5
	case "next":
		return 0.95
	case "later":
		return 0.9
	}
	return 1
}

// Typed returns the plans, roadmap items or decisions that are loaded and served (dir is plan, roadmap or decisions). Plans come live first, then waiting, finished, replaced; roadmap items by lane and rank; decisions live first.
func (ix *Index) Typed(dir string) []*doc.Doc {
	v := ix.view()
	var out []*doc.Doc
	for _, d := range ix.Docs() {
		if d.Dir == dir && !v.clash[d] && namespace(d) != "" && !(d.Broken && d.Kind == "") {
			out = append(out, d)
		}
	}
	laneOrder := func(l string) int {
		switch l {
		case "now":
			return 0
		case "next":
			return 1
		case "later":
			return 2
		}
		return 3 // a lane check rejects sorts after the real ones, not among them
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if dir == "roadmap" {
			if laneOrder(a.Lane) != laneOrder(b.Lane) {
				return laneOrder(a.Lane) < laneOrder(b.Lane)
			}
			if a.Lane != b.Lane {
				return a.Lane < b.Lane
			}
			if a.Rank != b.Rank {
				return a.Rank < b.Rank
			}
			return a.ID < b.ID
		}
		if ra, rb := ix.stateRank(a), ix.stateRank(b); ra != rb {
			return ra < rb
		}
		return a.ID < b.ID
	})
	return out
}

// crossProblems are the problems that need more than one file: id_clash, dangling links, the lane caps, ranks, and the two ends of a link disagreeing.
func (ix *Index) crossProblems() []doc.Problem {
	v := ix.view()
	var out []doc.Problem
	add := func(d *doc.Doc, line int, rule string, sev doc.Severity, format string, a ...any) {
		if line < 1 {
			line = 1
		}
		out = append(out, doc.Problem{Path: d.Path, Line: line, Rule: rule, Severity: sev, Msg: fmt.Sprintf(format, a...)})
	}
	for d := range v.clash {
		first := v.byKey[key(d)]
		add(d, 1, "id_clash", doc.Error, "%s is also the id of %s, which is served; this file is held back and searchable by its path: rename one of them", key(d), first.Path)
	}
	for _, d := range ix.Docs() {
		if !typed(d) || v.clash[d] || (d.Broken && d.Kind == "") {
			continue
		}
		for _, r := range d.Refs {
			if (r.Kind == "plan" || r.Kind == "decision") && r.ID == d.ID && namespace(d) == r.Kind && (r.Key == "replaces" || r.Key == "supersedes") {
				add(d, r.Line, "self_ref", doc.Error, "%s names %s, the document it is in", r.Key, r.String())
				continue
			}
			if target, tdoc := ix.resolveRef(v, r); tdoc == nil && r.Kind != "code" {
				add(d, r.Line, "dangling_ref", doc.Error, "%s names %s, which is not %s on this checkout", r.Key, target, article(r.Kind))
			}
		}
	}
	out = append(out, ix.logProblems(v)...)
	out = append(out, ix.mergeProblems(v)...)
	out = append(out, ix.fanOutProblems()...)
	// a chain of replaces or supersedes that comes back to where it began leaves nothing live
	for _, d := range ix.Docs() {
		if !typed(d) || v.clash[d] {
			continue
		}
		for _, r := range v.out[d] {
			if (r.Key == "replaces" || r.Key == "supersedes") && r.Doc != nil && ix.leadsTo(v, r.Doc, d, map[*doc.Doc]bool{}) {
				add(d, ix.refLine(d, r), "link_cycle", doc.Error, "%s names %s, which leads back to this %s: a chain of %s must end, or every document in it reads as %s", r.Key, r.Target, strings.TrimSuffix(d.Dir, "s"), r.Key, map[string]string{"replaces": "replaced", "supersedes": "superseded"}[r.Key])
			}
		}
	}
	// plan status against the plans that replace it
	for _, d := range ix.Typed("plans") {
		by := ""
		for _, r := range v.in[d] {
			if r.Key == "replaced_by" {
				by = r.Target
			}
		}
		replaced := by != ""
		switch {
		case replaced && d.Status != "replaced" && d.Status != "":
			add(d, d.KeyLine["status"], "status_mismatch", doc.Warning, "status is %s but %s replaces this plan: set status: replaced", d.Status, by)
		case !replaced && d.Status == "replaced":
			add(d, d.KeyLine["status"], "replaced_by_missing", doc.Warning, "status is replaced but no plan lists it under replaces")
		}
	}
	// the two ends of plan and roadmap names
	for _, d := range ix.Typed("plans") {
		for _, r := range v.out[d] {
			if r.Key != "roadmap" || r.Doc == nil {
				continue
			}
			for _, back := range v.out[r.Doc] {
				if back.Key == "plan" && back.Doc != nil && back.Doc != d {
					add(d, d.KeyLine["roadmap"], "link_mismatch", doc.Warning, "roadmap names %s, which names %s as its plan", r.Target, back.Target)
				}
			}
		}
	}
	for _, d := range ix.Typed("roadmap") {
		for _, r := range v.out[d] {
			if r.Key != "plan" || r.Doc == nil {
				continue
			}
			for _, back := range v.out[r.Doc] {
				if back.Key == "roadmap" && back.Doc != nil && back.Doc != d {
					add(d, d.KeyLine["plan"], "link_mismatch", doc.Warning, "plan names %s, which names %s as its roadmap item", r.Target, back.Target)
				}
			}
		}
	}
	// lanes: caps, and ranks that do not order
	caps := map[string]int{"now": ix.Settings.RoadmapNowCap, "next": ix.Settings.RoadmapNextCap}
	byLane := map[string][]*doc.Doc{}
	for _, d := range ix.Typed("roadmap") {
		if d.Lane != "" {
			byLane[d.Lane] = append(byLane[d.Lane], d)
		}
	}
	for lane, items := range byLane {
		if c, ok := caps[lane]; ok && c > 0 && len(items) > c {
			for _, d := range items[c:] {
				add(d, d.KeyLine["lane"], "lane_cap", doc.Error, "lane %s holds %d items and the cap is %d: move this one to a later lane or finish another first", lane, len(items), c)
			}
		}
		for i := 1; i < len(items); i++ {
			if items[i].Rank == items[i-1].Rank && items[i].Rank > 0 {
				add(items[i], items[i].KeyLine["rank"], "dup_rank", doc.Warning, "rank %d is also the rank of %s in lane %s, so their order is by id", items[i].Rank, items[i-1].Ref(), lane)
			}
		}
	}
	return out
}

// logProblems are the problems of the append-only lines that need the documents: a line whose unit is on no document of this checkout (and, for a confirmation, whose words match none either, since trust follows the text through a rename), and a line that claims the export but is not in exports.jsonl.
func (ix *Index) logProblems(v *view) []doc.Problem {
	var out []doc.Problem
	units := map[doc.Unit]bool{}
	texts := map[string]bool{}
	for _, d := range ix.Docs() {
		if u := doc.UnitOf(d); u.Kind != "" && !v.clash[d] {
			units[u] = true
			texts[u.Kind+" "+doc.UnitHash(d)] = true
		}
	}
	orphan := func(path string, line int, u doc.Unit, what string) {
		out = append(out, doc.Problem{Path: path, Line: line, Rule: "orphan_line", Severity: doc.Warning,
			Msg: fmt.Sprintf("%s for %s, which is not on this checkout: it counts for nothing; delete the line, or the file if every line is like it", what, u)})
	}
	for _, lg := range ix.Logs() {
		for _, c := range lg.Confirms {
			if c.Export != "" && !v.exportOK(c) {
				out = append(out, doc.Problem{Path: c.Path, Line: c.Line, Rule: "export_refused", Severity: doc.Error,
					Msg: fmt.Sprintf("this line claims export run %s, but %s does not list it, so it did not come in with the export and counts for nothing: delete it", c.Export, doc.ExportsPath)})
				continue
			}
			if !units[c.Unit] && !texts[c.Unit.Kind+" "+c.Text] {
				orphan(c.Path, c.Line, c.Unit, "a confirmation")
			}
		}
		for _, c := range lg.Comments {
			if !units[c.Unit] {
				orphan(c.Path, c.Line, c.Unit, "a comment")
			}
		}
		for _, h := range lg.History {
			if !units[h.Unit] {
				orphan(h.Path, h.Line, h.Unit, "a history line")
			}
		}
	}
	return out
}

// mergeProblems are what two branches can each get right and a clean merge still gets wrong: a sign map.md does not list, one document superseded or replaced by two live ones, and a finished plan with a step left open.
func (ix *Index) mergeProblems(v *view) []doc.Problem {
	var out []doc.Problem
	warn := func(d *doc.Doc, line int, rule, format string, a ...any) {
		if line < 1 {
			line = 1
		}
		out = append(out, doc.Problem{Path: d.Path, Line: line, Rule: rule, Severity: doc.Warning, Msg: fmt.Sprintf(format, a...)})
	}
	if ix.signs != nil {
		for _, d := range ix.Docs() {
			if (d.Dir == "entries" || d.Dir == "decisions") && d.Sign != "" && d.Sign != "root" && !ix.signs[d.Sign] && !v.clash[d] {
				warn(d, d.KeyLine["sign"], "unknown_sign", "sign %s is not in .trail/map.md, often a sign renamed on another branch: file it under a sign the map lists, or add the sign", d.Sign)
			}
		}
	}
	twice := func(dir, rel, state, rule, verb string) {
		for _, d := range ix.Typed(dir) {
			var by []string
			for _, r := range v.in[d] {
				if r.Key == rel && r.Doc != nil && ix.State(r.Doc) == state {
					by = append(by, r.Target)
				}
			}
			if len(by) > 1 {
				warn(d, 1, rule, "%s %s it, and both are %s, usually one from each branch: keep one, and have it %s the other", strings.Join(by, " and "), verb, state, verb)
			}
		}
	}
	twice("decisions", "superseded_by", "live", "superseded_twice", "supersede")
	twice("plans", "replaced_by", "live", "replaced_twice", "replace")
	for _, d := range ix.Typed("plans") {
		if d.Status != "finished" {
			continue
		}
		for _, st := range d.Steps {
			if !st.Done {
				warn(d, st.Line, "open_steps", "this plan is finished but the step %q is open, often a step added on another branch: tick it, or set the status back to live", st.Text)
			}
		}
	}
	return out
}

// leadsTo reports whether following replaces and supersedes links from `from` reaches `to`.
func (ix *Index) leadsTo(v *view, from, to *doc.Doc, seen map[*doc.Doc]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	for _, r := range v.out[from] {
		if (r.Key == "replaces" || r.Key == "supersedes") && r.Doc != nil && ix.leadsTo(v, r.Doc, to, seen) {
			return true
		}
	}
	return false
}

// refLine is the file line of the key that wrote r.
func (ix *Index) refLine(d *doc.Doc, r Rel) int {
	for _, x := range d.Refs {
		if x.Key == r.Key && x.String() == r.Target {
			return x.Line
		}
	}
	return 1
}

func article(kind string) string {
	switch kind {
	case "entry", "spec":
		return "an " + kind
	}
	return "a " + kind
}

// codeCovers reports whether a code link names p: the file itself, or a folder that holds it (written with a slash, or an existing directory).
func (ix *Index) codeCovers(r doc.Ref, p string) bool {
	if r.Kind != "code" {
		return false
	}
	c := path.Clean(r.ID)
	if c == p {
		return true
	}
	if !strings.HasPrefix(p, c+"/") {
		return false
	}
	if strings.HasSuffix(r.ID, "/") {
		return true
	}
	fi, err := os.Stat(filepath.Join(ix.Root, filepath.FromSlash(c)))
	return err == nil && fi.IsDir()
}

// planHits finds the plans and decisions whose `changes:` name p, live before waiting and a finished or replaced one last.
func (ix *Index) planHits(p string) (plans, decisions []*doc.Doc) {
	for _, dir := range []string{"plans", "decisions"} {
		for _, d := range ix.Typed(dir) {
			for _, r := range d.Refs {
				if r.Key == "changes" && ix.codeCovers(r, p) {
					if dir == "plans" {
						plans = append(plans, d)
					} else {
						decisions = append(decisions, d)
					}
					break
				}
			}
		}
	}
	return plans, decisions
}

// NamesPath returns the `changes:` link of d that names p, as written (`code:server/billing/`), "" when none does.
func (ix *Index) NamesPath(d *doc.Doc, p string) string {
	p = path.Clean(filepath.ToSlash(p))
	for _, r := range d.Refs {
		if r.Key == "changes" && ix.codeCovers(r, p) {
			return r.String()
		}
	}
	return ""
}
