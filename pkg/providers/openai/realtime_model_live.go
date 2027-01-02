package openai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// knownLiveModelIDs lists OpenAI Realtime model IDs that route to the Live
// API by default (no explicit api option required). Mirrors the TypeScript
// SDK's openai-realtime-factory.ts knownLiveModelIds.
var knownLiveModelIDs = map[string]bool{"gpt-live-1": true}

// OpenAIRealtimeModelLive implements the experimental OpenAI Live API: a
// continuous session over a server-authenticated WebSocket (as opposed to
// the GA Realtime API's browser-direct, ephemeral-token connection
// implemented by OpenAIRealtimeModel), or over WebRTC. The WebSocket is
// authenticated with the server's own API key via request headers, so
// short-lived client credentials are not supported. For WebRTC the server
// creates the session with DoCreateWebRTCSession from its client's SDP
// offer and hands the SDP answer back; the peer connection and media stay
// with that client (TS doCreateWebRTCSession, getWebRTCConfig).
type OpenAIRealtimeModelLive struct {
	provider *Provider
	modelID  string
}

// NewRealtimeModelLive creates an OpenAI Live realtime model.
func NewRealtimeModelLive(p *Provider, modelID string) *OpenAIRealtimeModelLive {
	return &OpenAIRealtimeModelLive{provider: p, modelID: modelID}
}

func (m *OpenAIRealtimeModelLive) SpecificationVersion() string { return "v4" }
func (m *OpenAIRealtimeModelLive) Provider() string             { return m.provider.Name() + ".live" }
func (m *OpenAIRealtimeModelLive) ModelID() string              { return m.modelID }

// Compile-time checks that *OpenAIRealtimeModelLive still implements the
// capabilities it authenticates and frames its session with. There is no
// compile-time way to assert the *absence* of RealtimeClientSecretCreator /
// RealtimeWebSocketConfigProvider (see the comment below); that half is
// covered at runtime by
// TestOpenAIRealtimeModelLive_DoesNotImplementClientSecretOrWebSocketConfig.
var (
	_ provider.Experimental_RealtimeModelV4          = (*OpenAIRealtimeModelLive)(nil)
	_ provider.RealtimeServerWebSocketConfigProvider = (*OpenAIRealtimeModelLive)(nil)
	_ provider.RealtimeLifecycleProvider             = (*OpenAIRealtimeModelLive)(nil)
	_ provider.RealtimeServerConnectionProvider      = (*OpenAIRealtimeModelLive)(nil)
	_ provider.RealtimeIntentCodec                   = (*OpenAIRealtimeModelLive)(nil)
)

// liveConversationIntent rejects every intent but conversation (TS
// assertConversationIntent, 892af4dab7).
func liveConversationIntent(intent provider.RealtimeSessionIntent) error {
	if intent != "" && intent != provider.RealtimeSessionIntentConversation {
		return errors.New("OpenAI Live session intent '" + string(intent) + "' is not supported.")
	}
	return nil
}

// GetServerConnection is GetServerWebSocketConfig for an intent; Live has
// the conversation endpoint only (TS getServerWebSocketConfig({intent})).
func (m *OpenAIRealtimeModelLive) GetServerConnection(ctx context.Context, opts provider.RealtimeServerConnectionOptions) (provider.WebSocketConfig, error) {
	if err := liveConversationIntent(opts.Intent); err != nil {
		return provider.WebSocketConfig{}, err
	}
	return m.serverWebSocketConfig(func() (map[string]string, error) { return m.provider.client.RequestHeadersCtx(ctx) })
}

// BuildSessionConfigForIntent is BuildSessionConfig for an intent.
func (m *OpenAIRealtimeModelLive) BuildSessionConfigForIntent(config provider.RealtimeSessionConfig, intent provider.RealtimeSessionIntent) (any, error) {
	if err := liveConversationIntent(intent); err != nil {
		return nil, err
	}
	// BuildSessionConfig has no error result: a configuration Live rejects
	// (an unsupported setting, an invalid option) must be reported here, not
	// turned into an empty session (round 116, class "dropped").
	session, err := buildOpenAILiveSessionConfig(config, m.modelID)
	if err != nil {
		return nil, err
	}
	return session, nil
}

// SerializeClientEventForIntent is SerializeClientEvent for an intent.
func (m *OpenAIRealtimeModelLive) SerializeClientEventForIntent(event provider.RealtimeClientEvent, intent provider.RealtimeSessionIntent) (json.RawMessage, error) {
	if err := liveConversationIntent(intent); err != nil {
		return nil, err
	}
	return m.SerializeClientEvent(event)
}

