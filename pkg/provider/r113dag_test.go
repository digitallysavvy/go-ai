package provider

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// SerializableConfig of a value that shares containers by many paths stops at
// the node budget and drops the value that holds them (nil, as for any value
// that cannot be serialized safely) instead of copying 2^k values.
func TestR113dagSerializableConfigIsBoundedOnASharedLadder(t *testing.T) {
	if out := SerializableConfig(map[string]interface{}{"opts": adversarial.LadderMap(60)}); out != nil {
		if _, kept := out["opts"]; kept {
			t.Fatalf("a 2^60 value was kept: %v", out)
		}
	}
	small := SerializableConfig(map[string]interface{}{"opts": adversarial.LadderMap(6)})
	m, _ := small["opts"].(map[string]interface{})
	if len(m) != 2 {
		t.Fatalf("small ladder changed: %v", small)
	}
}
