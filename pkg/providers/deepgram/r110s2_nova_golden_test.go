package deepgram

// r110s2NovaGolden: see r110s2_nova_diff_test.go.
const r110s2NovaGolden = `{
 "alaw": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=alaw\u0026sample_rate=8000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=alaw\u0026sample_rate=8000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "batch-only options disabled": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "batch-only options warn": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.detectLanguage\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.paragraphs\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.summarize\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.topics\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.intents\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.sentiment\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.detectEntities\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.utterances\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"},{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.uttSplit\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"}],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "bearer": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Headers": {
   "Authorization": "bearer temporary-jwt",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "bearer, temporary-jwt",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "bearer",
   "temporary-jwt"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "channels": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026channels=2\u0026multichannel=false",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026channels=2\u0026multichannel=false",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "endpointing number": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026endpointing=300",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026endpointing=300",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "interim only": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026interim_results=false",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026interim_results=false",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "live endpoint options": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026language=fr\u0026redact=numbers\u0026redact=names\u0026interim_results=true\u0026endpointing=false\u0026channels=2\u0026multichannel=true\u0026vad_events=true\u0026utterance_end_ms=1000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026language=fr\u0026redact=numbers\u0026redact=names\u0026interim_results=true\u0026endpointing=false\u0026channels=2\u0026multichannel=true\u0026vad_events=true\u0026utterance_end_ms=1000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "mapped options": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026smart_format=true\u0026punctuate=false\u0026replace=x%3Ay\u0026search=hello\u0026keyterm=AI+SDK\u0026diarize=true\u0026filler_words=true",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026smart_format=true\u0026punctuate=false\u0026replace=x%3Ay\u0026search=hello\u0026keyterm=AI+SDK\u0026diarize=true\u0026filler_words=true",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "model nova-2": {
  "Path": "/v1/listen",
  "Query": "model=nova-2\u0026encoding=linear16\u0026sample_rate=16000\u0026language=es",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-2\u0026encoding=linear16\u0026sample_rate=16000\u0026language=es",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-2\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "model with special characters": {
  "Path": "/v1/listen",
  "Query": "model=future+model%26x%3D1\u0026encoding=linear16\u0026sample_rate=16000\u0026keyterm=a%26b%3Dc+d",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=future+model%26x%3D1\u0026encoding=linear16\u0026sample_rate=16000\u0026keyterm=a%26b%3Dc+d",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"future model\\u0026x=1\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "mulaw": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=mulaw\u0026sample_rate=8000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=mulaw\u0026sample_rate=8000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "no options": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "null options": {
  "Path": "",
  "Query": "",
  "Headers": null,
  "Protocols": null,
  "Body": "",
  "Parts": null,
  "Err": "invalid deepgram provider options"
 },
 "provider and call headers": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Headers": {
   "Authorization": "Token resolved-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, resolved-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0",
   "X-Provider": "provider",
   "X-Request": "request"
  },
  "Protocols": [
   "token",
   "resolved-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "raw chunks": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026language=de",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026language=de",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"raw\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":{\"channel\":{\"alternatives\":[{\"languages\":[\"en\"],\"transcript\":\"hel\",\"words\":[{\"end\":0.8,\"punctuated_word\":\"Hello!\",\"start\":0.2,\"word\":\"hello\"}]}]},\"channel_index\":[0,2],\"duration\":1.5,\"is_final\":false,\"speech_final\":false,\"start\":0,\"type\":\"Results\"},\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"raw\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":{\"channel\":{\"alternatives\":[{\"languages\":[\"en\"],\"transcript\":\"hello world\",\"words\":[{\"end\":0.8,\"punctuated_word\":\"Hello!\",\"start\":0.2,\"word\":\"hello\"}]}]},\"channel_index\":[0,2],\"duration\":1.5,\"is_final\":true,\"speech_final\":true,\"start\":0,\"type\":\"Results\"},\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"raw\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":{\"channel\":{\"alternatives\":[{\"languages\":[\"en\"],\"transcript\":\"\",\"words\":[{\"end\":0.8,\"punctuated_word\":\"Hello!\",\"start\":0.2,\"word\":\"hello\"}]}]},\"channel_index\":[1,2],\"duration\":1.5,\"is_final\":true,\"speech_final\":true,\"start\":0,\"type\":\"Results\"},\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"raw\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":{\"last_word_end\":1.5,\"type\":\"UtteranceEnd\"},\"Err\":null}",
   "{\"Type\":\"raw\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":{\"duration\":2,\"type\":\"Metadata\"},\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "redact string": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026redact=pci",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026redact=pci",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "typed-like mixed": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026language=en-US\u0026smart_format=true\u0026diarize=false\u0026interim_results=true\u0026utterance_end_ms=1000",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026language=en-US\u0026smart_format=true\u0026diarize=false\u0026interim_results=true\u0026utterance_end_ms=1000",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[{\"type\":\"unsupported\",\"feature\":\"providerOptions.deepgram.summarize\",\"details\":\"This option is not supported for Deepgram streaming transcription.\"}],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 },
 "vad and utterance end": {
  "Path": "/v1/listen",
  "Query": "model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026vad_events=true\u0026utterance_end_ms=2500",
  "Headers": {
   "Authorization": "Token test-key",
   "Connection": "Upgrade",
   "Origin": "ORIGIN",
   "Sec-Websocket-Protocol": "token, test-key",
   "Sec-Websocket-Version": "13",
   "Upgrade": "websocket",
   "User-Agent": "ai-sdk-deepgram/0.6.0"
  },
  "Protocols": [
   "token",
   "test-key"
  ],
  "Body": "ws://HOST/v1/listen?model=nova-3\u0026encoding=linear16\u0026sample_rate=16000\u0026vad_events=true\u0026utterance_end_ms=2500",
  "Parts": [
   "{\"Type\":\"stream-start\",\"Warnings\":[],\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-partial\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hel\",\"StartSecond\":0,\"EndSecond\":null,\"DurationInSeconds\":1.5,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":false}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"hello world\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":0,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"transcript-final\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":0,\"EndSecond\":1.5,\"DurationInSeconds\":null,\"ChannelIndex\":1,\"ProviderMetadata\":{\"deepgram\":{\"speechFinal\":true}},\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"response-metadata\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":null,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"nova-3\",\"Headers\":null,\"Body\":{\"duration\":2,\"type\":\"Metadata\"},\"FinishText\":\"\",\"Segments\":null,\"Language\":\"\",\"Usage\":null,\"RawValue\":null,\"Err\":null}",
   "{\"Type\":\"finish\",\"Warnings\":null,\"ID\":\"\",\"Delta\":\"\",\"Text\":\"\",\"StartSecond\":null,\"EndSecond\":null,\"DurationInSeconds\":2,\"ChannelIndex\":null,\"ProviderMetadata\":null,\"Timestamp\":\"0001-01-01T00:00:00Z\",\"ModelID\":\"\",\"Headers\":null,\"Body\":null,\"FinishText\":\"hello world\",\"Segments\":[{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8},{\"Text\":\"Hello!\",\"StartSecond\":0.2,\"EndSecond\":0.8}],\"Language\":\"en\",\"Usage\":{\"seconds\":2},\"RawValue\":null,\"Err\":null}"
  ],
  "Err": ""
 }
}`
