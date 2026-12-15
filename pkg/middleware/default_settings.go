package middleware

import (
	"context"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// DefaultSettingsMiddleware creates a language model middleware that applies default settings
// to all generate/stream calls. Settings provided in the call will override these defaults.
func DefaultSettingsMiddleware(settings *provider.GenerateOptions) *LanguageModelMiddleware {
	return &LanguageModelMiddleware{
		SpecificationVersion: "v3",
		TransformParams: func(ctx context.Context, callType string, params *provider.GenerateOptions, model provider.LanguageModel) (*provider.GenerateOptions, error) {
			var settingsPO, paramsPO map[string]interface{}
			if settings != nil {
				settingsPO = settings.ProviderOptions
			}
			if params != nil {
				paramsPO = params.ProviderOptions
			}
			if err := checkProviderOptionsMergeable(settingsPO, paramsPO); err != nil {
				return nil, err
			}
			// Merge settings with params, params take precedence
			merged := mergeGenerateOptions(settings, params)
			return merged, nil
		},
	}
}

// mergeGenerateOptions merges defaults into overrides, with overrides (the
// caller's own call params) taking precedence. This mirrors the TypeScript
// SDK's `mergeObjects(settings, params)`, which starts from a copy of the
// full `params` object (so every field the caller set survives, even ones
// `settings` doesn't know about) and only pulls in `settings` keys the
// caller left unset.
//
// The previous implementation built a fresh, empty GenerateOptions and only
// copied a hand-picked subset of fields from both defaults and overrides,
// which silently dropped every other field (ProviderOptions, Prompt.System,
// Reasoning, SendReasoning, RuntimeContext, ToolsContext, IncludeRawChunks,
// AllowSystemMessages/AllowSystemInMessages, Telemetry) from the caller's
// own params, not just from defaults. Starting from a full copy of
// overrides fixes that: any field not explicitly handled below already
// survives via the struct copy.
func mergeGenerateOptions(defaults, overrides *provider.GenerateOptions) *provider.GenerateOptions {
	if defaults == nil {
		return overrides
	}
	if overrides == nil {
		// A copy, never the shared settings object: the result is handed to
		// one call and must not let that call write into the defaults every
		// other call reads (r117 core).
		d := *defaults
		d.Headers = copyStringMap(defaults.Headers)
		d.ToolsContext = copyAnyMap(defaults.ToolsContext)
		d.ProviderOptions = copyAnyMap(defaults.ProviderOptions)
		return &d
	}

	// Copy every field from overrides first, so nothing the caller passed is
	// ever dropped -- including fields not explicitly handled below (e.g.
	// AllowSystemMessages/AllowSystemInMessages/IncludeRawChunks, which are
	// plain bools in Go and so have no way to represent "unset" vs.
	// "explicitly false"; they always come from the caller's own params).
	result := *overrides

	// Prompt.* is deliberately never pulled from defaults. TS's
	// defaultSettingsMiddleware types its `settings` parameter as a
	// `Partial<{...}>` that excludes `prompt` entirely (see
	// default-settings-middleware.ts) -- a prompt/messages/system default is
	// not a representable defaultSettingsMiddleware setting in TS at all, so
	// mergeObjects(settings, params) never has a prompt field on `settings`
	// to merge in. result.Prompt therefore always stays exactly what the
	// caller passed in overrides.Prompt, regardless of what defaults.Prompt
	// contains.
	if result.Temperature == nil {
		result.Temperature = defaults.Temperature
	}
	if result.MaxTokens == nil {
		result.MaxTokens = defaults.MaxTokens
	}
	if result.TopP == nil {
		result.TopP = defaults.TopP
	}
	if result.TopK == nil {
		result.TopK = defaults.TopK
	}
	if result.PresencePenalty == nil {
		result.PresencePenalty = defaults.PresencePenalty
	}
	if result.FrequencyPenalty == nil {
		result.FrequencyPenalty = defaults.FrequencyPenalty
	}
	if result.StopSequences == nil {
		result.StopSequences = defaults.StopSequences
	}
	if result.Seed == nil {
		result.Seed = defaults.Seed
	}
	if result.Tools == nil {
		result.Tools = defaults.Tools
	}
	if result.ToolChoice.Type == "" {
		result.ToolChoice = defaults.ToolChoice
	}
	if result.ResponseFormat == nil {
		result.ResponseFormat = defaults.ResponseFormat
	} else if defaults.ResponseFormat != nil {
		// mergeObjects deep-merges two objects: keys the call leaves unset
		// still come from the default response format.
		merged := *result.ResponseFormat
		if merged.Type == "" {
			merged.Type = defaults.ResponseFormat.Type
		}
		if merged.Schema == nil {
			merged.Schema = defaults.ResponseFormat.Schema
		}
		if merged.Name == "" {
			merged.Name = defaults.ResponseFormat.Name
		}
		if merged.Description == "" {
			merged.Description = defaults.ResponseFormat.Description
		}
		result.ResponseFormat = &merged
	}
	if result.MaxSteps == nil {
		result.MaxSteps = defaults.MaxSteps
	}
	if result.Reasoning == nil {
		result.Reasoning = defaults.Reasoning
	}
	if result.SendReasoning == nil {
		result.SendReasoning = defaults.SendReasoning
	}
	if result.RuntimeContext == nil {
		result.RuntimeContext = defaults.RuntimeContext
	}
	if result.ToolsContext == nil {
		result.ToolsContext = defaults.ToolsContext
	}
	if result.Telemetry == nil {
		result.Telemetry = defaults.Telemetry
	}

	// Headers: merge maps, overrides win per-key.
	result.Headers = mergeHeaders(defaults.Headers, overrides.Headers)

	// ProviderOptions: deep merge (recursively for nested maps), overrides
	// win per-key. Matches TS mergeObjects's recursive-object behavior.
	result.ProviderOptions = deepMergeProviderOptions(defaults.ProviderOptions, overrides.ProviderOptions)

	// The result's own top-level maps: a map taken whole from the defaults
	// is copied so the call cannot write into the shared settings.
	if sameMap(result.ProviderOptions, defaults.ProviderOptions) {
		result.ProviderOptions = copyAnyMap(result.ProviderOptions)
	}
	if sameMap(result.ToolsContext, defaults.ToolsContext) {
		result.ToolsContext = copyAnyMap(result.ToolsContext)
	}

	return &result
}

// checkProviderOptionsMergeable fails a call whose provider options cannot be
// merged faithfully: an option whose JSON form expands shared values past the
// limit (or that contains itself) fails the call before any request, because
// the merge reads typed members through their JSON form and would otherwise
// leave such a member out. Shared by every default-settings middleware.
func checkProviderOptionsMergeable(sets ...map[string]interface{}) error {
	for _, po := range sets {
		for name, v := range po {
			if err := providerutils.CheckOptionCycle(name, v); err != nil {
				return err
			}
			// A typed member that cannot be encoded as JSON would be
			// read as no options by providerOptionsObject.
			if _, isMap := v.(map[string]interface{}); !isMap && v != nil {
				if _, err := providerutils.NormalizeOptionsJSONChecked(map[string]interface{}{name: v}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// mergeHeaders merges two header maps, overrides winning per key. Both nil
// stays nil (unset); otherwise the result is a new map that shares nothing
// with either input.
func mergeHeaders(defaults, overrides map[string]string) map[string]string {
	if defaults == nil && overrides == nil {
		return nil
	}
	merged := make(map[string]string, len(defaults)+len(overrides))
	for k, v := range defaults {
		merged[k] = v
	}
	for k, v := range overrides {
		merged[k] = v
	}
	return merged
}

func sameMap(a, b map[string]interface{}) bool {
	return a != nil && b != nil && reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

func copyAnyMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return nil
	}
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// deepMergeProviderOptions recursively merges overrides into base, with
// overrides winning on key collisions. Nested map[string]interface{} values
// present on both sides are merged recursively; everything else (including
// arrays and primitives) is replaced outright by the overrides value. This
// mirrors TS's util/merge-objects.ts.
func deepMergeProviderOptions(base, overrides map[string]interface{}) map[string]interface{} {
	return deepMergeProviderOptionsWith(base, overrides, make([]mergeFrame, 0, 8))
}

// deepMergeProviderOptionsWith is deepMergeProviderOptions with the override
// objects on the current merge path: an override that contains itself is not
// merged again, it replaces the base value as it is.
func deepMergeProviderOptionsWith(base, overrides map[string]interface{}, path []mergeFrame) map[string]interface{} {
	// A short path is scanned; from mergeSetFrom frames on, the frames are
	// also counted in a set, so the cycle check costs O(1) per level instead
	// of a scan of the path (a 10,000-level chain was 5e7 frame comparisons,
	// over the 10 s kind-matrix bound under -race on CI ci/r110). Ordinary
	// options never reach the set and allocate nothing more.
	return deepMergeProviderOptionsWithSet(base, overrides, path, mergeSetFor(path), &cycleguard.Copies{})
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

func deepMergeProviderOptionsWithSet(base, overrides map[string]interface{}, path []mergeFrame, on map[mergeFrame]int, done *cycleguard.Copies) map[string]interface{} {
	if base == nil && overrides == nil {
		return nil
	}
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}

	// the same pair met again (an object held from many places on both sides) is
	// merged once: the work is linear in the distinct pairs
	if merged, ok := cycleguard.PairOf(done, base, overrides); ok {
		return merged
	}
	result := make(map[string]interface{}, len(base)+len(overrides))
	for k, v := range base {
		result[k] = v
	}
	for k, v := range overrides {
		// TS mergeObjects skips prototype-polluting keys.
		if k == "__proto__" || k == "constructor" || k == "prototype" {
			continue
		}
		baseVal, baseHas := result[k]
		if baseHas {
			// Go-typed objects (typed option structs, map[string]string,
			// ...) merge like the plain objects TS sees.
			if overrideMap, ok := providerOptionsObject(v); ok {
				if baseMap, ok := providerOptionsObject(baseVal); ok {
					if frame, _ := newMergeFrame(overrideMap); !onMergePath(path, on, frame) && len(path) < cycleguard.MaxDepth {
						next := append(path, frame)
						if on == nil {
							result[k] = deepMergeProviderOptionsWithSet(baseMap, overrideMap, next, mergeSetFor(next), done)
							continue
						}
						on[frame]++
						result[k] = deepMergeProviderOptionsWithSet(baseMap, overrideMap, next, on, done)
						on[frame]--
						continue
					}
				}
			}
		}
		result[k] = v
	}
	cycleguard.RecordPair(done, base, overrides, result)
	return result
}

// providerOptionsObject returns v as a JSON object when it is one: a
// map[string]interface{} as is, and a Go-typed map with string keys, struct
// or pointer to one through its JSON form (providerutils.NormalizeOptionsJSON).
// Arrays, primitives and nil are not objects.
func providerOptionsObject(v interface{}) (map[string]interface{}, bool) {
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
