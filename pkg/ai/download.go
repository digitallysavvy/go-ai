package ai

import (
	"context"
	"net/http"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/override"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

var downloadURLValidator = validateDownloadURL

// downloadTransport returns the transport used by default downloads. It
// validates and pins DNS results at connect time (TS safe-node-fetch).
// Tests replace it to reach loopback fixtures.
var downloadTransport = fileutil.SafeTransport

// DownloadRequest describes one remote file URL discovered during prompt
// preparation. IsURLSupportedByModel indicates whether the selected model can
// consume the URL directly; returning nil for that request leaves the URL in the
// prompt, matching the TypeScript SDK's experimental_download contract.
type DownloadRequest = promptutils.DownloadRequest

// DownloadResult contains downloaded file bytes and an optional media type.
type DownloadResult = promptutils.DownloadResult

// DownloadFunction receives all remote file URLs planned for a prompt and
// returns one result per request. A nil result leaves the original URL intact.
type DownloadFunction = promptutils.DownloadFunction

// URLDownloadFunction downloads a single URL. It is useful for non-prompt APIs
// and for adapting existing single-file download implementations.
type URLDownloadFunction func(ctx context.Context, url string) ([]byte, error)

// URLDownloadWithMetadataFunction downloads a single URL and returns bytes plus
// an optional media type, matching TypeScript generateVideo's download result.
type URLDownloadWithMetadataFunction func(ctx context.Context, url string) (*DownloadResult, error)

// DownloadOptions contains options for creating a custom download function.
type DownloadOptions struct {
	// MaxBytes is the maximum allowed download size in bytes.
	// Default: 2 GiB (fileutil.DefaultMaxDownloadSize)
	MaxBytes int64

	// Headers are additional HTTP headers to include in download requests.
	Headers map[string]string

	// Transport, when set, replaces the default transport, which validates
	// and pins DNS results at connect time (TS createDownload `fetch`, e.g.
	// guarded-fetch). The URL and every redirect hop are still validated; a
	// custom Transport is responsible for connect-time address checks. Nil
	// (also a typed nil) and http.DefaultTransport (which validates nothing
	// at connect time) keep the protected default.
	Transport http.RoundTripper
}

// CreateURLDownload creates a single-URL download function with configurable
// options.
//
// The default URL download function enforces a 2 GiB size limit to prevent
// memory exhaustion from unbounded downloads. You can customize the
// size limit by passing DownloadOptions.
func CreateURLDownload(options *DownloadOptions) URLDownloadFunction {
	download := CreateURLDownloadWithMetadata(options)
	return func(ctx context.Context, url string) ([]byte, error) {
		result, err := download(ctx, url)
		if err != nil {
			return nil, err
		}
		return result.Data, nil
	}
}

// CreateURLDownloadWithMetadata creates a single-URL download function that
// returns downloaded bytes and response media type metadata.
func CreateURLDownloadWithMetadata(options *DownloadOptions) URLDownloadWithMetadataFunction {
	if options == nil {
		options = &DownloadOptions{}
	}

	return func(ctx context.Context, url string) (*DownloadResult, error) {
		opts := fileutil.DefaultDownloadOptions()
		// TS createDownload sets no timeout: the caller's ctx bounds the
		// download, so a large file on a slow link is not cut off at 60 s.
		opts.Timeout = fileutil.NoTimeout

		if options.MaxBytes > 0 {
			opts.MaxSize = options.MaxBytes
		}

		if options.Headers != nil {
			opts.Headers = options.Headers
		}

		opts.URLValidator = downloadURLValidator
		opts.Transport = downloadTransport()
		// http.DefaultTransport is not a declared validating transport: a
		// model or document URL must not reach it unpinned (DNS rebinding).
		// A typed nil transport is unset too.
		if !override.Unset(options.Transport) && !fileutil.IsRuntimeDefaultTransport(options.Transport) {
			opts.Transport = options.Transport
		}

		result, err := fileutil.DownloadWithMetadata(ctx, url, opts)
		if err != nil {
			return nil, firstHopDownloadError(url, err)
		}
		return &DownloadResult{Data: result.Data, MediaType: result.ContentType}, nil
	}
}

// CreateDownload creates a TypeScript-compatible batch download function.
//
// Example:
//
//	// Create a custom download function with 100 MB limit
//	customDownload := ai.CreateDownload(&ai.DownloadOptions{
//	    MaxBytes: 100 * 1024 * 1024, // 100 MB
//	})
//
//	// Use with prompt APIs that support batch URL downloads.
//	result, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
//	    Model: model,
//	    Prompt: prompt,
//	    ExperimentalDownload: customDownload,
//	})
func CreateDownload(options *DownloadOptions) DownloadFunction {
	urlDownload := CreateURLDownloadWithMetadata(options)
	return func(ctx context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
		// TS createDefaultDownloadFunction downloads with Promise.all: all
		// requests run concurrently, results keep request order, and the
		// first failure is returned (cancelling the rest).
		results := make([]*DownloadResult, len(requests))
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		var (
			wg       sync.WaitGroup
			once     sync.Once
			firstErr error
		)
		for i, request := range requests {
			if request.IsURLSupportedByModel {
				continue
			}
			wg.Add(1)
			i, request := i, request
			var result *DownloadResult
			var err error
			guard.Go("download", func() { result, err = urlDownload(runCtx, request.URL) }, func(fault *guard.Fault) {
				failure := faultErr(fault)
				defer wg.Done()
				if failure != nil {
					err = failure
				}
				if err != nil {
					once.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				results[i] = result
			})
		}
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
		return results, nil
	}
}

// DefaultDownload is the default download function with 2 GiB limit.
var DefaultDownload = CreateDownload(nil)

// firstHopDownloadError turns the SSRF rejection of the URL itself (no request
// was made) into a DownloadError, as TS validateDownloadUrl throws and as a
// rejected redirect hop already is. The *SSRFError stays the cause, so
// errors.As finds both types and nothing the check reported is lost. The
// message is the TS text where TS has one (an IP literal or a local host name,
// read from fileutil.ValidateDownloadURL), else the SSRF reason (Go resolves
// host names up front, which TS does not). err is the validator's own error,
// returned by fileutil unwrapped, so a type assertion is enough: no error
// that came from the caller's transport is walked here.
func firstHopDownloadError(url string, err error) error {
	ssrf, ok := err.(*providererrors.SSRFError) //nolint:errorlint // only the validator's own, unwrapped error is converted
	if !ok {
		return err
	}
	message := ssrf.Error()
	if tsErr, isDownload := fileutil.ValidateDownloadURL(url).(*providererrors.DownloadError); isDownload && tsErr.Message != "" { //nolint:errorlint // fileutil returns the DownloadError itself
		message = tsErr.Message
	}
	return providererrors.NewDownloadError(url, 0, "", message, ssrf)
}
