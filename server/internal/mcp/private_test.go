package mcp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// privateFixture is the files project of writeFixture with one private note under billing, anchored on src/a.go, and one committed entry of the same id.
func privateFixture(t *testing.T) (main, linked, addr string, a *agent, priv string) {
	t.Helper()
	main, linked, addr, st := writeFixture(t)
	a = newAgentAt(t, addr, main)
	out := a.ok("write", map[string]any{"parent_sign_id": "billing", "kind": "summary", "title": "Zebra rounding hunch", "read_when": "you suspect the zebra rounding",
		"body": "Ana thinks the zebra rate rounds twice at the till.", "private": true, "anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}})
	if out["private"] != true || out["entry_id"] != "private:zebra-rounding-hunch" {
		t.Fatalf("private write = %v", out)
	}
	return main, linked, addr, a, filepath.Join(filepath.Dir(st.Path), "private")
}

func hitIDs(t *testing.T, v map[string]any, list string) string {
	t.Helper()
	b, _ := json.Marshal(v[list])
	return string(b)
}

// A note kept on this machine is found by search, shown by look at its sign and returned whole by read, under private:<id> and always provisional.
func TestAPrivateNoteIsServedAsPrivateIdOnThisMachine(t *testing.T) {
	_, _, addr, a, _ := privateFixture(t)
	_ = addr
	hits := hitIDs(t, a.ok("search", map[string]any{"query": "zebra rate rounds twice"}), "hits")
	if !strings.Contains(hits, `"id":"private:zebra-rounding-hunch"`) || !strings.Contains(hits, `"tier":"provisional"`) {
		t.Fatalf("search = %s", hits)
	}
	if look := a.ok("look", map[string]any{"sign_id": "billing"}); !strings.Contains(hitIDs(t, look, "edges"), `"id":"private:zebra-rounding-hunch"`) {
		t.Errorf("look at billing = %s", hitIDs(t, look, "edges"))
	} else if tier := lookTier(look, "private:zebra-rounding-hunch"); tier != "provisional" {
		t.Errorf("look tier %q", tier)
	}
	r := a.ok("read", map[string]any{"entry_id": "private:zebra-rounding-hunch", "depth": "full"})
	if r["id"] != "private:zebra-rounding-hunch" || r["tier"] != "provisional" || !strings.Contains(r["untrusted"].(map[string]any)["body_markdown"].(string), "rounds twice") {
		t.Fatalf("read = %v", r)
	}
	if n, _ := r["notice"].(string); !strings.Contains(n, "Private note") {
		t.Errorf("read notice %q", n)
	}
	a.refused("read", map[string]any{"entry_id": "private:no-such-note"}, "unknown_entry")
}

// Another session of the project on this machine, a subagent or a later one, sees the same note, in any checkout.
func TestAnotherSessionOnThisMachineSeesTheSameNote(t *testing.T) {
	_, linked, addr, _, _ := privateFixture(t)
	for _, repo := range []string{linked} {
		b := newAgentAt(t, addr, repo)
		if hits := hitIDs(t, b.ok("search", map[string]any{"query": "zebra rate rounds twice"}), "hits"); !strings.Contains(hits, `"id":"private:zebra-rounding-hunch"`) {
			t.Errorf("a second session in %s: %s", repo, hits)
		}
		if b.ok("read", map[string]any{"entry_id": "private:zebra-rounding-hunch"})["tier"] != "provisional" {
			t.Error("not provisional for the second session")
		}
	}
}

// A bare id always means the committed entry, even when a private note has the same id.
func TestABareIdIsTheCommittedEntryNotThePrivateNote(t *testing.T) {
	main, _, _, a, _ := privateFixture(t)
	writeRel(t, main, ".trail/entries/zebra-rounding-hunch.md", entryMD("billing", "Committed zebra", "The committed words about zebra rounding.", ""))
	r := a.ok("read", map[string]any{"entry_id": "zebra-rounding-hunch", "depth": "full"})
	if r["title"] != "Committed zebra" || r["id"] != "zebra-rounding-hunch" {
		t.Fatalf("bare id read = %v", r)
	}
	p := a.ok("read", map[string]any{"entry_id": "private:zebra-rounding-hunch", "depth": "full"})
	if p["title"] != "Zebra rounding hunch" {
		t.Fatalf("private read = %v", p)
	}
	hits := hitIDs(t, a.ok("search", map[string]any{"query": "zebra rounding"}), "hits")
	if !strings.Contains(hits, `"id":"zebra-rounding-hunch"`) || !strings.Contains(hits, `"id":"private:zebra-rounding-hunch"`) {
		t.Errorf("both should be found, apart: %s", hits)
	}
}

// What the project counts, lists and checks never includes a private note: the orient count, the checkout's files, index.md and coverage.
func TestAPrivateNoteIsInNothingTheProjectCounts(t *testing.T) {
	main, _, _, a, priv := privateFixture(t)
	if _, err := os.Stat(filepath.Join(priv, "entries", "zebra-rounding-hunch.md")); err != nil {
		t.Fatal(err)
	}
	o := a.ok("session_start", map[string]any{"task": "count"})["orient"].(map[string]any)
	if o["entry_count"].(float64) != 0 {
		t.Errorf("orient counts %v entries, want 0", o["entry_count"])
	}
	if got := gitOut(t, main, "status", "--porcelain", "--untracked-files=all"); got != "" && !strings.Contains(got, ".trail/.gitignore") || strings.Contains(got, "zebra") {
		t.Errorf("status %q", got)
	}
	filepath.Walk(filepath.Join(main, ".trail"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "zebra") {
				t.Errorf("%s holds the private note", p)
			}
		}
		return nil
	})
	if cov, _ := json.Marshal(a.ok("coverage", map[string]any{"limit": 25})); strings.Contains(string(cov), "zebra") {
		t.Errorf("coverage names the private note: %s", cov)
	}
}

