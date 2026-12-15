package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const planRepo = "../../internal/index/testdata/planrepo"

// order reports that each needle appears in out, in the order given.
func order(t *testing.T, out string, needles ...string) {
	t.Helper()
	at := 0
	for _, n := range needles {
		i := strings.Index(out[at:], n)
		if i < 0 {
			t.Fatalf("%q not found after offset %d in:\n%s", n, at, out)
		}
		at += i + len(n)
	}
}

func TestCheckPassesOnThePlanRepo(t *testing.T) {
	code, out, errs := runCmd(t, check, "--repo", planRepo)
	if code != 0 || out != "10 files, 0 errors, 0 warnings\n" || errs != "" {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
}

func TestLookPathNamesLivePlanDecisionAndSpecSectionLiveBeforeWaiting(t *testing.T) {
	code, out, _ := runCmd(t, look, "--repo", planRepo, "--path", "server/billing/void.go")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	order(t, out, "plan:credit-notes", "[live]", "plan:ledger-export", "[waiting]", "plan:void-only", "[replaced by plan:credit-notes]",
		"decision:credit-notes-are-documents", "[live; recorded by an agent, not confirmed by the owner]", "Never edit an issued invoice", "decision:void-by-edit", "[superseded by decision:credit-notes-are-documents; recorded by an agent, not confirmed by the owner]",
		"docs/context/billing.md#voiding")
	if !strings.Contains(out, "trails read plan:credit-notes") || !strings.Contains(out, "trails read docs/context/billing.md#voiding") {
		t.Errorf("no read commands:\n%s", out)
	}
	if !strings.Contains(out, "names code:server/billing/") {
		t.Errorf("a plan that names the folder should say so:\n%s", out)
	}
}

func TestLookPathSaysFinishedAndNeverShowsADeadPlanAsLive(t *testing.T) {
	root := copyPlanRepo(t)
	p := filepath.Join(root, ".trail/plans/credit-notes.md")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "status: live", "status: finished", 1)), 0o644)
	_, out, _ := runCmd(t, look, "--repo", root, "--path", "server/billing/other.go")
	if !strings.Contains(out, "plan:credit-notes") || !strings.Contains(out, "[finished]") || strings.Contains(out, "[live]\n  read_when: you are issuing") {
		t.Fatalf("a finished plan must say finished:\n%s", out)
	}
}

