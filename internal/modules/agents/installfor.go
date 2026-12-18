package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"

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
}

// InstallCommand makes a one-use install command as actor would on the
// Servers page, with the same checks and audit record.
func (m *Module) InstallCommand(ctx context.Context, actor platform.User, in InstallRequest) (string, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agents/install", bytes.NewReader(body)).WithContext(platform.WithUser(ctx, actor))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-WMI-Request", "1")
	w := httptest.NewRecorder()
	m.createInstall(w, r)
	var answer struct {
		Command string `json:"command"`
		Error   string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &answer)
	if w.Code != http.StatusCreated || answer.Command == "" {
		if answer.Error == "" {
			answer.Error = "could not make the agent's install command"
		}
		return "", errors.New(answer.Error)
	}
	return answer.Command, nil
}
