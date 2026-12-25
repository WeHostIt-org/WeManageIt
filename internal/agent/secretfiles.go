package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Configuration files with secrets are kept in memory only: the directory
// the agent was started with has to be on tmpfs, and nothing is written
// outside it. A server that restarts has none until Core delivers again.

type secretFilesMeta struct {
	Files     []agentprotocol.SecretFile // Without content.
	ExpiresAt time.Time
	// EndsAt is when the assignment ends; zero is never.
	EndsAt     time.Time
	DropOnStop bool
	// Drop are the files that go when the agent stops, and Dropped says
	// that they did.
	Drop    []string
	Dropped bool
}

// from takes over what Core says about how long the files may stay.
func (m *secretFilesMeta) from(name string, in agentprotocol.SecretFiles) {
	m.ExpiresAt, m.EndsAt, m.DropOnStop, m.Drop = keepUntil(in.KeepHours), in.Ends[name], in.DropOnStop, in.Drop[name]
}

// secretRoot opens the directory after checking it is memory.
func (c *Client) secretRoot() (*os.Root, error) {
	if c.config.SecretFiles == "" {
		return nil, errors.New("Configuration files are not enabled on this server. Start the agent with -secret-files set to a directory in memory, such as /run/wemanageit-files")
	}
	if err := os.MkdirAll(c.config.SecretFiles, 0o711); err != nil {
		return nil, errors.New("The agent cannot create its directory for configuration files")
	}
	check := inMemory
	if c.secretMemory != nil {
		check = c.secretMemory
	}
	if err := check(c.config.SecretFiles); err != nil {
		return nil, err
	}
	return os.OpenRoot(c.config.SecretFiles)
}

