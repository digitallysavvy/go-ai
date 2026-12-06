package errors

import (
	"errors"
	"fmt"
	"testing"
)

// TS: packages/provider-utils/src/create-provider-stream-error.test.ts :: createProviderStreamError > preserves provider-owned metadata and raw data
func TestTSCreateProviderStreamErrorPreservesMetadataAndData(t *testing.T) {
	data := map[string]interface{}{
		"message": "Overloaded",
		"type":    "overloaded_error",
		"code":    "provider_overloaded",
	}
	status := 529
	retryable := true

	err := NewStreamProviderError("Overloaded", "", "overloaded_error", "provider_overloaded", &status, &retryable, data)

	if !IsStreamProviderError(err) {
		t.Fatal("IsStreamProviderError = false")
	}
	if err.Message != "Overloaded" || err.Type != "overloaded_error" || err.Code != "provider_overloaded" ||
		err.StatusCode == nil || *err.StatusCode != 529 || !err.IsRetryable {
		t.Fatalf("err = %#v", err)
	}
	// TS expects the very same data object, not a copy.
	got, ok := err.Data.(map[string]interface{})
	if !ok || fmt.Sprintf("%p", got) != fmt.Sprintf("%p", data) {
		t.Fatalf("Data was copied: %#v", err.Data)
	}
}

// TS: packages/provider-utils/src/create-provider-stream-error.test.ts :: createProviderStreamError > does not identify unmarked provider payloads
func TestTSCreateProviderStreamErrorDoesNotIdentifyUnmarkedPayloads(t *testing.T) {
	// The Go marker is the *StreamProviderError type: a plain error with the
	// same message and a payload-shaped error value are not identified.
	if IsStreamProviderError(errors.New("Overloaded")) {
		t.Fatal("a plain error was identified as a stream provider error")
	}
	if IsStreamProviderError(&ProviderError{Message: "Overloaded"}) {
		t.Fatal("a ProviderError was identified as a stream provider error")
	}
	if IsStreamProviderError(nil) {
		t.Fatal("nil was identified")
	}
}
