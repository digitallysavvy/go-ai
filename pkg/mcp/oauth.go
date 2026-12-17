package mcp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ValidateOAuthState compares the state parameter returned in an OAuth callback
// against the state value that was originally sent in the authorization request.
//
// The comparison is performed with crypto/subtle.ConstantTimeCompare to prevent
// timing-based side-channel attacks. A mismatch indicates a possible CSRF attack
// and an error is returned.
//
// Usage in an authorization-code callback handler:
//
//	if err := ValidateOAuthState(returnedState, sentState); err != nil {
//	    http.Error(w, err.Error(), http.StatusBadRequest)
//	    return
//	}
func ValidateOAuthState(returnedState, sentState string) error {
	if subtle.ConstantTimeCompare([]byte(returnedState), []byte(sentState)) != 1 {
		return fmt.Errorf("mcp oauth: state parameter mismatch — possible CSRF attack")
	}
	return nil
}

// OAuthAuthorizationServerInformation pins the authorization server and token
// endpoint (and, when known, issuer) that issued stored OAuth credentials.
// Matches TS OAuthAuthorizationServerInformation (oauth.ts).
type OAuthAuthorizationServerInformation struct {
	Issuer                 string `json:"issuer,omitempty"`
	AuthorizationServerURL string `json:"authorization_server"`
	TokenEndpoint          string `json:"token_endpoint"`
}

// OAuthProtectedResourceMetadata is OAuth 2.0 Protected Resource Metadata used
// by MCP servers to advertise their resource identity and authorization servers.
type OAuthProtectedResourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers,omitempty"`
	// ScopesSupported lists the OAuth scopes the protected resource supports.
	// Used for scope selection precedence (TS selectScope, hash 1011e33).
	ScopesSupported []string `json:"scopes_supported,omitempty"`
}

// OAuthAuthorizationServerMetadata is OAuth/OIDC authorization server metadata.
type OAuthAuthorizationServerMetadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint,omitempty"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint,omitempty"`
	// AuthorizationResponseIssParameterSupported and ClientIDMetadataDocumentSupported
	// mirror TS OAuthMetadataSchema additions (hash 1f29230).
	AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported,omitempty"`
	ClientIDMetadataDocumentSupported          bool     `json:"client_id_metadata_document_supported,omitempty"`
	ScopesSupported                            []string `json:"scopes_supported,omitempty"`
	ResponseTypesSupported                     []string `json:"response_types_supported,omitempty"`
	GrantTypesSupported                        []string `json:"grant_types_supported,omitempty"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported,omitempty"`
	TokenEndpointAuthMethods                   []string `json:"token_endpoint_auth_methods_supported,omitempty"`
	JWKSURI                                    string   `json:"jwks_uri,omitempty"`
	SubjectTypesSupported                      []string `json:"subject_types_supported,omitempty"`
	IDTokenSigningAlgValues                    []string `json:"id_token_signing_alg_values_supported,omitempty"`
}

// OAuthDiscoveryURL is one authorization-server metadata endpoint candidate.
type OAuthDiscoveryURL struct {
	URL            string
	Type           string
	ExpectedIssuer string
}

// OAuthDiscoveryOptions configures MCP OAuth metadata discovery.
type OAuthDiscoveryOptions struct {
	ProtocolVersion     string
	ResourceMetadataURL string
	// HTTPClient is used for discovery requests; see AuthOptions.HTTPClient
	// for how requests to other origins are dialed.
	HTTPClient                     *http.Client
	ValidateAuthorizationServerURL func(serverURL string, authorizationServerURL string) error

	// TrustedOrigin is a developer-configured origin whose discovery hops skip
	// the SSRF guard in DiscoverAuthorizationServerMetadata (TS trustedOrigin).
	// It must never be derived from response data. See
	// TrustedOAuthAuthorizationServerOrigin.
	TrustedOrigin string
}

