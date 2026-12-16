package bridges

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The TS isWriteProtectedPath cases (harness/src/bridge/is-write-protected-path.test.ts)
// run against the guard bundled in each embedded bridge.mjs, under node, with
// the TS cases' own setup, paths and protected entries. The guard functions are
// extracted from the bundle as in protected_path_case_test.go (see
// guardModule there). Difference from TS: vi.mock of node:fs/promises.stat
// (the identity-inspection case) is a local wrapper module that rejects its
// first call with EIO, imported in place of the real stat.

// writeProtectionEntries is WRITE_PROTECTION_TEST_ENTRIES.
var writeProtectionEntries = []string{".agents/skills", ".claude", "config.json"}

type guardSpec struct {
	Cwd       *string  `json:"cwd,omitempty"`
	Paths     []string `json:"paths"`
	Protected []string `json:"protected"`
}

type guardResult struct {
	OK  bool   `json:"ok"`
	Err string `json:"err"`
}

// requireNode returns the node binary. A test that carries TS case credit
// must run, so a missing node fails it.
func requireNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is required to run the embedded bridge JS: %v", err)
	}
	return node
}

func guardModuleFor(t *testing.T, bundle string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("import * as fsp from \"node:fs/promises\";\nimport path from \"node:path\";\n")
	b.WriteString("const { lstat, readdir, realpath } = fsp;\n")
	b.WriteString("let failStatOnce = process.argv[4] === \"eio\";\n")
	b.WriteString("const stat = async (...args) => {\n  if (failStatOnce) { failStatOnce = false; throw Object.assign(new Error(\"Unable to inspect identity\"), { code: \"EIO\" }); }\n  return fsp.stat(...args);\n};\n")
	for _, name := range protectedPathFuncs {
		b.WriteString(extractTopLevelFunc(bundle, name))
		b.WriteString("\n")
	}
	if extractTopLevelFunc(bundle, "isWriteProtectedPath") == "" {
		t.Fatal("bundle has no isWriteProtectedPath")
	}
	b.WriteString(`
const [workDir, specsJSON] = process.argv.slice(2);
const out = [];
for (const s of JSON.parse(specsJSON)) {
  try {
    out.push({ ok: await isWriteProtectedPath({ workDir, ...(s.cwd != null ? { cwd: s.cwd } : {}), paths: s.paths, writeProtectedPaths: s.protected }) });
  } catch (e) {
    out.push({ err: e?.constructor?.name ?? "unknown" });
  }
}
console.log(JSON.stringify(out));
`)
	return b.String()
}

// forEachGuard runs fn once per embedded adapter bundle that carries the
// guard, with a fresh working directory.
func forEachGuard(t *testing.T, resolve bool, fn func(t *testing.T, run func(extra string, specs ...guardSpec) []guardResult, workDir string)) {
	t.Helper()
	node := requireNode(t)
	for _, adapter := range []Adapter{ACP, ClaudeCode, OpenCode, DeepAgents} {
		t.Run(string(adapter), func(t *testing.T) {
			data, ok, err := BridgeEntry(adapter)
			if err != nil || !ok {
				t.Fatalf("BridgeEntry(%s): ok=%v err=%v", adapter, ok, err)
			}
			script := filepath.Join(t.TempDir(), "guard.mjs")
			if err := os.WriteFile(script, []byte(guardModuleFor(t, string(data))), 0o600); err != nil {
				t.Fatal(err)
			}
			workDir, err := os.MkdirTemp(t.TempDir(), "write-protection-")
			if err != nil {
				t.Fatal(err)
			}
			if resolve {
				if workDir, err = filepath.EvalSymlinks(workDir); err != nil {
					t.Fatal(err)
				}
			}
			run := func(extra string, specs ...guardSpec) []guardResult {
				enc, _ := json.Marshal(specs)
				args := []string{script, workDir, string(enc)}
				if extra != "" {
					args = append(args, extra)
				}
				cmd := exec.Command(node, args...)
				cmd.Dir = workDir
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("node: %v\n%s", err, out)
				}
				var got []guardResult
				if err := json.Unmarshal(out, &got); err != nil || len(got) != len(specs) {
					t.Fatalf("unexpected node output %q: %v", out, err)
				}
				return got
			}
			fn(t, run, workDir)
		})
	}
}

