package doc

import (
	"regexp"
	"strings"
	"time"
)

// Trust is what the committed confirmation lines say about a unit's current text. It is read from the files alone, so it reads the same on every computer; whoever can commit can write a line, and the diff of confirm/ is the control.
type Trust struct {
	Verified bool
	User     bool     // a user's line holds
	Agents   []string // distinct agent sessions whose lines hold
	Export   bool     // a line the export wrote with the database's verdict holds

	// Held is true when any line holds, of any signer: the unit is confirmed even if not yet verified. Seen is the `seen` map of the newest such line, which step 8's drift reads.
	Held bool
	Seen map[string]string
	at   time.Time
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

// Judge applies the trust rule to the confirmation lines of one kind: a unit is verified while a line whose text is the unit's current hash comes from a user, or lines from two distinct agent sessions do, or an export line does that exportOK accepts. Lines are matched by text, not by the id inside them, so trust follows the words through a rename made on another branch. A line the export wrote (it carries `export`) counts only when exportOK accepts it (ExportOK over exports.jsonl); a nil exportOK accepts none, and a `by: export` line with no run never counts.
//
// A retract line withdraws the confirmations of the same kind and text by the signer it names ("*" for everyone) whose `at` is not after its own. It is a line, not a deletion, so it survives a union merge with a branch that only appended; a confirmation made after it counts again. A user may retract anyone's line, an agent only its own (ParseLog refuses the rest).
func Judge(lines []Confirm, kind, text string, exportOK func(Confirm) bool) Trust {
	var t Trust
	seen := map[string]bool{}
	var retracts []Confirm
	for _, l := range lines {
		if l.Retract != "" && l.Unit.Kind == kind && l.Text == text {
			retracts = append(retracts, l)
		}
	}
	withdrawn := func(c Confirm) bool {
		for _, r := range retracts {
			if (r.Retract == "*" || r.Retract == c.By) && !r.at.Before(c.at) {
				return true
			}
		}
		return false
	}
	for _, l := range lines {
		if l.Unit.Kind != kind || l.Text != text || l.Retract != "" || withdrawn(l) {
			continue
		}
		if l.Export != "" && (exportOK == nil || !exportOK(l)) {
			continue // a line that claims the export but is not in its record
		}
		counted := true
		switch {
		case strings.HasPrefix(l.By, "user:"):
			t.User = true
		case strings.HasPrefix(l.By, "agent:"):
			if !seen[l.By] {
				seen[l.By] = true
				t.Agents = append(t.Agents, l.By)
			}
		case l.By == "export" && l.Export != "":
			t.Export = true
		default:
			counted = false
		}
		if counted && (!t.Held || !l.at.Before(t.at)) {
			t.Held, t.Seen, t.at = true, l.Seen, l.at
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