func (c *Client) secretFiles(ctx context.Context, task agentprotocol.Task) (out agentprotocol.SecretFilesState, err error) {
	var in agentprotocol.SecretFiles
	if json.Unmarshal(task.Body, &in) != nil {
		return out, errors.New("Invalid configuration files")
	}
	c.secretMu.Lock()
	defer c.secretMu.Unlock()
	if c.secretStopped {
		return out, errAgentStops
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	root, err := c.secretRoot()
	if err != nil {
		return out, err
	}
	defer root.Close()
	switch task.Action {
	case "status":
		// Core was heard: every folder's time starts again.
		for _, name := range secretFolders(root) {
			renewSecretFolder(root, name, in)
		}
	case "sync":
		if err = in.Check(); err == nil {
			err = syncSecretFolder(ctx, root, in)
		}
	case "remove":
		if !agentprotocol.SecretFolderName(in.Name) {
			return out, errors.New("Invalid folder")
		}
		err = root.RemoveAll(in.Name)
	default:
		err = errors.New("Unknown configuration files action")
	}
	if err != nil {
		return out, err
	}
	out.Dir, out.Swap = c.config.SecretFiles, swapOn()
	out.Folders = []agentprotocol.SecretFolder{}
	for _, name := range secretFolders(root) {
		if emptySecretFolder(root, name) {
			continue // Emptied when the agent stopped.
		}
		out.Folders = append(out.Folders, agentprotocol.SecretFolder{Name: name, Digest: readSecretFolder(root, name)})
	}
	return out, nil
}

func secretFolders(root *os.Root) []string {
	list, _ := fs.ReadDir(root.FS(), ".")
	out := []string{}
	for _, e := range list {
		if agentprotocol.SecretFolderName(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

func secretMeta(dir *os.Root) (m secretFilesMeta) {
	if info, err := dir.Lstat(agentprotocol.SecretFilesMeta); err != nil || !info.Mode().IsRegular() {
		return m
	}
	raw, _ := dir.ReadFile(agentprotocol.SecretFilesMeta)
	_ = json.Unmarshal(raw, &m)
	return m
}

func renewSecretFolder(root *os.Root, name string, in agentprotocol.SecretFiles) {
	dir, err := openPlainDir(root, name)
	if err != nil {
		return
	}
	defer dir.Close()
	if m := secretMeta(dir); len(m.Files) > 0 {
		m.from(name, in)
		raw, _ := json.Marshal(m)
		_ = replaceFile(dir, agentprotocol.SecretFile{Path: agentprotocol.SecretFilesMeta, Mode: 0o600, UID: -1, GID: -1, Content: raw})
	}
}

func keepUntil(hours int) time.Time {
	if hours <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(hours) * time.Hour)
}

// openPlainDir opens a folder that is one, not a link to one.
func openPlainDir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("A folder for configuration files was replaced by something else: " + name)
	}
	return root.OpenRoot(name)
}

// syncSecretFolder writes every file next to its target first and then
// renames them, so a reader sees an old or a new file, never part of one,
// and a failure before that changes nothing. The folder itself stays: a
// container that has it mounted sees the new files.
func syncSecretFolder(ctx context.Context, root *os.Root, in agentprotocol.SecretFiles) (err error) {
	if info, e := root.Lstat(in.Name); errors.Is(e, fs.ErrNotExist) {
		err = root.Mkdir(in.Name, 0o711)
		if err == nil {
			err = root.Chmod(in.Name, 0o711)
		}
	} else if e != nil {
		err = e
	} else if !info.IsDir() {
		err = errors.New("the folder was replaced by something else")
	}
	if err != nil {
		return fmt.Errorf("Could not prepare the folder %s: %w", in.Name, err)
	}
	dir, err := openPlainDir(root, in.Name)
	if err != nil {
		return err
	}
	defer dir.Close()
	temps := map[string]string{}
	defer func() {
		for temp := range temps {
			_ = dir.Remove(temp)
		}
	}()
	wanted := map[string]bool{agentprotocol.SecretFilesMeta: true}
	for _, f := range in.Files {
		if err = ctx.Err(); err != nil {
			return err
		}
		for parent := path.Dir(f.Path); parent != "."; parent = path.Dir(parent) {
			wanted[parent] = true
		}
		if err = plainParents(dir, f.Path); err != nil {
			return err
		}
		if info, e := dir.Lstat(f.Path); e == nil && !info.Mode().IsRegular() {
			if err = dir.RemoveAll(f.Path); err != nil {
				return err
			}
		}
		temp, err := writeTemp(dir, f)
		if temp != "" {
			temps[temp] = f.Path
		}
		if err != nil {
			return fmt.Errorf("Could not write %s: %w", f.Path, err)
		}
		wanted[f.Path] = true
	}
	// From here on every file is replaced: half of them would be neither
	// what was there nor what was sent.
	if err = ctx.Err(); err != nil {
		return err
	}
	for temp, target := range temps {
		if err = dir.Rename(temp, target); err != nil {
			return fmt.Errorf("Could not replace %s: %w", target, err)
		}
		delete(temps, temp)
	}
	extra := []string{}
	_ = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != "." && !wanted[p] {
			extra = append(extra, p)
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	for _, p := range extra {
		if err = dir.RemoveAll(p); err != nil {
			return fmt.Errorf("Could not remove %s: %w", p, err)
		}
	}
	m := secretFilesMeta{}
	m.from(in.Name, in)
	for _, f := range in.Files {
		f.Content = nil
		m.Files = append(m.Files, f)
	}
	raw, _ := json.Marshal(m)
	return replaceFile(dir, agentprotocol.SecretFile{Path: agentprotocol.SecretFilesMeta, Mode: 0o600, UID: -1, GID: -1, Content: raw})
}

// plainParents makes the folders of a file, and refuses a link among them:
// whoever may write in the folder must not send the agent elsewhere.
func plainParents(dir *os.Root, file string) error {
	at := ""
	parts := strings.Split(file, "/")
	for _, part := range parts[:len(parts)-1] {
		at = path.Join(at, part)
		info, err := dir.Lstat(at)
		if err == nil && info.IsDir() {
			continue
		}
		if err == nil {
			if err = dir.RemoveAll(at); err != nil {
				return err
			}
		}
		if err = dir.Mkdir(at, 0o711); err != nil {
			return err
		}
		if err = dir.Chmod(at, 0o711); err != nil {
			return err
		}
	}
	return nil
}

func writeTemp(dir *os.Root, f agentprotocol.SecretFile) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	temp := path.Join(path.Dir(f.Path), ".wmi-"+hex.EncodeToString(b))
	file, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = file.Write(f.Content)
	if err == nil && f.UID >= 0 {
		err = ownFile(file, f)
	}
	return temp, errors.Join(err, file.Close())
}

func replaceFile(dir *os.Root, f agentprotocol.SecretFile) error {
	temp, err := writeTemp(dir, f)
	if err == nil {
		err = dir.Rename(temp, f.Path)
	}
	if err != nil && temp != "" {
		_ = dir.Remove(temp)
	}
	return err
}

// readSecretFolder is the digest of what is in a folder now, "" when that
// cannot be what Core sent.
func readSecretFolder(root *os.Root, name string) string {
	dir, err := openPlainDir(root, name)
	if err != nil {
		return ""
	}
	defer dir.Close()
	known := secretMeta(dir).Files
	files := []agentprotocol.SecretFile{}
	err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == agentprotocol.SecretFilesMeta {
			return err
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > agentprotocol.MaxSecretFile || len(files) >= agentprotocol.MaxSecretCount {
			return errors.New("not what was sent")
		}
		f := agentprotocol.SecretFile{Path: p}
		if i := slices.IndexFunc(known, func(k agentprotocol.SecretFile) bool { return k.Path == p }); i >= 0 {
			f = known[i]
		}
		fileOwner(info, &f)
		if f.Content, err = dir.ReadFile(p); err != nil {
			return err
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return ""
	}
	return agentprotocol.Digest(files)
}

func emptySecretFolder(root *os.Root, name string) bool {
	dir, err := openPlainDir(root, name)
	if err != nil {
		return false
	}
	defer dir.Close()
	list, err := fs.ReadDir(dir.FS(), ".")
	return err == nil && len(list) == 0 || secretMeta(dir).Dropped
}

var errAgentStops = errors.New("The agent stops, so it takes no configuration files")

// DropSecretFiles empties the folders in dir as an agent that stops does,
// for one that could not: it was killed, or it crashed.
func DropSecretFiles(dir string) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return
	}
	(&Client{config: Config{SecretFiles: dir}}).dropSecretFiles(true)
}

