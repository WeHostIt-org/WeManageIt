package versions

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/releasekey"
)

// Core's own release. install.sh checks the agent it downloads against the
// signed manifest of the release Core runs, with the release key the script
// carries (docs/security/18-agent-trust.md, I-8). Core keeps that manifest
// in own_manifest once it has seen it: the release check stores only the
// newest release's, which is another one as soon as a newer release is out.
const ownSchema = `ALTER TABLE version_settings ADD COLUMN IF NOT EXISTS own_manifest text NOT NULL DEFAULT '';
ALTER TABLE version_settings ADD COLUMN IF NOT EXISTS own_manifest_signature text NOT NULL DEFAULT '';`

// ownRetry is how long Core waits before asking the release feed for its
// own release again after a failed attempt: the download path that asks is
// public, so it must not turn every request into a request to the feed.
var ownRetry = 10 * time.Minute

// ErrNoOwnRelease is returned by OwnRelease for development builds and when
// Core has no signed manifest for its version.
var ErrNoOwnRelease = errors.New("This Core has no signed release manifest for its version")

// OwnRelease returns the signed manifest of the release Core runs, as the
// release job wrote it (JSON), and its signature (base64, as cosign
// sign-blob writes it). The manifest must verify with Core's release key and
// name Core's version. Core looks in the newest release it checked, then in
// the one it kept, then asks the release feed for its own release by tag (at
// most once every ten minutes after a failure) and keeps it.
func (m *Module) OwnRelease(ctx context.Context) (manifest []byte, signature string, err error) {
	if _, ok := releasekey.Parse3(m.Current); !ok {
		return nil, "", errors.New("This Core is a development build (" + m.Current + "), so it has no signed release")
	}
	key, err := releaseKey()
	if err != nil {
		return nil, "", err
	}
	var latest, latestSig, own, ownSig, feed, sealed string
	if err = m.DB.QueryRow(ctx, `SELECT manifest,manifest_signature,own_manifest,own_manifest_signature,feed,feed_token FROM version_settings`).
		Scan(&latest, &latestSig, &own, &ownSig, &feed, &sealed); err != nil {
		return nil, "", err
	}
	mine := func(manifest, signature string) bool {
		man, err := verifyManifest(key, manifest, signature)
		c, ok := Compare(man.Version, m.Current)
		return err == nil && ok && c == 0
	}
	decode := func(manifest, signature string) ([]byte, string, error) {
		raw, err := base64.StdEncoding.DecodeString(manifest)
		return raw, signature, err
	}
	switch {
	case mine(own, ownSig):
		return decode(own, ownSig)
	case mine(latest, latestSig):
		if _, err = m.DB.Exec(ctx, `UPDATE version_settings SET own_manifest=$1,own_manifest_signature=$2`, latest, latestSig); err != nil {
			return nil, "", err
		}
		return decode(latest, latestSig)
	}

	m.ownMu.Lock()
	if !m.ownTried.IsZero() && m.now().Sub(m.ownTried) < ownRetry {
		m.ownMu.Unlock()
		return nil, "", ErrNoOwnRelease
	}
	m.ownTried = m.now()
	m.ownMu.Unlock()
	target := tagFeed(feed, "v"+strings.TrimPrefix(m.Current, "v"))
	if target == "" {
		return nil, "", errors.New("The release feed cannot be asked for one release, so Core has no signed manifest for " + m.Current + "; check for releases while Core runs the newest one")
	}
	token, err := m.feedToken(sealed)
	if err != nil {
		return nil, "", err
	}
	release, err := m.fetch(ctx, target, token)
	if err != nil {
		return nil, "", err
	}
	if !mine(release.manifest, release.signature) {
		return nil, "", errors.New("The release feed has no signed manifest for " + m.Current)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE version_settings SET own_manifest=$1,own_manifest_signature=$2`, release.manifest, release.signature); err != nil {
		return nil, "", err
	}
	return decode(release.manifest, release.signature)
}

// tagFeed turns a latest-release feed into the address of the release
// tagged tag: GitLab's …/releases/permalink/latest becomes …/releases/TAG,
// GitHub's …/releases/latest becomes …/releases/tags/TAG. Other feeds give
// "".
func tagFeed(feed, tag string) string {
	base, query, _ := strings.Cut(feed, "?")
	if query != "" {
		query = "?" + query
	}
	tag = url.PathEscape(tag)
	switch {
	case strings.HasSuffix(base, "/releases/permalink/latest"):
		return strings.TrimSuffix(base, "permalink/latest") + tag + query
	case strings.HasSuffix(base, "/releases/latest"):
		return strings.TrimSuffix(base, "latest") + "tags/" + tag + query
	}
	return ""
}
