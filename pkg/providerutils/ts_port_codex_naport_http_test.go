package providerutils_test

import (
	"net/http"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// TS key 50f9577a2aac
// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should use default fetch when not provided
func TestTSPortCodexNaportGetUsesDefaultClient(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{ut1JSONRoute(200, "OK", `{"name":"test","value":123}`)}}
	previous := internalhttp.DefaultHTTPClient
	fake := &http.Client{Transport: tr}
	internalhttp.DefaultHTTPClient = fake
	t.Cleanup(func() { internalhttp.DefaultHTTPClient = previous })
	client := internalhttp.NewClient(internalhttp.Config{BaseURL: "https://api.test.com"})
	if client.HTTPClient() != fake {
		t.Fatal("SDK did not select the offline default client")
	}
	var result ut1GetResult
	if err := client.GetJSON(t.Context(), "/data", &result); err != nil {
		t.Fatal(err)
	}
	if got := tr.requested(); len(got) != 1 || got[0] != "https://api.test.com/data" {
		t.Fatalf("default client requests = %v", got)
	}
}
