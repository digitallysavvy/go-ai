package bedrock

// SupportedURLs lists the URLs the model accepts directly, without the SDK
// downloading them first (TS AmazonBedrockChatLanguageModel.supportedUrls):
// s3:// image and video URLs only. They are sent to Converse as an s3Location
// and are never fetched by the SDK; every other URL (and s3:// for any other
// media type) still goes through the download path and its scheme checks.
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"image/*": {`^s3://`},
		"video/*": {`^s3://`},
	}
}
