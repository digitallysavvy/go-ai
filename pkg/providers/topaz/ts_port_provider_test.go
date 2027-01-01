package topaz

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/topaz/src/topaz-provider.test.ts :: createTopaz > throws when no API key is configured
func TestTSPortTopazThrowsWhenNoAPIKey(t *testing.T) {
	t.Setenv("TOPAZ_API_KEY", "")
	m, err := New(Config{}).ImageModel(ImageModelWonder35)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Files: []provider.ImageFile{{Type: "url", URL: "https://example.com/input.png"}},
	})
	if err == nil || !strings.Contains(err.Error(), "TOPAZ_API_KEY") {
		t.Fatalf("err = %v, want it to name TOPAZ_API_KEY", err)
	}
}
