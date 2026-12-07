package azure

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// azureModelKind is the backend a catalog entry selects (TS requestConfig).
type azureModelKind int

const (
	// azureKindMAIImage: MAI image API (requestConfig.image.api = 'mai').
	azureKindMAIImage azureModelKind = iota + 1
	// azureKindSpeechVoice: Azure Speech SSML voice (requestConfig.speech).
	azureKindSpeechVoice
	// azureKindSpeechTranscription: Azure Speech file transcription
	// (requestConfig.transcription.api = 'speech').
	azureKindSpeechTranscription
	// azureKindMAIStreamingTranscription: MAI streaming transcription
	// (requestConfig.transcription.api = 'mai').
	azureKindMAIStreamingTranscription
)

// azureModelRow is one Azure-owned entry of the TS azureModelCatalog
// (azure-model-catalog.ts at 3435be9d27), reduced to what varies between
// entries. The request config drives routing; the capability cells of the TS
// entry follow from the same values (image: webGrounding also enables
// autoAspectRatio; transcription: segments, timestamps, transcribeStyle and
// diarization follow supportsTimestamps), so one row replaces the separate
// per-feature model tables. TestPortprovbAzureCatalogMatchesTS compares every
// entry with the TS source file.
type azureModelRow struct {
	kind azureModelKind
	// webGrounding and background are the MAI image options the model
	// accepts (image entries).
	webGrounding bool
	background   bool
	// voiceModel is the Azure voice-name suffix (speech entries).
	voiceModel string
	// transcribeName and supportsTimestamps are the Azure Speech model name
	// and its timestamp support (speech transcription entries).
	transcribeName     string
	supportsTimestamps bool
}

// azureModelCatalog holds the Azure-owned models, keyed by lowercase model ID.
// OpenAI and DeepSeek deployments use their adapters' catalogs; arbitrary
// deployment names do not declare model-family support.
var azureModelCatalog = map[string]azureModelRow{
	"mai-image-2.5":              {kind: azureKindMAIImage},
	"mai-image-2.5-flash":        {kind: azureKindMAIImage},
	"mai-image-2.5-pro":          {kind: azureKindMAIImage},
	"mai-image-2.6":              {kind: azureKindMAIImage, webGrounding: true},
	"mai-image-2.6-flash":        {kind: azureKindMAIImage, webGrounding: true},
	"mai-image-2.7":              {kind: azureKindMAIImage, webGrounding: true, background: true},
	"mai-image-2.7-flash":        {kind: azureKindMAIImage, webGrounding: true, background: true},
	"mai-voice-2.1-flash":        {kind: azureKindSpeechVoice, voiceModel: "MAI-Voice-2.1-Flash"},
	"mai-voice-2.1":              {kind: azureKindSpeechVoice, voiceModel: "MAI-Voice-2.1"},
	"mai-voice-2-flash":          {kind: azureKindSpeechVoice, voiceModel: "MAI-Voice-2-Flash"},
	"mai-voice-2":                {kind: azureKindSpeechVoice, voiceModel: "MAI-Voice-2"},
	"mai-transcribe-2":           {kind: azureKindSpeechTranscription, transcribeName: "MAI-Transcribe-2", supportsTimestamps: true},
	"mai-transcribe-1.5":         {kind: azureKindSpeechTranscription, transcribeName: "MAI-Transcribe-1.5", supportsTimestamps: false},
	"mai-transcribe-2-streaming": {kind: azureKindMAIStreamingTranscription},
}

// getAzureModelEntry is TS getAzureModelEntry: the catalog entry of a model ID
// compared lowercased (JS toLowerCase), or false.
func getAzureModelEntry(modelID string) (azureModelRow, bool) {
	row, ok := azureModelCatalog[providerutils.JSToLower(modelID)]
	return row, ok
}

// azureModelIDsOfKind lists the catalog IDs of one kind (for tests).
func azureModelIDsOfKind(kind azureModelKind) []string {
	var ids []string
	for id, row := range azureModelCatalog {
		if row.kind == kind {
			ids = append(ids, id)
		}
	}
	return ids
}
