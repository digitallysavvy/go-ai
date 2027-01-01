package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const codexBatchTranscript = "This is a sample transcript."

func codexTranscriptAudio() []byte { return []byte{1, 2, 3, 4} }

func codexTranscriptSegments() []TranscriptionSegment {
	return []TranscriptionSegment{{Text: "This is a", StartSecond: 0, EndSecond: 2.5},
		{Text: "sample transcript.", StartSecond: 2.5, EndSecond: 4}}
}

func codexTranscriptWords() []types.TranscriptionWord {
	return []types.TranscriptionWord{{Text: "Hello", StartSecond: 0, EndSecond: 0.4},
		{Text: "world", StartSecond: 0.4, EndSecond: 1}}
}

func codexBatchTranscriptFixture() *types.TranscriptionResult {
	duration := 4.0
	return &types.TranscriptionResult{Text: codexBatchTranscript, Language: "en", DurationInSeconds: &duration,
		Segments: []types.TranscriptionTimestamp{{Text: "This is a", Start: 0, End: 2.5}, {Text: "sample transcript.", Start: 2.5, End: 4}},
		Warnings: []types.Warning{}, ProviderMetadata: map[string]interface{}{},
		Response: &types.ResponseMetadata{Timestamp: codexSpeechDate, ModelID: "test-model-id", Headers: map[string]string{}},
	}
}

func codexBatchTranscriptModel(raw *types.TranscriptionResult) *testutil.MockTranscriptionModel {
	return &testutil.MockTranscriptionModel{DoTranscribeFunc: func(context.Context, *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
		return raw, nil
	}}
}

func codexTranscriptTelemetry(rec *r94streamTranscribeAllEvents) *TelemetrySettings {
	return &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{rec}}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should send args to doGenerate
func TestTSPortCodexMedia2TranscribeArgs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var got *provider.TranscriptionOptions
	var gotContext context.Context
	m := codexBatchTranscriptModel(nil)
	m.DoTranscribeFunc = func(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
		got, gotContext = opts, ctx
		return codexBatchTranscriptFixture(), nil
	}
	_, err := Transcribe(ctx, TranscribeOptions{Model: m, Audio: codexTranscriptAudio(), Headers: map[string]string{"custom-request-header": "request-header-value"}})
	want := &provider.TranscriptionOptions{Audio: codexTranscriptAudio(), MimeType: "audio/wav", ProviderOptions: map[string]interface{}{},
		Headers: map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version}}
	if err != nil || gotContext.Done() != ctx.Done() || !reflect.DeepEqual(got, want) {
		t.Fatalf("call = %#v, want %#v, error = %v", got, want, err)
	}
}

func TestTSPortCodexMedia2TranscribeGranularities(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should pass timestampGranularities to the model
		{"Requested", []string{"word", "segment"}},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should preserve an empty timestampGranularities request
		{"Empty", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			m := codexBatchTranscriptModel(nil)
			m.DoTranscribeFunc = func(_ context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
				got = opts.TimestampGranularities
				return codexBatchTranscriptFixture(), nil
			}
			_, err := Transcribe(t.Context(), TranscribeOptions{Model: m, Audio: codexTranscriptAudio(), TimestampGranularities: tc.want})
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("granularities = %#v, want %#v, error = %v", got, tc.want, err)
			}
		})
	}
}

