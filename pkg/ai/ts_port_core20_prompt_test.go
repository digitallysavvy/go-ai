package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/ai/src/prompt/convert-to-language-model-prompt.test.ts.
// The Go counterpart of TS convertToLanguageModelPrompt is the per-step
// conversion GenerateText runs before DoGenerate (generate.go,
// promptutils.NormalizePromptWithDownloadSupport + validation), so each case
// drives GenerateText with a recording model and asserts the prompt the model
// receives. Expected values are the TS snapshot values, rendered by
// core20Render (see below); TS `undefined` fields are simply absent.

// core20Model records the prompt of its first call and, when supported is
// non-nil, advertises it as SupportedURLs (TS supportedUrls).
type core20Model struct {
	testutil.MockLanguageModel
	supported map[string][]string
}

func (m *core20Model) SupportedURLs() map[string][]string { return m.supported }

// core20Opts is the input of one conversion (TS convertToLanguageModelPrompt
// arguments: prompt.instructions, prompt.messages, supportedUrls, download).
type core20Opts struct {
	instructions []types.Message // TS instructions as SystemModelMessage[]
	system       string          // TS string instructions
	messages     []types.Message
	supported    map[string][]string // nil: model has no supportedUrls
	download     DownloadFunction
	onWarning    LogWarningsFunction
}

// core20Convert runs one conversion and returns the prompt the model saw.
func core20Convert(t *testing.T, o core20Opts) (types.Prompt, error) {
	t.Helper()
	m := &core20Model{supported: o.supported}
	var got *provider.GenerateOptions
	m.DoGenerateFunc = func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		got = opts
		return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
	}
	dl := o.download
	if dl == nil {
		// TS `download: undefined` uses the default download, which these
		// cases never reach; fail rather than touch the network.
		dl = func(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
			for _, r := range reqs {
				// The request list carries every URL with its support flag;
				// the default download leaves supported ones alone.
				if !r.IsURLSupportedByModel {
					t.Errorf("unexpected download of %v", r)
				}
			}
			return make([]*DownloadResult, len(reqs)), nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := GenerateText(ctx, GenerateTextOptions{
		Model:                m,
		Messages:             o.messages,
		System:               o.system,
		InstructionMessages:  o.instructions,
		ExperimentalDownload: dl,
		OnWarning:            o.onWarning,
	})
	if err != nil {
		return types.Prompt{}, err
	}
	if got == nil {
		t.Fatal("model was not called")
	}
	return got.Prompt, nil
}

// core20Download builds a download function for one expected URL list: each
// request must match wantURLs in order (TS createDefaultDownloadFunction
// callbacks assert the url) and gets results[i].
func core20Download(t *testing.T, wantURLs []string, results ...*DownloadResult) DownloadFunction {
	return func(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
		var urls []string
		for _, r := range reqs {
			urls = append(urls, r.URL)
		}
		if !reflect.DeepEqual(urls, wantURLs) {
			t.Errorf("download requests = %q, want %q", urls, wantURLs)
		}
		return results, nil
	}
}

func core20Data(data string, mediaType string) *DownloadResult {
	return &DownloadResult{Data: []byte(data), MediaType: mediaType}
}

func core20Opt(m map[string]interface{}) string {
	if len(m) == 0 {
		return ""
	}
	return fmt.Sprintf("%v", core20Sorted(m))
}

func core20Sorted(v interface{}) string {
	switch x := v.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("{")
		for i, k := range keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(k + ":" + core20Sorted(x[k]))
		}
		b.WriteString("}")
		return b.String()
	default:
		return fmt.Sprintf("%v", x)
	}
}

// core20B64 renders inline data as its base64 text (TS keeps a data URL's
// payload as a base64 string; Go decodes it to bytes, whose JSON form is the
// same base64 text). Cases that compare that payload set it.
var core20B64 bool

func core20FileData(fd types.FileData) string {
	switch fd.Type {
	case types.FileDataTypeData:
		if core20B64 && fd.DataString == "" {
			return "str:" + base64.StdEncoding.EncodeToString(fd.Data)
		}
		if fd.DataString != "" {
			return "str:" + fd.DataString
		}
		return fmt.Sprintf("bytes:%v", fd.Data)
	case types.FileDataTypeURL:
		if fd.OriginalURL != "" {
			return "url:" + fd.URL + ",orig=" + fd.OriginalURL
		}
		return "url:" + fd.URL
	case types.FileDataTypeReference:
		m := map[string]interface{}{}
		for k, v := range fd.Reference {
			m[k] = v
		}
		return "ref:" + core20Sorted(m)
	case types.FileDataTypeText:
		return "text:" + fd.Text
	}
	return "?" + string(fd.Type)
}

// core20File renders a file part as `file{mt=..,fn=..,data=..}` (mediaType and
// filename are omitted when empty; options appended as po=..).
func core20File(f types.FileContent) string {
	mt := f.MediaType
	if mt == "" {
		mt = f.MimeType
	}
	if mt == "" {
		mt = f.FileData.MediaType
	} else if f.FileData.MediaType != "" && f.FileData.MediaType != mt {
		mt += "!=" + f.FileData.MediaType
	}
	s := "file{mt=" + mt
	if f.Filename != "" {
		s += ",fn=" + f.Filename
	}
	s += ",data=" + core20FileData(f.FileData)
	if po := core20Opt(f.ProviderOptions); po != "" {
		s += ",po=" + po
	}
	return s + "}"
}

func core20Part(p types.ContentPart) string {
	switch x := p.(type) {
	case types.TextContent:
		s := "text{" + x.Text
		if po := core20Opt(x.ProviderOptions); po != "" {
			s += ",po=" + po
		}
		return s + "}"
	case types.FileContent:
		return core20File(x)
	case types.ImageContent:
		return fmt.Sprintf("IMAGE{%v}", x)
	case types.ToolApprovalResponseContent:
		s := fmt.Sprintf("approval-response{%s,approved=%v", x.ApprovalID, x.Approved)
		if x.Reason != "" {
			s += ",reason=" + x.Reason
		}
		if x.ProviderExecuted {
			s += ",pe"
		}
		return s + "}"
	case types.ToolApprovalRequestContent:
		return "approval-request{" + x.ApprovalID + "," + x.ToolCallID + "}"
	case types.ReasoningFileContent:
		fd := x.FileData
		if fd.Type == "" {
			fd = types.FileData{Type: types.FileDataTypeData, Data: x.Data}
		}
		mt := x.MediaType
		if mt == "" {
			mt = fd.MediaType
		}
		s := "reasoning-file{mt=" + mt + ",data=" + core20FileData(fd)
		if po := core20Opt(x.ProviderOptions); po != "" {
			s += ",po=" + po
		}
		return s + "}"
	case types.ToolCallContent:
		s := fmt.Sprintf("call{%s,%s,in=%s", x.ToolCallID, x.ToolName, x.Input)
		if x.ProviderExecuted {
			s += ",pe"
		}
		if po := core20Opt(x.ProviderOptions); po != "" {
			s += ",po=" + po
		}
		return s + "}"
	case types.ToolResultContent:
		s := fmt.Sprintf("result{%s,%s,out=%s", x.ToolCallID, x.ToolName, core20Output(x.Output))
		if x.ProviderExecuted {
			s += ",pe"
		}
		if po := core20Opt(x.ProviderOptions); po != "" {
			s += ",po=" + po
		}
		return s + "}"
	}
	return fmt.Sprintf("%T", p)
}

