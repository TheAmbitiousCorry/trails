package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func TestMovedMarkerIsWrittenOnceAndReadBack(t *testing.T) {
	home := t.TempDir()
	if _, ok := store.Moved(home, "abc"); ok {
		t.Fatal("a home with no marker reads as moved")
	}
	if err := store.MarkMoved(home, "abc", "2026-12-16T09:00:00Z"); err != nil {
		t.Fatal(err)
	}
	since, ok := store.Moved(home, "abc")
	if !ok || since != "2026-12-16T09:00:00Z" {
		t.Fatalf("Moved = %q %v", since, ok)
	}
	b, _ := os.ReadFile(filepath.Join(home, "abc", "store"))
	if string(b) != "files\nsince 2026-12-16T09:00:00Z\n" {
		t.Fatalf("marker text %q", b)
	}
	// A marker by hand with only its first line still says the project moved.
	os.WriteFile(filepath.Join(home, "abc", "store"), []byte("files\n"), 0o600)
	if since, ok := store.Moved(home, "abc"); !ok || since != "" {
		t.Fatalf("one-line marker: %q %v", since, ok)
	}
	// Anything else in the file is not a move.
	os.WriteFile(filepath.Join(home, "abc", "store"), []byte("database\n"), 0o600)
	if _, ok := store.Moved(home, "abc"); ok {
		t.Fatal("a marker that does not say files reads as moved")
	}
	if left, _ := filepath.Glob(filepath.Join(home, "abc", ".store*")); len(left) != 0 {
		t.Fatalf("a temporary file was left: %v", left)
	}
}
