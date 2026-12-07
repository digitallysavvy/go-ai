package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// AuthResult is the outcome of Auth: AUTHORIZED means valid tokens are now
// stored (nothing further required of the caller); REDIRECT means the caller
// must complete redirectToAuthorization before Auth can be called again with
// the resulting authorization code. Matches TS AuthResult (oauth.ts).
type AuthResult string

const (
	AuthResultAuthorized AuthResult = "AUTHORIZED"
	AuthResultRedirect   AuthResult = "REDIRECT"
)

// AuthOptions configures a call to Auth, matching TS auth()'s options
// (oauth.ts). Set HasAuthorizationCode (and AuthorizationCode/CallbackState/
// CallbackIssuer) when completing an authorization-code callback; leave it
// false to check for/refresh existing tokens or start a new authorization.
type AuthOptions struct {
	ServerURL string

	HasAuthorizationCode bool
	AuthorizationCode    string
	CallbackState        string
	// CallbackIssuer is the `iss` parameter from the authorization response,
	// validated against the pinned issuer when present (hash 1f29230).
	CallbackIssuer string
	// HasCallbackIssuer marks the `iss` parameter as present even when its
	// value is empty (`?iss=`). TS validates `callbackIssuer != null`, so an
	// empty value is rejected unless it equals the expected issuer.
	HasCallbackIssuer bool

	// Scope is an explicit scope override, typically extracted from a 401
	// challenge via ExtractWWWAuthenticateParams (hash 1011e33).
	Scope               string
	ResourceMetadataURL *url.URL

	HTTPClient *http.Client
}

// Auth drives one step of the OAuth 2.1 authorization_code + PKCE flow for an
// MCP server, matching TS auth() (oauth.ts). On invalid_client/
// unauthorized_client it retries once after invalidating credentials, but
// only when the current client information came from Dynamic Client
// Registration (hash 7fc2bc1: a pre-registered client is never silently
// replaced) and no authorization code is in flight. On invalid_grant from a
// refresh it retries once after invalidating the refreshed tokens; an
// invalid_grant from an authorization-code exchange is returned as-is.
func Auth(ctx context.Context, provider OAuthClientProvider, options AuthOptions) (AuthResult, error) {
	// a call made from inside a provider callback of a shared flight (the
	// callback passes its ctx on) is an ordinary Auth call: it is not gated
	// by, and cannot deadlock on, the flight's callback gate
	return authRun(unmarkFlight(ctx), provider, options)
}

// authRun is Auth for the context it is given: the transports' shared flight
// calls it with its marked context.
func authRun(ctx context.Context, provider OAuthClientProvider, options AuthOptions) (AuthResult, error) {
	refreshAttempt := &oauthRefreshAttempt{}
	result, err := authInternal(ctx, provider, options, refreshAttempt, nil)
	if err == nil {
		return result, nil
	}

	if IsInvalidClientError(err) || IsUnauthorizedClientError(err) {
		// TS short-circuits: with an authorization code in flight the original
		// error is thrown without asking the provider anything.
		if options.HasAuthorizationCode {
			return "", err
		}
		dynamic := false
		if reporter, ok := provider.(OAuthDynamicRegistrationReporter); ok {
			var reporterErr error
			dynamic, reporterErr = reporter.IsClientInformationDynamicallyRegistered(ctx)
			if reporterErr != nil {
				return "", reporterErr
			}
		}
		if !dynamic {
			// Return the original invalid_client/unauthorized_client error
			// (not the reporter's own nil error) so the caller sees why
			// authorization failed.
			return "", err
		}
		if invalidator, ok := provider.(OAuthCredentialInvalidator); ok {
			if ierr := gatedCallback(ctx, func() error { return invalidator.InvalidateCredentials(ctx, OAuthInvalidateAll) }); ierr != nil {
				return "", ierr
			}
		}
		return authInternal(ctx, provider, options, nil, nil)
	}

	if IsInvalidGrantError(err) && refreshAttempt.tokens != nil {
		// Only invalidate the tokens used by a failed refresh, identifying
		// exactly which (now stale) generation was attempted so a provider
		// sharing storage across clients can atomically delete only that
		// generation, preserving a concurrent refresh's newer tokens (hash
		// 4d0500e). An invalid_grant from an authorization-code exchange
		// does not indicate that existing tokens are invalid, so the error
		// propagates without invalidating credentials or retrying (TS
		// #22055).
		// Keep the binding validated before the refresh, even when deleting
		// the rejected tokens removes the provider's only copy of it (TS
		// #23579).
		retryASInfo := oauthASInfoFromCredentials(refreshAttempt.tokens.Issuer, refreshAttempt.tokens.AuthorizationServer, refreshAttempt.tokens.TokenEndpoint)
		if ierr := invalidateOAuthTokens(ctx, provider, refreshAttempt.tokens); ierr != nil {
			return "", ierr
		}
		return authInternal(ctx, provider, options, nil, retryASInfo)
	}

	return "", err
}

// oauthRefreshAttempt records the token generation a refresh attempt used,
// matching TS auth()'s closure-captured `refreshAttempt` object (hash
// 4d0500e). It lets Auth identify the stale tokens for conditional
// invalidation when the authorization server rejects the refresh with
// invalid_grant.
type oauthRefreshAttempt struct {
	tokens *OAuthTokens
}

// invalidateOAuthTokens invalidates stored OAuth tokens, matching TS
// provider.invalidateCredentials('tokens', context?). When tokens is
// non-nil and the provider implements OAuthTokenInvalidator, the specific
// token generation is passed through so providers sharing storage across
// clients can atomically compare-and-delete only that generation.
// Otherwise it falls back to the unconditional OAuthCredentialInvalidator
// form.
func invalidateOAuthTokens(ctx context.Context, provider OAuthClientProvider, tokens *OAuthTokens) error {
	if tokens != nil {
		if invalidator, ok := provider.(OAuthTokenInvalidator); ok {
			return gatedCallback(ctx, func() error { return invalidator.InvalidateCredentialsForTokens(ctx, *tokens) })
		}
	}
	if invalidator, ok := provider.(OAuthCredentialInvalidator); ok {
		return gatedCallback(ctx, func() error { return invalidator.InvalidateCredentials(ctx, OAuthInvalidateTokens) })
	}
	return nil
}