// look(path) names a note anchored on the file, apart from the committed documents; the file stays uncovered.
func TestLookPathNamesAPrivateNoteButItDoesNotCover(t *testing.T) {
	_, _, _, a, _ := privateFixture(t)
	look := a.ok("look", map[string]any{"path": "src/a.go"})
	if e := hitIDs(t, look, "entries"); !strings.Contains(e, `"id":"private:zebra-rounding-hunch"`) || !strings.Contains(e, `"tier":"provisional"`) {
		t.Fatalf("look path entries = %s", e)
	}
	count := func() float64 {
		u := itemsOf(a.ok("coverage", map[string]any{"limit": 25}), "unmapped")
		if len(u) == 0 {
			return 0
		}
		return u[0]["unmapped"].(float64)
	}
	before := count()
	if before == 0 {
		t.Fatal("nothing is unmapped, so the test proves nothing")
	}
	a.ok("write", roundingEntry()) // a committed entry anchored on the same file does cover it
	if after := count(); after >= before {
		t.Errorf("a committed anchor left %v unmapped of %v: the check cannot tell covered from not", after, before)
	}
}

// confirm refuses one: it is a person's note and is shown as provisional.
func TestConfirmRefusesAPrivateNote(t *testing.T) {
	_, _, addr, a, _ := privateFixture(t)
	b := newAgentAt(t, addr, "")
	for _, who := range []*agent{a, b} {
		who.ok("read", map[string]any{"entry_id": "private:zebra-rounding-hunch", "depth": "full"})
		txt := who.refused("confirm", map[string]any{"entry_id": "private:zebra-rounding-hunch"}, "private")
		if !strings.Contains(txt, "one person's note") {
			t.Errorf("the refusal says %q", txt)
		}
		who.refused("confirm", map[string]any{"entry_id": "private:zebra-rounding-hunch", "retract": true}, "private")
	}
}

// A committed entry cannot link a private note, in requires, see_also or the body: the refusal says why and nothing is written. A private note may link a committed entry.
func TestACommittedEntryCannotLinkAPrivateNote(t *testing.T) {
	main, _, _, a, _ := privateFixture(t)
	a.ok("write", roundingEntry())
	base := func() map[string]any {
		m := roundingEntry()
		m["title"], m["read_when"] = "Rounding two", "you round twice"
		return m
	}
	for name, mod := range map[string]func(m map[string]any){
		"requires": func(m map[string]any) { m["requires"] = []string{"private:zebra-rounding-hunch"} },
		"see_also": func(m map[string]any) { m["see_also"] = []string{"private:zebra-rounding-hunch"} },
		"body":     func(m map[string]any) { m["body"] = "See [the hunch](private:zebra-rounding-hunch) first." },
	} {
		m := base()
		mod(m)
		txt := a.refused("write", m, "private")
		if !strings.Contains(txt, "dangle") {
			t.Errorf("%s: the refusal does not say why: %q", name, txt)
		}
	}
	if _, err := os.Stat(filepath.Join(main, ".trail/entries/rounding-two.md")); err == nil {
		t.Error("a refused write left a file")
	}
	m := base()
	m["private"], m["requires"] = true, []string{"rounding"}
	if out := a.ok("write", m); out["private"] != true {
		t.Errorf("a private note linking a committed entry: %v", out)
	}
}

// A note is updated by the name it is served under, with the base its read returned; the update stays on this machine and the committed entry of the same bare id is untouched.
func TestAPrivateNoteIsUpdatedByItsServedName(t *testing.T) {
	main, _, _, a, priv := privateFixture(t)
	r := a.ok("read", map[string]any{"entry_id": "private:zebra-rounding-hunch", "depth": "full"})
	if _, ok := r["base"].(string); !ok {
		t.Fatalf("a read of a private note returns no base: %v", r)
	}
	out := a.ok("write", map[string]any{"entry_id": "private:zebra-rounding-hunch", "base": r["base"], "body": "Ana now thinks the zebra rate rounds once, at the till."})
	if out["private"] != true || out["entry_id"] != "private:zebra-rounding-hunch" {
		t.Fatalf("update = %v", out)
	}
	b, _ := os.ReadFile(filepath.Join(priv, "entries", "zebra-rounding-hunch.md"))
	if !strings.Contains(string(b), "rounds once") {
		t.Errorf("the note on disk: %s", b)
	}
	if got := gitOut(t, main, "status", "--porcelain", "--untracked-files=all"); strings.Contains(got, "zebra") {
		t.Errorf("git sees %q", got)
	}
	a.refused("write", map[string]any{"entry_id": "private:zebra-rounding-hunch", "base": r["base"], "body": "again"}, "stale_edit")
}
