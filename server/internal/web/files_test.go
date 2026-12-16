package web_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
	"github.com/TheAmbitiousCorry/trails/internal/mcp"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/web"
)

const creditPlan = "---\nkind: plan\ntitle: Credit notes\nread_when: you reverse invoices\nstatus: live\nroadmap: roadmap:credit-notes\nchanges: [\"code:src/billing/void.go\"]\n---\n## Goal\nIssue a credit note against a voided invoice.\n## Steps\n- [x] Add the credit_notes table\n  check: `go test ./billing`\n\n- [ ] Add the void route\n  check: `curl -X POST :8080/void` returns 201\n"

const creditItem = "---\nkind: roadmap\ntitle: Credit notes\nread_when: you plan billing work\nlane: now\nrank: 10\noutcome: A voided invoice can be reversed by a credit note.\nwhy: Finance voids and re-issues by hand today.\nplan: plan:credit-notes\n---\n"

const searchItem = "---\nkind: roadmap\ntitle: Search by invoice number\nread_when: you plan search work\nlane: next\nrank: 20\noutcome: Finance finds an invoice by its number.\nwhy: Support asks for it weekly.\n---\n"

const voidSrc = "package billing\n\n// Void marks an invoice void.\nfunc Void() {}\n"

// filesRepo is a git checkout whose map is its own .trail/ files: two signs, a plan, two roadmap items and one entry, committed.
func filesRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	files := map[string]string{
		".trail/settings.yml":              "format: 1\nstore: files\n",
		".trail/map.md":                    "# Signs\n\n- Billing\n- Search\n",
		".trail/.gitignore":                ".journal\n.*.tmp\n",
		".trail/plans/credit-notes.md":     creditPlan,
		".trail/roadmap/credit-notes.md":   creditItem,
		".trail/roadmap/search-numbers.md": searchItem,
		".trail/entries/void-rules.md":     "---\nkind: summary\nsign: billing\ntitle: Void rules\nread_when: you void an invoice\n---\nA voided invoice is never edited.\n",
		"src/billing/void.go":              voidSrc,
	}
	for rel, text := range files {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.EnsureID(repo); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "add", "-A")
	git(t, repo, "-c", "user.name=Ana Lopez", "-c", "user.email=a@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "base")
	git(t, repo, "config", "user.name", "Ana Lopez")
	return repo
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// ffix is a server holding one project on files.
type ffix struct {
	t    *testing.T
	repo string
	addr string
	id   string
	home string
	reg  *project.Registry
}

func serveFiles(t *testing.T, repos ...string) *ffix {
	t.Helper()
	home := t.TempDir()
	reg := project.NewRegistry(home, 0)
	t.Cleanup(func() { reg.Close() })
	var p *project.Project
	for _, r := range repos {
		var err error
		if p, err = reg.Open(r); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Open(r); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mcp.Handler(reg, ln.Addr().String())}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return &ffix{t: t, repo: repos[0], addr: ln.Addr().String(), id: p.ID, home: home, reg: reg}
}

func newFilesFix(t *testing.T) *ffix { return serveFiles(t, filesRepo(t)) }

// serveWebOnly mounts the browser's routes with no Host and Origin guard in front, to show that the routes themselves refuse a request that did not come from their own pages.
func serveWebOnly(t *testing.T, repo string) *ffix {
	t.Helper()
	reg := project.NewRegistry(t.TempDir(), 0)
	t.Cleanup(func() { reg.Close() })
	p, err := reg.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	web.Register(mux, reg, func(next http.Handler) http.Handler { return next })
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return &ffix{t: t, repo: repo, addr: ln.Addr().String(), id: p.ID, reg: reg}
}

type reply struct {
	code int
	body string
}

func (r reply) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.body), &m); err != nil {
		t.Fatalf("not JSON (%d): %s", r.code, r.body)
	}
	return m
}

// do sends a request as the page itself would: its own origin and JSON; headers override.
func (f *ffix) do(method, route string, body any, headers map[string]string) reply {
	f.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, "http://"+f.addr+"/api/p/"+f.id+route, rd)
	if err != nil {
		f.t.Fatal(err)
	}
	if method != "GET" {
		req.Header.Set("Origin", "http://"+f.addr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return reply{resp.StatusCode, string(b)}
}

func (f *ffix) get(route string) reply            { return f.do("GET", route, nil, nil) }
func (f *ffix) post(route string, body any) reply { return f.do("POST", route, body, nil) }

func (f *ffix) read(rel string) string {
	b, _ := os.ReadFile(filepath.Join(f.repo, filepath.FromSlash(rel)))
	return string(b)
}

func (f *ffix) write(rel, text string) {
	f.t.Helper()
	p := filepath.Join(f.repo, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// seen is the body the page sends to approve: the version of the words its own read carried, taken now, as the page took it when it rendered.
func (f *ffix) seen(kind, id string, h map[string]string) map[string]any {
	f.t.Helper()
	path := "/documents/" + kind + "/" + id
	if kind == "entry" {
		path = "/entries/" + id
	}
	r := f.do("GET", path, nil, h)
	text := str(r.json(f.t), "text")
	if r.code != 200 || text == "" {
		f.t.Fatalf("the page for %s carries no text: %d %s", path, r.code, r.body)
	}
	return map[string]any{"text": text}
}

func (f *ffix) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(f.repo, filepath.FromSlash(rel)))
	return err == nil
}

func str(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[k]
	}
	s, _ := cur.(string)
	return s
}

