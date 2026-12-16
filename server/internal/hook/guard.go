package hook

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// The guard keeps an agent's hands off the two places Trails reads trust from: `.trail/confirm/` and `.trail/exports.jsonl`. A line in either makes a document count as confirmed, there is no key and no check of who wrote it, so the diff of those files is the only control, and an agent that appends a line there has confirmed its own work. The guard refuses an edit, a write or a Bash command that changes them and says what to do instead. It reads nothing but the payload and the paths it names, keeps no state and never counts: a refusal is as hard the tenth time as the first.
//
// A shell command is not a language the guard can run, so it is a net with holes, and the holes are written down (adapters.md, the hooks README, TestGuardKnownHoles). What it does: it splits the command into simple commands the way a shell would (lists, pipes, subshells, command substitutions, `bash -c`, `eval`, here-documents), follows `cd`, simple variables and `for` loops, expands braces and globs against the real folder, and compares every path it can name, lexically and after resolving symlinks, with the two protected places. A command that names one is refused unless it is a known reader (`cat`, `grep`, `ls`, `git add`, `git commit`, `trails`, ...): the list of readers is short and every other command is taken to write.

const (
	maxGuardWork  = 40000 // simple commands looked at in one payload
	maxGuardDepth = 8     // nested substitutions and shells
	maxCandidates = 64    // values one word may have after braces, loops and globs
)

// shape says whether p (a slash path, any case) is inside .trail/confirm or is .trail/exports.jsonl, and whether it is a .trail folder itself, which holds both.
func shape(p string) (inside, trail bool) {
	segs := strings.Split(strings.ToLower(path.Clean(p)), "/")
	for i, s := range segs {
		if s != ".trail" {
			continue
		}
		rest := segs[i+1:]
		switch {
		case len(rest) == 0:
			trail = true
		case rest[0] == "confirm", rest[0] == "exports.jsonl" && len(rest) == 1:
			inside = true
		}
	}
	return
}

// named says whether text spells one of the two places, wherever it stands: in a path, a script, a here-document.
func named(text string) bool {
	l := strings.ToLower(text)
	return strings.Contains(l, ".trail/confirm") || strings.Contains(l, ".trail/exports.jsonl")
}

// realPath is p with every symlink on it resolved, as far as the path exists: the part that does not exist yet is appended as it is, and a link that points nowhere is followed to where a write would create the file.
func realPath(p string, depth int) string {
	p = path.Clean(p)
	cur, rest := p, ""
	for i := 0; i < 64 && depth < 16; i++ {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return path.Join(r, rest)
		}
		if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if t, err := os.Readlink(cur); err == nil {
				if !path.IsAbs(t) {
					t = path.Join(path.Dir(cur), t)
				}
				return realPath(path.Join(t, rest), depth+1)
			}
		}
		if cur == "/" || cur == "." {
			break
		}
		rest = path.Join(path.Base(cur), rest)
		cur = path.Dir(cur)
	}
	return p
}

type gword struct {
	s      string // the value with quotes removed, braces as \x01 \x02 \x03; \x00 stands for a part the guard cannot know
	pat    string // the same with every quoted wildcard escaped, for the glob
	glob   bool   // an unquoted * ? [ and nothing unknown
	quoted bool   // some part was quoted: a here-document delimiter then expands nothing
}

type gassign struct {
	name string
	val  gword
}

type gcmd struct {
	words   []gword
	redirs  []gword // targets of > >> >| &> <>
	bodies  []string
	assigns []gassign
}

type gstate struct {
	cwd   string            // absolute; "\x00..." when a cd went somewhere the guard cannot place, followed by whatever of the path it could read
	vars  map[string]string // values; \x00 marks an unknown part; \x04name\x04 stands for a for-loop's list
	loops map[string][]string
	stack []string
}

func (s *gstate) clone() *gstate {
	c := &gstate{cwd: s.cwd, vars: map[string]string{}, loops: map[string][]string{}, stack: append([]string(nil), s.stack...)}
	for k, v := range s.vars {
		c.vars[k] = v
	}
	for k, v := range s.loops {
		c.loops[k] = v
	}
	return c
}

type gHit struct{ what string }

type guard struct {
	root string
	home string
	hits []gHit
	seen map[string]bool
	work int

	bodies []string // here-documents of the command being looked at
}

func (g *guard) add(what string) {
	what = strings.ReplaceAll(what, "\x00", "...")
	if g.root != "" {
		if rel, err := filepath.Rel(g.root, what); err == nil && !strings.HasPrefix(rel, "..") && path.IsAbs(what) {
			what = rel
		}
	}
	if !g.seen[what] {
		g.seen[what] = true
		g.hits = append(g.hits, gHit{what})
	}
}

// ---- the lexer: one word at a time ----

type parser struct {
	g        *guard
	src      string
	i        int
	st       *gstate
	depth    int
	frames   []*gstate // states to come back to at a ")"
	skip     int       // "(" of a function definition, whose ")" closes nothing
	cur      *gcmd
	pipe     []*gcmd
	queue    [][]*gcmd
	heredocs []heredoc
}

type heredoc struct {
	c      *gcmd
	delim  string
	strip  bool
	quoted bool
}

// script looks at every command in src. st is changed by the commands that change it (cd, assignments); a caller that must not see that passes a clone.
func (g *guard) script(src string, st *gstate, depth int) {
	if depth > maxGuardDepth {
		return
	}
	p := &parser{g: g, src: src, st: st, depth: depth}
	p.run()
}

