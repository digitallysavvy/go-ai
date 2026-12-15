//go:build tsportred

package ai

import "testing"

// Red (core-16, L1/L2 class): a cyclic Unwrap chain through the public calls.
// The SDK's own abort decisions are bounded (abort_cause.go), but the error is
// then handed to pkg/telemetry (FireOnStepError -> redactErrorValue ->
// redactStructValue -> errors.As), whose walk of the error has no bound: a
// self or two-node cycle never returns, and a joined tree with a cycle
// overflows the stack (fatal, not recoverable). Change request to the
// telemetry owner; move these into abort_cause_test.go when it is fixed.

func TestAbortCauseTelemetryRedGenerateText(t *testing.T) {
	abortCauseGenerateText(t, abortCauseShapesWhere(true))
}

func TestAbortCauseTelemetryRedStreamTextOpenError(t *testing.T) {
	abortCauseStreamTextOpenError(t, abortCauseShapesWhere(true))
}

func TestAbortCauseTelemetryRedStreamTextReadError(t *testing.T) {
	abortCauseStreamTextReadError(t, abortCauseShapesWhere(true))
}