func TestAFilesPlanPageShowsItsStateStepsAndTheCheckout(t *testing.T) {
	f := newFilesFix(t)
	list := f.get("/plans")
	if list.code != 200 {
		t.Fatalf("%d %s", list.code, list.body)
	}
	plans, _ := list.json(t)["plans"].([]any)
	if len(plans) != 1 || str(plans[0].(map[string]any), "id") != "credit-notes" || str(plans[0].(map[string]any), "state") != "live" {
		t.Fatalf("plans: %s", list.body)
	}
	r := f.get("/documents/plan/credit-notes")
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	m := r.json(t)
	if str(m, "title") != "Credit notes" || str(m, "tier") != "provisional" || str(m, "state") != "live" {
		t.Errorf("title, tier or state: %s", r.body)
	}
	steps, _ := m["document"].(map[string]any)["steps"].([]any)
	if len(steps) != 2 || steps[0].(map[string]any)["done"] != true || steps[1].(map[string]any)["done"] != false || str(steps[1].(map[string]any), "check") == "" {
		t.Errorf("steps: %v", steps)
	}
	if strings.Contains(str(m, "body_markdown"), "credit_notes table") || !strings.Contains(str(m, "body_markdown"), "Issue a credit note") {
		t.Errorf("the body still holds the step lines, or lost the goal: %q", str(m, "body_markdown"))
	}
	if str(m, "checkout", "path") != f.repo || str(m, "checkout", "branch") != "main" {
		t.Errorf("checkout: %v", m["checkout"])
	}
	if r := f.get("/documents/plan/nothing"); r.code != 404 {
		t.Errorf("an unknown plan: %d", r.code)
	}
	if r := f.get("/documents/note/credit-notes"); r.code != 404 {
		t.Errorf("an unknown kind: %d", r.code)
	}
}

// Approving writes one confirmation line by the person, under confirm/plan/, and changes nothing else: no stage, no commit.
func TestApprovingAPlanFromTheBrowserWritesOneLineAndNeverStagesOrCommits(t *testing.T) {
	f := newFilesFix(t)
	head := git(t, f.repo, "rev-parse", "HEAD")
	r := f.post("/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil))
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if str(r.json(t), "tier") != "verified" {
		t.Errorf("answer: %s", r.body)
	}
	line := f.read(".trail/confirm/plan/credit-notes.jsonl")
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, `"by":"user:Ana Lopez"`) || !strings.Contains(line, `"unit":"plan:credit-notes"`) {
		t.Errorf("the confirmation line: %q", line)
	}
	if got := git(t, f.repo, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved from %s to %s", head, got)
	}
	if staged := git(t, f.repo, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("something was staged: %s", staged)
	}
	if st := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); st != "?? .trail/confirm/plan/credit-notes.jsonl" {
		t.Errorf("git status: %q", st)
	}
	again := f.get("/documents/plan/credit-notes").json(t)
	if str(again, "tier") != "verified" || again["uncommitted"] != float64(1) {
		t.Errorf("after approving: tier %q, uncommitted %v", str(again, "tier"), again["uncommitted"])
	}
}