func authInternal(ctx context.Context, provider OAuthClientProvider, options AuthOptions, refreshAttempt *oauthRefreshAttempt, retryASInfo *OAuthAuthorizationServerInformation) (AuthResult, error) {
	if options.ResourceMetadataURL != nil {
		if err := AssertOAuthResourceMetadataURLSameOrigin(options.ServerURL, options.ResourceMetadataURL.String()); err != nil {
			return "", err
		}
	}

	var resourceMetadata *OAuthProtectedResourceMetadata
	var authorizationServerURL string
	discoveryOpts := OAuthDiscoveryOptions{HTTPClient: options.HTTPClient}
	if options.ResourceMetadataURL != nil {
		discoveryOpts.ResourceMetadataURL = options.ResourceMetadataURL.String()
	}
	if metadata, err := DiscoverOAuthProtectedResourceMetadata(ctx, options.ServerURL, discoveryOpts); err == nil {
		resourceMetadata = &metadata
		if len(metadata.AuthorizationServers) > 0 {
			authorizationServerURL = metadata.AuthorizationServers[0]
		}
	}

	// A callback may not carry the original PRM URL from the authentication
	// challenge. Reuse the authorization server pinned before redirecting when
	// rediscovery does not select one (hash df91a09).
	var clientInformation *OAuthClientInformation
	var callbackASInfo *OAuthAuthorizationServerInformation
	if options.HasAuthorizationCode {
		info, err := provider.ClientInformation(ctx)
		if err != nil {
			return "", err
		}
		clientInformation = info
		if clientInformation != nil {
			asInfo, err := getStoredOAuthAuthorizationServerInformation(ctx, provider, clientInformation, nil)
			if err != nil {
				return "", err
			}
			callbackASInfo = asInfo
		}
	}

	if authorizationServerURL == "" {
		if callbackASInfo != nil {
			authorizationServerURL = callbackASInfo.AuthorizationServerURL
		} else {
			authorizationServerURL = options.ServerURL
		}
	}

	parsedServerURL, err := url.Parse(options.ServerURL)
	if err != nil {
		return "", err
	}
	parsedASURL, err := url.Parse(authorizationServerURL)
	if err != nil {
		return "", err
	}
	trustedASOrigin := ""
	if origin(parsedASURL) == origin(parsedServerURL) ||
		(isOAuthLoopbackHost(parsedServerURL.Hostname()) && isOAuthLoopbackHost(parsedASURL.Hostname())) {
		trustedASOrigin = origin(parsedASURL)
	}
	// An authorization server selected by response metadata is untrusted until
	// its target has passed the SSRF guard. A same-origin (or loopback-to-
	// loopback) server is already the developer-configured request target.
	if trustedASOrigin == "" {
		if err := assertSafeOAuthEndpoint(authorizationServerURL, false); err != nil {
			return "", err
		}
	}

	resource, err := SelectOAuthResourceURL(ctx, options.ServerURL, provider, resourceMetadata)
	if err != nil {
		return "", err
	}

	if validator, ok := provider.(OAuthAuthorizationServerURLValidator); ok {
		// a validator that panics rejects the URL (fail closed)
		var verr error
		if f := guard.Call("authorization server URL validator", func() {
			verr = validator.ValidateAuthorizationServerURL(ctx, options.ServerURL, authorizationServerURL)
		}); f != nil {
			return "", f
		} else if verr != nil {
			return "", verr
		}
	}

	metadata, err := DiscoverAuthorizationServerMetadata(ctx, authorizationServerURL, OAuthDiscoveryOptions{
		HTTPClient:    options.HTTPClient,
		TrustedOrigin: trustedASOrigin,
	})
	if err != nil {
		return "", err
	}
	currentASInfo, err := CreateOAuthAuthorizationServerInformation(authorizationServerURL, metadata)
	if err != nil {
		return "", err
	}

	if retryASInfo != nil {
		if err := AssertOAuthAuthorizationServerInformationMatches(*retryASInfo, currentASInfo); err != nil {
			return "", err
		}
	}

	clientMetadata := provider.ClientMetadata()
	selectedScope := SelectOAuthScope(options.Scope, resourceMetadata, clientMetadata)

	if !options.HasAuthorizationCode {
		info, err := provider.ClientInformation(ctx)
		if err != nil {
			return "", err
		}
		clientInformation = info
	}

	var tokens *OAuthTokens
	if !options.HasAuthorizationCode {
		tokens, err = provider.Tokens(ctx)
		if err != nil {
			return "", err
		}
	}

	if clientInformation != nil {
		// A flow pin must never override the issuer attached to the
		// credentials (TS #23579).
		if clientInformation.Issuer != "" && clientInformation.Issuer != currentASInfo.Issuer {
			return "", &MCPClientOAuthError{
				Code:    OAuthErrorCodeAuthorizationServerMismatch,
				Message: "OAuth authorization server does not match the issuer of the client credentials",
			}
		}
		if info := oauthASInfoFromCredentials(clientInformation.Issuer, clientInformation.AuthorizationServer, clientInformation.TokenEndpoint); info != nil {
			if err := AssertOAuthAuthorizationServerInformationMatches(*info, currentASInfo); err != nil {
				return "", err
			}
		}

		storedASInfo := callbackASInfo
		if storedASInfo == nil {
			storedASInfo, err = getStoredOAuthAuthorizationServerInformation(ctx, provider, clientInformation, tokens)
			if err != nil {
				return "", err
			}
		}
		if storedASInfo == nil {
			storedASInfo = retryASInfo
		}
		if storedASInfo != nil {
			if err := AssertOAuthAuthorizationServerInformationMatches(*storedASInfo, currentASInfo); err != nil {
				return "", err
			}
		}

		// Do not turn an MCP server's choice of authorization server into a
		// trust binding for an existing secret. Dynamic registration below
		// binds newly issued credentials.
		_, customAuth := provider.(OAuthClientAuthenticator)
		if (clientInformation.ClientSecret != "" || customAuth) && clientInformation.Issuer == "" && storedASInfo == nil {
			return "", &MCPClientOAuthError{
				Code:    OAuthErrorCodeAuthorizationServerMismatch,
				Message: "OAuth client credentials must be bound to an authorization server: configure their issuer or store authorization server information",
			}
		}
	}

	// Resolve the existing token's binding before registration can create a
	// new one (TS dc0f7f243d): an unbound refresh token must never inherit
	// the binding of a client registered below.
	var refreshASInfo *OAuthAuthorizationServerInformation
	if tokens != nil && tokens.RefreshToken != "" {
		refreshASInfo, err = getStoredOAuthAuthorizationServerInformation(ctx, provider, clientInformation, tokens)
		if err != nil {
			return "", err
		}
		if refreshASInfo != nil {
			if err := AssertOAuthAuthorizationServerInformationMatches(*refreshASInfo, currentASInfo); err != nil {
				return "", err
			}
		} else {
			tokensCopy := *tokens
			if err := invalidateOAuthTokens(ctx, provider, &tokensCopy); err != nil {
				return "", err
			}
			// Do not persist a new binding alongside an unbound token, even
			// if the provider cannot invalidate or leaves tokens in storage.
			remaining, err := provider.Tokens(ctx)
			if err != nil {
				return "", err
			}
			if remaining != nil && remaining.RefreshToken != "" {
				return "", &MCPClientOAuthError{Message: "Stored OAuth tokens without an authorization server binding must be cleared before starting authorization"}
			}
		}
	}

	if clientInformation == nil {
		if options.HasAuthorizationCode {
			return "", fmt.Errorf("Existing OAuth client information is required when exchanging an authorization code") //nolint:staticcheck // matches TS SDK error text
		}
		saver, ok := provider.(OAuthClientInformationSaver)
		if !ok {
			return "", fmt.Errorf("OAuth client information must be saveable for dynamic registration")
		}

		registrationMetadata := clientMetadata
		registrationMetadata.Scope = selectedScope
		full, err := RegisterOAuthClientWithOptions(ctx, authorizationServerURL, RegisterOAuthClientOptions{
			Metadata: metadata, ClientMetadata: registrationMetadata, HTTPClient: options.HTTPClient, TrustedOrigin: trustedASOrigin,
		})
		if err != nil {
			return "", err
		}
		info := addOAuthASInfoToClientInformation(full.AsClientInformation(), currentASInfo)
		clientInformation = &info
		if err := gatedCallback(ctx, func() error { return saver.SaveClientInformation(ctx, *clientInformation) }); err != nil {
			return "", err
		}
	}

	// On callback, validate state and the AS pin before exchanging the code.
	if options.HasAuthorizationCode {
		if stateProvider, ok := provider.(OAuthStateProvider); ok {
			expected, hasExpected, err := stateProvider.StoredState(ctx)
			if err != nil {
				return "", err
			}
			if hasExpected {
				if ValidateOAuthState(options.CallbackState, expected) != nil {
					return "", fmt.Errorf("OAuth state parameter mismatch - possible CSRF attack") //nolint:staticcheck // matches TS SDK error text
				}
			}
		}

		storedASInfo := callbackASInfo
		if storedASInfo == nil {
			storedASInfo, err = getStoredOAuthAuthorizationServerInformation(ctx, provider, clientInformation, nil)
			if err != nil {
				return "", err
			}
		}
		if storedASInfo == nil {
			return "", &MCPClientOAuthError{Message: "Stored OAuth authorization server metadata is required when exchanging an authorization code"}
		}

		expectedIssuer := storedASInfo.Issuer
		if expectedIssuer == "" && metadata != nil {
			expectedIssuer = metadata.Issuer
		}
		if expectedIssuer == "" {
			expectedIssuer = authorizationServerURL
		}
		// RFC 9207 section 2.4: an authorization server that advertises
		// authorization_response_iss_parameter_supported always sends `iss`,
		// so a response without it is refused (round 116; TS checks `iss` only
		// when present, which lets a mix-up attacker simply drop it).
		if !options.HasCallbackIssuer && options.CallbackIssuer == "" && metadata != nil && metadata.AuthorizationResponseIssParameterSupported {
			return "", &MCPClientOAuthError{Message: "OAuth authorization response is missing the iss parameter the authorization server advertises (authorization_response_iss_parameter_supported)"}
		}
		if (options.HasCallbackIssuer || options.CallbackIssuer != "") && options.CallbackIssuer != expectedIssuer {
			return "", &MCPClientOAuthError{Message: fmt.Sprintf("OAuth authorization response issuer %s does not match expected issuer %s", options.CallbackIssuer, expectedIssuer)}
		}
		if err := AssertOAuthAuthorizationServerInformationMatches(*storedASInfo, currentASInfo); err != nil {
			return "", err
		}

		codeVerifier, err := provider.CodeVerifier(ctx)
		if err != nil {
			return "", err
		}

		tokens, err := ExchangeOAuthAuthorization(ctx, authorizationServerURL, ExchangeOAuthAuthorizationParams{
			Metadata:                metadata,
			ClientInformation:       *clientInformation,
			AuthorizationCode:       options.AuthorizationCode,
			CodeVerifier:            codeVerifier,
			RedirectURI:             provider.RedirectURL(),
			Resource:                resource,
			AddClientAuthentication: oauthAuthenticatorFunc(provider),
			HTTPClient:              options.HTTPClient,
			TrustedOrigin:           trustedASOrigin,
		})
		if err != nil {
			return "", err
		}
		if err := gatedCallback(ctx, func() error { return provider.SaveTokens(ctx, addOAuthASInfoToTokens(*tokens, currentASInfo)) }); err != nil {
			return "", err
		}
		return AuthResultAuthorized, nil
	}

	// Refresh only when stored credentials match the current AS pin.
	if tokens != nil && tokens.RefreshToken != "" && refreshASInfo != nil {
		if refreshAttempt != nil {
			tokensCopy := *tokens
			refreshAttempt.tokens = &tokensCopy
		}
		newTokens, refreshErr := RefreshOAuthAuthorization(ctx, authorizationServerURL, RefreshOAuthAuthorizationParams{
			Metadata:                metadata,
			ClientInformation:       *clientInformation,
			RefreshToken:            tokens.RefreshToken,
			Resource:                resource,
			AddClientAuthentication: oauthAuthenticatorFunc(provider),
			HTTPClient:              options.HTTPClient,
			TrustedOrigin:           trustedASOrigin,
		})
		if refreshErr == nil {
			// TS saves the refreshed tokens inside the same try block, so a
			// failing saveTokens is handled like a failed refresh.
			saveErr := gatedCallback(ctx, func() error { return provider.SaveTokens(ctx, addOAuthASInfoToTokens(*newTokens, currentASInfo)) })
			if err := flightAbandoned(ctx); err != nil {
				return "", err
			}
			if saveErr != nil {
				refreshErr = saveErr
			} else {
				return AuthResultAuthorized, nil
			}
		}

		// If this is a ServerError, or an unknown error type, swallow it
		// and continue to a fresh authorization flow below. Otherwise
		// (invalid_client/invalid_grant/unauthorized_client) escalate so
		// Auth's retry-once logic can react.
		if oauthRefreshErrorEscalates(refreshErr) {
			return "", refreshErr
		}
	}

	if err := flightAbandoned(ctx); err != nil {
		return "", err
	}

	// Start a new authorization flow and persist the AS pin before redirecting.
	var state string
	if stateProvider, ok := provider.(OAuthStateProvider); ok {
		state, err = stateProvider.State(ctx)
		if err != nil {
			return "", err
		}
		if state != "" {
			if err := stateProvider.SaveState(ctx, state); err != nil {
				return "", err
			}
		}
	}

	authorizationURL, codeVerifier, err := StartOAuthAuthorization(authorizationServerURL, StartOAuthAuthorizationParams{
		Metadata:          metadata,
		ClientInformation: *clientInformation,
		RedirectURL:       provider.RedirectURL(),
		Scope:             selectedScope,
		State:             state,
		Resource:          resource,
	})
	if err != nil {
		return "", err
	}

	saved, err := saveOAuthAuthorizationServerInformation(ctx, provider, *clientInformation, currentASInfo)
	if err != nil {
		return "", err
	}
	if !saved {
		return "", &MCPClientOAuthError{Message: "OAuth authorization server metadata must be saveable before starting authorization"}
	}

	if err := provider.SaveCodeVerifier(ctx, codeVerifier); err != nil {
		return "", err
	}
	if err := gatedCallback(ctx, func() error { return provider.RedirectToAuthorization(ctx, authorizationURL) }); err != nil {
		return "", err
	}
	return AuthResultRedirect, nil
}

