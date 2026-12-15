package prompt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/atob"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// coverage2PNG is the 1x1 PNG of r86genPNGBase64 as bytes.
func coverage2PNG(t *testing.T) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(r86genPNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func coverage2ContentOutput(blocks ...types.ToolResultContentBlock) *types.ToolResultOutput {
	return &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: blocks}
}

// TS standardizePrompt: InvalidPromptError "Invalid prompt: <message>"; the
// "empty prompt string counts as unset" rule is a documented Go difference.
func TestCoverage2ValidatePromptInput(t *testing.T) {
	user := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}
	for _, tc := range []struct {
		name     string
		prompt   string
		messages []types.Message
		want     string // "" means no error
	}{
		{"prompt only", "hello", nil, ""},
		{"messages only", "", user, ""},
		{"both", "hello", user, "Invalid prompt: prompt and messages cannot be defined at the same time"},
		{"neither", "", nil, "Invalid prompt: prompt or messages must be defined"},
		{"empty messages", "", []types.Message{}, "Invalid prompt: messages must not be empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePromptInput(tc.prompt, tc.messages)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("error = %v, want nil", err)
				}
				return
			}
			var invalid *providererrors.InvalidPromptError
			if !errors.As(err, &invalid) {
				t.Fatalf("error = %T %v, want *InvalidPromptError", err, err)
			}
			if err.Error() != tc.want {
				t.Fatalf("error = %q, want %q", err.Error(), tc.want)
			}
			if invalid.Prompt != tc.prompt {
				t.Fatalf("Prompt = %v, want %q", invalid.Prompt, tc.prompt)
			}
		})
	}
}

func TestCoverage2PromptErrorTexts(t *testing.T) {
	if got, want := (&InvalidInlineDataURLError{Value: "data:x"}).Error(), `invalid inline data URL "data:x"`; got != want {
		t.Fatalf("InvalidInlineDataURLError without cause = %q, want %q", got, want)
	}

	// The system-message error is an InvalidPromptError for errors.As, with
	// TS standardizePrompt's message.
	_, err := NormalizePromptWithDownloadSupport(context.Background(), types.Prompt{Messages: []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "s"}}},
	}}, false, nil, nil)
	var system *UnsupportedSystemMessageError
	if !errors.As(err, &system) {
		t.Fatalf("error = %T %v, want *UnsupportedSystemMessageError", err, err)
	}
	var invalid *providererrors.InvalidPromptError
	if !errors.As(err, &invalid) {
		t.Fatalf("error %v must unwrap to *InvalidPromptError", err)
	}
	const want = "Invalid prompt: System messages are not allowed in the prompt or messages fields. Use the instructions option instead."
	if err.Error() != want || invalid.Message != unsupportedSystemMessageText {
		t.Fatalf("error = %q / message %q", err.Error(), invalid.Message)
	}
}

