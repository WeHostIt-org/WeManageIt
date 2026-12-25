// Package origin holds the addresses a build comes from: its images, its
// release feed and its plugin catalog. The source names none. Whoever
// builds WeManageIt gives theirs in one build-time setting:
//
//	-X wemanageit/internal/origin.Settings=images=registry.example.com/wemanageit,feed=https://git.example.com/api/v4/projects/1/releases/permalink/latest,plugins=https://git.example.com/catalog/v3/index.json
//
// Without it, update checks, official plugins and the agent's image wait
// until an administrator enters an address (docs/RELEASES.md).
package origin

import (
	"net/url"
	"regexp"
	"strings"
)

// Settings is set at build time: name=address pairs separated by commas.
// The names are images, feed and plugins.
var Settings = ""

var imagePath = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/-]{0,200}$`)

// Images is the registry and path this build's images are under, such as
// registry.example.com/wemanageit, or "".
func Images() string {
	if v := value("images"); imagePath.MatchString(v) {
		return strings.TrimRight(v, "/")
	}
	return ""
}

// Image is the address of one of this build's images, or "".
func Image(name, tag string) string {
	if in := Images(); in != "" {
		return in + "/" + name + ":" + tag
	}
	return ""
}

// Feed is the address of the latest-release API, or "".
func Feed() string { return https("feed") }

// Plugins is the address of the official plugin catalog's index, or "".
func Plugins() string { return https("plugins") }

func https(name string) string {
	v := value(name)
	if u, err := url.Parse(v); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.ContainsAny(v, "'\\ ") {
		return ""
	}
	return v
}

func value(name string) string {
	for _, p := range strings.Split(Settings, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && k == name {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