func oauthAuthenticatorFunc(provider OAuthClientProvider) func(context.Context, http.Header, url.Values, string, *OAuthAuthorizationServerMetadata) error {
	if authenticator, ok := provider.(OAuthClientAuthenticator); ok {
		return authenticator.AddClientAuthentication
	}
	return nil
}

// SelectOAuthResourceURL validates and selects the RFC 8707 resource value
// sent to the authorization server, matching TS selectResourceURL (oauth.ts,
// 0f3a85f92d). The resource is always sent: without protected-resource
// metadata, or when a validator returns "", it is the canonical server URL
// (fragment removed), so tokens stay bound to this MCP server (TS ae13fcea03).
func SelectOAuthResourceURL(ctx context.Context, serverURL string, provider OAuthClientProvider, resourceMetadata *OAuthProtectedResourceMetadata) (*url.URL, error) {
	defaultResource, err := resourceURLFromServerURL(serverURL)
	if err != nil {
		return nil, err
	}

	if validator, ok := provider.(OAuthResourceURLValidator); ok {
		var configuredResource string
		if resourceMetadata != nil {
			configuredResource = resourceMetadata.Resource
		}
		selected, err := validator.ValidateResourceURL(ctx, defaultResource.String(), configuredResource)
		if err != nil {
			return nil, err
		}
		if selected == "" {
			return defaultResource, nil
		}
		return url.Parse(selected)
	}

	if resourceMetadata == nil {
		return defaultResource, nil
	}

	allowed, err := checkOAuthResourceAllowed(defaultResource.String(), resourceMetadata.Resource)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, fmt.Errorf("Protected resource %s does not match expected %s (or origin)", resourceMetadata.Resource, defaultResource.String()) //nolint:staticcheck // matches TS SDK error text
	}
	return url.Parse(resourceMetadata.Resource)
}

