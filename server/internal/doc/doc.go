// Package doc parses the Markdown files under .trail/: front matter, anchors, links and the problems a file can have. It reads text only and never touches the server or a database.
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

// Format is the newest .trail/ format this version reads and writes, the `format:` line of settings.yml. A checkout at a higher format is read for what this version knows, the rest reported as warnings, and is never written.
const Format = 1

// SectionWordCap is the starting cap on a section's words; over it is a warning.
const SectionWordCap = 1200

// EntryKinds are the kinds stored in .trail/entries/. A decision entry is the old database kind, carrying decided_by and decided_at; it is not the owner's-words document under decisions/.
var EntryKinds = []string{"summary", "decision", "procedure", "example", "render", "reference"}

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
	Unchecked  bool // a type or hash this version does not know, from a newer format: shown, never checked
}

// Section is one `##` or `###` part of a plain Markdown file, or the text before the first of them (Level 1).
type Section struct {
	ID      string
	Level   int // 1 for the text before the first heading, 2 for `##`, 3 for `###`
	Heading string
	Line    int    // file line of the heading
	Body    string // text after the heading line, blank lines around it trimmed
	Text    string // the section's own text: heading through the line before the next `##` or `###`, trailing blank lines trimmed
	Full    string // Text, and for a `##` the `###` sections under it when the whole stays within SectionWordCap; else Text
	Cut     int    // `###` sections under a `##` that Full leaves out
	Words   int    // words of Body
}

// Doc is one parsed file. A file that does not parse comes back with Broken set and its raw text in Raw.
type Doc struct {
	Path     string
	ID       string // file stem
	Dir      string // entries, or docs for a plain Markdown file read in place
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

	DistinctReason string         // entry: why a near-duplicate is a different entry
	LinkLine       int            // file line of the links: key, 0 when absent
	KeyLine        map[string]int // file line of each front matter key

	Status    string // plan: live, waiting, finished or replaced
	Lane      string // roadmap: now, next or later
	Rank      int    // roadmap: order inside the lane
	Outcome   string // roadmap
	Why       string // roadmap
	DecidedBy string // decision, and an exported entry
	DecidedAt string // as DecidedBy
	Words     string // decision: the owner's exact text
	Refs      []Ref  // every typed link the file writes
	Steps     []Step // plan: its task lines
	Body      string // entry text after the front matter
	Sections  []Section
	Broken    bool
	Raw       string
	Hash      string // sha256 of the file bytes
}

// HashKinds are the prefixes a committed anchor hash may carry, by anchor type; what each one hashes is in the anchor package, which checks them.
var HashKinds = map[string][]string{"file": {"sha256"}, "range": {"sha256"}, "url": {"sha256"}, "dir": {"tracked", "walk"}}

var (
	idRe       = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)
	headingRe  = regexp.MustCompile(`^ {0,3}(#{1,3})[ \t]+(\S.*?)(?:[ \t]+#+)?[ \t]*$`)
	slugStrip  = regexp.MustCompile(`[^\p{L}\p{N}\p{M}]+`)
	rangeRe    = regexp.MustCompile(`^(.+):(\d+)-(\d+)$`)
	computed   = map[string]bool{"tier": true, "tier_before_stale": true, "updated_at": true, "superseded_by": true, "promoted_by": true, "replaced_by": true}
	linkRels   = map[string]bool{"requires": true, "see_also": true, "supersedes": true, "conflicts_with": true}
	anchorType = map[string]bool{"file": true, "range": true, "dir": true, "commit": true, "url": true, "transcript": true}
	anchorAux  = map[string]bool{"hash": true, "fetched": true, "produced_by": true}
)

