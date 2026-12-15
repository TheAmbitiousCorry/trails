// Package doc parses the Markdown files under .trail/: front matter, spec sections, section hashes and the problems a file can have. It reads text only and never touches the server or a database.
package doc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// SectionWordCap is the starting cap on a section's words; over it is a warning.
const SectionWordCap = 1200

// EntryKinds are the five kinds stored in .trail/entries/.
var EntryKinds = []string{"summary", "procedure", "example", "render", "reference"}

// Severity of a problem: errors make `trails check` exit 1, warnings only print.
type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Problem is one thing wrong with a file, always with its path and line.
type Problem struct {
	Path     string
	Line     int
	Rule     string
	Severity Severity
	Msg      string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s:%d: %s: %s (%s)", p.Path, p.Line, p.Severity, p.Msg, p.Rule)
}

// Anchor ties an entry to code or a source. Type is file, range, dir, commit, url or transcript.
type Anchor struct {
	Type       string
	Value      string // the raw value as written
	Path       string // file, range and dir: the path, without a trailing slash for dir
	Start, End int    // range only
	Hash       string
	Fetched    string
	ProducedBy map[string]string
	Line       int
}

// Section is one `##` part of a spec.
type Section struct {
	ID        string
	Level     int // 2 for a `##` section, 3 for a `###` heading that carries a read_when line
	Heading   string
	Line      int
	ReadWhen  string
	Covers    []string
	HasCovers bool
	Body      string // text after the field block, blank lines around it trimmed
	Text      string // the section as written, heading through last line, trailing blank lines trimmed
	Raw       string // the section's bytes exactly, heading through the line before the next heading
	Words     int
	Hash      string
}

// Doc is one parsed file. A file that does not parse comes back with Broken set and its raw text in Raw.
type Doc struct {
	Path     string
	ID       string // file stem
	Dir      string // entries or spec
	Kind     string
	Sign     string
	Title    string
	ReadWhen string
	Created  string
	Tags     []string
	Aliases  []string
	Anchors  []Anchor
	Links    map[string][]string
	Dormant  bool
	LinkLine int    // file line of the links: key, 0 when absent
	Head     string // spec only: the file's bytes exactly, up to the first section; Head and every Section.Raw in order give the file back
	Preamble string // spec text before the first section
	Body     string // entry text after the front matter
	Sections []Section
	Broken   bool
	Raw      string
	Hash     string // sha256 of the file bytes
}

var (
	idRe           = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)
	keyLineRe      = regexp.MustCompile(`^([a-z][a-z_]*):(?:\s+(.*))?$`)
	headingRe      = regexp.MustCompile(`^##\s+(\S.*?)(?:\s+#+)?\s*$`)
	heading3Re     = regexp.MustCompile(`^###\s+(\S.*?)(?:\s+#+)?\s*$`)
	readWhenLineRe = regexp.MustCompile(`^read_when:(\s|$)`)
	slugStrip      = regexp.MustCompile(`[^a-z0-9]+`)
	rangeRe        = regexp.MustCompile(`^(.+):(\d+)-(\d+)$`)
	computed       = map[string]bool{"tier": true, "tier_before_stale": true, "updated_at": true, "superseded_by": true, "promoted_by": true}
	linkRels       = map[string]bool{"requires": true, "see_also": true, "supersedes": true, "conflicts_with": true}
	anchorType     = map[string]bool{"file": true, "range": true, "dir": true, "commit": true, "url": true, "transcript": true}
	anchorAux      = map[string]bool{"hash": true, "fetched": true, "produced_by": true}
)

