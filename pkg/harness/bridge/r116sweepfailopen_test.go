package bridge

import (
	"fmt"
	"strings"
	"testing"
)

// Round 116 sweep: the Go side of the bridge protocol must refuse, not coerce,
// an unknown frame type or a security-relevant field that is not exactly the
// declared type (a flag such as providerExecuted / isError / approved given as
// "false", 0, null, "yes" is never read as a bool).
func TestR116sweepfailopenBridgeFramesRefuseUnknownValues(t *testing.T) {
	frames := map[string]string{
		"tool-call":     `{"type":"tool-call","toolCallId":"c","toolName":"t","input":"{}"%s}`,
		"tool-result":   `{"type":"tool-result","toolCallId":"c","toolName":"t","result":{}%s}`,
		"tool-approval": `{"type":"tool-approval-request","approvalId":"a","toolCallId":"c"%s}`,
	}
	// the flags each frame declares (a key the part does not declare is
	// ignored, like zod strips it, and is never read)
	fieldsOf := map[string][]string{
		"tool-call":     {"providerExecuted", "dynamic"},
		"tool-result":   {"dynamic", "isError", "preliminary"},
		"tool-approval": nil,
	}
	values := []string{`"true"`, `"false"`, `0`, `1`, `null`, `"yes"`, `[]`, `{}`}
	for typ, tpl := range frames {
		if _, _, err := DecodeOutbound([]byte(fmt.Sprintf(tpl, ""))); err != nil {
			t.Logf("%s baseline frame not accepted (%v): skipped", typ, err)
			continue
		}
		for _, f := range fieldsOf[typ] {
			for _, v := range values {
				frame := fmt.Sprintf(tpl, fmt.Sprintf(`,%q:%s`, f, v))
				if msg, _, err := DecodeOutbound([]byte(frame)); err == nil {
					t.Errorf("%s with %s=%s decoded as %T", typ, f, v, msg)
				}
			}
		}
	}
	for _, typ := range []string{"tool-approval-response", "Tool-Result", "TOOL-CALL", " tool-call", "permission-granted", "approve", ""} {
		frame := fmt.Sprintf(`{"type":%q,"approvalId":"a","approved":true}`, typ)
		if msg, _, err := DecodeOutbound([]byte(frame)); err == nil {
			t.Errorf("type %q decoded as %T", typ, msg)
		} else if strings.Contains(err.Error(), "panic") {
			t.Errorf("type %q: %v", typ, err)
		}
	}
	// host -> bridge: approval response needs a real boolean
	for _, v := range []string{`"true"`, `"false"`, `0`, `1`, `null`, `"yes"`} {
		if cmd, err := DecodeInbound([]byte(fmt.Sprintf(`{"type":"tool-approval-response","approvalId":"a","approved":%s}`, v))); err == nil {
			t.Errorf("approved=%s decoded as %+v", v, cmd)
		}
	}
	if _, err := DecodeInbound([]byte(`{"type":"tool-approval-response","approvalId":"a"}`)); err == nil {
		t.Error("approval response without `approved` decoded")
	}
}
