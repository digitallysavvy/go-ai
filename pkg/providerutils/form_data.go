package providerutils

import (
	"mime/multipart"
	"net/textproto"
	"strconv"
	"strings"
)

// FormDataBlobType is the type of a JS Blob or File created with
// {type: mediaType}: the Blob constructor ASCII-lowercases it, and uses ""
// when it holds a character outside U+0020-U+007E (File API, "type").
func FormDataBlobType(mediaType string) string {
	for i := 0; i < len(mediaType); i++ {
		if c := mediaType[i]; c < 0x20 || c > 0x7e {
			return ""
		}
	}
	return strings.ToLower(mediaType)
}

// formDataEscaper is undici's formdataEscape for multipart parameter values.
var formDataEscaper = strings.NewReplacer("\n", "%0A", "\r", "%0D", `"`, "%22")

// formDataLinefeeds is undici's normalizeLinefeeds: every CR, LF or CRLF
// becomes CRLF.
func formDataLinefeeds(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// FormDataFilePartHeader is the part header TS fetch (undici) writes for a
// Blob or File appended to a FormData: `form-data; name="<field>"` with the
// field's line breaks normalized to CRLF and then escaped (`"` as %22, LF
// as %0A, CR as %0D, backslash kept), `; filename="<filename>"` escaped the
// same way and left out when filename is empty (a File named ""), and the
// Content-Type of the Blob type (see FormDataBlobType), or
// application/octet-stream when that is empty.
func FormDataFilePartHeader(field, filename, mediaType string) textproto.MIMEHeader {
	disposition := `form-data; name="` + formDataEscaper.Replace(formDataLinefeeds(field)) + `"`
	if filename != "" {
		disposition += `; filename="` + formDataEscaper.Replace(filename) + `"`
	}
	contentType := FormDataBlobType(mediaType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", disposition)
	header.Set("Content-Type", contentType)
	return header
}

// CreateFormDataFile creates a file part the way TS FormData.append(field,
// new Blob([...], {type: mediaType}), filename) serializes it (see
// FormDataFilePartHeader).
func CreateFormDataFile(w *multipart.Writer, field, filename, mediaType string) (interface {
	Write([]byte) (int, error)
}, error) {
	return w.CreatePart(FormDataFilePartHeader(field, filename, mediaType))
}

// WriteFormDataField writes a string field the way TS FormData.append(field,
// value) serializes it (undici): line breaks in the value and in the name
// become CRLF, and the name escapes `"`, CR and LF as %22, %0D and %0A.
func WriteFormDataField(w *multipart.Writer, field, value string) error {
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="`+formDataEscaper.Replace(formDataLinefeeds(field))+`"`)
	part, err := w.CreatePart(header)
	if err != nil {
		return err
	}
	_, err = part.Write([]byte(formDataLinefeeds(value)))
	return err
}

// WriteFormValue appends one value of TS convertToFormData(input, {useArrayBrackets}):
//
//   - nil (TS null / undefined) is skipped;
//   - a list with one element is appended as a single value under key;
//   - a longer list is appended element by element under key+"[]", or under
//     key when useArrayBrackets is false (TS option; deepinfra passes false);
//     an empty list appends nothing;
//   - any other value is appended as FormData.append writes it, String(value):
//     JS number text, "true", "null", "[object Object]", a nested list joined
//     with ",". A Go int, int64 or float32 is the number it holds.
//
// Provider options reach here JSON-normalised (numbers are float64), as the
// openai-compatible and deepinfra image edit paths build them.
func WriteFormValue(w *multipart.Writer, key string, value interface{}, useArrayBrackets bool) error {
	var list []interface{}
	switch v := value.(type) {
	case nil:
		return nil
	case []interface{}:
		list = v
	case []string:
		list = make([]interface{}, len(v))
		for i, s := range v {
			list[i] = s
		}
	default:
		return WriteFormDataField(w, key, formValueString(value))
	}
	if len(list) == 1 {
		return WriteFormDataField(w, key, formValueString(list[0]))
	}
	name := key
	if useArrayBrackets {
		name = key + "[]"
	}
	for _, e := range list {
		if err := WriteFormDataField(w, name, formValueString(e)); err != nil {
			return err
		}
	}
	return nil
}

func formValueString(value interface{}) string {
	switch v := value.(type) {
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float32:
		return JSNumberString(float64(v))
	}
	return JSString(value)
}
