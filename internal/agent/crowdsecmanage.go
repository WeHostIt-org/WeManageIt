package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
)

// CrowdSec hub and configuration management (CS4). Everything the agent
// runs here is a fixed program with fixed or validated arguments, each its
// own argument (cscli for the hub, crowdsec -t for CrowdSec's own
// configuration test, systemctl or Docker's API to reload); every file it
// reads or writes is a fixed name or a validated name in a fixed directory
// of /etc/crowdsec (crowdsecconf.Class), reached on the host through an
// idsDir (no symlink is ever followed) and in a container through Docker's
// archive API. YAML it writes comes from Core's template renderer or from
// a backup Core sealed; it checks that it parses before writing it.

// Limits.
const (
	csFileMax      = 4 << 20
	csDirMax       = 200
	csCatalogMax   = 6000
	csInspectMax   = 20
	csDatabaseMax  = 48 << 20
	csHealthTries  = 6
	csHealthPause  = 5 * time.Second
	csDatabaseRoot = "/var/lib/crowdsec/"
)

var errCSMissing = errors.New("missing")

// csFiles reads and writes CrowdSec's files. dir is an absolute path made
// of constants and validated names; name a single validated component.
type csFiles interface {
	read(dir, name string, max int64) ([]byte, error)
	list(dir string, max int) ([]string, error)
	write(dir, name string, b []byte, perm uint32) error
	remove(dir, name string) error
}

// csEngine is CrowdSec where it runs; tests replace it.
type csEngine struct {
	mode     string
	cscli    f2bRun
	crowdsec f2bRun
	files    csFiles
	reload   func(ctx context.Context) error
	stop     func(ctx context.Context) error
	start    func(ctx context.Context) error
	running  func(ctx context.Context) bool
	sleep    func(time.Duration)
}

// crowdsecEngine finds CrowdSec for managing it: on the host (-host-root
// with cscli) or in the first running container whose image is named
// crowdsec.
func (c *Client) crowdsecEngine(ctx context.Context) (*csEngine, string) {
	if root := c.config.HostRoot; root != "" && hostBinary(root, "cscli") {
		e := &csEngine{mode: "host", cscli: c.hostTool(root, "cscli", crowdsecMaxOutput), files: hostCSFiles{root: root}, sleep: time.Sleep}
		if hostBinary(root, "crowdsec") {
			e.crowdsec = c.hostTool(root, "crowdsec", 1<<20)
		}
		systemctl := func(ctx context.Context, args ...string) error {
			_, err := c.hostCommand(ctx, "systemctl", args...)
			return err
		}
		e.reload = func(ctx context.Context) error {
			if err := systemctl(ctx, "reload", "crowdsec"); err != nil {
				return systemctl(ctx, "kill", "--signal=SIGHUP", "--kill-whom=main", "crowdsec")
			}
			return nil
		}
		e.stop = func(ctx context.Context) error { return systemctl(ctx, "stop", "crowdsec") }
		e.start = func(ctx context.Context) error { return systemctl(ctx, "start", "crowdsec") }
		e.running = func(ctx context.Context) bool {
			out, err := c.hostCommand(ctx, "systemctl", "is-active", "crowdsec")
			return err == nil && strings.TrimSpace(out) == "active"
		}
		return e, ""
	}
	if id, name, ok := c.toolContainer(ctx, "crowdsec"); ok {
		e := &csEngine{mode: "container:" + name, cscli: c.containerTool(id, "cscli", crowdsecMaxOutput), crowdsec: c.containerTool(id, "crowdsec", 1<<20),
			files: dockerCSFiles{c: c, id: id}, sleep: time.Sleep}
		esc := url.PathEscape(id)
		e.reload = func(ctx context.Context) error {
			return c.dockerJSON(ctx, "POST", "/containers/"+esc+"/kill?signal=SIGHUP", nil, nil)
		}
		e.stop = func(ctx context.Context) error {
			return c.dockerJSON(ctx, "POST", "/containers/"+esc+"/stop?t=20", nil, nil)
		}
		e.start = func(ctx context.Context) error {
			return c.dockerJSON(ctx, "POST", "/containers/"+esc+"/start", nil, nil)
		}
		e.running = func(ctx context.Context) bool {
			ct, err := c.inspectContainer(ctx, id)
			return err == nil && ct.State.Running
		}
		return e, ""
	}
	if c.config.HostRoot == "" {
		return nil, "Start the agent with -host-root to manage CrowdSec on the host"
	}
	return nil, "CrowdSec is not installed on this Server"
}