// CreateOAuthAuthorizationServerInformation creates the credential pin used by
// TS to ensure stored client/tokens are only reused with the authorization
// server metadata that originally issued them.
func CreateOAuthAuthorizationServerInformation(authorizationServerURL string, metadata *OAuthAuthorizationServerMetadata) (OAuthAuthorizationServerInformation, error) {
	authURL, err := url.Parse(authorizationServerURL)
	if err != nil {
		return OAuthAuthorizationServerInformation{}, err
	}
	tokenURL := authURL.ResolveReference(&url.URL{Path: "/token"})
	if metadata != nil && metadata.TokenEndpoint != "" {
		tokenURL, err = url.Parse(metadata.TokenEndpoint)
		if err != nil {
			return OAuthAuthorizationServerInformation{}, err
		}
	}
	issuer := authorizationServerURL
	if metadata != nil && metadata.Issuer != "" {
		issuer = metadata.Issuer
	}
	return OAuthAuthorizationServerInformation{
		Issuer:                 issuer,
		AuthorizationServerURL: oauthURLHref(authURL),
		TokenEndpoint:          oauthURLHref(tokenURL),
	}, nil
}

// AssertOAuthAuthorizationServerInformationMatches prevents rediscovered
// metadata from being used with credentials issued by a different AS/token
// endpoint. Issuer is compared only when both sides have one (matching TS
// assertAuthorizationServerInformationMatches, which tolerates older stored
// pins that predate the issuer field).
func AssertOAuthAuthorizationServerInformationMatches(stored, current OAuthAuthorizationServerInformation) error {
	if (stored.Issuer != "" && current.Issuer != "" && stored.Issuer != current.Issuer) ||
		normalizeOAuthURL(stored.AuthorizationServerURL) != normalizeOAuthURL(current.AuthorizationServerURL) ||
		normalizeOAuthURL(stored.TokenEndpoint) != normalizeOAuthURL(current.TokenEndpoint) {
		return &MCPClientOAuthError{
			Code:    OAuthErrorCodeAuthorizationServerMismatch,
			Message: "OAuth authorization server metadata does not match the metadata that issued the stored credentials",
		}
	}
	return nil
}

// SelectOAuthAuthorizationServerURL discovers protected resource metadata and
// returns its first authorization server, or the MCP server URL when PRM is not
// available. The optional validation hook runs before callers fetch AS metadata,
// matching TypeScript's OAuthClientProvider.validateAuthorizationServerURL.
func SelectOAuthAuthorizationServerURL(ctx context.Context, serverURL string, opts OAuthDiscoveryOptions) (string, *OAuthProtectedResourceMetadata, error) {
	metadata, err := DiscoverOAuthProtectedResourceMetadata(ctx, serverURL, opts)
	authServerURL := serverURL
	if err == nil {
		if len(metadata.AuthorizationServers) > 0 {
			authServerURL = metadata.AuthorizationServers[0]
		}
	} else if !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
		return "", nil, err
	}
	// An authorization server selected by response metadata is untrusted until
	// its target has passed the SSRF guard. A same-origin (or loopback-to-
	// loopback) server is already the developer-configured request target.
	if TrustedOAuthAuthorizationServerOrigin(serverURL, authServerURL) == "" {
		if err := assertSafeOAuthEndpoint(authServerURL, false); err != nil {
			return "", nil, err
		}
	}
	if opts.ValidateAuthorizationServerURL != nil {
		// a validator that panics rejects the URL (fail closed, like every
		// caller supplied approval or policy function) instead of unwinding
		// through the OAuth flow
		var verr error
		if f := guard.Call("authorization server URL validator", func() { verr = opts.ValidateAuthorizationServerURL(serverURL, authServerURL) }); f != nil {
			return "", nil, f
		} else if verr != nil {
			return "", nil, verr
		}
	}
	if err != nil {
		return authServerURL, nil, nil
	}
	return authServerURL, &metadata, nil
}

// AssertOAuthResourceMetadataURLSameOrigin rejects WWW-Authenticate
// resource_metadata URLs that would send discovery traffic away from the MCP
// server origin.
func AssertOAuthResourceMetadataURLSameOrigin(serverURL string, resourceMetadataURL string) error {
	if resourceMetadataURL == "" {
		return nil
	}
	server, err := url.Parse(serverURL)
	if err != nil {
		return err
	}
	resource, err := url.Parse(resourceMetadataURL)
	if err != nil {
		return err
	}
	if origin(server) != origin(resource) {
		return oauthClientError(fmt.Sprintf("OAuth protected resource metadata URL %s must have the same origin as the MCP server URL %s", resource.String(), origin(server)))
	}
	return nil
}

