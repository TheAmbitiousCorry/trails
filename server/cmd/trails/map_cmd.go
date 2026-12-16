package main

import (
	"context"
	"fmt"
	"io"

	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
)

// runMv gives an entry, plan, roadmap item or decision a new id, and points every link to it at the new one.
func runMv(args []string, stdout, stderr io.Writer) int {
	repo, pos, ok := docFlags("mv", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) != 2 {
		fmt.Fprintln(stderr, "usage: trails mv [--repo R] <id or kind:id> <new id>")
		return 2
	}
	top, err := findRepo(repo)
	if err != nil {
		fmt.Fprintln(stderr, "trails mv:", err)
		return 2
	}
	res, err := mapwrite.Move(context.Background(), mapwrite.Env{Top: top}, pos[0], pos[1])
	if err != nil {
		fmt.Fprintln(stderr, "trails mv:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s is now %s; changed:\n", res.From, res.To)
	for _, f := range res.Files {
		fmt.Fprintln(stdout, "  "+f)
	}
	fmt.Fprintln(stdout, "Nothing is staged or committed: review with git status and commit the change.")
	return 0
}
