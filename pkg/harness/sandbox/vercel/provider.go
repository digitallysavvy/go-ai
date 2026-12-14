// Package vercel is a harness.SandboxProvider backed by Vercel Sandbox
// (https://vercel.com/docs/vercel-sandbox), talking its HTTP API directly.
//
// It ports packages/sandbox-vercel from the TypeScript AI SDK, which wraps
// the @vercel/sandbox npm client. Go has no such client, so this package
// re-implements the subset of its HTTP surface the harness adapter needs:
// create/get/fork/update/delete a sandbox, run/spawn commands with streaming
// logs, read/write files, and manage the network policy. See client.go for
// the endpoint-by-endpoint port of node_modules/@vercel/sandbox's
// api-client.js.
//
// Capability gaps vs the TS package (documented, not silently dropped):
//   - The `@vercel/oidc` token refresh is opt-in (OIDCRefresh) and there is
//     no local-dev credential prompting (`vercel link` / `vercel env pull`).
//     The Vercel OIDC token (VERCEL_OIDC_TOKEN_FILE, else VERCEL_OIDC_TOKEN)
//     is read fresh on each top-level operation; explicit
//     Token+TeamID+ProjectID work exactly as in TS.
//   - Snapshots are only created and listed for template preparation; there is
//     no snapshot tree, session listing, user/group management, or
//     `@workflow/serde` (de)serialization hooks — these are native-SDK
//     features unrelated to the harness sandbox surface and are not exposed
//     by packages/sandbox-vercel either.
package vercel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/jsstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// DefaultSandboxTimeoutMs is 30 minutes: the @vercel/sandbox SDK defaults to
// 5 minutes, which is too short for multi-step harness workflows.
const DefaultSandboxTimeoutMs int64 = 30 * 60 * 1000

// DefaultSandboxRuntime is the runtime used when no runtime/image/snapshot
// source is given.
const DefaultSandboxRuntime = "node24"

const vercelAuthMessage = "Vercel Sandbox authentication failed. Set VERCEL_OIDC_TOKEN, or pass token, teamId, and projectId to createVercelSandbox(), then verify that they can access Vercel Sandbox."

func hasExplicitSandboxEnvironment(p CreateParams) bool {
	return p.Runtime != "" || p.Image != "" || (p.Source != nil && p.Source.Type == "snapshot")
}

// withDefaultSandboxSettings fills in the runtime/timeout defaults. Mirrors
// TS `withDefaultSandboxSettings`.
func withDefaultSandboxSettings(p CreateParams) CreateParams {
	if !hasExplicitSandboxEnvironment(p) {
		p.Runtime = DefaultSandboxRuntime
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = DefaultSandboxTimeoutMs
	}
	return p
}

