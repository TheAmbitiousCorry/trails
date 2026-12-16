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
