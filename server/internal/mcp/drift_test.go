package mcp_test

import (
	"fmt"
	"strings"
	"testing"
)

func lineBlock(n int, rewritten ...int) string {
	re := map[int]bool{}
	for _, i := range rewritten {
		re[i] = true
	}
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if re[i] {
			fmt.Fprintf(&b, "rewritten %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	return b.String()
}

// A confirmed entry whose linked folder moved by a quarter and ten lines or more since it was confirmed reads with a drift warning and the same tier; a one-line touch reads clean; another confirmation, which saw the folder as it is now, clears it, and so does editing the words (the confirmation then no longer holds).
func TestReadShowsDriftOfAConfirmedUnitAndNeverChangesItsTier(t *testing.T) {
	main, _, addr := plansFixture(t)
	writeRel(t, main, "src/pkg/x.go", lineBlock(60))
	commitAll(t, main, "pkg")

	author, b, c := newAgentAt(t, addr, main), newAgentAt(t, addr, main), newAgentAt(t, addr, main)
	w := author.ok("write", map[string]any{"parent_sign_id": "billing", "kind": "summary", "title": "Package rules", "read_when": "you change src/pkg",
		"body": "Everything in the package follows one rule.", "anchors": []map[string]any{{"type": "dir", "path": "src/pkg"}}})
	id := w["entry_id"].(string)
	b.readFull(id)
	if got := b.ok("confirm", map[string]any{"entry_id": id}); got["confirmed_by"] != float64(1) {
		t.Fatalf("confirm = %v", got)
	}
	driftOf := func(a *agent) (tier string, drift []any, notice string) {
		r := a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
		e, _ := r["entry"].(map[string]any)
		if e == nil {
			e = r
		}
		drift, _ = e["drift"].([]any)
		tier, _ = e["tier"].(string)
		notice, _ = e["notice"].(string)
		return
	}
	if tier, d, _ := driftOf(author); len(d) != 0 || tier != "provisional" {
		t.Fatalf("freshly confirmed: tier %s drift %v", tier, d)
	}

	writeRel(t, main, "src/pkg/x.go", lineBlock(60, 7))
	if tier, d, _ := driftOf(author); len(d) != 0 || tier != "provisional" {
		t.Fatalf("a one-line touch: tier %s drift %v", tier, d)
	}

	writeRel(t, main, "src/pkg/x.go", lineBlock(60, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30))
	tier, d, notice := driftOf(author)
	if tier != "provisional" || len(d) != 1 || !strings.Contains(d[0].(string), "src/pkg/ changed by 20 of 60 lines") || !strings.Contains(notice, "Drift") {
		t.Fatalf("a rewrite: tier %s drift %v notice %q", tier, d, notice)
	}

	commitAll(t, main, "rewrite")
	c.readFull(id)
	if got := c.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != "verified" {
		t.Fatalf("second confirmation = %v", got)
	}
	if tier, d, _ := driftOf(author); len(d) != 0 || tier != "verified" {
		t.Fatalf("after another confirmation that saw it as it is: tier %s drift %v", tier, d)
	}
}

// An entry nobody confirmed has nothing to drift from, even when its folder is gone.
func TestAnUnconfirmedEntryNeverDrifts(t *testing.T) {
	main, _, addr := plansFixture(t)
	writeRel(t, main, "src/pkg/x.go", lineBlock(60))
	commitAll(t, main, "pkg")
	a := newAgentAt(t, addr, main)
	id := a.ok("write", map[string]any{"parent_sign_id": "billing", "kind": "summary", "title": "Package rules", "read_when": "you change src/pkg",
		"body": "Everything in the package follows one rule.", "anchors": []map[string]any{{"type": "dir", "path": "src/pkg"}}})["entry_id"].(string)
	writeRel(t, main, "src/pkg/x.go", lineBlock(60, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20))
	r := a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	if strings.Contains(fmt.Sprint(r), "drift") {
		t.Fatalf("an unconfirmed entry drifted: %v", r)
	}
}