// ExtractResourceMetadataURL extracts RFC 9728 resource_metadata from a Bearer
// WWW-Authenticate header.
func ExtractResourceMetadataURL(resp *http.Response) (*url.URL, bool) {
	params := ExtractWWWAuthenticateParams(resp)
	return params.ResourceMetadataURL, params.ResourceMetadataURL != nil
}

// WWWAuthenticateParams is the subset of a Bearer WWW-Authenticate challenge
// this client understands, matching TS extractWWWAuthenticateParams
// (oauth.ts, hash 1011e33).
type WWWAuthenticateParams struct {
	ResourceMetadataURL *url.URL
	// Scope is the space-separated scope list requested by the challenge, if
	// present. Used with precedence challenge > PRM > client metadata by
	// SelectOAuthScope.
	Scope string
}

// ExtractWWWAuthenticateParams parses a Bearer WWW-Authenticate header for
// both the RFC 9728 resource_metadata URL and an RFC 6750 scope parameter,
// matching TS extractWWWAuthenticateParams (oauth.ts, hash 1011e33).
func ExtractWWWAuthenticateParams(resp *http.Response) WWWAuthenticateParams {
	if resp == nil {
		return WWWAuthenticateParams{}
	}
	// Fetch's Headers.get joins repeated header lines with ", " (a challenge
	// parameter on a later line is found just like one on the first) and
	// reads each byte as one character: a raw 0xA0 is a JS \s, and raw
	// UTF-8 in a scope or URL reads as Latin-1, as in TS.
	header := providerutils.FetchHeaderText(resp.Header, "WWW-Authenticate")
	if header == "" {
		return WWWAuthenticateParams{}
	}
	// TS: `const [type, scheme] = header.split(' ')`; the second
	// space-separated token must be non-empty ("Bearer  x" has an empty one).
	parts := strings.Split(header, " ")
	if len(parts) < 2 || parts[1] == "" || !strings.EqualFold(parts[0], "bearer") {
		return WWWAuthenticateParams{}
	}

	var out WWWAuthenticateParams
	if resourceMetadataURL := extractQuotedChallengeParam(header, "resource_metadata"); resourceMetadataURL != "" {
		if parsed, ok := parseOAuthURL(resourceMetadataURL); ok {
			out.ResourceMetadataURL = parsed
		}
	}
	out.Scope = extractQuotedChallengeParam(header, "scope")
	return out
}

// extractQuotedChallengeParam extracts `key="value"` from an HTTP challenge
// header (e.g. WWW-Authenticate), matching TS's per-param regex extraction in
// extractWWWAuthenticateParams.
func extractQuotedChallengeParam(header, key string) string {
	// TS: header.match(/(?:^|[,\s])key="([^"]*)"/i): the name must start the
	// header or follow a comma or JS whitespace (not be the tail of another
	// name), and matches case-insensitively. The header holds only runes up
	// to U+00FF (FetchHeaderText), so Go's (?i) fold of s to U+017F cannot
	// apply.
	re := regexp.MustCompile(`(?i)(?:^|[,` + providerutils.JSRegexpSpaceChars + `])` + regexp.QuoteMeta(key) + `="([^"]*)"`)
	if m := re.FindStringSubmatch(header); m != nil {
		return m[1]
	}
	return ""
}

