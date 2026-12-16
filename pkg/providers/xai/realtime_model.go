package xai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

type XAIRealtimeModel struct {
	provider *Provider
	modelID  string
}

type XAIRealtimeModelOptions struct{}

func NewRealtimeModel(p *Provider, modelID string) *XAIRealtimeModel {
	return &XAIRealtimeModel{provider: p, modelID: modelID}
}

func (p *Provider) ExperimentalRealtimeModel(modelID string, _ ...XAIRealtimeModelOptions) (provider.Experimental_RealtimeModelV4, error) {
	return NewRealtimeModel(p, modelID), nil
}

func (p *Provider) RealtimeModel(modelID string, opts ...XAIRealtimeModelOptions) (provider.Experimental_RealtimeModelV4, error) {
	return p.ExperimentalRealtimeModel(modelID, opts...)
}

// GetRealtimeToken mints a client secret via the concrete *XAIRealtimeModel,
// which always implements RealtimeClientSecretCreator (mirrors TS
// createRealtimeModel().doCreateClientSecret(), called on the concrete
// class instance rather than through the general RealtimeModelV4 type).
func (p *Provider) GetRealtimeToken(ctx context.Context, opts provider.RealtimeFactoryGetTokenOptions) (provider.ClientSecretResult, error) {
	model := NewRealtimeModel(p, opts.Model)
	return model.DoCreateClientSecret(ctx, opts.ClientSecretOptions)
}

func (m *XAIRealtimeModel) SpecificationVersion() string { return "v4" }
func (m *XAIRealtimeModel) Provider() string             { return "xai.realtime" }
func (m *XAIRealtimeModel) ModelID() string              { return m.modelID }

// Compile-time checks that *XAIRealtimeModel satisfies both
// Experimental_RealtimeModelV4 and the optional client-secret-WebSocket
// capabilities (RealtimeClientSecretCreator / RealtimeWebSocketConfigProvider)
// that DoCreateClientSecret/GetWebSocketConfig moved into (hand-off:
// "realtime optional capabilities"). GetRealtimeToken above calls
// DoCreateClientSecret directly on the concrete type, so losing either
// method would otherwise only surface as a runtime failure elsewhere.
var (
	_ provider.Experimental_RealtimeModelV4     = (*XAIRealtimeModel)(nil)
	_ provider.RealtimeClientSecretCreator      = (*XAIRealtimeModel)(nil)
	_ provider.RealtimeWebSocketConfigProvider  = (*XAIRealtimeModel)(nil)
	_ provider.RealtimeServerConnectionProvider = (*XAIRealtimeModel)(nil)
	_ provider.RealtimeIntentCodec              = (*XAIRealtimeModel)(nil)
)

// xaiConversationIntent rejects every intent but conversation (TS
// assertConversationIntent, 892af4dab7).
func xaiConversationIntent(intent provider.RealtimeSessionIntent) error {
	if intent != "" && intent != provider.RealtimeSessionIntentConversation {
		return errors.New("xAI realtime does not support the '" + string(intent) + "' session intent.")
	}
	return nil
}

// GetServerConnection returns the conversational upstream WebSocket for a
// trusted server, <ws base>/realtime?model=<id> with the provider headers
// (TS getServerWebSocketConfig({intent}), 892af4dab7). xAI has no
// transcription endpoint.
func (m *XAIRealtimeModel) GetServerConnection(ctx context.Context, opts provider.RealtimeServerConnectionOptions) (provider.WebSocketConfig, error) {
	if err := xaiConversationIntent(opts.Intent); err != nil {
		return provider.WebSocketConfig{}, err
	}
	// TS new URL(baseURL): WHATWG protocol, host (default port left out)
	// and pathname.
	scheme, host, pathname, err := xaiJSURLParts(m.provider.realtimeBaseURL)
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	wsScheme := "wss"
	if scheme == "http" {
		wsScheme = "ws"
	}
	wsURL := wsScheme + "://" + host + strings.TrimSuffix(pathname, "/") + "/realtime?model=" + providerutils.EncodeURIComponent(m.modelID)
	headers, err := m.provider.client.RequestHeadersCtx(ctx)
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	// TS forwards the provider headers (authorization, user-agent, the
	// caller's own); the SDK's JSON Content-Type default belongs to its JSON
	// request bodies, not the WebSocket upgrade, so it is dropped unless the
	// caller set a Content-Type themselves.
	callerSetContentType := false
	for k := range m.provider.config.Headers {
		if strings.EqualFold(k, "content-type") {
			callerSetContentType = true
		}
	}
	if !callerSetContentType {
		kept := make(map[string]string, len(headers))
		for k, v := range headers {
			if !strings.EqualFold(k, "content-type") {
				kept[k] = v
			}
		}
		headers = kept
	}
	return provider.WebSocketConfig{URL: wsURL, Headers: headers}, nil
}

