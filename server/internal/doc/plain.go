package doc

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strconv"
	"strings"
)

// Split reads a plain Markdown file as it is, with no front matter rules and no required lines, and cuts it into sections: the text before the first `##` or `###` heading (Level 1, headed by the first `# ` line when there is one) and one section per `##` and `###` heading outside code fences and HTML comments. The file is not changed and nothing is written. An unclosed fence or comment is a warning: the headings after it cannot be told from code.
// path is the repo-relative path; it is also the id, so a reference is `path#heading-slug`.
func Split(path_ string, src []byte) (*Doc, []Problem) {
	stem := strings.TrimSuffix(path.Base(path_), ".md")
	d := &Doc{Path: path_, ID: path_, Dir: "docs", Title: stem}
	sum := sha256.Sum256(src)
	d.Hash = "sha256:" + hex.EncodeToString(sum[:])
	var ps []Problem
	text := strings.TrimPrefix(string(src), "\xef\xbb\xbf")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, "\r")
	}
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	start := 0 // first line after the front matter
	if len(lines) > 0 && strings.TrimRight(lines[0], " \t") == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimRight(lines[i], " \t") == "---" {
				start = i + 1
				break
			}
		}
	}
	all, fenceAt, commentAt := ScanHeadings(lines[start:])
	if fenceAt >= 0 {
		ps = append(ps, Problem{Path: path_, Line: start + fenceAt + 1, Rule: "unclosed_fence", Severity: Warning, Msg: "code fence opened here is never closed, so every heading after it is read as code"})
	}
	if commentAt >= 0 {
		ps = append(ps, Problem{Path: path_, Line: start + commentAt + 1, Rule: "unclosed_fence", Severity: Warning, Msg: "HTML comment opened here is never closed, so every heading after it is read as comment text"})
	}
	type head struct {
		text  string
		level int
		at    int // index in lines
	}
	var heads []head
	titleAt := -1
	for _, h := range all {
		if h.Level == 1 {
			if titleAt < 0 && len(heads) == 0 {
				titleAt = start + h.Index
				d.Title = h.Text
			}
			continue
		}
		heads = append(heads, head{h.Text, h.Level, start + h.Index})
	}
	used := map[string]bool{}
	id := func(heading, fallback string) string {
		base := Slug(heading)
		if base == "" {
			base = fallback
		}
		got := base
		for n := 2; used[got]; n++ {
			got = base + "-" + strconv.Itoa(n)
		}
		used[got] = true
		return got
	}
	trim := func(a, b int) string { return strings.TrimRight(strings.Join(lines[a:b], "\n"), " \t\n") }
	body := func(a, b int) string { return strings.Trim(strings.Join(lines[a:b], "\n"), " \t\n") }

	end := len(lines)
	if len(heads) > 0 {
		end = heads[0].at
	}
	// the text before the first section
	first, heading, line := start, d.Title, start+1
	if titleAt >= 0 {
		first, line = titleAt, titleAt+1
	}
	bodyFrom := first
	if titleAt >= 0 {
		bodyFrom = titleAt + 1
	}
	if b := body(bodyFrom, end); b != "" || (len(heads) == 0 && titleAt >= 0) {
		for first < end && strings.TrimSpace(lines[first]) == "" {
			first++
		}
		if titleAt < 0 && first < end {
			line = first + 1
		}
		t := trim(first, end)
		s := Section{Level: 1, Heading: heading, Line: line, Body: b, Text: t, Full: t, Words: countWords(b)}
		s.ID = id(heading, "intro")
		d.Sections = append(d.Sections, s)
	}
	for i, h := range heads {
		next := len(lines)
		if i+1 < len(heads) {
			next = heads[i+1].at
		}
		b := body(h.at+1, next)
		t := trim(h.at, next)
		s := Section{Level: h.level, Heading: h.text, Line: h.at + 1, Body: b, Text: t, Full: t, Words: countWords(b)}
		s.ID = id(h.text, "section")
		if h.level == 2 {
			// the subsections under it, up to the next `##`
			kids, stop := 0, next
			for j := i + 1; j < len(heads) && heads[j].level == 3; j++ {
				kids++
				stop = len(lines)
				if j+1 < len(heads) {
					stop = heads[j+1].at
				}
			}
			if kids > 0 {
				whole := trim(h.at, stop)
				if countWords(whole) <= SectionWordCap {
					s.Full = whole
				} else {
					s.Cut = kids
				}
			}
		}
		d.Sections = append(d.Sections, s)
	}
	return d, ps
}

// countWords counts the whitespace-separated words of s without building them.
func countWords(s string) int {
	n, in := 0, false
	for i := 0; i < len(s); i++ {
		sp := s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f'
		if !sp && !in {
			n++
		}
		in = !sp
	}
	return n
}