func TestCoverage2AdaptURLDownload(t *testing.T) {
	if AdaptURLDownload(nil) != nil {
		t.Fatal("AdaptURLDownload(nil) must be nil")
	}
	var asked []string
	adapted := AdaptURLDownload(func(_ context.Context, url string) ([]byte, error) {
		asked = append(asked, url)
		if url == "https://example.com/bad" {
			return nil, errors.New("boom")
		}
		return []byte("body:" + url), nil
	})
	results, err := adapted(context.Background(), []DownloadRequest{
		{URL: "https://example.com/a", IsURLSupportedByModel: true},
		{URL: "https://example.com/b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []*DownloadResult{nil, {Data: []byte("body:https://example.com/b")}}
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("results = %#v, want %#v", results, want)
	}
	if !reflect.DeepEqual(asked, []string{"https://example.com/b"}) {
		t.Fatalf("download called for %v, want only the unsupported URL", asked)
	}

	results, err = adapted(context.Background(), []DownloadRequest{{URL: "https://example.com/bad"}})
	if err == nil || err.Error() != "boom" || results != nil {
		t.Fatalf("results = %v, err = %v; want nil, boom", results, err)
	}
}

func TestCoverage2NormalizePromptWithDownloads(t *testing.T) {
	userURL := func(url string) []types.Message {
		return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
			types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, MediaType: "text/plain"},
		}}}
	}

	got, err := NormalizePromptWithDownloads(context.Background(), types.Prompt{Messages: userURL("https://example.com/a.txt")}, false,
		func(_ context.Context, url string) ([]byte, error) { return []byte("hello " + url), nil })
	if err != nil {
		t.Fatal(err)
	}
	want := types.FileContent{
		FileData:  types.FileData{Type: types.FileDataTypeData, Data: []byte("hello https://example.com/a.txt"), MediaType: "text/plain"},
		Data:      []byte("hello https://example.com/a.txt"),
		MediaType: "text/plain",
	}
	if len(got.Messages) != 1 || !reflect.DeepEqual(got.Messages[0].Content, []types.ContentPart{want}) {
		t.Fatalf("messages = %#v, want content %#v", got.Messages, want)
	}

	// A failing download aborts the conversion with the download's error.
	_, err = NormalizePromptWithDownloads(context.Background(), types.Prompt{Messages: userURL("https://example.com/a.txt")}, false,
		func(context.Context, string) ([]byte, error) { return nil, errors.New("download failed") })
	if err == nil || err.Error() != "download failed" {
		t.Fatalf("error = %v, want download failed", err)
	}

	// Without a download function the URL stays a URL.
	got, err = NormalizePromptWithDownloads(context.Background(), types.Prompt{Messages: userURL("https://example.com/a.txt")}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := got.Messages[0].Content[0].(types.FileContent); f.FileData.Type != types.FileDataTypeURL || f.URL != "https://example.com/a.txt" {
		t.Fatalf("file = %#v, want the URL kept", f)
	}
}

func TestCoverage2DownloadToolResultFiles(t *testing.T) {
	messages := []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: coverage2ContentOutput(
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/doc.pdf"}, MediaType: "application/pdf"},
		)},
	}}}
	got, err := DownloadToolResultFiles(context.Background(), messages,
		func(_ context.Context, url string) ([]byte, error) { return []byte("pdf:" + url), nil })
	if err != nil {
		t.Fatal(err)
	}
	block := got[0].Content[0].(types.ToolResultContent).Output.Content[0]
	want := types.FileContentBlock{
		FileData:  types.FileData{Type: types.FileDataTypeData, Data: []byte("pdf:https://example.com/doc.pdf"), MediaType: "application/pdf"},
		Data:      []byte("pdf:https://example.com/doc.pdf"),
		MediaType: "application/pdf",
	}
	if !reflect.DeepEqual(block, types.ToolResultContentBlock(want)) {
		t.Fatalf("block = %#v, want %#v", block, want)
	}
	// The input is not modified.
	if in := messages[0].Content[0].(types.ToolResultContent).Output.Content[0].(types.FileContentBlock); in.FileData.Type != types.FileDataTypeURL {
		t.Fatalf("input block changed: %#v", in)
	}

	// nil download: messages come back as they are.
	same, err := DownloadToolResultFiles(context.Background(), messages, nil)
	if err != nil || !reflect.DeepEqual(same, messages) {
		t.Fatalf("nil download: %v, %v", same, err)
	}
}

