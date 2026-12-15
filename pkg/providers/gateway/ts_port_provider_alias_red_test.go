//go:build tsportred

package gateway

import "testing"

// Red: TS provider.speech / provider.transcription are aliases of speechModel /
// transcriptionModel; Go has no Speech / Transcription method on Provider.
func TestTSPortProviderAliases(t *testing.T) {
	newP := func(t *testing.T) *Provider {
		return tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, &tsgwTransport{})
	}
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewaySpeechModel for speech alias
	t.Run("speech alias", func(t *testing.T) {
		m, err := newP(t).Speech("openai/tts-1")
		if _, ok := m.(*SpeechModel); err != nil || !ok {
			t.Fatalf("model = %T, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayTranscriptionModel for transcription alias
	t.Run("transcription alias", func(t *testing.T) {
		m, err := newP(t).Transcription("openai/gpt-4o-transcribe")
		if _, ok := m.(*TranscriptionModel); err != nil || !ok {
			t.Fatalf("model = %T, err = %v", m, err)
		}
	})
}
