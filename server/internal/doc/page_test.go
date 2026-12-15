package doc

import (
	"strings"
	"testing"
)

func para(n int) string { return strings.Repeat("word ", n) + "end.\n" }

func TestPagesJoinBackToTheText(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString(para(60) + "\n")
	}
	text := b.String()
	pages := Pages(text, 3000)
	if len(pages) < 3 {
		t.Fatalf("want several pages, got %d", len(pages))
	}
	if strings.Join(pages, "") != text {
		t.Fatal("pages do not join back to the text")
	}
	for i, p := range pages {
		if len(p) > 3000 {
			t.Errorf("page %d has %d bytes", i, len(p))
		}
	}
}

func TestPagesCutAtAParagraph(t *testing.T) {
	text := para(100) + "\n" + para(100) + "\n" + para(100)
	pages := Pages(text, 800)
	if len(pages) != 3 {
		t.Fatalf("want 3 pages, got %d", len(pages))
	}
	for _, p := range pages[:2] {
		if !strings.HasSuffix(p, "end.\n\n") {
			t.Errorf("page does not end at a paragraph: %q", p[len(p)-20:])
		}
	}
}

func TestPagesCutATableAtARow(t *testing.T) {
	var b strings.Builder
	b.WriteString("| a | b |\n|---|---|\n")
	for i := 0; i < 300; i++ {
		b.WriteString("| row cell | other cell |\n")
	}
	pages := Pages(b.String(), 1000)
	if len(pages) < 3 {
		t.Fatalf("got %d pages", len(pages))
	}
	for i, p := range pages {
		if !strings.HasSuffix(p, "|\n") {
			t.Errorf("page %d does not end on a row", i)
		}
	}
	if strings.Join(pages, "") != b.String() {
		t.Fatal("join differs")
	}
}

func TestPagesKeepACodeFenceWholeWhenAParagraphBoundaryExists(t *testing.T) {
	code := "```\n" + strings.Repeat("x := 1\n\ny := 2\n", 30) + "```\n"
	text := para(60) + "\n" + code + "\n" + para(60)
	pages := Pages(text, len(para(60))+len(code)+5)
	for i, p := range pages {
		if strings.Count(p, "```")%2 != 0 {
			t.Errorf("page %d cuts the fence: %q", i, p)
		}
	}
}

func TestPagesSplitOneHugeLineAndMultibyteText(t *testing.T) {
	text := strings.Repeat("é", 5000)
	pages := Pages(text, 999)
	if strings.Join(pages, "") != text {
		t.Fatal("join differs")
	}
	for i, p := range pages {
		if !strings.HasPrefix(p, "é") || len(p)%2 != 0 {
			t.Errorf("page %d cuts a rune", i)
		}
	}
	words := strings.Repeat("alpha ", 1000)
	for _, p := range Pages(words, 500) {
		if !strings.HasSuffix(p, " ") && len(p) < len(words) {
			t.Errorf("page does not end after a space: %q", p[len(p)-6:])
		}
	}
}

func TestShortTextIsOnePage(t *testing.T) {
	if p := Pages("short\n", 100); len(p) != 1 || p[0] != "short\n" {
		t.Fatalf("%q", p)
	}
	if p := Pages("", 100); len(p) != 1 {
		t.Fatalf("%q", p)
	}
}

func TestPageOfOffset(t *testing.T) {
	pages := []string{"aaaa", "bb", "cccc"}
	for off, want := range map[int]int{0: 0, 3: 0, 4: 1, 5: 1, 6: 2, 9: 2} {
		if got := PageOf(pages, off); got != want {
			t.Errorf("offset %d: page %d, want %d", off, got, want)
		}
	}
}