// DoCreateClientSecret and GetWebSocketConfig are intentionally NOT
// implemented: short-lived browser credentials are not supported over the
// server-WebSocket flow. Connect with a server-side API key via
// GetServerWebSocketConfig instead. Mirrors TS OpenAIRealtimeModelLive,
// which implements neither doCreateClientSecret nor getWebSocketConfig
// (both optional in RealtimeModelV4); createOpenAIRealtimeFactory().getToken()
// rejects OpenAIRealtimeModelLive with an explicit instanceof check before
// ever calling doCreateClientSecret (see (*Provider).GetRealtimeToken's
// RealtimeClientSecretCreator type assertion, the Go equivalent). pkg/ai's
// ConnectRealtime prefers GetServerWebSocketConfig when a model implements
// provider.RealtimeServerWebSocketConfigProvider, which this model does, so
// GetWebSocketConfig is never needed for Live connections either.

// GetServerWebSocketConfig builds the server-authenticated Live WebSocket
// connection: the provider's own request headers (Authorization,
// OpenAI-Organization, OpenAI-Project, and any custom headers), and no
// per-connection token/subprotocol. Mirrors TS
// OpenAIRealtimeModelLive.getServerWebSocketConfig().
func (m *OpenAIRealtimeModelLive) GetServerWebSocketConfig() (provider.WebSocketConfig, error) {
	return m.serverWebSocketConfig(m.provider.client.RequestHeaders)
}

func (m *OpenAIRealtimeModelLive) serverWebSocketConfig(requestHeaders func() (map[string]string, error)) (provider.WebSocketConfig, error) {
	base := m.provider.config.BaseURL
	if base == "" {
		// Never the default host: the constructor resolved the base (plain
		// provider) or the gate refused it (wrapper).
		return provider.WebSocketConfig{}, errNoResolvedBaseURL
	}
	// TS new URL(`${baseURL}/live/sessions`) with url.protocol set to ws:
	// for http: and wss: otherwise (the base URL lost one trailing "/" in
	// New).
	u, err := urlnorm.Parse(base + "/live/sessions")
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	if err := providerutils.RequireRealtimeParts(u.Scheme, u.Host); err != nil {
		return provider.WebSocketConfig{}, err
	}
	// The protocol setter: a port equal to the new scheme's default is
	// dropped, and a non-special scheme is left as is.
	if u.Scheme == "http" {
		u.SetProtocol("ws")
	} else {
		u.SetProtocol("wss")
	}

	// TS getServerWebSocketConfig reads config.headers(): a missing API key
	// is a LoadAPIKeyError, not a handshake without credentials.
	headers, err := requestHeaders()
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	return provider.WebSocketConfig{URL: u.String(), Headers: headers}, nil
}

// RealtimeLifecycle reports Live's non-default session framing: the session
// is started explicitly with "session.start" (it does not exist on
// connect) and ended gracefully with "session.close". Mirrors TS
// OpenAIRealtimeModelLive.capabilities.{startup,finalization}.
func (m *OpenAIRealtimeModelLive) RealtimeLifecycle() provider.RealtimeLifecycle {
	return provider.RealtimeLifecycle{StartupEventType: "session-start", FinalizationEventType: "session-close"}
}

// RealtimeConversation reports the continuous conversation kind (TS
// capabilities.conversation).
func (m *OpenAIRealtimeModelLive) RealtimeConversation() string { return "continuous" }

// RealtimeTransports reports the session transports (TS
// capabilities.transports).
func (m *OpenAIRealtimeModelLive) RealtimeTransports() []string {
	return []string{liveTransportWebSocket, liveTransportWebRTC}
}

// RealtimeConnections reports the connection kinds (TS
// capabilities.connections): the server-authenticated WebSocket and a
// WebRTC session created by DoCreateWebRTCSession.
func (m *OpenAIRealtimeModelLive) RealtimeConnections() []string {
	return []string{"server-websocket", "webrtc"}
}

// LiveWebRTCConfig is what a WebRTC client needs besides the SDP answer (TS
// getWebRTCConfig()).
type LiveWebRTCConfig struct {
	// DataChannelLabel is the label of the data channel that carries the
	// Live events ("oai-events").
	DataChannelLabel string
}

// GetWebRTCConfig returns the WebRTC settings of OpenAI Live (TS
// getWebRTCConfig).
func (m *OpenAIRealtimeModelLive) GetWebRTCConfig() LiveWebRTCConfig {
	return LiveWebRTCConfig{DataChannelLabel: "oai-events"}
}

// LiveWebRTCSessionOptions are the arguments of DoCreateWebRTCSession (TS
// {sdp, sessionConfig}; the abort signal is the context).
type LiveWebRTCSessionOptions struct {
	// SDP is the client's SDP offer. It must not be empty.
	SDP string
	// SessionConfig is the startup configuration (the zero value is TS's
	// default {}). Over WebRTC the audio format is negotiated through SDP,
	// so InputAudioFormat and OutputAudioFormat must be unset;
	// providerOptions.openai.client.dataChannel selects the events the
	// client may send and receive.
	SessionConfig provider.RealtimeSessionConfig
}

// LiveWebRTCSession is the created session: its id and the SDP answer to
// hand to the client (TS {sessionId, sdp}).
type LiveWebRTCSession struct {
	SessionID string
	SDP       string
}

