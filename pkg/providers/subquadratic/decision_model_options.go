package subquadratic

// DecisionModelOptions are the SubQ decision provider options
// (providerOptions["subquadratic"]). SubQ decision models do not support
// provider-specific options, so the struct has no fields; every key a caller
// passes is reported as an unsupported-option warning. Mirrors TS
// SubquadraticDecisionModelOptions (Record<string, never>).
type DecisionModelOptions struct{}