func (p *parser) run() {
	for p.i < len(p.src) && p.g.work < maxGuardWork {
		c := p.src[p.i]
		switch c {
		case ' ', '\t', '\r':
			p.i++
		case '\n':
			p.i++
			p.endLine()
		case '#':
			for p.i < len(p.src) && p.src[p.i] != '\n' {
				p.i++
			}
		case ';':
			p.i++
			if p.i < len(p.src) && (p.src[p.i] == ';' || p.src[p.i] == '&') {
				p.i++
			}
			p.endList()
		case '&':
			p.i++
			switch {
			case p.i < len(p.src) && p.src[p.i] == '&':
				p.i++
				p.endList()
			case p.i < len(p.src) && p.src[p.i] == '>':
				p.i++
				if p.i < len(p.src) && p.src[p.i] == '>' {
					p.i++
				}
				p.target()
			default:
				p.endList()
			}
		case '|':
			p.i++
			if p.i < len(p.src) && p.src[p.i] == '|' {
				p.i++
				p.endList()
			} else {
				if p.i < len(p.src) && p.src[p.i] == '&' {
					p.i++
				}
				p.endStage()
			}
		case '(':
			p.i++
			if p.cur != nil && len(p.cur.words) > 0 { // f() { ...; }
				p.skip++
				continue
			}
			p.endList()
			p.frames = append(p.frames, p.st.clone())
		case ')':
			p.i++
			if p.skip > 0 {
				p.skip--
				continue
			}
			p.endList()
			if n := len(p.frames); n > 0 {
				p.st.cwd, p.st.vars, p.st.loops, p.st.stack = p.frames[n-1].cwd, p.frames[n-1].vars, p.frames[n-1].loops, p.frames[n-1].stack
				p.frames = p.frames[:n-1]
			}
		case '<', '>':
			p.redirect()
		default:
			w := p.word()
			p.addWord(w)
		}
	}
	p.endLine()
}

func (p *parser) command() *gcmd {
	if p.cur == nil {
		p.cur = &gcmd{}
	}
	return p.cur
}

