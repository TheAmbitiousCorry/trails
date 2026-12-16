package mapwrite

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

func git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

const voidSrc = "package billing\n\n// Void marks an invoice void.\nfunc Void() {}\n"

// mapFixture is a checkout on files with two signs, two source files and one entry anchored to one of them, committed.
func mapFixture(dir string) {
	files := map[string]string{
		".trail/id":           "p\n",
		".trail/settings.yml": "format: 1\nstore: files\n",
		".trail/map.md":       "# Signs\n\n- Billing\n- Search\n\n# Tags\n\n- backend: server code\n",
		".trail/.gitignore":   ".journal\n.*.tmp\n",
		".gitignore":          "build/\n",
		"src/billing/void.go": voidSrc,
		"src/search/index.go": "package search\n\nfunc Index() {}\n",
		"build/out.txt":       "generated\n",
		".trail/entries/void-rules.md": "---\nkind: summary\nsign: billing\ntitle: Void rules\nread_when: you void an invoice\nanchors:\n  - file: src/billing/void.go\n    hash: " + Hash([]byte(voidSrc)) +
			"\n---\nA voided invoice is never edited; a credit note reverses it.\n",
	}
	for rel, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	cmd := exec.Command("sh", "-c", "git init -q -b main && git add -A && git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false -c gc.auto=0 -c maintenance.auto=false commit -q -m base")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(string(out))
	}
}

func newRepo(t *testing.T) (string, Env) {
	t.Helper()
	top := t.TempDir()
	mapFixture(top)
	return top, Env{Top: top, Private: filepath.Join(t.TempDir(), "private")}
}

func loadIndex(t testing.TB, top string) *index.Index {
	ix := index.New(top)
	if _, err := ix.Refresh(); err != nil {
		if t == nil {
			panic(err)
		}
		t.Fatal(err)
	}
	return ix
}

func unitHashOf(d *doc.Doc) string { return doc.UnitHash(d) }

// mustResolve returns the document ref names.
func mustResolve(t testing.TB, top, ref string) *doc.Doc {
	t.Helper()
	d, _, err := loadIndex(t, top).Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// checkClean fails on any problem trails check would print.
func checkClean(t testing.TB, top string) {
	t.Helper()
	for _, p := range loadIndex(t, top).Problems() {
		t.Errorf("check: %s", p)
	}
}

// fakeSession is a session whose writes and full reads the test sets.
type fakeSession struct {
	id    string
	wrote map[string]bool   // units, and "text:<hash>" for words
	read  map[string]string // unit -> text read at full
	peers []string          // other sessions of its runtime
}

func newSession(id string) *fakeSession {
	return &fakeSession{id: id, wrote: map[string]bool{}, read: map[string]string{}}
}

func (s *fakeSession) ID() string { return s.id }
func (s *fakeSession) Wrote(_ context.Context, u doc.Unit, text string) (bool, error) {
	return s.wrote[u.String()] || s.wrote["text:"+text], nil
}
func (s *fakeSession) Peers(context.Context) ([]string, error) {
	return append([]string{s.id}, s.peers...), nil
}
func (s *fakeSession) ReadFull(_ context.Context, u doc.Unit, text string) (bool, error) {
	return s.read[u.String()] == text, nil
}

// readAt marks the unit as read at full by s, as it is now.
func (s *fakeSession) readAt(t testing.TB, top, ref string) {
	d := mustResolve(t, top, ref)
	s.read[doc.UnitOf(d).String()] = doc.UnitHash(d)
}

func gitStatus(t testing.TB, top string) []string {
	out := strings.TrimSpace(git(t, top, "status", "--porcelain", "--untracked-files=all"))
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}
