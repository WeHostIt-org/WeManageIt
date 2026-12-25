package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
)

// SecretFiles delivers configuration files into a server's memory, or asks
// what is there (docs/CONFIG-FILES.md).
func (m *Module) SecretFiles(ctx context.Context, id, action string, in agentprotocol.SecretFiles) (out agentprotocol.SecretFilesState, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.SecretFilesTask, Action: action, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return out, errors.New("This server's agent is too old for configuration files. Upgrade it")
		}
		return out, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &out) != nil {
		return out, errors.New("The agent's answer could not be read")
	}
	return out, nil
}

// keepSecretRoot notes where an agent keeps files with secrets.
func (m *Module) keepSecretRoot(ctx context.Context, id, dir string) {
	if len(dir) > 4096 || dir != "" && !strings.HasPrefix(dir, "/") {
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET secret_files=$2 WHERE id=$1 AND secret_files IS DISTINCT FROM $2`, id, dir); err != nil {
		slog.WarnContext(ctx, "Where an agent keeps files with secrets was not recorded", "agent_id", id, "error", err)
	}
}

// SecretRoot is where a server's agent keeps files with secrets, empty when
// it keeps none or the server has no agent. An agent that keeps some and
// does not say where, because it is older, is an error.
func (m *Module) SecretRoot(ctx context.Context, server string) (string, error) {
	var dir *string
	var unknown bool
	err := m.DB.QueryRow(ctx, `SELECT secret_files,secret_files IS NULL AND (options IS NULL OR 'secret-files'=ANY(options)) FROM agents WHERE id::text=$1`, server).Scan(&dir, &unknown)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err == nil && unknown {
		err = errors.New("The agent does not say where it keeps files with secrets: update it")
	}
	if err != nil || dir == nil {
		return "", err
	}
	return *dir, nil
}
