package gateway

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS gateway-extraction-model.ts `modelId: responseBody.model ?? this.modelId`:
// a response that reports model "" keeps it and the response info marks it as
// reported; null or absent falls back to the model's ID. The gateway never
// reports a response id.
func TestR101genaGatewayExtractionResponseEmptyModel(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"empty", `"model":""`, ""},
		{"null", `"model":null`, "test-model"},
		{"absent", "", "test-model"},
		{"value", `"model":"m"`, "m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newPort2provgServer(t, port2provgResp("", tc.extra))
			m := s.model()
			res, err := m.DoExtract(context.Background(), provider.ExtractionCallOptions{State: port2provgText("x"), Fields: port2provgFields})
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want == "test-model" {
				want = m.ModelID()
			}
			if r := res.Response; r == nil || !r.HasModelID() || r.ModelID != want || r.HasID() {
				t.Fatalf("response = %+v, want model %q", r, want)
			}
		})
	}
}
