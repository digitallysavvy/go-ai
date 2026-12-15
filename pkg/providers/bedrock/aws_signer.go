package bedrock

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	algorithm       = "AWS4-HMAC-SHA256"
	serviceName     = "bedrock"
	requestType     = "aws4_request"
	timeFormat      = "20060102T150405Z"
	shortTimeFormat = "20060102"
)

// AWSSigner handles AWS Signature V4 signing for Bedrock requests
type AWSSigner struct {
	accessKeyID     string
	secretAccessKey string
	sessionToken    string
	region          string
	service         string
	// now returns the signing time; nil means time.Now. Test seam (fixed-time
	// signature vectors).
	now func() time.Time
}

// NewAWSSigner creates a new AWS signer
func NewAWSSigner(accessKeyID, secretAccessKey, sessionToken, region string) *AWSSigner {
	return &AWSSigner{
		accessKeyID:     accessKeyID,
		secretAccessKey: secretAccessKey,
		sessionToken:    sessionToken,
		region:          region,
		service:         serviceName,
	}
}

// NewAWSSignerForService creates a signer whose SigV4 credential scope uses
// service instead of the default "bedrock" (TS createSigV4FetchFunction's
// `service` argument; Bedrock Mantle signs as "bedrock-mantle").
func NewAWSSignerForService(accessKeyID, secretAccessKey, sessionToken, region, service string) *AWSSigner {
	s := NewAWSSigner(accessKeyID, secretAccessKey, sessionToken, region)
	if service != "" {
		s.service = service
	}
	return s
}

// SignRequest signs an HTTP request with AWS Signature V4
func (s *AWSSigner) SignRequest(req *http.Request, payload []byte) error {
	clock := s.now
	if clock == nil {
		clock = time.Now
	}
	now := clock().UTC()

	// Set required headers
	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", now.Format(timeFormat))

	if s.sessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", s.sessionToken)
	}

	// Create canonical request
	canonicalRequest := s.buildCanonicalRequest(req, payload)

	// Create string to sign
	credentialScope := s.getCredentialScope(now)
	stringToSign := s.buildStringToSign(now, credentialScope, canonicalRequest)

	// Calculate signature
	signature := s.calculateSignature(now, stringToSign)

	// Build authorization header
	authHeader := s.buildAuthorizationHeader(now, credentialScope, req.Header, signature)
	req.Header.Set("Authorization", authHeader)

	return nil
}

func (s *AWSSigner) buildCanonicalRequest(req *http.Request, payload []byte) string {
	// Canonical URI. AWS SigV4 (every service except S3) canonicalizes the
	// path by URI-encoding the path as sent a second time: RFC 3986 unreserved
	// characters pass through, '/' stays a delimiter, everything else --
	// including the '%' of an existing escape -- is re-escaped.
	// The signature must cover the path exactly as it is sent: the Opaque
	// form when set, otherwise the escaped path (a literal ':' in a model ID
	// such as amazon.titan-embed-text-v2:0 is sent as-is, and the service
	// canonicalizes it to %3A; signing the decoded path would be rejected).
	wirePath := req.URL.Opaque
	if wirePath == "" {
		wirePath = req.URL.EscapedPath()
	}
	if wirePath == "" {
		wirePath = "/"
	}
	canonicalURI := awsDoubleEncodeURIPath(wirePath)

	// Canonical query string
	canonicalQueryString := s.buildCanonicalQueryString(req)

	// Canonical headers
	canonicalHeaders, signedHeaders := s.buildCanonicalHeaders(req)

	// Payload hash
	payloadHash := s.hashPayload(payload)

	return fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%s",
		req.Method,
		canonicalURI,
		canonicalQueryString,
		canonicalHeaders,
		signedHeaders,
		payloadHash)
}

