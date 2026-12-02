package codemode

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// replayRecord is one completed host tool call's recorded (tool name,
// input, output). Continuation.Token is the JSON encoding of a
// map[int]replayRecord (see encodeReplayLedger), keyed by each call's
// 0-based dispatch index: every call that had completed by the time this
// continuation's interruption batch was collected. Since CM3 (concurrent
// approval batching), this is sparse rather than a call-order prefix: a
// later-dispatched call can complete -- and be recorded -- before an
// earlier-dispatched one that is still pending approval in the same batch
// (e.g. `Promise.all([tools.guarded(x), tools.free(y)])`, where "free"
// needs no approval), so the ledger cannot be a plain "calls
// 0..len(ledger)-1" list; see the package doc's "Deterministic replay"
// section. Resuming decodes it back and short-circuits exactly the call
// indices present in it with their recorded OutputJSON instead of
// re-invoking the real host tool, so side effects never repeat -- an index
// absent from the ledger executes for real (or applies resume semantics;
// see resumePendings/resumeResolutions in toolBridge) regardless of
// whether it is less than the highest recorded index.
//
// SettledOrder is the call's place in settlement order (TS run's
// settledOrder): a resumed run delivers replayed outcomes in that order, so
// a script whose later calls depend on which call settled first replays the
// same way. Status is "rejected" for a call that failed (TS run records
// rejected calls too and replays the rejection instead of running the tool
// again), with the rejection's message in ErrorMessage. DateNowMs is the
// host time (Unix ms) the call settled at; delivering the outcome resets the
// guest clock to it (TS run's dateNowMs). Records written before these
// fields existed have none of them and replay as fulfilled, in the order
// they are started, without touching the guest clock.
type replayRecord struct {
	ToolName     string `json:"toolName"`
	InputJSON    string `json:"inputJson"`
	OutputJSON   string `json:"outputJson"`
	Status       string `json:"status,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	SettledOrder int    `json:"settledOrder,omitempty"`
	DateNowMs    int64  `json:"dateNowMs,omitempty"`
}

// runDeterminism is TS run's determinism state: the guest clock's start time
// (Unix ms) and the Math.random seed (32 hex digits). A run records it in
// its continuation and every resumed run reuses it.
type runDeterminism struct {
	DateNowMs  int64  `json:"dateNowMs"`
	RandomSeed string `json:"randomSeed"`
}

var randomSeedPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// newRunDeterminism is a fresh run's determinism (TS run: Date.now() and 16
// random bytes as hex).
func newRunDeterminism() runDeterminism {
	seed := make([]byte, 16)
	_, _ = rand.Read(seed)
	return runDeterminism{DateNowMs: time.Now().UnixMilli(), RandomSeed: hex.EncodeToString(seed)}
}

// replayToken is Continuation.Token: the replay ledger and the run's
// determinism. Tokens written before the determinism was recorded are the
// bare ledger map, which decodeReplayToken still reads.
type replayToken struct {
	Ledger      map[string]replayRecord `json:"ledger"`
	Determinism *runDeterminism         `json:"determinism"`
}

func encodeReplayToken(records map[int]replayRecord, determinism runDeterminism) (string, error) {
	wire := make(map[string]replayRecord, len(records))
	for idx, rec := range records {
		wire[strconv.Itoa(idx)] = rec
	}
	data, err := json.Marshal(replayToken{Ledger: wire, Determinism: &determinism})
	if err != nil {
		return "", NewProtocolError("Failed to encode the code mode replay ledger.", nil)
	}
	return string(data), nil
}

// decodeReplayToken reads Continuation.Token. determinism is nil for a token
// that did not record it.
func decodeReplayToken(token string) (map[int]replayRecord, *runDeterminism, error) {
	undecodable := NewProtocolError("Code mode continuation token could not be decoded by this implementation.", nil)
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(token), &probe); err != nil {
		return nil, nil, undecodable
	}
	if _, ok := probe["ledger"]; !ok {
		records, err := decodeReplayLedger(token)
		return records, nil, err
	}
	var wire replayToken
	if err := json.Unmarshal([]byte(token), &wire); err != nil || wire.Determinism == nil ||
		wire.Determinism.DateNowMs < 0 || !randomSeedPattern.MatchString(wire.Determinism.RandomSeed) {
		return nil, nil, undecodable
	}
	records, err := ledgerFromWire(wire.Ledger)
	if err != nil {
		return nil, nil, err
	}
	return records, wire.Determinism, nil
}

// replayStatusRejected marks a replayRecord for a call that failed.
const replayStatusRejected = "rejected"

func encodeReplayLedger(records map[int]replayRecord) (string, error) {
	wire := make(map[string]replayRecord, len(records))
	for idx, rec := range records {
		wire[strconv.Itoa(idx)] = rec
	}
	data, err := json.Marshal(wire)
	if err != nil {
		return "", NewProtocolError("Failed to encode the code mode replay ledger.", nil)
	}
	return string(data), nil
}

// encodeReplayLedger and decodeReplayLedger read and write the bare ledger
// map tokens were before the determinism was recorded.
func decodeReplayLedger(token string) (map[int]replayRecord, error) {
	var wire map[string]replayRecord
	if err := json.Unmarshal([]byte(token), &wire); err != nil {
		return nil, NewProtocolError("Code mode continuation token could not be decoded by this implementation.", nil)
	}
	return ledgerFromWire(wire)
}

func ledgerFromWire(wire map[string]replayRecord) (map[int]replayRecord, error) {
	records := make(map[int]replayRecord, len(wire))
	for key, rec := range wire {
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 {
			return nil, NewProtocolError("Code mode continuation token could not be decoded by this implementation.", nil)
		}
		records[idx] = rec
	}
	return records, nil
}

// runInterruptionIndexPattern matches the RunInterruptionID format
// toolBridge.raiseInterrupt generates ("interrupt-%d", 1-based call
// number), mirroring TypeScript's interruptionIndex
// (code-mode/src/run-code-mode.ts: /^interrupt-(\d+)$/).
var runInterruptionIndexPattern = regexp.MustCompile(`^interrupt-(\d+)$`)

// callIndexForPending returns pending's 0-based dispatch call index,
// parsed from its RunInterruptionID. Every PendingInterruption this
// package produces has one in exactly this shape; a malformed one (e.g.
// from a hand-built or foreign continuation) is a protocol error.
func callIndexForPending(pending PendingInterruption) (int, error) {
	match := runInterruptionIndexPattern.FindStringSubmatch(pending.RunInterruptionID)
	if match == nil {
		return 0, NewProtocolError(
			"Code mode continuation has a malformed pending interruption id.",
			map[string]interface{}{"runInterruptionId": pending.RunInterruptionID},
		)
	}
	n, err := strconv.Atoi(match[1])
	if err != nil || n < 1 {
		return 0, NewProtocolError(
			"Code mode continuation has a malformed pending interruption id.",
			map[string]interface{}{"runInterruptionId": pending.RunInterruptionID},
		)
	}
	return n - 1, nil
}

// IsCodeModeInterrupt reports whether value is a valid, signed Interrupt:
// structurally well-formed, its embedded Continuation verifies (see
// VerifyCodeModeContinuation via security), and it matches the pending
// interruption at Continuation.Resolutions' length. Accepts *Interrupt,
// Interrupt, or a map[string]interface{} of the same shape (e.g. one
// decoded from JSON). Mirrors TypeScript's experimental_isCodeModeInterrupt.
func IsCodeModeInterrupt(value interface{}, security ...ContinuationSecurityOptions) bool {
	_, ok := asInterrupt(value, resolveSecurityArg(security))
	return ok
}

func resolveSecurityArg(security []ContinuationSecurityOptions) ContinuationSecurityOptions {
	if len(security) == 0 {
		return ContinuationSecurityOptions{}
	}
	return security[0]
}

// asInterrupt normalizes value to an *Interrupt if it is one (or decodes
// to one) and it passes assertInterruptMatchesLedger + continuation
// verification.
func asInterrupt(value interface{}, security ContinuationSecurityOptions) (*Interrupt, bool) {
	// A map is converted through its JSON text, which is 2^k bytes for a value
	// that shares one container by many paths; one whose "type" is not the
	// interrupt type is rejected below whatever else it holds, so it is not
	// converted.
	if m, isMap := value.(map[string]interface{}); isMap {
		// encoding/json matches the key without regard to case, so any
		// spelling of "type" holding the interrupt type keeps the value.
		typed := false
		for k, e := range m {
			if strings.EqualFold(k, "type") && mayEncodeAsInterruptType(e) {
				typed = true
				break
			}
		}
		if !typed {
			return nil, false
		}
	}
	interrupt, ok := toInterrupt(value)
	if !ok {
		return nil, false
	}
	if interrupt.Type != InterruptTypeValue || interrupt.InterruptID == "" ||
		interrupt.ToolCallID == "" || interrupt.ToolName == "" ||
		interrupt.Payload.Kind() == "" {
		return nil, false
	}
	if verifyContinuation(interrupt.Continuation, security) != nil {
		return nil, false
	}
	if assertInterruptMatchesLedger(*interrupt) != nil {
		return nil, false
	}
	return interrupt, true
}

// mayEncodeAsInterruptType reports whether e, the value of a "type" key, can
// encode (encoding/json) as the interrupt type string: a plain string equal to
// it, or any value whose JSON form this does not tell from its Go type (a
// named string type, a pointer, a json.RawMessage, a type with MarshalJSON). A
// plain number, bool, nil, map or slice cannot.
func mayEncodeAsInterruptType(e interface{}) bool {
	switch v := e.(type) {
	case string:
		return v == InterruptTypeValue
	case nil, bool, float64, float32, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, json.Number,
		map[string]interface{}, []interface{}:
		return false
	}
	return true
}

// toInterrupt converts value to an *Interrupt without validating it,
// accepting the same shapes as asInterrupt.
func toInterrupt(value interface{}) (*Interrupt, bool) {
	switch v := value.(type) {
	case nil:
		return nil, false
	case *Interrupt:
		if v == nil {
			return nil, false
		}
		return v, true
	case Interrupt:
		return &v, true
	case map[string]interface{}:
		data, err := jsonstr.StdMarshalRecovering(v)
		if err != nil {
			return nil, false
		}
		var interrupt Interrupt
		if err := json.Unmarshal(data, &interrupt); err != nil {
			return nil, false
		}
		return &interrupt, true
	default:
		return nil, false
	}
}

// assertInterruptMatchesLedger mirrors TypeScript's
// assertInterruptMatchesLedger: interrupt's own fields must match the
// pending interruption recorded at
// interrupt.Continuation.PendingInterruptions[len(interrupt.Continuation.Resolutions)]
// in its signed continuation, so a forged or stale Interrupt is rejected
// even if its embedded Continuation's signature is otherwise valid.
func assertInterruptMatchesLedger(interrupt Interrupt) error {
	if interrupt.Continuation.OuterToolCallID != interrupt.OuterToolCallID {
		return NewProtocolError("Code-mode interrupt outer tool call id does not match its continuation.", nil)
	}
	idx := len(interrupt.Continuation.Resolutions)
	if idx < 0 || idx >= len(interrupt.Continuation.PendingInterruptions) {
		return NewProtocolError("Code-mode interrupt metadata does not match the signed continuation ledger.", map[string]interface{}{"interruptId": interrupt.InterruptID})
	}
	pending := interrupt.Continuation.PendingInterruptions[idx]
	if pending.InterruptID != interrupt.InterruptID ||
		pending.ToolCallID != interrupt.ToolCallID ||
		pending.ToolName != interrupt.ToolName ||
		!jsonEqual(pending.Input, interrupt.Input) ||
		!jsonEqual(pending.Payload, interrupt.Payload) {
		return NewProtocolError("Code-mode interrupt metadata does not match the signed continuation ledger.", map[string]interface{}{"interruptId": interrupt.InterruptID})
	}
	return nil
}

func jsonEqual(a, b interface{}) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	aj, aerr := jsonstr.StdMarshalRecovering(a)
	bj, berr := jsonstr.StdMarshalRecovering(b)
	if aerr != nil || berr != nil {
		return false
	}
	var av, bv interface{}
	if err := json.Unmarshal(aj, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(bj, &bv); err != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}

// ContinueCodeModeInterrupt resolves a pending Interrupt returned by
// RunCodeMode/Run and resumes execution: RunCodeMode replays the
// interrupt's continuation's recorded source deterministically (see the
// package doc), short-circuiting every already-completed host tool call
// with its recorded result, applies resolution to the call being resumed,
// and continues genuine execution from there. It returns whatever
// RunCodeMode would: the final value, another *Interrupt if execution
// pauses again, or an error. Mirrors TypeScript's
// experimental_continueCodeModeInterrupt.
func ContinueCodeModeInterrupt(ctx context.Context, interrupt Interrupt, resolution interface{}, tools ToolSet, options *Options, toolExecutionOptions *types.ToolExecutionOptions) (interface{}, error) {
	var security ContinuationSecurityOptions
	if options != nil && options.ContinuationSecurity != nil {
		security = *options.ContinuationSecurity
	}
	if err := verifyContinuation(interrupt.Continuation, security); err != nil {
		return nil, err
	}
	if err := assertInterruptMatchesLedger(interrupt); err != nil {
		return nil, err
	}

	continuation := interrupt.Continuation
	return RunCodeMode(ctx, RunInput{
		JS:                   continuation.JS,
		Tools:                tools,
		ToolExecutionOptions: toolExecutionOptions,
		Options:              options,
		Continuation:         &continuation,
		InterruptResolution: &InterruptResolution{
			InterruptID: interrupt.InterruptID,
			Resolution:  resolution,
		},
	})
}

// GetCodeModeInterrupt looks for a pending Interrupt in result: directly
// (result is an Interrupt/*Interrupt/interrupt-shaped map), or nested under
// a "toolResults"/"content" array's entries' "output" field (optionally
// itself wrapped as {"type":"json"|"text","value":...}), matching the
// shapes RunCodeMode's return value and typical tool-result batches take.
// Returns nil if none is found. Mirrors TypeScript's
// experimental_getCodeModeInterrupt.
//
// A Go generate result carries its tool results as structs, so a value
// (or pointer) with exported ToolResults / Content slice fields is read
// too, and a tool result's output is its Output (a *ToolResultOutput, the
// TS output) or, failing that, its Result (types.ToolResult /
// ToolResultContent.Result, JSON key "result"), the Go field the TS output
// maps to.
func GetCodeModeInterrupt(result interface{}, security ...ContinuationSecurityOptions) *Interrupt {
	sec := resolveSecurityArg(security)
	if interrupt := readInterruptValue(result, sec); interrupt != nil {
		return interrupt
	}
	for _, key := range []string{"toolResults", "content"} {
		parts, ok := interruptResultParts(result, key)
		if !ok {
			continue
		}
		for _, part := range parts {
			if interrupt := readToolResultPartInterrupt(part, sec); interrupt != nil {
				return interrupt
			}
		}
	}
	return nil
}

// interruptResultParts returns result's toolResults / content entries: the
// map key's array, or the exported ToolResults / Content slice field of a
// struct (or pointer to one).
func interruptResultParts(result interface{}, key string) ([]interface{}, bool) {
	if record, ok := result.(map[string]interface{}); ok {
		return sliceElements(record[key])
	}
	rv := reflect.ValueOf(result)
	for n := 0; rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface); n++ {
		// A chain longer than maxPointerChain (type P *P) is not a result.
		if rv.IsNil() || n >= maxPointerChain {
			return nil, false
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() || rv.Kind() != reflect.Struct {
		return nil, false
	}
	field := "ToolResults"
	if key == "content" {
		field = "Content"
	}
	f := rv.FieldByName(field)
	if !f.IsValid() || !f.CanInterface() {
		return nil, false
	}
	return sliceElements(f.Interface())
}

// sliceElements returns the elements of any slice or array value.
func sliceElements(v interface{}) ([]interface{}, bool) {
	if parts, ok := v.([]interface{}); ok {
		return parts, true
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) {
		return nil, false
	}
	parts := make([]interface{}, rv.Len())
	for i := range parts {
		parts[i] = rv.Index(i).Interface()
	}
	return parts, true
}

// readToolResultPartInterrupt reads the interrupt from one tool result
// entry's output (TS part.output).
func readToolResultPartInterrupt(part interface{}, sec ContinuationSecurityOptions) *Interrupt {
	switch p := part.(type) {
	case map[string]interface{}:
		if interrupt := readInterruptValue(p["output"], sec); interrupt != nil {
			return interrupt
		}
		return readInterruptValue(p["result"], sec)
	case types.ToolResult:
		return readInterruptValue(p.Result, sec)
	case *types.ToolResult:
		if p == nil {
			return nil
		}
		return readInterruptValue(p.Result, sec)
	case types.ToolResultContent:
		return readToolResultContentInterrupt(&p, sec)
	case *types.ToolResultContent:
		if p == nil {
			return nil
		}
		return readToolResultContentInterrupt(p, sec)
	}
	return nil
}

func readToolResultContentInterrupt(p *types.ToolResultContent, sec ContinuationSecurityOptions) *Interrupt {
	if p.Output != nil {
		if interrupt := readInterruptValue(map[string]interface{}{"type": string(p.Output.Type), "value": p.Output.Value}, sec); interrupt != nil {
			return interrupt
		}
	}
	return readInterruptValue(p.Result, sec)
}

// readInterruptValue reads an interrupt from value or from the `value` of a
// {type: "json" | "text", value} wrapper, however deeply wrapped. The result
// is a caller's tool output, so a wrapper that contains itself (or is nested
// past cycleguard.MaxDepth) holds no interrupt: it reads nil instead of
// recursing until the stack overflows.
func readInterruptValue(value interface{}, security ContinuationSecurityOptions) *Interrupt {
	return readInterruptValuePath(value, security, cycleguard.New())
}

func readInterruptValuePath(value interface{}, security ContinuationSecurityOptions, path *cycleguard.Path) *Interrupt {
	if interrupt, ok := asInterrupt(value, security); ok {
		return interrupt
	}
	record, ok := value.(map[string]interface{})
	if !ok {
		return nil
	}
	typ, _ := record["type"].(string)
	if typ != "json" && typ != "text" {
		return nil
	}
	inner, present := record["value"]
	if !present {
		return nil
	}
	ref, err := path.Enter(record)
	if err != nil {
		return nil
	}
	defer path.Leave(ref)
	return readInterruptValuePath(inner, security, path)
}

// UnwrapCodeModeResult classifies result as completed or interrupted via
// GetCodeModeInterrupt. Mirrors TypeScript's
// experimental_unwrapCodeModeResult.
func UnwrapCodeModeResult(result interface{}, security ...ContinuationSecurityOptions) UnwrappedResult {
	if interrupt := GetCodeModeInterrupt(result, security...); interrupt != nil {
		return UnwrappedResult{Status: "interrupted", Interrupt: interrupt}
	}
	return UnwrappedResult{Status: "completed", Output: result}
}

// maxPointerChain bounds a loop that dereferences a caller value: a pointer
// chain longer than this (type P *P) is not followed.
const maxPointerChain = 1000
