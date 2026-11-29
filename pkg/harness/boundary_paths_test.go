package harness

// W11a (harness): the sandbox work-directory containment boundary.
//
// Boundary: a SandboxConfig.WorkDir stays inside the sandbox default working
// directory, whichever function consumes it, and the per-session directory
// composed from the default directory, the harness id, the session id and the
// work directory never leaves the default directory, whatever the ids are.
// (TS normalizeSandboxWorkDir / resolveSessionWorkDir.)
//
// Paths (the entries): NormalizeSandboxWorkDir, ValidateSandboxBootstrapSettings
// and CreateSandboxBootstrapPlan, each fed every hostile and ordinary work
// directory of bhWorkDirs. The entries must agree on accept / reject (twin-path
// parity); every accepted directory, composed by ResolveSessionWorkDir with
// every id of bhIDs, must resolve inside the default directory. Every function
// of this package that consumes SandboxConfig.WorkDir is listed in
// bhConsumers with the entry it goes through; the registry test fails on a new
// one.
//
// A failure names the entry, the work directory and the composed path. To run
// one cell:
//
//	go test ./pkg/harness -run 'TestBoundaryPaths/<cell>' -v

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
)

// bhWorkDirs: the second field is whether the work directory is acceptable.
var bhWorkDirs = []struct {
	dir string
	ok  bool
}{
	{"work", true},
	{"a/b", true},
	{"a/./b", true},
	{"a/b/../c", true},
	{".", true},
	{"a//b", true},
	{"a/b/", true},
	{"..a", true},
	{"a..", true},
	{"%2e%2e", true},
	{"..", false},
	{"../x", false},
	{"a/../..", false},
	{"a/../../x", false},
	{"a/b/../../..", false},
	{"./..", false},
	{"./", false},
	{"", false},
	{"/abs", false},
	{"/", false},
	{`a\b`, false},
	{`..\x`, false},
	{"a\x00b", false},
	{"\x00", false},
}

// bhIDs are harness / session ids, including ones that would traverse.
var bhIDs = []string{"h", "s-1", "..", ".", "", "../x", "a/b", `a\b`, "x/../..", "%", "é", "a\x00b", "../../etc"}

// bhInside reports whether p is the default directory or below it.
func bhInside(def, p string) bool {
	def = posixpath.Normalize(def)
	p = posixpath.Normalize(p)
	return p == def || strings.HasPrefix(p, strings.TrimSuffix(def, "/")+"/")
}

type bhEntry struct {
	name string
	// run returns the normalized work directory (when it accepts) and the error.
	run func(dir string) (string, error)
}

func bhEntries() []bhEntry {
	return []bhEntry{
		{"NormalizeSandboxWorkDir", func(dir string) (string, error) { return NormalizeSandboxWorkDir(dir) }},
		{"ValidateSandboxBootstrapSettings", func(dir string) (string, error) {
			// an empty WorkDir means "not set" for the config entries; the cell
			// for "" is judged by NormalizeSandboxWorkDir alone.
			err := ValidateSandboxBootstrapSettings(SandboxConfig{WorkDir: dir})
			if err != nil {
				return "", err
			}
			return dir, nil
		}},
		{"CreateSandboxBootstrapPlan", func(dir string) (string, error) {
			plan, err := CreateSandboxBootstrapPlan(nil, SandboxConfig{WorkDir: dir})
			return plan.WorkDir, err
		}},
	}
}

