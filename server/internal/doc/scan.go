package doc

import (
	"regexp"
	"strings"
)

// SecretHit is one line the scanner flags.
type SecretHit struct {
	Line int // 1-based within the scanned text
	Kind string
}

var tokenPatterns = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"private key block", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"AWS access key id", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}`)},
	{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
	{"API secret key", regexp.MustCompile(`\bsk-[A-Za-z0-9]{20,}`)},
}

// assignment matches password, secret, token or key (with any prefix or suffix) set to a quoted or bare value.
var assignment = regexp.MustCompile(`(?i)(?:^|[^\w-])\w*(?:password|secret|token|key)\w*["']?\s*[:=]\s*["']?([A-Za-z0-9+_=\-]{16,})`)

// Scan reports each line of text that looks like a credential, one hit per line.
// The token patterns are anchored. The assignment form needs a value of 16 or more characters with a letter, a digit and at least 8 distinct characters, and a name that is not a hyphenated HTTP header, so a long label, an object path, a repeating test constant or the RFC WebSocket example key does not match. It is a net, not a guarantee.
func Scan(text string) []SecretHit {
	var hits []SecretHit
	for i, line := range strings.Split(text, "\n") {
		if k := scanLine(line); k != "" {
			hits = append(hits, SecretHit{Line: i + 1, Kind: k})
		}
	}
	return hits
}

func scanLine(line string) string {
	for _, p := range tokenPatterns {
		if p.re.MatchString(line) {
			return p.kind
		}
	}
	for _, m := range assignment.FindAllStringSubmatch(line, -1) {
		if hasLetter(m[1]) && hasDigit(m[1]) && distinct(m[1]) >= 8 {
			return "credential assignment"
		}
	}
	return ""
}

func hasLetter(s string) bool {
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func hasDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func distinct(s string) int {
	seen := map[rune]bool{}
	for _, r := range s {
		seen[r] = true
	}
	return len(seen)
}
