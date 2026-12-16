package mapwrite

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// SignRequest is write_sign: a new sign under Parent, and the entries and child signs directly under Parent to move into it.
type SignRequest struct {
	Parent string
	Title  string
	Move   []string
}

// SignResult is the sign written and how many entries and signs moved.
type SignResult struct {
	ID, Title string
	Moved     int
}

const maxSignTitle = 80

// mapPath is the sign tree of a checkout.
const mapPath = ".trail/map.md"

// bullet is one sign line of map.md's # Signs section.
type bullet struct {
	line   int // index into the file's lines
	indent int // spaces before the dash
	level  int // depth as the reader counts it
	id     string
	parent string
	end    int // index after the last line of its subtree
}

// signBullets reads the # Signs section the way the index does: its first line, the bullets with their levels, and the index after its last bullet. ok is false when map.md has no # Signs.
func signBullets(lines []string) (start int, bs []bullet, last int, ok bool) {
	in := false
	var stack []string
	for i, raw := range lines {
		text := strings.TrimRight(raw, " \t\r")
		if strings.HasPrefix(text, "# ") {
			if in {
				break
			}
			if strings.TrimSpace(text[2:]) == "Signs" && !ok {
				in, ok, start, last = true, true, i, i+1
			}
			continue
		}
		if !in {
			continue
		}
		rest := strings.TrimLeft(text, " ")
		if !(rest == "-" || strings.HasPrefix(rest, "- ")) {
			continue
		}
		title := strings.TrimSpace(strings.TrimPrefix(rest, "-"))
		if title == "" {
			continue
		}
		level := (len(text) - len(rest)) / 2
		if level > len(stack) {
			level = len(stack)
		}
		parent := "root"
		if level > 0 {
			parent = stack[level-1]
		}
		stack = append(stack[:level], doc.SignID(title, "sign"))
		bs = append(bs, bullet{line: i, indent: len(text) - len(rest), level: level, id: stack[level], parent: parent})
		last = i + 1
	}
	for k := range bs {
		bs[k].end = bs[k].line + 1
		for j := k + 1; j < len(bs) && bs[j].level > bs[k].level; j++ {
			bs[k].end = bs[j].line + 1
		}
	}
	return start, bs, last, ok
}

