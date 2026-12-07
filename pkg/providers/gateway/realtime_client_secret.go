package gateway

import (
	"bytes"
	"context"
	"fmt"
	"net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type MintRealtimeClientSecretParams struct {
	ModelID             string
	ExpiresAfterSeconds *int
	// RouteKind binds the minted token to a WebSocket surface. It is omitted
	// (empty) for realtime, the Gateway default, so older Gateway
	// deployments keep accepting realtime mints. Set to "transcription" via
	// GetTranscriptionToken to mint a transcription-bound secret.
	RouteKind string
}

type RealtimeClientSecret struct {
	Token     string
	ExpiresAt *int64
}

func (p *Provider) MintRealtimeClientSecret(ctx context.Context, params MintRealtimeClientSecretParams) (*RealtimeClientSecret, error) {
	token, authMethod, err := p.authResolver(ctx)
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{"model": params.ModelID}
	if params.RouteKind != "" {
		body["routeKind"] = params.RouteKind
	}
	if params.ExpiresAfterSeconds != nil {
		body["expiresIn"] = *params.ExpiresAfterSeconds
	}
	// TS JSON.stringify of the literal: model, routeKind, expiresIn.
	data := []byte(providerutils.StringifyOrdered(body, map[string][]string{"": {"model", "routeKind", "expiresIn"}}))
	endpoint, err := gatewayOriginURL(p.baseURL, "/v1/realtime/client-secrets")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// TS postJsonToApi: {'Content-Type': 'application/json', ...headers}, so
	// a custom Content-Type wins. createAuthHeaders: Authorization and the
	// auth method come first and the provider's custom headers are spread
	// after them, so a custom header of the same name wins. postJsonToApi
	// then tags the user-agent with the runtime.
	req.Header.Set("Content-Type", "application/json")
	for k, v := range providerutils.WithUserAgentSuffix(mergeHeadersFold(map[string]string{
		"Authorization":          fmt.Sprintf("Bearer %s", token),
		"ai-gateway-auth-method": authMethod,
	}, p.headers), providerutils.RuntimeEnvironmentUserAgent()) {
		req.Header.Set(k, v)
	}

	httpClient := internalhttp.DefaultHTTPClient
	if p.config.HTTPClient != nil {
		httpClient = p.config.HTTPClient
	}
	resp, err := internalhttp.WithFetchRedirects(httpClient).Do(req)
	if err != nil {
		if isGatewayCallerCancellation(ctx, err) {
			return nil, err
		}
		return nil, p.gatewayUnknownError(err)
	}
	defer resp.Body.Close() //nolint:errcheck

	// TS createJsonResponseHandler reads the body with the 2 GiB limit.
	responseBody, err := fileutil.ReadResponseWithSizeLimit(resp, req.URL.String(), fileutil.DefaultMaxDownloadSize)
	if err != nil {
		if isGatewayCallerCancellation(ctx, err) {
			return nil, err
		}
		return nil, p.gatewayUnknownError(err)
	}
	response := internalhttp.ResponseFromRaw(resp, responseBody)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, p.gatewayAPIErrorWithAuthMethod(response, authMethod)
	}
	// TS gatewayClientSecretResponseSchema: token is z.string() (an empty
	// string passes) and expiresAt z.number().nullish() (read as float64 so
	// a fractional value parses; truncated into the v0.5.2 *int64, S1).
	var parsed struct {
		Token     *string  `json:"token"`
		ExpiresAt *float64 `json:"expiresAt"`
	}
	decodedBody := []byte(textdecode.UTF8(response.Body))
	if err := jsonexact.Unmarshal(decodedBody, &parsed); err != nil || parsed.Token == nil {
		// TS createJsonResponseHandler(gatewayClientSecretResponseSchema):
		// the APICallError "Invalid JSON response" with the response status,
		// turned into a GatewayResponseError by asGatewayError.
		pe := providerutils.InvalidJSONResponseError("gateway", resp.StatusCode, resp.Header, decodedBody, nil)
		return nil, gatewayerrors.CreateGatewayErrorFromResponse(decodedBody, resp.StatusCode, "Gateway request failed", pe, authMethod)
	}
	secret := &RealtimeClientSecret{Token: *parsed.Token}
	if parsed.ExpiresAt != nil {
		expiresAt := int64(*parsed.ExpiresAt)
		secret.ExpiresAt = &expiresAt
	}
	return secret, nil
}

// gatewayOriginURL is TS `new URL(path, baseURL).toString()` for an absolute
// path: the base URL's scheme, credentials, host and port (WHATWG
// serialization) with path, and the TypeError "Invalid URL" for a base URL
// that does not parse.
func gatewayOriginURL(baseURL string, path string) (string, error) {
	base, err := urlnorm.Parse(baseURL)
	if err != nil {
		return "", err
	}
	u, err := base.ResolvePath(path)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}
