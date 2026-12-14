package gemini

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// PartialArg mirrors TS `PartialArg` (google-json-accumulator.ts): one
// streamed leaf value contributing to a function call's arguments, addressed
// by a `$.`-prefixed JSON path.
type PartialArg struct {
	JSONPath     string
	StringValue  *string
	NumberValue  *float64
	BoolValue    *bool
	HasNullValue bool
	WillContinue *bool
}

// UnmarshalJSON decodes a PartialArg, additionally tracking whether the
// `nullValue` key was present at all (TS: `'nullValue' in arg`), since a
// present-but-empty value there still means "set this leaf to null".
func (p *PartialArg) UnmarshalJSON(data []byte) error {
	var raw struct {
		JSONPath     string   `json:"jsonPath"`
		StringValue  *string  `json:"stringValue"`
		NumberValue  *float64 `json:"numberValue"`
		BoolValue    *bool    `json:"boolValue"`
		WillContinue *bool    `json:"willContinue"`
	}
	if err := jsonexact.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.JSONPath = raw.JSONPath
	p.StringValue = raw.StringValue
	p.NumberValue = raw.NumberValue
	p.BoolValue = raw.BoolValue
	p.WillContinue = raw.WillContinue

	var presence map[string]json.RawMessage
	if err := json.Unmarshal(data, &presence); err == nil {
		if _, ok := presence["nullValue"]; ok {
			p.HasNullValue = true
		}
	}
	return nil
}

// stackEntry is one "open" container (object or array) in the accumulator's
// JSON output, mirroring TS `StackEntry`.
type stackEntry struct {
	segment    interface{} // string (object key) or int (array index)
	isArray    bool
	childCount int
}

// accumulatorResult is the return value of ProcessPartialArgs, mirroring TS
// `{ currentJSON, textDelta }`.
type accumulatorResult struct {
	CurrentJSON map[string]interface{}
	TextDelta   string
}

// GoogleJSONAccumulator ports TS `GoogleJSONAccumulator`
// (google-json-accumulator.ts): incrementally builds a JSON object from
// Gemini's streaming `partialArgs` chunks emitted during tool-call function
// calling. It tracks both the structured value and a running JSON text
// representation so callers can emit text deltas that, concatenated, form
// valid nested JSON identical to JSON.stringify(currentJSON) — which
// requires object keys to stay in insertion order (see orderedMap).
//
// Input: [{jsonPath:"$.location",stringValue:"Boston"}]
// Output: textDelta `{"location":"Boston"`, then Finalize() → closingDelta `}`
type GoogleJSONAccumulator struct {
	accumulatedArgs *orderedMap
	jsonText        string
	// jsonTextLen16 is the length of jsonText in UTF-16 code units. TS slices
	// the final JSON by `jsonText.length`, which counts code units, not bytes.
	jsonTextLen16 int

	// pathStack represents the currently "open" containers in the JSON
	// output. Entry 0 is always the root `{` object once the first value is
	// written.
	pathStack []stackEntry

	// stringOpen is true when a string value is currently "open"
	// (willContinue was true), meaning the closing quote has not yet been
	// emitted.
	stringOpen bool
}

// NewGoogleJSONAccumulator returns a fresh accumulator.
func NewGoogleJSONAccumulator() *GoogleJSONAccumulator {
	return &GoogleJSONAccumulator{accumulatedArgs: newOrderedMap()}
}

// ProcessPartialArgs applies one chunk's partialArgs, returning the current
// full value and the JSON text fragment newly appended.
//
// Input: [{jsonPath:"$.brightness",numberValue:50}]
// Output: { CurrentJSON:{brightness:50}, TextDelta:`{"brightness":50` }
//
// A path that conflicts with an earlier value (for example `$.a.b` after
// `$.a` was a string, or an array index applied to an object) makes TS throw a
// TypeError or build a value JSON.stringify drops. Go stops at the offending
// entry: ProcessPartialArgs returns what was applied so far, and the stream
// uses processPartialArgs to fail with the error.
func (g *GoogleJSONAccumulator) ProcessPartialArgs(partialArgs []PartialArg) accumulatorResult {
	result, _ := g.processPartialArgs(partialArgs)
	return result
}

