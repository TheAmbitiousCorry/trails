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
	"export", "unset", "set", "source", ".", "alias", "read", "wait", "exit", "return", "shift", "local", "declare",
	"curl", "wget", "trails",
}

// shellWords open or close a shell construct and run nothing themselves.
var shellWords = map[string]bool{"for": true, "case": true, "esac": true, "done": true, "fi": true, "}": true, ")": true, "select": true, "function": true, "[[": true, "((": true}

// shellPrefixes come before a command without being it.
var shellPrefixes = map[string]bool{"(": true, "{": true, "!": true, "do": true, "then": true, "else": true, "elif": true, "if": true, "while": true, "until": true, "time": true}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// segment is one command of a shell line, and the operator that ends it.
type segment struct {
	text, op string
	// end is the offset in the line just past op.
	end int
}

// segments cuts a shell line into its commands at ; & | && || and newlines outside quotes. It does not look inside $( ), which Light refuses whole.
func segments(line string) []segment {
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

// lightLine says every command of a shell line runs a program in light, so nothing in it can load the machine. A line that runs a command inside $( ), backquotes or <( ) is not light: what runs there is not read.
func lightLine(line string, light map[string]bool) bool {
	if strings.Contains(line, "$(") || strings.Contains(line, "`") || strings.Contains(line, "<(") {
		return false
	}
	for _, seg := range segments(line) {
		name := program(fields(seg.text))
		if name == "" || shellWords[name] || strings.HasPrefix(name, "#") {
			continue
		}
		if !light[name] {
			return false
		}
	}
	return true
}
