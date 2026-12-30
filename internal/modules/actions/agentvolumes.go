package actions

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Volumes of the Agent Library are Docker volumes on one server that keep
// files between container runs: a checkout, an agent's memory and its
// sessions. One run uses a volume at a time. After a run, a volume can be
// copied to a folder of the workspace's storage, and so can the files a
// run leaves in its artifacts folder.

// AgentVolume is a volume in a workspace's Agent Library.
type AgentVolume struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	// Name is how settings name it.
	Name          string `json:"name"`
	Description   string `json:"description"`
	EnvironmentID string `json:"environmentId"`
	// Environment is that server's name (read only).
	Environment string `json:"environment"`
	// LimitMB refuses new runs once the volume holds this much; 0 is no
	// limit.
	LimitMB int `json:"limitMb"`
	// CopyTo is the storage folder it is copied to after each run.
	CopyTo    string `json:"copyTo"`
	UsedBytes *int64 `json:"usedBytes"`
	// CopiedAt is the last copy that worked and CopyError why the last one
	// did not.
	CopiedAt  *time.Time `json:"copiedAt"`
	CopyError string     `json:"copyError"`
	// InUse is the run that has it now.
	InUse     string     `json:"inUse,omitempty"`
	LastUsed  *time.Time `json:"lastUsed"`
	Version   int        `json:"version"`
	UpdatedAt time.Time  `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
}

// AgentVolumeInput creates or changes a volume. Its name and server stay
// as they were created.
type AgentVolumeInput struct {
	WorkspaceID   string `json:"workspaceId,omitempty"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	EnvironmentID string `json:"environmentId"`
	LimitMB       int    `json:"limitMb"`
	CopyTo        string `json:"copyTo"`
	Version       int    `json:"version,omitempty"`
}

// VolumeEntry is a file or folder in a volume.
type VolumeEntry struct {
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// VolumeFiles is a folder of a volume.
type VolumeFiles struct {
	Path    string        `json:"path"`
	Entries []VolumeEntry `json:"entries"`
}

// Artifacts copies the files a run leaves in a folder to the workspace's
// storage when it ends.
type Artifacts struct {
	// From is the folder in the run's directory; empty is "artifacts".
	From string `json:"from,omitempty"`
	// To is the storage folder; each run gets its own folder in it.
	To string `json:"to"`
}

// Artifact is a file a run left in storage.
type Artifact struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
}

const (
	defaultArtifacts = "artifacts"
	// browseImage lists a volume's files.
	browseImage = "busybox:1.37"
	// Copies to storage hold at most this much (as storage volumes do).
	maxCopyFiles  = 10000
	maxCopyBytes  = 1 << 30
	maxListed     = 200
	maxVolumeMB   = 1 << 20
	maxVolumeFile = 16 << 20
)

// uncopied are folders a copy to storage leaves out: they are large and
// made again from other files.
var uncopied = []string{"node_modules", ".cache", ".npm"}

var mountPath = regexp.MustCompile(`^(/[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}){1,5}$`)

// systemFolders are the first folders of a container a volume never
// covers.
var systemFolders = []string{"bin", "boot", "cache", "deps", "dev", "etc", "lib", "lib32", "lib64", "proc", "root", "run", "sbin", "sys", "tmp", "usr", "var", "work"}

// checkMounts validates volumes mounted into a container: folders of the
// run's directory, or paths such as /workspace.
func (s Settings) checkMounts() error {
	if len(s.Volumes) > 4 {
		return errors.New("Mount at most 4 volumes")
	}
	names, targets := map[string]bool{}, []string{}
	for _, v := range s.Volumes {
		if !volumeName.MatchString(v.Name) {
			return errors.New("Choose a volume of the Agent Library")
		}
		if names[v.Name] {
			return errors.New("Mount each volume once")
		}
		names[v.Name] = true
		if strings.HasPrefix(v.Path, "/") {
			if !mountPath.MatchString(v.Path) || slices.Contains(systemFolders, strings.Split(v.Path, "/")[1]) {
				return fmt.Errorf("Mount a volume at a folder of its own, such as /workspace, not at %s", v.Path)
			}
		} else if !volumeName.MatchString(v.Path) || v.Path == "node_modules" {
			return errors.New("Mount each volume at its own folder, such as data or /workspace")
		}
		t := mountTarget(v.Path)
		for _, o := range targets {
			if t == o || strings.HasPrefix(t, o+"/") || strings.HasPrefix(o, t+"/") {
				return errors.New("Mount each volume at its own folder, not inside another")
			}
		}
		targets = append(targets, t)
	}
	return nil
}

