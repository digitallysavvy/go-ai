package ai

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// ToolDrift is the result of DetectToolDrift.
type ToolDrift struct {
	// Added lists tools present only in the current fingerprints.
	Added []string `json:"added"`
	// Removed lists tools present only in the baseline fingerprints.
	Removed []string `json:"removed"`
	// Changed lists tools whose pinned definition differs.
	Changed []string `json:"changed"`
}

// FingerprintTools fingerprints the server-controlled, security-relevant fields
// of each tool: description (string form only), the resolved input JSON
// schema, and title. It returns a map of tool name to a stable digest
// (SHA-256 of canonical JSON, base64url without padding).
//
// Capture a baseline at trust time (first connect, human-reviewed) and compare
// later fetches with DetectToolDrift to catch MCP tool-definition drift
// ("rug pull"). Digests are byte-identical to the TypeScript SDK's
// fingerprintTools (generate-text/tool-fingerprint.ts).
//
// A DescriptionFunc is developer-owned, so only its presence is pinned, not
// its output. An empty Title hashes like an undefined TS title.
func FingerprintTools(tools []types.Tool) (map[string]string, error) {
	out := make(map[string]string, len(tools))
	for _, tool := range tools {
		schema, err := fingerprintInputSchema(tool.Parameters)
		if err != nil {
			return nil, fmt.Errorf("fingerprint tool %q: %w", tool.Name, err)
		}
		var title interface{} = jsUndefined{}
		if tool.Title != "" {
			title = tool.Title
		}
		digest, err := hashFingerprintCanonical(map[string]interface{}{
			"description": tagToolDescription(tool),
			"inputSchema": schema,
			"title":       title,
		})
		if err != nil {
			return nil, fmt.Errorf("fingerprint tool %q: %w", tool.Name, err)
		}
		out[tool.Name] = digest
	}
	return out, nil
}

// DetectToolDrift diffs two fingerprint maps produced by FingerprintTools.
// Result slices are sorted by tool name.
func DetectToolDrift(current, baseline map[string]string) ToolDrift {
	drift := ToolDrift{Added: []string{}, Removed: []string{}, Changed: []string{}}
	for name, digest := range current {
		base, ok := baseline[name]
		if !ok {
			drift.Added = append(drift.Added, name)
		} else if digest != base {
			drift.Changed = append(drift.Changed, name)
		}
	}
	for name := range baseline {
		if _, ok := current[name]; !ok {
			drift.Removed = append(drift.Removed, name)
		}
	}
	sort.Strings(drift.Added)
	sort.Strings(drift.Removed)
	sort.Strings(drift.Changed)
	return drift
}

// tagToolDescription keeps a literal string equal to some placeholder from
// ever hashing like a function (TS tagDescription).
func tagToolDescription(tool types.Tool) map[string]interface{} {
	switch {
	case tool.DescriptionFunc != nil:
		return map[string]interface{}{"type": "function"}
	case tool.Description != "":
		return map[string]interface{}{"type": "string", "value": tool.Description}
	default:
		return map[string]interface{}{"type": "none"}
	}
}

// fingerprintInputSchema resolves a tool's input schema the way TS asSchema
// does: nil becomes the empty strict object schema. A schema.Schema (e.g.
// *schema.SimpleJSONSchema, the common Go idiom for a tool's Parameters) only
// exposes its JSON Schema through its Validator, not a top-level JSONSchema
// method, so it must be resolved explicitly -- otherwise it falls through to
// json.Marshal of the struct, which serializes as "{}" because its only field
// is unexported, and two tools with different schemas would fingerprint
// identically. An unresolvable schema type is a hard error rather than a
// silent "{}" digest, since that would defeat MCP rug-pull detection.
func fingerprintInputSchema(parameters interface{}) (interface{}, error) {
	if schema.IsNoneValue(parameters) {
		parameters = nil
	}
	switch p := parameters.(type) {
	case nil:
		return map[string]interface{}{
			"type":                 "object",
			"properties":           map[string]interface{}{},
			"additionalProperties": false,
		}, nil
	case map[string]interface{}:
		return p, nil
	case jsonorder.Hinted, *jsonorder.Hinted:
		// MCP tools carry their server schema as a Hinted map; the digest sorts
		// keys, so the order hint is irrelevant here.
		if m, ok := schema.ParametersMap(p); ok {
			return m, nil
		}
		return nil, cycleguard.Errorf("unsupported tool input schema type %T", parameters)
	case interface{ JSONSchema() map[string]interface{} }:
		return p.JSONSchema(), nil
	case schema.Schema:
		return p.Validator().JSONSchema(), nil
	default:
		return nil, cycleguard.Errorf("unsupported tool input schema type %T", parameters)
	}
}

