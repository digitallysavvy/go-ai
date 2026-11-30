package deepgram

import (
	"regexp"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// deepgramAuthorizationPattern is /^(Token|Bearer) (\S+)$/i as JavaScript runs
// it: the /i flag folds ASCII letters only (Go's (?i) also folds U+212A KELVIN
// SIGN to k), and \S excludes every JavaScript whitespace and line terminator
// (Go's \S excludes ASCII whitespace only, and not \v).
var deepgramAuthorizationPattern = regexp.MustCompile(`^([Tt][Oo][Kk][Ee][Nn]|[Bb][Ee][Aa][Rr][Ee][Rr]) ([^\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+)$`)

// websocketHandshake is TS resolveDeepgramWebSocketAuth, shared by every
// Deepgram WebSocket (Nova and Flux transcription, speech streaming). It
// resolves the handshake headers (provider headers, then call headers, names
// lower-cased) and the credential subprotocols [scheme, token] from the
// authorization header, which must use the Token or Bearer scheme. The
// credential is never put in the URL. No authorization header at all gives
// nil protocols.
func (p *Provider) websocketHandshake(callHeaders map[string]string) (map[string]string, []string, error) {
	cfg := p.config
	auth, err := providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "DEEPGRAM_API_KEY", "Deepgram", "Authorization", "Token ")
	if err != nil {
		return nil, nil, err
	}
	providerHeaders := version.WithUserAgentSuffix(internalhttp.MergeHeaders(auth, cfg.Headers), version.ProviderUserAgent("deepgram"))
	headers := map[string]string{}
	for _, source := range []map[string]string{providerHeaders, callHeaders} {
		for name, value := range source {
			headers[providerutils.JSToLower(name)] = value
		}
	}
	authorization, hasAuthorization := headers["authorization"]
	if !hasAuthorization {
		return headers, nil, nil
	}
	// TS new Headers(...).get('authorization') normalizes the value: leading
	// and trailing HTTP whitespace (tab, LF, CR, space) is removed.
	credentials := deepgramAuthorizationPattern.FindStringSubmatch(strings.Trim(authorization, "\t\n\r "))
	if credentials == nil {
		return nil, nil, providererrors.NewArgumentError("headers", "Deepgram streaming authorization must use the Token or Bearer scheme.", nil)
	}
	return headers, []string{providerutils.JSToLower(credentials[1]), credentials[2]}, nil
}

// streamingHandshake keeps the transcription stream's call form; it is
// websocketHandshake on the model's provider.
func (m *TranscriptionModel) streamingHandshake(callHeaders map[string]string) (map[string]string, []string, error) {
	return m.provider.websocketHandshake(callHeaders)
}