func mustMkdirAll(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, p string) {
	t.Helper()
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func withSkill(t *testing.T, workDir string) {
	t.Helper()
	mustMkdirAll(t, filepath.Join(workDir, ".agents/skills/test"))
	mustWrite(t, filepath.Join(workDir, ".agents/skills/test/SKILL.md"), "---\nname: test\ndescription: Test skill.\n---\n")
}

func TestTSIsWriteProtectedPathCases(t *testing.T) {
	type tc struct {
		name      string
		setup     func(t *testing.T, workDir string)
		paths     []string
		protected bool
	}
	cases := []tc{
		{"an unprotected file", withSkill, []string{"TEST.md"}, false},
		{"a file inside a protected directory", withSkill, []string{".agents/skills/test/SKILL.md"}, true},
		{"a new file inside a missing protected directory", nil, []string{".claude/settings.json"}, true},
		{"a protected file", nil, []string{"config.json"}, true},
		{"a case variant of a missing protected file", nil, []string{"CONFIG.JSON"}, true},
		{"a child of a case-variant missing protected directory", nil, []string{".CLAUDE/settings.json"}, true},
		{"a case-variant parent of a missing protected directory", nil, []string{".AGENTS"}, true},
		{"a distinct ASCII sibling of a missing protected directory", nil, []string{".CLAUDE-OTHER/settings.json"}, false},
		{"a parent of a protected directory", withSkill, []string{".agents"}, true},
		{"a sibling sharing a protected name prefix", withSkill, []string{".agents/skills-other/file.md"}, false},
		{"any of several paths", withSkill, []string{"TEST.md", ".agents/skills/test/SKILL.md"}, true},
		{"an alias that points into a protected directory", func(t *testing.T, w string) {
			withSkill(t, w)
			mustSymlink(t, ".agents/skills", filepath.Join(w, "skills"))
		}, []string{"skills/test/SKILL.md"}, true},
		{"the target of a symlink inside a protected directory", func(t *testing.T, w string) {
			withSkill(t, w)
			mustMkdirAll(t, filepath.Join(w, "shared"))
			mustSymlink(t, "../../shared", filepath.Join(w, ".agents/skills/shared"))
		}, []string{"shared/new.md"}, true},
		{"a target reached through nested symlinks", func(t *testing.T, w string) {
			withSkill(t, w)
			mustMkdirAll(t, filepath.Join(w, "first"))
			mustMkdirAll(t, filepath.Join(w, "second"))
			mustSymlink(t, "../../first", filepath.Join(w, ".agents/skills/first"))
			mustSymlink(t, "../second", filepath.Join(w, "first/second"))
		}, []string{"second/new.md"}, true},
		{"a file targeted by a symlink inside a protected directory", func(t *testing.T, w string) {
			withSkill(t, w)
			mustWrite(t, filepath.Join(w, "notes.md"), "notes\n")
			mustSymlink(t, "../../notes.md", filepath.Join(w, ".agents/skills/notes.md"))
		}, []string{"notes.md"}, true},
		{"a hard-linked file while a protected path exists", func(t *testing.T, w string) {
			withSkill(t, w)
			if err := os.Link(filepath.Join(w, ".agents/skills/test/SKILL.md"), filepath.Join(w, "hard.md")); err != nil {
				t.Fatal(err)
			}
		}, []string{"hard.md"}, true},
		{"a hard-linked file while no protected path exists", func(t *testing.T, w string) {
			mustWrite(t, filepath.Join(w, "one.md"), "one\n")
			if err := os.Link(filepath.Join(w, "one.md"), filepath.Join(w, "two.md")); err != nil {
				t.Fatal(err)
			}
		}, []string{"two.md"}, false},
		{"any write while a protected directory holds a dangling symlink", func(t *testing.T, w string) {
			withSkill(t, w)
			mustSymlink(t, "missing", filepath.Join(w, ".agents/skills/dangling"))
		}, []string{"TEST.md"}, true},
		{"a looping symlink", func(t *testing.T, w string) {
			mustSymlink(t, "loop-b", filepath.Join(w, "loop-a"))
			mustSymlink(t, "loop-a", filepath.Join(w, "loop-b"))
		}, []string{"loop-a"}, true},
		{"a normalized parent component after a symlink", func(t *testing.T, w string) {
			withSkill(t, w)
			mustMkdirAll(t, filepath.Join(w, "deep/nested"))
			mustSymlink(t, "deep/nested", filepath.Join(w, "link"))
		}, []string{"link/../.agents/skills/new.md"}, true},
		{"any write when protected directories exceed the scan limit", func(t *testing.T, w string) {
			mustMkdirAll(t, filepath.Join(w, ".agents/skills/many"))
			for i := 0; i < 2001; i++ {
				mustWrite(t, filepath.Join(w, fmt.Sprintf(".agents/skills/many/%d.md", i)), "")
			}
		}, []string{"TEST.md"}, true},
	}
	// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > reports $name as protected: $protected
	t.Run("reports $name as protected: $protected", func(t *testing.T) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
					if c.setup != nil {
						c.setup(t, workDir)
					}
					got := run("", guardSpec{Paths: c.paths, Protected: writeProtectionEntries})[0]
					if got.Err != "" || got.OK != c.protected {
						t.Errorf("protected = %+v, want %v", got, c.protected)
					}
				})
			})
		}
	})
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > resolves relative paths against cwd
func TestTSIsWriteProtectedPathResolvesRelativePathsAgainstCwd(t *testing.T) {
	forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
		mustMkdirAll(t, filepath.Join(workDir, ".claude"))
		cwd := filepath.Join(workDir, ".claude")
		got := run("", guardSpec{Cwd: &cwd, Paths: []string{"settings.json"}, Protected: writeProtectionEntries})[0]
		if got.Err != "" || !got.OK {
			t.Errorf("got %+v, want protected", got)
		}
	})
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > accepts absolute paths
func TestTSIsWriteProtectedPathAcceptsAbsolutePaths(t *testing.T) {
	// the TS case resolves the work directory with realpath first
	forEachGuard(t, true, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
		got := run("", guardSpec{Paths: []string{filepath.Join(workDir, ".claude/settings.json")}, Protected: writeProtectionEntries})[0]
		if got.Err != "" || !got.OK {
			t.Errorf("got %+v, want protected", got)
		}
	})
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > reports $name as protected
func TestTSIsWriteProtectedPathReportsUnusablePathsAsProtected(t *testing.T) {
	relative := "relative"
	for _, c := range []struct {
		name string
		spec guardSpec
	}{
		{"no paths", guardSpec{Paths: []string{}}},
		{"an empty path", guardSpec{Paths: []string{""}}},
		{"a relative path without an absolute cwd", guardSpec{Paths: []string{"TEST.md"}, Cwd: &relative}},
	} {
		t.Run(c.name, func(t *testing.T) {
			forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
				c.spec.Protected = writeProtectionEntries
				got := run("", c.spec)[0]
				if got.Err != "" || !got.OK {
					t.Errorf("got %+v, want protected", got)
				}
			})
		})
	}
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > compares existing case variants using filesystem identity
func TestTSIsWriteProtectedPathComparesExistingCaseVariantsUsingFilesystemIdentity(t *testing.T) {
	// Runs on macOS and Windows (case-insensitive default volumes); the
	// case-sensitive twin below runs on Linux. CI: macos-latest runs this one.
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("Skipping: needs a case-insensitive volume (macOS, Windows)")
	}
	forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
		mustMkdirAll(t, filepath.Join(workDir, ".github"))
		mustWrite(t, filepath.Join(workDir, ".github/mcp.json"), "{}")
		exact, err := os.Stat(filepath.Join(workDir, ".github/mcp.json"))
		if err != nil {
			t.Fatal(err)
		}
		variant, err := os.Stat(filepath.Join(workDir, ".GITHUB/MCP.JSON"))
		if err != nil || !os.SameFile(exact, variant) {
			t.Fatalf("the temp volume on %s is expected to be case-insensitive (variant stat: %v)", runtime.GOOS, err)
		}
		for _, c := range []struct {
			paths, protected []string
		}{
			{[]string{".GITHUB/MCP.JSON"}, []string{".github/mcp.json"}},
			{[]string{".GITHUB"}, []string{".github/mcp.json"}},
			{[]string{".GITHUB/new.json"}, []string{".github"}},
			{[]string{".GITHUB/NEW.JSON"}, []string{".github/new.json"}},
			{[]string{"ordinary.txt", ".GITHUB/MCP.JSON"}, []string{".github/mcp.json"}},
		} {
			got := run("", guardSpec{Paths: c.paths, Protected: c.protected})[0]
			if got.Err != "" || !got.OK {
				t.Errorf("%v under %v: got %+v, want protected", c.paths, c.protected, got)
			}
		}
		// A symlink out of a protected tree must still be collected when its
		// canonical spelling uses a differently cased workspace name.
		mustMkdirAll(t, filepath.Join(workDir, "shared"))
		mustSymlink(t, "../shared", filepath.Join(workDir, ".github/link"))
		got := run("", guardSpec{Paths: []string{"shared/new.json"}, Protected: []string{".GITHUB"}})[0]
		if got.Err != "" || !got.OK {
			t.Errorf("symlink out of a protected tree: got %+v, want protected", got)
		}
	})
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > distinguishes existing case variants on a case-sensitive filesystem
func TestTSIsWriteProtectedPathDistinguishesExistingCaseVariantsOnACaseSensitiveFilesystem(t *testing.T) {
	// CI: ubuntu-latest runs this one.
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("Skipping: needs a case-sensitive volume (Linux)")
	}
	forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
		mustMkdirAll(t, filepath.Join(workDir, ".github"))
		if _, err := os.Stat(filepath.Join(workDir, ".GITHUB")); err == nil {
			t.Fatalf("the temp volume on %s is expected to be case-sensitive", runtime.GOOS)
		}
		mustMkdirAll(t, filepath.Join(workDir, ".GITHUB"))
		mustWrite(t, filepath.Join(workDir, ".github/mcp.json"), "{}")
		mustWrite(t, filepath.Join(workDir, ".GITHUB/MCP.JSON"), "{}")
		got := run("", guardSpec{Paths: []string{".GITHUB/MCP.JSON"}, Protected: []string{".github/mcp.json"}})[0]
		if got.Err != "" || got.OK {
			t.Errorf("got %+v, want not protected", got)
		}
	})
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > fails closed for ambiguous missing Unicode names
func TestTSIsWriteProtectedPathFailsClosedForAmbiguousMissingUnicodeNames(t *testing.T) {
	forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
		got := run("", guardSpec{Paths: []string{"cafe\u0301/settings.json"}, Protected: []string{"caf\u00e9"}})[0]
		if got.Err != "" || !got.OK {
			t.Errorf("got %+v, want protected", got)
		}
	})
}

// TS: packages/harness/src/bridge/is-write-protected-path.test.ts :: isWriteProtectedPath > requires approval when filesystem identity inspection fails
func TestTSIsWriteProtectedPathRequiresApprovalWhenFilesystemIdentityInspectionFails(t *testing.T) {
	forEachGuard(t, false, func(t *testing.T, run func(string, ...guardSpec) []guardResult, workDir string) {
		got := run("eio", guardSpec{Paths: []string{"ordinary.txt"}, Protected: []string{"config.json"}})[0]
		if got.Err != "" || !got.OK {
			t.Errorf("got %+v, want protected", got)
		}
	})
}