// hostCSFiles reaches files below the host root without following links.
type hostCSFiles struct{ root string }

func (h hostCSFiles) open(dir string) (*idsDir, error) {
	return openIDSDir(h.root, strings.TrimPrefix(dir, "/"))
}

func (h hostCSFiles) read(dir, name string, max int64) ([]byte, error) {
	d, err := h.open(dir)
	if err != nil {
		if idsMissing(err) {
			return nil, errCSMissing
		}
		return nil, err
	}
	defer d.close()
	b, err := d.readFile(name, max)
	if err != nil && idsMissing(err) {
		return nil, errCSMissing
	}
	return b, err
}

func (h hostCSFiles) list(dir string, max int) ([]string, error) {
	d, err := h.open(dir)
	if err != nil {
		if idsMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	defer d.close()
	names, err := d.names(max * 4)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		if !idsNameOK(n) {
			continue
		}
		if st, err := d.lstat(n); err == nil && d.fileOK(st) {
			out = append(out, n)
		}
		if len(out) >= max {
			break
		}
	}
	sort.Strings(out)
	return out, nil
}

func (h hostCSFiles) write(dir, name string, b []byte, perm uint32) error {
	d, err := h.open(dir)
	if err != nil {
		return err
	}
	defer d.close()
	return d.writeFile(name, b, perm)
}

func (h hostCSFiles) remove(dir, name string) error {
	d, err := h.open(dir)
	if err != nil {
		if idsMissing(err) {
			return nil
		}
		return err
	}
	defer d.close()
	if err := d.remove(name); err != nil && !idsMissing(err) {
		return err
	}
	return nil
}

// dockerCSFiles reaches files in CrowdSec's container through Docker's
// archive API: Docker resolves paths inside the container's own root.
type dockerCSFiles struct {
	c  *Client
	id string
}

func (d dockerCSFiles) archive(ctx context.Context, p string) (*tar.Reader, io.Closer, error) {
	rc, err := d.c.dockerStream(ctx, "GET", "/containers/"+url.PathEscape(d.id)+"/archive?path="+url.QueryEscape(p), nil, "")
	if err != nil {
		var de *dockerError
		if errors.As(err, &de) && de.Status == 404 {
			return nil, nil, errCSMissing
		}
		return nil, nil, err
	}
	return tar.NewReader(io.LimitReader(rc, 64<<20)), rc, nil
}

func (d dockerCSFiles) read(dir, name string, max int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tr, closer, err := d.archive(ctx, path.Join(dir, name))
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	h, err := tr.Next()
	if err != nil {
		return nil, err
	}
	if h.Typeflag != tar.TypeReg || path.Base(h.Name) != name {
		return nil, errIDSKind
	}
	if h.Size > max {
		return nil, errIDSLarge
	}
	return io.ReadAll(io.LimitReader(tr, max))
}

func (d dockerCSFiles) list(dir string, max int) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tr, closer, err := d.archive(ctx, dir)
	if errors.Is(err, errCSMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	base := path.Base(dir)
	var out []string
	for len(out) < max {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		rel, ok := strings.CutPrefix(strings.TrimPrefix(h.Name, "./"), base+"/")
		if !ok || h.Typeflag != tar.TypeReg || strings.Contains(rel, "/") || !idsNameOK(rel) {
			continue
		}
		out = append(out, rel)
	}
	sort.Strings(out)
	return out, nil
}

func (d dockerCSFiles) write(dir, name string, b []byte, perm uint32) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(perm), Size: int64(len(b)), Typeflag: tar.TypeReg, ModTime: time.Now()}); err != nil {
		return err
	}
	if _, err := tw.Write(b); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rc, err := d.c.dockerStream(ctx, "PUT", "/containers/"+url.PathEscape(d.id)+"/archive?path="+url.QueryEscape(dir), &buf, "application/x-tar")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 1<<20))
	return rc.Close()
}

func (d dockerCSFiles) remove(dir, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out := &capped{max: 4096}
	code, err := d.c.dockerExec(ctx, d.id, []string{"rm", "-f", "--", path.Join(dir, name)}, nil, out)
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("rm refused: " + firstLine(out.buf.String()))
	}
	return nil
}

// csSplit turns a managed relative path into its directory and name.
func csSplit(rel string) (dir, name string, err error) {
	if _, ok := crowdsecconf.Class(rel); !ok {
		return "", "", errors.New("Not a CrowdSec file WeManageIt manages: " + rel)
	}
	d, n := path.Split(rel)
	return path.Join(crowdsecconf.ConfigDir, d), n, nil
}

