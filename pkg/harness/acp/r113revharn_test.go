package acp

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// r113revharnSpawnConfig returns the bridge configuration the spawn
// environment of one DoStart carries.
func r113revharnSpawnConfig(t *testing.T, h harness.Harness) string {
	t.Helper()
	srv := newServer(t, "r113-token", func(*bridgetest.Turn, map[string]any) {})
	sandbox := newFakeSandbox(srv)
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "r113", SessionWorkDir: "/workspace/user-project", SandboxSession: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.mu.Lock()
	env := sandbox.spawnEnvs[len(sandbox.spawnEnvs)-1]
	sandbox.mu.Unlock()
	_ = sess.DoDestroy(context.Background())
	return env[BridgeConfigurationEnv]
}

// What CreateACP validated is what the bridge receives, whatever the caller
// does to its own Settings values afterwards: the slice, and the pointer
// whose method name the collision check compared against.
func TestR113revharnSettingsMutationAfterCreateCannotChangeTheBridge(t *testing.T) {
	custom := []string{"cursor/task"}
	nonText := []NonTextContentType{NonTextContentImage}
	ask := &AskUserQuestionsSettings{RequestMethod: "q/ask"}
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.CustomExtensionMethods = custom
		s.NonTextContentTypes = nonText
		s.AskUserQuestions = ask
	}))
	if err != nil {
		t.Fatal(err)
	}
	custom[0] = "session/request_permission"
	nonText[0] = NonTextContentType("bogus")
	ask.RequestMethod = "cursor/task" // now equals a custom method: the custom handler would replace the question handler
	got := r113revharnSpawnConfig(t, h)
	if !strings.Contains(got, `"customExtensionMethods":["cursor/task"]`) {
		t.Errorf("custom methods changed after create: %s", got)
	}
	if !strings.Contains(got, `"nonTextContentTypes":["image"]`) {
		t.Errorf("nonTextContentTypes changed after create: %s", got)
	}
	if !strings.Contains(got, `"askUserQuestionsRequestMethod":"q/ask"`) {
		t.Errorf("askUserQuestions request method changed after create: %s", got)
	}
}

// Handlers of the same Settings are used by several harnesses at once: the
// validation and the clone are race-free over concurrent CreateACP calls that
// share one Settings value.
func TestR113revharnConcurrentCreateSharesSettings(t *testing.T) {
	s := testSettings(func(s *Settings) {
		s.CustomExtensionMethods = []string{"cursor/task", "x/y"}
		s.WriteProtectedPaths = []string{".cursor"}
	})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := CreateACP(s); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}
