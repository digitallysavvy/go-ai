package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Round 118: appendonly end to end on a throwaway git repository. A comment-only
// change plus a trailer is accepted by design; a row removal without a trailer
// that covers that file must fail in every shape a row can disappear.

const r118aoFile = "pkg/internal/registrylint/x.tsv"

func r118aoGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestR118infraAppendOnlyEveryShapeOfRemoval(t *testing.T) {
	base := "# header\nk1\tv1\tr1\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n"
	type tc struct {
		name     string
		file     string // content of the table after (empty + del: deleted)
		del      bool
		msg      string // commit message of the change
		extra    map[string]string
		wantFail bool
	}
	cases := []tc{
		{name: "row removed, no trailer", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "drop a row", wantFail: true},
		{name: "row removed, trailer for the file", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "drop a row\n\nSpec-Change(" + r118aoFile + "): ruled"},
		{name: "row removed, trailer for another file", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "drop a row\n\nSpec-Change(pkg/internal/registrylint/other.tsv): ruled", wantFail: true},
		{name: "row removed, directory trailer", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "drop a row\n\nSpec-Change(pkg/internal/registrylint/): ruled"},
		{name: "row removed, bare trailer", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "drop a row\n\nSpec-Change: ruled", wantFail: true},
		{name: "row removed, trailer without a reason", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "drop a row\n\nSpec-Change(" + r118aoFile + "):", wantFail: true},
		{name: "row turned into a comment", file: "# header\n#k1\tv1\tr1\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "comment a row out", wantFail: true},
		{name: "row key edited", file: "# header\nk1x\tv1\tr1\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "rename a key", wantFail: true},
		{name: "one of two rows with the same key removed", file: "# header\nk1\tv1\tr1\nk2\tv2\tr2\nk3\tv3\tr3\n", msg: "drop a duplicate", wantFail: true},
		{name: "row moved down", file: "# header\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\nk1\tv1\tr1\n", msg: "reorder"},
		{name: "later column filled in", file: "# header\nk1\tv1\tNEW\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "fill in a column"},
		{name: "row added", file: base + "k4\tv4\tr4\n", msg: "add a row"},
		{name: "comment-only change, no trailer", file: "# header changed\nk1\tv1\tr1\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "reword the header"},
		{name: "comment-only change plus a trailer", file: "# header changed\nk1\tv1\tr1\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n", msg: "reword the header\n\nSpec-Change(" + r118aoFile + "): reason"},
		{name: "whitespace-only row removal is not a row", file: "# header\nk1\tv1\tr1\nk2\tv2\tr2\nk2\tv2b\tr2b\nk3\tv3\tr3\n\n\n", msg: "blank lines"},
		{name: "CRLF rewrite of the same rows", file: strings.ReplaceAll(base, "\n", "\r\n"), msg: "crlf"},
		{name: "file deleted", del: true, msg: "delete the table", wantFail: true},
		{name: "file deleted, trailer", del: true, msg: "delete the table\n\nSpec-Change(" + r118aoFile + "): ruled"},
		{name: "table emptied", file: "# header\n", msg: "empty it", wantFail: true},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			r118aoGit(t, dir, "init", "-q", "-b", "main")
			p := filepath.Join(dir, filepath.FromSlash(r118aoFile))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(base), 0o644); err != nil {
				t.Fatal(err)
			}
			r118aoGit(t, dir, "add", "-A")
			r118aoGit(t, dir, "commit", "-q", "-m", "base")
			baseSHA := r118aoGit(t, dir, "rev-parse", "HEAD")
			r118aoGit(t, dir, "checkout", "-q", "-b", "pr")
			if c.del {
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(p, []byte(c.file), 0o644); err != nil {
				t.Fatal(err)
			}
			r118aoGit(t, dir, "add", "-A")
			r118aoGit(t, dir, "commit", "-q", "-m", c.msg)
			head := r118aoGit(t, dir, "rev-parse", "HEAD")
			t.Chdir(dir)
			code, err := runAppendOnly([]string{baseSHA, head})
			if err != nil {
				t.Fatalf("runAppendOnly: %v", err)
			}
			if failed := code == 1; failed != c.wantFail {
				t.Errorf("exit code %d, want failure=%v", code, c.wantFail)
			}
		})
	}
}
