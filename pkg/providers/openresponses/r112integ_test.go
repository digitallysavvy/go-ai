package openresponses

import "testing"

// Round-112 ruling: a func / chan member of provider options is omitted; the
// other options of the key still apply (before: every option was dropped).
func TestR112integFuncMemberDoesNotDropOptions(t *testing.T) {
	for name, extra := range map[string]interface{}{"func": func() {}, "chan": make(chan int)} {
		po := map[string]interface{}{"openResponses": map[string]interface{}{"reasoningEffort": "high", "f": extra}}
		o, _ := extractOpenResponsesProviderOptions(po, "openResponses")
		if o.ReasoningEffort != "high" {
			t.Errorf("%s member: options dropped: %+v", name, o)
		}
	}
}
