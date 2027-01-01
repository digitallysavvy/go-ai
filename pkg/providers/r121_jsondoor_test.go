package providers_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
)

func requireProviderJSONCycle(t *testing.T, err error) {
	t.Helper()
	var cycle *json.UnsupportedValueError
	if !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
		t.Fatalf("error = %v, want a JSON cycle error", err)
	}
}

func requireProviderRestoreCycle[M any](t *testing.T, restore func(provider.SerializedModel) (M, error), providerID string) {
	t.Helper()
	loop := new(any)
	*loop = loop
	_, err := restore(provider.SerializedModel{
		Provider: providerID, ModelID: "example-model",
		Config: map[string]any{"cycle": loop},
	})
	requireProviderJSONCycle(t, err)
}

// Call actual provider factories through the public restoration APIs, using
// one registered key per factory. The factory must report the encoding error
// before decoding its config or trying to construct a model.
func TestR121ProviderRestoreJSONDoor(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "alibaba-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "alibaba.chat")
		}},
		{Name: "alibaba-embedding", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeEmbeddingModel, "alibaba.embedding")
		}},
		{Name: "anthropicaws-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "anthropic-aws.messages")
		}},
		{Name: "assemblyai-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "assemblyai.transcription")
		}},
		{Name: "assemblyai-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "assemblyai.speech")
		}},
		{Name: "baseten-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "baseten.chat")
		}},
		{Name: "baseten-embedding", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeEmbeddingModel, "baseten.embedding")
		}},
		{Name: "bfl-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "black-forest-labs.image")
		}},
		{Name: "bfl-video", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeVideoModel, "black-forest-labs.video")
		}},
		{Name: "cartesia-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "cartesia.speech")
		}},
		{Name: "cartesia-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "cartesia.transcription")
		}},
		{Name: "cerebras-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "cerebras.chat")
		}},
		{Name: "deepgram-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "deepgram.speech")
		}},
		{Name: "deepgram-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "deepgram.transcription")
		}},
		{Name: "deepinfra-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "deepinfra.chat")
		}},
		{Name: "deepinfra-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "deepinfra.image")
		}},
		{Name: "elevenlabs-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "elevenlabs.speech")
		}},
		{Name: "elevenlabs-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "elevenlabs.transcription")
		}},
		{Name: "fal-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "fal.image")
		}},
		{Name: "fal-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "fal.speech")
		}},
		{Name: "fal-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "fal.transcription")
		}},
		{Name: "fishaudio-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "fish-audio.speech")
		}},
		{Name: "fishaudio-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "fish-audio.transcription")
		}},
		{Name: "gladia-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "gladia.transcription")
		}},
		{Name: "gmicloud-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "gmicloud.chat")
		}},
		{Name: "googlevertex-xai-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "googleVertex.xai.chat")
		}},
		{Name: "heygen-video", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeVideoModel, "heygen.video")
		}},
		{Name: "hume-speech", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeSpeechModel, "hume.speech")
		}},
		{Name: "liquid-decision", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeDecisionModel, "liquid.decision")
		}},
		{Name: "luma-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "luma.image")
		}},
		{Name: "parallel-decision", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeDecisionModel, "parallel.decision")
		}},
		{Name: "moonshot-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "moonshotai.chat")
		}},
		{Name: "prodia-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "prodia.language")
		}},
		{Name: "prodia-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "prodia.image")
		}},
		{Name: "quiverai-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "quiverai.image")
		}},
		{Name: "replicate-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "replicate")
		}},
		{Name: "revai-transcription", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeTranscriptionModel, "revai.transcription")
		}},
		{Name: "scaledown-decision", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeDecisionModel, "scaledown.decision")
		}},
		{Name: "scaledown-extraction", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeExtractionModel, "scaledown.extraction")
		}},
		{Name: "subquadratic-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "subquadratic.chat")
		}},
		{Name: "subquadratic-decision", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeDecisionModel, "subquadratic.decision")
		}},
		{Name: "tencent-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "tencent.chat")
		}},
		{Name: "topaz-image", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeImageModel, "topaz.image")
		}},
		{Name: "topaz-video", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeVideoModel, "topaz.video")
		}},
		{Name: "typesafeai-decision", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeDecisionModel, "typesafe.evaluation")
		}},
		{Name: "voyage-embedding", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeEmbeddingModel, "voyage.embedding")
		}},
		{Name: "zai-language", Run: func(t *testing.T) {
			requireProviderRestoreCycle(t, provider.DeserializeModel, "zai.chat")
		}},
	})
}

func TestR121ProviderOptionsJSONDoor(t *testing.T) {
	loop := new(any)
	*loop = loop
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "open-responses-provider-options", Run: func(t *testing.T) {
			_, err := (openresponses.OpenResponsesProviderOptions{Raw: map[string]any{"extra": loop}}).MarshalJSON()
			requireProviderJSONCycle(t, err)
		}},
		{Name: "openai-responses-function-parameters", Run: func(t *testing.T) {
			_, err := (responses.FunctionToolDef{Type: "function", Name: "example", Parameters: loop}).MarshalJSON()
			requireProviderJSONCycle(t, err)
		}},
		{Name: "openai-responses-function-output-schema", Run: func(t *testing.T) {
			_, err := (responses.FunctionToolDef{Type: "function", Name: "example", OutputSchema: loop}).MarshalJSON()
			requireProviderJSONCycle(t, err)
		}},
		{Name: "openai-tool-code-interpreter", Run: func(t *testing.T) {
			if got := tool.CodeInterpreter(tool.CodeInterpreterConfig{Container: loop}).ProviderArgs; got == nil || len(got) != 0 {
				t.Fatalf("CodeInterpreter().ProviderArgs = %v, want empty object fallback", got)
			}
		}},
		{Name: "openai-tool-file-search", Run: func(t *testing.T) {
			if got := tool.FileSearch(tool.FileSearchConfig{Filters: loop}).ProviderArgs; got == nil || len(got) != 0 {
				t.Fatalf("FileSearch().ProviderArgs = %v, want empty object fallback", got)
			}
		}},
	})
}
