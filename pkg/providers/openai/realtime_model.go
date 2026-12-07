package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type OpenAIRealtimeModel struct {
	provider *Provider
	modelID  string
}

// OpenAIRealtimeModelOptions selects between the GA Realtime API and the
// experimental Live API. Mirrors the TypeScript SDK's
// OpenAIRealtimeOptions.
type OpenAIRealtimeModelOptions struct {
	// API overrides model ID routing: "live" or "realtime". Nil (unset)
	// routes known Live model IDs (e.g. "gpt-live-1") to Live and everything
	// else to the GA Realtime API, matching TS resolveRealtimeApi, where an
	// omitted (undefined) api is distinct from an explicit invalid value. A
	// non-nil value that is neither "live" nor "realtime" (including "") is
	// rejected, matching TS.
	API *string
}

func NewRealtimeModel(p *Provider, modelID string) *OpenAIRealtimeModel {
	return &OpenAIRealtimeModel{provider: p, modelID: modelID}
}

// resolveRealtimeAPI mirrors TS openai-realtime-factory.ts
// resolveRealtimeApi.
func resolveRealtimeAPI(modelID string, opts OpenAIRealtimeModelOptions) (string, error) {
	if opts.API == nil {
		if knownLiveModelIDs[modelID] {
			return "live", nil
		}
		return "realtime", nil
	}
	switch *opts.API {
	case "live", "realtime":
		return *opts.API, nil
	default:
		return "", providererrors.NewArgumentError("api", `OpenAI realtime api must be "live" or "realtime".`, nil)
	}
}

// ExperimentalRealtimeModel creates an OpenAI realtime model, routing known
// Live model IDs (or an explicit api: "live" option) to
// OpenAIRealtimeModelLive and everything else to the GA
// OpenAIRealtimeModel. Mirrors TS createOpenAIRealtimeFactory.
func (p *Provider) ExperimentalRealtimeModel(modelID string, opts ...OpenAIRealtimeModelOptions) (provider.Experimental_RealtimeModelV4, error) {
	var o OpenAIRealtimeModelOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	api, err := resolveRealtimeAPI(modelID, o)
	if err != nil {
		return nil, err
	}
	if api == "live" {
		return NewRealtimeModelLive(p, modelID), nil
	}
	return NewRealtimeModel(p, modelID), nil
}

func (p *Provider) RealtimeModel(modelID string, opts ...OpenAIRealtimeModelOptions) (provider.Experimental_RealtimeModelV4, error) {
	return p.ExperimentalRealtimeModel(modelID, opts...)
}

// GetRealtimeToken mints a short-lived client secret for the GA Realtime
// API. It rejects Live models with the same error TS
// createOpenAIRealtimeFactory().getToken() throws (an explicit
// `instanceof OpenAIRealtimeModelLive` check before calling
// doCreateClientSecret): OpenAIRealtimeModelLive implements neither
// DoCreateClientSecret nor GetWebSocketConfig in TS, so the Go model
// doesn't either, and the RealtimeClientSecretCreator type assertion below
// fails for it exactly like TS's instanceof check.
func (p *Provider) GetRealtimeToken(ctx context.Context, opts provider.RealtimeFactoryGetTokenOptions) (provider.ClientSecretResult, error) {
	model, err := p.ExperimentalRealtimeModel(opts.Model, OpenAIRealtimeModelOptions{API: opts.API})
	if err != nil {
		return provider.ClientSecretResult{}, err
	}
	creator, ok := model.(provider.RealtimeClientSecretCreator)
	if !ok {
		return provider.ClientSecretResult{}, &providererrors.UnsupportedFunctionalityError{
			Functionality: "Short-lived OpenAI credentials for the Live API. Use server WebSocket setup via GetServerWebSocketConfig() with a server-side API key instead.",
		}
	}
	return creator.DoCreateClientSecret(ctx, opts.ClientSecretOptions)
}

