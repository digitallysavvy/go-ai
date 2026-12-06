package claudecode

import (
	"encoding/json"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ThinkingConfig controls extended-thinking behavior. Mirrors TS
// `ClaudeCodeThinkingConfig`.
type ThinkingConfig struct {
	// Type is "adaptive" (default), "enabled" or "disabled".
	Type string `json:"type"`
	// Display is "summarized" (default) or "omitted"; ignored when Type is
	// "disabled".
	Display string `json:"display,omitempty"`
}

// MarshalJSON emits only the fields valid for Type, matching the TS
// discriminated union.
func (c ThinkingConfig) MarshalJSON() ([]byte, error) {
	if c.Type == "disabled" {
		return []byte(`{"type":"disabled"}`), nil
	}
	typ := c.Type
	if typ == "" {
		typ = "adaptive"
	}
	if c.Display == "" {
		return jsonstr.StdMarshal(map[string]any{"type": typ})
	}
	return jsonstr.StdMarshal(map[string]any{"type": typ, "display": c.Display})
}

// StartFrame is the claude-code `start` frame. Mirrors TS
// `claude-code-bridge-protocol.ts` `startMessageSchema`.
type StartFrame struct {
	bridge.StartBase
	Instructions   string                   `json:"instructions,omitempty"`
	Thinking       *ThinkingConfig          `json:"thinking,omitempty"`
	Effort         string                   `json:"effort,omitempty"`
	MaxTurns       *int                     `json:"maxTurns,omitempty"`
	SkillOverrides map[string]SkillOverride `json:"skillOverrides,omitempty"`
	MaxBudgetUSD   *float64                 `json:"maxBudgetUsd,omitempty"`
	// AdditionalDirectories is sent when the setting is non-nil, [] included
	// (TS `additionalDirectories !== undefined`).
	AdditionalDirectories  *[]string         `json:"additionalDirectories,omitempty"`
	StrictMCPConfig        *bool             `json:"strictMcpConfig,omitempty"`
	AutoMode               *bool             `json:"autoMode,omitempty"`
	QuestionTimeoutMs      *int              `json:"questionTimeoutMs,omitempty"`
	ExcludeDynamicSections *bool             `json:"excludeDynamicSections,omitempty"`
	AgentProgressSummaries bool              `json:"agentProgressSummaries,omitempty"`
	ForwardSubagentText    bool              `json:"forwardSubagentText,omitempty"`
	Env                    map[string]string `json:"env,omitempty"`
	Skills                 []string          `json:"skills,omitempty"`
	// ReadableSkillRoots are the sandbox directories of this turn's skills.
	// The bridge trusts reads under them (and under the workdir) without
	// approval in the allow-reads / allow-edits permission modes.
	ReadableSkillRoots []string            `json:"readableSkillRoots,omitempty"`
	MCPServers         map[string]any      `json:"mcpServers,omitempty"`
	ToolHints          map[string]ToolHint `json:"toolHints,omitempty"`
	Continue           bool                `json:"continue,omitempty"`
	ResumeSessionID    string              `json:"resumeSessionId,omitempty"`
	// DeferredToolUseID is the built-in tool call the previous bridge
	// deferred while it waited for host approval. The bridge resumes
	// ResumeSessionID without a prompt once the host answers, so Claude Code
	// runs that same call. Sent only on the rerun-continue start.
	DeferredToolUseID string `json:"deferredToolUseId,omitempty"`

	// PromptContent carries text plus inline images. When nil the prompt is
	// the plain string StartBase.Prompt. Mirrors TS `harnessPromptContentSchema`.
	PromptContent *harnessutil.PromptContent `json:"-"`
}

// MarshalJSON encodes PromptContent (when set) as the `prompt` field, in place
// of the plain-string StartBase.Prompt.
func (f StartFrame) MarshalJSON() ([]byte, error) {
	type plain StartFrame
	if f.PromptContent == nil {
		return jsonstr.StdMarshal(plain(f))
	}
	return jsonstr.StdMarshal(struct {
		plain
		Prompt harnessutil.PromptContent `json:"prompt"`
	}{plain(f), *f.PromptContent})
}

// decodeOutbound parses one claude-code bridge frame: the shared outbound
// schema intersected with `{ startId: z.string().optional() }` (TS
// claude-code-bridge-protocol.ts outboundMessageSchema). A frame whose
// `startId` is present but not a string (null included) fails validation, so
// the channel reports it as an error part instead of delivering the frame.
func decodeOutbound(data []byte) (bridge.OutboundMessage, *float64, error) {
	msg, seq, err := bridge.DecodeOutbound(data)
	if err != nil {
		return msg, seq, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) == nil {
		if raw, ok := fields["startId"]; ok {
			var startID string
			if json.Unmarshal(raw, &startID) != nil || string(raw) == "null" {
				return nil, seq, fmt.Errorf("harness bridge: invalid %s frame: startId must be a string", msg.FrameType())
			}
		}
	}
	return msg, seq, nil
}
