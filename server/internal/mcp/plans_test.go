package mcp_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const creditPlan = "---\nkind: plan\ntitle: Credit notes\nread_when: you issue or reverse invoices\nstatus: live\nroadmap: roadmap:credit-notes\nchanges: [\"code:src/a.go\"]\n---\n## Goal\nIssue a credit note.\n## Steps\n- [ ] Add the credit_notes table\n  check: `go test ./billing`\n- [x] Add the void route\n  check: `curl :8080/void` returns 201\n- [ ] Send the note\n  check: the client gets a mail\n"

const creditRoadmap = "---\nkind: roadmap\ntitle: Credit notes\nlane: next\nrank: 20\noutcome: A voided invoice can be reversed by a credit note.\nwhy: Finance voids and re-issues by hand today.\nplan: plan:credit-notes\n---\n"

const creditDecision = "---\nkind: decision\nsign: billing\ntitle: Credit notes are documents\nread_when: someone proposes editing an issued invoice\ndecided_by: corry\ndecided_at: 2026-12-10\nwords: |\n  Never edit an issued invoice. Make a credit note.\nchanges: [\"plan:credit-notes\", \"code:src/a.go\"]\n---\nEditing an issued invoice breaks the client's copy.\n"

// plansFixture is writeFixture with a live plan, the roadmap item it serves and a decision, committed in main.
func plansFixture(t *testing.T) (main, linked, addr string) {
	t.Helper()
	main, linked, addr, _ = writeFixture(t)
	writeRel(t, main, ".trail/plans/credit-notes.md", creditPlan)
	writeRel(t, main, ".trail/roadmap/credit-notes.md", creditRoadmap)
	writeRel(t, main, ".trail/decisions/credit-notes-are-documents.md", creditDecision)
	return main, linked, addr
}

