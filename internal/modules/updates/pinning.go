package updates

import (
	"regexp"
	"strings"
)

// Pinning is how firmly an image reference names what runs: digest
// (immutable), version (a specific release tag), floating (a tag that
// moves to new releases: latest, a major or minor version, a channel or a
// codename) or untagged (implicitly latest). Risk says why a floating or
// untagged reference is risky; Pinned is the reference pinned to the
// registry digest last seen, when known.
type Pinning struct {
	Kind   string `json:"kind"`
	Risk   string `json:"risk,omitempty"`
	Pinned string `json:"pinned,omitempty"`
}

var (
	// Channels that move with every release.
	floatingTags = map[string]bool{"latest": true, "stable": true, "lts": true, "edge": true, "main": true, "master": true, "nightly": true,
		"dev": true, "develop": true, "current": true, "rolling": true, "mainline": true, "beta": true, "alpha": true, "rc": true, "next": true, "canary": true, "release": true}
	majorTag   = regexp.MustCompile(`^v?\d+(-[A-Za-z][A-Za-z0-9.]*)*$`)
	minorTag   = regexp.MustCompile(`^v?\d+\.\d+(-[A-Za-z][A-Za-z0-9.]*)*$`)
	versionTag = regexp.MustCompile(`^v?\d+\.\d+\.\d+|^v?\d+\.\d+-\d|^\d{8}|^\d{4}\.\d{2}|^sha-[0-9a-f]{7,}|^[0-9a-f]{12,}$|\d+\.\d+\.\d+|\d{8}`)
)

// referenceTag splits an image reference into its name, tag and digest.
func referenceTag(image string) (name, tag, digest string) {
	name, digest, _ = strings.Cut(image, "@")
	slash := strings.LastIndex(name, "/")
	if colon := strings.LastIndex(name, ":"); colon > slash {
		name, tag = name[:colon], name[colon+1:]
	}
	return name, tag, digest
}

// Pin classifies an image reference; remoteDigest is the registry digest
// last seen for it.
func Pin(image, remoteDigest string) Pinning {
	name, tag, digest := referenceTag(image)
	p := Pinning{}
	if remoteDigest != "" {
		p.Pinned = name
		if tag != "" {
			p.Pinned += ":" + tag
		}
		p.Pinned += "@" + remoteDigest
	}
	switch {
	case digest != "":
		return Pinning{Kind: "digest"}
	case tag == "":
		p.Kind, p.Risk = "untagged", "No tag means latest, which moves to every new release without notice"
	case floatingTags[strings.ToLower(tag)] || strings.HasPrefix(strings.ToLower(tag), "latest-"):
		p.Kind, p.Risk = "floating", "The tag "+tag+" moves to new releases without notice"
	case majorTag.MatchString(tag):
		p.Kind, p.Risk = "floating", "The tag "+tag+" moves to every new release of that major version"
	case minorTag.MatchString(tag):
		p.Kind, p.Risk = "floating", "The tag "+tag+" moves to every new patch release"
	case versionTag.MatchString(tag):
		p.Kind = "version"
		p.Pinned = ""
	default:
		p.Kind, p.Risk = "floating", "The tag "+tag+" is not a version, so it may move"
	}
	return p
}
