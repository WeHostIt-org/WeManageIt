package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"testing"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/hosts"
	"wemanageit/internal/platform"
)

// TestPluginFiles: a plugin's folder is read only while Host Management is
// on and written only while Allow File Changes is on too; a write never
// replaces a file the plugin has not seen, links are refused, and a backup
// keeps the replaced content.
func TestPluginFiles(t *testing.T) {
	ctx, db := database(t)
	agentID, directID := platform.ID(), platform.ID()
	for id, endpoint := range map[string]string{agentID: "agent://" + agentID, directID: "unix:///var/run/docker.sock"} {
		if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, id, "env-"+id, endpoint); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	env := &environments.Module{DB: db, Vault: vault}
	if _, err := hosts.New(ctx, db, env); err != nil {
		t.Fatal(err)
	}
	// The agent's own code works on a real folder.
	root := t.TempDir()
	if err := os.MkdirAll(path.Join(root, "srv/proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	answer := func(v any, err error) (*http.Response, error) {
		if err != nil {
			var h *hostinfo.Error
			status := 502
			if errors.As(err, &h) {
				status = h.Status
			}
			b, _ := json.Marshal(map[string]string{"message": err.Error()})
			return reply(status, string(b)), nil
		}
		b, _ := json.Marshal(v)
		return reply(200, string(b)), nil
	}
	env.AgentHost = func(_ context.Context, id, action, p string) (*http.Response, error) {
		return answer(hostinfo.Handle(root, action, p))
	}
	env.AgentHostChange = func(_ context.Context, id, action, p string, c hostinfo.Change, content string) (*http.Response, error) {
		f, err := os.Open(content)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		e, err := hostinfo.HandleChange(root, action, p, c, f)
		return answer(map[string]any{"entry": e}, err)
	}
	m, err := New(ctx, db, env)
	if err != nil {
		t.Fatal(err)
	}
	const file = "/srv/proxy/wemanageit.yml"
	refused := func(err error, status int, what string) {
		t.Helper()
		var h *hostinfo.Error
		if !errors.As(err, &h) || h.Status != status {
			t.Fatalf("%s: %v, want %d", what, err, status)
		}
	}
	_, err = m.PluginList(ctx, agentID, "/srv/proxy")
	refused(err, 403, "Host Management off")
	_, err = m.PluginList(ctx, directID, "/srv/proxy")
	refused(err, 400, "no agent")
	if _, err = db.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, agentID); err != nil {
		t.Fatal(err)
	}
	if l, err := m.PluginList(ctx, agentID, "/srv/proxy"); err != nil || len(l) != 0 {
		t.Fatalf("%v %v", l, err)
	}
	refused(m.PluginWrite(ctx, agentID, file, []byte("a: 1\n"), "", "0640", ""), 403, "Allow File Changes off")
	if _, err = db.Exec(ctx, `INSERT INTO host_file_changes(environment_id,allowed,updated_by,updated_at) VALUES($1,true,'test',now())`, agentID); err != nil {
		t.Fatal(err)
	}
	if err = m.PluginWrite(ctx, agentID, file, []byte("a: 1\n"), "", "0640", ""); err != nil {
		t.Fatal(err)
	}
	refused(m.PluginWrite(ctx, agentID, file, []byte("a: 2\n"), "", "0640", ""), 409, "a file nobody read")
	content, sum, err := m.PluginRead(ctx, agentID, file)
	if err != nil || string(content) != "a: 1\n" || len(sum) != 64 {
		t.Fatalf("%q %q %v", content, sum, err)
	}
	refused(m.PluginWrite(ctx, agentID, file, []byte("a: 2\n"), strings.Repeat("0", 64), "", ""), 409, "changed since read")
	refused(m.PluginWrite(ctx, agentID, file, []byte("a: 2\n"), strings.Repeat("0", 64), "", file+".wmi-backup"), 409, "changed since read, with a backup")
	for i, next := range []string{"a: 2\n", "a: 3\n"} {
		_, sum, _ = m.PluginRead(ctx, agentID, file)
		if err = m.PluginWrite(ctx, agentID, file, []byte(next), sum, "", file+".wmi-backup"); err != nil {
			t.Fatal(i, err)
		}
	}
	if b, _ := os.ReadFile(path.Join(root, "srv/proxy/wemanageit.yml.wmi-backup")); string(b) != "a: 2\n" {
		t.Fatalf("backup %q", b)
	}
	refused(m.PluginWrite(ctx, agentID, file, make([]byte, MaxPluginFile+1), sum, "", ""), 400, "too large")
	_, _, err = m.PluginRead(ctx, agentID, "/srv/proxy/gone.yml")
	refused(err, 404, "missing")
	if err := os.Symlink("wemanageit.yml", path.Join(root, "srv/proxy/link.yml")); err == nil {
		_, _, err = m.PluginRead(ctx, agentID, "/srv/proxy/link.yml")
		refused(err, 400, "a link")
	}
}
