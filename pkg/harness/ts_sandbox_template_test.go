package harness

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// countingBootstrapHarness mirrors the TS `harness(id, command)` helper: a
// harness whose getBootstrap is a vi.fn() so the tests can count calls.
type countingBootstrapHarness struct {
	fakeHarness
	calls int
}

func (h *countingBootstrapHarness) GetBootstrap(context.Context) (*Bootstrap, error) {
	h.calls++
	return h.recipe, nil
}

func tsTemplateHarness(id, command string) *countingBootstrapHarness {
	recipe := &Bootstrap{HarnessID: id, BootstrapDir: ".bootstrap/" + id, Files: []BootstrapFile{}}
	if command != "" {
		recipe.Commands = []BootstrapCommand{{Command: command}}
	}
	return &countingBootstrapHarness{fakeHarness: fakeHarness{id: id, recipe: recipe}}
}

func commandsWithPrefix(sb *mockSandbox, prefix string) []string {
	var out []string
	for _, c := range sb.runCommands() {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// TS: packages/harness/src/agent/create-harness-sandbox-template.test.ts :: createHarnessSandboxTemplate > shares manual aggregate identity, sorts harnesses, and captures recipes
func TestTSCreateHarnessSandboxTemplateSharesManualAggregateIdentity(t *testing.T) {
	ctx := context.Background()
	alpha, beta := tsTemplateHarness("alpha", "echo alpha"), tsTemplateHarness("beta", "echo beta")
	onBootstrapCalls := 0
	cfg := &SandboxConfig{
		WorkDir:       "repo/../app",
		BootstrapHash: "tools-v1",
		OnBootstrap: func(context.Context, SandboxBootstrapContext) error {
			onBootstrapCalls++
			return nil
		},
	}
	template, err := CreateHarnessSandboxTemplate(ctx, CreateHarnessSandboxTemplateOptions{Harnesses: []Harness{beta, alpha}, SandboxConfig: cfg})
	if err != nil || template == nil {
		t.Fatalf("template = %v, %v", template, err)
	}
	reversed, err := CreateHarnessSandboxTemplate(ctx, CreateHarnessSandboxTemplateOptions{Harnesses: []Harness{alpha, beta}, SandboxConfig: cfg})
	if err != nil || reversed == nil {
		t.Fatalf("reversed = %v, %v", reversed, err)
	}
	manual, err := PrepareSandboxForHarness(ctx, PrepareSandboxForHarnessOptions{Session: newMockSandbox(), Harnesses: []Harness{alpha, beta}, SandboxConfig: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if template.Identity != manual.Identity {
		t.Fatalf("identity = %q, manual = %q", template.Identity, manual.Identity)
	}
	if reversed.Identity != template.Identity {
		t.Fatalf("reversed identity = %q, want %q", reversed.Identity, template.Identity)
	}

	sb := newMockSandbox()
	if err := template.Prepare(ctx, sb); err != nil {
		t.Fatal(err)
	}
	if err := template.Prepare(ctx, sb); err != nil {
		t.Fatal(err)
	}
	if got, want := commandsWithPrefix(sb, "echo"), []string{"echo alpha", "echo beta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("echo commands = %q, want %q", got, want)
	}
	// One call from the manual preparation, one from the first Prepare; the
	// second Prepare is skipped by the bootstrapHash marker.
	if onBootstrapCalls != 2 {
		t.Fatalf("onBootstrap called %d times, want 2", onBootstrapCalls)
	}
}

// TS: packages/harness/src/agent/create-harness-sandbox-template.test.ts :: createHarnessSandboxTemplate > uses the last adapter for a repeated ID and resolves recipes only during creation
func TestTSCreateHarnessSandboxTemplateLastAdapterForRepeatedID(t *testing.T) {
	ctx := context.Background()
	first, last := tsTemplateHarness("alpha", "first"), tsTemplateHarness("alpha", "last")
	template, err := CreateHarnessSandboxTemplate(ctx, CreateHarnessSandboxTemplateOptions{Harnesses: []Harness{first, last}})
	if err != nil || template == nil {
		t.Fatalf("template = %v, %v", template, err)
	}
	sb := newMockSandbox()
	if err := template.Prepare(ctx, sb); err != nil {
		t.Fatal(err)
	}
	if first.calls != 0 {
		t.Fatalf("first GetBootstrap called %d times, want 0", first.calls)
	}
	if last.calls != 1 {
		t.Fatalf("last GetBootstrap called %d times, want exactly once (during creation only)", last.calls)
	}
	found := false
	for _, c := range sb.runCommands() {
		if c == "last" {
			found = true
		}
	}
	if !found {
		t.Fatalf("commands = %q, want to contain %q", sb.runCommands(), "last")
	}
}

// TS: packages/harness/src/agent/create-harness-sandbox-template.test.ts :: createHarnessSandboxTemplate > rejects empty lists and unpaired hashes, and returns undefined without work
func TestTSCreateHarnessSandboxTemplateRejectsAndReturnsNilWithoutWork(t *testing.T) {
	ctx := context.Background()
	if _, err := CreateHarnessSandboxTemplate(ctx, CreateHarnessSandboxTemplateOptions{Harnesses: []Harness{}}); err == nil || !strings.Contains(err.Error(), "at least one harness") {
		t.Fatalf("empty list err = %v", err)
	}
	_, err := CreateHarnessSandboxTemplate(ctx, CreateHarnessSandboxTemplateOptions{
		Harnesses:     []Harness{makeHarness("alpha", nil)},
		SandboxConfig: &SandboxConfig{OnBootstrap: noopBootstrap},
	})
	if err == nil || !strings.Contains(err.Error(), "must be provided together") {
		t.Fatalf("unpaired hash err = %v", err)
	}
	// Go idiom: a harness without getBootstrap is a harness not implementing
	// the optional BootstrapProvider interface; undefined is (nil, nil).
	template, err := CreateHarnessSandboxTemplate(ctx, CreateHarnessSandboxTemplateOptions{
		Harnesses:     []Harness{makeHarness("empty", nil)},
		SandboxConfig: &SandboxConfig{WorkDir: "repo"},
	})
	if err != nil || template != nil {
		t.Fatalf("template = %+v, err = %v, want nil, nil", template, err)
	}
}

// TS: packages/harness/src/agent/prepare-harness-sandbox-template.test.ts :: prepareHarnessSandboxTemplate > keeps prewarmHarness as an alias for prepareHarnessSandboxTemplate
func TestTSPrewarmHarnessIsAliasForPrepareHarnessSandboxTemplate(t *testing.T) {
	// Go idiom: functions are not comparable, so the alias is asserted by
	// behaviour: both entry points make the same provider call and stop the
	// session once.
	ctx := context.Background()
	run := func(fn func(context.Context, PrepareHarnessSandboxTemplateOptions) error) *fakeProvider {
		provider := &fakeProvider{session: &mockNetworkSandbox{mockSandbox: newMockSandbox()}, runFirst: true}
		err := fn(ctx, PrepareHarnessSandboxTemplateOptions{
			Harness:         makeHarness("mock", makeRecipe("mock")),
			SandboxProvider: provider,
			SandboxConfig:   &SandboxConfig{WorkDir: "ai-sdk", BootstrapHash: "repo-v1", OnBootstrap: noopBootstrap},
		})
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
	a, b := run(PrepareHarnessSandboxTemplate), run(PrewarmHarness)
	if len(a.opts) != 1 || len(b.opts) != 1 || a.opts[0].Identity != b.opts[0].Identity || a.opts[0].Identity == "" {
		t.Fatalf("createSession opts differ: %+v vs %+v", a.opts, b.opts)
	}
	if a.session.stops != 1 || b.session.stops != 1 {
		t.Fatalf("stops = %d, %d, want 1, 1", a.session.stops, b.session.stops)
	}
	if !reflect.DeepEqual(a.session.runCommands(), b.session.runCommands()) {
		t.Fatalf("commands differ: %q vs %q", a.session.runCommands(), b.session.runCommands())
	}
	if !reflect.DeepEqual(a.session.writes, b.session.writes) {
		t.Fatalf("writes differ: %+v vs %+v", a.session.writes, b.session.writes)
	}
}

// TS: packages/harness/src/agent/internal/on-bootstrap-marker.test.ts :: onBootstrap marker > uses sandbox HOME and only the hash, writing after success
func TestTSOnBootstrapMarkerUsesSandboxHomeAndOnlyTheHash(t *testing.T) {
	ctx := context.Background()
	sb := newMockSandbox()
	hookCalls := 0
	hook := func(context.Context, SandboxBootstrapContext) error {
		hookCalls++
		return nil
	}
	for _, workDir := range []string{"one", "two"} {
		if err := RunSandboxBootstrap(ctx, RunSandboxBootstrapOptions{
			Session:                 sb,
			WorkDir:                 workDir,
			BootstrapHash:           "v1",
			OnBootstrap:             hook,
			SkipOnBootstrapIfMarked: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if hookCalls != 1 {
		t.Fatalf("hook called %d times, want once", hookCalls)
	}
	if len(sb.files) != 1 {
		t.Fatalf("files = %v, want exactly one marker", sb.files)
	}
	for path := range sb.files {
		if !onBootstrapMarkerPathPattern.MatchString(path) {
			t.Fatalf("marker path = %q", path)
		}
	}
}

// TS: packages/harness/src/agent/internal/on-bootstrap-marker.test.ts :: onBootstrap marker > does not mark failed hooks
func TestTSOnBootstrapMarkerNotWrittenForFailedHooks(t *testing.T) {
	sb := newMockSandbox()
	err := RunSandboxBootstrap(context.Background(), RunSandboxBootstrapOptions{
		Session:       sb,
		BootstrapHash: "v1",
		OnBootstrap: func(context.Context, SandboxBootstrapContext) error {
			return errors.New("failed")
		},
		SkipOnBootstrapIfMarked: true,
	})
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("err = %v, want failed", err)
	}
	if len(sb.writes) != 0 {
		t.Fatalf("writes = %+v, want none", sb.writes)
	}
}

var _ providerutils.SandboxSession = (*mockSandbox)(nil)
