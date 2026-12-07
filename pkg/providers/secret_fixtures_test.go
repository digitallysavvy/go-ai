package providers_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// secretFixturePatterns are the provider token shapes GitHub push protection
// and secret scanners flag. They are regular expressions, not tokens: none of
// them matches its own source text (each has a character class where the token
// body or its separator would be). A test fixture must build such a value from
// parts, for example r107integFakeSecret("ghp_", "FAKE..."), never as one
// literal. See AGENTS.md, "Mock credentials in tests".
var secretFixturePatterns = []*regexp.Regexp{
	regexp.MustCompile(`xox[abprs]-[0-9A-Za-z-]{10,}`),
	regexp.MustCompile(`hf_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{30,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
	regexp.MustCompile(`sk_live_[0-9A-Za-z]{10,}`),
	regexp.MustCompile(`rk_test_[0-9A-Za-z]{10,}`),
	regexp.MustCompile(`sk-ant-[A-Za-z0-9-]{20,}`),
	// OpenAI-style keys (sk-, sk-proj-, sk-svcacct-, sk-admin- and a long
	// body). Push protection matches only the exact OpenAI shape, but secret
	// scanners flag the generic form too; round 114 found four such
	// fixtures the list above missed.
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),
}

// secretFixtureHits returns "path:line: match" for every pattern match in the
// text files under root (the tracked files when root is a git checkout,
// otherwise a walk that skips .git, node_modules and .scratch).
func secretFixtureHits(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	cmd := exec.Command("git", "-C", root, "ls-files", "-z")
	if out, err := cmd.Output(); err == nil && len(out) > 0 {
		for _, f := range strings.Split(string(out), "\x00") {
			if f != "" {
				files = append(files, f)
			}
		}
	} else {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", "node_modules", ".scratch":
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			files = append(files, rel)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	var hits []string
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil || len(data) > 2_000_000 || bytes.IndexByte(data, 0) >= 0 {
			continue // deleted, unreadable, or binary
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, re := range secretFixturePatterns {
				if m := re.FindString(line); m != "" {
					hits = append(hits, rel+":"+strconv.Itoa(i+1)+": "+redact(m))
				}
			}
		}
	}
	return hits
}

// redact keeps the prefix of a match so the report names the pattern without
// repeating a full token.
func redact(m string) string {
	if len(m) > 8 {
		return m[:8] + "..."
	}
	return m
}

// TestRepoSecretFixtures fails when a tracked file holds a single literal that
// matches a provider token pattern.
func TestRepoSecretFixtures(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if hits := secretFixtureHits(t, root); len(hits) > 0 {
		t.Errorf("%d token-shaped literal(s); build fixtures from a prefix and a body through a test helper (AGENTS.md, \"Mock credentials in tests\"):\n%s",
			len(hits), strings.Join(hits, "\n"))
	}
}

// TestSecretFixturePatternsDetect proves the walker finds a planted literal
// and ignores a fixture built from parts. The planted value is joined at run
// time, so no source literal here matches a pattern.
func TestSecretFixturePatternsDetect(t *testing.T) {
	dir := t.TempDir()
	planted := "ghp" + "_" + strings.Repeat("A", 12) + "FAKE" + strings.Repeat("b", 20)
	if err := os.WriteFile(filepath.Join(dir, "bad_test.go"), []byte("var k = \""+planted+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A prefix and a body in separate literals: allowed.
	ok := "var k = fake(\"ghp_\", \"" + strings.Repeat("A", 12) + "FAKE" + strings.Repeat("b", 20) + "\")\n"
	if err := os.WriteFile(filepath.Join(dir, "ok_test.go"), []byte(ok), 0o644); err != nil {
		t.Fatal(err)
	}
	hits := secretFixtureHits(t, dir)
	if len(hits) != 1 || !strings.HasPrefix(hits[0], "bad_test.go:1: ") {
		t.Errorf("hits = %v, want exactly bad_test.go:1", hits)
	}
}
