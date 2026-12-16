package doc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

// UnitKinds are the kinds of document a confirmation, comment or history line can belong to. They name the folder under confirm/, comments/ and history/, so two kinds that share an id never share a file.
var UnitKinds = []string{"entry", "plan", "roadmap", "decision"}

// Unit names what a line belongs to: a kind and an id, written `entry:search-index` inside the line.
type Unit struct{ Kind, ID string }

func (u Unit) String() string { return u.Kind + ":" + u.ID }

// ParseUnit reads `kind:id`.
func ParseUnit(s string) (Unit, error) {
	k, id, ok := strings.Cut(s, ":")
	if !ok || !oneOf(k, UnitKinds) {
		return Unit{}, fmt.Errorf("unit %q is not kind:id with a kind of %s", s, strings.Join(UnitKinds, ", "))
	}
	if !idRe.MatchString(id) {
		return Unit{}, fmt.Errorf("unit %q has an id that is not 1 to 80 characters of a-z, 0-9 and -", s)
	}
	return Unit{k, id}, nil
}

// UnitOf is the unit a document is: entry:<id>, plan:<id>, roadmap:<id> or decision:<id>; the zero Unit for a plain file.
func UnitOf(d *Doc) Unit {
	switch d.Dir {
	case "entries":
		return Unit{"entry", d.ID}
	case "plans":
		return Unit{"plan", d.ID}
	case "roadmap":
		return Unit{"roadmap", d.ID}
	case "decisions":
		return Unit{"decision", d.ID}
	}
	return Unit{}
}

// Confirm is one line of .trail/confirm/<kind>/<id>.jsonl: a confirmation of the unit's text as it was when `text` was taken.
type Confirm struct {
	Path string `json:"-"`
	Line int    `json:"-"`
	Unit Unit   `json:"-"`

	UnitRaw string            `json:"unit"`
	Text    string            `json:"text"`
	By      string            `json:"by"`
	At      string            `json:"at"`
	Seen    map[string]string `json:"seen,omitempty"`
	Export  string            `json:"export,omitempty"` // the export run that wrote the line
	Retract string            `json:"retract,omitempty"` // a retract line: whose confirmations of this text, made at or before `at`, are withdrawn; "*" for everyone's

	at time.Time
}

// Time is the line's `at`.
func (c Confirm) Time() time.Time { return c.at }

// Comment is one line of .trail/comments/<kind>/<id>.jsonl: a comment (id and text), a reply (reply_to), or the resolution of one (resolve).
type Comment struct {
	Path string `json:"-"`
	Line int    `json:"-"`
	Unit Unit   `json:"-"`

	UnitRaw string `json:"unit"`
	ID      string `json:"id,omitempty"`
	Section string `json:"section,omitempty"`
	ReplyTo string `json:"reply_to,omitempty"`
	Resolve string `json:"resolve,omitempty"`
	By      string `json:"by"`
	At      string `json:"at"`
	Text    string `json:"text,omitempty"`
}

// History is one line of .trail/history/<kind>/<id>.jsonl: an earlier version of the unit.
type History struct {
	Path string `json:"-"`
	Line int    `json:"-"`
	Unit Unit   `json:"-"`

	UnitRaw  string          `json:"unit"`
	At       string          `json:"at"`
	Actor    string          `json:"actor"`
	Title    string          `json:"title"`
	ReadWhen string          `json:"read_when"`
	Anchors  json.RawMessage `json:"anchors"`
	Body     string          `json:"body"`
}

// Log is one parsed append-only file.
type Log struct {
	Path     string
	Folder   string // confirm, comments or history
	Kind     string // the unit kind its folder names
	Confirms []Confirm
	Comments []Comment
	History  []History
}

var logFields = map[string][]string{
	"confirm":  {"unit", "text", "by", "at", "seen", "export", "retract"},
	"comments": {"unit", "id", "section", "reply_to", "resolve", "by", "at", "text"},
	"history":  {"unit", "at", "actor", "title", "read_when", "anchors", "body"},
}

// GitAttributes is .trail/.gitattributes: git merges the append-only files by union, keeping the lines both sides added, so two branches that confirm, comment or record history never conflict there. A generated or edited file is never union-merged: a union keeps a line the other side deleted.
const GitAttributes = "confirm/** merge=union\ncomments/** merge=union\nhistory/** merge=union\nexports.jsonl merge=union\n"

// LogPath is where the lines of a unit go in an append-only folder: <folder>/<kind>/<id>.jsonl.
func LogPath(folder string, u Unit) string {
	return path.Join(".trail", folder, u.Kind, u.ID+".jsonl")
}

