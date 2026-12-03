// Package credname decides, from its words, whether a field, key or header
// name says that its value is a credential. It is the one word list the
// provider config sanitiser (provider.SerializableConfig) uses beside its
// older literal rules; telemetry.IsCredentialHeader states the same words for
// header names (token, secret, password, credential, key, auth) and the same
// count / limit exemptions.
package credname

import "strings"

// Words splits a name into lower-case words at every non-alphanumeric
// character, at a lower-to-upper case change and at the end of an acronym:
// "APIKeyID" -> api key id, "x-goog-api-key" -> x goog api key. A lone
// lower-case first letter before an upper-case run joins the run ("dSN" ->
// dsn, "oAuth" -> oauth).
func Words(name string) []string {
	var words []string
	rs := []rune(name)
	start := -1
	flush := func(end int) {
		if start >= 0 && end > start {
			words = append(words, strings.ToLower(string(rs[start:end])))
		}
		start = -1
	}
	isUpper := func(r rune) bool { return r >= 'A' && r <= 'Z' }
	isLower := func(r rune) bool { return r >= 'a' && r <= 'z' }
	isDigit := func(r rune) bool { return r >= '0' && r <= '9' }
	for i, r := range rs {
		if !isUpper(r) && !isLower(r) && !isDigit(r) {
			flush(i)
			continue
		}
		if start < 0 {
			start = i
			continue
		}
		prev := rs[i-1]
		switch {
		case isUpper(r) && isLower(prev):
			// a lone lower-case first letter before an upper-case run is part of
			// the run: dSN, oAuth
			if i-start == 1 && i+1 < len(rs) && isUpper(rs[i+1]) {
				continue
			}
			flush(i)
			start = i
		case isUpper(r) && isUpper(prev) && i+1 < len(rs) && isLower(rs[i+1]):
			flush(i) // APIKey: the K starts a new word
			start = i
		case isDigit(r) != isDigit(prev):
			flush(i)
			start = i
		}
	}
	flush(len(rs))
	return words
}

// nouns are words that, as the last word of a name, say the value is a
// credential (sessionToken, clientSecret, connectionString, dsn, pat).
var nouns = map[string]bool{
	"token": true, "secret": true, "password": true, "passwd": true, "passphrase": true, "pwd": true, "pass": true,
	"credential": true, "credentials": true, "cred": true, "creds": true, "cookie": true, "cookies": true,
	"bearer": true, "jwt": true, "signature": true, "sig": true, "auth": true, "authorization": true,
	"apikey": true, "pat": true, "psk": true, "pem": true, "dsn": true, "oauth": true, "sas": true,
	"salt": true, "pin": true, "otp": true, "session": true, "key": true,
}

// qualifiers make a name ending in the word key a credential (apiKey,
// subscriptionKey, privKey); sortKey, cacheKey and monKey are not.
var qualifiers = map[string]bool{
	"api": true, "access": true, "secret": true, "private": true, "priv": true, "subscription": true,
	"license": true, "licence": true, "signing": true, "master": true, "shared": true, "client": true,
	"account": true, "service": true, "app": true, "auth": true, "encryption": true, "session": true,
	"user": true, "function": true, "host": true, "admin": true, "root": true, "bearer": true, "ssh": true,
}

// phrases are last-word pairs that name a credential although neither word
// does alone (sessionId, connectionString, databaseUrl, webhookUrl,
// serviceAccountJson).
var phrases = map[string]bool{
	"session id": true, "connection string": true, "database url": true, "webhook url": true,
	"service json": true, "account json": true, "key json": true, "token json": true,
}

// IsCredential reports whether name says its value is a credential. A name is
// a credential when its last word is a credential noun, or its last two words
// are one of the phrases above. The word key counts only alone or after a
// qualifier. A name that is a count or a limit (maxTokens, budget_tokens,
// token_count, ratelimit) or an idempotency / cache / sort key never is.
func IsCredential(name string) bool {
	if !mayMention(name) {
		return false // the common case costs no allocation
	}
	w := Words(name)
	n := len(w)
	if n == 0 || countOrLimit(w) {
		return false
	}
	last := w[n-1]
	if n >= 2 && phrases[w[n-2]+" "+last] {
		return true
	}
	if !nouns[last] {
		return false
	}
	if last == "key" && n > 1 {
		for _, q := range w[:n-1] {
			if qualifiers[q] {
				return true
			}
		}
		return false
	}
	return true
}

func countOrLimit(w []string) bool {
	for i, x := range w {
		switch x {
		case "tokens", "ratelimit", "idempotency":
			return true
		case "rate":
			if i+1 < len(w) && w[i+1] == "limit" {
				return true
			}
		case "cache", "sort", "partition", "primary", "foreign", "hash", "shard":
			if i+1 < len(w) && w[i+1] == "key" {
				return true
			}
		case "token":
			if i+1 < len(w) {
				switch w[i+1] {
				case "count", "ttl", "limit", "remaining", "reset", "usage":
					return true
				}
			}
		}
	}
	return false
}

// mentionable are the substrings a credential name must contain somewhere
// (every noun, and the first word of every phrase).
var mentionable = func() []string {
	var out []string
	for n := range nouns {
		out = append(out, n)
	}
	return append(out, "connection", "database", "webhook", "service", "account")
}()

// mayMention reports whether name contains one of the mentionable words,
// ignoring case, without allocating.
func mayMention(name string) bool {
	for _, m := range mentionable {
		if containsFold(name, m) {
			return true
		}
	}
	return false
}

// containsFold reports whether s contains the lower-case ASCII word sub,
// ignoring the case of s.
func containsFold(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		j := 0
		for ; j < len(sub); j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != sub[j] {
				break
			}
		}
		if j == len(sub) {
			return true
		}
	}
	return false
}
