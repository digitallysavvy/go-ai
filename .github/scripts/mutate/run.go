package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Result is what happened to one mutant.
type Result int

const (
	// Killed: the named test packages failed (or hung past the timeout).
	Killed Result = iota
	// Survived: every test package passed; a test is missing.
	Survived
	// Invalid: the mutant did not compile; it proves nothing either way.
	Invalid
)

func (r Result) String() string { return [...]string{"killed", "survived", "invalid"}[r] }

// Runner runs the test packages of a mutant inside dir (a copy of the module
// with the mutant applied) and returns the combined output and error of the
// go test command.
type Runner func(ctx context.Context, dir string, pkgs []string, run string) (string, error)

// GoTest is the Runner that runs `go test` in dir.
func GoTest(ctx context.Context, dir string, pkgs []string, run string) (string, error) {
	args := []string{"test", "-count=1", "-failfast", "-timeout", "4m"}
	if run != "" {
		args = append(args, "-run", run)
	}
	args = append(args, pkgs...)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Stdin = nil
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

// Classify turns the outcome of go test into a Result. A compile failure is
// told from a test failure by go test's own markers: "[build failed]" and
// "[setup failed]" on the package line, and "# pkg" compiler headers.
func Classify(out string, err error) Result {
	if err == nil {
		return Survived
	}
	if strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]") {
		return Invalid
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "# ") && !strings.HasPrefix(line, "# command-line") && strings.Contains(out, "\n"+strings.TrimPrefix(line, "# ")) && !strings.Contains(out, "--- FAIL") && !strings.Contains(out, "FAIL\t") {
			return Invalid
		}
	}
	return Killed
}

// CopyModule copies the module at src into dst, leaving out version control,
// scratch directories and node_modules.
func CopyModule(src, dst string) error {
	skip := map[string]bool{".git": true, ".scratch": true, "node_modules": true, "website": true}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skip[d.Name()] && rel != "." {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.Create(filepath.Join(dst, rel))
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

// Outcome is one mutant with its result and the output that decided it.
type Outcome struct {
	Mutant Mutant
	Result Result
	Output string
}

// RunMutants applies each mutant in turn to the copy at dir (restoring the
// file afterwards, also on a panic or an error) and runs its test packages.
func RunMutants(ctx context.Context, dir string, ms []Mutant, run Runner, progress func(Outcome)) ([]Outcome, error) {
	var outs []Outcome
	for _, m := range ms {
		if ctx.Err() != nil {
			return outs, ctx.Err()
		}
		o, err := runOne(ctx, dir, m, run)
		if err != nil {
			return outs, err
		}
		outs = append(outs, o)
		if progress != nil {
			progress(o)
		}
	}
	return outs, nil
}

func runOne(ctx context.Context, dir string, m Mutant, run Runner) (Outcome, error) {
	path := filepath.Join(dir, filepath.FromSlash(m.File))
	orig, err := os.ReadFile(path)
	if err != nil {
		return Outcome{}, err
	}
	mutated, err := Apply(orig, m)
	if err != nil {
		return Outcome{}, err
	}
	if err := os.WriteFile(path, mutated, 0o644); err != nil {
		return Outcome{}, err
	}
	defer func() { _ = os.WriteFile(path, orig, 0o644) }()
	mctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	out, runErr := run(mctx, dir, m.Tests, m.Run)
	if ctx.Err() != nil {
		return Outcome{}, ctx.Err()
	}
	return Outcome{Mutant: m, Result: Classify(out, runErr), Output: out}, nil
}

// Allow is the allow-list of equivalent mutants: id <TAB> reason, one per
// line; '#' starts a comment line.
type Allow map[string]string

// ParseAllow reads the allow-list. A line without a reason is an error.
func ParseAllow(r io.Reader) (Allow, error) {
	a := Allow{}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		id, reason, ok := strings.Cut(line, "\t")
		if !ok || strings.TrimSpace(reason) == "" || strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("allow list line %d: want `<mutant id><TAB><reason why it is equivalent>`", n)
		}
		if _, dup := a[id]; dup {
			return nil, fmt.Errorf("allow list line %d: %q is listed twice", n, id)
		}
		a[id] = strings.TrimSpace(reason)
	}
	return a, sc.Err()
}

// Verdict is the summary of a run.
type Verdict struct {
	Killed, Survived, Invalid, Allowed int
	// Failures are the report lines of every survivor that is not allowed.
	Failures []string
	// Stale lists allow-list ids that matched no mutant of the full list.
	Stale []string
}

// Judge folds outcomes and the allow-list into a verdict. all is the full
// mutant list (not just the sample), against which allow-list ids are checked.
func Judge(outs []Outcome, all []Mutant, allow Allow) Verdict {
	var v Verdict
	known := map[string]bool{}
	for _, m := range all {
		known[m.ID] = true
	}
	for id := range allow {
		if !known[id] {
			v.Stale = append(v.Stale, id)
		}
	}
	sort.Strings(v.Stale)
	for _, o := range outs {
		switch o.Result {
		case Killed:
			v.Killed++
		case Invalid:
			v.Invalid++
		case Survived:
			if _, ok := allow[o.Mutant.ID]; ok {
				v.Allowed++
				continue
			}
			v.Survived++
			v.Failures = append(v.Failures, fmt.Sprintf("SURVIVED %s\n  id: %s\n  every one of these test packages passed with the mutant applied; a test is missing or too weak: %s",
				o.Mutant.Describe(), o.Mutant.ID, strings.Join(o.Mutant.Tests, " ")))
		}
	}
	return v
}

// Failed reports whether the verdict must fail the job: a survivor, a stale
// allow-list entry, or no mutant that ran to a verdict at all.
func (v Verdict) Failed() bool {
	return v.Survived > 0 || len(v.Stale) > 0 || v.Killed+v.Allowed+v.Survived == 0
}
