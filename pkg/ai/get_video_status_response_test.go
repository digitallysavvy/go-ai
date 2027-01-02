package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS experimental_getVideoStatus returns the model's status result as is: the
// provider metadata is on the result, and the response holds the model's
// timestamp, model id and headers only (the same rule as startVideo).
func TestExperimentalGetVideoStatusKeepsProviderMetadataOutOfResponse(t *testing.T) {
	t.Parallel()
	testDate := time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local)
	metadata := map[string]interface{}{"gateway": map[string]interface{}{"asyncJob": map[string]interface{}{"jobId": "job_123"}}}
	for _, status := range []string{provider.VideoOperationStatusPending, provider.VideoOperationStatusCompleted, provider.VideoOperationStatusError} {
		model := &mockAsyncVideoModel{statusFn: func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			return &provider.VideoModelV3OperationStatusResult{
				Status:           status,
				ProviderMetadata: metadata,
				Response:         provider.VideoModelV3ResponseInfo{Timestamp: testDate, ModelID: "test-model-id", Headers: map[string]string{"x-a": "1"}},
			}, nil
		}}
		result, err := ExperimentalGetVideoStatus(context.Background(), model, GetVideoStatusOptions{Operation: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if !reflect.DeepEqual(result.ProviderMetadata, metadata) {
			t.Errorf("%s: ProviderMetadata = %v", status, result.ProviderMetadata)
		}
		want := VideoModelResponseMetadata{Timestamp: testDate, ModelID: "test-model-id", Headers: map[string]string{"x-a": "1"}}
		if !reflect.DeepEqual(result.Response, want) {
			t.Errorf("%s: Response = %+v, want %+v", status, result.Response, want)
		}
	}
}
