package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// r110repo is a scratch git repository for running the checks end to end.
type r110repo struct {
	t   *testing.T
	dir string
}

func newR110repo(t *testing.T) *r110repo {
	dir := t.TempDir()
	r := &r110repo{t, dir}
	r.git("init", "-q", "-b", "main")
	t.Chdir(dir)
	return r
}

func (r *r110repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *r110repo) write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *r110repo) commit(msg string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

const (
	r110tsv    = "pkg/internal/registrylint/walkers.tsv"
	r110golden = "pkg/providers/testdata/golden/openai/cell.json"
	r110seed   = "pkg/ai/testdata/fuzz/FuzzA/seed1"
)

func r110base(t *testing.T) (*r110repo, string) {
	r := newR110repo(t)
	r.write(r110tsv, "# walkers\na\tone\nb\ttwo\nc\tthree\n")
	r.write(r110golden, "{\n  \"a\": 1\n}\n# not a comment in a golden\n")
	r.write(r110seed, "go test fuzz v1\nstring(\"x\")\n")
	r.write("pkg/providers/testdata/golden/openai/with space.json", "{}\n")
	r.write("pkg/other/other.go", "package other\n")
	return r, r.commit("base")
}

// r110append runs the append-only check over base..HEAD and returns its exit code.
func r110append(t *testing.T, base string) int {
	t.Helper()
	code, err := runAppendOnly([]string{base, "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// Rows and files of the protected tables: what removes, what only appends.
func TestR110AppendOnlyEndToEnd(t *testing.T) {
	cases := []struct {
		name string
		edit func(r *r110repo)
		msg  string
		code int
	}{
		{"append a row, a seed and a golden", func(r *r110repo) {
			r.write(r110tsv, "# walkers\na\tone\nb\ttwo\nc\tthree\nd\tfour\n")
			r.write("pkg/ai/testdata/fuzz/FuzzA/seed2", "go test fuzz v1\nstring(\"y\")\n")
			r.write("pkg/providers/testdata/golden/openai/new.json", "{}\n")
		}, "grow", 0},
		{"fill in a status column", func(r *r110repo) { r.write(r110tsv, "# walkers\na\tone\nb\ttwo\nc\tcovered:TestX\n") }, "fill", 0},
		{"reorder rows", func(r *r110repo) { r.write(r110tsv, "# walkers\nc\tthree\nb\ttwo\na\tone\n") }, "reorder", 0},
		{"remove a row", func(r *r110repo) { r.write(r110tsv, "# walkers\na\tone\nc\tthree\n") }, "drop", 1},
		{"edit a row (first column)", func(r *r110repo) { r.write(r110tsv, "# walkers\na\tone\nb2\ttwo\nc\tthree\n") }, "edit", 1},
		{"edit a seed line", func(r *r110repo) { r.write(r110seed, "go test fuzz v1\nstring(\"changed\")\n") }, "edit seed", 1},
		{"edit a golden line that starts with #", func(r *r110repo) {
			r.write(r110golden, "{\n  \"a\": 1\n}\n# changed\n")
		}, "edit golden", 1},
		{"remove a golden", func(r *r110repo) { r.git("rm", "-q", r110golden) }, "rm golden", 1},
		{"remove a golden whose name has a space", func(r *r110repo) { r.git("rm", "-q", "pkg/providers/testdata/golden/openai/with space.json") }, "rm golden", 1},
		{"remove a seed", func(r *r110repo) { r.git("rm", "-q", r110seed) }, "rm seed", 1},
		{"rename a protected file", func(r *r110repo) { r.git("mv", r110tsv, "pkg/internal/registrylint/walkers2.tsv") }, "rename", 1},
		{"move a golden out of the golden directory", func(r *r110repo) { r.git("mv", r110golden, "pkg/providers/cell.json") }, "move", 1},
		{"delete the table", func(r *r110repo) { r.git("rm", "-q", r110tsv) }, "rm table", 1},
		{"unprotected file removed", func(r *r110repo) { r.git("rm", "-q", "pkg/other/other.go") }, "rm other", 0},
		// Trailers: the file must be the one removed; prose does not count.
		{"trailer for the file", func(r *r110repo) { r.git("rm", "-q", r110golden) }, "rm golden\n\nSpec-Change(" + r110golden + "): ruling 5", 0},
		{"trailer for a different file", func(r *r110repo) { r.git("rm", "-q", r110golden) }, "rm golden\n\nSpec-Change(" + r110tsv + "): ruling 5", 1},
		{"trailer for a sibling directory", func(r *r110repo) { r.git("rm", "-q", r110golden) }, "rm golden\n\nSpec-Change(pkg/ai/testdata/fuzz/): r", 1},
		{"trailer for a prefix that is not a directory", func(r *r110repo) { r.git("rm", "-q", r110golden) }, "rm golden\n\nSpec-Change(pkg/providers/testdata/gold): r", 1},
		{"trailer for the directory", func(r *r110repo) { r.git("rm", "-q", r110golden) }, "rm golden\n\nSpec-Change(pkg/providers/testdata/golden/): r", 0},
		{"prose line with the key does not satisfy the gate", func(r *r110repo) { r.git("rm", "-q", r110golden) },
			"rm golden\n\nSpec-Change(" + r110golden + "): written as prose\n\nand a last paragraph", 1},
		{"bare trailer fails even without a removal", func(r *r110repo) { r.write("pkg/other/other.go", "package other\n\nvar X = 1\n") }, "x\n\nSpec-Change: ruling", 1},
		{"prose line with a bare key is not a trailer", func(r *r110repo) { r.write("pkg/other/other.go", "package other\n\nvar X = 1\n") }, "x\n\nThe Spec-Change: line needs a file.\n\nmore", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, base := r110base(t)
			c.edit(r)
			r.commit(c.msg)
			if got := r110append(t, base); got != c.code {
				t.Errorf("exit %d, want %d", got, c.code)
			}
		})
	}
}
