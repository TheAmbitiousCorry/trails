package doc

import (
	"strings"
)

// Ref is a typed link written in a front matter key: plan:x, roadmap:x, decision:x[#section], entry:x or a bare entry id, spec:<docs path>[#heading], code:<repo path>.
type Ref struct {
	Key  string // the front matter key that holds it
	Raw  string
	Kind string // plan, roadmap, decision, entry, spec or code
	ID   string // an id, or for spec and code a path
	Frag string // the section after #, "" when none
	Line int    // file line of the key
}

// String is the reference as a command takes it: entries bare, everything else with its kind.
func (r Ref) String() string {
	s := r.ID
	if r.Kind != "entry" {
		s = r.Kind + ":" + r.ID
	}
	if r.Frag != "" {
		s += "#" + r.Frag
	}
	return s
}

// RefKinds are the words before the colon that name what a link points at.
var RefKinds = map[string]bool{"plan": true, "roadmap": true, "decision": true, "entry": true, "spec": true, "code": true}

// PrivatePrefix names a note kept on one machine wherever it is served, the way plan: names a plan: `private:<id>`. A bare id always means the committed entry, so a private note with the same id as a committed one is a different document.
const PrivatePrefix = "private:"

// IsPrivate reports whether d is a private note as served: its ID carries PrivatePrefix. The index never holds one.
func IsPrivate(d *Doc) bool { return d != nil && strings.HasPrefix(d.ID, PrivatePrefix) }

// privateWhy is the reason a committed file cannot name a private note.
func privateWhy(raw string) string {
	return "a committed file cannot link to " + raw + ": a private note exists on one machine only, so the link would dangle for everyone else; link a committed entry, or put the words in this file"
}

// ParseRef reads one link. The second result says what is wrong with it, or is "" when it parses; a ref that is wrong still comes back with what could be read.
func ParseRef(raw string) (Ref, string) {
	raw = strings.TrimSpace(raw)
	r := Ref{Raw: raw}
	if strings.HasPrefix(raw, PrivatePrefix) {
		return r, privateWhy(raw)
	}
	kind, rest, typed := strings.Cut(raw, ":")
	if !typed || !RefKinds[kind] {
		if typed && idRe.MatchString(kind) && !strings.ContainsAny(raw, " ") {
			return r, "unknown link kind \"" + kind + "\": want plan, roadmap, decision, entry, spec or code"
		}
		kind, rest = "entry", raw
	}
	r.Kind = kind
	body, frag, hasFrag := strings.Cut(rest, "#")
	r.ID, r.Frag = body, frag
	if body == "" {
		return r, "link " + raw + " names nothing after the kind"
	}
	if hasFrag && frag == "" {
		return r, "link " + raw + " ends in # with no section"
	}
	switch kind {
	case "code":
		if hasFrag {
			return r, "a code link names a path, not a section"
		}
		if why := RepoPathProblem(body); why != "" {
			return r, "code path " + body + " " + why
		}
	case "spec":
		if why := RepoPathProblem(body); why != "" {
			return r, "spec path " + body + " " + why
		}
	default:
		if !idRe.MatchString(body) {
			return r, "link target " + body + " is not an id: use 1 to 80 characters of a-z, 0-9 and -"
		}
	}
	return r, ""
}

// Ref is the reference that names the document: an entry's bare id, plan:id, roadmap:id or decision:id, or a plain file's path.
func (d *Doc) Ref() string {
	switch d.Dir {
	case "plans":
		return "plan:" + d.ID
	case "roadmap":
		return "roadmap:" + d.ID
	case "decisions":
		return "decision:" + d.ID
	}
	return d.ID
}
