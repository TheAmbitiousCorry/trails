package export

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// confirmLine is one line of .trail/confirm/<id>.jsonl as the export writes it.
type confirmLine struct {
	Section string            `json:"section"`
	Text    string            `json:"text"`
	By      string            `json:"by"`
	At      string            `json:"at"`
	Seen    map[string]string `json:"seen"`
	Export  bool              `json:"export"`
}

var linkOrder = []string{"requires", "see_also", "supersedes", "conflicts_with"}

func scalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func flowSeq(vs []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range vs {
		n.Content = append(n.Content, scalar(v))
	}
	return n
}

func mapping(kv ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: kv}
}

// anchorKey is how an anchor is named in a confirmation's seen map and in a rebuilt comparison.
func anchorValue(a Anchor) string {
	switch a.Type {
	case "range":
		return fmt.Sprintf("%s:%d-%d", a.Path, a.Start, a.End)
	case "dir":
		return trimSlash(a.Path)
	case "commit":
		return a.Hash
	case "transcript":
		return a.Extra
	}
	return a.Path
}

func anchorNode(a Anchor) *yaml.Node {
	if a.Type == "produced_by" {
		return mapping(scalar("produced_by"), mapping(scalar("cmd"), scalar(a.Path), scalar("head"), scalar(a.Hash)))
	}
	n := mapping(scalar(a.Type), scalar(anchorValue(a)))
	if a.FileHash != "" {
		n.Content = append(n.Content, scalar("hash"), scalar(a.FileHash))
	}
	if a.Type == "url" && a.FetchedAt != "" {
		n.Content = append(n.Content, scalar("fetched"), scalar(a.FetchedAt))
	}
	return n
}

