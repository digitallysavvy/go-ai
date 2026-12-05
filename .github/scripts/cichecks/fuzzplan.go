package main

import (
	"bytes"
	"fmt"
	"io"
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
// `go test -run '^$' -fuzz '^Name$' -fuzztime Ns <package>`, which also builds
// an instrumented binary: a target costs seconds + FuzzOverheadSeconds, and a
// shard holds at most budget/(seconds+overhead) targets, so no shard runs
// longer than the budget. Shards are added as targets are discovered.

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

// FuzzOverheadSeconds is the time one `go test -fuzz` invocation takes besides
// the -fuzztime: it builds an instrumented test binary (a cold package builds
// its whole dependency tree instrumented), starts the workers and replays the
// seed corpus. Measured: 1 to 9 s warm, 15 to 70 s for the first target of a
// package on a cold cache; the r109 CI run (30 targets, 10 s each) took 10.0
// min, that is 20 s per target on top of the 10 s. Run 46458537756 (r111): 8
// targets planned at 240 s took 5.1 min on three shards and 6.1 min on the
// shard that built cold (job setup included), so 30 s per target: the 31
// targets are 5 shards of at most 7 (about 5.3 min), not 4 of 8.
const FuzzOverheadSeconds = 30

// ShardCount is how many shards hold the targets so that no shard runs longer
// than budgetMinutes when each target costs secondsPer + overheadPer; zero
// targets need no shard. A target dearer than the budget gets its own shard.
func ShardCount(targets, secondsPer, overheadPer, budgetMinutes int) int {
	if targets == 0 {
		return 0
	}
	perShard := budgetMinutes * 60 / (secondsPer + overheadPer)
	if perShard < 1 {
		perShard = 1
	}
	return (targets + perShard - 1) / perShard
}

// ShardSeconds is the planned time of the largest shard of n for the targets.
func ShardSeconds(targets, n, secondsPer, overheadPer int) int {
	if n == 0 {
		return 0
	}
	return (targets + n - 1) / n * (secondsPer + overheadPer)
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

// FuzzTargetFloor is the number of fuzz targets the module had when the floor
// was set. Discovery that finds fewer (a broken `go test -list`, a renamed
// pattern, a deleted target) must fail the plan: an empty plan makes the fuzz
// job skip and the gate count it as passed. Raise the floor when a target is
// added; lowering it needs a Spec-Change trailer (a target was removed on
// purpose).
const FuzzTargetFloor = 31

// CheckFuzzDiscovery fails a plan that found fewer targets than the floor.
func CheckFuzzDiscovery(found int) error {
	if found < FuzzTargetFloor {
		return fmt.Errorf("fuzzplan: discovered %d fuzz target(s), the floor is %d (FuzzTargetFloor in .github/scripts/cichecks/fuzzplan.go): a target was removed or discovery is broken; an empty plan would skip the fuzz job and pass the gate", found, FuzzTargetFloor)
	}
	return nil
}

// CheckShardHasTargets fails a shard that would run nothing.
func CheckShardHasTargets(shard, shards, mine int) error {
	if mine == 0 {
		return fmt.Errorf("fuzzplan: shard %d of %d has no target: the plan and the run disagree about the targets, the shard would pass having fuzzed nothing", shard, shards)
	}
	return nil
}

// runFuzzTarget runs one target, streaming its output and returning a copy.
func runFuzzTarget(t FuzzTarget, secs int) (string, error) {
	var buf bytes.Buffer
	cmd := exec.Command("go", fuzzArgs(t, secs)...)
	cmd.Stdout = io.MultiWriter(os.Stdout, &buf)
	cmd.Stderr = io.MultiWriter(os.Stderr, &buf)
	err := cmd.Run()
	return buf.String(), err
}

// IsFuzzDeadlineRace reports a `go test -fuzz` failure that is the Go fuzz
// coordinator's own race and not a failing input: when the -fuzztime context
// expires, internal/fuzz's main loop can see the parent context done before
// the child worker context is cancelled (context closes the parent's done
// channel before it cancels the children), so `stop(ctx.Err())` does not
// recognise the deadline as its own and CoordinateFuzzing returns
// "context deadline exceeded" (CI run 47201772922, FuzzHasCycle, Go 1.26).
// The output then has the target's FAIL line followed by exactly that line,
// and nothing that a real failure prints: no failing input, no panic, no
// t.Fatal text, no other FAIL line.
func IsFuzzDeadlineRace(out, name string) bool {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	found := false
	for i, l := range lines {
		tl := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(tl, "--- FAIL: "):
			if found || !strings.HasPrefix(tl, "--- FAIL: "+name+" (") || i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != "context deadline exceeded" {
				return false
			}
			found = true
		case tl == "context deadline exceeded":
			// only as the line right after the target's FAIL line
			if i == 0 || !strings.HasPrefix(strings.TrimSpace(lines[i-1]), "--- FAIL: "+name+" (") {
				return false
			}
		case fuzzRaceBenignLine(tl):
		default:
			// Round 118: default deny. Output the race does not print (a fatal
			// error, a signal, "fuzzing process hung or terminated", "fuzz:
			// minimizing", a data race report, a goroutine dump, another
			// package's FAIL line, a test file line, ...) is a real failure.
			return false
		}
	}
	return found
}

// fuzzRaceBenignLine lists what a clean -fuzztime run that ends in the
// coordinator race prints besides the FAIL line: progress, the coverage
// notices, the final FAIL summary and a module download notice.
func fuzzRaceBenignLine(tl string) bool {
	switch {
	case tl == "", tl == "FAIL", tl == "exit status 1":
		return true
	case fuzzRaceProgress.MatchString(tl):
		return true
	case tl == "warning: the test binary was not built with coverage instrumentation, so fuzzing will run without coverage guidance and may be slow; use -race to enable", tl == "warning: starting with empty corpus":
		return true
	case fuzzRaceDownload.MatchString(tl):
		return true
	}
	return fuzzRacePkgLine.MatchString(tl)
}

// Round 119: the exact shapes of the progress and download lines (a prefix
// match let any text follow "fuzz: elapsed:" or "go: downloading ").
var fuzzRaceProgress = regexp.MustCompile(`^fuzz: (elapsed: [0-9hms.]+, )?(execs: [0-9]+ \([0-9]+/sec\), new interesting: [0-9]+ \(total: [0-9]+\)|gathering baseline coverage: [0-9]+/[0-9]+ completed(, now fuzzing with [0-9]+ workers?)?)$`)
var fuzzRaceDownload = regexp.MustCompile(`^go: downloading \S+ v\S+$`)

var fuzzRacePkgLine = regexp.MustCompile(`^FAIL\t\S+\t[0-9.]+s$`)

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
		if err := CheckFuzzDiscovery(len(targets)); err != nil {
			return 1, err
		}
		n := ShardCount(len(targets), secs, FuzzOverheadSeconds, budget)
		var ids []string
		for i := 0; i < n; i++ {
			ids = append(ids, strconv.Itoa(i))
		}
		shards := "[" + strings.Join(ids, ",") + "]"
		fmt.Printf("%d fuzz target(s), %d shard(s) at %ds + %ds build overhead each, budget %d min per shard, planned %d s for the largest\n",
			len(targets), n, secs, FuzzOverheadSeconds, budget, ShardSeconds(len(targets), n, secs, FuzzOverheadSeconds))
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
		if err := CheckShardHasTargets(shard, shards, len(mine)); err != nil {
			return 1, err
		}
		var md strings.Builder
		fmt.Fprintf(&md, "## Fuzz shard %d of %d (%ds per target)\n\n| Target | Result | Time |\n|---|---|---|\n", shard, shards, secs)
		failed := 0
		for _, t := range mine {
			start := time.Now()
			res := "ok"
			out, err := runFuzzTarget(t, secs)
			if err != nil && IsFuzzDeadlineRace(out, t.Name) {
				// The Go fuzz coordinator's own race (no input failed): run the
				// target once more, a real failure on the rerun still fails.
				fmt.Printf("::warning::fuzz target %s %s: the Go fuzz coordinator reported its own -fuzztime deadline (no failing input); running it once more\n", t.Pkg, t.Name)
				res = "ok (rerun after the coordinator deadline race)"
				_, err = runFuzzTarget(t, secs)
			}
			if err != nil {
				res = "FAILED"
				failed++
				fmt.Printf("::error::fuzz target %s %s failed; a failing input is written to testdata/fuzz of its package\n", t.Pkg, t.Name)
			}
			fmt.Fprintf(&md, "| %s %s | %s | %s |\n", t.Pkg, t.Name, res, time.Since(start).Round(time.Second))
		}
		summary(md.String())
		if failed > 0 {
			return 1, nil
		}
		return 0, nil
	}
	return 2, fmt.Errorf("unknown fuzzplan command %q", args[0])
}