func fileText(t *testing.T, repo, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// plan_step ticks one task line of a plan file with the base a read returned, answers with the next base and the count, and refuses a base that is old, a step that is not there and a project that has no files.
func TestPlanStepTicksAStepThroughTheTool(t *testing.T) {
	main, _, addr := plansFixture(t)
	a, b := newAgentAt(t, addr, main), newAgentAt(t, addr, main)
	r := a.ok("read", map[string]any{"entry_id": "plan:credit-notes", "depth": "full"})
	base, _ := r["base"].(string)
	if base != sha(creditPlan) {
		t.Fatalf("read base %v", r["base"])
	}
	a.refused("plan_step", map[string]any{"plan_id": "plan:credit-notes", "step": "add-the-credit-notes-table"}, "stale_edit")
	a.refused("plan_step", map[string]any{"plan_id": "plan:credit-notes", "step": "no-such-step", "base": base}, "unknown_step")
	out := a.ok("plan_step", map[string]any{"plan_id": "plan:credit-notes", "step": "add-the-credit-notes-table", "base": base})
	want := strings.Replace(creditPlan, "- [ ] Add the credit_notes table", "- [x] Add the credit_notes table", 1)
	if got := fileText(t, main, ".trail/plans/credit-notes.md"); got != want {
		t.Fatalf("file:\n%s", got)
	}
	if out["changed"] != true || out["done"] != true || out["steps_done"] != float64(2) || out["steps_total"] != float64(3) ||
		out["next"] != "Send the note" || out["base"] != sha(want) || out["status"] != "live" || !strings.HasPrefix(out["store"].(string), "files: ") {
		t.Fatalf("plan_step = %v", out)
	}
	// another session, still holding the old base, is told to read again; with the new one it clears the tick.
	b.refused("plan_step", map[string]any{"plan_id": "credit-notes", "step": "send-the-note", "base": base}, "stale_edit")
	out = b.ok("plan_step", map[string]any{"plan_id": "credit-notes", "step": "add-the-credit-notes-table", "done": false, "base": out["base"]})
	if out["changed"] != true || out["done"] != false || fileText(t, main, ".trail/plans/credit-notes.md") != creditPlan {
		t.Fatalf("untick = %v", out)
	}
	// a plan is not an entry, a roadmap ref is not a plan
	b.refused("plan_step", map[string]any{"plan_id": "roadmap:credit-notes", "step": "x", "base": base}, "unknown_entry")
}

// In a project whose map is still in the database there are no plan files: the call says so and writes nothing.
func TestPlanStepInADatabaseProjectIsRefused(t *testing.T) {
	_, addr := startServer(t)
	a := newAgent(t, addr, "")
	a.refused("plan_step", map[string]any{"plan_id": "plan:x", "step": "y", "base": "sha256:00"}, "unknown_entry")
}

const oldPlan = "---\nkind: plan\ntitle: Rounding rewrite\nread_when: you round totals\nstatus: finished\nchanges: [\"code:src/a.go\"]\n---\n## Steps\n- [x] Round once\n  check: go test\n"

const billingSpec = "# Billing\n\n## Rounding\n\nTotals round half to even in src/a.go, once, at the end.\n\n## Numbers\n\nInvoice numbers come from a series.\n"

// withDocs adds a docs folder to the fixture: settings name it and one spec mentions src/a.go.
func withDocs(t *testing.T, repo string) {
	t.Helper()
	writeRel(t, repo, ".trail/settings.yml", "format: 1\nstore: files\ndocs: [docs/context]\n")
	writeRel(t, repo, "docs/context/billing.md", billingSpec)
}

func listOf(t *testing.T, v map[string]any, key string) []map[string]any {
	t.Helper()
	var out []map[string]any
	raw, _ := v[key].([]any)
	for _, x := range raw {
		out = append(out, x.(map[string]any))
	}
	return out
}

// look with a path answers what the CLI's `trails look --path` does, through the server: the live plan before the finished one (said to be finished), the decision with its words and that no owner confirmed it, the entries anchored there and the plain spec sections that mention the file.
func TestLookByPathNamesPlanDecisionAndSpecSectionsThroughTheServer(t *testing.T) {
	main, _, addr := plansFixture(t)
	withDocs(t, main)
	writeRel(t, main, ".trail/plans/rounding-rewrite.md", oldPlan)
	a := newAgentAt(t, addr, main)
	a.ok("write", roundingEntry())
	v := a.ok("look", map[string]any{"path": "src/a.go"})
	plans := listOf(t, v, "plans")
	if len(plans) != 2 || plans[0]["id"] != "plan:credit-notes" || plans[0]["state"] != "live" || plans[1]["id"] != "plan:rounding-rewrite" || plans[1]["state"] != "finished" {
		t.Fatalf("plans = %v", plans)
	}
	if plans[0]["names"] != "code:src/a.go" || !strings.HasPrefix(plans[0]["steps"].(string), "1 of 3 steps done; next: Add the credit_notes table") {
		t.Fatalf("plan = %v", plans[0])
	}
	ds := listOf(t, v, "decisions")
	if len(ds) != 1 || ds[0]["id"] != "decision:credit-notes-are-documents" || ds[0]["state"] != "live" || ds[0]["decided_by"] != "corry" ||
		!strings.Contains(ds[0]["words"].(string), "Never edit an issued invoice") || !strings.Contains(ds[0]["vouch"].(string), "not confirmed by the owner") {
		t.Fatalf("decisions = %v", ds)
	}
	if es := listOf(t, v, "entries"); len(es) != 1 || es[0]["id"] != "rounding" {
		t.Fatalf("entries = %v", es)
	}
	ss := listOf(t, v, "sections")
	if len(ss) != 1 || ss[0]["id"] != "docs/context/billing.md#rounding" || ss[0]["names"] != "src/a.go" {
		t.Fatalf("sections = %v", ss)
	}
	if !strings.HasPrefix(v["store"].(string), "files: ") || v["lines"].(float64) < 1 {
		t.Fatalf("look = %v", v)
	}
	// an absolute path in the checkout is the same file; a path nothing names says so
	if got := a.ok("look", map[string]any{"path": filepath.Join(main, "src", "a.go")}); len(listOf(t, got, "plans")) != 2 {
		t.Fatalf("absolute: %v", got)
	}
	none := a.ok("look", map[string]any{"path": "src/none.go"})
	if len(listOf(t, none, "plans"))+len(listOf(t, none, "sections")) != 0 || none["summary"] == nil {
		t.Fatalf("none = %v", none)
	}
	a.refused("look", map[string]any{"path": "../outside"}, "unsafe_path")
}

// A plan, roadmap item or decision read through the server carries its state, its steps and its typed links from both ends, the derived ones marked.
func TestReadOfAPlanGivesStateStepsAndLinksFromBothEnds(t *testing.T) {
	main, _, addr := plansFixture(t)
	a := newAgentAt(t, addr, main)
	r := a.ok("read", map[string]any{"entry_id": "plan:credit-notes", "depth": "full"})
	d, _ := r["document"].(map[string]any)
	if d == nil || d["state"] != "live" || r["kind"] != "plan" {
		t.Fatalf("read = %v", r)
	}
	steps := listOf(t, d, "steps")
	if len(steps) != 3 || steps[0]["id"] != "add-the-credit-notes-table" || steps[0]["done"] != false || steps[1]["done"] != true || steps[2]["check"] != "the client gets a mail" {
		t.Fatalf("steps = %v", steps)
	}
	links := map[string]map[string]any{}
	for _, l := range listOf(t, d, "links") {
		links[l["rel"].(string)+" "+l["target"].(string)] = l
	}
	if l := links["roadmap roadmap:credit-notes"]; l == nil || l["derived"] == true || l["state"] != "next #20" || l["title"] != "Credit notes" {
		t.Fatalf("written link: %v", links)
	}
	if l := links["changed_by decision:credit-notes-are-documents"]; l == nil || l["derived"] != true {
		t.Fatalf("derived link: %v", links)
	}
	if l := links["changes code:src/a.go"]; l == nil {
		t.Fatalf("code link: %v", links)
	}

	dec := a.ok("read", map[string]any{"entry_id": "decision:credit-notes-are-documents", "depth": "full"})
	dd, _ := dec["document"].(map[string]any)
	if dd["decided_by"] != "corry" || dd["decided_at"] != "2026-12-10" || !strings.Contains(dd["words"].(string), "Make a credit note") || !strings.Contains(dec["notice"].(string), "not confirmed by the owner") {
		t.Fatalf("decision = %v", dec)
	}
	rm := a.ok("read", map[string]any{"entry_id": "roadmap:credit-notes", "depth": "full"})
	rd, _ := rm["document"].(map[string]any)
	if rd["lane"] != "next" || rd["rank"] != float64(20) || !strings.HasPrefix(rd["outcome"].(string), "A voided") || rd["why"] == "" {
		t.Fatalf("roadmap = %v", rm)
	}
}

// Search over the files says where a plan, roadmap item or decision stands, so a finished plan is never read as live.
func TestSearchHitsNameTheStateOfAPlan(t *testing.T) {
	main, _, addr := plansFixture(t)
	writeRel(t, main, ".trail/plans/rounding-rewrite.md", strings.Replace(oldPlan, "round totals", "you issue or reverse invoices with credit notes", 1))
	a := newAgentAt(t, addr, main)
	hits := listOf(t, a.ok("search", map[string]any{"query": "reverse invoices credit notes"}), "hits")
	states := map[string]string{}
	for _, h := range hits {
		if s, ok := h["state"].(string); ok {
			states[h["id"].(string)] = s
		}
	}
	if states["plan:credit-notes"] != "live" || states["plan:rounding-rewrite"] != "finished" || states["roadmap:credit-notes"] != "next #20" {
		t.Fatalf("hits = %v", hits)
	}
}

func edgeByID(v map[string]any, id string) map[string]any {
	raw, _ := v["edges"].([]any)
	for _, x := range raw {
		if e := x.(map[string]any); e["id"] == id {
			return e
		}
	}
	return nil
}

// A sign's decisions show on it as one "documents" edge, a lone one as itself, and plans and roadmap items hang under two virtual roots outside the root's edge count.
func TestLookShowsDocumentsAndTheTwoVirtualRoots(t *testing.T) {
	main, _, addr := plansFixture(t)
	a := newAgentAt(t, addr, main)
	start := a.ok("session_start", map[string]any{"task": "orient"})
	orient := start["orient"].(map[string]any)
	if orient["edge_count"] != float64(1) || orient["entry_count"] != float64(0) {
		t.Fatalf("orient = %v: the root holds the billing sign; the decision is on billing and the plan and roadmap hang outside", orient)
	}
	sign := a.ok("look", map[string]any{"sign_id": "billing"})
	if e := edgeByID(sign, "decision:credit-notes-are-documents"); e == nil || e["kind"] != "documents" {
		t.Fatalf("billing = %v", sign)
	}
	writeRel(t, main, ".trail/decisions/second.md", strings.Replace(strings.Replace(creditDecision, "Credit notes are documents", "A second rule", 1), "changes: [\"plan:credit-notes\", \"code:src/a.go\"]\n", "", 1))
	sign = a.ok("look", map[string]any{"sign_id": "billing"})
	edges := listOf(t, sign, "edges")
	if len(edges) != 1 || edges[0]["type"] != "group" || edges[0]["kind"] != "documents" || edges[0]["title"] != "2 documents" || edges[0]["member_count"] != float64(2) {
		t.Fatalf("billing with two decisions = %v", edges)
	}
	all := a.ok("look", map[string]any{"kind": "documents", "within": "billing"})
	if len(listOf(t, all, "edges")) != 2 {
		t.Fatalf("kind documents = %v", all)
	}
	root := a.ok("look", map[string]any{})
	if e := edgeByID(root, "plans"); e == nil || e["child_count"] != float64(1) {
		t.Fatalf("root = %v", root)
	}
	if e := edgeByID(root, "roadmap"); e == nil {
		t.Fatalf("root has no roadmap edge: %v", root)
	}
	plans := a.ok("look", map[string]any{"sign_id": "plans"})
	pe := listOf(t, plans, "edges")
	if len(pe) != 1 || pe[0]["id"] != "plan:credit-notes" || pe[0]["state"] != "live" {
		t.Fatalf("plans = %v", plans)
	}
	rm := a.ok("look", map[string]any{"sign_id": "roadmap"})
	re := listOf(t, rm, "edges")
	if len(re) != 1 || re[0]["id"] != "roadmap:credit-notes" || re[0]["state"] != "next #20" {
		t.Fatalf("roadmap = %v", rm)
	}
}

func nowItem(rank int, title string) string {
	return "---\nkind: roadmap\ntitle: " + title + "\ncreated: 2025-01-01\nlane: now\nrank: " + strconv.Itoa(rank) + "\noutcome: o\nwhy: w\n---\n"
}

// The sweep never makes a plan, roadmap item or decision dormant, however old and unread: only their own links and status end them. The file side has no way to say otherwise, since a plan with a dormant key is an error.
func TestSweepLeavesPlansRoadmapItemsAndDecisionsAlone(t *testing.T) {
	main, _, addr := plansFixture(t)
	old := time.Now().AddDate(0, 0, -400)
	for _, rel := range []string{".trail/plans/credit-notes.md", ".trail/roadmap/credit-notes.md", ".trail/decisions/credit-notes-are-documents.md"} {
		os.Chtimes(filepath.Join(main, rel), old, old)
	}
	reg, addr2 := serveHome(t, t.TempDir(), main)
	_ = addr
	a := newAgentAt(t, addr2, main)
	before := map[string]string{}
	for _, rel := range []string{".trail/plans/credit-notes.md", ".trail/roadmap/credit-notes.md", ".trail/decisions/credit-notes-are-documents.md"} {
		before[rel] = fileText(t, main, rel)
	}
	rep, err := reg.Sweep(context.Background(), reg.List()[0])
	if err != nil || rep.Dormant != 0 || rep.Deleted != 0 {
		t.Fatalf("sweep = %+v %v", rep, err)
	}
	for rel, text := range before {
		if fileText(t, main, rel) != text {
			t.Errorf("%s changed", rel)
		}
	}
	for ref, state := range map[string]string{"plan:credit-notes": "live", "roadmap:credit-notes": "next", "decision:credit-notes-are-documents": "live"} {
		d, _ := a.ok("read", map[string]any{"entry_id": ref})["document"].(map[string]any)
		if d["state"] != state {
			t.Errorf("%s state after the sweep = %v", ref, d["state"])
		}
	}
}

// Two branches that each stay within the cap of three in "now" merge into four: git takes it without a word, and the server reports it in the problems list and on the orient notice, not only check.
func TestLaneCapIsReportedAfterAMerge(t *testing.T) {
	main, _, _, _ := writeFixture(t)
	writeRel(t, main, ".trail/roadmap/a1.md", nowItem(10, "A one"))
	writeRel(t, main, ".trail/roadmap/a2.md", nowItem(20, "A two"))
	gitOut(t, main, "add", "-A")
	gitOut(t, main, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "two now")
	gitOut(t, main, "checkout", "-qb", "side")
	writeRel(t, main, ".trail/roadmap/s3.md", nowItem(30, "Side three"))
	gitOut(t, main, "add", "-A")
	gitOut(t, main, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "side")
	gitOut(t, main, "checkout", "-q", "-")
	writeRel(t, main, ".trail/roadmap/m3.md", nowItem(40, "Main three"))
	gitOut(t, main, "add", "-A")
	gitOut(t, main, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "main")
	reg, addr := serveHome(t, t.TempDir(), main)
	if p := reg.List()[0]; p == nil {
		t.Fatal("no project")
	}
	a := newAgentAt(t, addr, main)
	if got := a.ok("session_start", map[string]any{"task": "t"})["orient"].(map[string]any)["notice"]; got != nil && strings.Contains(got.(string), "lane_cap") {
		t.Fatalf("a lane within its cap was reported: %v", got)
	}
	gitOut(t, main, "-c", "user.name=t", "-c", "user.email=t@t", "merge", "-q", "--no-edit", "side")
	start := a.ok("session_start", map[string]any{"task": "after the merge"})
	notice, _ := start["orient"].(map[string]any)["notice"].(string)
	if !strings.Contains(notice, "lane_cap") {
		t.Fatalf("orient notice after the merge = %q", notice)
	}
	resp, err := http.Get("http://" + addr + "/api/p/" + reg.List()[0].Store.ProjectID + "/problems")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "lane_cap") {
		t.Fatalf("problems = %s", body)
	}
}
