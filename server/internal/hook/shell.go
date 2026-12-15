package hook

import (
	"path"
	"strings"
)

// word is one shell word with the quoting already removed. glob is set when it holds an unquoted wildcard, expand when it holds an unquoted `$` or starts with an unquoted `~`: the hook cannot know what such a word becomes.
type word struct {
	text   string
	glob   bool
	expand bool
}

// tokenize splits a command into pipeline stages of words. It returns false for anything that is not one plain pipeline: a second command (`;`, `&&`, `||`, `&`, a newline), a group, a redirect or heredoc, a command substitution or an unterminated quote. Those are never read as a file read.
func tokenize(cmd string) ([][]word, bool) {
	var stages [][]word
	var cur []word
	var w []byte
	var gl, ex bool
	have := false
	flush := func() {
		if have {
			cur = append(cur, word{string(w), gl, ex})
		}
		w, gl, ex, have = nil, false, false, false
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch c {
		case ' ', '\t':
			flush()
		case '\n', ';', '&', '(', ')', '<', '>', '`', '{', '}':
			return nil, false
		case '|':
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				return nil, false
			}
			flush()
			if len(cur) == 0 {
				return nil, false
			}
			stages = append(stages, cur)
			cur = nil
		case '\'':
			j := strings.IndexByte(cmd[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			w = append(w, cmd[i+1:i+1+j]...)
			have = true
			i += j + 1
		case '"':
			have = true
			i++
			for ; i < len(cmd) && cmd[i] != '"'; i++ {
				switch cmd[i] {
				case '\\':
					if i+1 < len(cmd) && strings.IndexByte("\"\\$`", cmd[i+1]) >= 0 {
						i++
					}
					w = append(w, cmd[i])
				case '`':
					return nil, false
				case '$':
					if i+1 < len(cmd) && cmd[i+1] == '(' {
						return nil, false
					}
					ex = true
					w = append(w, '$')
				default:
					w = append(w, cmd[i])
				}
			}
			if i >= len(cmd) {
				return nil, false
			}
		case '\\':
			if i+1 >= len(cmd) {
				return nil, false
			}
			i++
			w = append(w, cmd[i])
			have = true
		case '$':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				return nil, false
			}
			ex = true
			w = append(w, c)
			have = true
		case '*', '?', '[':
			gl = true
			w = append(w, c)
			have = true
		case '~':
			if !have {
				ex = true
			}
			w = append(w, c)
			have = true
		default:
			w = append(w, c)
			have = true
		}
	}
	flush()
	if len(cur) == 0 {
		return nil, false
	}
	return append(stages, cur), true
}

var valueOpts = map[string]map[string]bool{
	"head": {"-n": true, "-c": true},
	"tail": {"-n": true, "-c": true},
	"bat":  {"-r": true, "-l": true, "-H": true, "--line-range": true, "--language": true, "--theme": true, "--highlight-line": true, "--style": true, "--tabs": true, "--terminal-width": true},
	"grep": {"-e": true, "-f": true, "-m": true, "-A": true, "-B": true, "-C": true, "-d": true, "-D": true, "--include": true, "--exclude": true, "--exclude-dir": true, "--max-count": true, "--regexp": true, "--file": true, "--after-context": true, "--before-context": true, "--context": true},
	"rg":   {"-e": true, "-f": true, "-g": true, "-t": true, "-T": true, "-A": true, "-B": true, "-C": true, "-m": true, "-j": true, "-M": true, "-r": true, "--glob": true, "--iglob": true, "--type": true, "--type-not": true, "--max-count": true, "--regexp": true, "--file": true, "--after-context": true, "--before-context": true, "--context": true, "--max-columns": true, "--threads": true, "--replace": true},
}

func init() {
	for _, n := range []string{"cat", "tac", "nl", "less", "more", "batcat"} {
		valueOpts[n] = map[string]bool{}
	}
	valueOpts["batcat"] = valueOpts["bat"]
	valueOpts["egrep"], valueOpts["fgrep"] = valueOpts["grep"], valueOpts["grep"]
}

// laterStages are the commands that may follow a pipe: they only filter what they are given.
var laterStages = map[string]bool{"head": true, "tail": true, "wc": true, "sort": true, "uniq": true, "cut": true, "tr": true, "nl": true, "fold": true, "column": true,
	"tac": true, "rev": true, "expand": true, "unexpand": true, "cat": true, "less": true, "more": true, "grep": true, "egrep": true, "fgrep": true, "rg": true, "sed": true, "awk": true}

// ReadOperands says whether cmd is a plain file read, and which operands it reads. A plain read is one pipeline whose first command is a known reader (cat, head, tail, less, more, bat, nl, tac, sed, awk, grep, rg) and whose later commands only filter (head, wc, sort, grep, and so on, sed and awk without side effects). A second command, a redirect, a heredoc, a substitution, `git`, `make`, `xargs`, an environment prefix, `sed -i` and an `awk` that can write all make it "not a read" (false). Operands with an unresolved wildcard, variable or `~` are dropped; the rest are returned as written, to be resolved against the working directory by the caller.
func ReadOperands(cmd string) ([]string, bool) {
	stages, ok := tokenize(cmd)
	if !ok {
		return nil, false
	}
	var ops []string
	for i, st := range stages {
		name := path.Base(st[0].text)
		if st[0].expand || st[0].glob || strings.Contains(st[0].text, "=") {
			return nil, false
		}
		if i == 0 {
			if _, known := valueOpts[name]; !known && name != "sed" && name != "awk" && name != "rg" {
				return nil, false
			}
		} else if !laterStages[name] {
			return nil, false
		}
		got, ok := stageOperands(name, st[1:])
		if !ok {
			return nil, false
		}
		if i == 0 {
			ops = got
		}
	}
	if ops == nil {
		ops = []string{}
	}
	return ops, true
}

