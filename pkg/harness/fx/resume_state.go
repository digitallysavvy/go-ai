package fx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Port of TS fx-resume-state.ts: the session schema the lifecycle data and the
// session storage entries carry. The session is never written to the sandbox,
// so the agent cannot read it.

// fxModelOutput is the parsed-output cursor of a recorded model response.
type fxModelOutput struct {
	Text      int   `json:"text"`
	Reasoning int   `json:"reasoning"`
	Finished  *bool `json:"finished,omitempty"`
}

// fxModelRecord is one recorded model response (TS FxModelRecord).
type fxModelRecord struct {
	Fingerprint   string         `json:"fingerprint"`
	Body          string         `json:"body"`
	Status        int            `json:"status"`
	Complete      bool           `json:"complete"`
	EmittedParts  int            `json:"emittedParts"`
	EmittedOutput *fxModelOutput `json:"emittedOutput,omitempty"`
	Attempt       int            `json:"attempt"`
}

type fxApproval struct {
	Approved bool    `json:"approved"`
	Reason   *string `json:"reason,omitempty"`
}

// fxToolResult is libfx's typed tool result (TS FxToolResult).
type fxToolResult struct {
	Type    string        `json:"type"`
	Text    string        `json:"text"`
	Images  []fxToolImage `json:"images"`
	IsError *bool         `json:"isError,omitempty"`
}

type fxToolImage struct {
	Type      string `json:"type"`
	MimeType  string `json:"mimeType"`
	Data      string `json:"data,omitempty"`
	SourceRef string `json:"sourceRef,omitempty"`
}

// Tool record statuses.
const (
	toolWaiting   = "waiting"
	toolExecuting = "executing"
	toolCompleted = "completed"
)