func mountTarget(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return "/work/" + p
}

// storageFolder tidies a folder of the workspace's storage.
func storageFolder(s string) (string, error) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	if s == "" {
		return "", nil
	}
	if len(s) > 300 || strings.ContainsAny(s, "\\\x00\n") {
		return "", errors.New("A storage folder is a relative path of up to 300 characters")
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("A storage folder has no empty, . or .. parts")
		}
	}
	if s == "volumes" || strings.HasPrefix(s, "volumes/") {
		return "", errors.New("The volumes folder keeps scripts' storage volumes; choose another folder")
	}
	return s, nil
}

// checkArtifacts validates where a run's files go.
func (s *Settings) checkArtifacts() error {
	if s.Artifacts == nil {
		return nil
	}
	a := *s.Artifacts
	a.From = strings.TrimSpace(a.From)
	var err error
	if a.To, err = storageFolder(a.To); err != nil {
		return err
	}
	if a.To == "" {
		s.Artifacts = nil
		return nil
	}
	if a.From != "" && (!volumeName.MatchString(a.From) || a.From == "node_modules") {
		return errors.New("The artifacts folder is one folder of the run's directory, such as artifacts")
	}
	for _, v := range s.Volumes {
		if v.Path == a.folder() {
			return errors.New("The artifacts folder cannot be a volume's folder")
		}
	}
	s.Artifacts = &a
	return nil
}

func (a Artifacts) folder() string {
	if a.From == "" {
		return defaultArtifacts
	}
	return a.From
}

// dockerVolume is a volume's name on its server.
func dockerVolume(id string) string { return "wmi-agent-" + id }

const volumeColumns = `v.id::text,v.workspace_id::text,v.name,v.description,v.environment_id,COALESCE((SELECT name FROM environments e WHERE e.id::text=v.environment_id),''),v.limit_mb,v.copy_to,v.used_bytes,v.copied_at,v.copy_error,
 COALESCE((SELECT j.id::text FROM jobs j WHERE j.id=v.job_id AND j.state='running'),''),v.last_used,v.version,v.updated_at,v.updated_by`

func scanVolume(row interface{ Scan(...any) error }) (AgentVolume, error) {
	var v AgentVolume
	err := row.Scan(&v.ID, &v.WorkspaceID, &v.Name, &v.Description, &v.EnvironmentID, &v.Environment, &v.LimitMB, &v.CopyTo, &v.UsedBytes, &v.CopiedAt, &v.CopyError, &v.InUse, &v.LastUsed, &v.Version, &v.UpdatedAt, &v.UpdatedBy)
	return v, err
}

func (m *Module) volumeNamed(ctx context.Context, workspace, name string) (AgentVolume, error) {
	v, err := scanVolume(m.DB.QueryRow(ctx, `SELECT `+volumeColumns+` FROM agent_volumes v WHERE v.workspace_id::text=$1 AND v.name=$2`, workspace, name))
	if err != nil {
		return v, fmt.Errorf("There is no volume %s in this workspace's Agent Library", name)
	}
	return v, nil
}