func (m *OpenAIRealtimeModel) SpecificationVersion() string { return "v4" }
func (m *OpenAIRealtimeModel) Provider() string             { return m.provider.Name() + ".realtime" }
func (m *OpenAIRealtimeModel) ModelID() string              { return m.modelID }

// Compile-time check that the GA *OpenAIRealtimeModel still implements both
// optional client-secret-WebSocket capabilities (RealtimeClientSecretCreator
// / RealtimeWebSocketConfigProvider) that DoCreateClientSecret/
// GetWebSocketConfig moved into (hand-off: "realtime optional
// capabilities"). GetRealtimeToken above relies on a
// RealtimeClientSecretCreator type assertion succeeding for this type;
// losing DoCreateClientSecret would otherwise only surface as a runtime
// UnsupportedFunctionalityError matching the Live-model rejection path,
// which would be wrong for the GA model.
var (
	_ provider.Experimental_RealtimeModelV4     = (*OpenAIRealtimeModel)(nil)
	_ provider.RealtimeClientSecretCreator      = (*OpenAIRealtimeModel)(nil)
	_ provider.RealtimeWebSocketConfigProvider  = (*OpenAIRealtimeModel)(nil)
	_ provider.RealtimeServerConnectionProvider = (*OpenAIRealtimeModel)(nil)
	_ provider.RealtimeIntentCodec              = (*OpenAIRealtimeModel)(nil)
)

// openAIRealtimeIntent resolves an intent (empty = conversation) and rejects
// unknown ones (TS assertSupportedOpenAIIntent, 892af4dab7).
func openAIRealtimeIntent(intent provider.RealtimeSessionIntent) (provider.RealtimeSessionIntent, error) {
	switch intent {
	case "":
		return provider.RealtimeSessionIntentConversation, nil
	case provider.RealtimeSessionIntentConversation, provider.RealtimeSessionIntentTranscription:
		return intent, nil
	}
	return "", errors.New("OpenAI realtime session intent '" + string(intent) + "' is not supported.")
}

// GetServerConnection returns the upstream WebSocket for a trusted server
// (TS getServerWebSocketConfig({intent}), 892af4dab7): the provider headers
// with the long-lived API key, and <ws base>/realtime?model=<id> for a
// conversation or ?intent=transcription for transcription (the model then
// goes in session.update). ConnectRealtime keeps the client-secret flow
// unless the caller asks for an intent.
func (m *OpenAIRealtimeModel) GetServerConnection(ctx context.Context, opts provider.RealtimeServerConnectionOptions) (provider.WebSocketConfig, error) {
	headers, err := m.provider.client.RequestHeadersCtx(ctx)
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	base := m.provider.config.BaseURL
	if base == "" {
		// Never the default host: the constructor resolved the base (plain
		// provider) or the gate refused it (wrapper).
		return provider.WebSocketConfig{}, errNoResolvedBaseURL
	}
	// TS buildServerUrl: new URL(baseURL), its WHATWG protocol, host (default
	// port left out) and pathname, before the intent switch rejects an
	// unknown intent.
	scheme, host, pathname, err := jsURLParts(base)
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	if err := providerutils.RequireRealtimeParts(scheme, host); err != nil {
		return provider.WebSocketConfig{}, err
	}
	intent, err := openAIRealtimeIntent(opts.Intent)
	if err != nil {
		return provider.WebSocketConfig{}, err
	}
	wsScheme := "wss"
	if scheme == "http" {
		wsScheme = "ws"
	}
	wsBase := wsScheme + "://" + host + strings.TrimSuffix(pathname, "/")
	wsURL := wsBase + "/realtime?model=" + providerutils.EncodeURIComponent(m.modelID)
	if intent == provider.RealtimeSessionIntentTranscription {
		wsURL = wsBase + "/realtime?intent=transcription"
	}
	return provider.WebSocketConfig{URL: wsURL, Headers: headers}, nil
}

