package migrate

import (
	"fmt"
	"net/http"
)

// redirected explains a redirect from a source's API. Redirects are not
// followed, so API keys never go elsewhere and requests keep their method.
func redirected(source string, res *http.Response) error {
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return nil
	}
	from := res.Request.URL
	to, err := from.Parse(res.Header.Get("Location"))
	if res.Header.Get("Location") == "" || err != nil {
		return fmt.Errorf("%s answered with a redirect (%d) without a destination; check the address", source, res.StatusCode)
	}
	shown := to.Scheme + "://" + to.Host + to.Path
	switch {
	case to.Host != from.Host:
		return fmt.Errorf("%s's address redirects to %s, probably the sign-in page of a proxy in front of it (such as Cloudflare Access, Pangolin or Authentik). Let API requests to %s bypass the sign-in, or use an address that reaches %s directly", source, to.Host, from.Host, source)
	case from.Scheme == "http" && to.Scheme == "https":
		return fmt.Errorf("%s redirects to HTTPS; use https://%s as the address", source, from.Host)
	case to.Path != from.Path:
		return fmt.Errorf("%s redirects %s to %s, probably a sign-in page or a different base path; check the address and any sign-in in front of %s", source, from.Path, shown, source)
	}
	return fmt.Errorf("%s answered with a redirect (%d) to %s; check the address", source, res.StatusCode, shown)
}