// withAuthError wraps err as a harness.SandboxAuthenticationError when it is
// a credential-resolution failure or a 401/403 API response. Other errors
// pass through unchanged. Mirrors TS `withVercelSandboxAuthenticationError`,
// including its message test over the cause chain; the @vercel/oidc error
// names and the Node.js ERR_INVALID_ARG_TYPE case have no Go counterpart,
// since this port never delegates to those libraries (see package doc).
func withAuthError(err error) error {
	if err == nil {
		return nil
	}
	var oidcErr *vercelOIDCContextError
	if errors.Is(err, ErrNoCredentials) || errors.Is(err, ErrPartialCredentials) || errors.As(err, &oidcErr) {
		return harness.NewSandboxAuthenticationError(vercelAuthMessage, vercelProviderID, err)
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && isAuthErrorStatus(apiErr.StatusCode) {
		return harness.NewSandboxAuthenticationError(vercelAuthMessage, vercelProviderID, err)
	}
	// TS isVercelSandboxAuthenticationFailure also tests the message of every
	// error in the cause chain against VERCEL_AUTHENTICATION_ERROR_MESSAGE,
	// so a matching template preparation or API error message is an
	// authentication failure too.
	for e := err; e != nil; e = errors.Unwrap(e) {
		if vercelAuthErrorMessagePattern.MatchString(e.Error()) {
			return harness.NewSandboxAuthenticationError(vercelAuthMessage, vercelProviderID, err)
		}
	}
	return err
}

// vercelAuthErrorMessagePattern is TS VERCEL_AUTHENTICATION_ERROR_MESSAGE. A
// JS /i regexp without the u flag never folds s to U+017F or k to U+212A (Go
// (?i) does), so those letters match only their ASCII cases.
var vercelAuthErrorMessagePattern = regexp.MustCompile("(?i)" + strings.NewReplacer(
	"s", "(?-i:[sS])", "S", "(?-i:[sS])", "k", "(?-i:[kK])", "K", "(?-i:[kK])",
).Replace(`Could not get credentials from OIDC context|No authentication found|Failed to (?:retrieve|refresh) authentication token|Missing credentials parameters to access the Vercel API|Authentication failed`))

// Template describes a one-time sandbox preparation recipe: `Identity`
// selects a stable, cached snapshot; `Prepare` runs against a fresh sandbox
// the first time that identity is seen. Mirrors TS
// `HarnessV1SandboxSessionCreateOptions.template`.
type Template struct {
	Identity string
	Prepare  func(ctx context.Context, session providerutils.SandboxSession) error
}

// CreateSessionOptions is the input of CreateNetworkSandboxSession. Mirrors
// TS `VercelNetworkSandboxSessionCreateOptions`.
type CreateSessionOptions struct {
	Credentials Credentials
	// OIDCRefresh opts in to the @vercel/sandbox OIDC token refresh (see
	// OIDCRefresh). Nil uses the token as read (VERCEL_OIDC_TOKEN_FILE, else
	// VERCEL_OIDC_TOKEN).
	OIDCRefresh *OIDCRefresh
	// BaseURL overrides the Vercel API base URL (tests only).
	BaseURL string

	SandboxID string
	Name      string

	Runtime            string
	Image              string
	Source             *SnapshotSource
	TimeoutMs          int64
	Ports              []int
	Persistent         *bool
	NetworkPolicy      *NetworkPolicy
	SnapshotExpiration *int64
	Resources          *ResourcesParams
	Env                map[string]string
	Tags               map[string]string
	Region             string
	FailoverRegions    []string
	KeepLastSnapshots  *KeepLastSnapshotsParams

	Template *Template
	// TemplateName names the reusable template (TS `templateName`,
	// 8956ca55ed). Nil keeps the name derived from the template identity and
	// the sandbox source; a pointer to "" is a name like any other (TS `??`
	// replaces only an absent name), so it replaces the derived name. A
	// template that already exists under the name is reused as is, so change
	// the name when the identity or source changes. SandboxID and Name still
	// name the forked live sandbox. Without a Template it has no effect.
	TemplateName *string
}

// CreateNetworkSandboxSession creates a fresh sandbox (or forks one from a
// template snapshot) and returns it as a harness.NetworkSandboxSession.
// Mirrors TS `createVercelNetworkSandboxSession`.
func CreateNetworkSandboxSession(ctx context.Context, opts CreateSessionOptions) (harness.NetworkSandboxSession, error) {
	// TS effectiveSignal?.throwIfAborted() comes first.
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if opts.SandboxID != "" && opts.Name != "" && opts.SandboxID != opts.Name {
		return nil, errors.New("createVercelNetworkSandboxSession: sandboxId and name must match when both are provided.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	liveName := opts.SandboxID
	if liveName == "" {
		liveName = opts.Name
	}
	baseParams := withDefaultSandboxSettings(CreateParams{
		Runtime: opts.Runtime, Image: opts.Image, Source: opts.Source, TimeoutMs: opts.TimeoutMs,
		Ports: opts.Ports, Persistent: opts.Persistent, NetworkPolicy: opts.NetworkPolicy,
		SnapshotExpiration: opts.SnapshotExpiration,
		Resources:          opts.Resources,
		Env:                opts.Env,
		Tags:               opts.Tags,
		Region:             opts.Region,
		FailoverRegions:    opts.FailoverRegions,
		KeepLastSnapshots:  opts.KeepLastSnapshots,
	})
	// 3.9.0 Sandbox.create / getOrCreate throw this TypeError before
	// getCredentials, so it wins over a missing credential.
	if err := checkRuntimeOrImage(baseParams); err != nil {
		return nil, err
	}

	creds, err := resolveCredentialsWithRefresh(ctx, opts.Credentials, opts.OIDCRefresh)
	if err != nil {
		return nil, withAuthError(err)
	}
	client := newAPIClient(opts.BaseURL, creds, opts.OIDCRefresh)

	if opts.Template != nil && opts.Template.Prepare == nil {
		return nil, errors.New("createVercelNetworkSandboxSession: template.Prepare must be provided.") //nolint:staticcheck // mirrors TS message style
	}
	if opts.Template == nil {
		params := baseParams
		if liveName != "" {
			params.Name = liveName
		}
		sbx, err := CreateSandbox(ctx, client, params)
		if err != nil {
			return nil, withAuthError(err)
		}
		return NewNetworkSession(sbx, true), nil
	}

	templateName := deriveTemplateName(opts.Template.Identity, baseParams)
	if opts.TemplateName != nil {
		templateName = *opts.TemplateName
	}
	snapshotID, err := ensureTemplateSnapshot(ctx, client, baseParams, templateName, nil, func(ctx context.Context, sbx *Sandbox) error {
		return opts.Template.Prepare(ctx, NewSession(sbx))
	})
	if err != nil {
		return nil, withAuthError(err)
	}
	liveSandbox, err := createLiveSandboxFromSnapshot(ctx, client, baseParams, snapshotID, liveName)
	if err != nil {
		return nil, withAuthError(err)
	}
	return NewNetworkSession(liveSandbox, true), nil
}

// ResumeSessionOptions is the input of ResumeNetworkSandboxSession.
type ResumeSessionOptions struct {
	Credentials Credentials
	BaseURL     string
	SandboxID   string
	// OIDCRefresh opts in to the @vercel/sandbox OIDC token refresh (see
	// OIDCRefresh). Nil uses the token as read (VERCEL_OIDC_TOKEN_FILE, else
	// VERCEL_OIDC_TOKEN).
	OIDCRefresh *OIDCRefresh
}

// ResumeNetworkSandboxSession resumes an existing named sandbox. Mirrors TS
// `resumeVercelNetworkSandboxSession`.
func ResumeNetworkSandboxSession(ctx context.Context, opts ResumeSessionOptions) (harness.NetworkSandboxSession, error) {
	// TS effectiveSignal?.throwIfAborted() comes first.
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	creds, err := resolveCredentialsWithRefresh(ctx, opts.Credentials, opts.OIDCRefresh)
	if err != nil {
		return nil, withAuthError(err)
	}
	client := newAPIClient(opts.BaseURL, creds, opts.OIDCRefresh)
	resume := true
	sbx, err := GetSandbox(ctx, client, opts.SandboxID, &resume)
	if err != nil {
		return nil, withAuthError(err)
	}
	return NewNetworkSession(sbx, true), nil
}

// NetworkSessionFromNativeSandbox wraps an already-created *Sandbox as a
// network session whose lifecycle this call owns. Mirrors TS
// `createVercelNetworkSandboxSessionFromNativeSandbox`.
func NetworkSessionFromNativeSandbox(sandbox *Sandbox) harness.NetworkSandboxSession {
	return NewNetworkSession(sandbox, true)
}

// SessionFromNativeSandbox wraps an already-created *Sandbox as a restricted
// (file I/O + exec only) session. Mirrors TS
// `createVercelSandboxSessionFromNativeSandbox`.
func SessionFromNativeSandbox(sandbox *Sandbox) providerutils.SandboxSession {
	return NewSession(sandbox)
}

// templateVersion is TS TEMPLATE_VERSION (vercel-sandbox.ts): bumped to 3
// by 177291adce so templates built before the bridge and snapshot changes
// are not reused (a stale template made session creation time out).
const templateVersion = 3

// deriveTemplateName computes the stable, content-addressed template
// snapshot name for (identity, environment selection). Mirrors TS's
// `ai-sdk-harness-v${TEMPLATE_VERSION}-${sha256(material).slice(0,12).hex}`
// derivation in
// `createVercelNetworkSandboxSession`. The material is encoded like
// JSON.stringify (no HTML escaping, U+2028/U+2029 raw), so Go and TS hosts
// sharing a Vercel project resolve the same template snapshot.
func deriveTemplateName(identity string, baseParams CreateParams) string {
	var selection interface{}
	switch {
	case baseParams.Source != nil:
		selection = baseParams.Source
	case baseParams.Image != "":
		selection = map[string]string{"image": baseParams.Image}
	default:
		selection = map[string]string{"runtime": baseParams.Runtime}
	}
	material, _ := jsstr.MarshalCanonical([]interface{}{templateVersion, identity, selection})
	digest := sha256.Sum256(material)
	return "ai-sdk-harness-v" + strconv.Itoa(templateVersion) + "-" + hex.EncodeToString(digest[:12])
}

// snapshotCache is a small in-process identity -> snapshotID cache, mirroring
// TS's `getSnapshotCache()` global Map (used only by the legacy provider, to
// skip a Get round-trip for identities it already resolved in this process).
type snapshotCache struct {
	mu sync.Mutex
	m  map[string]string
}

func newSnapshotCache() *snapshotCache { return &snapshotCache{m: map[string]string{}} }

func (c *snapshotCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	return v, ok
}

func (c *snapshotCache) set(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key] = value
}

// ensureTemplateSnapshot returns a manual snapshot ID for the named template,
// preparing it via onCreate exactly once. Mirrors TS `ensureTemplateSnapshot`
// (TS #23529): the template is prepared in a non-persistent builder sandbox
// and a manual snapshot is taken only after onCreate completes. A concurrent
// builder that hits the duplicate-name conflict (or finds the named builder
// sandbox before preparation has finished) waits for the winner's completed
// manual snapshot instead of reusing an incomplete one.
func ensureTemplateSnapshot(ctx context.Context, client *APIClient, baseParams CreateParams, templateName string, cache *snapshotCache, onCreate func(context.Context, *Sandbox) error) (string, error) {
	if cache != nil {
		if id, ok := cache.get(templateName); ok {
			return id, nil
		}
	}

	templateParams := baseParams
	templateParams.Name = templateName
	templateParams.NameSet = true // TS always passes `name: templateName`
	persistent := false
	templateParams.Persistent = &persistent
	if templateParams.SnapshotExpiration == nil {
		zero := int64(0)
		templateParams.SnapshotExpiration = &zero
	}

	var createdSnapshotID string
	onCreateStarted := false
	_, err := GetOrCreateSandbox(ctx, client, templateParams, func(ctx context.Context, sbx *Sandbox) error {
		onCreateStarted = true
		if onCreate != nil {
			if err := onCreate(ctx, sbx); err != nil {
				return err
			}
		}
		id, err := sbx.Snapshot(ctx, templateParams.SnapshotExpiration)
		if err != nil {
			return err
		}
		createdSnapshotID = id
		return nil
	})
	if err != nil && (onCreateStarted || !isSandboxNameConflictError(err)) {
		return "", err
	}

	snapshotID := createdSnapshotID
	if snapshotID == "" {
		snapshotID, err = pollForTemplateSnapshotWithTimeout(ctx, client, templateName, templateSnapshotWaitTimeout)
		if err != nil {
			return "", err
		}
	}

	if cache != nil {
		cache.set(templateName, snapshotID)
	}
	return snapshotID, nil
}

var (
	snapshotPollInterval        = 500 * time.Millisecond
	templateSnapshotWaitTimeout = 60 * time.Second
)

// pollForTemplateSnapshotWithTimeout polls until a completed manual snapshot
// exists for the named template (TS `pollForTemplateSnapshot`).
func pollForTemplateSnapshotWithTimeout(ctx context.Context, client *APIClient, name string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil { // TS abortSignal?.throwIfAborted(): the abort reason
			return "", context.Cause(ctx)
		}
		// Only completed manual snapshots count: automatic snapshots can be
		// taken of a half-prepared builder. Like TS, the listing stops at
		// the first match.
		snapshotID, found := "", false
		err := client.eachSnapshot(ctx, name, func(snap snapshotWire) bool {
			if snap.Status == "created" && snap.CreationMethod == "manual" {
				snapshotID, found = snap.ID, true
			}
			return found
		})
		if err != nil {
			return "", err
		}
		if found {
			return snapshotID, nil
		}
		select {
		case <-ctx.Done():
			return "", context.Cause(ctx)
		case <-time.After(snapshotPollInterval):
		}
	}
	return "", fmt.Errorf("Timed out waiting for snapshot of template \"%s\" to publish.", name) //nolint:staticcheck // matches TS SDK's exact error text
}

// sandboxNameConflictPattern is TS /sandbox.*name.*already exists/i: JS `.`
// stops at a line terminator, and a /i regexp without the u flag never
// folds s to U+017F (Go (?i) does).
var sandboxNameConflictPattern = regexp.MustCompile(`(?i)(?-i:[sS])andbox` + providerutils.JSRegexpDot + `*name` + providerutils.JSRegexpDot + `*already exi(?-i:[sS])t(?-i:[sS])`)

// isSandboxNameConflictError reports the API's duplicate sandbox name
// response (400 or 409 with an "already exists" message). Mirrors TS
// `isSandboxNameConflictError`, which tests the @vercel/sandbox 3.9.0
// APIError message ("Status code N is not ok: <server message>", from
// base-client.js parse) and json.error.message. Go's own Error() text
// ("vercel sandbox API: ...") is not one of them: its "sandbox" prefix
// would match a server message that only says the name already exists.
func isSandboxNameConflictError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.StatusCode != 400 && apiErr.StatusCode != 409 {
		return false
	}
	tsMessage := "Status code " + strconv.Itoa(apiErr.StatusCode) + " is not ok"
	if apiErr.Message != "" {
		tsMessage += ": " + apiErr.Message
	}
	return sandboxNameConflictPattern.MatchString(tsMessage) || sandboxNameConflictPattern.MatchString(apiErr.Message)
}

// createLiveSandboxFromSnapshot forks a live sandbox from a prepared
// snapshot. Mirrors TS `createLiveSandboxFromSnapshot`: runtime, image and
// source are stripped from baseParams (the snapshot's own values apply);
// persistent is passed through to the live sandbox (TS ea39523ce9); and
// liveName overrides the sandbox name when given.
func createLiveSandboxFromSnapshot(ctx context.Context, client *APIClient, baseParams CreateParams, snapshotID, liveName string) (*Sandbox, error) {
	forkParams := baseParams
	forkParams.Runtime = ""
	forkParams.Image = ""
	forkParams.Source = &SnapshotSource{Type: "snapshot", SnapshotID: snapshotID}
	if liveName != "" {
		forkParams.Name = liveName
	} else {
		forkParams.Name = ""
	}
	return CreateSandbox(ctx, client, forkParams)
}
