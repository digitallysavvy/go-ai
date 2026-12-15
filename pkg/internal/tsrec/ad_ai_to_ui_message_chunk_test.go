package tsrec

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsStreamPartToChunk decodes one recorded TS TextStreamPart into the Go
// stream chunk (names only: TS text-delta is Go ChunkTypeText, a TS file part
// {file:{base64|uint8Array, mediaType}} is a GeneratedFileContent, ...). Part
// types whose Go form needs more than a rename (tool parts, errors) are
// Untranslatable.
func tsStreamPartToChunk(p map[string]interface{}) (provider.StreamChunk, error) {
	var c provider.StreamChunk
	typ, _ := p["type"].(string)
	c.ID, _ = p["id"].(string)
	if pm, ok := p["providerMetadata"].(map[string]interface{}); ok {
		b, err := json.Marshal(jsonable(pm))
		if err != nil {
			return c, untranslatable("providerMetadata: %v", err)
		}
		c.ProviderMetadata = b
	}
	known := map[string]bool{"type": true, "id": true, "providerMetadata": true}
	allow := func(keys ...string) error {
		for _, k := range keys {
			known[k] = true
		}
		for k, v := range p {
			if _, u := v.(Undefined); u || known[k] {
				continue
			}
			return untranslatable("%s part key %q has no Go field here", typ, k)
		}
		return nil
	}
	switch typ {
	case "text-start", "text-end", "reasoning-start", "reasoning-end":
		c.Type = provider.ChunkType(typ)
		return c, allow()
	case "text-delta":
		c.Type = provider.ChunkTypeText
		c.Text, _ = p["text"].(string)
		return c, allow("text")
	case "reasoning-delta":
		c.Type = provider.ChunkTypeReasoning
		c.Reasoning, _ = p["text"].(string)
		return c, allow("text")
	case "start":
		c.Type = provider.ChunkTypeStart
		return c, allow()
	case "start-step":
		c.Type = provider.ChunkTypeStartStep
		return c, allow("request", "warnings")
	case "finish-step":
		c.Type = provider.ChunkTypeFinishStep
		return c, allow("response", "usage", "finishReason", "rawFinishReason", "request", "warnings")
	case "finish":
		c.Type = provider.ChunkTypeFinish
		if s, ok := p["finishReason"].(string); ok {
			c.FinishReason = types.FinishReason(s)
		}
		c.RawFinishReason, _ = p["rawFinishReason"].(string)
		return c, allow("finishReason", "rawFinishReason", "totalUsage")
	case "abort":
		c.Type = provider.ChunkTypeAbort
		c.AbortReason, _ = p["reason"].(string)
		return c, allow("reason")
	case "raw":
		c.Type = provider.ChunkTypeRaw
		return c, allow("rawValue")
	case "custom":
		c.Type = provider.ChunkTypeCustom
		k, _ := p["kind"].(string)
		cc := &types.CustomContent{Kind: k, ProviderMetadata: c.ProviderMetadata}
		c.CustomContent = cc
		return c, allow("kind")
	case "source":
		c.Type = provider.ChunkTypeSource
		s := &types.SourceContent{ProviderMetadata: c.ProviderMetadata}
		s.SourceType, _ = p["sourceType"].(string)
		s.ID, _ = p["id"].(string)
		s.URL, _ = p["url"].(string)
		s.MediaType, _ = p["mediaType"].(string)
		s.Title, _ = p["title"].(string)
		s.Filename, _ = p["filename"].(string)
		c.SourceContent = s
		return c, allow("sourceType", "url", "mediaType", "title", "filename")
	case "file", "reasoning-file":
		f, ok := p["file"].(map[string]interface{})
		if !ok {
			return c, untranslatable("file part without file")
		}
		mt, _ := f["mediaType"].(string)
		raw, ok := f["uint8Array"].([]byte)
		if !ok {
			return c, untranslatable("file part without bytes")
		}
		fd := types.FileData{Type: types.FileDataTypeData, Data: raw}
		if typ == "file" {
			c.Type = provider.ChunkTypeFile
			c.GeneratedFileContent = &types.GeneratedFileContent{MediaType: mt, FileData: fd, ProviderMetadata: c.ProviderMetadata}
		} else {
			c.Type = provider.ChunkTypeReasoningFile
			c.ReasoningFileContent = &types.ReasoningFileContent{MediaType: mt, FileData: fd, ProviderMetadata: c.ProviderMetadata}
		}
		return c, allow("file")
	case "steering-message":
		c.Type = provider.ChunkTypeSteeringMessage
		var m types.Message
		if err := into(p["message"], &m); err != nil {
			return c, untranslatable("steering message does not decode: %v", err)
		}
		c.SteeringMessage = &m
		return c, allow("message", "stepNumber")
	}
	return c, untranslatable("stream part type %q is not decoded", typ)
}

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/ui-message-stream/to-ui-message-chunk.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"toUIMessageChunk": func(args []interface{}) (interface{}, error) {
			p, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("toUIMessageChunk", arg(args, 0))
			}
			var opts ai.UIMessageStreamResultOptions
			if o, ok := arg(args, 1).(map[string]interface{}); ok {
				if err := onlyKeys(o, "sendReasoning", "sendSources", "sendStart", "sendFinish", "responseMessageId", "messageMetadata"); err != nil {
					return nil, err
				}
				b := func(k string) *bool {
					if v, ok := o[k].(bool); ok {
						return &v
					}
					return nil
				}
				opts.SendReasoning, opts.SendSources, opts.SendStart, opts.SendFinish = b("sendReasoning"), b("sendSources"), b("sendStart"), b("sendFinish")
				opts.ResponseMessageID, _ = o["responseMessageId"].(string)
				if md, ok := o["messageMetadata"].(map[string]interface{}); ok {
					opts.MessageMetadata = func(map[string]interface{}) map[string]interface{} { return md }
				}
			}
			chunk, err := tsStreamPartToChunk(p)
			if err != nil {
				return nil, err
			}
			out, ok := ai.ToUIMessageChunk(chunk, opts)
			if !ok {
				return Undefined{}, nil
			}
			return FromGo(map[string]interface{}(out)), nil
		},
	}}})
}