// processPartialArgs is ProcessPartialArgs with the conflict error. The
// returned result carries the text emitted before the failure.
func (g *GoogleJSONAccumulator) processPartialArgs(partialArgs []PartialArg) (accumulatorResult, error) {
	var delta strings.Builder
	var failure error

	for _, arg := range partialArgs {
		value, valueJSON, ok := resolvePartialArgValue(arg)
		// A value-less `$.path{}` terminates an object. A value at that
		// path makes the braces part of the key.
		isObjectTerminator := !ok && strings.HasSuffix(arg.JSONPath, "{}")
		isArrayTerminator := strings.HasSuffix(arg.JSONPath, "[]")
		jsonPath := arg.JSONPath
		if isArrayTerminator {
			jsonPath = strings.TrimSuffix(jsonPath, "[]")
		} else if isObjectTerminator {
			jsonPath = strings.TrimSuffix(jsonPath, "{}")
		}
		rawPath := strings.TrimPrefix(jsonPath, "$.")
		if rawPath == "" || rawPath == "$" {
			continue
		}

		segments, err := parseJSONPath(rawPath)
		if err != nil {
			failure = err
			break
		}
		// TS 26fc2a998f / 304dec5081: dotted array indexes are normalized,
		// and an array index that leaves a gap is skipped (no state change,
		// no text), which also bounds allocation by the input size.
		if !normalizeAndCheckIndexes(g.accumulatedArgs, segments) {
			continue
		}

		existingValue, existingOK := getNestedValue(g.accumulatedArgs, segments)
		isStringContinuation := arg.StringValue != nil && existingOK

		if isStringContinuation {
			escaped := jsonStringBody(*arg.StringValue)
			existingStr, isString := existingValue.(string)
			if !isString {
				// TS concatenates with JS coercion ("null", "[object Object]").
				failure = fmt.Errorf("google json accumulator: string value for %q, which already holds %s", arg.JSONPath, describeJSONValue(existingValue))
				break
			}
			if err := setNestedValue(g.accumulatedArgs, segments, existingStr+*arg.StringValue); err != nil {
				failure = err
				break
			}
			delta.WriteString(escaped)
			// TS 9f108f8a57: the final chunk of a string closes it.
			if arg.WillContinue == nil || !*arg.WillContinue {
				delta.WriteString(g.closeOpenString())
			}
			continue
		}

		if !ok {
			// A value-less entry for a path without a value is an empty
			// container (an empty container has no leaves to stream).
			// Array and object terminators leave existing values alone.
			// A string terminator closes the open string.
			if existingOK {
				if _, isString := existingValue.(string); !isObjectTerminator && isString && (arg.WillContinue == nil || !*arg.WillContinue) {
					delta.WriteString(g.closeOpenString())
				}
				continue
			}
			if arg.WillContinue != nil && *arg.WillContinue {
				continue
			}
			var empty interface{} = newOrderedMap()
			if isArrayTerminator {
				empty = []interface{}{}
			}
			if err := setNestedValue(g.accumulatedArgs, segments, empty); err != nil {
				failure = err
				break
			}
			delta.WriteString(g.emitContainer(segments, isArrayTerminator))
			continue
		}

		if err := setNestedValue(g.accumulatedArgs, segments, value); err != nil {
			failure = err
			break
		}
		delta.WriteString(g.emitNavigationTo(segments, arg, valueJSON))
	}

	textDelta := delta.String()
	g.jsonText += textDelta
	g.jsonTextLen16 += len(utf16.Encode([]rune(textDelta)))

	current, _ := toPlainJSON(g.accumulatedArgs).(map[string]interface{})
	if current == nil {
		current = map[string]interface{}{}
	}
	return accumulatorResult{CurrentJSON: current, TextDelta: textDelta}, failure
}

// describeJSONValue names the kind of an accumulated value for error text.
func describeJSONValue(v interface{}) string {
	switch v.(type) {
	case *orderedMap:
		return "an object"
	case []interface{}:
		return "an array"
	case nil:
		return "null"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	default:
		return "a number"
	}
}

// Finalize returns the complete JSON string plus the text fragment still
// needed to complete it, mirroring TS `finalize()`.
//
// Input: jsonText=`{"brightness":50`, accumulatedArgs={brightness:50}
// Output: { finalJSON:`{"brightness":50}`, closingDelta:`}` }
func (g *GoogleJSONAccumulator) Finalize() (finalJSON string, closingDelta string) {
	finalJSON = marshalOrdered(g.accumulatedArgs)
	// TS: finalArgs.slice(this.jsonText.length), counted in UTF-16 code units.
	units := utf16.Encode([]rune(finalJSON))
	if g.jsonTextLen16 >= len(units) {
		return finalJSON, ""
	}
	return finalJSON, string(utf16.Decode(units[g.jsonTextLen16:]))
}

