package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

func TestCheckCountsTheEntriesTheirLinesVerify(t *testing.T) {
	root := t.TempDir()
	entry := "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nb\n"
	os.MkdirAll(filepath.Join(root, ".trail/entries"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("p\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/entries/a.md"), []byte(entry), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/entries/b.md"), []byte(entry+"more\n"), 0o644)
	d, _ := doc.Parse(".trail/entries/a.md", []byte(entry))
	os.MkdirAll(filepath.Join(root, ".trail/confirm/entry"), 0o755)
	line := `{"unit":"entry:a","text":"` + doc.UnitHash(d) + `","by":"user:corry","at":"2026-12-15T10:00:00Z"}` + "\n"
	os.WriteFile(filepath.Join(root, ".trail/confirm/entry/a.jsonl"), []byte(line), 0o644)
	code, out, _ := runCmd(t, check, "--repo", root)
	if code != 0 || !strings.Contains(out, "1 of 2 entries verified by their confirmation lines\n") {
		t.Fatalf("code %d out %q", code, out)
	}
}