// DiscoverOAuthProtectedResourceMetadata discovers MCP protected resource
// metadata using the same path-aware well-known and root fallback as TS.
func DiscoverOAuthProtectedResourceMetadata(ctx context.Context, serverURL string, opts OAuthDiscoveryOptions) (OAuthProtectedResourceMetadata, error) {
	client := opts.HTTPClient
	protocolVersion := opts.ProtocolVersion
	if protocolVersion == "" {
		// TS defaults to LATEST_PROTOCOL_VERSION (oauth.ts 545 / 706), the
		// modern version, not the legacy ProtocolVersion alias.
		protocolVersion = LatestProtocolVersion
	}
	metadataURL, err := protectedResourceMetadataURL(serverURL, opts.ResourceMetadataURL)
	if err != nil {
		return OAuthProtectedResourceMetadata{}, err
	}
	// The configured MCP server is trusted as a request target. Redirects
	// crossing its origin are still validated before they are followed.
	trustedOrigin := ""
	if server, err := url.Parse(serverURL); err == nil && server.Scheme != "" && server.Host != "" {
		trustedOrigin = origin(server)
	}
	resp, err := oauthMetadataGET(ctx, client, metadataURL, protocolVersion, trustedOrigin)
	if err != nil {
		return OAuthProtectedResourceMetadata{}, err
	}
	if opts.ResourceMetadataURL == "" && shouldAttemptOAuthFallback(resp, metadataURL, serverURL) {
		closeResponse(resp)
		rootURL, err := url.Parse(serverURL)
		if err != nil {
			return OAuthProtectedResourceMetadata{}, err
		}
		resp, err = oauthMetadataGET(ctx, client, rootURL.ResolveReference(&url.URL{Path: "/.well-known/oauth-protected-resource"}).String(), protocolVersion, trustedOrigin)
		if err != nil {
			return OAuthProtectedResourceMetadata{}, err
		}
	}
	if resp == nil || resp.StatusCode == http.StatusNotFound {
		closeResponse(resp)
		return OAuthProtectedResourceMetadata{}, fmt.Errorf("Resource server does not implement OAuth 2.0 Protected Resource Metadata.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return OAuthProtectedResourceMetadata{}, fmt.Errorf("HTTP %d trying to load well-known OAuth protected resource metadata.", resp.StatusCode) //nolint:staticcheck // matches TS SDK's exact error text
	}
	rawBody, err := readLimitedOAuthBody(resp)
	if err != nil {
		return OAuthProtectedResourceMetadata{}, err
	}
	var prmFields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &prmFields); err != nil {
		return OAuthProtectedResourceMetadata{}, err
	}
	if err := checkOAuthOptionalFields(prmFields, oauthPRMFieldRules); err != nil {
		return OAuthProtectedResourceMetadata{}, fmt.Errorf("invalid OAuth protected resource metadata: %w", err)
	}
	var metadata OAuthProtectedResourceMetadata
	// TS `await response.json()` (oauth.ts 605): plain JSON.parse keeps a
	// __proto__ key.
	if err := jsonexact.UnmarshalPlain(rawBody, &metadata); err != nil {
		return OAuthProtectedResourceMetadata{}, err
	}
	if err := validateOAuthProtectedResourceMetadata(metadata); err != nil {
		return OAuthProtectedResourceMetadata{}, err
	}
	return metadata, nil
}

// BuildAuthorizationServerDiscoveryURLs returns TS-equivalent OAuth/OIDC
// metadata candidates in priority order.
func BuildAuthorizationServerDiscoveryURLs(authorizationServerURL string) ([]OAuthDiscoveryURL, error) {
	parsed, err := url.Parse(authorizationServerURL)
	if err != nil {
		return nil, err
	}
	rawPath := parsed.EscapedPath()
	hasPath := parsed.Path != "" && parsed.Path != "/"
	// TS reads url.pathname, which the WHATWG parser normalizes (a backslash
	// in a special-scheme path is a slash); new URL throws when it cannot
	// parse, and so does this.
	whatwg, werr := urlnorm.Parse(authorizationServerURL)
	if werr != nil {
		return nil, werr
	}
	if whatwg.IsSpecial() {
		rawPath = whatwg.Pathname()
		hasPath = rawPath != "/"
	}
	rootIssuer := origin(parsed)
	if !hasPath {
		return []OAuthDiscoveryURL{
			{URL: rootIssuer + "/.well-known/oauth-authorization-server", Type: "oauth", ExpectedIssuer: rootIssuer},
			{URL: rootIssuer + "/.well-known/openid-configuration", Type: "oidc", ExpectedIssuer: rootIssuer},
		}, nil
	}
	pathname := strings.TrimSuffix(rawPath, "/")
	pathIssuer := rootIssuer + pathname
	// Build candidates by string concatenation onto the origin (never by
	// resolving the path as a URL reference): a path beginning with // would
	// otherwise replace the authorization server host (TS #22248).
	return []OAuthDiscoveryURL{
		{URL: rootIssuer + "/.well-known/oauth-authorization-server" + pathname, Type: "oauth", ExpectedIssuer: pathIssuer},
		{URL: rootIssuer + "/.well-known/oauth-authorization-server", Type: "oauth", ExpectedIssuer: rootIssuer},
		{URL: rootIssuer + "/.well-known/openid-configuration" + pathname, Type: "oidc", ExpectedIssuer: pathIssuer},
		{URL: rootIssuer + pathname + "/.well-known/openid-configuration", Type: "oidc", ExpectedIssuer: pathIssuer},
	}, nil
}

