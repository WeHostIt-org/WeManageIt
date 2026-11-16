package versions

import (
	"crypto"
	"net/http"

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