// BuildSessionConfigForIntent is BuildSessionConfig for an intent (TS
// buildSessionConfig(config, {intent})).
func (m *OpenAIRealtimeModel) BuildSessionConfigForIntent(config provider.RealtimeSessionConfig, intent provider.RealtimeSessionIntent) (any, error) {
	intent, err := openAIRealtimeIntent(intent)
	if err != nil {
		return nil, err
	}
	return buildOpenAIRealtimeSession(config, m.modelID, intent)
}

// SerializeClientEventForIntent is SerializeClientEvent for an intent (TS
// serializeClientEvent(event, {intent})).
func (m *OpenAIRealtimeModel) SerializeClientEventForIntent(event provider.RealtimeClientEvent, intent provider.RealtimeSessionIntent) (json.RawMessage, error) {
	intent, err := openAIRealtimeIntent(intent)
	if err != nil {
		return nil, err
	}
	var buildErr error
	out, err := serializeOpenAICompatibleRealtimeClientEvent(event, func(cfg provider.RealtimeSessionConfig) any {
		session, err := buildOpenAIRealtimeSession(cfg, m.modelID, intent)
		buildErr = err
		return session
	}, true)
	if buildErr != nil {
		return nil, buildErr
	}
	return out, err
}

// buildOpenAIRealtimeSession is TS buildOpenAISessionConfig with an intent:
// a transcription session has type "transcription", no model, always an
// audio.input.transcription (model defaulting to the model ID), and rejects
// the conversation-only settings.
func buildOpenAIRealtimeSession(config provider.RealtimeSessionConfig, modelID string, intent provider.RealtimeSessionIntent) (map[string]interface{}, error) {
	if intent == provider.RealtimeSessionIntentTranscription {
		for _, c := range []struct {
			key string
			set bool
		}{
			{"instructions", config.Instructions != nil},
			{"voice", config.Voice != nil},
			{"outputModalities", config.OutputModalities != nil},
			{"outputAudioFormat", config.OutputAudioFormat != nil},
			{"outputAudioTranscription", config.OutputAudioTranscription != nil},
			{"tools", config.Tools != nil},
		} {
			if c.set {
				return nil, errors.New("OpenAI realtime transcription sessions do not support '" + c.key + "'.")
			}
		}
		session := map[string]interface{}{"type": "transcription"}
		addOpenAIRealtimeSessionFields(session, config, modelID, true)
		return session, nil
	}
	session := map[string]interface{}{"type": "realtime", "model": modelID}
	addOpenAIRealtimeSessionFields(session, config, modelID, false)
	return session, nil
}

