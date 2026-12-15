//go:build tsportred

package agent

import "testing"

// Red (core-16, L2): Generate with a model error whose Unwrap chain has a cycle
// (self, two-node, joined tree). The agent's own abort decision is bounded
// (ai.IsCausedByAbort), but the error then reaches pkg/telemetry
// (redactErrorValue -> errors.As, redact_credentials.go), whose walk has no
// bound: a self or two-node cycle never returns and a joined tree with a cycle
// overflows the stack. Change request to the telemetry owner; move into
// abort_cause_test.go when fixed.

func TestAbortCauseTelemetryRedGenerate(t *testing.T) {
	abortCauseGenerate(t, abortCauseShapes(true))
}
