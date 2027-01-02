package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"wemanageit/internal/platform"
)

// InstallRequest is a one-use install command made for another module,
// such as Proxmox provisioning's agent step.
type InstallRequest struct {
	Name           string `json:"name"`
	Method         string `json:"method"`
	Hours          int    `json:"hours"`
	HostManagement bool   `json:"hostManagement"`
	HostScripts    bool   `json:"hostScripts"`
	Terminal       bool   `json:"terminal"`
	AutoApprove    bool   `json:"autoApprove"`
	// Devices also choose these (docs/DEVICES.md).
	Core             string   `json:"core,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	OSUpdates        bool     `json:"osUpdates,omitempty"`
	Profile          string   `json:"profile,omitempty"`
	Shares           []string `json:"shares,omitempty"`
	RemoteAssistance bool     `json:"remoteAssistance,omitempty"`
	// ForTenant dedicates the server to a tenant (docs/TENANTS.md).
	ForTenant int64 `json:"forTenant,omitempty"`
	// EnableHost also turns Host Management on in Core for the server the
	// command enrols, so nobody has to after approving it. Set by Core only.
	EnableHost bool `json:"-"`
}

// Installed is an install command with the key it holds.
type Installed struct {
	KeyID     string    `json:"keyId"`
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Code and Installers are for the Windows installer (MSI).
	Code       string            `json:"code,omitempty"`
	Installers map[string]string `json:"installers,omitempty"`
}

// InstallCommand makes a one-use install command as actor would on the
// Servers page, with the same checks and audit record.
func (m *Module) InstallCommand(ctx context.Context, actor platform.User, in InstallRequest) (string, error) {
	out, err := m.InstallFor(ctx, actor, in)
	return out.Command, err
}

// InstallFor is InstallCommand with the key's ID and end.
func (m *Module) InstallFor(ctx context.Context, actor platform.User, in InstallRequest) (Installed, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return Installed{}, err
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agents/install", bytes.NewReader(body)).WithContext(platform.WithUser(ctx, actor))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-WMI-Request", "1")
	w := httptest.NewRecorder()
	m.createInstall(w, r)
	var answer struct {
		Installed
		Error string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &answer)
	if w.Code != http.StatusCreated || answer.Command == "" {
		if answer.Error == "" {
			answer.Error = "could not make the agent's install command"
		}
		return Installed{}, errors.New(answer.Error)
	}
	if in.EnableHost {
		if _, err := m.DB.Exec(ctx, `UPDATE agent_keys SET host_management=true WHERE id::text=$1`, answer.KeyID); err != nil {
			return Installed{}, errors.New("could not make the agent's install command")
		}
	}
	return answer.Installed, nil
}