// ensureRoot emits the opening `{` the first time any value is written.
func (g *GoogleJSONAccumulator) ensureRoot() string {
	if len(g.pathStack) == 0 {
		g.pathStack = append(g.pathStack, stackEntry{segment: ""})
		return "{"
	}
	return ""
}

// closeOpenString mirrors TS closeOpenString: it returns the closing quote of
// the open string value (and closes it), or "" when no string is open.
func (g *GoogleJSONAccumulator) closeOpenString() string {
	if !g.stringOpen {
		return ""
	}
	g.stringOpen = false
	return `"`
}

// emitNavigationTo emits the JSON text fragment needed to navigate from the
// current open path to the new leaf at targetSegments, then writes the value.
//
// Input: targetSegments=["recipe","name"], valueJSON=`"Lasagna"`
// Output: `{"recipe":{"name":"Lasagna"`
func (g *GoogleJSONAccumulator) emitNavigationTo(target []interface{}, arg PartialArg, valueJSON string) string {
	var fragment strings.Builder

	fragment.WriteString(g.closeOpenString())

	fragment.WriteString(g.ensureRoot())

	targetContainer := target[:len(target)-1]
	leaf := target[len(target)-1]

	commonDepth := g.findCommonStackDepth(targetContainer)

	fragment.WriteString(g.closeDownTo(commonDepth))
	fragment.WriteString(g.openDownTo(targetContainer, leaf))
	fragment.WriteString(g.emitLeaf(leaf, arg, valueJSON))

	return fragment.String()
}

// emitContainer navigates to targetSegments and opens a container there. The
// container stays open so later entries for its children continue inside it;
// it is closed by subsequent navigation or by Finalize.
//
// Input: targetSegments=["nested","tags"], isArray=true
// Output: `{"nested":{"tags":[`
func (g *GoogleJSONAccumulator) emitContainer(target []interface{}, isArray bool) string {
	var fragment strings.Builder

	fragment.WriteString(g.closeOpenString())

	fragment.WriteString(g.ensureRoot())

	commonDepth := g.findCommonStackDepth(target)

	fragment.WriteString(g.closeDownTo(commonDepth))
	// openDownTo infers the innermost container type from the leaf segment type.
	var leaf interface{} = ""
	if isArray {
		leaf = 0
	}
	fragment.WriteString(g.openDownTo(target, leaf))

	return fragment.String()
}

// findCommonStackDepth returns the stack depth to preserve when navigating to
// a new target container path. Always >= 1 (the root is never popped).
func (g *GoogleJSONAccumulator) findCommonStackDepth(targetContainer []interface{}) int {
	maxDepth := len(g.pathStack) - 1
	if len(targetContainer) < maxDepth {
		maxDepth = len(targetContainer)
	}
	common := 0
	for i := 0; i < maxDepth; i++ {
		if g.pathStack[i+1].segment == targetContainer[i] {
			common++
		} else {
			break
		}
	}
	return common + 1
}

// closeDownTo closes containers from the current stack depth back down to
// targetDepth.
func (g *GoogleJSONAccumulator) closeDownTo(targetDepth int) string {
	var fragment strings.Builder
	for len(g.pathStack) > targetDepth {
		n := len(g.pathStack) - 1
		entry := g.pathStack[n]
		g.pathStack = g.pathStack[:n]
		if entry.isArray {
			fragment.WriteByte(']')
		} else {
			fragment.WriteByte('}')
		}
	}
	return fragment.String()
}

// openDownTo opens containers from the current stack depth down to the full
// target container path, emitting opening `{`, `[`, keys, and commas as
// needed. leafSegment determines whether the innermost container is an array.
func (g *GoogleJSONAccumulator) openDownTo(targetContainer []interface{}, leafSegment interface{}) string {
	var fragment strings.Builder

	startIdx := len(g.pathStack) - 1

	for i := startIdx; i < len(targetContainer); i++ {
		pathSegment := targetContainer[i]
		parent := &g.pathStack[len(g.pathStack)-1]

		if parent.childCount > 0 {
			fragment.WriteByte(',')
		}
		parent.childCount++

		if key, ok := pathSegment.(string); ok {
			fragment.WriteString(marshalJSONCompact(key))
			fragment.WriteByte(':')
		}

		var childSeg interface{}
		if i+1 < len(targetContainer) {
			childSeg = targetContainer[i+1]
		} else {
			childSeg = leafSegment
		}
		_, isArray := childSeg.(int)

		if isArray {
			fragment.WriteByte('[')
		} else {
			fragment.WriteByte('{')
		}

		g.pathStack = append(g.pathStack, stackEntry{segment: pathSegment, isArray: isArray})
	}

	return fragment.String()
}