func (p *parser) addWord(w gword) {
	if w.s == "" && !w.quoted {
		return
	}
	// a file descriptor in front of a redirect: 2>x, 3>>x
	if p.i < len(p.src) && (p.src[p.i] == '>' || p.src[p.i] == '<') && w.s != "" && strings.Trim(w.s, "0123456789") == "" {
		return
	}
	c := p.command()
	if len(c.words) == 0 {
		if w.s == "\x01" || w.s == "\x03" { // { and } as keywords
			return
		}
		if k := strings.IndexByte(w.s, '='); k > 0 && validName(w.s[:k]) && !strings.ContainsAny(w.s[:k], "\x00\x01\x02\x03") {
			c.assigns = append(c.assigns, gassign{w.s[:k], gword{s: w.s[k+1:], pat: w.pat[min(k+1, len(w.pat)):]}})
			return
		}
	}
	c.words = append(c.words, w)
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func (p *parser) endStage() {
	if p.cur != nil {
		p.pipe = append(p.pipe, p.cur)
		p.cur = nil
	}
}

func (p *parser) endList() {
	p.endStage()
	if len(p.pipe) == 0 {
		return
	}
	if len(p.heredocs) > 0 {
		p.queue = append(p.queue, p.pipe)
	} else {
		p.g.pipeline(p.pipe, p.st)
	}
	p.pipe = nil
}

// endLine ends the list and reads the here-document bodies that begin on the next line.
func (p *parser) endLine() {
	p.endList()
	for _, h := range p.heredocs {
		var body strings.Builder
		for p.i < len(p.src) {
			j := strings.IndexByte(p.src[p.i:], '\n')
			line := p.src[p.i:]
			if j >= 0 {
				line = p.src[p.i : p.i+j]
				p.i += j + 1
			} else {
				p.i = len(p.src)
			}
			cmp := line
			if h.strip {
				cmp = strings.TrimLeft(line, "\t")
			}
			if cmp == h.delim {
				break
			}
			body.WriteString(line + "\n")
		}
		h.c.bodies = append(h.c.bodies, body.String())
		if !h.quoted {
			p.g.script(substitutions(body.String()), p.st.clone(), p.depth+1)
		}
	}
	p.heredocs = nil
	for _, q := range p.queue {
		p.g.pipeline(q, p.st)
	}
	p.queue = nil
}

// substitutions keeps only the $( ) and backtick parts of a here-document, which run when it is not quoted.
func substitutions(body string) string {
	var out strings.Builder
	for i := 0; i < len(body); i++ {
		switch {
		case strings.HasPrefix(body[i:], "$(") && !strings.HasPrefix(body[i:], "$(("):
			e := matchParen(body, i+2)
			out.WriteString(body[i+2:e] + "\n")
			i = e
		case body[i] == '`':
			e := strings.IndexByte(body[i+1:], '`')
			if e < 0 {
				return out.String()
			}
			out.WriteString(body[i+1:i+1+e] + "\n")
			i += e + 1
		}
	}
	return out.String()
}

// nextWord reads the word after a redirect operator, or an empty word when an operator comes first.
func (p *parser) nextWord() gword {
	for p.i < len(p.src) && (p.src[p.i] == ' ' || p.src[p.i] == '\t') {
		p.i++
	}
	if p.i >= len(p.src) || strings.IndexByte("\n;&|()<>", p.src[p.i]) >= 0 {
		return gword{}
	}
	return p.word()
}

// target reads the word after a write redirect and keeps it.
func (p *parser) target() {
	if w := p.nextWord(); w.s != "" {
		c := p.command()
		c.redirs = append(c.redirs, w)
	}
}

func (p *parser) redirect() {
	c := p.src[p.i]
	rest := p.src[p.i:]
	switch {
	case strings.HasPrefix(rest, "<(") || strings.HasPrefix(rest, ">("):
		e := matchParen(p.src, p.i+2)
		p.g.script(p.src[p.i+2:e], p.st.clone(), p.depth+1)
		p.i = min(e+1, len(p.src))
		p.addWord(gword{s: "\x00", pat: "\x00"})
	case strings.HasPrefix(rest, "<<<"):
		p.i += 3
		p.nextWord()
	case strings.HasPrefix(rest, "<<"):
		p.i += 2
		strip := p.i < len(p.src) && p.src[p.i] == '-'
		if strip {
			p.i++
		}
		w := p.nextWord()
		p.heredocs = append(p.heredocs, heredoc{p.command(), w.s, strip, w.quoted})
	case strings.HasPrefix(rest, "<>"):
		p.i += 2
		p.target()
	case strings.HasPrefix(rest, "<&"):
		p.i += 2
		p.nextWord()
	case c == '<':
		p.i++
		p.nextWord()
	case strings.HasPrefix(rest, ">&"):
		p.i += 2
		w := p.nextWord()
		if strings.Trim(w.s, "0123456789-") != "" && w.s != "" { // >& file writes both streams to file
			cmd := p.command()
			cmd.redirs = append(cmd.redirs, w)
		}
	default:
		p.i++
		if p.i < len(p.src) && (p.src[p.i] == '>' || p.src[p.i] == '|') {
			p.i++
		}
		p.target()
	}
}

// matchParen returns the index of the ")" that closes the "(" just before from; len(src) when there is none.
func matchParen(src string, from int) int {
	depth := 1
	for i := from; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case '\'':
			if j := strings.IndexByte(src[i+1:], '\''); j >= 0 {
				i += j + 1
			} else {
				return len(src)
			}
		case '"':
			for i++; i < len(src) && src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(src)
}

type wb struct {
	s, pat []byte
	glob   bool
	unk    bool
	quoted bool
	tilde  bool
}

func (b *wb) add(c byte, quoted bool) {
	b.s = append(b.s, c)
	if quoted && strings.IndexByte(`*?[\`, c) >= 0 {
		b.pat = append(b.pat, '\\')
	}
	b.pat = append(b.pat, c)
	if !quoted && strings.IndexByte("*?[", c) >= 0 {
		b.glob = true
	}
}

func (b *wb) addString(s string) {
	for i := 0; i < len(s); i++ {
		b.add(s[i], true)
	}
}

func (b *wb) unknown() {
	b.s = append(b.s, 0)
	b.pat = append(b.pat, 0)
	b.unk = true
}

func (p *parser) lookup(name string) (string, bool) {
	if v, ok := p.st.vars[name]; ok {
		return v, true
	}
	if _, ok := p.st.loops[name]; ok {
		return "\x04" + name + "\x04", true
	}
	switch name {
	case "PWD":
		if p.st.cwd != "" {
			return p.st.cwd, true
		}
	case "HOME":
		if p.g.home != "" {
			return p.g.home, true
		}
	case "CLAUDE_PROJECT_DIR":
		if p.g.root != "" {
			return p.g.root, true
		}
	}
	return "", false
}

func (p *parser) word() gword {
	var b wb
	start := p.i
	for p.i < len(p.src) {
		c := p.src[p.i]
		if strings.IndexByte(" \t\r\n;&|()<>", c) >= 0 {
			break
		}
		switch c {
		case '\'':
			b.quoted = true
			j := strings.IndexByte(p.src[p.i+1:], '\'')
			if j < 0 {
				b.addString(p.src[p.i+1:])
				p.i = len(p.src)
			} else {
				b.addString(p.src[p.i+1 : p.i+1+j])
				p.i += j + 2
			}
		case '"':
			b.quoted = true
			p.i++
			for p.i < len(p.src) && p.src[p.i] != '"' {
				switch d := p.src[p.i]; d {
				case '\\':
					if p.i+1 < len(p.src) && strings.IndexByte("$`\"\\\n", p.src[p.i+1]) >= 0 {
						p.i++
						if p.src[p.i] != '\n' {
							b.add(p.src[p.i], true)
						}
					} else {
						b.add('\\', true)
					}
					p.i++
				case '$':
					p.dollar(&b, true)
				case '`':
					p.backtick(&b)
				default:
					b.add(d, true)
					p.i++
				}
			}
			p.i++
		case '\\':
			b.quoted = true
			if p.i+1 >= len(p.src) {
				p.i++
			} else {
				if p.src[p.i+1] != '\n' {
					b.add(p.src[p.i+1], true)
				}
				p.i += 2
			}
		case '$':
			p.dollar(&b, false)
		case '`':
			p.backtick(&b)
		case '{':
			b.s, b.pat = append(b.s, 1), append(b.pat, 1)
			p.i++
		case ',':
			b.s, b.pat = append(b.s, 2), append(b.pat, 2)
			p.i++
		case '}':
			b.s, b.pat = append(b.s, 3), append(b.pat, 3)
			p.i++
		case '~':
			if p.i == start {
				b.tilde = true
			}
			b.add(c, true)
			p.i++
		default:
			b.add(c, false)
			p.i++
		}
	}
	w := gword{s: string(b.s), pat: string(b.pat), glob: b.glob && !b.unk, quoted: b.quoted}
	if b.tilde && p.g.home != "" && (w.s == "~" || strings.HasPrefix(w.s, "~/")) {
		w.s = p.g.home + w.s[1:]
		w.pat = p.g.home + w.pat[1:]
	}
	return w
}

