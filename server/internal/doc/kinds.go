package doc

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Plan statuses, roadmap lanes and the caps on a roadmap item's one-line fields.
var (
	PlanStatuses = []string{"live", "waiting", "finished", "replaced"}
	Lanes        = []string{"now", "next", "later"}
)

const (
	OutcomeCap = 200
	WhyCap     = 300
)

// Step is a task line of a plan and the check line that proves it.
type Step struct {
	Line  int // file line of the task line
	Done  bool
	Text  string
	Check string
}

// ID names the step to plan_step: the slug of its text, so inserting a step moves no other step's id and rewording one makes it a new step.
func (s Step) ID() string { return Slug(s.Text) }

// refRule says what a front matter key holds when it is a link: a list or one value, and the kinds it may point at (nil: any).
type refRule struct {
	list  bool
	kinds []string
}

var refKeys = map[string]refRule{
	"replaces":   {true, []string{"plan"}},
	"roadmap":    {false, []string{"roadmap"}},
	"plan":       {false, []string{"plan"}},
	"changes":    {true, nil},
	"supersedes": {true, []string{"decision"}},
}

// dirKinds maps a folder under .trail/ to the kind its files must declare.
var dirKinds = map[string]string{"plans": "plan", "roadmap": "roadmap", "decisions": "decision"}

// kindKeys are the keys a file may carry beyond kind, title, read_when and created, by folder; required are the keys it must carry.
var (
	kindKeys = map[string][]string{
		"plans":     {"status", "replaces", "roadmap", "changes"},
		"roadmap":   {"lane", "rank", "outcome", "why", "plan"},
		"decisions": {"sign", "decided_by", "decided_at", "words", "changes", "supersedes"},
	}
	kindRequired = map[string][]string{
		"plans":     {"kind", "title", "read_when", "status"},
		"roadmap":   {"kind", "title", "lane", "rank", "outcome", "why"},
		"decisions": {"kind", "title", "read_when", "decided_by", "decided_at", "words"},
	}
)

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

// text reads a scalar that may run over several lines, such as a block scalar.
func (p *parser) text(n *yaml.Node, key string) string {
	if n.Kind != yaml.ScalarNode {
		p.add(ln(n), "bad_value", Error, "%s must be text", key)
		return ""
	}
	return strings.TrimSpace(n.Value)
}

// kindKey handles the keys that belong to plans, roadmap items and decisions; it reports false for any other key.
func (p *parser) kindKey(k, v *yaml.Node) bool {
	d := p.d
	switch k.Value {
	case "status":
		d.Status = p.str(v, "status")
		if d.Status != "" && !oneOf(d.Status, PlanStatuses) {
			p.add(ln(v), "bad_status", Error, "status %q is not one of live, waiting, finished, replaced", d.Status)
		}
	case "lane":
		d.Lane = p.str(v, "lane")
		if d.Lane != "" && !oneOf(d.Lane, Lanes) {
			p.add(ln(v), "bad_lane", Error, "lane %q is not one of now, next, later", d.Lane)
		}
	case "rank":
		s := p.str(v, "rank")
		n, ok := atoiPositive(s)
		if !ok {
			p.add(ln(v), "bad_rank", Error, "rank must be a whole number above 0, with gaps of 10 between items, such as 10, 20")
		}
		d.Rank = n
	case "outcome", "why":
		s := p.str(v, k.Value)
		limit := OutcomeCap
		if k.Value == "why" {
			limit = WhyCap
		}
		if n := utf8.RuneCountInString(s); n > limit {
			p.add(ln(v), "over_cap", Error, "%s is %d characters; the cap is %d", k.Value, n, limit)
		}
		if k.Value == "outcome" {
			d.Outcome = s
		} else {
			d.Why = s
		}
	case "decided_by":
		d.DecidedBy = p.str(v, "decided_by")
	case "decided_at":
		d.DecidedAt = p.str(v, "decided_at")
		if _, err := parseDate(d.DecidedAt); err != nil {
			p.add(ln(v), "bad_value", Error, "decided_at must be a date like 2026-12-15")
		}
	case "words":
		d.Words = p.text(v, "words")
		if d.Words == "" && v.Kind == yaml.ScalarNode {
			p.add(ln(v), "empty_words", Error, "words is the owner's exact text and may not be blank")
		}
	default:
		return false
	}
	return true
}

