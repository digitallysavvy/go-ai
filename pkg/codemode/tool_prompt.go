package codemode

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// jsonSchemaMap is a JSON Schema document represented as a generic Go map,
// matching how TypeScript's tool-prompt.ts treats `Record<string, unknown>`.
type jsonSchemaMap = map[string]interface{}

// schemaContext threads the schema root (for $ref resolution), a
// depth counter, and a seen-refs set through recursive schema walks.
// Mirrors TypeScript's SchemaContext.
type schemaContext struct {
	root     jsonSchemaMap
	seenRefs map[string]bool
	depth    int
}

const (
	maxSchemaDepth             = 8
	maxCompactObjectTypeLength = 120
)

// BuildCodeModeToolDescription builds the tool description exposed to the
// model for the code-mode tool, either embedding TypeScript signatures for
// tools (discovery == ToolDiscoveryDescription, the default) or referring
// the model to conversation-delivered capability updates (discovery ==
// ToolDiscoveryConversation). Mirrors TypeScript's
// buildCodeModeToolDescription (code-mode/src/tool-prompt.ts).
func BuildCodeModeToolDescription(tools ToolSet, discovery ToolDiscovery) string {
	return buildCodeModeToolDescriptionOrdered(orderedFromToolSet(tools), discovery)
}

// buildCodeModeToolDescriptionOrdered is BuildCodeModeToolDescription for
// tools already in the exact order the catalog should render them (e.g.
// from CodeModeTool's ToolCallerDefinition.Bind, which receives caller
// declaration order from ai.PrepareToolsForToolCallers -- see
// orderedFromToolSet's doc on why the exported, map-keyed
// BuildCodeModeToolDescription can't reproduce that same order itself).
func buildCodeModeToolDescriptionOrdered(tools []types.Tool, discovery ToolDiscovery) string {
	fetchLine := "Use exact names/types below. `JSON.parse`/`JSON.stringify` are available."
	if discovery == ToolDiscoveryConversation {
		fetchLine = "Use exact names/types from the latest capability update. `JSON.parse`/`JSON.stringify` are available."
	}

	sections := []string{
		"Execute code-mode TypeScript in an isolated sandbox.",
		"",
		"Put the full program in `js`; top-level `await`/`return` work. Return a JSON-serializable result.",
		"Call host tools only as async `tools.name(input)`; await each or use `Promise.all` for independent calls.",
		fetchLine,
		"Fetch: `fetch` is not available.",
	}

	if discovery == ToolDiscoveryConversation {
		sections = append(sections,
			"",
			"Tools:",
			`The current host-tool API is provided in "Code mode capability update" user messages. Follow the latest catalog and ignore earlier catalogs.`,
		)
		return strings.Join(sections, "\n")
	}

	typeBlock, exampleBlock := renderToolCatalog(tools)
	sections = append(sections, "", "Tools:", typeBlock)
	if exampleBlock != "" {
		sections = append(sections, exampleBlock)
	}
	return strings.Join(sections, "\n")
}

// BuildCodeModeToolCatalogMessage builds a "capability update" message
// announcing the current host-tool catalog, for ToolDiscoveryConversation.
// Mirrors TypeScript's buildCodeModeToolCatalogMessage.
func BuildCodeModeToolCatalogMessage(tools ToolSet) string {
	return buildCodeModeToolCatalogMessageOrdered(orderedFromToolSet(tools))
}

// buildCodeModeToolCatalogMessageOrdered is BuildCodeModeToolCatalogMessage
// for tools already in catalog order; see buildCodeModeToolDescriptionOrdered.
func buildCodeModeToolCatalogMessageOrdered(tools []types.Tool) string {
	typeBlock, exampleBlock := renderToolCatalog(tools)
	sections := []string{
		"Code mode capability update.",
		"",
		"This catalog replaces all previous code mode capability catalogs. Only the tools listed below are currently available through `tools`.",
		"",
		"Tools:",
		typeBlock,
	}
	if exampleBlock != "" {
		sections = append(sections, exampleBlock)
	}
	return strings.Join(sections, "\n")
}

