package mcp_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// filesFixture is a checkout on files with two signs, a tag, a stale entry, a dormant one, a broken file and a docs section.
func filesFixture(t *testing.T, repo string) {
	t.Helper()
	writeRel(t, repo, ".trail/id", "ff\n")
	writeRel(t, repo, ".trail/settings.yml", "format: 1\nstore: files\ndocs: [docs]\n")
	writeRel(t, repo, ".trail/map.md", "# Signs\n\n- Billing\n  - Rounding\n- Shipping\n\n# Tags\n\n- backend: server code\n")
	writeRel(t, repo, "src/a.go", "package a\n")
	writeRel(t, repo, ".trail/entries/round.md", entryMD("rounding", "Invoice rounding", "Invoices round half up at the line.\n\nSecond paragraph.", "tags: [backend]\nanchors:\n  - file: src/a.go\n    hash: "+sha("package a\n")+"\n"))
	writeRel(t, repo, ".trail/entries/old.md", entryMD("billing", "Legacy tax table", "The legacy tax table lists zebra rates.", "anchors:\n  - file: src/a.go\n    hash: "+sha("package a // old\n")+"\n"))
	writeRel(t, repo, ".trail/entries/gone.md", entryMD("billing", "Gone page", "A dormant walrus page.", "dormant: true\n"))
	writeRel(t, repo, ".trail/entries/ship.md", entryMD("shipping", "Carrier labels", "Labels print on the carrier's own stock.", ""))
	writeRel(t, repo, ".trail/entries/broken.md", "---\nkind: summary\ntitle: [unclosed\n---\nx\n")
	writeRel(t, repo, "docs/billing.md", "# Billing\n\n## Voiding\n\nA voided invoice keeps its number forever.\n")
}

func TestOrientSearchAndLookFromFiles(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	filesFixture(t, repo)
	_, addr := serveHome(t, home, repo)
	a := newAgentAt(t, addr, repo)

	start := a.ok("session_start", map[string]any{"task": "orient from files"})
	if !strings.HasPrefix(storeOf(t, start), "files") {
		t.Errorf("session_start store %q", storeOf(t, start))
	}
	o := start["orient"].(map[string]any)
	if o["entry_count"].(float64) != 3 || o["stale_count"].(float64) != 1 {
		t.Errorf("counts: entries %v stale %v, want 3 and 1 (dormant and broken left out)", o["entry_count"], o["stale_count"])
	}
	if tags, _ := json.Marshal(o["tags"]); !strings.Contains(string(tags), `"backend"`) {
		t.Errorf("tags %s", tags)
	}
	if n, _ := o["notice"].(string); !strings.Contains(n, "problems in .trail/ files") || !strings.Contains(n, "broken.md") {
		t.Errorf("notice does not name the broken file: %q", n)
	}

	hits := a.ok("search", map[string]any{"query": "round half up"})
	b, _ := json.Marshal(hits["hits"])
	if !strings.Contains(string(b), `"id":"round"`) || !strings.Contains(string(b), `"sign_path":["`) || !strings.HasPrefix(storeOf(t, hits), "files") {
		t.Errorf("search hits %s store %q", b, storeOf(t, hits))
	}
	if strings.Contains(string(b), "dormant") || strings.Contains(string(b), "walrus") {
		t.Errorf("a dormant entry was found: %s", b)
	}
	doc := a.ok("search", map[string]any{"query": "voided invoice number"})
	if b, _ := json.Marshal(doc["hits"]); !strings.Contains(string(b), "docs/billing.md#voiding") {
		t.Errorf("docs section not found: %s", b)
	}
	miss := a.ok("search", map[string]any{"query": "quantum helicopter manifest"})
	if miss["miss"] != true {
		t.Errorf("no miss: %v", miss)
	}

	root := a.ok("look", map[string]any{})
	if !strings.HasPrefix(storeOf(t, root), "files") {
		t.Errorf("look store %q", storeOf(t, root))
	}
	rb, _ := json.Marshal(root["edges"])
	for _, want := range []string{`"id":"billing"`, `"id":"shipping"`} {
		if !strings.Contains(string(rb), want) {
			t.Errorf("root edges %s lack %s", rb, want)
		}
	}
	if !strings.Contains(string(rb), `"stale_count":1`) {
		t.Errorf("root edges do not count the stale entry: %s", rb)
	}
	bill := a.ok("look", map[string]any{"sign_id": "billing"})
	bb, _ := json.Marshal(bill["edges"])
	if !strings.Contains(string(bb), `"id":"rounding"`) || !strings.Contains(string(bb), `"id":"old"`) || strings.Contains(string(bb), `"gone"`) {
		t.Errorf("billing edges %s", bb)
	}
	if tier := lookTier(bill, "old"); tier != "stale" {
		t.Errorf("old tier %q", tier)
	}
	tagged := a.ok("look", map[string]any{"tag": "backend"})
	if tb, _ := json.Marshal(tagged["edges"]); !strings.Contains(string(tb), `"id":"round"`) {
		t.Errorf("tag look %s", tb)
	}
	a.refused("look", map[string]any{"sign_id": "nowhere"}, "unknown_sign")
}

