package workers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/modules/actions"
)

// The bundled runner (the runner service in compose.yaml) is an ordinary
// worker in a reserved group. Core writes its enrollment token
// (RUNNER_TOKEN_FILE) and Core's certificate authority into a volume only
// the two mount (RUNNER_TRUST_DIR), so no file on the host is needed and an
// install from before the runner starts it without a manual step.

// RunnerGroup is the bundled runner's worker group; its only tag is
// actions.RunnerTag.
const RunnerGroup = "wmi-runner"

// runnerToken reads and checks the shared token: a group token (wmw_ and
// at least 32 more characters). When the file does not exist, Core writes a
// new random one, readable only by Core's user.
func runnerToken(file string) (string, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return newRunnerToken(file)
	}
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(token, "wmw_") || len(token) < 36 || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("the runner token must be wmw_ followed by at least 32 random characters; remove the file and Core writes a new one")
	}
	return token, nil
}

// newRunnerToken writes a new token to file, never replacing one another
// process wrote meanwhile.
func newRunnerToken(file string) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := "wmw_" + hex.EncodeToString(b)
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return runnerToken(file)
	}
	if err != nil {
		return "", err
	}
	if _, err = f.WriteString(token); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Rename(file, file+".broken")
		return "", err
	}
	slog.Info("Wrote a new enrollment token for the bundled runner", "path", file)
	return token, nil
}

// EnsureRunner creates the bundled runner's group, or gives it the shared
// token when it has another. A new token also resets its workers' own
// secrets, as issuing a token does, so a runner re-enrolls with it.
func (m *Module) EnsureRunner(ctx context.Context, token string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	want := digest(token)
	var current string
	switch err = tx.QueryRow(ctx, `SELECT token FROM worker_groups WHERE name=$1 FOR UPDATE`, RunnerGroup).Scan(&current); {
	case err == nil && current == want:
		return nil
	case err == nil:
		if _, err = tx.Exec(ctx, `UPDATE worker_groups SET token=$2 WHERE name=$1`, RunnerGroup, want); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE workers SET secret_hash='',secret_confirmed=false WHERE group_name=$1`, RunnerGroup); err != nil {
			return err
		}
	default:
		if _, err = tx.Exec(ctx, `INSERT INTO worker_groups(name,description,tags,concurrency,token) VALUES($1,$2,$3,4,$4)`, RunnerGroup,
			"The bundled runner: runs scripts placed on WeManageIt in a process sandbox, with no Server needed. Enrolled by Core from RUNNER_TOKEN_FILE.",
			[]string{actions.RunnerTag}, want); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// writeTrust writes Core's certificate authority for the runner: the PEM,
// or an empty file when Core's certificate is publicly trusted (the runner
// then uses the system's authorities).
func writeTrust(dir, ca string) error {
	file := filepath.Join(dir, "ca.pem")
	if old, err := os.ReadFile(file); err == nil && string(old) == ca {
		return nil
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(ca), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// RunRunner enrolls the bundled runner and keeps its copy of Core's
// authority current until ctx ends. tokenFile is RUNNER_TOKEN_FILE,
// trustDir RUNNER_TRUST_DIR (empty: none), and ca returns Core's authority.
func (m *Module) RunRunner(ctx context.Context, tokenFile, trustDir string, ca func(context.Context) string) {
	var last string
	for {
		// A rotated token file is read again each time round.
		if token, err := runnerToken(tokenFile); err != nil {
			if last != err.Error() {
				slog.ErrorContext(ctx, "The bundled runner cannot be enrolled", "error", err)
			}
			last = err.Error()
		} else if err = m.EnsureRunner(ctx, token); err != nil {
			slog.ErrorContext(ctx, "Enrolling the bundled runner failed", "error", err)
			last = ""
		} else if last != "ok" {
			slog.InfoContext(ctx, "The bundled runner's worker group is ready", "group", RunnerGroup)
			last = "ok"
		}
		if trustDir != "" && ca != nil {
			if err := writeTrust(trustDir, ca(ctx)); err != nil {
				slog.ErrorContext(ctx, "Could not write Core's authority for the bundled runner", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}
