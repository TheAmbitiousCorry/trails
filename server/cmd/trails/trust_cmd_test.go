package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

func TestCheckCountsTheEntriesTheirLinesVerify(t *testing.T) {
	root := t.TempDir()
	entry := "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nb\n"
	os.MkdirAll(filepath.Join(root, ".trail/entries"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("p\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/entries/a.md"), []byte(entry), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/entries/b.md"), []byte(entry+"more\n"), 0o644)
	d, _ := doc.Parse(".trail/entries/a.md", []byte(entry))
	os.MkdirAll(filepath.Join(root, ".trail/confirm/entry"), 0o755)
	line := `{"unit":"entry:a","text":"` + doc.UnitHash(d) + `","by":"user:corry","at":"2026-12-15T10:00:00Z"}` + "\n"
	os.WriteFile(filepath.Join(root, ".trail/confirm/entry/a.jsonl"), []byte(line), 0o644)
	code, out, _ := runCmd(t, check, "--repo", root)
	if code != 0 || !strings.Contains(out, "1 of 2 entries verified by their confirmation lines\n") {
		t.Fatalf("code %d out %q", code, out)
	}
}

const agentOnly = "recorded by an agent, not confirmed by the owner"

// A decision nobody but an agent vouched for says so in every reader, until the owner's line confirms the current words, decider and date.
func TestADecisionNoOwnerConfirmedSaysSoEverywhere(t *testing.T) {
	root := copyPlanRepo(t)
	readers := [][]string{
		{"look", "decisions"},
		{"look", "--path", "server/billing/void.go"},
		{"outline", "decision:credit-notes-are-documents"},
		{"read", "decision:credit-notes-are-documents"},
		{"search", "credit notes separate documents"},
	}
	cmds := map[string]func([]string, *bytes.Buffer, *bytes.Buffer) int{"look": look, "outline": outline, "read": read, "search": search}
	say := func(when string, want bool) {
		t.Helper()
		for _, r := range readers {
			_, out, errs := runCmd(t, cmds[r[0]], append([]string{"--repo", root}, r[1:]...)...)
			// the notice sits with the decision: its own line and the indented lines under it
			seg, in := "", false
			for _, l := range strings.Split(out, "\n") {
				switch {
				case !in && strings.Contains(l, "credit-notes-are-documents") && !strings.Contains(l, "by decision:credit-notes-are-documents"):
					in, seg = true, l
				case in && strings.HasPrefix(l, " "):
					seg += "\n" + l
				case in:
					in = false
				}
				if seg != "" && !in {
					break
				}
			}
			got := strings.Contains(seg, agentOnly)
			if got != want {
				t.Errorf("%s: %v says the notice %v, want %v:\n%s%s", when, r, got, want, out, errs)
			}
		}
	}
	say("no line", true)

	p := filepath.Join(root, ".trail/decisions/credit-notes-are-documents.md")
	src, _ := os.ReadFile(p)
	d, _ := doc.Parse(".trail/decisions/credit-notes-are-documents.md", src)
	os.MkdirAll(filepath.Join(root, ".trail/confirm/decision"), 0o755)
	agent := `{"unit":"decision:credit-notes-are-documents","text":"` + doc.UnitHash(d) + `","by":"agent:s1","at":"2026-12-15T10:00:00Z"}` + "\n" +
		`{"unit":"decision:credit-notes-are-documents","text":"` + doc.UnitHash(d) + `","by":"agent:s2","at":"2026-12-15T10:00:00Z"}` + "\n"
	os.WriteFile(filepath.Join(root, ".trail/confirm/decision/credit-notes-are-documents.jsonl"), []byte(agent), 0o644)
	say("two agents only", true)

	owner := `{"unit":"decision:credit-notes-are-documents","text":"` + doc.UnitHash(d) + `","by":"user:corry","at":"2026-12-15T11:00:00Z"}` + "\n"
	os.WriteFile(filepath.Join(root, ".trail/confirm/decision/credit-notes-are-documents.jsonl"), []byte(agent+owner), 0o644)
	say("the owner's line", false)

	edited := strings.Replace(string(src), "decided_by: ", "decided_by: someone else, not ", 1)
	os.WriteFile(p, []byte(edited), 0o644)
	say("who decided edited", true)
}
