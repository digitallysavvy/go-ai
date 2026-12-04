package githubcopilot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

func r116gcCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

func r116gcHome() string {
	home, _ := os.MkdirTemp("", "r116gc")
	_ = os.MkdirAll(filepath.Join(home, ".copilot"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".copilot", "config.json"), []byte(`{"lastLoggedInUser":{"host":"https://github.com","login":"u"}}`), 0o600)
	return home
}

var r116gcTable = cbcell.Table{
	"ReadSubscriptionOptions": {Zero: ReadSubscriptionOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116gcCatch(func() string {
			home := r116gcHome()
			defer func() { _ = os.RemoveAll(home) }()
			ok := func(context.Context, string, string) (string, error) { return "", nil }
			o := ReadSubscriptionOptions{Env: map[string]string{}, HomeDirectory: home, GOOS: "linux",
				ReadSecureCredential:    ok,
				FindGitHubCliExecutable: func(context.Context, map[string]string, string) (string, error) { return "/bin/gh", nil },
				ReadGitHubCliToken:      func(context.Context, string, string, map[string]string) (string, error) { return "", nil }}
			plug(&o)
			_, err := ReadSubscription(context.Background(), o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"ResolveSubscriptionEnvironmentOptions": {Zero: ResolveSubscriptionEnvironmentOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116gcCatch(func() string {
			o := ResolveSubscriptionEnvironmentOptions{Env: map[string]string{}}
			plug(&o)
			_, err := ResolveSubscriptionEnvironment(context.Background(), o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
}

func TestR116Sweep2bCopilotCallbackCellChild(t *testing.T) { cbcell.Child(t, r116gcTable) }

func TestR116Sweep2bCopilotCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116gcTable, "TestR116Sweep2bCopilotCallbackCellChild")
}

func TestR116Sweep2bCopilotCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116gcMerged(), map[string]string{})
}
