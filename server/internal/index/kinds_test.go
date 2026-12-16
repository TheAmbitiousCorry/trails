package index

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const planRepo = "testdata/planrepo"

func refs(t *testing.T, h Hits) (plans, decisions []string) {
	t.Helper()
	for _, d := range h.Plans {
		plans = append(plans, d.Ref())
	}
	for _, d := range h.Decisions {
		decisions = append(decisions, d.Ref())
	}
	return
}

func problemsBy(ix *Index) map[string][]string {
	got := map[string][]string{}
	for _, p := range ix.Problems() {
		got[p.Path] = append(got[p.Path], fmt.Sprintf("%s:%d", p.Rule, p.Line))
	}
	for k := range got {
		sort.Strings(got[k])
	}
	return got
}

func TestPlanRepoIsClean(t *testing.T) {
	ix := load(t, planRepo)
	if ps := ix.Problems(); len(ps) != 0 {
		t.Fatalf("problems: %v", ps)
	}
	if n := len(ix.Docs()); n != 10 {
		t.Fatalf("docs: %d", n)
	}
	if ix.Settings.RoadmapNowCap != 3 || ix.Settings.RoadmapNextCap != 8 {
		t.Fatalf("caps: %+v", ix.Settings)
	}
}

func TestSettingsCapsDefaultAndReportBadValues(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "x\n")
	st, ps := LoadSettings(root)
	if len(ps) != 0 || st.RoadmapNowCap != 3 || st.RoadmapNextCap != 8 {
		t.Fatalf("defaults: %+v %v", st, ps)
	}
	write(t, root, ".trail/settings.yml", "roadmap_now_cap: 5\nroadmap_next_cap: lots\n")
	st, ps = LoadSettings(root)
	if st.RoadmapNowCap != 5 || len(ps) != 1 || ps[0].Rule != "bad_setting" || ps[0].Line != 2 {
		t.Fatalf("bad cap: %+v %v", st, ps)
	}
}

func TestRelatedFromBothEnds(t *testing.T) {
	ix := load(t, planRepo)
	rel := func(ref string) string {
		d, _, err := ix.Resolve(ref)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range ix.Related(d) {
			out = append(out, r.String())
		}
		return strings.Join(out, " | ")
	}
	// the old plan never types replaced_by: it is derived from the new plan's replaces
	if got := rel("plan:void-only"); !strings.Contains(got, "replaced_by plan:credit-notes (derived)") {
		t.Errorf("void-only: %s", got)
	}
	// the waiting plan types roadmap:, the roadmap item does not type plan: back
	if got := rel("roadmap:ledger-export"); !strings.Contains(got, "plan plan:ledger-export (derived)") {
		t.Errorf("roadmap ledger-export: %s", got)
	}
	// both ends typed: one line, not two
	if got := rel("plan:credit-notes"); strings.Count(got, "roadmap:credit-notes") != 1 || !strings.Contains(got, "replaces plan:void-only") {
		t.Errorf("credit-notes plan: %s", got)
	}
	if got := rel("decision:void-by-edit"); !strings.Contains(got, "superseded_by decision:credit-notes-are-documents (derived)") {
		t.Errorf("void-by-edit: %s", got)
	}
	if got := rel("plan:credit-notes"); !strings.Contains(got, "changed_by decision:credit-notes-are-documents (derived)") {
		t.Errorf("a decision that changes the plan shows on the plan: %s", got)
	}
	st := map[string]string{"plan:void-only": "replaced", "plan:credit-notes": "live", "plan:ledger-export": "waiting",
		"decision:void-by-edit": "superseded", "decision:credit-notes-are-documents": "live", "roadmap:dark-mode": "later"}
	for ref, want := range st {
		d, _, _ := ix.Resolve(ref)
		if got := ix.State(d); got != want {
			t.Errorf("State(%s) = %q, want %q", ref, got, want)
		}
	}
}

