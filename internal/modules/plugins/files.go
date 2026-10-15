package plugins

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Files (API 4): a handler returns {file: {name, type, bytes | base64 |
// text}} and the browser downloads it, such as an invoice PDF or a ticket
// attachment. Core checks the file before it leaves: its size, a name
// without paths, and a type browsers will not render in WeManageIt's
// origin.

// File is a file a handler returned, as Core passes it to the browser.
type File struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Base64 string `json:"base64"`
	Size   int    `json:"size"`
}

// maxFile bounds a returned file; with base64 it stays within a result's
// 8 MiB.
const maxFile = 5 << 20

var mimePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,63}/[a-z0-9][a-z0-9!#$&^_.+-]{0,126}$`)

// activeTypes are types a browser could run as a page; files of these
// types are sent as plain bytes.
var activeTypes = map[string]bool{"text/html": true, "application/xhtml+xml": true, "image/svg+xml": true, "text/xml": true, "application/xml": true,
	"text/javascript": true, "application/javascript": true, "application/ecmascript": true, "text/ecmascript": true, "multipart/x-mixed-replace": true}

// normalizeFile checks the file in a handler's result, if any, and
// returns the result with the file as Core sends it.
func normalizeFile(raw json.RawMessage) (json.RawMessage, *File, error) {
	var out map[string]json.RawMessage
	if json.Unmarshal(raw, &out) != nil || out["file"] == nil || string(out["file"]) == "null" {
		return raw, nil, nil
	}
	var in struct {
		Name   string          `json:"name"`
		Type   string          `json:"type"`
		Base64 *string         `json:"base64"`
		Text   *string         `json:"text"`
		Bytes  json.RawMessage `json:"bytes"`
	}
	if err := json.Unmarshal(out["file"], &in); err != nil {
		return nil, nil, errors.New("The handler's file must be {name, type, base64 or text}")
	}
	var content []byte
	switch {
	case in.Bytes != nil:
		return nil, nil, errors.New("The handler's file bytes must be a Uint8Array")
	case in.Base64 != nil && in.Text == nil:
		b, err := base64.StdEncoding.DecodeString(*in.Base64)
		if err != nil {
			return nil, nil, errors.New("The handler's file is not valid base64")
		}
		content = b
	case in.Text != nil && in.Base64 == nil:
		content = []byte(*in.Text)
	default:
		return nil, nil, errors.New("The handler's file needs one of bytes, base64 or text")
	}
	if len(content) > maxFile {
		return nil, nil, fmt.Errorf("The handler's file is larger than %d MiB", maxFile>>20)
	}
	f := &File{Name: fileName(in.Name), Type: fileType(in.Type), Base64: base64.StdEncoding.EncodeToString(content), Size: len(content)}
	out["file"], _ = json.Marshal(f)
	b, err := json.Marshal(out)
	return b, f, err
}

// fileName keeps the last part of a name, without control characters or
// quotes, up to 120 characters.
func fileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' || r == '/' || r == ':' || r == '*' || r == '?' || r == '<' || r == '>' || r == '|' {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(strings.TrimSpace(name), ".")
	for utf8.RuneCountInString(name) > 120 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	if name == "" {
		return "download"
	}
	return name
}

func fileType(t string) string {
	t = strings.ToLower(strings.TrimSpace(strings.Split(t, ";")[0]))
	if !mimePattern.MatchString(t) || activeTypes[t] {
		return "application/octet-stream"
	}
	return t
}