// DiscoverAuthorizationServerMetadata discovers OAuth/OIDC authorization server
// metadata and validates the issuer against the discovery URL, matching TS.
func DiscoverAuthorizationServerMetadata(ctx context.Context, authorizationServerURL string, opts OAuthDiscoveryOptions) (*OAuthAuthorizationServerMetadata, error) {
	client := opts.HTTPClient
	protocolVersion := opts.ProtocolVersion
	if protocolVersion == "" {
		// TS defaults to LATEST_PROTOCOL_VERSION (oauth.ts 545 / 706), the
		// modern version, not the legacy ProtocolVersion alias.
		protocolVersion = LatestProtocolVersion
	}
	urls, err := BuildAuthorizationServerDiscoveryURLs(authorizationServerURL)
	if err != nil {
		return nil, err
	}
	// Check every candidate before any request so discovery cannot bypass an
	// application's authorization server validation by changing the origin
	// (TS #22248).
	serverURL, err := url.Parse(authorizationServerURL)
	if err != nil {
		return nil, err
	}
	for _, candidate := range urls {
		candidateURL, perr := url.Parse(candidate.URL)
		if perr != nil || origin(candidateURL) != origin(serverURL) {
			return nil, &MCPClientOAuthError{Message: "OAuth discovery URL changed authorization-server origin"}
		}
	}
	for _, candidate := range urls {
		resp, err := oauthMetadataGET(ctx, client, candidate.URL, protocolVersion, opts.TrustedOrigin)
		if err != nil {
			return nil, err
		}
		if resp == nil {
			continue
		}
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			closeResponse(resp)
			if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError {
				continue
			}
			label := "OAuth"
			if candidate.Type == "oidc" {
				label = "OpenID provider"
			}
			return nil, fmt.Errorf("HTTP %d trying to load %s metadata from %s", resp.StatusCode, label, candidate.URL)
		}
		rawBody, bodyErr := readLimitedOAuthBody(resp)
		resp.Body.Close() //nolint:errcheck
		if bodyErr != nil {
			return nil, bodyErr
		}
		var asFields map[string]json.RawMessage
		if err := json.Unmarshal(rawBody, &asFields); err != nil {
			return nil, err
		}
		typeRules := oauthASOAuthFieldRules
		if candidate.Type == "oidc" {
			typeRules = oauthASOIDCFieldRules
		}
		if err := checkOAuthOptionalFields(asFields, oauthASCommonFieldRules, typeRules); err != nil {
			return nil, fmt.Errorf("invalid authorization server metadata: %w", err)
		}
		var metadata OAuthAuthorizationServerMetadata
		// TS `await response.json()` (oauth.ts 754 / 759): plain JSON.parse
		// keeps a __proto__ key.
		if err := jsonexact.UnmarshalPlain(rawBody, &metadata); err != nil {
			return nil, err
		}
		// TS issuer is z.string(): present-but-empty passes the schema and is
		// then rejected by the issuer match below.
		if err := validateOAuthAuthorizationServerMetadataIssuer(metadata, candidate.Type, isJSONString(asFields["issuer"])); err != nil {
			return nil, err
		}
		if !oauthIssuerMatches(metadata.Issuer, candidate.ExpectedIssuer) {
			return nil, oauthClientError(fmt.Sprintf("OAuth authorization server metadata issuer %s does not match expected issuer %s", metadata.Issuer, candidate.ExpectedIssuer))
		}
		if candidate.Type == "oidc" && !containsOAuthString(metadata.CodeChallengeMethodsSupported, "S256") {
			return nil, fmt.Errorf("Incompatible OIDC provider at %s: does not support S256 code challenge method required by MCP specification", candidate.URL) //nolint:staticcheck // matches TS SDK's exact error text
		}
		return &metadata, nil
	}
	return nil, nil
}