func (m *OpenAIRealtimeModel) DoCreateClientSecret(ctx context.Context, opts provider.ClientSecretOptions) (provider.ClientSecretResult, error) {
	if base := m.provider.config.BaseURL; base != "" {
		// Before anything is sent: the URL this returns cannot be built.
		if err := providerutils.RequireRealtimeBaseURL(base); err != nil {
			return provider.ClientSecretResult{}, err
		}
	}
	session := map[string]interface{}{"type": "realtime", "model": m.modelID}
	if opts.SessionConfig != nil {
		if built, ok := m.BuildSessionConfig(*opts.SessionConfig).(map[string]interface{}); ok {
			session = built
		}
	}
	bodyMap := map[string]interface{}{"session": session}
	if opts.ExpiresAfterSeconds != nil {
		bodyMap["expires_after"] = map[string]interface{}{"anchor": "created_at", "seconds": *opts.ExpiresAfterSeconds}
	}
	// TS JSON.stringify({session, expires_after: {anchor, seconds}}).
	bodyText, err := providerutils.StringifyOrderedErr(bodyMap, withOrderPrefix(map[string][]string{
		"":              {"session", "expires_after"},
		"expires_after": {"anchor", "seconds"},
	}, "session", openAIRealtimeSessionOrder))
	if err != nil {
		return provider.ClientSecretResult{}, err
	}
	body := []byte(bodyText)
	resp, err := m.provider.client.Do(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/realtime/client_secrets",
		Headers: map[string]string{"Content-Type": "application/json"},
		// TS calls fetchFn directly with {...config headers, Content-Type}:
		// no runtime user-agent tag, and a fetch rejection as is.
		RawFetch: true,
		Body:     body,
	})
	if err != nil {
		return provider.ClientSecretResult{}, internalhttp.UnwrapFetchRejection(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// TS: `OpenAI realtime client secret request failed: ${status} ${text}`.
		cause := resp.StatusError(resp.Body)
		return provider.ClientSecretResult{}, providererrors.NewProviderError("openai", 0, "",
			fmt.Sprintf("OpenAI realtime client secret request failed: %d %s", resp.StatusCode, textdecode.UTF8(resp.Body)), cause) // TS response.text()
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
	base := m.provider.config.BaseURL
	if base == "" {
		// Never the default host: the constructor resolved the base (plain
		// provider) or the gate refused it (wrapper).
		return provider.ClientSecretResult{}, errNoResolvedBaseURL
	}
	// TS `wss://${new URL(baseURL).host}/v1/realtime?model=...`.
	if err := providerutils.RequireRealtimeBaseURL(base); err != nil {
		return provider.ClientSecretResult{}, err
	}
	_, host, _, err := jsURLParts(base)
	if err != nil {
		return provider.ClientSecretResult{}, err
	}
	return provider.ClientSecretResult{
		Token:     data.Value,
		URL:       fmt.Sprintf("wss://%s/v1/realtime?model=%s", host, providerutils.EncodeURIComponent(m.modelID)), // TS encodeURIComponent
		ExpiresAt: data.ExpiresAt,
	}, nil
}

// jsURLParts is TS new URL(raw): the scheme, url.host (with the port unless
// it is the scheme's default) and url.pathname, or the TypeError "Invalid
// URL" for input the WHATWG parser rejects.
func jsURLParts(raw string) (scheme, host, pathname string, err error) {
	u, err := urlnorm.Parse(raw)
	if err != nil {
		return "", "", "", err
	}
	host = u.Host
	if u.Port >= 0 {
		host += ":" + strconv.Itoa(u.Port)
	}
	return u.Scheme, host, u.Pathname(), nil
}

func (m *OpenAIRealtimeModel) GetWebSocketConfig(token, wsURL string) provider.WebSocketConfig {
	return provider.WebSocketConfig{URL: wsURL, Protocols: []string{"realtime", "openai-insecure-api-key." + token}}
}

func (m *OpenAIRealtimeModel) BuildSessionConfig(config provider.RealtimeSessionConfig) any {
	session := map[string]interface{}{"type": "realtime", "model": m.modelID}
	addOpenAIRealtimeSessionFields(session, config, m.modelID, false)
	return session
}

func (m *OpenAIRealtimeModel) ParseServerEvent(raw json.RawMessage) ([]provider.RealtimeServerEvent, error) {
	// TS parseOpenAIRealtimeServerEvent reads event.type of the parsed
	// value: a JSON null throws (the realtime event channel's fatal error).
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, errors.New("Cannot read properties of null (reading 'type')") //nolint:staticcheck // ST1005: TypeError text from TS
	}
	return []provider.RealtimeServerEvent{parseOpenAICompatibleRealtimeServerEvent(raw, false)}, nil
}

func (m *OpenAIRealtimeModel) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	return serializeOpenAICompatibleRealtimeClientEvent(event, func(cfg provider.RealtimeSessionConfig) any {
		return m.BuildSessionConfig(cfg)
	}, true)
}