// csFileState is every managed file's content, by relative path.
func (e *csEngine) readManaged(ctx context.Context) (map[string][]byte, bool) {
	out := map[string][]byte{}
	cut := false
	for _, name := range crowdsecconf.FixedFiles() {
		if ctx.Err() != nil {
			return out, true
		}
		b, err := e.files.read(crowdsecconf.ConfigDir, name, csFileMax)
		if err == nil {
			out[name] = b
		}
	}
	for _, dir := range crowdsecconf.DirNames() {
		names, err := e.files.list(path.Join(crowdsecconf.ConfigDir, dir), csDirMax)
		if err != nil {
			continue
		}
		if len(names) >= csDirMax {
			cut = true
		}
		for _, n := range names {
			rel := dir + "/" + n
			if _, ok := crowdsecconf.Class(rel); !ok {
				continue
			}
			if b, err := e.files.read(path.Join(crowdsecconf.ConfigDir, dir), n, csFileMax); err == nil {
				out[rel] = b
			}
		}
	}
	return out, cut
}

// csHubJSON is an item of cscli hub list -a -o json.
type csHubJSON struct {
	Name         string `json:"name"`
	Status       string `json:"status"`
	Version      string `json:"version"`
	LocalVersion string `json:"local_version"`
	Description  string `json:"description"`
	UTF8Status   string `json:"utf8_status"`
	Installed    *bool  `json:"installed"`
}

// parseCatalog reads cscli hub list -a -o json: every item by kind.
func parseCatalog(b []byte) ([]agentprotocol.CrowdSecHubEntry, bool, error) {
	var kinds map[string][]csHubJSON
	if err := json.Unmarshal(b, &kinds); err != nil {
		return nil, false, err
	}
	out := []agentprotocol.CrowdSecHubEntry{}
	cut := false
	for _, kind := range crowdsecconf.Kinds {
		for _, it := range kinds[kind] {
			if len(out) >= csCatalogMax {
				cut = true
				break
			}
			if it.Name == "" || len(it.Name) > 200 {
				continue
			}
			status := strings.ToLower(it.Status + " " + it.UTF8Status)
			x := agentprotocol.CrowdSecHubEntry{Kind: kind, Name: it.Name, Description: csText(it.Description, 400), LocalVersion: it.LocalVersion, LatestVersion: it.Version}
			x.Installed = strings.Contains(status, "enabled") || strings.Contains(status, "installed")
			if it.Installed != nil {
				x.Installed = *it.Installed
			}
			x.Tainted = strings.Contains(status, "tainted")
			x.Local = strings.Contains(status, "local") || !strings.Contains(it.Name, "/")
			x.UpToDate = x.Installed && !strings.Contains(status, "update") && !strings.Contains(status, "outdated") && (x.LocalVersion == "" || x.LocalVersion == x.LatestVersion)
			out = append(out, x)
		}
	}
	return out, cut, nil
}

func csText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' {
			return ' '
		}
		return r
	}, s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// installed is the hub state the state hash covers.
func installed(catalog []agentprotocol.CrowdSecHubEntry) []crowdsecconf.HubState {
	var out []crowdsecconf.HubState
	for _, x := range catalog {
		if x.Installed {
			out = append(out, crowdsecconf.HubState{Kind: x.Kind, Name: x.Name, Version: x.LocalVersion, Tainted: x.Tainted})
		}
	}
	return out
}

// state reads the catalog and the managed files and hashes them.
func (e *csEngine) state(ctx context.Context) ([]agentprotocol.CrowdSecHubEntry, map[string][]byte, string, bool, error) {
	out, code, err := e.cscli(ctx, "hub", "list", "-a", "-o", "json")
	if err != nil || code != 0 {
		return nil, nil, "", false, errors.New("cscli hub list failed: " + firstLine(out))
	}
	catalog, cut, err := parseCatalog([]byte(out))
	if err != nil {
		return nil, nil, "", false, errors.New("cscli hub list answered in a form WeManageIt does not read")
	}
	files, fcut := e.readManaged(ctx)
	sums := map[string]string{}
	for p, b := range files {
		sums[p] = crowdsecconf.Sum(b)
	}
	return catalog, files, crowdsecconf.StateHash(installed(catalog), sums), cut || fcut, nil
}

