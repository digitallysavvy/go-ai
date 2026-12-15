package tsrec

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Helpers shared by the adapter tables (adapters only translate
// representation: they never look at an expected value or a case key).

// into converts a decoded recorded argument into a Go value through JSON.
func into(arg interface{}, dst interface{}) error {
	b, err := json.Marshal(jsonable(arg))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// arg returns the i-th argument or Undefined when absent.
func arg(args []interface{}, i int) interface{} {
	if i < len(args) {
		return args[i]
	}
	return Undefined{}
}

// jsRegexSource turns a recorded RegExp into a Go regexp source: the flags
// i, s and m map to their inline forms; g, u, y and d do not change a match
// result of the recorded calls.
func jsRegexSource(r RegexVal) string {
	var fl strings.Builder
	for _, c := range r.Flags {
		switch c {
		case 'i', 's', 'm':
			fl.WriteRune(c)
		}
	}
	if fl.Len() > 0 {
		return "(?" + fl.String() + ")" + r.Source
	}
	return r.Source
}

func argErr(fn string, a interface{}) error { return fmt.Errorf("%s: unexpected argument %T", fn, a) }

func untranslatable(f string, a ...interface{}) error {
	return &Untranslatable{Why: fmt.Sprintf(f, a...)}
}

// onlyKeys reports an Untranslatable error when the options object holds a
// key (set to something other than undefined) outside allowed.
func onlyKeys(o map[string]interface{}, allowed ...string) error {
	for k, v := range o {
		if _, u := v.(Undefined); u {
			continue
		}
		ok := false
		for _, a := range allowed {
			if k == a {
				ok = true
			}
		}
		if !ok {
			return untranslatable("option %q has no Go representation here", k)
		}
	}
	return nil
}

// goModelMessagesToTS renders Go model messages (types.Message) in the TS
// ModelMessage JSON shape. Naming only: a system message's content is a
// string (not a list of text parts) and a file part's payload is `data`
// (not `fileData`); the Go-only tool_calls mirror is dropped.
func goModelMessagesToTS(v interface{}) interface{} {
	j := FromGo(v)
	l, ok := j.([]interface{})
	if !ok {
		return j
	}
	for _, m := range l {
		mm, ok := m.(map[string]interface{})
		if !ok {
			continue
		}
		// Go mirrors an assistant's tool calls to Message.ToolCalls for
		// providers that read them there; TS has no such field.
		delete(mm, "tool_calls")
		if mm["role"] == "system" {
			if parts, ok := mm["content"].([]interface{}); ok {
				txt, allText := "", true
				for _, p := range parts {
					pm, _ := p.(map[string]interface{})
					if pm["type"] != "text" {
						allText = false
						break
					}
					s, _ := pm["text"].(string)
					txt += s
				}
				if allText {
					mm["content"] = txt
				}
			}
		}
		renameFileData(mm["content"])
	}
	return j
}

func renameFileData(v interface{}) {
	switch x := v.(type) {
	case []interface{}:
		for _, e := range x {
			renameFileData(e)
		}
	case map[string]interface{}:
		if x["type"] == "file" || x["type"] == "reasoning-file" {
			if fd, ok := x["fileData"]; ok {
				x["data"] = fd
				delete(x, "fileData")
			}
			// TS holds the url of a url-typed file payload as a URL object.
			if d, ok := x["data"].(map[string]interface{}); ok && d["type"] == "url" {
				if u, ok := d["url"].(string); ok {
					d["url"] = URLVal(u)
				}
			}
		}
		for _, e := range x {
			renameFileData(e)
		}
	}
}

// tsErr renders a Go error as the TS error value (class name and message).
// Naming only: the Go error types map one to one to the TS classes named in
// their documentation. An error of an unmapped type keeps the name "Error".
func tsErr(err error) interface{} {
	if err == nil {
		return nil
	}
	name := "Error"
	var (
		ve  *providererrors.ValidationError
		ia  *providererrors.InvalidArgumentError
		ip  *providererrors.InvalidPromptError
		ita *ai.InvalidToolApprovalError
		tnf *ai.ToolCallNotFoundForApprovalError
	)
	switch {
	case errors.As(err, &ve):
		name = "AI_TypeValidationError"
	case errors.As(err, &ia):
		name = "AI_InvalidArgumentError"
	case errors.As(err, &ip):
		name = "AI_InvalidPromptError"
	case errors.As(err, &ita):
		name = "AI_InvalidToolApprovalError"
	case errors.As(err, &tnf):
		name = "AI_ToolCallNotFoundForApprovalError"
	}
	return &ErrVal{Name: name, Message: err.Error(), Fields: map[string]interface{}{}}
}

// tsNamedErr keeps a Go error as the thrown error but names its TS class (for
// the toThrow family, which reads the message).
func tsNamedErr(err error) error {
	if e, ok := tsErr(err).(*ErrVal); ok {
		return tsErrPayload{name: e.Name, msg: e.Message}
	}
	return err
}
