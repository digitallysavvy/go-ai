package http

import (
	"context"
	"io"
	"net/http"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// successBody is the body DoStream hands out for a successful response: TS
// provider-utils wrapResponseBodyStream (createEventSourceResponseHandler,
// createBinaryStreamResponseHandler). A read error in the middle of the body
// becomes the APICallError "Failed to process successful response" with the
// status code and the response headers and the read error as its cause
// (errors.Is / errors.As still reach it), marked retryable when the cause is
// a network failure (TS handleFetchError: UND_ERR_SOCKET, ECONNRESET, ...;
// in Go IsConnectionFailure: a reset or broken connection, a body cut short).
//
// An abort is never wrapped: when the request's context is done, or the
// error is a cancellation or a deadline (an http.Client Timeout included),
// the read error is returned unchanged, so the caller's cause stays where it
// was. Reads after the caller's own Close are not wrapped either.
//
// Retrying is decided above this layer: the wrapped error is returned by a
// Read of a stream that DoStream already handed out, so it reaches the
// consumer of the stream (a TextStream's Next / Err), never the retry around
// DoStream (pkg/ai retries the DoStream call only, as TS streamText retries
// the doStream call and not the reading of its stream).
type successBody struct {
	rc   io.ReadCloser
	resp *http.Response
	ctx  context.Context

	mu      sync.Mutex
	closed  bool
	wrapped error // sticky: every Read after the first failure returns it
}

func wrapSuccessBody(ctx context.Context, resp *http.Response) {
	resp.Body = &successBody{rc: resp.Body, resp: resp, ctx: ctx}
}

func (b *successBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.wrapped != nil {
		err := b.wrapped
		b.mu.Unlock()
		return 0, err
	}
	b.mu.Unlock()
	n, err := b.rc.Read(p)
	if err == nil || err == io.EOF {
		return n, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return n, err
	}
	abort, retryable := classifyBodyReadError(b.ctx, err)
	if abort {
		return n, err
	}
	failure := SuccessfulResponseFailure(b.resp, err)
	if retryable {
		t := true
		failure.Retryable = &t
	}
	b.wrapped = failure
	return n, failure
}

func (b *successBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	return b.rc.Close()
}

// bodyReadClass is what classifyBodyReadError learned about a read error.
type bodyReadClass struct {
	abort     bool
	retryable bool
}

// classifyBodyReadError reports whether err, a body read error of a request
// made with ctx, is an abort (TS isAbortError: the context is done, a
// cancellation, a deadline or an http.Client Timeout) and otherwise whether
// it is a network failure. The error may come from a caller's transport, so
// it is read through guard.Inspect with the bounded errwalk: a cyclic or
// faulting chain is neither an abort nor retryable.
func classifyBodyReadError(ctx context.Context, err error) (abort, retryable bool) {
	if ctx != nil && ctx.Err() != nil {
		return true, false
	}
	rctx := ctx
	if rctx == nil {
		rctx = context.Background()
	}
	cls, fault := guard.Inspect(rctx, "stream body read error", err, func(e error) bodyReadClass {
		if errwalk.Is(e, context.Canceled) || errwalk.Is(e, context.DeadlineExceeded) || isClientTimeout(e) {
			return bodyReadClass{abort: true}
		}
		if _, complete := errwalk.Walk(e, errwalk.TypedDepth, func(error) bool { return false }); !complete {
			return bodyReadClass{}
		}
		return bodyReadClass{retryable: IsConnectionFailure(e)}
	})
	if fault != nil {
		return false, false
	}
	return cls.abort, cls.retryable
}

// isSuccessfulResponseFailure reports whether err is itself the
// "Failed to process successful response" APICallError (TS
// APICallError.isInstance at the top of the chain): handleFetchError returns
// an APICallError as is, so TransportError must not re-wrap it as a
// connection failure.
func isSuccessfulResponseFailure(err error) bool {
	pe, ok := err.(*providererrors.ProviderError)
	return ok && pe != nil && (pe.Message == providererrors.FailedToProcessSuccessfulResponseMessage ||
		pe.Message == providererrors.FailedToProcessErrorResponseMessage)
}

// successBodyReadFailure is the error Do returns when reading a buffered
// response body fails (err is fileutil.ReadResponseWithSizeLimit's): TS
// postToApi / getFromApi, where the successful-response handler's read error
// becomes the APICallError "Failed to process successful response" (status,
// response headers, the read error as cause), which handleFetchError marks
// retryable when the cause is a network failure (a connection cut short, the
// idle body bound). The rules are successBody's: an abort (the context is
// done, a cancellation, a deadline, an http.Client Timeout) is returned
// unwrapped, an APICallError is returned as is, a cyclic or faulting chain
// is not retryable.
//
// A read failure of a non-2xx response is the APICallError "Failed to process
// error response" (status, response headers, the read error as cause,
// retryable by its status as an APICallError is), with the same abort rules.
// A size-limit violation (no cause) keeps its non-retryable DownloadError.
func successBodyReadFailure(ctx context.Context, resp *http.Response, err error) error {
	dl, ok := err.(*providererrors.DownloadError)
	if !ok || dl == nil || dl.Cause == nil || resp == nil {
		return err
	}
	cause := dl.Cause
	if _, isAPICallError := cause.(*providererrors.ProviderError); isAPICallError {
		return cause
	}
	abort, retryable := classifyBodyReadError(ctx, cause)
	if abort {
		return cause
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		failure := SuccessfulResponseFailure(resp, cause)
		failure.Message = providererrors.FailedToProcessErrorResponseMessage
		return failure
	}
	failure := SuccessfulResponseFailure(resp, cause)
	if retryable {
		t := true
		failure.Retryable = &t
	}
	return failure
}

// retryableOnNetworkCause is TS handleFetchError for an APICallError: pe
// unchanged, or, when its cause chain holds a network failure (the
// classification of classifyBodyReadError) and it is not yet retryable, a
// copy of pe marked retryable. An abort in the chain keeps pe unchanged.
func retryableOnNetworkCause(ctx context.Context, pe *providererrors.ProviderError) error {
	if pe.Retryable != nil && *pe.Retryable {
		return pe
	}
	abort, network := classifyBodyReadError(ctx, pe)
	if abort || !network {
		return pe
	}
	cp := *pe
	t := true
	cp.Retryable = &t
	return &cp
}
