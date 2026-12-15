// Package bridge contains the host side of the harness-v1 bridge wire
// protocol (TS `harness-v1-bridge-protocol.ts`): the JSON frames exchanged
// between a Go host and the unchanged TypeScript in-sandbox `bridge.mjs` over
// a WebSocket, plus the stdout `bridge-ready` handshake line.
//
// Outbound frames (bridge -> host) are every harness.StreamPart plus the
// transport/control frames defined here. Inbound frames (host -> bridge) are
// the adapter `start` frame (which embeds StartBase) and the shared commands.
package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Outbound transport/control frame discriminators.
const (
	TypeHello               = "bridge-hello"
	TypeUserMessageResponse = "user-message-response"
	TypeStop                = "bridge-stop"
	TypeThread              = "bridge-thread"
	TypeSandboxLog          = "sandbox-log"
	TypeDebugEvent          = "debug-event"
	TypeReady               = "bridge-ready"
)

// Inbound command discriminators. `stop`/`destroy` replaced the former
// `detach`/`shutdown` names in 8f10600.
const (
	TypeStart                = "start"
	TypeToolResult           = "tool-result"
	TypeToolApprovalResponse = "tool-approval-response"
	TypeUserMessage          = "user-message"
	TypeAbort                = "abort"
	TypeDestroyCommand       = "destroy"
	TypeResume               = "resume"
	TypeStopCommand          = "stop"
)

// ---------------------------------------------------------------------------
// Outbound (bridge -> host)
// ---------------------------------------------------------------------------

// OutboundMessage is any frame a bridge can send to the host: a
// harness.StreamPart or one of the control frames below. Mirrors
// `harnessV1BridgeOutboundMessageSchema`.
type OutboundMessage interface {
	FrameType() string
}

// StreamPartFrame wraps a stream part received from the bridge.
type StreamPartFrame struct {
	Part harness.StreamPart
	// StartID is the frame's optional `startId`: the start a claude-code
	// bridge event belongs to (TS claude-code outboundMessageSchema
	// `startId: z.string().optional()`, 5a05735ed0). "" when absent or not a
	// string. The host filters events by it and never forwards it.
	StartID string
}

// FrameType returns the stream part discriminator.
func (f StreamPartFrame) FrameType() string { return f.Part.PartType() }

// HelloCapabilities are the capabilities announced on bridge-hello.
type HelloCapabilities struct {
	// IdempotentStart reports that the bridge drops a repeated `start`
	// whose StartID equals the last one it accepted, so a host may resend a
	// start lost during a reconnect. Null decodes as absent (TS `nullish`).
	IdempotentStart                  *bool `json:"idempotentStart,omitempty"`
	ExperimentalUserMessageResponses *bool `json:"experimental_userMessageResponses,omitempty"`
}

// Hello is sent the instant the bridge accepts an authenticated connection.
// The host waits for it before sending start/resume.
type Hello struct {
	State        string             `json:"state,omitempty"`
	LastSeq      *float64           `json:"lastSeq,omitempty"`
	Capabilities *HelloCapabilities `json:"capabilities,omitempty"`
}

// UserMessageResponseError is the error payload of UserMessageResponse.
type UserMessageResponseError struct {
	Message string `json:"message"`
}

// UserMessageResponse acknowledges an experimental user-message (TS
// `experimental_harnessV1BridgeUserMessageResponseSchema`).
type UserMessageResponse struct {
	MessageID string                    `json:"messageId"`
	Accepted  bool                      `json:"accepted"`
	Error     *UserMessageResponseError `json:"error,omitempty"`
}

// Stop is the bridge's reply to an inbound `stop`; Data is serialized into
// lifecycle state `data`.
type Stop struct {
	Data json.RawMessage `json:"data"`
}

// Thread is a resume coordinate the bridge proactively announces.
type Thread struct {
	ThreadID string `json:"threadId"`
}

