package gateway

import "testing"

// TS a94c76e688 (chore(provider/gateway): update gateway model settings files,
// #25644) adds assemblyai/tts-1 to speech and assemblyai/stt-3.7 and
// assemblyai/universal-2 to transcription. Nothing is removed.
func TestR111ts2AssemblyAIGatewayModelIDs(t *testing.T) {
	all := catalogs()
	has := func(kind, id string) bool {
		for _, v := range all[kind] {
			if v == id {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct{ kind, constant, id string }{
		{"speech", string(GatewaySpeechModelAssemblyaiTts1), "assemblyai/tts-1"},
		{"transcription", string(GatewayTranscriptionModelAssemblyaiStt37), "assemblyai/stt-3.7"},
		{"transcription", string(GatewayTranscriptionModelAssemblyaiUniversal2), "assemblyai/universal-2"},
	} {
		if tc.constant != tc.id {
			t.Errorf("constant = %q, want %q", tc.constant, tc.id)
		}
		if !has(tc.kind, tc.id) {
			t.Errorf("%s list is missing %q", tc.kind, tc.id)
		}
	}
}