func TestCoverage2DownloadUnsupportedFileURLsContract(t *testing.T) {
	ctx := context.Background()
	userFile := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.txt"}, MediaType: "text/plain"},
	}}}

	t.Run("download error", func(t *testing.T) {
		got, err := DownloadUnsupportedFileURLs(ctx, userFile, func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return nil, errors.New("network down")
		}, nil)
		if got != nil || err == nil || err.Error() != "network down" {
			t.Fatalf("got %v, %v; want nil, network down", got, err)
		}
	})
	t.Run("result count mismatch", func(t *testing.T) {
		_, err := DownloadUnsupportedFileURLs(ctx, userFile, func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return []*DownloadResult{nil, nil}, nil
		}, nil)
		if err == nil || err.Error() != "download returned 2 results for 1 requests" {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("all results nil leaves messages", func(t *testing.T) {
		got, err := DownloadUnsupportedFileURLs(ctx, userFile, func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return []*DownloadResult{nil}, nil
		}, nil)
		if err != nil || !reflect.DeepEqual(got, userFile) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("nil results leave messages", func(t *testing.T) {
		got, err := DownloadUnsupportedFileURLs(ctx, userFile, func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return nil, nil
		}, nil)
		if err != nil || !reflect.DeepEqual(got, userFile) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}

// The planned requests carry the URL serialized like `new URL(url).href`
// (TS plannedDownloads), and the supported flag from the checker; parts that
// have no URL plan nothing. A URL that does not parse keeps its text.
func TestCoverage2DownloadPlanKeysAndPointerVariants(t *testing.T) {
	ctx := context.Background()
	urlFile := func(url, mediaType string) types.FileContent {
		return types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, MediaType: mediaType}
	}
	urlBlock := func(url, mediaType string) types.FileContentBlock {
		return types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, MediaType: mediaType}
	}
	userFile := urlFile("https://Example.com/a.txt", "text/plain")
	toolFile := urlBlock("https://example.com/b.txt", "text/plain")
	missFile := urlBlock("https://example.com/miss.txt", "text/plain")
	nilFile := (*types.FileContent)(nil)
	nilResult := (*types.ToolResultContent)(nil)
	nilBlock := (*types.FileContentBlock)(nil)
	textOutput := &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "plain"}

	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{
			&userFile,
			nilFile,
			types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("inline")}, MediaType: "text/plain"},
			types.TextContent{Text: "note"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			&types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: coverage2ContentOutput(&toolFile, nilBlock, types.TextContentBlock{Text: "t"}, missFile)},
			nilResult,
			types.ToolResultContent{ToolCallID: "c2", ToolName: "t", Output: textOutput},
		}},
	}

	var planned []DownloadRequest
	got, err := DownloadUnsupportedFileURLs(ctx, messages, func(_ context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
		planned = requests
		return []*DownloadResult{
			{Data: []byte("A"), MediaType: "text/plain"},
			{Data: []byte("B")},
			nil,
		}, nil
	}, func(mediaType, url string) bool { return url == "https://example.com/miss.txt" })
	if err != nil {
		t.Fatal(err)
	}
	wantPlan := []DownloadRequest{
		{URL: "https://example.com/a.txt"},
		{URL: "https://example.com/b.txt"},
		{URL: "https://example.com/miss.txt", IsURLSupportedByModel: true},
	}
	if !reflect.DeepEqual(planned, wantPlan) {
		t.Fatalf("planned = %#v, want %#v", planned, wantPlan)
	}

	// User file (pointer variant) downloaded; nil pointer and inline data kept.
	userContent := got[0].Content
	wantUser := &types.FileContent{
		FileData:  types.FileData{Type: types.FileDataTypeData, Data: []byte("A"), MediaType: "text/plain"},
		Data:      []byte("A"),
		MediaType: "text/plain",
	}
	if !reflect.DeepEqual(userContent[0], types.ContentPart(wantUser)) {
		t.Fatalf("user[0] = %#v, want %#v", userContent[0], wantUser)
	}
	if !reflect.DeepEqual(userContent[1:], messages[0].Content[1:]) {
		t.Fatalf("user[1:] = %#v, want unchanged %#v", userContent[1:], messages[0].Content[1:])
	}
	// The caller's pointer target is not modified.
	if userFile.FileData.Type != types.FileDataTypeURL {
		t.Fatalf("input file modified: %#v", userFile)
	}

	// Tool message: pointer result with pointer block downloaded, nil block,
	// text block and the unrequested URL kept, nil result and text output kept.
	toolContent := got[1].Content
	result := toolContent[0].(*types.ToolResultContent)
	wantBlocks := []types.ToolResultContentBlock{
		&types.FileContentBlock{
			FileData:  types.FileData{Type: types.FileDataTypeData, Data: []byte("B"), MediaType: "text/plain"},
			Data:      []byte("B"),
			MediaType: "text/plain",
		},
		nilBlock,
		types.TextContentBlock{Text: "t"},
		missFile,
	}
	if !reflect.DeepEqual(result.Output.Content, wantBlocks) {
		t.Fatalf("blocks = %#v, want %#v", result.Output.Content, wantBlocks)
	}
	if !reflect.DeepEqual(toolContent[1:], messages[1].Content[1:]) {
		t.Fatalf("tool[1:] = %#v, want unchanged", toolContent[1:])
	}

	// A URL the URL parser rejects is planned and matched under its own text.
	var key string
	_, err = DownloadUnsupportedFileURLs(ctx, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		urlFile("not a url", "text/plain"),
	}}}, func(_ context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
		key = requests[0].URL
		return []*DownloadResult{nil}, nil
	}, nil)
	if err != nil || key != "not a url" {
		t.Fatalf("key = %q, err = %v; want the raw text", key, err)
	}
}