func lookTier(v map[string]any, id string) string {
	edges, _ := v["edges"].([]any)
	for _, e := range edges {
		m := e.(map[string]any)
		if m["id"] == id {
			s, _ := m["tier"].(string)
			return s
		}
	}
	return ""
}

// Two worktrees on one server answer search and look from their own files.
func TestSearchAndLookFollowTheCheckout(t *testing.T) {
	main, linked := gitWorktrees(t)
	home := t.TempDir()
	_, addr := serveHome(t, home, main)
	for _, c := range []struct{ repo, body string }{{main, "Zebra rule in main."}, {linked, "Okapi rule in linked."}} {
		setStoreFiles(t, c.repo)
		writeRel(t, c.repo, ".trail/map.md", "# Signs\n\n- Billing\n")
		writeRel(t, c.repo, ".trail/entries/rule.md", entryMD("billing", "The rule", c.body, ""))
	}
	a, b := newAgentAt(t, addr, main), newAgentAt(t, addr, linked)
	if got, _ := json.Marshal(a.ok("search", map[string]any{"query": "zebra rule"})["hits"]); !strings.Contains(string(got), `"id":"rule"`) {
		t.Errorf("main did not find its own text: %s", got)
	}
	if got := b.ok("search", map[string]any{"query": "zebra rule"}); got["miss"] != true {
		t.Errorf("linked found main's text: %v", got["hits"])
	}
	lb := b.ok("look", map[string]any{"sign_id": "billing"})
	if eb, _ := json.Marshal(lb["edges"]); !strings.Contains(string(eb), "Okapi") && !strings.Contains(string(eb), "okapi") {
		t.Errorf("linked look shows %s", eb)
	}
}

func itemsOf(m map[string]any, list string) []map[string]any {
	var out []map[string]any
	l, _ := m[list].([]any)
	for _, x := range l {
		out = append(out, x.(map[string]any))
	}
	return out
}

