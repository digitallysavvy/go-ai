package errors

import stderrors "errors"

// ErrBodyIdleTimeout identifies the idle body timeout: a response body read
// through the SDK's default HTTP clients that received no byte for 300 s
// (Node fetch / undici bodyTimeout, code UND_ERR_BODY_TIMEOUT). Match it
// with errors.Is anywhere in a chain:
//
//	if errors.Is(err, providererrors.ErrBodyIdleTimeout) { ... }
//
// The read error itself is a net.Error whose Timeout reports true. It is
// never the caller's cancel or deadline (it does not match
// context.Canceled or context.DeadlineExceeded). The SDK reports it on a
// successful response as the retryable APICallError "Failed to process
// successful response" (a ProviderError, streaming and non-streaming), and
// on a file download as a DownloadError, as TS does. A caller's own
// http.Client is not given the bound.
var ErrBodyIdleTimeout = stderrors.New("response body idle timeout")
