package ai

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/realtime/realtime-live-websocket.test.ts :: Live over an application WebSocket relay > surfaces malformed incoming JSON and bounds outbound media backpressure
// Only the malformed-JSON half is server side: RealtimeEventChannel.receive
// rejects with "Invalid JSON in realtime server message" (cause: the parse
// error) instead of skipping the frame.
func TestRealtimeSessionReadReportsMalformedJSON(t *testing.T) {
	t.Parallel()
	conn := &mockRealtimeConn{incoming: [][]byte{[]byte(`{invalid`), []byte(`{"type":"server-event"}`)}}
	session, err := ConnectRealtime(context.Background(), mockRealtimeModel{}, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
	if err != nil {
		t.Fatalf("ConnectRealtime: %v", err)
	}
	defer func() { _ = session.Close() }()
	events, err := session.Read(context.Background())
	if err == nil {
		t.Fatalf("Read = %+v, want the Invalid JSON error", events)
	}
	if !strings.Contains(err.Error(), "Invalid JSON in realtime server message") {
		t.Fatalf("Read error = %q, want it to contain %q", err, "Invalid JSON in realtime server message")
	}
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("Read error %v does not carry the parse error as its cause", err)
	}
}

// secretRealtimeModel mints the configured client secret.
type secretRealtimeModel struct {
	mockRealtimeModel
	secret provider.ClientSecretResult
}

func (m secretRealtimeModel) DoCreateClientSecret(context.Context, provider.ClientSecretOptions) (provider.ClientSecretResult, error) {
	return m.secret, nil
}

type countingRealtimeDialer struct {
	mu    sync.Mutex
	dials int
	conn  RealtimeWebSocketConn
}

func (d *countingRealtimeDialer) Dial(context.Context, provider.WebSocketConfig) (RealtimeWebSocketConn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dials++
	return d.conn, nil
}

// TS: packages/ai/src/realtime/realtime-client-runtime.test.ts :: client-delegation runtime correctness > rejects malformed token setup %# without falling back to relay
// Server side, the setup is the caller's ClientSecret or the one the model
// mints; a malformed one is rejected with the TS validateRealtimeSetup text,
// without the token in the message and before anything is dialed.
func TestConnectRealtimeRejectsMalformedClientSecretBeforeDialing(t *testing.T) {
	t.Parallel()
	neg, zero, maxSafe, overSafe := int64(-1), int64(0), int64(1<<53-1), int64(1<<53)
	const want = "Invalid realtime setup: expected a nonempty token, a ws(s) URL, and valid optional expiresAt/tools"
	bad := []provider.ClientSecretResult{
		{},
		{URL: "wss://provider.test"},
		{Token: "", URL: "wss://provider.test"},
		{Token: "  ", URL: "wss://provider.test"},
		{Token: "secret"},
		{Token: "secret", URL: "https://provider.test"},
		{Token: "secret", URL: "/relative"},
		{Token: "secret", URL: "wss://"},
		{Token: "secret", URL: "::not a url"},
		{Token: "secret", URL: "wss://provider.test", ExpiresAt: &neg},
		{Token: "secret", URL: "wss://provider.test", ExpiresAt: &zero},
		{Token: "secret", URL: "wss://provider.test", ExpiresAt: &overSafe},
	}
	for i, secret := range bad {
		for _, minted := range []bool{false, true} {
			secret := secret
			dialer := &countingRealtimeDialer{conn: &mockRealtimeConn{}}
			opts := RealtimeSessionOptions{Dialer: dialer}
			var model provider.Experimental_RealtimeModelV4 = secretRealtimeModel{secret: secret}
			if !minted {
				opts.ClientSecret = &secret
				model = mockRealtimeModel{}
			}
			session, err := ConnectRealtime(context.Background(), model, opts)
			if err == nil {
				_ = session.Close()
				t.Fatalf("case %d minted=%v: ConnectRealtime accepted %+v", i, minted, secret)
			}
			if err.Error() != want {
				t.Fatalf("case %d minted=%v: error %q, want %q", i, minted, err, want)
			}
			if dialer.dials != 0 {
				t.Fatalf("case %d minted=%v: dialed %d times", i, minted, dialer.dials)
			}
		}
	}
	// Valid setups still connect (ws and wss, with an expiration).
	for _, secret := range []provider.ClientSecretResult{
		{Token: "secret", URL: "ws://provider.test"},
		{Token: "secret", URL: "wss://provider.test/live?x=1", ExpiresAt: &maxSafe},
	} {
		secret := secret
		dialer := &countingRealtimeDialer{conn: &mockRealtimeConn{}}
		session, err := ConnectRealtime(context.Background(), mockRealtimeModel{}, RealtimeSessionOptions{Dialer: dialer, ClientSecret: &secret})
		if err != nil {
			t.Fatalf("valid secret %+v rejected: %v", secret, err)
		}
		_ = session.Close()
		if dialer.dials != 1 {
			t.Fatalf("valid secret %+v: dials = %d", secret, dialer.dials)
		}
	}
}

