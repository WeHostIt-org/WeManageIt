package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const foldersManifest = `{"id":"dev.example.proxy","name":"Proxy","version":"1.0.0","publisher":"Example","summary":"API 20 fixture","category":"other","license":"MIT","api":20,
 "host":["files"],
 "rights":[{"id":"write","label":"Change","description":"Change the proxy."}],
 "connection":{"multiple":true,"fields":[
   {"id":"server","label":"Server","type":"agent","guards":["apply"]},
   {"id":"folder","label":"Folder","type":"text","guards":["apply"]},
   {"id":"allow","label":"Allow Changes","type":"boolean"}],
  "folders":[{"id":"dynamic","label":"Folder","server":"server","path":"folder","extensions":[".yml",".yaml"],"write":"write","prefix":"wemanageit"}]},
 "egress":[],
 "handlers":{"list":{"file":"main.ts","export":"list","mode":"read"},
   "apply":{"file":"main.ts","export":"apply","mode":"write","label":"Apply","right":"write","enabledBy":"allow","change":true}},
 "page":{"title":"Proxy","tabs":[{"id":"main","label":"Main","sections":[{"type":"facts","source":"list","items":[{"key":"a","label":"A"}]}]}]},
 "contributes":{"tools":[{"id":"explain","label":"Explain","description":"Says which route answers.","handler":"list","inputs":[{"id":"url","label":"Address","type":"text","required":true},{"id":"n","label":"N","type":"number"},{"id":"deep","label":"Deep","type":"boolean"}]}]}}`

// TestFoldersManifest: folders and tools need API 20; a written folder
// needs a right, a prefix and guarded fields; tools are read handlers.
func TestFoldersManifest(t *testing.T) {
	files := map[string]bool{"main.ts": true}
	load := func(edit func(m *Manifest)) *Manifest {
		var m Manifest
		if err := json.Unmarshal([]byte(foldersManifest), &m); err != nil {
			t.Fatal(err)
		}
		if edit != nil {
			edit(&m)
		}
		return &m
	}
	m := load(nil)
	if p := m.Problems(files); len(p) != 0 {
		t.Fatalf("valid: %v", p)
	}
	for _, g := range []string{"host:files", "folder:dynamic:folder at=server/folder names=.yaml+.yml", "folder:dynamic:write right=write prefix=wemanageit", "tool:explain"} {
		if !slices.Contains(m.Grants(), g) {
			t.Errorf("no grant %s in %v", g, m.Grants())
		}
	}
	for name, c := range map[string]struct {
		edit func(m *Manifest)
		want string
	}{
		"older api":        {func(m *Manifest) { m.API = 17 }, "connection.folders needs api 20"},
		"older api tools":  {func(m *Manifest) { m.API = 17 }, "contributes.tools needs api 20"},
		"guarded read":     {func(m *Manifest) { m.Connection.Fields[1].Guards = []string{"apply", "list"} }, "is not one"},
		"no host":          {func(m *Manifest) { m.Host = nil }, "needs host files"},
		"host alone":       {func(m *Manifest) { m.Connection.Folders = nil }, "needs connection.folders"},
		"no prefix":        {func(m *Manifest) { m.Connection.Folders[0].Prefix = "" }, "needs a prefix"},
		"short prefix":     {func(m *Manifest) { m.Connection.Folders[0].Prefix = "a" }, "prefix is 3 to 32"},
		"unguarded path":   {func(m *Manifest) { m.Connection.Fields[1].Guards = nil }, "guard the field folder"},
		"unguarded server": {func(m *Manifest) { m.Connection.Fields[0].Guards = nil }, "guard the field server"},
		"unknown right":    {func(m *Manifest) { m.Connection.Folders[0].Write = "nope" }, "one of the plugin's rights"},
		"not an agent":     {func(m *Manifest) { m.Connection.Folders[0].Server = "folder" }, "names an agent field"},
		"no extension":     {func(m *Manifest) { m.Connection.Folders[0].Extensions = nil }, "1 to 5 extensions"},
		"bad extension":    {func(m *Manifest) { m.Connection.Folders[0].Extensions = []string{"/x"} }, "is a dot and"},
		"write tool":       {func(m *Manifest) { m.Contributes.Tools[0].Handler = "apply" }, "read"},
		"secret input":     {func(m *Manifest) { m.Contributes.Tools[0].Inputs[0].Type = "secret" }, "inputs are text"},
		"no description":   {func(m *Manifest) { m.Contributes.Tools[0].Description = " " }, "description is required"},
	} {
		if p := load(c.edit).Problems(files); !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, c.want) }) {
			t.Errorf("%s: %v, want %q", name, p, c.want)
		}
	}
}

