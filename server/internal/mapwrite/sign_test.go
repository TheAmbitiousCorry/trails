package mapwrite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

const signMap = "# Signs\n\n<!-- kept by hand -->\n- Billing\n  - Invoices\n  - Credit notes\n- Search\n\n# Tags\n\n- backend: server code\n"

func signFixture(dir string) {
	mapFixture(dir)
	os.WriteFile(filepath.Join(dir, ".trail/map.md"), []byte(signMap), 0o644)
}

// write_sign adds the bullet under its parent and moves the named child signs (with their subtrees) and entries under it; every other line of map.md stays, and the index reads the new tree back.
func TestWriteSignMovesSignsAndEntries(t *testing.T) {
	top, env := newRepo(t)
	os.WriteFile(filepath.Join(top, ".trail/map.md"), []byte(signMap), 0o644)
	res, err := WriteSign(ctx, env, SignRequest{Parent: "billing", Title: "Documents", Move: []string{"invoices", "void-rules"}})
	if err != nil || res.ID != "documents" || res.Moved != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	b, _ := os.ReadFile(filepath.Join(top, ".trail/map.md"))
	want := "# Signs\n\n<!-- kept by hand -->\n- Billing\n  - Credit notes\n  - Documents\n    - Invoices\n- Search\n\n# Tags\n\n- backend: server code\n"
	if string(b) != want {
		t.Fatalf("map.md:\n%s\nwant:\n%s", b, want)
	}
	ix := loadIndex(t, top)
	if p, _ := ix.SignParent("documents"); p != "billing" {
		t.Errorf("documents under %q", p)
	}
	if p, _ := ix.SignParent("invoices"); p != "documents" {
		t.Errorf("invoices under %q", p)
	}
	if d := mustResolve(t, top, "void-rules"); d.Sign != "documents" {
		t.Errorf("void-rules sign %q", d.Sign)
	}
	checkClean(t, top)

	for _, c := range []struct {
		req  SignRequest
		rule string
	}{
		{SignRequest{Parent: "billing", Title: "Invoices"}, "schema:title"},
		{SignRequest{Parent: "billing", Title: "Void rules"}, "schema:title"},
		{SignRequest{Parent: "nowhere", Title: "X"}, "unknown_sign"},
		{SignRequest{Parent: "search", Title: "Y", Move: []string{"credit-notes"}}, "move_scope"},
		{SignRequest{Parent: "root", Title: "Key " + fakeSecret}, "secret"},
	} {
		_, err := WriteSign(ctx, env, c.req)
		var r *trail.Refusal
		if !errors.As(err, &r) || r.Rule != c.rule {
			t.Errorf("%+v: %v, want %s", c.req, err, c.rule)
		}
	}
	if b2, _ := os.ReadFile(filepath.Join(top, ".trail/map.md")); string(b2) != want {
		t.Error("a refused write_sign changed map.md")
	}
}

// Two agents adding different signs to one map.md at once both survive; two agents updating one entry from the same read get one write and one stale_edit.
func TestConcurrentWritersOfOneFile(t *testing.T) {
	top, env := newRepo(t)
	titles := []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta"}
	var wg sync.WaitGroup
	errs := make([]error, len(titles))
	for i, title := range titles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = WriteSign(context.Background(), env, SignRequest{Parent: "root", Title: title})
		}()
	}
	wg.Wait()
	ix := loadIndex(t, top)
	for i, title := range titles {
		if errs[i] != nil || !ix.HasSign(strings.ToLower(title)) {
			t.Errorf("%s: %v, listed %v", title, errs[i], ix.HasSign(strings.ToLower(title)))
		}
	}

	d := mustResolve(t, top, "void-rules")
	results := make([]WriteResult, 2)
	for i, rw := range []string{"you void an invoice by hand", "you void an invoice in bulk"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = Write(context.Background(), env, WriteRequest{Actor: "s-x", EntryID: "void-rules", Base: d.Hash, ReadWhen: rw})
		}()
	}
	wg.Wait()
	ok, stale := 0, 0
	for i := range results {
		switch {
		case errs[i] == nil && results[i].Refusal == nil:
			ok++
		case errs[i] == nil && results[i].Refusal.Rule == "stale_edit":
			stale++
		}
	}
	if ok != 1 || stale != 1 {
		t.Errorf("one base, two updates: %d written, %d stale_edit", ok, stale)
	}
	checkClean(t, top)
}

func init() {
	helperOps["write-sign"] = func(top, _ string) error {
		_, err := WriteSign(context.Background(), Env{Top: top}, SignRequest{Parent: "billing", Title: "Documents", Move: []string{"invoices", "void-rules"}})
		return err
	}
}

func TestKillAtEveryStepOfAWriteSign(t *testing.T) {
	n := killEverywhere(t, signFixture, "write-sign", "")
	t.Logf("write_sign moving a sign and an entry: killed at %d steps", n)
}