// coverage and unmapped on a checkout on files read the checkout's own entry anchors and the code a live plan says it changes.
func TestCoverageAndUnmappedFromFiles(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	gitIn(t, repo, "init", "-q")
	for _, f := range []string{"a/x.go", "a/y.go", "b/p.go", "c/z.go", "d/w.go"} {
		putFile(t, repo, f, "package x\n")
	}
	filesFixture(t, repo)
	writeRel(t, repo, ".trail/entries/ax.md", entryMD("billing", "A x", "About a/x.", "anchors:\n  - file: a/x.go\n    hash: "+sha("package x\n")+"\n  - file: a/y.go\n    hash: "+sha("package changed\n")+"\n"))
	writeRel(t, repo, ".trail/plans/work.md", "---\nkind: plan\ntitle: Work\nread_when: you touch c\nstatus: live\nchanges: [\"code:c/\"]\n---\n## Goal\nx\n## Steps\n- [ ] Do it\n  check: `true`\n")
	commitAll(t, repo, "init")
	_, addr := serveHome(t, home, repo)
	a := newAgentAt(t, addr, repo)
	cov := a.ok("coverage", map[string]any{"limit": 25})
	if !strings.HasPrefix(storeOf(t, cov), "files") {
		t.Errorf("coverage store %q", storeOf(t, cov))
	}
	stale := map[any]bool{}
	for _, s := range itemsOf(cov, "stale") {
		stale[s["id"]] = true
	}
	if len(stale) != 2 || !stale["ax"] || !stale["old"] {
		t.Errorf("stale %v, want ax (its a/y.go changed) and old", stale)
	}
	paths := map[string]bool{}
	for _, u := range itemsOf(cov, "unmapped") {
		paths[u["path"].(string)] = true
	}
	if !paths["d"] || paths["c"] {
		t.Errorf("unmapped %v: d has no cover, c is a live plan's folder", paths)
	}
	// The pre-read hook endpoint decides from the same files.
	a.ok("read", map[string]any{"entry_id": "ax", "depth": "full"})
	got := postAPI(t, addr, "/api/pre-read", map[string]any{"runtime_session_id": "none", "project": "ff", "path": "a/x.go"})
	if got["decision"] != "unstarted" || got["entry_id"] != "ax" {
		t.Errorf("pre-read from files without a session = %v", got)
	}
}

func getJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d %v", url, resp.StatusCode, err)
	}
	return out
}

// The browser's read pages and the project list read the primary checkout's files, and the problems page names a file that does not parse while the rest load.
func TestTheBrowserReadsTheCheckoutsFiles(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	filesFixture(t, repo)
	_, addr := serveHome(t, home, repo)
	base := "http://" + addr + "/api/p/ff"

	pr := getJSON(t, base+"/problems")
	rows := itemsOf(pr, "problems")
	if len(rows) == 0 || !strings.Contains(rows[0]["path"].(string), "broken.md") || pr["errors"].(float64) < 1 {
		t.Errorf("problems %v", pr)
	}
	e := getJSON(t, base+"/entries/round")
	ent := e["entry"].(map[string]any)
	if ent["title"] != "Invoice rounding" || ent["tier"] == "stale" || !strings.Contains(ent["body_markdown"].(string), "round half up") || e["sign_id"] != "rounding" {
		t.Errorf("entry %v", e)
	}
	if old := getJSON(t, base+"/entries/old")["entry"].(map[string]any); old["tier"] != "stale" {
		t.Errorf("old tier %v", old["tier"])
	}
	if gone := getJSON(t, base+"/entries/gone")["entry"].(map[string]any); gone["tier"] != "dormant" {
		t.Errorf("a dormant entry's page shows tier %v", gone["tier"])
	}
	sg := getJSON(t, base+"/signs/billing")
	if groups, _ := json.Marshal(sg["groups"]); !strings.Contains(string(groups), `"old"`) || sg["stale"].(float64) != 1 {
		t.Errorf("sign %s stale %v", groups, sg["stale"])
	}
	mp := getJSON(t, base+"/map")
	if root := mp["root"].(map[string]any); root["entries"].(float64) != 3 || root["stale"].(float64) != 1 {
		t.Errorf("map root %v", root)
	}
	if s := getJSON(t, base+"/search?q=round+half+up"); len(itemsOf(s, "hits")) == 0 {
		t.Errorf("search %v", s)
	}
	if tg := getJSON(t, base+"/tags"); !strings.Contains(fmt.Sprint(tg["tags"]), "backend") {
		t.Errorf("tags %v", tg)
	}
	list := getJSON(t, "http://"+addr+"/api/projects")
	if ps := itemsOf(list, "projects"); len(ps) != 1 || ps[0]["entries"].(float64) != 3 {
		t.Errorf("project list %v", ps)
	}
}
