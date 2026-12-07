package alibaba

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The stream request's error body is read with the shared 2 GiB limit (TS
// failed-response handler): a declared Content-Length over it is not read.
// The shared client's DoStream already returns every non-2xx status after a
// bounded read, so the provider's own status check (now bounded too) is a
// fallback this test cannot reach; it pins the bounded path end to end.
func TestR101integStreamErrorBodyIsBounded(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
			return
		}
		// A raw response: net/http servers do not send a body shorter than
		// the declared length.
		_, _ = conn.Write([]byte("HTTP/1.1 400 Bad Request\r\nContent-Type: application/json\r\nContent-Length: 3221225472\r\n\r\n" +
			`{"error":{"message":"unread-error-body"}}`))
	}()
	m, err := New(Config{APIKey: "k", BaseURL: "http://" + ln.Addr().String()}).LanguageModel("qwen-plus")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "x"}})
	if err == nil {
		t.Fatal("DoStream succeeded, want the status error")
	}
	if strings.Contains(err.Error(), "unread-error-body") {
		t.Fatalf("err = %v: the over-limit error body was read", err)
	}
}