// Slug is the section id a heading gets: lowercase letters and digits joined by single hyphens.
func Slug(heading string) string {
	s := strings.Trim(slugStrip.ReplaceAllString(strings.ToLower(heading), "-"), "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	return s
}

type parser struct {
	d  *Doc
	ps []Problem
}

func (p *parser) add(line int, rule string, sev Severity, format string, a ...any) {
	if line < 1 {
		line = 1
	}
	p.ps = append(p.ps, Problem{Path: p.d.Path, Line: line, Rule: rule, Severity: sev, Msg: fmt.Sprintf(format, a...)})
}

// Parse reads one file. path is the repo-relative path, such as .trail/spec/invoicing.md; its parent directory names the kind directory and its stem the id.
// It never fails: whatever cannot be read becomes a Problem, and a file with no usable front matter comes back Broken.
func Parse(path_ string, src []byte) (*Doc, []Problem) {
	stem := strings.TrimSuffix(path.Base(path_), ".md")
	d := &Doc{Path: path_, ID: stem, Dir: path.Base(path.Dir(path_)), Raw: string(src)}
	sum := sha256.Sum256(src)
	d.Hash = "sha256:" + hex.EncodeToString(sum[:])
	p := &parser{d: d}
	if !idRe.MatchString(stem) {
		p.add(1, "bad_id", Error, "file stem %q is not an id: use 1 to 80 characters of a-z, 0-9 and -", stem)
	}
	text := strings.TrimPrefix(string(src), "\xef\xbb\xbf") // an editor's byte order mark is not text
	lines := strings.Split(text, "\n")
	p.conflicts(lines)
	for _, h := range Scan(text) {
		p.add(h.Line, "secret", Error, "possible secret (%s): remove it, a committed file is public to everyone with the repo", h.Kind)
	}
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t\r") != "---" {
		p.add(1, "front_matter", Error, "file does not start with a --- front matter block")
		d.Broken = true
		return d, p.ps
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t\r") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		p.add(1, "front_matter", Error, "front matter block is never closed with ---")
		d.Broken = true
		return d, p.ps
	}
	fm := strings.Join(lines[1:end], "\n")
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(fm), &root); err != nil {
		p.add(yamlLine(err)+1, "yaml", Error, "%s", strings.TrimPrefix(err.Error(), "yaml: "))
		d.Broken = true
		return d, p.ps
	}
	if len(root.Content) > 0 && root.Content[0].Kind == yaml.MappingNode {
		p.frontMatter(root.Content[0])
	} else {
		p.add(2, "yaml", Error, "front matter is not a set of key: value lines")
		d.Broken = true
		return d, p.ps
	}
	rest := lines[end+1:]
	first := end + 2 // file line of rest[0]
	switch d.Dir {
	case "entries":
		d.Body = strings.TrimSpace(strings.Join(rest, "\n"))
	case "spec":
		p.sections(lines[:end+1], rest, first)
	}
	return d, p.ps
}

func yamlLine(err error) int {
	s := err.Error()
	if i := strings.Index(s, "line "); i >= 0 {
		j := i + 5
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if n, e := strconv.Atoi(s[j:k]); e == nil {
			return n
		}
	}
	return 1
}

// conflicts reports git conflict markers. Only a whole set counts, in git's order: a line `<<<<<<< x`, then `=======`, then `>>>>>>> y`, all at the start of a line. A lone `=======` is a Markdown heading underline.
func (p *parser) conflicts(lines []string) {
	var set []int
	for i, l := range lines {
		l = strings.TrimRight(l, " \t\r")
		switch {
		case strings.HasPrefix(l, "<<<<<<< ") || l == "<<<<<<<":
			set = []int{i + 1}
		case l == "=======" && len(set) == 1:
			set = append(set, i+1)
		case (strings.HasPrefix(l, ">>>>>>> ") || l == ">>>>>>>") && len(set) == 2:
			for _, n := range append(set, i+1) {
				p.add(n, "conflict", Error, "git conflict marker: resolve the merge before committing")
			}
			set = nil
		}
	}
}

// ln is the file line of a front matter node: the block starts on line 2.
func ln(n *yaml.Node) int { return n.Line + 1 }

func (p *parser) str(n *yaml.Node, key string) string {
	if n.Kind != yaml.ScalarNode {
		p.add(ln(n), "bad_value", Error, "%s must be one line of text", key)
		return ""
	}
	v := strings.TrimSpace(n.Value)
	if strings.Contains(v, "\n") {
		p.add(ln(n), "bad_value", Error, "%s must be one line of text", key)
	}
	return v
}

