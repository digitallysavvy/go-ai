package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRunListsAddedRemovedAndRetitled(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	write := func(src string) {
		p := filepath.Join(dir, "packages", "zai", "src", "a.test.ts")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("describe('d', () => {\n it('keeps', () => {});\n it('removed later', () => {});\n it('old words of the title', () => {});\n});\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "one")
	first := git(t, dir, "rev-parse", "HEAD")
	write("describe('d', () => {\n it('keeps', () => {});\n it('new words of the title', () => {});\n it('added', () => {});\n});\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "two")
	second := git(t, dir, "rev-parse", "HEAD")

	var b bytes.Buffer
	if err := run(dir, first, second, &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"1 added, 1 removed, 1 retitled, 0 moved",
		"== pkg/providers/zai (3)",
		"added\tpackages/zai/src/a.test.ts\td > added",
		"removed\tpackages/zai/src/a.test.ts\td > removed later",
		"d > old words of the title\t=>\td > new words of the title",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if err := run(dir, "no-such-commit", second, &b); err == nil {
		t.Error("an unknown commit must be an error")
	}
}