// frontMatter writes the entry's key: value block. links are the entry's own outgoing links.
func frontMatter(e Entry, links []Link) ([]byte, error) {
	m := mapping(scalar("kind"), scalar(e.Kind), scalar("sign"), scalar(e.Sign), scalar("title"), scalar(e.Title),
		scalar("created"), scalar(e.CreatedAt), scalar("read_when"), scalar(e.ReadWhen))
	add := func(k string, v *yaml.Node) { m.Content = append(m.Content, scalar(k), v) }
	if len(e.Tags) > 0 {
		add("tags", flowSeq(e.Tags))
	}
	if len(e.Aliases) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, a := range e.Aliases {
			seq.Content = append(seq.Content, scalar(a))
		}
		add("aliases", seq)
	}
	if len(e.Anchors) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, a := range e.Anchors {
			seq.Content = append(seq.Content, anchorNode(a))
		}
		add("anchors", seq)
	}
	if len(links) > 0 {
		lm := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		for _, rel := range linkOrder {
			var ids []string
			for _, l := range links {
				if l.Relation == rel {
					ids = append(ids, l.To)
				}
			}
			sort.Strings(ids)
			if len(ids) > 0 {
				lm.Content = append(lm.Content, scalar(rel), flowSeq(ids))
			}
		}
		add("links", lm)
	}
	if e.Tier == "dormant" {
		add("dormant", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	}
	if e.DecidedBy != "" {
		add("decided_by", scalar(e.DecidedBy))
	}
	if e.DecidedAt != "" {
		add("decided_at", scalar(e.DecidedAt))
	}
	if e.DistinctReason != "" {
		add("distinct_reason", scalar(e.DistinctReason))
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// historyAnchors turns a versions row's anchors_json (anchor rows) into the anchors as a file writes them, in order, each hash with its kind. These are past states, never re-checked, so a file, range or url hash is sha256: and a folder hash keeps its old meaning as walk:. Text that is not a list of anchors is kept as it is.
func historyAnchors(raw string) json.RawMessage {
	var rows []struct {
		Type       string `json:"type"`
		Path       string `json:"path_or_url"`
		RangeStart int    `json:"range_start"`
		RangeEnd   int    `json:"range_end"`
		Hash       string `json:"hash"`
		FetchedAt  string `json:"fetched_at"`
		Extra      string `json:"extra"`
	}
	if strings.TrimSpace(raw) == "" {
		return json.RawMessage("[]")
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		b, _ := json.Marshal(raw)
		return b
	}
	var out bytes.Buffer
	out.WriteByte('[')
	for i, r := range rows {
		if i > 0 {
			out.WriteByte(',')
		}
		a := Anchor{Type: r.Type, Path: r.Path, Start: r.RangeStart, End: r.RangeEnd, Hash: r.Hash, Extra: r.Extra}
		kv := [][2]string{}
		switch {
		case r.Type == "produced_by":
			kv = append(kv, [2]string{"produced_by", r.Path}, [2]string{"head", r.Hash})
		default:
			kv = append(kv, [2]string{r.Type, anchorValue(a)})
			if _, hashed := doc.HashKinds[r.Type]; hashed && r.Hash != "" {
				kind := "sha256:"
				if r.Type == "dir" {
					kind = "walk:"
				}
				kv = append(kv, [2]string{"hash", kind + r.Hash})
			}
			if r.Type == "url" && r.FetchedAt != "" {
				kv = append(kv, [2]string{"fetched", r.FetchedAt})
			}
		}
		out.WriteByte('{')
		for j, p := range kv {
			if j > 0 {
				out.WriteByte(',')
			}
			k, _ := json.Marshal(p[0])
			v, _ := json.Marshal(p[1])
			out.Write(k)
			out.WriteByte(':')
			out.Write(v)
		}
		out.WriteByte('}')
	}
	out.WriteByte(']')
	return out.Bytes()
}

// canonical re-marshals a JSON body with sorted keys so two spellings of one document compare equal.
func canonical(raw string) (string, error) {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// built is one entry as files.
type built struct {
	Entry   []byte
	Confirm []byte // empty when the entry has no confirmation to record
}

// build renders an entry and its confirmation lines. A returned error says why the format cannot hold the entry.
func build(e Entry, links []Link) (*built, error) {
	if e.Kind == "" || e.Sign == "" || e.Title == "" || e.ReadWhen == "" {
		return nil, fmt.Errorf("kind, sign, title or read_when is empty")
	}
	md, err := markdown.ToMarkdown(json.RawMessage(e.BodyJSON))
	if err != nil {
		return nil, fmt.Errorf("body: %v", err)
	}
	fm, err := frontMatter(e, links)
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(md)
	var out bytes.Buffer
	out.WriteString("---\n")
	out.Write(fm)
	out.WriteString("---\n")
	if body != "" {
		out.WriteString(body + "\n")
	}
	b := &built{Entry: out.Bytes()}
	d, _ := doc.Parse(".trail/entries/"+e.ID+".md", b.Entry)
	if d != nil && d.Body != body {
		return nil, fmt.Errorf("body does not survive its place after the front matter")
	}
	if baseTier(e) == "verified" {
		b.Confirm, err = confirmLines(e, doc.TextHash(e.Title, e.ReadWhen, "", body), body)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

// baseTier is the trust an entry had before anchors or dormancy changed what its tier shows.
func baseTier(e Entry) string {
	switch e.Tier {
	case "verified", "provisional":
		return e.Tier
	case "stale":
		if e.TierBeforeStale != "" {
			return e.TierBeforeStale
		}
	case "dormant":
		if e.TierBeforeStale != "" {
			return e.TierBeforeStale
		}
		if e.PromotedBy != "" {
			return "verified"
		}
	}
	return "provisional"
}

// promotersRecoverable says whether the recorded confirm events are enough to write the lines that give promoted_by back.
func promotersRecoverable(e Entry) bool {
	switch e.PromotedBy {
	case "agents":
		return len(e.AgentConfirms) >= 2
	}
	return true
}

func seenMap(e Entry) map[string]string {
	seen := map[string]string{}
	for _, a := range e.Anchors {
		switch a.Type {
		case "file", "dir", "range", "url":
			if a.FileHash != "" {
				seen[anchorValue(a)] = a.FileHash
			}
		}
	}
	return seen
}

func confirmLines(e Entry, text, _ string) ([]byte, error) {
	var lines []confirmLine
	seen := seenMap(e)
	at := e.UpdatedAt
	switch {
	case e.PromotedBy == "user":
		if e.UserConfirmAt != "" {
			at = e.UserConfirmAt
		}
		lines = append(lines, confirmLine{"*", text, "user:unknown", at, seen, true})
	case e.PromotedBy == "agents" && len(e.AgentConfirms) >= 2:
		for _, s := range e.AgentConfirms {
			lines = append(lines, confirmLine{"*", text, "agent:" + s.ID, s.At, seen, true})
		}
	default:
		// verified, with no promoter that the events still name
		lines = append(lines, confirmLine{"*", text, "export", at, seen, true})
	}
	var buf bytes.Buffer
	for _, l := range lines {
		b, err := json.Marshal(l)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}
