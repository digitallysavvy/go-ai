package gateway

import (
	"context"
	"fmt"
	"net/http"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// SpeechModel implements the provider.SpeechModel interface for AI Gateway.
type SpeechModel struct {
	provider *Provider
	modelID  string
}

// NewSpeechModel creates a new AI Gateway speech model.
func NewSpeechModel(provider *Provider, modelID string) *SpeechModel {
	return &SpeechModel{provider: provider, modelID: modelID}
}

func (m *SpeechModel) SpecificationVersion() string { return "v4" }
func (m *SpeechModel) Provider() string             { return "gateway" }
func (m *SpeechModel) ModelID() string              { return m.modelID }

// DoGenerate generates speech via the Gateway speech-model endpoint.
func (m *SpeechModel) DoGenerate(ctx context.Context, opts *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}
	body := map[string]interface{}{
		"text": opts.Text,
	}
	if opts.Voice != "" {
		body["voice"] = opts.Voice
	}
	if opts.OutputFormat != "" {
		body["outputFormat"] = opts.OutputFormat
	}
	if opts.Instructions != "" {
		body["instructions"] = opts.Instructions
	}
	if opts.Speed != nil {
		body["speed"] = *opts.Speed
	}
	if opts.Language != "" {
		body["language"] = opts.Language
	}
	if opts.ProviderOptions != nil {
		if err := checkWireProviderOptions(opts.ProviderOptions); err != nil {
			return nil, err
		}
		body["providerOptions"] = gatewayWireProviderOptions(opts.ProviderOptions)
	}

	headers := gatewayRequestHeaders(ctx, opts.Headers, m.getModelConfigHeaders())

	var response gatewaySpeechResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewaySpeech),
		Method:           http.MethodPost,
		Path:             "/speech-model",
		Body:             body,
		Headers:          headers,
	}, &response)
	if err != nil {
		return nil, (&LanguageModel{provider: m.provider, modelID: m.modelID}).handleErrorWithContext(ctx, err)
	}

	// TS hands the base64 string to atob-based decoding, which accepts
	// unpadded and base64url input.
	audio, err := types.DecodeFileDataString(response.Audio)
	if err != nil {
		return nil, err
	}
	responseBody, err := parseGatewaySpeechRawBody(httpResp.Body)
	if err != nil {
		return nil, err
	}
	warnings := warningsOrEmpty(response.Warnings)
	return &types.SpeechResult{
		Audio:            audio,
		Warnings:         warnings,
		Usage:            response.Usage,
		ProviderMetadata: response.ProviderMetadata,
		Response: &types.ResponseMetadata{
			Timestamp: time.Now(),
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(httpResp.Headers),
			Body:      responseBody,
		},
	}, nil
}

func (m *SpeechModel) getModelConfigHeaders() map[string]string {
	return map[string]string{
		"ai-speech-model-specification-version": "4",
		"ai-model-id":                           m.modelID,
	}
}

type gatewaySpeechResponse struct {
	Audio            string                 `json:"audio"`
	Warnings         []types.Warning        `json:"warnings,omitempty"`
	Usage            map[string]interface{} `json:"usage,omitempty"`
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
}

func parseGatewaySpeechRawBody(body []byte) (interface{}, error) {
	var raw interface{}
	if err := jsonexact.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse Gateway speech response metadata: %w", err)
	}
	return raw, nil
}
