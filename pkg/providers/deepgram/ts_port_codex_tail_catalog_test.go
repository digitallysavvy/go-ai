package deepgram

import (
	"net/url"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexTailDeepgramMIPOptOut(t *testing.T) {
	const base = "https://api.deepgram.com"
	raw := map[string]any{"mipOptOut": true}
	po := map[string]any{"deepgram": raw}
	if err := validateTranscriptionOptions(po); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, got, model, path string) {
		t.Helper()
		u, err := url.Parse(got)
		if err != nil {
			t.Fatal(err)
		}
		if u.Path != path || u.Query().Get("model") != model || u.Query().Get("mip_opt_out") != "true" {
			t.Fatalf("stream URL=%s, want %s with model=%s and mip_opt_out=true", got, path, model)
		}
	}
	// TS: packages/deepgram/src/deepgram-model-catalog.test.ts :: getDeepgramTranscriptionModelEntry > lists mipOptOut as supported on %s, which sends it on /v2/listen
	t.Run("flux", func(t *testing.T) {
		for _, model := range []string{"flux-general-en", "flux-general-multi"} {
			var warnings []types.Warning
			if !isFluxTranscriptionModelID(model) {
				t.Fatalf("%s not routed to Flux", model)
			}
			got, err := fluxStreamingURL(base, model, fluxEncodings["audio/pcm"], 16000, raw, &warnings)
			if err != nil || len(warnings) != 0 {
				t.Fatalf("URL construction: warnings=%v error=%v", warnings, err)
			}
			check(t, got, model, "/v2/listen")
		}
	})
	// TS: packages/deepgram/src/deepgram-model-catalog.test.ts :: getDeepgramTranscriptionModelEntry > lists mipOptOut as supported on nova-3
	t.Run("nova", func(t *testing.T) {
		const model = "nova-3"
		var warnings []types.Warning
		if isFluxTranscriptionModelID(model) {
			t.Fatalf("%s incorrectly routed to Flux", model)
		}
		got, err := deepgramStreamingURL(base, model, deepgramStreamingEncodings["audio/pcm"], 16000, raw, &warnings)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("URL construction: warnings=%v error=%v", warnings, err)
		}
		check(t, got, model, "/v1/listen")
	})
}
