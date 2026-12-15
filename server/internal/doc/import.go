package doc

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// ImportOpts are the fields an imported spec needs that its source does not hold.
type ImportOpts struct {
	Sign    string // required: the sign the spec hangs under
	Created string // YYYY-MM-DD, written to the front matter
}

// Drafted is one section the import made, with the read_when it drafted.
type Drafted struct {
	ID       string
	Heading  string
	Level    int
	Words    int
	ReadWhen string
	Weak     bool // no prose to draft from: read_when is the heading itself and needs a person or an agent
	Explicit bool // an id: line was written because the heading's slug was taken
}

// Imported is the result of turning plain Markdown into a spec file.
type Imported struct {
	ID           string
	Title        string
	ReadWhen     string
	ReadWhenWeak bool
	Out          []byte
	Sections     []Drafted
}

var (
	mdLinkRe   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdTagRe    = regexp.MustCompile(`</?[A-Za-z][^>]*>`)
	mdMarkRe   = regexp.MustCompile("[`*]+|__+")
	listMarkRe = regexp.MustCompile(`^(?:>\s?|[-*+]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+)+`)
	sentEndRe  = regexp.MustCompile(`[.!?]["')\]]*(?:\s|$)`)
	h1Re       = regexp.MustCompile(`^#\s+(\S.*?)(?:\s+#+)?\s*$`)
	abbrev     = map[string]bool{"e.g": true, "i.e": true, "eg": true, "ie": true, "etc": true, "vs": true, "cf": true, "no": true}
)

// readWhenCap is the longest drafted read_when, in bytes.
const readWhenCap = 160

// Import turns a plain Markdown file into the text of a spec: front matter on top, then the original bytes with a `read_when:` line, an empty `covers:` line and a blank line written under each section heading. A `##` section over the cap that holds `###` headings is split at them. Nothing else changes, so Unimport gives the original back. name is the source file name; its stem, cleaned to an id, names the spec.
func Import(name string, src []byte, o ImportOpts) (*Imported, error) {
	if strings.TrimSpace(o.Sign) == "" || strings.ContainsAny(o.Sign, "\r\n") {
		return nil, fmt.Errorf("a spec needs a sign: pass --sign")
	}
	id := Slug(strings.TrimSuffix(path.Base(name), path.Ext(name)))
	if id == "" {
		return nil, fmt.Errorf("%q has no letters or digits to make an id from", name)
	}
	bom := ""
	text := string(src)
	if strings.HasPrefix(text, "\xef\xbb\xbf") {
		bom, text = "\xef\xbb\xbf", text[3:]
	}
	lines := strings.Split(text, "\n")
	cr := ""
	if len(lines) > 0 && strings.HasSuffix(lines[0], "\r") {
		cr = "\r"
	}
	all, fenceAt, commentAt := ScanHeadings(lines)
	if fenceAt >= 0 {
		return nil, fmt.Errorf("line %d opens a code fence that is never closed: close it first, or every heading after it would be read as code", fenceAt+1)
	}
	if commentAt >= 0 {
		return nil, fmt.Errorf("line %d opens an HTML comment that is never closed: close it first", commentAt+1)
	}

	// chosen headings: every ##, and the ### of a ## over the cap
	var chosen []Heading
	for i := 0; i < len(all); i++ {
		h := all[i]
		if h.Level != 2 {
			continue
		}
		end := len(lines)
		var kids []Heading
		for _, n := range all[i+1:] {
			if n.Level == 2 {
				end = n.Index
				break
			}
			kids = append(kids, n)
		}
		chosen = append(chosen, h)
		if len(strings.Fields(strings.Join(lines[h.Index+1:end], "\n"))) > SectionWordCap {
			chosen = append(chosen, kids...)
		}
	}

	title, preStart := id, 0
	preEnd := len(lines)
	if len(chosen) > 0 {
		preEnd = chosen[0].Index
	}
	inFence := false
	var fch byte
	var fn int
	for i := 0; i < preEnd; i++ {
		if ch, n, rest, ok := fence(lines[i]); ok {
			switch {
			case !inFence:
				inFence, fch, fn = true, ch, n
			case ch == fch && n >= fn && rest == "":
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if m := h1Re.FindStringSubmatch(strings.TrimRight(lines[i], "\r")); m != nil {
			title, preStart = stripMarkdown(m[1]), i+1
			break
		}
	}
	if title == "" {
		title = id
	}
	docRW, docWeak := draftReadWhen(lines[preStart:preEnd], title)

	im := &Imported{ID: id, Title: title, ReadWhen: docRW, ReadWhenWeak: docWeak}
	used := map[string]bool{}
	insert := map[int][]string{}
	parent := ""
	for ci, h := range chosen {
		end := len(lines)
		if ci+1 < len(chosen) {
			end = chosen[ci+1].Index
		}
		body := lines[h.Index+1 : end]
		heading := stripMarkdown(h.Text)
		rw, weak := draftReadWhen(body, heading)
		base := Slug(h.Text)
		if base == "" {
			base = "section"
		}
		sid, explicit := base, false
		if h.Level == 2 {
			parent = base
		}
		if used[sid] {
			explicit = true
			cands := []string{}
			if h.Level == 3 {
				cands = append(cands, clipID(parent+"-"+base))
			}
			for n := 2; n < 1000; n++ {
				cands = append(cands, clipID(fmt.Sprintf("%s-%d", base, n)))
			}
			for _, c := range cands {
				if !used[c] {
					sid = c
					break
				}
			}
		}
		used[sid] = true
		fields := []string{"read_when: " + rw + cr, "covers:" + cr}
		if explicit {
			fields = append(fields, "id: "+sid+cr)
		}
		insert[h.Index] = append(fields, cr)
		im.Sections = append(im.Sections, Drafted{ID: sid, Heading: h.Text, Level: h.Level, Words: len(strings.Fields(strings.Join(body, "\n"))), ReadWhen: rw, Weak: weak, Explicit: explicit})
	}

	front, err := frontMatter(map[string]string{"kind": "spec", "sign": o.Sign, "title": title, "read_when": docRW, "created": o.Created}, []string{"kind", "sign", "title", "read_when", "created"})
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(bom)
	b.WriteString("---" + cr + "\n")
	for _, l := range front {
		b.WriteString(l + cr + "\n")
	}
	b.WriteString("---" + cr + "\n")
	for i, l := range lines {
		b.WriteString(l)
		if ex, ok := insert[i]; ok {
			b.WriteString("\n" + strings.Join(ex, "\n"))
			if i < len(lines)-1 {
				b.WriteString("\n")
			}
			continue
		}
		if i < len(lines)-1 {
			b.WriteString("\n")
		}
	}
	im.Out = []byte(b.String())
	return im, nil
}

func clipID(s string) string {
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	return s
}

// frontMatter renders key: value lines in the given order, quoting a value when YAML needs it. A value that would span lines is an error.
func frontMatter(vals map[string]string, order []string) ([]string, error) {
	var out []string
	for _, k := range order {
		if k == "created" && vals[k] == "" {
			continue
		}
		n := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: k}, {Kind: yaml.ScalarNode, Tag: "!!str", Value: vals[k]}}}
		b, err := yaml.Marshal(n)
		if err != nil {
			return nil, err
		}
		s := strings.TrimRight(string(b), "\n")
		if strings.Contains(s, "\n") {
			return nil, fmt.Errorf("front matter %s does not fit on one line", k)
		}
		out = append(out, s)
	}
	return out, nil
}

