package index

import (
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

func decision(title, supersedes string) string {
	s := "---\nkind: decision\ntitle: " + title + "\nread_when: r\ndecided_by: corry\ndecided_at: 2026-12-10\nwords: |\n  " + title + ".\n"
	if supersedes != "" {
		s += "supersedes: [decision:" + supersedes + "]\n"
	}
	return s + "---\nWhy.\n"
}

func plan(title, status, replaces, steps string) string {
	s := "---\nkind: plan\ntitle: " + title + "\nread_when: r\nstatus: " + status + "\n"
	if replaces != "" {
		s += "replaces: [plan:" + replaces + "]\n"
	}
	return s + "---\n# " + title + "\n\nWhy it exists, at some length so a change to the steps\nsits well away from a change to the front matter.\n\nMore words.\n\n## Steps\n\n" + steps
}

// Each branch is fine on its own and git merges them without a conflict, but the result is wrong; trails check warns, and reports a sign listed twice as an error.
func TestCheckWarnsAboutWhatMergesCleanlyButIsWrong(t *testing.T) {
	root := gitRepo(t, map[string]string{
		".trail/id":                        "p\n",
		".trail/map.md":                    "# Signs\n\n- Billing\n  - Invoices\n\n- Reports\n\n- Search\n",
		".trail/entries/void.md":           "---\nkind: summary\nsign: invoices\ntitle: Voids\nread_when: r\n---\nVoids.\n",
		".trail/decisions/void-by-edit.md": decision("Void by edit", ""),
		".trail/plans/void-only.md":        plan("Void only", "live", "", "- [ ] write it\n  check: `true`\n"),
		".trail/plans/ledger.md":           plan("Ledger", "live", "", "- [x] write it\n  check: `true`\n- [x] ship it\n  check: `true`\n"),
	})
	gitRun(t, root, "checkout", "-q", "-b", "a")
	write(t, root, ".trail/map.md", "# Signs\n\n- Billing\n  - Invoice documents\n  - Exports\n\n- Reports\n\n- Search\n")
	write(t, root, ".trail/decisions/credit-notes.md", decision("Credit notes", "void-by-edit"))
	write(t, root, ".trail/plans/credit-notes.md", plan("Credit notes", "live", "void-only", "- [ ] write it\n  check: `true`\n"))
	write(t, root, ".trail/plans/void-only.md", plan("Void only", "replaced", "", "- [ ] write it\n  check: `true`\n"))
	write(t, root, ".trail/plans/ledger.md", plan("Ledger", "finished", "", "- [x] write it\n  check: `true`\n- [x] ship it\n  check: `true`\n"))
	commitAll(t, root, "a")
	gitRun(t, root, "checkout", "-q", "main")
	write(t, root, ".trail/map.md", "# Signs\n\n- Billing\n  - Invoices\n\n- Reports\n\n- Search\n  - Exports\n")
	write(t, root, ".trail/decisions/refunds.md", decision("Refunds", "void-by-edit"))
	write(t, root, ".trail/plans/refunds.md", plan("Refunds", "live", "void-only", "- [ ] write it\n  check: `true`\n"))
	write(t, root, ".trail/plans/void-only.md", plan("Void only", "replaced", "", "- [ ] write it\n  check: `true`\n"))
	write(t, root, ".trail/plans/ledger.md", plan("Ledger", "live", "", "- [x] write it\n  check: `true`\n- [x] ship it\n  check: `true`\n- [ ] tell support\n  check: `true`\n"))
	commitAll(t, root, "main")
	gitRun(t, root, "merge", "-q", "--no-edit", "a")

	got := map[string]bool{}
	for _, p := range load(t, root).Problems() {
		// dup_sign is an error: the server's map reader refuses that map, so the project would not open.
		if (p.Severity == doc.Error) != (p.Rule == "dup_sign") {
			t.Errorf("wrong severity: %v", p)
		}
		got[p.Rule+" "+p.Path] = true
	}
	for _, want := range []string{
		"unknown_sign .trail/entries/void.md", // a renamed sign the other branch still files under
		"dup_sign .trail/map.md",              // the same sign under two parents
		"superseded_twice .trail/decisions/void-by-edit.md",
		"replaced_twice .trail/plans/void-only.md",
		"open_steps .trail/plans/ledger.md", // finished on one side, a step added on the other
	} {
		if !got[want] {
			t.Errorf("no %s; got %v", want, got)
		}
	}
}

// A map.md with no "# Signs" names no signs, so an entry's sign is not checked against it.
func TestNoSignsHeadingChecksNoSigns(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "p\n")
	write(t, root, ".trail/map.md", "# Tags\n\n- api: the API\n")
	write(t, root, ".trail/entries/void.md", "---\nkind: summary\nsign: anything\ntitle: Voids\nread_when: r\n---\nVoids.\n")
	for _, p := range load(t, root).Problems() {
		if strings.Contains(p.Rule, "sign") {
			t.Errorf("%v", p)
		}
	}
}
