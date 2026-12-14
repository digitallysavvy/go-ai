package gemini

// Port of TS dd11904557 (#25823): the five new safetySettings harm categories pass validation.

import "testing"

func TestUpstream25823SafetyHarmCategories(t *testing.T) {
	for _, c := range []string{"HARM_CATEGORY_IMAGE_HATE", "HARM_CATEGORY_IMAGE_DANGEROUS_CONTENT", "HARM_CATEGORY_IMAGE_HARASSMENT", "HARM_CATEGORY_IMAGE_SEXUALLY_EXPLICIT", "HARM_CATEGORY_JAILBREAK"} {
		t.Run(c, func(t *testing.T) {
			err := validateLanguageModelOptions("google", map[string]interface{}{
				"safetySettings": []interface{}{map[string]interface{}{"category": c, "threshold": "BLOCK_ONLY_HIGH"}},
			})
			if err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}
