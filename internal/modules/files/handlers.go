package files

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// write stores an upload or an edit: the request body is the file's new
// content (at most hostinfo.MaxUploadBytes); path, and optionally mode,
// create (refuse to replace) and expect (the SHA-256 the editor opened)
// are query parameters. It is staged on Core first, so the agent can fetch
// it as its task's artifact.
func (m *Module) write(w http.ResponseWriter, r *http.Request, be backend, target string) {
	q := r.URL.Query()
	p, err := changeable(q.Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	c := hostinfo.Change{Mode: q.Get("mode"), Expect: q.Get("expect"), Create: q.Get("create") == "1"}
	tmp, err := os.CreateTemp("", "wmi-files-")
	if err != nil {
		platform.Error(w, 500, "Could not stage the file")
		return
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(r.Body, hostinfo.MaxUploadBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		platform.Error(w, 400, "Upload interrupted")
		return
	}
	if n > hostinfo.MaxUploadBytes {
		platform.Error(w, 413, fmt.Sprintf("File exceeds the %d MiB upload limit", hostinfo.MaxUploadBytes>>20))
		return
	}
	action := "files.upload"
	if c.Expect != "" {
		action = "files.edit"
	}
	entry, err := be.change(r.Context(), "write", p, c, tmp.Name())
	m.audit(r, action, target, p, err, map[string]any{"bytes": n})
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, Changed{Entry: entry})
}

// ChangeInput is a change other than a write.
type ChangeInput struct {
	// Action is mkdir, rename, delete or chmod.
	Action string `json:"action"`
	Path   string `json:"path"`
	// Target is a rename's new path.
	Target string `json:"target,omitempty"`
	// Mode is octal (0644): chmod's permissions, or a new folder's.
	Mode string `json:"mode,omitempty"`
	// Recursive lets delete remove a folder with everything in it.
	Recursive bool `json:"recursive,omitempty"`
	// Overwrite lets rename replace an existing target.
	Overwrite bool `json:"overwrite,omitempty"`
}

// Changed is the changed file or folder; nil after a delete.
type Changed struct {
	Entry *hostinfo.Entry `json:"entry"`
}

var changeActions = []string{"mkdir", "rename", "delete", "chmod"}

func (m *Module) change(w http.ResponseWriter, r *http.Request, be backend, target string) {
	var in ChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(changeActions, in.Action) {
		platform.Error(w, 400, "Action must be mkdir, rename, delete or chmod")
		return
	}
	p, err := changeable(in.Path)
	if err != nil {
		fail(w, err)
		return
	}
	c := hostinfo.Change{Target: in.Target, Mode: in.Mode, Recursive: in.Recursive, Overwrite: in.Overwrite}
	details := map[string]any{}
	switch in.Action {
	case "rename":
		details["target"], details["overwrite"] = in.Target, in.Overwrite
	case "delete":
		details["recursive"] = in.Recursive
	case "chmod", "mkdir":
		details["mode"] = in.Mode
	}
	entry, err := be.change(r.Context(), in.Action, p, c, "")
	m.audit(r, "files."+in.Action, target, p, err, details)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, Changed{Entry: entry})
}

// audit records a change or download in Activity: the server (agent:<id>
// or sftp:<id>) and path as the resource, failures with their reason.
func (m *Module) audit(r *http.Request, action, target, p string, err error, details map[string]any) {
	outcome := "success"
	if err != nil {
		outcome = "failed"
		details["error"] = err.Error()
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, action, target+":"+p, outcome, details))
}
