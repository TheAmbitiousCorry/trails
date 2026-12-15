package doc

import (
	"regexp"
	"strings"
)

// Trust is what the committed confirmation lines say about a unit's current text. It is read from the files alone, so it reads the same on every computer; whoever can commit can write a line, and the diff of confirm/ is the control.
type Trust struct {
	Verified bool
	User     bool     // a user's line holds
	Agents   []string // distinct agent sessions whose lines hold
	Export   bool     // a line the export wrote with the database's verdict holds
}

// Promoted is who made the unit verified, as the database recorded it: user, agents, or "" for none or an export line.
func (t Trust) Promoted() string {
	switch {
	case t.User:
		return "user"
	case len(t.Agents) >= 2:
		return "agents"
	}
	return ""
}

// Tier is verified or provisional.
func (t Trust) Tier() string {
	if t.Verified {
		return "verified"
	}
	return "provisional"
}

// Judge applies the trust rule to the confirmation lines of one kind: a unit is verified while a line whose text is the unit's current hash comes from a user, or lines from two distinct agent sessions do, or an export line does that exportOK accepts. Lines are matched by text, not by the id inside them, so trust follows the words through a rename made on another branch. A line the export wrote (it carries `export`) counts only when exportOK accepts it; a nil exportOK accepts every one.
func Judge(lines []Confirm, kind, text string, exportOK func(Confirm) bool) Trust {
	var t Trust
	seen := map[string]bool{}
	for _, l := range lines {
		if l.Unit.Kind != kind || l.Text != text {
			continue
		}
		if l.Export != "" && exportOK != nil && !exportOK(l) {
			continue
		}
		switch {
		case strings.HasPrefix(l.By, "user:"):
			t.User = true
		case strings.HasPrefix(l.By, "agent:"):
			if !seen[l.By] {
				seen[l.By] = true
				t.Agents = append(t.Agents, l.By)
			}
		case l.By == "export":
			t.Export = true
		}
	}
	t.Verified = t.User || len(t.Agents) >= 2 || t.Export
	return t
}

var tickRe = regexp.MustCompile(`(?m)^- \[[xX]\] `)

// UnitHash is the `text` a confirmation of d carries: the words that were confirmed. An entry hashes its title, read_when and body; a plan the same with every tick cleared, so ticking a step or changing its status keeps an approval; a roadmap item adds its outcome and why; a decision adds who decided, when, and the words, and an entry of kind decision who decided and when, so editing either drops the confirmation. Anchors, tags, links, sign, lane and rank are not words and are left out.
func UnitHash(d *Doc) string {
	extra, body := "", d.Body
	switch d.Dir {
	case "plans":
		body = tickRe.ReplaceAllString(body, "- [ ] ")
	case "roadmap":
		extra = "outcome: " + d.Outcome + "\nwhy: " + d.Why
	case "decisions":
		extra = "decided_by: " + d.DecidedBy + "\ndecided_at: " + d.DecidedAt + "\nwords: " + d.Words
	case "entries":
		if d.Kind == "decision" {
			extra = "decided_by: " + d.DecidedBy + "\ndecided_at: " + d.DecidedAt
		}
	}
	return TextHash(d.Title, d.ReadWhen, extra, body)
}
