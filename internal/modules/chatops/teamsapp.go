package chatops

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"wemanageit/internal/platform"
)

// People meet a bot in Teams through an app package: a zip with a manifest
// and two icons. Core writes it, so that nobody has to.

func (m *Module) teamsApp(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	c, err := m.connection(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	if c.Provider != "teams" {
		platform.Error(w, 404, "Only a Microsoft Teams connection has an app package")
		return
	}
	base := m.base(r.Context())
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" {
		platform.Error(w, 409, "Set WeManageIt's public https address in Settings first: the app package names it")
		return
	}
	b, err := teamsPackage(c, base, u.Hostname())
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="wemanageit-teams-app.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func teamsPackage(c Connection, base, host string) ([]byte, error) {
	id := c.Settings["clientId"]
	commands := []map[string]string{}
	for _, x := range [][2]string{{"help", "What you can do here"}, {"status", "How the servers are doing"}, {"alerts", "What is firing now"}, {"oncall", "Who is on call"}, {"whoami", "Who you are here"}} {
		commands = append(commands, map[string]string{"title": x[0], "description": x[1]})
	}
	scopes := []string{"personal", "team", "groupChat"}
	manifest, err := json.MarshalIndent(map[string]any{
		"$schema":         "https://developer.microsoft.com/json-schemas/teams/v1.29/MicrosoftTeams.schema.json",
		"manifestVersion": "1.29", "version": "1.0.0", "id": id,
		"developer":   map[string]string{"name": "WeManageIt", "websiteUrl": base, "privacyUrl": base, "termsOfUseUrl": base},
		"name":        map[string]string{"short": clip(c.Name, 30), "full": clip(c.Name, 100)},
		"description": map[string]string{"short": "Ask WeManageIt and act on its alerts", "full": "Ask WeManageIt about servers, alerts and incidents, and act on them, as the person whose account is linked."},
		"icons":       map[string]string{"color": "color.png", "outline": "outline.png"},
		"accentColor": "#16181D",
		"bots": []map[string]any{{"botId": id, "scopes": scopes, "supportsFiles": false, "isNotificationOnly": false, "supportsTargetedMessages": true,
			"commandLists": []map[string]any{{"scopes": scopes, "commands": commands}}}},
		"validDomains": []string{strings.ToLower(host)},
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	full, err := teamsIcon(192, color.RGBA{0x16, 0x18, 0x1d, 0xff}, chartLine)
	if err != nil {
		return nil, err
	}
	// The outline is white on nothing.
	outline, err := teamsIcon(32, color.Transparent, color.White)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, f := range []struct {
		name string
		b    []byte
	}{{"manifest.json", manifest}, {"color.png", full}, {"outline.png", outline}} {
		w, err := z.Create(f.name)
		if err == nil {
			_, err = w.Write(f.b)
		}
		if err != nil {
			return nil, err
		}
	}
	err = z.Close()
	return out.Bytes(), err
}

// teamsIcon is a W in the middle of a square.
func teamsIcon(size int, back, ink color.Color) ([]byte, error) {
	fonts, err := chartFonts()
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(fonts[0], &opentype.FaceOptions{Size: float64(size) * 0.62, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	defer face.Close()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), image.NewUniform(back), image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.NewUniform(ink), Face: face}
	box, _ := d.BoundString("W")
	d.Dot = fixed.Point26_6{X: (fixed.I(size)-(box.Max.X-box.Min.X))/2 - box.Min.X, Y: (fixed.I(size)-(box.Max.Y-box.Min.Y))/2 - box.Min.Y}
	d.DrawString("W")
	var out bytes.Buffer
	err = png.Encode(&out, img)
	return out.Bytes(), err
}