// dollar reads an expansion that starts at src[i] == '$'.
func (p *parser) dollar(b *wb, inDouble bool) {
	src := p.src
	p.i++
	if p.i >= len(src) {
		b.add('$', true)
		return
	}
	switch c := src[p.i]; {
	case c == '(':
		if strings.HasPrefix(src[p.i:], "((") { // arithmetic
			e := matchParen(src, p.i+1)
			p.i = min(e+1, len(src))
			b.unknown()
			return
		}
		e := matchParen(src, p.i+1)
		p.g.script(src[p.i+1:e], p.st.clone(), p.depth+1)
		p.i = min(e+1, len(src))
		b.unknown()
	case c == '{':
		depth, j := 1, p.i+1
		for ; j < len(src) && depth > 0; j++ {
			switch src[j] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		name := src[p.i+1 : max(p.i+1, j-1)]
		p.i = j
		if v, ok := p.lookup(name); ok && validName(name) {
			b.addString(v)
		} else {
			b.unknown()
		}
	case c == '\'' && !inDouble:
		p.i++
		j := p.i
		for j < len(src) && src[j] != '\'' {
			if src[j] == '\\' {
				j++
			}
			j++
		}
		b.quoted = true
		b.addString(src[p.i:min(j, len(src))])
		p.i = min(j+1, len(src))
	case c == '"' && !inDouble:
		// $"..." is "..."; leave the quote to the caller
	case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		j := p.i
		for j < len(src) && (src[j] == '_' || src[j] >= 'a' && src[j] <= 'z' || src[j] >= 'A' && src[j] <= 'Z' || src[j] >= '0' && src[j] <= '9') {
			j++
		}
		name := src[p.i:j]
		p.i = j
		if v, ok := p.lookup(name); ok {
			b.addString(v)
		} else {
			b.unknown()
		}
	case strings.IndexByte("0123456789@*?!#$-", c) >= 0:
		p.i++
		b.unknown()
	default:
		b.add('$', true)
	}
}

func (p *parser) backtick(b *wb) {
	src := p.src
	j := p.i + 1
	var inner strings.Builder
	for j < len(src) && src[j] != '`' {
		if src[j] == '\\' && j+1 < len(src) && strings.IndexByte("`\\$", src[j+1]) >= 0 {
			j++
		}
		inner.WriteByte(src[j])
		j++
	}
	p.i = min(j+1, len(src))
	p.g.script(inner.String(), p.st.clone(), p.depth+1)
	b.unknown()
}

// ---- values of words ----

// braces expands {a,b} written without quotes. Sentinels that do not form a pair come back as the characters they were.
func braces(s string) []string {
	out := []string{s}
	for round := 0; round < 4; round++ {
		var next []string
		changed := false
		for _, w := range out {
			open := strings.IndexByte(w, 1)
			if open < 0 {
				next = append(next, w)
				continue
			}
			depth, end, commas := 0, -1, []int{}
			for i := open; i < len(w) && end < 0; i++ {
				switch w[i] {
				case 1:
					depth++
				case 2:
					if depth == 1 {
						commas = append(commas, i)
					}
				case 3:
					if depth--; depth == 0 {
						end = i
					}
				}
			}
			if end < 0 || len(commas) == 0 {
				next = append(next, w[:open]+"{"+w[open+1:]) // not a list: a literal brace, look for the next
				changed = true
				continue
			}
			bounds := append(append([]int{open}, commas...), end)
			for k := 0; k+1 < len(bounds) && len(next) < maxCandidates; k++ {
				next = append(next, w[:open]+w[bounds[k]+1:bounds[k+1]]+w[end+1:])
			}
			changed = true
		}
		out = next
		if !changed {
			break
		}
	}
	for i, w := range out {
		out[i] = strings.NewReplacer("\x01", "{", "\x02", ",", "\x03", "}").Replace(w)
	}
	return out
}

func unescape(pat string) string {
	var b strings.Builder
	for i := 0; i < len(pat); i++ {
		if pat[i] == '\\' && i+1 < len(pat) {
			i++
		}
		b.WriteByte(pat[i])
	}
	return b.String()
}

// values is every string a word may stand for: loop variables are replaced by each of their values, braces are expanded and a glob is replaced by what it matches in the folder the command runs in (itself when it matches nothing, as a shell does).
func (g *guard) values(w gword, st *gstate) []string {
	pats := []string{w.pat}
	for name, vals := range st.loops {
		mark := "\x04" + name + "\x04"
		var next []string
		for _, p := range pats {
			if !strings.Contains(p, mark) {
				next = append(next, p)
				continue
			}
			for _, v := range vals {
				if len(next) < maxCandidates {
					next = append(next, strings.ReplaceAll(p, mark, v))
				}
			}
		}
		pats = next
	}
	var out []string
	for _, p := range pats {
		for _, q := range braces(p) {
			if len(out) >= 4*maxCandidates {
				return out
			}
			if w.glob && !strings.ContainsAny(q, "\x00\x04") && st.cwd != "" && !strings.Contains(st.cwd, "\x00") {
				pat := q
				if !path.IsAbs(pat) {
					pat = path.Join(st.cwd, pat)
				}
				if ms, err := filepath.Glob(pat); err == nil && len(ms) > 0 {
					if len(ms) > 200 {
						ms = ms[:200]
					}
					out = append(out, ms...)
					continue
				}
			}
			out = append(out, unescape(q))
		}
	}
	return out
}

// onPath says whether c, a value of a word, is one of the protected places (or, with trail, the .trail folder that holds them) as the folder st.cwd sees it.
func (g *guard) onPath(c string, st *gstate, trail bool) (string, bool) {
	if c == "" {
		return "", false
	}
	if strings.ContainsAny(c, "\x00\x04") {
		if named(c) {
			return c, true
		}
		return "", false
	}
	abs := c
	if !path.IsAbs(c) {
		if strings.Contains(st.cwd, "\x00") || st.cwd == "" {
			full := st.cwd + "/" + c
			if named(full) {
				return full, true
			}
			return "", false
		}
		abs = path.Join(st.cwd, c)
	}
	abs = path.Clean(abs)
	for _, p := range []string{abs, realPath(abs, 0)} {
		if in, tr := shape(p); in || trail && tr {
			return abs, true
		}
	}
	return "", false
}

// touches says whether any value of w is a protected place; trail also counts the .trail folder itself.
func (g *guard) touches(w gword, st *gstate, trail bool) {
	for _, c := range g.values(w, st) {
		if p, ok := g.onPath(c, st, trail); ok {
			g.add(p)
			continue
		}
		if k := strings.IndexByte(c, '='); k > 0 { // of=FILE, --output=FILE
			if p, ok := g.onPath(c[k+1:], st, trail); ok {
				g.add(p)
			}
		}
	}
}

// mentions: a word that names a protected place by its text, whether it is a path or a program.
func (g *guard) mentions(w gword, st *gstate) {
	for _, c := range g.values(w, st) {
		if named(c) {
			if len(c) <= 80 && !strings.ContainsAny(c, "\n") {
				g.add(c)
			} else {
				g.add(namedWhat(c) + " (named in the text)")
			}
		}
	}
}

// namedWhat is the protected place that text spells.
func namedWhat(text string) string {
	if strings.Contains(strings.ToLower(text), ".trail/exports.jsonl") {
		return ".trail/exports.jsonl"
	}
	return ".trail/confirm"
}

// ---- commands ----

func (g *guard) pipeline(stages []*gcmd, st *gstate) {
	var before []string // the words of the stages before, for xargs
	for _, c := range stages {
		s := st
		if len(stages) > 1 { // each stage of a pipe runs in a subshell
			s = st.clone()
		}
		g.command(c, s, before)
		for _, w := range c.words {
			before = append(before, w.s)
		}
	}
}

var wrappers = map[string]map[string]bool{
	"sudo": {"-u": true, "-g": true, "-C": true, "-D": true, "-h": true, "-p": true, "-r": true, "-t": true, "-U": true, "-T": true},
	"doas": {"-u": true, "-C": true}, "nice": {"-n": true}, "ionice": {"-c": true, "-n": true, "-p": true},
	"nohup": {}, "setsid": {}, "builtin": {}, "command": {}, "exec": {"-a": true}, "time": {"-f": true, "-o": true},
	"env": {"-u": true, "-C": true, "-S": true}, "timeout": {"-s": true, "-k": true}, "stdbuf": {"-i": true, "-o": true, "-e": true},
}

var keywords = map[string]bool{"if": true, "then": true, "else": true, "elif": true, "while": true, "until": true, "do": true, "time": true, "!": true}

var readers = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`cat tac nl less more bat batcat head tail grep egrep fgrep rg ag ack ls ll la tree stat file wc du df diff diff3 cmp sha1sum sha224sum sha256sum sha384sum sha512sum md5sum b2sum cksum sum xxd od hexdump strings jq column cut paste comm join tr rev fold expand unexpand fmt pr uniq realpath readlink basename dirname test [ [[ echo printf true false : pwd type which whereis date id whoami uname printenv sleep exit return break continue wait set shift trap alias ulimit umask hash jobs fg bg history trails`) {
		readers[n] = true
	}
}