// A page on another site can make the browser send a request to this server; each of these must write nothing. It runs twice: behind the server's Host and Origin guard, and with the routes alone, because the routes check for themselves.
func TestWriteRoutesRefuseARequestThatDoesNotComeFromThePage(t *testing.T) {
	cases := map[string]map[string]string{
		"another origin":           {"Origin": "http://evil.example"},
		"the null origin":          {"Origin": "null"},
		"the same host over https": {"Origin": "https://127.0.0.1"},
		"a cross-site fetch":       {"Sec-Fetch-Site": "cross-site"},
		"a same-site fetch":        {"Sec-Fetch-Site": "same-site"},
		"a form post (plain text)": {"Content-Type": "text/plain"},
		"a form post (urlencoded)": {"Content-Type": "application/x-www-form-urlencoded"},
		"no content type":          {"Content-Type": ""},
	}
	for layer, mk := range map[string]func(*testing.T) *ffix{
		"behind the guard": newFilesFix,
		"routes alone":     func(t *testing.T) *ffix { return serveWebOnly(t, filesRepo(t)) },
	} {
		f := mk(t)
		for name, h := range cases {
			r := f.do("POST", "/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil), h)
			if r.code != http.StatusForbidden && r.code != http.StatusUnsupportedMediaType {
				t.Errorf("%s, %s: %d %s", layer, name, r.code, r.body)
			}
		}
		if f.exists(".trail/confirm") {
			t.Errorf("%s: a refused request wrote a confirmation", layer)
		}
		// the page itself, and a script on the machine with no browser headers, are let through
		if r := f.do("POST", "/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil), map[string]string{"Origin": "", "Sec-Fetch-Site": ""}); r.code != 200 {
			t.Errorf("%s: a client with no browser headers: %d %s", layer, r.code, r.body)
		}
	}
}

// A checkout in the middle of a rebase or merge takes no write from the page, and says why.
func TestAWriteIntoACheckoutMidMergeIsRefused(t *testing.T) {
	f := newFilesFix(t)
	head := git(t, f.repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(f.repo, ".git", "MERGE_HEAD"), []byte(head+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := f.post("/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil))
	if r.code != http.StatusConflict || str(r.json(t), "error") != "git_busy" || !strings.Contains(str(r.json(t), "fix"), "merge") {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if f.exists(".trail/confirm") {
		t.Error("a refused write left a confirmation")
	}
	if got := f.get("/documents/plan/credit-notes").json(t); str(got, "busy") != "merge" {
		t.Errorf("the page does not say what git is in the middle of: %v", got["busy"])
	}
	os.Remove(filepath.Join(f.repo, ".git", "MERGE_HEAD"))
	if r := f.post("/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil)); r.code != 200 {
		t.Errorf("after the merge ended: %d %s", r.code, r.body)
	}
}

func TestPlanRoutesOnADatabaseProjectAreRefused(t *testing.T) {
	repo := t.TempDir()
	if _, err := store.EnsureID(repo); err != nil {
		t.Fatal(err)
	}
	f := serveFiles(t, repo)
	if r := f.get("/plans"); r.code != 200 || len(r.json(t)["plans"].([]any)) != 0 {
		t.Errorf("plans of a database project: %d %s", r.code, r.body)
	}
	r := f.post("/documents/plan/credit-notes/approve", map[string]any{"text": "sha256:any"})
	if r.code != http.StatusConflict || str(r.json(t), "error") != "store_db" {
		t.Errorf("approve: %d %s", r.code, r.body)
	}
}

// A private note is one person's and always provisional: the approve route refuses it by its served name, and by its bare id there is no such committed entry.
func TestAPrivateNoteCannotBeApproved(t *testing.T) {
	f := newFilesFix(t)
	r := f.post("/entries", entryIn(t, newEntry, map[string]any{"private": true}))
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	m := r.json(t)
	id := str(m, "entry_id")
	r = f.post("/documents/entry/private:"+id+"/approve", map[string]any{"text": str(m, "text")})
	if r.code != 400 || !strings.HasPrefix(r.body, "private: ") {
		t.Errorf("approve of a private note: %d %s", r.code, r.body)
	}
	if r = f.post("/documents/entry/"+id+"/approve", map[string]any{"text": str(m, "text")}); r.code != 404 {
		t.Errorf("approve of the bare id: %d %s", r.code, r.body)
	}
	if got := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Errorf("git sees %q", got)
	}
}

func TestTheRoadmapListsItemsByLaneAndRankWithTheCaps(t *testing.T) {
	f := newFilesFix(t)
	f.write(".trail/roadmap/zeta.md", strings.Replace(creditItem, "rank: 10", "rank: 5", 1))
	f.write(".trail/roadmap/zeta.md", strings.NewReplacer("title: Credit notes", "title: Zeta", "plan: plan:credit-notes\n", "").Replace(strings.Replace(creditItem, "rank: 10", "rank: 5", 1)))
	f.write(".trail/roadmap/odd.md", strings.Replace(searchItem, "lane: next", "lane: someday", 1))
	r := f.get("/roadmap")
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	lanes, _ := r.json(t)["lanes"].([]any)
	var names []string
	byName := map[string]map[string]any{}
	for _, l := range lanes {
		m := l.(map[string]any)
		names = append(names, str(m, "lane"))
		byName[str(m, "lane")] = m
	}
	if strings.Join(names, ",") != "now,next,later,someday" {
		t.Fatalf("lanes: %v", names)
	}
	if byName["now"]["cap"] != float64(3) || byName["next"]["cap"] != float64(8) || byName["later"]["cap"] != float64(0) {
		t.Errorf("caps: now %v next %v later %v", byName["now"]["cap"], byName["next"]["cap"], byName["later"]["cap"])
	}
	now, _ := byName["now"]["items"].([]any)
	if len(now) != 2 || str(now[0].(map[string]any), "id") != "zeta" || str(now[1].(map[string]any), "id") != "credit-notes" {
		t.Errorf("now, by rank: %v", now)
	}
	first := now[1].(map[string]any)
	if str(first, "outcome") == "" || str(first, "why") == "" {
		t.Errorf("an item has its outcome and why: %v", first)
	}
	if links, _ := first["links"].([]any); len(links) != 1 || str(links[0].(map[string]any), "target") != "plan:credit-notes" || str(links[0].(map[string]any), "state") != "live" {
		t.Errorf("the plan an item names: %v", first["links"])
	}
	if next, _ := byName["next"]["items"].([]any); len(next) != 1 || str(next[0].(map[string]any), "id") != "search-numbers" {
		t.Errorf("next: %v", next)
	}
	if later, _ := byName["later"]["items"].([]any); len(later) != 0 {
		t.Errorf("later is empty and must still be listed: %v", later)
	}
}

// A cap read from settings.yml is the cap shown, and a lane over it is still listed in full.
func TestTheRoadmapShowsTheCapFromSettings(t *testing.T) {
	f := newFilesFix(t)
	f.write(".trail/settings.yml", "format: 1\nstore: files\nroadmap_now_cap: 1\n")
	lanes, _ := f.get("/roadmap").json(t)["lanes"].([]any)
	now := lanes[0].(map[string]any)
	if now["cap"] != float64(1) || len(now["items"].([]any)) != 1 {
		t.Errorf("now: %v", now)
	}
}

func TestARoadmapItemPageShowsItsOutcomeAndItsPlan(t *testing.T) {
	f := newFilesFix(t)
	r := f.get("/documents/roadmap/credit-notes")
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	m := r.json(t)
	doc, _ := m["document"].(map[string]any)
	if str(doc, "lane") != "now" || doc["rank"] != float64(10) || str(doc, "outcome") == "" || str(m, "kind") != "roadmap" {
		t.Errorf("%s", r.body)
	}
	if r := f.get("/documents/plan/search-numbers"); r.code != 404 {
		t.Errorf("a roadmap item asked for as a plan: %d", r.code)
	}
	if r := f.post("/documents/roadmap/credit-notes/approve", f.seen("roadmap", "credit-notes", nil)); r.code != 200 {
		t.Errorf("approving a roadmap item: %d %s", r.code, r.body)
	}
	if !f.exists(".trail/confirm/roadmap/credit-notes.jsonl") {
		t.Error("the line is not under confirm/roadmap/")
	}
}

func TestTheRoadmapOfADatabaseProjectIsEmpty(t *testing.T) {
	repo := t.TempDir()
	store.EnsureID(repo)
	f := serveFiles(t, repo)
	if r := f.get("/roadmap"); r.code != 200 || len(r.json(t)["lanes"].([]any)) != 0 {
		t.Errorf("%d %s", r.code, r.body)
	}
}

// twoCheckouts is a project bound to its main checkout and a worktree on another branch.
func twoCheckouts(t *testing.T) (*ffix, string) {
	t.Helper()
	main := filesRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, main, "worktree", "add", "-q", "-b", "feature", wt)
	return serveFiles(t, main, wt), wt
}

func TestStatusListsTheBoundCheckoutsAndTheSelectedOne(t *testing.T) {
	f, wt := twoCheckouts(t)
	m := f.get("/status").json(t)
	list, _ := m["checkouts"].([]any)
	if str(m, "store") != "files" || len(list) != 2 || str(m, "checkout", "path") != f.repo || str(m, "checkout", "branch") != "main" {
		t.Fatalf("%v", m)
	}
	if first := list[0].(map[string]any); first["primary"] != true || str(first, "path") != f.repo {
		t.Errorf("the primary is not first: %v", list)
	}
	if second := list[1].(map[string]any); str(second, "branch") != "feature" || second["primary"] != false {
		t.Errorf("the worktree: %v", second)
	}
	sel := f.do("GET", "/status", nil, map[string]string{"X-Trails-Checkout": wt}).json(t)
	if str(sel, "checkout", "path") != wt || str(sel, "checkout", "branch") != "feature" || sel["checkout"].(map[string]any)["primary"] != false {
		t.Errorf("selected: %v", sel["checkout"])
	}
	// an unbound claim on a read is not followed
	other := t.TempDir()
	un := f.do("GET", "/status", nil, map[string]string{"X-Trails-Checkout": other}).json(t)
	if str(un, "checkout", "path") != f.repo {
		t.Errorf("an unbound claim was followed: %v", un["checkout"])
	}
}

// A page set to the worktree reads the worktree's files and writes there, never in the main checkout.
func TestAWriteLandsInTheSelectedCheckoutOnly(t *testing.T) {
	f, wt := twoCheckouts(t)
	os.WriteFile(filepath.Join(wt, ".trail/plans/credit-notes.md"), []byte(strings.Replace(creditPlan, "Credit notes", "Credit notes on the branch", 1)), 0o644)
	if got := str(f.do("GET", "/documents/plan/credit-notes", nil, map[string]string{"X-Trails-Checkout": wt}).json(t), "title"); got != "Credit notes on the branch" {
		t.Fatalf("the worktree's plan title: %q", got)
	}
	if got := str(f.get("/documents/plan/credit-notes").json(t), "title"); got != "Credit notes" {
		t.Fatalf("the main checkout's plan title: %q", got)
	}
	r := f.do("POST", "/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", map[string]string{"X-Trails-Checkout": wt}), map[string]string{"X-Trails-Checkout": wt})
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if _, err := os.Stat(filepath.Join(wt, ".trail/confirm/plan/credit-notes.jsonl")); err != nil {
		t.Errorf("not written in the worktree: %v", err)
	}
	if f.exists(".trail/confirm") {
		t.Error("the main checkout was written to")
	}
	if got := f.do("GET", "/status", nil, map[string]string{"X-Trails-Checkout": wt}).json(t)["uncommitted"]; got != float64(2) {
		t.Errorf("the worktree's uncommitted files (its changed plan and the new line): %v", got)
	}
	if got := f.get("/status").json(t)["uncommitted"]; got != float64(0) {
		t.Errorf("the main checkout's uncommitted files: %v", got)
	}
}

// A write that names a checkout the project does not hold is refused, not sent to the primary.
func TestAWriteNamingAnUnboundCheckoutIsRefused(t *testing.T) {
	f, _ := twoCheckouts(t)
	other := filesRepo(t)
	for name, claim := range map[string]string{"another repository": other, "a path that is not there": "/nowhere/at/all", "a relative path": "wt"} {
		r := f.do("POST", "/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil), map[string]string{"X-Trails-Checkout": claim})
		if r.code != http.StatusConflict || str(r.json(t), "error") != "unknown_checkout" {
			t.Errorf("%s: %d %s", name, r.code, r.body)
		}
	}
	if f.exists(".trail/confirm") || filepath.Base(other) == "" {
		t.Error("a refused write left a confirmation")
	}
	if _, err := os.Stat(filepath.Join(other, ".trail/confirm")); err == nil {
		t.Error("the unbound checkout was written to")
	}
}

func TestStatusCountsUncommittedFilesAndReportsTheFirstProblem(t *testing.T) {
	f := newFilesFix(t)
	if m := f.get("/status").json(t); m["uncommitted"] != float64(0) || m["problems"].(map[string]any)["errors"] != float64(0) {
		t.Fatalf("clean: %v", m)
	}
	f.write(".trail/roadmap/search-numbers.md", strings.Replace(searchItem, "rank: 20", "rank: x", 1))
	f.write(".trail/entries/aaa.txt", "x") // a warning whose path sorts before the error's
	m := f.get("/status").json(t)
	pr := m["problems"].(map[string]any)
	if m["uncommitted"] != float64(2) || pr["errors"].(float64) < 1 || pr["warnings"].(float64) < 1 {
		t.Errorf("uncommitted %v, problems %v", m["uncommitted"], pr)
	}
	first, _ := pr["first"].(map[string]any)
	if str(first, "severity") != "error" || str(first, "path") == "" || first["line"].(float64) < 1 || str(first, "msg") == "" {
		t.Errorf("the first problem should be an error with a place: %v", first)
	}
}

func TestStatusOfADatabaseProjectSaysSoAndNothingElse(t *testing.T) {
	repo := t.TempDir()
	store.EnsureID(repo)
	f := serveFiles(t, repo)
	m := f.get("/status").json(t)
	if str(m, "store") != "database" || m["uncommitted"] != float64(0) || m["busy"] != "" || m["problems"].(map[string]any)["errors"] != float64(0) {
		t.Errorf("%v", m)
	}
}

// The pages that read entries follow the selected checkout too: an entry that exists only on the worktree's branch is there and not in main.
func TestEntryPagesReadTheSelectedCheckout(t *testing.T) {
	f, wt := twoCheckouts(t)
	os.WriteFile(filepath.Join(wt, ".trail/entries/only-here.md"), []byte("---\nkind: summary\nsign: billing\ntitle: Only on the branch\nread_when: you are on the branch\n---\nBranch text.\n"), 0o644)
	pick := map[string]string{"X-Trails-Checkout": wt}
	if r := f.do("GET", "/entries/only-here", nil, pick); r.code != 200 || str(r.json(t), "entry", "title") != "Only on the branch" {
		t.Errorf("the worktree's entry: %d %s", r.code, r.body)
	}
	if r := f.get("/entries/only-here"); r.code != 404 {
		t.Errorf("the same entry in main: %d", r.code)
	}
	if r := f.do("GET", "/search?q=branch", nil, pick); !strings.Contains(r.body, "only-here") {
		t.Errorf("search in the worktree: %s", r.body)
	}
	if r := f.get("/search?q=branch"); strings.Contains(r.body, "only-here") {
		t.Errorf("search in main finds the worktree's entry: %s", r.body)
	}
}

const newEntry = `{"sign":"billing","kind":"summary","title":"Credit note numbering","read_when":"you number credit notes","body_markdown":"Each workspace has its own series that never reuses a number.","tags":["backend"],"anchors":[{"type":"file","path":"src/billing/void.go"}]}`

func entryIn(t *testing.T, raw string, patch map[string]any) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	for k, v := range patch {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	return m
}

func TestCreatingADocumentWritesOneEntryFileAndNothingElse(t *testing.T) {
	f := newFilesFix(t)
	r := f.post("/entries", entryIn(t, newEntry, nil))
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	m := r.json(t)
	id := str(m, "entry_id")
	if id == "" || str(m, "tier") != "provisional" || m["private"] == true {
		t.Fatalf("%s", r.body)
	}
	text := f.read(".trail/entries/" + id + ".md")
	for _, want := range []string{"title: Credit note numbering", "sign: billing", "kind: summary", "file: src/billing/void.go", "never reuses a number"} {
		if !strings.Contains(text, want) {
			t.Errorf("the file lacks %q:\n%s", want, text)
		}
	}
	head := git(t, f.repo, "rev-parse", "HEAD")
	if st := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); st != "?? .trail/entries/"+id+".md" {
		t.Errorf("git status: %q", st)
	}
	if git(t, f.repo, "diff", "--cached", "--name-only") != "" || git(t, f.repo, "rev-parse", "HEAD") != head {
		t.Error("something was staged or committed")
	}
	if got := f.get("/entries/" + id).json(t); str(got, "entry", "title") != "Credit note numbering" {
		t.Errorf("the page for the new entry: %v", got)
	}
}

// Every one of these is a rule an agent's write meets; the browser meets the same ones, says which, and writes nothing.
func TestCreatingADocumentIsRefusedByTheAgentsRules(t *testing.T) {
	f := newFilesFix(t)
	secret := "AKIA" + "QX7EXAMPLE4FAKE9"
	cases := map[string]struct {
		patch map[string]any
		rule  string
	}{
		"a secret in the body":     {map[string]any{"body_markdown": "The key is " + secret}, "secret"},
		"a secret in the title":    {map[string]any{"title": "Key " + secret}, "secret"},
		"an anchor on .env":        {map[string]any{"anchors": []map[string]any{{"type": "file", "path": ".env"}}}, "anchor"},
		"an anchor outside":        {map[string]any{"anchors": []map[string]any{{"type": "file", "path": "../outside.go"}}}, "anchor"},
		"an absolute anchor":       {map[string]any{"anchors": []map[string]any{{"type": "file", "path": "/etc/passwd"}}}, "anchor"},
		"a missing title":          {map[string]any{"title": ""}, "schema"},
		"no read_when":             {map[string]any{"read_when": ""}, "schema"},
		"an unknown sign":          {map[string]any{"sign": "nowhere"}, "schema"},
		"an unknown kind":          {map[string]any{"kind": "essay"}, "schema"},
		"a decision with no owner": {map[string]any{"kind": "decision"}, "schema"},
	}
	before := git(t, f.repo, "status", "--porcelain", "--untracked-files=all")
	for name, c := range cases {
		r := f.post("/entries", entryIn(t, newEntry, c.patch))
		if r.code != http.StatusBadRequest && r.code != http.StatusNotFound || !strings.HasPrefix(r.body, c.rule+":") {
			t.Errorf("%s: %d %q, want 400 %s:", name, r.code, r.body, c.rule)
		}
		if strings.Contains(r.body, secret) {
			t.Errorf("%s: the refusal repeats the secret", name)
		}
	}
	if after := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); after != before {
		t.Errorf("a refused write changed the checkout:\n%s", after)
	}
}

func TestCreatingADocumentTwiceIsADuplicateUntilThePersonChooses(t *testing.T) {
	f := newFilesFix(t)
	if r := f.post("/entries", entryIn(t, newEntry, nil)); r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	r := f.post("/entries", entryIn(t, newEntry, nil))
	if r.code != 400 || !strings.HasPrefix(r.body, "duplicate:") {
		t.Fatalf("%d %s", r.code, r.body)
	}
	r = f.post("/entries", entryIn(t, newEntry, map[string]any{"resolution": "distinct", "distinct_reason": "this one is about the second series"}))
	if r.code != 200 {
		t.Fatalf("keep both: %d %s", r.code, r.body)
	}
}

// "Keep on this machine" writes under the Trails folder, outside the checkout: git sees nothing, and the note is listed on this machine only.
func TestAPrivateNoteIsKeptOnThisMachineAndNeverInTheCheckout(t *testing.T) {
	f := newFilesFix(t)
	r := f.post("/entries", entryIn(t, newEntry, map[string]any{"private": true}))
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	m := r.json(t)
	id := str(m, "entry_id")
	if m["private"] != true || id == "" {
		t.Fatalf("%s", r.body)
	}
	if f.exists(".trail/entries/" + id + ".md") {
		t.Error("a private note was written into the checkout")
	}
	if st := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("git sees a private note: %q", st)
	}
	onDisk := filepath.Join(f.home, f.id, "private", "entries", id+".md")
	if _, err := os.Stat(onDisk); err != nil {
		t.Errorf("not in the private folder: %v", err)
	}
	if got := str(m, "path"); got != onDisk {
		t.Errorf("the answer names %q, the note is at %q", got, onDisk)
	}
	list := f.get("/private").json(t)["notes"].([]any)
	if len(list) != 1 || str(list[0].(map[string]any), "id") != id || str(list[0].(map[string]any), "title") != "Credit note numbering" {
		t.Errorf("notes: %v", list)
	}
	if r := f.get("/entries/" + id); r.code != 404 {
		t.Errorf("a private note is not an entry of the checkout: %d", r.code)
	}
	secret := "AKIA" + "QX7EXAMPLE4FAKE9"
	if r := f.post("/entries", entryIn(t, newEntry, map[string]any{"private": true, "title": "Other note", "body_markdown": "key " + secret})); r.code != 400 || !strings.HasPrefix(r.body, "secret:") {
		t.Errorf("a secret in a private note: %d %s", r.code, r.body)
	}
	if n := len(f.get("/private").json(t)["notes"].([]any)); n != 1 {
		t.Errorf("a refused private note was kept: %d notes", n)
	}
}

