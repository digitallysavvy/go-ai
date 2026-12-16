// Command mutchanged runs a small mutation test on the lines a change adds to
// non-test Go files under pkg/: it mutates each changed statement (see
// FindMutants), runs the package's own tests against the mutant, and reports
// the mutants that survive (the tests still pass). Standard library only.
//
//	mutchanged -base <rev> [-root .] [-max 150] [-timeout 120s] [-workers 4]
//	           [-out report.md] [-survivors survivors.tsv]
//
// The mutant is applied with go test -overlay, so no file of the tree is
// edited. A mutant that does not compile is not counted. The package's tests
// must pass without a mutation, or the package is skipped and reported.
// Exit 0 always when the run completes (a survivor is a finding for the
// summary; whether it blocks is the workflow's choice), 2 on a usage or
// setup error.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	fs := flag.NewFlagSet("mutchanged", flag.ExitOnError)
	root := fs.String("root", ".", "module root")
	base := fs.String("base", "", "base revision (required)")
	max := fs.Int("max", 150, "most mutants per run, chosen by hash")
	timeout := fs.Duration("timeout", 120*time.Second, "limit of one mutant's go test")
	workers := fs.Int("workers", 4, "mutants run at once")
	out := fs.String("out", "", "Markdown report file (default: only stdout and $GITHUB_STEP_SUMMARY)")
	surv := fs.String("survivors", "", "survivors table (tsv) to write")
	_ = fs.Parse(os.Args[1:])
	if *base == "" {
		fmt.Fprintln(os.Stderr, "mutchanged: -base is required")
		os.Exit(2)
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	rep, err := Run(Config{Root: abs, Base: *base, Max: *max, Timeout: *timeout, Workers: *workers})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mutchanged: %v\n", err)
		os.Exit(2)
	}
	var md bytes.Buffer
	rep.WriteMarkdown(&md)
	_, _ = os.Stdout.Write(md.Bytes())
	if *out != "" {
		if err := os.WriteFile(*out, md.Bytes(), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	if p := os.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			_, _ = f.Write(md.Bytes())
			_ = f.Close()
		}
	}
	if *surv != "" {
		var b bytes.Buffer
		b.WriteString("file\tline\tkind\told\tnew\n")
		for _, s := range rep.Survivors {
			fmt.Fprintf(&b, "%s\t%d\t%s\t%s\t%s\n", s.File, s.Line, s.Kind, oneLine(s.Old), oneLine(s.New))
		}
		if err := os.WriteFile(*surv, b.Bytes(), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
}

// Config of a run.
type Config struct {
	Root    string
	Base    string
	Max     int
	Timeout time.Duration
	Workers int
}

// Report is the result of a run.
type Report struct {
	Base        string
	Candidates  int // mutants found on the changed lines
	Run         int
	Killed      int
	Survivors   []Mutant
	Invalid     int // did not compile
	BaselineRed []string
	Files       int
}

var hunkRE = regexp.MustCompile(`^@@ -\S+ \+(\d+)(?:,(\d+))? @@`)

// ChangedLines returns the added or changed lines of non-test Go files under
// pkg/ (not the vendored or generated ones) between base and the work tree.
func ChangedLines(root, base string) (map[string]map[int]bool, error) {
	cmd := exec.Command("git", "diff", "-U0", "--no-color", "--no-ext-diff", base, "--", "pkg")
	cmd.Dir = root
	cmd.Stdin = nil
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git diff: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	return ParseDiff(&out), nil
}

// ParseDiff reads a zero-context unified diff.
func ParseDiff(r io.Reader) map[string]map[int]bool {
	res := map[string]map[int]bool{}
	cur := ""
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		t := sc.Text()
		switch {
		case strings.HasPrefix(t, "+++ "):
			cur = ""
			if p, ok := strings.CutPrefix(t, "+++ b/"); ok && strings.HasPrefix(p, "pkg/") && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") && !strings.HasPrefix(p, "pkg/internal/third_party/") {
				cur = p
				res[cur] = map[int]bool{}
			}
		case cur != "" && strings.HasPrefix(t, "@@"):
			m := hunkRE.FindStringSubmatch(t)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			for i := 0; i < n; i++ {
				res[cur][start+i] = true
			}
		}
	}
	return res
}

