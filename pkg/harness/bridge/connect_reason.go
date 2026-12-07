package bridge

import (
	"context"
	"crypto/ed25519"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// ConnectReason says why a Channel is connecting. Mirrors TS
// `SandboxChannelConnectOptions.reason`.
type ConnectReason string

const (
	// ConnectReasonOpen is the initial Channel.Open call.
	ConnectReasonOpen ConnectReason = "open"
	// ConnectReasonReconnect is an attempt to recover from a transient
	// disconnect. The channel retries those itself.
	ConnectReasonReconnect ConnectReason = "reconnect"
)

type connectReasonKey struct{}

// WithConnectReason returns ctx tagged with the reason a ConnectFunc is
// called. Channel tags every connect context; the ConnectFunc signature stays
// unchanged so existing callers keep compiling.
func WithConnectReason(ctx context.Context, reason ConnectReason) context.Context {
	return context.WithValue(ctx, connectReasonKey{}, reason)
}

// ConnectReasonFromContext returns the reason a ConnectFunc was called, or
// ConnectReasonOpen for a context a Channel did not tag.
func ConnectReasonFromContext(ctx context.Context) ConnectReason {
	if reason, ok := ctx.Value(connectReasonKey{}).(ConnectReason); ok {
		return reason
	}
	return ConnectReasonOpen
}

// BridgeConnectOptions configures NewBridgeConnectFunc.
type BridgeConnectOptions struct {
	// Name labels error messages. Default "bridge".
	Name string
	// OpenRetryTimeout is the retry budget for the channel's initial open
	// (ConnectReasonOpen). Zero makes a single attempt. Reconnects always make
	// a single attempt, because the channel retries them itself.
	OpenRetryTimeout time.Duration
	// StartContext additionally cancels the channel's initial open, e.g. the
	// context of the harness start call. It is not applied to reconnects.
	StartContext context.Context
	// OnHello is called with the `bridge-hello` frame after every successful
	// connect.
	OnHello func(*Hello)
	// WriteTimeout bounds each write (default DefaultWriteTimeout).
	WriteTimeout time.Duration
	// AuthPrivateKey is the host-only BridgeAuthKeyPair.PrivateKey (TS
	// createBridgeWebSocketConnect privateKey). It answers the bridge's
	// authentication challenge on every connect and reconnect. It is parsed
	// once: an invalid key makes every connect fail with that error before
	// dialing. Empty keeps the legacy token flow, which current bridges
	// reject.
	AuthPrivateKey string
}

const (
	bridgeOpenTimeout  = 10 * time.Second
	bridgeHelloTimeout = 5 * time.Second
)

// NewBridgeConnectFunc is the shared connect function for bridge-backed
// adapters. Mirrors TS `createBridgeWebSocketConnect`.
//
// A connection only counts as established once the socket is open, the host
// answered the bridge's authentication challenge (AuthPrivateKey), and the
// bridge has sent `bridge-hello`. Some sandbox runtimes complete the host-side
// upgrade before the connection reaches the bridge process, and frames sent in
// that gap are dropped. The host therefore sends nothing until the bridge sends
// its challenge. The bridge sends `bridge-hello` once the proof is verified,
// and nothing else until the host sends `start` or `resume`, so no frame is
// lost between the handshake and the channel wiring the socket.
//
// A connection the bridge closes with code 1008 (rejected proof) fails at once
// with *UnauthorizedError, and one whose bridge sends no valid challenge with
// *AuthenticationError, instead of being retried. x/net/websocket does not expose
// close codes, so Dial reads the code off the raw connection (websocket.CloseInfo).
func NewBridgeConnectFunc(endpoint harness.PortEndpoint, opts BridgeConnectOptions) ConnectFunc {
	name := opts.Name
	if name == "" {
		name = "bridge"
	}
	var authKey ed25519.PrivateKey
	if opts.AuthPrivateKey != "" {
		key, err := ParseBridgeAuthPrivateKey(opts.AuthPrivateKey)
		if err != nil {
			return func(context.Context) (Conn, error) { return nil, err }
		}
		authKey = key
	}
	return func(ctx context.Context) (Conn, error) {
		initial := ConnectReasonFromContext(ctx) == ConnectReasonOpen
		if initial && opts.StartContext != nil {
			var cancel context.CancelCauseFunc
			ctx, cancel = context.WithCancelCause(ctx)
			defer cancel(nil)
			// The abort reason is the caller's context cause: abortError walks it with
			// errors.Is, which runs the cause's own Is / Unwrap methods (caller code) on
			// the AfterFunc goroutine. The hook starts a rooted goroutine for it; a
			// fault there still aborts the connect, with the default reason.
			stop := context.AfterFunc(opts.StartContext, func() {
				guard.Go("the StartContext abort reason", func() { cancel(abortError(opts.StartContext)) }, func(f *guard.Fault) {
					if f != nil {
						cancel(errConnectionAborted)
					}
				})
			})
			defer stop()
		}
		if initial && opts.OpenRetryTimeout > 0 {
			return openBridgeWebSocket(ctx, endpoint, OpenOptions{
				Name: name, Timeout: opts.OpenRetryTimeout, OnHello: opts.OnHello, WriteTimeout: opts.WriteTimeout,
			}, name, authKey)
		}
		return dial(ctx, endpoint, DialOptions{
			Name: name, OpenTimeout: bridgeOpenTimeout, WaitForHello: true, HelloTimeout: bridgeHelloTimeout,
			OnHello: opts.OnHello, WriteTimeout: opts.WriteTimeout,
		}, authKey)
	}
}
