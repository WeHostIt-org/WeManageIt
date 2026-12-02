package server

import (
	"io"
	"net/http"
)

// robotsTxt turns crawlers away from everything but public status pages:
// WeManageIt is a self-hosted administration tool, and none of its other
// pages belong in a search engine. A status page says for itself whether
// it may be listed.
const robotsTxt = "User-agent: *\nAllow: /status/\nDisallow: /\n"

// NoIndex keeps search engines away from what Core serves, on every host
// it answers (website previews included): it answers /robots.txt, and
// marks every response X-Robots-Tag: noindex, nofollow, which also covers
// pages a crawler reaches through a link without reading robots.txt.
//
// indexable names the requests left alone: public status pages, which
// carry their own noindex when their page asks for it, and status
// domains, which answer their own robots.txt. Nil leaves nothing out.
func NoIndex(next http.Handler, indexable func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if indexable != nil && indexable(r) {
			next.ServeHTTP(w, r)
			return
		}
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
