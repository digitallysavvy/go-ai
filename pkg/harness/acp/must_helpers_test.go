package acp

// Test helpers for the canonical-encoding functions that return an error:
// the inputs in these tests are always encodable, so a failure is a test bug.

func mustCreateAgentIdentity(in agentIdentityInput) string {
	s, err := createAgentIdentity(in)
	if err != nil {
		panic(err)
	}
	return s
}

func mustCreateAuthenticationProfileIdentity(a *Authentication, c *providerAuthenticationCompatibility) authenticationProfileIdentity {
	id, err := createAuthenticationProfileIdentity(a, c)
	if err != nil {
		panic(err)
	}
	return id
}

func mustCreateTurnStartConfig(in createTurnStartConfigInput) TurnStartConfig {
	c, err := createTurnStartConfig(in)
	if err != nil {
		panic(err)
	}
	return c
}

func mustStableStringify(v any) string {
	s, err := stableStringify(v)
	if err != nil {
		panic(err)
	}
	return s
}

func mustStableStringifyCodeUnit(v any) string {
	s, err := stableStringifyCodeUnit(v)
	if err != nil {
		panic(err)
	}
	return s
}

func mustFingerprintValue(v any) string {
	s, err := fingerprintValue(v)
	if err != nil {
		panic(err)
	}
	return s
}

func mustInstructionsFingerprint(s string) string {
	f, err := instructionsFingerprint(s)
	if err != nil {
		panic(err)
	}
	return f
}