func TestResolveTypedRefsAndNoBareCollision(t *testing.T) {
	ix := load(t, planRepo)
	for _, ok := range []string{"plan:credit-notes", "roadmap:credit-notes", "decision:void-by-edit", "plan:credit-notes#steps", "docs/context/billing.md#voiding", "spec:docs/context/billing.md#voiding"} {
		if _, _, err := ix.Resolve(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	d, s, _ := ix.Resolve("plan:credit-notes#steps")
	if d.Dir != "plans" || s == nil || s.ID != "steps" {
		t.Errorf("section: %+v %+v", d, s)
	}
	for _, bad := range []string{"credit-notes", "plan:nope", "plan:credit-notes#nope", "decision:credit-notes", "entry:credit-notes"} {
		if _, _, err := ix.Resolve(bad); err == nil {
			t.Errorf("%q resolved", bad)
		}
	}
}

func TestLookPathNamesLivePlanBeforeWaitingAndSaysFinished(t *testing.T) {
	ix := load(t, planRepo)
	h := ix.LookPath("server/billing/void.go")
	plans, decisions := refs(t, h)
	if got := strings.Join(plans, " "); got != "plan:credit-notes plan:ledger-export plan:void-only" {
		t.Errorf("plans: %s", got)
	}
	if got := strings.Join(decisions, " "); got != "decision:credit-notes-are-documents decision:void-by-edit" {
		t.Errorf("decisions: %s", got)
	}
	if len(h.Sections) != 1 || h.Sections[0].Section.ID != "voiding" {
		t.Errorf("sections: %+v", h.Sections)
	}
	var states []string
	for _, p := range h.Plans {
		states = append(states, ix.State(p))
	}
	if strings.Join(states, " ") != "live waiting replaced" {
		t.Errorf("states %v", states)
	}
	// another file in the folder: only what names the folder
	h = ix.LookPath("server/billing/other.go")
	plans, decisions = refs(t, h)
	if strings.Join(plans, " ") != "plan:credit-notes" || strings.Join(decisions, " ") != "decision:credit-notes-are-documents" {
		t.Errorf("folder only: %v %v", plans, decisions)
	}
	if h := ix.LookPath("server/elsewhere/x.go"); len(h.Plans)+len(h.Decisions) != 0 {
		t.Errorf("unrelated path matched: %+v", h)
	}
}

func TestOnlyFindsPlansThatNameTheFolderOrTheFile(t *testing.T) {
	root := copyTree(t, planRepo)
	for _, p := range []string{"server/billing/void.go", "server/billing/other.go"} {
		full := load(t, root).LookPath(p)
		only := New(root).Only(p)
		if _, err := only.Refresh(); err != nil {
			t.Fatal(err)
		}
		a, b := refsOf(full), refsOf(only.LookPath(p))
		if a != b {
			t.Errorf("%s: full %q, only %q", p, a, b)
		}
		if a == "" {
			t.Errorf("%s found nothing", p)
		}
	}
}

func refsOf(h Hits) string {
	var out []string
	for _, d := range h.Plans {
		out = append(out, d.Ref())
	}
	for _, d := range h.Decisions {
		out = append(out, d.Ref())
	}
	return strings.Join(out, " ")
}

func TestProblemsAcrossFiles(t *testing.T) {
	root := copyTree(t, planRepo)
	// a plan and a roadmap item that name things that are not there
	write(t, root, ".trail/plans/dangling.md", "---\nkind: plan\ntitle: D\nread_when: r\nstatus: live\nreplaces: [plan:ghost]\nroadmap: roadmap:ghost\nchanges: [spec:docs/context/billing.md#nope, spec:docs/context/none.md, decision:ghost]\n---\n")
	// the same id as a plan, written as a plan in the roadmap folder
	write(t, root, ".trail/roadmap/credit-notes-twin.md", "---\nkind: roadmap\ntitle: T\nlane: later\nrank: 30\noutcome: o\nwhy: w\n---\n")
	write(t, root, ".trail/roadmap/void-only.md", "---\nkind: plan\ntitle: T\nlane: later\nrank: 40\noutcome: o\nwhy: w\n---\n")
	// two more items in now: the cap is 3, and a repeated rank
	write(t, root, ".trail/roadmap/a-now.md", "---\nkind: roadmap\ntitle: A\nlane: now\nrank: 20\noutcome: o\nwhy: w\n---\n")
	write(t, root, ".trail/roadmap/b-now.md", "---\nkind: roadmap\ntitle: B\nlane: now\nrank: 30\noutcome: o\nwhy: w\n---\n")
	write(t, root, ".trail/roadmap/c-now.md", "---\nkind: roadmap\ntitle: C\nlane: now\nrank: 30\noutcome: o\nwhy: w\n---\n")
	// a plan that points at a roadmap item that points elsewhere; a replaced status nobody earned
	write(t, root, ".trail/plans/mismatch.md", "---\nkind: plan\ntitle: M\nread_when: r\nstatus: replaced\nroadmap: roadmap:invoice-pdf\n---\n")
	write(t, root, ".trail/roadmap/invoice-pdf.md", "---\nkind: roadmap\ntitle: Invoice PDF\nlane: next\nrank: 20\noutcome: o\nwhy: w\nplan: plan:ledger-export\n---\n")
	write(t, root, ".trail/plans/selfish.md", "---\nkind: plan\ntitle: S\nread_when: r\nstatus: live\nreplaces: [plan:selfish]\n---\n")
	// the old plan's status says live although credit-notes replaces it
	write(t, root, ".trail/plans/void-only.md", strings.Replace(read(t, root, ".trail/plans/void-only.md"), "status: replaced", "status: live", 1))
	got := problemsBy(load(t, root))
	want := map[string][]string{
		".trail/plans/dangling.md":      {"dangling_ref:6", "dangling_ref:7", "dangling_ref:8", "dangling_ref:8", "dangling_ref:8"},
		".trail/roadmap/void-only.md":   {"bad_kind:2", "id_clash:1"},
		".trail/roadmap/invoice-pdf.md": {"link_mismatch:8"},
		".trail/roadmap/c-now.md":       {"dup_rank:5", "lane_cap:4"},
		".trail/plans/mismatch.md":      {"link_mismatch:6", "replaced_by_missing:5"},
		".trail/plans/selfish.md":       {"self_ref:6"},
		".trail/plans/void-only.md":     {"status_mismatch:5"},
	}
	for path, rules := range want {
		if strings.Join(got[path], " ") != strings.Join(rules, " ") {
			t.Errorf("%s: got %v, want %v", path, got[path], rules)
		}
	}
	for path, rules := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("unexpected problems in %s: %v", path, rules)
		}
	}
	ix := load(t, root)
	if d, _, err := ix.Resolve("plan:void-only"); err != nil || d.Dir != "plans" {
		t.Errorf("the first by directory order must be served: %v %v", d, err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOneBrokenFilePerKindProblemTheRestStillLoad(t *testing.T) {
	root := copyTree(t, planRepo)
	bad := map[string]string{
		".trail/plans/b1.md":     "---\nkind: plan\ntitle: T\nread_when: r\nstatus: paused\n---\n",
		".trail/plans/b2.md":     "---\nkind: plan\ntitle: T\nread_when: r\nstatus: live\n---\n- [ ] no check\n",
		".trail/roadmap/b3.md":   "---\nkind: roadmap\ntitle: T\nlane: soon\nrank: 10\noutcome: o\nwhy: w\n---\n",
		".trail/roadmap/b4.md":   "---\nkind: roadmap\ntitle: T\nlane: later\nrank: x\noutcome: o\nwhy: w\n---\n",
		".trail/decisions/b5.md": "---\nkind: decision\ntitle: T\nread_when: r\ndecided_at: 2026-12-10\nwords: x\n---\n",
		".trail/decisions/b6.md": "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: 2026-13-10\nwords: x\n---\n",
		".trail/decisions/b7.md": "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: 2026-12-10\nwords: x\ncolour: red\n---\n",
		".trail/plans/b8.md":     "---\nkind: plan\ntitle: [oops\nread_when: r\nstatus: live\n---\n",
	}
	for p, s := range bad {
		write(t, root, p, s)
	}
	ix := load(t, root)
	got := problemsBy(ix)
	for p, rule := range map[string]string{
		".trail/plans/b1.md": "bad_status:5", ".trail/plans/b2.md": "step_no_check:7", ".trail/roadmap/b3.md": "bad_lane:4", ".trail/roadmap/b4.md": "bad_rank:5",
		".trail/decisions/b5.md": "missing_key:1", ".trail/decisions/b6.md": "bad_value:6", ".trail/decisions/b7.md": "unknown_key:8", ".trail/plans/b8.md": "yaml:",
	} {
		if !strings.Contains(strings.Join(got[p], " "), rule) {
			t.Errorf("%s: want %s, got %v", p, rule, got[p])
		}
	}
	for _, ok := range []string{"plan:credit-notes", "roadmap:dark-mode", "decision:void-by-edit"} {
		if _, _, err := ix.Resolve(ok); err != nil {
			t.Errorf("a broken neighbour stopped %s loading: %v", ok, err)
		}
	}
}

func TestSearchRanksALivePlanAboveAFinishedOneAndNamesTheStatus(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "x\n")
	body := "---\nkind: plan\ntitle: Rebuild the zebra cache\nread_when: you touch the zebra cache\nstatus: %s\n---\n## Goal\nRebuild the zebra cache nightly.\n"
	write(t, root, ".trail/plans/a-old.md", fmt.Sprintf(body, "finished"))
	write(t, root, ".trail/plans/z-new.md", fmt.Sprintf(body, "live"))
	write(t, root, ".trail/plans/m-wait.md", fmt.Sprintf(body, "waiting"))
	hits, err := load(t, root).Search("zebra cache", "")
	if err != nil || len(hits) != 3 {
		t.Fatalf("%v %v", hits, err)
	}
	var order, status []string
	for _, h := range hits {
		order = append(order, h.Ref())
		status = append(status, h.Status)
	}
	if strings.Join(order, " ") != "plan:z-new plan:m-wait plan:a-old" || strings.Join(status, " ") != "live waiting finished" {
		t.Errorf("order %v status %v", order, status)
	}
}

func TestSearchFindsADecisionByItsWordsAndARoadmapItemByItsOutcome(t *testing.T) {
	ix := load(t, planRepo)
	hits, _ := ix.Search("never edit an issued invoice", "")
	if len(hits) == 0 || hits[0].Ref() != "decision:credit-notes-are-documents" || !hits[0].Good {
		t.Errorf("decision words: %+v", hits)
	}
	hits, _ = ix.Search("month end copying", "")
	if len(hits) == 0 || hits[0].Ref() != "roadmap:ledger-export" || hits[0].Status != "next #10" {
		t.Errorf("roadmap why: %+v", hits)
	}
}

func TestReplacesAndSupersedesCyclesAreErrors(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "x\n")
	plan := "---\nkind: plan\ntitle: P\nread_when: r\nstatus: live\nreplaces: [plan:%s]\n---\n"
	// a replaces b replaces c replaces a: every one reads as replaced, so no plan is live
	write(t, root, ".trail/plans/a.md", fmt.Sprintf(plan, "b"))
	write(t, root, ".trail/plans/b.md", fmt.Sprintf(plan, "c"))
	write(t, root, ".trail/plans/c.md", fmt.Sprintf(plan, "a"))
	// a chain that ends is fine
	write(t, root, ".trail/plans/d.md", fmt.Sprintf(plan, "e"))
	write(t, root, ".trail/plans/e.md", "---\nkind: plan\ntitle: E\nread_when: r\nstatus: replaced\n---\n")
	dec := "---\nkind: decision\ntitle: D\nread_when: r\ndecided_by: o\ndecided_at: 2026-12-01\nwords: w\nsupersedes: [decision:%s]\n---\n"
	write(t, root, ".trail/decisions/x.md", fmt.Sprintf(dec, "y"))
	write(t, root, ".trail/decisions/y.md", fmt.Sprintf(dec, "x"))
	got := problemsBy(load(t, root))
	for _, p := range []string{".trail/plans/a.md", ".trail/plans/b.md", ".trail/plans/c.md", ".trail/decisions/x.md", ".trail/decisions/y.md"} {
		found := false
		for _, r := range got[p] {
			found = found || r == "link_cycle:6" || r == "link_cycle:8"
		}
		if !found {
			t.Errorf("%s: want link_cycle at the replaces or supersedes line, got %v", p, got[p])
		}
	}
	for _, p := range []string{".trail/plans/d.md", ".trail/plans/e.md"} {
		for _, r := range got[p] {
			if strings.HasPrefix(r, "link_cycle") {
				t.Errorf("%s: a chain that ends is not a cycle: %v", p, got[p])
			}
		}
	}
}

func TestSearchByACodePathFindsThePlanAndDecisionThatNameIt(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "x\n")
	write(t, root, "src/billing/void.go", "package billing\n")
	write(t, root, "src/billing/number.go", "package billing\n")
	write(t, root, ".trail/plans/live-one.md", "---\nkind: plan\ntitle: Credit notes\nread_when: you reverse invoices\nstatus: live\nchanges: [\"code:src/billing/\"]\n---\n")
	write(t, root, ".trail/plans/old-one.md", "---\nkind: plan\ntitle: Void route\nread_when: you void invoices\nstatus: finished\nchanges: [\"code:src/billing/void.go\"]\n---\n")
	write(t, root, ".trail/plans/other.md", "---\nkind: plan\ntitle: Mail\nread_when: mail\nstatus: live\nchanges: [\"code:src/mail/\"]\n---\n")
	write(t, root, ".trail/decisions/never.md", "---\nkind: decision\ntitle: Never edit\nread_when: editing invoices\ndecided_by: o\ndecided_at: 2026-12-01\nwords: Never edit an issued invoice.\nchanges: [\"code:src/billing/\"]\n---\n")
	ix := load(t, root)
	for _, q := range []string{"src/billing/number.go", "src/billing", "src/billing/", "what governs src/billing/number.go?"} {
		hits, err := ix.Search(q, "")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, h := range hits {
			if !h.Good {
				t.Errorf("%q: %s is not a good hit", q, h.Ref())
			}
			got = append(got, h.Ref())
		}
		if len(got) < 2 || got[0] != "plan:live-one" && got[0] != "decision:never" || got[1] != "plan:live-one" && got[1] != "decision:never" {
			t.Errorf("%q: the live plan and the decision that name the folder come first, got %v", q, got)
		}
	}
	hits, _ := ix.Search("src/billing/void.go", "")
	var got []string
	for _, h := range hits {
		got = append(got, h.Ref())
	}
	if strings.Join(got, " ") != "plan:live-one decision:never plan:old-one" && strings.Join(got, " ") != "decision:never plan:live-one plan:old-one" {
		t.Errorf("void.go: live before finished, nothing about mail: %v", got)
	}
}

// The export writes a database entry of kind decision as an entry, under entries/; it is an entry, found by its bare id, and shares no namespace with an owner's-words decision of the same stem.
func TestAnEntryOfKindDecisionIsAnEntry(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "p\n")
	write(t, root, ".trail/entries/half-up.md", "---\nkind: decision\nsign: root\ntitle: Half up\nread_when: someone proposes bankers rounding\ndecided_by: corry\ndecided_at: \"2026-12-01\"\n---\nWe round half up.\n")
	write(t, root, ".trail/decisions/half-up.md", decision("Half up", ""))
	ix := load(t, root)
	d, _, err := ix.Resolve("half-up")
	if err != nil || d.Path != ".trail/entries/half-up.md" {
		t.Fatalf("Resolve(half-up) = %v, %v", d, err)
	}
	if d, _, err := ix.Resolve("decision:half-up"); err != nil || d.Path != ".trail/decisions/half-up.md" {
		t.Fatalf("Resolve(decision:half-up) = %v, %v", d, err)
	}
	for _, p := range ix.Problems() {
		if p.Rule == "id_clash" {
			t.Errorf("an entry and a decision file that share a stem clash: %v", p)
		}
	}
}
