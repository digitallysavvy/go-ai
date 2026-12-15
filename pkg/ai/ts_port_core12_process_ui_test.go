package ai

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tsPC12UICase is one processUIMessageStream case: the chunk list and seed
// (createStreamingUIMessageState messageId / lastMessage) of the TS case and
// the TS inline snapshot, all converted from the TS literals to JSON text.
// Kind selects what the snapshot describes: "writes" (every write() call's
// message), "message" (state.message), "parts" (state.message.parts) or
// "writeParts1" (parts[1] of every write()).
type tsPC12UICase struct {
	Kind, MessageID, LastMessage, Chunks, Want string
	// Kind "checks": Throws is the substring of the error the stream must
	// fail with (TS toThrow(string)); ErrChunkType/ErrChunkID are the
	// UIMessageStreamError fields; NoToolCallID is a tool call that must not
	// remain in state.message.parts; Checks assert values at paths of the
	// final message.
	Throws, ErrChunkType, ErrChunkID, NoToolCallID string
	Checks                                         []tsPC12Check
}

// tsPC12Check asserts the value at Path of state.message (or the active part
// maps for "@activeText" / "@activeReasoning"). Path segments are separated
// by "." and a segment may carry [n] (index) or [key=value] (first array
// element whose key equals value). Want is JSON; "" means the path is absent;
// "@defined" is TS toBeDefined.
// Subset is TS toMatchObject (recursive subset), otherwise toEqual / toBe.
type tsPC12Check struct {
	Path, Want string
	Subset     bool
}

var tsPC12SegRE = regexp.MustCompile(`^([A-Za-z0-9_-]+)(?:\[([^\]]+)\])?$`)

