package ai

import (
	"os"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

// The plain-value differential against the export 8c5fdb72b: written to the
// file named by R116VB_GOLDEN (skipped when unset); the same test runs on both
// trees and the files must be identical.
func TestR116verifybudgetGolden(t *testing.T) {
	path := os.Getenv("R116VB_GOLDEN")
	if path == "" {
		t.Skip("R116VB_GOLDEN not set")
	}
	err := vboracle.WriteGolden(path, 3000, map[string]func(any) (any, error){
		"ai.canonicalJSON":            func(v any) (any, error) { return canonicalJSON(v) },
		"ai.hashFingerprintCanonical": func(v any) (any, error) { return hashFingerprintCanonical(v) },
	})
	if err != nil {
		t.Fatal(err)
	}
}
