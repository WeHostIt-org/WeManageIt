package websites

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
)

// The preview bridge lets the editor follow a preview: scroll it in step
// with another, outline changed regions and compare what pages show. Core
// serves it on each preview host and adds it to the preview's HTML pages;
// it posts only to the WeManageIt address that started the preview.

//go:embed bridge.js
var bridgeSource string

// BridgePath is where a preview host serves the bridge; it never reaches
// the site.
const BridgePath = "/.well-known/wemanageit-preview/bridge.js"

// bridgeScript is the bridge for a preview started at origin.
func bridgeScript(origin string) []byte {
	target, _ := json.Marshal(origin)
	return []byte(strings.Replace(bridgeSource, "__WMI_PARENT__", string(target), 1))
}

// bridgeTag is added to each HTML page of a preview.
const bridgeTag = `<script src="` + BridgePath + `" data-wmi-bridge></script>`

// maxInjected bounds the pages the bridge is added to; larger pages are
// passed on unchanged.
const maxInjected = 8 << 20

// injectable reports whether a preview answer is an HTML page the bridge
// can be added to: complete, uncompressed HTML.
func injectable(res *http.Response) bool {
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	enc := res.Header.Get("Content-Encoding")
	return res.StatusCode == 200 && (mt == "text/html" || mt == "application/xhtml+xml") && (enc == "" || strings.EqualFold(enc, "identity"))
}

// inject adds the bridge after the page's <head> tag, or at its start when
// it has none.
func inject(page []byte) []byte {
	// Lower-cased byte for byte (ASCII only), so offsets match the page.
	lower := make([]byte, len(page))
	for i, c := range page {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		lower[i] = c
	}
	at := afterTag(lower, "head")
	if at < 0 {
		at = max(afterTag(lower, "html"), 0)
	}
	out := make([]byte, 0, len(page)+len(bridgeTag))
	out = append(out, page[:at]...)
	out = append(out, bridgeTag...)
	return append(out, page[at:]...)
}

// afterTag is the offset just after the first <name> or <name ...> start
// tag in a lower-cased page, or -1; <header> is not <head>.
func afterTag(lower []byte, name string) int {
	open := []byte("<" + name)
	for from := 0; ; {
		i := bytes.Index(lower[from:], open)
		if i < 0 {
			return -1
		}
		i += from
		next := i + len(open)
		if next < len(lower) && strings.IndexByte(">\t\n\f\r /", lower[next]) >= 0 {
			if j := bytes.IndexByte(lower[next:], '>'); j >= 0 {
				return next + j + 1
			}
			return -1
		}
		from = next
	}
}
