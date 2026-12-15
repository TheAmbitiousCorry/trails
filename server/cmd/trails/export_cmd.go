package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/TheAmbitiousCorry/trails/internal/export"
)

// runExport is `trails export`: write an old project database out as files under .trail/. A dry run unless --apply.
func runExport(args []string, stdout, stderr io.Writer) int {
	var apply, noHistory bool
	var home string
	repo, _, ok := docFlags("export", args, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&apply, "apply", false, "back the database up and write the files; without it nothing is written")
		fs.BoolVar(&noHistory, "no-history", false, "leave each entry's earlier versions out of .trail/history/entry/; they stay in the backup")
		fs.StringVar(&home, "home", trailsHome(), "Trail home (default $TRAILS_HOME, else ~/.trail)")
	})
	if !ok {
		return 2
	}
	repo, err := findRepo(repo)
	if err != nil {
		fmt.Fprintln(stderr, "trails export:", err)
		return 1
	}
	if home == "" {
		fmt.Fprintln(stderr, "trails export: no Trail home: set TRAILS_HOME or pass --home")
		return 1
	}
	if fi, err := os.Stat(home); err != nil || !fi.IsDir() {
		fmt.Fprintf(stderr, "trails export: %s is not a directory, so there is no database to export\n", home)
		return 1
	}
	// Hold the home for the whole run so a server cannot start between the check and the last write.
	lock, got, err := lockHome(home)
	if err != nil {
		fmt.Fprintln(stderr, "trails export:", err)
		return 1
	}
	if !got {
		fmt.Fprintf(stderr, "trails export: a server holds %s; stop it first, the database must not change while it is read\n", home)
		return 1
	}
	defer lock.Close()
	if addr, pid, ok := readServerFile(home); ok && answers(addr) {
		fmt.Fprintf(stderr, "trails export: a server holds %s at %s (pid %d); stop it first\n", home, addr, pid)
		return 1
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	rep, err := export.Run(ctx, export.Options{Repo: repo, Home: filepath.Clean(home), Apply: apply, NoHistory: noHistory})
	if err != nil {
		fmt.Fprintln(stderr, "trails export:", err)
		return 1
	}
	rep.Print(stdout)
	if rep.Blocked() || rep.Incomplete() {
		return 1
	}
	return 0
}
