package mcp_test

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var topics = [][2]string{
	{"you change how invoices are numbered", "Numbers come from one series per year and never repeat."},
	{"you add a payment provider", "Each provider gets an adapter with its own retry schedule."},
	{"you touch the nightly export", "The export runs at two and writes a dated archive."},
	{"you resize product pictures", "Pictures are cut to three widths when uploaded."},
	{"you send a customer mail", "Mail goes through a queue and is retried twice."},
	{"you change shipping rates", "Rates come from a table keyed by zone and weight."},
	{"you rotate a signing key", "Old keys stay valid for a day after the swap."},
	{"you add a user role", "Roles are a list of rights checked on every route."},
}

func aEntry(title string) map[string]any {
	return map[string]any{"parent_sign_id": "billing", "kind": "summary", "title": title, "read_when": "you work on " + title,
		"body": "The rule for " + title + " is kept in one place.", "anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}}
}

// verify has two fresh sessions read the entry at full and confirm it; the second answer is verified.
func verify(t *testing.T, addr, main, id string) {
	t.Helper()
	for i := 0; i < 2; i++ {
		c := newAgentAt(t, addr, main)
		c.readFull(id)
		c.ok("confirm", map[string]any{"entry_id": id})
	}
}

// The whole round: a verified entry goes stale, an agent corrects it where it stands (no copy), another two sessions confirm the correction; then a verified entry that still holds gets a linked copy, the refusal names the call that ends the pair, and that call retires the original once the copy is verified.
func TestCorrectInPlaceThenAPairAndItsWayOut(t *testing.T) {
	main, _, addr := plansFixture(t)
	author := newAgentAt(t, addr, main)
	id := author.ok("write", aEntry("Rounding"))["entry_id"].(string)
	verify(t, addr, main, id)
	putFile(t, main, "src/a.go", "package a\n\n// Round now rounds half up.\nfunc Round() {}\n")

	d := newAgentAt(t, addr, main)
	r := d.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	if r["tier"] != "stale" {
		t.Fatalf("fixture: tier %v", r["tier"])
	}
	w := d.ok("write", map[string]any{"entry_id": id, "base": r["base"], "body": "Rounding is half up and happens once, at the end.",
		"anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}})
	if w["entry_id"] != id || w["tier"] != "provisional" || w["corrected"] != true {
		t.Fatalf("correction = %v", w)
	}
	if r := d.ok("read", map[string]any{"entry_id": id}); r["tier"] != "provisional" {
		t.Fatalf("read after = %v", r["tier"])
	}
	a, b := newAgentAt(t, addr, main), newAgentAt(t, addr, main)
	a.readFull(id)
	first := a.ok("confirm", map[string]any{"entry_id": id})
	b.readFull(id)
	second := b.ok("confirm", map[string]any{"entry_id": id})
	if first["tier"] != "provisional" || first["previous_tier"] != "provisional" || first["still_needed"] != float64(1) ||
		second["tier"] != "verified" || second["previous_tier"] != "provisional" || second["still_needed"] != float64(0) {
		t.Fatalf("confirm answers: %v then %v", first, second)
	}

	// a verified entry that holds: the copy, and the way out in the refusal
	id2 := author.ok("write", aEntry("Numbering"))["entry_id"].(string)
	verify(t, addr, main, id2)
	e := newAgentAt(t, addr, main)
	base := e.ok("read", map[string]any{"entry_id": id2})["base"]
	text := e.refused("write", map[string]any{"entry_id": id2, "base": base, "body": "Numbering restarts every year."}, "verified")
	copyID := strings.TrimSuffix(strings.TrimPrefix(text[strings.Index(text, "provisional entry ")+len("provisional entry "):], ""), "")
	copyID = strings.Fields(copyID)[0]
	for _, want := range []string{"resolution", "replace", copyID} {
		if !strings.Contains(text, want) {
			t.Errorf("the refusal does not say %q: %s", want, text)
		}
	}
	f := newAgentAt(t, addr, main)
	cb := f.ok("read", map[string]any{"entry_id": copyID, "depth": "full"})["base"]
	f.refused("write", map[string]any{"entry_id": copyID, "base": cb, "resolution": "replace"}, "verified")
	verify(t, addr, main, copyID)
	cb = f.ok("read", map[string]any{"entry_id": copyID})["base"]
	out := f.ok("write", map[string]any{"entry_id": copyID, "base": cb, "resolution": "replace"})
	if out["tier"] != "verified" || fmt.Sprint(out["retired"]) != "["+id2+"]" {
		t.Fatalf("retire = %v", out)
	}
	look := f.ok("look", map[string]any{"sign_id": "billing"})
	if s := fmt.Sprint(look); strings.Contains(s, "Numbering restarts") == false || strings.Contains(s, id2+" ") {
		t.Logf("look: %v", s)
	}
	// the original is still readable by id, as superseded history
	if r := f.ok("read", map[string]any{"entry_id": id2}); r["id"] != id2 {
		t.Errorf("the retired original cannot be read: %v", r)
	}
}

// session_end says what it did and where it looked: the task is closed and the session stays open, the store is the checkout's files, and the writes counted are every write that left a file, the linked copy of a verified entry included.
func TestSessionEndCountsEveryWriteThatLeftAFileAndNamesTheFiles(t *testing.T) {
	main, _, addr := plansFixture(t)
	seed := newAgentAt(t, addr, main)
	vid := seed.ok("write", aEntry("Numbering"))["entry_id"].(string)
	verify(t, addr, main, vid)

	w := newAgentAt(t, addr, main)
	w.ok("write", aEntry("Rounding"))
	w.ok("write", aEntry("Tax lines"))
	base := w.ok("read", map[string]any{"entry_id": vid})["base"]
	w.refused("write", map[string]any{"entry_id": vid, "base": base, "body": "Different words."}, "verified")
	w.refused("write", map[string]any{"entry_id": "no-such", "base": "x", "body": "y"}, "unknown_entry") // writes nothing
	end := w.ok("session_end", map[string]any{})
	if end["writes"] != float64(3) {
		t.Errorf("writes = %v, want 3: two new entries and one linked copy", end["writes"])
	}
	if s, _ := end["store"].(string); !strings.HasPrefix(s, "files") || strings.Contains(s, "does not read") {
		t.Errorf("store = %q", s)
	}
	if s, _ := end["session"].(string); end["closed"] != true || strings.HasPrefix(s, "open") || !strings.Contains(s, "session_start") {
		t.Errorf("closed %v, session %q", end["closed"], s)
	}
}

// session_end in files mode holds the task open for an entry anchored to a file the session edited, as the database's does: the files are what it reads.
func TestSessionEndInFilesModeListsEntriesOfEditedFiles(t *testing.T) {
	main, _, addr, st := writeFixture(t)
	writeRel(t, main, ".trail/map.md", "# Signs\n\n- Billing\n")
	seed := newAgentAt(t, addr, main)
	id := seed.ok("write", aEntry("Rounding"))["entry_id"].(string)
	e := newAgentAt(t, addr, main)
	if _, err := st.DB.Exec(`INSERT INTO events (session_id, at, tool, target, result, task_id) VALUES (?, ?, 'edit', 'src/a.go', 'ok', (SELECT id FROM tasks WHERE session_id = ? ORDER BY id DESC LIMIT 1))`, e.sid, time.Now().UTC().Format(time.RFC3339Nano), e.sid); err != nil {
		t.Fatal(err)
	}
	text := e.refused("session_end", map[string]any{}, "unconfirmed_edits")
	if !strings.Contains(text, id) {
		t.Errorf("the refusal does not name %s: %s", id, text)
	}
	base := e.ok("read", map[string]any{"entry_id": id, "depth": "full"})["base"]
	e.ok("write", map[string]any{"entry_id": id, "base": base, "body": "The rule for Rounding is kept in one place, and a.go edits update it."})
	if end := e.ok("session_end", map[string]any{}); end["closed"] != true {
		t.Errorf("session_end = %v", end)
	}
}

// An update without base is refused with the way to get one, and the schema says where base belongs.
func TestAnUpdateWithoutBaseSaysHowToGetOne(t *testing.T) {
	main, _, addr := plansFixture(t)
	a := newAgentAt(t, addr, main)
	id := a.ok("write", aEntry("Rounding"))["entry_id"].(string)
	text := a.refused("write", map[string]any{"entry_id": id, "body": "New words for the rule."}, "stale_edit")
	if !strings.Contains(text, "read") || !strings.Contains(text, "base") {
		t.Errorf("refusal: %s", text)
	}
}

// A read in files mode says where the entry stands in one line, lists each neighbour once as a name with its tier, and past five of a kind says how many more there are; nothing a reader needs for trust or for drift is cut.
func TestAFilesReadIsShortWhereItRepeated(t *testing.T) {
	main, _, addr := plansFixture(t)
	a := newAgentAt(t, addr, main)
	var ids []string
	for i := 0; i < 8; i++ {
		e := aEntry(fmt.Sprintf("Neighbour %c", 'a'+i))
		e["read_when"] = topics[i][0]
		e["body"] = topics[i][1]
		ids = append(ids, a.ok("write", e)["entry_id"].(string))
	}
	hub := aEntry("Hub")
	hub["see_also"] = ids
	hubID := a.ok("write", hub)["entry_id"].(string)
	// one of the neighbours points back at the hub, which must not list it twice
	back := a.ok("read", map[string]any{"entry_id": ids[0]})
	a.ok("write", map[string]any{"entry_id": ids[0], "base": back["base"], "see_also": []string{hubID}})

	r := a.ok("read", map[string]any{"entry_id": hubID, "depth": "full"})
	path, ok := r["path"].(string)
	if !ok || !strings.Contains(path, "Billing (billing)") || strings.Contains(path, "\n") || !strings.Contains(path, " > ") {
		t.Fatalf("path = %#v", r["path"])
	}
	related, _ := r["related"].([]any)
	if len(related) != 6 || !strings.Contains(fmt.Sprint(related[0]), "see_also "+ids[0]) || !strings.Contains(fmt.Sprint(related[0]), "provisional") || !strings.Contains(fmt.Sprint(related[5]), "3 more") {
		t.Fatalf("related = %v", related)
	}
	if back, _ := r["backlinks"].([]any); len(back) != 0 {
		t.Errorf("backlinks repeat related: %v", back)
	}
	for _, k := range []string{"tier", "anchors", "base", "untrusted"} {
		if r[k] == nil {
			t.Errorf("read lost %s", k)
		}
	}
}