// guardOpts are the options of each command that take the next word.
var guardOpts = map[string]map[string]bool{
	"cp":      {"-t": true, "-S": true, "--target-directory": true, "--suffix": true},
	"mv":      {"-t": true, "-S": true, "--target-directory": true, "--suffix": true},
	"ln":      {"-t": true, "-S": true, "--target-directory": true, "--suffix": true},
	"install": {"-t": true, "-m": true, "-o": true, "-g": true, "-S": true, "--target-directory": true, "--mode": true, "--owner": true, "--group": true, "--suffix": true},
	"rsync":   {"-e": true, "--rsh": true, "--exclude": true, "--include": true, "--filter": true, "-f": true, "--exclude-from": true, "--include-from": true, "--files-from": true, "--log-file": true, "--port": true, "--bwlimit": true, "--chmod": true, "--chown": true, "--temp-dir": true, "-T": true, "--partial-dir": true, "--link-dest": true, "--compare-dest": true, "--copy-dest": true, "--backup-dir": true, "--suffix": true, "-M": true},
	"xargs":   {"-I": true, "-L": true, "-l": true, "-n": true, "-P": true, "-s": true, "-d": true, "-E": true, "-a": true, "--max-args": true, "--max-procs": true, "--delimiter": true, "--arg-file": true, "--max-lines": true, "--max-chars": true},
	"sed":     {"-e": true, "-f": true, "-l": true, "--expression": true, "--file": true, "--line-length": true},
	"awk":     {"-F": true, "-v": true, "-f": true, "-i": true, "-e": true, "--file": true, "--assign": true, "--source": true, "--include": true},
	"sort":    {"-o": true, "-k": true, "-t": true, "-T": true, "-S": true, "--output": true, "--key": true, "--field-separator": true},
}

// operands splits args into the words that are not options of cmd, and the options themselves. After "--" every word is an operand.
func operands(cmd string, args []gword) (ops []gword, opts []gword) {
	vals := guardOpts[cmd]
	dd := false
	for i := 0; i < len(args); i++ {
		t := args[i].s
		if dd || t == "" || t[0] != '-' || t == "-" {
			ops = append(ops, args[i])
			continue
		}
		if t == "--" {
			dd = true
			continue
		}
		opts = append(opts, args[i])
		if vals[t] && i+1 < len(args) {
			i++
			opts = append(opts, args[i])
		}
	}
	return
}

func hasFlag(opts []gword, short byte, long ...string) bool {
	for _, o := range opts {
		t := o.s
		if strings.HasPrefix(t, "--") {
			for _, l := range long {
				if t == l || strings.HasPrefix(t, l+"=") {
					return true
				}
			}
		} else if len(t) > 1 && t[0] == '-' && strings.IndexByte(t[1:], short) >= 0 {
			return true
		}
	}
	return false
}

func (g *guard) command(c *gcmd, st *gstate, before []string) {
	g.work++
	for _, r := range c.redirs {
		g.touches(r, st, false)
	}
	words := c.words
	// keywords of compound commands stand in front of the real command
	for len(words) > 0 && !words[0].quoted && keywords[words[0].s] {
		words = words[1:]
	}
	if len(words) == 0 {
		g.assign(c.assigns, st)
		return
	}
	switch words[0].s {
	case "fi", "done", "esac", "case", "select", "function", "}", "\x03", "\x01":
		return
	case "for":
		g.forLoop(words, st)
		return
	}
	g.bodies = c.bodies
	g.simple(words, st, before)
	g.bodies = nil
}

// assign records NAME=value for the rest of the script.
func (g *guard) assign(as []gassign, st *gstate) {
	for _, a := range as {
		vals := g.values(a.val, st)
		if len(vals) == 0 {
			vals = []string{"\x00"}
		}
		delete(st.loops, a.name)
		st.vars[a.name] = vals[0]
		if len(vals) > 1 {
			st.loops[a.name] = vals
		}
	}
}

func (g *guard) forLoop(words []gword, st *gstate) {
	if len(words) < 2 {
		return
	}
	name := words[1].s
	var vals []string
	in := false
	for _, w := range words[2:] {
		if !in {
			in = w.s == "in"
			continue
		}
		vals = append(vals, g.values(w, st)...)
	}
	if !validName(name) {
		return
	}
	if len(vals) == 0 {
		vals = []string{"\x00"}
	}
	if len(vals) > maxCandidates {
		vals = vals[:maxCandidates]
	}
	delete(st.vars, name)
	st.loops[name] = vals
}