func TestTSPortCodexMedia2TranscribeMediaTypes(t *testing.T) {
	mp4 := []byte{0, 0, 0, 0x1c, 0x66, 0x74, 0x79, 0x70, 0x4d, 0x34, 0x41, 0x20}
	aac := []byte{0xff, 0xf1, 0x50, 0x40}
	for _, tc := range []struct {
		name             string
		data             []byte
		downloaded, want string
		telemetry        bool
	}{
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should detect MP4 audio with an ftyp box
		{"MP4", mp4, "", "audio/mp4", false},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should detect ADTS AAC audio
		{"AAC", aac, "", "audio/aac", false},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should preserve downloaded media type in provider arguments and telemetry
		{"DownloadTelemetry", codexTranscriptAudio(), "audio/mpeg", "audio/mpeg", true},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should detect downloaded audio when media type is %s
		{"application/octet-stream", aac, "application/octet-stream", "audio/aac", false},
		{"application/octet-stream; charset=binary", aac, "application/octet-stream; charset=binary", "audio/aac", false},
		{"Application/Octet-Stream", aac, "Application/Octet-Stream", "audio/aac", false},
		{"binary/octet-stream", aac, "binary/octet-stream", "audio/aac", false},
		{"text/plain", aac, "text/plain", "audio/aac", false},
		{"audio/*", aac, "audio/*", "audio/aac", false},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should normalize downloaded audio media type with parameters
		{"DownloadParameters", codexTranscriptAudio(), "Audio/MPEG; charset=binary", "audio/mpeg", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := codexBatchTranscriptModel(nil)
			var got *provider.TranscriptionOptions
			m.DoTranscribeFunc = func(_ context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
				got = opts
				return codexBatchTranscriptFixture(), nil
			}
			rec := &r94streamTranscribeAllEvents{}
			opts := TranscribeOptions{Model: m, Audio: tc.data}
			if tc.downloaded != "" {
				tsPC15StubDNS(t)
				opts.Audio = nil
				opts.AudioURL = "https://example.com/audio"
				opts.DownloadWithMetadata = func(context.Context, string) (*DownloadResult, error) {
					return &DownloadResult{Data: tc.data, MediaType: tc.downloaded}, nil
				}
			}
			if tc.telemetry {
				opts.Telemetry = codexTranscriptTelemetry(rec)
			}
			_, err := Transcribe(t.Context(), opts)
			if err != nil || got == nil || got.MimeType != tc.want {
				t.Fatalf("provider call = %#v, want media type %s, error = %v", got, tc.want, err)
			}
			if tc.telemetry {
				rec.mu.Lock()
				defer rec.mu.Unlock()
				if len(rec.starts) != 1 || len(rec.ends) != 1 {
					t.Fatalf("starts = %d, ends = %d", len(rec.starts), len(rec.ends))
				}
				st, en := rec.starts[0], rec.ends[0]
				if st.OperationType != "ai.transcribe" || en.OperationType != "ai.transcribe" || st.CallID == "" || st.CallID != en.CallID ||
					st.AudioByteLength == nil || *st.AudioByteLength != 4 || st.AudioMediaType != "audio/mpeg" ||
					en.AudioByteLength == nil || *en.AudioByteLength != 4 || en.AudioMediaType != "audio/mpeg" {
					t.Fatalf("start = %#v, end = %#v", st, en)
				}
			}
		})
	}
}

func TestTSPortCodexMedia2TranscribeWarnings(t *testing.T) {
	for _, tc := range []struct {
		name string
		log  bool
	}{
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should return warnings
		{"Result", false},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should call logWarnings with the correct warnings
		{"Logger", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AI_SDK_LOG_WARNINGS", "")
			logs := core23LogWarnings(t)
			raw := codexBatchTranscriptFixture()
			w := []types.Warning{{Type: "other", Message: "Setting is not supported"}}
			if tc.log {
				w = append(w, types.Warning{Type: "unsupported", Feature: "mediaType", Details: "MediaType parameter not supported"})
			} else {
				raw.ProviderMetadata = map[string]interface{}{"test-provider": map[string]interface{}{"test-key": "test-value"}}
			}
			raw.Warnings = w
			model := codexBatchTranscriptModel(raw)
			r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriberIdentity{MockTranscriptionModel: model}, Audio: codexTranscriptAudio()})
			if err != nil {
				t.Fatal(err)
			}
			if tc.log {
				want := []LogWarningsOptions{{Warnings: w, Provider: "mock-provider", Model: "mock-model-id"}}
				if got := logs(); !reflect.DeepEqual(got, want) {
					t.Fatalf("logged = %#v, want %#v", got, want)
				}
			} else if !reflect.DeepEqual(r.Warnings, w) {
				t.Fatalf("warnings = %#v, want %#v", r.Warnings, w)
			}
		})
	}
}

type codexBatchTranscriberIdentity struct {
	*testutil.MockTranscriptionModel
}

func (m codexBatchTranscriberIdentity) ModelID() string { return "mock-model-id" }
func (codexBatchTranscriberIdentity) Provider() string  { return "mock-provider" }

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should return the transcript
func TestTSPortCodexMedia2TranscribeResult(t *testing.T) {
	raw := codexBatchTranscriptFixture()
	got, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio()})
	duration := 4.0
	want := &TranscribeResult{Text: codexBatchTranscript, Segments: codexTranscriptSegments(), Language: "en", DurationInSeconds: &duration,
		Warnings: []types.Warning{}, Responses: []TranscriptionModelResponseMetadata{{Timestamp: codexSpeechDate, ModelID: "test-model-id", Headers: map[string]string{}}},
		ProviderMetadata: map[string]interface{}{}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v, error = %v", got, want, err)
	}
}

