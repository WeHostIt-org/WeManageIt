package server

import (
	"io"
	"net/http"
)

// robotsTxt turns every crawler away: WeManageIt is a self-hosted
// administration tool, and none of its pages belong in a search engine.
const robotsTxt = "User-agent: *\nDisallow: /\n"

// NoIndex keeps search engines away from everything Core serves, on every
// host it answers (status domains and website previews included): it
// answers /robots.txt with a Disallow for every crawler, and marks every
// response X-Robots-Tag: noindex, nofollow, which also covers pages a
// crawler reaches through a link without reading robots.txt.
func NoIndex(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		if r.URL.Path == "/robots.txt" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, robotsTxt)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}
