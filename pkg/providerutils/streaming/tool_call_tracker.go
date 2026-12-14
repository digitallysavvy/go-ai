package streaming

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// GenerateID returns a compact random ID for provider deltas that omit a tool
// call ID. It is intentionally local to streaming utilities to avoid coupling
// providers to higher-level core helpers.
func GenerateID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "call_fallback"
	}
	return "call_" + hex.EncodeToString(b[:])
}

// ToolCallDelta is a provider-neutral OpenAI-compatible tool call delta.
// Index is the provider's streaming correlation index; ID is the provider's
// streaming correlation ID. Either, both, or neither may be present on any
// given delta -- providers are free to omit, blank, repeat, or change them
// mid-stream, and the tracker is responsible for correlating fragments
// correctly regardless (see StreamingToolCallTracker).
type ToolCallDelta struct {
	Index          *int
	ID             string
	Name           string
	ArgumentsDelta string
	// ArgumentsPresent reports that the wire delta carried an arguments
	// string (possibly empty). TS emits a tool-input-delta for a present
	// empty string on an existing call (`arguments != null`) but nothing
	// for a missing or null one. Callers that leave it false get the
	// string-only behavior (an empty ArgumentsDelta emits nothing).
	ArgumentsPresent bool
	ProviderMetadata map[string]interface{}

	// NameBlank reports that the wire delta carried a function name that was
	// present but empty or whitespace-only. TS ignores such a delta when it
	// would start a new call (it never creates a tracked call) and never
	// treats it as an error, even when no other call exists.
	NameBlank bool
	// Type is the wire delta's tool call type. TypePresent distinguishes a
	// present empty string from an omitted or null type. Non-empty values
	// are always treated as present.
	Type        string
	TypePresent bool

	// NameAbsent reports that the wire delta had no function name at all
	// (missing or null). TS throws "Expected 'function.name' to be a string."
	// when such a delta would start a new call, regardless of sibling calls:
	// TrackDelta returns that error chunk and the tracker fails (see
	// Failed). Callers that cannot tell blank from absent leave both false
	// and get the legacy deferred behavior (see Flush).
	NameAbsent bool

	// IDPresent reports that the wire delta carried an id, even an empty
	// string, and MetadataPresent that it carried the field ProviderMetadata
	// is extracted from (openai-compatible extra_content), even when it
	// yielded no metadata. Only BufferNamelessIndexedCalls reads them: TS
	// pendingToolCalls keeps the first id and extra_content that are not
	// null (`?? null`), so a later value never replaces a present empty one.
	// A non-empty ID or non-nil ProviderMetadata counts as present anyway.
	IDPresent       bool
	MetadataPresent bool
}

// WireName is a function name decoded from JSON that remembers whether the
// field was present, so callers can fill ToolCallDelta.NameBlank/NameAbsent
// the way TS distinguishes `name: ""` from a missing or null name.
type WireName struct {
	Value   string
	Present bool
}

// UnmarshalJSON decodes a JSON string (Present) or null (absent).
func (n *WireName) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = WireName{}
		return nil
	}
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*n = WireName{Value: v, Present: true}
	return nil
}

// MarshalJSON encodes the name as a string (null when absent).
func (n WireName) MarshalJSON() ([]byte, error) {
	if !n.Present {
		return []byte("null"), nil
	}
	return json.Marshal(n.Value)
}

// String returns the decoded name ("" when absent).
func (n WireName) String() string { return n.Value }

// TypeValidation mirrors the TS StreamingToolCallTracker typeValidation
// option: how the `type` field of a delta that starts a new tool call is
// checked.
type TypeValidation int

const (
	// TypeValidationNone does not check the type (TS 'none', the default).
	TypeValidationNone TypeValidation = iota
	// TypeValidationIfPresent rejects a type that is present and not
	// "function" (TS 'if-present').
	TypeValidationIfPresent
	// TypeValidationRequired rejects any type other than "function" (TS
	// 'required').
	TypeValidationRequired
)

// SetTypeValidation sets how the type of a new tool call's first delta is
// validated. A violation returns InvalidResponseDataError from ProcessDelta
// or an error chunk from TrackDelta and creates no call.
func (t *StreamingToolCallTracker) SetTypeValidation(mode TypeValidation) {
	if t != nil {
		t.typeValidation = mode
	}
}

