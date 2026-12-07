package harness

import (
	"fmt"
	"strconv"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// DefaultPermissionMode is the baseline permission mode when unset. Mirrors
// TS `DEFAULT_PERMISSION_MODE`.
const DefaultPermissionMode = PermissionModeAllowAll

// ResolvePermissionMode returns permissionMode, defaulting to
// DefaultPermissionMode. Mirrors TS `resolvePermissionMode`.
func ResolvePermissionMode(permissionMode PermissionMode) PermissionMode {
	if permissionMode == "" {
		return DefaultPermissionMode
	}
	return permissionMode
}

// ValidatePermissionMode is the constructor-side check every adapter's
// DoStart runs on StartOptions.PermissionMode (round 117 harness): the empty
// string is the default (allow-all, as TS), a defined mode passes, anything
// else (wrong case, a typo, padding) is an error with the same text as
// NewAgent's, never a mode that is read as a different one downstream.
// harnessID names the adapter in the message.
func ValidatePermissionMode(harnessID string, permissionMode PermissionMode) error {
	if permissionMode == "" || permissionMode.Valid() {
		return nil
	}
	return NewHarnessError(fmt.Sprintf("%s: invalid permissionMode %q; use 'allow-reads', 'allow-edits' or 'allow-all'.", harnessID, string(permissionMode)), nil)
}

// PermissionModeNeedsBuiltinSupport reports whether permissionMode requires
// the adapter to support built-in tool approvals. Mirrors TS
// `permissionModeNeedsBuiltinSupport`.
func PermissionModeNeedsBuiltinSupport(permissionMode PermissionMode) bool {
	return permissionMode != PermissionModeAllowAll
}

// CustomToolApprovalDecisionType discriminates CustomToolApprovalDecision.
type CustomToolApprovalDecisionType string

const (
	CustomToolApprovalAllow   CustomToolApprovalDecisionType = "allow"
	CustomToolApprovalDeny    CustomToolApprovalDecisionType = "deny"
	CustomToolApprovalRequest CustomToolApprovalDecisionType = "request"
)

// CustomToolApprovalDecision is the outcome of ResolveCustomToolApproval.
// Mirrors TS `CustomToolApprovalDecision`.
type CustomToolApprovalDecision struct {
	Type   CustomToolApprovalDecisionType
	Reason string
}

// ToolApprovalConfiguration maps host-tool names to a static approval status.
// Mirrors TS `HarnessAgentToolApprovalConfiguration`.
type ToolApprovalConfiguration map[string]ai.ToolApprovalStatus

// ResolveCustomToolApproval maps a static per-tool approval configuration
// entry to a decision for one host tool call. Mirrors TS
// `resolveCustomToolApproval`.
func ResolveCustomToolApproval(toolName string, toolApproval ToolApprovalConfiguration) CustomToolApprovalDecision {
	status := ai.ToolApprovalStatusNotApplicable
	if toolApproval != nil {
		if s, ok := toolApproval[toolName]; ok && s != "" {
			status = s
		}
	}
	switch status {
	case ai.ToolApprovalStatusNotApplicable, ai.ToolApprovalStatusApproved:
		return CustomToolApprovalDecision{Type: CustomToolApprovalAllow}
	case ai.ToolApprovalStatusDenied:
		return CustomToolApprovalDecision{Type: CustomToolApprovalDeny}
	case ai.ToolApprovalStatusUserApproval:
		return CustomToolApprovalDecision{Type: CustomToolApprovalRequest}
	default:
		// TS types the status; a Go string can be a typo ("deny", "Denied").
		// An unknown status fails closed, as pkg/ai's resolveToolApproval does.
		return CustomToolApprovalDecision{Type: CustomToolApprovalDeny, Reason: "unknown tool approval status " + strconv.Quote(string(status))}
	}
}