func protectedResourceMetadataURL(serverURL, explicit string) (string, error) {
	if explicit != "" {
		parsed, err := url.Parse(explicit)
		if err != nil {
			return "", err
		}
		return parsed.String(), nil
	}
	server, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	// WHATWG pathname keeps percent-encoding (%2F stays %2F), so the encoded
	// path is carried over rather than the decoded one.
	rawPath := "/.well-known/oauth-protected-resource" + strings.TrimSuffix(server.EscapedPath(), "/")
	decoded, err := url.PathUnescape(rawPath)
	if err != nil {
		return "", err
	}
	server.Path = decoded
	server.RawPath = rawPath
	return server.String(), nil
}

// oauthIssuerMatches accepts an exact issuer match, or a trailing slash on an
// origin-only expected issuer (TS assertMetadataIssuerMatches, 809e922).
func oauthIssuerMatches(issuer, expected string) bool {
	if issuer == expected {
		return true
	}
	parsed, err := url.Parse(expected)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return false
	}
	return expected == origin(parsed) && issuer == expected+"/"
}

func shouldAttemptOAuthFallback(resp *http.Response, _ string, serverURL string) bool {
	// TS shouldAttemptFallback: `!response || (4xx && pathname !== '/')`; a
	// transport failure is retried at the root even for a root server URL.
	if resp == nil {
		return true
	}
	server, err := url.Parse(serverURL)
	if err != nil {
		return false
	}
	if server.Path == "" || server.Path == "/" {
		return false
	}
	return (resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError)
}

func closeResponse(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		drainBody(resp.Body)
		resp.Body.Close() //nolint:errcheck
	}
}

func normalizeOAuthURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return oauthURLHref(parsed)
}