// BuildSessionConfigForIntent is BuildSessionConfig for an intent.
func (m *XAIRealtimeModel) BuildSessionConfigForIntent(config provider.RealtimeSessionConfig, intent provider.RealtimeSessionIntent) (any, error) {
	if err := xaiConversationIntent(intent); err != nil {
		return nil, err
	}
	return m.BuildSessionConfig(config), nil
}

// SerializeClientEventForIntent is SerializeClientEvent for an intent.
func (m *XAIRealtimeModel) SerializeClientEventForIntent(event provider.RealtimeClientEvent, intent provider.RealtimeSessionIntent) (json.RawMessage, error) {
	if err := xaiConversationIntent(intent); err != nil {
		return nil, err
	}
	return m.SerializeClientEvent(event)
}

func (m *XAIRealtimeModel) DoCreateClientSecret(ctx context.Context, opts provider.ClientSecretOptions) (provider.ClientSecretResult, error) {
	body := map[string]interface{}{}
	if opts.ExpiresAfterSeconds != nil {
		body["expires_after"] = map[string]interface{}{"seconds": *opts.ExpiresAfterSeconds}
	}
	// TS loadApiKey runs for the client-secret request: a missing key is a
	// LoadAPIKeyError (and XAI_API_KEY is read now, not at construction).
	userHeaders, userKey := m.provider.config.Headers, m.provider.config.APIKey
	client := internalhttp.NewClient(internalhttp.Config{
		BaseURL: m.provider.realtimeBaseURL,
		Headers: version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{
			"Content-Type": "application/json",
		}, m.provider.config.Headers), version.ProviderUserAgent("xai")),
		HeadersFunc: func() (map[string]string, error) {
			if keyFunc := m.provider.config.APIKeyFunc; keyFunc != nil {
				return providerutils.RequestAuthHeaderFunc(ctx, userHeaders, providerutils.ResolveAPIKeyOptions{
					APIKey: userKey, APIKeyFunc: keyFunc, EnvVar: "XAI_API_KEY", Description: "xAI API key",
				}, "Authorization", "Bearer ")
			}
			return providerutils.RequestAuthHeader(userHeaders, userKey, "XAI_API_KEY", "xAI API key", "Authorization", "Bearer ")
		},
		HTTPClient: m.provider.client.HTTPClient(),
	})
	resp, err := client.Do(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/realtime/client_secrets",
		Headers: map[string]string{"Content-Type": "application/json"},
		// TS calls fetchFn directly with {...config headers, Content-Type}:
		// no runtime user-agent tag, and a fetch rejection as is.
		RawFetch: true,
		Body:     body,
	})
	if err != nil {
		return provider.ClientSecretResult{}, internalhttp.UnwrapFetchRejection(err) // TS: the header error as is
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// TS: `xAI realtime client secret request failed: ${status} ${text}`.
		cause := resp.StatusError(resp.Body)
		// TS throws a plain Error with exactly this text
		// (xai-realtime-model.ts:69-74); the HTTP cause stays reachable.
		return provider.ClientSecretResult{}, &xaiPlainError{
			msg:   fmt.Sprintf("xAI realtime client secret request failed: %d %s", resp.StatusCode, textdecode.UTF8(resp.Body)),
			cause: cause,
		}
	}
	resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	var data struct {
		Value     string `json:"value"`
		ExpiresAt *int64 `json:"expires_at"`
	}
	// TS (await response.json()): plain JSON.parse keeps a __proto__ key.
	if err := providerutils.UnmarshalChunkPlain(resp.Body, &data); err != nil {
		return provider.ClientSecretResult{}, err
	}
	_, host, _, err := xaiJSURLParts(m.provider.realtimeBaseURL)
	if err != nil {
		return provider.ClientSecretResult{}, err
	}
	return provider.ClientSecretResult{
		Token:     data.Value,
		URL:       fmt.Sprintf("wss://%s/v1/realtime?model=%s", host, providerutils.EncodeURIComponent(m.modelID)), // TS encodeURIComponent
		ExpiresAt: data.ExpiresAt,
	}, nil
}