// TrackWireWithType is TrackWire for callers that also have the delta's
// tool call type.
func (t *StreamingToolCallTracker) TrackWireWithType(index *int, id string, name WireName, typ string, delta string) []ToolCallChunk {
	d := ToolCallDelta{Index: index, ID: id, Name: name.Value, ArgumentsDelta: delta, Type: typ}
	if nonBlank(name.Value) == "" {
		d.NameBlank = name.Present
		d.NameAbsent = !name.Present
	}
	return t.TrackDelta(d)
}

// TrackWire is Track for callers that decoded the function name as a
// WireName: a present-but-blank name and an absent name behave as in TS.
func (t *StreamingToolCallTracker) TrackWire(index *int, id string, name WireName, delta string) []ToolCallChunk {
	d := ToolCallDelta{Index: index, ID: id, Name: name.Value, ArgumentsDelta: delta}
	if nonBlank(name.Value) == "" {
		d.NameBlank = name.Present
		d.NameAbsent = !name.Present
	}
	return t.TrackDelta(d)
}

// TrackWireWithTypePtr is TrackWireWithType for callers that decoded the
// wire arguments as *string: a present (possibly empty) string emits a
// tool-input-delta on an existing call as in TS (`arguments != null`), a
// missing or null one emits nothing.
func (t *StreamingToolCallTracker) TrackWireWithTypePtr(index *int, id string, name WireName, typ string, args *string) []ToolCallChunk {
	d := ToolCallDelta{Index: index, ID: id, Name: name.Value, Type: typ}
	if args != nil {
		d.ArgumentsDelta = *args
		d.ArgumentsPresent = true
	}
	if nonBlank(name.Value) == "" {
		d.NameBlank = name.Present
		d.NameAbsent = !name.Present
	}
	return t.TrackDelta(d)
}

// TrackWirePtr is TrackWireWithTypePtr without a type.
func (t *StreamingToolCallTracker) TrackWirePtr(index *int, id string, name WireName, args *string) []ToolCallChunk {
	return t.TrackWireWithTypePtr(index, id, name, "", args)
}

// ToolCallChunk is a chunk emitted by the tracker while processing or
// finalizing tool call deltas.
type ToolCallChunk = provider.StreamChunk

// trackedToolCall is the tracker's internal record for one tool call,
// corresponding to TS's TrackedToolCall (streaming-tool-call-tracker.ts).
type trackedToolCall struct {
	// id is the tool call's final, externally-visible ID. Blank until the
	// call's name is known (see createToolCallID / processExistingToolCall's
	// promotion path), since generating or claiming an ID has observable
	// side effects (claiming a wire ID, advancing bounded suffix counters)
	// that must not happen for a call that's still unattributable.
	id string
	// creationWireID is the wire ID (if any) carried by the delta that first
	// created this call. It is reused -- rather than re-derived -- if the
	// call's name only arrives on a later, correlated delta.
	creationWireID string
	index          *int
	sequence       int
	name           string
	args           string
	argumentState  *StreamingToolCallArgumentState
	hasFinished    bool
	// Finished calls retain the completeness bit for labeled resolution
	// after their argument buffer and parser state have been released.
	finishedArgumentsComplete bool
	inputStarted              bool
	metadata                  map[string]interface{}
}

// pendingToolCall is a TS openai-compatible pendingToolCalls entry: the
// deltas of one index buffered until its function.name arrives.
type pendingToolCall struct {
	index       int
	id          string
	idSet       bool
	args        string
	metadata    map[string]interface{}
	metadataSet bool
}

// resolutionKind mirrors TS's ToolCallResolution discriminated union
// ('existing' | 'new' | 'ambiguous').
type resolutionKind int

const (
	resolutionExisting resolutionKind = iota
	resolutionNew
	resolutionAmbiguous
)

type resolution struct {
	kind resolutionKind
	call *trackedToolCall
}

// StreamingToolCallTracker tracks streaming tool call state across multiple
// deltas from an OpenAI-compatible chat completion stream. It correlates
// fragments using wire ID, index, function name, incremental argument
// structure, explicit-start evidence, and ambiguity -- the same precedence
// TS's StreamingToolCallTracker uses -- rather than treating any single
// label as authoritative, since providers may omit, blank, repeat, or change
// IDs and indexes mid-stream.
//
// Used by openai, openai-compatible (and its embedders: fireworks, together,
// mistral, ollama, xai, azure, perplexity), groq, deepseek, alibaba, and
// moonshot.
type StreamingToolCallTracker struct {
	toolCalls               []*trackedToolCall
	toolCallsByID           map[string][]*trackedToolCall
	toolCallsByIndex        map[int][]*trackedToolCall
	usedToolCallIDs         map[string]struct{}
	nextGeneratedIDSuffixes map[string]int
	generateIDFunc          func() string
	typeValidation          TypeValidation
	// failed is set when stream processing rejects a delta. The stream
	// then accepts no further deltas and Flush emits nothing.
	failed bool
	// bufferNamelessIndexed: see BufferNamelessIndexedCalls.
	bufferNamelessIndexed bool
	pending               map[int]*pendingToolCall
	pendingOrder          []int
	forwardedIndices      map[int]struct{}
}

