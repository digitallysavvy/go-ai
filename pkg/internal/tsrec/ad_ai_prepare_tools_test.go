package tsrec

// prepareTools({tools, toolOrder, toolsContext, sandbox}) resolves function
// descriptions and orders the tools (toolOrder entries first, the rest
// alphabetical), then renders the model-facing function / provider tool list.
// Go splits the job over unexported pkg/ai functions (tools_prepare.go:
// resolveStepTools line 10, orderStepTools line 28) and the per-provider
// tool converters; no exported entry point returns the model-facing list.
func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/prompt/prepare-tools.test.ts", Spec: PureSpec{NeedsHook: map[string]string{
		"prepareTools": "pkg/ai.orderStepTools / resolveStepTools are unexported (core area)",
	}}})
}