// SelectOAuthScope chooses the OAuth scope to request, in precedence order:
// an explicit challenge scope (from a 401's WWW-Authenticate header), then
// the protected resource metadata's scopes_supported, then the client's own
// configured scope. Matches TS selectScope (oauth.ts, hash 1011e33).
func SelectOAuthScope(challengeScope string, resourceMetadata *OAuthProtectedResourceMetadata, clientMetadata OAuthClientMetadata) string {
	if challengeScope != "" {
		return challengeScope
	}
	if resourceMetadata != nil {
		if scopes := strings.Join(resourceMetadata.ScopesSupported, " "); scopes != "" {
			return scopes
		}
	}
	return clientMetadata.Scope
}

// inferOAuthApplicationType infers RFC 7591 application_type from a client's
// redirect URIs: "native" when every redirect URI is either a loopback
// http(s) URL or uses a non-http(s) (custom) scheme, "web" otherwise.
// Matches TS inferOAuthApplicationType (oauth.ts, hash 1f29230).
func inferOAuthApplicationType(redirectURIs []string) string {
	for _, raw := range redirectURIs {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "web"
		}
		isHTTPFamily := parsed.Scheme == "http" || parsed.Scheme == "https"
		isNative := (isHTTPFamily && isOAuthLoopbackHost(parsed.Hostname())) || !isHTTPFamily
		if !isNative {
			return "web"
		}
	}
	return "native"
}

type oauthClientAuthMethod string

const (
	oauthClientAuthBasic oauthClientAuthMethod = "client_secret_basic"
	oauthClientAuthPost  oauthClientAuthMethod = "client_secret_post"
	oauthClientAuthNone  oauthClientAuthMethod = "none"
)

// selectOAuthClientAuthMethod picks the best client authentication method
// given server support and client configuration, matching TS
// selectClientAuthMethod (oauth.ts): client_secret_basic > client_secret_post
// > none, preferring methods the client can actually satisfy.
func selectOAuthClientAuthMethod(clientInformation OAuthClientInformation, supportedMethods []string) oauthClientAuthMethod {
	hasSecret := clientInformation.ClientSecret != ""

	if len(supportedMethods) == 0 {
		if hasSecret {
			return oauthClientAuthPost
		}
		return oauthClientAuthNone
	}
	if hasSecret && containsOAuthString(supportedMethods, string(oauthClientAuthBasic)) {
		return oauthClientAuthBasic
	}
	if hasSecret && containsOAuthString(supportedMethods, string(oauthClientAuthPost)) {
		return oauthClientAuthPost
	}
	if containsOAuthString(supportedMethods, string(oauthClientAuthNone)) {
		return oauthClientAuthNone
	}
	if hasSecret {
		return oauthClientAuthPost
	}
	return oauthClientAuthNone
}

// applyOAuthClientAuthentication applies OAuth 2.1 client authentication
// (RFC 6749 §2.3.1 / §2.1), matching TS applyClientAuthentication (oauth.ts).
func applyOAuthClientAuthentication(method oauthClientAuthMethod, clientInformation OAuthClientInformation, headers http.Header, params url.Values) error {
	switch method {
	case oauthClientAuthBasic:
		if clientInformation.ClientSecret == "" {
			return fmt.Errorf("client_secret_basic authentication requires a client_secret")
		}
		credentials := base64.StdEncoding.EncodeToString([]byte(clientInformation.ClientID + ":" + clientInformation.ClientSecret))
		headers.Set("Authorization", "Basic "+credentials)
		return nil
	case oauthClientAuthPost:
		params.Set("client_id", clientInformation.ClientID)
		if clientInformation.ClientSecret != "" {
			params.Set("client_secret", clientInformation.ClientSecret)
		}
		return nil
	case oauthClientAuthNone:
		params.Set("client_id", clientInformation.ClientID)
		return nil
	default:
		return fmt.Errorf("unsupported client authentication method: %s", method)
	}
}

// StartOAuthAuthorizationParams configures StartOAuthAuthorization.
type StartOAuthAuthorizationParams struct {
	Metadata          *OAuthAuthorizationServerMetadata
	ClientInformation OAuthClientInformation
	RedirectURL       string
	Scope             string
	State             string
	Resource          *url.URL
}

