package mapwrite

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// notUTF8 are bytes encoding/json would turn into U+FFFD if they went into the journal as a string.
var notUTF8 = []byte{'x', 0xff, 0xfe, 'y', '\n'}

func init() {
	// undo is the change of three files with a hand edit of c.md landing after a.md is written, so it must be undone
	helperOps["undo"] = func(top, arg string) error {
		prev := crash
		crash = func(s string) {
			if s == "item-done:.trail/entries/a.md" {
				os.WriteFile(filepath.Join(top, ".trail/entries/c.md"), []byte("hand edit\n"), 0o644)
			}
			if prev != nil {
				prev(s)
			}
		}
		err := helperOps["three"](top, arg)
		if err != nil && strings.HasPrefix(err.Error(), "stale_edit") {
			return nil
		}
		return err
	}
	helperOps["bytes"] = func(top, _ string) error {
		h, err := lock(top)
		if err != nil {
			return err
		}
		defer h.release()
		return h.apply("bytes", []change{
			{Path: ".trail/entries/a.md", Base: Hash([]byte("old a\n")), Data: notUTF8},
			{Path: ".trail/entries/c.md", Base: Hash([]byte("old c\n")), Data: append([]byte("c "), notUTF8...)},
		})
	}
}

// A change finished from the journal after a crash writes exactly the bytes the change meant, valid UTF-8 or not.
func TestAJournalKeepsBytesExactly(t *testing.T) {
	n := killEverywhere(t, coreFixture, "bytes", "")
	t.Logf("bytes that are not UTF-8: killed at %d steps", n)
}

// A journal item whose data does not hash to its target is not written: the journal is kept and every call is refused until someone looks at it.
func TestAJournalItemThatDoesNotHashToItsTargetIsRefused(t *testing.T) {
	top := t.TempDir()
	coreFixture(top)
	j := `{"op":"w","items":[{"path":".trail/entries/a.md","from":"` + Hash([]byte("old a\n")) + `","to":"` + Hash([]byte("new a\n")) +
		`","data":"` + base64.StdEncoding.EncodeToString([]byte("evil\n")) + `"},{"path":".trail/entries/c.md","from":"` + Hash([]byte("old c\n")) + `","to":""}]}`
	writeFile(t, top, ".trail/.journal", j)
	if err := Recover(top); err == nil || !strings.Contains(err.Error(), "does not hash") {
		t.Fatalf("recover: %v, want a refusal of the item", err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, ".trail/entries/a.md")); string(b) != "old a\n" {
		t.Errorf("a.md = %q", b)
	}
	if _, err := os.Stat(filepath.Join(top, ".trail/entries/c.md")); err != nil {
		t.Error("c.md was removed by a refused journal")
	}
	if _, err := os.Stat(filepath.Join(top, ".trail/.journal")); err != nil {
		t.Error("the journal was removed")
	}
}

// A hand edit that lands while a change of several files is being made leaves one outcome: the change is undone, the edit is kept, and the caller who made the change is refused with the file named; nothing is left for the next call.
func TestAHandEditDuringAChangeUndoesItAndTellsTheCaller(t *testing.T) {
	for _, at := range []string{"item-done:.trail/entries/a.md", "remove:.trail/entries/c.md"} {
		t.Run(at, func(t *testing.T) {
			top := t.TempDir()
			coreFixture(top)
			crash = func(s string) {
				if s == at {
					writeFile(t, top, ".trail/entries/c.md", "hand edit\n")
				}
			}
			defer func() { crash = nil }()
			h, err := lock(top)
			if err != nil {
				t.Fatal(err)
			}
			err = h.apply("three", []change{
				{Path: ".trail/entries/a.md", Base: Hash([]byte("old a\n")), Data: []byte("new a\n")},
				{Path: ".trail/confirm/entry/b.jsonl", Base: "", Data: []byte("{}\n")},
				{Path: ".trail/entries/c.md", Base: Hash([]byte("old c\n")), Data: nil},
			})
			h.release()
			crash = nil
			if err == nil || !strings.HasPrefix(err.Error(), "stale_edit") || !strings.Contains(err.Error(), "c.md") {
				t.Fatalf("the caller was told %v, want stale_edit naming c.md", err)
			}
			for rel, want := range map[string]string{".trail/entries/a.md": "old a\n", ".trail/entries/c.md": "hand edit\n"} {
				if b, _ := os.ReadFile(filepath.Join(top, rel)); string(b) != want {
					t.Errorf("%s = %q, want %q", rel, b, want)
				}
			}
			for _, gone := range []string{".trail/confirm/entry/b.jsonl", ".trail/.journal"} {
				if _, err := os.Stat(filepath.Join(top, gone)); err == nil {
					t.Errorf("%s is left", gone)
				}
			}
		})
	}
}

// A kill at any point of a change being undone leaves the old state with the hand edit, or the change's own new state from before the edit landed: never a mix.
func TestKillAtEveryStepOfAChangeUndoneByAHandEdit(t *testing.T) {
	done := t.TempDir()
	coreFixture(done)
	if err := helperOps["three"](done, ""); err != nil {
		t.Fatal(err)
	}
	n := killEverywhere(t, coreFixture, "undo", "", snapshot(t, done))
	t.Logf("undo after a hand edit: killed at %d steps", n)
}