// SignID is the id a sign or an entry gets from its title: ASCII lowercase letters and digits joined by single hyphens, at most 60 characters, or fallback when nothing is left. A sign in map.md is known by this id of its bullet.
func SignID(title, fallback string) string {
	s := strings.Trim(signStrip.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if s == "" {
		return fallback
	}
	return s
}

var signStrip = regexp.MustCompile(`[^a-z0-9]+`)

// Slug is the section id a heading gets: lowercase letters and digits of any script joined by single hyphens, at most 80 characters.
func Slug(heading string) string {
	s := strings.Trim(slugStrip.ReplaceAllString(strings.ToLower(heading), "-"), "-")
	if r := []rune(s); len(r) > 80 {
		s = strings.Trim(string(r[:80]), "-")
	}
	return s
}

type parser struct {
	d     *Doc
	ps    []Problem
	newer int // the checkout's format when it is newer than Format, else 0
}

// unknown reports what this version does not know: an error within Format, a warning from a newer format, which may define it.
func (p *parser) unknown(line int, rule, format string, a ...any) {
	if p.newer > 0 {
		p.add(line, rule, Warning, format+" (format %d is newer than this Trails, so it is shown and not used)", append(a, p.newer)...)
		return
	}
	p.add(line, rule, Error, format, a...)
}

func (p *parser) add(line int, rule string, sev Severity, format string, a ...any) {
	if line < 1 {
		line = 1
	}
	p.ps = append(p.ps, Problem{Path: p.d.Path, Line: line, Rule: rule, Severity: sev, Msg: fmt.Sprintf(format, a...)})
}

// Parse reads one file. path is the repo-relative path, such as .trail/entries/invoicing.md; its parent directory names the kind directory and its stem the id.
// It never fails: whatever cannot be read becomes a Problem, and a file with no usable front matter comes back Broken.
func Parse(path_ string, src []byte) (*Doc, []Problem) {
	return ParseAt(path_, src, Format)
}

// ParseAt reads one file of a checkout at the given format. Above Format, what this version does not know (a key, a kind, an anchor type, a link relation) is a warning and the rest is read as usual; an anchor of an unknown type is kept with Unchecked set.
func ParseAt(path_ string, src []byte, format int) (*Doc, []Problem) {
	stem := strings.TrimSuffix(path.Base(path_), ".md")
	d := &Doc{Path: path_, ID: stem, Dir: path.Base(path.Dir(path_)), Raw: string(src)}
	sum := sha256.Sum256(src)
	d.Hash = "sha256:" + hex.EncodeToString(sum[:])
	p := &parser{d: d}
	if format > Format {
		p.newer = format
	}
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
	d.Body = strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	p.privateLinks(lines[end+1:], end+2)
	if _, typed := kindKeys[d.Dir]; typed {
		if d.Dir == "plans" {
			p.steps(lines[end+1:], end+2)
		}
		if sp, ps := Split(path_, src); sp != nil {
			d.Sections = sp.Sections
			p.ps = append(p.ps, ps...)
		}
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
	allowed := map[string]bool{"kind": true, "title": true, "read_when": true, "created": true}
	d.KeyLine = map[string]int{}
	if d.Dir == "entries" {
		for _, k := range []string{"sign", "tags", "aliases", "anchors", "links", "dormant", "decided_by", "decided_at", "distinct_reason"} {
			allowed[k] = true
		}
	}
	for _, k := range kindKeys[d.Dir] {
		allowed[k] = true
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if seen[k.Value] {
			p.add(ln(k), "yaml", Error, "key %q appears twice", k.Value)
			continue
		}
		seen[k.Value] = true
		d.KeyLine[k.Value] = ln(k)
		switch {
		case computed[k.Value]:
			p.unknown(ln(k), "computed_key", "%q is computed by Trails and cannot be written in a file: delete the line", k.Value)
			continue
		case !allowed[k.Value]:
			p.unknown(ln(k), "unknown_key", "unknown front matter key %q for a file in %s/", k.Value, d.Dir)
			continue
		}
		if _, typed := kindKeys[d.Dir]; typed && (p.kindKey(k, v) || p.refKey(k, v)) {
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
			if !validCreated(d.Created) {
				p.add(ln(v), "bad_value", Error, "created must be a date like 2026-12-15 or a UTC timestamp like 2026-12-15T09:30:00Z")
			}
		case "tags":
			d.Tags = p.strList(v, "tags")
		case "aliases":
			d.Aliases = p.strList(v, "aliases")
		case "decided_by":
			d.DecidedBy = p.str(v, "decided_by")
		case "decided_at":
			d.DecidedAt = p.str(v, "decided_at")
		case "distinct_reason":
			d.DistinctReason = p.str(v, "distinct_reason")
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
	required := []string{"kind", "sign", "title", "read_when"}
	if r, ok := kindRequired[d.Dir]; ok {
		required = r
	}
	for _, k := range required {
		if !seen[k] {
			p.add(1, "missing_key", Error, "front matter lacks %q", k)
		}
	}
	if d.Dir == "entries" && d.Kind == "decision" {
		for _, k := range []string{"decided_by", "decided_at"} {
			if !seen[k] {
				p.add(1, "missing_key", Error, "a decision entry lacks %q", k)
			}
		}
	}
	if seen["kind"] {
		p.checkKind(m)
	}
}

// validCreated accepts a date, or the UTC timestamp an exported entry keeps so its order survives.
func validCreated(s string) bool {
	if _, err := parseDate(s); err == nil {
		return true
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && strings.HasSuffix(s, "Z")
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
	if want, ok := dirKinds[d.Dir]; ok {
		if d.Kind != want {
			p.add(line, "bad_kind", Error, "kind %q does not belong in %s/: files there are kind %s", d.Kind, d.Dir, want)
		}
		return
	}
	if d.Dir == "entries" {
		for _, k := range EntryKinds {
			if d.Kind == k {
				return
			}
		}
		p.unknown(line, "bad_kind", "kind %q is not an entry kind: want one of %s", d.Kind, strings.Join(EntryKinds, ", "))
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
			case p.newer > 0 && a.Type == "" && v.Kind == yaml.ScalarNode:
				a.Type, a.Value, a.Unchecked = k.Value, strings.TrimSpace(v.Value), true
			default:
				p.unknown(ln(k), "bad_anchor", "unknown anchor key %q", k.Value)
				ok = ok && p.newer > 0
			}
		}
		if a.Type == "" && a.ProducedBy != nil && ok {
			if a.ProducedBy["cmd"] == "" || a.ProducedBy["head"] == "" {
				p.add(ln(it), "bad_anchor", Error, "produced_by needs a cmd and a head, such as {cmd: make docs, head: <sha>}")
				continue
			}
			a.Type, a.Value, a.Hash = "produced_by", a.ProducedBy["cmd"], a.ProducedBy["head"]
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
		if a.Unchecked {
			p.add(ln(it), "unchecked_anchor", Warning, "anchor type %q is from format %d, newer than this Trails: it is shown and never checked", a.Type, p.newer)
			p.d.Anchors = append(p.d.Anchors, a)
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
		if kinds, hashed := HashKinds[a.Type]; hashed && a.Hash != "" {
			kind, _, typed := strings.Cut(a.Hash, ":")
			if !typed || !oneOf(kind, kinds) {
				if p.newer > 0 && typed {
					a.Unchecked = true
					p.add(ln(it), "unchecked_anchor", Warning, "hash kind %q is from format %d, newer than this Trails: the anchor is shown and never checked", kind, p.newer)
					p.d.Anchors = append(p.d.Anchors, a)
					continue
				}
				p.add(ln(it), "bad_anchor", Error, "hash %q does not say what it is: a %s anchor's hash starts with %s:", a.Hash, a.Type, strings.Join(kinds, ": or "))
				continue
			}
		}
		p.d.Anchors = append(p.d.Anchors, a)
	}
}

// RepoPathProblem says why p cannot name a place inside the checkout (absolute, climbing out, a backslash, or a secrets file), or returns "".
func RepoPathProblem(p string) string {
	switch {
	case leavesRepo(p):
		return "is outside the repo: use a path relative to the repo root"
	case refusedPath(p):
		return "is a secrets or environment file"
	}
	return ""
}

// leavesRepo reports a path that is absolute or climbs out of the checkout once cleaned. A backslash or a drive letter is refused too, so the same file cannot mean two things on two systems.
func leavesRepo(p string) bool {
	if strings.ContainsAny(p, "\\") || (len(p) > 2 && p[1] == ':' && p[2] == '/') {
		return true
	}
	c := path.Clean(p)
	return strings.HasPrefix(c, "/") || c == ".." || strings.HasPrefix(c, "../")
}

// refusedPath reports a path the plan keeps out of anchors and covers: .env files and .secrets/, except the three env templates as file names.
func refusedPath(p string) bool {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		if seg == ".secrets" {
			return true
		}
		low := strings.ToLower(seg)
		if low != ".env" && !strings.HasPrefix(low, ".env.") {
			continue
		}
		if i == len(segs)-1 && envTemplates[seg] {
			continue
		}
		return true
	}
	return false
}

var envTemplates = map[string]bool{".env.example": true, ".env.sample": true, ".env.template": true}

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
			p.unknown(ln(k), "unknown_key", "unknown link relation %q: want requires, see_also, supersedes or conflicts_with", k.Value)
			continue
		}
		for _, id := range p.strList(v, "links."+k.Value) {
			if strings.HasPrefix(id, PrivatePrefix) {
				p.add(ln(v), "bad_link", Error, "%s", privateWhy(id))
				continue
			}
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

// Heading is a `#`, `##` or `###` heading outside code fences and HTML comments.
type Heading struct {
	Index int // index in the scanned lines
	Level int // 1, 2 or 3
	Text  string
}

// ScanHeadings finds the `#`, `##` and `###` headings of a text, up to three spaces of indent allowed, skipping code fences and multi-line HTML comments by the CommonMark rules. fenceAt and commentAt are the indexes of a fence or comment that is never closed, or -1.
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
		if !strings.HasPrefix(strings.TrimLeft(l, " "), "#") {
			continue
		}
		if m := headingRe.FindStringSubmatch(l); m != nil {
			heads = append(heads, Heading{i, len(m[1]), m[2]})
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

// Section returns the section with the given id, or the one whose heading slugs to it.
func (d *Doc) Section(id string) *Section {
	for i := range d.Sections {
		if d.Sections[i].ID == id {
			return &d.Sections[i]
		}
	}
	if slug := Slug(id); slug != "" && slug != id {
		return d.Section(slug)
	}
	return nil
}

// privateLinks reports a Markdown link in the body whose target is a private note, outside code fences: the same reason as a link key, so `trails check` says it on every machine, with or without the private folder.
func (p *parser) privateLinks(body []string, first int) {
	var open byte
	openLen := 0
	for i, l := range body {
		if ch, n, rest, ok := fence(l); ok {
			switch {
			case open == 0:
				open, openLen = ch, n
			case ch == open && n >= openLen && rest == "":
				open = 0
			}
			continue
		}
		if open != 0 {
			continue
		}
		if at := strings.Index(l, "]("+PrivatePrefix); at >= 0 {
			target := l[at+2:]
			if end := strings.IndexAny(target, ") \t"); end >= 0 {
				target = target[:end]
			}
			p.add(first+i, "private_link", Error, "%s", privateWhy(target))
		}
	}
}