// StartOAuthAuthorization builds the authorization URL and generates a fresh
// PKCE code_verifier for a new authorization_code flow, matching TS
// startAuthorization (oauth.ts). If scope contains "offline_access", a
// prompt=consent parameter is appended (required by some OIDC providers to
// guarantee a refresh token is issued).
func StartOAuthAuthorization(authorizationServerURL string, params StartOAuthAuthorizationParams) (authorizationURL string, codeVerifier string, err error) {
	const responseType = "code"
	const codeChallengeMethod = "S256"

	var authURL *url.URL
	if params.Metadata != nil {
		authURL, err = url.Parse(params.Metadata.AuthorizationEndpoint)
		if err != nil {
			return "", "", err
		}
		if !containsOAuthString(params.Metadata.ResponseTypesSupported, responseType) {
			return "", "", fmt.Errorf("Incompatible auth server: does not support response type %s", responseType) //nolint:staticcheck // matches TS SDK error text
		}
		if len(params.Metadata.CodeChallengeMethodsSupported) == 0 || !containsOAuthString(params.Metadata.CodeChallengeMethodsSupported, codeChallengeMethod) {
			return "", "", fmt.Errorf("Incompatible auth server: does not support code challenge method %s", codeChallengeMethod) //nolint:staticcheck // matches TS SDK error text
		}
	} else {
		base, parseErr := url.Parse(authorizationServerURL)
		if parseErr != nil {
			return "", "", parseErr
		}
		authURL = base.ResolveReference(&url.URL{Path: "/authorize"})
	}

	// The URL goes to the application to open in a browser: only http(s). Auth
	// reaches here with metadata that passed discovery; a host that runs its own
	// discovery may pass anything.
	if scheme := strings.ToLower(authURL.Scheme); (scheme != "http" && scheme != "https") || (authURL.Host == "" && authURL.Opaque == "") {
		return "", "", &MCPClientOAuthError{Message: fmt.Sprintf("OAuth authorization endpoint must be an http or https URL: %s", authURL.String())}
	}

	codeVerifier, codeChallenge, err := GenerateOAuthPKCE()
	if err != nil {
		return "", "", err
	}

	// Mirror URLSearchParams: keep the endpoint's existing parameters in
	// order, set() replaces in place or appends, append() always appends.
	query := parseOrderedQuery(authURL.RawQuery)
	query.set("response_type", responseType)
	query.set("client_id", params.ClientInformation.ClientID)
	query.set("code_challenge", codeChallenge)
	query.set("code_challenge_method", codeChallengeMethod)
	query.set("redirect_uri", params.RedirectURL)
	if params.State != "" {
		query.set("state", params.State)
	}
	if params.Scope != "" {
		query.set("scope", params.Scope)
	}
	if strings.Contains(params.Scope, "offline_access") {
		// The request includes the OIDC-only "offline_access" scope: set
		// prompt=consent to ensure the user is prompted to grant offline
		// access. https://openid.net/specs/openid-connect-core-1_0.html#OfflineAccess
		query.add("prompt", "consent")
	}
	if params.Resource != nil {
		query.set("resource", resourceURLStripSlash(params.Resource))
	}
	authURL.RawQuery = query.encode()

	return oauthURLHref(authURL), codeVerifier, nil
}

// ExchangeOAuthAuthorizationParams configures ExchangeOAuthAuthorization.
type ExchangeOAuthAuthorizationParams struct {
	Metadata                *OAuthAuthorizationServerMetadata
	ClientInformation       OAuthClientInformation
	AuthorizationCode       string
	CodeVerifier            string
	RedirectURI             string
	Resource                *url.URL
	AddClientAuthentication func(ctx context.Context, headers http.Header, params url.Values, authorizationServerURL string, metadata *OAuthAuthorizationServerMetadata) error
	HTTPClient              *http.Client
	// TrustedOrigin is a developer-configured origin, never derived from
	// response metadata (TS trustedOrigin, 88b95757c1). An endpoint on it may
	// be loopback and is requested without the DNS-pinned transport. Empty
	// uses the authorization server's own origin when it is loopback.
	TrustedOrigin string
}

// ExchangeOAuthAuthorization exchanges an authorization code for tokens,
// matching TS exchangeAuthorization (oauth.ts). The token endpoint is
// guarded against SSRF (hash fe69342) and RFC 8707's resource parameter has
// its trailing slash stripped (hash 1e89d62).
func ExchangeOAuthAuthorization(ctx context.Context, authorizationServerURL string, params ExchangeOAuthAuthorizationParams) (*OAuthTokens, error) {
	const grantType = "authorization_code"

	tokenURL, err := oauthResolveTokenURL(authorizationServerURL, params.Metadata)
	if err != nil {
		return nil, err
	}
	allowLoopback := oauthEndpointAllowsLoopback(authorizationServerURL, params.TrustedOrigin, tokenURL)
	if err := assertSafeOAuthEndpoint(tokenURL.String(), allowLoopback); err != nil {
		return nil, err
	}
	if params.Metadata != nil && params.Metadata.GrantTypesSupported != nil && !containsOAuthString(params.Metadata.GrantTypesSupported, grantType) {
		return nil, fmt.Errorf("Incompatible auth server: does not support grant type %s", grantType) //nolint:staticcheck // matches TS SDK error text
	}

	headers := http.Header{}
	headers.Set("Content-Type", "application/x-www-form-urlencoded")
	headers.Set("Accept", "application/json")
	values := url.Values{}
	values.Set("grant_type", grantType)
	values.Set("code", params.AuthorizationCode)
	values.Set("code_verifier", params.CodeVerifier)
	values.Set("redirect_uri", params.RedirectURI)

	if err := applyOAuthTokenRequestAuthentication(ctx, params.AddClientAuthentication, params.ClientInformation, params.Metadata, headers, values, authorizationServerURL); err != nil {
		return nil, err
	}
	if params.Resource != nil {
		values.Set("resource", resourceURLStripSlash(params.Resource))
	}

	resp, err := doOAuthTokenPOST(ctx, params.HTTPClient, tokenURL.String(), allowLoopback, headers, []byte(encodeOAuthTokenForm(values, "grant_type", "code", "code_verifier", "redirect_uri")))
	if err != nil {
		return nil, err
	}
	return decodeOAuthTokenResponse(resp)
}

// RefreshOAuthAuthorizationParams configures RefreshOAuthAuthorization.
type RefreshOAuthAuthorizationParams struct {
	Metadata                *OAuthAuthorizationServerMetadata
	ClientInformation       OAuthClientInformation
	RefreshToken            string
	Resource                *url.URL
	AddClientAuthentication func(ctx context.Context, headers http.Header, params url.Values, authorizationServerURL string, metadata *OAuthAuthorizationServerMetadata) error
	HTTPClient              *http.Client
	// TrustedOrigin is a developer-configured origin, never derived from
	// response metadata (TS trustedOrigin, 88b95757c1). An endpoint on it may
	// be loopback and is requested without the DNS-pinned transport. Empty
	// uses the authorization server's own origin when it is loopback.
	TrustedOrigin string
}

