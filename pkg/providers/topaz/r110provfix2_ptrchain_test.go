package topaz

import (
	"testing"
	"time"
)

type r110provfix2P *r110provfix2P

// exactKeysFilter / exactKeysFields walk the Go type of the decode target (the
// package's own ImageModelOptions / VideoModelOptions), never a type taken from
// the caller's value: a self-referencing caller type or value ends.
func TestR110provfix2OptionDecodeEndsOnSelfReferencingValues(t *testing.T) {
	var p r110provfix2P
	p = r110provfix2P(&p)
	var q interface{}
	q = &q
	for name, v := range map[string]interface{}{"typePP": p, "ptrToAny": &q, "map": map[string]interface{}{"x": p, "y": &q}} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				parseImageModelOptions(map[string]interface{}{"topaz": v})
				parseVideoModelOptions(map[string]interface{}{"topaz": v})
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("option decode did not end")
			}
		})
	}
}
