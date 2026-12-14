package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r127RestrictedSandbox struct{ providerutils.SandboxSession }

func (r127RestrictedSandbox) Description() string { return "restricted" }

type r127NetworkSandbox struct {
	NetworkSandboxSession
	launches int
}

func (*r127NetworkSandbox) Description() string { return "network" }

func (*r127NetworkSandbox) Restricted() providerutils.SandboxSession { return r127RestrictedSandbox{} }

func (s *r127NetworkSandbox) RunGuardCommand(_ context.Context, command string) (providerutils.SandboxRunResult, error) {
	s.launches++
	return providerutils.SandboxRunResult{Stdout: command}, nil
}

func TestDeferredGuardLaunchHonorsSetupAndRestrictedDelegate(t *testing.T) {
	network := &r127NetworkSandbox{}
	blocked := errors.New("setup denied")
	var setupCalls int
	session := deferSandboxSetup(network, func(context.Context) error {
		setupCalls++
		if setupCalls == 1 {
			return blocked
		}
		return nil
	})
	if _, err := guardlaunch.Run(t.Context(), session, "blocked"); !errors.Is(err, blocked) || network.launches != 0 {
		t.Fatalf("blocked launch error = %v, network launches = %d", err, network.launches)
	}
	restricted := GetRestrictedSandboxSession(session)
	if _, err := guardlaunch.Run(t.Context(), restricted, "unsupported"); !errors.Is(err, guardlaunch.ErrUnsupported) || setupCalls != 2 || network.launches != 0 {
		t.Fatalf("restricted launch error = %v, setup calls = %d, network launches = %d", err, setupCalls, network.launches)
	}
	result, err := guardlaunch.Run(t.Context(), session, "prepared")
	if err != nil || result.Stdout != "prepared" || setupCalls != 2 || network.launches != 1 {
		t.Fatalf("network result = %+v, err = %v, setup calls = %d, network launches = %d", result, err, setupCalls, network.launches)
	}
}
