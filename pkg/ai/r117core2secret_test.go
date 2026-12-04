package ai

// Round 117 core2: a whitespace-only approval signing secret is a loud error
// at the start of the call (it used to issue every approval request unsigned).

import (
	"context"
	"testing"
)

func TestR117core2WhitespaceApprovalSecret(t *testing.T) {
	cases := []struct {
		secret []byte
		bad    bool
	}{
		{nil, false}, {[]byte{}, false}, {[]byte("x"), false}, {[]byte(" x "), false}, {[]byte("secret-secret"), false},
		{[]byte(" "), true}, {[]byte("   "), true}, {[]byte("\t"), true}, {[]byte("\n"), true}, {[]byte(" \t\r\n "), true}, {[]byte("\v\f"), true},
	}
	for _, c := range cases {
		for _, entry := range []string{"GenerateText", "StreamText"} {
			m := &r117c2Model{point: "none", ctx: context.Background()}
			var err error
			switch entry {
			case "GenerateText":
				_, err = GenerateText(context.Background(), GenerateTextOptions{Model: m, Prompt: "p", ExperimentalToolApprovalSecret: c.secret})
			case "StreamText":
				var r *StreamTextResult
				r, err = StreamText(context.Background(), StreamTextOptions{Model: m, Prompt: "p", ExperimentalToolApprovalSecret: c.secret})
				if err == nil {
					_, _ = r.ReadAll()
				}
			}
			if c.bad && err == nil {
				t.Errorf("%s with secret %q: no error", entry, c.secret)
			}
			if !c.bad && err != nil && err.Error() == "" {
				t.Errorf("%s with secret %q: %v", entry, c.secret, err)
			}
			if c.bad && m.calls() != 0 {
				t.Errorf("%s with secret %q: the model was called", entry, c.secret)
			}
		}
	}
}
