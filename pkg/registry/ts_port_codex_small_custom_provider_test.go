package registry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexSmallVideoFallback struct {
	testutil.MockProvider
	called    bool
	requested string
}

func (p *codexSmallVideoFallback) VideoModel(id string) (provider.VideoModelV3, error) {
	p.called, p.requested = true, id
	return registryVideoModel{}, nil
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: videoModel > should convert v3 fallback provider video models to v4
func TestTSPortCodexSmallFallbackVideoReceiver(t *testing.T) {
	fallback := &codexSmallVideoFallback{}
	custom := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	video, err := custom.(interface {
		VideoModel(string) (provider.VideoModelV3, error)
	}).VideoModel("test-model")
	if err != nil || video == nil || !fallback.called || fallback.requested != "test-model" {
		t.Errorf("video = %v, error = %v, fallback called = %t, requested = %q", video, err, fallback.called, fallback.requested)
	}
}
