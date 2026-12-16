package hook

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/index"
	"os"
	"path/filepath"
)

// orient is what an agent in a checkout on files is told at the start: where the map is, the commands that find the right file, and how many files under .trail/ wait to be committed. It is "" for a checkout whose map is not files, so a repo that never moved hears what it heard before.
func orient(root, runtimeID string) string {
	if root == "" {
		return ""
	}
	if st, _ := index.LoadSettings(root); st.Store != "files" {
		return ""
	}
	s := "Trails: this repo keeps its map in files under .trail/, committed with the code. Find the right file with `trails search <words>`, print it with `trails read <id>`, see what names a code file with `trails look --path <file>`"
	if _, err := os.Stat(filepath.Join(root, ".trail", "index.md")); err == nil {
		s += "; .trail/index.md lists every document"
	}
	s += ". "
	if runtimeID != "" {
		s += "A `trails read` counts as a read for this session when it carries `--session " + runtimeID + "`, once session_start has opened it, but a confirm needs a read with the MCP read tool. "
	}
	s += "Confirm and write through the MCP; never edit .trail/confirm/ or .trail/exports.jsonl by hand."
	if n := uncommitted(root); n > 0 {
		s += " " + strconv.Itoa(n) + " file" + map[bool]string{true: "", false: "s"}[n == 1] + " under .trail/ " + map[bool]string{true: "is", false: "are"}[n == 1] + " uncommitted: commit " + map[bool]string{true: "it", false: "them"}[n == 1] + " with the code."
	}
	return s
}

// uncommitted counts the files under .trail/ that git shows as changed or new; 0 when git cannot say.
func uncommitted(root string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain", "-uall", "--", ".trail").Output()
	if err != nil {
		return 0
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return 0
	}
	return len(strings.Split(text, "\n"))
}