// crowdsecConfig answers a CrowdSecConfigTask.
func (c *Client) crowdsecConfig(ctx context.Context, task agentprotocol.Task) agentprotocol.CrowdSecConfig {
	var in agentprotocol.CrowdSecConfigRequest
	_ = json.Unmarshal(task.Body, &in)
	e, msg := c.crowdsecEngine(ctx)
	if e == nil {
		return agentprotocol.CrowdSecConfig{State: agentprotocol.CrowdSecNotInstalled, Message: msg, Catalog: []agentprotocol.CrowdSecHubEntry{}, Files: []agentprotocol.CrowdSecConfigFile{}, CheckedAt: time.Now().UTC()}
	}
	return e.config(ctx, in)
}

func (e *csEngine) config(ctx context.Context, in agentprotocol.CrowdSecConfigRequest) agentprotocol.CrowdSecConfig {
	res := agentprotocol.CrowdSecConfig{State: agentprotocol.CrowdSecOK, Mode: e.mode, Catalog: []agentprotocol.CrowdSecHubEntry{}, Files: []agentprotocol.CrowdSecConfigFile{},
		FileHashes: map[string]string{}, CheckedAt: time.Now().UTC()}
	if out, code, err := e.cscli(ctx, "version"); err == nil && code == 0 {
		res.Version = parseCrowdSecVersion(out)
	}
	catalog, files, hash, cut, err := e.state(ctx)
	if err != nil {
		res.State, res.Message = agentprotocol.CrowdSecError, err.Error()
		return res
	}
	res.Catalog, res.StateHash, res.Truncated = catalog, hash, cut
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		b := files[p]
		res.FileHashes[p] = crowdsecconf.Sum(b)
		class, _ := crowdsecconf.Class(p)
		if !crowdsecconf.Viewable(class) {
			continue
		}
		f := agentprotocol.CrowdSecConfigFile{Path: p, Class: class, Own: crowdsecconf.OwnFile(p)}
		if masked, n, err := crowdsecconf.MaskYAML(b); err != nil {
			f.Error = err.Error()
		} else {
			f.Content, f.Masked = masked, n
		}
		res.Files = append(res.Files, f)
	}
	res.AppSec, res.Remediation.ProfilesCaptcha = appsecOf(files, catalog), profilesCaptcha(files["profiles.yaml"])
	res.Dependencies = e.inspect(ctx, in.Inspect)
	res.Health = e.health(ctx)
	res.Remediation.Bouncers = bouncerSupport(e, ctx)
	return res
}

// inspect reads what items depend on: for each, the items cscli inspect
// lists under each kind, following nested collections (bounded).
func (e *csEngine) inspect(ctx context.Context, items []agentprotocol.CrowdSecHubOp) map[string][]string {
	out := map[string][]string{}
	queue := append([]agentprotocol.CrowdSecHubOp(nil), items...)
	seen := map[string]bool{}
	for n := 0; len(queue) > 0 && n < csInspectMax*3; n++ {
		it := queue[0]
		queue = queue[1:]
		key := it.Kind + ":" + it.Name
		if seen[key] || !crowdsecconf.ValidKind(it.Kind) || !crowdsecconf.ValidItem(it.Name) {
			continue
		}
		seen[key] = true
		if it.Kind != "collections" {
			out[key] = []string{}
			continue
		}
		raw, code, err := e.cscli(ctx, it.Kind, "inspect", it.Name, "-o", "json")
		if err != nil || code != 0 {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) != nil {
			continue
		}
		deps := []string{}
		for _, kind := range crowdsecconf.Kinds {
			list, _ := m[kind].([]any)
			for _, v := range list {
				name, _ := v.(string)
				if !crowdsecconf.ValidItem(name) || len(deps) >= 200 {
					continue
				}
				deps = append(deps, kind+":"+name)
				if kind == "collections" {
					queue = append(queue, agentprotocol.CrowdSecHubOp{Kind: kind, Name: name})
				}
			}
		}
		out[key] = deps
	}
	return out
}

// yamlDocs decodes every document of a YAML file into generic maps.
func yamlDocs(b []byte) []map[string]any {
	var out []map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for i := 0; i < 200; i++ {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			break
		}
		if m != nil {
			out = append(out, m)
		}
	}
	return out
}

