package doc

import (
	"strings"
	"unicode/utf8"
)

// PageBytes is the size of one page of a long section or file, in bytes. A shell result over about 30 KB reaches an agent as a 2 KB preview, so one answer stays well under that.
const PageBytes = 19000

// Pages cuts text into pieces of at most limit bytes that join back to the text exactly. A cut falls, in order of preference, after a blank line outside a code fence, after a table row, after any line (each in the second half of the limit), then after any blank line or line, a space, and last on a character boundary.
func Pages(text string, limit int) []string {
	if limit < 8 {
		limit = 8
	}
	var pages []string
	for len(text) > limit {
		p := cutPoint(text, limit)
		pages = append(pages, text[:p])
		text = text[p:]
	}
	return append(pages, text)
}

func cutPoint(rest string, limit int) int {
	var blank, row, line int // the last candidate of each kind, 0 when there is none
	inFence := false
	var fch byte
	var fn int
	pos := 0
	for pos < limit {
		nl := strings.IndexByte(rest[pos:], '\n')
		if nl < 0 {
			break
		}
		l := rest[pos : pos+nl]
		next := pos + nl + 1
		if ch, n, tail, ok := fence(l); ok {
			switch {
			case !inFence:
				inFence, fch, fn = true, ch, n
			case ch == fch && n >= fn && tail == "":
				inFence = false
			}
		}
		if next <= limit && next < len(rest) {
			line = next
			if !inFence && strings.TrimSpace(l) == "" {
				blank = next
			}
			if strings.HasPrefix(l, "|") && strings.HasPrefix(rest[next:], "|") {
				row = next
			}
		}
		pos = next
	}
	half := limit / 2
	for _, c := range []int{blank, row, line} {
		if c >= half {
			return c
		}
	}
	for _, c := range []int{blank, line} {
		if c > 0 {
			return c
		}
	}
	if i := strings.LastIndexByte(rest[:limit], ' ') + 1; i > 0 {
		return i
	}
	p := limit
	for p > 0 && !utf8.RuneStart(rest[p]) {
		p--
	}
	return p
}

// PageOf is the index of the page that holds the byte at offset off.
func PageOf(pages []string, off int) int {
	for i, p := range pages {
		if off < len(p) {
			return i
		}
		off -= len(p)
	}
	return len(pages) - 1
}

// ShellQuote returns s as one word for a POSIX shell: as it is when it holds only plain characters, else in single quotes.
func ShellQuote(s string) string {
	plain := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-#", r)) {
			plain = false
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