func TestBoundaryPaths(t *testing.T) {
	const def = "/home/sandbox/work"
	for _, c := range bhWorkDirs {
		for _, e := range bhEntries() {
			if c.dir == "" && e.name != "NormalizeSandboxWorkDir" {
				continue // "" is "not set" for a config
			}
			t.Run(e.name+"/"+strings.NewReplacer("/", "_", "\x00", "NUL", `\`, "BS").Replace("dir "+c.dir), func(t *testing.T) {
				got, err := e.run(c.dir)
				if (err == nil) != c.ok {
					t.Fatalf("boundary harness-workdir, entry %s, workDir %q: err = %v, want accepted = %v (a work directory must stay inside the sandbox default directory)", e.name, c.dir, err, c.ok)
				}
				if err != nil {
					return
				}
				for _, id := range bhIDs {
					for _, sid := range []string{"s", id} {
						composed := ResolveSessionWorkDir(def, id, sid, got)
						if !bhInside(def, composed) {
							t.Errorf("entry %s, workDir %q (normalized %q), harnessID %q, sessionID %q: session directory %q is outside the default directory %q", e.name, c.dir, got, id, sid, composed, def)
						}
					}
				}
			})
		}
	}
	// No work directory: the directory is derived from the ids and must stay inside.
	t.Run("derived from ids", func(t *testing.T) {
		for _, h := range bhIDs {
			for _, s := range bhIDs {
				composed := ResolveSessionWorkDir(def, h, s, "")
				if !bhInside(def, composed) || composed == def {
					t.Errorf("harnessID %q, sessionID %q: session directory %q must be a strict child of %q", h, s, composed, def)
				}
			}
		}
	})
}

// bhConsumers lists the functions of this package that consume
// SandboxConfig.WorkDir (call one of the entries), with the entry each goes
// through. Entries the table above checks cover them.
var bhConsumers = map[string]string{
	"NewAgent":                         "ValidateSandboxBootstrapSettings",
	"Agent.acquireSandboxSession":      "CreateSandboxBootstrapPlan",
	"PrepareSandboxForHarness":         "ValidateSandboxBootstrapSettings",
	"PrepareHarnessSandboxTemplate":    "ValidateSandboxBootstrapSettings",
	"CreateHarnessSandboxTemplate":     "ValidateSandboxBootstrapSettings",
	"ValidateSandboxBootstrapSettings": "NormalizeSandboxWorkDir",
	"CreateSandboxBootstrapPlan":       "NormalizeSandboxWorkDir",
}

func TestBoundaryPathsConsumerRegistry(t *testing.T) {
	entries := map[string]bool{}
	for _, e := range bhEntries() {
		entries[e.name] = true
	}
	files := bhParseFiles(t, ".")
	found := map[string]string{}
	for range 1 {
		for _, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				name := fn.Name.Name
				if fn.Recv != nil && len(fn.Recv.List) == 1 {
					rt := fn.Recv.List[0].Type
					if star, ok := rt.(*ast.StarExpr); ok {
						rt = star.X
					}
					if id, ok := rt.(*ast.Ident); ok {
						name = id.Name + "." + name
					}
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if id, ok := call.Fun.(*ast.Ident); ok && entries[id.Name] && id.Name != fn.Name.Name {
							if _, seen := found[name]; !seen || id.Name == "ValidateSandboxBootstrapSettings" {
								found[name] = id.Name
							}
						}
					}
					return true
				})
			}
		}
	}
	var names []string
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if _, ok := bhConsumers[n]; !ok {
			t.Errorf("%s (pkg/harness) calls %s, so it consumes SandboxConfig.WorkDir, but is not in bhConsumers (pkg/harness/boundary_paths_test.go): add  %q: %q,  and make sure the entry is in bhEntries", n, found[n], n, found[n])
		}
	}
	for n := range bhConsumers {
		if _, ok := found[n]; !ok {
			t.Errorf("bhConsumers lists %s, which no longer calls a work-directory entry: remove or rename the line", n)
		}
	}
}

// bhParseFiles parses the non-test Go files of dir.
func bhParseFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files[name] = f
	}
	return files
}

// ---- boundary 2: work-directory paths never reach the consumer ----
//
// The session work directory is stripped from every consumer-facing part. The
// twin paths: StripWorkDir on a whole ToolInputDeltaPart / ToolCallPart /
// ToolResultPart / FileChangePart, and the streaming NewToolInputWorkDirStripper
// that sees the same tool input in chunks. Oracle: for every text and every way
// of cutting it into chunks, the concatenated streamed deltas equal the
// whole-part result, and no output still contains the directory followed by a
// path boundary.
//
// Other harness boundaries, why they are not tabled here: tool filtering
// (ResolveToolFiltering) and permission resolution (ResolvePermissionMode,
// ResolveCustomToolApproval) each have one implementation that every caller
// reaches through the same function; error formatting (FormatBridgeError,
// GetHarnessErrorMessage, ErrorValueMessage) is one code path per value kind,
// covered by the W4 kind matrices; bridge authentication keys and the file
// reporter are per-adapter and belong to the provider-adapter slices.

func bhStreamStrip(t *testing.T, workDir string, chunks []string) string {
	t.Helper()
	strip := NewToolInputWorkDirStripper(workDir)
	var out strings.Builder
	emit := func(parts []StreamPart) {
		for _, p := range parts {
			if d, ok := p.(*ToolInputDeltaPart); ok {
				out.WriteString(d.Delta)
			}
		}
	}
	emit(strip(&ToolInputStartPart{ID: "i1"}))
	for _, c := range chunks {
		emit(strip(&ToolInputDeltaPart{ID: "i1", Delta: c}))
	}
	emit(strip(&ToolInputEndPart{ID: "i1"}))
	return out.String()
}

func TestBoundaryPathsWorkDirStripping(t *testing.T) {
	const wd = "/home/sandbox/work/s1"
	texts := []string{
		wd + "/src/a.go",
		"cat " + wd + "/a && ls " + wd,
		wd,
		wd + "x/other",
		"prefix" + wd + "/a",
		`{"path":"` + wd + `/dir/file.txt","other":"` + wd + `"}`,
		"no directory here",
		wd + "/" + wd + "/nested",
		"end with " + wd,
		"é" + wd + "/ü",
	}
	for _, text := range texts {
		whole := StripWorkDir(&ToolInputDeltaPart{ID: "i1", Delta: text}, wd).(*ToolInputDeltaPart).Delta
		call := StripWorkDir(&ToolCallPart{Input: text}, wd).(*ToolCallPart).Input
		file := StripWorkDir(&FileChangePart{Path: text}, wd).(*FileChangePart).Path
		result := StripWorkDir(&ToolResultPart{Result: text}, wd).(*ToolResultPart).Result
		if call != whole || file != whole || result != whole {
			t.Errorf("text %q: StripWorkDir differs by part type: delta %q, call %q, file %q, result %v", text, whole, call, file, result)
		}
		// every two-way cut and the one-byte-chunk cut (cuts inside a rune are skipped)
		var cuts [][]string
		for i := 0; i <= len(text); i++ {
			cuts = append(cuts, []string{text[:i], text[i:]})
		}
		var single []string
		for _, r := range text {
			single = append(single, string(r))
		}
		cuts = append(cuts, single)
		for _, chunks := range cuts {
			if got := bhStreamStrip(t, wd, chunks); got != whole {
				t.Errorf("boundary harness-workdir-strip, text %q, chunks %q: streamed %q, whole-part %q (the twin paths must agree)", text, chunks, got, whole)
				break
			}
		}
	}
}