// appsecOf finds AppSec acquisition sources and counts AppSec hub items.
func appsecOf(files map[string][]byte, catalog []agentprotocol.CrowdSecHubEntry) agentprotocol.CrowdSecAppSec {
	res := agentprotocol.CrowdSecAppSec{Listening: []string{}}
	for p, b := range files {
		if class, _ := crowdsecconf.Class(p); class != crowdsecconf.ClassAcquisition {
			continue
		}
		for _, doc := range yamlDocs(b) {
			if src, _ := doc["source"].(string); src == "appsec" {
				addr, _ := doc["listen_addr"].(string)
				if addr == "" {
					addr = "127.0.0.1:7422"
				}
				if len(res.Listening) < 20 {
					res.Listening = append(res.Listening, csText(addr, 100))
				}
			}
		}
	}
	sort.Strings(res.Listening)
	for _, x := range catalog {
		if !x.Installed {
			continue
		}
		switch x.Kind {
		case "appsec-rules":
			res.Rules++
		case "appsec-configs":
			res.Configs++
		}
	}
	return res
}

// profilesCaptcha reports whether a profile gives captcha decisions.
func profilesCaptcha(b []byte) bool {
	for _, doc := range yamlDocs(b) {
		list, _ := doc["decisions"].([]any)
		for _, d := range list {
			if m, ok := d.(map[string]any); ok {
				if t, _ := m["type"].(string); strings.EqualFold(t, "captcha") {
					return true
				}
			}
		}
	}
	return false
}

// captchaSupport says from a bouncer's type whether it can present a
// captcha: web server and proxy bouncers can, firewall bouncers cannot.
func captchaSupport(typ string) (captcha string, appsec bool) {
	t := strings.ToLower(typ)
	for _, k := range []string{"nginx", "openresty", "traefik", "haproxy", "cloudflare", "wordpress", "php", "lua", "apache", "envoy"} {
		if strings.Contains(t, k) {
			appsec = k == "nginx" || k == "openresty" || k == "traefik" || k == "haproxy" || k == "envoy"
			return "yes", appsec
		}
	}
	for _, k := range []string{"firewall", "iptables", "nftables", "ipset", "pf", "blocklist", "custom"} {
		if strings.Contains(t, k) {
			return "no", false
		}
	}
	return "unknown", false
}

func bouncerSupport(e *csEngine, ctx context.Context) []agentprotocol.CrowdSecBouncerSupport {
	out := []agentprotocol.CrowdSecBouncerSupport{}
	raw, code, err := e.cscli(ctx, "bouncers", "list", "-o", "json")
	if err != nil || code != 0 {
		return out
	}
	list, err := parseCrowdSecBouncers([]byte(raw))
	if err != nil {
		return out
	}
	for _, b := range list {
		captcha, appsec := captchaSupport(b.Type)
		out = append(out, agentprotocol.CrowdSecBouncerSupport{Name: b.Name, Type: b.Type, Captcha: captcha, AppSec: appsec})
	}
	return out
}

// health reads CrowdSec's connectivity once.
func (e *csEngine) health(ctx context.Context) agentprotocol.CrowdSecHealth {
	h := agentprotocol.CrowdSecHealth{LAPI: "unknown", CAPI: "unknown", Bouncers: []agentprotocol.CrowdSecBouncerHealth{}, At: time.Now().UTC()}
	if e.running != nil {
		h.Running = e.running(ctx)
	}
	if out, code, err := e.cscli(ctx, "lapi", "status"); err == nil {
		if code == 0 {
			h.LAPI, h.Running = "ok", true
		} else {
			h.LAPI, h.Message = "failed", "Local API: "+firstLine(out)
		}
	}
	if out, code, err := e.cscli(ctx, "capi", "status"); err == nil {
		low := strings.ToLower(out)
		switch {
		case code == 0:
			h.CAPI = "ok"
		case strings.Contains(low, "no configuration") || strings.Contains(low, "not configured") || strings.Contains(low, "disabled"):
			h.CAPI = "unknown"
		default:
			h.CAPI = "failed"
		}
	}
	if raw, code, err := e.cscli(ctx, "bouncers", "list", "-o", "json"); err == nil && code == 0 {
		if list, err := parseCrowdSecBouncers([]byte(raw)); err == nil {
			for _, b := range list {
				h.Bouncers = append(h.Bouncers, agentprotocol.CrowdSecBouncerHealth{Name: b.Name, LastPull: b.LastPull})
			}
		}
	}
	return h
}

// healthy waits for CrowdSec to answer again after a reload.
func (e *csEngine) healthy(ctx context.Context) (agentprotocol.CrowdSecHealth, bool) {
	var h agentprotocol.CrowdSecHealth
	for i := 0; i < csHealthTries; i++ {
		if i > 0 && e.sleep != nil {
			e.sleep(csHealthPause)
		}
		if ctx.Err() != nil {
			break
		}
		h = e.health(ctx)
		if h.Running && h.LAPI != "failed" {
			return h, true
		}
	}
	return h, false
}

