package anthropic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/anthropic/src/skills/anthropic-skills.test.ts over the
// recorded TS fixtures in testdata/ts/skills (the same files the TS tests
// read), reusing skillsServer, skillFixture and skillFile. Go idiom: the
// TS file data is base64 of console.log("hello"); the multipart "files[]"
// File check is the uploaded file part's name.

func tsSkillsUpload(t *testing.T, opts types.UploadSkillOptions) (*types.UploadSkillResult, []skillCall) {
	t.Helper()
	var calls []skillCall
	srv := skillsServer(t, skillFixture(t, "anthropic-skill-create"), skillFixture(t, "anthropic-skill-version-create"), &calls)
	defer srv.Close()
	t.Setenv("ANTHROPIC_API_KEY", "")
	skills := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).Skills()
	opts.Files = []types.UploadSkillFile{skillFile()}
	res, err := skills.UploadSkill(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res, calls
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should send files as multipart form data
func TestTSPortSkillsSendsFilesAsMultipart(t *testing.T) {
	_, calls := tsSkillsUpload(t, types.UploadSkillOptions{})
	if len(calls) == 0 || calls[0].method != "POST" || len(calls[0].fileNames) != 1 || calls[0].fileNames[0] != "index.ts" {
		t.Fatalf("first call = %+v, want a POST with one files[] part named index.ts", calls)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should include anthropic-beta header
func TestTSPortSkillsIncludesBetaHeader(t *testing.T) {
	_, calls := tsSkillsUpload(t, types.UploadSkillOptions{})
	if calls[0].beta != "skills-2025-10-02" || calls[0].apiKey != "test-api-key" {
		t.Fatalf("headers = beta %q, x-api-key %q", calls[0].beta, calls[0].apiKey)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > resolves auth separately for upload and metadata without changing beta header precedence
func TestTSPortSkillsResolvesAuthSeparately(t *testing.T) {
	var srvCalls []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvCalls = append(srvCalls, r.Header.Clone())
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = w.Write(skillFixture(t, "anthropic-skill-create"))
		} else {
			_, _ = w.Write(skillFixture(t, "anthropic-skill-version-create"))
		}
	}))
	defer srv.Close()
	tokens := []string{"upload-token", "metadata-token"}
	n := 0
	skills := New(Config{BaseURL: srv.URL, Headers: map[string]string{"anthropic-beta": "provider-beta"},
		AuthTokenFunc: func(context.Context) (string, error) { n++; return tokens[n-1], nil }}).Skills()
	if _, err := skills.UploadSkill(context.Background(), types.UploadSkillOptions{Files: []types.UploadSkillFile{skillFile()}}); err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(srvCalls) != 2 {
		t.Fatalf("supplier calls = %d, requests = %d, want 2 and 2", n, len(srvCalls))
	}
	var auth []string
	for _, h := range srvCalls {
		auth = append(auth, h.Get("Authorization"))
		if h.Get("x-api-key") != "" {
			t.Errorf("x-api-key = %q, want none", h.Get("x-api-key"))
		}
		if h.Get("anthropic-beta") != "skills-2025-10-02" {
			t.Errorf("anthropic-beta = %q, want skills-2025-10-02 only", h.Get("anthropic-beta"))
		}
	}
	if !reflect.DeepEqual(auth, []string{"Bearer upload-token", "Bearer metadata-token"}) {
		t.Errorf("authorization = %v", auth)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should map response to providerReference
func TestTSPortSkillsMapsResponseToProviderReference(t *testing.T) {
	res, _ := tsSkillsUpload(t, types.UploadSkillOptions{})
	if !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "skill_01Xud7kLMsjLfc7Aa6RvigZf"}) {
		t.Errorf("providerReference = %v", res.ProviderReference)
	}
	if res.DisplayTitle != "Test Capture Skill" || res.Name != "test-capture-skill" ||
		res.Description != "An updated test skill for fixture capture" || res.LatestVersion != "1772078378207930" {
		t.Errorf("result = %+v", res)
	}
	want := map[string]interface{}{"anthropic": map[string]interface{}{
		"source": "custom", "createdAt": "2026-02-26T03:59:39.314772Z", "updatedAt": "2026-02-26T03:59:39.314772Z",
	}}
	if !reflect.DeepEqual(res.ProviderMetadata, want) {
		t.Errorf("providerMetadata = %#v, want %#v", res.ProviderMetadata, want)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should send display_title in form data when displayTitle is provided
func TestTSPortSkillsSendsDisplayTitle(t *testing.T) {
	_, calls := tsSkillsUpload(t, types.UploadSkillOptions{DisplayTitle: "My Custom Title"})
	if got := calls[0].form["display_title"]; len(got) != 1 || got[0] != "My Custom Title" {
		t.Fatalf("display_title = %v", got)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should not send display_title when displayTitle is not provided
func TestTSPortSkillsOmitsDisplayTitle(t *testing.T) {
	_, calls := tsSkillsUpload(t, types.UploadSkillOptions{})
	if got, has := calls[0].form["display_title"]; has {
		t.Fatalf("display_title = %v, want absent", got)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should return no warnings
func TestTSPortSkillsReturnsNoWarnings(t *testing.T) {
	res, _ := tsSkillsUpload(t, types.UploadSkillOptions{})
	// TS snapshot is the empty array [], not undefined: Go non-nil empty slice.
	if res.Warnings == nil || len(res.Warnings) != 0 {
		t.Fatalf("warnings = %#v, want an empty non-nil slice", res.Warnings)
	}
}

// TS: packages/anthropic/src/skills/anthropic-skills.test.ts :: AnthropicSkills > uploadSkill > should preserve skill $skillId and version $version as URL path segments
func TestTSPortSkillsPreservesPathSegments(t *testing.T) {
	cases := []struct{ skillID, version, wantSkill, wantVersion string }{
		{"skill/../../admin", "v1/../../admin", "skill%2F..%2F..%2Fadmin", "v1%2F..%2F..%2Fadmin"},
		{".", "version-1", "%252E", "version-1"},
		{"..", "version-1", "%252E%252E", "version-1"},
		{"skill-1", ".", "skill-1", "%252E"},
		{"skill-1", "..", "skill-1", "%252E%252E"},
	}
	for _, tc := range cases {
		t.Run(tc.skillID+" "+tc.version, func(t *testing.T) {
			var uris []string
			create := `{"id":"` + tc.skillID + `","latest_version":"` + tc.version + `","source":"custom","created_at":"2026-08-24T00:00:00Z","updated_at":"2026-08-24T00:00:00Z"}`
			version := `{"type":"skill_version","skill_id":"` + tc.skillID + `","name":"test-skill","description":"test skill"}`
			f := &tsFilesFake{respond: func(r *http.Request) (int, http.Header, []byte) {
				uris = append(uris, r.URL.EscapedPath())
				body := version
				if len(uris) == 1 {
					body = create
				}
				return 200, http.Header{"Content-Type": {"application/json"}}, []byte(body)
			}}
			t.Setenv("ANTHROPIC_API_KEY", "")
			skills := New(Config{APIKey: "test-api-key", BaseURL: tsFilesBase, HTTPClient: &http.Client{Transport: f}}).Skills()
			if _, err := skills.UploadSkill(context.Background(), types.UploadSkillOptions{Files: []types.UploadSkillFile{skillFile()}}); err != nil {
				t.Fatal(err)
			}
			want := "/v1/skills/" + tc.wantSkill + "/versions/" + tc.wantVersion
			if len(uris) != 2 || !strings.HasSuffix(uris[1], want) {
				t.Fatalf("second request path = %v, want %s", uris, want)
			}
		})
	}
}
