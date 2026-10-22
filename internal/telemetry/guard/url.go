package guard

import (
	"net/url"
	"regexp"
)

type parsedURL struct {
	scheme, host, hostname string
	user                   bool
}

func parseURL(raw string) (parsedURL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return parsedURL{}, err
	}
	return parsedURL{scheme: u.Scheme, host: u.Host, hostname: u.Hostname(), user: u.User != nil}, nil
}

var (
	userinfo    = regexp.MustCompile(`(https?)://[^/@\s]+@`)
	secretQuery = regexp.MustCompile(`(?i)([?&](?:token|key|apikey|api_key|password|secret|sig|signature|access_token|auth))=[^&\s"]+`)
)