// xaiJSURLParts is TS new URL(raw): the scheme, url.host (with the port
// unless it is the scheme's default) and url.pathname, or the TypeError
// "Invalid URL".
func xaiJSURLParts(raw string) (scheme, host, pathname string, err error) {
	u, err := urlnorm.Parse(raw)
	if err != nil {
		return "", "", "", err
	}
	if err := providerutils.RequireRealtimeParts(u.Scheme, u.Host); err != nil {
		return "", "", "", err
	}
	host = u.Host
	if u.Port >= 0 {
		host += ":" + strconv.Itoa(u.Port)
	}
	return u.Scheme, host, u.Pathname(), nil
}

func (m *XAIRealtimeModel) GetWebSocketConfig(token, wsURL string) provider.WebSocketConfig {
	return provider.WebSocketConfig{URL: wsURL, Protocols: []string{"xai-client-secret." + token}}
}

func (m *XAIRealtimeModel) BuildSessionConfig(config provider.RealtimeSessionConfig) any {
	session := map[string]interface{}{}
	if config.Instructions != nil {
		session["instructions"] = *config.Instructions
	}
	if config.Voice != nil {
		session["voice"] = *config.Voice
	}
	audio := map[string]interface{}{}
	if config.InputAudioFormat != nil {
		audio["input"] = map[string]interface{}{"format": xaiAudioFormatMap(config.InputAudioFormat)}
	}
	if config.OutputAudioFormat != nil {
		audio["output"] = map[string]interface{}{"format": xaiAudioFormatMap(config.OutputAudioFormat)}
	}
	if len(audio) > 0 {
		session["audio"] = audio
	}
	if config.TurnDetection != nil && config.TurnDetection.Type == "disabled" {
		session["turn_detection"] = nil
	} else if config.TurnDetection != nil {
		session["turn_detection"] = xaiTurnDetectionMap(config.TurnDetection)
	}
	if len(config.Tools) > 0 {
		session["tools"] = xaiRealtimeTools(config.Tools)
	}
	if providerOptions := realtimeProviderOptions(config.ProviderOptions); providerOptions != nil {
		if extraTools, ok := xaiSliceToInterfaces(providerOptions["tools"]); ok {
			existing, _ := session["tools"].([]map[string]interface{})
			combined := make([]interface{}, 0, len(existing)+len(extraTools))
			for _, tool := range existing {
				combined = append(combined, tool)
			}
			combined = append(combined, extraTools...)
			session["tools"] = combined
		}
		for k, v := range providerOptions {
			if k != "tools" {
				session[k] = v
			}
		}
	}
	return session
}

// realtimeProviderOptions is config.ProviderOptions with the members JSON
// cannot hold (func, chan) left out, like JS JSON.stringify: they are provider
// OPTIONS, so the rest of the session config still applies. A member that
// cannot be encoded for another reason (a marshaler that fails or panics, a
// cycle) stays in place: the request encoder then fails the call, zero frames.
func realtimeProviderOptions(po map[string]interface{}) map[string]interface{} {
	if len(po) == 0 {
		return po
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(po)
	if err != nil {
		return po
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out map[string]interface{}
	if dec.Decode(&out) != nil {
		return po
	}
	return out
}

func (m *XAIRealtimeModel) ParseServerEvent(raw json.RawMessage) ([]provider.RealtimeServerEvent, error) {
	// TS parseXaiRealtimeServerEvent reads event.type of the parsed value: a
	// JSON null throws (the realtime event channel's fatal error).
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, errors.New("Cannot read properties of null (reading 'type')") //nolint:staticcheck // ST1005: TypeError text from TS
	}
	return []provider.RealtimeServerEvent{xaiParseServerEvent(raw)}, nil
}

func (m *XAIRealtimeModel) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	return xaiSerializeClientEvent(event, m.BuildSessionConfig)
}

