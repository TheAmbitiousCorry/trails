package doc

import (
	"strings"
	"testing"
)

// A committed file that names a private note is an error from the file's own text, so `trails check` says the same on a machine that has no private folder.
func TestACommittedFileLinkingAPrivateNoteIsAnError(t *testing.T) {
	cases := map[string]struct{ src, rule string }{
		"entry link": {"---\nkind: summary\ntitle: T\nread_when: r\nsign: billing\nlinks:\n  requires: [private:hunch]\n---\nBody.\n", "bad_link"},
		"entry body": {"---\nkind: summary\ntitle: T\nread_when: r\nsign: billing\n---\nSee [it](private:hunch).\n", "private_link"},
		"plan ref":   {"---\nkind: plan\ntitle: T\nread_when: r\nstatus: waiting\nchanges: [private:hunch]\n---\nBody.\n", "bad_ref"},
	}
	for name, c := range cases {
		path := "x/entries/t.md"
		if name == "plan ref" {
			path = ".trail/plans/t.md"
		}
		_, ps := Parse(path, []byte(c.src))
		found := false
		for _, p := range ps {
			if p.Severity == Error && strings.Contains(p.Msg, "cannot link to private:hunch") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: problems %v do not say a committed file cannot link private:hunch", name, ps)
		}
	}
	// a fenced example is not a link
	if _, ps := Parse("x/entries/t.md", []byte("---\nkind: summary\ntitle: T\nread_when: r\nsign: billing\n---\n```\n[a](private:x)\n```\n")); len(ps) > 0 {
		for _, p := range ps {
			if p.Rule == "private_link" {
				t.Errorf("a fenced example was flagged: %v", p)
			}
		}
	}
}
