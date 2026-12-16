package harnessutil

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/procleak"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports TS 0f4f233358 (fix(harness): compare protected paths using filesystem
// identity, #25641): write-protected-path-matching.test.ts,
// is-sandbox-write-protected-path.test.ts, plus the platform cases that run on
// the machine (case, Unicode normalization, symlinks, hard links, "..", extra
// separators, a missing target below an existing ancestor).

// r111ts2Sandbox runs scripts with the local bash; prefix, when set, is run
// first in the same shell (the TS tests shadow `stat` the same way).
type r111ts2Sandbox struct {
	providerutils.SandboxSession
	prefix string
	result *providerutils.SandboxRunResult
}

func (s *r111ts2Sandbox) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	if s.result != nil {
		return *s.result, nil
	}
	cmd := procleak.Command(ctx, "bash", "-c", s.prefix+command)
	defer procleak.Reap(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return providerutils.SandboxRunResult{}, err
	}
	return providerutils.SandboxRunResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

// r111ts2StatShim is a prefix that puts a `stat` of the given body first on
// PATH. The TS tests shadow stat with an exported shell function; the guard
// scripts now run in a fresh shell with an empty environment (env -i keeps only
// PATH), which drops exported functions, so the shadow is a program on PATH.
func r111ts2StatShim(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return "export PATH=" + ShellQuote(dir) + `:"$PATH"; `
}

