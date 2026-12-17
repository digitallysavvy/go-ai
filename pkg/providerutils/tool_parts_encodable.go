package providerutils

import (
	"fmt"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// CheckToolPartsEncodable fails a prompt whose tool-call arguments or
// tool-result output cannot be encoded as JSON (a func or channel member, a
// reference cycle, a MarshalJSON that returns an error or panics). The
// provider converters stringify those values for the model; one that drops the
// encoding error would send an empty string in place of the caller's value, so
// every language model calls this (through CheckResponseFormatSchema) before
// it builds a request, and the shared converters call it themselves. The
// error is a *errors.ArgumentError naming the message index, the tool call id
// and which part failed.
//
// A NaN or Infinity is not an error: JSON.stringify writes null for both and
// so does jsonstr.Marshal. A tool call whose Input text is given is sent from
// that text, so its Arguments are not read. Text and error-text outputs that
// are strings, and execution-denied outputs, are never encoded.
func CheckToolPartsEncodable(messages []types.Message) error {
	return checkToolPartsEncodable(messages, false)
}

// CheckToolPartsEncodableWithBigIntAndCycles is CheckToolPartsEncodable for
// the converters that encode tool values with StringifyWithBigIntAndCycles
// (TS: the OpenAI chat and OpenAI-compatible chat converters): a reference
// cycle and a big integer in tool-call arguments and in json, error-json and
// content outputs are encoded ("[Circular]", the decimal string), not
// errors. Everything else that cannot be encoded still fails, and a text
// output is checked as before.
func CheckToolPartsEncodableWithBigIntAndCycles(messages []types.Message) error {
	return checkToolPartsEncodable(messages, true)
}

func checkToolPartsEncodable(messages []types.Message, bigIntCycles bool) error {
	if err := CheckMessageOptionsEncodable(messages); err != nil {
		return err
	}
	for i, msg := range messages {
		for _, tc := range msg.ToolCalls {
			if err := checkToolCallArguments(i, tc.ID, tc.ToolName, tc.RawArguments, tc.Arguments, bigIntCycles); err != nil {
				return err
			}
		}
		for _, part := range msg.Content {
			switch p := part.(type) {
			case types.ToolCallContent:
				if err := checkToolCallArguments(i, p.ToolCallID, p.ToolName, p.Input, p.Arguments, bigIntCycles); err != nil {
					return err
				}
			case *types.ToolCallContent:
				if p != nil {
					if err := checkToolCallArguments(i, p.ToolCallID, p.ToolName, p.Input, p.Arguments, bigIntCycles); err != nil {
						return err
					}
				}
			case types.ToolResultContent:
				if err := checkToolResult(i, p, bigIntCycles); err != nil {
					return err
				}
			case *types.ToolResultContent:
				if p != nil {
					if err := checkToolResult(i, *p, bigIntCycles); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// encodeToolValue encodes v as the converter will: jsonstr.Marshal, or
// StringifyWithBigIntAndCycles for the converters that use it.
func encodeToolValue(v interface{}, bigIntCycles bool) error {
	if bigIntCycles {
		_, err := StringifyWithBigIntAndCycles(v)
		return err
	}
	_, err := jsonstr.Marshal(v)
	return err
}

func checkToolCallArguments(msgIndex int, id, name, raw string, args map[string]interface{}, bigIntCycles bool) error {
	if raw != "" || len(args) == 0 {
		return nil
	}
	if err := encodeToolValue(args, bigIntCycles); err != nil {
		return unencodableToolPart(msgIndex, "tool call", id, name, "arguments", err)
	}
	return nil
}

// toolResultEncodedValue returns the value a converter encodes for a tool
// result and the name of the part, or nil when the result is not encoded. It
// follows the output resolution of the converters (prompt.resolveToolOutput):
// an output wins over the legacy Result / Error fields; a Result that is
// itself a tool output is unwrapped.
func toolResultEncodedValue(p types.ToolResultContent) (value interface{}, what string) {
	if p.Output == nil {
		if p.Error != "" {
			return nil, ""
		}
		switch v := p.Result.(type) {
		case string:
			return nil, ""
		case types.ToolResultOutput:
			return toolResultEncodedValue(types.ToolResultContent{Output: &v})
		case *types.ToolResultOutput:
			if v != nil {
				return toolResultEncodedValue(types.ToolResultContent{Output: v})
			}
		}
		return p.Result, "result (json)"
	}
	o := p.Output
	switch o.Type {
	case types.ToolResultOutputText:
		if _, isString := o.Value.(string); isString {
			return nil, ""
		}
		return o.Value, "output value (text)"
	case types.ToolResultOutputError:
		if _, isString := o.Value.(string); isString {
			return nil, ""
		}
		return o.Value, "output value (error-json)"
	case types.ToolResultOutputContent:
		if o.Value != nil {
			return o.Value, "output value (content)"
		}
		return o.Content, "output content (content)"
	case types.ToolResultOutputExecutionDenied:
		return nil, ""
	}
	return o.Value, "output value (json)"
}

func checkToolResult(msgIndex int, p types.ToolResultContent, bigIntCycles bool) error {
	value, what := toolResultEncodedValue(p)
	if value == nil {
		return nil
	}
	// A text output is a string in TS; a Go value there is encoded as before.
	if err := encodeToolValue(value, bigIntCycles && what != "output value (text)"); err != nil {
		return unencodableToolPart(msgIndex, "tool result", p.ToolCallID, p.ToolName, what, err)
	}
	return nil
}

func unencodableToolPart(msgIndex int, kind, id, name, what string, err error) error {
	return providererrors.NewArgumentError("messages",
		fmt.Sprintf("messages[%d]: the %s %s of tool call %q (tool %q) cannot be encoded as JSON, so it cannot be sent to the model: %s", msgIndex, kind, what, id, name, err.Error()), err)
}