// databasePath finds the Local API's SQLite database from config.yaml:
// only a plain .db file below /var/lib/crowdsec.
func databasePath(config []byte) (dir, name string, err error) {
	var c struct {
		DB struct {
			Type string `yaml:"type"`
			Path string `yaml:"db_path"`
		} `yaml:"db_config"`
	}
	if yaml.Unmarshal(config, &c) != nil {
		return "", "", errors.New("config.yaml is not valid YAML")
	}
	if t := strings.ToLower(c.DB.Type); t != "" && t != "sqlite" {
		return "", "", errors.New("The Local API keeps its data in " + csText(c.DB.Type, 20) + ", not SQLite: back that database up with its own tools")
	}
	p := c.DB.Path
	if p == "" {
		p = "/var/lib/crowdsec/data/crowdsec.db"
	}
	if !strings.HasPrefix(p, csDatabaseRoot) || path.Clean(p) != p || !strings.HasSuffix(p, ".db") {
		return "", "", errors.New("The Local API database is not below /var/lib/crowdsec")
	}
	d, n := path.Split(p)
	if _, err := idsSegments(strings.TrimPrefix(d, "/")); err != nil || !idsNameOK(n) {
		return "", "", errors.New("The Local API database path is not a plain path")
	}
	return strings.TrimSuffix(d, "/"), n, nil
}

// crowdsecApply answers a CrowdSecApplyTask.
func (c *Client) crowdsecApply(ctx context.Context, task agentprotocol.Task) agentprotocol.CrowdSecApplyResult {
	var in agentprotocol.CrowdSecApply
	if err := json.Unmarshal(task.Body, &in); err != nil {
		return agentprotocol.CrowdSecApplyResult{Message: "Invalid request", Steps: []agentprotocol.CrowdSecApplyStep{}}
	}
	e, msg := c.crowdsecEngine(ctx)
	if e == nil {
		return agentprotocol.CrowdSecApplyResult{Message: msg, Steps: []agentprotocol.CrowdSecApplyStep{}}
	}
	return e.apply(ctx, in)
}

// csChange is a file change with what it replaced.
type csChange struct {
	dir, name, rel string
	content        []byte
	remove         bool
	old            []byte
	existed        bool
}

// filePerm is the mode a managed file is written with: credentials and the
// main configuration private to root.
func filePerm(rel string) uint32 {
	if class, _ := crowdsecconf.Class(rel); crowdsecconf.Sensitive(class) {
		return 0o600
	}
	return 0o644
}

