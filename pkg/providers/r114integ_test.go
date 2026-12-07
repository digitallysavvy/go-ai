package providers_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// r114integFakeSecret: Generated test fixture, not a credential. Built from
// parts so that no source literal matches a token pattern.
func r114integFakeSecret(prefix, body string) string { return prefix + body }

// Round 114 integrator: TestRepoSecretFixtures did not flag OpenAI-style
// "sk-..." literals (no pattern for them); the pattern list now has one. A
// planted literal is found, the same value built from parts is not.
func TestR114integSecretFixturesFindOpenAIStyleKeys(t *testing.T) {
	dir := t.TempDir()
	body := "r114-FAKE-" + strings.Repeat("x", 20)
	if err := os.WriteFile(filepath.Join(dir, "bad_test.go"), []byte("const k = \"sk"+"-"+body+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok_test.go"), []byte("var k = r114integFakeSecret(\"sk-\", \""+body+"\")\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hits := secretFixtureHits(t, dir)
	if len(hits) != 1 || !strings.HasPrefix(hits[0], "bad_test.go:1: ") {
		t.Errorf("hits = %v, want exactly bad_test.go:1", hits)
	}
	if got := r114integFakeSecret("sk-", body); !strings.HasPrefix(got, "sk-") {
		t.Fatal(got)
	}
}