// ParseLog reads one append-only file, rel being its repo path `.trail/<folder>/<kind>/<id>.jsonl`, at the checkout's format. Every line is one JSON object naming its unit; a line that does not parse, names another kind than its folder, or misses a field is a problem at its line and the other lines still count. Git conflict markers are errors: a union merge never writes them, so they mean a merge was resolved by hand and left half done.
func ParseLog(rel string, src []byte, format int) (*Log, []Problem) {
	parts := strings.Split(rel, "/")
	lg := &Log{Path: rel}
	if len(parts) >= 3 {
		lg.Folder, lg.Kind = parts[len(parts)-3], parts[len(parts)-2]
	}
	p := &parser{d: &Doc{Path: rel}}
	if format > Format {
		p.newer = format
	}
	known := logFields[lg.Folder]
	for i, raw := range bytes.Split(src, []byte("\n")) {
		n := i + 1
		line := strings.TrimRight(string(raw), " \t\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "<<<<<<<") || line == "=======" || strings.HasPrefix(line, ">>>>>>>") {
			p.add(n, "conflict", Error, "git conflict marker: keep the lines of both sides and delete the markers (these files merge by union)")
			continue
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &keys); err != nil {
			p.add(n, "bad_line", Error, "line is not one JSON object: %v", err)
			continue
		}
		var unknown []string
		for k := range keys {
			if !oneOf(k, known) {
				unknown = append(unknown, k)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			p.unknown(n, "bad_line", "unknown field %s", strings.Join(unknown, ", "))
			if p.newer == 0 {
				continue
			}
		}
		var unitRaw, by, at string
		switch lg.Folder {
		case "confirm":
			var c Confirm
			if err := json.Unmarshal([]byte(line), &c); err != nil {
				p.add(n, "bad_line", Error, "a field has the wrong type: %v", err)
				continue
			}
			unitRaw, by, at = c.UnitRaw, c.By, c.At
			if !strings.HasPrefix(c.Text, "sha256:") {
				p.add(n, "bad_line", Error, "text must be the sha256: hash of the unit's text")
				continue
			}
			if c.Retract != "" && !(c.Retract == "*" || validBy(c.Retract)) {
				p.add(n, "bad_line", Error, "retract %q names no one: write user:<name>, agent:<session>, export or *", c.Retract)
				continue
			}
			if c.Retract != "" && c.Retract != "*" && strings.HasPrefix(by, "agent:") && c.Retract != by {
				p.add(n, "bad_line", Error, "an agent may retract only its own lines: %s cannot retract %s", by, c.Retract)
				continue
			}
			if by == "export" && c.Export == "" {
				p.add(n, "bad_line", Error, "a line by export names its run (export: <time>); one without never came from an export")
				continue
			}
			c.Path, c.Line = rel, n
			if u, t, ok := p.lineHead(n, lg.Kind, unitRaw, by, at); ok {
				c.Unit, c.at = u, t
				lg.Confirms = append(lg.Confirms, c)
			}
		case "comments":
			var c Comment
			if err := json.Unmarshal([]byte(line), &c); err != nil {
				p.add(n, "bad_line", Error, "a field has the wrong type: %v", err)
				continue
			}
			unitRaw, by, at = c.UnitRaw, c.By, c.At
			if (c.Resolve == "") == (c.ID == "") || (c.ID != "" && c.Text == "") {
				p.add(n, "bad_line", Error, "a comment line has an id and text, or resolve: and names the comment it closes")
				continue
			}
			c.Path, c.Line = rel, n
			if u, _, ok := p.lineHead(n, lg.Kind, unitRaw, by, at); ok {
				c.Unit = u
				lg.Comments = append(lg.Comments, c)
			}
		case "history":
			var h History
			if err := json.Unmarshal([]byte(line), &h); err != nil {
				p.add(n, "bad_line", Error, "a field has the wrong type: %v", err)
				continue
			}
			h.Path, h.Line = rel, n
			if u, _, ok := p.lineHead(n, lg.Kind, h.UnitRaw, "export", h.At); ok {
				h.Unit = u
				lg.History = append(lg.History, h)
			}
		}
	}
	return lg, p.ps
}

// lineHead checks the fields every line has: its unit, of the folder's kind; who wrote it; and when.
func (p *parser) lineHead(n int, kind, unitRaw, by, at string) (Unit, time.Time, bool) {
	u, err := ParseUnit(unitRaw)
	if err != nil {
		p.add(n, "bad_line", Error, "%v", err)
		return u, time.Time{}, false
	}
	if u.Kind != kind {
		p.add(n, "bad_line", Error, "a line for %s sits in the %s folder: each kind keeps its own files, so two kinds that share an id never mix", u, kind)
		return u, time.Time{}, false
	}
	if !validBy(by) {
		p.add(n, "bad_line", Error, "by %q is not user:<name>, agent:<session> or export", by)
		return u, time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		p.add(n, "bad_line", Error, "at %q is not a time like 2026-12-15T10:02:00Z", at)
		return u, time.Time{}, false
	}
	return u, t, true
}

func validBy(by string) bool {
	if by == "export" {
		return true
	}
	for _, pre := range []string{"user:", "agent:"} {
		if strings.HasPrefix(by, pre) && strings.TrimSpace(by[len(pre):]) != "" && !strings.ContainsAny(by, "\n\r") {
			return true
		}
	}
	return false
}

// MarshalLine writes one line of an append-only file, newline included.
func MarshalLine(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