// simple looks at one command: its name decides what its words mean.
func (g *guard) simple(words []gword, st *gstate, before []string) {
	g.work++
	if g.work > maxGuardWork {
		return
	}
	// wrappers (sudo, env, nice, timeout ...) stand in front of the command they run
	for n := 0; n < 6 && len(words) > 0; n++ {
		name := path.Base(words[0].s)
		takes, ok := wrappers[name]
		if !ok {
			break
		}
		i := 1
	skip:
		for ; i < len(words); i++ {
			t := words[i].s
			switch {
			case strings.HasPrefix(t, "-") && len(t) > 1:
				if name == "command" && strings.ContainsAny(t, "vV") {
					return // command -v NAME looks a name up
				}
				if takes[t] {
					i++
				}
			case name == "env" && strings.Contains(t, "=") && validName(t[:strings.IndexByte(t, '=')]):
			case name == "timeout" && t != "" && strings.Trim(t, "0123456789.smhd") == "":
			default:
				break skip
			}
		}
		words = words[min(i, len(words)):]
	}
	if len(words) == 0 {
		return
	}
	first := words[0]
	name := path.Base(first.s)
	if strings.ContainsAny(first.s, "\x00\x04\x01\x02\x03") {
		name = ""
	}
	args := words[1:]
	switch name {
	case "cd":
		g.cd(args, st, false)
		return
	case "pushd":
		g.cd(args, st, true)
		return
	case "popd":
		if n := len(st.stack); n > 0 {
			st.cwd, st.stack = st.stack[n-1], st.stack[:n-1]
		}
		return
	case "export", "declare", "typeset", "local", "readonly":
		var as []gassign
		for _, a := range args {
			if k := strings.IndexByte(a.s, '='); k > 0 && validName(a.s[:k]) {
				as = append(as, gassign{a.s[:k], gword{s: a.s[k+1:], pat: a.pat[min(k+1, len(a.pat)):]}})
			}
		}
		g.assign(as, st)
		return
	case "unset":
		for _, a := range args {
			delete(st.vars, a.s)
			delete(st.loops, a.s)
		}
		return
	case "read", "mapfile", "readarray", "getopts":
		for _, a := range args {
			if validName(a.s) {
				st.vars[a.s] = "\x00"
				delete(st.loops, a.s)
			}
		}
		return
	case "bash", "sh", "zsh", "dash", "ksh", "ash", "su":
		for i, a := range args {
			if strings.HasPrefix(a.s, "-") && !strings.HasPrefix(a.s, "--") && strings.ContainsRune(a.s, 'c') && i+1 < len(args) {
				for _, s := range g.values(args[i+1], st) {
					g.script(s, st.clone(), 1)
				}
				return
			}
		}
	case "eval":
		var parts []string
		for _, a := range args {
			parts = append(parts, strings.ReplaceAll(a.s, "\x00", "$unknown"))
		}
		g.script(strings.Join(parts, " "), st, 1)
		return
	case "xargs":
		g.xargs(args, st, before)
		return
	case "find":
		g.find(args, st)
		return
	case "git":
		g.git(args, st)
		return
	case "sed", "awk", "gawk", "mawk", "yq":
		g.scripted(name, args, st)
		return
	case "sort": // a reader, except that -o names the file it writes
		_, opts := operands("sort", args)
		for i, o := range opts {
			switch t := o.s; {
			case (t == "-o" || t == "--output") && i+1 < len(opts):
				g.touches(opts[i+1], st, false)
			case strings.HasPrefix(t, "--output="):
				g.touches(gword{s: t[len("--output="):], pat: t[len("--output="):]}, st, false)
			case strings.HasPrefix(t, "-o") && !strings.HasPrefix(t, "--"):
				g.touches(gword{s: t[2:], pat: t[2:]}, st, false)
			}
		}
		return
	case "tar": // a reader, except when it extracts
		ex := false
		for k, a := range args {
			t := a.s
			switch {
			case t == "--extract" || t == "--get":
				ex = true
			case strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "--") && strings.ContainsRune(t, 'x'):
				ex = true
			case k == 0 && !strings.HasPrefix(t, "-") && strings.ContainsRune(t, 'x'): // tar xf a.tar
				ex = true
			}
		}
		if !ex {
			return
		}
	case "dd":
		for _, a := range args {
			if strings.HasPrefix(a.s, "of=") {
				g.touches(gword{s: a.s[3:], pat: a.pat[min(3, len(a.pat)):]}, st, false)
			}
		}
		return
	case "cp", "mv", "install", "rsync", "ln":
		g.copyLike(name, args, st)
		return
	}
	if readers[name] {
		return
	}
	g.generic(words, st)
}

// generic is the rule for every command that is not a known reader: it writes, so a protected place among its words is a change.
func (g *guard) generic(words []gword, st *gstate) {
	if strings.Contains(st.cwd, "\x00") && named(st.cwd) {
		g.add("files from inside " + strings.ReplaceAll(st.cwd, "\x00", "..."))
	} else if in, _ := shape(realPath(st.cwd, 0)); in && !strings.Contains(st.cwd, "\x00") {
		g.add("files from inside " + g.rel(st.cwd))
	}
	for _, w := range words {
		g.touches(w, st, true)
		g.mentions(w, st)
	}
	for _, b := range g.bodies {
		if named(b) {
			g.add(namedWhat(b) + " (named in the script)")
		}
	}
}

func (g *guard) rel(p string) string {
	if g.root != "" {
		if r, err := filepath.Rel(g.root, p); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
	}
	return p
}