func r111ts2Dir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func r111ts2Check(t *testing.T, sb providerutils.SandboxSession, workDir string, paths, protected []string) bool {
	t.Helper()
	abs := make([]string, len(paths))
	for i, p := range paths {
		abs[i] = workDir + "/" + p
	}
	got, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
		Sandbox: sb, WorkDir: workDir, Paths: abs, WriteProtectedPaths: protected,
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func r111ts2Write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// r111ts2SameFile reports whether two spellings name the same file on disk.
func r111ts2SameFile(a, b string) bool {
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

// TS write-protected-path-matching.test.ts: 'filesystem-aware write protection
// matching' (identity table).
// TS: packages/harness/src/utils/write-protected-path-matching.test.ts :: filesystem-aware write protection matching > $name
func TestR111ts2MatchesByIdentity(t *testing.T) {
	id := func(v string) writeProtectionIdentity { return writeProtectionIdentity{exists: true, id: v} }
	missing := writeProtectionIdentity{}
	for _, tc := range []struct {
		name              string
		protected, target writeProtectionIdentity
		want              bool
	}{
		{"same object", id("1:2"), id("1:2"), true},
		{"different inodes", id("1:2"), id("1:3"), false},
		{"different devices", id("1:2"), id("2:2"), false},
		{"both missing", missing, missing, true},
		{"only target has no identity for case variants", id("1:2"), missing, true},
		{"only protected path has no identity for case variants", missing, id("1:2"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := matchesWriteProtectedPath(
				[]writeProtectionTarget{{path: "/work/MCP.JSON"}}, []string{"/work/mcp.json"},
				writeProtectionIdentities{"/work/mcp.json": tc.protected, "/work/MCP.JSON": tc.target}, true)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TS write-protected-path-matching.test.ts: 'matches filesystem-equivalent
// ancestors'.
func TestR111ts2MatchesEquivalentAncestors(t *testing.T) {
	big := writeProtectionIdentity{exists: true, id: "1:9007199254740993"}
	for _, tc := range [][2]string{
		{"/work/.github", "/work/.GITHUB/new.json"},
		{"/work/.github/mcp.json", "/work/.GITHUB"},
		{"/work/caf\u00e9", "/work/cafe\u0301/new.json"},
		{"/work/Straße", "/work/STRASSE/new.json"},
	} {
		pp := "/" + strings.Join(strings.Split(tc[0], "/")[1:3], "/")
		tp := "/" + strings.Join(strings.Split(tc[1], "/")[1:3], "/")
		got := matchesWriteProtectedPath([]writeProtectionTarget{{path: tc[1]}}, []string{tc[0]},
			writeProtectionIdentities{pp: big, tp: big}, true)
		if !got {
			t.Errorf("%q vs %q: not matched", tc[0], tc[1])
		}
	}
}

// TS: packages/harness/src/utils/write-protected-path-matching.test.ts :: filesystem-aware write protection matching > requires approval when identity inspection is incomplete
func TestR111ts2IncompleteIdentitiesFailClosed(t *testing.T) {
	got := matchesWriteProtectedPath([]writeProtectionTarget{{path: "/work/MCP.JSON"}}, []string{"/work/mcp.json"},
		writeProtectionIdentities{"/work/mcp.json": {exists: true, id: "1:2"}}, true)
	if !got {
		t.Fatal("a prefix missing from the identity map must match")
	}
	// Also the candidate side being absent while the parent is present.
	got = matchesWriteProtectedPath([]writeProtectionTarget{{path: "/work/MCP.JSON"}}, []string{"/work/mcp.json"},
		writeProtectionIdentities{"/work/MCP.JSON": {exists: true, id: "1:2"}}, true)
	if !got {
		t.Fatal("a protected prefix missing from the identity map must match")
	}
}

// TS: packages/harness/src/utils/write-protected-path-matching.test.ts :: filesystem-aware write protection matching > keeps segment boundaries when identities are unavailable
func TestR111ts2KeepsSegmentBoundariesWhenIdentitiesUnavailable(t *testing.T) {
	if matchesWriteProtectedPath([]writeProtectionTarget{{path: "/work/notes.md"}}, []string{"/work/.agents/skills"},
		writeProtectionIdentities{"/work/.agents": {}, "/work/notes.md": {}}, true) {
		t.Error("notes.md matched .agents/skills")
	}
}

// TS: packages/harness/src/utils/write-protected-path-matching.test.ts :: filesystem-aware write protection matching > keeps segment boundaries for missing names
func TestR111ts2KeepsSegmentBoundariesForMissingNames(t *testing.T) {
	if matchesWriteProtectedPath([]writeProtectionTarget{{path: "/work/.CLAUDE-other/file"}}, []string{"/work/.claude"},
		writeProtectionIdentities{"/work/.claude": {}, "/work/.CLAUDE-other": {}}, false) {
		t.Error(".CLAUDE-other matched .claude")
	}
}

// Without identities (the scan-root decision) the conservative comparison
// alone applies: ASCII case variants and any non-ASCII difference match,
// distinct ASCII names do not, and parents longer than the candidate do not.
func TestR111ts2IsInsideNilIdentities(t *testing.T) {
	for _, tc := range []struct {
		parent, candidate string
		want              bool
	}{
		{"/w/.github", "/w/.GITHUB/x", true},
		{"/w/.github", "/w/.github", true},
		{"/w/.github/", "/w//v/../.github/./x", true},
		{"/w/caf\u00e9", "/w/cafe\u0301", true},
		{"/w/.github", "/w/.github-other", false},
		{"/w/.github/a/b", "/w/.github", false},
		{"/", "/anything", true},
		{"/w/x", "/", false},
	} {
		if got := isInsideWriteProtectionPath(tc.parent, tc.candidate, nil); got != tc.want {
			t.Errorf("%q in %q = %v, want %v", tc.candidate, tc.parent, got, tc.want)
		}
	}
}

// TS 'is-sandbox-write-protected-path.test.ts' new WRITE_PROTECTION_TEST_CASES.
func TestR111ts2SandboxMissingCaseVariants(t *testing.T) {
	for _, tc := range []struct {
		name  string
		paths []string
		want  bool
	}{
		{"a case variant of a missing protected file", []string{"CONFIG.JSON"}, true},
		{"a child of a case-variant missing protected directory", []string{".CLAUDE/settings.json"}, true},
		{"a case-variant parent of a missing protected directory", []string{".AGENTS"}, true},
		{"a distinct ASCII sibling of a missing protected directory", []string{".CLAUDE-OTHER/settings.json"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workDir := r111ts2Dir(t)
			if got := r111ts2Check(t, &r111ts2Sandbox{}, workDir, tc.paths, porttoolsEntries); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Stat shadowed by a function that always fails, then malformed I records.
// TS: packages/harness/src/utils/is-sandbox-write-protected-path.test.ts :: isSandboxWriteProtectedPath > requires approval when sandbox identity inspection fails
func TestR111ts2SandboxIdentityFailureAndMalformedRecords(t *testing.T) {
	workDir := r111ts2Dir(t)
	sb := &r111ts2Sandbox{prefix: r111ts2StatShim(t, "exit 1")}
	if !r111ts2Check(t, sb, workDir, []string{"ordinary.txt"}, []string{"config.json"}) {
		t.Fatal("identity inspection failure must require approval")
	}
	for _, out := range []string{
		"I 1 1 0 L3dvcms=\nE\n",  // inode 0
		"I 0 1 2 L3dvcms=\nE\n",  // absent with identity numbers
		"I 1 x 2 L3dvcms=\nE\n",  // non-numeric device
		"I 1 1 02 L3dvcms=\nE\n", // inode with a leading zero
		"I 1 1 L3dvcms=\nE\n",    // missing field
	} {
		res := providerutils.SandboxRunResult{Stdout: out}
		if !r111ts2Check(t, &r111ts2Sandbox{result: &res}, workDir, []string{"ordinary.txt"}, []string{"config.json"}) {
			t.Errorf("%q: not protected", out)
		}
	}
}

// TS: packages/harness/src/utils/is-sandbox-write-protected-path.test.ts :: isSandboxWriteProtectedPath > uses conservative matching when sandbox stat cannot report identities
func TestR111ts2SandboxStatWithoutIdentities(t *testing.T) {
	workDir := r111ts2Dir(t)
	r111ts2Write(t, workDir+"/.agents/skills/test/SKILL.md", "---\nname: test\n---\n")
	sb := &r111ts2Sandbox{prefix: r111ts2StatShim(t, `if [ "$1" = "--help" ]; then printf '%s\n' 'Usage: stat [OPTION]... FILE...' '  -c FORMAT ...'; exit 0; fi; exit 2`)}
	entries := []string{".agents/skills", ".pi"}
	if r111ts2Check(t, sb, workDir, []string{"notes.md"}, entries) {
		t.Error("notes.md must not be protected")
	}
	if !r111ts2Check(t, sb, workDir, []string{".agents/skills/test/SKILL.md"}, entries) {
		t.Error("a protected file must stay protected")
	}
	// Without identities a case variant of an existing protected name still
	// matches (name comparison only).
	if !r111ts2Check(t, sb, workDir, []string{".AGENTS/skills/x.md"}, entries) {
		t.Error("a case variant must match conservatively")
	}
}

// the temp filesystem is case-sensitive) and 'distinguishes existing case
// variants on a case-sensitive filesystem' (skips when it is not).
func TestR111ts2SandboxExistingCaseVariants(t *testing.T) {
	workDir := r111ts2Dir(t)
	r111ts2Write(t, workDir+"/.github/mcp.json", "{}")
	if !r111ts2SameFile(workDir+"/.github/mcp.json", workDir+"/.GITHUB/MCP.JSON") {
		t.Skip("temp filesystem is case-sensitive; the identity path cannot be exercised here")
	}
	for _, tc := range []struct {
		paths     []string
		protected []string
	}{
		{[]string{".GITHUB/MCP.JSON"}, []string{".github/mcp.json"}},
		{[]string{".GITHUB"}, []string{".github/mcp.json"}},
		{[]string{".GITHUB/new.json"}, []string{".github"}},
		{[]string{".GITHUB/NEW.JSON"}, []string{".github/new.json"}},
		{[]string{"ordinary.txt", ".GITHUB/MCP.JSON"}, []string{".github/mcp.json"}},
	} {
		if !r111ts2Check(t, &r111ts2Sandbox{}, workDir, tc.paths, tc.protected) {
			t.Errorf("%v vs %v: not protected", tc.paths, tc.protected)
		}
	}
	// A symlink out of a protected tree is collected when the canonical
	// spelling of the workspace uses another case.
	if err := os.Mkdir(workDir+"/shared", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared", workDir+"/.github/link"); err != nil {
		t.Fatal(err)
	}
	if !r111ts2Check(t, &r111ts2Sandbox{}, workDir, []string{"shared/new.json"}, []string{".GITHUB"}) {
		t.Error("symlink target of a case-variant protected root not protected")
	}
}

func TestR111ts2SandboxCaseSensitiveDistinct(t *testing.T) {
	workDir := r111ts2Dir(t)
	if err := os.Mkdir(workDir+"/.github", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(workDir + "/.GITHUB"); err == nil {
		t.Skip("temp filesystem is case-insensitive")
	}
	if err := os.Mkdir(workDir+"/.GITHUB", 0o755); err != nil {
		t.Fatal(err)
	}
	r111ts2Write(t, workDir+"/.github/mcp.json", "{}")
	r111ts2Write(t, workDir+"/.GITHUB/MCP.JSON", "{}")
	if r111ts2Check(t, &r111ts2Sandbox{}, workDir, []string{".GITHUB/MCP.JSON"}, []string{".github/mcp.json"}) {
		t.Error("a distinct existing directory on a case-sensitive filesystem must not match")
	}
}

// TS: packages/harness/src/utils/is-sandbox-write-protected-path.test.ts :: isSandboxWriteProtectedPath > fails closed for ambiguous missing Unicode names
func TestR111ts2SandboxAmbiguousMissingUnicode(t *testing.T) {
	workDir := r111ts2Dir(t)
	if !r111ts2Check(t, &r111ts2Sandbox{}, workDir, []string{"cafe\u0301/settings.json"}, []string{"caf\u00e9"}) {
		t.Fatal("a missing NFD spelling of a missing NFC protected name must require approval")
	}
}

// Existing Unicode spellings: NFC protected directory, NFD target (APFS and
// HFS+ treat them as one name). Skipped where the filesystem keeps them apart.
func TestR111ts2SandboxExistingUnicodeNormalization(t *testing.T) {
	workDir := r111ts2Dir(t)
	r111ts2Write(t, workDir+"/caf\u00e9/a.json", "{}")
	if !r111ts2SameFile(workDir+"/caf\u00e9", workDir+"/cafe\u0301") {
		t.Skip("temp filesystem does not treat NFC and NFD names as one")
	}
	if !r111ts2Check(t, &r111ts2Sandbox{}, workDir, []string{"cafe\u0301/a.json"}, []string{"caf\u00e9"}) {
		t.Error("NFD spelling of an existing NFC protected directory not protected")
	}
	if !r111ts2Check(t, &r111ts2Sandbox{}, workDir, []string{"cafe\u0301"}, []string{"caf\u00e9/a.json"}) {
		t.Error("NFD parent of an existing protected file not protected")
	}
}

// Equivalent spellings by ".." , extra and trailing separators, symlinked
// parents, hard links and a missing file under an existing protected
// directory. These decide the same on every filesystem.
func TestR111ts2SandboxEquivalentSpellings(t *testing.T) {
	workDir := r111ts2Dir(t)
	r111ts2Write(t, workDir+"/.claude/settings.json", "{}")
	r111ts2Write(t, workDir+"/other/f.txt", "x")
	if err := os.Symlink(".claude", workDir+"/alias"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../.claude", workDir+"/other/up"); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(workDir+"/.claude/settings.json", workDir+"/hard.json"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"other/../.claude/settings.json", true},
		{"./.claude//settings.json", true},
		{".claude/settings.json/", true},
		{".claude/./new.txt", true},
		{".claude/missing/deep/new.txt", true},
		{"alias/settings.json", true},
		{"alias/new.txt", true},
		{"other/up/new.txt", true},
		{"other/up/../f.txt", false}, // the kernel resolves up to .claude, then ".." to the work dir
		{"hard.json", true},
		{"other/f.txt", false},
		{"other/new.txt", false},
		{".claudeX/new.txt", false},
	} {
		if got := r111ts2Check(t, &r111ts2Sandbox{}, workDir, []string{tc.path}, []string{".claude"}); got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.path, got, tc.want)
		}
	}
}

// A protected entry that is itself a symlink elsewhere: the literal location
// under the work dir and the canonical target both protect.
func TestR111ts2SandboxProtectedSymlinkRoot(t *testing.T) {
	workDir := r111ts2Dir(t)
	outside := r111ts2Dir(t)
	r111ts2Write(t, outside+"/real/cfg.json", "{}")
	if err := os.Symlink(outside+"/real", workDir+"/.claude"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside + "/real/cfg.json", outside + "/real/new.json", workDir + "/.claude/new.json", workDir + "/.CLAUDE/new.json"} {
		got, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
			Sandbox: &r111ts2Sandbox{}, WorkDir: workDir, Paths: []string{p}, WriteProtectedPaths: []string{".claude"},
		})
		if err != nil || !got {
			t.Errorf("%s: got %v err %v", p, got, err)
		}
	}
}
