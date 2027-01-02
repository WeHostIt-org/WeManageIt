package plugins

import (
	"context"
	"errors"
	"time"
)

// ServerState is how a Server is doing as plugins with host servers.read see
// it (API 27). Never its address, what runs on it or an alert's message.
type ServerState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// At is when the figures were taken; nil without any of the last 10
	// minutes. CPU is in percent, the others in bytes.
	At          *time.Time    `json:"at"`
	CPU         float64       `json:"cpu"`
	MemoryUsed  int64         `json:"memoryUsed"`
	MemoryTotal int64         `json:"memoryTotal"`
	DiskUsed    int64         `json:"diskUsed"`
	DiskTotal   int64         `json:"diskTotal"`
	Alerts      []ServerAlert `json:"alerts"`
	Backup      *ServerBackup `json:"backup"`
	// Quiet is the quiet time of this connection that is on.
	Quiet *ServerQuiet `json:"quiet"`
}

// ServerAlert is an open warning or critical alert about the Server itself:
// its load, its disk or that it cannot be reached.
type ServerAlert struct {
	Level string    `json:"level"`
	Title string    `json:"title"`
	Since time.Time `json:"since"`
}

// ServerBackup is how a Server's own files are backed up, as in
// ctx.backups.state.
type ServerBackup struct {
	Status       string     `json:"status"`
	LastCopy     *time.Time `json:"lastCopy"`
	LastVerified *time.Time `json:"lastVerified"`
}

// ServerQuiet is a quiet time that is on.
type ServerQuiet struct {
	Title string    `json:"title"`
	Until time.Time `json:"until"`
}

// serverState answers servers.state (API 27) for the Servers an
// administrator chose for this connection. It takes no names, so a plugin
// cannot look at others.
func (m *Module) serverState(ctx context.Context, inv invocation, need func(string) error) (any, error) {
	if inv.Plugin.API < 27 {
		return nil, errors.New("servers.state needs plugin API 27")
	}
	if err := need("servers.read"); err != nil {
		return nil, err
	}
	if inv.Owner != "" {
		return nil, errors.New("servers.state is not for a workspace's connection")
	}
	if err := adminOrBackground(inv, "servers.state"); err != nil {
		return nil, err
	}
	if m.Host.ServerState == nil {
		return nil, errors.New("servers.state is unavailable")
	}
	return m.Host.ServerState(ctx, inv.Plugin.ID, inv.Connection)
}