func (p *parser) strList(n *yaml.Node, key string) []string {
	if n.Kind != yaml.SequenceNode {
		p.add(ln(n), "bad_value", Error, "%s must be a list", key)
		return nil
	}
	var out []string
	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode || strings.TrimSpace(c.Value) == "" {
			p.add(ln(c), "bad_value", Error, "%s holds an item that is not text", key)
			continue
		}
		out = append(out, strings.TrimSpace(c.Value))
	}
	return out
}

func (p *parser) frontMatter(m *yaml.Node) {
	d := p.d
	seen := map[string]bool{}
	allowed := map[string]bool{"kind": true, "sign": true, "title": true, "read_when": true, "created": true}
	if d.Dir == "entries" {
		for _, k := range []string{"tags", "aliases", "anchors", "links", "dormant", "decided_by", "decided_at", "distinct_reason"} {
			allowed[k] = true
		}
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if seen[k.Value] {
			p.add(ln(k), "yaml", Error, "key %q appears twice", k.Value)
			continue
		}
		seen[k.Value] = true
		switch {
		case computed[k.Value]:
			p.add(ln(k), "computed_key", Error, "%q is computed by Trails and cannot be written in a file: delete the line", k.Value)
			continue
		case !allowed[k.Value]:
			p.add(ln(k), "unknown_key", Error, "unknown front matter key %q for a file in %s/", k.Value, d.Dir)
			continue
		}
		switch k.Value {
		case "kind":
			d.Kind = p.str(v, "kind")
		case "sign":
			d.Sign = p.str(v, "sign")
		case "title":
			d.Title = p.str(v, "title")
		case "read_when":
			d.ReadWhen = p.str(v, "read_when")
		case "created":
			d.Created = p.str(v, "created")
			if _, err := parseDate(d.Created); err != nil {
				p.add(ln(v), "bad_value", Error, "created must be a date like 2026-12-15")
			}
		case "tags":
			d.Tags = p.strList(v, "tags")
		case "aliases":
			d.Aliases = p.strList(v, "aliases")
		case "dormant":
			switch b := p.str(v, "dormant"); b {
			case "true", "false":
				d.Dormant = b == "true"
			default:
				p.add(ln(v), "bad_value", Error, "dormant must be true or false")
			}
		case "anchors":
			p.anchors(v)
		case "links":
			p.links(v)
		}
	}
	for _, k := range []string{"kind", "sign", "title", "read_when"} {
		if !seen[k] {
			p.add(1, "missing_key", Error, "front matter lacks %q", k)
		}
	}
	if seen["kind"] {
		p.checkKind(m)
	}
}

func parseDate(s string) (string, error) {
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return "", err
	}
	return s, nil
}

func (p *parser) checkKind(m *yaml.Node) {
	d := p.d
	line := 2
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "kind" {
			line = ln(m.Content[i])
		}
	}
	switch d.Dir {
	case "entries":
		for _, k := range EntryKinds {
			if d.Kind == k {
				return
			}
		}
		p.add(line, "bad_kind", Error, "kind %q is not an entry kind: want one of %s", d.Kind, strings.Join(EntryKinds, ", "))
	case "spec":
		if d.Kind != "spec" {
			p.add(line, "bad_kind", Error, "a file in spec/ must have kind: spec, not %q", d.Kind)
		}
	}
}