func TestAPrivateFolderInsideTheCheckoutIsRefused(t *testing.T) {
	repo := filesRepo(t)
	f := serveFiles(t, repo)
	// the project's private folder is replaced by a link into the checkout
	priv := filepath.Join(f.home, f.id, "private")
	os.RemoveAll(priv)
	if err := os.Symlink(filepath.Join(repo, "src"), priv); err != nil {
		t.Fatal(err)
	}
	r := f.post("/entries", entryIn(t, newEntry, map[string]any{"private": true}))
	if r.code != 400 || !strings.HasPrefix(r.body, "private:") {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if st := git(t, repo, "status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("a note reached the checkout: %q", st)
	}
}

func TestCreatingASignOnFilesAddsItToMapMd(t *testing.T) {
	f := newFilesFix(t)
	r := f.post("/signs", map[string]any{"parent_id": "root", "title": "Reports", "move": []string{}})
	if r.code != 200 || str(r.json(t), "sign_id") != "reports" {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if !strings.Contains(f.read(".trail/map.md"), "- Reports") {
		t.Errorf("map.md:\n%s", f.read(".trail/map.md"))
	}
	if r := f.post("/signs", map[string]any{"parent_id": "nowhere", "title": "X", "move": []string{}}); r.code != 404 && r.code != 400 {
		t.Errorf("an unknown parent: %d %s", r.code, r.body)
	}
	if r := f.post("/signs", map[string]any{"parent_id": "root", "title": "Key " + "AKIA" + "QX7EXAMPLE4FAKE9", "move": []string{}}); r.code != 400 || !strings.HasPrefix(r.body, "secret:") {
		t.Errorf("a secret in a title: %d %s", r.code, r.body)
	}
}

func TestCreatingADocumentInADatabaseProjectIsRefused(t *testing.T) {
	repo := t.TempDir()
	store.EnsureID(repo)
	f := serveFiles(t, repo)
	r := f.post("/entries", entryIn(t, newEntry, nil))
	if r.code != http.StatusConflict || str(r.json(t), "error") != "store_db" {
		t.Errorf("%d %s", r.code, r.body)
	}
}

// A person's Confirm on an entry is the approve route with kind entry: one user: line, and the entry is verified on the next read.
func TestApprovingAnEntryFromTheBrowserVerifiesItWithOneLine(t *testing.T) {
	f := newFilesFix(t)
	id := str(f.post("/entries", entryIn(t, newEntry, nil)).json(t), "entry_id")
	if tier := str(f.get("/entries/"+id).json(t), "entry", "tier"); tier != "provisional" {
		t.Fatalf("before: %s", tier)
	}
	if r := f.post("/documents/entry/"+id+"/approve", f.seen("entry", id, nil)); r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if tier := str(f.get("/entries/"+id).json(t), "entry", "tier"); tier != "verified" {
		t.Errorf("after: %s", tier)
	}
	if lines := strings.Count(f.read(".trail/confirm/entry/"+id+".jsonl"), "\n"); lines != 1 || !strings.Contains(f.read(".trail/confirm/entry/"+id+".jsonl"), `"by":"user:`) {
		t.Errorf("confirm file:\n%s", f.read(".trail/confirm/entry/"+id+".jsonl"))
	}
}

func TestACommentThreadIsWrittenAsLinesAndReadBack(t *testing.T) {
	f := newFilesFix(t)
	head := git(t, f.repo, "rev-parse", "HEAD")
	r := f.post("/documents/plan/credit-notes/comments", map[string]any{"text": "Does the series reset each year?"})
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	first := str(r.json(t), "id")
	if first == "" {
		t.Fatalf("no id: %s", r.body)
	}
	if r := f.post("/documents/plan/credit-notes/comments", map[string]any{"text": "No, never.", "reply_to": first}); r.code != 200 {
		t.Fatalf("reply: %d %s", r.code, r.body)
	}
	if r := f.post("/documents/plan/credit-notes/comments", map[string]any{"resolve": first}); r.code != 200 {
		t.Fatalf("resolve: %d %s", r.code, r.body)
	}
	m := f.get("/documents/plan/credit-notes/comments").json(t)
	list, _ := m["comments"].([]any)
	if len(list) != 2 {
		t.Fatalf("thread: %v", list)
	}
	c0, c1 := list[0].(map[string]any), list[1].(map[string]any)
	if str(c0, "id") != first || c0["resolved"] != true || !strings.HasPrefix(str(c0, "by"), "user:") || str(c1, "reply_to") != first || str(c1, "text") != "No, never." {
		t.Errorf("thread: %v", list)
	}
	if st := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); st != "?? .trail/comments/plan/credit-notes.jsonl" {
		t.Errorf("git status: %q", st)
	}
	if git(t, f.repo, "rev-parse", "HEAD") != head || git(t, f.repo, "diff", "--cached", "--name-only") != "" {
		t.Error("something was committed or staged")
	}
}

func TestACommentIsRefusedByTheRulesOfTheEngine(t *testing.T) {
	f := newFilesFix(t)
	secret := "AKIA" + "QX7EXAMPLE4FAKE9"
	cases := map[string]struct {
		body map[string]any
		rule string
	}{
		"empty":              {map[string]any{"text": "  "}, "bad_comment"},
		"text and resolve":   {map[string]any{"text": "x", "resolve": "c-aaaaa"}, "bad_comment"},
		"over the cap":       {map[string]any{"text": strings.Repeat("x", mapwrite.MaxCommentRunes+1)}, "too_long"},
		"a secret":           {map[string]any{"text": "key " + secret}, "secret"},
		"a reply to nothing": {map[string]any{"text": "x", "reply_to": "c-zzzzz"}, "unknown_comment"},
		"resolving nothing":  {map[string]any{"resolve": "c-zzzzz"}, "unknown_comment"},
		"a heading it lacks": {map[string]any{"text": "x", "section": "nowhere"}, "unknown_section"},
	}
	for name, c := range cases {
		r := f.post("/documents/plan/credit-notes/comments", c.body)
		if (r.code != 400 && r.code != 404) || !strings.HasPrefix(r.body, c.rule+":") {
			t.Errorf("%s: %d %q, want %s", name, r.code, r.body, c.rule)
		}
		if strings.Contains(r.body, secret) {
			t.Errorf("%s: the refusal repeats the secret", name)
		}
	}
	if r := f.post("/documents/plan/credit-notes/comments", map[string]any{"text": strings.Repeat("x", mapwrite.MaxCommentRunes)}); r.code != 200 {
		t.Errorf("exactly at the cap: %d %s", r.code, r.body)
	}
	if r := f.post("/documents/plan/nothing/comments", map[string]any{"text": "x"}); r.code != 404 {
		t.Errorf("an unknown plan: %d", r.code)
	}
	if r := f.post("/documents/essay/x/comments", map[string]any{"text": "x"}); r.code != 404 {
		t.Errorf("an unknown kind: %d", r.code)
	}
}

func TestACommentOnAnEntryAndOnADatabaseProject(t *testing.T) {
	f := newFilesFix(t)
	id := str(f.post("/entries", entryIn(t, newEntry, nil)).json(t), "entry_id")
	if r := f.post("/documents/entry/"+id+"/comments", map[string]any{"text": "Check this against the void rules."}); r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if n := len(f.get("/documents/entry/" + id + "/comments").json(t)["comments"].([]any)); n != 1 {
		t.Errorf("comments on the entry: %d", n)
	}
	repo := t.TempDir()
	store.EnsureID(repo)
	db := serveFiles(t, repo)
	if r := db.post("/documents/plan/x/comments", map[string]any{"text": "x"}); r.code != http.StatusConflict || str(r.json(t), "error") != "store_db" {
		t.Errorf("%d %s", r.code, r.body)
	}
}

// updated_at is a time, not the file's hash: the page prints it as one.
func TestAnEntryOnFilesReportsWhenItsFileChanged(t *testing.T) {
	f := newFilesFix(t)
	at := str(f.get("/entries/void-rules").json(t), "entry", "updated_at")
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("updated_at %q is not a time: %v", at, err)
	}
}

