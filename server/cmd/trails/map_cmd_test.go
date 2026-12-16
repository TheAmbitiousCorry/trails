package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func mapRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		".trail/id":                  "p\n",
		".trail/settings.yml":        "format: 1\nstore: files\n",
		".trail/map.md":              "# Signs\n\n- Billing\n",
		"src/a.go":                   "package a\n",
		".trail/entries/old-rule.md": "---\nkind: summary\nsign: billing\ntitle: Old rule\nread_when: you study the old rule\ndormant: true\nanchors:\n  - file: src/a.go\n---\nOld.\n",
		".trail/entries/rule.md":     "---\nkind: summary\nsign: billing\ntitle: Rule\nread_when: you study the rule\nanchors:\n  - file: src/a.go\nlinks: {see_also: [old-rule]}\n---\nNew.\n",
	}
	for rel, text := range files {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	cmd := exec.Command("sh", "-c", "git init -q -b main && git add -A && git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false commit -q -m base")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return dir
}

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code, _ := dispatch(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

// mv and prune change only .trail/ files and never stage or commit them.
func TestMvAndPruneCommands(t *testing.T) {
	dir := mapRepo(t)
	if code, out, errs := runCLI(t, "mv", "--repo", dir, "rule", "billing-rule"); code != 0 || !strings.Contains(out, "rule is now billing-rule") {
		t.Fatalf("mv: %d %s %s", code, out, errs)
	}
	if code, out, _ := runCLI(t, "prune", "--repo", dir); code != 0 || !strings.Contains(out, "old-rule: dormant\n") {
		t.Fatalf("prune list: %d %s", code, out)
	}
	if code, _, errs := runCLI(t, "prune", "--repo", dir, "--apply", "billing-rule"); code != 1 || !strings.Contains(errs, "not dormant or superseded") {
		t.Fatalf("prune of a live entry: %d %s", code, errs)
	}
	if code, out, errs := runCLI(t, "prune", "--repo", dir, "--apply", "old-rule"); code != 0 || !strings.Contains(out, ".trail/entries/old-rule.md") {
		t.Fatalf("prune: %d %s %s", code, out, errs)
	}
	st, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if got := string(st); got != " D .trail/entries/old-rule.md\n D .trail/entries/rule.md\n?? .trail/.gitignore\n?? .trail/entries/billing-rule.md\n" {
		t.Errorf("git status:\n%s", got)
	}
	if staged, _ := exec.Command("git", "-C", dir, "diff", "--cached", "--name-only").Output(); len(staged) != 0 {
		t.Errorf("staged: %s", staged)
	}
	if code, out, errs := runCLI(t, "check", "--repo", dir); code != 0 {
		t.Errorf("check: %d %s %s", code, out, errs)
	}

}
