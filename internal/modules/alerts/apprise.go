package alerts

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Apprise API (https://github.com/caronc/apprise-api) takes one POST: to
// /notify/<key> it sends through the configuration saved under that key,
// to the URLs with a tag when one is given; to /notify it sends to the
// Apprise URLs in the request. Credentials go in the address
// (http://user:password@host/notify/<key>) and Apprise URLs carry their
// own, so both are secrets.

var (
	// appriseTag is Apprise's tag expression: commas mean OR, spaces AND.
	appriseTag = regexp.MustCompile(`^[A-Za-z0-9_.:-]+([ ,]+[A-Za-z0-9_.:-]+)*$`)
	appriseURL = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]{1,31}://\S+$`)
	// schemeURL finds any URL in text, Apprise's schemes as well as http.
	schemeURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]{1,31}://\S+`)
)

// appriseStateless reports whether an Apprise API address is /notify
// without a configuration key.
func appriseStateless(address string) bool {
	u, err := url.Parse(address)
	return err == nil && path.Base(strings.TrimRight(u.Path, "/")) == "notify"
}

// AppriseTargets splits a list of Apprise URLs separated by commas, spaces
// or lines.
func AppriseTargets(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' })
}

// checkApprise validates an Apprise destination's targets and tag.
func checkApprise(d Destination) error {
	targets := AppriseTargets(d.Targets)
	if len(targets) > 50 {
		return errors.New("Enter at most 50 Apprise URLs")
	}
	for _, t := range targets {
		if !appriseURL.MatchString(t) {
			// Never echo the value: Apprise URLs carry credentials.
			return errors.New("Apprise URLs look like matrix://…, signal://… or msteams://…, separated by commas or lines")
		}
	}
	tag := strings.TrimSpace(d.Tag)
	if tag != "" && (len(tag) > 200 || !appriseTag.MatchString(tag)) {
		return errors.New("A tag is letters, digits, dots, dashes and underscores; separate tags with commas (any) or spaces (all)")
	}
	if appriseStateless(d.URL) {
		if len(targets) == 0 {
			return errors.New("The /notify address needs Apprise URLs; use /notify/<key> to send through a saved configuration")
		}
		if tag != "" {
			return errors.New("A tag picks URLs from a saved configuration; use a /notify/<key> address with it")
		}
	}
	return nil
}

// appriseType maps a notification to Apprise's message type: the alert's
// level while it is open, success when it resolves, info for tests and
// acknowledgements.
func appriseType(n Notification) string {
	switch n.Event {
	case "resolve":
		return "success"
	case "test", "acknowledge":
		return "info"
	}
	if t, ok := map[string]string{"info": "info", "warning": "warning", "critical": "failure"}[n.Alert.Level]; ok {
		return t
	}
	return "info"
}

// apprisePayload is the request body for an Apprise API: title, body
// (whose last lines are the notification's links, such as the alert or
// incident to open), type, and the Apprise URLs or tag.
func apprisePayload(n Notification, d Destination) map[string]any {
	payload := map[string]any{"title": n.title(), "body": n.body(), "type": appriseType(n), "format": "text"}
	if targets := AppriseTargets(d.Targets); len(targets) > 0 {
		payload["urls"] = strings.Join(targets, ",")
	}
	if tag := strings.TrimSpace(d.Tag); tag != "" {
		payload["tag"] = tag
	}
	return payload
}

// RedactURLs replaces every URL in text, of any scheme, so an error that
// echoes an address or an Apprise URL does not keep its credentials.
func RedactURLs(s string) string {
	return schemeURL.ReplaceAllString(s, "[url]")
}
