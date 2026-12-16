package types

// ConvertLegacyToolResultContent returns messages with every tool-result file
// item decoded from a legacy type ("image-url", "file-data", "file-id", ...)
// replaced by its modern "file" form (FileContentBlock.WithoutLegacyType), as
// TS mapToolResultOutput converts them only at the provider boundary. Callers
// keep the legacy items as given everywhere else (stored messages, UI and
// workflow state), so the JSON encoding of a decoded legacy item is the item
// itself. Messages, parts and outputs are copied before a change; messages
// without a legacy item are returned as they are.
func ConvertLegacyToolResultContent(messages []Message) []Message {
	var out []Message
	for i, message := range messages {
		var parts []ContentPart
		for j, part := range message.Content {
			var converted ContentPart
			switch typed := part.(type) {
			case ToolResultContent:
				if output, ok := convertLegacyToolResultOutput(typed.Output); ok {
					typed.Output = output
					converted = typed
				}
			case *ToolResultContent:
				if typed == nil {
					continue
				}
				if output, ok := convertLegacyToolResultOutput(typed.Output); ok {
					clone := *typed
					clone.Output = output
					converted = &clone
				}
			}
			if converted == nil {
				continue
			}
			if parts == nil {
				parts = append([]ContentPart(nil), message.Content...)
			}
			parts[j] = converted
		}
		if parts == nil {
			continue
		}
		if out == nil {
			out = append([]Message(nil), messages...)
		}
		out[i].Content = parts
	}
	if out == nil {
		return messages
	}
	return out
}

func convertLegacyToolResultOutput(output *ToolResultOutput) (*ToolResultOutput, bool) {
	if output == nil || output.Type != ToolResultOutputContent {
		return nil, false
	}
	var blocks []ToolResultContentBlock
	for i, block := range output.Content {
		var converted ToolResultContentBlock
		switch typed := block.(type) {
		case FileContentBlock:
			if typed.legacyType != "" {
				converted = typed.WithoutLegacyType()
			}
		case *FileContentBlock:
			if typed != nil && typed.legacyType != "" {
				modern := typed.WithoutLegacyType()
				converted = &modern
			}
		}
		if converted == nil {
			continue
		}
		if blocks == nil {
			blocks = append([]ToolResultContentBlock(nil), output.Content...)
		}
		blocks[i] = converted
	}
	if blocks == nil {
		return nil, false
	}
	clone := *output
	clone.Content = blocks
	return &clone, true
}
