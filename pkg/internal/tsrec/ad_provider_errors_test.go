package tsrec

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// stringErr stands for a TS string thrown as an error (the Go hook
// ToolErrorText, response_message.go:300).
type stringErr string

func (s stringErr) Error() string         { return string(s) }
func (s stringErr) ToolErrorText() string { return string(s) }

// namedErr stands for a TS Error subclass: name and message.
type namedErr struct{ name, msg string }

func (e namedErr) Error() string     { return e.msg }
func (e namedErr) ErrorName() string { return e.name }

func init() {
	addFile("provider", "src/errors/get-error-message.test.ts", PureSpec{Adapters: map[string]PureFn{
		"getErrorMessage": func(args []interface{}) (interface{}, error) {
			switch v := arg(args, 0).(type) {
			case nil, Undefined:
				return providerutils.ToolErrorText(nil), nil
			case string:
				return providerutils.ToolErrorText(stringErr(v)), nil
			case *ErrVal:
				if len(v.Fields) > 0 {
					return nil, untranslatable("error with extra fields (custom toString): no Go form")
				}
				return providerutils.ToolErrorText(namedErr{v.Name, v.Message}), nil
			}
			return nil, untranslatable("a non-error value is JSON-stringified in TS; ToolErrorText takes an error")
		},
	}})
}
