package bus

import (
	"regexp"
	"strings"
)

// DefaultLight is the programs a command may be made of and still not be worth watching: they read, list, move or print, and none of them loads a machine.
var DefaultLight = []string{
	"ls", "cat", "head", "tail", "echo", "printf", "cd", "pushd", "popd", "pwd",
	"grep", "egrep", "fgrep", "rg", "sed", "awk", "cut", "sort", "uniq", "wc", "tr", "tee", "column", "nl",
	"find", "fd", "stat", "file", "du", "df", "tree", "which", "whereis", "type",
	"test", "[", "true", "false", ":",
	"mkdir", "rmdir", "touch", "cp", "mv", "rm", "ln", "chmod", "chown",
	"basename", "dirname", "realpath", "readlink", "date", "sleep",
	"git", "gh", "jq", "yq", "diff", "cmp", "xxd", "od", "less", "more",
	"ps", "pgrep", "kill", "pkill", "lsof", "ss", "id", "whoami", "uname", "hostname",
	"export", "unset", "set", "alias", "read", "wait", "exit", "return", "shift", "local", "declare",
	"curl", "wget", "trails",
}

// shellWords open or close a shell construct and run nothing themselves.
var shellWords = map[string]bool{"for": true, "esac": true, "done": true, "fi": true, "}": true, ")": true, "select": true, "function": true, "[[": true, "((": true}

// shellPrefixes come before a command without being it.
var shellPrefixes = map[string]bool{"(": true, "{": true, "!": true, "do": true, "then": true, "else": true, "elif": true, "if": true, "while": true, "until": true, "time": true}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// uncommented returns a shell line with every comment blanked to spaces, so that offsets stand and a quote mark inside a comment opens nothing, and says whether a quote is still open at its end.
func uncommented(line string) (string, bool) {
	out := []byte(line)
	quote := byte(0)
	for i := 0; i < len(out); i++ {
		c := out[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			i++
		case '\'', '"':
			quote = c
		case '#':
			if i == 0 || strings.IndexByte(" \t\n;&|(", out[i-1]) >= 0 {
				for ; i < len(out) && out[i] != '\n'; i++ {
					out[i] = ' '
				}
				i--
			}
		}
	}
	return string(out), quote != 0
}

// segment is one command of a shell line, and the operator that ends it.
type segment struct {
	text, op string
	// end is the offset in the line just past op.
	end int
}

// segments cuts a shell line into its commands at ; & | && || and newlines outside quotes. It does not look inside $( ), which Light refuses whole.
func segments(line string) []segment {
	line, _ = uncommented(line)
	var out []segment
	start, quote := 0, byte(0)
	cut := func(at int, op string) {
		out = append(out, segment{text: strings.TrimSpace(line[start:at]), op: op, end: at + len(op)})
		start = at + len(op)
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		next := byte(0)
		if i+1 < len(line) {
			next = line[i+1]
		}
		prev := byte(0)
		if i > 0 {
			prev = line[i-1]
		}
		switch c {
		case '\\':
			i++
		case '\'', '"':
			quote = c
		case ';', '\n':
			cut(i, string(c))
		case '&':
			switch {
			case next == '&':
				cut(i, "&&")
				i++
			case prev == '>' || prev == '<' || next == '>':
				// Part of a redirection, as in 2>&1 and &>file.
			default:
				cut(i, "&")
			}
		case '|':
			switch {
			case next == '|':
				cut(i, "||")
				i++
			case prev == '>':
				// >| is a redirection.
			default:
				cut(i, "|")
			}
		}
	}
	if rest := strings.TrimSpace(line[min(start, len(line)):]); rest != "" {
		out = append(out, segment{text: rest, end: len(line)})
	}
	return out
}

