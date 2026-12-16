package analyzers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// Variant is one GOOS / GOARCH the module is type-checked for, with optional
// build tags and a GOEXPERIMENT setting.
type Variant struct{ GOOS, GOARCH, Tags, Experiment string }

func (v Variant) String() string {
	s := v.GOOS + "/" + v.GOARCH
	if v.Tags != "" {
		s += "+" + v.Tags
	}
	if v.Experiment != "" {
		s += "+GOEXPERIMENT=" + v.Experiment
	}
	return s
}

func (v Variant) env() []string {
	env := []string{"GOOS=" + v.GOOS, "GOARCH=" + v.GOARCH}
	if v.Experiment != "" {
		env = append(env, "GOEXPERIMENT="+v.Experiment)
	}
	return env
}

func (v Variant) tagArgs() []string {
	if v.Tags == "" {
		return nil
	}
	return []string{"-tags=" + v.Tags}
}

// DefaultVariants are the build-tag variants the scans cover: the host first,
// then unix (linux, darwin, freebsd), windows and the 32-bit targets of the
// vet gate (linux/386, linux/arm).
var DefaultVariants = []Variant{
	{"linux", "amd64", "", ""}, {"darwin", "arm64", "", ""}, {"windows", "amd64", "", ""},
	{"linux", "386", "", ""}, {"linux", "arm", "", ""}, {"freebsd", "amd64", "", ""},
	// files of the test-support packages built only under the race detector
	{"linux", "amd64", "race", ""},
	// both encoding/json implementations: the files selected by
	// goexperiment.jsonv2 (the default from Go 1.27) and by its negation
	// (the default up to Go 1.26), whichever release runs the scan
	{"linux", "amd64", "", "jsonv2"}, {"linux", "amd64", "", "nojsonv2"},
	// the procgroup fallbacks for the other unix systems (solaris, illumos,
	// aix) and for the systems that are neither unix nor windows (wasip1,
	// js, plan9)
	{"solaris", "amd64", "", ""}, {"wasip1", "wasm", "", ""},
}

// Package is one module package type-checked for one variant (a unit).
type Package struct {
	Path      string
	Name      string
	Dir       string
	Variant   Variant
	Files     []*ast.File
	FileNames []string // absolute
	// Fresh[i]: Files[i] was type-checked first in this unit, so its sites are
	// enumerated here (a file shared by several variants is enumerated once).
	Fresh []bool
	Info  *types.Info
	Types *types.Package
	Prog  *Program
}

// Program is the loaded module: every unit of every variant.
type Program struct {
	Module string // module path
	Root   string // absolute module root
	Fset   *token.FileSet
	Units  []*Package
	// Variants actually checked, host first.
	Variants []Variant
	// Ignored counts the non-test files with a //go:build ignore line.
	Ignored int
	// Overlay: absolute path -> replacement contents ("" deleted).
	overlay      map[string]string
	scope        []string
	callbackPkgs []string
	// tableDir: where Run found the tables (for analyzers that read another
	// analyzer's table).
	tableDir string
}

// LoadConfig says what to load.
type LoadConfig struct {
	Dir      string    // module root (default: found from the working directory)
	Patterns []string  // default ./...
	Overlay  string    // a go list -overlay file
	Variants []Variant // default DefaultVariants (the host is always first)
	Comments bool      // keep comments (fixtures)
	// Exclude: module-relative directory prefixes not loaded (nested
	// fixtures).
	Exclude []string
	// NoCensus skips the file census (a host-only run).
	NoCensus bool
	// CallbackPkgs: more callback packages (fixtures).
	CallbackPkgs []string
	// Scope: module-relative directories whose sites are checked (default
	// pkg and cmd: the SDK and its commands; examples are sample programs
	// of the SDK's users).
	Scope []string
}

type listPkg struct {
	ImportPath string
	Name       string
	Dir        string
	Export     string
	GoFiles    []string
	CgoFiles   []string
	Imports    []string
	Standard   bool
	DepOnly    bool
	Module     *struct {
		Path string
		Main bool
		Dir  string
	}
	Error *struct{ Err string }
}

