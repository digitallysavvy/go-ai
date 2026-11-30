package prompt

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/intsafe"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// MergeConsecutiveToolMessages combines consecutive tool-role messages into a
// single tool message, mirroring TS convertToLanguageModelPrompt's "combine
// consecutive tool messages into a single tool message" step
// (packages/ai/src/prompt/convert-to-language-model-prompt.ts, hash
// 33647d7).
//
// The primary call site is NormalizePrompt (file_data.go), which -- like TS's
// convertToLanguageModelPrompt -- is the single shared core step invoked once
// by pkg/ai and pkg/agent before ANY provider's DoGenerate/DoStream runs, so
// every provider (including ones with their own bespoke converter, e.g.
// Bedrock Converse, Cohere, Mistral, DeepSeek) sees pre-merged tool messages,
// not just the three converters below.
//
// ToOpenAIMessages, ConvertToAnthropicPrompt and ConvertToGoogleMessages also
// call this themselves as a defensive, idempotent second pass: these
// functions are exported and can be (and are, in tests) called directly with
// raw, unmerged messages that bypass NormalizePrompt, and producing a wire
// payload with duplicate tool_call_id entries split across separate messages
// would be invalid for several providers. Calling it twice is a no-op once
// the input is already merged.
//
// Before a tool message is folded into the previous combined tool message,
// the previous message's own message-level ProviderOptions are deep-merged
// onto its LAST content part's ProviderOptions (part-level values win
// conflicts), so that information is not silently dropped once the combined
// message's top-level ProviderOptions are overwritten by the next message's.
// The combined message ends up keeping the latest message's ProviderOptions,
// exactly as TS does.
//
// Only ToolResultContent and ToolErrorContent parts carry a ProviderOptions
// field in this SDK (mirroring TS ToolResultPart); ToolApprovalResponseContent
// has none in either SDK, so the push-down is a no-op when the last part is
// an approval response -- consistent with TS, where nothing downstream reads
// a ToolApprovalResponse's providerOptions.
func MergeConsecutiveToolMessages(messages []types.Message) []types.Message {
	if len(messages) == 0 {
		return messages
	}

	combined := make([]types.Message, 0, len(messages))
	for _, msg := range messages {
		if msg.Role != types.RoleTool {
			combined = append(combined, msg)
			continue
		}

		last := len(combined) - 1
		if last >= 0 && combined[last].Role == types.RoleTool {
			lastMsg := &combined[last]
			// Copy the previous message's content into a fresh slice BEFORE
			// mutating any element. lastMsg.Content still aliases the caller's
			// original backing array at this point (it was shallow-copied by
			// `combined = append(combined, msg)` below); writing into it
			// in place would silently mutate the caller-supplied messages.
			merged := make([]types.ContentPart, 0, len(lastMsg.Content)+len(msg.Content))
			merged = append(merged, lastMsg.Content...)
			if n := len(merged); n > 0 && lastMsg.ProviderOptions != nil {
				merged[n-1] = pushDownProviderOptions(merged[n-1], lastMsg.ProviderOptions)
			}
			merged = append(merged, msg.Content...)
			// An empty previous tool message (for example approval-only
			// responses already filtered out) has no part to carry its
			// options, so merge them into the combined message instead of
			// dropping them. Mirrors TS #22178.
			if len(lastMsg.Content) == 0 {
				lastMsg.ProviderOptions = mergeProviderOptionsDeep(lastMsg.ProviderOptions, msg.ProviderOptions)
			} else {
				lastMsg.ProviderOptions = msg.ProviderOptions
			}
			lastMsg.Content = merged
			continue
		}

		combined = append(combined, msg)
	}
	return combined
}

// pushDownProviderOptions deep-merges base into part's own ProviderOptions
// (part-level values win conflicts), returning an updated copy of part. Parts
// with no ProviderOptions field (ToolApprovalResponseContent) are returned
// unchanged.
func pushDownProviderOptions(part types.ContentPart, base map[string]interface{}) types.ContentPart {
	switch p := part.(type) {
	case types.ToolResultContent:
		p.ProviderOptions = mergeProviderOptionsDeep(base, p.ProviderOptions)
		return p
	case types.ToolErrorContent:
		p.ProviderOptions = mergeProviderOptionsDeep(base, p.ProviderOptions)
		return p
	default:
		return part
	}
}

// mergeProviderOptionsDeep mirrors TS util/merge-objects.ts mergeObjects:
// overrides win over base on conflicting keys, objects on both sides are
// merged recursively, and any other value (including slices) is replaced
// wholesale by the overrides value. Go-typed objects (typed option structs,
// map[string]string, pointers to them) are objects too and merge through
// their JSON form, as TS merges every plain object (typed-option ruling);
// the prototype-polluting keys TS skips are skipped.
func mergeProviderOptionsDeep(base, overrides map[string]interface{}) map[string]interface{} {
	return mergeProviderOptionsDeepWith(base, overrides, make([]mergeFrame, 0, 8))
}

