package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// UptimeHandler answers an uptime agent's post (/agent/v1/uptime/<action>)
// after its signature was verified: the reply and an HTTP status.
type UptimeHandler func(ctx context.Context, agentID, action string, body []byte) (any, int)

// uptimePost serves POST /agent/v1/uptime/{action} for agents started with
// -uptime; the uptime module answers through Module.Uptime.
func (m *Module) uptimePost(w http.ResponseWriter, r *http.Request) { m.modulePost(w, r, m.Uptime) }

// netmeshPost serves POST /agent/v1/netmesh/{action} for agents started with
// -network-probes; the netquality module answers through Module.NetMesh.
func (m *Module) netmeshPost(w http.ResponseWriter, r *http.Request) { m.modulePost(w, r, m.NetMesh) }

// imagesPost serves POST /agent/v1/images/{action}: containers that started
// from images the server's supply chain rules do not accept
// (agentprotocol.ImageRulesTask).
func (m *Module) imagesPost(w http.ResponseWriter, r *http.Request) { m.modulePost(w, r, m.Images) }

// modulePost checks an agent's signature and hands its post to a module.
func (m *Module) modulePost(w http.ResponseWriter, r *http.Request, answer UptimeHandler) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := m.preverify(r); err != nil {
		platform.Error(w, 401, err.Error())
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		platform.Error(w, 413, "Agent request too large")
		return
	}
	id, err := m.authenticate(r, body)
	if err != nil {
		refuseAgent(w, err)
		return
	}
	if answer == nil {
		platform.Error(w, 404, "Unknown agent operation")
		return
	}
	out, status := answer(r.Context(), id, r.PathValue("action"), body)
	if status >= 400 {
		msg, _ := out.(string)
		platform.Error(w, status, msg)
		return
	}
	platform.JSON(w, status, out)
}

// Call runs one agent task that answers with a short JSON body (at most 4
// MiB), such as the uptime plan and probe tasks, and returns the body.
func (m *Module) Call(ctx context.Context, id, kind string, body []byte) ([]byte, error) {
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: kind, Body: body})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if len(out) == 0 {
		return nil, errors.New("The agent answered nothing")
	}
	return out, nil
}