// sortedToolNames returns a ToolSet's tool names in deterministic,
// alphabetically-sorted order. Go maps have no defined iteration order
// (TypeScript's ToolSet is a plain object, whose keys iterate in
// declaration/insertion order); this port sorts alphabetically instead so
// output is reproducible. Used by orderedFromToolSet; see its doc for why
// this remains a deliberate, documented deviation from TypeScript's
// insertion-order behavior for the direct (non-tool-caller) entry points
// only.
func sortedToolNames(tools ToolSet) []string {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// orderedFromToolSet converts a ToolSet (a Go map, with no defined
// iteration order) to a deterministic, alphabetically-sorted tool list.
// This backs the exported, map-keyed entry points (CreateCodeModeTool,
// BuildCodeModeToolDescription, BuildCodeModeToolCatalogMessage): their
// ToolSet argument already arrived as a map, so there is no caller
// declaration order left to recover, unlike the
// types.ToolCallerDefinition.Bind / PrepareModelMessage path (CodeModeTool
// bound through ai.ExperimentalToolCallers), which now receives tools as
// an already-ordered []types.Tool straight from
// ai.PrepareToolsForToolCallers and renders them via
// buildCodeModeToolDescriptionOrdered / buildCodeModeToolCatalogMessageOrdered
// without going through this conversion at all.
func orderedFromToolSet(tools ToolSet) []types.Tool {
	names := sortedToolNames(tools)
	ordered := make([]types.Tool, 0, len(names))
	for _, name := range names {
		ordered = append(ordered, tools[name])
	}
	return ordered
}

func renderToolCatalog(tools []types.Tool) (typeBlock, exampleBlock string) {
	if len(tools) == 0 {
		return "No host tools. Do not call `tools.*`.", ""
	}

	lines := []string{"```ts", "declare const tools: {"}
	for _, t := range tools {
		lines = append(lines, renderToolType(t.Name, t)...)
	}
	lines = append(lines, "};", "```")
	typeBlock = strings.Join(lines, "\n")

	exampleLines := []string{"", "Tool call examples:", "```ts"}
	exampleLines = append(exampleLines, renderToolExamples(tools)...)
	exampleLines = append(exampleLines, "```")
	exampleBlock = strings.Join(exampleLines, "\n")

	return typeBlock, exampleBlock
}

func renderToolType(name string, tool types.Tool) []string {
	inputSchema, hasInput := resolveInputSchema(tool)
	inputType := "unknown"
	if hasInput {
		inputType = schemaToType(inputSchema, inputSchema)
	}
	outputSchema, hasOutput := resolveOutputSchema(tool)
	outputType := "unknown"
	if hasOutput {
		outputType = schemaToType(outputSchema, outputSchema)
	}

	description := firstNonEmpty(tool.Description, tool.Title)

	var lines []string
	if description != "" {
		lines = append(lines, fmt.Sprintf("  /** %s */", toComment(description)))
	}
	lines = append(lines, fmt.Sprintf(
		"  %s: (input: %s) => Promise<%s>;",
		formatObjectKey(name),
		indentType(inputType, 2),
		indentType(outputType, 2),
	))
	return lines
}

func renderToolExamples(tools []types.Tool) []string {
	if len(tools) == 1 {
		t := tools[0]
		return []string{
			fmt.Sprintf("const result = await %s;", renderToolExampleCall(t.Name, t)),
			fmt.Sprintf("return %s;", renderToolProjection("result", t)),
		}
	}

	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	variableNames := uniqueToolVariableNames(names)
	lines := []string{fmt.Sprintf("const [%s] = await Promise.all([", strings.Join(variableNames, ", "))}
	for _, t := range tools {
		lines = append(lines, fmt.Sprintf("  %s,", renderToolExampleCall(t.Name, t)))
	}
	lines = append(lines, "]);", "return {")
	for i, t := range tools {
		lines = append(lines, fmt.Sprintf("  %s: %s,", formatObjectKey(t.Name), renderToolProjection(variableNames[i], t)))
	}
	lines = append(lines, "};")
	return lines
}

func renderToolExampleCall(name string, tool types.Tool) string {
	input := firstInputExample(tool)
	if input == nil {
		if schema, ok := resolveInputSchema(tool); ok {
			input = sampleFromSchema(schema, schema)
		} else {
			input = map[string]interface{}{}
		}
		return fmt.Sprintf("tools%s(%s)", formatPropertyAccess(name), jsonorder.Stringify(jsOrderedExample(input)))
	}
	example := jsOrderedExample(input)
	// A caller's example is a Go map, which keeps no key order (TS prints its
	// object in insertion order). The keys the schema declares follow the
	// schema's property order (an example is written in the order of the
	// schema it exercises); any other key follows them, sorted.
	if obj, ok := example.(*jsonorder.Object); ok {
		if schema, ok := resolveInputSchema(tool); ok {
			if props, ok := schema["properties"].(jsonSchemaMap); ok {
				example = orderExampleBySchema(obj, propertyNames(props))
			}
		}
	}
	return fmt.Sprintf("tools%s(%s)", formatPropertyAccess(name), jsonorder.Stringify(example))
}

// orderExampleBySchema reorders the top-level keys of an example: the keys in
// declared (schema order) first, then the rest in their current order, and
// then JS's array-index-keys-first enumeration applies.
func orderExampleBySchema(obj *jsonorder.Object, declared []string) *jsonorder.Object {
	var insertion []string
	seen := map[string]bool{}
	for _, k := range declared {
		if _, ok := obj.Get(k); ok {
			insertion = append(insertion, k)
			seen[k] = true
		}
	}
	for _, k := range obj.Keys() {
		if !seen[k] {
			insertion = append(insertion, k)
		}
	}
	out := jsonorder.New()
	for _, k := range jsonorder.JSKeyOrder(insertion) {
		v, _ := obj.Get(k)
		out.Set(k, v)
	}
	return out
}

// jsOrderedExample turns the maps of an input example into ordered objects so
// JSON.stringify's array-index-keys-first enumeration applies; the remaining
// keys can only be sorted because a Go map keeps no insertion order.
//
// An example is caller-built, so a map or slice that contains itself (or is
// nested past cycleguard.MaxDepth) is cut: the member that would repeat reads
// null, instead of recursing until the stack overflows.
func jsOrderedExample(v interface{}) interface{} {
	return jsOrderedExamplePath(v, cycleguard.New())
}

func jsOrderedExamplePath(v interface{}, path *cycleguard.Path) interface{} {
	ref, err := path.Enter(v)
	if err != nil {
		return nil
	}
	defer path.Leave(ref)
	switch x := v.(type) {
	case map[string]interface{}:
		o := jsonorder.FromMap(x)
		for _, k := range o.Keys() {
			val, _ := o.Get(k)
			o.Set(k, jsOrderedExamplePath(val, path))
		}
		return o
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = jsOrderedExamplePath(e, path)
		}
		return out
	}
	return v
}

