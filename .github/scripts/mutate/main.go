// mutate is the nightly mutation job (W16). It applies a fixed list of
// targeted mutants (operator flips, removed if-guards, off-by-one bounds) to a
// temp copy of the module, one at a time, and runs the test packages named for
// the mutated code. A mutant that survives, because every test passed, fails
// the job and is printed with the suite that should have caught it.
//
//	go run ./.github/scripts/mutate list           (MUTATE_ALL=1: ignore the per-target caps)
//	go run ./.github/scripts/mutate run [-sample N] [-seed S] [-only SUBSTR] [-allow FILE] [-keep]
//
// Mutants come from targets.go (file, functions, test packages); they are read
// off the parse tree, so a target whose function was renamed fails the job
// instead of vanishing. An equivalent mutant (one that cannot change any
// behavior) goes in allow.tsv with the reason; an allow-list entry that
// matches no mutant fails the job too.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: mutate list | run [flags]")
		os.Exit(2)
	}
	root, err := moduleRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ignoreMax := os.Getenv("MUTATE_ALL") != ""
	all, full, err := Lists(root, Targets, ignoreMax)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "list":
		for _, m := range all {
			fmt.Println(m.ID)
		}
		fmt.Fprintf(os.Stderr, "%d mutants\n", len(all))
	case "run":
		os.Exit(runCmd(root, all, full, os.Args[2:]))
	default:
		fmt.Fprintln(os.Stderr, "usage: mutate list | run [flags]")
		os.Exit(2)
	}
}

func runCmd(root string, all, full []Mutant, args []string) int {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	sample := fs.Int("sample", 0, "run only this many mutants, spread over every target (0: all)")
	seed := fs.Int64("seed", 1, "offset of the sample")
	only := fs.String("only", "", "run only mutants whose id contains this text")
	idsFile := fs.String("ids", "", "run only the mutants whose exact id is a line of this file (after a run: the survivors)")
	allowFile := fs.String("allow", filepath.Join(root, ".github", "scripts", "mutate", "allow.tsv"), "allow-list of equivalent mutants")
	keep := fs.Bool("keep", false, "keep the temp copy of the module")
	_ = fs.Parse(args)

	f, err := os.Open(*allowFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		return 2
	}
	allow, err := ParseAllow(f)
	_ = f.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		return 2
	}
	sel := all
	if *only != "" {
		sel = nil
		for _, m := range all {
			if strings.Contains(m.ID, *only) {
				sel = append(sel, m)
			}
		}
	}
	if *idsFile != "" {
		b, err := os.ReadFile(*idsFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "mutate:", err)
			return 2
		}
		sel = ByIDs(sel, strings.Split(string(b), "\n"))
	}
	sel = Sample(sel, *sample, *seed)
	tmp, err := os.MkdirTemp("", "mutate-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		return 2
	}
	if !*keep {
		defer func() { _ = os.RemoveAll(tmp) }()
	}
	if err := CopyModule(root, tmp); err != nil {
		fmt.Fprintln(os.Stderr, "mutate: copying the module:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	n := 0
	outs, err := RunMutants(ctx, tmp, sel, GoTest, func(o Outcome) {
		n++
		fmt.Printf("[%d/%d] %-8s %s\n", n, len(sel), o.Result, o.Mutant.Describe())
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		return 2
	}
	v := Judge(outs, full, allow)
	for _, line := range v.Failures {
		fmt.Println(line)
	}
	for _, id := range v.Stale {
		fmt.Printf("STALE allow-list entry (matches no mutant): %s\n", id)
	}
	fmt.Printf("mutants run %d of %d: killed %d, survived %d, equivalent (allowed) %d, did not compile %d\n",
		len(outs), len(all), v.Killed, v.Survived, v.Allowed, v.Invalid)
	if v.Failed() {
		return 1
	}
	return 0
}

// moduleRoot finds the directory holding go.mod, above the working directory.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod above the working directory")
		}
		dir = parent
	}
}
