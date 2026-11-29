package cerebras

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Classes A and B: the Cerebras provider options are read through the shared
// helpers; a typed nil pointer, nil map is no options (a nil slice goes through the shared ParseProviderOptions, clscore's), and a key
// that is not exactly a schema key is ignored (zod strips it).
func TestR102clsaProviderOptions(t *testing.T) {
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*struct{ User string })(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
	} {
		opts := &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"cerebras": v}}
		extras, _ := resolveCerebrasOptions(opts)
		if len(extras) != 0 {
			t.Errorf("%s: extras %v", name, extras)
		}
		got, err := applyQueueThresholdHeader(opts)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if len(got.Headers) != 0 {
			t.Errorf("%s: headers %v", name, got.Headers)
		}
	}

	opts := &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"cerebras": map[string]interface{}{
		"User": "u", "LogProbs": true, "QueueThreshold": 10, "serviceTier": "flex",
	}}}
	extras, _ := resolveCerebrasOptions(opts)
	if !reflect.DeepEqual(map[string]interface{}(extras), map[string]interface{}{"service_tier": "flex"}) {
		t.Errorf("extras = %v", extras)
	}
	got, err := applyQueueThresholdHeader(opts)
	if err != nil || len(got.Headers) != 0 {
		t.Errorf("a differently cased queueThreshold was read: %v, %v", got.Headers, err)
	}
}
