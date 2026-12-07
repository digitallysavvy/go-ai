package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

const (
	// mcpMaxResponseBodyBytes bounds a JSON response read from an MCP server
	// (tool results can legitimately carry multi-megabyte base64 images).
	mcpMaxResponseBodyBytes = 64 << 20
	// mcpMaxErrorBodyBytes bounds the text kept from a failed HTTP response.
	mcpMaxErrorBodyBytes = 1 << 20
)

// readErrorBody reads at most mcpMaxErrorBodyBytes of an error response body.
func readErrorBody(r io.Reader) []byte {
	body, _ := io.ReadAll(io.LimitReader(r, mcpMaxErrorBodyBytes))
	return body
}

// readResponseBody reads a response body from an untrusted server, failing
// instead of buffering more than mcpMaxResponseBodyBytes.
func readResponseBody(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, mcpMaxResponseBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > mcpMaxResponseBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", mcpMaxResponseBodyBytes)
	}
	return body, nil
}

const (
	defaultJSONMaxDepth = 64
	// defaultJSONMaxFields is a backstop only: TS parses MCP messages with no
	// field limit, and a legitimate large result (a tools/list of a few
	// hundred tools with schemas, or a structuredContent list of records)
	// easily carries tens of thousands of object members. Memory is already
	// bounded by mcpMaxResponseBodyBytes.
	defaultJSONMaxFields = 1 << 22
)

// unmarshalSafeJSON decodes a server message the way TS secureJsonParse /
// parseJSONRPCMessage reads it: a forbidden prototype key fails, and the
// depth and field limits apply.
func unmarshalSafeJSON(data []byte, target interface{}) error {
	return unmarshalServerJSON(data, target, true)
}

// The UnmarshalJSON methods of the MCP message types decode their own bytes
// with jsonexact.UnmarshalPlain: the entry decoder (unmarshalSafeJSON /
// parseMCPMessage, or the webhook's body check) has already applied the
// prototype check where TS secure-parses, and a response TS reads with
// response.json() keeps a __proto__ key at any depth.

// unmarshalPlainJSON is unmarshalSafeJSON for a body TS reads with plain
// JSON.parse (response.json(), or a result re-read after the transport):
// the depth and field limits still apply (Go memory guards), the prototype
// check does not.
func unmarshalPlainJSON(data []byte, target interface{}) error {
	return unmarshalServerJSON(data, target, false)
}

func unmarshalServerJSON(data []byte, target interface{}, checkPrototype bool) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := checkServerJSON(data, checkPrototype); err != nil {
		return err
	}

	// Server messages decode with exact keys, as zod: a key whose only
	// match is case-insensitive is left out (a loose type keeps it as an
	// extra key). checkServerJSON has already applied the prototype check
	// when TS secure-parses, so the decode itself does not repeat it.
	return jsonexact.UnmarshalPlain(data, target)
}

// checkServerJSON parses data and applies the depth and field limits, and
// the prototype check when checkPrototype is set.
func checkServerJSON(data []byte, checkPrototype bool) error {
	var raw interface{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	fields := 0
	return rejectUnsafeJSONWalk(raw, 1, defaultJSONMaxDepth, defaultJSONMaxFields, &fields, checkPrototype, newUnsafeJSONMemo())
}

// rejectUnsafeJSON applies the depth and field limits and the prototype
// check to a decoded value.
func rejectUnsafeJSON(value interface{}, maxDepth, maxFields int) error {
	fields := 0
	return rejectUnsafeJSONWalk(value, 1, maxDepth, maxFields, &fields, true, newUnsafeJSONMemo())
}

// unsafeJSONMemo is the done memo of one check: a container found clean is not
// walked again (a value that holds one container from many places is checked
// once, in work linear in the distinct containers), unless a fresh walk from
// the new, deeper place would pass the depth limit.
type unsafeJSONMemo struct {
	path *cycleguard.Path
	done *cycleguard.Done
}

func newUnsafeJSONMemo() *unsafeJSONMemo {
	return &unsafeJSONMemo{path: cycleguard.New(), done: &cycleguard.Done{}}
}

func rejectUnsafeJSONWalk(value interface{}, depth, maxDepth, maxFields int, fields *int, checkPrototype bool, memo *unsafeJSONMemo) error {
	if depth > maxDepth {
		return fmt.Errorf("JSON nesting exceeds maximum depth %d", maxDepth)
	}

	switch value.(type) {
	case map[string]interface{}, []interface{}:
		tok, skip := memo.done.VisitLimit(value, memo.path, maxDepth-1)
		if skip {
			return nil
		}
		ref, err := memo.path.Enter(value)
		if err != nil {
			return err
		}
		defer memo.path.Leave(ref)
		if err := rejectUnsafeJSONContainer(value, depth, maxDepth, maxFields, fields, checkPrototype, memo); err != nil {
			return err
		}
		memo.done.Finish(tok, memo.path)
	}
	return nil
}

func rejectUnsafeJSONContainer(value interface{}, depth, maxDepth, maxFields int, fields *int, checkPrototype bool, memo *unsafeJSONMemo) error {
	switch v := value.(type) {
	case map[string]interface{}:
		if checkPrototype {
			if _, ok := v["__proto__"]; ok {
				return fmt.Errorf("Object contains forbidden prototype property") //nolint:staticcheck // matches TS SDK's exact error text
			}
			if constructor, ok := v["constructor"].(map[string]interface{}); ok {
				if _, hasPrototype := constructor["prototype"]; hasPrototype {
					return fmt.Errorf("Object contains forbidden prototype property") //nolint:staticcheck // matches TS SDK's exact error text
				}
			}
		}
		for _, nested := range v {
			*fields = *fields + 1
			if *fields > maxFields {
				return fmt.Errorf("JSON field count exceeds maximum %d", maxFields)
			}
			if err := rejectUnsafeJSONWalk(nested, depth+1, maxDepth, maxFields, fields, checkPrototype, memo); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, nested := range v {
			if err := rejectUnsafeJSONWalk(nested, depth+1, maxDepth, maxFields, fields, checkPrototype, memo); err != nil {
				return err
			}
		}
	}
	return nil
}

// drainBody discards the rest of a response body we do not use, so the
// connection can be reused. TS never reads such a body; reading is capped so
// a server that streams forever cannot hold the caller.
func drainBody(r io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r, mcpMaxErrorBodyBytes))
}

// inboundLogText is the text of an inbound server message for EnableLogging:
// at most mcpMaxErrorBodyBytes, then a note of what was left out.
func inboundLogText(b []byte) string {
	if len(b) <= mcpMaxErrorBodyBytes {
		return string(b)
	}
	cut := mcpMaxErrorBodyBytes
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut-- // not inside a character
	}
	return string(b[:cut]) + fmt.Sprintf("... [truncated: %d bytes omitted]", len(b)-cut)
}