func (g *guard) cd(args []gword, st *gstate, push bool) {
	var target *gword
	for i := range args {
		if strings.HasPrefix(args[i].s, "-") && len(args[i].s) > 1 && args[i].s != "-" {
			continue
		}
		target = &args[i]
		break
	}
	dest := ""
	switch {
	case target == nil:
		dest = g.home
	case target.s == "-":
		dest = "\x00"
	default:
		vals := g.values(*target, st)
		if len(vals) == 0 {
			dest = "\x00"
		} else {
			dest = vals[0]
			for _, v := range vals { // a loop variable: the folder the guard minds is the one that matters
				if _, ok := g.onPath(v, st, false); ok {
					dest = v
					break
				}
			}
		}
	}
	if push {
		st.stack = append(st.stack, st.cwd)
	}
	switch {
	case dest == "":
		return
	case strings.Contains(dest, "\x00"):
		// keep what is known of the path: a later relative path is looked for under it
		if k := strings.LastIndexByte(dest, 0); k >= 0 {
			st.cwd = "\x00" + path.Clean("/"+dest[k+1:])
		} else {
			st.cwd = "\x00"
		}
	case path.IsAbs(dest):
		st.cwd = path.Clean(dest)
	case strings.Contains(st.cwd, "\x00") || st.cwd == "":
		st.cwd = path.Clean(st.cwd + "/" + dest)
	default:
		st.cwd = path.Join(st.cwd, dest)
	}
}

func (g *guard) copyLike(name string, args []gword, st *gstate) {
	ops, opts := operands(name, args)
	recursive := hasFlag(opts, 'r', "--recursive") || hasFlag(opts, 'R') || hasFlag(opts, 'a', "--archive")
	var dirs []gword // -t DIR
	for i, o := range opts {
		if (o.s == "-t" || o.s == "--target-directory") && i+1 < len(opts) {
			dirs = append(dirs, opts[i+1])
		} else if strings.HasPrefix(o.s, "--target-directory=") {
			dirs = append(dirs, gword{s: o.s[len("--target-directory="):], pat: o.s[len("--target-directory="):]})
		}
	}
	if name == "install" && hasFlag(opts, 'd', "--directory") {
		for _, o := range ops {
			g.touches(o, st, true)
		}
		return
	}
	var sources []gword
	var dest *gword
	switch {
	case len(dirs) > 0:
		dest = &dirs[0]
		sources = ops
	case len(ops) >= 2:
		dest = &ops[len(ops)-1]
		sources = ops[:len(ops)-1]
	case name == "ln" && len(ops) == 1:
		dest = &gword{s: path.Base(ops[0].s), pat: path.Base(ops[0].s)}
		sources = ops
	}
	if name == "mv" || name == "ln" && !hasFlag(opts, 's', "--symbolic") || name == "cp" && hasFlag(opts, 'l', "--link") {
		for _, s := range sources { // a moved file is gone from its place; a hard link is a second way to write it
			g.touches(s, st, true)
		}
	}
	if dest == nil {
		return
	}
	if name == "rsync" && strings.Contains(dest.s, ":") && !strings.HasPrefix(dest.s, "/") && !strings.HasPrefix(dest.s, ".") {
		return
	}
	for _, d := range g.values(*dest, st) {
		g.touches(gword{s: d, pat: d}, st, recursive)
		abs := d
		if !path.IsAbs(d) && !strings.Contains(st.cwd, "\x00") && st.cwd != "" {
			abs = path.Join(st.cwd, d)
		}
		fi, err := os.Stat(abs)
		if strings.HasSuffix(dest.s, "/") || err == nil && fi.IsDir() || len(dirs) > 0 {
			for _, s := range sources {
				for _, sv := range g.values(s, st) {
					g.touches(gword{s: path.Join(d, path.Base(strings.TrimSuffix(sv, "/"))), pat: path.Join(d, path.Base(strings.TrimSuffix(sv, "/")))}, st, false)
				}
			}
		}
	}
}

// scripted is sed, awk and yq: readers, unless they edit in place or their program spells a protected place.
func (g *guard) scripted(name string, args []gword, st *gstate) {
	ops, opts := operands(name, args)
	inplace := false
	hasProg := false
	for i, o := range opts {
		t := o.s
		switch {
		case t == "-e" || t == "-f" || t == "--expression" || t == "--file" || t == "--source":
			hasProg = true
			if i+1 < len(opts) {
				g.mentions(opts[i+1], st)
			}
		case strings.HasPrefix(t, "--expression=") || strings.HasPrefix(t, "--source="):
			hasProg = true
			g.mentions(o, st)
		case t == "--in-place" || strings.HasPrefix(t, "--in-place=") || t == "--inplace":
			inplace = true
		case name == "sed" && !strings.HasPrefix(t, "--") && strings.ContainsRune(t, 'i'):
			inplace = true
		case name == "yq" && (t == "-i" || strings.HasPrefix(t, "--inplace")):
			inplace = true
		case name != "sed" && name != "yq" && t == "-i" && i+1 < len(opts) && strings.Contains(opts[i+1].s, "inplace"):
			inplace = true
		}
	}
	files := ops
	if !hasProg && len(ops) > 0 && name != "yq" {
		g.mentions(ops[0], st) // the program
		files = ops[1:]
	}
	if name == "yq" && len(ops) > 0 {
		g.mentions(ops[0], st)
		files = ops[1:]
	}
	if inplace {
		for _, f := range files {
			g.touches(f, st, false)
		}
	}
}

func (g *guard) xargs(args []gword, st *gstate, before []string) {
	vals := guardOpts["xargs"]
	i := 0
	for ; i < len(args); i++ {
		t := args[i].s
		if t == "--" {
			i++
			break
		}
		if !strings.HasPrefix(t, "-") || t == "-" {
			break
		}
		if vals[t] {
			i++
		}
	}
	if i >= len(args) {
		return // xargs with no command runs echo
	}
	rest := args[i:]
	// what xargs runs gets the files the earlier stage lists: if that makes it a writer and the stage lists a protected place, it is a change
	if g.writes(rest, st) {
		for _, b := range before {
			if named(b) {
				g.add("the files " + namedWhat(b) + " holds")
				break
			}
		}
	}
	g.simple(rest, st, before)
}

// sample is a protected file standing in for the files a find or an xargs hands to a command.
var sample = gword{s: "/sample/.trail/exports.jsonl", pat: "/sample/.trail/exports.jsonl"}

