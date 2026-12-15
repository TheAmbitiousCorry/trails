package doc

import "testing"

// anchorFile parses an entry whose only anchor is a file at p and returns the problems.
func anchorFile(t *testing.T, p string) []Problem {
	t.Helper()
	_, ps := Parse(".trail/entries/t.md", []byte("---\nkind: summary\nsign: x\nread_when: r\ntitle: T\nanchors:\n  - file: "+p+"\n---\n"))
	return ps
}

func TestEnvTemplatesAreAnchorsInAnyFolder(t *testing.T) {
	for _, p := range []string{".env.example", ".env.sample", ".env.template", "config/.env.example", "a/b/.env.sample", "./.env.template"} {
		if ps := anchorFile(t, p); len(ps) != 0 {
			t.Errorf("anchor %q refused: %v", p, ps)
		}
		if why := RepoPathProblem(p); why != "" {
			t.Errorf("code path %q refused: %s", p, why)
		}
	}
}

func TestOtherEnvNamesStayRefused(t *testing.T) {
	for _, p := range []string{
		".env", ".env.local", ".env.production", ".env.example.local", ".env.examples",
		".ENV", ".Env.Example", ".ENV.EXAMPLE", "config/.env", "config/.env.local",
		".env.example/x.go", ".secrets/key", "config/.secrets/key",
	} {
		if ps := anchorFile(t, p); rules(ps) != "bad_anchor" {
			t.Errorf("anchor %q: got %q, want bad_anchor", p, rules(ps))
		}
		if why := RepoPathProblem(p); why == "" {
			t.Errorf("code path %q accepted", p)
		}
	}
}
