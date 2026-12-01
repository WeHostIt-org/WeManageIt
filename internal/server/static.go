package server

import (
	"net/http"
	"regexp"

	"github.com/klauspost/compress/gzhttp"
)

// The web app's files are compressed and cached by what they are.
//
// Compression (gzip, or zstd for browsers that ask for it) applies to the
// web app's own files only, never to API responses: those can reflect
// secrets next to text an attacker chooses, which compression would leak
// through response sizes (BREACH). Files that are already compressed
// (images, fonts, archives) are sent as they are, and so are range
// requests, whose byte offsets refer to the file itself.
//
// Caching: Vite's build names its files under /assets/ after a hash of
// their contents, so a changed file has a new name; those are kept for a
// year without asking again. Everything else (index.html, the service
// worker, the manifest, icons and fonts) is asked about each time, so a new
// release reaches browsers at once.

// hashedAsset matches Vite's hashed build files, such as
// /assets/index-B3x_9fQa.js: a name, a dash, a hash of at least eight
// letters, digits, dashes and underscores, and an extension.
var hashedAsset = regexp.MustCompile(`^/assets/[^/]+-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$`)

const (
	immutableCache = "public, max-age=31536000, immutable"
	revalidate     = "no-cache"
)

// staticCacheControl is the Cache-Control of the web app's file at path
// (a cleaned URL path).
func staticCacheControl(path string) string {
	if hashedAsset.MatchString(path) {
		return immutableCache
	}
	return revalidate
}

// compressibleTypes are the web app's text types worth compressing.
var compressibleTypes = []string{
	"text/html", "text/css", "text/javascript", "text/plain", "text/xml",
	"application/javascript", "application/json", "application/manifest+json", "application/xml",
	"image/svg+xml", "application/wasm", "font/ttf", "font/otf", "application/vnd.ms-fontobject",
}

var gzipStatic = func() func(http.Handler) http.HandlerFunc {
	wrap, err := gzhttp.NewWrapper(gzhttp.ContentTypes(compressibleTypes), gzhttp.MinSize(1024))
	if err != nil {
		panic(err)
	}
	return wrap
}()

// compressStatic compresses next's responses for clients that accept it,
// except range requests and protocol upgrades. Responses say they vary by
// Accept-Encoding either way.
func compressStatic(next http.Handler) http.Handler {
	compressed := gzipStatic(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" || r.Header.Get("Upgrade") != "" {
			w.Header().Add("Vary", "Accept-Encoding")
			next.ServeHTTP(w, r)
			return
		}
		compressed(w, r)
	})
}