// BufferNamelessIndexedCalls ports the TS openai-compatible pendingToolCalls
// buffer in front of the tracker. A delta with an index that has not been
// forwarded yet is buffered (first id and extra_content kept, arguments
// concatenated) until a delta of that index carries a function name (blank
// included); the tracker then sees one delta with that name, the buffered
// id, metadata and arguments, and later deltas of the index go to it
// directly. A delta without an index goes to it directly too. At Flush the
// still-buffered entries are forwarded first, in insertion order, without a
// name, exactly as TS flush() does: one that resolves to a sole unfinished
// call continues it, an ambiguous one is dropped, and one that would start
// a new call fails the tracker (TS throws "Expected 'function.name' to be a
// string."), so Flush then returns the chunks so far and that error, and no
// tool call is finalized.
func (t *StreamingToolCallTracker) BufferNamelessIndexedCalls() {
	if t != nil {
		t.bufferNamelessIndexed = true
	}
}

// Failed reports whether TrackDelta or buffered forwarding during Flush
// encountered a terminal validation error. Stream callers end the stream
// after the error chunk and omit the finish chunk. A recoverable error
// returned directly by ProcessDelta leaves Failed false.
func (t *StreamingToolCallTracker) Failed() bool {
	return t != nil && t.failed
}

// NewStreamingToolCallTracker creates a tracker with the default ID generator.
func NewStreamingToolCallTracker() *StreamingToolCallTracker {
	return NewStreamingToolCallTrackerWithIDGenerator(nil)
}

// NewStreamingToolCallTrackerWithIDGenerator creates a tracker with a custom
// fallback ID generator used only when a tool call has no usable wire ID.
func NewStreamingToolCallTrackerWithIDGenerator(generateID func() string) *StreamingToolCallTracker {
	if generateID == nil {
		generateID = GenerateID
	}
	return &StreamingToolCallTracker{
		toolCallsByID:           make(map[string][]*trackedToolCall),
		toolCallsByIndex:        make(map[int][]*trackedToolCall),
		usedToolCallIDs:         make(map[string]struct{}),
		nextGeneratedIDSuffixes: make(map[string]int),
		generateIDFunc:          generateID,
	}
}

// Track records a streaming tool call delta. It emits tool input lifecycle
// chunks once the tool name is known; callers should emit Flush results when
// the provider stream finishes to close inputs and emit final tool-call
// chunks.
func (t *StreamingToolCallTracker) Track(index *int, id, name, delta string) []ToolCallChunk {
	return t.TrackDelta(ToolCallDelta{
		Index:          index,
		ID:             id,
		Name:           name,
		ArgumentsDelta: delta,
	})
}

// TrackDelta records a streaming tool call delta and preserves provider
// metadata for the finalized tool call. It applies the stream buffering
// policy, if configured. Validation failure produces a terminal error chunk
// and prevents further processing and finalization.
func (t *StreamingToolCallTracker) TrackDelta(delta ToolCallDelta) []ToolCallChunk {
	if t == nil || t.failed {
		return nil
	}
	if t.bufferNamelessIndexed && delta.Index != nil {
		if _, forwarded := t.forwardedIndices[*delta.Index]; !forwarded {
			return t.bufferPending(delta)
		}
	}
	return t.trackDelta(delta)
}

