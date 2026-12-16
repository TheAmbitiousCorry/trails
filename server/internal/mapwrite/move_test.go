package mapwrite

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// moveFixture adds to mapFixture an entry linking void-rules, a plan that changes it, its confirmation (an export line counted by exports.jsonl), a comment and a history line, all committed.
func moveFixture(dir string) {
	mapFixture(dir)
	ix := loadIndex(nil, dir)
	d, _, _ := ix.Resolve("void-rules")
	text := unitHashOf(d)
	files := map[string]string{
		".trail/entries/credit-notes.md": "---\nkind: summary\nsign: billing\ntitle: Credit notes\nread_when: you reverse an invoice\nanchors:\n  - file: src/billing/void.go\n    hash: " + Hash([]byte(voidSrc)) +
			"\nlinks: {requires: [void-rules], see_also: [void-rules]}\n---\nA credit note reverses a voided invoice.\n",
		".trail/plans/refunds.md":                "---\nkind: plan\ntitle: Refunds\nread_when: you add refunds\nstatus: live\nchanges: [void-rules, entry:void-rules]\n---\n## Goal\nRefunds.\n## Steps\n- [ ] Add them\n  check: `true`\n",
		".trail/confirm/entry/void-rules.jsonl":  `{"unit":"entry:void-rules","text":"` + text + `","by":"user:corry","at":"2026-12-16T09:00:00Z"}` + "\n",
		".trail/comments/entry/void-rules.jsonl": `{"unit":"entry:void-rules","id":"c1","by":"user:corry","at":"2026-12-16T09:00:00Z","text":"Check the refund path too."}` + "\n",
		".trail/history/entry/void-rules.jsonl":  `{"unit":"entry:void-rules","at":"2026-12-15T09:00:00Z","actor":"s-0","title":"Void rules","read_when":"you void an invoice","anchors":[],"body":"Old words."}` + "\n",
	}
	for rel, t := range files {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(t), 0o644)
	}
	cmd := exec.Command("sh", "-c", "git add -A && git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false -c gc.auto=0 -c maintenance.auto=false commit -q -m more")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(string(out))
	}
}

// trails mv renames the file and its confirm, comments and history files, points comment and history lines and every link at the new id, keeps the confirmation lines byte for byte, and the unit stays verified.
func TestMoveRenamesAUnitAndEveryLinkToIt(t *testing.T) {
	top := t.TempDir()
	moveFixture(top)
	env := Env{Top: top}
	confirmBefore, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry/void-rules.jsonl"))
	res, err := Move(ctx, env, "void-rules", "voiding")
	if err != nil {
		t.Fatal(err)
	}
	if res.To != "voiding" {
		t.Errorf("%+v", res)
	}
	for _, gone := range []string{".trail/entries/void-rules.md", ".trail/confirm/entry/void-rules.jsonl", ".trail/comments/entry/void-rules.jsonl", ".trail/history/entry/void-rules.jsonl"} {
		if _, err := os.Stat(filepath.Join(top, gone)); err == nil {
			t.Errorf("%s still there", gone)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry/voiding.jsonl")); string(b) != string(confirmBefore) {
		t.Error("the confirmation lines changed")
	}
	for rel, want := range map[string]string{
		".trail/comments/entry/voiding.jsonl": `"unit":"entry:voiding"`,
		".trail/history/entry/voiding.jsonl":  `"unit":"entry:voiding"`,
		".trail/entries/credit-notes.md":      "links: {requires: [voiding], see_also: [voiding]}",
		".trail/plans/refunds.md":             "changes: [voiding, 'entry:voiding']",
	} {
		if b, _ := os.ReadFile(filepath.Join(top, rel)); !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %q:\n%s", rel, want, b)
		}
	}
	if tierOf(t, top, "voiding") != "verified" {
		t.Error("the moved unit lost its confirmation")
	}
	checkClean(t, top)
	for _, c := range []struct{ ref, to string }{{"voiding", "credit-notes"}, {"voiding", "Bad Id"}, {"voiding", "plan:x"}, {"docs/x.md", "y"}} {
		if _, err := Move(ctx, env, c.ref, c.to); err == nil {
			t.Errorf("mv %s %s was not refused", c.ref, c.to)
		}
	}
	// an id git history shows deleted is not reused
	git(t, top, "add", "-A")
	git(t, top, "commit", "-qm", "moved")
	if _, err := Move(ctx, env, "credit-notes", "void-rules"); err == nil || !strings.Contains(err.Error(), "git history") {
		t.Errorf("mv onto a deleted id: %v", err)
	}
}

