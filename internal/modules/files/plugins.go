package files

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"wemanageit/internal/hostinfo"
)

// A plugin's folders (plugin API 20, docs/PLUGINS.md) read and write a
// server's files the way the Files tab does: through the server's agent,
// only while Host Management is on, and changes only while Allow File
// Changes is on too. The plugins module checks what a plugin may reach;
// these functions check the server.

// MaxPluginFile is the largest file a plugin reads or writes.
const MaxPluginFile = 1 << 20

// pluginServer finds a server's agent and checks its switches.
func (m *Module) pluginServer(ctx context.Context, id string, change bool) (string, error) {
	env, _, err := m.Environments.Get(ctx, id)
	if err != nil {
		return "", &hostinfo.Error{Status: 404, Message: "The server this folder is on is not there any more"}
	}
	agent, ok := strings.CutPrefix(env.Endpoint, "agent://")
	if !ok {
		return "", &hostinfo.Error{Status: 400, Message: "Files are reached through an agent, and " + env.Name + " has none"}
	}
	s, err := m.settings(ctx, env.ID)
	if err != nil {
		return "", err
	}
	if !s.HostManagement {
		return "", &hostinfo.Error{Status: 403, Message: "Host Management is off for " + env.Name + ". An administrator turns it on under the server's Host tab."}
	}
	if change && !s.AllowChanges {
		return "", &hostinfo.Error{Status: 403, Message: "File changes are not allowed on " + env.Name + ". Turn on Allow File Changes in its Files tab."}
	}
	return agent, nil
}

// hostRead runs a reading host task.
func (m *Module) hostRead(ctx context.Context, agent, action, p string, out any) error {
	if m.Environments.AgentHost == nil {
		return &hostinfo.Error{Status: 502, Message: "Agent transport unavailable"}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := m.Environments.AgentHost(ctx, agent, action, p)
	if err != nil {
		return &hostinfo.Error{Status: 502, Message: err.Error()}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 12<<20))
	if err != nil {
		return &hostinfo.Error{Status: 502, Message: "Host request interrupted"}
	}
	if res.StatusCode != 200 {
		return folderAgent(&hostinfo.Error{Status: res.StatusCode, Message: decodeMessage(b, "Host request failed")})
	}
	if json.Unmarshal(b, out) != nil {
		return &hostinfo.Error{Status: 502, Message: "Invalid agent response"}
	}
	return nil
}

// folderAgent says what to do about an agent from before folder tasks, which
// check links on the server and so are never replaced by plainer ones.
func folderAgent(err error) error {
	var h *hostinfo.Error
	if errors.As(err, &h) && h.Status == 400 && h.Message == "Unknown host operation" {
		return &hostinfo.Error{Status: 409, Message: "Update this server's agent: plugins' folders need a newer one"}
	}
	return err
}

// PluginList lists the regular files in a folder; links are left out, so
// a link in it never leads a plugin elsewhere.
func (m *Module) PluginList(ctx context.Context, server, dir string) ([]hostinfo.Entry, error) {
	agent, err := m.pluginServer(ctx, server, false)
	if err != nil {
		return nil, err
	}
	return m.pluginList(ctx, agent, dir)
}

func (m *Module) pluginList(ctx context.Context, agent, dir string) ([]hostinfo.Entry, error) {
	var l hostinfo.Listing
	if err := m.hostRead(ctx, agent, hostinfo.FolderList, dir, &l); err != nil {
		return nil, err
	}
	out := []hostinfo.Entry{}
	for _, e := range l.Entries {
		if e.Type == "file" {
			out = append(out, e)
		}
	}
	if l.Truncated {
		return out, &hostinfo.Error{Status: 400, Message: dir + " holds too many files to list"}
	}
	return out, nil
}