// TestGuardedJobs: from API 20 a guarded field may name a job.
func TestGuardedJobs(t *testing.T) {
	for api, ok := range map[int]bool{17: false, 19: false, 20: true} {
		var m Manifest
		if err := json.Unmarshal([]byte(foldersManifest), &m); err != nil {
			t.Fatal(err)
		}
		h := m.Handlers["apply"]
		h.Mode = "job"
		m.Handlers["apply"], m.API = h, api
		refused := slices.ContainsFunc(m.Problems(map[string]bool{"main.ts": true}), func(s string) bool { return strings.Contains(s, "guards names write handlers") })
		if refused == ok {
			t.Errorf("api %d: refused %v", api, refused)
		}
	}
}

// TestGuardedDefaults: from API 20 a new connection that keeps a guarded
// field's default needs no guard; any other value, and any change to a saved
// connection, still does.
func TestGuardedDefaults(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(foldersManifest), &m); err != nil {
		t.Fatal(err)
	}
	m.Connection.Fields[1].Default = "/etc/proxy"
	for name, c := range map[string]struct {
		api      int
		old, new map[string]string
		guarded  bool
	}{
		"new, default":      {20, nil, map[string]string{"folder": "/etc/proxy"}, false},
		"new, other value":  {20, nil, map[string]string{"folder": "/srv"}, true},
		"new, both":         {20, nil, map[string]string{"folder": "/etc/proxy", "server": "a"}, true},
		"saved, to default": {20, map[string]string{"folder": "/srv"}, map[string]string{"folder": "/etc/proxy"}, true},
		"saved, emptied":    {20, map[string]string{"folder": "/etc/proxy"}, map[string]string{"folder": ""}, true},
		"older api":         {17, nil, map[string]string{"folder": "/etc/proxy"}, true},
	} {
		m.API = c.api
		if got := m.ChangedFieldGuard(c.old, c.new) != nil; got != c.guarded {
			t.Errorf("%s: guarded %v, want %v", name, got, c.guarded)
		}
	}
}

// TestFolderPaths: a folder is one of the administrator's own, never the
// system's, and a handler's file name never leaves it.
func TestFolderPaths(t *testing.T) {
	f := Folder{ID: "dynamic", Label: "Folder", Extensions: []string{".yml"}, Write: "write", Prefix: "wemanageit"}
	for _, bad := range []string{"", "srv/x", "/", "/etc", "/etc/ssh", "/etc/ssh/x", "/proc/1", "/sys", "/dev/shm", "/usr/lib", "/srv/../etc/ssh", "/srv/./x", "/srv\\x", "/srv/x\n/y", "/var/lib/docker/volumes"} {
		if p, err := CleanFolderPath(f, bad); err == nil {
			t.Errorf("%q gave %q", bad, p)
		}
	}
	if p, err := CleanFolderPath(f, " /etc/traefik/dynamic/ "); err != nil || p != "/etc/traefik/dynamic" {
		t.Fatalf("%q %v", p, err)
	}
	one := Folder{ID: "static", Label: "File", File: true, Extensions: []string{".yml"}, Write: "write"}
	for _, bad := range []string{"/etc/traefik", "/traefik.yml", "/etc/passwd", "/etc/traefik/traefik.toml", "/etc/passwd.yml", "/etc/ssh/a.yml", "/srv/.yml"} {
		if p, err := CleanFolderPath(one, bad); err == nil {
			t.Errorf("file %q gave %q", bad, p)
		}
	}
	if p, err := CleanFolderPath(one, "/etc/traefik/traefik.yml"); err != nil || p != "/etc/traefik/traefik.yml" {
		t.Fatalf("%q %v", p, err)
	}
	for _, bad := range []string{"", "../x.yml", "a/b.yml", ".hidden.yml", "x.toml", "x.yml ", "x.yml.bak"} {
		if p, err := f.FileIn("/srv/d", bad, false); err == nil {
			t.Errorf("name %q gave %q", bad, p)
		}
	}
	if _, err := f.FileIn("/srv/d", "people.yml", true); err == nil {
		t.Error("wrote a file without the prefix")
	}
	if p, err := f.FileIn("/srv/d", "people.yml", false); err != nil || p != "/srv/d/people.yml" {
		t.Fatalf("read %q %v", p, err)
	}
	if p, err := f.FileIn("/srv/d", "wemanageit.yml", true); err != nil || p != "/srv/d/wemanageit.yml" {
		t.Fatalf("write %q %v", p, err)
	}
	if _, err := one.FileIn("/etc/traefik/traefik.yml", "other.yml", false); err == nil {
		t.Error("a one-file folder took a name")
	}
	readOnly := f
	readOnly.Write = ""
	if _, err := readOnly.FileIn("/srv/d", "wemanageit.yml", true); err == nil {
		t.Error("wrote a read-only folder")
	}
}

