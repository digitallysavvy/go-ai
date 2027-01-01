package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spec-Change-Restates(<sha>): <file>: <reason> in a later commit of the range
// repairs the bare "Spec-Change:" lines of the named commit (a format error),
// when its file-named lines cover every append-only removal that commit made.
// It never covers a removal that no Spec-Change line announced. End to end on
// a throwaway repository through runAppendOnly.

const (
	aoRestF = "pkg/internal/registrylint/x.tsv"
	aoRestG = "pkg/internal/registrylint/y.tsv"
	aoRestT = "pkg/a/a_test.go"
)

type aoRestRepo struct {
	t   *testing.T
	dir string
}

func newAORestRepo(t *testing.T) *aoRestRepo {
	t.Helper()
	r := &aoRestRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.write(aoRestF, "# header\nk1\tv1\nk2\tv2\nk3\tv3\ns1\tf\n")
	r.write(aoRestG, "# header\ng1\tv1\ng2\tv2\ns1\tg\n")
	r.write(aoRestT, "package a\n")
	r.commit("base")
	return r
}

func (r *aoRestRepo) git(args ...string) string { r.t.Helper(); return r118aoGit(r.t, r.dir, args...) }

func (r *aoRestRepo) write(path, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// dropRow removes the row with the given key from a table of the work tree.
func (r *aoRestRepo) dropRow(path, key string) {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, filepath.FromSlash(path)))
	if err != nil {
		r.t.Fatal(err)
	}
	var keep []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, key+"\t") {
			keep = append(keep, l)
		}
	}
	r.write(path, strings.Join(keep, "\n"))
}

func (r *aoRestRepo) commit(msg string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r *aoRestRepo) run(base, head string) (int, string) {
	r.t.Helper()
	r.t.Chdir(r.dir)
	stderr := os.Stderr
	f, err := os.CreateTemp(r.t.TempDir(), "stderr")
	if err != nil {
		r.t.Fatal(err)
	}
	os.Stderr = f
	code, err := runAppendOnly([]string{base, head})
	os.Stderr = stderr
	if err != nil {
		r.t.Fatalf("runAppendOnly: %v", err)
	}
	b, _ := os.ReadFile(f.Name())
	_ = f.Close()
	return code, string(b)
}

func TestAppendOnlyRestates(t *testing.T) {
	type tc struct {
		name string
		// build makes the commits after the base and returns base and head.
		build    func(r *aoRestRepo, base string) string
		wantFail bool
		wantText string // a fragment of the failure report
	}
	cases := []tc{
		{name: "bare line, no restatement, still fails", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			return r.commit("drop k1\n\nSpec-Change: k1 is gone")
		}, wantFail: true, wantText: "Spec-Change without a file"},
		{name: "restated with the file: accepted", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
		}},
		{name: "restated with an unambiguous short sha: accepted", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x[:9] + "): " + aoRestF + ": k1 is gone")
		}},
		{name: "restated, no removal in the commit, test file named: accepted", build: func(r *aoRestRepo, base string) string {
			r.write(aoRestT, "package a\n\n// changed\n")
			x := r.commit("change a test\n\nSpec-Change: a_test.go expects the new URL")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestT + ": expects the new URL")
		}},
		{name: "restated without a file", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "restated with a file the commit did not change", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone\nSpec-Change-Restates(" + x + "): pkg/other/z.go: typo")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "restated without a reason", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ":")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "one removal of the commit uncovered", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			r.dropRow(aoRestG, "g1")
			x := r.commit("drop k1 and g1\n\nSpec-Change: k1 and g1 are gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: aoRestG},
		{name: "sha outside the range", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			r.commit("drop k1\n\nSpec-Change(" + aoRestF + "): k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + base + "): " + aoRestF + ": the base")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "restating a commit that has no bare line", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change(" + aoRestF + "): k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "restating a commit with no Spec-Change line at all", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1 silently")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "restatement does not cover another commit's removal in the same file", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			r.dropRow(aoRestF, "k2")
			r.commit("drop k2 silently")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "k2"},
		{name: "restatement does not cover the same key removed from another file", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestG, "s1")
			x := r.commit("drop s1 of y\n\nSpec-Change: s1 is gone")
			r.dropRow(aoRestF, "s1")
			r.commit("drop s1 of x silently")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestG + ": s1 is gone")
		}, wantFail: true, wantText: aoRestF},
		{name: "two bare commits, one restated", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			r.dropRow(aoRestG, "g1")
			r.commit("drop g1\n\nSpec-Change: g1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "Spec-Change without a file"},
		{name: "wildcard sha", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(*): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "two shas in one trailer", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + ", " + base + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "sha shorter than 7", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x[:6] + "): " + aoRestF + ": k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "directory in place of a file", build: func(r *aoRestRepo, base string) string {
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			return r.commit("restate\n\nSpec-Change-Restates(" + x + "): pkg/internal/registrylint/: k1 is gone")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
		{name: "restating commit is not a descendant of the named commit", build: func(r *aoRestRepo, base string) string {
			r.git("checkout", "-q", "-b", "side")
			r.dropRow(aoRestF, "k1")
			x := r.commit("drop k1\n\nSpec-Change: k1 is gone")
			r.git("checkout", "-q", "main")
			r.commit("restate\n\nSpec-Change-Restates(" + x + "): " + aoRestF + ": k1 is gone")
			r.git("merge", "-q", "--no-ff", "-m", "merge side", "side")
			return r.git("rev-parse", "HEAD")
		}, wantFail: true, wantText: "Spec-Change-Restates"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newAORestRepo(t)
			base := r.git("rev-parse", "HEAD")
			head := c.build(r, base)
			code, report := r.run(base, head)
			if failed := code == 1; failed != c.wantFail {
				t.Fatalf("exit code %d, want failure=%v\n%s", code, c.wantFail, report)
			}
			if c.wantFail && !strings.Contains(report, c.wantText) {
				t.Errorf("report does not name %q:\n%s", c.wantText, report)
			}
		})
	}
}