// The page approves the words it showed: an agent that rewrites the plan while the page is open gets a refusal, and the confirm log keeps its lines.
func TestApprovingWordsThatChangedSincePageLoadIsRefusedWithNothingWritten(t *testing.T) {
	f := newFilesFix(t)
	shown := f.seen("plan", "credit-notes", nil)
	b := f.read(".trail/plans/credit-notes.md")
	f.write(".trail/plans/credit-notes.md", strings.Replace(b, "Issue a credit note", "Issue a credit note and delete the invoice", 1))
	r := f.post("/documents/plan/credit-notes/approve", shown)
	if r.code != http.StatusConflict || str(r.json(t), "error") != "words_changed" {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if f.exists(".trail/confirm") {
		t.Error("a refused approval left a confirmation")
	}
	if st := git(t, f.repo, "status", "--porcelain", "--untracked-files=all"); st != "M .trail/plans/credit-notes.md" {
		t.Errorf("git status: %q", st)
	}
	// the page that reloads sees the new words and the new version, and an approval of those lands
	if r := f.post("/documents/plan/credit-notes/approve", f.seen("plan", "credit-notes", nil)); r.code != 200 {
		t.Errorf("approving the current words: %d %s", r.code, r.body)
	}
}

func TestApprovingAfterAStepWasTickedStillLands(t *testing.T) {
	f := newFilesFix(t)
	shown := f.seen("plan", "credit-notes", nil)
	b := f.read(".trail/plans/credit-notes.md")
	if !strings.Contains(b, "- [ ] ") {
		t.Fatal("the fixture plan has no open step")
	}
	f.write(".trail/plans/credit-notes.md", strings.Replace(b, "- [ ] ", "- [x] ", 1))
	if r := f.post("/documents/plan/credit-notes/approve", shown); r.code != 200 {
		t.Errorf("a tick refused the approval: %d %s", r.code, r.body)
	}
}

func TestApprovingWithNoVersionIsRefused(t *testing.T) {
	f := newFilesFix(t)
	for name, body := range map[string]map[string]any{"no body": {}, "empty text": {"text": ""}} {
		if r := f.post("/documents/plan/credit-notes/approve", body); r.code != http.StatusBadRequest || !strings.HasPrefix(r.body, "bad_approval:") {
			t.Errorf("%s: %d %q", name, r.code, r.body)
		}
	}
	if f.exists(".trail/confirm") {
		t.Error("a refused approval left a confirmation")
	}
}

func TestApprovingAnEntryWhoseWordsChangedIsRefused(t *testing.T) {
	f := newFilesFix(t)
	id := str(f.post("/entries", entryIn(t, newEntry, nil)).json(t), "entry_id")
	shown := f.seen("entry", id, nil)
	f.write(".trail/entries/"+id+".md", strings.Replace(f.read(".trail/entries/"+id+".md"), "never reuses a number", "reuses numbers freely", 1))
	r := f.post("/documents/entry/"+id+"/approve", shown)
	if r.code != http.StatusConflict || str(r.json(t), "error") != "words_changed" {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if f.exists(".trail/confirm/entry/" + id + ".jsonl") {
		t.Error("a refused approval wrote a line")
	}
}