// prune removes a dormant or superseded entry with its confirm and history files and drops links to it, and refuses one another entry requires, one with comments, one with uncommitted changes, or a live one.
func TestPruneRemovesOnlyWhatNothingNeeds(t *testing.T) {
	top := t.TempDir()
	moveFixture(top)
	env := Env{Top: top}
	if _, err := Prune(ctx, env, []string{"void-rules"}); err == nil {
		t.Fatal("a live entry was pruned")
	}
	p := filepath.Join(top, ".trail/entries/void-rules.md")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "read_when:", "dormant: true\nread_when:", 1)), 0o644)
	cs, _ := PruneList(ctx, env)
	if len(cs) != 1 || cs[0].ID != "void-rules" || cs[0].Why != "dormant" || !strings.Contains(cs[0].Blocked, "requires") {
		t.Fatalf("candidates %+v", cs)
	}
	if _, err := Prune(ctx, env, []string{"void-rules"}); err == nil || !strings.Contains(err.Error(), "requires") {
		t.Fatalf("prune of a required entry: %v", err)
	}
	cn := filepath.Join(top, ".trail/entries/credit-notes.md")
	b, _ = os.ReadFile(cn)
	os.WriteFile(cn, []byte(strings.Replace(string(b), "requires: [void-rules], ", "", 1)), 0o644)
	os.WriteFile(filepath.Join(top, ".trail/plans/refunds.md"), []byte(strings.Replace(mustRead(t, top, ".trail/plans/refunds.md"), "changes: [void-rules, entry:void-rules]\n", "", 1)), 0o644)
	if _, err := Prune(ctx, env, []string{"void-rules"}); err == nil || !strings.Contains(err.Error(), "comments") {
		t.Fatalf("prune of an entry with comments: %v", err)
	}
	os.Remove(filepath.Join(top, ".trail/comments/entry/void-rules.jsonl"))
	if _, err := Prune(ctx, env, []string{"void-rules"}); err == nil || !strings.Contains(err.Error(), "git does not hold") {
		t.Fatalf("prune of an uncommitted entry: %v", err)
	}
	git(t, top, "add", "-A")
	git(t, top, "commit", "-qm", "dormant")
	files, err := Prune(ctx, env, []string{"void-rules"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files, " ") != ".trail/confirm/entry/void-rules.jsonl .trail/entries/credit-notes.md .trail/entries/void-rules.md .trail/history/entry/void-rules.jsonl" {
		t.Errorf("files %v", files)
	}
	if b := mustRead(t, top, ".trail/entries/credit-notes.md"); strings.Contains(b, "void-rules") || strings.Contains(b, "links") {
		t.Errorf("credit-notes still links it:\n%s", b)
	}
	checkClean(t, top)
}

func mustRead(t *testing.T, top, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(top, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func pruneFixture(dir string) {
	moveFixture(dir)
	cmd := exec.Command("sh", "-c", `sed -i 's/^read_when: you void an invoice$/dormant: true\nread_when: you void an invoice/' .trail/entries/void-rules.md && sed -i 's/requires: \[void-rules\], //' .trail/entries/credit-notes.md && sed -i '/^changes:/d' .trail/plans/refunds.md && rm .trail/comments/entry/void-rules.jsonl && git add -A && git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false -c gc.auto=0 -c maintenance.auto=false commit -q -m dormant`)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(string(out))
	}
}

func init() {
	helperOps["mv"] = func(top, _ string) error {
		_, err := Move(context.Background(), Env{Top: top}, "void-rules", "voiding")
		return err
	}
	helperOps["prune"] = func(top, _ string) error {
		_, err := Prune(context.Background(), Env{Top: top}, []string{"void-rules"})
		return err
	}
}

func TestKillAtEveryStepOfAMoveAndAPrune(t *testing.T) {
	n := killEverywhere(t, moveFixture, "mv", "")
	m := killEverywhere(t, pruneFixture, "prune", "")
	t.Logf("mv: killed at %d steps; prune: killed at %d steps; each recovered to the old or the new state", n, m)
}