// orderRealtimeModel blocks the serialization of the event typed "first"
// until release is closed.
type orderRealtimeModel struct {
	mockRealtimeModel
	firstReached chan struct{}
	release      chan struct{}
}

func (m orderRealtimeModel) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	if event.Type == "first" {
		close(m.firstReached)
		<-m.release
	}
	return json.Marshal(map[string]string{"type": event.Type})
}

// sendSecondForOrderTest is a named frame, so the test can find this
// goroutine in a stack dump.
func sendSecondForOrderTest(session *RealtimeSession, done chan<- error) {
	done <- session.Send(context.Background(), provider.RealtimeClientEvent{Type: "second"})
}

// secondSendWaitsForLock reports whether the goroutine of sendSecondForOrderTest is
// waiting for the session lock.
func secondSendWaitsForLock() bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "sendSecondForOrderTest") && strings.Contains(g, "sync.(*Mutex).Lock") {
			return true
		}
	}
	return false
}

// TS: packages/ai/src/realtime/realtime-event-channel.test.ts :: RealtimeEventChannel > serializes outgoing asynchronous codecs without reordering commands
// Send serializes and writes under one lock: a Send that starts while an
// earlier one is still serializing waits, so frames reach the wire in call
// order.
func TestRealtimeSessionConcurrentSendsKeepCallOrder(t *testing.T) {
	t.Parallel()
	conn := &mockRealtimeConn{}
	model := orderRealtimeModel{firstReached: make(chan struct{}), release: make(chan struct{})}
	session, err := ConnectRealtime(context.Background(), model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
	if err != nil {
		t.Fatalf("ConnectRealtime: %v", err)
	}
	defer func() { _ = session.Close() }()
	watchdog := time.After(10 * time.Second)
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- session.Send(context.Background(), provider.RealtimeClientEvent{Type: "first"})
	}()
	select {
	case <-model.firstReached:
	case <-watchdog:
		t.Fatal("first Send never reached the serializer")
	}
	secondDone := make(chan error, 1)
	go sendSecondForOrderTest(session, secondDone)
	// Wait until the second Send has either finished (the old behaviour:
	// it overtook the first) or is waiting for the lock.
	secondFinished := false
	for !secondFinished && !secondSendWaitsForLock() {
		select {
		case err := <-secondDone:
			if err != nil {
				t.Fatalf("second Send: %v", err)
			}
			secondFinished = true
		case <-watchdog:
			t.Fatal("second Send neither finished nor waited for the lock")
		default:
			runtime.Gosched()
		}
	}
	close(model.release)
	for _, ch := range []chan error{firstDone, secondDone} {
		if secondFinished && ch == secondDone {
			continue
		}
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
		case <-watchdog:
			t.Fatal("Send did not return")
		}
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	got := make([]string, 0, len(conn.sent))
	for _, frame := range conn.sent {
		got = append(got, string(frame))
	}
	if strings.Join(got, ",") != `{"type":"first"},{"type":"second"}` {
		t.Fatalf("wire order = %v, want first then second", got)
	}
}