func core20Output(o *types.ToolResultOutput) string {
	if o == nil {
		return "<nil>"
	}
	s := string(o.Type) + ":"
	if o.Value != nil {
		s += core20Sorted(o.Value)
	}
	var blocks []string
	for _, b := range o.Content {
		switch x := b.(type) {
		case types.FileContentBlock:
			mt := x.MediaType
			if mt == "" {
				mt = x.FileData.MediaType
			} else if x.FileData.MediaType != "" && x.FileData.MediaType != mt {
				mt += "!=" + x.FileData.MediaType
			}
			bs := "file{mt=" + mt
			if x.Filename != "" {
				bs += ",fn=" + x.Filename
			}
			bs += ",data=" + core20FileData(x.FileData)
			if po := core20Opt(x.ProviderOptions); po != "" {
				bs += ",po=" + po
			}
			blocks = append(blocks, bs+"}")
		case types.CustomContentBlock:
			blocks = append(blocks, "custom{po="+core20Opt(x.ProviderOptions)+"}")
		default:
			blocks = append(blocks, fmt.Sprintf("%T:%v", b, b))
		}
	}
	return s + strings.Join(blocks, ";")
}

// core20Render renders the prompt as a list of `role[parts]|po=..` strings.
func core20Render(p types.Prompt) []string {
	var out []string
	if p.System != "" {
		out = append(out, "system:"+p.System)
	}
	for _, m := range p.Messages {
		var parts []string
		for _, c := range m.Content {
			parts = append(parts, core20Part(c))
		}
		s := string(m.Role) + "[" + strings.Join(parts, ";") + "]"
		if po := core20Opt(m.ProviderOptions); po != "" {
			s += "|po=" + po
		}
		out = append(out, s)
	}
	return out
}

func core20Check(t *testing.T, o core20Opts, want []string) {
	t.Helper()
	got, err := core20Convert(t, o)
	if err != nil {
		t.Fatalf("conversion error: %v", err)
	}
	if r := core20Render(got); !reflect.DeepEqual(r, want) {
		t.Fatalf("prompt =\n  %q\nwant\n  %q", r, want)
	}
}

func core20User(parts ...types.ContentPart) []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: parts}}
}

var core20AnyHTTPS = map[string][]string{"*": {`^https://.*$`}}

var _ = regexp.MustCompile