func tsPC12Resolve(t *testing.T, root interface{}, path string) (interface{}, bool) {
	t.Helper()
	cur := root
	for _, seg := range strings.Split(path, ".") {
		m := tsPC12SegRE.FindStringSubmatch(seg)
		require.NotNil(t, m, "path segment %q", seg)
		obj, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur, ok = obj[m[1]]
		if !ok {
			return nil, false
		}
		if m[2] == "" {
			continue
		}
		arr, ok := cur.([]interface{})
		if !ok {
			return nil, false
		}
		if idx, err := strconv.Atoi(m[2]); err == nil {
			if idx >= len(arr) {
				return nil, false
			}
			cur = arr[idx]
			continue
		}
		key, val, _ := strings.Cut(m[2], "=")
		found := false
		for _, el := range arr {
			if e, ok := el.(map[string]interface{}); ok && e[key] == val {
				cur, found = el, true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	return cur, true
}

// tsPC12Subset reports whether want is a recursive subset of got (arrays
// must have the same length), as toMatchObject.
func tsPC12Subset(want, got interface{}) bool {
	switch w := want.(type) {
	case map[string]interface{}:
		g, ok := got.(map[string]interface{})
		if !ok {
			return false
		}
		for k, v := range w {
			if !tsPC12Subset(v, g[k]) {
				return false
			}
		}
		return true
	case []interface{}:
		g, ok := got.([]interface{})
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !tsPC12Subset(w[i], g[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(want, got)
}

// tsPC12Norm round-trips v through JSON and drops nil values: a TS key set to
// undefined (printed in snapshots) is an absent key in Go.
func tsPC12Norm(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var out interface{}
	require.NoError(t, json.Unmarshal(raw, &out))
	return tsPC12Strip(out)
}

func tsPC12Strip(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		for k, e := range x {
			if e == nil {
				delete(x, k)
				continue
			}
			x[k] = tsPC12Strip(e)
		}
	case []interface{}:
		for i := range x {
			x[i] = tsPC12Strip(x[i])
		}
	}
	return v
}

// tsPC12Run feeds chunks through the product's UI message state (the code
// behind ReadUIMessages) and returns the message after every chunk that TS
// would write(), the final message, and the errors reported.
func tsPC12Run(t *testing.T, messageID, lastMessage, chunksJSON string) (writes []interface{}, final interface{}, errs []error) {
	writes, final, errs, _ = tsPC12RunState(t, messageID, lastMessage, chunksJSON)
	return
}

func tsPC12RunState(t *testing.T, messageID, lastMessage, chunksJSON string) (writes []interface{}, final interface{}, errs []error, s *uiMessageCallbackState) {
	t.Helper()
	var chunks []UIMessageChunk
	require.NoError(t, json.Unmarshal([]byte(chunksJSON), &chunks))
	var original []UIMessageChunk
	if lastMessage != "" {
		var last UIMessageChunk
		require.NoError(t, json.Unmarshal([]byte(lastMessage), &last))
		original = []UIMessageChunk{last}
	}
	s = newUIMessageCallbackState(original, messageID)
	for _, ch := range chunks {
		write, err := s.applyForSnapshot(ch, nil)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if write {
			writes = append(writes, tsPC12Norm(t, s.responseMessage()))
		}
	}
	return writes, tsPC12Norm(t, s.responseMessage()), errs, s
}

func tsPC12ProcessUI(t *testing.T, c tsPC12UICase) {
	t.Helper()
	if c.Kind == "checks" {
		tsPC12Checks(t, c)
		return
	}
	writes, final, _ := tsPC12Run(t, c.MessageID, c.LastMessage, c.Chunks)
	var want interface{}
	require.NoError(t, json.Unmarshal([]byte(c.Want), &want))
	want = tsPC12Strip(want)
	switch c.Kind {
	case "writes":
		if writes == nil {
			writes = []interface{}{}
		}
		assert.Equal(t, want, interface{}(writes))
	case "message":
		assert.Equal(t, want, final)
	case "parts":
		assert.Equal(t, want, final.(map[string]interface{})["parts"])
	case "writeParts1":
		var got []interface{}
		for _, w := range writes {
			parts, _ := w.(map[string]interface{})["parts"].([]interface{})
			require.Greater(t, len(parts), 1)
			got = append(got, parts[1])
		}
		assert.Equal(t, want, interface{}(got))
	default:
		t.Fatalf("unknown kind %q", c.Kind)
	}
}

func tsPC12Checks(t *testing.T, c tsPC12UICase) {
	t.Helper()
	_, final, errs, s := tsPC12RunState(t, c.MessageID, c.LastMessage, c.Chunks)
	if c.Throws != "" {
		require.NotEmpty(t, errs, "stream must fail")
		assert.Contains(t, errs[0].Error(), c.Throws)
	} else if c.ErrChunkType == "" {
		assert.Empty(t, errs)
	}
	if c.ErrChunkType != "" {
		require.NotEmpty(t, errs)
		var se *UIMessageStreamError
		require.True(t, errors.As(errs[0], &se), "error %v is not a UIMessageStreamError", errs[0])
		assert.Equal(t, c.ErrChunkType, se.ChunkType)
		assert.Equal(t, c.ErrChunkID, se.ChunkID)
	}
	if c.NoToolCallID != "" {
		for _, p := range final.(map[string]interface{})["parts"].([]interface{}) {
			assert.NotEqual(t, c.NoToolCallID, p.(map[string]interface{})["toolCallId"])
		}
	}
	for _, ck := range c.Checks {
		var got interface{}
		var ok bool
		switch ck.Path {
		case "@activeText":
			got, ok = map[string]interface{}{}, len(s.activeText) == 0
		case "@activeReasoning":
			got, ok = map[string]interface{}{}, len(s.activeReasoning) == 0
		default:
			got, ok = tsPC12Resolve(t, final, ck.Path)
		}
		if ck.Want == "" {
			assert.False(t, ok && got != nil, "%s should be absent, got %v", ck.Path, got)
			continue
		}
		require.True(t, ok, "%s is absent", ck.Path)
		if ck.Want == "@defined" {
			assert.NotNil(t, got, ck.Path)
			continue
		}
		var want interface{}
		require.NoError(t, json.Unmarshal([]byte(ck.Want), &want))
		want = tsPC12Strip(want)
		if ck.Subset {
			assert.True(t, tsPC12Subset(want, got), "%s: want subset %v, got %v", ck.Path, want, got)
		} else {
			assert.Equal(t, want, got, ck.Path)
		}
	}
}

func TestTSPortCore12_ProcessUIMessageStream(t *testing.T) {
	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > steering-message > adds steering messages before the step that received them and keeps them when the step is reset
	t.Run("processUIMessageStream > steering-message > adds steering messages before the step that received them and keeps them when the step is reset", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "It is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "steering-message",
  "id": "steer-1",
  "parts": [
   {
    "type": "text",
    "text": "I meant Paris, Texas."
   }
  ]
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "stale-text"
 },
 {
  "type": "text-delta",
  "id": "stale-text",
  "delta": "It is"
 },
 {
  "type": "reset-step"
 },
 {
  "type": "text-start",
  "id": "text-2"
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "It is hot in Texas."
 },
 {
  "type": "text-end",
  "id": "text-2"
 },
 {
  "type": "finish-step"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "It is sunny.",
  "type": "text"
 },
 {
  "id": "steer-1",
  "parts": [
   {
    "text": "I meant Paris, Texas.",
    "type": "text"
   }
  ],
  "type": "steering-message"
 },
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "It is hot in Texas.",
  "type": "text"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > text > should call the update function with the correct arguments
	t.Run("processUIMessageStream > text > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hello, "
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "world!"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, ",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > text > should have the correct final message state
	t.Run("processUIMessageStream > text > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hello, "
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "world!"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "Hello, world!",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > errors > should call the update function with the correct arguments
	t.Run("processUIMessageStream > errors > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "error",
  "errorText": "test error"
 }
]`, Want: `[]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > errors > should have the correct final message state
	t.Run("processUIMessageStream > errors > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "error",
  "errorText": "test error"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip > should call the update function with the correct arguments
	t.Run("processUIMessageStream > server-side tool roundtrip > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "state": "input-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip > should have the correct final message state
	t.Run("processUIMessageStream > server-side tool roundtrip > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "input": {
    "city": "London"
   },
   "output": {
    "weather": "sunny"
   },
   "state": "output-available",
   "toolCallId": "tool-call-id",
   "type": "tool-tool-name"
  },
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "The weather in London is sunny.",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with existing assistant message > should call the update function with the correct arguments
	t.Run("processUIMessageStream > server-side tool roundtrip with existing assistant message > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "tool-tool-name-original",
   "toolCallId": "tool-call-id-original",
   "state": "output-available",
   "input": {},
   "output": {
    "location": "Berlin"
   }
  }
 ]
}`, Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [
   {
    "input": {},
    "output": {
     "location": "Berlin"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id-original",
    "type": "tool-tool-name-original"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "input": {},
    "output": {
     "location": "Berlin"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id-original",
    "type": "tool-tool-name-original"
   },
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "state": "input-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "input": {},
    "output": {
     "location": "Berlin"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id-original",
    "type": "tool-tool-name-original"
   },
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "input": {},
    "output": {
     "location": "Berlin"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id-original",
    "type": "tool-tool-name-original"
   },
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "input": {},
    "output": {
     "location": "Berlin"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id-original",
    "type": "tool-tool-name-original"
   },
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "input": {},
    "output": {
     "location": "Berlin"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id-original",
    "type": "tool-tool-name-original"
   },
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with existing assistant message > should have the correct final message state
	t.Run("processUIMessageStream > server-side tool roundtrip with existing assistant message > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "tool-tool-name-original",
   "toolCallId": "tool-call-id-original",
   "state": "output-available",
   "input": {},
   "output": {
    "location": "Berlin"
   }
  }
 ]
}`, Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "input": {},
   "output": {
    "location": "Berlin"
   },
   "state": "output-available",
   "toolCallId": "tool-call-id-original",
   "type": "tool-tool-name-original"
  },
  {
   "type": "step-start"
  },
  {
   "input": {
    "city": "London"
   },
   "output": {
    "weather": "sunny"
   },
   "state": "output-available",
   "toolCallId": "tool-call-id",
   "type": "tool-tool-name"
  },
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "The weather in London is sunny.",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with multiple assistant texts > should call the update function with the correct arguments
	t.Run("processUIMessageStream > server-side tool roundtrip with multiple assistant texts > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "I will "
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "use a tool to get the weather in London."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-2"
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "The weather in London "
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "is sunny."
 },
 {
  "type": "text-end",
  "id": "text-2"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "I will ",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   },
   {
    "input": {
     "city": "London"
    },
    "state": "input-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "The weather in London ",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "text"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with multiple assistant texts > should have the correct final message state
	t.Run("processUIMessageStream > server-side tool roundtrip with multiple assistant texts > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "I will "
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "use a tool to get the weather in London."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-2"
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "The weather in London "
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "is sunny."
 },
 {
  "type": "text-end",
  "id": "text-2"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "I will use a tool to get the weather in London.",
   "type": "text"
  },
  {
   "input": {
    "city": "London"
   },
   "output": {
    "weather": "sunny"
   },
   "state": "output-available",
   "toolCallId": "tool-call-id",
   "type": "tool-tool-name"
  },
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "The weather in London is sunny.",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with multiple assistant reasoning > should call the update function with the correct arguments
	t.Run("processUIMessageStream > server-side tool roundtrip with multiple assistant reasoning > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "I will ",
  "providerMetadata": {
   "testProvider": {
    "signature": "1234567890"
   }
  }
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "use a tool to get the weather in London."
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-1"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-2"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-2",
  "delta": "I now know the weather in London.",
  "providerMetadata": {
   "testProvider": {
    "signature": "abc123"
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-2"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "state": "streaming",
    "text": "",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "streaming",
    "text": "I will ",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "streaming",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "state": "input-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-2",
    "state": "streaming",
    "text": "",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "streaming",
    "text": "I now know the weather in London.",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "I now know the weather in London.",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "I now know the weather in London.",
    "type": "reasoning"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "I now know the weather in London.",
    "type": "reasoning"
   },
   {
    "state": "streaming",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will use a tool to get the weather in London.",
    "type": "reasoning"
   },
   {
    "input": {
     "city": "London"
    },
    "output": {
     "weather": "sunny"
    },
    "state": "output-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "I now know the weather in London.",
    "type": "reasoning"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with multiple assistant reasoning > should have the correct final message state
	t.Run("processUIMessageStream > server-side tool roundtrip with multiple assistant reasoning > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "I will ",
  "providerMetadata": {
   "testProvider": {
    "signature": "1234567890"
   }
  }
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "use a tool to get the weather in London."
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-1"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-id",
  "output": {
   "weather": "sunny"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-2"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-2",
  "delta": "I now know the weather in London.",
  "providerMetadata": {
   "testProvider": {
    "signature": "abc123"
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-2"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "id": "reasoning-1",
   "providerMetadata": {
    "testProvider": {
     "signature": "1234567890"
    }
   },
   "state": "done",
   "text": "I will use a tool to get the weather in London.",
   "type": "reasoning"
  },
  {
   "input": {
    "city": "London"
   },
   "output": {
    "weather": "sunny"
   },
   "state": "output-available",
   "toolCallId": "tool-call-id",
   "type": "tool-tool-name"
  },
  {
   "type": "step-start"
  },
  {
   "id": "reasoning-2",
   "providerMetadata": {
    "testProvider": {
     "signature": "abc123"
    }
   },
   "state": "done",
   "text": "I now know the weather in London.",
   "type": "reasoning"
  },
  {
   "state": "done",
   "text": "The weather in London is sunny.",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with output-error > should call the update function with the correct arguments
	t.Run("processUIMessageStream > server-side tool roundtrip with output-error > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-id",
  "errorText": "error-text"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "London"
    },
    "state": "input-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "errorText": "error-text",
    "input": {
     "city": "London"
    },
    "state": "output-error",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "errorText": "error-text",
    "input": {
     "city": "London"
    },
    "state": "output-error",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "errorText": "error-text",
    "input": {
     "city": "London"
    },
    "state": "output-error",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "errorText": "error-text",
    "input": {
     "city": "London"
    },
    "state": "output-error",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > server-side tool roundtrip with output-error > should have the correct final message state
	t.Run("processUIMessageStream > server-side tool roundtrip with output-error > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "city": "London"
  }
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-id",
  "errorText": "error-text"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "errorText": "error-text",
   "input": {
    "city": "London"
   },
   "state": "output-error",
   "toolCallId": "tool-call-id",
   "type": "tool-tool-name"
  },
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "The weather in London is sunny.",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > message metadata > should call the update function with the correct arguments
	t.Run("processUIMessageStream > message metadata > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123",
  "messageMetadata": {
   "start": "start-1",
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   }
  }
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t1"
 },
 {
  "type": "message-metadata",
  "messageMetadata": {
   "metadata": "metadata-1"
  }
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t2"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish",
  "messageMetadata": {
   "finish": "finish-1",
   "shared": {
    "key1": "value-1e",
    "key6": "value-6e"
   }
  }
 }
]`, Want: `[
 {
  "id": "msg-123",
  "metadata": {
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   },
   "start": "start-1"
  },
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   },
   "start": "start-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   },
   "start": "start-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "metadata": "metadata-1",
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   },
   "start": "start-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "metadata": "metadata-1",
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   },
   "start": "start-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "t1t2",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "metadata": "metadata-1",
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   },
   "start": "start-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "t1t2",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "finish": "finish-1",
   "metadata": "metadata-1",
   "shared": {
    "key1": "value-1e",
    "key2": "value-2a",
    "key6": "value-6e"
   },
   "start": "start-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "t1t2",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > message metadata > should have the correct final message state
	t.Run("processUIMessageStream > message metadata > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123",
  "messageMetadata": {
   "start": "start-1",
   "shared": {
    "key1": "value-1a",
    "key2": "value-2a"
   }
  }
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t1"
 },
 {
  "type": "message-metadata",
  "messageMetadata": {
   "metadata": "metadata-1"
  }
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t2"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish",
  "messageMetadata": {
   "finish": "finish-1",
   "shared": {
    "key1": "value-1e",
    "key6": "value-6e"
   }
  }
 }
]`, Want: `{
 "id": "msg-123",
 "metadata": {
  "finish": "finish-1",
  "metadata": "metadata-1",
  "shared": {
   "key1": "value-1e",
   "key2": "value-2a",
   "key6": "value-6e"
  },
  "start": "start-1"
 },
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "t1t2",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > message metadata delayed after finish > should call the update function with the correct arguments
	t.Run("processUIMessageStream > message metadata delayed after finish > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t1"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 },
 {
  "type": "message-metadata",
  "messageMetadata": {
   "key1": "value-1"
  }
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "key1": "value-1"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > message metadata delayed after finish > should have the correct final message state
	t.Run("processUIMessageStream > message metadata delayed after finish > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t1"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 },
 {
  "type": "message-metadata",
  "messageMetadata": {
   "key1": "value-1"
  }
 }
]`, Want: `{
 "id": "msg-123",
 "metadata": {
  "key1": "value-1"
 },
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "t1",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > message metadata with existing assistant lastMessage > should call the update function with the correct arguments
	t.Run("processUIMessageStream > message metadata with existing assistant lastMessage > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "metadata": {
  "key1": "value-1a",
  "key3": "value-3a"
 },
 "parts": []
}`, Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123",
  "messageMetadata": {
   "key1": "value-1b",
   "key2": "value-2b"
  }
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t1"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "metadata": {
   "key1": "value-1b",
   "key2": "value-2b",
   "key3": "value-3a"
  },
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "key1": "value-1b",
   "key2": "value-2b",
   "key3": "value-3a"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "key1": "value-1b",
   "key2": "value-2b",
   "key3": "value-3a"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "metadata": {
   "key1": "value-1b",
   "key2": "value-2b",
   "key3": "value-3a"
  },
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "t1",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > message metadata with existing assistant lastMessage > should have the correct final message state
	t.Run("processUIMessageStream > message metadata with existing assistant lastMessage > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "metadata": {
  "key1": "value-1a",
  "key3": "value-3a"
 },
 "parts": []
}`, Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123",
  "messageMetadata": {
   "key1": "value-1b",
   "key2": "value-2b"
  }
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "t1"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "metadata": {
  "key1": "value-1b",
  "key2": "value-2b",
  "key3": "value-3a"
 },
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "t1",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool call streaming > should call the update function with the correct arguments
	t.Run("processUIMessageStream > tool call streaming > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-0",
  "toolName": "test-tool"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-0",
  "inputTextDelta": "{\"testArg\":\"t"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-0",
  "inputTextDelta": "est-value\"}}"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-0",
  "toolName": "test-tool",
  "input": {
   "testArg": "test-value"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-0",
  "output": "test-result"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "input-streaming",
    "toolCallId": "tool-call-0",
    "type": "tool-test-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "testArg": "t"
    },
    "rawInput": "{\"testArg\":\"t",
    "state": "input-streaming",
    "toolCallId": "tool-call-0",
    "type": "tool-test-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "testArg": "test-value"
    },
    "rawInput": "{\"testArg\":\"test-value\"}}",
    "state": "input-streaming",
    "toolCallId": "tool-call-0",
    "type": "tool-test-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "testArg": "test-value"
    },
    "state": "input-available",
    "toolCallId": "tool-call-0",
    "type": "tool-test-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "testArg": "test-value"
    },
    "output": "test-result",
    "state": "output-available",
    "toolCallId": "tool-call-0",
    "type": "tool-test-tool"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool call streaming > should have the correct final message state
	t.Run("processUIMessageStream > tool call streaming > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-0",
  "toolName": "test-tool"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-0",
  "inputTextDelta": "{\"testArg\":\"t"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-0",
  "inputTextDelta": "est-value\"}}"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-0",
  "toolName": "test-tool",
  "input": {
   "testArg": "test-value"
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-0",
  "output": "test-result"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "input": {
    "testArg": "test-value"
   },
   "output": "test-result",
   "state": "output-available",
   "toolCallId": "tool-call-0",
   "type": "tool-test-tool"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > start with message id > should call the update function with the correct arguments
	t.Run("processUIMessageStream > start with message id > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hello, "
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "world!"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, ",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > start with message id > should have the correct final message state
	t.Run("processUIMessageStream > start with message id > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hello, "
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "world!"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "Hello, world!",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > reasoning > should call the update function with the correct arguments
	t.Run("processUIMessageStream > reasoning > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "I will open the conversation"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": " with witty banter. ",
  "providerMetadata": {
   "testProvider": {
    "signature": "1234567890"
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-2"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-2",
  "delta": "redacted-data",
  "providerMetadata": {
   "testProvider": {
    "isRedacted": true
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-2"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-3"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-3",
  "delta": "Once the user has relaxed,"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-3",
  "delta": " I will pry for valuable information.",
  "providerMetadata": {
   "testProvider": {
    "signature": "abc123"
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-3"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hi there!"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "state": "streaming",
    "text": "",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "state": "streaming",
    "text": "I will open the conversation",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "streaming",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "state": "streaming",
    "text": "",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "streaming",
    "text": "redacted-data",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "state": "streaming",
    "text": "",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "state": "streaming",
    "text": "Once the user has relaxed,",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "streaming",
    "text": "Once the user has relaxed, I will pry for valuable information.",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "Once the user has relaxed, I will pry for valuable information.",
    "type": "reasoning"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "Once the user has relaxed, I will pry for valuable information.",
    "type": "reasoning"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "Once the user has relaxed, I will pry for valuable information.",
    "type": "reasoning"
   },
   {
    "state": "streaming",
    "text": "Hi there!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "id": "reasoning-1",
    "providerMetadata": {
     "testProvider": {
      "signature": "1234567890"
     }
    },
    "state": "done",
    "text": "I will open the conversation with witty banter. ",
    "type": "reasoning"
   },
   {
    "id": "reasoning-2",
    "providerMetadata": {
     "testProvider": {
      "isRedacted": true
     }
    },
    "state": "done",
    "text": "redacted-data",
    "type": "reasoning"
   },
   {
    "id": "reasoning-3",
    "providerMetadata": {
     "testProvider": {
      "signature": "abc123"
     }
    },
    "state": "done",
    "text": "Once the user has relaxed, I will pry for valuable information.",
    "type": "reasoning"
   },
   {
    "state": "done",
    "text": "Hi there!",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > reasoning > should have the correct final message state
	t.Run("processUIMessageStream > reasoning > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "I will open the conversation"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": " with witty banter. ",
  "providerMetadata": {
   "testProvider": {
    "signature": "1234567890"
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-2"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-2",
  "delta": "redacted-data",
  "providerMetadata": {
   "testProvider": {
    "isRedacted": true
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-2"
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-3"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-3",
  "delta": "Once the user has relaxed,"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-3",
  "delta": " I will pry for valuable information.",
  "providerMetadata": {
   "testProvider": {
    "signature": "abc123"
   }
  }
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-3"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hi there!"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "id": "reasoning-1",
   "providerMetadata": {
    "testProvider": {
     "signature": "1234567890"
    }
   },
   "state": "done",
   "text": "I will open the conversation with witty banter. ",
   "type": "reasoning"
  },
  {
   "id": "reasoning-2",
   "providerMetadata": {
    "testProvider": {
     "isRedacted": true
    }
   },
   "state": "done",
   "text": "redacted-data",
   "type": "reasoning"
  },
  {
   "id": "reasoning-3",
   "providerMetadata": {
    "testProvider": {
     "signature": "abc123"
    }
   },
   "state": "done",
   "text": "Once the user has relaxed, I will pry for valuable information.",
   "type": "reasoning"
  },
  {
   "state": "done",
   "text": "Hi there!",
   "type": "text"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > sources > should call the update function with the correct arguments
	t.Run("processUIMessageStream > sources > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "source-url",
  "sourceId": "source-id",
  "url": "https://example.com",
  "title": "Example"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "The weather in London is sunny.",
    "type": "text"
   },
   {
    "sourceId": "source-id",
    "title": "Example",
    "type": "source-url",
    "url": "https://example.com"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > sources > should call the onFinish function with the correct arguments
	t.Run("processUIMessageStream > sources > should call the onFinish function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "The weather in London is sunny."
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "source-url",
  "sourceId": "source-id",
  "url": "https://example.com",
  "title": "Example"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "The weather in London is sunny.",
   "type": "text"
  },
  {
   "sourceId": "source-id",
   "title": "Example",
   "type": "source-url",
   "url": "https://example.com"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > file parts > should call the update function with the correct arguments
	t.Run("processUIMessageStream > file parts > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Here is a file:"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "file",
  "url": "data:text/plain;base64,SGVsbG8gV29ybGQ=",
  "mediaType": "text/plain"
 },
 {
  "type": "text-start",
  "id": "text-2"
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "And another one:"
 },
 {
  "type": "text-end",
  "id": "text-2"
 },
 {
  "type": "file",
  "url": "data:application/json;base64,eyJrZXkiOiJ2YWx1ZSJ9",
  "mediaType": "application/json"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Here is a file:",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Here is a file:",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Here is a file:",
    "type": "text"
   },
   {
    "mediaType": "text/plain",
    "type": "file",
    "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Here is a file:",
    "type": "text"
   },
   {
    "mediaType": "text/plain",
    "type": "file",
    "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Here is a file:",
    "type": "text"
   },
   {
    "mediaType": "text/plain",
    "type": "file",
    "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
   },
   {
    "state": "streaming",
    "text": "And another one:",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Here is a file:",
    "type": "text"
   },
   {
    "mediaType": "text/plain",
    "type": "file",
    "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
   },
   {
    "state": "done",
    "text": "And another one:",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Here is a file:",
    "type": "text"
   },
   {
    "mediaType": "text/plain",
    "type": "file",
    "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
   },
   {
    "state": "done",
    "text": "And another one:",
    "type": "text"
   },
   {
    "mediaType": "application/json",
    "type": "file",
    "url": "data:application/json;base64,eyJrZXkiOiJ2YWx1ZSJ9"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > file parts > should have the correct final message state
	t.Run("processUIMessageStream > file parts > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Here is a file:"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "file",
  "url": "data:text/plain;base64,SGVsbG8gV29ybGQ=",
  "mediaType": "text/plain"
 },
 {
  "type": "text-start",
  "id": "text-2"
 },
 {
  "type": "text-delta",
  "id": "text-2",
  "delta": "And another one:"
 },
 {
  "type": "text-end",
  "id": "text-2"
 },
 {
  "type": "file",
  "url": "data:application/json;base64,eyJrZXkiOiJ2YWx1ZSJ9",
  "mediaType": "application/json"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "state": "done",
   "text": "Here is a file:",
   "type": "text"
  },
  {
   "mediaType": "text/plain",
   "type": "file",
   "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
  },
  {
   "state": "done",
   "text": "And another one:",
   "type": "text"
  },
  {
   "mediaType": "application/json",
   "type": "file",
   "url": "data:application/json;base64,eyJrZXkiOiJ2YWx1ZSJ9"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > file parts with providerMetadata > should have the correct final message state
	t.Run("processUIMessageStream > file parts with providerMetadata > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "file",
  "url": "data:text/plain;base64,SGVsbG8gV29ybGQ=",
  "mediaType": "text/plain",
  "providerMetadata": {
   "testProvider": {
    "signature": "sig-1"
   }
  }
 },
 {
  "type": "file",
  "url": "data:image/jpeg;base64,QkFVRw==",
  "mediaType": "image/jpeg"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "mediaType": "text/plain",
   "providerMetadata": {
    "testProvider": {
     "signature": "sig-1"
    }
   },
   "type": "file",
   "url": "data:text/plain;base64,SGVsbG8gV29ybGQ="
  },
  {
   "mediaType": "image/jpeg",
   "type": "file",
   "url": "data:image/jpeg;base64,QkFVRw=="
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > data ui parts (single part) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "data": "example-data-can-be-anything"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "data": "example-data-can-be-anything",
    "type": "data-test"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part) > should have the correct final message state
	t.Run("processUIMessageStream > data ui parts (single part) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "data": "example-data-can-be-anything"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "data": "example-data-can-be-anything",
   "type": "data-test"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (transient part) > should not call the update function with the transient part
	t.Run("processUIMessageStream > data ui parts (transient part) > should not call the update function with the transient part", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "data": "example-data-can-be-anything",
  "transient": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (transient part) > should not have the transient part in the final message state
	t.Run("processUIMessageStream > data ui parts (transient part) > should not have the transient part in the final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "data": "example-data-can-be-anything",
  "transient": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part with id and replacement update) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > data ui parts (single part with id and replacement update) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": "example-data-can-be-anything"
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": "or-something-else"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "data": "example-data-can-be-anything",
    "id": "data-part-id",
    "type": "data-test"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "data": "or-something-else",
    "id": "data-part-id",
    "type": "data-test"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part with id and replacement update) > should have the correct final message state
	t.Run("processUIMessageStream > data ui parts (single part with id and replacement update) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": "example-data-can-be-anything"
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": "or-something-else"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "data": "or-something-else",
   "id": "data-part-id",
   "type": "data-test"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part with id and merge update) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > data ui parts (single part with id and merge update) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": {
   "a": "a1",
   "b": "b1"
  }
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": {
   "b": "b2",
   "c": "c2"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "data": {
     "a": "a1",
     "b": "b1"
    },
    "id": "data-part-id",
    "type": "data-test"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "data": {
     "b": "b2",
     "c": "c2"
    },
    "id": "data-part-id",
    "type": "data-test"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part with id and merge update) > should have the correct final message state
	t.Run("processUIMessageStream > data ui parts (single part with id and merge update) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "message", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": {
   "a": "a1",
   "b": "b1"
  }
 },
 {
  "type": "data-test",
  "id": "data-part-id",
  "data": {
   "b": "b2",
   "c": "c2"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `{
 "id": "msg-123",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "data": {
    "b": "b2",
    "c": "c2"
   },
   "id": "data-part-id",
   "type": "data-test"
  }
 ],
 "role": "assistant"
}`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed static tools > should call the update function with the correct arguments
	t.Run("processUIMessageStream > provider-executed static tools > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "providerExecuted": true
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-1",
  "inputTextDelta": "{ \"query\": \"test\" }"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-2",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-2",
  "errorText": "error-text",
  "providerExecuted": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerExecuted": true,
    "state": "input-streaming",
    "toolCallId": "tool-call-1",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "rawInput": "{ \"query\": \"test\" }",
    "state": "input-streaming",
    "toolCallId": "tool-call-1",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "state": "input-available",
    "toolCallId": "tool-call-1",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "providerExecuted": true,
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "providerExecuted": true,
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "type": "tool-tool-name"
   },
   {
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "state": "input-available",
    "toolCallId": "tool-call-2",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "providerExecuted": true,
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "type": "tool-tool-name"
   },
   {
    "errorText": "error-text",
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "state": "output-error",
    "toolCallId": "tool-call-2",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed static tools > should have the correct final message state
	t.Run("processUIMessageStream > provider-executed static tools > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "providerExecuted": true
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-1",
  "inputTextDelta": "{ \"query\": \"test\" }"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-2",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-2",
  "errorText": "error-text",
  "providerExecuted": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "input": {
   "query": "test"
  },
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true,
  "state": "output-available",
  "toolCallId": "tool-call-1",
  "type": "tool-tool-name"
 },
 {
  "errorText": "error-text",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "state": "output-error",
  "toolCallId": "tool-call-2",
  "type": "tool-tool-name"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed dynamic tools > should call the update function with the correct arguments
	t.Run("processUIMessageStream > provider-executed dynamic tools > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-1",
  "inputTextDelta": "{ \"query\": \"test\" }"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-2",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-2",
  "errorText": "error-text",
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerExecuted": true,
    "state": "input-streaming",
    "toolCallId": "tool-call-1",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "rawInput": "{ \"query\": \"test\" }",
    "state": "input-streaming",
    "toolCallId": "tool-call-1",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "state": "input-available",
    "toolCallId": "tool-call-1",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "providerExecuted": true,
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "providerExecuted": true,
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   },
   {
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "state": "input-available",
    "toolCallId": "tool-call-2",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "providerExecuted": true,
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   },
   {
    "errorText": "error-text",
    "input": {
     "query": "test"
    },
    "providerExecuted": true,
    "state": "output-error",
    "toolCallId": "tool-call-2",
    "toolName": "tool-name",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed dynamic tools > should have the correct final message state
	t.Run("processUIMessageStream > provider-executed dynamic tools > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-1",
  "inputTextDelta": "{ \"query\": \"test\" }"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-2",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-2",
  "errorText": "error-text",
  "providerExecuted": true,
  "dynamic": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "input": {
   "query": "test"
  },
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true,
  "state": "output-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "type": "dynamic-tool"
 },
 {
  "errorText": "error-text",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "state": "output-error",
  "toolCallId": "tool-call-2",
  "toolName": "tool-name",
  "type": "dynamic-tool"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > dynamic tools > should call the update function with the correct arguments
	t.Run("processUIMessageStream > dynamic tools > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-1",
  "toolName": "t1",
  "dynamic": true
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-1",
  "inputTextDelta": "{ \"query\": \"test\" }"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "t1",
  "input": {
   "query": "test"
  },
  "dynamic": true
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-2",
  "toolName": "t1",
  "input": {
   "query": "test"
  },
  "dynamic": true
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "dynamic": true
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-2",
  "errorText": "error-text",
  "dynamic": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "input-streaming",
    "toolCallId": "tool-call-1",
    "toolName": "t1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "rawInput": "{ \"query\": \"test\" }",
    "state": "input-streaming",
    "toolCallId": "tool-call-1",
    "toolName": "t1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "state": "input-available",
    "toolCallId": "tool-call-1",
    "toolName": "t1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "state": "input-available",
    "toolCallId": "tool-call-1",
    "toolName": "t1",
    "type": "dynamic-tool"
   },
   {
    "input": {
     "query": "test"
    },
    "state": "input-available",
    "toolCallId": "tool-call-2",
    "toolName": "t1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "toolName": "t1",
    "type": "dynamic-tool"
   },
   {
    "input": {
     "query": "test"
    },
    "state": "input-available",
    "toolCallId": "tool-call-2",
    "toolName": "t1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "query": "test"
    },
    "output": {
     "result": "provider-result"
    },
    "state": "output-available",
    "toolCallId": "tool-call-1",
    "toolName": "t1",
    "type": "dynamic-tool"
   },
   {
    "errorText": "error-text",
    "input": {
     "query": "test"
    },
    "state": "output-error",
    "toolCallId": "tool-call-2",
    "toolName": "t1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > dynamic tools > should have the correct final message state
	t.Run("processUIMessageStream > dynamic tools > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-1",
  "toolName": "t1",
  "dynamic": true
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-1",
  "inputTextDelta": "{ \"query\": \"test\" }"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "t1",
  "input": {
   "query": "test"
  },
  "dynamic": true
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-2",
  "toolName": "t1",
  "input": {
   "query": "test"
  },
  "dynamic": true
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "dynamic": true
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-2",
  "errorText": "error-text",
  "dynamic": true
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "input": {
   "query": "test"
  },
  "output": {
   "result": "provider-result"
  },
  "state": "output-available",
  "toolCallId": "tool-call-1",
  "toolName": "t1",
  "type": "dynamic-tool"
 },
 {
  "errorText": "error-text",
  "input": {
   "query": "test"
  },
  "state": "output-error",
  "toolCallId": "tool-call-2",
  "toolName": "t1",
  "type": "dynamic-tool"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider metadata > should call the update function with the correct arguments
	t.Run("processUIMessageStream > provider metadata > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "1",
  "providerMetadata": {
   "testProvider": {
    "signature": "1"
   }
  }
 },
 {
  "type": "text-delta",
  "id": "1",
  "delta": "Hello"
 },
 {
  "type": "text-delta",
  "id": "1",
  "delta": ", "
 },
 {
  "type": "text-delta",
  "id": "1",
  "delta": "world!"
 },
 {
  "type": "text-end",
  "id": "1"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerMetadata": {
   "testProvider": {
    "signature": "2"
   }
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerMetadata": {
     "testProvider": {
      "signature": "1"
     }
    },
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerMetadata": {
     "testProvider": {
      "signature": "1"
     }
    },
    "state": "streaming",
    "text": "Hello",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerMetadata": {
     "testProvider": {
      "signature": "1"
     }
    },
    "state": "streaming",
    "text": "Hello, ",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerMetadata": {
     "testProvider": {
      "signature": "1"
     }
    },
    "state": "streaming",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerMetadata": {
     "testProvider": {
      "signature": "1"
     }
    },
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "providerMetadata": {
     "testProvider": {
      "signature": "1"
     }
    },
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   },
   {
    "callProviderMetadata": {
     "testProvider": {
      "signature": "2"
     }
    },
    "input": {
     "query": "test"
    },
    "state": "input-available",
    "toolCallId": "tool-call-id",
    "type": "tool-tool-name"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider metadata > should have the correct final message state
	t.Run("processUIMessageStream > provider metadata > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "1",
  "providerMetadata": {
   "testProvider": {
    "signature": "1"
   }
  }
 },
 {
  "type": "text-delta",
  "id": "1",
  "delta": "Hello"
 },
 {
  "type": "text-delta",
  "id": "1",
  "delta": ", "
 },
 {
  "type": "text-delta",
  "id": "1",
  "delta": "world!"
 },
 {
  "type": "text-end",
  "id": "1"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerMetadata": {
   "testProvider": {
    "signature": "2"
   }
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "providerMetadata": {
   "testProvider": {
    "signature": "1"
   }
  },
  "state": "done",
  "text": "Hello, world!",
  "type": "text"
 },
 {
  "callProviderMetadata": {
   "testProvider": {
    "signature": "2"
   }
  },
  "input": {
   "query": "test"
  },
  "state": "input-available",
  "toolCallId": "tool-call-id",
  "type": "tool-tool-name"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool input error with dynamic flag mismatch > should have the correct final message state
	t.Run("processUIMessageStream > tool input error with dynamic flag mismatch > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "toolCallId": "call-1",
  "toolName": "nonExistentTool",
  "type": "tool-input-start"
 },
 {
  "inputTextDelta": "{ \"foo\": \"bar\" }",
  "toolCallId": "call-1",
  "type": "tool-input-delta"
 },
 {
  "errorText": "Model tried to call unavailable tool 'nonExistentTool'.",
  "input": "{ \"foo\": \"bar\" }",
  "toolCallId": "call-1",
  "toolName": "nonExistentTool",
  "type": "tool-input-error",
  "dynamic": true
 },
 {
  "errorText": "Model tried to call unavailable tool 'nonExistentTool'.",
  "toolCallId": "call-1",
  "type": "tool-output-error"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "errorText": "Model tried to call unavailable tool 'nonExistentTool'.",
  "input": "{ \"foo\": \"bar\" }",
  "state": "output-error",
  "toolCallId": "call-1",
  "type": "tool-nonExistentTool"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > preliminary tool results > should call the update function with the correct arguments
	t.Run("processUIMessageStream > preliminary tool results > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "city": "San Francisco"
  },
  "toolCallId": "call-1",
  "toolName": "cityAttractions",
  "type": "tool-input-available"
 },
 {
  "output": {
   "status": "loading",
   "text": "Getting weather for San Francisco"
  },
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": {
   "status": "success",
   "temperature": 72,
   "text": "The weather in San Francisco is 72°F"
  },
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": {
   "status": "success",
   "temperature": 72,
   "text": "The weather in San Francisco is 72°F"
  },
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "San Francisco"
    },
    "state": "input-available",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "San Francisco"
    },
    "output": {
     "status": "loading",
     "text": "Getting weather for San Francisco"
    },
    "preliminary": true,
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "San Francisco"
    },
    "output": {
     "status": "success",
     "temperature": 72,
     "text": "The weather in San Francisco is 72°F"
    },
    "preliminary": true,
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "city": "San Francisco"
    },
    "output": {
     "status": "success",
     "temperature": 72,
     "text": "The weather in San Francisco is 72°F"
    },
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > preliminary tool results > should have the correct final message state
	t.Run("processUIMessageStream > preliminary tool results > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "city": "San Francisco"
  },
  "toolCallId": "call-1",
  "toolName": "cityAttractions",
  "type": "tool-input-available"
 },
 {
  "output": {
   "status": "loading",
   "text": "Getting weather for San Francisco"
  },
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": {
   "status": "success",
   "temperature": 72,
   "text": "The weather in San Francisco is 72°F"
  },
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": {
   "status": "success",
   "temperature": 72,
   "text": "The weather in San Francisco is 72°F"
  },
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "input": {
   "city": "San Francisco"
  },
  "output": {
   "status": "success",
   "temperature": 72,
   "text": "The weather in San Francisco is 72°F"
  },
  "state": "output-available",
  "toolCallId": "call-1",
  "type": "tool-cityAttractions"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval requests (static tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > tool approval requests (static tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available"
 },
 {
  "approvalId": "id-1",
  "toolCallId": "call-1",
  "type": "tool-approval-request"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "value": "value"
    },
    "state": "input-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "approval-requested",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval requests (static tool) > should have the correct final message state
	t.Run("processUIMessageStream > tool approval requests (static tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available"
 },
 {
  "approvalId": "id-1",
  "toolCallId": "call-1",
  "type": "tool-approval-request"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "state": "approval-requested",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval requests (dynamic tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > tool approval requests (dynamic tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available",
  "dynamic": true
 },
 {
  "approvalId": "id-1",
  "toolCallId": "call-1",
  "type": "tool-approval-request"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "value": "value"
    },
    "state": "input-available",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "approval-requested",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval requests (dynamic tool) > should have the correct final message state
	t.Run("processUIMessageStream > tool approval requests (dynamic tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available",
  "dynamic": true
 },
 {
  "approvalId": "id-1",
  "toolCallId": "call-1",
  "type": "tool-approval-request"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "state": "approval-requested",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > automatic tool approval denial (static tool) > should keep automatic approval metadata through denial
	t.Run("processUIMessageStream > automatic tool approval denial (static tool) > should keep automatic approval metadata through denial", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writeParts1", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available"
 },
 {
  "approvalId": "id-1",
  "isAutomatic": true,
  "toolCallId": "call-1",
  "type": "tool-approval-request"
 },
 {
  "approvalId": "id-1",
  "approved": false,
  "reason": "Policy denied execution",
  "type": "tool-approval-response"
 },
 {
  "toolCallId": "call-1",
  "type": "tool-output-denied"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "input": {
   "value": "value"
  },
  "state": "input-available",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 },
 {
  "approval": {
   "id": "id-1",
   "isAutomatic": true
  },
  "input": {
   "value": "value"
  },
  "state": "approval-requested",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 },
 {
  "approval": {
   "approved": false,
   "id": "id-1",
   "isAutomatic": true,
   "reason": "Policy denied execution"
  },
  "input": {
   "value": "value"
  },
  "state": "approval-responded",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 },
 {
  "approval": {
   "approved": false,
   "id": "id-1",
   "isAutomatic": true,
   "reason": "Policy denied execution"
  },
  "input": {
   "value": "value"
  },
  "state": "output-denied",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > automatic tool approval with execution (dynamic tool) > should keep automatic approval metadata through execution
	t.Run("processUIMessageStream > automatic tool approval with execution (dynamic tool) > should keep automatic approval metadata through execution", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writeParts1", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "dynamic": true,
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available"
 },
 {
  "approvalId": "id-1",
  "isAutomatic": true,
  "toolCallId": "call-1",
  "type": "tool-approval-request"
 },
 {
  "approvalId": "id-1",
  "approved": true,
  "reason": "trusted internal tool",
  "type": "tool-approval-response"
 },
 {
  "output": "result1",
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "input": {
   "value": "value"
  },
  "state": "input-available",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 },
 {
  "approval": {
   "id": "id-1",
   "isAutomatic": true
  },
  "input": {
   "value": "value"
  },
  "state": "approval-requested",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 },
 {
  "approval": {
   "approved": true,
   "id": "id-1",
   "isAutomatic": true,
   "reason": "trusted internal tool"
  },
  "input": {
   "value": "value"
  },
  "state": "approval-responded",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 },
 {
  "approval": {
   "approved": true,
   "id": "id-1",
   "isAutomatic": true,
   "reason": "trusted internal tool"
  },
  "input": {
   "value": "value"
  },
  "output": "result1",
  "state": "output-available",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > initial tool execution after approval (static tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > initial tool execution after approval (static tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": true
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "tool-tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "output": "result1",
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "delta": "Hello, world!",
  "id": "1",
  "type": "text-delta"
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > initial tool execution after approval (static tool) > should have the correct final message state
	t.Run("processUIMessageStream > initial tool execution after approval (static tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": true
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "tool-tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "output": "result1",
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "delta": "Hello, world!",
  "id": "1",
  "type": "text-delta"
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "approved": true,
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "output": "result1",
  "state": "output-available",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 },
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "Hello, world!",
  "type": "text"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > initial tool execution after approval (dynamic tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > initial tool execution after approval (dynamic tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": true
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "dynamic-tool",
   "toolName": "tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "output": "result1",
  "toolCallId": "call-1",
  "type": "tool-output-available",
  "dynamic": true
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "delta": "Hello, world!",
  "id": "1",
  "type": "text-delta"
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "result1",
    "state": "output-available",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > initial tool execution after approval (dynamic tool) > should have the correct final message state
	t.Run("processUIMessageStream > initial tool execution after approval (dynamic tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": true
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "dynamic-tool",
   "toolName": "tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "output": "result1",
  "toolCallId": "call-1",
  "type": "tool-output-available",
  "dynamic": true
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "delta": "Hello, world!",
  "id": "1",
  "type": "text-delta"
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "approved": true,
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "output": "result1",
  "state": "output-available",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 },
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "Hello, world!",
  "type": "text"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > initial tool execution with preliminary results after approval (static tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > initial tool execution with preliminary results after approval (static tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": true
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "tool-tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "output": "preliminary-result",
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": "final-result",
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": "final-result",
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "delta": "Hello, world!",
  "id": "1",
  "type": "text-delta"
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "preliminary-result",
    "preliminary": true,
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "final-result",
    "preliminary": true,
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "final-result",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "final-result",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "final-result",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": true,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "output": "final-result",
    "state": "output-available",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "Hello, world!",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > initial tool execution with preliminary results after approval (static tool) > should have the correct final message state
	t.Run("processUIMessageStream > initial tool execution with preliminary results after approval (static tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": true
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "tool-tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "output": "preliminary-result",
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": "final-result",
  "preliminary": true,
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "output": "final-result",
  "toolCallId": "call-1",
  "type": "tool-output-available"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "delta": "Hello, world!",
  "id": "1",
  "type": "text-delta"
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "approved": true,
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "output": "final-result",
  "state": "output-available",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 },
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "Hello, world!",
  "type": "text"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool execution denial (static tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > tool execution denial (static tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": false
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "tool-tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "toolCallId": "call-1",
  "type": "tool-output-denied"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "id": "1",
  "type": "text-delta",
  "delta": "I did not execute the tool."
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "I did not execute the tool.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "type": "tool-tool1"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I did not execute the tool.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool execution denial (static tool) > should have the correct final message state
	t.Run("processUIMessageStream > tool execution denial (static tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": false
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "tool-tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "toolCallId": "call-1",
  "type": "tool-output-denied"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "id": "1",
  "type": "text-delta",
  "delta": "I did not execute the tool."
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "approved": false,
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "state": "output-denied",
  "toolCallId": "call-1",
  "type": "tool-tool1"
 },
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "I did not execute the tool.",
  "type": "text"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool execution denial (dynamic tool) > should call the update function with the correct arguments
	t.Run("processUIMessageStream > tool execution denial (dynamic tool) > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": false
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "dynamic-tool",
   "toolName": "tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "toolCallId": "call-1",
  "type": "tool-output-denied"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "id": "1",
  "type": "text-delta",
  "delta": "I did not execute the tool."
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   },
   {
    "type": "step-start"
   },
   {
    "state": "streaming",
    "text": "I did not execute the tool.",
    "type": "text"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "original-id",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "approval": {
     "approved": false,
     "id": "id-1"
    },
    "input": {
     "value": "value"
    },
    "state": "output-denied",
    "toolCallId": "call-1",
    "toolName": "tool1",
    "type": "dynamic-tool"
   },
   {
    "type": "step-start"
   },
   {
    "state": "done",
    "text": "I did not execute the tool.",
    "type": "text"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool execution denial (dynamic tool) > should have the correct final message state
	t.Run("processUIMessageStream > tool execution denial (dynamic tool) > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: `{
 "role": "assistant",
 "id": "original-id",
 "parts": [
  {
   "type": "step-start"
  },
  {
   "approval": {
    "id": "id-1",
    "approved": false
   },
   "input": {
    "value": "value"
   },
   "state": "approval-responded",
   "toolCallId": "call-1",
   "type": "dynamic-tool",
   "toolName": "tool1"
  }
 ]
}`, Chunks: `[
 {
  "type": "start"
 },
 {
  "toolCallId": "call-1",
  "type": "tool-output-denied"
 },
 {
  "type": "start-step"
 },
 {
  "id": "1",
  "type": "text-start"
 },
 {
  "id": "1",
  "type": "text-delta",
  "delta": "I did not execute the tool."
 },
 {
  "id": "1",
  "type": "text-end"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "approval": {
   "approved": false,
   "id": "id-1"
  },
  "input": {
   "value": "value"
  },
  "state": "output-denied",
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "dynamic-tool"
 },
 {
  "type": "step-start"
 },
 {
  "state": "done",
  "text": "I did not execute the tool.",
  "type": "text"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > finish-step > preserves active text and reasoning parts across interleaved step boundaries
	t.Run("processUIMessageStream > finish-step > preserves active text and reasoning parts across interleaved step boundaries", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "text-start",
  "id": "text-1"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "first "
 },
 {
  "type": "reasoning-start",
  "id": "reasoning-1"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "thinking "
 },
 {
  "type": "start-step"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "second"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "continued"
 },
 {
  "type": "text-end",
  "id": "text-1"
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-1"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts", Want: `[{"type":"text","text":"first second","state":"done"},{"type":"reasoning","id":"reasoning-1","text":"thinking continued","state":"done"},{"type":"step-start"}]`, Subset: false}, {Path: "@activeText", Want: `{}`, Subset: false}, {Path: "@activeReasoning", Want: `{}`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > reset-step > removes parts from the current step and accepts retried parts
	t.Run("processUIMessageStream > reset-step > removes parts from the current step and accepts retried parts", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start-step"
 },
 {
  "type": "text-start",
  "id": "completed-text"
 },
 {
  "type": "text-delta",
  "id": "completed-text",
  "delta": "Completed step"
 },
 {
  "type": "text-end",
  "id": "completed-text"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "stale-tool",
  "toolName": "deleteFile"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "stale-tool",
  "inputTextDelta": "{\"path\":\"partial"
 },
 {
  "type": "reset-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "retried-tool",
  "toolName": "deleteFile"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "retried-tool",
  "inputTextDelta": "{\"path\":\"target\"}"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "retried-tool",
  "toolName": "deleteFile",
  "input": {
   "path": "target"
  }
 }
]`, Throws: "", NoToolCallID: "stale-tool", Checks: []tsPC12Check{{Path: "parts", Want: `[{"type":"step-start"},{"type":"text","text":"Completed step","state":"done"},{"type":"step-start"},{"type":"tool-deleteFile","toolCallId":"retried-tool","state":"input-available","input":{"path":"target"}}]`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw descriptive error when text-delta is received without text-start
	t.Run("processUIMessageStream > malformed stream errors > should throw descriptive error when text-delta is received without text-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-delta",
  "id": "text-1",
  "delta": "Hello"
 }
]`, Throws: "Received text-delta for missing text part with ID \"text-1\". Ensure a \"text-start\" chunk is sent before any \"text-delta\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw descriptive error when reasoning-delta is received without reasoning-start
	t.Run("processUIMessageStream > malformed stream errors > should throw descriptive error when reasoning-delta is received without reasoning-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-delta",
  "id": "reasoning-1",
  "delta": "Thinking..."
 }
]`, Throws: "Received reasoning-delta for missing reasoning part with ID \"reasoning-1\". Ensure a \"reasoning-start\" chunk is sent before any \"reasoning-delta\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw descriptive error when tool-input-delta is received without tool-input-start
	t.Run("processUIMessageStream > malformed stream errors > should throw descriptive error when tool-input-delta is received without tool-input-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-1",
  "inputTextDelta": "{\"key\":"
 }
]`, Throws: "Received tool-input-delta for missing tool call with ID \"tool-1\". Ensure a \"tool-input-start\" chunk is sent before any \"tool-input-delta\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw descriptive error when text-end is received without text-start
	t.Run("processUIMessageStream > malformed stream errors > should throw descriptive error when text-end is received without text-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-end",
  "id": "text-1"
 }
]`, Throws: "Received text-end for missing text part with ID \"text-1\". Ensure a \"text-start\" chunk is sent before any \"text-end\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw descriptive error when reasoning-end is received without reasoning-start
	t.Run("processUIMessageStream > malformed stream errors > should throw descriptive error when reasoning-end is received without reasoning-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-end",
  "id": "reasoning-1"
 }
]`, Throws: "Received reasoning-end for missing reasoning part with ID \"reasoning-1\". Ensure a \"reasoning-start\" chunk is sent before any \"reasoning-end\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw UIMessageStreamError with correct properties for text-delta without text-start
	t.Run("processUIMessageStream > malformed stream errors > should throw UIMessageStreamError with correct properties for text-delta without text-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-delta",
  "id": "missing-id",
  "delta": "Hello"
 }
]`, Throws: "", ErrChunkType: "text-delta", ErrChunkID: "missing-id", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should throw UIMessageStreamError with correct properties for tool-input-delta without tool-input-start
	t.Run("processUIMessageStream > malformed stream errors > should throw UIMessageStreamError with correct properties for tool-input-delta without tool-input-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "missing-tool-id",
  "inputTextDelta": "{\"key\":"
 }
]`, Throws: "", ErrChunkType: "tool-input-delta", ErrChunkID: "missing-tool-id", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > static tool name changes > uses the completed input tool name for an existing streamed part
	t.Run("processUIMessageStream > static tool name changes > uses the completed input tool name for an existing streamed part", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-0",
  "toolName": "originalTool"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-0",
  "inputTextDelta": "{\"value\":\"test\"}"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-0",
  "toolName": "renamedTool",
  "input": {
   "value": "test"
  }
 },
 {
  "type": "tool-approval-request",
  "toolCallId": "tool-call-0",
  "approvalId": "approval-0"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[1]", Want: `{"type":"tool-renamedTool","toolCallId":"tool-call-0","state":"approval-requested","input":{"value":"test"},"approval":{"id":"approval-0"}}`, Subset: true}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed static tools > should preserve separate call and result provider metadata for static tools
	t.Run("processUIMessageStream > provider-executed static tools > should preserve separate call and result provider metadata for static tools", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "providerMetadata": {
   "testProvider": {
    "itemId": "call-item"
   }
  }
 },
 {
  "type": "tool-output-available",
  "toolCallId": "tool-call-1",
  "output": {
   "result": "provider-result"
  },
  "providerExecuted": true,
  "providerMetadata": {
   "testProvider": {
    "itemId": "result-item"
   }
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[toolCallId=tool-call-1].callProviderMetadata", Want: `{"testProvider":{"itemId":"call-item"}}`, Subset: false}, {Path: "parts[toolCallId=tool-call-1].resultProviderMetadata", Want: `{"testProvider":{"itemId":"result-item"}}`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed dynamic tools > should preserve separate call and result provider metadata for dynamic tools
	t.Run("processUIMessageStream > provider-executed dynamic tools > should preserve separate call and result provider metadata for dynamic tools", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-1",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  },
  "providerExecuted": true,
  "dynamic": true,
  "providerMetadata": {
   "testProvider": {
    "itemId": "call-item"
   }
  }
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-1",
  "errorText": "error-text",
  "providerExecuted": true,
  "dynamic": true,
  "providerMetadata": {
   "testProvider": {
    "itemId": "result-item"
   }
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[toolCallId=tool-call-1].callProviderMetadata", Want: `{"testProvider":{"itemId":"call-item"}}`, Subset: false}, {Path: "parts[toolCallId=tool-call-1].resultProviderMetadata", Want: `{"testProvider":{"itemId":"result-item"}}`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider metadata during input-streaming > should retain providerMetadata in final input-available state
	t.Run("processUIMessageStream > provider metadata during input-streaming > should retain providerMetadata in final input-available state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "providerMetadata": {
   "testProvider": {
    "someKey": "someValue"
   }
  }
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-id",
  "inputTextDelta": "{\"query\":"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "tool-call-id",
  "inputTextDelta": "\"test\"}"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-id",
  "toolName": "tool-name",
  "input": {
   "query": "test"
  }
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[toolCallId=tool-call-id].state", Want: `"input-available"`, Subset: false}, {Path: "parts[toolCallId=tool-call-id].callProviderMetadata", Want: `{"testProvider":{"someKey":"someValue"}}`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool input error with dynamic flag mismatch > should keep the static tool type from tool-input-start
	t.Run("processUIMessageStream > tool input error with dynamic flag mismatch > should keep the static tool type from tool-input-start", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "toolCallId": "call-1",
  "toolName": "nonExistentTool",
  "type": "tool-input-start"
 },
 {
  "inputTextDelta": "{ \"foo\": \"bar\" }",
  "toolCallId": "call-1",
  "type": "tool-input-delta"
 },
 {
  "errorText": "Model tried to call unavailable tool 'nonExistentTool'.",
  "input": "{ \"foo\": \"bar\" }",
  "toolCallId": "call-1",
  "toolName": "nonExistentTool",
  "type": "tool-input-error",
  "dynamic": true
 },
 {
  "errorText": "Model tried to call unavailable tool 'nonExistentTool'.",
  "toolCallId": "call-1",
  "type": "tool-output-error"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[toolCallId=call-1].type", Want: `"tool-nonExistentTool"`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool title support > tool with title in error state > should preserve title even in error state
	t.Run("processUIMessageStream > tool title support > tool with title in error state > should preserve title even in error state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-error", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-error"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-start",
  "toolCallId": "tool-call-error",
  "toolName": "errorTool",
  "title": "Error Tool"
 },
 {
  "type": "tool-input-available",
  "toolCallId": "tool-call-error",
  "toolName": "errorTool",
  "input": {
   "invalid": "data"
  },
  "title": "Error Tool"
 },
 {
  "type": "tool-output-error",
  "toolCallId": "tool-call-error",
  "errorText": "Tool execution failed"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[type=tool-errorTool]", Want: "@defined", Subset: false}, {Path: "parts[type=tool-errorTool].title", Want: `"Error Tool"`, Subset: false}, {Path: "parts[type=tool-errorTool].state", Want: `"output-error"`, Subset: false}, {Path: "parts[type=tool-errorTool].errorText", Want: `"Tool execution failed"`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval request with signature > should propagate request details into the approval object
	t.Run("processUIMessageStream > tool approval request with signature > should propagate request details into the approval object", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "input": {
   "value": "value"
  },
  "toolCallId": "call-1",
  "toolName": "tool1",
  "type": "tool-input-available"
 },
 {
  "approvalId": "id-1",
  "toolCallId": "call-1",
  "type": "tool-approval-request",
  "reason": "requires operator review",
  "signature": "test-sig"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts[type=tool-tool1].state", Want: `"approval-requested"`, Subset: false}, {Path: "parts[type=tool-tool1].approval", Want: `{"id":"id-1","requestReason":"requires operator review","signature":"test-sig"}`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > custom > should append custom parts to the message
	t.Run("processUIMessageStream > custom > should append custom parts to the message", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "custom",
  "kind": "test-provider.compaction",
  "providerMetadata": {
   "openai": {
    "itemId": "cmp_123"
   }
  }
 },
 {
  "type": "finish"
 }
]`, Throws: "", Checks: []tsPC12Check{{Path: "parts", Want: `[{"type":"custom","kind":"test-provider.compaction","providerMetadata":{"openai":{"itemId":"cmp_123"}}}]`, Subset: false}}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool input error > should call the update function with the correct arguments
	t.Run("processUIMessageStream > tool input error > should call the update function with the correct arguments", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "writes", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "toolCallId": "call-1",
  "toolName": "cityAttractions",
  "type": "tool-input-start"
 },
 {
  "inputTextDelta": "{ \"cities\": \"San Francisco\" }",
  "toolCallId": "call-1",
  "type": "tool-input-delta"
 },
 {
  "errorText": "Invalid input for tool cityAttractions",
  "input": "{ \"cities\": \"San Francisco\" }",
  "toolCallId": "call-1",
  "toolName": "cityAttractions",
  "type": "tool-input-error"
 },
 {
  "errorText": "Invalid input for tool cityAttractions",
  "toolCallId": "call-1",
  "type": "tool-output-error"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "state": "input-streaming",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "input": {
     "cities": "San Francisco"
    },
    "rawInput": "{ \"cities\": \"San Francisco\" }",
    "state": "input-streaming",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "errorText": "Invalid input for tool cityAttractions",
    "input": "{ \"cities\": \"San Francisco\" }",
    "state": "output-error",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 },
 {
  "id": "msg-123",
  "parts": [
   {
    "type": "step-start"
   },
   {
    "errorText": "Invalid input for tool cityAttractions",
    "input": "{ \"cities\": \"San Francisco\" }",
    "state": "output-error",
    "toolCallId": "call-1",
    "type": "tool-cityAttractions"
   }
  ],
  "role": "assistant"
 }
]`})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool input error > should have the correct final message state
	t.Run("processUIMessageStream > tool input error > should have the correct final message state", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "parts", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start"
 },
 {
  "type": "start-step"
 },
 {
  "toolCallId": "call-1",
  "toolName": "cityAttractions",
  "type": "tool-input-start"
 },
 {
  "inputTextDelta": "{ \"cities\": \"San Francisco\" }",
  "toolCallId": "call-1",
  "type": "tool-input-delta"
 },
 {
  "errorText": "Invalid input for tool cityAttractions",
  "input": "{ \"cities\": \"San Francisco\" }",
  "toolCallId": "call-1",
  "toolName": "cityAttractions",
  "type": "tool-input-error"
 },
 {
  "errorText": "Invalid input for tool cityAttractions",
  "toolCallId": "call-1",
  "type": "tool-output-error"
 },
 {
  "type": "finish-step"
 },
 {
  "type": "finish"
 }
]`, Want: `[
 {
  "type": "step-start"
 },
 {
  "errorText": "Invalid input for tool cityAttractions",
  "input": "{ \"cities\": \"San Francisco\" }",
  "state": "output-error",
  "toolCallId": "call-1",
  "type": "tool-cityAttractions"
 }
]`})
	})

	// The TS cases also assert that Object.prototype has no own text / providerMetadata
	// / input key afterwards; Go has no prototype to pollute, so only the thrown
	// error is asserted.
	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should not read Object.prototype for missing text part ids
	t.Run("processUIMessageStream > malformed stream errors > should not read Object.prototype for missing text part ids", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "text-delta",
  "id": "__proto__",
  "delta": "Hello"
 }
]`, Throws: "Received text-delta for missing text part with ID \"__proto__\". Ensure a \"text-start\" chunk is sent before any \"text-delta\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should not read Object.prototype for missing reasoning part ids
	t.Run("processUIMessageStream > malformed stream errors > should not read Object.prototype for missing reasoning part ids", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "reasoning-delta",
  "id": "__proto__",
  "delta": "Thinking..."
 }
]`, Throws: "Received reasoning-delta for missing reasoning part with ID \"__proto__\". Ensure a \"reasoning-start\" chunk is sent before any \"reasoning-delta\" chunks.", Checks: []tsPC12Check{}})
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > malformed stream errors > should not read Object.prototype for missing partial tool call ids
	t.Run("processUIMessageStream > malformed stream errors > should not read Object.prototype for missing partial tool call ids", func(t *testing.T) {
		tsPC12ProcessUI(t, tsPC12UICase{Kind: "checks", MessageID: "msg-123", LastMessage: "", Chunks: `[
 {
  "type": "start",
  "messageId": "msg-123"
 },
 {
  "type": "start-step"
 },
 {
  "type": "tool-input-delta",
  "toolCallId": "__proto__",
  "inputTextDelta": "{\"key\":"
 }
]`, Throws: "Received tool-input-delta for missing tool call with ID \"__proto__\". Ensure a \"tool-input-start\" chunk is sent before any \"tool-input-delta\" chunks.", Checks: []tsPC12Check{}})
	})

}
