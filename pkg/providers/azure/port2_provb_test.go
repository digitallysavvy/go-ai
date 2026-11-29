package azure

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TS 'advertises background only for MAI-Image-2.7 models'
// (azure-mai-image-model.test.ts) reads azureModelCatalog metadata through
// getAzureModelEntry. Since r100 Go has the catalog too (model_catalog.go,
// compared cell by cell by TestPortprovbAzureCatalogMatchesTS); this test keeps
// the check of the IDs that route to the MAI image API.
func TestPort2provbMAIImageModelsMatchTSCatalog(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "..", "ai", "packages", "azure", "src", "azure-model-catalog.ts")
	if root := os.Getenv("GOAI_TS_CHECKOUT"); root != "" {
		path = filepath.Join(root, "packages", "azure", "src", "azure-model-catalog.ts")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("TS checkout not present: %v", err)
	}
	re := regexp.MustCompile(`(?m)^\s*'(mai-image-[^']+)':\s*imageEntry\(`)
	var want []string
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		want = append(want, m[1])
	}
	if len(want) == 0 {
		t.Fatal("no mai-image entries found in the TS catalog source")
	}
	got := azureModelIDsOfKind(azureKindMAIImage)
	sort.Strings(want)
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Go MAI image model IDs = %v, TS catalog = %v", got, want)
	}
	for _, id := range want {
		if !isMAIImageModel(strings.ToUpper(id[:1]) + id[1:]) {
			t.Errorf("%s: not routed case-insensitively", id)
		}
	}
	// Unknown IDs behave as before (no MAI routing).
	for _, id := range []string{"mai-image-2.8", "my-deployment", ""} {
		if isMAIImageModel(id) {
			t.Errorf("%q routed to the MAI image API", id)
		}
	}
}