// refKey reads a link key into Refs; it reports false for a key that is not a link.
func (p *parser) refKey(k, v *yaml.Node) bool {
	rule, ok := refKeys[k.Value]
	if !ok {
		return false
	}
	var items []*yaml.Node
	switch {
	case rule.list && v.Kind == yaml.SequenceNode:
		items = v.Content
	case !rule.list && v.Kind == yaml.ScalarNode:
		items = []*yaml.Node{v}
	case rule.list:
		p.add(ln(v), "bad_value", Error, "%s must be a list of links, such as [plan:x]", k.Value)
		return true
	default:
		p.add(ln(v), "bad_value", Error, "%s must be one link, such as %s:x", k.Value, rule.name(k.Value))
		return true
	}
	for _, it := range items {
		if it.Kind != yaml.ScalarNode {
			p.add(ln(k), "bad_ref", Error, "%s holds an item that is not a link", k.Value)
			continue
		}
		r, why := ParseRef(it.Value)
		r.Key, r.Line = k.Value, ln(k)
		if why == "" && rule.kinds != nil && !oneOf(r.Kind, rule.kinds) {
			why = k.Value + " takes " + strings.Join(rule.kinds, " or ") + " links, not " + r.Raw
		}
		if why != "" {
			p.add(ln(k), "bad_ref", Error, "%s", why)
			continue
		}
		p.d.Refs = append(p.d.Refs, r)
	}
	return true
}

func (r refRule) name(key string) string {
	if len(r.kinds) == 1 {
		return r.kinds[0]
	}
	return key
}

func atoiPositive(s string) (int, bool) {
	n := 0
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, n > 0
}

var stepRe = regexp.MustCompile(`^- \[( |x|X)\] +(\S.*)$`)

// steps reads the task lines of a plan body. first is the file line of lines[0]. Each task line needs an indented `check:` line right after it (blank lines aside); a step without one is a problem on the task line.
func (p *parser) steps(lines []string, first int) {
	var open byte
	openLen := 0
	seen := map[string]int{}
	for i := 0; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " \t\r")
		if ch, n, rest, ok := fence(l); ok {
			switch {
			case open == 0 && !(ch == '`' && strings.Contains(rest, "`")):
				open, openLen = ch, n
			case open == ch && n >= openLen && rest == "":
				open = 0
			}
			continue
		}
		if open != 0 {
			continue
		}
		m := stepRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		st := Step{Line: first + i, Done: m[1] != " ", Text: strings.TrimSpace(m[2])}
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		if j < len(lines) {
			if t := strings.TrimLeft(lines[j], " \t"); len(t) < len(lines[j]) && strings.HasPrefix(t, "check:") {
				st.Check = strings.TrimSpace(strings.TrimPrefix(t, "check:"))
			}
		}
		if st.Check == "" {
			p.add(st.Line, "step_no_check", Error, "step %q has no `check:` line: add an indented line saying how to tell it is done", clipText(st.Text, 60))
		}
		if id := st.ID(); id == "" {
			p.add(st.Line, "bad_step", Error, "step %q has no letter or digit, so it cannot be named: reword it", clipText(st.Text, 60))
		} else if prev, dup := seen[id]; dup {
			p.add(st.Line, "dup_step", Warning, "step %q has the id %q of the step on line %d: plan_step cannot tell them apart, reword one", clipText(st.Text, 60), id, prev)
		} else {
			seen[id] = st.Line
		}
		p.d.Steps = append(p.d.Steps, st)
	}
}

func clipText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "..."
}
