package doc

import (
	"strings"
	"testing"
)

const newerEntry = `---
kind: summary
sign: arch
title: Widgets
read_when: you touch widgets
owner: corry
anchors:
  - file: src/a.go
  - symbol: Widget.Render
    hash: tree-sitter:abc
links: {requires: [b], blocks: [c]}
---
Body.
`

func TestANewerFormatIsReadWithWarningsAndKeepsUnknownAnchorsUnchecked(t *testing.T) {
	d, ps := ParseAt(".trail/entries/widgets.md", []byte(newerEntry), Format+1)
	for _, p := range ps {
		if p.Severity == Error {
			t.Errorf("a newer format must not be an error here: %v", p)
		}
	}
	rules := map[string]bool{}
	for _, p := range ps {
		rules[p.Rule] = true
	}
	for _, r := range []string{"unknown_key", "unchecked_anchor"} {
		if !rules[r] {
			t.Errorf("no %s warning in %v", r, ps)
		}
	}
	if d.Title != "Widgets" || d.Body != "Body." || len(d.Links["requires"]) != 1 {
		t.Errorf("what this version knows must still be read: %+v", d)
	}
	if len(d.Anchors) != 2 || d.Anchors[1].Type != "symbol" || !d.Anchors[1].Unchecked || d.Anchors[0].Unchecked {
		t.Fatalf("the unknown anchor must stay visible and unchecked: %+v", d.Anchors)
	}
	if d.Anchors[1].Value != "Widget.Render" {
		t.Errorf("unknown anchor value: %q", d.Anchors[1].Value)
	}
}

func TestWithinFormatOneAnUnknownKeyStaysAnError(t *testing.T) {
	_, ps := Parse(".trail/entries/widgets.md", []byte(newerEntry))
	errs := map[string]bool{}
	for _, p := range ps {
		if p.Severity == Error {
			errs[p.Rule] = true
		}
	}
	for _, r := range []string{"unknown_key", "bad_anchor"} {
		if !errs[r] {
			t.Errorf("format 1 must report %s as an error: %v", r, ps)
		}
	}
	if !strings.Contains(newerEntry, "owner:") {
		t.Fatal("fixture")
	}
}