// WriteSign adds a sign to .trail/map.md under its parent and moves the named entries and child signs into it, rewriting each moved entry's sign line, in one change. A sign's id is the slug of its title, so a title whose slug names a sign or an entry already is refused rather than numbered. Every line of map.md stays as it was except the new bullet and the moved bullets, which keep their text one level deeper.
func WriteSign(ctx context.Context, env Env, req SignRequest) (SignResult, error) {
	fs := []field{{"parent_sign_id", req.Parent}, {"title", req.Title}}
	for _, m := range req.Move {
		fs = append(fs, field{"move", m})
	}
	if r := secretRefusal(fs); r != nil {
		return SignResult{}, r
	}
	h, err := lock(env.Top)
	if err != nil {
		return SignResult{}, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return SignResult{}, err
	}
	if err := ix.Writable(); err != nil {
		return SignResult{}, refusal("newer_format", "%v", err)
	}
	if !ix.HasSign(req.Parent) {
		return SignResult{}, &trail.Refusal{Rule: "unknown_sign", Fix: "sign ids come from look; check parent_sign_id"}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || utf8.RuneCountInString(title) > maxSignTitle || strings.ContainsAny(title, "\r\n") {
		return SignResult{}, &trail.Refusal{Rule: "schema:title", Fix: "title is one line of 1 to 80 characters"}
	}
	id := doc.SignID(title, "sign")
	if d, _, err := ix.Resolve(id); id == "root" || ix.HasSign(id) || err == nil && d != nil && d.Dir == "entries" {
		return SignResult{}, &trail.Refusal{Rule: "schema:title", Fix: "a sign or entry is already called " + id + ", the id this title gives; choose another title"}
	}

	moving := map[string]bool{}
	var entries []*doc.Doc
	var kids []string
	for _, m := range req.Move {
		m = strings.TrimSpace(m)
		if m == "" || moving[m] {
			continue
		}
		moving[m] = true
		if parent, ok := ix.SignParent(m); ok && parent == req.Parent {
			kids = append(kids, m)
			continue
		}
		d, _, err := ix.Resolve(m)
		sign := ""
		if err == nil && d != nil {
			if sign = d.Sign; sign == "" {
				sign = "root"
			}
		}
		if err != nil || d == nil || d.Dir != "entries" || sign != req.Parent {
			return SignResult{}, &trail.Refusal{Rule: "move_scope", Fix: "entries and signs to move must hang directly under parent_sign_id"}
		}
		entries = append(entries, d)
	}
	if r := ix.Tree().CheckCreate(req.Parent, moving, ix.FanOutCap()); r != nil {
		return SignResult{}, r
	}

	raw, base, exists, err := h.fs.read(mapPath)
	if err != nil {
		return SignResult{}, err
	}
	text := string(raw)
	if !exists || strings.TrimSpace(text) == "" {
		text = "# Signs\n"
	}
	lines := strings.Split(text, "\n")
	_, bs, last, ok := signBullets(lines)
	if !ok {
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		lines = strings.Split(text+"\n# Signs\n", "\n")
		_, bs, last, _ = signBullets(lines)
	}
	byID := map[string]bullet{}
	for _, b := range bs {
		if _, dup := byID[b.id]; !dup {
			byID[b.id] = b
		}
	}
	// where the new bullet goes, and how deep
	at, indent := last, 0
	if req.Parent != "root" {
		pb := byID[req.Parent]
		at, indent = pb.end, pb.indent+2
	}
	// the moved subtrees, one level deeper, under the new bullet
	block := []string{strings.Repeat(" ", indent) + "- " + title}
	cut := map[int]bool{}
	for _, k := range kids {
		kb := byID[k]
		for i := kb.line; i < kb.end; i++ {
			cut[i] = true
			block = append(block, shift(lines[i], indent+2-kb.indent))
		}
	}
	var out []string
	for i := 0; i <= len(lines); i++ {
		if i == at {
			out = append(out, block...)
		}
		if i < len(lines) && !cut[i] {
			out = append(out, lines[i])
		}
	}
	// the map as the index will read it must hold the new sign under its parent and the moved signs under the new one
	_, after, _, _ := signBullets(out)
	placed := map[string]string{}
	for _, b := range after {
		if _, dup := placed[b.id]; !dup {
			placed[b.id] = b.parent
		}
	}
	good := placed[id] == req.Parent
	for _, k := range kids {
		good = good && placed[k] == id
	}
	if !good {
		return SignResult{}, refusal("schema", "the indentation of .trail/map.md does not let a sign be added under %s without moving others; indent each level by two spaces, then write again", req.Parent)
	}
	next := []byte(strings.Join(out, "\n"))
	if !strings.HasSuffix(string(next), "\n") {
		next = append(next, '\n')
	}
	changes := []change{{Path: mapPath, Base: base, Data: next}}
	for _, d := range entries {
		eraw, ebase, _, err := h.fs.read(d.Path)
		if err != nil {
			return SignResult{}, err
		}
		f, err := splitFront(eraw)
		if err != nil {
			return SignResult{}, refusal("schema", "%s: %v", d.Path, err)
		}
		f.setStr("sign", id)
		b, err := f.bytes()
		if err != nil {
			return SignResult{}, err
		}
		if _, err := parseClean(d.Path, b); err != nil {
			return SignResult{}, err
		}
		changes = append(changes, change{Path: d.Path, Base: ebase, Data: b})
	}
	if err := h.apply("write_sign", changes); err != nil {
		return SignResult{}, err
	}
	return SignResult{ID: id, Title: title, Moved: len(entries) + len(kids)}, nil
}

// shift indents a line by n spaces, or removes up to -n leading spaces.
func shift(line string, n int) string {
	if n >= 0 {
		return strings.Repeat(" ", n) + line
	}
	trimmed := strings.TrimLeft(line, " ")
	lead := len(line) - len(trimmed)
	return strings.Repeat(" ", max(lead+n, 0)) + trimmed
}
