package mapwrite

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func writeFile(t *testing.T, top, rel, text string) {
	t.Helper()
	p := filepath.Join(top, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func coreFixture(dir string) {
	os.MkdirAll(filepath.Join(dir, ".trail", "entries"), 0o755)
	os.WriteFile(filepath.Join(dir, ".trail", "id"), []byte("p\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".trail", ".gitignore"), []byte(".journal\n.*.tmp\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".trail", "entries", "a.md"), []byte("old a\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".trail", "entries", "c.md"), []byte("old c\n"), 0o644)
}

func init() {
	// three files in one change: one rewritten, one new in a new folder, one removed
	helperOps["three"] = func(top, _ string) error {
		h, err := lock(top)
		if err != nil {
			return err
		}
		defer h.release()
		return h.apply("three", []change{
			{Path: ".trail/entries/a.md", Base: Hash([]byte("old a\n")), Data: []byte("new a\n")},
			{Path: ".trail/confirm/entry/b.jsonl", Base: "", Data: []byte("{}\n")},
			{Path: ".trail/entries/c.md", Base: Hash([]byte("old c\n")), Data: nil},
		})
	}
	helperOps["one"] = func(top, _ string) error {
		h, err := lock(top)
		if err != nil {
			return err
		}
		defer h.release()
		return h.apply("one", []change{{Path: ".trail/entries/a.md", Base: Hash([]byte("old a\n")), Data: []byte("new a\n")}})
	}
	// count adds arg increments to a counter file and one line per increment to a log, each a read then a write against what was read, retrying when another writer got there first.
	helperOps["count"] = func(top, arg string) error {
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		n, _ := strconv.Atoi(arg)
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < n; i++ {
					if err := increment(top, fmt.Sprintf("%d-%d-%d", os.Getpid(), g, i)); err != nil {
						errs <- err
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		return <-errs
	}
}

// increment reads the counter outside the lock, as a caller that read a file earlier does, then writes it with that base; a stale base is refused and the caller reads again.
func increment(top, tag string) error {
	for {
		b, _ := os.ReadFile(filepath.Join(top, ".trail", "counter"))
		v, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		base := ""
		if b != nil {
			base = Hash(b)
		}
		h, err := lock(top)
		if err != nil {
			return err
		}
		lb, _, _, _ := h.fs.read(".trail/log")
		err = h.apply("count", []change{
			{Path: ".trail/counter", Base: base, Data: []byte(strconv.Itoa(v+1) + "\n")},
			{Path: ".trail/log", Base: hashOrEmpty(lb), Data: append(append([]byte{}, lb...), tag+"\n"...)},
		})
		h.release()
		if err == nil {
			return nil
		}
		if !strings.HasPrefix(err.Error(), "stale_edit") {
			return err
		}
	}
}

func hashOrEmpty(b []byte) string {
	if b == nil {
		return ""
	}
	return Hash(b)
}

func TestKillAtEveryStepOfAChangeOfThreeFiles(t *testing.T) {
	n := killEverywhere(t, coreFixture, "three", "")
	t.Logf("three files: killed at %d steps, each recovered to the old or the new state", n)
}

func TestKillAtEveryStepOfAChangeOfOneFile(t *testing.T) {
	n := killEverywhere(t, coreFixture, "one", "")
	t.Logf("one file: killed at %d steps", n)
}

// Two processes with four goroutines each increment one counter 25 times each against what they read: every accepted change survives (the counter is the number of accepted ones and the log has every line once), and a change made on an old read is refused stale_edit and retried.
func TestTwoProcessesAndGoroutinesLoseNoChange(t *testing.T) {
	top := t.TempDir()
	coreFixture(top)
	const per = 25
	var wg sync.WaitGroup
	outs := make([]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i], errs[i] = child(t, "count", top, strconv.Itoa(per), 0)
		}()
	}
	wg.Wait()
	for i := range 2 {
		if errs[i] != nil {
			t.Fatalf("process %d: %v %s", i, errs[i], outs[i])
		}
	}
	b, _ := os.ReadFile(filepath.Join(top, ".trail", "counter"))
	want := 2 * 4 * per
	if got, _ := strconv.Atoi(strings.TrimSpace(string(b))); got != want {
		t.Errorf("counter = %d, want %d: a change was lost", got, want)
	}
	lb, _ := os.ReadFile(filepath.Join(top, ".trail", "log"))
	lines := strings.Split(strings.TrimSpace(string(lb)), "\n")
	seen := map[string]bool{}
	for _, l := range lines {
		if seen[l] {
			t.Errorf("log line %q twice", l)
		}
		seen[l] = true
	}
	if len(seen) != want {
		t.Errorf("log has %d distinct lines, want %d", len(seen), want)
	}
	t.Logf("2 processes x 4 goroutines x %d: %d changes accepted, none lost", per, len(seen))
}

// No write leaves the checkout or goes through a link: a .trail that is a link, a linked folder inside it, a linked file, a path with .. or an absolute path are all refused, and nothing outside changes.
func TestNoWriteLeavesTheCheckout(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, outside, "victim.md", "outside\n")
	victim := filepath.Join(outside, "victim.md")

	top := t.TempDir()
	coreFixture(top)
	os.Symlink(victim, filepath.Join(top, ".trail", "entries", "link.md"))
	os.Symlink(outside, filepath.Join(top, ".trail", "confirm"))
	os.MkdirAll(filepath.Join(top, "src"), 0o755)
	writeFile(t, top, "src/main.go", "package main\n")
	os.Symlink("../../src/main.go", filepath.Join(top, ".trail", "entries", "inside.md"))
	h, err := lock(top)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []change{
		{Path: ".trail/entries/link.md", Base: Hash([]byte("outside\n")), Data: []byte("x")},
		{Path: ".trail/entries/link.md", Base: "", Data: []byte("x")},
		{Path: ".trail/entries/inside.md", Base: Hash([]byte("package main\n")), Data: []byte("x")},
		{Path: ".trail/confirm/entry/a.jsonl", Base: "", Data: []byte("x")},
		{Path: ".trail/../escape.md", Base: "", Data: []byte("x")},
		{Path: "/tmp/escape.md", Base: "", Data: []byte("x")},
		{Path: "src/main.go", Base: Hash([]byte("package main\n")), Data: []byte("x")},
		{Path: ".trail/entries/../../src/main.go", Base: Hash([]byte("package main\n")), Data: []byte("x")},
	} {
		err := h.apply("probe", []change{c})
		if err == nil || !strings.HasPrefix(err.Error(), "unsafe_path") {
			t.Errorf("%s: got %v, want unsafe_path", c.Path, err)
		}
	}
	h.release()
	if b, _ := os.ReadFile(victim); string(b) != "outside\n" {
		t.Error("the file outside the checkout changed")
	}
	if b, _ := os.ReadFile(filepath.Join(top, "src", "main.go")); string(b) != "package main\n" {
		t.Error("a file outside .trail changed")
	}

	// .trail itself a link
	linked := t.TempDir()
	os.Symlink(top+"/.trail", filepath.Join(linked, ".trail"))
	if _, err := lock(linked); err == nil || !strings.Contains(err.Error(), "unsafe_path") {
		t.Errorf("a .trail that is a link: got %v, want unsafe_path", err)
	}
}

// A file changed by hand after the caller read it is never overwritten: the base no longer matches and the change is refused.
func TestAHandEditBetweenReadAndWriteIsKept(t *testing.T) {
	top := t.TempDir()
	coreFixture(top)
	base := Hash([]byte("old a\n"))
	writeFile(t, top, ".trail/entries/a.md", "hand edit\n")
	h, err := lock(top)
	if err != nil {
		t.Fatal(err)
	}
	defer h.release()
	err = h.apply("w", []change{{Path: ".trail/entries/a.md", Base: base, Data: []byte("server\n")}})
	if err == nil || !strings.HasPrefix(err.Error(), "stale_edit") {
		t.Fatalf("got %v, want stale_edit", err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, ".trail", "entries", "a.md")); string(b) != "hand edit\n" {
		t.Fatalf("the hand edit was overwritten: %q", b)
	}
	// a file that appeared since the caller found none is not replaced either
	writeFile(t, top, ".trail/entries/new.md", "made by hand\n")
	err = h.apply("w", []change{{Path: ".trail/entries/new.md", Base: "", Data: []byte("server\n")}})
	if err == nil || !strings.HasPrefix(err.Error(), "stale_edit") {
		t.Fatalf("got %v, want stale_edit for a file that appeared", err)
	}
}