// bufferPending is TS openai-compatible processToolCallDelta for a delta of
// an index that has not been forwarded to the tracker yet.
func (t *StreamingToolCallTracker) bufferPending(delta ToolCallDelta) []ToolCallChunk {
	index := *delta.Index
	idPresent := delta.IDPresent || delta.ID != ""
	metadataPresent := delta.MetadataPresent || delta.ProviderMetadata != nil
	if t.pending == nil {
		t.pending = make(map[int]*pendingToolCall)
	}
	p := t.pending[index]
	if p == nil {
		p = &pendingToolCall{index: index, id: delta.ID, idSet: idPresent, metadata: delta.ProviderMetadata, metadataSet: metadataPresent}
		t.pending[index] = p
		t.pendingOrder = append(t.pendingOrder, index)
	} else {
		if !p.idSet && idPresent {
			p.id, p.idSet = delta.ID, true
		}
		if !p.metadataSet && metadataPresent {
			p.metadata, p.metadataSet = delta.ProviderMetadata, true
		}
	}
	if delta.ArgumentsPresent || delta.ArgumentsDelta != "" {
		p.args += delta.ArgumentsDelta
	}
	// TS `name != null`: a present name, blank or not, forwards the call (a
	// blank one is then ignored by the tracker, as on any new call).
	if delta.Name == "" && !delta.NameBlank {
		return nil
	}
	t.removePending(index)
	if t.forwardedIndices == nil {
		t.forwardedIndices = make(map[int]struct{})
	}
	t.forwardedIndices[index] = struct{}{}
	idx := index
	fwd := ToolCallDelta{
		Index:            &idx,
		ID:               p.id,
		Name:             delta.Name,
		ArgumentsDelta:   p.args,
		ArgumentsPresent: true,
		ProviderMetadata: p.metadata,
	}
	if nonBlank(delta.Name) == "" {
		fwd.NameBlank = true
	}
	return t.trackDelta(fwd)
}

func (t *StreamingToolCallTracker) removePending(index int) {
	delete(t.pending, index)
	for i, v := range t.pendingOrder {
		if v == index {
			t.pendingOrder = append(t.pendingOrder[:i], t.pendingOrder[i+1:]...)
			break
		}
	}
}

// flushPending is the TS openai-compatible flush() loop that forwards every
// still-pending entry without a function name before toolCallTracker.flush().
func (t *StreamingToolCallTracker) flushPending() []ToolCallChunk {
	var chunks []ToolCallChunk
	order := t.pendingOrder
	pending := t.pending
	t.pendingOrder, t.pending = nil, nil
	for _, index := range order {
		p := pending[index]
		idx := index
		chunks = append(chunks, t.trackDelta(ToolCallDelta{
			Index:            &idx,
			ID:               p.id,
			ArgumentsDelta:   p.args,
			ArgumentsPresent: true,
			NameAbsent:       true,
		})...)
		if t.failed {
			break
		}
	}
	return chunks
}

// trackDelta applies terminal error handling to both direct and buffered
// stream deltas.
func (t *StreamingToolCallTracker) trackDelta(delta ToolCallDelta) []ToolCallChunk {
	chunks, err := t.ProcessDelta(delta)
	if err == nil {
		return chunks
	}
	t.failed = true
	return []ToolCallChunk{{Type: provider.ChunkTypeError, Text: err.Error(), Err: err}}
}

// ProcessDelta applies a delta immediately, following TS
// StreamingToolCallTracker.processDelta. Validation errors leave the tracker
// unchanged and allow the caller to submit another delta. Use TrackDelta for
// stream buffering and terminal error handling. A tracker that has already
// failed in stream mode rejects further deltas.
func (t *StreamingToolCallTracker) ProcessDelta(delta ToolCallDelta) ([]ToolCallChunk, error) {
	if t == nil {
		return nil, nil
	}
	if t.failed {
		return nil, fmt.Errorf("streaming tool call tracker has failed")
	}

	wireID := nonBlank(delta.ID)
	name := nonBlank(delta.Name)
	index := delta.Index
	hasExplicitCallStart := name != "" && StartsWithStructuredValue(delta.ArgumentsDelta)
	hasEmptyArguments := providerutils.JSTrim(delta.ArgumentsDelta) == ""

	res := t.resolveToolCall(wireID, index, name, hasExplicitCallStart, hasEmptyArguments)
	if res.kind == resolutionAmbiguous {
		return nil, nil
	}

	var call *trackedToolCall
	var chunks []ToolCallChunk

	if res.kind == resolutionNew {
		// TS: a present-but-blank name cannot start a usable call and is
		// ignored outright -- never an error, even if nothing else succeeds.
		if name == "" && delta.NameBlank {
			return nil, nil
		}
		if (t.typeValidation == TypeValidationRequired && delta.Type != "function") ||
			(t.typeValidation == TypeValidationIfPresent && (delta.TypePresent || delta.Type != "") && delta.Type != "function") {
			return nil, providererrors.NewInvalidResponseDataError(delta, "Expected 'function' type.")
		}
		if name == "" && delta.NameAbsent {
			// TS processNewToolCall throws InvalidResponseDataError
			// ({data: toolCallDelta}) at once for a missing function.name;
			// the rejected delta leaves no call to name.
			return nil, providererrors.NewInvalidResponseDataError(delta, "Expected 'function.name' to be a string.")
		}
		call = t.processNewToolCall(delta, wireID, index, name)
		if name != "" {
			chunks = t.startChunksForNewCall(call)
		}
		// A call started without a name (a caller that cannot tell blank
		// from absent, so neither NameBlank nor NameAbsent is set) is
		// buffered without emitting input-start/delta chunks: it is
		// promoted once a correlated delta supplies a name (see
		// processExistingToolCall), or reported as an error chunk from
		// Flush if one never arrives. A known-absent name failed above, as
		// TS throws there (BufferNamelessIndexedCalls buffers such deltas
		// before they reach this point).
	} else {
		call = res.call
		if wireID != "" {
			t.associateWireID(call, wireID)
		}
		chunks = t.processExistingToolCall(call, delta, name)
	}

	if index != nil {
		t.associateIndex(call, *index)
	}

	return chunks, nil
}

