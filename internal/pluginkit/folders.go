package pluginkit

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"wemanageit/internal/hostinfo"
)

// Plugin API 20 adds folders a connection names on a server, and tools:
//
//   - connection.folders with host `files`: ctx.files.list, read and write
//     work on one folder, or one file, that an administrator typed into the
//     connection, on the server the connection chose, through that server's
//     agent. A write needs a person's guarded action with the folder's own
//     right, only touches names with the folder's extensions and prefix, and
//     replaces the file whole or not at all. Nothing is ever deleted.
//   - contributes.tools: read handlers the assistant, MCP clients and
//     `wmi plugin tool` may run by name (tools.go).

// Folder is a folder, or with File one file, on a server that a
// connection names and the plugin's handlers may use through ctx.files.
type Folder struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Server is the connection's agent field naming the server, and Path
	// the text field holding the absolute path there.
	Server string `json:"server"`
	Path   string `json:"path"`
	// File says Path names one file rather than a folder.
	File bool `json:"file,omitempty"`
	// Extensions are the file names a handler sees, such as ".yml".
	Extensions []string `json:"extensions"`
	// Write is the plugin right whose guarded actions may write here; a
	// folder without it is only read.
	Write string `json:"write,omitempty"`
	// Prefix starts the names a write may use, so a plugin never touches
	// files people wrote. Needed for a folder that is written.
	Prefix string `json:"prefix,omitempty"`
}