// fields splits a command at whitespace outside quotes and leaves each field as written.
func fields(s string) []string {
	var out []string
	start, quote := -1, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == ' ' || c == '\t' {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
		switch c {
		case '\\':
			i++
		case '\'', '"':
			quote = c
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

// program is the program a command's fields run: the first that is not a shell prefix or a VAR=value, with any ( or { opening it taken off. It is "" for a command that runs none.
func program(f []string) string {
	for _, w := range f {
		w = strings.TrimLeft(w, "({")
		if w == "" || shellPrefixes[w] || assignment.MatchString(w) {
			continue
		}
		return w
	}
	return ""
}

// unread are the constructs whose insides this reading does not follow: a command substitution, a process substitution, a here-document and a $'...' string. A line with one is never called light.
var unread = []string{"$(", "`", "<(", ">(", "<<", "$'"}

// lightLine says every command of a shell line runs a program in light, so nothing in it can load the machine. It errs towards false: a line with a construct this reading does not follow, a quote left open, a `case`, or a `find` that runs a program is not light.
func lightLine(line string, light map[string]bool) bool {
	clean, open := uncommented(line)
	if open {
		return false
	}
	for _, mark := range unread {
		if strings.Contains(clean, mark) {
			return false
		}
	}
	for _, seg := range segments(clean) {
		f := fields(seg.text)
		name := program(f)
		if name == "" || shellWords[name] {
			continue
		}
		if !light[name] {
			return false
		}
		if name == "find" || name == "fd" {
			for _, w := range f {
				if w == "-exec" || w == "-execdir" || w == "-ok" || w == "-okdir" || w == "-x" || w == "--exec" || w == "-X" || w == "--exec-batch" {
					return false
				}
			}
		}
	}
	return true
}

// withoutHereDocs returns a shell line with the body of every here-document taken out, down to and with the line that ends it: a body is text handed to a program, and reading it as commands makes a rule match a word in a script. A `<<` whose end line never comes is left as written, which is also what keeps a shift in arithmetic whole.
func withoutHereDocs(line string) string {
	if !strings.Contains(line, "<<") {
		return line
	}
	type doc struct {
		end  string
		tabs bool
	}
	var out strings.Builder
	var pending []doc
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(line) {
				out.WriteByte(c)
				i++
				c = line[i]
			} else if c == quote {
				quote = 0
			}
			out.WriteByte(c)
			continue
		}
		switch c {
		case '\\':
			out.WriteByte(c)
			if i+1 < len(line) {
				i++
				out.WriteByte(line[i])
			}
			continue
		case '\'', '"':
			quote = c
		case '#':
			if i == 0 || strings.IndexByte(" \t\n;&|(", line[i-1]) >= 0 {
				j := i
				for j < len(line) && line[j] != '\n' {
					j++
				}
				out.WriteString(line[i:j])
				i = j - 1
				continue
			}
		case '<':
			if strings.HasPrefix(line[i:], "<<") && !strings.HasPrefix(line[i:], "<<<") && (i == 0 || line[i-1] != '<') {
				j := i + 2
				tabs := j < len(line) && line[j] == '-'
				if tabs {
					j++
				}
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				k := j
				for k < len(line) && strings.IndexByte(" \t\n;&|()<>", line[k]) < 0 {
					k++
				}
				if end := strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(line[j:k]); end != "" {
					pending = append(pending, doc{end: end, tabs: tabs})
				}
				out.WriteString(line[i:k])
				i = k - 1
				continue
			}
		case '\n':
			out.WriteByte(c)
			at := i + 1
			for _, d := range pending {
				found := false
				for p := at; p <= len(line); {
					q := strings.IndexByte(line[p:], '\n')
					stop := len(line)
					if q >= 0 {
						stop = p + q
					}
					text := line[p:stop]
					if d.tabs {
						text = strings.TrimLeft(text, "\t")
					}
					if text == d.end {
						at, found = min(stop+1, len(line)), true
						break
					}
					if q < 0 {
						break
					}
					p = stop + 1
				}
				if !found {
					return line
				}
			}
			pending = nil
			i = at - 1
			continue
		}
		out.WriteByte(c)
	}
	if len(pending) > 0 {
		return line
	}
	return out.String()
}