// Flush finalizes any unfinished tool calls. Should be called during the
// stream's flush handler to ensure all tool calls are properly completed.
// It retains correlation labels for finished calls so late continuations
// are ignored and repeated Flush calls emit nothing.
func (t *StreamingToolCallTracker) Flush() []ToolCallChunk {
	if t == nil || t.failed {
		return nil
	}
	pendingChunks := t.flushPending()
	if t.failed {
		return pendingChunks
	}
	return append(pendingChunks, t.flushCalls()...)
}

// flushCalls is TS StreamingToolCallTracker.flush.
func (t *StreamingToolCallTracker) flushCalls() []ToolCallChunk {
	if len(t.toolCalls) == 0 {
		return nil
	}

	// Index order is reliable only when every call has an index. For mixed
	// streams, keep insertion order rather than moving all index-less calls
	// behind indexed calls.
	allIndexed := true
	for _, call := range t.toolCalls {
		if call.index == nil {
			allIndexed = false
			break
		}
	}

	calls := append([]*trackedToolCall(nil), t.toolCalls...)
	if allIndexed {
		sort.SliceStable(calls, func(i, j int) bool {
			if *calls[i].index != *calls[j].index {
				return *calls[i].index < *calls[j].index
			}
			return calls[i].sequence < calls[j].sequence
		})
	}

	// TS's resolveToolCall distinguishes a present-but-blank function name
	// (silently ignored forever, see the TrackDelta/processNewToolCall doc
	// comments) from a name that's entirely absent (fatal: thrown
	// synchronously the instant the call would be created). Go's plain
	// `string` Name can't preserve that distinction from the wire layer
	// (both collapse to ""), so a call that never receives a name is
	// buffered the same way regardless of which case produced it.
	//
	// Resolving the ambiguity in favor of "always fatal" would reintroduce
	// exactly the failure mode e3605f637a (TS #18445) exists to prevent: one
	// gateway's blank-name noise aborting an otherwise-successful turn (see
	// TestStreamingToolCallTrackerIgnoresBlankNameNewCall, which mirrors
	// TS's "should ignore a blank function name without preventing prior
	// calls from finalizing"). So when at least one other call in this same
	// flush resolves successfully, any still-nameless call is treated as
	// that benign case and dropped without emitting anything. Only when
	// every call in the batch is nameless -- the shape TestOpenAICompatStream
	// _ErrorsWhenToolCallNameNeverArrives and
	// _TruncatedStreamWithMissingToolCallNameSuppressesFinish exercise, where
	// nothing else in the turn succeeded -- is the fatal path preserved.
	hasNamedCall := false
	for _, call := range calls {
		if call.name != "" {
			hasNamedCall = true
			break
		}
	}

	chunks := make([]ToolCallChunk, 0, len(calls))
	hadNamelessCall := false
	for _, call := range calls {
		if call.name == "" {
			hadNamelessCall = true
		}
		if call.name != "" || !hasNamedCall {
			chunks = append(chunks, t.finishToolCall(call)...)
		}

		// Keep the call's identity in the lookup maps for all aliases.
		// Later matching needs only its name and argument completeness.
		*call = trackedToolCall{
			name:                      call.name,
			hasFinished:               true,
			finishedArgumentsComplete: call.argumentState.HasCompleteStructuredValue(),
		}
	}
	t.toolCalls = nil
	if hadNamelessCall {
		// Legacy Go callers may create a pending call without a name.
		// Such a call cannot participate in TS's finished-call matching.
		removeNamelessCalls(t.toolCallsByID)
		removeNamelessCalls(t.toolCallsByIndex)
	}
	return chunks
}