// fxToolRecord is one tool call of the open turn (TS FxToolRecord).
type fxToolRecord struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Input      json.RawMessage `json:"input"`
	Status     string          `json:"status"`
	ApprovalID string          `json:"approvalId,omitempty"`
	Approval   *fxApproval     `json:"approval,omitempty"`
	Result     *fxToolResult   `json:"result,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
}

type fxSteer struct {
	Text          string `json:"text"`
	BeforeRequest int    `json:"beforeRequest"`
}

// fxTurnState is the open turn (TS FxTurnState).
type fxTurnState struct {
	ID             string           `json:"id"`
	Prompt         json.RawMessage  `json:"prompt"`
	Signature      string           `json:"signature"`
	ResponseFormat json.RawMessage  `json:"responseFormat,omitempty"`
	Models         []*fxModelRecord `json:"models"`
	Tools          []*fxToolRecord  `json:"tools"`
	EmittedKeys    []string         `json:"emittedKeys"`
	Steers         []fxSteer        `json:"steers"`
}

// fxStoredState is the session state (TS FxSessionState).
type fxStoredState struct {
	Version    int          `json:"version"`
	SDKVersion string       `json:"sdkVersion"`
	Provider   string       `json:"provider,omitempty"`
	Checkpoint string       `json:"checkpoint,omitempty"`
	Turn       *fxTurnState `json:"turn,omitempty"`
}

// IncompatibleStateError reports lifecycle or saved state this runtime cannot
// resume: state from the other fx runtime, or lifecycle state in the removed
// sandbox state-file form.
type IncompatibleStateError struct {
	Message string
	// Reason details why, for logs; Message is the user-facing text.
	Reason string
}

func (e *IncompatibleStateError) Error() string { return e.Message }

const (
	errLegacyStateUnderLibfx = "this session was created by the sandbox-ACP fx adapter (go-ai <=0.5.x); resume it with fx.Settings{Runtime: fx.RuntimeSandboxACP} or start a new session"
	errStateFileForm         = "this session was saved by an earlier libfx fx harness that kept it in a state file in the sandbox; that file is never read, because code in the sandbox can alter it. Start a new session"
	errLibfxStateUnderLegacy = "this session was created by the libfx fx runtime; resume it with fx.Settings{Runtime: fx.RuntimeLibfx} or start a new session"
)

// isLegacyACPData reports data shaped like the sandbox-ACP adapter's
// lifecycle data (it names an agent identity and no state file).
func isLegacyACPData(data json.RawMessage) bool {
	var probe map[string]json.RawMessage
	if json.Unmarshal(data, &probe) != nil {
		return false
	}
	_, agent := probe["agentIdentity"]
	_, file := probe["stateFileName"]
	return agent && !file
}

// isLibfxData reports data shaped like the libfx runtime's lifecycle data:
// the session, a session storage leaf, or the removed state-file form.
func isLibfxData(data json.RawMessage) bool {
	var probe map[string]json.RawMessage
	if json.Unmarshal(data, &probe) != nil {
		return false
	}
	if _, agent := probe["agentIdentity"]; agent {
		return false
	}
	for _, key := range []string{"stateFileName", "session", "leafId"} {
		if _, ok := probe[key]; ok {
			return true
		}
	}
	return false
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func validateTurnState(raw json.RawMessage) error {
	var turn map[string]json.RawMessage
	if err := json.Unmarshal(raw, &turn); err != nil || turn == nil {
		return errors.New("must be an object")
	}
	for _, key := range []string{"id", "prompt", "signature", "models", "tools", "emittedKeys", "steers"} {
		if v, ok := turn[key]; !ok || isNull(v) {
			return fmt.Errorf("%s is required", key)
		}
	}
	prompt := bytes.TrimSpace(turn["prompt"])
	if len(prompt) == 0 || (prompt[0] != '"' && prompt[0] != '[') {
		return errors.New("prompt must be a string or an array")
	}
	var models []map[string]json.RawMessage
	if err := json.Unmarshal(turn["models"], &models); err != nil {
		return err
	}
	for i, m := range models {
		for _, key := range []string{"fingerprint", "body", "status", "complete", "emittedParts", "attempt"} {
			if v, ok := m[key]; !ok || isNull(v) {
				return fmt.Errorf("models[%d].%s is required", i, key)
			}
		}
		for _, key := range []string{"emittedParts", "attempt"} {
			if !isNonNegativeInt(m[key]) {
				return fmt.Errorf("models[%d].%s must be a nonnegative integer", i, key)
			}
		}
		if out, ok := m["emittedOutput"]; ok {
			var o map[string]json.RawMessage
			if err := json.Unmarshal(out, &o); err != nil || o == nil || !isNonNegativeInt(o["text"]) || !isNonNegativeInt(o["reasoning"]) {
				return fmt.Errorf("models[%d].emittedOutput is invalid", i)
			}
			if f, ok := o["finished"]; ok && isNull(f) {
				return fmt.Errorf("models[%d].emittedOutput.finished must not be null", i)
			}
		}
	}
	var tools []map[string]json.RawMessage
	if err := json.Unmarshal(turn["tools"], &tools); err != nil {
		return err
	}
	for i, tool := range tools {
		for _, key := range []string{"id", "name", "status"} {
			if v, ok := tool[key]; !ok || isNull(v) {
				return fmt.Errorf("tools[%d].%s is required", i, key)
			}
		}
		var status string
		_ = json.Unmarshal(tool["status"], &status)
		if status != toolWaiting && status != toolExecuting && status != toolCompleted {
			return fmt.Errorf("tools[%d].status is invalid", i)
		}
		for _, key := range []string{"approvalId", "approval", "result"} {
			if v, ok := tool[key]; ok && isNull(v) {
				return fmt.Errorf("tools[%d].%s must not be null", i, key)
			}
		}
		if v, ok := tool["result"]; ok {
			var r map[string]json.RawMessage
			if err := json.Unmarshal(v, &r); err != nil || r == nil || string(bytes.TrimSpace(r["type"])) != `"libfx.tool-result"` {
				return fmt.Errorf("tools[%d].result is invalid", i)
			}
			if t, ok := r["text"]; !ok || isNull(t) {
				return fmt.Errorf("tools[%d].result.text is required", i)
			}
			if im, ok := r["images"]; !ok || isNull(im) {
				return fmt.Errorf("tools[%d].result.images is required", i)
			}
		}
	}
	var steers []map[string]json.RawMessage
	if err := json.Unmarshal(turn["steers"], &steers); err != nil {
		return err
	}
	for i, s := range steers {
		if v, ok := s["text"]; !ok || isNull(v) || !isNonNegativeInt(s["beforeRequest"]) {
			return fmt.Errorf("steers[%d] is invalid", i)
		}
	}
	// The typed decode already checked the remaining field types.
	return nil
}

func isNonNegativeInt(raw json.RawMessage) bool {
	s := string(bytes.TrimSpace(raw))
	if s == "" || strings.ContainsAny(s, ".eE-") {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func containsString(values []string, v string) bool {
	for _, s := range values {
		if s == v {
			return true
		}
	}
	return false
}