// jsUndefined marks a JavaScript `undefined` object value. TS canonicalJSON
// interpolates it as the bare token `undefined`, which must be reproduced for
// digest parity.
type jsUndefined struct{}

func hashFingerprintCanonical(value interface{}) (string, error) {
	var buf bytes.Buffer
	budget := newCanonicalBudget()
	if err := writeFingerprintCanonical(&buf, value, cycleguard.New(), budget); err != nil {
		return "", err
	}
	if budget.Exceeded() {
		// the check at the entry of a value comes before its text is counted
		return "", errCanonicalJSONTooLarge
	}
	sum := sha256.Sum256(buf.Bytes())
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// writeFingerprintCanonical mirrors TS util/canonical-hash.ts canonicalJSON:
// object keys sorted by UTF-16 code unit order, JSON.stringify string and
// number formatting, undefined array elements as null.
//
// A map or slice that contains itself (or is nested past cycleguard.MaxDepth)
// is an error, as encoding/json reports it, not an unbounded recursion.
func writeFingerprintCanonical(buf *bytes.Buffer, value interface{}, path *cycleguard.Path, limit *cycleguard.Budget) (err error) {
	ref, err := path.Enter(value)
	if err != nil {
		return err
	}
	defer path.Leave(ref)
	limit.Work(1)
	tok := limit.Enter(value)
	defer limit.Leave(tok)
	if limit.Exceeded() {
		return errCanonicalJSONTooLarge
	}
	switch v := value.(type) {
	case jsUndefined:
		buf.WriteString("undefined")
	case nil:
		buf.WriteString("null")
	case string:
		limit.WorkBytes(len(v))
		writeJSString(buf, v)
	case bool:
		buf.WriteString(strconv.FormatBool(v))
	case json.Number:
		// Normalize like JS (JSON.stringify(1.0) === "1", not "1.0"), rather
		// than writing the decoded literal verbatim.
		f, err := v.Float64()
		if err != nil {
			return err
		}
		writeJSNumber(buf, f)
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		b, err := jsonstr.StdMarshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
	case map[string]interface{}:
		if ok, reused := reuseCanonical(buf, limit, tok, cycleguard.MemoFingerprint, path); ok {
			return reused
		}
		start := buf.Len()
		defer rememberCanonical(buf, limit, tok, cycleguard.MemoFingerprint, path, start, &err)
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			limit.WorkBytes(len(k))
			writeJSString(buf, k)
			buf.WriteByte(':')
			if err := writeFingerprintCanonical(buf, v[k], path, limit); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []interface{}:
		if ok, reused := reuseCanonical(buf, limit, tok, cycleguard.MemoFingerprint, path); ok {
			return reused
		}
		start := buf.Len()
		defer rememberCanonical(buf, limit, tok, cycleguard.MemoFingerprint, path, start, &err)
		buf.WriteByte('[')
		for i, e := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if _, undef := e.(jsUndefined); undef {
				buf.WriteString("null")
				continue
			}
			if err := writeFingerprintCanonical(buf, e, path, limit); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	default:
		// Structs, typed maps and slices: normalize through encoding/json.
		if canonicalTypedTooLarge(v, limit) {
			return errCanonicalJSONTooLarge
		}
		raw, err := jsonstr.StdMarshalRecovering(v)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var generic interface{}
		if err := dec.Decode(&generic); err != nil {
			return err
		}
		// generic is a fresh tree the pre-pass above has counted: no budget
		// here, or every typed value would count twice.
		return writeFingerprintCanonical(buf, generic, path, nil)
	}
	return nil
}