func copyPlanRepo(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(planRepo, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(planRepo, p)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, _ := os.ReadFile(p)
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestLookPlansListsByStatus(t *testing.T) {
	code, out, _ := runCmd(t, look, "--repo", planRepo, "plans")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	order(t, out, "live", "plan:credit-notes", "Credit notes", "1 of 2 steps done", "next: Add the void route",
		"waiting", "plan:ledger-export", "0 of 1 steps done", "replaced", "plan:void-only", "replaced by plan:credit-notes")
}

func TestLookRoadmapListsByLaneAndRank(t *testing.T) {
	code, out, _ := runCmd(t, look, "--repo", planRepo, "roadmap")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	order(t, out, "now 1 of 3", "10  roadmap:credit-notes", "plan:credit-notes (live)",
		"next 2 of 8", "10  roadmap:ledger-export", "plan:ledger-export (waiting)", "20  roadmap:invoice-pdf",
		"later 1", "10  roadmap:dark-mode")
}

func TestLookDecisionsAndTheDefaultListing(t *testing.T) {
	_, out, _ := runCmd(t, look, "--repo", planRepo, "decisions")
	order(t, out, "decision:credit-notes-are-documents", "corry", "2026-12-10", "Never edit an issued invoice. Make a credit note.", "decision:void-by-edit", "superseded by decision:credit-notes-are-documents")
	_, out, _ = runCmd(t, look, "--repo", planRepo)
	for _, want := range []string{"plan:credit-notes", "plan:void-only", "roadmap:dark-mode", "decision:void-by-edit", "docs/context/billing.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("look lists no %s:\n%s", want, out)
		}
	}
	if code, _, errs := runCmd(t, look, "--repo", planRepo, "gizmos"); code != 2 || !strings.Contains(errs, "usage") {
		t.Errorf("unknown list: %d %q", code, errs)
	}
}

func TestSearchPrintsStatusAndRanksLiveFirst(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail/plans"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("s1\n"), 0o644)
	body := "---\nkind: plan\ntitle: Rebuild the zebra cache\nread_when: you touch the zebra cache\nstatus: %s\n---\n## Goal\nRebuild the zebra cache nightly.\n"
	os.WriteFile(filepath.Join(root, ".trail/plans/a-old.md"), []byte(strings.Replace(body, "%s", "finished", 1)), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/plans/z-new.md"), []byte(strings.Replace(body, "%s", "live", 1)), 0o644)
	code, out, _ := runCmd(t, search, "--repo", root, "zebra", "cache")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	order(t, out, "plan:z-new", "plan, live", "plan:a-old", "plan, finished")
	_, out, _ = runCmd(t, search, "--repo", planRepo, "month end copying")
	if !strings.Contains(out, "roadmap:ledger-export") || !strings.Contains(out, "roadmap, next #10") {
		t.Errorf("roadmap hit:\n%s", out)
	}
}

func TestOutlineAndReadShowBothEndsOfALink(t *testing.T) {
	_, out, _ := runCmd(t, outline, "--repo", planRepo, "plan:void-only")
	order(t, out, "plan:void-only: Void only", "status: replaced", "replaced_by plan:credit-notes (derived)")
	_, out, _ = runCmd(t, outline, "--repo", planRepo, "plan:credit-notes")
	order(t, out, "plan:credit-notes: Credit notes", "status: live", "steps: 1 of 2 steps done", "replaces plan:void-only", "roadmap roadmap:credit-notes",
		"changed_by decision:credit-notes-are-documents (derived)", "#goal", "#steps")
	_, out, _ = runCmd(t, outline, "--repo", planRepo, "decision:void-by-edit")
	order(t, out, "decided by corry on 2026-11-02", "A void flips a flag", "superseded_by decision:credit-notes-are-documents (derived)")
	_, out, _ = runCmd(t, outline, "--repo", planRepo, "roadmap:ledger-export")
	order(t, out, "lane: next, rank 10", "outcome: Every issued invoice", "why: Month end", "plan plan:ledger-export (derived)")
	_, out, _ = runCmd(t, outline, "--repo", planRepo, "docs/context/billing.md")
	order(t, out, "changed_by plan:credit-notes (derived)")

	code, out, _ := runCmd(t, read, "--repo", planRepo, "plan:credit-notes#steps")
	if code != 0 || !strings.Contains(out, "Add the void route") || !strings.Contains(out, "check: `curl") {
		t.Fatalf("read steps: %d\n%s", code, out)
	}
	code, out, _ = runCmd(t, read, "--repo", planRepo, "plan:void-only")
	if code != 0 || !strings.HasPrefix(out, "---\nkind: plan") || !strings.Contains(out, "replaced_by plan:credit-notes (derived)") {
		t.Fatalf("read whole: %d\n%s", code, out)
	}
	if code, _, _ := runCmd(t, read, "--repo", planRepo, "void-only"); code != 1 {
		t.Errorf("a bare id must not open a plan: %d", code)
	}
}

func TestCheckReportsEveryKindOfProblemAndStillLoadsTheRest(t *testing.T) {
	root := copyPlanRepo(t)
	os.WriteFile(filepath.Join(root, ".trail/plans/bad.md"), []byte("---\nkind: plan\ntitle: B\nread_when: r\nstatus: paused\n---\n- [ ] x\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/decisions/bad.md"), []byte("---\nkind: decision\ntitle: B\nread_when: r\ndecided_at: 2026-12-10\nwords: x\n---\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/roadmap/bad.md"), []byte("---\nkind: roadmap\ntitle: B\nlane: soon\nrank: 10\noutcome: o\nwhy: w\nplan: plan:ghost\n---\n"), 0o644)
	code, out, _ := runCmd(t, check, "--repo", root)
	if code != 1 {
		t.Fatalf("code %d\n%s", code, out)
	}
	for _, want := range []string{".trail/plans/bad.md:5: error:", ".trail/plans/bad.md:7: error:", ".trail/decisions/bad.md:1: error:", ".trail/roadmap/bad.md:4: error:", ".trail/roadmap/bad.md:8: error:"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in:\n%s", want, out)
		}
	}
	if _, out, _ := runCmd(t, look, "--repo", root, "--path", "server/billing/void.go"); !strings.Contains(out, "plan:credit-notes") {
		t.Errorf("the good files stopped loading:\n%s", out)
	}
}

func TestLookNamesEveryPlanThatReplacesOne(t *testing.T) {
	root := copyPlanRepo(t)
	plan := "---\nkind: plan\ntitle: Split %s\nread_when: r\nstatus: live\nreplaces: [plan:void-only]\n---\n"
	for _, id := range []string{"half-a", "half-b"} {
		if err := os.WriteFile(filepath.Join(root, ".trail", "plans", id+".md"), []byte(fmt.Sprintf(plan, id)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"plans"}, {"--path", "server/billing/void.go"}} {
		_, out, _ := runCmd(t, look, append([]string{"--repo", root}, args...)...)
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "plan:void-only") && strings.Contains(l, "replaced by") && !(strings.Contains(l, "plan:half-a") && strings.Contains(l, "plan:half-b") && strings.Contains(l, "plan:credit-notes")) {
				t.Errorf("look %v: a plan replaced by three names only some of them: %q", args, l)
			}
		}
		if !strings.Contains(out, "replaced by") {
			t.Errorf("look %v printed no replaced plan:\n%s", args, out)
		}
	}
}

func TestLookPathTakesAPathRelativeToTheWorkingDirectory(t *testing.T) {
	root := copyPlanRepo(t)
	dir := filepath.Join(root, "server", "billing")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "void.go"), []byte("package billing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, p := range []string{"void.go", "./void.go", "../billing/void.go", "server/billing/void.go"} {
		code, out, _ := runCmd(t, look, "--path", p)
		if code != 0 || !strings.Contains(out, "plan:") || strings.Contains(out, "nothing names") {
			t.Errorf("look --path %s from server/billing: code %d\n%s", p, code, out)
		}
	}
	// an explicit --repo keeps the path relative to the checkout
	_, out, _ := runCmd(t, look, "--repo", root, "--path", "void.go")
	if !strings.Contains(out, "nothing names void.go") {
		t.Errorf("with --repo a path is the checkout's: %s", out)
	}
}

func TestLookRoadmapPutsAnItemWithAnUnknownLaneLastAndSaysSo(t *testing.T) {
	root := copyPlanRepo(t)
	item := "---\nkind: roadmap\ntitle: Odd\nlane: soon\nrank: 5\noutcome: o\nwhy: w\n---\n"
	if err := os.WriteFile(filepath.Join(root, ".trail", "roadmap", "odd.md"), []byte(item), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runCmd(t, look, "--repo", root, "roadmap")
	order(t, out, "now 1 of 3", "later 1", "roadmap:dark-mode", "not in a lane", "roadmap:odd")
	if strings.Contains(out, "soon 1") {
		t.Errorf("an unknown lane printed as if it were one:\n%s", out)
	}
}