func removeNamelessCalls[K comparable](lookup map[K][]*trackedToolCall) {
	for key, calls := range lookup {
		named := slices.DeleteFunc(calls, func(call *trackedToolCall) bool { return call.name == "" })
		if len(named) == 0 {
			delete(lookup, key)
		} else {
			lookup[key] = named
		}
	}
}

// resolveToolCall implements the correlation precedence for streamed deltas,
// porting TS StreamingToolCallTracker.resolveToolCall's table exactly:
//
//	| ID evidence | index/name evidence | start evidence | resolution |
//	| --- | --- | --- | --- |
//	| known | matching | any | matching call, new call, or ambiguity |
//	| known | conflicting | named | new call |
//	| unseen | matching | structured start | new call |
//	| unseen | matching | named empty arguments | incomplete call, new call, or ambiguity |
//	| unseen | matching | continuation | matching call or ambiguity |
//	| absent | matching | any | matching call, new call, or ambiguity |
//	| absent | absent | named | new call |
//	| absent | absent | unnamed | sole unfinished call, new call, or ambiguity |
func (t *StreamingToolCallTracker) resolveToolCall(wireID string, index *int, name string, hasExplicitCallStart, hasEmptyArguments bool) resolution {
	var indexedCalls []*trackedToolCall
	if index != nil {
		indexedCalls = t.toolCallsByIndex[*index]
	}
	matchingIndexed := filterByName(indexedCalls, name)

	if wireID != "" {
		idCalls := t.toolCallsByID[wireID]

		if idCalls != nil {
			if index != nil {
				matching := intersectCalls(matchingIndexed, idCalls)
				matchingToolCall := resolveMatchingToolCall(matching, hasExplicitCallStart)
				if matchingToolCall.kind != resolutionNew {
					return matchingToolCall
				}

				// A named delta with a distinct index starts a new call even
				// when its wire ID and function name repeat. Providers may
				// reuse IDs across parallel calls, so the ID/name pair
				// cannot override index evidence.
				if name != "" {
					return resolution{kind: resolutionNew}
				}

				// Conflicting labels on a continuation cannot be resolved
				// safely.
				if indexedCalls != nil {
					return resolution{kind: resolutionAmbiguous}
				}

				return resolveMatchingToolCall(idCalls, false)
			}

			if name != "" {
				return resolveMatchingToolCall(filterByName(idCalls, name), hasExplicitCallStart)
			}

			return resolveMatchingToolCall(idCalls, false)
		}

		if len(matchingIndexed) > 0 {
			// A named structured start with an unseen ID identifies a new
			// call. Empty arguments can also occur when a continuation
			// changes its ID. Keep the incomplete matching call in that case,
			// and start a new call only after the matching structured
			// arguments are complete.
			if hasExplicitCallStart {
				return resolution{kind: resolutionNew}
			}
			return resolveMatchingToolCall(matchingIndexed, name != "" && hasEmptyArguments)
		}

		return resolution{kind: resolutionNew}
	}

	if indexedCalls != nil {
		// Repeated names are valid on continuations. A different name at the
		// same index is evidence of a new call from a provider that reuses
		// indices across parallel calls.
		return resolveMatchingToolCall(matchingIndexed, hasExplicitCallStart)
	}

	if name != "" {
		return resolution{kind: resolutionNew}
	}

	// Flush removes finished calls from this slice but keeps their labels
	// in the lookup maps. An unlabeled delta only considers active calls.
	return resolveMatchingToolCall(t.toolCalls, false)
}

// filterByName narrows calls to those whose name matches, porting TS's
// filterToolCallsByName. A blank requested name matches everything (no
// filter). A candidate call that is itself still nameless (Go's deferred
// buffering for a call whose name hasn't arrived yet -- see
// processNewToolCall) matches any requested name, since it has not yet
// committed to one; TS has no equivalent state here, as it never creates a
// tracked call without a name.
func filterByName(calls []*trackedToolCall, name string) []*trackedToolCall {
	if name == "" {
		return calls
	}
	var out []*trackedToolCall
	for _, call := range calls {
		if call.name == "" || call.name == name {
			out = append(out, call)
		}
	}
	return out
}

