package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/hook"
)

// runHook handles `trails hook <event>` for Claude Code: the payload comes on stdin and the answer, when there is one, is one line of JSON on stdout. It reads the checkout's files and needs no server. On any failure it prints nothing to stdout and exits 1, so the shell stub in front of it lets the call through; an exit 2 would read as a block.
func runHook(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: trails hook <subagent-start|pre-read|bash-read|guard>   (the hook payload on stdin)")
		return 1
	}
	in, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		fmt.Fprintln(stderr, "trails hook:", err)
		return 1
	}
	cwd, _ := os.Getwd()
	out, err := hook.Run(args[0], in, hook.Env{
		Home:       trailsHome(),
		ProjectDir: os.Getenv("CLAUDE_PROJECT_DIR"),
		Cwd:        cwd,
		GateOff:    strings.EqualFold(os.Getenv("TRAILS_GATE"), "off"),
	})
	if err != nil {
		fmt.Fprintln(stderr, "trails hook:", err)
		return 1
	}
	if out != "" {
		fmt.Fprintln(stdout, out)
	}
	return 0
}
