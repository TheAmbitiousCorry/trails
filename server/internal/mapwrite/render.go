package mapwrite

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// keyOrder is where a key goes when an update adds it to front matter that lacks it, and the order a new file is written in: the export's order.
var keyOrder = []string{"kind", "sign", "title", "created", "read_when", "tags", "aliases", "anchors", "links", "dormant", "decided_by", "decided_at", "distinct_reason"}

var linkOrder = []string{"requires", "see_also", "supersedes", "conflicts_with"}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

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

// anchorNode is one anchor as a file writes it, with its hash kinded as doc.HashKinds says.
func anchorNode(a anchor.Anchor) *yaml.Node {
	switch a.Type {
	case "produced_by":
		return mapping(scalar("produced_by"), mapping(scalar("cmd"), scalar(a.PathOrURL), scalar("head"), scalar(a.Hash)))
	case "commit":
		return mapping(scalar("commit"), scalar(a.Hash))
	case "transcript":
		return mapping(scalar("transcript"), scalar(a.Extra))
	}
	value := a.PathOrURL
	switch a.Type {
	case "range":
		value = fmt.Sprintf("%s:%d-%d", a.PathOrURL, a.RangeStart, a.RangeEnd)
	case "dir":
		value = strings.TrimSuffix(a.PathOrURL, "/")
	}
	n := mapping(scalar(a.Type), scalar(value))
	if a.Hash != "" {
		n.Content = append(n.Content, scalar("hash"), scalar(a.Hash))
	}
	if a.Type == "url" && a.FetchedAt != "" {
		n.Content = append(n.Content, scalar("fetched"), scalar(a.FetchedAt))
	}
	return n
}

func anchorsNode(as []anchor.Anchor) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, a := range as {
		seq.Content = append(seq.Content, anchorNode(a))
	}
	return seq
}

func linksNode(links map[string][]string) *yaml.Node {
	lm := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	for _, rel := range linkOrder {
		ids := append([]string{}, links[rel]...)
		sort.Strings(ids)
		if len(ids) > 0 {
			lm.Content = append(lm.Content, scalar(rel), flowSeq(ids))
		}
	}
	if len(lm.Content) == 0 {
		return nil
	}
	return lm
}

// front is a file's front matter as a yaml mapping, kept with its comments and key order, and the text after it exactly as written.
type front struct {
	doc  *yaml.Node
	m    *yaml.Node
	rest string // everything after the closing ---\n
}

// splitFront reads a file the way doc.Parse does: a --- line, the yaml, a closing --- line, the body.
func splitFront(src []byte) (*front, error) {
	text := strings.TrimPrefix(string(src), "\xef\xbb\xbf")
	lines := strings.SplitAfter(text, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t\r\n") != "---" {
		return nil, fmt.Errorf("the file does not start with a --- front matter block")
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t\r\n") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, fmt.Errorf("the front matter block is never closed with ---")
	}
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "")), &n); err != nil {
		return nil, err
	}
	if len(n.Content) == 0 || n.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("the front matter is not a set of key: value lines")
	}
	return &front{doc: &n, m: n.Content[0], rest: strings.Join(lines[end+1:], "")}, nil
}

func newFront() *front {
	m := mapping()
	return &front{doc: &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{m}}, m: m}
}

// set replaces key's value, keeping the key line and its comments where they are, or adds the key after the keys keyOrder puts before it. A nil value removes the key.
func (f *front) set(key string, v *yaml.Node) {
	for i := 0; i+1 < len(f.m.Content); i += 2 {
		if f.m.Content[i].Value == key {
			if v == nil {
				// a comment above a removed key is someone's text: it stays, above the next key
				if c := f.m.Content[i].HeadComment; c != "" && i+2 < len(f.m.Content) {
					next := f.m.Content[i+2]
					next.HeadComment = strings.TrimSpace(c + "\n" + next.HeadComment)
				}
				f.m.Content = append(f.m.Content[:i:i], f.m.Content[i+2:]...)
				return
			}
			old := f.m.Content[i+1]
			v.LineComment, v.HeadComment, v.FootComment = old.LineComment, old.HeadComment, old.FootComment
			f.m.Content[i+1] = v
			return
		}
	}
	if v == nil {
		return
	}
	at := len(f.m.Content)
	rank := indexOf(keyOrder, key)
	for i := 0; i+1 < len(f.m.Content); i += 2 {
		if r := indexOf(keyOrder, f.m.Content[i].Value); r > rank && rank >= 0 {
			at = i
			break
		}
	}
	f.m.Content = append(f.m.Content[:at], append([]*yaml.Node{scalar(key), v}, f.m.Content[at:]...)...)
}

func (f *front) setStr(key, v string) {
	if v == "" {
		f.set(key, nil)
		return
	}
	f.set(key, scalar(v))
}

func (f *front) setList(key string, vs []string) {
	if len(vs) == 0 {
		f.set(key, nil)
		return
	}
	f.set(key, flowSeq(vs))
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// bytes is the file: front matter, then the body text as kept or given.
func (f *front) bytes() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f.doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return []byte("---\n" + buf.String() + "---\n" + f.rest), nil
}

// bodyText is a body as the file holds it after the front matter.
func bodyText(md string) string {
	md = strings.TrimSpace(md)
	if md == "" {
		return ""
	}
	return md + "\n"
}

// parseClean parses a rendered file and refuses it when it has an error problem, so nothing this package writes fails trails check.
func parseClean(rel string, b []byte) (*doc.Doc, error) {
	d, ps := doc.Parse(rel, b)
	for _, p := range ps {
		if p.Severity == doc.Error {
			return nil, fmt.Errorf("the file Trails would write does not pass check (%s: %s); nothing was written", p.Rule, p.Msg)
		}
	}
	return d, nil
}
