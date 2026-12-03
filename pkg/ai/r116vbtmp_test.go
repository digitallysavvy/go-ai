package ai

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

func TestR116vbTmpGrowth(t *testing.T) {
	for _, e := range adversarial.Entries() {
		switch e.Name {
		case "ai.cloneApprovalJSON", "ai.cloneSchemaMap", "ai.cloneUIValue", "ai.mergeUIMaps", "ai.uiMessagesToJSONValue", "ai.hashFingerprintCanonical":
		default:
			continue
		}
		var ds []time.Duration
		for _, d := range []int{16, 18, 20} {
			v := vboracle.Ladder("map", d, 2)
			start := time.Now()
			_, _ = e.Call(v)
			ds = append(ds, time.Since(start))
		}
		t.Logf("%s: depth 16/18/20 -> %v", e.Name, ds)
	}
}
