//go:build tsportred

package ai

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/stretchr/testify/require"
)

// TS key: de657997a1d7
// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > preserves non-AI SDK cross-realm Error instances
func TestTSPortCodexNaportNormalizeStreamPreservesOrdinaryError(t *testing.T) {
	original := errors.New("cross-realm error")
	require.Same(t, original, providererrors.NormalizeStreamProviderError(original, "test-provider", nil))
}