// stageOperands returns the file operands of one command and false when the command can write.
func stageOperands(name string, args []word) ([]string, bool) {
	var pos []word
	hasScript := false // -e or -f given: every positional is a file
	dashdash := false
	vals := valueOpts[name]
	for i := 0; i < len(args); i++ {
		a := args[i]
		t := a.text
		if dashdash || t == "" || t[0] != '-' || t == "-" {
			pos = append(pos, a)
			continue
		}
		if t == "--" {
			dashdash = true
			continue
		}
		if writesFile(name, t) {
			return nil, false
		}
		switch name {
		case "sed":
			if t == "-i" || strings.HasPrefix(t, "--in-place") || (!strings.HasPrefix(t, "--") && strings.Contains(t[1:], "i")) {
				return nil, false
			}
			if t == "-e" || t == "-f" || t == "--expression" || t == "--file" {
				hasScript = true
				i++
				if t == "-e" || t == "--expression" {
					if i < len(args) && strings.ContainsAny(args[i].text, "we") && sedWrites(args[i].text) {
						return nil, false
					}
				}
			} else if strings.HasPrefix(t, "-e") || strings.HasPrefix(t, "--expression=") {
				hasScript = true
			}
			continue
		case "awk":
			if t == "-f" || t == "-v" || t == "-F" || t == "-e" {
				if t == "-f" || t == "-e" {
					hasScript = true
				}
				i++
			}
			continue
		case "grep", "egrep", "fgrep", "rg":
			if t == "-e" || t == "-f" || t == "--regexp" || t == "--file" || strings.HasPrefix(t, "--regexp=") || strings.HasPrefix(t, "--file=") || (strings.HasPrefix(t, "-e") && len(t) > 2 && !strings.HasPrefix(t, "--")) {
				hasScript = true
			}
		}
		if vals[t] {
			i++
		}
	}
	if name == "uniq" && len(pos) > 1 {
		return nil, false // the second operand is the file it writes
	}
	switch name {
	case "sed", "awk":
		if !hasScript {
			if len(pos) == 0 {
				return []string{}, true
			}
			prog := pos[0].text
			if name == "awk" && awkWrites(prog) || name == "sed" && sedWrites(prog) {
				return nil, false
			}
			pos = pos[1:]
		}
	case "grep", "egrep", "fgrep", "rg":
		if !hasScript && len(pos) > 0 {
			pos = pos[1:]
		}
	}
	var ops []string
	for _, p := range pos {
		if p.glob || p.expand {
			continue
		}
		ops = append(ops, p.text)
	}
	return ops, true
}

// awkWrites reports a program that can run a command, write a file or read another command's output.
func awkWrites(prog string) bool {
	return strings.Contains(prog, "system") || strings.Contains(prog, "getline") || strings.ContainsAny(prog, ">|")
}

// sedWrites reports a script with a write or execute command (`w`, `W`, `e`, and the `w` and `e` flags of `s`), whatever addresses or braces stand in front of it.
func sedWrites(script string) bool {
	i, n := 0, len(script)
	// skipDelimited moves past text up to the next unescaped d, from just after the opening d.
	skipDelimited := func(d byte) {
		for i < n && script[i] != d {
			if script[i] == '\\' {
				i++
			}
			i++
		}
		i++
	}
	skipLine := func() {
		for i < n && script[i] != '\n' {
			i++
		}
	}
	for i < n {
		c := script[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == ';' || c == '{' || c == '}' || c == '!' || c == ',' || c == '$' || c == '~' || c == '+' || (c >= '0' && c <= '9'):
			i++
		case c == '/':
			i++
			skipDelimited('/')
		case c == '\\' && i+1 < n:
			d := script[i+1]
			i += 2
			skipDelimited(d)
		case c == 'w' || c == 'W' || c == 'e':
			return true
		case c == 's' && i+1 < n:
			d := script[i+1]
			i += 2
			skipDelimited(d)
			skipDelimited(d)
			for i < n && script[i] != ';' && script[i] != '\n' && script[i] != '}' {
				if script[i] == 'w' || script[i] == 'e' {
					return true
				}
				i++
			}
		case c == 'y' && i+1 < n:
			d := script[i+1]
			i += 2
			skipDelimited(d)
			skipDelimited(d)
		case c == 'a' || c == 'i' || c == 'c' || c == 'r' || c == 'R' || c == 'b' || c == 't' || c == 'T' || c == 'l' || c == 'L' || c == 'q' || c == 'Q' || c == ':' || c == '#':
			skipLine()
		default:
			i++
		}
	}
	return false
}

// writesFile reports an option that makes a reader write a file or run another program: `sort -o`, `less -o` and `--log-file`, gawk's `-i inplace`, `rg --pre`.
func writesFile(name, opt string) bool {
	long := strings.HasPrefix(opt, "--")
	switch name {
	case "sort":
		return opt == "--output" || strings.HasPrefix(opt, "--output=") || (!long && strings.Contains(opt[1:], "o"))
	case "less", "more":
		return opt == "-o" || opt == "-O" || strings.HasPrefix(opt, "--log-file") || strings.HasPrefix(opt, "--LOG-FILE")
	case "awk":
		return opt == "-i" || strings.HasPrefix(opt, "--include") || opt == "-E"
	case "rg":
		return opt == "--pre" || strings.HasPrefix(opt, "--pre=")
	}
	return false
}
