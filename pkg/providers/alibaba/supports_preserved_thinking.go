package alibaba

// supportsPreservedThinking reports whether modelID supports Alibaba's
// preserved-thinking mode (preserve_thinking), which replays assistant
// reasoning_content from previous turns: the preservedThinking cell of the
// model's catalog row, false for an unlisted ID (6ac3b8e2c9).
// https://docs.qwencloud.com/developer-guides/text-generation/thinking#preserve-thinking-in-multi-turn
func supportsPreservedThinking(modelID string) bool {
	return getLanguageModelRow(modelID).preservedThinking
}
