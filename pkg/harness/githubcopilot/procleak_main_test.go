package githubcopilot

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/procleak"
)

// The package fails when its test binary leaves a child process behind.
func TestMain(m *testing.M) { procleak.Main(m) }