func TestTSPortCore20SystemAndUserMessages(t *testing.T) {
	hello := core20User(types.TextContent{Text: "Hello, world!"})
	t.Run("system", func(t *testing.T) {
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > system message > should convert a SystemModelMessage system message
		t.Run("SystemModelMessage", func(t *testing.T) {
			core20Check(t, core20Opts{
				instructions: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS"}}, ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"value": "test"}}}},
				messages:     hello,
			}, []string{"system[text{INSTRUCTIONS}]|po={test:{value:test}}", "user[text{Hello, world!}]"})
		})
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > system message > should convert an array of SystemModelMessage system messages
		t.Run("array of SystemModelMessage", func(t *testing.T) {
			core20Check(t, core20Opts{
				instructions: []types.Message{
					{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS"}}},
					{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS 2"}}},
				},
				messages: hello,
			}, []string{"system[text{INSTRUCTIONS}]", "system[text{INSTRUCTIONS 2}]", "user[text{Hello, world!}]"})
		})
	})
}

func core20URLFile(url, mediaType string) types.FileContent {
	return types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, MediaType: mediaType}
}

func TestTSPortCore20UserImageParts(t *testing.T) {
	const imageURL = "https://example.com/image.png"
	want := []string{"user[file{mt=image/png,data=bytes:[0 1 2 3]}]"}
	// Go's ImageContent has one URL field, so TS's URL object and string forms
	// are the same input; both rows use it.
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > image parts > should download images for user image parts with URLs when model does not support image URLs
	t.Run("download image with URL object when model does not support image URLs", func(t *testing.T) {
		core20Check(t, core20Opts{
			messages: core20User(types.ImageContent{URL: imageURL}),
			download: core20Download(t, []string{imageURL}, core20Data("\x00\x01\x02\x03", "image/png")),
		}, want)
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > image parts > should download images for user image parts with string URLs when model does not support image URLs
	t.Run("download image with string URL when model does not support image URLs", func(t *testing.T) {
		core20Check(t, core20Opts{
			messages: core20User(types.ImageContent{URL: imageURL}),
			download: core20Download(t, []string{imageURL}, core20Data("\x00\x01\x02\x03", "image/png")),
		}, want)
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > image parts > should pass through provider reference for image parts without conversion
	t.Run("provider reference for image part passes through", func(t *testing.T) {
		// Go's ImageContent has no reference field: the nearest input is a file
		// part with the reference and image/png (the image-to-file conversion
		// of a reference is therefore not exercised).
		core20Check(t, core20Opts{
			messages: core20User(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-abc123", "anthropic": "file-xyz789"}}, MediaType: "image/png"}),
		}, []string{"user[file{mt=image/png,data=ref:{anthropic:file-xyz789,openai:file-abc123}}]"})
	})
}

func TestTSPortCore20UserFileParts(t *testing.T) {
	const pdfURL = "https://example.com/document.pdf"
	pdf := core20URLFile(pdfURL, "application/pdf")
	pdfString := types.FileContent{URL: pdfURL, MediaType: "application/pdf"}
	downloaded := "user[file{mt=application/pdf,data=bytes:[0 1 2 3]}]"
	dlPDF := func(t *testing.T) DownloadFunction {
		return core20Download(t, []string{pdfURL}, core20Data("\x00\x01\x02\x03", "application/pdf"))
	}
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should pass through URLs when the model supports a particular URL
	t.Run("pass through URL when the model supports a particular URL", func(t *testing.T) {
		core20Check(t, core20Opts{messages: core20User(pdf), supported: core20AnyHTTPS},
			[]string{"user[file{mt=application/pdf,data=url:" + pdfURL + "}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should download the URL as an asset when the model does not support a URL
	t.Run("download the URL when the model does not support a URL", func(t *testing.T) {
		// TS regexp for image/* only; PDF unsupported.
		core20Check(t, core20Opts{messages: core20User(pdf), supported: map[string][]string{"image/*": {`^https://.*$`}}, download: dlPDF(t)},
			[]string{downloaded})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should handle file parts with base64 string data
	t.Run("base64 string data", func(t *testing.T) {
		core20Check(t, core20Opts{
			messages:  core20User(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8sIFdvcmxkIQ=="}, MediaType: "text/plain"}),
			supported: map[string][]string{"image/*": {`^https://.*$`}},
		}, []string{"user[file{mt=text/plain,data=str:SGVsbG8sIFdvcmxkIQ==}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should handle file parts with Uint8Array data
	t.Run("Uint8Array data", func(t *testing.T) {
		core20Check(t, core20Opts{
			messages:  core20User(types.FileContent{Data: []byte{72, 101, 108, 108, 111}, MediaType: "text/plain"}),
			supported: map[string][]string{"image/*": {`^https://.*$`}},
		}, []string{"user[file{mt=text/plain,data=bytes:[72 101 108 108 111]}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should download files for user file parts with URL objects when model does not support downloads
	t.Run("download file with URL object when model does not support downloads", func(t *testing.T) {
		core20Check(t, core20Opts{messages: core20User(pdf), download: dlPDF(t)}, []string{downloaded})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should download files for user file parts with string URLs when model does not support downloads
	t.Run("download file with string URL when model does not support downloads", func(t *testing.T) {
		core20Check(t, core20Opts{messages: core20User(pdfString), download: dlPDF(t)}, []string{downloaded})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should download files for user file parts with string URLs when model does not support the particular URL
	t.Run("download file with string URL when model does not support the particular URL", func(t *testing.T) {
		// TS: /^(?!https:\/\/example\.com\/document\.pdf$).*$/ (everything but
		// the document). RE2 has no lookahead; this pattern matches other
		// example.com URLs but not the document URL, which is the same
		// "this URL is unsupported" condition.
		core20Check(t, core20Opts{messages: core20User(pdfString), supported: map[string][]string{"application/pdf": {`^https://example\.com/(?:[^d]|d[^o]).*$`}}, download: dlPDF(t)},
			[]string{downloaded})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > does not download URLs for user file parts for URL objects when model does support the URL
	t.Run("does not download URL object when the model supports the URL", func(t *testing.T) {
		core20Check(t, core20Opts{messages: core20User(pdf), supported: map[string][]string{"application/pdf": {`^https://example\.com/document\.pdf$`}}},
			[]string{"user[file{mt=application/pdf,data=url:" + pdfURL + "}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > it should default to downloading the URL when the model does not provider a supportsUrl function
	t.Run("default to downloading when the model has no supportsUrl function", func(t *testing.T) {
		core20Check(t, core20Opts{messages: core20User(pdfString), supported: nil, download: dlPDF(t)}, []string{downloaded})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should handle file parts with filename
	t.Run("file part with filename", func(t *testing.T) {
		core20Check(t, core20Opts{
			messages:  core20User(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8sIFdvcmxkIQ=="}, MediaType: "text/plain", Filename: "hello.txt"}),
			supported: map[string][]string{"image/*": {`^https://.*$`}},
		}, []string{"user[file{mt=text/plain,fn=hello.txt,data=str:SGVsbG8sIFdvcmxkIQ==}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should preserve filename when downloading file from URL
	t.Run("preserve filename when downloading from URL", func(t *testing.T) {
		in := core20URLFile(pdfURL, "application/pdf")
		in.Filename = "important-document.pdf"
		core20Check(t, core20Opts{messages: core20User(in), download: dlPDF(t)},
			[]string{"user[file{mt=application/pdf,fn=important-document.pdf,data=bytes:[0 1 2 3]}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should prioritize user-provided mediaType over downloaded file mediaType
	t.Run("user-provided mediaType wins over downloaded mediaType", func(t *testing.T) {
		const u = "https://example.com/image.jpg"
		core20Check(t, core20Opts{
			messages: core20User(core20URLFile(u, "image/jpeg")),
			download: core20Download(t, []string{u}, core20Data("\x00\x01\x02\x03", "application/octet-stream")),
		}, []string{"user[file{mt=image/jpeg,data=bytes:[0 1 2 3]}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should use downloaded file mediaType as fallback when user provides generic mediaType
	t.Run("generic mediaType with downloaded mediaType (snapshot keeps application/octet-stream)", func(t *testing.T) {
		const u = "https://example.com/document.txt"
		core20Check(t, core20Opts{
			messages: core20User(core20URLFile(u, "application/octet-stream")),
			download: core20Download(t, []string{u}, core20Data("Hello", "text/plain")),
		}, []string{"user[file{mt=application/octet-stream,data=bytes:[72 101 108 108 111]}]"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > file parts > should pass through provider reference for file parts without conversion
	t.Run("provider reference for file part passes through", func(t *testing.T) {
		core20Check(t, core20Opts{
			messages: core20User(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-abc123", "anthropic": "file-xyz789"}}, MediaType: "application/pdf", Filename: "doc.pdf"}),
		}, []string{"user[file{mt=application/pdf,fn=doc.pdf,data=ref:{anthropic:file-xyz789,openai:file-abc123}}]"})
	})
}

func TestTSPortCore20UserProviderOptionsAndIntermediateDownload(t *testing.T) {
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > provider options > should add provider options to messages
	t.Run("provider options on the message", func(t *testing.T) {
		msgs := core20User(types.TextContent{Text: "hello, world!"})
		msgs[0].ProviderOptions = map[string]interface{}{"test-provider": map[string]interface{}{"key-a": "test-value-1", "key-b": "test-value-2"}}
		core20Check(t, core20Opts{messages: msgs},
			[]string{"user[text{hello, world!}]|po={test-provider:{key-a:test-value-1,key-b:test-value-2}}"})
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > user message > should download files when intermediate file cannot be downloaded
	t.Run("download files when an intermediate file cannot be downloaded", func(t *testing.T) {
		const a, f, b = "http://example.com/my-image-A.png", "http://127.0.0.1:3000/file", "http://example.com/my-image-B.png"
		png0 := "\x89PNG\r\n\x1a\n\x00"
		png1 := "\x89PNG\r\n\x1a\n\x01"
		core20Check(t, core20Opts{
			messages: core20User(
				types.ImageContent{URL: a, MimeType: "image/png"},
				core20URLFile(f, "application/octet-stream"),
				types.ImageContent{URL: b, MimeType: "image/png"},
			),
			supported: core20AnyHTTPS,
			download:  core20Download(t, []string{a, f, b}, core20Data(png0, "image/png"), nil, core20Data(png1, "image/png")),
		}, []string{"user[file{mt=image/png,data=bytes:[137 80 78 71 13 10 26 10 0]};file{mt=application/octet-stream,data=url:" + f + "};file{mt=image/png,data=bytes:[137 80 78 71 13 10 26 10 1]}]"})
	})
}

// core20ConvertDirect runs the two steps GenerateText performs on the step
// messages (approval parts out via messagesForModel, then
// NormalizePromptWithDownloadSupport) without the tool-approval resume and
// model call around them, for inputs whose approval parts have no tool to run.
func core20ConvertDirect(t *testing.T, ctx context.Context, messages []types.Message, supported map[string][]string, download DownloadFunction) (types.Prompt, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return promptutils.NormalizePromptWithDownloadSupport(ctx, types.Prompt{Messages: messagesForModel(messages)}, false, download, SupportedURLCheckerFromPatterns(supported))
}

func core20Out(t *testing.T, js string) *types.ToolResultOutput {
	t.Helper()
	var o types.ToolResultOutput
	if err := json.Unmarshal([]byte(js), &o); err != nil {
		t.Fatal(err)
	}
	return &o
}

func core20Call(id string) types.ToolCallContent {
	return types.ToolCallContent{ToolCallID: id, ToolName: "toolName", Input: "{}"}
}

func core20ToolMsg(po map[string]interface{}, parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleTool, Content: parts, ProviderOptions: po}
}

func core20Assistant(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleAssistant, Content: parts}
}

func TestTSPortCore20ToolMessages(t *testing.T) {
	approvalReq := types.ToolApprovalRequestContent{ApprovalID: "approvalId", ToolCallID: "toolCallId"}
	approvalResp := types.ToolApprovalResponseContent{ApprovalID: "approvalId", Approved: true}
	result := func(id, js string, po map[string]interface{}) types.ToolResultContent {
		return types.ToolResultContent{ToolCallID: id, ToolName: "toolName", Output: core20Out(t, js), ProviderOptions: po}
	}
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > tool message > should combine 2 consecutive tool messages into a single tool message
	t.Run("combine 2 consecutive tool messages into a single tool message", func(t *testing.T) {
		got, err := core20ConvertDirect(t, context.Background(), []types.Message{
			core20Assistant(core20Call("toolCallId"), approvalReq),
			core20ToolMsg(nil, approvalResp),
			core20ToolMsg(nil, result("toolCallId", `{"type":"json","value":{"some":"result"}}`, nil)),
		}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"assistant[call{toolCallId,toolName,in={}}]", "tool[result{toolCallId,toolName,out=json:{some:result}}]"}
		if r := core20Render(got); !reflect.DeepEqual(r, want) {
			t.Fatalf("prompt = %q, want %q", r, want)
		}
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > tool message > should preserve provider options from an empty tool message when combining consecutive tool messages
	t.Run("preserve provider options from an empty tool message when combining", func(t *testing.T) {
		got, err := core20ConvertDirect(t, context.Background(), []types.Message{
			core20Assistant(core20Call("toolCallId"), approvalReq),
			core20ToolMsg(map[string]interface{}{"test": map[string]interface{}{"cacheControl": "approval"}}, approvalResp),
			core20ToolMsg(nil, result("toolCallId", `{"type":"text","value":"result"}`, nil)),
		}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := core20Render(got)
		want := "tool[result{toolCallId,toolName,out=text:result}]|po={test:{cacheControl:approval}}"
		if len(r) == 0 || r[len(r)-1] != want {
			t.Fatalf("last message = %q, want %q", r, want)
		}
	})
}

func TestTSPortCore20CustomDownload(t *testing.T) {
	type call struct{ reqs []DownloadRequest }
	recorder := func(calls *[]call, ctxKey interface{}, results func(reqs []DownloadRequest) []*DownloadResult) DownloadFunction {
		return func(ctx context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
			if ctxKey != nil && ctx.Value(ctxKey) != "caller" {
				t.Errorf("download ctx lost the caller's context value")
			}
			*calls = append(*calls, call{reqs})
			return results(reqs), nil
		}
	}
	type ctxKey struct{}
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > custom download function > should use custom download function to fetch URL content
	t.Run("use custom download function to fetch URL content", func(t *testing.T) {
		var calls []call
		ctx := context.WithValue(context.Background(), ctxKey{}, "caller")
		got, err := core20ConvertDirect(t, ctx, core20User(types.FileContent{URL: "https://example.com/test-file.txt", MediaType: "text/plain"}), nil,
			recorder(&calls, ctxKey{}, func([]DownloadRequest) []*DownloadResult { return []*DownloadResult{core20Data("Hello", "text/plain")} }))
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].reqs, []DownloadRequest{{URL: "https://example.com/test-file.txt", IsURLSupportedByModel: false}}) {
			t.Fatalf("download calls = %+v", calls)
		}
		if r, want := core20Render(got), []string{"user[file{mt=text/plain,data=bytes:[72 101 108 108 111]}]"}; !reflect.DeepEqual(r, want) {
			t.Fatalf("prompt = %q, want %q", r, want)
		}
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > custom download function > should download URL content in tool results
	t.Run("download URL content in tool results", func(t *testing.T) {
		var calls []call
		got, err := core20ConvertDirect(t, context.Background(), []types.Message{
			core20Assistant(core20Call("toolCallId")),
			core20ToolMsg(nil, types.ToolResultContent{ToolCallID: "toolCallId", ToolName: "toolName", Output: core20Out(t, `{"type":"content","value":[{"type":"file","mediaType":"image/png","data":{"type":"url","url":"https://example.com/image.png"}}]}`)}),
		}, nil, recorder(&calls, nil, func([]DownloadRequest) []*DownloadResult {
			return []*DownloadResult{core20Data("\x00\x01\x02\x03", "image/png")}
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].reqs, []DownloadRequest{{URL: "https://example.com/image.png"}}) {
			t.Fatalf("download calls = %+v", calls)
		}
		want := []string{"assistant[call{toolCallId,toolName,in={}}]", "tool[result{toolCallId,toolName,out=content:file{mt=image/png,data=bytes:[0 1 2 3]}}]"}
		if r := core20Render(got); !reflect.DeepEqual(r, want) {
			t.Fatalf("prompt = %q, want %q", r, want)
		}
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > custom download function > should download URL content in assistant tool results
	t.Run("download URL content in assistant tool results", func(t *testing.T) {
		var calls []call
		got, err := core20ConvertDirect(t, context.Background(), []types.Message{
			core20Assistant(types.ToolResultContent{ToolCallID: "toolCallId", ToolName: "toolName", Output: core20Out(t, `{"type":"content","value":[{"type":"file","mediaType":"image/png","data":{"type":"url","url":"https://example.com/assistant-image.png"}}]}`)}),
		}, nil, recorder(&calls, nil, func([]DownloadRequest) []*DownloadResult {
			return []*DownloadResult{core20Data("\x04\x05\x06\x07", "image/png")}
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].reqs, []DownloadRequest{{URL: "https://example.com/assistant-image.png"}}) {
			t.Fatalf("download calls = %+v", calls)
		}
		want := []string{"assistant[result{toolCallId,toolName,out=content:file{mt=image/png,data=bytes:[4 5 6 7]}}]"}
		if r := core20Render(got); !reflect.DeepEqual(r, want) {
			t.Fatalf("prompt = %q, want %q", r, want)
		}
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > custom download function > should download URL content in deprecated file-url and image-url tool results
	t.Run("download URL content in deprecated file-url and image-url tool results", func(t *testing.T) {
		var calls []call
		got, err := core20ConvertDirect(t, context.Background(), []types.Message{
			core20Assistant(core20Call("toolCallId")),
			core20ToolMsg(nil, types.ToolResultContent{ToolCallID: "toolCallId", ToolName: "toolName", Output: core20Out(t, `{"type":"content","value":[{"type":"file-url","url":"https://example.com/deprecated-file.pdf","mediaType":"application/pdf"},{"type":"image-url","url":"https://example.com/deprecated-image.png"}]}`)}),
		}, nil, recorder(&calls, nil, func(reqs []DownloadRequest) []*DownloadResult {
			var out []*DownloadResult
			for range reqs {
				out = append(out, core20Data("\x01\x02\x03", "application/octet-stream"))
			}
			return out
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].reqs, []DownloadRequest{{URL: "https://example.com/deprecated-file.pdf"}, {URL: "https://example.com/deprecated-image.png"}}) {
			t.Fatalf("download calls = %+v", calls)
		}
		want := []string{"assistant[call{toolCallId,toolName,in={}}]", "tool[result{toolCallId,toolName,out=content:file{mt=application/pdf,data=bytes:[1 2 3]};file{mt=application/octet-stream,data=bytes:[1 2 3]}}]"}
		if r := core20Render(got); !reflect.DeepEqual(r, want) {
			t.Fatalf("prompt = %q, want %q", r, want)
		}
	})
}

// TS convertToLanguageModelMessage cases run with downloadedAssets {} (no
// download); the Go path is the same conversion with the https URL kept as a
// supported URL.
func TestTSPortCore20ConvertUserMessage(t *testing.T) {
	check := func(t *testing.T, in types.ContentPart, want string) {
		t.Helper()
		core20B64 = true
		defer func() { core20B64 = false }()
		core20Check(t, core20Opts{messages: core20User(in), supported: core20AnyHTTPS}, []string{want})
	}
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > text parts > should filter out empty text parts
	t.Run("filter out empty text parts", func(t *testing.T) {
		check(t, types.TextContent{Text: ""}, "user[]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > text parts > should pass through non-empty text parts
	t.Run("pass through non-empty text parts", func(t *testing.T) {
		check(t, types.TextContent{Text: "hello, world!"}, "user[text{hello, world!}]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > image parts > should convert image string https url to URL object
	t.Run("image string https url to URL", func(t *testing.T) {
		check(t, types.ImageContent{URL: "https://example.com/image.jpg"}, "user[file{mt=image,data=url:https://example.com/image.jpg}]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > image parts > should convert image string data url to base64 content
	t.Run("image string data url to base64 content", func(t *testing.T) {
		check(t, types.ImageContent{URL: "data:image/jpg;base64,/9j/3Q=="}, "user[file{mt=image/jpeg,data=str:/9j/3Q==}]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > image parts > should prefer detected mediaType
	t.Run("prefer detected mediaType", func(t *testing.T) {
		check(t, types.ImageContent{URL: "data:image/png;base64,/9j/3Q=="}, "user[file{mt=image/jpeg,data=str:/9j/3Q==}]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > file parts > should convert file string https url to URL object
	t.Run("file string https url to URL", func(t *testing.T) {
		check(t, types.FileContent{URL: "https://example.com/image.jpg", MediaType: "image/jpg"}, "user[file{mt=image/jpg,data=url:https://example.com/image.jpg}]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > user message > file parts > should convert file string data url to base64 content
	t.Run("file string data url to base64 content", func(t *testing.T) {
		check(t, types.FileContent{URL: "data:image/jpg;base64,dGVzdA==", MediaType: "image/jpg"}, "user[file{mt=image/jpg,data=str:dGVzdA==}]")
	})
}

func TestTSPortCore20ConvertAssistantMessage(t *testing.T) {
	check := func(t *testing.T, in types.ContentPart, want string) {
		t.Helper()
		core20Check(t, core20Opts{messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{in}}, {Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "x"}}}}, supported: core20AnyHTTPS},
			[]string{want, "user[text{x}]"})
	}
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > file parts with provider reference > should pass through provider reference for assistant file parts without conversion
	t.Run("provider reference for assistant file parts passes through", func(t *testing.T) {
		check(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-abc123", "anthropic": "file-xyz789"}}, MediaType: "application/pdf", Filename: "doc.pdf"},
			"assistant[file{mt=application/pdf,fn=doc.pdf,data=ref:{anthropic:file-xyz789,openai:file-abc123}}]")
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > reasoning-file parts > should convert reasoning-file part with Uint8Array data
	t.Run("reasoning-file part with Uint8Array data", func(t *testing.T) {
		check(t, types.ReasoningFileContent{Data: []byte{137, 80, 78, 71, 13, 10, 26, 10}, MediaType: "image/png"},
			"assistant[reasoning-file{mt=image/png,data=bytes:[137 80 78 71 13 10 26 10]}]")
	})
}

func TestTSPortCore20DeprecatedToolResultContent(t *testing.T) {
	const info = "info"
	depr := func(kind, tail string) string {
		return `Deprecated: ""tool-result" content of type "` + kind + `"". ` + tail
	}
	const useData = `The "%s" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'data', data } instead.`
	const useRef = `The "%s" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'reference', reference } instead.`
	const useURL = `The "%s" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'url', url } instead.`
	rows := []struct {
		name     string
		role     types.MessageRole
		blocks   string   // TS output value (JSON)
		warnings []string // TS emitWarning(message, {code}) calls after the first-use notice, "CODE|message"
		wantOut  string   // "" = TS case does not assert the output
		count    int      // TS mockProcessEmitWarning call count
	}{
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for file-data and emit type: "file"
		{"file-data", types.RoleTool, `[{"type":"file-data","data":"dGVzdA==","mediaType":"image/png"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_DATA|" + depr("file-data", fmt.Sprintf(useData, "file-data"))},
			"content:file{mt=image/png,data=str:dGVzdA==}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for file-reference and emit type: "file" with application default
		{"file-reference", types.RoleTool, `[{"type":"file-reference","providerReference":{"test-provider":"fileId"}}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_REFERENCE|" + depr("file-reference", fmt.Sprintf(useRef, "file-reference"))},
			"content:file{mt=application,data=ref:{test-provider:fileId}}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for image-data and emit type: "file"
		{"image-data", types.RoleTool, `[{"type":"image-data","data":"dGVzdA==","mediaType":"image/png"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_IMAGE_DATA|" + depr("image-data", fmt.Sprintf(useData, "image-data"))},
			"content:file{mt=image/png,data=str:dGVzdA==}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for image-url and emit type: "file" with mediaType "image"
		{"image-url", types.RoleTool, `[{"type":"image-url","url":"https://example.com/image.png"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_IMAGE_URL|" + depr("image-url", `The "image-url" type for tool result content is deprecated. Use the "file" type with mediaType 'image' (or a specific image/* subtype) and { type: 'url', url } instead.`)},
			"content:file{mt=image,data=url:https://example.com/image.png}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for image-file-reference and emit type: "file" with mediaType "image"
		{"image-file-reference", types.RoleTool, `[{"type":"image-file-reference","providerReference":{"test-provider":"fileId"}}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_IMAGE_FILE_REFERENCE|" + depr("image-file-reference", fmt.Sprintf(useRef, "image-file-reference"))},
			"content:file{mt=image,data=ref:{test-provider:fileId}}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for image-file-id with object fileId and emit type: "file" with mediaType "image"
		{"image-file-id with object fileId", types.RoleTool, `[{"type":"image-file-id","fileId":{"test-provider":"fileId"}}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_IMAGE_FILE_ID|" + depr("image-file-id", fmt.Sprintf(useRef, "image-file-id"))},
			"content:file{mt=image,data=ref:{test-provider:fileId}}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for file-id with object fileId and emit type: "file" with application default
		{"file-id with object fileId", types.RoleTool, `[{"type":"file-id","fileId":{"test-provider":"fileId"}}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_ID|" + depr("file-id", fmt.Sprintf(useRef, "file-id"))},
			"content:file{mt=application,data=ref:{test-provider:fileId}}", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for file-url with mediaType
		{"file-url with mediaType", types.RoleTool, `[{"type":"file-url","url":"https://example.com/image.png","mediaType":"image/png"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_URL|" + depr("file-url", fmt.Sprintf(useURL, "file-url"))}, "", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for file-url without mediaType (inferred)
		{"file-url without mediaType (inferred)", types.RoleTool, `[{"type":"file-url","url":"https://example.com/image.png"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_URL|" + depr("file-url", `A "file-url" tool result content part is missing a "mediaType". Inferred media type 'image/png' from URL. `+fmt.Sprintf(useURL, "file-url"))}, "", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for file-url without mediaType (not inferable)
		{"file-url without mediaType (not inferable)", types.RoleTool, `[{"type":"file-url","url":"https://example.com/file"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_URL|" + depr("file-url", `A "file-url" tool result content part is missing a "mediaType". Unable to infer media type from URL. Defaulting to 'application/octet-stream'. `+fmt.Sprintf(useURL, "file-url"))}, "", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should fall back when file-url extension collides with Object.prototype (e.g. `.constructor`)
		{"file-url extension collides with Object.prototype", types.RoleTool, `[{"type":"file-url","url":"https://example.com/foo.constructor"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_FILE_URL|" + depr("file-url", `A "file-url" tool result content part is missing a "mediaType". Unable to infer media type from URL. Defaulting to 'application/octet-stream'. `+fmt.Sprintf(useURL, "file-url"))}, "", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit DeprecationWarning for deprecated types in assistant message tool-result content
		{"deprecated types in assistant message tool-result content", types.RoleAssistant, `[{"type":"image-data","data":"dGVzdA==","mediaType":"image/png"}]`,
			[]string{"AISDK_DEP_TOOL_RESULT_IMAGE_DATA|" + depr("image-data", fmt.Sprintf(useData, "image-data"))}, "", 2},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should emit one DeprecationWarning per deprecated item
		{"one warning per deprecated item", types.RoleTool, `[{"type":"image-data","data":"dGVzdA==","mediaType":"image/png"},{"type":"image-url","url":"https://example.com/image.png"}]`,
			[]string{
				"AISDK_DEP_TOOL_RESULT_IMAGE_DATA|" + depr("image-data", fmt.Sprintf(useData, "image-data")),
				"AISDK_DEP_TOOL_RESULT_IMAGE_URL|" + depr("image-url", `The "image-url" type for tool result content is deprecated. Use the "file" type with mediaType 'image' (or a specific image/* subtype) and { type: 'url', url } instead.`),
			}, "", 3},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should not emit warnings for non-deprecated content types
		{"no warnings for non-deprecated content types", types.RoleTool, `[{"type":"file","data":{"type":"data","data":"dGVzdA=="},"mediaType":"image/png"},{"type":"file","data":{"type":"url","url":"https://example.com/image.png"},"mediaType":"image/png"},{"type":"file","data":{"type":"reference","reference":{"test-provider":"fileId"}},"mediaType":"application/octet-stream"}]`,
			nil, "", 0},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > deprecated content type warnings > should pass the new "file" shape through unchanged
		{"new file shape passes through unchanged", types.RoleTool, `[{"type":"file","data":{"type":"data","data":"dGVzdA=="},"mediaType":"image/png","filename":"image.png"},{"type":"file","data":{"type":"url","url":"https://example.com/image.png"},"mediaType":"image/png"},{"type":"file","data":{"type":"reference","reference":{"test-provider":"fileId"}},"mediaType":"application/pdf"},{"type":"file","data":{"type":"text","text":"inline text"},"mediaType":"text/plain"}]`,
			nil, "content:file{mt=image/png,fn=image.png,data=str:dGVzdA==};file{mt=image/png,data=url:https://example.com/image.png};file{mt=application/pdf,data=ref:{test-provider:fileId}};file{mt=text/plain,data=text:inline text}", 0},
	}
	_ = info
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			var buf strings.Builder
			resetLogWarningsState(&buf)
			t.Cleanup(func() { resetLogWarningsState(nil) })
			core20B64 = true
			defer func() { core20B64 = false }()
			result := types.ToolResultContent{ToolCallID: "toolCallId", ToolName: "toolName", Output: core20Out(t, `{"type":"content","value":`+row.blocks+`}`)}
			var msgs []types.Message
			if row.role == types.RoleTool {
				msgs = []types.Message{core20Assistant(core20Call("toolCallId")), core20ToolMsg(nil, result)}
			} else {
				msgs = []types.Message{core20Assistant(result), {Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "x"}}}}
			}
			got, err := core20Convert(t, core20Opts{messages: msgs, supported: core20AnyHTTPS})
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if buf.Len() == 0 {
				lines = nil
			}
			if len(lines) != row.count {
				t.Fatalf("emitted %d lines, TS emitWarning called %d times: %q", len(lines), row.count, lines)
			}
			if row.count > 0 {
				// First line: the one-time warning-system notice (TS emits it as
				// the first emitWarning call); then one line per warning.
				if lines[0] != FirstWarningInfoMessage {
					t.Errorf("first line = %q, want the one-time notice", lines[0])
				}
				for i, w := range row.warnings {
					code, text, _ := strings.Cut(w, "|")
					if want := "[" + code + "] AI SDK Warning: " + text; lines[1+i] != want {
						t.Errorf("warning %d = %q, want %q", i, lines[1+i], want)
					}
				}
			}
			if row.wantOut != "" {
				var last types.ContentPart
				for _, m := range got.Messages {
					if m.Role == row.role || (row.role == types.RoleTool && m.Role == types.RoleTool) {
						last = m.Content[0]
					}
				}
				tr, ok := last.(types.ToolResultContent)
				if !ok {
					t.Fatalf("no tool result in prompt: %v", core20Render(got))
				}
				if o := core20Output(tr.Output); o != row.wantOut {
					t.Errorf("output = %q, want %q", o, row.wantOut)
				}
			}
		})
	}
}

func TestTSPortCore20ToolMessageMultipartContent(t *testing.T) {
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > should include multipart content
	t.Run("include multipart content", func(t *testing.T) {
		core20B64 = true
		defer func() { core20B64 = false }()
		blocks := `[{"type":"file-url","url":"https://example.com/image.png","mediaType":"image/png"},` +
			`{"type":"file-data","data":"dGVzdA==","mediaType":"image/png"},` +
			`{"type":"file-reference","providerReference":{"test-provider":"fileId"}},` +
			`{"type":"image-data","data":"dGVzdA==","mediaType":"image/png"},` +
			`{"type":"image-url","url":"https://example.com/image.png"},` +
			`{"type":"image-file-reference","providerReference":{"test-provider":"fileId"}},` +
			`{"type":"custom","providerOptions":{"test-provider":{"key-a":"test-value-1","key-b":"test-value-2"}}}]`
		got, err := core20Convert(t, core20Opts{
			messages: []types.Message{
				core20Assistant(core20Call("toolCallId")),
				core20ToolMsg(nil, types.ToolResultContent{ToolCallID: "toolCallId", ToolName: "toolName", Output: core20Out(t, `{"type":"content","value":`+blocks+`}`)}),
			},
			supported: core20AnyHTTPS,
		})
		if err != nil {
			t.Fatal(err)
		}
		want := "tool[result{toolCallId,toolName,out=content:" + strings.Join([]string{
			"file{mt=image/png,data=url:https://example.com/image.png}",
			"file{mt=image/png,data=str:dGVzdA==}",
			"file{mt=application,data=ref:{test-provider:fileId}}",
			"file{mt=image/png,data=str:dGVzdA==}",
			"file{mt=image,data=url:https://example.com/image.png}",
			"file{mt=image,data=ref:{test-provider:fileId}}",
			"custom{po={test-provider:{key-a:test-value-1,key-b:test-value-2}}}",
		}, ";") + "}]"
		r := core20Render(got)
		if len(r) != 2 || r[1] != want {
			t.Fatalf("prompt = %q, want tool message %q", r, want)
		}
	})
}

// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: legacy URL downloads in %s results > respects URL support (%s) and preserves file options
func TestTSPortCore20LegacyURLDownloadsInResults(t *testing.T) {
	for _, role := range []types.MessageRole{types.RoleTool, types.RoleAssistant} {
		for _, supported := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_supported_%v", role, supported), func(t *testing.T) {
				// TS compares Uint8Array data; Go renders downloaded bytes as
				// their base64 text.
				core20B64 = true
				defer func() { core20B64 = false }()
				const url = "https://example.com"
				fetched := 0
				download := func(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
					out := make([]*DownloadResult, len(reqs))
					for i, r := range reqs {
						if !r.IsURLSupportedByModel {
							fetched++
							out[i] = &DownloadResult{Data: []byte{37, 80, 68, 70}, MediaType: "application/pdf"}
						}
					}
					return out, nil
				}
				result := types.ToolResultContent{ToolCallID: "call", ToolName: "asset", Output: core20Out(t,
					`{"type":"content","value":[{"type":"file-url","url":"`+url+`","mediaType":"application/pdf","providerOptions":{"test":{"detail":"high"}}}]}`)}
				var msgs []types.Message
				if role == types.RoleTool {
					msgs = []types.Message{core20Assistant(types.ToolCallContent{ToolCallID: "call", ToolName: "asset", Input: "{}"}), core20ToolMsg(nil, result)}
				} else {
					msgs = []types.Message{core20Assistant(result), {Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "x"}}}}
				}
				var sup map[string][]string
				if supported {
					sup = map[string][]string{"application/pdf": {`^https://example\.com/`}}
				}
				got, err := core20Convert(t, core20Opts{messages: msgs, supported: sup, download: download})
				if err != nil {
					t.Fatal(err)
				}
				wantFetched, data := 1, "str:JVBERg==" // base64 of the downloaded %PDF bytes
				if supported {
					wantFetched, data = 0, "url:https://example.com/,orig=https://example.com"
				}
				if fetched != wantFetched {
					t.Errorf("fetches = %d, want %d", fetched, wantFetched)
				}
				want := string(role) + "[result{call,asset,out=content:file{mt=application/pdf,data=" + data + ",po={test:{detail:high}}}}]"
				r := core20Render(got)
				if idx := map[types.MessageRole]int{types.RoleTool: 1, types.RoleAssistant: 0}[role]; r[idx] != want {
					t.Fatalf("prompt = %q, want %q", r, want)
				}
			})
		}
	}
}

// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: normalizes a legacy image data URL like a replacement file part
func TestTSPortCore20LegacyImageDataURLLikeReplacementFilePart(t *testing.T) {
	core20B64 = true
	defer func() { core20B64 = false }()
	var calls [][]DownloadRequest
	download := func(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
		calls = append(calls, reqs)
		return nil, nil
	}
	got, err := core20Convert(t, core20Opts{
		messages: []types.Message{
			core20Assistant(types.ToolCallContent{ToolCallID: "call", ToolName: "asset", Input: "{}"}),
			core20ToolMsg(nil, types.ToolResultContent{ToolCallID: "call", ToolName: "asset", Output: core20Out(t, `{"type":"content","value":[{"type":"image-url","url":"data:image/png;base64,iVBORw0KGgo="}]}`)}),
		},
		download: download,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || len(calls[0]) != 0 {
		t.Errorf("download calls = %v, want one call with an empty list", calls)
	}
	want := "tool[result{call,asset,out=content:file{mt=image/png,data=str:iVBORw0KGgo=}}]"
	if r := core20Render(got); len(r) != 2 || r[1] != want {
		t.Fatalf("prompt = %q, want %q", r, want)
	}
}

// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: resolves the concrete media type of downloaded legacy %s tool content
func TestTSPortCore20ConcreteMediaTypeOfDownloadedLegacyContent(t *testing.T) {
	const url = "https://example.com/asset"
	for _, row := range []struct {
		name, item, downloadedMT, wantMT string
		data                             []byte
	}{
		{"image-url", `{"type":"image-url","url":"` + url + `"}`, "", "image/png", []byte{137, 80, 78, 71, 13, 10, 26, 10}},
		{"file-url", `{"type":"file-url","url":"` + url + `","mediaType":"application"}`, "application/pdf", "application/pdf", []byte{37, 80, 68, 70}},
	} {
		t.Run(row.name, func(t *testing.T) {
			got, err := core20Convert(t, core20Opts{
				messages: []types.Message{
					core20Assistant(types.ToolCallContent{ToolCallID: "call", ToolName: "asset", Input: "{}"}),
					core20ToolMsg(nil, types.ToolResultContent{ToolCallID: "call", ToolName: "asset", Output: core20Out(t, `{"type":"content","value":[`+row.item+`]}`)}),
				},
				download: core20Download(t, []string{url}, &DownloadResult{Data: row.data, MediaType: row.downloadedMT}),
			})
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("tool[result{call,asset,out=content:file{mt=%s,data=bytes:%v}}]", row.wantMT, row.data)
			if r := core20Render(got); len(r) != 2 || r[1] != want {
				t.Fatalf("prompt = %q, want %q", r, want)
			}
		})
	}
}

// core20ConvertValidated is the step conversion of generate.go: approval parts
// out, NormalizePromptWithDownloadSupport, then validateStepToolResults.
func core20ConvertValidated(t *testing.T, messages []types.Message) (types.Prompt, error) {
	t.Helper()
	p, err := core20ConvertDirect(t, context.Background(), messages, nil, nil)
	if err != nil {
		return p, err
	}
	return p, validateStepToolResults(p.Messages, nil)
}

func TestTSPortCore20ToolValidation(t *testing.T) {
	user := func(text string) types.Message {
		return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
	}
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.validation.test.ts :: tool validation > should reject an unresolved local approval (follow-up: %s)
	t.Run("reject an unresolved local approval", func(t *testing.T) {
		for _, followUp := range []bool{false, true} {
			t.Run(fmt.Sprintf("follow-up_%v", followUp), func(t *testing.T) {
				msgs := []types.Message{
					core20Assistant(
						types.ToolCallContent{ToolCallID: "call_to_approve", ToolName: "dangerous_action", Input: `{"action":"delete_db"}`},
						types.ToolApprovalRequestContent{ToolCallID: "call_to_approve", ApprovalID: "approval_123"}),
					core20ToolMsg(nil, types.ToolApprovalResponseContent{ApprovalID: "approval_123", Approved: true}),
				}
				if followUp {
					msgs = append(msgs, user("Continue."))
				}
				_, err := core20ConvertValidated(t, msgs)
				var missing *types.MissingToolResultsError
				if !errors.As(err, &missing) {
					t.Fatalf("err = %v, want MissingToolResultsError", err)
				}
			})
		}
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.validation.test.ts :: tool validation > should preserve provider-executed tool-approval-response
	t.Run("preserve provider-executed tool-approval-response", func(t *testing.T) {
		got, err := core20ConvertValidated(t, []types.Message{
			core20Assistant(
				types.ToolCallContent{ToolCallID: "call_provider_executed", ToolName: "mcp_tool", Input: `{"action":"execute"}`, ProviderExecuted: true},
				types.ToolApprovalRequestContent{ToolCallID: "call_provider_executed", ApprovalID: "approval_provider"}),
			core20ToolMsg(nil, types.ToolApprovalResponseContent{ApprovalID: "approval_provider", Approved: true, ProviderExecuted: true}),
		})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{`assistant[call{call_provider_executed,mcp_tool,in={"action":"execute"},pe}]`, "tool[approval-response{approval_provider,approved=true}]"}
		if r := core20Render(got); !reflect.DeepEqual(r, want) {
			t.Fatalf("prompt = %q, want %q", r, want)
		}
	})
	// TS: packages/ai/src/prompt/convert-to-language-model-prompt.validation.test.ts :: tool validation > should throw error for actual missing results
	t.Run("throw for actual missing results", func(t *testing.T) {
		_, err := core20ConvertValidated(t, []types.Message{core20Assistant(types.ToolCallContent{ToolCallID: "call_missing_result", ToolName: "regular_tool", Input: "{}"})})
		var missing *types.MissingToolResultsError
		if !errors.As(err, &missing) {
			t.Fatalf("err = %v, want MissingToolResultsError", err)
		}
	})
}
