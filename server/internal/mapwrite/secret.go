package mapwrite

import (
	"fmt"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// field is one value a request carries, by the name a refusal gives it.
type field struct{ name, value string }

// secretRefusal scans every value and refuses when one looks like a credential. The fix names the fields and the kind of secret and never the value, because a refusal is shown to the agent and may be logged.
func secretRefusal(fs []field) *trail.Refusal {
	hit := map[string]string{}
	for _, f := range fs {
		if hs := doc.Scan(f.value); len(hs) > 0 {
			hit[f.name] = hs[0].Kind
		}
	}
	if len(hit) == 0 {
		return nil
	}
	var names []string
	for n, k := range hit {
		names = append(names, fmt.Sprintf("%s (%s)", n, k))
	}
	sort.Strings(names)
	return &trail.Refusal{Rule: "secret", Fix: "a possible secret is in " + strings.Join(names, ", ") + ": nothing was written. Remove it and write again; name where the secret lives instead (an environment variable, a vault path), never the value"}
}

// HasSecret reports whether any value looks like a credential, for a caller that must not log one.
func HasSecret(values ...string) bool {
	for _, v := range values {
		if len(doc.Scan(v)) > 0 {
			return true
		}
	}
	return false
}

func (r WriteRequest) fields() []field {
	fs := []field{{"sign", r.Sign}, {"kind", r.Kind}, {"title", r.Title}, {"read_when", r.ReadWhen}, {"body", r.Body},
		{"decided_by", r.DecidedBy}, {"decided_at", r.DecidedAt}, {"entry_id", r.EntryID}, {"base", r.Base},
		{"resolution", r.Resolution}, {"distinct_reason", r.DistinctReason}}
	for _, t := range r.Tags {
		fs = append(fs, field{"tags", t})
	}
	for _, id := range r.Requires {
		fs = append(fs, field{"requires", id})
	}
	for _, id := range r.SeeAlso {
		fs = append(fs, field{"see_also", id})
	}
	for _, a := range r.Anchors {
		fs = append(fs, field{"anchors", a.Type}, field{"anchors", a.PathOrURL}, field{"anchors", a.Hash}, field{"anchors", a.Extra})
	}
	return fs
}
