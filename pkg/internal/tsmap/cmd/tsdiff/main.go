// Command tsdiff lists the TS test cases added, removed or retitled between
// two upstream commits, grouped by the Go directory that ports them: the work
// list of the next port.
//
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsdiff <old-commit> <new-commit>
//
// The checkout is only read (git ls-tree / cat-file).
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

func main() {
	if len(os.Args) != 3 || os.Getenv(tsmap.RepoEnv) == "" {
		fmt.Fprintf(os.Stderr, "usage: %s=<ai checkout> tsdiff <old-commit> <new-commit>\n", tsmap.RepoEnv)
		os.Exit(2)
	}
	if err := run(os.Getenv(tsmap.RepoEnv), os.Args[1], os.Args[2], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "tsdiff:", err)
		os.Exit(1)
	}
}

// run prints the case changes between two commits of the checkout at repo.
func run(repo, oldCommit, newCommit string, w io.Writer) error {
	var rows [2][]tsmap.Row
	for i, c := range []string{oldCommit, newCommit} {
		g, err := tsmap.NewGitSource(repo, c)
		if err != nil {
			return err
		}
		if rows[i], err = tsmap.ExtractRows(g); err != nil {
			return err
		}
	}
	tsmap.WriteDiff(w, oldCommit, newCommit, tsmap.DiffRows(rows[0], rows[1]))
	return nil
}
