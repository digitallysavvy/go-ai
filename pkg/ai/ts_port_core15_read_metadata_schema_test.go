package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ReadUIMessagesOptions.MessageMetadataSchema: TS processUIMessageStream
// `messageMetadataSchema` (process-ui-message-stream.ts at the pin,
// updateMessageMetadata). The merged metadata (existing metadata merged with
// the chunk's) is validated for the start, finish and message-metadata chunks,
// field `message.metadata`, entity id the message id. No TS case at the pin
// uses messageMetadataSchema (process-ui-message-stream.test.ts has none), so
// these are product tests of the TS source behaviour, not ports of a TS case.

func tsPC15Read(t *testing.T, ms schema.Schema, chunksJSON string) tsPC14ReadResult {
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
		Stream:                in,
		MessageMetadataSchema: ms,
		TerminateOnError:      true,
		OnError:               func(err error) { res.onErrors = append(res.onErrors, err) },
	})
	for m := range msgs {
		res.snapshots = append(res.snapshots, m)
	}
	res.chanErr = <-errs
	return res
}

func tsPC15MetaSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"userId": map[string]interface{}{"type": "string"},
			"score":  map[string]interface{}{"type": "number"},
		},
		"required": []interface{}{"userId", "score"},
	})
}

func TestTSPortCore15_ReadUIMessagesMessageMetadataSchema(t *testing.T) {
	const want = `Type validation failed for message.metadata (id: "msg-1")`
	cases := []struct {
		name   string
		chunks string
	}{
		{"start chunk metadata is validated", `[{"type":"start","messageId":"msg-1","messageMetadata":{"userId":1,"score":1}}]`},
		{"finish chunk metadata is validated", `[{"type":"start","messageId":"msg-1"},{"type":"finish","messageMetadata":{"userId":"u"}}]`},
		{"message-metadata chunk metadata is validated", `[{"type":"start","messageId":"msg-1"},{"type":"message-metadata","messageMetadata":{"score":"x"}}]`},
		{"the merged metadata is validated, not the chunk alone", `[{"type":"start","messageId":"msg-1","messageMetadata":{"userId":"u","score":1}},{"type":"message-metadata","messageMetadata":{"score":"x"}}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := tsPC15Read(t, tsPC15MetaSchema(), tc.chunks)
			require.Error(t, res.chanErr)
			assert.Contains(t, res.chanErr.Error(), want)
			require.Len(t, res.onErrors, 1)
			assert.Contains(t, res.onErrors[0].Error(), want)
		})
	}

	t.Run("invalid metadata is not set on the message", func(t *testing.T) {
		res := tsPC15Read(t, tsPC15MetaSchema(), `[{"type":"start","messageId":"msg-1","messageMetadata":{"userId":"u","score":1}},{"type":"message-metadata","messageMetadata":{"score":"x"}}]`)
		require.Error(t, res.chanErr)
		require.NotEmpty(t, res.snapshots)
		last := res.snapshots[len(res.snapshots)-1]
		assert.Equal(t, map[string]interface{}{"userId": "u", "score": float64(1)}, last.Metadata)
	})
	t.Run("a metadata chunk valid only once merged is accepted", func(t *testing.T) {
		res := tsPC15Read(t, tsPC15MetaSchema(), `[{"type":"start","messageId":"msg-1","messageMetadata":{"userId":"u","score":1}},{"type":"message-metadata","messageMetadata":{"score":2}},{"type":"finish"}]`)
		require.NoError(t, res.chanErr)
		assert.Empty(t, res.onErrors)
		require.NotEmpty(t, res.snapshots)
		last := res.snapshots[len(res.snapshots)-1]
		assert.Equal(t, map[string]interface{}{"userId": "u", "score": float64(2)}, last.Metadata)
	})
	t.Run("a chunk without metadata is not validated", func(t *testing.T) {
		res := tsPC15Read(t, tsPC15MetaSchema(), `[{"type":"start","messageId":"msg-1"},{"type":"finish"}]`)
		require.NoError(t, res.chanErr)
		assert.Empty(t, res.onErrors)
	})
	t.Run("without MessageMetadataSchema nothing is validated", func(t *testing.T) {
		res := tsPC15Read(t, nil, `[{"type":"start","messageId":"msg-1","messageMetadata":{"userId":1}}]`)
		require.NoError(t, res.chanErr)
		require.Len(t, res.snapshots, 1)
	})
}
