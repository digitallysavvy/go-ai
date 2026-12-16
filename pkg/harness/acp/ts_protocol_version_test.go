package acp

import (
	"strings"
	"testing"
)

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > accepts explicit v1 selection
func TestTSCreateACPAcceptsExplicitV1Selection(t *testing.T) {
	h, err := CreateACP(testSettings(func(s *Settings) { s.Version = "v1" }))
	if err != nil {
		t.Fatalf("CreateACP: %v", err)
	}
	if got := h.SpecificationVersion(); got != "harness-v1" {
		t.Fatalf("specificationVersion = %q, want harness-v1", got)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > rejects unsupported versions clearly
func TestTSCreateACPRejectsUnsupportedVersionsClearly(t *testing.T) {
	_, err := CreateACP(testSettings(func(s *Settings) { s.Version = "v2" }))
	if err == nil || !strings.Contains(err.Error(), `Unsupported ACP protocol version "v2"`) {
		t.Fatalf("err = %v, want Unsupported ACP protocol version \"v2\"", err)
	}
}