func (p *parser) anchors(n *yaml.Node) {
	if n.Kind != yaml.SequenceNode {
		p.add(ln(n), "bad_anchor", Error, "anchors must be a list")
		return
	}
	for _, it := range n.Content {
		if it.Kind != yaml.MappingNode {
			p.add(ln(it), "bad_anchor", Error, "an anchor is a mapping such as `file: path`")
			continue
		}
		a := Anchor{Line: ln(it)}
		ok := true
		for i := 0; i+1 < len(it.Content); i += 2 {
			k, v := it.Content[i], it.Content[i+1]
			switch {
			case anchorType[k.Value]:
				if a.Type != "" {
					p.add(ln(k), "bad_anchor", Error, "an anchor has one type, found %q and %q", a.Type, k.Value)
					ok = false
					continue
				}
				a.Type, a.Value = k.Value, p.str(v, k.Value)
			case k.Value == "hash":
				a.Hash = p.str(v, "hash")
			case k.Value == "fetched":
				a.Fetched = p.str(v, "fetched")
			case k.Value == "produced_by":
				a.ProducedBy = map[string]string{}
				if v.Kind == yaml.MappingNode {
					for j := 0; j+1 < len(v.Content); j += 2 {
						a.ProducedBy[v.Content[j].Value] = strings.TrimSpace(v.Content[j+1].Value)
					}
				}
				if p.d.Kind != "render" {
					p.add(ln(k), "bad_anchor", Error, "produced_by belongs to render entries")
				}
			default:
				p.add(ln(k), "bad_anchor", Error, "unknown anchor key %q", k.Value)
				ok = false
			}
		}
		if a.Type == "" {
			if ok {
				p.add(ln(it), "bad_anchor", Error, "an anchor needs one of file, range, dir, commit, url, transcript")
			}
			continue
		}
		if a.Value == "" {
			p.add(ln(it), "bad_anchor", Error, "%s anchor has no value", a.Type)
			continue
		}
		switch a.Type {
		case "file", "dir":
			a.Path = strings.TrimSuffix(a.Value, "/")
		case "range":
			m := rangeRe.FindStringSubmatch(a.Value)
			if m == nil {
				p.add(ln(it), "bad_anchor", Error, "range anchor %q is not path:first-last", a.Value)
				continue
			}
			a.Path = m[1]
			a.Start, _ = strconv.Atoi(m[2])
			a.End, _ = strconv.Atoi(m[3])
			if a.Start < 1 || a.End < a.Start {
				p.add(ln(it), "bad_anchor", Error, "range anchor %q runs backwards", a.Value)
				continue
			}
		}
		if a.Path != "" && leavesRepo(a.Path) {
			p.add(ln(it), "bad_anchor", Error, "anchor path %q is outside the repo: use a path relative to the repo root", a.Path)
			continue
		}
		if a.Path != "" && refusedPath(a.Path) {
			p.add(ln(it), "bad_anchor", Error, "anchor path %q is a secrets or environment file: do not anchor it", a.Path)
			continue
		}
		p.d.Anchors = append(p.d.Anchors, a)
	}
}

// leavesRepo reports a path that is absolute or climbs out of the checkout once cleaned. A backslash or a drive letter is refused too, so the same file cannot mean two things on two systems.
func leavesRepo(p string) bool {
	if strings.ContainsAny(p, "\\") || (len(p) > 2 && p[1] == ':' && p[2] == '/') {
		return true
	}
	c := path.Clean(p)
	return strings.HasPrefix(c, "/") || c == ".." || strings.HasPrefix(c, "../")
}

// refusedPath reports a path the plan keeps out of anchors and covers: .env files and .secrets/.
func refusedPath(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".secrets" || seg == ".env" || strings.HasPrefix(seg, ".env.") {
			return true
		}
	}
	return false
}

func (p *parser) links(n *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		p.add(ln(n), "bad_link", Error, "links must be a mapping such as {requires: [id]}")
		return
	}
	p.d.Links = map[string][]string{}
	p.d.LinkLine = ln(n)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if !linkRels[k.Value] {
			p.add(ln(k), "unknown_key", Error, "unknown link relation %q: want requires, see_also, supersedes or conflicts_with", k.Value)
			continue
		}
		for _, id := range p.strList(v, "links."+k.Value) {
			if !idRe.MatchString(id) {
				p.add(ln(v), "bad_link", Error, "link target %q is not an id", id)
				continue
			}
			p.d.Links[k.Value] = append(p.d.Links[k.Value], id)
		}
	}
}

// fence reads a code fence line: up to three spaces, then three or more backticks or tildes. It returns the fence character, its length and the text after it.
func fence(line string) (ch byte, n int, rest string, ok bool) {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return 0, 0, "", false
	}
	for n < len(t) && t[n] == t[0] {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	return t[0], n, strings.TrimRight(t[n:], " \t\r"), true
}

