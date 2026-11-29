package gateway

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS gateway-extraction-model.ts sends `referenceDate` whenever it is defined:
// a given "" (ReferenceDateSet) is in the body, an unset one is not. The
// response model ID is always defined (`responseBody.model ?? this.modelId`).
func TestR100integGatewayExtractionSendsGivenEmptyReferenceDate(t *testing.T) {
	s := newPort2provgServer(t, port2provgResp("", ""))
	res, err := s.model().DoExtract(context.Background(), provider.ExtractionCallOptions{
		State: port2provgText("x"), Fields: port2provgFields, ReferenceDate: "", ReferenceDateSet: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s.bodyJSON()["referenceDate"]; !ok || got != "" {
		t.Fatalf("referenceDate = %v (present %v) in %s", got, ok, s.body)
	}
	if res.Response == nil || !res.Response.HasModelID() || res.Response.HasID() {
		t.Fatalf("response = %+v", res.Response)
	}

	s2 := newPort2provgServer(t, port2provgResp("", ""))
	if _, err := s2.model().DoExtract(context.Background(), provider.ExtractionCallOptions{State: port2provgText("x"), Fields: port2provgFields}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(s2.body), "referenceDate") {
		t.Fatalf("unset referenceDate sent: %s", s2.body)
	}
}
