//go:build tsportred && !quiver_image_reference_helper

package quiverai

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// Compile this absence check while the public helper has no declaration.
func TestTSPortCodexTailQuiverAIReferenceHelperMissing(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range src.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if ok && fn.Recv == nil && fn.Name.Name == "PrepareImageReference" {
				t.Fatalf("%s defines PrepareImageReference; run the typed port with -tags tsportred,quiver_image_reference_helper and remove the absence check and both tags when landing the helper", name)
			}
		}
	}
	t.Fatal("QuiverAI lacks PrepareImageReference for raw base64 and data URL strings")
}
