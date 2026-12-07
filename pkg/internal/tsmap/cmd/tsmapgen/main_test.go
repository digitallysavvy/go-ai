package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

func TestAllowInitRefusesToOverwrite(t *testing.T) {
	old := dir
	dir = t.TempDir()
	defer func() { dir = old }()
	if err := os.MkdirAll(filepath.Join(dir, tsmap.MapDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	rows := []tsmap.Row{
		{Key: "k1", Path: "packages/ai/src/a.test.ts", ChainTitle: "x", Status: tsmap.StatusMissing},
		{Key: "k2", Path: "packages/ai/src/a.test.ts", ChainTitle: "y", Status: tsmap.StatusCovered, Ref: "pkg/ai/a_test.go:TestA"},
	}
	if err := tsmap.WriteMapDir(dir, rows); err != nil {
		t.Fatal(err)
	}
	if err := allowInit(false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, tsmap.AllowFile))
	if !strings.Contains(string(b), "k1\t") || strings.Contains(string(b), "k2") {
		t.Fatalf("allow file = %q", b)
	}
	if err := allowInit(false); err == nil {
		t.Fatal("a second allow-init without -force must refuse")
	}
	if err := allowInit(true); err != nil {
		t.Fatal(err)
	}
}
