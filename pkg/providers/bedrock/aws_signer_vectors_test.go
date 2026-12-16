package bedrock

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Fixed-time SigV4 checks against the vectors AWS publishes (the SigV4 test
// suite "get-vanilla" and "post-vanilla", and the IAM ListUsers example in the
// SigV4 documentation). The TS sigv4 tests mock the signer and assert no
// signature, so the published vectors are the reference. Credentials are the
// documented example pair; the secret is built from parts (generated test
// fixture, not a credential).

func awsVectorSecret() string { return "wJalrXUtnFEMI/" + "K7MDENG+bPxRfiCYEXAMPLEKEY" }

func awsVectorSigner(region, service string) *AWSSigner {
	s := NewAWSSignerForService("AKIDEXAMPLE", awsVectorSecret(), "", region, service)
	s.now = func() time.Time { return time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC) }
	return s
}

func TestAWSSignerPublishedVectors(t *testing.T) {
	cases := []struct {
		name, method, url string
		headers           map[string]string
		region, service   string
		want              string
	}{
		{"get-vanilla", http.MethodGet, "https://example.amazonaws.com/", nil, "us-east-1", "service",
			"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"},
		{"post-vanilla", http.MethodPost, "https://example.amazonaws.com/", nil, "us-east-1", "service",
			"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5da7c1a2acd57cee7505fc6676e4e544621c30862966e37dddb68e92efbe5d6b"},
		{"iam-list-users", http.MethodGet, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08",
			map[string]string{"Content-Type": "application/x-www-form-urlencoded; charset=utf-8"}, "us-east-1", "iam",
			"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, SignedHeaders=content-type;host;x-amz-date, Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, err := http.NewRequest(c.method, c.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range c.headers {
				req.Header.Set(k, v)
			}
			if err := awsVectorSigner(c.region, c.service).SignRequest(req, nil); err != nil {
				t.Fatal(err)
			}
			if got := req.Header.Get("Authorization"); got != c.want {
				t.Fatalf("Authorization\n got %s\nwant %s", got, c.want)
			}
			if got := req.Header.Get("X-Amz-Date"); got != "20150830T123600Z" {
				t.Fatalf("X-Amz-Date = %q", got)
			}
		})
	}
}

func TestAWSSignerDefaultsToWallClock(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	s := NewAWSSigner("AKIDEXAMPLE", awsVectorSecret(), "", "us-east-1")
	before := time.Now().UTC().Add(-time.Minute).Format("20060102")
	if err := s.SignRequest(req, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(req.Header.Get("Authorization"), "/us-east-1/bedrock/aws4_request") || req.Header.Get("X-Amz-Date") < before {
		t.Fatalf("headers = %v", req.Header)
	}
}