// origin mirrors the WHATWG URL.origin serialization the TS SDK relies on:
// lower-case scheme and host, with a default port (80 for http, 443 for
// https) dropped.
func origin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// oauthURLHref approximates the WHATWG URL.href that TS normalizeUrl relies
// on for hierarchical URLs: an empty path becomes "/" (also before a query or
// fragment), the host is lower-cased and a default port is dropped.
func oauthURLHref(u *url.URL) string {
	if u.Host == "" {
		return u.String()
	}
	c := *u
	if c.Path == "" {
		c.Path = "/"
	}
	host := strings.ToLower(c.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	scheme, port := strings.ToLower(c.Scheme), c.Port()
	if port != "" && (scheme != "http" || port != "80") && (scheme != "https" || port != "443") {
		host += ":" + port
	}
	c.Host = host
	return c.String()
}

func containsOAuthString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func validateOAuthProtectedResourceMetadata(metadata OAuthProtectedResourceMetadata) error {
	if metadata.Resource == "" {
		return fmt.Errorf("OAuth protected resource metadata missing required resource")
	}
	if !isAbsoluteOAuthURL(metadata.Resource) {
		return fmt.Errorf("OAuth protected resource metadata resource must be a valid URL")
	}
	for _, server := range metadata.AuthorizationServers {
		if !isWebOAuthURL(server) {
			return fmt.Errorf("OAuth protected resource metadata authorization server must be a valid URL")
		}
	}
	return nil
}

func validateOAuthAuthorizationServerMetadata(metadata OAuthAuthorizationServerMetadata, metadataType string) error {
	return validateOAuthAuthorizationServerMetadataIssuer(metadata, metadataType, metadata.Issuer != "")
}

func validateOAuthAuthorizationServerMetadataIssuer(metadata OAuthAuthorizationServerMetadata, metadataType string, issuerPresent bool) error {
	if !issuerPresent {
		return fmt.Errorf("OAuth authorization server metadata missing required issuer")
	}
	if metadata.AuthorizationEndpoint == "" {
		return fmt.Errorf("OAuth authorization server metadata missing required authorization_endpoint")
	}
	if !isWebOAuthURL(metadata.AuthorizationEndpoint) {
		return fmt.Errorf("OAuth authorization server metadata authorization_endpoint must be a valid URL")
	}
	if metadata.TokenEndpoint == "" {
		return fmt.Errorf("OAuth authorization server metadata missing required token_endpoint")
	}
	if !isWebOAuthURL(metadata.TokenEndpoint) {
		return fmt.Errorf("OAuth authorization server metadata token_endpoint must be a valid URL")
	}
	// zod z.array(...) requires the key but accepts an empty array, so only
	// an absent (nil) slice is invalid.
	if metadata.ResponseTypesSupported == nil {
		return fmt.Errorf("OAuth authorization server metadata missing required response_types_supported")
	}
	if metadata.RegistrationEndpoint != "" {
		if !isWebOAuthURL(metadata.RegistrationEndpoint) {
			return fmt.Errorf("OAuth authorization server metadata registration_endpoint must be a valid URL")
		}
	}
	if metadataType == "oidc" {
		if metadata.JWKSURI == "" {
			return fmt.Errorf("OpenID provider metadata missing required jwks_uri")
		}
		if !isWebOAuthURL(metadata.JWKSURI) {
			return fmt.Errorf("OpenID provider metadata jwks_uri must be a valid URL")
		}
		if metadata.SubjectTypesSupported == nil {
			return fmt.Errorf("OpenID provider metadata missing required subject_types_supported")
		}
		if metadata.IDTokenSigningAlgValues == nil {
			return fmt.Errorf("OpenID provider metadata missing required id_token_signing_alg_values_supported")
		}
	}
	return nil
}

// oauthURLCleanup mirrors the WHATWG URL parser's input cleanup: leading and
// trailing C0 controls and spaces are stripped and tabs/newlines removed.
var oauthURLCleanup = strings.NewReplacer("\t", "", "\n", "", "\r", "")

func parseOAuthURL(raw string) (*url.URL, bool) {
	cleaned := oauthURLCleanup.Replace(strings.Trim(raw, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f "))
	parsed, err := url.Parse(cleaned)
	if err != nil || parsed.Scheme == "" {
		return nil, false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "ws", "wss", "ftp":
		// Special schemes need a host; Go keeps "http:host" as an opaque URL
		// that WHATWG reads as http://host/.
		if parsed.Host == "" && parsed.Opaque == "" {
			return nil, false
		}
	}
	return parsed, true
}

// isAbsoluteOAuthURL is TS z.string().url(): anything `new URL(value)`
// accepts, so a host-less custom scheme such as com.example.app:/callback (an
// RFC 8252 native redirect URI) is valid.
func isAbsoluteOAuthURL(raw string) bool {
	_, ok := parseOAuthURL(raw)
	return ok
}

// isSafeOAuthURL is TS SafeUrlSchema: a parseable absolute URL that does not
// use the javascript:, data: or vbscript: scheme (javascript://host/%0a... has
// a host and would otherwise pass).
func isSafeOAuthURL(raw string) bool {
	parsed, ok := parseOAuthURL(raw)
	if !ok {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "javascript", "data", "vbscript":
		return false
	}
	return true
}

// isWebOAuthURL is isSafeOAuthURL as an allow list: a parseable absolute http
// or https URL. It guards the metadata URLs (authorization servers, the
// authorization, token and registration endpoints, jwks_uri), which are
// fetched or opened by the host application and which RFC 8414 requires to be
// https. TS refuses only the javascript:, data: and vbscript: schemes there,
// so file:, blob:, intent: or ms-msdt: URLs pass (round 116). Redirect URIs
// keep isSafeOAuthURL: a native app's custom scheme is valid for them.
func isWebOAuthURL(raw string) bool {
	parsed, ok := parseOAuthURL(raw)
	if !ok {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return true
	}
	return false
}

// oauthClientError builds the TS MCPClientOAuthError for a client-side OAuth
// check. v0.5.2 returned a *MCPClientError for these, so that error is kept
// as the cause: errors.As matches both *MCPClientOAuthError (TS parity) and
// *MCPClientError (existing callers).
func oauthClientError(message string) error {
	return &MCPClientOAuthError{Message: message, Cause: NewMCPClientError(0, message, nil)}
}