// DoCreateWebRTCSession creates an OpenAI Live session over WebRTC from the
// server: it POSTs {session, transport: {type: "webrtc", sdp}} as JSON to
// {BaseURL}/live/sessions with the provider's headers and returns the
// session id and the SDP answer. The configuration is checked before any
// request (an unsupported setting is an UnsupportedFunctionalityError, a
// malformed option or an empty offer an InvalidArgumentError). An HTTP
// error is the OpenAI API error, a malformed success body the "Invalid JSON
// response" error, and a cancelled ctx or a failed transport is returned
// as is. Mirrors TS OpenAIRealtimeModelLive.doCreateWebRTCSession.
func (m *OpenAIRealtimeModelLive) DoCreateWebRTCSession(ctx context.Context, opts LiveWebRTCSessionOptions) (LiveWebRTCSession, error) {
	if err := m.provider.checkOptionCycle(opts.SessionConfig.ProviderOptions, "openai"); err != nil {
		return LiveWebRTCSession{}, err
	}
	session, err := buildOpenAILiveSessionConfigFor(opts.SessionConfig, m.modelID, liveTransportWebRTC)
	if err != nil {
		return LiveWebRTCSession{}, err
	}
	if opts.SDP == "" { // TS z.string().min(1).parse(sdp)
		return LiveWebRTCSession{}, &providererrors.InvalidArgumentError{Field: "sdp", Message: "must be a non-empty string"}
	}
	if m.provider.config.BaseURL == "" {
		return LiveWebRTCSession{}, errNoResolvedBaseURL
	}
	body, err := providerutils.StringifyOrderedErr(map[string]interface{}{
		"session":   session,
		"transport": map[string]interface{}{"type": liveTransportWebRTC, "sdp": opts.SDP},
	}, liveWebRTCBodyOrder)
	if err != nil {
		return LiveWebRTCSession{}, err
	}
	var resp struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
		Transport struct {
			SDP string `json:"sdp"`
		} `json:"transport"`
	}
	_, err = m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/live/sessions",
		Headers:          map[string]string{"Content-Type": "application/json"},
		Body:             []byte(body),
		ValidateResponse: providerutils.NodeResponseValidator(m.Provider(), liveWebRTCSessionNode),
	}, &resp)
	if err != nil {
		return LiveWebRTCSession{}, m.webRTCError(err)
	}
	return LiveWebRTCSession{SessionID: resp.Session.ID, SDP: resp.Transport.SDP}, nil
}

// webRTCError maps a failed session request as TS postJsonToApi with
// openaiFailedResponseHandler does.
func (m *OpenAIRealtimeModelLive) webRTCError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // a rejected fetch or headers() resolution, unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // an abort or timeout, unchanged (TS handleFetchError)
	}
	if providererrors.IsLoadAPIKeyError(err) || providererrors.IsInvalidArgumentError(err) || providererrors.IsProviderError(err) {
		return err
	}
	if pe, ok := m.provider.apiError(m.Provider(), err); ok {
		return pe
	}
	return err
}

// liveWebRTCSessionNode is TS webRTCSessionSchema: {session: {id:
// string.min(1)}, transport: {type: 'webrtc', sdp: string.min(1)}}.
var liveWebRTCSessionNode = zodlite.Object(
	zodlite.F("session", zodlite.Object(zodlite.F("id", liveNonEmptyString))),
	zodlite.F("transport", zodlite.Object(
		zodlite.F("type", zodlite.Literal(liveTransportWebRTC)),
		zodlite.F("sdp", liveNonEmptyString),
	)),
)

// liveNonEmptyString is z.string().min(1).
func liveNonEmptyString(v interface{}, present bool, path []interface{}) *zodlite.Issue {
	s, ok := v.(string)
	if !ok {
		return zodlite.Invalid("string", v, present, path)
	}
	if s == "" {
		return &zodlite.Issue{Path: path, Code: "too_small", Message: "Too small: expected string to have >=1 characters"}
	}
	return nil
}

// liveWebRTCBodyOrder is the key order of TS JSON.stringify({session,
// transport: {type, sdp}}), the session as buildOpenAILiveSessionConfig
// builds it.
var liveWebRTCBodyOrder = func() map[string][]string {
	order := map[string][]string{"": {"session", "transport"}, "transport": {"type", "sdp"}}
	for path, keys := range openAILiveClientEventOrder {
		if path == "session" || strings.HasPrefix(path, "session.") {
			order[path] = keys
		}
	}
	return order
}()

func (m *OpenAIRealtimeModelLive) BuildSessionConfig(config provider.RealtimeSessionConfig) any {
	session, _ := buildOpenAILiveSessionConfig(config, m.modelID)
	return session
}

func (m *OpenAIRealtimeModelLive) ParseServerEvent(raw json.RawMessage) ([]provider.RealtimeServerEvent, error) {
	return parseOpenAILiveServerEvent(raw), nil
}

func (m *OpenAIRealtimeModelLive) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	return serializeOpenAILiveClientEvent(event, m.modelID)
}