func addOpenAIRealtimeSessionFields(session map[string]interface{}, config provider.RealtimeSessionConfig, modelID string, transcription bool) {
	if config.Instructions != nil && !transcription {
		session["instructions"] = *config.Instructions
	}
	if config.OutputModalities != nil && !transcription {
		session["output_modalities"] = config.OutputModalities
	}
	audio := map[string]interface{}{}
	if transcription || config.InputAudioFormat != nil || config.InputAudioTranscription != nil || config.TurnDetection != nil {
		input := map[string]interface{}{}
		if config.InputAudioFormat != nil {
			input["format"] = audioFormatMap(config.InputAudioFormat)
		}
		if config.TurnDetection != nil && config.TurnDetection.Type == "disabled" {
			input["turn_detection"] = nil
		} else if config.TurnDetection != nil {
			input["turn_detection"] = turnDetectionMap(config.TurnDetection, true)
		}
		if transcription || config.InputAudioTranscription != nil {
			// A transcription session's model defaults to the model ID
			// (TS 892af4dab7); a conversation's to gpt-realtime-whisper.
			model := "gpt-realtime-whisper"
			if transcription {
				model = modelID
			}
			t := config.InputAudioTranscription
			if t == nil {
				t = &provider.RealtimeAudioTranscriptionConfig{}
			}
			if t.Model != nil {
				model = *t.Model
			}
			entry := map[string]interface{}{"model": model}
			if t.Language != nil {
				entry["language"] = *t.Language
			}
			if t.Prompt != nil {
				entry["prompt"] = *t.Prompt
			}
			input["transcription"] = entry
		}
		audio["input"] = input
	}
	if !transcription && (config.OutputAudioFormat != nil || config.Voice != nil) {
		output := map[string]interface{}{}
		if config.OutputAudioFormat != nil {
			output["format"] = audioFormatMap(config.OutputAudioFormat)
		}
		if config.Voice != nil {
			output["voice"] = *config.Voice
		}
		audio["output"] = output
	}
	if len(audio) > 0 {
		session["audio"] = audio
	}
	if len(config.Tools) > 0 && !transcription {
		session["tools"] = realtimeTools(config.Tools)
		session["tool_choice"] = "auto"
	}
	for k, v := range realtimeProviderOptions(config.ProviderOptions) {
		session[k] = v
	}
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

func audioFormatMap(f *provider.RealtimeAudioFormat) map[string]interface{} {
	out := map[string]interface{}{"type": f.Type}
	if f.Rate != nil {
		out["rate"] = *f.Rate
	}
	return out
}

func turnDetectionMap(td *provider.RealtimeTurnDetection, openaiNames bool) map[string]interface{} {
	t := td.Type
	if openaiNames {
		// TS: type === 'server-vad' ? 'server_vad' : 'semantic_vad'.
		if t == "server-vad" {
			t = "server_vad"
		} else {
			t = "semantic_vad"
		}
	} else {
		t = "server_vad"
	}
	out := map[string]interface{}{"type": t}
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

func realtimeTools(tools []provider.RealtimeToolDefinition) []map[string]interface{} {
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

func parseOpenAICompatibleRealtimeServerEvent(raw json.RawMessage, xai bool) provider.RealtimeServerEvent {
	var event map[string]interface{}
	_ = jsonexact.Unmarshal(raw, &event)
	rawType, _ := event["type"].(string)
	e := provider.RealtimeServerEvent{Raw: raw}
	switch rawType {
	case "session.created":
		e.Type = "session-created"
		e.SessionID = nestedString(event, "session", "id")
	case "session.updated":
		e.Type = "session-updated"
	case "input_audio_buffer.speech_started":
		e.Type = "speech-started"
		e.ItemID = stringField(event, "item_id")
	case "input_audio_buffer.speech_stopped":
		e.Type = "speech-stopped"
		e.ItemID = stringField(event, "item_id")
	case "input_audio_buffer.committed":
		e.Type = "audio-committed"
		e.ItemID = stringField(event, "item_id")
		e.PreviousItemID = stringField(event, "previous_item_id")
	case "conversation.item.added":
		e.Type = "conversation-item-added"
		if itemID, ok := nestedStringField(event, "item", "id"); ok {
			e.ItemID = itemID
		} else {
			e.ItemID = stringField(event, "item_id")
		}
		e.Item = event["item"]
	case "conversation.item.input_audio_transcription.completed":
		e.Type = "input-transcription-completed"
		e.ItemID = stringField(event, "item_id")
		e.Transcript = stringField(event, "transcript")
		e.Usage = openAIRealtimeTranscriptionUsage(event["usage"])
	case "response.created":
		e.Type = "response-created"
		if responseID, ok := nestedStringField(event, "response", "id"); ok {
			e.ResponseID = responseID
		} else {
			e.ResponseID = stringField(event, "response_id")
		}
	case "response.done":
		e.Type = "response-done"
		if responseID, ok := nestedStringField(event, "response", "id"); ok {
			e.ResponseID = responseID
		} else {
			e.ResponseID = stringField(event, "response_id")
		}
		if status, ok := nestedStringField(event, "response", "status"); ok {
			e.Status = status
		} else {
			e.Status = "completed"
		}
		// TS 892af4dab7: response.usage (xAI: event.usage ?? response.usage).
		var usage interface{}
		if xai {
			usage = event["usage"]
		}
		if usage == nil {
			if response, ok := event["response"].(map[string]interface{}); ok {
				usage = response["usage"]
			}
		}
		e.Usage = openAIRealtimeResponseUsage(usage)
	case "response.output_item.added":
		e.Type = "output-item-added"
		e.ResponseID = stringField(event, "response_id")
		if itemID, ok := nestedStringField(event, "item", "id"); ok {
			e.ItemID = itemID
		} else {
			e.ItemID = stringField(event, "item_id")
		}
	case "response.output_item.done":
		e.Type = "output-item-done"
		e.ResponseID = stringField(event, "response_id")
		if itemID, ok := nestedStringField(event, "item", "id"); ok {
			e.ItemID = itemID
		} else {
			e.ItemID = stringField(event, "item_id")
		}
	case "response.content_part.added":
		e.Type = "content-part-added"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
	case "response.content_part.done":
		e.Type = "content-part-done"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
	case "response.output_audio.delta":
		e.Type = "audio-delta"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Delta = stringField(event, "delta")
	case "response.output_audio.done":
		e.Type = "audio-done"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
	case "response.output_audio_transcript.delta":
		e.Type = "audio-transcript-delta"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Delta = stringField(event, "delta")
	case "response.output_audio_transcript.done":
		e.Type = "audio-transcript-done"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Transcript = stringField(event, "transcript")
	case "response.output_text.delta":
		if xai {
			e.Type = "custom"
			e.RawType = rawType
			return e
		}
		e.Type = "text-delta"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Delta = stringField(event, "delta")
	case "response.output_text.done":
		if xai {
			e.Type = "custom"
			e.RawType = rawType
			return e
		}
		e.Type = "text-done"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Text = stringField(event, "text")
	case "response.text.delta":
		if !xai {
			e.Type = "custom"
			e.RawType = rawType
			return e
		}
		e.Type = "text-delta"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Delta = stringField(event, "delta")
	case "response.text.done":
		if !xai {
			e.Type = "custom"
			e.RawType = rawType
			return e
		}
		e.Type = "text-done"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.Text = stringField(event, "text")
	case "response.function_call_arguments.delta":
		e.Type = "function-call-arguments-delta"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.CallID = stringField(event, "call_id")
		e.Delta = stringField(event, "delta")
	case "response.function_call_arguments.done":
		e.Type = "function-call-arguments-done"
		e.ResponseID = stringField(event, "response_id")
		e.ItemID = stringField(event, "item_id")
		e.CallID = stringField(event, "call_id")
		e.Name = stringField(event, "name")
		e.Arguments = stringField(event, "arguments")
	case "error":
		e.Type = "error"
		if message, ok := nestedStringField(event, "error", "message"); ok {
			e.Message = message
		} else if message, ok := stringFieldPresent(event, "message"); ok {
			e.Message = message
		} else {
			e.Message = "Unknown error"
		}
		if code, ok := nestedStringField(event, "error", "code"); ok {
			e.Code = code
		} else {
			e.Code = stringField(event, "code")
		}
		// TS: clientEventId = error.event_id (the id of the client event the
		// error answers).
		if clientEventID, ok := nestedStringField(event, "error", "event_id"); ok {
			e.ClientEventID = clientEventID
		}
	default:
		e.Type = "custom"
		e.RawType = rawType
	}
	return e
}

func serializeOpenAICompatibleRealtimeClientEvent(event provider.RealtimeClientEvent, buildSession func(provider.RealtimeSessionConfig) any, openai bool) (json.RawMessage, error) {
	var out interface{}
	switch event.Type {
	case "session-update":
		m := map[string]interface{}{"type": "session.update", "session": buildSession(event.Config)}
		if event.EventID != "" {
			m["event_id"] = event.EventID
		}
		out = m
	case "input-audio-append":
		m := map[string]interface{}{"type": "input_audio_buffer.append", "audio": event.Audio}
		if event.EventID != "" {
			m["event_id"] = event.EventID
		}
		out = m
	case "input-audio-commit":
		out = map[string]interface{}{"type": "input_audio_buffer.commit"}
	case "input-audio-clear":
		out = map[string]interface{}{"type": "input_audio_buffer.clear"}
	case "conversation-item-create":
		item, err := openAIConversationItem(event.Item)
		if err != nil {
			return nil, err
		}
		if item == nil {
			return nil, nil
		}
		out = map[string]interface{}{"type": "conversation.item.create", "item": item}
	case "conversation-item-truncate":
		if !openai {
			return json.RawMessage("null"), nil
		}
		out = map[string]interface{}{"type": "conversation.item.truncate", "item_id": event.ItemID, "content_index": event.ContentIndex, "audio_end_ms": event.AudioEndMs}
	case "response-create":
		m := map[string]interface{}{"type": "response.create"}
		if event.Options != nil {
			resp := map[string]interface{}{}
			if event.Options.Modalities != nil {
				if openai {
					resp["output_modalities"] = event.Options.Modalities
				} else {
					resp["modalities"] = event.Options.Modalities
				}
			}
			if event.Options.Instructions != nil {
				resp["instructions"] = *event.Options.Instructions
			}
			if openai && event.Options.Metadata != nil {
				resp["metadata"] = event.Options.Metadata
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
	frame, err := providerutils.StringifyOrderedErr(out, openAIRealtimeClientEventOrder)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(frame), nil
}

// openAIRealtimeSessionOrder is the key order of TS buildOpenAISessionConfig's
// session object (provider options follow, as Object.assign appends them).
var openAIRealtimeSessionOrder = map[string][]string{
	"":                           {"type", "model", "instructions", "output_modalities", "audio", "tools", "tool_choice"},
	"audio":                      {"input", "output"},
	"audio.input":                {"format", "turn_detection", "transcription"},
	"audio.input.format":         {"type", "rate"},
	"audio.input.turn_detection": {"type", "threshold", "silence_duration_ms", "prefix_padding_ms"},
	"audio.input.transcription":  {"model", "language", "prompt"},
	"audio.output":               {"format", "voice"},
	"audio.output.format":        {"type", "rate"},
	"tools":                      {"type", "name", "description", "parameters"},
}

// openAIRealtimeClientEventOrder is the key order of TS
// serializeOpenAIRealtimeClientEvent's object literals (each event uses a
// subset; event_id is spread last).
var openAIRealtimeClientEventOrder = withOrderPrefix(map[string][]string{
	"":             {"type", "session", "item", "item_id", "content_index", "audio_end_ms", "audio", "response", "event_id"},
	"item":         {"type", "role", "content", "call_id", "output"},
	"item.content": {"type", "text", "audio"},
	"response":     {"output_modalities", "instructions", "metadata"},
}, "session", openAIRealtimeSessionOrder)

// withOrderPrefix returns orders plus nested's paths under prefix.
func withOrderPrefix(orders map[string][]string, prefix string, nested map[string][]string) map[string][]string {
	for path, keys := range nested {
		if path == "" {
			orders[prefix] = keys
		} else {
			orders[prefix+"."+path] = keys
		}
	}
	return orders
}

func openAIConversationItem(item provider.RealtimeConversationItem) (map[string]interface{}, error) {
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

func stringField(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}

func stringFieldPresent(m map[string]interface{}, key string) (string, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func nestedString(m map[string]interface{}, key, nested string) string {
	child, _ := m[key].(map[string]interface{})
	v, _ := child[nested].(string)
	return v
}

func nestedStringField(m map[string]interface{}, key, nested string) (string, bool) {
	child, ok := m[key].(map[string]interface{})
	if !ok || child == nil {
		return "", false
	}
	return stringFieldPresent(child, nested)
}

// openAIRealtimeUsageNumber reads a token count (TS numbers; nil when absent
// or not a number).
func openAIRealtimeUsageNumber(m map[string]interface{}, key string) *float64 {
	if f, ok := m[key].(float64); ok {
		return &f // TS keeps the JS number
	}
	return nil
}

// openAIRealtimeResponseUsage is TS mapResponseUsage (892af4dab7): gross
// input/output totals, cache-inclusive input buckets and the cached
// portions; nil when nothing is reported.
func openAIRealtimeResponseUsage(raw interface{}) *provider.RealtimeUsage {
	usage, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	input, _ := usage["input_token_details"].(map[string]interface{})
	output, _ := usage["output_token_details"].(map[string]interface{})
	cached, _ := input["cached_tokens_details"].(map[string]interface{})
	u := provider.RealtimeUsage{
		InputTokens:            openAIRealtimeUsageNumber(usage, "input_tokens"),
		OutputTokens:           openAIRealtimeUsageNumber(usage, "output_tokens"),
		CachedInputTokens:      openAIRealtimeUsageNumber(input, "cached_tokens"),
		InputAudioTokens:       openAIRealtimeUsageNumber(input, "audio_tokens"),
		InputTextTokens:        openAIRealtimeUsageNumber(input, "text_tokens"),
		OutputAudioTokens:      openAIRealtimeUsageNumber(output, "audio_tokens"),
		OutputTextTokens:       openAIRealtimeUsageNumber(output, "text_tokens"),
		CachedInputAudioTokens: openAIRealtimeUsageNumber(cached, "audio_tokens"),
		CachedInputTextTokens:  openAIRealtimeUsageNumber(cached, "text_tokens"),
	}
	if u.HasSeconds() {
		return nil // no token field: nothing observable
	}
	return &u
}

// openAIRealtimeTranscriptionUsage is TS mapTranscriptionUsage: duration
// billing reports seconds, token billing the token counts (output tokens
// are output text).
func openAIRealtimeTranscriptionUsage(raw interface{}) *provider.RealtimeUsage {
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
		InputTokens:      openAIRealtimeUsageNumber(usage, "input_tokens"),
		OutputTokens:     openAIRealtimeUsageNumber(usage, "output_tokens"),
		InputAudioTokens: openAIRealtimeUsageNumber(input, "audio_tokens"),
		InputTextTokens:  openAIRealtimeUsageNumber(input, "text_tokens"),
		OutputTextTokens: openAIRealtimeUsageNumber(usage, "output_tokens"),
	}
	if u.HasSeconds() {
		return nil
	}
	return &u
}

// errNoResolvedBaseURL is returned by a realtime path whose provider has no
// resolved base URL (a wrapper without its own baseURL; the constructor's gate
// refuses its requests as well). It never falls back to the OpenAI host.
var errNoResolvedBaseURL = providererrors.NewArgumentError("baseURL", "the provider has no baseURL: a wrapper never uses the OpenAI API URL", nil)