// emitLeaf emits the comma, key, and value for a leaf entry in the current
// container.
func (g *GoogleJSONAccumulator) emitLeaf(leafSegment interface{}, arg PartialArg, valueJSON string) string {
	var fragment strings.Builder
	container := &g.pathStack[len(g.pathStack)-1]

	if container.childCount > 0 {
		fragment.WriteByte(',')
	}
	container.childCount++

	if key, ok := leafSegment.(string); ok {
		fragment.WriteString(marshalJSONCompact(key))
		fragment.WriteByte(':')
	}

	if arg.StringValue != nil && arg.WillContinue != nil && *arg.WillContinue {
		fragment.WriteString(valueJSON[:len(valueJSON)-1])
		g.stringOpen = true
	} else {
		fragment.WriteString(valueJSON)
	}

	return fragment.String()
}

// bracketIndexRe matches one `[N]` array-index segment in a JSON path.
var bracketIndexRe = regexp.MustCompile(`\[(\d+)\]`)

// parseJSONPath splits a dotted/bracketed JSON path like
// `recipe.ingredients[0].name` into segments: ["recipe","ingredients",0,"name"].
func parseJSONPath(rawPath string) ([]interface{}, error) {
	var segments []interface{}
	for _, part := range strings.Split(rawPath, ".") {
		bracketIdx := strings.Index(part, "[")
		if bracketIdx == -1 {
			segments = append(segments, part)
			continue
		}
		if bracketIdx > 0 {
			segments = append(segments, part[:bracketIdx])
		}
		for _, m := range bracketIndexRe.FindAllStringSubmatch(part[bracketIdx:], -1) {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				// Too large for an int: never contiguous, so the argument
				// is skipped by normalizeAndCheckIndexes.
				n = math.MaxInt
			}
			segments = append(segments, n)
		}
	}
	return segments, nil
}

// getNestedValue traverses root along segments and returns the leaf value.
func getNestedValue(root *orderedMap, segments []interface{}) (interface{}, bool) {
	var current interface{} = root
	for _, seg := range segments {
		switch s := seg.(type) {
		case string:
			m, ok := current.(*orderedMap)
			if !ok {
				return nil, false
			}
			v, ok := m.get(s)
			if !ok {
				return nil, false
			}
			current = v
		case int:
			arr, ok := current.([]interface{})
			if !ok {
				return nil, false
			}
			if s < 0 || s >= len(arr) {
				return nil, false
			}
			if _, isHole := arr[s].(arrayHole); isHole {
				return nil, false
			}
			current = arr[s]
		default:
			return nil, false
		}
	}
	return current, true
}

// normalizeAndCheckIndexes ports TS normalizeAndCheckIndexes
// (google-json-accumulator.ts, 26fc2a998f and 304dec5081): a dotted segment
// that is a canonical array index on an existing array is turned into that
// index (in place), and every array index on the path must be an existing
// element or the next one. A missing or null parent counts as length 0 (it is
// replaced with a new array); an object parent is not checked.
//
// Input: ({items:["a"]}, ["items",1]) or ({items:["a"]}, ["items","5"])
// Output: true or false
func normalizeAndCheckIndexes(root *orderedMap, segments []interface{}) bool {
	var current interface{} = root
	for i, seg := range segments {
		if key, isKey := seg.(string); isKey {
			if _, isArray := current.([]interface{}); isArray {
				// Only canonical array-index keys affect length. Keep object
				// keys as strings.
				if idx, ok := canonicalArrayIndex(key); ok {
					seg = idx
					segments[i] = idx
				}
			}
		}
		if idx, isIndex := seg.(int); isIndex {
			switch c := current.(type) {
			case []interface{}:
				if idx > len(c) {
					return false
				}
			case nil:
				if idx > 0 {
					return false
				}
			}
		}
		// current = own property of current, else undefined.
		var next interface{}
		switch c := current.(type) {
		case *orderedMap:
			key, isKey := seg.(string)
			if !isKey {
				key = strconv.Itoa(seg.(int))
			}
			next, _ = c.get(key)
		case []interface{}:
			if idx, isIndex := seg.(int); isIndex && idx >= 0 && idx < len(c) {
				if _, isHole := c[idx].(arrayHole); !isHole {
					next = c[idx]
				}
			}
		}
		current = next
	}
	return true
}