func renderToolProjection(variableName string, tool types.Tool) string {
	outputSchema, ok := resolveOutputSchema(tool)
	if !ok {
		return variableName
	}
	field := firstObjectProperty(outputSchema)
	if field == "" {
		return variableName
	}
	return fmt.Sprintf("{ %s: %s%s }", formatObjectKey(field), variableName, formatPropertyAccess(field))
}

func firstObjectProperty(s jsonSchemaMap) string {
	props, ok := s["properties"].(jsonSchemaMap)
	if !ok {
		return ""
	}
	names := propertyNames(props)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func resolveInputSchema(tool types.Tool) (jsonSchemaMap, bool) {
	return toJSONSchemaMap(tool.Parameters, tool.ParameterKeyOrder)
}

func resolveOutputSchema(tool types.Tool) (jsonSchemaMap, bool) {
	return toJSONSchemaMap(tool.OutputSchema, nil)
}

// orderKey is the reserved key under which a "properties" map carries its
// property names in schema order (a Go map has none). Its value is a
// []string, never a schema map, so every property walk skips it.
const orderKey = "\x00go-ai:order"

// toJSONSchemaMap returns the generic JSON form of a tool schema, with each
// "properties" map annotated with its source key order (TS reads
// Object.entries of the schema, so the prompt and the examples follow schema
// order). Order comes from an ordered schema (*schema.OrderedSchema,
// jsonorder.Hinted) or from keyOrder (Tool.ParameterKeyOrder); any other
// schema has no order and falls back to sorted keys.
func toJSONSchemaMap(v interface{}, keyOrder interface{}) (jsonSchemaMap, bool) {
	if schema.IsNoneValue(v) {
		return nil, false
	}
	var raw []byte
	var err error
	encode := func(fn func() ([]byte, error)) ([]byte, error) {
		// A tool schema holding a value whose MarshalJSON panics has no
		// usable form: the tool is listed without it, not the process
		// brought down.
		return cycleguard.CatchMarshal("tool schema", fn)
	}
	switch s := v.(type) {
	case jsonorder.Hinted:
		raw, err = encode(s.MarshalJSON)
	case *jsonorder.Hinted:
		if s == nil {
			return nil, false
		}
		raw, err = encode(s.MarshalJSON)
	case *schema.OrderedSchema:
		if s == nil {
			return nil, false
		}
		raw, err = encode(s.MarshalJSON)
	case jsonSchemaMap:
		if len(s) == 0 {
			return nil, false
		}
		if hint, ok := keyOrder.(*jsonorder.Object); ok && hint != nil {
			raw, err = encode(jsonorder.Hinted{V: s, Hint: hint}.MarshalJSON)
		} else {
			raw, err = encode(func() ([]byte, error) { return jsonstr.Marshal(s) })
		}
	case schema.Schema:
		if s == nil {
			return nil, false
		}
		m := s.Validator().JSONSchema()
		if len(m) == 0 {
			return nil, false
		}
		raw, err = encode(func() ([]byte, error) { return jsonstr.Marshal(m) })
	default:
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	tree, ok := jsonorder.Parse(raw)
	if !ok {
		return nil, false
	}
	obj, ok := convertSchemaNode(tree).(jsonSchemaMap)
	if !ok || len(obj) == 0 {
		return nil, false
	}
	return obj, true
}

// convertSchemaNode turns an ordered schema tree into the generic JSON shapes
// the renderers read ([]interface{}, float64, nested maps -- the form TS sees
// after serialization), recording property order on every "properties" map.
func convertSchemaNode(v interface{}) interface{} {
	o, ok := v.(*jsonorder.Object)
	if !ok {
		return jsonorder.Plain(v)
	}
	out := make(jsonSchemaMap, o.Len())
	for _, k := range o.Keys() {
		val, _ := o.Get(k)
		switch k {
		case "properties":
			if po, ok := val.(*jsonorder.Object); ok {
				props := make(jsonSchemaMap, po.Len()+1)
				for _, name := range po.Keys() {
					pv, _ := po.Get(name)
					props[name] = convertSchemaNode(pv)
				}
				props[orderKey] = po.Keys()
				out[k] = props
				continue
			}
		case "$defs", "definitions", "patternProperties", "dependentSchemas":
			if po, ok := val.(*jsonorder.Object); ok {
				defs := make(jsonSchemaMap, po.Len())
				for _, name := range po.Keys() {
					pv, _ := po.Get(name)
					defs[name] = convertSchemaNode(pv)
				}
				out[k] = defs
				continue
			}
		case "items", "additionalProperties", "not", "if", "then", "else", "contains", "propertyNames",
			"oneOf", "anyOf", "allOf", "prefixItems":
			if arr, ok := val.([]interface{}); ok {
				conv := make([]interface{}, len(arr))
				for i, e := range arr {
					conv[i] = convertSchemaNode(e)
				}
				out[k] = conv
				continue
			}
			out[k] = convertSchemaNode(val)
			continue
		}
		out[k] = jsonorder.Plain(val)
	}
	return out
}

// propertyNames returns the names of the schema-valued entries of a
// "properties" map in schema order (sorted when no order was recorded).
func propertyNames(props jsonSchemaMap) []string {
	names := make([]string, 0, len(props))
	if order, ok := props[orderKey].([]string); ok {
		for _, name := range order {
			if _, ok := props[name].(jsonSchemaMap); ok {
				names = append(names, name)
			}
		}
		return names
	}
	for name, v := range props {
		if _, ok := v.(jsonSchemaMap); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func schemaToType(s jsonSchemaMap, root jsonSchemaMap) string {
	return schemaToTypeInner(s, schemaContext{root: root, seenRefs: map[string]bool{}, depth: 0})
}

func schemaToTypeInner(s jsonSchemaMap, ctx schemaContext) string {
	if ctx.depth > maxSchemaDepth {
		return "unknown"
	}

	if ref, ok := stringField(s, "$ref"); ok {
		resolved := resolveRef(ref, ctx.root, ctx.seenRefs)
		if resolved == nil {
			return "unknown"
		}
		return schemaToTypeInner(resolved, nextContext(ctx))
	}

	if constVal, ok := s["const"]; ok {
		return literalType(constVal)
	}

	if enumVals, ok := s["enum"].([]interface{}); ok {
		types := make([]string, len(enumVals))
		for i, v := range enumVals {
			types[i] = literalType(v)
		}
		return union(types)
	}

	if oneOf, ok := schemaArray(s["oneOf"]); ok {
		return union(mapSchemaToType(oneOf, ctx))
	}
	if anyOf, ok := schemaArray(s["anyOf"]); ok {
		return union(mapSchemaToType(anyOf, ctx))
	}
	if allOf, ok := schemaArray(s["allOf"]); ok {
		parts := mapSchemaToType(allOf, ctx)
		return strings.Join(parts, " & ")
	}

	typeVal := s["type"]
	if t, ok := typeVal.([]interface{}); ok {
		parts := make([]string, len(t))
		for i, part := range t {
			variant := jsonSchemaMap{}
			for k, v := range s {
				variant[k] = v
			}
			variant["type"] = part
			parts[i] = schemaToTypeInner(variant, ctx)
		}
		return union(parts)
	}

	typeStr, _ := typeVal.(string)
	if _, hasProps := s["properties"].(jsonSchemaMap); typeStr == "object" || hasProps {
		return objectType(s, ctx)
	}
	if _, hasItems := s["items"]; typeStr == "array" || hasItems {
		return arrayType(s, ctx)
	}
	switch typeStr {
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	}

	return "unknown"
}

func mapSchemaToType(schemas []jsonSchemaMap, ctx schemaContext) []string {
	out := make([]string, len(schemas))
	for i, s := range schemas {
		out[i] = schemaToTypeInner(s, nextContext(ctx))
	}
	return out
}

func objectType(s jsonSchemaMap, ctx schemaContext) string {
	props, _ := s["properties"].(jsonSchemaMap)
	required := map[string]bool{}
	if req, ok := s["required"].([]interface{}); ok {
		for _, v := range req {
			if str, ok := v.(string); ok {
				required[str] = true
			}
		}
	}

	names := propertyNames(props)

	if len(names) == 0 {
		switch additional := s["additionalProperties"].(type) {
		case jsonSchemaMap:
			return fmt.Sprintf("Record<string, %s>", schemaToTypeInner(additional, nextContext(ctx)))
		case bool:
			if additional {
				return "Record<string, unknown>"
			}
		}
		return "{}"
	}

	var lines []string
	for _, name := range names {
		value := props[name].(jsonSchemaMap)
		if desc, ok := stringField(value, "description"); ok {
			lines = append(lines, fmt.Sprintf("  /** %s */", toComment(desc)))
		}
		optional := ""
		if !required[name] {
			optional = "?"
		}
		lines = append(lines, fmt.Sprintf("  %s%s: %s;", formatObjectKey(name), optional, indentType(schemaToTypeInner(value, nextContext(ctx)), 2)))
	}

	switch additional := s["additionalProperties"].(type) {
	case jsonSchemaMap:
		lines = append(lines, fmt.Sprintf("  [key: string]: %s;", schemaToTypeInner(additional, nextContext(ctx))))
	case bool:
		if additional {
			lines = append(lines, "  [key: string]: unknown;")
		}
	}

	if compact, ok := compactObjectType(lines); ok {
		return compact
	}
	return "{\n" + strings.Join(lines, "\n") + "\n}"
}

func arrayType(s jsonSchemaMap, ctx schemaContext) string {
	switch items := s["items"].(type) {
	case []interface{}:
		parts := make([]string, len(items))
		for i, item := range items {
			if m, ok := item.(jsonSchemaMap); ok {
				parts[i] = schemaToTypeInner(m, nextContext(ctx))
			} else {
				parts[i] = "unknown"
			}
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case jsonSchemaMap:
		itemType := schemaToTypeInner(items, nextContext(ctx))
		if needsParentheses(itemType) || strings.Contains(itemType, "\n") {
			return fmt.Sprintf("Array<%s>", itemType)
		}
		return itemType + "[]"
	default:
		return "unknown[]"
	}
}

func sampleFromSchema(s jsonSchemaMap, root jsonSchemaMap) interface{} {
	return sampleFromSchemaInner(s, schemaContext{root: root, seenRefs: map[string]bool{}, depth: 0})
}

func sampleFromSchemaInner(s jsonSchemaMap, ctx schemaContext) interface{} {
	if ctx.depth > maxSchemaDepth {
		return nil
	}
	if def, ok := s["default"]; ok {
		return def
	}
	if ref, ok := stringField(s, "$ref"); ok {
		resolved := resolveRef(ref, ctx.root, ctx.seenRefs)
		if resolved == nil {
			return nil
		}
		return sampleFromSchemaInner(resolved, nextContext(ctx))
	}
	if constVal, ok := s["const"]; ok {
		return constVal
	}
	if enumVals, ok := s["enum"].([]interface{}); ok {
		if len(enumVals) > 0 {
			return enumVals[0]
		}
		return nil
	}
	if oneOf, ok := schemaArray(s["oneOf"]); ok {
		if len(oneOf) > 0 {
			return sampleFromSchemaInner(oneOf[0], nextContext(ctx))
		}
		return sampleFromSchemaInner(jsonSchemaMap{}, nextContext(ctx))
	}
	if anyOf, ok := schemaArray(s["anyOf"]); ok {
		if len(anyOf) > 0 {
			return sampleFromSchemaInner(anyOf[0], nextContext(ctx))
		}
		return sampleFromSchemaInner(jsonSchemaMap{}, nextContext(ctx))
	}

	typeVal := s["type"]
	if arr, ok := typeVal.([]interface{}); ok {
		chosen := interface{}(nil)
		if len(arr) > 0 {
			chosen = arr[0]
		}
		for _, part := range arr {
			if str, ok := part.(string); ok && str != "null" {
				chosen = part
				break
			}
		}
		variant := jsonSchemaMap{}
		for k, v := range s {
			variant[k] = v
		}
		variant["type"] = chosen
		return sampleFromSchemaInner(variant, ctx)
	}

	typeStr, _ := typeVal.(string)
	_, hasProps := s["properties"].(jsonSchemaMap)
	if typeStr == "object" || hasProps {
		props, _ := s["properties"].(jsonSchemaMap)
		out := jsonorder.New()
		for _, name := range propertyNames(props) {
			out.Set(name, sampleFromSchemaInner(props[name].(jsonSchemaMap), nextContext(ctx)))
		}
		return out
	}

	_, hasItems := s["items"]
	if typeStr == "array" || hasItems {
		var itemSchema jsonSchemaMap
		switch items := s["items"].(type) {
		case []interface{}:
			if len(items) > 0 {
				itemSchema, _ = items[0].(jsonSchemaMap)
			}
		case jsonSchemaMap:
			itemSchema = items
		}
		if itemSchema != nil {
			return []interface{}{sampleFromSchemaInner(itemSchema, nextContext(ctx))}
		}
		return []interface{}{nil}
	}

	switch typeStr {
	case "number", "integer":
		return 1
	case "boolean":
		return true
	case "null":
		return nil
	case "string", "":
		if examples, ok := s["examples"].([]interface{}); ok && len(examples) > 0 {
			return examples[0]
		}
		format, _ := stringField(s, "format")
		switch format {
		case "uri", "url":
			return "https://example.com"
		case "date-time":
			return "2026-01-01T00:00:00.000Z"
		case "date":
			return "2026-01-01"
		}
		return "string"
	}
	return nil
}

func firstInputExample(tool types.Tool) interface{} {
	if len(tool.InputExamples) == 0 {
		return nil
	}
	return interfaceMap(tool.InputExamples[0].Input)
}

func interfaceMap(m map[string]interface{}) interface{} {
	if m == nil {
		return nil
	}
	return m
}

func resolveRef(ref string, root jsonSchemaMap, seenRefs map[string]bool) jsonSchemaMap {
	if !strings.HasPrefix(ref, "#/") || seenRefs[ref] {
		return nil
	}
	seenRefs[ref] = true

	parts := strings.Split(ref[2:], "/")
	var current interface{} = root
	for _, part := range parts {
		part = strings.ReplaceAll(part, "~1", "/")
		part = strings.ReplaceAll(part, "~0", "~")
		m, ok := current.(jsonSchemaMap)
		if !ok {
			return nil
		}
		current = m[part]
	}
	if m, ok := current.(jsonSchemaMap); ok {
		return m
	}
	return nil
}

func nextContext(ctx schemaContext) schemaContext {
	return schemaContext{root: ctx.root, seenRefs: ctx.seenRefs, depth: ctx.depth + 1}
}

func union(parts []string) string {
	seen := map[string]bool{}
	var unique []string
	for _, p := range parts {
		if !seen[p] {
			seen[p] = true
			unique = append(unique, p)
		}
	}
	if len(unique) == 0 {
		return "unknown"
	}
	return strings.Join(unique, " | ")
}

func literalType(value interface{}) string {
	switch v := value.(type) {
	case string:
		encoded, _ := jsonstr.Marshal(v)
		return string(encoded)
	case float64:
		return formatNumber(v)
	case bool:
		if v {
			return "true"
		}
		return "false"
	case nil:
		return "null"
	default:
		return "unknown"
	}
}

func formatNumber(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%g", v)
}

func indentType(t string, spaces int) string {
	if !strings.Contains(t, "\n") {
		return t
	}
	padding := strings.Repeat(" ", spaces)
	return strings.ReplaceAll(t, "\n", "\n"+padding)
}

func needsParentheses(t string) bool {
	return strings.Contains(t, " | ") || strings.Contains(t, " & ")
}

var identifierPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func isIdentifier(s string) bool {
	return identifierPattern.MatchString(s)
}

func formatObjectKey(key string) string {
	if isIdentifier(key) {
		return key
	}
	encoded, _ := jsonstr.Marshal(key)
	return string(encoded)
}

func formatPropertyAccess(key string) string {
	if isIdentifier(key) {
		return "." + key
	}
	encoded, _ := jsonstr.Marshal(key)
	return "[" + string(encoded) + "]"
}

func uniqueToolVariableNames(names []string) []string {
	seen := map[string]int{}
	out := make([]string, len(names))
	for i, name := range names {
		base := toIdentifier(name)
		count := seen[base]
		seen[base] = count + 1
		if count == 0 {
			out[i] = base
		} else {
			out[i] = fmt.Sprintf("%s%d", base, count+1)
		}
	}
	return out
}

var (
	nonIdentifierChars   = regexp.MustCompile(`[^A-Za-z0-9_$]`)
	leadingNonIdentStart = regexp.MustCompile(`^[^A-Za-z_$]+`)
)

func toIdentifier(value string) string {
	identifier := nonIdentifierChars.ReplaceAllString(value, "_")
	identifier = leadingNonIdentStart.ReplaceAllString(identifier, "")
	if identifier == "" {
		return "tool"
	}
	return identifier
}

func compactObjectType(lines []string) (string, bool) {
	if len(lines) == 0 {
		return "", false
	}
	for _, line := range lines {
		if strings.Contains(line, "/**") {
			return "", false
		}
	}
	fields := make([]string, len(lines))
	for i, line := range lines {
		fields[i] = strings.TrimSpace(line)
		if strings.Contains(fields[i], "\n") {
			return "", false
		}
	}
	compact := "{ " + strings.Join(fields, " ") + " }"
	if len(utf16.Encode([]rune(compact))) <= maxCompactObjectTypeLength {
		return compact, true
	}
	return "", false
}

func toComment(value string) string {
	value = strings.ReplaceAll(value, "*/", "* /")
	fields := strings.Fields(value)
	return strings.Join(fields, " ")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func stringField(s jsonSchemaMap, key string) (string, bool) {
	v, ok := s[key]
	if !ok {
		return "", false
	}
	str, ok := v.(string)
	return str, ok
}

func schemaArray(v interface{}) ([]jsonSchemaMap, bool) {
	arr, ok := v.([]interface{})
	if !ok {
		return nil, false
	}
	out := make([]jsonSchemaMap, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(jsonSchemaMap)
		if !ok {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}