// resolveMatchingToolCall ports TS's StreamingToolCallTracker.resolveMatchingToolCall.
func resolveMatchingToolCall(calls []*trackedToolCall, hasExplicitCallStart bool) resolution {
	if len(calls) == 0 {
		return resolution{kind: resolutionNew}
	}

	// A repeated name can occur on continuations. A fresh structured
	// argument prefix is evidence of another call only after the matching
	// call has completed its own structured argument payload. When labels
	// are missing, a sole call without a complete structured payload is the
	// only viable continuation target.
	var continuable []*trackedToolCall
	for _, call := range calls {
		complete := call.finishedArgumentsComplete
		if !call.hasFinished {
			complete = call.argumentState.HasCompleteStructuredValue()
		}
		if !complete {
			continuable = append(continuable, call)
		}
	}

	if !hasExplicitCallStart && len(calls) == 1 {
		return resolution{kind: resolutionExisting, call: calls[0]}
	}

	if len(continuable) == 1 {
		return resolution{kind: resolutionExisting, call: continuable[0]}
	}

	if len(continuable) > 1 || !hasExplicitCallStart {
		return resolution{kind: resolutionAmbiguous}
	}

	return resolution{kind: resolutionNew}
}

// processNewToolCall creates a tracked call for a resolutionNew delta. If
// name is blank the call is left pending (no ID claimed yet): see the
// TrackDelta and processExistingToolCall doc comments for why.
func (t *StreamingToolCallTracker) processNewToolCall(delta ToolCallDelta, wireID string, index *int, name string) *trackedToolCall {
	call := &trackedToolCall{
		creationWireID: wireID,
		index:          cloneIntPtr(index),
		sequence:       len(t.toolCalls),
		name:           name,
		args:           delta.ArgumentsDelta,
		argumentState:  NewStreamingToolCallArgumentState(delta.ArgumentsDelta),
		metadata:       delta.ProviderMetadata,
	}
	if name != "" {
		call.id = t.createToolCallID(wireID)
	}
	t.toolCalls = append(t.toolCalls, call)
	if wireID != "" {
		t.associateWireID(call, wireID)
	}
	return call
}

// startChunksForNewCall emits the tool-input-start (and, if arguments are
// already present, an initial tool-input-delta) for a freshly named call.
func (t *StreamingToolCallTracker) startChunksForNewCall(call *trackedToolCall) []ToolCallChunk {
	call.inputStarted = true
	chunks := []ToolCallChunk{
		{
			Type:     provider.ChunkTypeToolInputStart,
			ToolCall: &types.ToolCall{ID: call.id, ToolName: call.name},
		},
	}
	if call.args != "" {
		chunks = append(chunks, provider.StreamChunk{
			Type:     provider.ChunkTypeToolInputDelta,
			Text:     call.args,
			ToolCall: &types.ToolCall{ID: call.id, ToolName: call.name},
		})
	}
	return chunks
}

// processExistingToolCall appends a continuation delta's arguments to an
// already-resolved call.
//
// If the call is still pending (its name has never arrived -- see
// processNewToolCall) and this delta supplies one, it is promoted exactly
// like a brand-new call: tool-input-start, then one combined delta for
// everything buffered while nameless, using the wire ID (if any) it was
// originally created with. This is what lets a name that arrives on a later,
// correlated delta still produce a usable tool call instead of being
// silently lost.
func (t *StreamingToolCallTracker) processExistingToolCall(call *trackedToolCall, delta ToolCallDelta, name string) []ToolCallChunk {
	if call.hasFinished {
		return nil
	}

	// TS extracts a call's metadata once, from the delta that creates it;
	// a legacy nameless call (Go only) is created by the delta naming it.
	wasPending := call.name == ""
	if wasPending && name != "" {
		call.name = name
		if call.metadata == nil {
			call.metadata = delta.ProviderMetadata
		}
	}

	if delta.ArgumentsDelta != "" {
		call.argumentState.Append(delta.ArgumentsDelta)
		call.args += delta.ArgumentsDelta
	}

	if call.name == "" {
		// Still pending: nothing to emit until a name arrives.
		return nil
	}

	if wasPending {
		call.id = t.createToolCallID(call.creationWireID)
		return t.startChunksForNewCall(call)
	}

	if delta.ArgumentsDelta == "" && !delta.ArgumentsPresent {
		return nil
	}
	return []ToolCallChunk{
		{
			Type:     provider.ChunkTypeToolInputDelta,
			Text:     delta.ArgumentsDelta,
			ToolCall: &types.ToolCall{ID: call.id, ToolName: call.name},
		},
	}
}