// Downloaded media types follow convertPartToLanguageModelPart: the download's
// type replaces a missing or partial (image/*) declared type only.
func TestCoverage2DownloadedPointerToolResultKeepsDeclaredFullType(t *testing.T) {
	block := types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/x"}, MediaType: "image/*"}
	messages := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "c1", ToolName: "t", ProviderExecuted: true},
		&types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: coverage2ContentOutput(block)},
	}}}
	got, err := DownloadUnsupportedFileURLs(context.Background(), messages, func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
		return []*DownloadResult{{Data: []byte("img"), MediaType: "image/gif"}}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := got[0].Content[1].(*types.ToolResultContent).Output.Content[0].(types.FileContentBlock)
	if out.MediaType != "image/gif" || out.FileData.MediaType != "image/gif" || string(out.Data) != "img" {
		t.Fatalf("block = %#v, want image/gif replacing image/*", out)
	}
}

func TestCoverage2SniffImageMediaTypes(t *testing.T) {
	ctx := context.Background()
	png := coverage2PNG(t)
	run := func(t *testing.T, allowSystem bool, messages ...types.Message) []types.Message {
		t.Helper()
		got, err := NormalizePromptWithDownloadSupport(ctx, types.Prompt{Messages: messages}, allowSystem, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got.Messages
	}

	// NormalizePrompt turns pointer parts and blocks into values and drops nil
	// ones before the sniff runs, so the sniff sees values only.
	t.Run("pointer inputs are sniffed as values", func(t *testing.T) {
		pngFile := &types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: png}, MediaType: "image", MimeType: "image"}
		pngBlock := &types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: png, MediaType: "image/jpeg"}, Data: png, MediaType: "image/jpeg"}
		got := run(t, true,
			types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "sys"}}},
			types.Message{Role: types.RoleUser, Content: []types.ContentPart{pngFile, (*types.FileContent)(nil)}},
			types.Message{Role: types.RoleTool, Content: []types.ContentPart{
				&types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: coverage2ContentOutput(
					pngBlock,
					(*types.FileContentBlock)(nil),
					types.TextContentBlock{Text: "t"},
					types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/p.png", MediaType: "image/png"}, MediaType: "image/png"},
				)},
				(*types.ToolResultContent)(nil),
			}},
		)
		wantSystem := types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "sys"}}}
		if !reflect.DeepEqual(got[0], wantSystem) {
			t.Fatalf("system message = %#v, want it unchanged", got[0])
		}
		wantFile := types.FileContent{
			FileData:  types.FileData{Type: types.FileDataTypeData, Data: png, MediaType: "image/png"},
			Data:      png,
			MediaType: "image/png",
			MimeType:  "image/png",
		}
		if !reflect.DeepEqual(got[1].Content, []types.ContentPart{wantFile}) {
			t.Fatalf("user content = %#v, want [%#v]", got[1].Content, wantFile)
		}
		wantBlocks := []types.ToolResultContentBlock{
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: png, MediaType: "image/png"}, Data: png, MediaType: "image/png"},
			types.TextContentBlock{Text: "t"},
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/p.png", MediaType: "image/png"}, MediaType: "image/png", URL: "https://example.com/p.png"},
		}
		if len(got[2].Content) != 1 {
			t.Fatalf("tool content = %#v, want the nil result pointer dropped", got[2].Content)
		}
		if out := got[2].Content[0].(types.ToolResultContent).Output.Content; !reflect.DeepEqual(out, wantBlocks) {
			t.Fatalf("tool blocks = %#v, want %#v", out, wantBlocks)
		}
		// The caller's pointer targets are untouched.
		if pngFile.MediaType != "image" || pngBlock.MediaType != "image/jpeg" {
			t.Fatalf("inputs modified: %#v %#v", pngFile, pngBlock)
		}
	})

	t.Run("data variant without bytes is not sniffed", func(t *testing.T) {
		part := types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, MediaType: "text/plain"}, MediaType: "text/plain"}
		got := run(t, false, types.Message{Role: types.RoleUser, Content: []types.ContentPart{part}})
		want := part
		want.MimeType = "text/plain"
		if !reflect.DeepEqual(got[0].Content[0], types.ContentPart(want)) {
			t.Fatalf("part = %#v, want %#v", got[0].Content[0], want)
		}
	})

	t.Run("tool result base64 string that is not base64 fails", func(t *testing.T) {
		_, err := NormalizePromptWithDownloadSupport(ctx, types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: coverage2ContentOutput(
				types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "!!!notbase64"}, MediaType: "image/png"},
			)},
		}}}}, false, nil, nil)
		var invalid *atob.InvalidCharacterError
		if !errors.As(err, &invalid) || invalid.Message != "Invalid character" {
			t.Fatalf("error = %T %v, want atob InvalidCharacterError \"Invalid character\"", err, err)
		}
	})

	t.Run("legacy file-data block keeps its declared type", func(t *testing.T) {
		var output types.ToolResultOutput
		if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"file-data","data":"`+r86genPNGBase64+`","mediaType":"application/octet-stream"}]}`), &output); err != nil {
			t.Fatal(err)
		}
		got := run(t, false, types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &output}}})
		block := got[0].Content[0].(types.ToolResultContent).Output.Content[0].(types.FileContentBlock)
		if block.MediaType != "application/octet-stream" {
			t.Fatalf("media type = %q, want the declared type kept (TS returns legacy items unconverted)", block.MediaType)
		}
	})
}

func TestCoverage2RemoveEmptyTextPartsKeepsNilPointer(t *testing.T) {
	nilText := (*types.TextContent)(nil)
	got, err := NormalizePromptWithDownloadSupport(context.Background(), types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: ""}, nilText, &types.TextContent{Text: ""}, types.TextContent{Text: "kept"}}},
	}}, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []types.ContentPart{nilText, types.TextContent{Text: "kept"}}
	if !reflect.DeepEqual(got.Messages[0].Content, want) {
		t.Fatalf("content = %#v, want %#v", got.Messages[0].Content, want)
	}
}

func TestCoverage2DeprecatedContentWarningsImageParts(t *testing.T) {
	warning := types.Warning{Type: "deprecated", Setting: `"image" content part`, Message: ImageContentPartDeprecation}
	got := DeprecatedContentWarnings(types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.ImageContent{Image: []byte{1}, MimeType: "image/png"},
		types.TextContent{Text: "x"},
		(*types.ImageContent)(nil),
		&types.ImageContent{URL: "https://example.com/a.png"},
	}})
	if !reflect.DeepEqual(got, []types.Warning{warning, warning}) {
		t.Fatalf("warnings = %#v, want two image warnings", got)
	}

	// A legacy tool-result item behind a pointer block warns like the value.
	var output types.ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"image-url","url":"https://example.com/a.png"}]}`), &output); err != nil {
		t.Fatal(err)
	}
	legacy := output.Content[0].(types.FileContentBlock)
	want, ok := legacy.DeprecationWarning()
	if !ok {
		t.Fatal("image-url block must carry a deprecation warning")
	}
	pointerOutput := coverage2ContentOutput(&legacy, (*types.FileContentBlock)(nil), types.TextContentBlock{Text: "t"})
	got = DeprecatedContentWarnings(types.Message{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: pointerOutput},
	}})
	if !reflect.DeepEqual(got, []types.Warning{want}) {
		t.Fatalf("warnings = %#v, want [%#v]", got, want)
	}
}

func TestCoverage2NormalizeErrorsReachTheCaller(t *testing.T) {
	bad := "not a url"
	badFile := types.FileData{Type: types.FileDataTypeURL, URL: bad}
	badBlock := types.FileContentBlock{FileData: badFile}
	toolOutput := func(blocks ...types.ToolResultContentBlock) *types.ToolResultOutput {
		return coverage2ContentOutput(blocks...)
	}

	parts := map[string]types.ContentPart{
		"image value":             types.ImageContent{URL: bad},
		"image pointer":           &types.ImageContent{URL: bad},
		"file value":              types.FileContent{FileData: badFile, MediaType: "text/plain"},
		"file pointer":            &types.FileContent{FileData: badFile, MediaType: "text/plain"},
		"reasoning file value":    types.ReasoningFileContent{FileData: badFile, MediaType: "image/png"},
		"reasoning file pointer":  &types.ReasoningFileContent{FileData: badFile, MediaType: "image/png"},
		"tool result value":       types.ToolResultContent{ToolCallID: "c", Output: toolOutput(badBlock)},
		"tool result pointer":     &types.ToolResultContent{ToolCallID: "c", Output: toolOutput(badBlock)},
		"tool result block ptr":   types.ToolResultContent{ToolCallID: "c", Output: toolOutput(&badBlock)},
		"tool result block value": types.ToolResultContent{ToolCallID: "c", Output: toolOutput(badBlock)},
	}
	for name, part := range parts {
		t.Run(name, func(t *testing.T) {
			got, err := NormalizeContentParts([]types.ContentPart{part})
			var invalid *InvalidURLError
			if !errors.As(err, &invalid) || invalid.URL != bad || err.Error() != "Invalid URL" || got != nil {
				t.Fatalf("got %v, error %T %v; want nil and *InvalidURLError for %q", got, err, err, bad)
			}
			messages, err := NormalizeMessages([]types.Message{{Role: types.RoleUser, Content: []types.ContentPart{part}}}, false)
			if !errors.As(err, &invalid) || messages != nil {
				t.Fatalf("NormalizeMessages = %v, %v; want nil and the same error", messages, err)
			}
			if _, err := NormalizePrompt(types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{part}}}}, false); !errors.As(err, &invalid) {
				t.Fatalf("NormalizePrompt error = %v", err)
			}
		})
	}

	// No messages: the same (empty) slice comes back with no error.
	empty := []types.Message{}
	if got, err := NormalizeMessages(empty, false); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("NormalizeMessages(empty) = %#v, %v", got, err)
	}
}

func TestCoverage2NormalizeContentPartsPointerToolResult(t *testing.T) {
	png := coverage2PNG(t)
	got, err := NormalizeContentParts([]types.ContentPart{
		&types.ToolResultContent{ToolCallID: "c", ToolName: "t", Output: coverage2ContentOutput(
			&types.FileContentBlock{Data: png, MediaType: "image/png"},
			types.TextContentBlock{Text: "t"},
			(*types.FileContentBlock)(nil),
			&types.ImageContentBlock{Data: png},
		)},
		(*types.ToolResultContent)(nil),
		types.ReasoningFileContent{Data: []byte{1, 2}, MediaType: "image/png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("parts = %#v, want the nil result pointer dropped", got)
	}
	result, ok := got[0].(types.ToolResultContent)
	if !ok {
		t.Fatalf("part 0 = %T, want a normalized ToolResultContent value", got[0])
	}
	wantBlocks := []types.ToolResultContentBlock{
		types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: png, MediaType: "image/png"}, Data: png, MediaType: "image/png"},
		types.TextContentBlock{Text: "t"},
		types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: png, MediaType: "image"}, Data: png, MediaType: "image"},
	}
	if !reflect.DeepEqual(result.Output.Content, wantBlocks) {
		t.Fatalf("blocks = %#v, want %#v", result.Output.Content, wantBlocks)
	}
	wantReasoning := types.ReasoningFileContent{
		FileData:  types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2}, MediaType: "image/png"},
		MediaType: "image/png",
		Data:      []byte{1, 2},
	}
	if !reflect.DeepEqual(got[1], types.ContentPart(wantReasoning)) {
		t.Fatalf("reasoning part = %#v, want %#v", got[1], wantReasoning)
	}
}

func TestCoverage2NormalizeFileData(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      types.FileData
		want    types.FileData
		wantErr string
	}{
		{name: "zero value passes", in: types.FileData{}, want: types.FileData{}},
		{name: "reference map", in: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-1"}},
			want: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-1"}}},
		{name: "empty reference passes through as in TS", in: types.FileData{Type: types.FileDataTypeReference}, want: types.FileData{Type: types.FileDataTypeReference}},
		{name: "unknown type", in: types.FileData{Type: "bogus"}, wantErr: `unsupported file data type "bogus"`},
		{name: "data with data URL in URL field", in: types.FileData{Type: types.FileDataTypeData, URL: "data:text/plain;base64,aGk="},
			wantErr: `invalid inline data URL "data:text/plain;base64,aGk=": data URLs must use the "url" variant, not "data"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeFileData(tc.in)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				if got.Type != "" {
					t.Fatalf("data on error = %#v", got)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, %v; want %#v", got, err, tc.want)
			}
		})
	}
	_, err := NormalizeFileData(types.FileData{Type: types.FileDataTypeData, URL: "data:x,y"})
	var inline *InvalidInlineDataURLError
	if !errors.As(err, &inline) || inline.Value != "data:x,y" {
		t.Fatalf("error = %T %v, want *InvalidInlineDataURLError", err, err)
	}
}

// The legacy reference and text fields of a tool-result file block are folded
// into FileData like the user file part's (TS file data variants).
func TestCoverage2NormalizeToolResultFileContentLegacyFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   types.FileContentBlock
		want types.FileContentBlock
	}{
		{
			name: "reference",
			in:   types.FileContentBlock{Reference: "file-1", MediaType: "application/pdf"},
			want: types.FileContentBlock{
				FileData:  types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"": "file-1"}, MediaType: "application/pdf"},
				Reference: "file-1",
				MediaType: "application/pdf",
			},
		},
		{
			name: "text",
			in:   types.FileContentBlock{Text: "hello", MediaType: "text/plain"},
			want: types.FileContentBlock{
				FileData:  types.FileData{Type: types.FileDataTypeText, Text: "hello", MediaType: "text/plain"},
				Text:      "hello",
				MediaType: "text/plain",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeToolResultFileContent(tc.in)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, %v; want %#v", got, err, tc.want)
			}
		})
	}
}

func TestCoverage2NormalizeReasoningFileContent(t *testing.T) {
	got, err := NormalizeReasoningFileContent(types.ReasoningFileContent{Data: []byte{9}, MediaType: "image/png"})
	want := types.ReasoningFileContent{
		FileData:  types.FileData{Type: types.FileDataTypeData, Data: []byte{9}, MediaType: "image/png"},
		MediaType: "image/png",
		Data:      []byte{9},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v; want %#v", got, err, want)
	}

	_, err = NormalizeReasoningFileContent(types.ReasoningFileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "not a url"}})
	var invalid *InvalidURLError
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %T %v, want *InvalidURLError", err, err)
	}

	// TS: `Unsupported reasoning-file data type: reference`.
	_, err = NormalizeReasoningFileContent(types.ReasoningFileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"p": "f"}}})
	var constraint *ReasoningFileConstraintError
	if !errors.As(err, &constraint) || err.Error() != "Unsupported reasoning-file data type: reference" {
		t.Fatalf("error = %T %v", err, err)
	}
}

// TS splitDataUrl: `dataUrl.split(',')` keeps only the text between the first
// two commas as the base64 content.
func TestCoverage2ParseDataURLStopsAtSecondComma(t *testing.T) {
	got, err := ParseDataURL("data:text/plain;base64,aGk=,ignored")
	if err != nil || string(got.Data) != "hi" || got.MediaType != "text/plain" || got.Type != types.FileDataTypeData {
		t.Fatalf("got %#v, %v", got, err)
	}
}

// An empty reference passes core conversion (TS convertToLanguageModelV4FilePart)
// and fails in the provider with the typed error naming the missing key.
func TestCoverage2EmptyReferenceFailsInTheProvider(t *testing.T) {
	part := types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{}}, MediaType: "application/pdf"}
	normalized, err := NormalizeFileContent(part)
	if err != nil || normalized.FileData.Type != types.FileDataTypeReference || len(normalized.FileData.Reference) != 0 {
		t.Fatalf("normalized = %#v, %v", normalized, err)
	}
	_, err = ConvertToAnthropicPrompt([]types.Message{coverage2User(normalized)}, AnthropicPromptOptions{})
	var missing *providererrors.NoSuchProviderReferenceError
	if !errors.As(err, &missing) || missing.Provider != "anthropic" || len(missing.Reference) != 0 {
		t.Fatalf("error = %T %v, want *NoSuchProviderReferenceError for anthropic", err, err)
	}
}