func TestTSPortCodexMedia2TranscribeWordResults(t *testing.T) {
	// All three timestamp-granularity inputs preserve word timings reported by the provider.
	// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should return provider word timings with $timestampGranularities
	t.Run("ReportedWords", func(t *testing.T) {
		for i, gran := range [][]string{nil, {}, {"word"}} {
			raw := codexBatchTranscriptFixture()
			raw.Words = codexTranscriptWords()
			r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio(), TimestampGranularities: gran})
			if err != nil || !reflect.DeepEqual(r.Segments, codexTranscriptSegments()) || !reflect.DeepEqual(r.Words, codexTranscriptWords()) {
				t.Fatalf("case %d: result = %#v, error = %v", i, r, err)
			}
		}
	})
	// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should preserve an empty array of provider word timings
	t.Run("EmptyWords", func(t *testing.T) {
		raw := codexBatchTranscriptFixture()
		raw.Words = []types.TranscriptionWord{}
		r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio()})
		if err != nil || !reflect.DeepEqual(r.Words, []types.TranscriptionWord{}) {
			t.Fatalf("result = %#v, error = %v", r, err)
		}
	})
	// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should preserve word-level segments returned by the provider
	t.Run("WordSegments", func(t *testing.T) {
		raw := codexBatchTranscriptFixture()
		raw.Segments = []types.TranscriptionTimestamp{{Text: "Hello", Start: 0, End: 0.4}, {Text: "world", Start: 0.4, End: 1}}
		r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio()})
		want := []TranscriptionSegment{{Text: "Hello", StartSecond: 0, EndSecond: 0.4}, {Text: "world", StartSecond: 0.4, EndSecond: 1}}
		if err != nil || !reflect.DeepEqual(r.Segments, want) || r.Words != nil {
			t.Fatalf("result = %#v, error = %v", r, err)
		}
	})
	// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should return an empty transcript
	t.Run("EmptyTranscript", func(t *testing.T) {
		raw := codexBatchTranscriptFixture()
		zero := 0.0
		raw.Text, raw.Segments, raw.DurationInSeconds = "", []types.TranscriptionTimestamp{}, &zero
		r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio()})
		if err != nil || r.Text != "" || !reflect.DeepEqual(r.Segments, []TranscriptionSegment{}) {
			t.Fatalf("result = %#v, error = %v", r, err)
		}
	})
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should return response metadata
func TestTSPortCodexMedia2TranscribeResponse(t *testing.T) {
	raw := codexBatchTranscriptFixture()
	raw.Response.ModelID = "test-model"
	raw.Response.Headers = map[string]string{"x-test": "value"}
	r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio()})
	want := []TranscriptionModelResponseMetadata{{Timestamp: codexSpeechDate, ModelID: "test-model", Headers: map[string]string{"x-test": "value"}}}
	if err != nil || !reflect.DeepEqual(r.Responses, want) {
		t.Fatalf("result = %#v, want metadata %#v, error = %v", r, want, err)
	}
}

func TestTSPortCodexMedia2TranscribeFailedTelemetry(t *testing.T) {
	for _, tc := range []struct {
		name, msg string
		download  bool
	}{
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > error handling > should emit a correlated start and error when downloading URL audio fails
		{"Download", "download failed", true},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should emit a telemetry error event when transcription fails
		{"Provider", "transcription failed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := errors.New(tc.msg)
			rec := &r94streamTranscribeAllEvents{}
			m := codexBatchTranscriptModel(nil)
			m.DoTranscribeFunc = func(context.Context, *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
				return nil, failure
			}
			opts := TranscribeOptions{Model: m, Audio: codexTranscriptAudio(), MaxRetries: new(int), Telemetry: codexTranscriptTelemetry(rec)}
			if tc.download {
				tsPC15StubDNS(t)
				opts.Audio = nil
				opts.AudioURL = "https://example.com/audio"
				opts.TimestampGranularities = []string{"word"}
				opts.MaxRetries = nil
				opts.DownloadWithMetadata = func(context.Context, string) (*DownloadResult, error) { return nil, failure }
			}
			_, err := Transcribe(t.Context(), opts)
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if err != failure || len(rec.starts) != 1 || len(rec.errs) != 1 || len(rec.ends) != 0 ||
				rec.starts[0].CallID == "" || rec.errs[0].CallID != rec.starts[0].CallID || rec.errs[0].Error != failure || rec.errs[0].AIVersion != sdkversion.Version {
				t.Fatalf("error = %v, starts = %#v, ends = %#v, errors = %#v", err, rec.starts, rec.ends, rec.errs)
			}
			if tc.download {
				st := rec.starts[0]
				if st.OperationType != "ai.transcribe" || st.AudioByteLength != nil || st.AudioMediaType != "" ||
					!reflect.DeepEqual(st.TimestampGranularities, []string{"word"}) {
					t.Fatalf("start metadata = %#v", st)
				}
			}
		})
	}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should not send word timings to telemetry when recordOutputs is false
