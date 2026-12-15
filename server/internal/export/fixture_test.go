package export

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

type fixture struct {
	t        *testing.T
	repo     string
	home     string
	id       string
	db       *sql.DB
	head     string
	branch   string
	checker  anchor.Checker
	dbPath   string
	bodyN    int
	versions int
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newFixture makes a git repo with .trail/id and a database of the current schema, empty but for its seed.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, repo: t.TempDir(), home: t.TempDir()}
	git(t, f.repo, "init", "-q", "-b", "main")
	os.MkdirAll(filepath.Join(f.repo, "src", "sub"), 0o755)
	var lines []string
	for i := 1; i <= 12; i++ {
		lines = append(lines, "line "+string(rune('a'+i)))
	}
	os.WriteFile(filepath.Join(f.repo, "src", "a.go"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	os.WriteFile(filepath.Join(f.repo, "src", "sub", "b.go"), []byte("b\n"), 0o644)
	os.WriteFile(filepath.Join(f.repo, ".env.example"), []byte("KEY=\n"), 0o644)
	s, err := store.Open(f.home, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	f.id, f.dbPath = s.ProjectID, s.Path
	s.Close()
	git(t, f.repo, "add", "src", ".env.example")
	git(t, f.repo, "commit", "-q", "-m", "first")
	f.head = git(t, f.repo, "rev-parse", "HEAD")
	f.branch = "main"
	f.checker = anchor.Checker{Repo: f.repo}
	f.db, err = sql.Open("sqlite", "file:"+f.dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Close() })
	f.exec(`INSERT INTO signs (id, parent_id, title, position) VALUES ('arch', 'root', 'Arch', 0), ('sub', 'arch', 'Sub', 0)`)
	f.exec(`INSERT INTO tags (id, description, defined) VALUES ('backend', 'server side', 1), ('old', 'gone', 0)`)
	return f
}

func (f *fixture) exec(q string, a ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, a...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

type ent struct {
	id, kind, sign, tier, tbs, promoted, decidedBy, decidedAt, distinct, superseded, staged, body string
	tags                                                                                          string
	aliases                                                                                       []string
	created                                                                                       string
}

// add inserts an entry and returns its id.
func (f *fixture) add(e ent) string {
	f.t.Helper()
	if e.sign == "" {
		e.sign = "arch"
	}
	if e.created == "" {
		e.created = "2026-10-27T19:02:22.366318424Z"
	}
	if e.body == "" {
		e.body = "Synthetic text about " + e.id + ".\n\n- first point\n- second point with `code`\n"
	}
	raw, err := markdown.FromMarkdown(e.body)
	if err != nil {
		f.t.Fatal(err)
	}
	if e.tags == "" {
		e.tags = "[]"
	}
	f.exec(`INSERT INTO entries (id, sign_id, kind, title, read_when, body_json, body_schema, tags_json, tier, tier_before_stale, promoted_by, superseded_by, distinct_reason, decided_by, decided_at, created_at, updated_at, staged_branch)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, NULLIF(?,''), NULLIF(?,''), NULLIF(?,''), NULLIF(?,''), NULLIF(?,''), NULLIF(?,''), ?, '2026-11-02T10:00:00Z', NULLIF(?,''))`,
		e.id, e.sign, e.kind, "Title of "+e.id, "you need "+e.id, string(raw), e.tags, e.tier, e.tbs, e.promoted, e.superseded, e.distinct, e.decidedBy, e.decidedAt, e.created, e.staged)
	for _, a := range e.aliases {
		f.exec(`INSERT INTO entry_aliases (entry_id, read_when) VALUES (?, ?)`, e.id, a)
	}
	return e.id
}

// anchor inserts an anchor with the hash the repo gives it now, ok as asked; bad makes it fail the check from now on.
func (f *fixture) anchor(entry, typ, path string, start, end int, ok bool, bad bool) {
	f.t.Helper()
	a := anchor.Anchor{Type: typ, PathOrURL: path, RangeStart: start, RangeEnd: end}
	if typ != "commit" && typ != "transcript" && typ != "url" && typ != "produced_by" {
		r, err := f.checker.Resolve(context.Background(), a)
		if err != nil {
			f.t.Fatalf("resolve %s %s: %v", typ, path, err)
		}
		a.Hash = r.Hash
	}
	switch typ {
	case "commit", "produced_by":
		a.Hash = f.head
	case "url":
		a.Hash = "aa11"
	}
	if bad {
		sum := sha256.Sum256([]byte("old " + path))
		a.Hash = hex.EncodeToString(sum[:])
	}
	extra := ""
	if typ == "transcript" {
		extra = "claude:abc-123"
	}
	okv := 0
	if ok {
		okv = 1
	}
	f.exec(`INSERT INTO anchors (entry_id, type, path_or_url, range_start, range_end, hash, fetched_at, last_checked_at, ok, extra)
		VALUES (?, ?, NULLIF(?,''), NULLIF(?,0), NULLIF(?,0), NULLIF(?,''), '2026-11-01T00:00:00Z', '2026-11-02T00:00:00Z', ?, NULLIF(?,''))`,
		entry, typ, path, start, end, a.Hash, okv, extra)
}

func (f *fixture) link(from, to, rel string) {
	f.exec(`INSERT INTO links (from_id, to_id, relation) VALUES (?, ?, ?)`, from, to, rel)
}

func (f *fixture) confirm(entry, session, at string) {
	f.exec(`INSERT INTO events (session_id, at, tool, target, result) VALUES (?, ?, 'confirm', ?, 'ok')`, session, at, entry)
}

// standard fills the database with every anchor type, alias, link relation, tier, promotion and staged row the format has to carry.
func (f *fixture) standard() {
	f.add(ent{id: "sum-ok", kind: "summary", tier: "verified", promoted: "agents", tags: `["backend"]`, aliases: []string{"alias one", "alias: two"}})
	f.anchor("sum-ok", "file", "src/a.go", 0, 0, true, false)
	f.anchor("sum-ok", "dir", "src/sub", 0, 0, true, false)
	f.anchor("sum-ok", "range", "src/a.go", 2, 5, true, false)
	f.confirm("sum-ok", "s-1", "2026-11-03T10:00:00Z")
	f.confirm("sum-ok", "s-2", "2026-11-04T10:00:00Z")

	f.add(ent{id: "proc-stale", kind: "procedure", tier: "stale", tbs: "verified", promoted: "agents", sign: "sub"})
	f.anchor("proc-stale", "file", "src/a.go", 0, 0, false, true)
	f.anchor("proc-stale", "commit", "", 0, 0, true, false)
	f.confirm("proc-stale", "s-1", "2026-11-03T11:00:00Z")
	f.confirm("proc-stale", "s-3", "2026-11-04T11:00:00Z")

	f.add(ent{id: "dec-user", kind: "decision", tier: "verified", promoted: "user", decidedBy: "the owner", decidedAt: "2026-10-30", distinct: "differs from the old rule"})
	f.confirm("dec-user", "user", "2026-11-05T09:00:00Z")

	f.add(ent{id: "ex-dorm", kind: "example", tier: "dormant", tbs: "provisional"})
	f.anchor("ex-dorm", "range", "src/a.go", 3, 4, false, true)

	f.add(ent{id: "ref-url", kind: "reference", tier: "provisional"})
	f.anchor("ref-url", "url", "https://example.test/page", 0, 0, true, false)

	f.add(ent{id: "ref-transcript", kind: "reference", tier: "provisional"})
	f.anchor("ref-transcript", "transcript", "", 0, 0, true, false)

	f.add(ent{id: "render-pb", kind: "render", tier: "provisional"})
	f.anchor("render-pb", "produced_by", "make docs", 0, 0, true, false)

	f.add(ent{id: "sup-old", kind: "summary", tier: "provisional", superseded: "sum-ok"})
	f.anchor("sup-old", "file", "src/sub/b.go", 0, 0, true, false)

	f.add(ent{id: "no-anchor", kind: "decision", tier: "provisional", decidedBy: "x", decidedAt: "2026-10"})

	f.link("sum-ok", "proc-stale", "requires")
	f.link("sum-ok", "sup-old", "supersedes")
	f.link("dec-user", "ex-dorm", "see_also")
	f.link("proc-stale", "ref-url", "conflicts_with")
}
