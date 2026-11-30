package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// M5: fuzz targets run in CI for a few seconds each (pull requests) or a
// minute each (nightly). The targets are found with `go test -list`, so a
// new Fuzz function is picked up with no change here; with none, every
// command succeeds and the job has nothing to do.
//
//	fuzzplan matrix <seconds-per-target> <budget-minutes>   set outputs count and shards
//	fuzzplan run <shard> <shards> <seconds-per-target>      fuzz the targets of one shard
//
// Go runs one fuzz target per invocation, so each target is its own
// `go test -run '^$' -fuzz '^Name$' -fuzztime Ns <package>`. A shard holds at
// most budget/seconds targets, so no shard runs longer than the budget.

// FuzzTarget is one Fuzz function of one package.
type FuzzTarget struct {
	Pkg  string // import path
	Name string
}

var fuzzFunc = regexp.MustCompile(`(?m)^func Fuzz[A-Za-z0-9_]*\(`)

// fuzzDirs returns the directories under root with a _test.go file that
// declares a Fuzz function, relative to root with a "./" prefix. Directories
// inside another module (examples) are skipped.
func fuzzDirs(root string) ([]string, error) {
	var dirs []string
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".scratch", "testdata", "vendor":
				return filepath.SkipDir
			}
			if path != root {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || !fuzzFunc.Match(data) {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		rel = "./" + filepath.ToSlash(rel)
		if !seen[rel] {
			seen[rel] = true
			dirs = append(dirs, rel)
		}
		return nil
	})
	sort.Strings(dirs)
	return dirs, err
}

// ParseFuzzList parses the output of `go test -list '^Fuzz' <packages>`: the
// names of a package, then its "ok <import path> <time>" line.
func ParseFuzzList(output string) ([]FuzzTarget, error) {
	var out []FuzzTarget
	var names []string
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 0:
		case f[0] == "ok" && len(f) >= 2:
			for _, n := range names {
				out = append(out, FuzzTarget{Pkg: f[1], Name: n})
			}
			names = nil
		case f[0] == "?" || f[0] == "no":
			names = nil
		case len(f) == 1 && strings.HasPrefix(f[0], "Fuzz"):
			names = append(names, f[0])
		default:
			return nil, fmt.Errorf("unexpected line in go test -list output: %q", line)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pkg != out[j].Pkg {
			return out[i].Pkg < out[j].Pkg
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// findFuzzTargets lists every Fuzz target of the module at root.
func findFuzzTargets(root string) ([]FuzzTarget, error) {
	dirs, err := fuzzDirs(root)
	if err != nil || len(dirs) == 0 {
		return nil, err
	}
	cmd := exec.Command("go", append([]string{"test", "-list", "^Fuzz"}, dirs...)...)
	cmd.Dir = root
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go test -list: %v\n%s%s", err, out.String(), errb.String())
	}
	return ParseFuzzList(out.String())
}

// ShardCount is how many shards hold the targets so that no shard runs more
// than budgetMinutes at secondsPer each; zero targets need no shard.
func ShardCount(targets, secondsPer, budgetMinutes int) int {
	if targets == 0 {
		return 0
	}
	perShard := budgetMinutes * 60 / secondsPer
	if perShard < 1 {
		perShard = 1
	}
	return (targets + perShard - 1) / perShard
}

// ShardOf returns the targets of shard i of n (round robin over the sorted
// list, so a package's targets spread out).
func ShardOf(targets []FuzzTarget, i, n int) []FuzzTarget {
	var out []FuzzTarget
	for k, t := range targets {
		if k%n == i {
			out = append(out, t)
		}
	}
	return out
}

// fuzzArgs is the go test command line for one target.
func fuzzArgs(t FuzzTarget, seconds int) []string {
	return []string{"test", "-run", "^$", "-fuzz", "^" + t.Name + "$", "-fuzztime", strconv.Itoa(seconds) + "s", t.Pkg}
}

func atoi(name, s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer, got %q", name, s)
	}
	return n, nil
}

func setOutput(key, value string) {
	if path := os.Getenv("GITHUB_OUTPUT"); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			_, _ = fmt.Fprintf(f, "%s=%s\n", key, value)
			_ = f.Close()
		}
	}
}

func runFuzzPlan(args []string) (int, error) {
	if len(args) < 1 {
		return 2, fmt.Errorf("usage: fuzzplan matrix <seconds> <budget-minutes> | run <shard> <shards> <seconds>")
	}
	switch args[0] {
	case "matrix":
		if len(args) != 3 {
			return 2, fmt.Errorf("usage: fuzzplan matrix <seconds-per-target> <budget-minutes>")
		}
		secs, err := atoi("seconds", args[1])
		if err != nil || secs == 0 {
			return 2, fmt.Errorf("seconds must be a positive integer")
		}
		budget, err := atoi("budget", args[2])
		if err != nil {
			return 2, err
		}
		targets, err := findFuzzTargets(".")
		if err != nil {
			return 2, err
		}
		n := ShardCount(len(targets), secs, budget)
		var ids []string
		for i := 0; i < n; i++ {
			ids = append(ids, strconv.Itoa(i))
		}
		shards := "[" + strings.Join(ids, ",") + "]"
		fmt.Printf("%d fuzz target(s), %d shard(s) at %ds each, budget %d min per shard\n", len(targets), n, secs, budget)
		for _, t := range targets {
			fmt.Printf("  %s %s\n", t.Pkg, t.Name)
		}
		setOutput("count", strconv.Itoa(len(targets)))
		setOutput("shards", shards)
		return 0, nil
	case "run":
		if len(args) != 4 {
			return 2, fmt.Errorf("usage: fuzzplan run <shard> <shards> <seconds-per-target>")
		}
		shard, err1 := atoi("shard", args[1])
		shards, err2 := atoi("shards", args[2])
		secs, err3 := atoi("seconds", args[3])
		if err1 != nil || err2 != nil || err3 != nil || shards == 0 || secs == 0 || shard >= shards {
			return 2, fmt.Errorf("bad arguments %v", args[1:])
		}
		targets, err := findFuzzTargets(".")
		if err != nil {
			return 2, err
		}
		mine := ShardOf(targets, shard, shards)
		var md strings.Builder
		fmt.Fprintf(&md, "## Fuzz shard %d of %d (%ds per target)\n\n| Target | Result | Time |\n|---|---|---|\n", shard, shards, secs)
		failed := 0
		for _, t := range mine {
			start := time.Now()
			cmd := exec.Command("go", fuzzArgs(t, secs)...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			res := "ok"
			if err := cmd.Run(); err != nil {
				res = "FAILED"
				failed++
				fmt.Printf("::error::fuzz target %s %s failed; a failing input is written to testdata/fuzz of its package\n", t.Pkg, t.Name)
			}
			fmt.Fprintf(&md, "| %s %s | %s | %s |\n", t.Pkg, t.Name, res, time.Since(start).Round(time.Second))
		}
		if len(mine) == 0 {
			md.WriteString("| (no targets) | | |\n")
		}
		summary(md.String())
		if failed > 0 {
			return 1, nil
		}
		return 0, nil
	}
	return 2, fmt.Errorf("unknown fuzzplan command %q", args[0])
}