func xaiParseServerEvent(raw json.RawMessage) provider.RealtimeServerEvent {
	var event map[string]interface{}
	_ = jsonexact.Unmarshal(raw, &event)
	rawType, _ := event["type"].(string)
	e := provider.RealtimeServerEvent{Raw: raw}
	switch rawType {
	case "session.created":
		e.Type = "session-created"
		e.SessionID = xaiNestedString(event, "session", "id")
	case "session.updated":
		e.Type = "session-updated"
	case "input_audio_buffer.speech_started":
		e.Type = "speech-started"
		e.ItemID = xaiStringField(event, "item_id")
	case "input_audio_buffer.speech_stopped":
		e.Type = "speech-stopped"
		e.ItemID = xaiStringField(event, "item_id")
	case "input_audio_buffer.committed":
		e.Type = "audio-committed"
		e.ItemID = xaiStringField(event, "item_id")
		e.PreviousItemID = xaiStringField(event, "previous_item_id")
	case "conversation.item.added":
		e.Type = "conversation-item-added"
		if itemID, ok := xaiNestedStringField(event, "item", "id"); ok {
			e.ItemID = itemID
		} else {
			e.ItemID = xaiStringField(event, "item_id")
		}
		e.Item = event["item"]
	case "conversation.item.input_audio_transcription.completed":
		e.Type = "input-transcription-completed"
		e.ItemID = xaiStringField(event, "item_id")
		e.Transcript = xaiStringField(event, "transcript")
		e.Usage = xaiRealtimeTranscriptionUsage(event["usage"])
	case "response.created":
		e.Type = "response-created"
		if responseID, ok := xaiNestedStringField(event, "response", "id"); ok {
			e.ResponseID = responseID
		} else {
			e.ResponseID = xaiStringField(event, "response_id")
		}
	case "response.done":
		e.Type = "response-done"
		if responseID, ok := xaiNestedStringField(event, "response", "id"); ok {
			e.ResponseID = responseID
		} else {
			e.ResponseID = xaiStringField(event, "response_id")
		}
		if status, ok := xaiNestedStringField(event, "response", "status"); ok {
			e.Status = status
		} else {
			e.Status = "completed"
		}
		// TS 892af4dab7: event.usage ?? response.usage.
		usage := event["usage"]
		if usage == nil {
			if response, ok := event["response"].(map[string]interface{}); ok {
				usage = response["usage"]
			}
		}
		e.Usage = xaiRealtimeResponseUsage(usage)
	case "response.output_item.added":
		e.Type = "output-item-added"
		e.ResponseID = xaiStringField(event, "response_id")
		if itemID, ok := xaiNestedStringField(event, "item", "id"); ok {
			e.ItemID = itemID
		} else {
			e.ItemID = xaiStringField(event, "item_id")
		}
	case "response.output_item.done":
		e.Type = "output-item-done"
		e.ResponseID = xaiStringField(event, "response_id")
		if itemID, ok := xaiNestedStringField(event, "item", "id"); ok {
			e.ItemID = itemID
		} else {
			e.ItemID = xaiStringField(event, "item_id")
		}
	case "response.content_part.added":
		e.Type = "content-part-added"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
	case "response.content_part.done":
		e.Type = "content-part-done"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
	case "response.output_audio.delta":
		e.Type = "audio-delta"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.Delta = xaiStringField(event, "delta")
	case "response.output_audio.done":
		e.Type = "audio-done"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
	case "response.output_audio_transcript.delta":
		e.Type = "audio-transcript-delta"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.Delta = xaiStringField(event, "delta")
	case "response.output_audio_transcript.done":
		e.Type = "audio-transcript-done"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.Transcript = xaiStringField(event, "transcript")
	case "response.text.delta":
		e.Type = "text-delta"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.Delta = xaiStringField(event, "delta")
	case "response.text.done":
		e.Type = "text-done"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.Text = xaiStringField(event, "text")
	case "response.function_call_arguments.delta":
		e.Type = "function-call-arguments-delta"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.CallID = xaiStringField(event, "call_id")
		e.Delta = xaiStringField(event, "delta")
	case "response.function_call_arguments.done":
		e.Type = "function-call-arguments-done"
		e.ResponseID = xaiStringField(event, "response_id")
		e.ItemID = xaiStringField(event, "item_id")
		e.CallID = xaiStringField(event, "call_id")
		e.Name = xaiStringField(event, "name")
		e.Arguments = xaiStringField(event, "arguments")
	case "error":
		e.Type = "error"
		if message, ok := xaiNestedStringField(event, "error", "message"); ok {
			e.Message = message
		} else if message, ok := xaiStringFieldPresent(event, "message"); ok {
			e.Message = message
		} else {
			e.Message = "Unknown error"
		}
		if code, ok := xaiNestedStringField(event, "error", "code"); ok {
			e.Code = code
		} else {
			e.Code = xaiStringField(event, "code")
		}
	default:
		e.Type = "custom"
		e.RawType = rawType
	}
	return e
}

