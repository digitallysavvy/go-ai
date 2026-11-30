package xai

import (
	"testing"
	"time"
)

type r110provfix2P *r110provfix2P

// exactKeysFilter / exactKeysFields walk the Go type of the decode target, which
// every caller picks from this package (a local option struct), never from the
// caller's value: a self-referencing caller type or value ends in an error.
func TestR110provfix2OptionDecodeEndsOnSelfReferencingValues(t *testing.T) {
	var p r110provfix2P
	p = r110provfix2P(&p)
	var q interface{}
	q = &q
	for name, v := range map[string]interface{}{"typePP": p, "ptrToAny": &q, "map": map[string]interface{}{"resolution": p, "n": &q}} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = extractImageProviderOptions(map[string]interface{}{"xai": v})
				_, _ = extractXAISpeechProviderOptions(map[string]interface{}{"xai": v})
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("option decode did not end")
			}
		})
	}
}