// pluginFile finds p in its folder as a regular file; nil when there is
// nothing by that name.
func (m *Module) pluginFile(ctx context.Context, agent, p string) (*hostinfo.Entry, error) {
	var l hostinfo.Listing
	if err := m.hostRead(ctx, agent, hostinfo.FolderList, path.Dir(p), &l); err != nil {
		return nil, err
	}
	for _, e := range l.Entries {
		if e.Name != path.Base(p) {
			continue
		}
		if e.Type != "file" {
			return nil, &hostinfo.Error{Status: 400, Message: p + " is not a regular file"}
		}
		return &e, nil
	}
	if l.Truncated {
		return nil, &hostinfo.Error{Status: 400, Message: path.Dir(p) + " holds too many files to list"}
	}
	return nil, nil
}

// PluginRead reads a file with its SHA-256 (hex).
func (m *Module) PluginRead(ctx context.Context, server, p string) ([]byte, string, error) {
	agent, err := m.pluginServer(ctx, server, false)
	if err != nil {
		return nil, "", err
	}
	return m.pluginRead(ctx, agent, p)
}

func (m *Module) pluginRead(ctx context.Context, agent, p string) ([]byte, string, error) {
	e, err := m.pluginFile(ctx, agent, p)
	if err != nil {
		return nil, "", err
	}
	if e == nil {
		return nil, "", &hostinfo.Error{Status: 404, Message: p + " is not there"}
	}
	if e.Size > MaxPluginFile {
		return nil, "", &hostinfo.Error{Status: 400, Message: p + " is larger than 1 MiB"}
	}
	var f hostinfo.File
	if err = m.hostRead(ctx, agent, hostinfo.FolderRead, p, &f); err != nil {
		return nil, "", err
	}
	if len(f.Content) > MaxPluginFile {
		return nil, "", &hostinfo.Error{Status: 400, Message: p + " is larger than 1 MiB"}
	}
	return f.Content, f.SHA256, nil
}

// PluginWrite replaces p whole, or creates it, through the agent's atomic
// write. expect is the SHA-256 the plugin last read; without it the file
// must not exist yet, so a write never replaces something the plugin has
// not seen. mode is a new file's octal mode, and backup where the replaced
// content is kept first, when set.
func (m *Module) PluginWrite(ctx context.Context, server, p string, content []byte, expect, mode, backup string) error {
	if len(content) > MaxPluginFile {
		return &hostinfo.Error{Status: 400, Message: "A plugin's file is at most 1 MiB"}
	}
	agent, err := m.pluginServer(ctx, server, true)
	if err != nil {
		return err
	}
	if m.Environments.AgentHostChange == nil {
		return &hostinfo.Error{Status: 502, Message: "Agent transport unavailable"}
	}
	existing, err := m.pluginFile(ctx, agent, p)
	if err != nil {
		return err
	}
	if existing == nil && expect != "" {
		return &hostinfo.Error{Status: 409, Message: p + " was deleted since it was read"}
	}
	if existing != nil && expect == "" {
		return &hostinfo.Error{Status: 409, Message: p + " is already there"}
	}
	if existing != nil && backup != "" {
		old, sum, err := m.pluginRead(ctx, agent, p)
		if err != nil {
			return err
		}
		if sum != expect {
			return &hostinfo.Error{Status: 409, Message: p + " changed since it was read"}
		}
		// The backup's name is Core's, and it may replace the last one.
		if _, err = m.pluginFile(ctx, agent, backup); err != nil {
			return err
		}
		if err = m.pluginPut(ctx, agent, server, backup, old, hostinfo.Change{Mode: "0600"}); err != nil {
			return err
		}
	}
	return m.pluginPut(ctx, agent, server, p, content, hostinfo.Change{Expect: expect, Create: expect == "", Mode: mode})
}

func (m *Module) pluginPut(ctx context.Context, agent, server, p string, content []byte, c hostinfo.Change) error {
	f, err := os.CreateTemp("", "wmi-plugin-file-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	_, err = (&agentBackend{change_: m.Environments.AgentHostChange, agent: agent, env: server}).change(ctx, hostinfo.FolderWrite, p, c, f.Name())
	return folderAgent(err)
}
