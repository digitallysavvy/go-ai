package tsrec

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "provider-utils", TestFile: "src/transcription-stream-envelope.test.ts", Spec: PureSpec{
		NeedsHook: map[string]string{
			"parseTranscriptionStreamPart": "Go parses the server frames in pkg/providers/gateway.parseGatewayTranscriptionStreamPart (unexported, providers area); no exported entry point",
		},
		NoGo: map[string]string{
			"serializeTranscriptionStreamPart":    "Go has no server-side transcription stream part serializer (searched pkg/ for the frame types; only the gateway client parses them)",
			"parseTranscriptionStreamClientFrame": "Go has no server-side transcription client-frame parser (the gateway client only builds the start and audio-done frames)",
		},
	}})
}
