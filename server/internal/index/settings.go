package index

import (
	"os"
	"path"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

const settingsPath = ".trail/settings.yml"

// Settings is what a checkout commits in .trail/settings.yml that this version reads. Every other key is left alone.
type Settings struct {
	Docs     []string // folders of plain Markdown read in place, repo-relative, clean, no trailing slash
	BashGate bool     // false when `bash_gate: false`: the shell-read hook denies nothing

	RoadmapNowCap  int // most roadmap items in the now lane, default 3
	RoadmapNextCap int // most in the next lane, default 8
}

// LoadSettings reads .trail/settings.yml. A missing file is the zero value with the gate on. A bad value is a problem with its line and the rest of the file still counts.
func LoadSettings(root string) (Settings, []doc.Problem) {
	st := Settings{BashGate: true, RoadmapNowCap: 3, RoadmapNextCap: 8}
	b, err := os.ReadFile(root + "/" + settingsPath)
	if err != nil {
		return st, nil
	}
	var ps []doc.Problem
	bad := func(line int, rule, msg string) {
		if line < 1 {
			line = 1
		}
		ps = append(ps, doc.Problem{Path: settingsPath, Line: line, Rule: rule, Severity: doc.Error, Msg: msg})
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		line := 1
		if i := strings.Index(err.Error(), "line "); i >= 0 {
			fmtScan(err.Error()[i+5:], &line)
		}
		bad(line, "settings_yaml", strings.TrimPrefix(err.Error(), "yaml: "))
		return st, ps
	}
	if len(n.Content) == 0 || n.Content[0].Kind != yaml.MappingNode {
		return st, ps
	}
	m := n.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		switch k.Value {
		case "docs":
			if v.Kind != yaml.SequenceNode {
				bad(v.Line, "bad_setting", "docs must be a list of folders, such as docs: [docs/context]")
				continue
			}
			for _, it := range v.Content {
				dir := strings.TrimSpace(it.Value)
				if it.Kind != yaml.ScalarNode || dir == "" {
					bad(it.Line, "bad_setting", "docs holds an item that is not a folder name")
					continue
				}
				if why := doc.RepoPathProblem(dir); why != "" {
					bad(it.Line, "bad_setting", "docs folder "+dir+" "+why)
					continue
				}
				c := path.Clean(dir)
				if c == ".trail" || strings.HasPrefix(c, ".trail/") || c == ".git" || strings.HasPrefix(c, ".git/") {
					bad(it.Line, "bad_setting", "docs folder "+dir+" is Trails' own folder or git's, not a place for documents")
					continue
				}
				st.Docs = append(st.Docs, c)
			}
		case "roadmap_now_cap", "roadmap_next_cap":
			n, ok := 0, v.Kind == yaml.ScalarNode
			for _, c := range v.Value {
				if c < '0' || c > '9' || n > 1000 {
					ok = false
					break
				}
				n = n*10 + int(c-'0')
			}
			if !ok || v.Value == "" || n < 1 {
				bad(v.Line, "bad_setting", k.Value+" must be a whole number above 0")
				continue
			}
			if k.Value == "roadmap_now_cap" {
				st.RoadmapNowCap = n
			} else {
				st.RoadmapNextCap = n
			}
		case "bash_gate":
			switch strings.ToLower(v.Value) {
			case "false":
				st.BashGate = false
			case "true":
			default:
				bad(v.Line, "bad_setting", "bash_gate must be true or false")
			}
		}
	}
	return st, ps
}

func fmtScan(s string, n *int) {
	v := 0
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		v = v*10 + int(s[i]-'0')
		i++
	}
	if i > 0 {
		*n = v
	}
}
