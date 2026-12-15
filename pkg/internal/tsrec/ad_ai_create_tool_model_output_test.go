package tsrec

// createToolModelOutput({toolCallId, input, output, tool, errorMode}): the Go
// implementation is pkg/ai createUIToolModelOutput (convert_to_model_messages.go),
// unexported; no exported function of pkg/ai, pkg/providerutils or
// pkg/provider calls it with these arguments. Needs an area hook (an exported
// entry point or an export_test-style shim in pkg/ai, which core owns).
func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/prompt/create-tool-model-output.test.ts", Spec: PureSpec{NeedsHook: map[string]string{
		"createToolModelOutput": "pkg/ai.createUIToolModelOutput is unexported",
	}}})
}