// TestToolInput: only declared inputs of their type reach the handler.
func TestToolInput(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(foldersManifest), &m); err != nil {
		t.Fatal(err)
	}
	tool, ok := m.ToolOf("explain")
	if !ok {
		t.Fatal("no tool")
	}
	got, err := tool.CheckInput(map[string]any{"url": "https://app.example.com", "n": "3", "deep": "true"})
	if err != nil || got["n"] != 3.0 || got["deep"] != true {
		t.Fatalf("%v %v", got, err)
	}
	for name, in := range map[string]map[string]any{
		"missing":     {},
		"unknown":     {"url": "x", "other": "y"},
		"not text":    {"url": map[string]any{"a": 1}},
		"not number":  {"url": "x", "n": "three"},
		"half number": {"url": "x", "n": "3x"},
		"not boolean": {"url": "x", "deep": "maybe"},
		"too long":    {"url": strings.Repeat("x", 2001)},
	} {
		if out, err := tool.CheckInput(in); err == nil {
			t.Errorf("%s: %v", name, out)
		}
	}
	m.API = 17
	if _, ok := m.ToolOf("explain"); ok {
		t.Error("an older API has tools")
	}
}

// TestFolderAndDefaultConsent: an update that changes what a folder grant
// covers, or a guarded field's default, asks for consent again.
func TestFolderAndDefaultConsent(t *testing.T) {
	load := func() *Manifest {
		var m Manifest
		if err := json.Unmarshal([]byte(foldersManifest), &m); err != nil {
			t.Fatal(err)
		}
		m.Connection.Fields[1].Default = "/etc/proxy"
		return &m
	}
	before := load().Grants()
	for name, edit := range map[string]func(*Manifest){
		"extensions":      func(m *Manifest) { m.Connection.Folders[0].Extensions = []string{".yml", ".yaml", ".key"} },
		"prefix":          func(m *Manifest) { m.Connection.Folders[0].Prefix = "other" },
		"one file":        func(m *Manifest) { m.Connection.Folders[0].File = true },
		"right":           func(m *Manifest) { m.Connection.Folders[0].Write = "read" },
		"path field":      func(m *Manifest) { m.Connection.Folders[0].Path = "elsewhere" },
		"server field":    func(m *Manifest) { m.Connection.Folders[0].Server = "elsewhere" },
		"guarded default": func(m *Manifest) { m.Connection.Fields[1].Default = "/etc/other" },
	} {
		m := load()
		edit(m)
		asks := false
		for _, g := range m.Grants() {
			asks = asks || !slices.Contains(before, g)
		}
		if !asks {
			t.Errorf("%s: changed without asking", name)
		}
	}
	// The order extensions are listed in changes nothing.
	m := load()
	slices.Reverse(m.Connection.Folders[0].Extensions)
	if !slices.Equal(m.Grants(), before) {
		t.Errorf("%v vs %v", m.Grants(), before)
	}
}