// RefreshOAuthAuthorization exchanges a refresh token for a new access token,
// matching TS refreshAuthorization (oauth.ts). If the server does not return
// a new refresh_token, the original one is preserved.
func RefreshOAuthAuthorization(ctx context.Context, authorizationServerURL string, params RefreshOAuthAuthorizationParams) (*OAuthTokens, error) {
	const grantType = "refresh_token"

	var tokenURL *url.URL
	var err error
	if params.Metadata != nil {
		tokenURL, err = url.Parse(params.Metadata.TokenEndpoint)
		if err != nil {
			return nil, err
		}
		if params.Metadata.GrantTypesSupported != nil && !containsOAuthString(params.Metadata.GrantTypesSupported, grantType) {
			return nil, fmt.Errorf("Incompatible auth server: does not support grant type %s", grantType) //nolint:staticcheck // matches TS SDK error text
		}
	} else {
		base, parseErr := url.Parse(authorizationServerURL)
		if parseErr != nil {
			return nil, parseErr
		}
		tokenURL = base.ResolveReference(&url.URL{Path: "/token"})
	}
	allowLoopback := oauthEndpointAllowsLoopback(authorizationServerURL, params.TrustedOrigin, tokenURL)
	if err := assertSafeOAuthEndpoint(tokenURL.String(), allowLoopback); err != nil {
		return nil, err
	}

	headers := http.Header{}
	headers.Set("Content-Type", "application/x-www-form-urlencoded")
	headers.Set("Accept", "application/json")
	values := url.Values{}
	values.Set("grant_type", grantType)
	values.Set("refresh_token", params.RefreshToken)

	if err := applyOAuthTokenRequestAuthentication(ctx, params.AddClientAuthentication, params.ClientInformation, params.Metadata, headers, values, authorizationServerURL); err != nil {
		return nil, err
	}
	if params.Resource != nil {
		values.Set("resource", resourceURLStripSlash(params.Resource))
	}

	resp, err := doOAuthTokenPOST(ctx, params.HTTPClient, tokenURL.String(), allowLoopback, headers, []byte(encodeOAuthTokenForm(values, "grant_type", "refresh_token")))
	if err != nil {
		return nil, err
	}
	tokens, hasRefresh, err := decodeOAuthTokenResponseFields(resp)
	if err != nil {
		return nil, err
	}
	// TS: OAuthTokensSchema.parse({refresh_token: refreshToken, ...response}):
	// the original is kept only when the response omits the key, so an empty
	// refresh_token overrides it.
	if !hasRefresh {
		tokens.RefreshToken = params.RefreshToken
	}
	return tokens, nil
}

// RegisterOAuthClient performs OAuth 2.0 Dynamic Client Registration (RFC
// 7591), matching TS registerClient (oauth.ts). The registration endpoint is
// guarded against SSRF (hash fe69342) and application_type is inferred when
// not explicitly set (hash 1f29230). Include the caller's selected scope in
// clientMetadata.Scope before calling (hash bf591f0).
func RegisterOAuthClient(ctx context.Context, authorizationServerURL string, metadata *OAuthAuthorizationServerMetadata, clientMetadata OAuthClientMetadata, httpClient *http.Client) (*OAuthClientInformationFull, error) {
	return RegisterOAuthClientWithOptions(ctx, authorizationServerURL, RegisterOAuthClientOptions{
		Metadata: metadata, ClientMetadata: clientMetadata, HTTPClient: httpClient,
	})
}

// RegisterOAuthClientOptions configures RegisterOAuthClientWithOptions (TS
// registerClient options).
type RegisterOAuthClientOptions struct {
	Metadata       *OAuthAuthorizationServerMetadata
	ClientMetadata OAuthClientMetadata
	HTTPClient     *http.Client
	// TrustedOrigin is a developer-configured origin, never derived from
	// response metadata (TS trustedOrigin, 88b95757c1). An endpoint on it may
	// be loopback and is requested without the DNS-pinned transport. Empty
	// uses the authorization server's own origin when it is loopback.
	TrustedOrigin string
}

// RegisterOAuthClientWithOptions is RegisterOAuthClient with the TS
// trustedOrigin option.
func RegisterOAuthClientWithOptions(ctx context.Context, authorizationServerURL string, opts RegisterOAuthClientOptions) (*OAuthClientInformationFull, error) {
	metadata, clientMetadata, httpClient := opts.Metadata, opts.ClientMetadata, opts.HTTPClient
	var registrationURL *url.URL
	var err error
	if metadata != nil {
		if metadata.RegistrationEndpoint == "" {
			return nil, fmt.Errorf("Incompatible auth server: does not support dynamic client registration") //nolint:staticcheck // matches TS SDK error text
		}
		registrationURL, err = url.Parse(metadata.RegistrationEndpoint)
		if err != nil {
			return nil, err
		}
	} else {
		base, parseErr := url.Parse(authorizationServerURL)
		if parseErr != nil {
			return nil, parseErr
		}
		registrationURL = base.ResolveReference(&url.URL{Path: "/register"})
	}
	allowLoopback := oauthEndpointAllowsLoopback(authorizationServerURL, opts.TrustedOrigin, registrationURL)
	if err := assertSafeOAuthEndpoint(registrationURL.String(), allowLoopback); err != nil {
		return nil, err
	}

	if clientMetadata.ApplicationType == "" {
		// TS inferOAuthApplicationType calls `new URL(redirectUri)` on each
		// URI and lets the TypeError escape for an unparseable one.
		for _, uri := range clientMetadata.RedirectURIs {
			if !isAbsoluteOAuthURL(uri) {
				return nil, fmt.Errorf("Invalid URL: %s", uri) //nolint:staticcheck // matches TS TypeError text
			}
		}
		clientMetadata.ApplicationType = inferOAuthApplicationType(clientMetadata.RedirectURIs)
	}

	body, err := json.Marshal(clientMetadata)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	// TS registerClient sends Content-Type only (no Accept header).
	headers.Set("Content-Type", "application/json")

	resp, err := doOAuthTokenPOST(ctx, httpClient, registrationURL.String(), allowLoopback, headers, body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, ParseOAuthErrorResponse(resp)
	}
	defer resp.Body.Close() //nolint:errcheck
	rawBody, err := readLimitedOAuthBody(resp)
	if err != nil {
		return nil, fmt.Errorf("failed to read dynamic client registration response: %w", err)
	}
	var regFields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &regFields); err != nil || regFields == nil {
		return nil, fmt.Errorf("failed to decode dynamic client registration response: expected an object")
	}
	// TS OAuthClientInformationFullSchema requires client_id (string) and
	// redirect_uris (array).
	if !isJSONString(regFields["client_id"]) || !isJSONArray(regFields["redirect_uris"]) {
		return nil, fmt.Errorf("failed to decode dynamic client registration response: client_id and redirect_uris are required")
	}
	if err := checkOAuthOptionalFields(regFields, oauthRegistrationFieldRules); err != nil {
		return nil, fmt.Errorf("failed to decode dynamic client registration response: %w", err)
	}
	integerizeOAuthNumbers(regFields, "client_id_issued_at", "client_secret_expires_at")
	var full OAuthClientInformationFull
	if err := decodeOAuthFields(regFields, &full); err != nil {
		return nil, fmt.Errorf("failed to decode dynamic client registration response: %w", err)
	}
	// TS schemas use SafeUrlSchema for these fields.
	if key, ok := unsafeOAuthURLField(regFields, "issuer", "authorization_server", "token_endpoint", "client_uri", "logo_uri", "tos_uri", "jwks_uri"); ok {
		return nil, fmt.Errorf("failed to decode dynamic client registration response: %s must be a safe URL", key)
	}
	for _, uri := range full.RedirectURIs {
		if !isSafeOAuthURL(uri) {
			return nil, fmt.Errorf("failed to decode dynamic client registration response: redirect_uris must be safe URLs")
		}
	}
	return &full, nil
}

