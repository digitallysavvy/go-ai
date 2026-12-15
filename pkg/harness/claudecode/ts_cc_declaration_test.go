package claudecode_test

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > declares the harness id and builtin tools
func TestTSCCDeclaresHarnessIDAndBuiltinTools(t *testing.T) {
	h, err := claudecode.New(claudecode.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	if h.HarnessID() != "claude-code" || h.SpecificationVersion() != "harness-v1" {
		t.Fatalf("id = %q, specification version = %q", h.HarnessID(), h.SpecificationVersion())
	}
	if !h.SupportsBuiltinToolApprovals() || !h.SupportsBuiltinToolFiltering() {
		t.Fatal("approvals and filtering must both be supported")
	}
	tools := h.BuiltinTools()
	wantKeys := []string{"read", "write", "edit", "bash", "glob", "grep", "webSearch", "WebFetch", "NotebookEdit", "TodoWrite", "Agent",
		"TaskCreate", "TaskGet", "TaskUpdate", "TaskList", "TaskStop", "TaskOutput", "Monitor", "ListAgents", "ListMcpResources",
		"ListMcpResourcesTool", "ReadMcpResource", "ReadMcpResourceTool", "ReadMcpResourceDirTool", "RefreshMcpTools", "ExitPlanMode",
		"EnterPlanMode", "EnterWorktree", "ExitWorktree", "askUserQuestions", "Skill", "ToolSearch", "Artifact", "CronCreate",
		"CronDelete", "CronList", "DesignSync", "LSP", "PowerShell", "PushNotification", "RemoteTrigger", "ReportFindings",
		"ScheduleWakeup", "SendMessage", "SendUserFile", "ShareOnboardingGuide", "WaitForMcpServers", "Workflow"}
	// TS compares Object.keys in order; a Go map has no order, so the key set is compared.
	if len(tools) != len(wantKeys) {
		t.Fatalf("%d builtin tools, want %d", len(tools), len(wantKeys))
	}
	for _, k := range wantKeys {
		if _, ok := tools[k]; !ok {
			t.Errorf("builtin tool %q missing", k)
		}
	}
	if r := tools["read"]; r.NativeName != "Read" || string(r.CommonName) != "read" || r.ToolUseKind != harness.BuiltinToolUseKindReadonly {
		t.Errorf("read = %+v", r)
	}
	for name, kind := range map[string]harness.BuiltinToolUseKind{
		"write": harness.BuiltinToolUseKindEdit, "bash": harness.BuiltinToolUseKindBash, "Skill": harness.BuiltinToolUseKindReadonly,
		"ListAgents": harness.BuiltinToolUseKindReadonly, "ListMcpResourcesTool": harness.BuiltinToolUseKindReadonly, "PowerShell": harness.BuiltinToolUseKindBash,
	} {
		if tools[name].ToolUseKind != kind {
			t.Errorf("%s.ToolUseKind = %q, want %q", name, tools[name].ToolUseKind, kind)
		}
	}
	wf := tools["WebFetch"]
	if wf.Name == "" || wf.NativeName != "" || wf.CommonName != "" {
		t.Errorf("WebFetch = %+v, want defined with neither nativeName nor commonName", wf)
	}
	validate := schema.NewJSONSchema(tools["ListAgents"].Parameters.(map[string]any))
	for _, ok := range []map[string]any{{}, {"channel": "reviewers", "q": "available"}} {
		if err := validate.Validate(ok); err != nil {
			t.Errorf("ListAgents input %v rejected: %v", ok, err)
		}
	}
	for _, bad := range []map[string]any{{"channel": strings.Repeat("a", 257)}, {"unsupported": true}} {
		if err := validate.Validate(bad); err == nil {
			t.Errorf("ListAgents input %v accepted", bad)
		}
	}
}

// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > throws HarnessCapabilityUnsupportedError when the network sandbox session exposes no ports
func TestTSCCNoPortsIsCapabilityUnsupported(t *testing.T) {
	sc := newCCScenario(t, ccCase{settings: claudecode.Settings{Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "test-api-key"})}})
	sc.sandbox.testSandbox.ports = nil
	_, err := sc.h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SandboxSession: sc.sandbox, SessionWorkDir: "/vercel/sandbox/claude-code-s1"})
	if !harness.IsCapabilityUnsupportedError(err) {
		t.Fatalf("err = %v, want a capability-unsupported error", err)
	}
}

// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > allows callers to disable native agent discovery
func TestTSCCAllowsDisablingNativeAgentDiscovery(t *testing.T) {
	h, err := claudecode.New(claudecode.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	// TS: new HarnessAgent({ harness, inactiveTools: ['ListAgents'] }) does not throw.
	if _, err := harness.NewAgent(harness.AgentSettings{Harness: h, InactiveTools: []string{"ListAgents"}}); err != nil {
		t.Fatalf("NewAgent with inactiveTools [ListAgents]: %v", err)
	}
}
