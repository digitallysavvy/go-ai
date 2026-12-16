package providerutils_test

import (
	"encoding/base64"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// TS detectMediaType({ data, topLevelType }) is fileutil.DetectMediaTypeSignature
// for bytes and fileutil.DetectMediaTypeSignatureBase64 for a base64 string; the
// TS `undefined` result is the empty media type (or a decode error for an
// invalid base64 string). TS convertUint8ArrayToBase64 is base64.StdEncoding.
// getTopLevelMediaType / isFullMediaType are fileutil.TopLevelMediaType /
// IsFullMediaType.

func tsPortDMTDetect(t *testing.T, kind string, data any, top string) string {
	t.Helper()
	switch kind {
	case "bytes":
		got, _ := fileutil.DetectMediaTypeSignature(data.([]byte), top)
		return got
	case "b64bytes":
		got, _, err := fileutil.DetectMediaTypeSignatureBase64(base64.StdEncoding.EncodeToString(data.([]byte)), top)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		return got
	default: // a base64 string given as is
		got, _, _ := fileutil.DetectMediaTypeSignatureBase64(data.(string), top)
		return got
	}
}

// TestTSPortDetectMediaTypeTable runs each TS case of detect-media-type.test.ts
// that has one input and one expected media type.
func TestTSPortDetectMediaTypeTable(t *testing.T) {
	for _, c := range []struct {
		name string
		kind string
		data any
		top  string
		want string
	}{
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > GIF > should detect GIF from bytes
		{"should detect GIF from bytes", "bytes", []byte{0x47, 0x49, 0x46, 0x38, 0x39, 0x61}, "image", "image/gif"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > GIF > should detect GIF from base64
		{"should detect GIF from base64", "b64bytes", []byte{0x47, 0x49, 0x46, 0x38, 0x37, 0x61}, "image", "image/gif"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > GIF > should not detect text that only starts with GIF
		{"should not detect text that only starts with GIF", "bytes", []byte("GIF support notes"), "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > PNG > should detect PNG from bytes
		{"should detect PNG from bytes", "bytes", []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}, "image", "image/png"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > PNG > should detect PNG from base64
		{"should detect PNG from base64", "b64", "iVBORwabc123", "image", "image/png"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > JPEG > should detect JPEG from bytes
		{"should detect JPEG from bytes", "bytes", []byte{0xff, 0xd8, 0xff, 0xff}, "image", "image/jpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > JPEG > should detect JPEG from base64
		{"should detect JPEG from base64", "b64", "/9j/abc123", "image", "image/jpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WebP > should detect WebP from bytes (positive webp image uint8)
		{"should detect WebP from bytes (positive webp image uint8)", "bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x20}, "image", "image/webp"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WebP > should detect WebP from base64 (positive webp image base64)
		{"should detect WebP from base64 (positive webp image base64)", "b64bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x20}, "image", "image/webp"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WebP > should NOT detect RIFF audio as WebP from bytes (negative riff audio uint8)
		{"should NOT detect RIFF audio as WebP from bytes (negative riff audio uint8)", "bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x41, 0x56, 0x45, 0x66, 0x6d, 0x74, 0x20}, "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WebP > should NOT detect RIFF audio as WebP from base64 (negative riff audio base64)
		{"should NOT detect RIFF audio as WebP from base64 (negative riff audio base64)", "b64bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x41, 0x56, 0x45, 0x66, 0x6d, 0x74, 0x20}, "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > BMP > should detect BMP from bytes
		{"should detect BMP from bytes", "bytes", []byte{0x42, 0x4d, 0x36, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, "image", "image/bmp"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > BMP > should detect BMP from base64
		{"should detect BMP from base64", "b64bytes", []byte{0x42, 0x4d, 0x36, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, "image", "image/bmp"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > BMP > should not detect text that only starts with BM
		{"should not detect text that only starts with BM", "bytes", []byte("BM25 ranking notes"), "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > TIFF > should detect TIFF (little endian) from bytes
		{"should detect TIFF (little endian) from bytes", "bytes", []byte{0x49, 0x49, 0x2a, 0x00, 0xff}, "image", "image/tiff"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > TIFF > should detect TIFF (little endian) from base64
		{"should detect TIFF (little endian) from base64", "b64", "SUkqAAabc123", "image", "image/tiff"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > TIFF > should detect TIFF (big endian) from bytes
		{"should detect TIFF (big endian) from bytes", "bytes", []byte{0x4d, 0x4d, 0x00, 0x2a, 0xff}, "image", "image/tiff"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > TIFF > should detect TIFF (big endian) from base64
		{"should detect TIFF (big endian) from base64", "b64", "TU0AKgabc123", "image", "image/tiff"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > AVIF > should detect AVIF with a 28-byte ftyp box from base64
		{"should detect AVIF with a 28-byte ftyp box from base64", "b64bytes", []byte{0x00, 0x00, 0x00, 0x1c, 0x66, 0x74, 0x79, 0x70, 0x61, 0x76, 0x69, 0x66}, "image", "image/avif"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > HEIC > should detect HEIC with a 28-byte ftyp box from base64
		{"should detect HEIC with a 28-byte ftyp box from base64", "b64bytes", []byte{0x00, 0x00, 0x00, 0x1c, 0x66, 0x74, 0x79, 0x70, 0x68, 0x65, 0x69, 0x63}, "image", "image/heic"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP3 > should detect MP3 from bytes
		{"should detect MP3 from bytes", "bytes", []byte{0xff, 0xfb}, "audio", "audio/mpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP3 > should detect MP3 from base64
		{"should detect MP3 from base64", "b64", "//s=", "audio", "audio/mpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP3 > should detect MP3 with ID3v2 tags from bytes
		{"should detect MP3 with ID3v2 tags from bytes", "bytes", []byte{0x49, 0x44, 0x33, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0a, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xfb, 0x00, 0x00}, "audio", "audio/mpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP3 > should detect MP3 with ID3v2 tags from base64
		{"should detect MP3 with ID3v2 tags from base64", "b64bytes", []byte{0x49, 0x44, 0x33, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0a, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xfb, 0x00, 0x00}, "audio", "audio/mpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WAV > should detect WAV from bytes
		{"should detect WAV from bytes", "bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x41, 0x56, 0x45, 0x66, 0x6d, 0x74, 0x20}, "audio", "audio/wav"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WAV > should detect WAV from base64
		{"should detect WAV from base64", "b64bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x41, 0x56, 0x45, 0x66, 0x6d, 0x74, 0x20}, "audio", "audio/wav"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WAV > should NOT detect WebP as WAV from bytes (negative webp image uint8)
		{"should NOT detect WebP as WAV from bytes (negative webp image uint8)", "bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x20}, "audio", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WAV > should NOT detect WebP as WAV from base64 (negative webp image base64)
		{"should NOT detect WebP as WAV from base64 (negative webp image base64)", "b64bytes", []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x20}, "audio", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > OGG > should detect OGG from bytes
		{"should detect OGG from bytes", "bytes", []byte{0x4f, 0x67, 0x67, 0x53}, "audio", "audio/ogg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > OGG > should detect OGG from base64
		{"should detect OGG from base64", "b64", "T2dnUw", "audio", "audio/ogg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > FLAC > should detect FLAC from bytes
		{"should detect FLAC from bytes", "bytes", []byte{0x66, 0x4c, 0x61, 0x43}, "audio", "audio/flac"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > FLAC > should detect FLAC from base64
		{"should detect FLAC from base64", "b64", "ZkxhQw", "audio", "audio/flac"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > AAC > should detect AAC from bytes
		{"should detect AAC from bytes", "bytes", []byte{0x40, 0x15, 0x00, 0x00}, "audio", "audio/aac"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > AAC > should detect AAC from base64
		{"should detect AAC from base64", "b64bytes", []byte{0x40, 0x15, 0x00, 0x00}, "audio", "audio/aac"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP4 > should detect MP4 from bytes
		{"should detect MP4 from bytes", "bytes", []byte{0x00, 0x00, 0x00, 0x1c, 0x66, 0x74, 0x79, 0x70, 0x4d, 0x34, 0x41, 0x20}, "audio", "audio/mp4"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP4 > should detect MP4 from base64
		{"should detect MP4 from base64", "b64bytes", []byte{0x00, 0x00, 0x00, 0x1c, 0x66, 0x74, 0x79, 0x70, 0x4d, 0x34, 0x41, 0x20}, "audio", "audio/mp4"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WEBM > should detect WEBM from bytes
		{"should detect WEBM from bytes", "bytes", []byte{0x1a, 0x45, 0xdf, 0xa3}, "audio", "audio/webm"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > WEBM > should detect WEBM from base64
		{"should detect WEBM from base64", "b64", "GkXfow==", "audio", "audio/webm"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for unknown image formats
		{"should return undefined for unknown image formats", "bytes", []byte{0x00, 0x01, 0x02, 0x03}, "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for unknown audio formats
		{"should return undefined for unknown audio formats", "bytes", []byte{0x00, 0x01, 0x02, 0x03}, "audio", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for empty arrays for image
		{"should return undefined for empty arrays for image", "bytes", []byte{}, "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for empty arrays for audio
		{"should return undefined for empty arrays for audio", "bytes", []byte{}, "audio", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for arrays shorter than signature length for image
		{"should return undefined for arrays shorter than signature length for image", "bytes", []byte{0x89, 0x50}, "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for arrays shorter than signature length for audio
		{"should return undefined for arrays shorter than signature length for audio", "bytes", []byte{0x4f, 0x67}, "audio", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for invalid base64 strings for image
		{"should return undefined for invalid base64 strings for image", "b64", "invalid123", "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > error cases > should return undefined for invalid base64 strings for audio
		{"should return undefined for invalid base64 strings for audio", "b64", "invalid123", "audio", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > detects image types when topLevelType is "image"
		{"detects image types when topLevelType is \"image\"", "bytes", []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}, "image", "image/png"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > detects audio types when topLevelType is "audio"
		{"detects audio types when topLevelType is \"audio\"", "bytes", []byte{0xff, 0xfb}, "audio", "audio/mpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > detects video types when topLevelType is "video"
		{"detects video types when topLevelType is \"video\"", "bytes", []byte{0x1a, 0x45, 0xdf, 0xa3}, "video", "video/webm"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > detects document types when topLevelType is "application"
		{"detects document types when topLevelType is \"application\"", "bytes", []byte{0x25, 0x50, 0x44, 0x46, 0x00}, "application", "application/pdf"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > returns undefined for the "text" top-level segment
		{"returns undefined for the \"text\" top-level segment", "bytes", []byte{0x48, 0x65, 0x6c, 0x6c, 0x6f}, "text", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > returns undefined for unknown top-level segments
		{"returns undefined for unknown top-level segments", "bytes", []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}, "not-a-real-segment", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > returns undefined when data does not match any signature in the segment table
		{"returns undefined when data does not match any signature in the segment table", "bytes", []byte{0x00, 0x01, 0x02, 0x03}, "image", ""},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > without topLevelType > detects image types
		{"detects image types", "bytes", []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}, "", "image/png"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > without topLevelType > detects audio types
		{"detects audio types", "bytes", []byte{0xff, 0xfb}, "", "audio/mpeg"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > without topLevelType > detects video types
		{"detects video types", "bytes", []byte{0x00, 0x00, 0x00, 0x18, 0x66, 0x74, 0x79, 0x70}, "", "video/mp4"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > without topLevelType > detects document types
		{"detects document types", "bytes", []byte{0x25, 0x50, 0x44, 0x46, 0x00}, "", "application/pdf"},
		// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > without topLevelType > returns undefined when data does not match any signature
		{"returns undefined when data does not match any signature", "bytes", []byte{0x00, 0x01, 0x02, 0x03}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tsPortDMTDetect(t, c.kind, c.data, c.top); got != c.want {
				t.Fatalf("detected %q, want %q", got, c.want)
			}
		})
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > AVIF > should detect AVIF with a %s ftyp box from bytes
func TestTSPortDetectMediaTypeAVIFFtypBoxSizes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		boxSize byte
	}{{"28-byte", 0x1c}, {"32-byte", 0x20}} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte{0x00, 0x00, 0x00, tc.boxSize, 0x66, 0x74, 0x79, 0x70, 0x61, 0x76, 0x69, 0x66}
			for _, top := range []string{"image", ""} {
				if got := tsPortDMTDetect(t, "bytes", data, top); got != "image/avif" {
					t.Fatalf("top %q: detected %q, want image/avif", top, got)
				}
			}
		})
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > HEIC > should detect HEIC with a %s ftyp box from bytes
func TestTSPortDetectMediaTypeHEICFtypBoxSizes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		boxSize byte
	}{{"28-byte", 0x1c}, {"32-byte", 0x20}} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte{0x00, 0x00, 0x00, tc.boxSize, 0x66, 0x74, 0x79, 0x70, 0x68, 0x65, 0x69, 0x63}
			for _, top := range []string{"image", ""} {
				if got := tsPortDMTDetect(t, "bytes", data, top); got != "image/heic" {
					t.Fatalf("top %q: detected %q, want image/heic", top, got)
				}
			}
		})
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > AAC > should detect $name from bytes and base64
func TestTSPortDetectMediaTypeAACADTSHeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header []byte
	}{
		{"MPEG-4 ADTS with CRC", []byte{0xff, 0xf0}},
		{"MPEG-4 ADTS without CRC", []byte{0xff, 0xf1}},
		{"MPEG-2 ADTS with CRC", []byte{0xff, 0xf8}},
		{"MPEG-2 ADTS without CRC", []byte{0xff, 0xf9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := append(append([]byte{}, tc.header...), 0x50, 0x40)
			for _, kind := range []string{"bytes", "b64bytes"} {
				if got := tsPortDMTDetect(t, kind, data, "audio"); got != "audio/aac" {
					t.Fatalf("%s: detected %q, want audio/aac", kind, got)
				}
			}
		})
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > AAC > should detect ID3-tagged ADTS AAC from bytes and base64
func TestTSPortDetectMediaTypeID3TaggedADTSAAC(t *testing.T) {
	data := []byte{
		0x49, 0x44, 0x33, // 'ID3'
		0x04, 0x00, // version
		0x00,                   // flags
		0x00, 0x00, 0x00, 0x00, // empty tag
		0xff, 0xf1, // MPEG-4 ADTS without CRC
		0x50, 0x40,
	}
	for _, kind := range []string{"bytes", "b64bytes"} {
		if got := tsPortDMTDetect(t, kind, data, "audio"); got != "audio/aac" {
			t.Fatalf("%s: detected %q, want audio/aac", kind, got)
		}
	}
}

// tsPortBuildID3MP3 is the TS buildID3Mp3: an ID3v2 tag with a tagBody-byte body
// and the MP3 frame sync immediately after it.
func tsPortBuildID3MP3(tagBody int) []byte {
	b := make([]byte, 10+tagBody+2)
	b[0], b[1], b[2] = 0x49, 0x44, 0x33
	b[6] = byte((tagBody >> 21) & 0x7f)
	b[7] = byte((tagBody >> 14) & 0x7f)
	b[8] = byte((tagBody >> 7) & 0x7f)
	b[9] = byte(tagBody & 0x7f)
	b[10+tagBody] = 0xff
	b[10+tagBody+1] = 0xfb
	return b
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP3 > detects an ID3-tagged MP3 whose tag is at the scan limit
func TestTSPortDetectMediaTypeID3MP3AtScanLimit(t *testing.T) {
	atLimit := tsPortBuildID3MP3(fileutil.MaxID3TagBytes)
	for _, kind := range []string{"bytes", "b64bytes"} {
		if got := tsPortDMTDetect(t, kind, atLimit, "audio"); got != "audio/mpeg" {
			t.Fatalf("%s: detected %q, want audio/mpeg", kind, got)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType signature matching > MP3 > does not detect an ID3-tagged MP3 whose tag exceeds the scan limit
func TestTSPortDetectMediaTypeID3MP3BeyondScanLimit(t *testing.T) {
	overLimit := tsPortBuildID3MP3(fileutil.MaxID3TagBytes + 1)
	for _, kind := range []string{"bytes", "b64bytes"} {
		if got := tsPortDMTDetect(t, kind, overLimit, "audio"); got != "" {
			t.Fatalf("%s: detected %q, want undefined", kind, got)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: getTopLevelMediaType > returns the top-level segment for a full media type
func TestTSPortGetTopLevelMediaTypeFullMediaType(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"image/png", "image"},
		{"audio/mpeg", "audio"},
		{"video/mp4", "video"},
		{"application/pdf", "application"},
		{"text/plain", "text"},
	} {
		if got := fileutil.TopLevelMediaType(c.in); got != c.want {
			t.Errorf("TopLevelMediaType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: getTopLevelMediaType > returns the input when it is already just a top-level segment
func TestTSPortGetTopLevelMediaTypeAlreadyTopLevel(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"image", "image"},
		{"audio", "audio"},
		{"video", "video"},
		{"application", "application"},
		{"text", "text"},
	} {
		if got := fileutil.TopLevelMediaType(c.in); got != c.want {
			t.Errorf("TopLevelMediaType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: getTopLevelMediaType > normalizes *-subtype wildcards to the top-level segment
func TestTSPortGetTopLevelMediaTypeWildcards(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"image/*", "image"},
		{"audio/*", "audio"},
		{"video/*", "video"},
		{"application/*", "application"},
		{"text/*", "text"},
	} {
		if got := fileutil.TopLevelMediaType(c.in); got != c.want {
			t.Errorf("TopLevelMediaType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: getTopLevelMediaType > handles edge cases
func TestTSPortGetTopLevelMediaTypeEdgeCases(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"/", ""},
		{"image/", "image"},
	} {
		if got := fileutil.TopLevelMediaType(c.in); got != c.want {
			t.Errorf("TopLevelMediaType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: isFullMediaType > returns true for media types with a concrete subtype
func TestTSPortIsFullMediaTypeConcreteSubtype(t *testing.T) {
	for _, in := range []string{"image/png", "audio/mpeg", "video/mp4", "application/pdf", "text/plain"} {
		if got := fileutil.IsFullMediaType(in); got != true {
			t.Errorf("IsFullMediaType(%q) = %v, want true", in, got)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: isFullMediaType > returns false for top-level-only media types
func TestTSPortIsFullMediaTypeTopLevelOnly(t *testing.T) {
	for _, in := range []string{"image", "audio", "video", "application", "text"} {
		if got := fileutil.IsFullMediaType(in); got != false {
			t.Errorf("IsFullMediaType(%q) = %v, want false", in, got)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: isFullMediaType > returns false for *-subtype wildcards
func TestTSPortIsFullMediaTypeWildcards(t *testing.T) {
	for _, in := range []string{"image/*", "audio/*", "video/*", "application/*", "text/*"} {
		if got := fileutil.IsFullMediaType(in); got != false {
			t.Errorf("IsFullMediaType(%q) = %v, want false", in, got)
		}
	}
}

// TS: packages/provider-utils/src/detect-media-type.test.ts :: isFullMediaType > returns false for edge cases
func TestTSPortIsFullMediaTypeEdgeCases(t *testing.T) {
	for _, in := range []string{"", "/", "image/"} {
		if got := fileutil.IsFullMediaType(in); got != false {
			t.Errorf("IsFullMediaType(%q) = %v, want false", in, got)
		}
	}
}