// rawJoin joins lines back into text. Every chunk but the last ends in the newline the split removed.
func rawJoin(lines []string, last bool) string {
	s := strings.Join(lines, "\n")
	if !last {
		s += "\n"
	}
	return s
}

// Heading is a `##` or `###` heading outside code fences and HTML comments.
type Heading struct {
	Index int // index in the scanned lines
	Level int // 2 or 3
	Text  string
}

// ScanHeadings finds the `##` and `###` headings of a text, skipping code fences and multi-line HTML comments by the CommonMark rules. fenceAt and commentAt are the indexes of a fence or comment that is never closed, or -1.
func ScanHeadings(lines []string) (heads []Heading, fenceAt, commentAt int) {
	var open byte // the character of the fence we are inside, 0 outside
	openLen, openLine := 0, -1
	inComment, commentLine := false, -1
	for i, l := range lines {
		if inComment {
			inComment = !strings.Contains(l, "-->")
			continue
		}
		if open == 0 && strings.HasPrefix(strings.TrimLeft(l, " "), "<!--") && len(l)-len(strings.TrimLeft(l, " ")) <= 3 {
			inComment, commentLine = !strings.Contains(l[strings.Index(l, "<!--")+4:], "-->"), i
			continue
		}
		if ch, n, rest, ok := fence(l); ok {
			switch {
			case open == 0 && !(ch == '`' && strings.Contains(rest, "`")):
				open, openLen, openLine = ch, n, i
				continue
			case open == ch && n >= openLen && rest == "":
				open = 0
				continue
			}
		}
		if open != 0 {
			continue
		}
		if m := headingRe.FindStringSubmatch(l); m != nil && !strings.HasPrefix(l, "###") {
			heads = append(heads, Heading{i, 2, m[1]})
		} else if m := heading3Re.FindStringSubmatch(l); m != nil {
			heads = append(heads, Heading{i, 3, m[1]})
		}
	}
	fenceAt, commentAt = -1, -1
	if open != 0 {
		fenceAt = openLine
	}
	if inComment {
		commentAt = commentLine
	}
	return heads, fenceAt, commentAt
}

