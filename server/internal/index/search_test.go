package index

import (
	"fmt"
	"strings"
	"testing"
)

const searchSpec = `---
kind: spec
sign: s
title: Cranes
read_when: lifting things
---

## Hooks
read_when: you change a hook
covers:

The hook holds the load. A hook is steel. Hook hook hook.
Nothing about timers here.

## Seals
read_when: you read how loads are sealed
covers:

The seal is a detached timestamp over the manifest.
A timestamp that is detached never moves.
Unrelated line about paint.

## Keys
read_when: you name storage keys
covers:

Call driveObjectKey to build the key for a file.
The table drive_files holds one row per file.
Another line with the media.Process helper and /roles/{id}/permissions route.

## Loads
read_when: you weigh a load
covers:

The detached crane arm carries a timestamp label. Weigh it.
`

func searchIndex(t *testing.T) *Index {
	root := t.TempDir()
	write(t, root, ".trail/id", "searchtest1\n")
	write(t, root, ".trail/spec/cranes.md", searchSpec)
	write(t, root, ".trail/entries/crane-note.md", "---\nkind: summary\nsign: s\ntitle: Crane note\nread_when: you tune a crane\n---\nA crane lifts. Tune the rotor weekly.\n")
	return load(t, root)
}

func top(t *testing.T, ix *Index, q, in string) []SearchHit {
	t.Helper()
	hits, err := ix.Search(q, in)
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

func refOf(h SearchHit) string {
	if h.Section == nil {
		return h.Doc.ID
	}
	return h.Doc.ID + "#" + h.Section.ID
}

func TestSearchRanksTheSectionWithMoreOfTheWordsFirst(t *testing.T) {
	ix := searchIndex(t)
	hits := top(t, ix, "hook load", "")
	if len(hits) == 0 || refOf(hits[0]) != "cranes#hooks" {
		t.Fatalf("hits %v", hits)
	}
}

func TestSearchFindsAPhraseAndPrefersItsSection(t *testing.T) {
	ix := searchIndex(t)
	hits := top(t, ix, `"detached timestamp"`, "")
	if len(hits) == 0 || refOf(hits[0]) != "cranes#seals" {
		t.Fatalf("quoted: %v", hits)
	}
	hits = top(t, ix, "detached timestamp", "")
	if len(hits) < 2 || refOf(hits[0]) != "cranes#seals" {
		t.Fatalf("unquoted: %v", hits)
	}
}

func TestSearchFindsCodeIdentifiers(t *testing.T) {
	ix := searchIndex(t)
	for _, q := range []string{"driveObjectKey", "drive_files", "media.Process", "/roles/{id}/permissions", "DRIVEOBJECTKEY"} {
		hits := top(t, ix, q, "")
		if len(hits) == 0 || refOf(hits[0]) != "cranes#keys" {
			t.Errorf("%q: %v", q, hits)
		}
	}
}

func TestSearchDropsQuestionWordsAndFindsEntries(t *testing.T) {
	ix := searchIndex(t)
	hits := top(t, ix, "how do I tune the rotor?", "")
	if len(hits) == 0 || refOf(hits[0]) != "crane-note" {
		t.Fatalf("%v", hits)
	}
}

func TestSearchInOneSpecAndUnknownSpec(t *testing.T) {
	ix := searchIndex(t)
	for _, h := range top(t, ix, "crane", "cranes") {
		if h.Doc.ID != "cranes" {
			t.Errorf("hit outside the spec: %v", refOf(h))
		}
	}
	if _, err := ix.Search("crane", "nope"); err == nil || !strings.Contains(err.Error(), "cranes") {
		t.Fatalf("err %v", err)
	}
	if hits := top(t, ix, "zebra", ""); len(hits) != 0 {
		t.Fatalf("%v", hits)
	}
}

func TestSearchGivesTheMatchingLinesWithFileLines(t *testing.T) {
	ix := searchIndex(t)
	h := top(t, ix, "timestamp", "")[0]
	if len(h.Lines) == 0 || len(h.Lines) > 3 {
		t.Fatalf("lines %v", h.Lines)
	}
	lines := strings.Split(searchSpec, "\n")
	for _, l := range h.Lines {
		if !strings.Contains(strings.ToLower(lines[l.Line-1]), "timestamp") || !strings.Contains(strings.ToLower(l.Text), "timestamp") {
			t.Errorf("line %d %q is not a match", l.Line, l.Text)
		}
	}
}

func TestSearchNamesThePartOfALongSection(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "searchtest2\n")
	var b strings.Builder
	b.WriteString("---\nkind: spec\nsign: s\ntitle: Long\nread_when: long\n---\n\n## Big\nread_when: big\ncovers:\n\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "Filler paragraph %d. %s\n\n", i, strings.Repeat("ordinary words go here. ", 12))
	}
	b.WriteString("The zanzibar clause sits at the very end.\n")
	write(t, root, ".trail/spec/long.md", b.String())
	hits := top(t, load(t, root), "zanzibar", "")
	if len(hits) != 1 || hits[0].Parts < 3 || hits[0].Lines[0].Part != hits[0].Parts {
		t.Fatalf("%+v", hits)
	}
}

func TestSearchShortWordsWithDigitsAndAllStopwords(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "searchtest3\n")
	write(t, root, ".trail/spec/x.md", "---\nkind: spec\nsign: s\ntitle: X\nread_when: x\n---\n\n## Previews\nread_when: previews\ncovers:\n\nThe P5 previews are eager.\n\n## Other\nread_when: other\ncovers:\n\nIt is what it is.\n")
	ix := load(t, root)
	if h := top(t, ix, "P5", ""); len(h) != 1 || refOf(h[0]) != "x#previews" {
		t.Fatalf("P5: %v", h)
	}
	if h := top(t, ix, "what is it", ""); len(h) == 0 || refOf(h[0]) != "x#other" {
		t.Fatalf("stopwords only: %v", h)
	}
}
