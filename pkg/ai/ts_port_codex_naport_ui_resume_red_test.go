//go:build tsportred

package ai

import "testing"

// TS key: 0f953b1b901f
// TS: packages/ai/src/ui/chat.test.ts :: Chat > DefaultChatTransport resume after disconnect > preserves active parts when resuming with only remaining chunks
func TestTSPortCodexNaportUIResumeRemainingActiveParts(t *testing.T) {
	naportResumeCompare(t, ReadUIMessagesOptions{
		Message: naportResumeInterrupted(t),
		Stream:  v060c3Chunks(t, naportResumeSuffix),
	}, naportResumeExpected)
}

// TS key: 1cce88b69e74
// TS: packages/ai/src/ui/chat.test.ts :: Chat > DefaultChatTransport resume after disconnect > allows a continuation endpoint to send a start without resetting parts
func TestTSPortCodexNaportUIResumeSameIDStartKeepsActiveParts(t *testing.T) {
	naportResumeCompare(t, ReadUIMessagesOptions{
		Message: naportResumeInterrupted(t),
		Stream:  v060c3Chunks(t, `[{"type":"start","messageId":"answer-1"},`+naportResumeSuffix[1:]),
	}, naportResumeExpected)
}
