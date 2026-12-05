package jsonorder

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	decoded  = "argument is a decoded tree (jsonorder.Parse output of received or caller text)"
	sdkBuilt = "argument is an ordered tree the SDK builds itself (jsonorder.New / Set of decoded values)"
)

// reviewedStringifyCallers lists every function in non-test pkg/ that calls
// jsonorder.Stringify (key: "<path under pkg/>|<enclosing function>"), with the
// reason its argument cannot be a caller's shared ladder: Stringify is a writer
// with no error path (a Path guard cuts a cycle, but nothing bounds the output of
// a value that holds one container from many places), so a caller that passes
// an arbitrary caller value is a defect, not an entry here.
var reviewedStringifyCallers = map[string]string{
	"ai/tool_call_pipeline.go|newToolInputTypeValidationError":                       decoded,
	"codemode/tool_prompt.go|renderToolExampleCall":                                  "jsOrderedExample copies the tool's example under its own cycleguard.Path into a fresh ordered tree",
	"harness/fx/internal/libfx/authorizer.go|withoutCredentials":                     decoded,
	"harness/fx/session.go|orderedJSON":                                              decoded,
	"harness/fx/subscription_store.go|credentialDocumentText":                        "argument is the *Object parseCredentialDocument decoded from the credential file",
	"harness/fx/subscription_store.go|keyringStore":                                  "argument is the *Object parseCredentialDocument decoded from the credential store",
	"harness/fx/transport.go|prepareBody":                                            "argument is an *Object decoded from the request body, plus Set of decoded response-format trees and SDK constants",
	"harness/grokbuild/subscription.go|canonicalJSON":                                decoded,
	"internal/tsfixture/tsfixture.go|registerOrderedToolInputs":                      "test-fixture harness: argument is a decoded tree of the recorded fixture",
	"internal/tsfixture/wire.go|RawResponseFormatSchema":                             "test-fixture harness: argument is a decoded tree of the recorded fixture",
	"internal/zodjson/zodjson.go|Stringify":                                          "pick copies a decoded tree by the schema spec: its result is a tree no larger than the input",
	"internal/zodlite/zodlite.go|CompactJSON":                                        decoded,
	"langchain/transport.go|readRemoteGraphEvents":                                   decoded,
	"mcp/client.go|zodErrorMessage":                                                  "issues are built by the SDK from a decoded request (elicitationRequestIssues)",
	"mcp/client.go|parseElicitationRequestParams":                                    "issues are built by the SDK from a decoded request (elicitationRequestIssues)",
	"mcp/types.go|jsonStringifyRaw":                                                  "jsNumbers copies a decoded tree",
	"providers/anthropic/ordered_input.go|inputText":                                 decoded,
	"providers/bedrock/language_model.go|converseInputText":                          decoded,
	"providers/bfl/errors.go|bflStatusErrorText":                                     decoded,
	"providers/bfl/video_model.go|describePollDetails":                               decoded,
	"providers/cohere/citations.go|mapCohereCitationToSourceID":                      sdkBuilt,
	"providers/cohere/reranking_model.go|cohereStringifyDocument":                    decoded,
	"providers/elevenlabs/speech_stream.go|orderedErrorText":                         decoded,
	"providers/fal/speech_model.go|DoGenerate":                                       "the body's option values come from providerutils.NormalizeOptionsJSON, a JSON round trip (a decoded tree)",
	"providers/gateway/provider.go|gatewayErrorMessageText":                          decoded,
	"providers/gateway/video_model.go|gatewayVideoErrorEventText":                    sdkBuilt,
	"providers/google/realtime_model.go|parseEvent":                                  decoded,
	"providers/google/video_model.go|zodStripText":                                   "zodStrip copies a decoded tree by the schema shape",
	"providers/googlevertex/video_model.go|zodStripText":                             "zodStrip copies a decoded tree by the schema shape",
	"providers/mistral/conversation_model.go|DoGenerate":                             decoded,
	"providers/openai/responses/expand_parallel_tool_call.go|ExpandParallelToolCall": decoded,
	"providers/perplexity/convert_input.go|perplexityToolCallArguments":              decoded,
	"providers/prodia/video_model.go|prodiaErrorMessageText":                         decoded,
	"providers/typesafeai/decision_model.go|typesafeErrorMessageMatched":             decoded,
	"providers/voyage/reranking_model.go|stringifyDocument":                          decoded,
	"providerutils/stringify_ordered.go|StringifyOrdered":                            "orderTree copies the value under its own cycleguard.Path into a fresh ordered tree",
	"providerutils/stringify_ordered.go|StringifyOrderedErr":                         "orderTreeChecked copies the value under its own cycleguard.Path into a fresh ordered tree",
	"providerutils/tool/converter.go|withOrderedConstraintValues":                    decoded,
	"telemetry/legacy_prompt_messages.go|legacyPromptMessagesJSON":                   "the list holds the ordered objects decoded from the message JSON",
	"telemetry/registry.go|OnStepEnd":                                                decoded,
}

// Every function in non-test pkg/ that calls (or takes the value of)
// jsonorder.Stringify is in the reviewed list, and every entry still has a
// caller. A new caller fails here until its argument is shown to be a decoded
// tree or an SDK-built value and added with that reason.
func TestR116crcoreStringifyCallers(t *testing.T) {
	root := filepath.Join("..", "..") // pkg/
	fset := token.NewFileSet()
	found := map[string]bool{}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/jsonorder/") {
			return nil // the package's own writers (Object.MarshalJSON, Hinted)
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		local := ""
		for _, im := range f.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			if !strings.HasSuffix(path, "/pkg/internal/jsonorder") {
				continue
			}
			local = "jsonorder"
			if im.Name != nil {
				local = im.Name.Name
			}
		}
		if local == "" {
			return nil
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				se, ok := n.(*ast.SelectorExpr)
				if !ok || se.Sel.Name != "Stringify" {
					return true
				}
				if id, ok := se.X.(*ast.Ident); ok && id.Name == local {
					found[rel+"|"+fd.Name.Name] = true
				}
				return true
			})
		}
		// a package-level var or const holding the function value
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			ast.Inspect(gd, func(n ast.Node) bool {
				se, ok := n.(*ast.SelectorExpr)
				if ok && se.Sel.Name == "Stringify" {
					if id, ok := se.X.(*ast.Ident); ok && id.Name == local {
						found[rel+"|<package-level>"] = true
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := reviewedStringifyCallers[k]; !ok {
			t.Errorf("%s calls jsonorder.Stringify and is not in reviewedStringifyCallers: show that its argument is a decoded tree or an SDK-built value, then add it with that reason", k)
		}
	}
	for k := range reviewedStringifyCallers {
		if !found[k] {
			t.Errorf("reviewedStringifyCallers entry %s has no caller any more: delete it", k)
		}
	}
}