func goList(dir string, env []string, args ...string) ([]*listPkg, error) {
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = nil
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var pkgs []*listPkg
	for {
		p := new(listPkg)
		if err := dec.Decode(p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// FindRoot returns the directory of the go.mod above dir.
func FindRoot(dir string) (string, error) {
	d, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		p := filepath.Dir(d)
		if p == d {
			return "", errors.New("no go.mod above " + dir)
		}
		d = p
	}
}

// Load type-checks the module for every variant.
func Load(cfg LoadConfig) (*Program, error) {
	root := cfg.Dir
	if root == "" {
		r, err := FindRoot(".")
		if err != nil {
			return nil, err
		}
		root = r
	}
	root, _ = filepath.Abs(root)
	pats := cfg.Patterns
	if len(pats) == 0 {
		pats = []string{"./..."}
	}
	prog := &Program{Root: root, Fset: token.NewFileSet(), overlay: map[string]string{}, scope: cfg.Scope, callbackPkgs: cfg.CallbackPkgs}
	if prog.scope == nil {
		prog.scope = []string{"pkg", "cmd"}
	}
	var ovArg []string
	if cfg.Overlay != "" {
		ov, err := readOverlay(cfg.Overlay)
		if err != nil {
			return nil, err
		}
		prog.overlay = ov
		ovArg = []string{"-overlay=" + cfg.Overlay}
	}
	host := Variant{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	if v := os.Getenv("GOOS"); v != "" {
		host.GOOS = v
	}
	if v := os.Getenv("GOARCH"); v != "" {
		host.GOARCH = v
	}
	variants := []Variant{host}
	vs := cfg.Variants
	if vs == nil {
		vs = DefaultVariants
	}
	for _, v := range vs {
		if v != host {
			variants = append(variants, v)
		}
	}
	covered := map[string]bool{}
	for i, v := range variants {
		env := v.env()
		if i > 0 {
			env = append(env, "CGO_ENABLED=0")
		}
		var need []*listPkg
		var exports []*listPkg
		if i == 0 {
			all, err := goList(root, env, append(append(append([]string{"-e", "-export", "-deps", "-json"}, v.tagArgs()...), ovArg...), pats...)...)
			if err != nil {
				return nil, err
			}
			exports = all
			for _, p := range all {
				if p.Module != nil && p.Module.Main && !excluded(root, p.Dir, cfg.Exclude) {
					need = append(need, p)
				}
			}
		} else {
			all, err := goList(root, env, append(append(append([]string{"-e", "-deps", "-json"}, v.tagArgs()...), ovArg...), pats...)...)
			if err != nil {
				return nil, err
			}
			var names []string
			for _, p := range all {
				if p.Module == nil || !p.Module.Main || excluded(root, p.Dir, cfg.Exclude) {
					continue
				}
				for _, f := range p.GoFiles {
					if !covered[filepath.Join(p.Dir, f)] {
						names = append(names, p.ImportPath)
						break
					}
				}
			}
			if len(names) == 0 {
				continue
			}
			ex, err := goList(root, env, append(append(append([]string{"-e", "-export", "-deps", "-json"}, v.tagArgs()...), ovArg...), names...)...)
			if err != nil {
				return nil, err
			}
			exports = ex
			want := map[string]bool{}
			for _, n := range names {
				want[n] = true
			}
			for _, p := range ex {
				if want[p.ImportPath] {
					need = append(need, p)
				}
			}
		}
		for _, p := range need {
			if p.Error != nil {
				return nil, fmt.Errorf("%s (%s): %s", p.ImportPath, v, p.Error.Err)
			}
			if prog.Module == "" && p.Module != nil {
				prog.Module = p.Module.Path
			}
		}
		units, err := prog.check(v, i == 0, need, exports, covered, cfg.Comments)
		if err != nil {
			return nil, err
		}
		prog.Units = append(prog.Units, units...)
		prog.Variants = append(prog.Variants, v)
	}
	if !cfg.NoCensus {
		if err := prog.census(covered, cfg.Exclude); err != nil {
			return nil, err
		}
	}
	return prog, nil
}

func excluded(root, dir string, ex []string) bool {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, e := range ex {
		if rel == e || strings.HasPrefix(rel, e+"/") {
			return true
		}
	}
	return false
}

func readOverlay(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ov struct{ Replace map[string]string }
	if err := json.Unmarshal(b, &ov); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range ov.Replace {
		if v == "" {
			out[k] = ""
			continue
		}
		src, err := os.ReadFile(v)
		if err != nil {
			return nil, err
		}
		out[k] = string(src)
	}
	return out, nil
}

type lockedImporter struct {
	mu sync.Mutex
	gc types.Importer
}

func (l *lockedImporter) Import(path string) (*types.Package, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gc.Import(path)
}

type unitImporter struct {
	gc     *lockedImporter
	source map[string]*pending // module packages checked from source in this variant
}

type pending struct {
	done chan struct{}
	pkg  *types.Package
}

func (u *unitImporter) Import(path string) (*types.Package, error) {
	if p, ok := u.source[path]; ok {
		<-p.done
		if p.pkg == nil {
			return nil, fmt.Errorf("%s failed to type-check", path)
		}
		return p.pkg, nil
	}
	return u.gc.Import(path)
}

// check parses and type-checks the module packages need for variant v. In the
// host variant every module package comes from source (in parallel, each
// waiting for its module imports); in another variant only need is checked
// from source and everything it imports comes from that variant's export data.
func (prog *Program) check(v Variant, host bool, need, exports []*listPkg, covered map[string]bool, comments bool) ([]*Package, error) {
	exp := map[string]string{}
	for _, p := range exports {
		if p.Export != "" {
			exp[p.ImportPath] = p.Export
		}
	}
	gc := &lockedImporter{gc: importer.ForCompiler(prog.Fset, "gc", func(path string) (io.ReadCloser, error) {
		e, ok := exp[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(e)
	})}
	source := map[string]*pending{}
	if host {
		for _, p := range need {
			source[p.ImportPath] = &pending{done: make(chan struct{})}
		}
	}
	mode := parser.SkipObjectResolution
	if comments {
		mode |= parser.ParseComments
	}
	units := make([]*Package, len(need))
	errs := make([]error, len(need))
	for i, lp := range need {
		u := &Package{Path: lp.ImportPath, Name: lp.Name, Dir: lp.Dir, Variant: v, Prog: prog}
		units[i] = u
		for _, f := range append(append([]string(nil), lp.GoFiles...), lp.CgoFiles...) {
			full := filepath.Join(lp.Dir, f)
			u.FileNames = append(u.FileNames, full)
			u.Fresh = append(u.Fresh, !covered[full])
			covered[full] = true
		}
		// sequential, in the dependency order go list gives (a module
		// import is always checked before its importer)
		func(i int, u *Package, lp *listPkg) {
			var pend *pending
			if host {
				pend = source[u.Path]
				defer close(pend.done)
			}
			imp := &unitImporter{gc: gc, source: source}
			if !host {
				imp.source = nil
			}
			// parse outside the semaphore wait for imports: the wait happens
			// inside Check through the importer
			for _, full := range u.FileNames {
				var src any
				if s, ok := prog.overlay[full]; ok {
					src = s
				}
				af, err := parser.ParseFile(prog.Fset, full, src, mode)
				if err != nil {
					errs[i] = err
					return
				}
				u.Files = append(u.Files, af)
			}
			u.Info = &types.Info{
				Types:      map[ast.Expr]types.TypeAndValue{},
				Defs:       map[*ast.Ident]types.Object{},
				Uses:       map[*ast.Ident]types.Object{},
				Implicits:  map[ast.Node]types.Object{},
				Selections: map[*ast.SelectorExpr]*types.Selection{},
				Instances:  map[*ast.Ident]types.Instance{},
			}
			var terrs []error
			conf := types.Config{
				Importer:    imp,
				Sizes:       types.SizesFor("gc", v.GOARCH),
				FakeImportC: true,
				Error:       func(e error) { terrs = append(terrs, e) },
			}
			// wait for the module imports BEFORE taking a slot of the
			// semaphore, so that a check never holds a slot while it waits
			for _, ip := range lp.Imports {
				if p, ok := imp.source[ip]; ok {
					<-p.done
				}
			}
			tp, _ := conf.Check(u.Path, prog.Fset, u.Files, u.Info)
			if len(terrs) > 0 {
				errs[i] = fmt.Errorf("type-check %s (%s): %v (and %d more)", u.Path, v, terrs[0], len(terrs)-1)
				return
			}
			u.Types = tp
			if pend != nil {
				pend.pkg = tp
			}
		}(i, u, lp)
	}
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return units, nil
}

// census fails when a non-test .go file of the module was type-checked in no
// variant (nested modules, testdata, hidden and vendor directories and
// //go:build ignore files are not part of the module's packages).
func (prog *Program) census(covered map[string]bool, exclude []string) error {
	var missing []string
	err := filepath.WalkDir(prog.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if p != prog.Root && (strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "testdata" || n == "vendor" || n == "node_modules") {
				return filepath.SkipDir
			}
			if p != prog.Root {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir
				}
				if excluded(prog.Root, p, exclude) {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || covered[p] {
			return nil
		}
		if s, ok := prog.overlay[p]; ok && s == "" {
			return nil
		}
		if ignoredFile(p, prog.overlay) {
			prog.Ignored++
			return nil
		}
		missing = append(missing, p)
		return nil
	})
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		for i := range missing {
			missing[i] = prog.Rel(missing[i])
		}
		return fmt.Errorf("files type-checked in no variant (add a variant or say why): %s", strings.Join(missing, ", "))
	}
	return nil
}

// ignoredFile reports a file whose build constraint is satisfied by no
// platform at all (//go:build ignore and the like).
func ignoredFile(p string, ov map[string]string) bool {
	var src []byte
	if s, ok := ov[p]; ok {
		src = []byte(s)
	} else {
		b, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		src = b
	}
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if constraint.IsGoBuild(line) {
			x, err := constraint.Parse(line)
			if err != nil {
				return false
			}
			return !satisfiable(x)
		}
	}
	return false
}

// satisfiable reports whether some setting of the constraint's tags, with
// "ignore" never set, satisfies it. Any real GOOS / GOARCH / feature /
// experiment tag might be set somewhere, and so might its absence: a file
// for `!goexperiment.jsonv2` or `unix && !linux` is buildable, only
// "ignore" (and a contradiction) make a file unbuildable.
func satisfiable(x constraint.Expr) bool {
	seen := map[string]bool{}
	var tags []string
	x.Eval(func(tag string) bool { // Eval visits every tag (no short cut)
		if tag != "ignore" && !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
		return false
	})
	if len(tags) > 16 {
		return true
	}
	for mask := 0; mask < 1<<len(tags); mask++ {
		set := map[string]bool{}
		for i, t := range tags {
			set[t] = mask&(1<<i) != 0
		}
		if x.Eval(func(tag string) bool { return set[tag] }) {
			return true
		}
	}
	return false
}

// InScope reports whether the unit's sites are checked.
func (prog *Program) InScope(u *Package) bool {
	return excluded(prog.Root, u.Dir, prog.scope) || (len(prog.scope) == 1 && prog.scope[0] == ".")
}

// Rel returns a module-relative slash path for an absolute file name.
func (prog *Program) Rel(abs string) string {
	r, err := filepath.Rel(prog.Root, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(r)
}

// Position returns the module-relative file and line of pos.
func (prog *Program) Position(pos token.Pos) (string, int) {
	p := prog.Fset.Position(pos)
	return prog.Rel(p.Filename), p.Line
}

// InModule reports whether an import path is a package of the module.
func (prog *Program) InModule(path string) bool {
	return path == prog.Module || strings.HasPrefix(path, prog.Module+"/")
}

// ModPath returns prog.Module + "/" + rel.
func (prog *Program) ModPath(rel string) string { return prog.Module + "/" + rel }