func xaiSerializeClientEvent(event provider.RealtimeClientEvent, buildSession func(provider.RealtimeSessionConfig) any) (json.RawMessage, error) {
	var out interface{}
	switch event.Type {
	case "session-update":
		out = map[string]interface{}{"type": "session.update", "session": buildSession(event.Config)}
	case "input-audio-append":
		out = map[string]interface{}{"type": "input_audio_buffer.append", "audio": event.Audio}
	case "input-audio-commit":
		out = map[string]interface{}{"type": "input_audio_buffer.commit"}
	case "input-audio-clear":
		out = map[string]interface{}{"type": "input_audio_buffer.clear"}
	case "conversation-item-create":
		item, err := xaiConversationItem(event.Item)
		if err != nil {
			return nil, err
		}
		if item == nil {
			return nil, nil
		}
		out = map[string]interface{}{"type": "conversation.item.create", "item": item}
	case "conversation-item-truncate":
		return nil, nil
	case "response-create":
		m := map[string]interface{}{"type": "response.create"}
		if event.Options != nil {
			resp := map[string]interface{}{}
			if event.Options.Modalities != nil {
				resp["modalities"] = event.Options.Modalities
			}
			if event.Options.Instructions != nil {
				resp["instructions"] = *event.Options.Instructions
			}
			m["response"] = resp
		}
		out = m
	case "response-cancel":
		out = map[string]interface{}{"type": "response.cancel"}
	default:
		return nil, nil
	}
	// TS JSON.stringify of the event object literal: its key order.
	frame, err := providerutils.StringifyOrderedErr(out, xaiRealtimeClientEventOrder)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(frame), nil
}

// xaiRealtimeClientEventOrder is the key order of TS
// serializeXaiRealtimeClientEvent's object literals and buildXaiSessionConfig's
// session (provider options follow).
var xaiRealtimeClientEventOrder = map[string][]string{
	"":                            {"type", "session", "audio", "item", "response"},
	"session":                     {"instructions", "voice", "audio", "turn_detection", "tools"},
	"session.audio":               {"input", "output"},
	"session.audio.input":         {"format"},
	"session.audio.input.format":  {"type", "rate"},
	"session.audio.output":        {"format"},
	"session.audio.output.format": {"type", "rate"},
	"session.turn_detection":      {"type", "threshold", "silence_duration_ms", "prefix_padding_ms"},
	"session.tools":               {"type", "name", "description", "parameters"},
	"item":                        {"type", "role", "content", "call_id", "output"},
	"item.content":                {"type", "text", "audio"},
	"response":                    {"modalities", "instructions"},
}

func xaiConversationItem(item provider.RealtimeConversationItem) (map[string]interface{}, error) {
	switch item.Type {
	case "text-message":
		return map[string]interface{}{"type": "message", "role": item.Role, "content": []map[string]interface{}{{"type": "input_text", "text": item.Text}}}, nil
	case "audio-message":
		return map[string]interface{}{"type": "message", "role": item.Role, "content": []map[string]interface{}{{"type": "input_audio", "audio": item.Audio}}}, nil
	case "function-call-output":
		return map[string]interface{}{"type": "function_call_output", "call_id": item.CallID, "output": item.Output}, nil
	default:
		return nil, nil
	}
}

func xaiAudioFormatMap(f *provider.RealtimeAudioFormat) map[string]interface{} {
	out := map[string]interface{}{"type": f.Type}
	if f.Rate != nil {
		out["rate"] = *f.Rate
	}
	return out
}

func xaiTurnDetectionMap(td *provider.RealtimeTurnDetection) map[string]interface{} {
	out := map[string]interface{}{"type": "server_vad"}
	if td.Threshold != nil {
		out["threshold"] = *td.Threshold
	}
	if td.SilenceDurationMs != nil {
		out["silence_duration_ms"] = *td.SilenceDurationMs
	}
	if td.PrefixPaddingMs != nil {
		out["prefix_padding_ms"] = *td.PrefixPaddingMs
	}
	return out
}