// SandboxLog is one captured console line from inside the sandbox.
type SandboxLog struct {
	Source string `json:"source"`
	Stream string `json:"stream"` // "stdout" | "stderr"
	Line   string `json:"line"`
}

// DebugEvent is a structured diagnostic emitted from inside the bridge.
type DebugEvent struct {
	Level     harness.DebugLevel       `json:"level"`
	Subsystem string                   `json:"subsystem"`
	Message   string                   `json:"message"`
	Attrs     map[string]any           `json:"attrs,omitempty"`
	Error     *harness.DiagnosticError `json:"error,omitempty"`
}

func (*Hello) FrameType() string               { return TypeHello }
func (*UserMessageResponse) FrameType() string { return TypeUserMessageResponse }
func (*Stop) FrameType() string                { return TypeStop }
func (*Thread) FrameType() string              { return TypeThread }
func (*SandboxLog) FrameType() string          { return TypeSandboxLog }
func (*DebugEvent) FrameType() string          { return TypeDebugEvent }

// MarshalJSON guarantees `data` is present.
func (s Stop) MarshalJSON() ([]byte, error) {
	type alias Stop
	a := alias(s)
	if a.Data == nil {
		a.Data = json.RawMessage("null")
	}
	return json.Marshal(a)
}

// DecodeOutbound parses and validates one bridge->host frame. The optional
// `seq` cursor is returned separately (zod strips it from the parsed value).
func DecodeOutbound(data []byte) (msg OutboundMessage, seq *float64, err error) {
	// safeParseJSON rejects a __proto__ key: no seq, and the frame fails validation.
	if err := securejson.Check(data); err != nil {
		return nil, nil, err
	}
	// TS SandboxChannel reads `seq` from any parsed object before the schema
	// runs (a frame without a valid type still advances the cursor), and
	// JSON.parse reads 1e400 as Infinity.
	seq = frameSeq(data)
	typ, fields, err := harness.ReadTagged(data)
	if err != nil {
		return nil, seq, err
	}
	if harness.IsStreamPartType(typ) {
		part, err := harness.DecodeStreamPart(data)
		if err != nil {
			return nil, seq, err
		}
		frame := StreamPartFrame{Part: part}
		if rawStartID, ok := fields["startId"]; ok {
			var startID string
			if json.Unmarshal(rawStartID, &startID) == nil {
				frame.StartID = startID
			}
		}
		return frame, seq, nil
	}

	var target OutboundMessage
	var required []string
	switch typ {
	case TypeHello:
		target = &Hello{}
	case TypeUserMessageResponse:
		target = &UserMessageResponse{}
		required = []string{"messageId", "accepted"}
	case TypeStop:
		target = &Stop{}
	case TypeThread:
		target = &Thread{}
		required = []string{"threadId"}
	case TypeSandboxLog:
		target = &SandboxLog{}
		required = []string{"source", "stream", "line"}
	case TypeDebugEvent:
		target = &DebugEvent{}
		required = []string{"level", "subsystem", "message"}
	default:
		return nil, seq, fmt.Errorf("%w %q", harness.ErrUnknownPartType, typ)
	}
	if err := harness.RequireKeys(typ, fields, required); err != nil {
		return nil, seq, err
	}
	if err := harness.RejectNullKeys(typ, fields, controlFrameOptionalKeys[typ]); err != nil {
		return nil, seq, err
	}
	// zod matches keys exactly; JSON.parse reads 1e400 as Infinity in an
	// unknown value (secureJsonParse ran in DecodeOutbound).
	if err := jsonexact.UnmarshalPlain(data, target); err != nil {
		return nil, seq, fmt.Errorf("harness bridge: invalid %s frame: %w", typ, err)
	}
	switch m := target.(type) {
	case *SandboxLog:
		if m.Stream != "stdout" && m.Stream != "stderr" {
			return nil, seq, fmt.Errorf("harness bridge: invalid sandbox-log stream %q", m.Stream)
		}
	case *DebugEvent:
		if !m.Level.Valid() {
			return nil, seq, fmt.Errorf("harness bridge: invalid debug-event level %q", m.Level)
		}
		if raw, ok := fields["error"]; ok {
			obj := readObject(raw)
			if err := harness.RequireKeys("debug-event error", obj, []string{"message"}); err != nil {
				return nil, seq, err
			}
			if err := harness.RejectNullKeys("debug-event error", obj, []string{"name", "stack"}); err != nil {
				return nil, seq, err
			}
		}
	case *Hello:
		if raw, ok := fields["capabilities"]; ok {
			if err := harness.RejectNullKeys("bridge-hello capabilities", readObject(raw), []string{"experimental_userMessageResponses"}); err != nil {
				return nil, seq, err
			}
		}
	case *UserMessageResponse:
		if raw, ok := fields["error"]; ok {
			if err := harness.RequireKeys("user-message-response error", readObject(raw), []string{"message"}); err != nil {
				return nil, seq, err
			}
		}
	case *Stop:
		if raw, ok := fields["data"]; ok {
			m.Data = raw
		}
	}
	return target, seq, nil
}