func TestTSPortCodexMedia2TranscribeRedactsWords(t *testing.T) {
	raw := codexBatchTranscriptFixture()
	raw.Words = codexTranscriptWords()
	rec := &r94streamTranscribeAllEvents{}
	settings := codexTranscriptTelemetry(rec)
	settings.RecordOutputs = new(bool)
	r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio(), Telemetry: settings})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if err != nil || len(rec.ends) != 1 || !reflect.DeepEqual(r.Words, codexTranscriptWords()) {
		t.Fatalf("result = %#v, ends = %#v, error = %v", r, rec.ends, err)
	}
	end := rec.ends[0]
	if end.Text != "" || !reflect.DeepEqual(end.Segments, []telemetry.TelemetryTranscriptTiming{}) || !reflect.DeepEqual(end.Words, []telemetry.TelemetryTranscriptTiming{}) {
		t.Fatalf("end = %#v, want empty text, segments and words", end)
	}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should emit telemetry start and end events with audio metadata
func TestTSPortCodexMedia2TranscribeTelemetryAudio(t *testing.T) {
	raw := codexBatchTranscriptFixture()
	raw.ProviderMetadata = map[string]interface{}{"mock": map[string]interface{}{"traceId": "trace-1"}}
	raw.ProviderUsage = map[string]interface{}{"inputTokens": 12}
	rec := &r94streamTranscribeAllEvents{}
	settings := codexTranscriptTelemetry(rec)
	settings.FunctionID, settings.RecordInputs = "transcribe-audio", new(bool)
	_, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriberIdentity{MockTranscriptionModel: codexBatchTranscriptModel(raw)}, Audio: codexTranscriptAudio(), Telemetry: settings})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if err != nil || len(rec.starts) != 1 || len(rec.ends) != 1 {
		t.Fatalf("telemetry starts=%d ends=%d error=%v", len(rec.starts), len(rec.ends), err)
	}
	st, en := rec.starts[0], rec.ends[0]
	if st.CallID == "" || en.CallID != st.CallID || st.OperationType != "ai.transcribe" || en.OperationType != "ai.transcribe" ||
		st.ModelProvider != "mock-provider" || st.ModelID != "mock-model-id" || st.AudioByteLength == nil || *st.AudioByteLength != 4 || st.AudioMediaType != "audio/wav" ||
		st.Settings.FunctionID != "transcribe-audio" || st.Settings.ShouldRecordInputs() || en.Settings.FunctionID != "transcribe-audio" ||
		en.Text != codexBatchTranscript || en.AudioByteLength == nil || *en.AudioByteLength != 4 || en.AudioMediaType != "audio/wav" ||
		!reflect.DeepEqual(en.ProviderUsage, raw.ProviderUsage) || en.ProviderMetadata != nil {
		t.Fatalf("start = %#v; end = %#v", st, en)
	}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should include timestampGranularities $timestampGranularities in start telemetry
func TestTSPortCodexMedia2TranscribeTelemetryGranularities(t *testing.T) {
	for _, want := range [][]string{nil, {}, {"word", "segment"}} {
		rec := &r94streamTranscribeAllEvents{}
		_, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(codexBatchTranscriptFixture()), Audio: codexTranscriptAudio(), TimestampGranularities: want, Telemetry: codexTranscriptTelemetry(rec)})
		if err != nil || len(rec.starts) != 1 || rec.starts[0].OperationType != "ai.transcribe" || !reflect.DeepEqual(rec.starts[0].TimestampGranularities, want) {
			t.Fatalf("starts = %#v, want %#v, error = %v", rec.starts, want, err)
		}
	}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > should include provider words $words in end telemetry
func TestTSPortCodexMedia2TranscribeTelemetryWords(t *testing.T) {
	for _, tc := range []struct {
		words          []types.TranscriptionWord
		telemetryWords []telemetry.TelemetryTranscriptTiming
	}{
		{nil, nil},
		{[]types.TranscriptionWord{}, []telemetry.TelemetryTranscriptTiming{}},
		{[]types.TranscriptionWord{{Text: "Hello", StartSecond: 0, EndSecond: 0.4}}, []telemetry.TelemetryTranscriptTiming{{Text: "Hello", StartSecond: 0, EndSecond: 0.4}}},
	} {
		raw := codexBatchTranscriptFixture()
		raw.Words = tc.words
		rec := &r94streamTranscribeAllEvents{}
		r, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(raw), Audio: codexTranscriptAudio(), Telemetry: codexTranscriptTelemetry(rec)})
		if err != nil || len(rec.ends) != 1 || rec.ends[0].OperationType != "ai.transcribe" || !reflect.DeepEqual(rec.ends[0].Words, tc.telemetryWords) ||
			!reflect.DeepEqual(r.Words, tc.words) {
			t.Fatalf("result = %#v, ends = %#v, error = %v", r, rec.ends, err)
		}
	}
}