// mergeProviderOptionsDeepWith is mergeProviderOptionsDeep with the override
// objects on the current merge path: an override that contains itself is not
// merged again, it replaces the base value as it is.
func mergeProviderOptionsDeepWith(base, overrides map[string]interface{}, path []mergeFrame) map[string]interface{} {
	// A short path is scanned; from mergeSetFrom frames on, the frames are
	// also counted in a set, so the cycle check costs O(1) per level instead
	// of a scan of the path (a 10,000-level chain was 5e7 frame comparisons,
	// over the 10 s kind-matrix bound under -race on CI ci/r110). Ordinary
	// options never reach the set and allocate nothing more.
	return mergeProviderOptionsDeepWithSet(base, overrides, path, mergeSetFor(path))
}

// mergeSetFrom is the path length from which the frames are kept in a set.
const mergeSetFrom = 32

// mergeSetFor returns the frame set of a path that long, else nil.
func mergeSetFor(path []mergeFrame) map[mergeFrame]int {
	if len(path) < mergeSetFrom {
		return nil
	}
	on := make(map[mergeFrame]int, len(path))
	for _, f := range path {
		on[f]++
	}
	return on
}

// onMergePath reports whether f is on the path (on is the path's frame set
// once it exists).
func onMergePath(path []mergeFrame, on map[mergeFrame]int, f mergeFrame) bool {
	if f.n == 0 {
		return false
	}
	if on != nil {
		return on[f] > 0
	}
	for _, p := range path {
		if p == f {
			return true
		}
	}
	return false
}

func mergeProviderOptionsDeepWithSet(base, overrides map[string]interface{}, path []mergeFrame, on map[mergeFrame]int) map[string]interface{} {
	if base == nil && overrides == nil {
		return nil
	}
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}

	result := make(map[string]interface{}, intsafe.AddCap(len(base), len(overrides)))
	for k, v := range base {
		result[k] = v
	}
	for k, v := range overrides {
		// TS skips only undefined overrides (an absent key here); an explicit
		// nil is JSON null and replaces the base value, like TS null.
		if k == "__proto__" || k == "constructor" || k == "prototype" {
			continue
		}
		if baseVal, ok := result[k]; ok {
			if overrideMap, ok1 := optionsObject(v); ok1 {
				if baseMap, ok2 := optionsObject(baseVal); ok2 {
					if frame, _ := newMergeFrame(overrideMap); !onMergePath(path, on, frame) && len(path) < cycleguard.MaxDepth {
						next := append(path, frame)
						if on == nil {
							result[k] = mergeProviderOptionsDeepWithSet(baseMap, overrideMap, next, mergeSetFor(next))
							continue
						}
						on[frame]++
						result[k] = mergeProviderOptionsDeepWithSet(baseMap, overrideMap, next, on)
						on[frame]--
						continue
					}
				}
			}
		}
		result[k] = v
	}
	return result
}

// optionsObject returns v as a JSON object when it is one: a
// map[string]interface{} as is, and a Go-typed map with string keys, a
// struct or a pointer to one through its JSON form
// (providerutils.NormalizeOptionsJSON). Arrays, primitives and nil are not
// objects.
func optionsObject(v interface{}) (map[string]interface{}, bool) {
	if m, ok := v.(map[string]interface{}); ok {
		return m, true
	}
	rv := reflect.ValueOf(v)
	for n := 0; rv.Kind() == reflect.Pointer; n++ {
		// A pointer chain longer than maxPointerChain (a self-referencing
		// named pointer type, type P *P) is not an object.
		if rv.IsNil() || n >= maxPointerChain {
			return nil, false
		}
		rv = rv.Elem()
	}
	switch {
	case rv.Kind() == reflect.Struct:
	case rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String:
		if rv.IsNil() {
			return nil, false
		}
	default:
		return nil, false
	}
	normalized := providerutils.NormalizeOptionsJSON(map[string]interface{}{"v": v})
	m, ok := normalized["v"].(map[string]interface{})
	return m, ok
}

// MergeProviderOptions deep-merges overrides onto base (TS mergeObjects) and
// returns the result without mutating either input.
func MergeProviderOptions(base, overrides map[string]interface{}) map[string]interface{} {
	return mergeProviderOptionsDeep(base, overrides)
}

// mergeFrame identifies an override object on the current merge path (its
// address and length, as cycleguard.Ref does for a map). The path is a short
// slice scanned linearly: a merge runs on every request over many small
// objects, where a hash set costs more than the scan.
type mergeFrame struct {
	ptr uintptr
	n   int
}

// newMergeFrame returns the frame of m; an empty map has none (it cannot
// contain itself) and the zero frame is never on the path.
func newMergeFrame(m map[string]interface{}) (mergeFrame, bool) {
	if len(m) == 0 {
		return mergeFrame{}, false
	}
	return mergeFrame{ptr: reflect.ValueOf(m).Pointer(), n: len(m)}, true
}

// maxPointerChain bounds the pointer dereferences of one caller value (the
// bound providerutils uses for option pointer chains).
const maxPointerChain = 1000
