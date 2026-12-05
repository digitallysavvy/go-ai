package deepgram

import "testing"

// Round-112 ruling: a func / chan member of provider options is omitted (as
// JS JSON.stringify omits it); the other options still apply.
func TestR112integFuncMemberDoesNotHideOptions(t *testing.T) {
	for name, extra := range map[string]interface{}{"func": func() {}, "chan": make(chan int)} {
		po := map[string]interface{}{"deepgram": map[string]interface{}{"language": "de", "f": extra}}
		if !speechOptionPresent(po, "language") {
			t.Errorf("%s member: speechOptionPresent reported language absent", name)
		}
		o := extractTranscriptionOptions(po)
		if o == nil || o.Language != "de" {
			t.Errorf("%s member: transcription options dropped: %+v", name, o)
		}
	}
}
