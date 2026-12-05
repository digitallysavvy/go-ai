package fishaudio

import "testing"

// R112 optfunc: a func or chan member of providerOptions["fishAudio"] is
// omitted (as JSON.stringify omits it); the other options still apply
// (before: the whole object was dropped).
func TestR112optfuncFuncMemberKeepsOtherOptions(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		po := map[string]interface{}{"fishAudio": map[string]interface{}{"sampleRate": 7, "language": "fr", "zzzExtra": member}}
		if o := extractSpeechModelOptions(po); o == nil || o.SampleRate == nil || *o.SampleRate != 7 {
			t.Errorf("%s: speech options = %+v, want sampleRate 7", name, o)
		}
		if o := extractTranscriptionModelOptions(po); o == nil || o.Language != "fr" {
			t.Errorf("%s: transcription options = %+v, want language fr", name, o)
		}
	}
}
