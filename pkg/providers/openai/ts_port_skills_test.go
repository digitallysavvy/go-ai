package openai

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Port of the uploadSkill cases of packages/openai/src/skills/openai-skills.test.ts.
// The response is the skill fixture's content as far as the TS assertions read it.
const tsSkillResponse = `{"id":"skill_699fc58f408c8191825d8d06ae75fd5c06de7b381a5db7f5","object":"skill","name":"test-capture-skill","description":"A test skill for fixture capture","default_version":"1","latest_version":"1","created_at":1772078479}`

func TestTSPortSkillsUploadSkill(t *testing.T) {
	testFile := base64.StdEncoding.EncodeToString([]byte(`console.log("hello")`))
	indexTS := []types.UploadSkillFile{{Path: "index.ts", Data: types.FileData{Type: types.FileDataTypeData, DataString: testFile}}}
	wantRef := types.ProviderReference{"openai": "skill_699fc58f408c8191825d8d06ae75fd5c06de7b381a5db7f5"}
	type call struct {
		auth       string
		partName   string
		partFile   string
		partBody   []byte
		partsCount int
	}
	cases := []struct {
		name  string
		opts  types.UploadSkillOptions
		check func(t *testing.T, c call, res *types.UploadSkillResult)
	}{
		// TS: packages/openai/src/skills/openai-skills.test.ts :: OpenAISkills > uploadSkill > should send files as multipart form data
		{"multipart form data", types.UploadSkillOptions{Files: indexTS}, func(t *testing.T, c call, res *types.UploadSkillResult) {
			if c.partsCount != 1 || c.partName != "files[]" || c.partFile != "index.ts" || string(c.partBody) != `console.log("hello")` {
				t.Fatalf("call = %+v", c)
			}
		}},
		// TS: packages/openai/src/skills/openai-skills.test.ts :: OpenAISkills > uploadSkill > should pass authorization headers
		{"authorization header", types.UploadSkillOptions{Files: indexTS}, func(t *testing.T, c call, res *types.UploadSkillResult) {
			if c.auth != "Bearer test-api-key" {
				t.Fatalf("authorization = %q", c.auth)
			}
		}},
		// TS: packages/openai/src/skills/openai-skills.test.ts :: OpenAISkills > uploadSkill > should map response to providerReference
		{"maps response", types.UploadSkillOptions{Files: indexTS}, func(t *testing.T, c call, res *types.UploadSkillResult) {
			if !reflect.DeepEqual(res.ProviderReference, wantRef) || res.Name != "test-capture-skill" || res.Description != "A test skill for fixture capture" || res.LatestVersion != "1" {
				t.Fatalf("result = %+v", res)
			}
			want := map[string]interface{}{"openai": map[string]interface{}{"defaultVersion": "1", "createdAt": float64(1772078479)}}
			if !reflect.DeepEqual(normalizeNumbers(res.ProviderMetadata), want) {
				t.Fatalf("providerMetadata = %#v", res.ProviderMetadata)
			}
		}},
		// TS: packages/openai/src/skills/openai-skills.test.ts :: OpenAISkills > uploadSkill > should emit unsupported warning for displayTitle
		{"displayTitle warning", types.UploadSkillOptions{Files: indexTS, DisplayTitle: "My Skill"}, func(t *testing.T, c call, res *types.UploadSkillResult) {
			if want := []types.Warning{{Type: "unsupported", Feature: "displayTitle"}}; !reflect.DeepEqual(res.Warnings, want) {
				t.Fatalf("warnings = %#v, want %#v", res.Warnings, want)
			}
		}},
		// TS: packages/openai/src/skills/openai-skills.test.ts :: OpenAISkills > uploadSkill > should return no warnings when displayTitle is not set
		{"no warnings", types.UploadSkillOptions{Files: indexTS}, func(t *testing.T, c call, res *types.UploadSkillResult) {
			if res.Warnings == nil || len(res.Warnings) != 0 {
				t.Fatalf("warnings = %#v, want an empty list", res.Warnings)
			}
		}},
		// TS: packages/openai/src/skills/openai-skills.test.ts :: OpenAISkills > uploadSkill > should handle Uint8Array file content
		{"byte content", types.UploadSkillOptions{Files: []types.UploadSkillFile{{Path: "data.bin", Data: types.FileData{Type: types.FileDataTypeData, Data: []byte{0x48, 0x65, 0x6c, 0x6c, 0x6f}}}}}, func(t *testing.T, c call, res *types.UploadSkillResult) {
			if !reflect.DeepEqual(res.ProviderReference, wantRef) {
				t.Fatalf("ProviderReference = %+v", res.ProviderReference)
			}
			if c.partFile != "data.bin" || string(c.partBody) != "Hello" {
				t.Fatalf("call = %+v", c)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c call
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c.auth = r.Header.Get("Authorization")
				mr, err := r.MultipartReader()
				if err != nil {
					t.Errorf("multipart: %v", err)
					return
				}
				for {
					part, err := mr.NextPart()
					if err != nil {
						break
					}
					c.partsCount++
					c.partName, c.partFile = part.FormName(), part.FileName()
					c.partBody, _ = io.ReadAll(part)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tsSkillResponse))
			}))
			defer srv.Close()
			res, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).Skills().UploadSkill(context.Background(), tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, c, res)
		})
	}
}