var (
	folderID   = regexp.MustCompile(`^[a-z][a-zA-Z0-9]{0,31}$`)
	folderExt  = regexp.MustCompile(`^\.[a-z0-9]{1,10}$`)
	folderPref = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}[a-z0-9-]$`)
	folderName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
)

// FolderOf finds a declared folder.
func (m *Manifest) FolderOf(id string) (Folder, bool) {
	if m.API < 20 {
		return Folder{}, false
	}
	for _, f := range m.Connection.Folders {
		if f.ID == id {
			return f, true
		}
	}
	return Folder{}, false
}

// systemFolders are paths no plugin folder may be, or be inside of, besides
// those the agent refuses anyway (hostinfo.CheckFolder, which it applies
// again to where the path really leads).
var systemFolders = []string{"/root/.config", "/lib32", "/lib64"}

// CleanFolderPath checks a path an administrator typed for a folder.
func CleanFolderPath(f Folder, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\x00\n\r") {
		return "", fmt.Errorf("%s must be an absolute path on the server, such as /srv/app/config", f.Label)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." || seg == "." {
			return "", fmt.Errorf("%s may not contain . or .. segments", f.Label)
		}
	}
	p := path.Clean(raw)
	folder := p
	if f.File {
		folder = path.Dir(p)
		if !slices.Contains(f.Extensions, path.Ext(p)) || !folderName.MatchString(path.Base(p)) {
			return "", fmt.Errorf("%s must name a file ending in %s", f.Label, strings.Join(f.Extensions, " or "))
		}
	}
	if err := hostinfo.CheckFolder(folder); err != nil {
		return "", fmt.Errorf("%s: %w", f.Label, err)
	}
	if s := hostinfo.PrivatePath(p); s != "" {
		return "", fmt.Errorf("%s may not be in %s", f.Label, s)
	}
	for _, s := range systemFolders {
		if folder == s || strings.HasPrefix(folder, s+"/") {
			return "", fmt.Errorf("%s may not be in %s", f.Label, s)
		}
	}
	return p, nil
}

// FileIn is the full path of name in a folder at p, checked against what
// the folder allows; write says it is about to be written. For a one-file
// folder name is empty.
func (f Folder) FileIn(p, name string, write bool) (string, error) {
	if write && f.Write == "" {
		return "", fmt.Errorf("%s is only read", f.Label)
	}
	if f.File {
		if name != "" {
			return "", fmt.Errorf("%s is one file, so it takes no name", f.Label)
		}
		return p, nil
	}
	if !folderName.MatchString(name) || !slices.Contains(f.Extensions, path.Ext(name)) {
		return "", fmt.Errorf("%q is not a file %s holds: names end in %s", name, f.Label, strings.Join(f.Extensions, " or "))
	}
	if write && !strings.HasPrefix(name, f.Prefix) {
		return "", fmt.Errorf("the plugin may only write files whose names start with %s", f.Prefix)
	}
	return path.Join(p, name), nil
}

// CheckFolders refuses connection values that name a folder no plugin may
// use.
func (m *Manifest) CheckFolders(values map[string]string) error {
	if m.API < 20 {
		return nil
	}
	for _, f := range m.Connection.Folders {
		if v := strings.TrimSpace(values[f.Path]); v != "" {
			if _, err := CleanFolderPath(f, v); err != nil {
				return err
			}
			if strings.TrimSpace(values[f.Server]) == "" {
				return fmt.Errorf("%s is on a server, so choose the server too", f.Label)
			}
			if in := m.Nested(f, values); in != "" {
				return fmt.Errorf("%s is inside %s, which the plugin may change: choose a folder outside it", f.Label, in)
			}
		}
	}
	return nil
}

// Nested is the label of another folder of the connection, on the same
// server, that a folder lies inside of and the plugin may write to. Whoever
// writes there can put a link to any place of the server where the folder
// was.
func (m *Manifest) Nested(f Folder, values map[string]string) string {
	p, err := CleanFolderPath(f, values[f.Path])
	if err != nil {
		return ""
	}
	for _, o := range m.Connection.Folders {
		if o.Write == "" || o.File || strings.TrimSpace(values[o.Server]) != strings.TrimSpace(values[f.Server]) {
			continue
		}
		if at, err := CleanFolderPath(o, values[o.Path]); err == nil && strings.HasPrefix(p, strings.TrimSuffix(at, "/")+"/") {
			return o.Label
		}
	}
	return ""
}

// folderProblems checks connection.folders.
func (m *Manifest) folderProblems(conn map[string]Field, bad func(string, ...any)) {
	list := m.Connection.Folders
	if len(list) == 0 {
		if m.HostAllowed("files") {
			bad("host files needs connection.folders")
		}
		return
	}
	if m.API < 20 {
		bad("connection.folders needs api 20")
	}
	if !m.HostAllowed("files") {
		bad("connection.folders needs host files")
	}
	if len(list) > 8 {
		bad("connection.folders: up to 8")
	}
	seen := map[string]bool{}
	for _, f := range list {
		w := fmt.Sprintf("folder %q", f.ID)
		if !folderID.MatchString(f.ID) || seen[f.ID] {
			bad("%s: ids are unique, start with a lowercase letter and use letters and digits", w)
		}
		seen[f.ID] = true
		if l := strings.TrimSpace(f.Label); l == "" || len(l) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		if s, ok := conn[f.Server]; !ok || s.Type != "agent" {
			bad("%s: server names an agent field of the connection", w)
		}
		p, ok := conn[f.Path]
		if !ok || p.Type != "text" {
			bad("%s: path names a text field of the connection", w)
		}
		if len(f.Extensions) == 0 || len(f.Extensions) > 5 {
			bad("%s: list 1 to 5 extensions", w)
		}
		for _, e := range f.Extensions {
			if !folderExt.MatchString(e) {
				bad("%s: extension %q is a dot and lowercase letters or digits", w, e)
			}
		}
		if f.Prefix != "" && (f.File || !folderPref.MatchString(f.Prefix)) {
			bad("%s: prefix is 3 to 32 lowercase letters, digits and hyphens, for a folder", w)
		}
		if f.Write == "" {
			continue
		}
		if _, ok := m.RightOf(f.Write); !ok {
			bad("%s: write names one of the plugin's rights", w)
		}
		if !f.File && f.Prefix == "" {
			bad("%s: a folder that is written needs a prefix", w)
		}
		// Whoever may edit the connection could otherwise aim a write
		// someone else is allowed to make at another file.
		if ok && len(p.Guards) == 0 {
			bad("%s: guard the field %s, since it decides what is written", w, f.Path)
		}
		if s, ok := conn[f.Server]; ok && len(s.Guards) == 0 {
			bad("%s: guard the field %s, since it decides where it is written", w, f.Server)
		}
	}
}

// folderGrants names what connection.folders asks consent for: reading
// each folder, and writing it. Everything that decides which files those are
// is in the name (the fields that say where, one file or a folder, the
// extensions, the right and the prefix), so an update that changes any of it
// asks again.
func (m *Manifest) folderGrants() []string {
	out := []string{}
	if m.API < 20 {
		return out
	}
	for _, f := range m.Connection.Folders {
		kind := "folder"
		if f.File {
			kind = "file"
		}
		ext := slices.Clone(f.Extensions)
		slices.Sort(ext)
		out = append(out, "folder:"+f.ID+":"+kind+" at="+f.Server+"/"+f.Path+" names="+strings.Join(slices.Compact(ext), "+"))
		if f.Write != "" {
			out = append(out, "folder:"+f.ID+":write right="+f.Write+" prefix="+f.Prefix)
		}
	}
	return out
}