func (s *AWSSigner) buildCanonicalQueryString(req *http.Request) string {
	if req.URL.RawQuery == "" {
		return ""
	}

	// SigV4: URI-encode every name and value (RFC 3986 unreserved characters
	// pass through, everything else, '/' included, is escaped), then sort by
	// encoded name and value.
	type pair struct{ k, v string }
	var pairs []pair
	for k, vs := range req.URL.Query() {
		for _, v := range vs {
			pairs = append(pairs, pair{awsEncodeURIComponent(k), awsEncodeURIComponent(v)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})

	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.k + "=" + p.v
	}
	return strings.Join(parts, "&")
}

// awsEncodeURIComponent percent-encodes everything but RFC 3986 unreserved
// characters (A-Za-z0-9-_.~), including '/'.
func awsEncodeURIComponent(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if isAWSURIUnreservedByte(c) {
			b.WriteByte(c)
		} else {
			_, _ = fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (s *AWSSigner) buildCanonicalHeaders(req *http.Request) (string, string) {
	headers := make(map[string]string)
	for k, v := range req.Header {
		if !isSignableHeader(v) {
			continue
		}
		lowerKey := strings.ToLower(k)
		// SigV4 canonical value: trimmed, runs of whitespace collapsed to one
		// space; repeated headers are comma-joined.
		values := make([]string, len(v))
		for i, one := range v {
			values[i] = strings.Join(strings.Fields(one), " ")
		}
		headers[lowerKey] = strings.Join(values, ",")
	}

	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonicalHeaderParts []string
	for _, k := range keys {
		canonicalHeaderParts = append(canonicalHeaderParts, fmt.Sprintf("%s:%s", k, headers[k]))
	}

	canonicalHeaders := strings.Join(canonicalHeaderParts, "\n") + "\n"
	signedHeaders := strings.Join(keys, ";")

	return canonicalHeaders, signedHeaders
}

func (s *AWSSigner) hashPayload(payload []byte) string {
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:])
}

func (s *AWSSigner) buildStringToSign(t time.Time, credentialScope, canonicalRequest string) string {
	hash := sha256.Sum256([]byte(canonicalRequest))
	hashedCanonicalRequest := hex.EncodeToString(hash[:])

	return fmt.Sprintf("%s\n%s\n%s\n%s",
		algorithm,
		t.Format(timeFormat),
		credentialScope,
		hashedCanonicalRequest)
}

func (s *AWSSigner) getCredentialScope(t time.Time) string {
	return fmt.Sprintf("%s/%s/%s/%s",
		t.Format(shortTimeFormat),
		s.region,
		s.service,
		requestType)
}

func (s *AWSSigner) calculateSignature(t time.Time, stringToSign string) string {
	kDate := s.hmac([]byte("AWS4"+s.secretAccessKey), []byte(t.Format(shortTimeFormat)))
	kRegion := s.hmac(kDate, []byte(s.region))
	kService := s.hmac(kRegion, []byte(s.service))
	kSigning := s.hmac(kService, []byte(requestType))
	signature := s.hmac(kSigning, []byte(stringToSign))

	return hex.EncodeToString(signature)
}

func (s *AWSSigner) hmac(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func (s *AWSSigner) buildAuthorizationHeader(t time.Time, credentialScope string, headers http.Header, signature string) string {
	credential := fmt.Sprintf("%s/%s", s.accessKeyID, credentialScope)

	// Get signed headers
	keys := make([]string, 0, len(headers))
	for k, v := range headers {
		if !isSignableHeader(v) {
			continue
		}
		keys = append(keys, strings.ToLower(k))
	}
	sort.Strings(keys)
	signedHeaders := strings.Join(keys, ";")

	return fmt.Sprintf("%s Credential=%s, SignedHeaders=%s, Signature=%s",
		algorithm,
		credential,
		signedHeaders,
		signature)
}

// jsEncodeURIComponent mirrors JavaScript's encodeURIComponent: every byte is
// percent-encoded except unreserved characters (letters, digits) and
// `- _ . ! ~ * ' ( )`. Used to build the Converse endpoint path segment the
// same way TS does (`/model/${encodeURIComponent(modelId)}/converse`), so
// ARN model IDs containing '/' and ':' survive as a single path segment.
func jsEncodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isJSURIUnreservedByte(c) {
			b.WriteByte(c)
		} else {
			_, _ = fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isJSURIUnreservedByte(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '-', '_', '.', '!', '~', '*', '\'', '(', ')':
		return true
	}
	return false
}

// awsDoubleEncodeURIPath re-escapes a wire path (which may already contain
// percent-encoded segments, e.g. from jsEncodeURIComponent) per AWS SigV4's
// "URI-encode twice" canonicalization rule: '/' remains a literal path
// separator, every other byte (including '%' from the first encoding pass)
// is percent-encoded unless it is an RFC 3986 unreserved character
// (A-Za-z0-9-_.~).
func awsDoubleEncodeURIPath(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '/' || isAWSURIUnreservedByte(c) {
			b.WriteByte(c)
		} else {
			_, _ = fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isAWSURIUnreservedByte(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '-', '_', '.', '~':
		return true
	}
	return false
}

// isSignableHeader reports whether a header can take part in SigV4 signing.
// Headers with non-ASCII values (for example a user-agent or metadata value
// containing a non-Latin character) are neither signed nor listed in
// SignedHeaders, but are still sent unsigned. Matches TS #22265.
func isSignableHeader(values []string) bool {
	for _, v := range values {
		if !isASCII(v) {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