// dropSecretFiles empties the folders where Core asked for that: when the
// agent stops, and when it starts after one that could not. The folders
// themselves stay: a container that has one mounted sees the files again
// once Core has delivered them. With stop nothing is written afterwards,
// also by a delivery that was on its way.
func (c *Client) dropSecretFiles(stop bool) {
	if c.config.SecretFiles == "" {
		return
	}
	c.secretMu.Lock()
	defer c.secretMu.Unlock()
	c.secretStopped = c.secretStopped || stop
	root, err := c.secretRoot()
	if err != nil {
		return
	}
	defer root.Close()
	for _, name := range secretFolders(root) {
		dir, err := openPlainDir(root, name)
		if err != nil {
			continue
		}
		m := secretMeta(dir)
		if !m.DropOnStop && len(m.Drop) > 0 {
			// Noted first: an interrupted round is not a changed folder.
			m.Dropped = true
			raw, _ := json.Marshal(m)
			err := replaceFile(dir, agentprotocol.SecretFile{Path: agentprotocol.SecretFilesMeta, Mode: 0o600, UID: -1, GID: -1, Content: raw})
			for _, p := range m.Drop {
				if agentprotocol.CheckSecretPath(p) == nil {
					err = errors.Join(err, dir.RemoveAll(p))
				}
			}
			slog.Info("Sensitive configuration files removed: the agent stops or was stopped", "folder", name, "files", len(m.Drop), "error", err)
			// Without another file it is a folder that is done.
			m.DropOnStop = !slices.ContainsFunc(m.Files, func(f agentprotocol.SecretFile) bool { return !slices.Contains(m.Drop, f.Path) })
		}
		if m.DropOnStop {
			list, err := fs.ReadDir(dir.FS(), ".")
			// The record goes last, so an interrupted round is not taken
			// for a folder that is done.
			slices.SortStableFunc(list, func(a, b fs.DirEntry) int {
				return strings.Compare(metaLast(a.Name()), metaLast(b.Name()))
			})
			for _, e := range list {
				err = errors.Join(err, dir.RemoveAll(e.Name()))
			}
			slog.Info("Configuration files removed: the agent stops or was stopped", "folder", name, "error", err)
		}
		dir.Close()
	}
}

func metaLast(name string) string {
	if name == agentprotocol.SecretFilesMeta {
		return "1"
	}
	return "0"
}

// expireSecretFiles removes folders whose assignment has ended, and those
// Core did not speak about for the time it set, so files do not outlive a
// server's removal from Core.
func (c *Client) expireSecretFiles(now time.Time) {
	if c.config.SecretFiles == "" {
		return
	}
	c.secretMu.Lock()
	defer c.secretMu.Unlock()
	root, err := c.secretRoot()
	if err != nil {
		return
	}
	defer root.Close()
	for _, name := range secretFolders(root) {
		dir, err := openPlainDir(root, name)
		if err != nil {
			continue
		}
		meta := secretMeta(dir)
		dir.Close()
		if !meta.EndsAt.IsZero() && !now.Before(meta.EndsAt) {
			slog.Info("Configuration files removed: their assignment has ended", "folder", name, "error", root.RemoveAll(name))
			continue
		}
		if at := meta.ExpiresAt; !at.IsZero() && now.After(at) {
			slog.Warn("Configuration files removed: Core was not heard from for the time it set", "folder", name, "error", root.RemoveAll(name))
		}
	}
}

func (c *Client) watchSecretFiles(ctx context.Context) {
	if c.config.SecretFiles == "" {
		return
	}
	c.expireSecretFiles(time.Now()) // What ran out while the agent was stopped.
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.expireSecretFiles(time.Now())
		}
	}
}
