package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ports of the "data part schemas" cases of process-ui-message-stream.test.ts
// through the product entry point ReadUIMessages (ReadUIMessagesOptions.DataSchemas).
// TS processUIMessageStream({dataPartSchemas}) with consumeStream: the error
// fails the stream and reaches the caller's onError; Go reports it to OnError
// and, with TerminateOnError, on the error channel. TS `state.message.parts`
// is the last snapshot the reader received (a snapshot is written only when a
// part is added).

type tsPC14ReadResult struct {
	snapshots []UIMessage
	onErrors  []error
	chanErr   error
}

func tsPC14Read(t *testing.T, schemas map[string]schema.Schema, chunksJSON string) tsPC14ReadResult {
	t.Helper()
	var chunks []UIMessageChunk
	require.NoError(t, json.Unmarshal([]byte(chunksJSON), &chunks))
	in := make(chan UIMessageChunk, len(chunks))
	for _, c := range chunks {
		in <- c
	}
	close(in)
	var res tsPC14ReadResult
	msgs, errs := ReadUIMessages(context.Background(), ReadUIMessagesOptions{
		Stream:           in,
		DataSchemas:      schemas,
		TerminateOnError: true,
		OnError:          func(err error) { res.onErrors = append(res.onErrors, err) },
	})
	for m := range msgs {
		res.snapshots = append(res.snapshots, m)
	}
	res.chanErr = <-errs
	return res
}

func tsPC14Weather() map[string]schema.Schema {
	return map[string]schema.Schema{"weather": schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"city"},
	})}
}

func TestTSPortCore14_ReadUIMessagesDataPartSchemas(t *testing.T) {
	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data part schemas > should reject a data part that does not match its schema
	t.Run("should reject a data part that does not match its schema", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},{"type":"data-weather","id":"w1","data":{"city":42}}]`)
		const want = `Type validation failed for message.parts[0].data (data-weather, id: "w1")`
		require.Error(t, res.chanErr)
		assert.Contains(t, res.chanErr.Error(), want)
		require.Len(t, res.onErrors, 1)
		assert.Contains(t, res.onErrors[0].Error(), want)
		// expect(state.message.parts).toEqual([]): no snapshot carries the part
		for _, s := range res.snapshots {
			assert.Empty(t, s.Parts)
		}
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data part schemas > should accept a data part that matches its schema
	t.Run("should accept a data part that matches its schema", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},{"type":"data-weather","id":"w1","data":{"city":"Berlin"}}]`)
		require.NoError(t, res.chanErr)
		assert.Empty(t, res.onErrors)
		require.NotEmpty(t, res.snapshots)
		last := res.snapshots[len(res.snapshots)-1]
		require.Len(t, last.Parts, 1)
		part, ok := last.Parts[0].(*DataUIPart)
		require.True(t, ok)
		assert.Equal(t, "data-weather", part.Type)
		assert.Equal(t, "w1", part.ID)
		assert.Equal(t, map[string]interface{}{"city": "Berlin"}, part.Data)
	})
}

// Behaviour at the TS pin that the two TS rows do not pin down (read from
// process-ui-message-stream.ts, default branch): a data type without a schema
// is not validated; a transient part is validated before it is dropped; the
// index in the error is that of the existing part with the same type and id,
// else the part count.
func TestTSPortCore14_ReadUIMessagesDataSchemaSemantics(t *testing.T) {
	t.Run("data type without schema is accepted", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},{"type":"data-other","id":"o1","data":{"x":1}}]`)
		require.NoError(t, res.chanErr)
		require.Len(t, res.snapshots, 1)
		require.Len(t, res.snapshots[0].Parts, 1)
	})
	t.Run("transient part is validated", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},{"type":"data-weather","id":"w1","transient":true,"data":{"city":42}}]`)
		require.Error(t, res.chanErr)
		assert.Contains(t, res.chanErr.Error(), `Type validation failed for message.parts[0].data (data-weather, id: "w1")`)
	})
	t.Run("valid transient part is not added", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},{"type":"data-weather","id":"w1","transient":true,"data":{"city":"Berlin"}}]`)
		require.NoError(t, res.chanErr)
		assert.Empty(t, res.snapshots)
	})
	t.Run("error index is the existing part with the same id", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},
 {"type":"data-weather","id":"a","data":{"city":"Berlin"}},
 {"type":"data-weather","id":"b","data":{"city":"Kyoto"}},
 {"type":"data-weather","id":"a","data":{"city":7}}]`)
		require.Error(t, res.chanErr)
		assert.Contains(t, res.chanErr.Error(), `Type validation failed for message.parts[0].data (data-weather, id: "a")`)
	})
	t.Run("error index is the part count for a new part", func(t *testing.T) {
		res := tsPC14Read(t, tsPC14Weather(), `[{"type":"start"},
 {"type":"data-weather","id":"a","data":{"city":"Berlin"}},
 {"type":"data-weather","id":"b","data":{"city":7}}]`)
		require.Error(t, res.chanErr)
		assert.Contains(t, res.chanErr.Error(), `Type validation failed for message.parts[1].data (data-weather, id: "b")`)
	})
	t.Run("without DataSchemas nothing is validated", func(t *testing.T) {
		res := tsPC14Read(t, nil, `[{"type":"start"},{"type":"data-weather","id":"w1","data":{"city":42}}]`)
		require.NoError(t, res.chanErr)
		require.Len(t, res.snapshots, 1)
	})
}
