package workflow

import (
	"reflect"
	"testing"
)

// TS WorkflowAgent.stream has no experimental_transform (a transform cannot
// cross durable step boundaries); the Go option is removed.
func TestR102f1WorkflowStreamOptionsHasNoExperimentalTransform(t *testing.T) {
	if _, ok := reflect.TypeOf(WorkflowStreamOptions{}).FieldByName("ExperimentalTransform"); ok {
		t.Fatal("WorkflowStreamOptions.ExperimentalTransform must not exist (removed in TS)")
	}
}
