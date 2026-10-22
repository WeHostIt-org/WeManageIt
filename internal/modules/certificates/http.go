package certificates

import (
	"errors"
	"net/http"

	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tls", m.status)
	mux.HandleFunc("PUT /api/tls/certificate", m.upload)
	mux.HandleFunc("POST /api/tls/generate", m.regenerate)
	mux.HandleFunc("GET /api/tls/authority", m.authority)
	mux.HandleFunc("PUT /api/tls/acme", m.setACME)
	mux.HandleFunc("POST /api/tls/authority/rotate", m.rotate)
}

// rotate stages, activates or cancels a new local authority (Rotate).
func (m *Module) rotate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Action  string `json:"action"`
		Version int    `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	action := "tls.authority.rotate"
	if in.Action == RotateStage || in.Action == RotateActivate || in.Action == RotateCancel {
		action += "." + in.Action
	}
	s, err := m.Rotate(r.Context(), in.Action, in.Version, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Audit(m.DB, r, action, "core", "failure")
		m.fail(w, err)
		return
	}
	platform.Audit(m.DB, r, action, "core", "success")
	platform.JSON(w, 200, s)
}

func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.Status(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the certificate")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errVersion), errors.Is(err, errFiles), errors.Is(err, errACMEEnvironment):
		platform.Error(w, 409, err.Error())
	default:
		platform.Error(w, 400, err.Error())
	}
}

func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Upload
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.Upload(r.Context(), in, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Audit(m.DB, r, "tls.upload", "core", "failure")
		m.fail(w, err)
		return
	}
	platform.Audit(m.DB, r, "tls.upload", "core", "success")
	platform.JSON(w, 200, s)
}

func (m *Module) regenerate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Generate
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.Generate(r.Context(), in, platform.CurrentUser(r).Username)
	if err != nil {
		m.fail(w, err)
		return
	}
	platform.Audit(m.DB, r, "tls.generate", "core", "success")
	platform.JSON(w, 200, s)
}

// authority downloads the local certificate authority, to trust on devices.
// Any signed-in user may fetch it: it is public data.
func (m *Module) authority(w http.ResponseWriter, r *http.Request) {
	ca, err := m.Authority(r.Context())
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="wemanageit-ca.pem"`)
	_, _ = w.Write([]byte(ca))
}

func (m *Module) setACME(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ACMEInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.SetACME(r.Context(), in, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Audit(m.DB, r, "tls.acme", "core", "failure")
		m.fail(w, err)
		return
	}
	platform.Audit(m.DB, r, "tls.acme", "core", "success")
	platform.JSON(w, 200, s)
}