// writes says whether words would change the files they are given: it runs the command's rule with a protected file in place of {} (or after the last word, where xargs puts them) and sees whether the rule objects.
func (g *guard) writes(words []gword, st *gstate) bool {
	probe := &guard{root: g.root, home: g.home, seen: map[string]bool{}}
	w := make([]gword, 0, len(words)+1)
	found := false
	for _, x := range words {
		if x.s == "\x01\x03" {
			x, found = sample, true
		}
		w = append(w, x)
	}
	if !found {
		w = append(w, sample)
	}
	probe.simple(w, st.clone(), nil)
	return len(probe.hits) > 0
}

func (g *guard) find(args []gword, st *gstate) {
	var starts []gword
	i := 0
	for ; i < len(args); i++ {
		t := args[i].s
		if t == "-H" || t == "-L" || t == "-P" || strings.HasPrefix(t, "-O") || t == "-D" {
			continue
		}
		if strings.HasPrefix(t, "-") || t == "(" || t == "!" || t == "," {
			break
		}
		starts = append(starts, args[i])
	}
	onProtected := false
	for _, s := range starts {
		for _, c := range g.values(s, st) {
			if _, ok := g.onPath(c, st, true); ok {
				onProtected = true
			}
		}
	}
	writes := false // only a find that changes something is refused
	for j := i; j < len(args); j++ {
		switch t := args[j].s; t {
		case "-delete", "-fprint", "-fprint0", "-fprintf", "-fls":
			writes = true
			if t != "-delete" && j+1 < len(args) {
				g.touches(args[j+1], st, false)
			}
		case "-exec", "-execdir", "-ok", "-okdir":
			var cmd []gword
			for j++; j < len(args) && args[j].s != ";" && args[j].s != "+"; j++ {
				cmd = append(cmd, args[j])
			}
			if len(cmd) > 0 && g.writes(cmd, st) {
				writes = true
			}
		}
	}
	if onProtected && writes {
		for _, s := range starts {
			for _, c := range g.values(s, st) {
				if p, ok := g.onPath(c, st, true); ok {
					g.add(p)
				}
			}
		}
	}
	if writes {
		for _, w := range args[i:] { // find . -path './.trail/confirm/*' -delete
			g.mentions(w, st)
		}
	}
}

var readonlyGit = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`add commit status log show diff blame ls-files ls-tree rev-parse rev-list check-ignore grep cat-file describe shortlog branch tag remote config fetch push show-ref for-each-ref name-rev merge-base diff-tree diff-index diff-files whatchanged reflog help version`) {
		readonlyGit[n] = true
	}
}

func (g *guard) git(args []gword, st *gstate) {
	loc := st.clone()
	i := 0
	for ; i < len(args); i++ {
		t := args[i].s
		switch {
		case t == "-C" && i+1 < len(args):
			g.cd(args[i+1:i+2], loc, false)
			i++
		case (t == "-c" || t == "--git-dir" || t == "--work-tree" || t == "--namespace") && i+1 < len(args):
			i++
		case strings.HasPrefix(t, "-"):
		default:
			goto sub
		}
	}
	return
sub:
	sub, rest := args[i].s, args[i+1:]
	if readonlyGit[sub] {
		for _, w := range rest {
			if strings.HasPrefix(w.s, "--output") || strings.HasPrefix(w.s, "-o") && sub == "format-patch" {
				g.touches(w, loc, false)
			}
		}
		return
	}
	g.generic(rest, loc)
}

// ---- entry point ----

func (g *guard) bash(cmd string, cwd string) {
	st := &gstate{cwd: cwd, vars: map[string]string{}, loops: map[string][]string{}}
	g.script(cmd, st, 0)
}

// guardActive says whether the checkout is one whose trust is in files: it says so, or it already has a confirm folder or an export record.
func guardActive(root string, store string) bool {
	if store == "files" {
		return true
	}
	for _, p := range []string{".trail/confirm", ".trail/exports.jsonl"} {
		if _, err := os.Lstat(filepath.Join(root, p)); err == nil {
			return true
		}
	}
	return false
}

func runGuard(in input, env Env, root, store string) string {
	if !guardActive(root, store) {
		return ""
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd = env.Cwd
	}
	if cwd == "" {
		cwd = root
	}
	g := &guard{root: root, home: os.Getenv("HOME"), seen: map[string]bool{}}
	var what string
	switch in.ToolName {
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		p := in.str("file_path")
		if p == "" {
			p = in.str("notebook_path")
		}
		if p == "" {
			return ""
		}
		if strings.HasPrefix(p, "~/") && g.home != "" {
			p = g.home + p[1:]
		}
		st := &gstate{cwd: cwd, vars: map[string]string{}, loops: map[string][]string{}}
		if hit, ok := g.onPath(p, st, false); ok {
			g.add(hit)
		}
		what = in.ToolName
	case "Bash":
		cmd := in.str("command")
		if len(cmd) > 1<<20 {
			cmd = cmd[:1<<20]
		}
		g.bash(cmd, cwd)
		what = "Bash command"
	default:
		return ""
	}
	if len(g.hits) == 0 {
		return ""
	}
	return encode(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": guardReason(what, g.hits),
	}})
}

// guardReason says what was refused and what to do instead. It is the same text for an edit and a command: the agent needs the two ways out, not the parser's reasoning.
func guardReason(what string, hits []gHit) string {
	var names []string
	for _, h := range hits {
		names = append(names, h.what)
	}
	sort.Strings(names)
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("and %d more", len(names)-3))
	}
	return what + " refused because it changes " + strings.Join(names, ", ") + ". Trails reads trust from .trail/confirm/ and .trail/exports.jsonl: a line written there by hand makes a document count as confirmed, so only the diff of those files guards them, and agents do not write them.\n" +
		"To confirm a document, read it in full and call confirm(entry_id) through the MCP. To record an export, run `trails export` (a dry run; `trails export --apply` writes the record). Reading these files, `git add` and `git commit` stay allowed."
}
