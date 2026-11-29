package harnessutil

// W11a (harness util): the home-relative path boundary.
//
// Boundary: SkillsDir and InstructionsFile name a place under the sandbox HOME;
// an absolute path, a Windows path, a backslash, ".." (anywhere) or a path that
// names the home directory itself must be rejected before the sandbox is
// touched, and an ordinary relative path must stay under HOME.
// Paths (the entries): WriteSkills (SkillsDir) and WriteInstructions
// (InstructionsFile), both through validateHomeRelativePath. The two entries
// must give the same verdict for every row of bpHomePaths (twin-path parity); a
// path an entry accepts must resolve under HOME, one it rejects must leave the
// sandbox without a command, a read or a write. Rows end in "/" or "/." only
// for the instructions file in TS (a file cannot name a directory), so those
// are tabled separately. To run one cell:
//
//	go test ./pkg/harness/harnessutil -run 'TestBoundaryPathsHomeRelative/<entry>/<path>' -v

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

var bpHomePaths = []struct {
	path string
	ok   bool
}{
	{"AGENTS.md", true},
	{".agents/skills", true},
	{"a/b/c", true},
	{"a/./b", true},
	{"..a", true},
	{"a..", true},
	{"/abs", false},
	{"/", false},
	{`C:\x`, false},
	{`C:/x`, false},
	{`a\b`, false},
	{"..", false},
	{"../x", false},
	{"a/../../x", false},
	{"a/..", false},
	{"a/../b", false},
	{"", false},
	{"   ", false},
	{".", false},
	{"./", false},
	{"\x00/../x", false},
}

type bpEntry struct {
	name string
	run  func(sb *memSandbox, path string) error
	// extraRejected are rows only this entry rejects (a file cannot end in a slash).
	extraRejected []string
}

func bpEntries() []bpEntry {
	return []bpEntry{
		{"WriteSkills", func(sb *memSandbox, path string) error {
			_, err := WriteSkills(context.Background(), WriteSkillsOptions{
				Sandbox: sb, HomePath: "/home/user", SkillsDir: path,
				Skills: []harness.Skill{{Name: "s", Content: "c"}},
			})
			return err
		}, nil},
		{"WriteInstructions", func(sb *memSandbox, path string) error {
			_, err := WriteInstructions(context.Background(), WriteInstructionsOptions{
				Sandbox: sb, HomePath: "/home/user", InstructionsFile: path, Instructions: "x",
			})
			return err
		}, []string{"sub/", "sub/.", `sub\`}},
	}
}

func TestBoundaryPathsHomeRelative(t *testing.T) {
	for _, e := range bpEntries() {
		for _, row := range bpHomePaths {
			t.Run(e.name+"/"+row.path, func(t *testing.T) {
				sb := newMemSandbox()
				err := e.run(sb, row.path)
				rejected := err != nil && strings.Contains(err.Error(), "expected a relative POSIX path without traversal")
				if row.ok && err != nil {
					t.Fatalf("%s rejected %q: %v", e.name, row.path, err)
				}
				if !row.ok && !rejected {
					t.Fatalf("%s accepted or mis-reported %q: %v", e.name, row.path, err)
				}
				if !row.ok && (len(sb.runs) != 0 || len(sb.writes) != 0 || len(sb.files) != 0) {
					t.Errorf("%s %q was rejected after touching the sandbox: runs %v writes %d", e.name, row.path, sb.runs, len(sb.writes))
				}
				if row.ok {
					for p := range sb.files {
						if !strings.HasPrefix(p, "/home/user/") {
							t.Errorf("%s %q wrote %q outside HOME", e.name, row.path, p)
						}
					}
					for _, w := range sb.writes {
						if !strings.HasPrefix(w.Path, "/home/user/") {
							t.Errorf("%s %q wrote %q outside HOME", e.name, row.path, w.Path)
						}
					}
				}
			})
		}
		for _, path := range e.extraRejected {
			t.Run(e.name+"/"+path, func(t *testing.T) {
				if err := e.run(newMemSandbox(), path); err == nil {
					t.Errorf("%s accepted %q", e.name, path)
				}
			})
		}
	}
}