// sections splits spec text at `##` headings outside code fences, and at a `###` heading whose next line is a read_when field (the import writes those to split a section over the cap). front holds the lines of the front matter block and first is the file line of lines[0]. It also keeps each part's exact bytes, so the file can be rebuilt.
func (p *parser) sections(front, lines []string, first int) {
	type raw struct {
		heading string
		level   int
		line    int // index in lines
	}
	var heads []raw
	all, fenceAt, commentAt := ScanHeadings(lines)
	for _, h := range all {
		if h.Level == 3 && !(h.Index+1 < len(lines) && readWhenLineRe.MatchString(lines[h.Index+1])) {
			continue
		}
		heads = append(heads, raw{h.Text, h.Level, h.Index})
	}
	if fenceAt >= 0 {
		p.add(first+fenceAt, "unclosed_fence", Error, "code fence opened here is never closed, so every heading after it is read as code")
	}
	if commentAt >= 0 {
		p.add(first+commentAt, "unclosed_fence", Error, "HTML comment opened here is never closed, so every heading after it is read as comment text")
	}
	pre := lines
	if len(heads) > 0 {
		pre = lines[:heads[0].line]
	}
	p.d.Head = rawJoin(append(append([]string{}, front...), pre...), len(heads) == 0)
	if bom := strings.HasPrefix(p.d.Raw, "\xef\xbb\xbf"); bom {
		p.d.Head = "\xef\xbb\xbf" + p.d.Head
	}
	p.d.Preamble = strings.TrimSpace(strings.Join(pre, "\n"))
	used := map[string]bool{}
	for hi, h := range heads {
		endIdx := len(lines)
		if hi+1 < len(heads) {
			endIdx = heads[hi+1].line
		}
		block := lines[h.line+1 : endIdx]
		s := Section{Heading: h.heading, Level: h.level, Line: first + h.line}
		s.Raw = rawJoin(lines[h.line:endIdx], endIdx == len(lines))
		s.Text = strings.TrimRight(strings.Join(lines[h.line:endIdx], "\n"), " \t\n")
		// field block: key: value lines up to the first blank line
		nf := 0
		explicit := ""
		explicitLine := 0
		fields := map[string]bool{}
		for nf < len(block) && strings.TrimSpace(block[nf]) != "" {
			m := keyLineRe.FindStringSubmatch(strings.TrimRight(block[nf], " \t\r"))
			if m == nil {
				break
			}
			fl := first + h.line + 1 + nf
			val := strings.TrimSpace(m[2])
			if fields[m[1]] {
				p.add(fl, "dup_field", Error, "section field %q appears twice: the first one counts", m[1])
				nf++
				continue
			}
			fields[m[1]] = true
			switch m[1] {
			case "read_when":
				s.ReadWhen = val
			case "covers":
				s.HasCovers = true
				for _, c := range strings.Split(val, ",") {
					if c = strings.TrimSpace(c); c != "" {
						if leavesRepo(c) {
							p.add(fl, "bad_covers", Error, "covers path %q is outside the repo: use a path relative to the repo root", c)
							continue
						}
						if refusedPath(c) {
							p.add(fl, "bad_covers", Error, "covers path %q is a secrets or environment file", c)
							continue
						}
						s.Covers = append(s.Covers, c)
					}
				}
			case "id":
				explicit, explicitLine = val, fl
			default:
				p.add(fl, "unknown_key", Error, "unknown section field %q: want read_when, covers or id", m[1])
			}
			nf++
		}
		s.Body = trimBlank(strings.Join(block[nf:], "\n"))
		s.Words = len(strings.Fields(s.Body))
		switch {
		case explicit != "":
			s.ID = explicit
			if !idRe.MatchString(explicit) {
				p.add(explicitLine, "bad_id", Error, "section id %q is not an id", explicit)
			}
			if used[explicit] {
				p.add(explicitLine, "dup_id", Error, "section id %q is already used in this file", explicit)
			}
		default:
			base := Slug(s.Heading)
			if base == "" {
				base = "section"
			}
			s.ID = base
			for n := 2; used[s.ID]; n++ {
				s.ID = base + "-" + strconv.Itoa(n)
			}
			if s.ID != base {
				p.add(s.Line, "dup_slug", Warning, "heading %q repeats an earlier slug, so its id is %q: rename the heading or add an id: line", s.Heading, s.ID)
			}
		}
		used[s.ID] = true
		if s.ReadWhen == "" {
			p.add(s.Line, "section_read_when", Error, "section %q has no read_when line", s.Heading)
		}
		if !s.HasCovers {
			p.add(s.Line, "section_covers", Error, "section %q has no covers line (an empty `covers:` is allowed)", s.Heading)
		}
		if s.Words > SectionWordCap {
			p.add(s.Line, "over_cap", Warning, "section %q has %d words, over the %d cap: split it", s.Heading, s.Words, SectionWordCap)
		}
		s.Hash = SectionHash(s)
		p.d.Sections = append(p.d.Sections, s)
	}
}

func trimBlank(s string) string {
	return strings.Trim(s, "\n \t\r")
}

// SectionHash is the sha256 of a section's title, read_when, covers and body, with trailing space removed and runs of blank lines collapsed, so a reflow of whitespace keeps it and a reworded sentence does not.
func SectionHash(s Section) string {
	var b strings.Builder
	b.WriteString(s.Heading + "\n" + s.ReadWhen + "\n" + strings.Join(s.Covers, ",") + "\n")
	blank := true
	for _, l := range strings.Split(s.Body, "\n") {
		l = strings.TrimRight(l, " \t\r")
		if l == "" {
			if !blank {
				b.WriteString("\n")
			}
			blank = true
			continue
		}
		blank = false
		b.WriteString(l + "\n")
	}
	sum := sha256.Sum256([]byte(strings.TrimRight(b.String(), "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Section returns the section with the given id.
func (d *Doc) Section(id string) *Section {
	for i := range d.Sections {
		if d.Sections[i].ID == id {
			return &d.Sections[i]
		}
	}
	return nil
}