// canonicalArrayIndex reports whether key is a JS canonical array index
// (TS: Number.isInteger(n) && n >= 0 && n < 2**32 - 1 && String(n) === key)
// and returns it. An index beyond int (32-bit builds) is clamped to
// math.MaxInt, which is never contiguous.
func canonicalArrayIndex(key string) (int, bool) {
	if key == "" || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	for _, c := range key {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(key, 10, 64)
	if err != nil || n >= 1<<32-1 {
		return 0, false
	}
	if n > uint64(math.MaxInt) {
		return math.MaxInt, true
	}
	return int(n), true
}

// arrayHole marks an array slot that no path has written. A JS sparse array
// has no own property there (so a later string value is not a continuation)
// and JSON.stringify prints it as null.
type arrayHole struct{}

// setNestedValue sets a value at a nested path inside root, creating
// intermediate ordered objects/arrays as needed. It fails where TS would throw
// (a path through a string, number or boolean) or build a value that
// JSON.stringify drops (an array index on an object, a key on an array).
//
// Input: root={}, segments=["recipe","ingredients",0,"name"], value="Noodles"
// Output: root={recipe:{ingredients:[{name:"Noodles"}]}}
func setNestedValue(root *orderedMap, segments []interface{}, value interface{}) error {
	if len(segments) == 0 {
		return nil
	}
	_, err := setContainerValue(root, segments, value)
	return err
}

// ensureContainer returns existing when it holds a value, otherwise creates a
// new ordered object or array depending on the next path segment's kind (TS:
// `!hasOwn || current[seg] == null`).
func ensureContainer(existing interface{}, nextSeg interface{}) interface{} {
	if _, isHole := existing.(arrayHole); existing != nil && !isHole {
		return existing
	}
	if _, isIndex := nextSeg.(int); isIndex {
		return []interface{}{}
	}
	return newOrderedMap()
}

// setContainerValue sets value at segments within container (an *orderedMap
// or []interface{}), returning the container: a new slice header when an
// array had to grow.
func setContainerValue(container interface{}, segments []interface{}, value interface{}) (interface{}, error) {
	switch key := segments[0].(type) {
	case string:
		m, ok := container.(*orderedMap)
		if !ok {
			return container, errPathConflict(key, container)
		}
		if len(segments) == 1 {
			m.set(key, value)
			return m, nil
		}
		existing, _ := m.get(key)
		child, err := setContainerValue(ensureContainer(existing, segments[1]), segments[1:], value)
		if err != nil {
			return m, err
		}
		m.set(key, child)
		return m, nil
	case int:
		arr, ok := container.([]interface{})
		if !ok {
			return container, errPathConflict(key, container)
		}
		arr = growSlice(arr, key)
		if len(segments) == 1 {
			arr[key] = value
			return arr, nil
		}
		child, err := setContainerValue(ensureContainer(arr[key], segments[1]), segments[1:], value)
		if err != nil {
			return arr, err
		}
		arr[key] = child
		return arr, nil
	}
	return container, nil
}

func errPathConflict(segment interface{}, container interface{}) error {
	return cycleguard.Errorf("google json accumulator: cannot address %v inside %s", segment, describeJSONValue(container))
}

// growSlice extends arr with holes until index idx is addressable.
func growSlice(arr []interface{}, idx int) []interface{} {
	for len(arr) <= idx {
		arr = append(arr, arrayHole{})
	}
	return arr
}

// jsonStringBody returns the JSON-escaped body of s without the surrounding
// quotes, mirroring TS `JSON.stringify(s).slice(1, -1)`.
func jsonStringBody(s string) string {
	quoted := marshalJSONCompact(s)
	if len(quoted) < 2 {
		return quoted
	}
	return quoted[1 : len(quoted)-1]
}

// resolvePartialArgValue extracts the first non-nil typed value from a
// partial arg and returns it with its JSON representation, mirroring TS
// `resolvePartialArgValue`'s `stringValue ?? numberValue ?? boolValue` chain
// (checked in that precedence order regardless of falsy-but-present values
// like "", 0, or false) and its `'nullValue' in arg` fallback.
func resolvePartialArgValue(arg PartialArg) (value interface{}, valueJSON string, ok bool) {
	switch {
	case arg.StringValue != nil:
		return *arg.StringValue, marshalJSONCompact(*arg.StringValue), true
	case arg.NumberValue != nil:
		return *arg.NumberValue, marshalJSONCompact(*arg.NumberValue), true
	case arg.BoolValue != nil:
		return *arg.BoolValue, marshalJSONCompact(*arg.BoolValue), true
	case arg.HasNullValue:
		return nil, "null", true
	default:
		return nil, "", false
	}
}