func applyOAuthTokenRequestAuthentication(
	ctx context.Context,
	addClientAuthentication func(context.Context, http.Header, url.Values, string, *OAuthAuthorizationServerMetadata) error,
	clientInformation OAuthClientInformation,
	metadata *OAuthAuthorizationServerMetadata,
	headers http.Header,
	values url.Values,
	authorizationServerURL string,
) error {
	if addClientAuthentication != nil {
		// TS passes the authorization server URL (not the token endpoint) as
		// the url argument (oauth.ts exchangeAuthorization/refreshAuthorization).
		return addClientAuthentication(ctx, headers, values, authorizationServerURL, metadata)
	}
	var supported []string
	if metadata != nil {
		supported = metadata.TokenEndpointAuthMethods
	}
	method := selectOAuthClientAuthMethod(clientInformation, supported)
	return applyOAuthClientAuthentication(method, clientInformation, headers, values)
}

func oauthResolveTokenURL(authorizationServerURL string, metadata *OAuthAuthorizationServerMetadata) (*url.URL, error) {
	if metadata != nil && metadata.TokenEndpoint != "" {
		return url.Parse(metadata.TokenEndpoint)
	}
	base, err := url.Parse(authorizationServerURL)
	if err != nil {
		return nil, err
	}
	return base.ResolveReference(&url.URL{Path: "/token"}), nil
}

// trustedLoopbackOriginFor returns the authorization server's own origin when
// it is a loopback address (RFC 8252 §7.3), matching TS
// getTrustedLoopbackOrigin (oauth.ts).
func trustedLoopbackOriginFor(authorizationServerURL string) string {
	parsed, err := url.Parse(authorizationServerURL)
	if err != nil {
		return ""
	}
	if isOAuthLoopbackHost(parsed.Hostname()) {
		return origin(parsed)
	}
	return ""
}

// oauthEndpointAllowsLoopback reports whether endpoint is on the trusted
// origin, matching TS's `allowLoopback: tokenUrl.origin === trustedOrigin`
// pattern. An empty trustedOrigin takes the TS default parameter: the
// authorization server's origin when it is loopback.
func oauthEndpointAllowsLoopback(authorizationServerURL, trustedOrigin string, endpoint *url.URL) bool {
	trusted := trustedOrigin
	if trusted == "" {
		trusted = trustedLoopbackOriginFor(authorizationServerURL)
	}
	return trusted != "" && origin(endpoint) == trusted
}

// doOAuthTokenPOST issues a POST request to a token/registration endpoint,
// erroring on any redirect response (TS fetchWithValidatedEndpoint,
// redirect:'error') rather than following it — an authorization code, PKCE
// verifier, or client secret must never be replayed to a redirect target
// (hash fe69342).
func doOAuthTokenPOST(ctx context.Context, httpClient *http.Client, endpoint string, allowLoopback bool, headers http.Header, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header[k] = append([]string(nil), v...)
	}
	return oauthTokenPOSTClient(httpClient, allowLoopback).Do(req)
}

func oauthTokenPOSTClient(httpClient *http.Client, allowLoopback bool) *http.Client {
	var c http.Client
	if httpClient != nil {
		c = *httpClient
	} else if !allowLoopback {
		c.Transport = fileutil.SafeTransport()
	}
	c.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		return fmt.Errorf("mcp oauth: unexpected redirect to %s", req.URL)
	}
	return &c
}

func decodeOAuthTokenResponse(resp *http.Response) (*OAuthTokens, error) {
	tokens, _, err := decodeOAuthTokenResponseFields(resp)
	return tokens, err
}

// decodeOAuthTokenResponseFields also reports whether the response carried a
// refresh_token key (even an empty one).
func decodeOAuthTokenResponseFields(resp *http.Response) (*OAuthTokens, bool, error) {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, ParseOAuthErrorResponse(resp)
	}
	defer resp.Body.Close() //nolint:errcheck
	rawBody, err := readLimitedOAuthBody(resp)
	if err != nil {
		return nil, false, fmt.Errorf("failed to read OAuth token response: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &fields); err != nil || fields == nil {
		return nil, false, fmt.Errorf("failed to decode OAuth token response: expected an object")
	}
	// TS OAuthTokensSchema requires access_token and token_type strings.
	for _, key := range []string{"access_token", "token_type"} {
		if !isJSONString(fields[key]) {
			return nil, false, fmt.Errorf("failed to decode OAuth token response: %s must be a string", key)
		}
	}
	if err := checkOAuthOptionalFields(fields, oauthTokenFieldRules); err != nil {
		return nil, false, fmt.Errorf("failed to decode OAuth token response: %w", err)
	}
	integerizeOAuthNumbers(fields, "expires_in")
	var tokens OAuthTokens
	if err := decodeOAuthFields(fields, &tokens); err != nil {
		return nil, false, fmt.Errorf("failed to decode OAuth token response: %w", err)
	}
	// TS OAuthTokensSchema validates issuer/authorization_server/
	// token_endpoint with SafeUrlSchema.
	if key, ok := unsafeOAuthURLField(fields, "issuer", "authorization_server", "token_endpoint"); ok {
		return nil, false, fmt.Errorf("failed to decode OAuth token response: %s must be a safe URL", key)
	}
	_, hasRefresh := fields["refresh_token"]
	return &tokens, hasRefresh, nil
}

// unsafeOAuthURLField returns the first of keys whose JSON value is present
// but is not a string holding a TS SafeUrlSchema-valid URL.
func unsafeOAuthURLField(fields map[string]json.RawMessage, keys ...string) (string, bool) {
	for _, key := range keys {
		raw, present := fields[key]
		if !present {
			continue
		}
		var v string
		if !isJSONString(raw) || json.Unmarshal(raw, &v) != nil || !isSafeOAuthURL(v) {
			return key, true
		}
	}
	return "", false
}

