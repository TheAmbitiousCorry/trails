package doc

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// TextHash is the hash a confirmation line carries as `text`: sha256 of the title, read_when, the kind's extra fields (see UnitHash) and body of one unit, one per line group, with trailing space cut from every line and each run of blank lines collapsed to one. A confirmation counts for a unit only while its `text` is the unit's current hash, so a changed word drops it and a re-wrapped blank line does not.
func TextHash(title, readWhen, extra, body string) string {
	var out []string
	blank := false
	for _, l := range strings.Split(title+"\n"+readWhen+"\n"+extra+"\n\n"+body, "\n") {
		l = strings.TrimRight(l, " \t\r")
		if l == "" {
			if blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		out = append(out, l)
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(strings.Join(out, "\n"))))
	return "sha256:" + hex.EncodeToString(sum[:])
}
