package xai

import "testing"

// Round-112 ruling: a func / chan member of provider options is omitted; the
// other options still apply (before: "invalid xai provider options").
func TestR112integFuncMemberIsOmittedFromOptions(t *testing.T) {
	for name, extra := range map[string]interface{}{"func": func() {}, "chan": make(chan int)} {
		b, err := extractXAIBatchProviderOptions(map[string]interface{}{"xai": map[string]interface{}{"inputFileExpiresAfter": 3600, "f": extra}})
		if err != nil || b.InputFileExpiresAfter == nil || *b.InputFileExpiresAfter != 3600 {
			t.Errorf("%s member: batch options = %+v, %v", name, b, err)
		}
		im, err := extractImageProviderOptions(map[string]interface{}{"xai": map[string]interface{}{"aspect_ratio": "1:1", "f": extra}})
		if err != nil || im == nil || im.AspectRatio == nil || *im.AspectRatio != "1:1" {
			t.Errorf("%s member: image options = %+v, %v", name, im, err)
		}
	}
}
