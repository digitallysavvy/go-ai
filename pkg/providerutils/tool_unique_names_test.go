package providerutils

import (
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestValidateUniqueToolNamesRule(t *testing.T) {
	typed := func(name string) types.Tool { return types.Tool{Name: name, Type: types.ToolTypeProviderDefined} }
	fn := func(name string) types.Tool { return types.Tool{Name: name, Type: types.ToolTypeFunction} }
	dyn := func(name string) types.Tool { return types.Tool{Name: name, Type: types.ToolTypeDynamic} }
	plain := func(name string) types.Tool { return types.Tool{Name: name} }
	for _, c := range []struct {
		name  string
		tools []types.Tool
		bad   bool
	}{
		{"no tools", nil, false},
		{"distinct", []types.Tool{fn("a"), typed("b")}, false},
		{"two typed share a name", []types.Tool{typed("openai.mcp"), typed("openai.mcp")}, false},
		{"three typed share a name", []types.Tool{typed("x"), typed("x"), typed("x")}, false},
		{"function twice", []types.Tool{fn("a"), fn("a")}, true},
		{"empty type twice", []types.Tool{plain("a"), plain("a")}, true},
		{"function and typed", []types.Tool{fn("a"), typed("a")}, true},
		{"typed and function", []types.Tool{typed("a"), fn("a")}, true},
		{"dynamic and typed", []types.Tool{typed("a"), dyn("a")}, true},
		{"typed pair then function", []types.Tool{typed("a"), typed("a"), fn("a")}, true},
		{"case sensitive", []types.Tool{fn("Bash"), typed("bash")}, false},
		{"empty names skipped", []types.Tool{fn(""), fn("")}, false},
	} {
		err := ValidateUniqueToolNames(c.tools)
		if (err != nil) != c.bad {
			t.Errorf("%s: err = %v, want error: %v", c.name, err, c.bad)
			continue
		}
		if err != nil {
			if !strings.Contains(err.Error(), "tool names must be unique") {
				t.Errorf("%s: text = %q", c.name, err)
			}
			if !providererrors.IsInvalidArgumentError(err) {
				t.Errorf("%s: %T is not an InvalidArgumentError", c.name, err)
			}
		}
	}
}
