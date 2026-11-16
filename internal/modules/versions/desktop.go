package versions

import (
	"context"
	"crypto"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// DesktopRelease is the newest release's signed manifest, passed on to
// WeManageIt Desktop. The app cannot read the release feed itself (it may
// be private, and its token stays sealed in Core), so it asks the server it
// is signed in to. The app checks the signature with the release key it
// carries before it trusts anything here, so Core passes the manifest on
// as it came, base64.
type DesktopRelease struct {
	// Version is the newest release Core knows of; empty before the
	// release feed has been checked.
	Version   string `json:"version"`
	Manifest  string `json:"manifest"`
	Signature string `json:"signature"`
}

// desktopFile is one installer in a manifest's desktop section.
type desktopFile struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// maxDesktopFile caps a passed-on installer.
const maxDesktopFile = 1 << 30

// desktopRelease answers any signed-in person or API key: nothing in it is
// secret, and it names only files the release published.
func (m *Module) desktopRelease(w http.ResponseWriter, r *http.Request) {
	if platform.CurrentUser(r).ID == "" {
		platform.Error(w, 401, "Sign in first")
		return
	}
	var version, manifest, signature string
	if err := m.DB.QueryRow(r.Context(), `SELECT latest,manifest,manifest_signature FROM version_settings`).Scan(&version, &manifest, &signature); err != nil {
		platform.Error(w, 500, "Could not read the release")
		return
	}
	key, _ := releaseKey()
	platform.JSON(w, 200, forDesktop(key, version, manifest, signature))
}

// forDesktop passes a manifest on only when it verifies with Core's release
// key, so an app is never offered one Core itself would refuse.
func forDesktop(key crypto.PublicKey, version, manifest, signature string) DesktopRelease {
	out := DesktopRelease{Version: version}
	if key == nil {
		return out
	}
	if _, err := verifyManifest(key, manifest, signature); err == nil {
		out.Manifest, out.Signature = manifest, signature
	}
	return out
}

// desktopFileFor finds a platform's installer in a verified manifest. Only
// an https address the signed manifest names is ever fetched.
func desktopFileFor(key crypto.PublicKey, manifest, signature, platformKey string) (desktopFile, error) {
	if key == nil {
		return desktopFile{}, errNoKey
	}
	if _, err := verifyManifest(key, manifest, signature); err != nil {
		return desktopFile{}, err
	}
	payload, err := base64.StdEncoding.DecodeString(manifest)
	if err != nil {
		return desktopFile{}, err
	}
	var body struct {
		Desktop struct {
			Files map[string]desktopFile `json:"files"`
		} `json:"desktop"`
	}
	if err = json.Unmarshal(payload, &body); err != nil {
		return desktopFile{}, err
	}
	f, ok := body.Desktop.Files[platformKey]
	if !ok {
		return desktopFile{}, errors.New("The release has no WeManageIt Desktop file for this platform")
	}
	if u, err := url.Parse(f.URL); err != nil || u.Scheme != "https" || u.Host == "" {
		return desktopFile{}, errors.New("The release's WeManageIt Desktop file is not at an https address")
	}
	return f, nil
}

// desktopDownload passes the installer for ?platform= through from where
// the release published it. The feed's access token goes only to the
// feed's own host (Go drops it on a redirect elsewhere). The app checks the
// file's SHA-256 against the manifest before it keeps it.
func (m *Module) desktopDownload(w http.ResponseWriter, r *http.Request) {
	if platform.CurrentUser(r).ID == "" {
		platform.Error(w, 401, "Sign in first")
		return
	}
	var feed, sealed, manifest, signature string
	if err := m.DB.QueryRow(r.Context(), `SELECT feed,feed_token,manifest,manifest_signature FROM version_settings`).Scan(&feed, &sealed, &manifest, &signature); err != nil {
		platform.Error(w, 500, "Could not read the release")
		return
	}
	key, _ := releaseKey()
	f, err := desktopFileFor(key, manifest, signature, r.URL.Query().Get("platform"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	token := ""
	if sealed != "" && m.Vault != nil && sameHost(feed, f.URL) {
		token, _, _ = m.Vault.OpenFor(feedTokenPurpose, "release-feed", sealed)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", f.URL, nil)
	if err != nil {
		platform.Error(w, 502, "The release's file address cannot be used")
		return
	}
	req.Header.Set("User-Agent", "WeManageIt")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := m.Client
	if client == nil {
		client = &http.Client{}
	}
	res, err := client.Do(req)
	if err != nil {
		platform.Error(w, 502, "The release's file host did not answer")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		platform.Error(w, 502, "The release's file host answered HTTP "+strconv.Itoa(res.StatusCode))
		return
	}
	if res.ContentLength > maxDesktopFile {
		platform.Error(w, 502, "The release's file is too large")
		return
	}
	name := path.Base(f.Name)
	if name == "." || name == "/" || name == "" {
		name = "wemanageit-desktop"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if res.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	_, _ = io.Copy(w, io.LimitReader(res.Body, maxDesktopFile))
}

// sameHost reports whether two addresses are on the same scheme and host.
func sameHost(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Scheme == ub.Scheme && ua.Host != "" && ua.Host == ub.Host
}