// apply applies a reviewed plan. See CrowdSecApplyTask.
func (e *csEngine) apply(ctx context.Context, in agentprotocol.CrowdSecApply) (res agentprotocol.CrowdSecApplyResult) {
	res.Steps = []agentprotocol.CrowdSecApplyStep{}
	step := func(name string, ok bool, msg string) {
		res.Steps = append(res.Steps, agentprotocol.CrowdSecApplyStep{Name: name, OK: ok, Message: csText(msg, 300)})
	}
	// Check everything before touching anything.
	type hubStep struct {
		op   agentprotocol.CrowdSecHubOp
		args []string
	}
	var hub []hubStep
	if len(in.Hub) > 100 || len(in.Files) > 300 {
		res.Message = "The plan is too large"
		return res
	}
	for _, op := range in.Hub {
		args, err := crowdsecconf.HubArgs(op.Action, op.Kind, op.Name, in.Force)
		if err != nil {
			res.Message = err.Error()
			return res
		}
		hub = append(hub, hubStep{op, args})
	}
	var changes []*csChange
	for _, f := range in.Files {
		dir, name, err := csSplit(f.Path)
		if err != nil {
			res.Message = err.Error()
			return res
		}
		if !f.Remove {
			if len(f.Content) > csFileMax {
				res.Message = f.Path + " is too large"
				return res
			}
			var probe yaml.Node
			dec := yaml.NewDecoder(bytes.NewReader(f.Content))
			for {
				if err := dec.Decode(&probe); err != nil {
					if errors.Is(err, io.EOF) {
						break
					}
					res.Message = f.Path + " is not valid YAML"
					return res
				}
			}
		}
		changes = append(changes, &csChange{dir: dir, name: name, rel: f.Path, content: f.Content, remove: f.Remove})
	}
	if len(in.Database) > csDatabaseMax {
		res.Message = "The database is too large to restore here"
		return res
	}
	if e.crowdsec == nil && (len(hub) > 0 || len(changes) > 0 || in.Database != nil) {
		res.Message = "CrowdSec's own configuration test (crowdsec -t) is not available here, so WeManageIt will not change its configuration"
		return res
	}
	catalog, files, hash, _, err := e.state(ctx)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	if hash != in.ExpectState {
		res.Stale, res.Message = true, "CrowdSec changed since this plan was made; nothing was changed. Make a new plan."
		return res
	}
	byKey := map[string]agentprotocol.CrowdSecHubEntry{}
	for _, x := range catalog {
		byKey[x.Kind+":"+x.Name] = x
	}
	for _, h := range hub {
		x, known := byKey[h.op.Kind+":"+h.op.Name]
		switch {
		case !known && !in.HubUpdate:
			res.Message = h.op.Name + " is not in the hub"
			return res
		case x.Local:
			res.Message = h.op.Name + " is a local item; WeManageIt does not change local items"
			return res
		case x.Tainted && !in.Force && h.op.Action != crowdsecconf.Install:
			res.Message = h.op.Name + " was changed locally; confirm overwriting it"
			return res
		}
	}
	var dbDir, dbName string
	if in.Database != nil {
		if dbDir, dbName, err = databasePath(files["config.yaml"]); err != nil {
			res.Message = err.Error()
			return res
		}
	}
	for _, ch := range changes {
		if b, ok := files[ch.rel]; ok {
			ch.old, ch.existed = b, true
		}
	}
	if in.DryRun {
		step("State matches the plan", true, "")
		for _, h := range hub {
			step(fmt.Sprintf("Would %s %s %s", h.op.Action, strings.TrimSuffix(h.op.Kind, "s"), h.op.Name), true, "")
		}
		for _, ch := range changes {
			verb := "write"
			if ch.remove {
				verb = "remove"
			}
			step("Would "+verb+" "+ch.rel, true, "")
		}
		res.OK, res.StateHash, res.Message = true, hash, "Dry run: the plan applies to CrowdSec as it is"
		return res
	}
	var oldDB []byte
	if in.Database != nil {
		if oldDB, err = e.files.read(dbDir, dbName, csDatabaseMax); err != nil && !errors.Is(err, errCSMissing) {
			res.Message = "Could not keep the current database: " + err.Error()
			return res
		}
	}
	// Apply.
	var done []hubStep
	rollback := func(reason string) {
		res.RolledBack = true
		for i := len(done) - 1; i >= 0; i-- {
			h := done[i]
			var args []string
			switch h.op.Action {
			case crowdsecconf.Install:
				args, _ = crowdsecconf.HubArgs(crowdsecconf.Remove, h.op.Kind, h.op.Name, false)
			case crowdsecconf.Remove:
				args, _ = crowdsecconf.HubArgs(crowdsecconf.Install, h.op.Kind, h.op.Name, false)
			case crowdsecconf.Upgrade:
				// An earlier version cannot be installed again: the item is
				// removed so a restart cannot fail on it.
				args, _ = crowdsecconf.HubArgs(crowdsecconf.Remove, h.op.Kind, h.op.Name, true)
			}
			out, code, err := e.cscli(ctx, args...)
			step("Undo "+h.op.Action+" "+h.op.Name, err == nil && code == 0, firstLine(out))
		}
		for _, ch := range changes {
			var err error
			if ch.existed {
				err = e.files.write(ch.dir, ch.name, ch.old, filePerm(ch.rel))
			} else {
				err = e.files.remove(ch.dir, ch.name)
			}
			step("Put back "+ch.rel, err == nil, errText(err))
		}
		if in.Database != nil && oldDB != nil {
			_ = e.stop(ctx)
			err := e.files.write(dbDir, dbName, oldDB, 0o600)
			step("Put back the database", err == nil, errText(err))
			_ = e.start(ctx)
		}
		res.Message = reason
	}
	if in.HubUpdate {
		out, code, err := e.cscli(ctx, "hub", "update")
		ok := err == nil && code == 0
		step("Refresh the hub index", ok, firstLine(out))
		if !ok {
			res.Message = "cscli hub update failed; nothing was changed"
			return res
		}
	}
	for _, h := range hub {
		out, code, err := e.cscli(ctx, h.args...)
		ok := err == nil && code == 0
		step(fmt.Sprintf("%s %s", h.op.Action, h.op.Name), ok, firstLine(out))
		if !ok {
			rollback("cscli refused " + h.op.Action + " " + h.op.Name + "; everything was put back")
			return res
		}
		done = append(done, h)
	}
	for _, ch := range changes {
		var err error
		if ch.remove {
			err = e.files.remove(ch.dir, ch.name)
		} else {
			err = e.files.write(ch.dir, ch.name, ch.content, filePerm(ch.rel))
		}
		step("Write "+ch.rel, err == nil, errText(err))
		if err != nil {
			rollback("Could not write " + ch.rel + "; everything was put back")
			return res
		}
	}
	out, code, err := e.crowdsec(ctx, "-t")
	res.Validated = err == nil && code == 0
	step("CrowdSec configuration test", res.Validated, firstLine(out))
	if !res.Validated {
		rollback("CrowdSec's configuration test failed, so CrowdSec was not reloaded and everything was put back: " + firstLine(out))
		res.Health = e.health(ctx)
		return res
	}
	if in.Database != nil {
		err = e.stop(ctx)
		if err == nil {
			err = e.files.write(dbDir, dbName, in.Database, 0o600)
		}
		if serr := e.start(ctx); err == nil {
			err = serr
		}
		step("Restore the database", err == nil, errText(err))
	} else {
		err = e.reload(ctx)
		step("Reload CrowdSec", err == nil, errText(err))
	}
	res.Reloaded = err == nil
	h, ok := e.healthy(ctx)
	res.Health = h
	if err != nil || !ok {
		rollback("CrowdSec did not come back after the change, so it was put back")
		_ = e.reload(ctx)
		res.Health, _ = e.healthy(ctx)
		return res
	}
	if _, _, hash, _, err := e.state(ctx); err == nil {
		res.StateHash = hash
	}
	res.OK, res.Message = true, "Applied, tested and reloaded"
	return res
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// crowdsecBackup answers a CrowdSecBackupTask.
func (c *Client) crowdsecBackup(ctx context.Context, task agentprotocol.Task) agentprotocol.CrowdSecBackup {
	var in agentprotocol.CrowdSecBackupRequest
	_ = json.Unmarshal(task.Body, &in)
	e, msg := c.crowdsecEngine(ctx)
	if e == nil {
		return agentprotocol.CrowdSecBackup{Message: msg, Files: []agentprotocol.CrowdSecBackupFile{}, Hub: []string{}}
	}
	return e.backup(ctx, in)
}

func (e *csEngine) backup(ctx context.Context, in agentprotocol.CrowdSecBackupRequest) agentprotocol.CrowdSecBackup {
	res := agentprotocol.CrowdSecBackup{Files: []agentprotocol.CrowdSecBackupFile{}, Hub: []string{}}
	catalog, files, _, _, err := e.state(ctx)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		res.Files = append(res.Files, agentprotocol.CrowdSecBackupFile{Path: p, Data: files[p]})
	}
	for _, x := range catalog {
		if x.Installed && !x.Local {
			res.Hub = append(res.Hub, x.Kind+":"+x.Name)
		}
	}
	if in.Lists {
		res.Lists = map[string][]byte{}
		now := time.Now().UTC()
		if out, code, err := e.cscli(ctx, "decisions", "list", "-o", "json", "--limit", "0"); err == nil && code == 0 {
			if d, _, err := parseCrowdSecDecisions([]byte(out), now); err == nil {
				res.Lists["decisions"], _ = json.Marshal(d)
			}
		}
		res.Lists["allowlists"], _ = json.Marshal(readCrowdSecAllowlists(ctx, e.cscli))
		// Names and addresses only: cscli never prints keys, and the lists
		// are parsed again so nothing else is kept.
		if out, code, err := e.cscli(ctx, "bouncers", "list", "-o", "json"); err == nil && code == 0 {
			if b, err := parseCrowdSecBouncers([]byte(out)); err == nil {
				res.Lists["bouncers"], _ = json.Marshal(b)
			}
		}
		if out, code, err := e.cscli(ctx, "machines", "list", "-o", "json"); err == nil && code == 0 {
			if m, err := parseCrowdSecMachines([]byte(out)); err == nil {
				res.Lists["machines"], _ = json.Marshal(m)
			}
		}
	}
	if in.Database {
		dir, name, err := databasePath(files["config.yaml"])
		switch {
		case err != nil:
			res.DatabaseNote = err.Error()
		default:
			b, err := e.files.read(dir, name, csDatabaseMax)
			switch {
			case errors.Is(err, errIDSLarge):
				res.DatabaseNote = "The Local API database is larger than 48 MiB and was left out"
			case errors.Is(err, errCSMissing):
				res.DatabaseNote = "No Local API database here"
			case err != nil:
				res.DatabaseNote = "Could not read the Local API database: " + err.Error()
			default:
				res.Database = b
			}
		}
	}
	res.OK = true
	return res
}