// Run finds, selects and runs the mutants.
func Run(c Config) (*Report, error) {
	changed, err := ChangedLines(c.Root, c.Base)
	if err != nil {
		return nil, err
	}
	rep := &Report{Base: c.Base}
	files := make([]string, 0, len(changed))
	for f := range changed {
		files = append(files, f)
	}
	sort.Strings(files)
	srcs := map[string][]byte{}
	var all []Mutant
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(c.Root, filepath.FromSlash(f)))
		if err != nil {
			continue // deleted
		}
		if bytes.Contains(b[:min(len(b), 2048)], []byte("Code generated")) {
			continue
		}
		ms, err := FindMutants(f, b, changed[f])
		if err != nil {
			return nil, fmt.Errorf("%s: %v", f, err)
		}
		rep.Files++
		srcs[f] = b
		all = append(all, ms...)
	}
	rep.Candidates = len(all)
	sel := Select(all, c.Max)

	// The package's tests must pass unmutated.
	red := map[string]bool{}
	checked := map[string]bool{}
	tmp, err := os.MkdirTemp("", "mutchanged")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, m := range sel {
		dir := path.Dir(m.File)
		if checked[dir] {
			continue
		}
		checked[dir] = true
		if _, code := goTest(c, dir, "", c.Timeout*3); code != 0 {
			red[dir] = true
			rep.BaselineRed = append(rep.BaselineRed, dir)
		}
	}
	var todo []Mutant
	for _, m := range sel {
		if !red[path.Dir(m.File)] {
			todo = append(todo, m)
		}
	}

	type result struct {
		m       Mutant
		killed  bool
		invalid bool
	}
	results := make([]result, len(todo))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(c.Workers, 1))
	for i, m := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, m Mutant) {
			defer wg.Done()
			defer func() { <-sem }()
			mdir := filepath.Join(tmp, strconv.Itoa(i))
			_ = os.MkdirAll(mdir, 0o755)
			mf := filepath.Join(mdir, "mut.go")
			_ = os.WriteFile(mf, Apply(srcs[m.File], m), 0o644)
			ov := filepath.Join(mdir, "overlay.json")
			j, _ := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(c.Root, filepath.FromSlash(m.File)): mf}})
			_ = os.WriteFile(ov, j, 0o644)
			outp, code := goTest(c, path.Dir(m.File), ov, c.Timeout)
			r := result{m: m}
			switch {
			case code == 0:
			case strings.Contains(outp, "[build failed]") || strings.Contains(outp, "[setup failed]"):
				r.invalid = true
			default:
				r.killed = true
			}
			results[i] = r
		}(i, m)
	}
	wg.Wait()
	for _, r := range results {
		switch {
		case r.invalid:
			rep.Invalid++
		case r.killed:
			rep.Run++
			rep.Killed++
		default:
			rep.Run++
			rep.Survivors = append(rep.Survivors, r.m)
		}
	}
	return rep, nil
}

// goTest runs the package's tests (with an overlay when ov is not empty) and
// returns the output and the exit code; a run over the limit is killed and
// counts as a failure (the mutant is killed by a hang).
func goTest(c Config, dir, ov string, limit time.Duration) (string, int) {
	args := []string{"test", "-count=1", "-timeout", limit.String()}
	if ov != "" {
		args = append(args, "-overlay", ov)
	}
	args = append(args, "./"+dir)
	ctx, cancel := context.WithTimeout(context.Background(), limit+30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = c.Root
	cmd.Stdin = nil
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	if err == nil {
		return b.String(), 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return b.String(), ee.ExitCode()
	}
	return b.String(), 1
}

// WriteMarkdown writes the job summary.
func (r *Report) WriteMarkdown(w io.Writer) {
	_, _ = fmt.Fprintf(w, "## Mutation test of the changed lines\n\n")
	_, _ = fmt.Fprintf(w, "Base `%s`. %d changed files, %d mutants found on the changed statements; ran %d (a cap, chosen by hash, so a rerun picks the same ones), %d did not compile.\n\n", short(r.Base), r.Files, r.Candidates, r.Run+r.Invalid, r.Invalid)
	_, _ = fmt.Fprintf(w, "- killed (a test of the package failed): %d\n- survived (every test of the package still passed): %d\n", r.Killed, len(r.Survivors))
	if len(r.BaselineRed) > 0 {
		_, _ = fmt.Fprintf(w, "- packages skipped because their tests fail without a mutation: %s\n", strings.Join(r.BaselineRed, ", "))
	}
	if len(r.Survivors) > 0 {
		_, _ = fmt.Fprintf(w, "\n### Surviving mutants\n\nOnly the package's own tests were run. A survivor means the changed line can change without a test of its package noticing.\n\n")
		for _, s := range r.Survivors {
			_, _ = fmt.Fprintf(w, "- %s\n", s.Describe())
		}
	}
	_, _ = fmt.Fprintln(w)
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
