package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"wemanageit/internal/edition"
)

// The web app's icons and manifest have one address in every edition:
// /icons/<file>, /favicon.ico and /manifest.webmanifest. Core answers with
// the running edition's, so the browser tab, an installed app and a push
// notification show the right one before any script runs. The full
// edition's files are in web/public/icons, each standalone app's in the
// folder of its edition there (web/scripts/icons.mjs renders them).

// iconFile is the running edition's file for an icon's URL path, relative
// to the web app's folder, or "" when urlPath is not an icon's.
func iconFile(webDir string, ed edition.Edition, urlPath string) string {
	name, ok := strings.CutPrefix(urlPath, "/icons/")
	if urlPath == "/favicon.ico" {
		name, ok = "favicon.ico", true
	}
	if !ok || name == "" || strings.ContainsAny(name, `/\:`) {
		return ""
	}
	candidates := []string{filepath.Join("icons", name)}
	if !ed.IsFull() {
		candidates = append([]string{filepath.Join("icons", ed.ID, name)}, candidates...)
	}
	for _, file := range candidates {
		if info, err := os.Stat(filepath.Join(webDir, file)); err == nil && info.Mode().IsRegular() {
			return file
		}
	}
	return ""
}

// serveIcon answers an icon's path with the running edition's file, and
// reports whether it did. The ETag names the edition, so a browser that
// kept another edition's icon from this address gets the new one.
func serveIcon(webDir string, ed edition.Edition, urlPath string, w http.ResponseWriter, r *http.Request) bool {
	file := iconFile(webDir, ed, urlPath)
	if file == "" {
		return false
	}
	f, err := os.Open(filepath.Join(webDir, file))
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	w.Header().Set("Cache-Control", revalidate)
	w.Header().Set("ETag", fmt.Sprintf(`"%s-%x-%x"`, ed.ID, info.Size(), info.ModTime().UnixNano()))
	if strings.HasSuffix(file, ".ico") {
		// Not every system's type table knows it.
		w.Header().Set("Content-Type", "image/x-icon")
	}
	http.ServeContent(w, r, filepath.Base(file), info.ModTime(), f)
	return true
}

// serveManifest answers with the web app manifest under a standalone app's
// own name, and reports whether it did; the full edition's file is served
// as it is.
func serveManifest(webDir string, ed edition.Edition, w http.ResponseWriter) bool {
	if ed.IsFull() {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(webDir, "manifest.webmanifest"))
	if err != nil {
		return false
	}
	var manifest map[string]any
	if json.Unmarshal(raw, &manifest) != nil {
		return false
	}
	manifest["name"], manifest["short_name"] = ed.Product, ed.Product
	manifest["description"] = ed.Product + ", part of " + ed.Family + "."
	var out bytes.Buffer
	if json.NewEncoder(&out).Encode(manifest) != nil {
		return false
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", revalidate)
	_, _ = w.Write(out.Bytes())
	return true
}