// finishToolCall emits the terminal chunks for one call during Flush.
func (t *StreamingToolCallTracker) finishToolCall(call *trackedToolCall) []ToolCallChunk {
	if call.name == "" {
		// Never got a name: TS throws synchronously from processDelta the
		// moment this is known (processNewToolCall); Track/TrackDelta cannot
		// return an error, so Go defers the same failure to Flush.
		if call.id == "" {
			call.id = t.generateIDFunc()
		}
		return []ToolCallChunk{
			{
				Type: provider.ChunkTypeError,
				Text: "Expected 'function.name' to be a string.",
				// TS throws InvalidResponseDataError here.
				Err: providererrors.NewInvalidResponseDataError(nil, "Expected 'function.name' to be a string."),
				ToolCall: &types.ToolCall{
					ID:           call.id,
					RawArguments: call.args,
				},
			},
		}
	}

	var chunks []ToolCallChunk
	if call.inputStarted {
		chunks = append(chunks, provider.StreamChunk{
			Type:     provider.ChunkTypeToolInputEnd,
			ToolCall: &types.ToolCall{ID: call.id, ToolName: call.name},
		})
	}

	args := parseToolArguments(call.args)
	chunks = append(chunks, provider.StreamChunk{
		Type: provider.ChunkTypeToolCall,
		ToolCall: &types.ToolCall{
			ID:               call.id,
			ToolName:         call.name,
			Arguments:        args,
			RawArguments:     call.args,
			ProviderMetadata: call.metadata,
		},
	})
	return chunks
}

func (t *StreamingToolCallTracker) associateWireID(call *trackedToolCall, wireID string) {
	calls := t.toolCallsByID[wireID]
	for _, c := range calls {
		if c == call {
			return
		}
	}
	t.toolCallsByID[wireID] = append(calls, call)
}

func (t *StreamingToolCallTracker) associateIndex(call *trackedToolCall, index int) {
	calls := t.toolCallsByIndex[index]
	for _, c := range calls {
		if c == call {
			return
		}
	}
	t.toolCallsByIndex[index] = append(calls, call)
}

// createToolCallID claims a usable, unique tool call ID: the wire ID if it
// is non-blank and not already claimed, otherwise a generated ID, with
// bounded numeric suffixes to resolve collisions deterministically. Ports TS
// StreamingToolCallTracker.createToolCallId.
func (t *StreamingToolCallTracker) createToolCallID(wireID string) string {
	if wireID != "" {
		if _, used := t.usedToolCallIDs[wireID]; !used {
			t.usedToolCallIDs[wireID] = struct{}{}
			return wireID
		}
	}

	generated := nonBlank(t.generateIDFunc())
	if generated == "" {
		generated = "tool-call"
	}

	if _, used := t.usedToolCallIDs[generated]; !used {
		t.usedToolCallIDs[generated] = struct{}{}
		return generated
	}

	// Resume after the last suffix checked for this generated value. This
	// keeps deterministic generators bounded without repeatedly rescanning
	// the same occupied suffixes.
	initialSuffix := t.nextGeneratedIDSuffixes[generated]
	if initialSuffix == 0 {
		initialSuffix = 1
	}
	maxSuffix := initialSuffix + len(t.usedToolCallIDs)
	for suffix := initialSuffix; suffix <= maxSuffix; suffix++ {
		candidate := fmt.Sprintf("%s-%d", generated, suffix)
		if _, used := t.usedToolCallIDs[candidate]; !used {
			t.usedToolCallIDs[candidate] = struct{}{}
			t.nextGeneratedIDSuffixes[generated] = suffix + 1
			return candidate
		}
	}

	// The bounded search above is guaranteed to return by the pigeonhole
	// principle; TS throws defensively here in case that invariant is ever
	// violated by a future change. Track/TrackDelta cannot return an error,
	// so fall back to a cryptographically random suffix instead -- shared
	// streaming infrastructure must never panic.
	for {
		candidate := generated + "-" + GenerateID()
		if _, used := t.usedToolCallIDs[candidate]; !used {
			t.usedToolCallIDs[candidate] = struct{}{}
			return candidate
		}
	}
}

func intersectCalls(a, b []*trackedToolCall) []*trackedToolCall {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	var out []*trackedToolCall
	for _, c := range a {
		for _, d := range b {
			if c == d {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// nonBlank returns value unchanged if it has any non-whitespace content,
// otherwise "". Ports TS StreamingToolCallTracker.getNonBlankString; the
// returned string is never trimmed, only tested for blankness.
func nonBlank(value string) string {
	if providerutils.JSTrim(value) == "" {
		return ""
	}
	return value
}

func parseToolArguments(raw string) map[string]interface{} {
	if raw == "" {
		return map[string]interface{}{}
	}
	var args map[string]interface{}
	if err := jsonexact.Unmarshal([]byte(raw), &args); err != nil {
		return nil
	}
	if args == nil {
		return map[string]interface{}{}
	}
	return args
}
