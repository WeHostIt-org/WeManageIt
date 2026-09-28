package containers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
	"wemanageit/internal/platform"
)

func (m *Module) pull(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Image string `json:"image"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Image == "" || len(in.Image) > 512 || strings.ContainsAny(in.Image, " \r\n\t") {
		platform.Error(w, 400, "Provide a valid image reference")
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	e.HTTP.Timeout = 150 * time.Second
	b, err := e.Call(r.Context(), "POST", "/images/create?fromImage="+url.QueryEscape(in.Image), nil)
	if err == nil {
		decoder := json.NewDecoder(strings.NewReader(string(b)))
		for decoder.More() {
			var event struct {
				Error string `json:"error"`
			}
			if decodeErr := decoder.Decode(&event); decodeErr != nil {
				platform.Audit(m.DB, r, "image.pull", in.Image, "failed")
				platform.Error(w, 502, "Could not read image pull result; check the engine before retrying")
				return
			}
			if event.Error != "" {
				platform.Audit(m.DB, r, "image.pull", in.Image, "failed")
				platform.Error(w, 502, event.Error)
				return
			}
		}
	}
	if err != nil {
		platform.Audit(m.DB, r, "image.pull", in.Image, "failed")
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "image.pull", in.Image, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
