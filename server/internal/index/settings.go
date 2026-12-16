package index

import (
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

const settingsPath = ".trail/settings.yml"

// Settings is what a checkout commits in .trail/settings.yml that this version reads.
type Settings struct {
	Format int    // the `format:` line, 1 when absent; above doc.Format the checkout is read for what this version knows and never written
	Store  string // "files" once the map lives in these files, "" while a database holds it

	Docs     []string // folders of plain Markdown read in place, repo-relative, clean, no trailing slash
	BashGate bool     // false when `bash_gate: false`: the shell-read hook denies nothing

	RoadmapNowCap  int // most roadmap items in the now lane, default 3
	RoadmapNextCap int // most in the next lane, default 8
	FanOutCap      int // most edges a sign holds, 0 for the server's default of 8

	// Numbers holds the database settings that moved here (fan_out_cap, the thresholds, cap_<kind>_words) as written; see Number.
	Numbers map[string]float64
}

// Number is the setting key from settings.yml, else def.
func (st Settings) Number(key string, def float64) float64 {
	if v, ok := st.Numbers[key]; ok {
		return v
	}
	return def
}

// reservedSettings are keys of the database's settings table that move to settings.yml. The write path of a files checkout reads fan_out_cap, search_threshold, duplicate_threshold, paraphrase_threshold and cap_<kind>_words; the others are accepted and not used yet.
var reservedSettings = map[string]bool{"fan_out_cap": true, "search_threshold": true, "duplicate_threshold": true, "paraphrase_threshold": true, "open_gap_cap": true, "dismiss_cap": true, "coverage_limit": true, "coverage_limit_max": true, "coverage_window_days": true, "coverage_dir_max": true}

// LoadSettings reads .trail/settings.yml. A missing file is the zero value with the gate on, at format 1. A bad value is a problem with its line and the rest of the file still counts. A key this version does not know is an error at format 1 and a warning at a newer format, which may define it.
func LoadSettings(root string) (Settings, []doc.Problem) {
	st := Settings{Format: 1, BashGate: true, RoadmapNowCap: 3, RoadmapNextCap: 8}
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
		if k, v := m.Content[i], m.Content[i+1]; k.Value == "format" {
			n, ok := wholeNumber(v)
			if !ok {
				bad(v.Line, "bad_setting", "format must be a whole number above 0, such as format: 1")
				continue
			}
			st.Format = n
			if n > doc.Format {
				ps = append(ps, doc.Problem{Path: settingsPath, Line: v.Line, Rule: "newer_format", Severity: doc.Warning,
					Msg: fmt.Sprintf("format %d is newer than this Trails, which reads format %d: what it knows is read, the rest is reported, and nothing is written until Trails is updated", n, doc.Format)})
			}
		}
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		switch k.Value {
		case "format":
		case "store":
			if v.Kind != yaml.ScalarNode || v.Value != "files" {
				bad(v.Line, "bad_setting", "store must be files; delete the line to leave the map in the database")
				continue
			}
			st.Store = v.Value
		default:
			if strings.HasPrefix(k.Value, "cap_") && strings.HasSuffix(k.Value, "_words") || reservedSettings[k.Value] {
				f, err := strconv.ParseFloat(v.Value, 64)
				if v.Kind != yaml.ScalarNode || err != nil || f < 0 {
					bad(v.Line, "bad_setting", k.Value+" must be a number of 0 or more")
					continue
				}
				if st.Numbers == nil {
					st.Numbers = map[string]float64{}
				}
				st.Numbers[k.Value] = f
				if k.Value == "fan_out_cap" && f >= 1 {
					st.FanOutCap = int(f)
				}
				continue
			}
			sev := doc.Error
			msg := "unknown setting " + strconv.Quote(k.Value)
			if st.Format > doc.Format {
				sev, msg = doc.Warning, msg+fmt.Sprintf(" (format %d is newer than this Trails, so it is not used)", st.Format)
			}
			ps = append(ps, doc.Problem{Path: settingsPath, Line: k.Line, Rule: "unknown_setting", Severity: sev, Msg: msg})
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

// wholeNumber reads a scalar of digits above 0.
func wholeNumber(v *yaml.Node) (int, bool) {
	n, err := strconv.Atoi(v.Value)
	if v.Kind != yaml.ScalarNode || err != nil || n < 1 || strings.TrimSpace(v.Value) != v.Value || strings.ContainsAny(v.Value, "+-") {
		return 0, false
	}
	return n, true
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