// controlFrameOptionalKeys lists the `.optional()` keys of the control frames
// (absent is fine, explicit null is rejected by zod).
var controlFrameOptionalKeys = map[string][]string{
	TypeHello:               {"state", "lastSeq", "capabilities"},
	TypeUserMessageResponse: {"error"},
	TypeDebugEvent:          {"attrs", "error"},
}

// MarshalOutbound encodes a bridge->host frame (used by fake bridges in
// tests and by tooling).
func MarshalOutbound(msg OutboundMessage) ([]byte, error) {
	if f, ok := msg.(StreamPartFrame); ok {
		data, err := harness.MarshalStreamPart(f.Part)
		if err != nil || f.StartID == "" {
			return data, err
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(data, &obj); err != nil {
			return nil, err
		}
		id, _ := json.Marshal(f.StartID)
		obj["startId"] = id
		return json.Marshal(obj)
	}
	return harness.MarshalTagged(msg.FrameType(), msg)
}

// DiagnosticContext supplies the fields DiagnosticFromFrame cannot derive.
type DiagnosticContext struct {
	SessionID string
	// Timestamp in epoch milliseconds.
	Timestamp int64
}

// DiagnosticFromFrame normalizes a sandbox-log or debug-event frame into a
// harness.Diagnostic. A console line maps stderr -> warn and stdout -> info.
// Mirrors TS `harnessV1DiagnosticFromBridgeFrame`.
func DiagnosticFromFrame(frame OutboundMessage, dc DiagnosticContext) (harness.Diagnostic, bool) {
	switch f := frame.(type) {
	case *SandboxLog:
		level := harness.DebugLevelInfo
		if f.Stream == "stderr" {
			level = harness.DebugLevelWarn
		}
		return harness.Diagnostic{
			Level:     level,
			Message:   f.Line,
			Subsystem: "sandbox.log." + f.Source,
			Kind:      "log",
			Source:    f.Source,
			Stream:    f.Stream,
			SessionID: dc.SessionID,
			Timestamp: dc.Timestamp,
		}, true
	case *DebugEvent:
		return harness.Diagnostic{
			Level:     f.Level,
			Message:   f.Message,
			Subsystem: f.Subsystem,
			Kind:      "event",
			Attrs:     f.Attrs,
			Error:     f.Error,
			SessionID: dc.SessionID,
			Timestamp: dc.Timestamp,
		}, true
	}
	return harness.Diagnostic{}, false
}

// ReportDiagnostic builds a ChannelOptions.OnDiagnostic callback that
// normalizes sandbox-log/debug-event frames via DiagnosticFromFrame and
// forwards them to report (e.g. harness.Observability.Report), stamping
// each with sessionID and the time it was observed. Returns nil when report
// is nil, so callers can assign the result directly without a nil check.
// Mirrors TS adapters' `onDiagnostic` closure (built from
// `harnessV1DiagnosticFromBridgeFrame`).
func ReportDiagnostic(report func(harness.Diagnostic), sessionID string) func(OutboundMessage) {
	if report == nil {
		return nil
	}
	return func(frame OutboundMessage) {
		if d, ok := DiagnosticFromFrame(frame, DiagnosticContext{SessionID: sessionID, Timestamp: time.Now().UnixMilli()}); ok {
			report(d)
		}
	}
}

// Ready is the JSON line the bridge writes to stdout once its WebSocket
// server is bound (`harnessV1BridgeReadySchema`).
type Ready struct {
	Port int `json:"port"`
}

// DecodeReady parses a `bridge-ready` stdout line.
func DecodeReady(line []byte) (*Ready, error) {
	typ, fields, err := harness.ReadTagged(line)
	if err != nil {
		return nil, err
	}
	if typ != TypeReady {
		return nil, fmt.Errorf("harness bridge: expected %s, got %q", TypeReady, typ)
	}
	if err := harness.RequireKeys(typ, fields, []string{"port"}); err != nil {
		return nil, err
	}
	// TS safeParseJSON: secureJsonParse, then zod (exact keys).
	var r Ready
	if err := securejson.Unmarshal(line, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// MarshalReady encodes a `bridge-ready` line.
func MarshalReady(r Ready) ([]byte, error) { return harness.MarshalTagged(TypeReady, r) }

// ---------------------------------------------------------------------------
// Inbound (host -> bridge)
// ---------------------------------------------------------------------------

// InboundCommand is a host->bridge frame. Encode with MarshalInbound.
type InboundCommand interface {
	FrameType() string
}

// StartBase holds the common fields of the inbound `start` frame
// (`harnessV1BridgeStartBaseSchema`). Adapter start frames embed it and add
// their runtime-specific fields; encoding/json flattens embedded structs so
// the wire shape matches the TS `.extend(...)` schema.
//
// Every TS adapter sends `tools` as an array (`(opts.tools ?? []).map(...)`),
// so an empty or nil Tools is sent as `[]`; MarshalInbound turns a nil slice
// into an empty one.
type StartBase struct {
	Prompt               string                        `json:"prompt"`
	Tools                []harness.ToolSpec            `json:"tools,omitzero"`
	Model                string                        `json:"model,omitempty"`
	Debug                *harness.DebugConfig          `json:"debug,omitempty"`
	PermissionMode       harness.PermissionMode        `json:"permissionMode,omitempty"`
	BuiltinToolFiltering *harness.BuiltinToolFiltering `json:"builtinToolFiltering,omitempty"`
	ResponseFormat       *harness.ResponseFormat       `json:"responseFormat,omitempty"`
	// StartID identifies one turn start. A bridge that advertises
	// HelloCapabilities.IdempotentStart ignores a start whose StartID equals
	// the previous one, which makes a resend after a reconnect safe. Mirrors
	// TS `harnessV1BridgeStartBaseSchema.startId`.
	StartID string `json:"startId,omitempty"`
}

// FrameType returns "start".
func (StartBase) FrameType() string { return TypeStart }

// ToolResultCommand submits a host tool result.
type ToolResultCommand struct {
	ToolCallID string `json:"toolCallId"`
	Output     any    `json:"output"`
	IsError    bool   `json:"isError,omitempty"`
	ToolResult any    `json:"toolResult,omitempty"`
}

// ToolApprovalResponseCommand answers a tool-approval-request.
type ToolApprovalResponseCommand struct {
	ApprovalID string `json:"approvalId"`
	Approved   bool   `json:"approved"`
	Reason     string `json:"reason,omitempty"`
	// ReasonSet marks an empty Reason as given: the frame carries
	// `"reason":""` (TS `reason: input.reason`, which JSON.stringify keeps
	// for ""). A non-empty Reason is always sent. DecodeInbound sets it for a
	// present empty `reason`.
	ReasonSet bool `json:"-"`
}

// MarshalJSON writes `reason` when it is non-empty or ReasonSet.
func (c ToolApprovalResponseCommand) MarshalJSON() ([]byte, error) {
	type wire struct {
		ApprovalID string  `json:"approvalId"`
		Approved   bool    `json:"approved"`
		Reason     *string `json:"reason,omitempty"`
	}
	out := wire{ApprovalID: c.ApprovalID, Approved: c.Approved}
	if c.Reason != "" || c.ReasonSet {
		reason := c.Reason
		out.Reason = &reason
	}
	return jsonstr.Marshal(out)
}

// UserMessageCommand injects a mid-turn user message. MessageID is required
// for the experimental acknowledged variant.
type UserMessageCommand struct {
	MessageID string `json:"messageId,omitempty"`
	Text      string `json:"text"`
}

// AbortCommand aborts the in-flight turn.
type AbortCommand struct{}

// DestroyCommand tears the bridge down without returning state.
type DestroyCommand struct{}

// ResumeCommand asks the bridge to replay every buffered event with
// seq > LastSeenEventID after a reconnect.
type ResumeCommand struct {
	LastSeenEventID float64 `json:"lastSeenEventId"`
}

// StopCommand asks the bridge to reply with bridge-stop and exit.
type StopCommand struct{}

func (ToolResultCommand) FrameType() string           { return TypeToolResult }
func (ToolApprovalResponseCommand) FrameType() string { return TypeToolApprovalResponse }
func (UserMessageCommand) FrameType() string          { return TypeUserMessage }
func (AbortCommand) FrameType() string                { return TypeAbort }
func (DestroyCommand) FrameType() string              { return TypeDestroyCommand }
func (ResumeCommand) FrameType() string               { return TypeResume }
func (StopCommand) FrameType() string                 { return TypeStopCommand }

// MarshalInbound encodes a host->bridge frame with its `type` first. Adapter
// start frames (structs embedding StartBase) inherit FrameType "start".
func MarshalInbound(cmd InboundCommand) ([]byte, error) {
	return harness.MarshalTagged(cmd.FrameType(), withNonNilStartTools(cmd))
}

// withNonNilStartTools returns cmd with a nil StartBase.Tools replaced by an
// empty slice (on a copy), so the frame carries `"tools":[]` like TS rather
// than `null`.
func withNonNilStartTools(cmd InboundCommand) any {
	if b, ok := cmd.(StartBase); ok {
		if b.Tools == nil {
			b.Tools = []harness.ToolSpec{}
		}
		return b
	}
	v := reflect.ValueOf(cmd)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return cmd
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return cmd
	}
	f, ok := v.Type().FieldByName("StartBase")
	if !ok || !f.Anonymous || f.Type != reflect.TypeOf(StartBase{}) || len(f.Index) != 1 {
		return cmd
	}
	if !v.FieldByIndex(f.Index).FieldByName("Tools").IsNil() {
		return cmd
	}
	c := reflect.New(v.Type()).Elem()
	c.Set(v)
	c.FieldByIndex(f.Index).FieldByName("Tools").Set(reflect.ValueOf([]harness.ToolSpec{}))
	return c.Interface()
}

// ValidateExperimentalUserMessage mirrors
// `experimental_harnessV1BridgeUserMessageInboundSchema`: messageId is
// required.
func ValidateExperimentalUserMessage(cmd UserMessageCommand) error {
	if cmd.MessageID == "" {
		return errors.New("harness bridge: experimental user-message requires a messageId")
	}
	return nil
}

// DecodeInbound parses one shared host->bridge command (not `start`, whose
// shape is adapter-specific). Useful for fake bridges in tests.
func DecodeInbound(data []byte) (InboundCommand, error) {
	typ, fields, err := harness.ReadTagged(data)
	if err != nil {
		return nil, err
	}
	var required []string
	var cmd InboundCommand
	switch typ {
	case TypeToolResult:
		cmd, required = &ToolResultCommand{}, []string{"toolCallId"}
	case TypeToolApprovalResponse:
		cmd, required = &ToolApprovalResponseCommand{}, []string{"approvalId", "approved"}
	case TypeUserMessage:
		cmd, required = &UserMessageCommand{}, []string{"text"}
	case TypeAbort:
		return AbortCommand{}, nil
	case TypeDestroyCommand:
		return DestroyCommand{}, nil
	case TypeStopCommand:
		return StopCommand{}, nil
	case TypeResume:
		cmd, required = &ResumeCommand{}, []string{"lastSeenEventId"}
	case TypeStart:
		cmd, required = &StartBase{}, []string{"prompt"}
	default:
		return nil, fmt.Errorf("harness bridge: unknown inbound command %q", typ)
	}
	if err := harness.RequireKeys(typ, fields, required); err != nil {
		return nil, err
	}
	// zod `.optional()` accepts an absent key but rejects an explicit null.
	if err := harness.RejectNullKeys(typ, fields, inboundOptionalKeys[typ]); err != nil {
		return nil, err
	}
	if typ == TypeStart {
		var err error
		if data, err = startWithoutStrippedKeys(data, fields); err != nil {
			return nil, err
		}
	}
	if err := jsonexact.UnmarshalPlain(data, cmd); err != nil { // zod: exact keys
		return nil, fmt.Errorf("harness bridge: invalid %s command: %w", typ, err)
	}
	if start, ok := cmd.(*StartBase); ok {
		if err := validateStartBase(start, fields); err != nil {
			return nil, err
		}
	}
	if approval, ok := cmd.(*ToolApprovalResponseCommand); ok {
		_, present := fields["reason"]
		approval.ReasonSet = present && approval.Reason == ""
	}
	return cmd, nil
}

// startWithoutStrippedKeys returns a start frame whose `responseFormat` of
// type "text" keeps only its type: zod picks the `{ type: 'text' }` member of
// the discriminated union and strips `schema`, `name` and `description`
// whatever their values, which the struct decode would otherwise read.
func startWithoutStrippedKeys(data []byte, fields map[string]json.RawMessage) ([]byte, error) {
	rf := readObject(fields["responseFormat"])
	var rfType string
	if rf == nil || json.Unmarshal(rf["type"], &rfType) != nil || rfType != string(harness.ResponseFormatText) {
		return data, nil
	}
	out := make(map[string]json.RawMessage, len(fields))
	for k, v := range fields {
		out[k] = v
	}
	out["responseFormat"] = json.RawMessage(`{"type":"text"}`)
	return json.Marshal(out)
}

// inboundOptionalKeys lists the `.optional()` keys of the shared inbound
// commands and of harnessV1BridgeStartBaseSchema (`toolResult` is
// z.unknown(), which accepts null).
var inboundOptionalKeys = map[string][]string{
	TypeToolResult:           {"isError"},
	TypeToolApprovalResponse: {"reason"},
	TypeUserMessage:          {"messageId"},
	TypeStart:                {"startId", "tools", "model", "debug", "permissionMode", "builtinToolFiltering", "responseFormat"},
}

// validateStartBase applies the harnessV1BridgeStartBaseSchema checks the
// struct decode cannot see: the enums, the tool wire objects' required name,
// the discriminated unions' required keys, nested optional keys that must not
// be null, string arrays without null elements and the z.json() schema
// values (JSON.parse reads 1e400 as Infinity, which z.json() rejects).
func validateStartBase(b *StartBase, fields map[string]json.RawMessage) error {
	invalid := func(format string, args ...any) error {
		return cycleguard.Errorf("harness bridge: invalid start command: "+format, args...)
	}
	if _, ok := fields["permissionMode"]; ok && !b.PermissionMode.Valid() {
		return invalid("permissionMode %q", b.PermissionMode)
	}
	var tools []map[string]json.RawMessage
	_ = json.Unmarshal(fields["tools"], &tools)
	for i, tool := range tools {
		name := fmt.Sprintf("start tools[%d]", i)
		if err := harness.RequireKeys(name, tool, []string{"name"}); err != nil {
			return err
		}
		if err := harness.RejectNullKeys(name, tool, []string{"description"}); err != nil {
			return err
		}
	}
	if raw, ok := fields["debug"]; ok {
		obj := readObject(raw)
		if err := harness.RejectNullKeys("start debug", obj, []string{"enabled", "level", "subsystems"}); err != nil {
			return err
		}
		if _, ok := obj["level"]; ok && !b.Debug.Level.Valid() {
			return invalid("debug level %q", b.Debug.Level)
		}
		if hasNullElement(obj["subsystems"]) {
			return invalid("debug subsystems must be strings")
		}
	}
	if raw, ok := fields["builtinToolFiltering"]; ok {
		obj := readObject(raw)
		if err := harness.RequireKeys("start builtinToolFiltering", obj, []string{"mode", "toolNames"}); err != nil {
			return err
		}
		if m := b.BuiltinToolFiltering.Mode; m != harness.BuiltinToolFilteringAllow && m != harness.BuiltinToolFilteringDeny {
			return invalid("builtinToolFiltering mode %q", m)
		}
		if hasNullElement(obj["toolNames"]) {
			return invalid("builtinToolFiltering toolNames must be strings")
		}
	}
	if raw, ok := fields["responseFormat"]; ok {
		obj := readObject(raw)
		if err := harness.RequireKeys("start responseFormat", obj, []string{"type"}); err != nil {
			return err
		}
		switch b.ResponseFormat.Type {
		case harness.ResponseFormatText:
		case harness.ResponseFormatJSON:
			if err := harness.RejectNullKeys("start responseFormat", obj, []string{"schema", "name", "description"}); err != nil {
				return err
			}
			if schema, ok := obj["schema"]; ok {
				var v map[string]any
				if err := json.Unmarshal(schema, &v); err != nil {
					return invalid("responseFormat schema must hold JSON values: %v", err)
				}
			}
		default:
			return invalid("responseFormat type %q", b.ResponseFormat.Type)
		}
	}
	return nil
}

// hasNullElement reports whether raw is an array holding a JSON null (a
// z.array(z.string()) element encoding/json would read as "").
func hasNullElement(raw json.RawMessage) bool {
	var elems []json.RawMessage
	if json.Unmarshal(raw, &elems) != nil {
		return false
	}
	for _, e := range elems {
		if string(e) == "null" {
			return true
		}
	}
	return false
}

// frameSeq is TS SandboxChannel's `typeof value.seq === 'number' ?
// value.seq : undefined` over the JSON.parse result of data.
func frameSeq(data []byte) *float64 {
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil {
		return nil
	}
	raw, ok := obj["seq"]
	if !ok {
		return nil
	}
	var v interface{}
	if jsonexact.UnmarshalPlain(raw, &v) != nil {
		return nil
	}
	if s, ok := v.(float64); ok {
		return &s
	}
	return nil
}

func readObject(raw json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m
}

// frameStartID reads the envelope's `startId` of a frame whose body failed to
// decode, so the frame can still be tied to the turn it was sent for. "" when
// the frame is not an object or carries no string startId.
func frameStartID(data []byte) string {
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil {
		return ""
	}
	raw, ok := obj["startId"]
	if !ok {
		return ""
	}
	var id string
	if json.Unmarshal(raw, &id) != nil {
		return ""
	}
	return id
}
