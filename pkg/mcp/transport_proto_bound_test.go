package mcp

import (
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// A message with a forbidden prototype key is reported with the TS text
// (`JSON parsing failed: Text: <message>.`), but a server must not be able to
// make the SDK build a multi-megabyte error from one line: the echoed message is
// bounded by mcpMaxErrorBodyBytes, the package's bound for untrusted text kept
// in an error. (TS echoes everything; known difference.)
const protoBoundMessageHead = `{"jsonrpc":"2.0","id":1,"result":{"__proto__":{"x":1},"pad":"`

func protoBoundMessage() string {
	return protoBoundMessageHead + strings.Repeat("A", 2*mcpMaxErrorBodyBytes) + `"}}`
}

// checkBoundedProtoError fails unless err is (or wraps) the forbidden-prototype
// parse error with its echoed text cut to the bound.
func checkBoundedProtoError(t *testing.T, err error) {
	t.Helper()
	var parseErr *jsonexact.JSONParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("err = %T %.120v, want it to wrap *jsonexact.JSONParseError", err, err)
	}
	if !errors.Is(parseErr, jsonexact.ErrForbiddenPrototype) {
		t.Fatalf("cause = %v, want the forbidden prototype error", parseErr.Cause)
	}
	if len(parseErr.Text) != mcpMaxErrorBodyBytes || !strings.HasPrefix(parseErr.Text, protoBoundMessageHead) {
		t.Fatalf("echoed text is %d bytes, want the first %d bytes of the message", len(parseErr.Text), mcpMaxErrorBodyBytes)
	}
	if n := len(parseErr.Error()); n > mcpMaxErrorBodyBytes+256 {
		t.Fatalf("error text is %d bytes", n)
	}
	if !strings.HasSuffix(parseErr.Error(), ".\nError message: SyntaxError: Object contains forbidden prototype property") {
		t.Fatalf("error text ends %q", parseErr.Error()[len(parseErr.Error())-90:])
	}
}

func TestForbiddenPrototypeParseErrorIsBounded(t *testing.T) {
	_, err := parseMCPMessage([]byte(protoBoundMessage()))
	checkBoundedProtoError(t, err)
}

// A message that fits the bound keeps the whole text, byte for byte.
func TestForbiddenPrototypeParseErrorBelowBoundIsWhole(t *testing.T) {
	msg := protoBoundMessageHead + strings.Repeat("A", 1000) + `"}}`
	_, err := parseMCPMessage([]byte(msg))
	var parseErr *jsonexact.JSONParseError
	if !errors.As(err, &parseErr) || parseErr.Text != msg {
		t.Fatalf("err = %v, want the whole message echoed", err)
	}
}

func TestStdioForbiddenPrototypeParseErrorIsBounded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	errs := newTSErrors()
	tr := NewStdioTransport(StdioTransportConfig{
		Command: "sh",
		Args:    []string{"-c", `printf '%s' '` + protoBoundMessageHead + `'; head -c 2097152 /dev/zero | tr '\0' A; printf '"}}\n'; printf '{"jsonrpc":"2.0","id":2,"result":{}}\n'`},
		OnError: errs.report,
	})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	if got, err := tr.Receive(t.Context()); err != nil || got.ID == nil {
		t.Fatalf("Receive = %#v, %v", got, err)
	}
	checkBoundedProtoError(t, <-errs.ch)
}

func TestSSEForbiddenPrototypeParseErrorIsBounded(t *testing.T) {
	errs := newTSErrors()
	_, _, w := tsSSEConnect(t, SSETransportConfig{OnError: errs.report})
	go func() { _, _ = io.WriteString(w, "event: message\ndata: "+protoBoundMessage()+"\n\n") }()
	checkBoundedProtoError(t, <-errs.ch)
}

func TestHTTPForbiddenPrototypeParseErrorIsBounded(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close() //nolint:errcheck
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method == http.MethodGet {
			return tsResp(405, "", ""), nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}, nil
	}}
	errs := newTSErrors()
	tr := tsLegacyTransport(f, func(c *HTTPTransportConfig) { c.OnError = errs.report })
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest(2, "initialize", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.WriteString(pw, "event: message\ndata: "+protoBoundMessage()+"\n\n") }()
	checkBoundedProtoError(t, <-errs.ch)
}