func xaiRealtimeTools(tools []provider.RealtimeToolDefinition) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(tools))
	for _, tool := range tools {
		t := map[string]interface{}{"type": "function", "name": tool.Name, "parameters": providerutils.ToolParametersOrEmptyObject(tool.Parameters)}
		if tool.Type != "" {
			t["type"] = tool.Type
		}
		if tool.Description != nil {
			t["description"] = *tool.Description
		}
		out = append(out, t)
	}
	return out
}

func xaiSliceToInterfaces(value interface{}) ([]interface{}, bool) {
	if value == nil {
		return nil, false
	}
	if values, ok := value.([]interface{}); ok {
		return values, true
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	values := make([]interface{}, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		values = append(values, rv.Index(i).Interface())
	}
	return values, true
}

func xaiStringField(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}

func xaiStringFieldPresent(m map[string]interface{}, key string) (string, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func xaiNestedString(m map[string]interface{}, key, nested string) string {
	child, _ := m[key].(map[string]interface{})
	v, _ := child[nested].(string)
	return v
}

func xaiNestedStringField(m map[string]interface{}, key, nested string) (string, bool) {
	child, ok := m[key].(map[string]interface{})
	if !ok || child == nil {
		return "", false
	}
	return xaiStringFieldPresent(child, nested)
}

func xaiRealtimeUsageNumber(m map[string]interface{}, key string) *float64 {
	if f, ok := m[key].(float64); ok {
		return &f // TS keeps the JS number
	}
	return nil
}

// xaiRealtimeResponseUsage is TS mapResponseUsage (892af4dab7; the OpenAI
// realtime wire shape): nil when nothing is reported.
func xaiRealtimeResponseUsage(raw interface{}) *provider.RealtimeUsage {
	usage, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	input, _ := usage["input_token_details"].(map[string]interface{})
	output, _ := usage["output_token_details"].(map[string]interface{})
	cached, _ := input["cached_tokens_details"].(map[string]interface{})
	u := provider.RealtimeUsage{
		InputTokens:            xaiRealtimeUsageNumber(usage, "input_tokens"),
		OutputTokens:           xaiRealtimeUsageNumber(usage, "output_tokens"),
		CachedInputTokens:      xaiRealtimeUsageNumber(input, "cached_tokens"),
		InputAudioTokens:       xaiRealtimeUsageNumber(input, "audio_tokens"),
		InputTextTokens:        xaiRealtimeUsageNumber(input, "text_tokens"),
		OutputAudioTokens:      xaiRealtimeUsageNumber(output, "audio_tokens"),
		OutputTextTokens:       xaiRealtimeUsageNumber(output, "text_tokens"),
		CachedInputAudioTokens: xaiRealtimeUsageNumber(cached, "audio_tokens"),
		CachedInputTextTokens:  xaiRealtimeUsageNumber(cached, "text_tokens"),
	}
	if u.HasSeconds() {
		return nil
	}
	return &u
}

// xaiRealtimeTranscriptionUsage is TS mapTranscriptionUsage.
func xaiRealtimeTranscriptionUsage(raw interface{}) *provider.RealtimeUsage {
	usage, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	if usage["type"] == "duration" {
		seconds, ok := usage["seconds"].(float64)
		if !ok {
			return nil
		}
		u := provider.RealtimeUsage{}
		u.SetSeconds(seconds)
		return &u
	}
	input, _ := usage["input_token_details"].(map[string]interface{})
	u := provider.RealtimeUsage{
		InputTokens:      xaiRealtimeUsageNumber(usage, "input_tokens"),
		OutputTokens:     xaiRealtimeUsageNumber(usage, "output_tokens"),
		InputAudioTokens: xaiRealtimeUsageNumber(input, "audio_tokens"),
		InputTextTokens:  xaiRealtimeUsageNumber(input, "text_tokens"),
		OutputTextTokens: xaiRealtimeUsageNumber(usage, "output_tokens"),
	}
	if u.HasSeconds() {
		return nil
	}
	return &u
}

// xaiPlainError is a TS plain Error: its text is the message alone, and the
// cause stays reachable through errors.As / errors.Is.
type xaiPlainError struct {
	msg   string
	cause error
}

func (e *xaiPlainError) Error() string { return e.msg }
func (e *xaiPlainError) Unwrap() error { return e.cause }
