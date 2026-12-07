package providerutils

import "testing"

// The capture decodes raw bytes like a streaming TextDecoder: every invalid or
// truncated sequence is one U+FFFD (WHATWG utf-8 decoder), so the retained text
// is valid UTF-8 and Length is the decoded JS string length (TS
// createTextOutputCapture receives decoded strings).
func TestR100toolsbTextOutputCaptureDecodesInvalidUTF8LikeATextDecoder(t *testing.T) {
	const fffd = "�"
	for name, tc := range map[string]struct {
		writes []string
		text   string
		length int64
	}{
		"lone continuation byte":        {[]string{"\x80"}, fffd, 1},
		"stray continuation after char": {[]string{"é\xa9"}, "é" + fffd, 2},
		"cut four-byte lead then ascii": {[]string{"\xf0a"}, fffd + "a", 2},
		"cut three-byte then ascii":     {[]string{"\xe2\x82", "a"}, fffd + "a", 2},
		"truncated at end of stream":    {[]string{"ab\xe2\x82"}, "ab" + fffd, 3},
		"encoded surrogate":             {[]string{"\xed\xa0\x80"}, fffd + fffd + fffd, 3},
		"overlong two-byte":             {[]string{"\xc0\x80"}, fffd + fffd, 2},
		"above U+10FFFF":                {[]string{"\xf4\x90\x80\x80"}, fffd + fffd + fffd + fffd, 4},
		"never valid lead byte":         {[]string{"\xff\xfe"}, fffd + fffd, 2},
		"emoji split across writes":     {[]string{"\xf0\x9f", "\x98", "\x80!"}, "😀!", 3},
		"valid three-byte split":        {[]string{"\xe2", "\x82\xac"}, "€", 1},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := NewTextOutputCapture(100)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.writes {
				_, _ = c.Write([]byte(w))
			}
			if c.Text() != tc.text || c.Length() != tc.length {
				t.Fatalf("text=%q length=%d, want text=%q length=%d", c.Text(), c.Length(), tc.text, tc.length)
			}
		})
	}
}

// A pending sequence does not change what a later write completes.
func TestR100toolsbTextOutputCaptureReadingDoesNotDisturbThePendingSequence(t *testing.T) {
	c, _ := NewTextOutputCapture(10)
	_, _ = c.Write([]byte("\xf0\x9f"))
	if c.Text() != "�" || c.Length() != 1 {
		t.Fatalf("pending: text=%q length=%d", c.Text(), c.Length())
	}
	_, _ = c.Write([]byte("\x98\x80"))
	if c.Text() != "😀" || c.Length() != 2 {
		t.Fatalf("completed: text=%q length=%d", c.Text(), c.Length())
	}
}

// The retained text honors the code unit limit with replacement characters.
func TestR100toolsbTextOutputCaptureLimitCountsReplacementCharacters(t *testing.T) {
	c, _ := NewTextOutputCapture(3)
	_, _ = c.Write([]byte("\x80\x80\x80\x80\x80"))
	if c.Text() != "���" || c.Length() != 5 {
		t.Fatalf("text=%q length=%d", c.Text(), c.Length())
	}
}