// getStoredOAuthAuthorizationServerInformation resolves the pinned AS info
// for existing credentials, preferring the tokens' own pin, then the
// provider's dedicated AS-info store, then the client information's pin.
// Matches TS getStoredAuthorizationServerInformation (oauth.ts).
func getStoredOAuthAuthorizationServerInformation(ctx context.Context, provider OAuthClientProvider, clientInformation *OAuthClientInformation, tokens *OAuthTokens) (*OAuthAuthorizationServerInformation, error) {
	if tokens != nil {
		if info := oauthASInfoFromCredentials(tokens.Issuer, tokens.AuthorizationServer, tokens.TokenEndpoint); info != nil {
			return info, nil
		}
	}
	if store, ok := provider.(OAuthAuthorizationServerInformationStore); ok {
		info, err := store.AuthorizationServerInformation(ctx)
		if err != nil {
			return nil, err
		}
		if info != nil {
			return &OAuthAuthorizationServerInformation{
				Issuer:                 info.Issuer,
				AuthorizationServerURL: normalizeOAuthURL(info.AuthorizationServerURL),
				TokenEndpoint:          normalizeOAuthURL(info.TokenEndpoint),
			}, nil
		}
	}
	if clientInformation != nil {
		if info := oauthASInfoFromCredentials(clientInformation.Issuer, clientInformation.AuthorizationServer, clientInformation.TokenEndpoint); info != nil {
			return info, nil
		}
	}
	return nil, nil
}

func oauthASInfoFromCredentials(issuer, authorizationServer, tokenEndpoint string) *OAuthAuthorizationServerInformation {
	if authorizationServer == "" || tokenEndpoint == "" {
		return nil
	}
	return &OAuthAuthorizationServerInformation{
		Issuer:                 issuer,
		AuthorizationServerURL: normalizeOAuthURL(authorizationServer),
		TokenEndpoint:          normalizeOAuthURL(tokenEndpoint),
	}
}

func addOAuthASInfoToTokens(tokens OAuthTokens, info OAuthAuthorizationServerInformation) OAuthTokens {
	tokens.Issuer = info.Issuer
	tokens.AuthorizationServer = info.AuthorizationServerURL
	tokens.TokenEndpoint = info.TokenEndpoint
	return tokens
}

func addOAuthASInfoToClientInformation(info OAuthClientInformation, asInfo OAuthAuthorizationServerInformation) OAuthClientInformation {
	info.Issuer = asInfo.Issuer
	info.AuthorizationServer = asInfo.AuthorizationServerURL
	info.TokenEndpoint = asInfo.TokenEndpoint
	return info
}

// saveOAuthAuthorizationServerInformation persists the AS pin, preferring a
// dedicated AS-info store and falling back to attaching it to client
// information. The bool result reports whether it was saved anywhere,
// matching TS saveAuthorizationServerInformation.
func saveOAuthAuthorizationServerInformation(ctx context.Context, provider OAuthClientProvider, clientInformation OAuthClientInformation, asInfo OAuthAuthorizationServerInformation) (bool, error) {
	if store, ok := provider.(OAuthAuthorizationServerInformationStore); ok {
		if err := store.SaveAuthorizationServerInformation(ctx, asInfo); err != nil {
			return false, err
		}
		return true, nil
	}
	if saver, ok := provider.(OAuthClientInformationSaver); ok {
		if err := gatedCallback(ctx, func() error {
			return saver.SaveClientInformation(ctx, addOAuthASInfoToClientInformation(clientInformation, asInfo))
		}); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// orderedQuery is the shared URLSearchParams list (internalhttp.SearchParams:
// WHATWG parsing, insertion order, form escaping) used by the TS SDK.
type orderedQuery struct{ p *internalhttp.SearchParams }

func parseOrderedQuery(raw string) *orderedQuery {
	return &orderedQuery{internalhttp.ParseSearchParams(raw)}
}

// set replaces the first pair named name (dropping later ones) or appends.
func (q *orderedQuery) set(name, value string) { q.p.Set(name, value) }

func (q *orderedQuery) add(name, value string) { q.p.Append(name, value) }

// encode serializes as application/x-www-form-urlencoded the way
// URLSearchParams does.
func (q *orderedQuery) encode() string { return q.p.Encode() }

// encodeOAuthTokenForm serializes a token request body like the TS
// URLSearchParams body: the request's own parameters in TS insertion order
// (lead), then client_id and client_secret (TS applyPostAuth order), then any
// parameter an AddClientAuthentication callback added (sorted: a url.Values
// keeps no order), then resource (set last in TS), each with the
// URLSearchParams form encoding (`*` literal, `~` as %7E).
func encodeOAuthTokenForm(values url.Values, lead ...string) string {
	q := parseOrderedQuery("")
	seen := map[string]bool{}
	emit := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, v := range values[name] {
			q.add(name, v)
		}
	}
	for _, name := range append(lead, "client_id", "client_secret") {
		emit(name)
	}
	rest := make([]string, 0, len(values))
	for name := range values {
		if !seen[name] && name != "resource" {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		emit(name)
	}
	emit("resource")
	return q.encode()
}

// oauthRefreshErrorEscalates mirrors the TS refresh catch block:
// `!(error instanceof MCPClientOAuthError) || error instanceof ServerError`
// is swallowed. A wire error code that TS does not map in OAUTH_ERRORS
// (invalid_request, access_denied, ...) is parsed as a ServerError there, so
// only invalid_client / invalid_grant / unauthorized_client, the
// authorization-server mismatch, and OAuth errors with no wire code (e.g. a
// blocked endpoint) escalate.
func oauthRefreshErrorEscalates(err error) bool {
	var oauthErr *MCPClientOAuthError
	if !errors.As(err, &oauthErr) {
		return false
	}
	switch oauthErr.Code {
	case OAuthErrorCodeInvalidClient, OAuthErrorCodeInvalidGrant, OAuthErrorCodeUnauthorizedClient,
		OAuthErrorCodeAuthorizationServerMismatch, "":
		return true
	}
	return false
}

// flightKey marks the context of a transport's shared OAuth flow (see
// transportAuth.startFlight) with its flightMark.
type flightKey struct{}

// flightMark carries the callback gate of the transport whose flow this is.
type flightMark struct{ gate chan struct{} }

func flightMarkOf(ctx context.Context) *flightMark {
	m, _ := ctx.Value(flightKey{}).(*flightMark)
	return m
}

// unmarkFlight returns ctx without the flight mark.
func unmarkFlight(ctx context.Context) context.Context {
	if flightMarkOf(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, flightKey{}, (*flightMark)(nil))
}

// flightAbandoned reports, for the context of a shared flow, that the SDK's
// bound ended it (nil for any other context).
func flightAbandoned(ctx context.Context) error {
	if flightMarkOf(ctx) == nil {
		return nil
	}
	return ctx.Err()
}

// gatedCallback runs a provider callback that writes or acts for the
// transport (tokens, client information, invalidation, the authorization
// redirect). The callbacks of one transport's flows are serialised by the
// flight gate, held only around the callback itself, and the abandoned check
// is made AFTER the gate is acquired: a flow abandoned at the bound that has
// not entered its callback never runs it, and a callback already running is
// allowed to finish while the newer flow's waits, so the newer flow's callback
// lands last. The wait ends with the flow's own bound. A panic or Goexit in the
// callback releases the gate (deferred). The SDK cannot interrupt caller code:
// a callback already running when the bound fires still completes.
func gatedCallback(ctx context.Context, fn func() error) error {
	m := flightMarkOf(ctx)
	if m == nil {
		return fn()
	}
	select {
	case m.gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-m.gate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}