// Unimport undoes Import: it drops the front matter and the lines written under each section heading, and returns the original bytes.
func Unimport(out []byte) ([]byte, error) {
	d, _ := Parse(".trail/spec/x.md", out)
	if d.Broken {
		return nil, fmt.Errorf("file does not parse")
	}
	bom := ""
	head := d.Head
	if strings.HasPrefix(head, "\xef\xbb\xbf") {
		bom, head = "\xef\xbb\xbf", head[3:]
	}
	hl := strings.Split(head, "\n")
	end := -1
	for i := 1; i < len(hl); i++ {
		if strings.TrimRight(hl[i], " \t\r") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, fmt.Errorf("front matter not found")
	}
	var b strings.Builder
	b.WriteString(bom)
	b.WriteString(strings.Join(hl[end+1:], "\n"))
	for _, s := range d.Sections {
		sl := strings.Split(s.Raw, "\n")
		cut := -1
		for i := 1; i < len(sl); i++ {
			if strings.TrimSpace(sl[i]) == "" {
				cut = i
				break
			}
		}
		if cut < 0 {
			return nil, fmt.Errorf("section %q has no field block", s.Heading)
		}
		b.WriteString(strings.Join(append(sl[:1:1], sl[cut+1:]...), "\n"))
	}
	return []byte(b.String()), nil
}

// stripMarkdown removes the markup that would read as noise in a one-line draft.
func stripMarkdown(s string) string {
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdTagRe.ReplaceAllString(s, "")
	s = mdMarkRe.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

// draftReadWhen drafts a read_when from the first sentence of the first plain paragraph in lines, skipping code, tables and headings. With no such paragraph it returns fallback and weak=true.
func draftReadWhen(lines []string, fallback string) (string, bool) {
	var cur []string
	inFence := false
	var fch byte
	var fn int
scan:
	for _, l := range lines {
		if ch, n, rest, ok := fence(l); ok {
			switch {
			case !inFence:
				inFence, fch, fn = true, ch, n
			case ch == fch && n >= fn && rest == "":
				inFence = false
			}
			if len(cur) > 0 {
				break scan
			}
			continue
		}
		if inFence {
			continue
		}
		t := strings.TrimSpace(l)
		skip := t == "" || strings.HasPrefix(t, "|") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "---") || strings.HasPrefix(t, "***") || strings.HasPrefix(t, "===")
		if skip {
			if len(cur) > 0 {
				break
			}
			continue
		}
		cur = append(cur, listMarkRe.ReplaceAllString(t, ""))
	}
	s := firstSentence(stripMarkdown(strings.Join(cur, " ")))
	if s == "" {
		return stripMarkdown(fallback), true
	}
	return s, false
}

func firstSentence(s string) string {
	cut := len(s)
	for _, m := range sentEndRe.FindAllStringIndex(s, -1) {
		tok := s[:m[0]]
		if i := strings.LastIndexAny(tok, " \t"); i >= 0 {
			tok = tok[i+1:]
		}
		if abbrev[strings.ToLower(strings.Trim(tok, "([\"'"))] {
			continue
		}
		cut = m[0]
		break
	}
	s = strings.TrimRight(strings.TrimSpace(s[:cut]), ":;,")
	if len(s) > readWhenCap {
		s = s[:readWhenCap]
		if i := strings.LastIndex(s, " "); i > 0 {
			s = s[:i]
		}
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s = strings.TrimRight(s, ",;: ")
	}
	return s
}
