package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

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

// runPrune lists the entries off their signs, or with --apply removes the named ones.
func runPrune(args []string, stdout, stderr io.Writer) int {
	var apply bool
	repo, pos, ok := docFlags("prune", args, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&apply, "apply", false, "remove the named entries; without it prune only lists")
	})
	if !ok {
		return 2
	}
	top, err := findRepo(repo)
	if err != nil {
		fmt.Fprintln(stderr, "trails prune:", err)
		return 2
	}
	env := mapwrite.Env{Top: top}
	if !apply {
		cs, err := mapwrite.PruneList(context.Background(), env)
		if err != nil {
			fmt.Fprintln(stderr, "trails prune:", err)
			return 1
		}
		for _, c := range cs {
			line := c.ID + ": " + c.Why
			if c.Blocked != "" {
				line += "; kept: " + c.Blocked
			}
			fmt.Fprintln(stdout, line)
		}
		fmt.Fprintf(stdout, "%d entries off their signs. trails prune --apply <id>... removes them; git keeps every removed file.\n", len(cs))
		return 0
	}
	if len(pos) == 0 {
		fmt.Fprintln(stderr, "trails prune --apply needs the ids to remove, from trails prune")
		return 2
	}
	files, err := mapwrite.Prune(context.Background(), env, pos)
	if err != nil {
		fmt.Fprintln(stderr, "trails prune:", err)
		return 1
	}
	for _, f := range files {
		fmt.Fprintln(stdout, "  "+f)
	}
	fmt.Fprintln(stdout, "Nothing is staged or committed: review with git status and commit the change.")
	return 0
}

// runSync finishes a change a crash left half done and removes what it left behind.
func runSync(args []string, stdout, stderr io.Writer) int {
	repo, pos, ok := docFlags("sync", args, stderr, nil)
	if !ok || len(pos) > 0 {
		if ok {
			fmt.Fprintln(stderr, "usage: trails sync [--repo R]")
		}
		return 2
	}
	top, err := findRepo(repo)
	if err != nil {
		fmt.Fprintln(stderr, "trails sync:", err)
		return 2
	}
	r, err := mapwrite.Sync(mapwrite.Env{Top: top})
	if err != nil {
		fmt.Fprintln(stderr, "trails sync:", err)
		return 1
	}
	switch {
	case r.Undone != "":
		fmt.Fprintf(stdout, "undid an interrupted %s: %s; ", r.Finished, r.Undone)
	case r.Finished != "":
		fmt.Fprintf(stdout, "finished an interrupted %s; ", r.Finished)
	default:
		fmt.Fprint(stdout, "no interrupted change; ")
	}
	fmt.Fprintf(stdout, "%d temporary files removed", r.Swept)
	if len(r.Reindexed) > 0 {
		fmt.Fprintf(stdout, "; regenerated the index: %s", strings.Join(r.Reindexed, ", "))
	}
	fmt.Fprintln(stdout)
	return 0
}
