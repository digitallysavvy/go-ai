package minimax

import "testing"

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > createMiniMax > should return a chat model when called as a function
func TestTSPortCodexTailMiniMaxChatFactory(t *testing.T) {
	model, err := New(Config{}).LanguageModel("minimax-m3")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := model.(*LanguageModel); !ok {
		t.Fatalf("model = %T, want MiniMax Anthropic-compatible chat model", model)
	}
}

func TestTSPortCodexTailMiniMaxVideoFactory(t *testing.T) {
	cases := []struct{ name, base, want string }{
		// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > videoModel > should construct the same video model as video()
		{"default", "", "https://api.minimax.io"},
		// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > videoModel > should use the same custom videoBaseURL as video()
		{"custom", "https://custom-video.example.com", "https://custom-video.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New(Config{VideoBaseURL: tc.base})
			model, err := p.VideoModel("MiniMax-H3")
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := model.(*VideoModel); !ok || model.ModelID() != "MiniMax-H3" || model.Provider() != "minimax.video" || p.videoBaseURL != tc.want {
				t.Fatalf("model = %T/%s/%s, base URL = %q, want MiniMax-H3 at %q", model, model.Provider(), model.ModelID(), p.videoBaseURL, tc.want)
			}
		})
	}
}