func (m *Module) listVolumes(w http.ResponseWriter, r *http.Request) {
	ws, ok := m.libraryWorkspace(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+volumeColumns+` FROM agent_volumes v WHERE v.workspace_id::text=$1 ORDER BY v.name LIMIT 500`, ws)
	if err != nil {
		platform.Error(w, 500, "Could not load the volumes")
		return
	}
	defer rows.Close()
	out := []AgentVolume{}
	for rows.Next() {
		v, err := scanVolume(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read the volumes")
			return
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

func checkVolumeInput(in *AgentVolumeInput) error {
	in.Name, in.Description, in.EnvironmentID = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.EnvironmentID)
	var err error
	if in.CopyTo, err = storageFolder(in.CopyTo); err != nil {
		return err
	}
	switch {
	case utf8.RuneCountInString(in.Description) > 300:
		return errors.New("Keep the description to 300 characters")
	case in.LimitMB < 0 || in.LimitMB > maxVolumeMB:
		return errors.New("The size limit is 0 (none) to 1,048,576 MB")
	}
	return nil
}

func (m *Module) createVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AgentVolumeInput
	if !platform.Decode(w, r, &in) || !m.libraryNew(w, r, in.WorkspaceID) {
		return
	}
	ctx := r.Context()
	err := checkVolumeInput(&in)
	if err == nil && !volumeName.MatchString(in.Name) {
		err = errors.New("A volume's name is lower case letters, digits, dots, dashes and underscores")
	}
	if err == nil && in.EnvironmentID == "" {
		if in.EnvironmentID = m.defaultServer(ctx); in.EnvironmentID == "" {
			err = errors.New("Choose the Docker server the volume is on; there is no Default Docker Server for Container Runtimes")
		}
	}
	if err == nil {
		err = m.mayUseServer(ctx, in.EnvironmentID)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO agent_volumes(id,workspace_id,name,description,environment_id,limit_mb,copy_to,used_bytes,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,0,$8,$8)`,
		id, in.WorkspaceID, in.Name, in.Description, in.EnvironmentID, in.LimitMB, in.CopyTo, platform.CurrentUser(r).Username); err != nil {
		if uniqueViolation(err) {
			platform.Error(w, 409, "A volume in this workspace already has that name")
			return
		}
		platform.Error(w, 500, "Could not save the volume")
		return
	}
	platform.Audit(m.DB, r, "agent.volume.create", id, "success")
	m.libraryChanged(ctx, volumesPath)
	v, _ := m.volumeNamed(ctx, in.WorkspaceID, in.Name)
	platform.JSON(w, 201, v)
}

// volumeOf reads the path's volume for a developer of its workspace: files
// in it may hold what an agent read, so members who only look around the
// workspace see the list and not the files.
func (m *Module) volumeOf(w http.ResponseWriter, r *http.Request) (AgentVolume, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return AgentVolume{}, false
	}
	v, err := scanVolume(m.DB.QueryRow(r.Context(), `SELECT `+volumeColumns+` FROM agent_volumes v WHERE v.id::text=$1`, r.PathValue("id")))
	if err != nil || workspaces.CallerRole(r.Context(), m.DB, v.WorkspaceID) == "" {
		platform.Error(w, 404, "Volume not found")
		return v, false
	}
	return v, workspaces.RequireDeveloper(w, r, m.DB, v.WorkspaceID)
}

func (m *Module) updateVolume(w http.ResponseWriter, r *http.Request) {
	v, ok := m.volumeOf(w, r)
	if !ok {
		return
	}
	var in AgentVolumeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkVolumeInput(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Name != "" && in.Name != v.Name || in.EnvironmentID != "" && in.EnvironmentID != v.EnvironmentID {
		platform.Error(w, 400, "A volume keeps its name and server; create another one instead")
		return
	}
	if in.Version == 0 {
		in.Version = v.Version
	}
	// Another folder starts with a full copy.
	tag, err := m.DB.Exec(r.Context(), `UPDATE agent_volumes SET description=$2,limit_mb=$3,copied=CASE WHEN copy_to=$4 THEN copied ELSE '' END,copy_error=CASE WHEN copy_to=$4 THEN copy_error ELSE '' END,copied_at=CASE WHEN copy_to=$4 THEN copied_at END,
 copy_to=$4,updated_by=$5,updated_at=now(),version=version+1 WHERE id=$1 AND version=$6`, v.ID, in.Description, in.LimitMB, in.CopyTo, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the volume")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone saved this volume meanwhile; open it again")
		return
	}
	platform.Audit(m.DB, r, "agent.volume.update", v.ID, "success")
	m.libraryChanged(r.Context(), volumesPath)
	v, _ = m.volumeNamed(r.Context(), v.WorkspaceID, v.Name)
	platform.JSON(w, 200, v)
}

func (m *Module) deleteVolume(w http.ResponseWriter, r *http.Request) {
	v, ok := m.volumeOf(w, r)
	if !ok {
		return
	}
	if v.InUse != "" {
		platform.Error(w, 409, "A run is using this volume; stop it or wait for it to end")
		return
	}
	ctx := r.Context()
	// force=1 forgets a volume whose server is gone; its files stay there.
	force := r.URL.Query().Get("force") == "1"
	if m.dockerServer(ctx, v.EnvironmentID) && m.Engine != nil {
		e, err := m.Engine(ctx, v.EnvironmentID)
		if err == nil {
			_, err = e.Call(ctx, "DELETE", "/volumes/"+url.PathEscape(dockerVolume(v.ID)), nil)
			e.Close()
		}
		if err != nil && !isNotFound(err) && !force {
			platform.Error(w, 502, "The volume could not be deleted on its server: "+err.Error())
			return
		}
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM agent_volumes WHERE id=$1`, v.ID); err != nil {
		platform.Error(w, 500, "Could not delete the volume")
		return
	}
	platform.Audit(m.DB, r, "agent.volume.delete", v.ID, "success")
	m.libraryChanged(ctx, volumesPath)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// volumePath cleans a path inside a volume.
func volumePath(p string) (string, error) {
	if strings.ContainsAny(p, "\\\x00\n") || len(p) > 1024 {
		return "", errors.New("Use a path inside the volume")
	}
	return strings.TrimPrefix(path.Clean("/"+p), "/"), nil
}

// inVolume runs a small script with the volume at /volume, read only.
func (m *Module) inVolume(ctx context.Context, v AgentVolume, script, target string, out io.Writer, after func(e *containers.Engine, client *http.Client, id string) error) error {
	if m.Engine == nil {
		return errors.New("Container runtimes are unavailable")
	}
	e, err := m.Engine(ctx, v.EnvironmentID)
	if err != nil {
		return fmt.Errorf("Server unavailable: %w", err)
	}
	defer e.Close()
	stream := *e.HTTP
	stream.Timeout = 0
	t := tool{Image: browseImage, Script: script, Env: []string{"TARGET=/volume/" + target}, Mounts: []mount{{Volume: dockerVolume(v.ID), Target: "/volume", ReadOnly: true}}, Label: "volume"}
	if after != nil {
		t.After = func(id string) error { return after(e, &stream, id) }
	}
	_, err = m.runTool(ctx, e, v.EnvironmentID, t, out)
	return err
}

// listScript prints each entry's kind, size, time and name, with NUL
// between entries, so a name can hold anything.
const listScript = `[ -d "$TARGET" ] || exit 3
cd "$TARGET" && find . -mindepth 1 -maxdepth 1 | head -n 2000 | while IFS= read -r f; do
 if [ -d "$f" ] && [ ! -L "$f" ]; then k=d; elif [ -f "$f" ] && [ ! -L "$f" ]; then k=f; else continue; fi
 printf '%s %s %s\0' "$k" "$(stat -c '%s %Y' "$f")" "${f#./}"
done > /work/list`

func parseList(raw []byte) []VolumeEntry {
	out := []VolumeEntry{}
	for _, line := range strings.Split(string(raw), "\x00") {
		f := strings.SplitN(line, " ", 4)
		if len(f) != 4 || !utf8.ValidString(f[3]) {
			continue
		}
		size, _ := strconv.ParseInt(f[1], 10, 64)
		at, _ := strconv.ParseInt(f[2], 10, 64)
		out = append(out, VolumeEntry{Name: f[3], Dir: f[0] == "d", Size: size, Modified: time.Unix(at, 0).UTC()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (m *Module) volumeFiles(w http.ResponseWriter, r *http.Request) {
	v, ok := m.volumeOf(w, r)
	if !ok {
		return
	}
	dir, err := volumePath(r.URL.Query().Get("path"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var raw []byte
	err = m.inVolume(ctx, v, listScript, dir, io.Discard, func(e *containers.Engine, client *http.Client, id string) error {
		var ok bool
		if raw, ok = readFile(ctx, e, client, id, "/work/list", 1<<20); !ok {
			return errors.New("The list was not written")
		}
		return nil
	})
	if err != nil {
		if strings.HasSuffix(err.Error(), "exited with status 3") {
			platform.Error(w, 404, "The volume has no such folder")
			return
		}
		platform.Error(w, 502, "Could not read the volume: "+err.Error())
		return
	}
	platform.Audit(m.DB, r, "agent.volume.browse", v.ID, "success")
	platform.JSON(w, 200, VolumeFiles{Path: dir, Entries: parseList(raw)})
}

func (m *Module) volumeFile(w http.ResponseWriter, r *http.Request) {
	v, ok := m.volumeOf(w, r)
	if !ok {
		return
	}
	file, err := volumePath(r.URL.Query().Get("path"))
	if err != nil || file == "" {
		platform.Error(w, 400, "Choose a file in the volume")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var body []byte
	// The file is copied first, so links in the volume lead nowhere else.
	err = m.inVolume(ctx, v, `[ -f "$TARGET" ] && [ ! -L "$TARGET" ] || exit 3
[ "$(stat -c %s "$TARGET")" -le `+strconv.Itoa(maxVolumeFile)+` ] || exit 4
cp "$TARGET" /work/file`, file, io.Discard, func(e *containers.Engine, client *http.Client, id string) error {
		var ok bool
		if body, ok = readFile(ctx, e, client, id, "/work/file", maxVolumeFile); !ok {
			return errors.New("The file could not be read")
		}
		return nil
	})
	switch {
	case err != nil && strings.HasSuffix(err.Error(), "exited with status 3"):
		platform.Error(w, 404, "The volume has no such file")
		return
	case err != nil && strings.HasSuffix(err.Error(), "exited with status 4"):
		platform.Error(w, 413, "The file is over 16 MB; have the run copy it to storage")
		return
	case err != nil:
		platform.Error(w, 502, "Could not read the volume: "+err.Error())
		return
	}
	platform.Audit(m.DB, r, "agent.volume.download", v.ID, "success")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(path.Base(file)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// --- Volumes and artifacts in runs ----------------------------------------

// volumeWait is how often a waiting run looks at its volume again.
var volumeWait = 2 * time.Second

// takeVolumes gives a run its volumes, waiting while other runs have them.
// done gives them back.
func (m *Module) takeVolumes(ctx context.Context, p payload, out io.Writer) ([]mount, []AgentVolume, func(), error) {
	none := func() {}
	if len(p.Settings.Volumes) == 0 {
		return nil, nil, none, nil
	}
	var mounts []mount
	var list []AgentVolume
	for _, s := range p.Settings.Volumes {
		v, err := m.volumeNamed(ctx, p.Workspace, s.Name)
		if err != nil {
			return nil, nil, none, err
		}
		if v.EnvironmentID != p.Settings.EnvironmentID {
			where := v.Environment
			if where == "" {
				where = "a server that is not connected any more"
			}
			return nil, nil, none, fmt.Errorf("Volume %s is on %s; run this there, or choose another volume", v.Name, where)
		}
		mounts = append(mounts, mount{Volume: dockerVolume(v.ID), Target: mountTarget(s.Path)})
		list = append(list, v)
	}
	// Every run takes its volumes in the same order, so two runs never
	// wait for each other.
	order := slices.Clone(list)
	sort.Slice(order, func(i, j int) bool { return order[i].ID < order[j].ID })
	done := func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(cleanup, `UPDATE agent_volumes SET job_id=NULL WHERE job_id::text=$1`, p.Job)
		m.libraryChanged(cleanup, volumesPath)
	}
	for _, v := range order {
		said := false
		for {
			tag, err := m.DB.Exec(ctx, `UPDATE agent_volumes v SET job_id=$2,last_used=now() WHERE v.id=$1
 AND (v.job_id IS NULL OR v.job_id=$2 OR NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id=v.job_id AND j.state='running'))`, v.ID, p.Job)
			if err != nil {
				done()
				if ctx.Err() != nil {
					return nil, nil, none, errors.New("Action stopped while it waited for volume " + v.Name)
				}
				return nil, nil, none, errors.New("Could not reserve volume " + v.Name)
			}
			if tag.RowsAffected() == 1 {
				break
			}
			var exists bool
			if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_volumes WHERE id=$1)`, v.ID).Scan(&exists) == nil && !exists {
				done()
				return nil, nil, none, fmt.Errorf("Volume %s was deleted", v.Name)
			}
			if !said {
				said = true
				fmt.Fprintf(out, "Waiting for volume %s; another run is using it.\n", v.Name)
			}
			select {
			case <-ctx.Done():
				done()
				return nil, nil, none, errors.New("Action stopped while it waited for volume " + v.Name)
			case <-time.After(volumeWait):
			}
		}
	}
	// Sizes are read once the volumes are this run's: the run before may
	// have filled one.
	for i, v := range list {
		now, err := m.volumeNamed(ctx, p.Workspace, v.Name)
		if err != nil {
			done()
			return nil, nil, none, err
		}
		list[i] = now
		if now.LimitMB > 0 && now.UsedBytes != nil && *now.UsedBytes >= int64(now.LimitMB)<<20 {
			done()
			return nil, nil, none, fmt.Errorf("Volume %s is full: it holds %d MB of its %d MB. Raise its limit in the Agent Library", now.Name, *now.UsedBytes>>20, now.LimitMB)
		}
		fmt.Fprintf(out, "Volume %s: %s\n", now.Name, mounts[i].Target)
	}
	m.libraryChanged(ctx, volumesPath)
	return mounts, list, done, nil
}

// folderArchive is a tar of empty folders anyone in the container may
// write to.
func folderArchive(folders []string) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, f := range folders {
		_ = tw.WriteHeader(&tar.Header{Name: strings.Trim(f, "/") + "/", Typeflag: tar.TypeDir, Mode: 0o777, ModTime: time.Now()})
	}
	_ = tw.Close()
	return buf.Bytes()
}

// openMounts lets the run's user write to its volumes. A container with a
// read-only root takes no files outside its volumes, so another one, never
// started, opens them there.
func (m *Module) openMounts(ctx context.Context, e *containers.Engine, client *http.Client, id, image string, mounts []mount, readOnly bool) error {
	if len(mounts) == 0 {
		return nil
	}
	targets := []string{}
	for _, mt := range mounts {
		targets = append(targets, mt.Target)
	}
	if readOnly {
		b, err := e.Call(ctx, "POST", "/containers/create", map[string]any{"Image": image, "Entrypoint": []string{"true"},
			"Labels": map[string]string{"wemanageit.deps": "volume"}, "HostConfig": map[string]any{"Mounts": mountsConfig(mounts)}})
		if err != nil {
			return fmt.Errorf("Could not prepare the volumes: %w", err)
		}
		var created struct{ ID string }
		if json.Unmarshal(b, &created) != nil || created.ID == "" {
			return errors.New("Docker did not return the container")
		}
		id = created.ID
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _ = e.Call(cleanup, "DELETE", "/containers/"+id+"?force=true", nil)
		}()
	}
	res, err := request(ctx, e, client, "PUT", "/containers/"+id+"/archive?path=%2F", "application/x-tar", bytes.NewReader(folderArchive(targets)))
	if err != nil {
		return fmt.Errorf("Could not prepare the volumes: %w", err)
	}
	res.Body.Close()
	return nil
}

// copyOut unpacks a folder of a finished container into dir: regular files
// only, up to the storage limits. A folder that is not there is empty.
func copyOut(ctx context.Context, e *containers.Engine, client *http.Client, id, folder, dir string, skip []string) (int, error) {
	res, err := request(ctx, e, client, "GET", "/containers/"+id+"/archive?path="+url.QueryEscape(folder), "", nil)
	if err != nil {
		if isNotFound(err) {
			return 0, nil
		}
		return 0, err
	}
	defer res.Body.Close()
	return unpack(tar.NewReader(res.Body), dir, skip)
}

func unpack(tr *tar.Reader, dir string, skip []string) (int, error) {
	files, total := 0, int64(0)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return files, errors.New("The files could not be read")
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			continue
		}
		// The archive starts with the folder's own name.
		_, rel, ok := strings.Cut(strings.TrimPrefix(path.Clean("/"+h.Name), "/"), "/")
		if !ok || rel == "" || strings.ContainsAny(rel, "\\\x00") || len(rel) > 700 {
			continue
		}
		if slices.ContainsFunc(strings.Split(rel, "/"), func(s string) bool { return slices.Contains(skip, s) }) {
			continue
		}
		if total += h.Size; total > maxCopyBytes || files >= maxCopyFiles {
			return files, errors.New("The files are over 1 GiB or 10,000 files")
		}
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err = os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return files, err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return files, err
		}
		_, err = io.Copy(f, io.LimitReader(tr, h.Size))
		f.Close()
		if err != nil {
			return files, err
		}
		files++
	}
}

// volumeSizes asks the server how much each of the run's volumes holds.
func volumeSizes(ctx context.Context, e *containers.Engine) map[string]int64 {
	out := map[string]int64{}
	b, err := e.Call(ctx, "GET", "/system/df?type=volume", nil)
	if err != nil {
		return out
	}
	var df struct {
		Volumes []struct {
			Name      string
			UsageData *struct{ Size int64 }
		}
	}
	_ = json.Unmarshal(b, &df)
	for _, v := range df.Volumes {
		if v.UsageData != nil && v.UsageData.Size >= 0 {
			out[v.Name] = v.UsageData.Size
		}
	}
	return out
}

// afterVolumes measures the run's volumes and copies those that have a
// storage folder. A copy that fails is shown on the volume and in the
// output; the run's own outcome stays.
func (m *Module) afterVolumes(ctx context.Context, e *containers.Engine, client *http.Client, id string, p payload, list []AgentVolume, mounts []mount, out io.Writer) {
	if len(list) == 0 {
		return
	}
	// A stopped run's files are kept too.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	sizes := volumeSizes(ctx, e)
	for i, v := range list {
		if n, ok := sizes[dockerVolume(v.ID)]; ok {
			_, _ = m.DB.Exec(ctx, `UPDATE agent_volumes SET used_bytes=$2 WHERE id=$1`, v.ID, n)
			if v.LimitMB > 0 && n >= int64(v.LimitMB)<<20 {
				fmt.Fprintf(out, "Volume %s is full (%d of %d MB); the next run will not start until its limit is raised.\n", v.Name, n>>20, v.LimitMB)
			}
		}
		if v.CopyTo == "" {
			continue
		}
		saved, removed, err := m.copyVolume(ctx, e, client, id, p, v, mounts[i].Target)
		if err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE agent_volumes SET copy_error=$2 WHERE id=$1`, v.ID, err.Error())
			fmt.Fprintf(out, "Volume %s was not copied to storage: %s\n", v.Name, err)
			continue
		}
		fmt.Fprintf(out, "Volume %s copied to %s/: %d file(s) written, %d removed.\n", v.Name, v.CopyTo, saved, removed)
	}
	m.libraryChanged(ctx, volumesPath)
}

func (m *Module) copyVolume(ctx context.Context, e *containers.Engine, client *http.Client, id string, p payload, v AgentVolume, target string) (int, int, error) {
	if m.Volumes == nil {
		return 0, 0, errors.New("workspace storage is not available")
	}
	store, err := m.Volumes(ctx, p.Workspace, p.UserID, p.Job)
	if err != nil {
		return 0, 0, err
	}
	dir, err := os.MkdirTemp("", "wmi-volume-*")
	if err != nil {
		return 0, 0, err
	}
	defer os.RemoveAll(dir)
	if _, err = copyOut(ctx, e, client, id, target, dir, uncopied); err != nil {
		return 0, 0, err
	}
	var raw string
	before := map[string]string{}
	_ = m.DB.QueryRow(ctx, `SELECT copied FROM agent_volumes WHERE id=$1`, v.ID).Scan(&raw)
	_ = json.Unmarshal([]byte(raw), &before)
	after, saved, removed, err := store.Copy(ctx, v.CopyTo, dir, before)
	if err != nil {
		return saved, removed, err
	}
	b, _ := json.Marshal(after)
	_, err = m.DB.Exec(ctx, `UPDATE agent_volumes SET copied=$2,copied_at=now(),copy_error='' WHERE id=$1 AND copy_to=$3`, v.ID, string(b), v.CopyTo)
	return saved, removed, err
}

// keepArtifacts copies the files a run left in dir to storage and records
// them.
func (m *Module) keepArtifacts(ctx context.Context, p payload, dir string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	if m.Volumes == nil {
		return errors.New("Artifacts need workspace storage, which is not available")
	}
	store, err := m.Volumes(ctx, p.Workspace, p.UserID, p.Job)
	if err != nil {
		return err
	}
	folder := p.Settings.Artifacts.To + "/" + p.Job
	after, _, _, err := store.Copy(ctx, folder, dir, nil)
	if err != nil {
		return fmt.Errorf("The artifacts could not be copied to storage: %w", err)
	}
	if len(after) == 0 {
		fmt.Fprintln(out, "The run left no artifacts.")
		return nil
	}
	list := []Artifact{}
	for _, name := range sortedKeys(after) {
		if len(list) == maxListed {
			break
		}
		a := Artifact{Key: folder + "/" + name}
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			a.Size = info.Size()
		}
		list = append(list, a)
	}
	raw, _ := json.Marshal(list)
	_, _ = m.DB.Exec(ctx, `UPDATE action_results SET artifacts=$2 WHERE job_id::text=$1`, p.Job, raw)
	fmt.Fprintf(out, "Artifacts copied to %s/: %d file(s).\n", folder, len(after))
	return nil
}

// Artifacts are the files a run left in storage.
func (m *Module) Artifacts(ctx context.Context, jobID string) []Artifact {
	var raw []byte
	out := []Artifact{}
	if m.DB.QueryRow(ctx, `SELECT artifacts FROM action_results WHERE job_id::text=$1`, jobID).Scan(&raw) == nil && raw != nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}
