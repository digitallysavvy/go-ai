package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Classes of uncovered code, decided by path or header only.
const (
	ClassVendored    = "vendored (pkg/internal/third_party)"
	ClassGenerated   = "generated (\"Code generated ... DO NOT EDIT.\" header)"
	ClassTestSupport = "test support (pkg/testutil)"
	ClassOther       = "unclassified"
)

// Classify names the class of a source file for the uncovered-code report.
func Classify(rel string, pf *parsedFile) string {
	switch {
	case strings.HasPrefix(rel, "pkg/internal/third_party/"):
		return ClassVendored
	case isGenerated(pf):
		return ClassGenerated
	case strings.HasPrefix(rel, "pkg/testutil/"):
		return ClassTestSupport
	}
	return ClassOther
}

func isGenerated(pf *parsedFile) bool {
	if pf == nil {
		return false
	}
	for _, cg := range pf.file.Comments {
		if cg.Pos() > pf.file.Package {
			break
		}
		for _, c := range cg.List {
			t := c.Text
			if strings.HasPrefix(t, "// Code generated ") && strings.HasSuffix(t, " DO NOT EDIT.") {
				return true
			}
		}
	}
	return false
}

// WriteTSV writes the baseline table: package, statements, covered, percent.
func WriteTSV(w io.Writer, ps []PkgStat) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintln(bw, "package\tstatements\tcovered\tpercent")
	for _, s := range ps {
		fmt.Fprintf(bw, "%s\t%d\t%d\t%s\n", s.Pkg, s.Stmts, s.Covered, strconv.FormatFloat(s.Percent(), 'f', 4, 64))
	}
	return bw.Flush()
}

// ReadTSV reads a baseline table written by WriteTSV.
func ReadTSV(r io.Reader) (map[string]float64, error) {
	out := map[string]float64{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "package\t") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			return nil, fmt.Errorf("baseline line %d: want 4 tab-separated columns", n)
		}
		v, err := strconv.ParseFloat(f[3], 64)
		if err != nil {
			return nil, fmt.Errorf("baseline line %d: %v", n, err)
		}
		out[f[0]] = v
	}
	return out, sc.Err()
}

var knownOS = map[string]bool{"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true, "illumos": true, "ios": true, "js": true, "linux": true, "nacl": true, "netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true, "windows": true, "zos": true}
var knownArch = map[string]bool{"386": true, "amd64": true, "amd64p32": true, "arm": true, "armbe": true, "arm64": true, "arm64be": true, "loong64": true, "mips": true, "mipsle": true, "mips64": true, "mips64le": true, "mips64p32": true, "mips64p32le": true, "ppc": true, "ppc64": true, "ppc64le": true, "riscv": true, "riscv64": true, "s390": true, "s390x": true, "sparc": true, "sparc64": true, "wasm": true}

// buildEnv is one platform the CI builds the test binaries for.
type buildEnv struct {
	goos, goarch string
	race         bool
}

func (e buildEnv) tag(t string) bool {
	switch t {
	case e.goos, e.goarch, "gc", "cgo":
		return true
	case "unix":
		return e.goos == "linux" || e.goos == "darwin"
	case "race":
		return e.race
	}
	if strings.HasPrefix(t, "go1.") {
		return true
	}
	return false
}

// Built reports whether a file is part of a build in env, from its name
// suffix and its //go:build line. Legacy "+build" lines are not read.
func Built(name string, pf *parsedFile, e buildEnv) bool {
	base := strings.TrimSuffix(filepath.Base(name), ".go")
	parts := strings.Split(base, "_")
	if n := len(parts); n >= 2 {
		last := parts[n-1]
		switch {
		case knownArch[last] && n >= 3 && knownOS[parts[n-2]]:
			if parts[n-2] != e.goos || last != e.goarch {
				return false
			}
		case knownOS[last]:
			if last != e.goos {
				return false
			}
		case knownArch[last]:
			if last != e.goarch {
				return false
			}
		}
	}
	if pf == nil {
		return true
	}
	for _, cg := range pf.file.Comments {
		if cg.Pos() > pf.file.Package {
			break
		}
		for _, c := range cg.List {
			if constraint.IsGoBuild(c.Text) {
				x, err := constraint.Parse(c.Text)
				if err != nil {
					return true
				}
				return x.Eval(e.tag)
			}
		}
	}
	return true
}

// CountStmts approximates the number of statements go cover instruments in a
// file: every statement node other than blocks and empty statements.
func CountStmts(pf *parsedFile) int {
	if pf == nil {
		return 0
	}
	n := 0
	ast.Inspect(pf.file, func(x ast.Node) bool {
		if s, ok := x.(ast.Stmt); ok {
			switch s.(type) {
			case *ast.BlockStmt, *ast.EmptyStmt:
			default:
				n++
			}
		}
		return true
	})
	return n
}

// Unmeasured is a non-test Go file of the tree that is in no profile.
type Unmeasured struct {
	Rel    string
	Stmts  int    // approximate, from the syntax tree
	Reason string // why it is not in the profile
}

// walkGo lists non-test .go files under root/dir, relative, sorted.
func walkGo(root, dir string) ([]string, error) {
	var out []string
	base := filepath.Join(root, dir)
	if _, err := os.Stat(base); err != nil {
		return nil, nil
	}
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		if d.IsDir() {
			if n == "testdata" || n == "node_modules" || strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			r, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

var ciEnvs = []buildEnv{
	{"linux", "amd64", true}, {"linux", "amd64", false},
	{"darwin", "arm64", true}, {"darwin", "arm64", false},
}

// FindUnmeasured lists the files under pkg/ that no profile contains and
// that have statements, with the reason decided by name and build line.
func FindUnmeasured(module string, p *Profile, src *Sources) ([]Unmeasured, error) {
	in := map[string]bool{}
	for _, b := range p.Blocks {
		in[Rel(module, b.File)] = true
	}
	files, err := walkGo(src.Root, "pkg")
	if err != nil {
		return nil, err
	}
	var out []Unmeasured
	for _, f := range files {
		if in[f] {
			continue
		}
		pf := src.Parse(f)
		n := CountStmts(pf)
		if n == 0 {
			continue
		}
		reason := "in no profile, built on the runners (a package no test binary instrumented?)"
		// The coverage runs are built without -race. A file that is built
		// only with -race (or only on another OS) is in no profile.
		anyRace, anyPlain := false, false
		for _, e := range ciEnvs {
			if Built(f, pf, e) {
				if e.race {
					anyRace = true
				} else {
					anyPlain = true
				}
			}
		}
		switch {
		case !anyRace && !anyPlain:
			reason = "platform-specific: not built on Linux or macOS"
		case !anyPlain:
			reason = "build tag: built only with -race"
		}
		out = append(out, Unmeasured{f, n, reason})
	}
	return out, nil
}
