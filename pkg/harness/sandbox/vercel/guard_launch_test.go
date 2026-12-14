package vercel

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func TestVercelGuardLaunchUnavailable(t *testing.T) {
	// No transport is installed. An ordinary remote command must never run.
	network := &NetworkSession{Session: NewSession(nil)}
	for _, session := range []providerutils.SandboxSession{network, network.Restricted()} {
		if _, err := guardlaunch.Run(t.Context(), session, "guard command"); !errors.Is(err, guardlaunch.ErrUnsupported) {
			t.Errorf("%T: guard launch error = %v", session, err)
		}
	}
}
