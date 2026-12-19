package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/tenancy/workload"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
)

// CrowdSec hub and configuration management (CS4). Everything the agent
// runs here is a fixed program with fixed or validated arguments, each its
// own argument (cscli for the hub, crowdsec -t for CrowdSec's own
// configuration test, systemctl or Docker's API to reload); every file it
// reads or writes is a fixed name or a validated name in a fixed directory
// of /etc/crowdsec (crowdsecconf.Class), reached on the host through an
// idsDir (no symlink is ever followed) and in CrowdSec's container, pinned
// by its ID, through Docker's archive API. YAML it writes comes from Core's
// template renderer or from a backup Core sealed; it checks that it parses
// before writing it. Before changing anything it keeps what it replaces in
// a root-only journal in its own state directory, so a change cut short
// (the task cancelled, the agent stopped) is put back.

// Limits.
const (
	csFileMax      = 4 << 20
	csFilesMax     = 64 << 20
	csDirMax       = 200
	csCatalogMax   = 6000
	csInspectMax   = 20
	csSnapshotMax  = 300
	csDatabaseMax  = 48 << 20
	csApplyMax     = 160 << 20
	csHealthTries  = 6
	csHealthPause  = 5 * time.Second
	csReloadWait   = 30 * time.Second
	csReloadPause  = 2 * time.Second
	csDatabaseRoot = "/var/lib/crowdsec/"
	csHubDir       = "/etc/crowdsec/hub"
	// csUndoTime bounds putting a change back, starting and reloading,
	// which run past a cancelled task's own deadline.
	csUndoTime = 5 * time.Minute
)

var errCSMissing = errors.New("missing")

// csMeta is a file's mode and owner, kept when a file is replaced.
type csMeta struct {
	Perm uint32 `json:"perm"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
}

// csFiles reads and writes CrowdSec's files. dir is an absolute path made
// of constants and validated names; name a single validated component.
type csFiles interface {
	read(dir, name string, max int64) ([]byte, error)
	stat(dir, name string) (csMeta, error)
	list(dir string, max int) ([]string, error)
	write(dir, name string, b []byte, meta csMeta) error
	remove(dir, name string) error
}

// csEngine is CrowdSec where it runs; tests replace it.
type csEngine struct {
	mode string
	// id is CrowdSec's container ID; empty on the host.
	id       string
	cscli    f2bRun
	crowdsec f2bRun
	files    csFiles
	reload   func(ctx context.Context) error
	stop     func(ctx context.Context) error
	start    func(ctx context.Context) error
	running  func(ctx context.Context) bool
	// reloaded confirms from CrowdSec's own log that it finished a reload
	// since a time.
	reloaded func(ctx context.Context, since time.Time) bool
	sleep    func(time.Duration)
	journal  csJournal
	// pgDump and pgRestore back up and restore a Local API database kept
	// in PostgreSQL (host only, when installed); nil leaves it out.
	pgDump    func(ctx context.Context, conn pgConn) ([]byte, error)
	pgRestore func(ctx context.Context, conn pgConn, dump []byte) error
	// pgSuper tells whether CrowdSec's database role is a superuser.
	pgSuper func(ctx context.Context, conn pgConn) (bool, error)
}

// identity is where CrowdSec runs: host, or its container by full ID.
func (e *csEngine) identity() string {
	if e.id != "" {
		return "container:" + e.id
	}
	return "host"
}

// crowdsecImage reports whether a container is CrowdSec itself: its image
// is CrowdSec's own (crowdsecurity/crowdsec, from any registry, any tag) or
// it carries the label wemanageit.crowdsec=true. Bouncer images, whose
// names often contain "crowdsec", never match, and neither does a
// tenant's container (workload.LabelsUntrusted): its labels may say anything,
// and the agent runs cscli in the container it picks.
func crowdsecImage(image string, labels map[string]string, name string) bool {
	if workload.LabelsUntrusted(labels, name) {
		return false
	}
	if strings.EqualFold(labels["wemanageit.crowdsec"], "true") {
		return true
	}
	img := strings.ToLower(image)
	if i := strings.Index(img, "@"); i >= 0 {
		img = img[:i]
	}
	if i := strings.LastIndex(img, ":"); i > strings.LastIndex(img, "/") {
		img = img[:i]
	}
	parts := strings.Split(img, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		parts = parts[1:]
	}
	repo := strings.Join(parts, "/")
	return repo == "crowdsecurity/crowdsec" || repo == "library/crowdsec" || repo == "crowdsec"
}

// crowdsecContainer finds the running CrowdSec container (crowdsecImage).
func (c *Client) crowdsecContainer(ctx context.Context) (id, name string, ok bool) {
	if c.docker == nil {
		return "", "", false
	}
	var list []struct {
		ID     string `json:"Id"`
		Image  string
		Names  []string
		Labels map[string]string
	}
	if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
		return "", "", false
	}
	for _, ct := range list {
		first := ""
		if len(ct.Names) > 0 {
			first = strings.TrimPrefix(ct.Names[0], "/")
		}
		if !crowdsecImage(ct.Image, ct.Labels, first) || !fullContainerID(ct.ID) {
			continue
		}
		id, name = ct.ID, ct.ID[:12]
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		return id, name, true
	}
	return "", "", false
}

// fullContainerID is a full Docker container ID.
func fullContainerID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// crowdsecEngine finds CrowdSec for managing it: on the host (-host-root
// with cscli) or in its container (crowdsecContainer), pinned by ID.
func (c *Client) crowdsecEngine(ctx context.Context) (*csEngine, string) {
	journal := fileJournal{dir: filepath.Join(filepath.Dir(c.config.StateFile), "crowdsec-apply")}
	if root := c.config.HostRoot; root != "" && hostBinary(root, "cscli") {
		files := hostCSFiles{root: root}
		e := &csEngine{mode: "host", cscli: c.hostTool(root, "cscli", crowdsecMaxOutput), files: files, sleep: time.Sleep, journal: journal}
		if hostBinary(root, "crowdsec") {
			e.crowdsec = c.hostTool(root, "crowdsec", 1<<20)
		}
		c.hostPG(e, root)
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
		e.reloaded = func(_ context.Context, since time.Time) bool {
			b, err := files.tail("/var/log", "crowdsec.log", 256<<10)
			return err == nil && reloadLogged(b, since)
		}
		return e, ""
	}
	if id, name, ok := c.crowdsecContainer(ctx); ok {
		e := &csEngine{mode: "container:" + name, id: id, cscli: c.containerTool(id, "cscli", crowdsecMaxOutput), crowdsec: c.containerTool(id, "crowdsec", 1<<20),
			files: dockerCSFiles{c: c, id: id}, sleep: time.Sleep, journal: journal}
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
		e.reloaded = func(ctx context.Context, since time.Time) bool {
			rc, err := c.dockerStream(ctx, "GET", "/containers/"+esc+"/logs?stdout=1&stderr=1&tail=500&since="+strconv.FormatInt(since.Unix()-1, 10), nil, "")
			if err != nil {
				return false
			}
			defer rc.Close()
			b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
			return bytes.Contains(bytes.ToLower(b), []byte("reload is finished"))
		}
		return e, ""
	}
	if c.config.HostRoot == "" {
		return nil, "Start the agent with -host-root to manage CrowdSec on the host"
	}
	return nil, "CrowdSec is not installed on this Server"
}

// reloadLogged reports whether CrowdSec's log (text format) says a reload
// finished at or after since.
func reloadLogged(b []byte, since time.Time) bool {
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(strings.ToLower(line), "reload is finished") {
			continue
		}
		at, ok := strings.CutPrefix(line, `time="`)
		if !ok {
			continue
		}
		at, _, _ = strings.Cut(at, `"`)
		if t, err := time.Parse(time.RFC3339, at); err == nil && !t.Before(since.Truncate(time.Second)) {
			return true
		}
	}
	return false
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

// tail reads the last max bytes of a file.
func (h hostCSFiles) tail(dir, name string, max int64) ([]byte, error) {
	d, err := h.open(dir)
	if err != nil {
		return nil, err
	}
	defer d.close()
	f, st, err := d.openFile(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.size > max {
		if _, err := f.Seek(st.size-max, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, max))
}

func (h hostCSFiles) stat(dir, name string) (csMeta, error) {
	d, err := h.open(dir)
	if err != nil {
		if idsMissing(err) {
			return csMeta{}, errCSMissing
		}
		return csMeta{}, err
	}
	defer d.close()
	st, err := d.lstat(name)
	if err != nil {
		if idsMissing(err) {
			return csMeta{}, errCSMissing
		}
		return csMeta{}, err
	}
	if !d.fileOK(st) {
		return csMeta{}, errIDSKind
	}
	return csMeta{Perm: st.perm & 0o777, UID: int(st.uid), GID: int(st.gid)}, nil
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

func (h hostCSFiles) write(dir, name string, b []byte, meta csMeta) error {
	d, err := h.open(dir)
	if err != nil {
		return err
	}
	defer d.close()
	return d.writeFileAs(name, b, meta.Perm, meta.UID, meta.GID)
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

// header reads a file's tar header from the container.
func (d dockerCSFiles) header(ctx context.Context, dir, name string) (*tar.Header, *tar.Reader, io.Closer, error) {
	tr, closer, err := d.archive(ctx, path.Join(dir, name))
	if err != nil {
		return nil, nil, nil, err
	}
	h, err := tr.Next()
	if err != nil {
		closer.Close()
		return nil, nil, nil, err
	}
	if h.Typeflag != tar.TypeReg || path.Base(h.Name) != name {
		closer.Close()
		return nil, nil, nil, errIDSKind
	}
	return h, tr, closer, nil
}

func (d dockerCSFiles) read(dir, name string, max int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h, tr, closer, err := d.header(ctx, dir, name)
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	if h.Size > max {
		return nil, errIDSLarge
	}
	return io.ReadAll(io.LimitReader(tr, max))
}

func (d dockerCSFiles) stat(dir, name string) (csMeta, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h, _, closer, err := d.header(ctx, dir, name)
	if err != nil {
		return csMeta{}, err
	}
	closer.Close()
	return csMeta{Perm: uint32(h.Mode) & 0o777, UID: h.Uid, GID: h.Gid}, nil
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

func (d dockerCSFiles) write(dir, name string, b []byte, meta csMeta) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	h := &tar.Header{Name: name, Mode: int64(meta.Perm), Size: int64(len(b)), Typeflag: tar.TypeReg, ModTime: time.Now()}
	if meta.UID >= 0 && meta.GID >= 0 {
		h.Uid, h.Gid = meta.UID, meta.GID
	}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	if _, err := tw.Write(b); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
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

// readManaged reads every managed file's content, by relative path.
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

// state reads the catalog and the managed files and hashes them with the
// engine's identity.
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
	return catalog, files, crowdsecconf.StateHash(e.identity(), installed(catalog), sums), cut || fcut, nil
}

// crowdsecConfig answers a CrowdSecConfigTask. A journal an interrupted
// change left is put back first, unless a change is running now.
func (c *Client) crowdsecConfig(ctx context.Context, task agentprotocol.Task) agentprotocol.CrowdSecConfig {
	var in agentprotocol.CrowdSecConfigRequest
	_ = json.Unmarshal(task.Body, &in)
	e, msg := c.crowdsecEngine(ctx)
	if e == nil {
		return agentprotocol.CrowdSecConfig{State: agentprotocol.CrowdSecNotInstalled, Message: msg, Catalog: []agentprotocol.CrowdSecHubEntry{}, Files: []agentprotocol.CrowdSecConfigFile{}, CheckedAt: time.Now().UTC()}
	}
	recovered, applying := "", true
	if c.crowdsecBusy.TryLock() {
		applying = false
		recovered = e.recoverJournal(ctx)
		c.crowdsecBusy.Unlock()
	}
	res := e.config(ctx, in)
	res.Applying, res.Recovered = applying, recovered
	return res
}

func (e *csEngine) config(ctx context.Context, in agentprotocol.CrowdSecConfigRequest) agentprotocol.CrowdSecConfig {
	res := agentprotocol.CrowdSecConfig{State: agentprotocol.CrowdSecOK, Mode: e.mode, Engine: e.identity(), Catalog: []agentprotocol.CrowdSecHubEntry{}, Files: []agentprotocol.CrowdSecConfigFile{},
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
		f := agentprotocol.CrowdSecConfigFile{Path: p, Class: class, Own: crowdsecconf.OwnFile(p) || crowdsecconf.OwnNotification(p)}
		if masked, n, err := crowdsecconf.MaskFile(class, b); err != nil {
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

// crowdsecApply answers a CrowdSecApplyTask. The plan comes as the task's
// artifact, checked against its signed SHA-256 (a database restore does
// not fit in a task body); one change runs at a time.
func (c *Client) crowdsecApply(ctx context.Context, task agentprotocol.Task) agentprotocol.CrowdSecApplyResult {
	in, err := c.readApply(ctx, task)
	if err != nil {
		return agentprotocol.CrowdSecApplyResult{Message: "The plan did not arrive whole; nothing was changed", Steps: []agentprotocol.CrowdSecApplyStep{}}
	}
	e, msg := c.crowdsecEngine(ctx)
	if e == nil {
		return agentprotocol.CrowdSecApplyResult{Message: msg, Steps: []agentprotocol.CrowdSecApplyStep{}}
	}
	if !c.crowdsecBusy.TryLock() {
		return agentprotocol.CrowdSecApplyResult{Busy: true, Message: "Another CrowdSec change is running on this Server; nothing was changed", Steps: []agentprotocol.CrowdSecApplyStep{}}
	}
	defer c.crowdsecBusy.Unlock()
	return e.apply(ctx, in)
}

// readApply reads a plan from the task's artifact (or, from an older
// Core, its body).
func (c *Client) readApply(ctx context.Context, task agentprotocol.Task) (agentprotocol.CrowdSecApply, error) {
	var in agentprotocol.CrowdSecApply
	if !task.Artifact {
		return in, json.Unmarshal(task.Body, &in)
	}
	rc, err := c.download(ctx, task.ID)
	if err != nil {
		return in, err
	}
	defer rc.Close()
	return in, json.NewDecoder(io.LimitReader(rc, csApplyMax)).Decode(&in)
}

// csChange is a file change.
type csChange struct {
	dir, name, rel string
	content        []byte
	remove         bool
}

// filePerm is the mode a new managed file is written with: credentials,
// the main configuration and notification files (which carry webhook
// URLs and tokens) private to root.
func filePerm(rel string) uint32 {
	if class, _ := crowdsecconf.Class(rel); crowdsecconf.Sensitive(class) || class == crowdsecconf.ClassNotification {
		return 0o600
	}
	return 0o644
}

// sqliteHeader starts every SQLite database file.
var sqliteHeader = []byte("SQLite format 3\x00")

// detached gives putting back, starting and reloading their own time
// limit: they run to the end even when the task is cancelled.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), csUndoTime)
}

// apply applies a reviewed plan. See CrowdSecApplyTask.
func (e *csEngine) apply(ctx context.Context, in agentprotocol.CrowdSecApply) (res agentprotocol.CrowdSecApplyResult) {
	res.Steps = []agentprotocol.CrowdSecApplyStep{}
	step := func(name string, ok bool, msg string) {
		res.Steps = append(res.Steps, agentprotocol.CrowdSecApplyStep{Name: csText(name, 200), OK: ok, Message: csText(msg, 300)})
	}
	// Check everything before touching anything.
	type hubStep struct {
		op   agentprotocol.CrowdSecHubOp
		args []string
	}
	var hub []hubStep
	if len(in.Hub) > 100 || len(in.Files) > 300 || len(in.ForceItems) > 400 {
		res.Message = "The plan is too large"
		return res
	}
	forced := map[string]bool{}
	for _, k := range in.ForceItems {
		forced[k] = true
	}
	for _, op := range in.Hub {
		args, err := crowdsecconf.HubArgs(op.Action, op.Kind, op.Name, forced[op.Kind+":"+op.Name])
		if err != nil {
			res.Message = err.Error()
			return res
		}
		hub = append(hub, hubStep{op, args})
	}
	var changes []*csChange
	total := 0
	for _, f := range in.Files {
		dir, name, err := csSplit(f.Path)
		if err != nil {
			res.Message = err.Error()
			return res
		}
		if !f.Remove {
			total += len(f.Content)
			if len(f.Content) > csFileMax || total > csFilesMax {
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
	if len(in.DeleteBouncers) > 200 || len(in.DeleteMachines) > 200 || (in.Database == nil && len(in.DeleteBouncers)+len(in.DeleteMachines) > 0) {
		res.Message = "Bouncers and machines are removed again only after a database restore, at most 200 of each"
		return res
	}
	for _, n := range append(append([]string(nil), in.DeleteBouncers...), in.DeleteMachines...) {
		if !crowdsecName.MatchString(n) {
			res.Message = "Invalid bouncer or machine name"
			return res
		}
	}
	pgRestore := in.Database != nil && bytes.HasPrefix(in.Database, pgDumpHeader)
	if in.Database != nil && (len(in.Database) > csDatabaseMax || len(in.DatabaseWAL) > csDatabaseMax || (!bytes.HasPrefix(in.Database, sqliteHeader) && !pgRestore) || (pgRestore && len(in.DatabaseWAL) > 0)) {
		res.Message = "The database in the backup is not a SQLite database or PostgreSQL dump WeManageIt can restore here"
		return res
	}
	if e.crowdsec == nil && (len(hub) > 0 || len(changes) > 0 || in.Database != nil) {
		res.Message = "CrowdSec's own configuration test (crowdsec -t) is not available here, so WeManageIt will not change its configuration"
		return res
	}
	if e.journal == nil {
		res.Message = "The agent has no state directory to keep a journal in, so it will not change CrowdSec"
		return res
	}
	if msg := e.recoverJournal(ctx); msg != "" {
		step("Put back a change that was interrupted", true, msg)
	}
	catalog, files, hash, _, err := e.state(ctx)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	if in.ExpectEngine != "" && in.ExpectEngine != e.identity() {
		res.Stale, res.Message = true, "CrowdSec runs in a different place (another container, or on the host) than when this plan was made; nothing was changed. Make a new plan."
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
		key := h.op.Kind + ":" + h.op.Name
		x, known := byKey[key]
		switch {
		case !known && !in.HubUpdate:
			res.Message = h.op.Name + " is not in the hub"
			return res
		case x.Local:
			res.Message = h.op.Name + " is a local item; WeManageIt does not change local items"
			return res
		case x.Tainted && !forced[key] && h.op.Action != crowdsecconf.Install:
			res.Message = h.op.Name + " was changed locally; confirm overwriting it"
			return res
		}
	}
	var dbDir, dbName string
	var pg pgConn
	switch {
	case pgRestore:
		var isPG bool
		if pg, isPG, err = postgresConfig(files["config.yaml"]); err != nil || !isPG {
			res.Message = "The backup holds a PostgreSQL dump, and this Local API does not keep its data in PostgreSQL"
			if err != nil {
				res.Message = err.Error()
			}
			return res
		}
		if e.pgDump == nil || e.pgRestore == nil {
			res.Message = "pg_dump and pg_restore are not available to the agent on this host, so the PostgreSQL database cannot be restored here"
			return res
		}
		if now, _ := crowdsecconf.PostgresTarget(files["config.yaml"]); in.DatabaseTarget == "" || now != in.DatabaseTarget {
			res.Message = "config.yaml now points the Local API at another PostgreSQL database than the one this backup was taken from, so nothing was changed"
			return res
		}
		if !in.AllowSuperuser {
			super, serr := true, errors.New("psql is not available to the agent")
			if e.pgSuper != nil {
				super, serr = e.pgSuper(ctx, pg)
			}
			switch {
			case serr != nil:
				res.Message = "Could not check whether CrowdSec's database role is a PostgreSQL superuser (" + serr.Error() + "), so nothing was changed; confirm it in a new plan to restore anyway"
				return res
			case super:
				res.Message = "CrowdSec's database role is a PostgreSQL superuser, so the dump could change anything in that server; nothing was changed. Confirm it in a new plan to restore anyway"
				return res
			}
		}
	case in.Database != nil:
		if dbDir, dbName, err = databasePath(files["config.yaml"]); err != nil {
			res.Message = err.Error()
			return res
		}
	}
	rec := &csRecord{Started: time.Now().UTC(), Engine: e.identity(), Before: installedKeys(catalog), Files: []csFileRec{}, Snaps: []csSnap{}}
	for _, ch := range changes {
		fr := csFileRec{Rel: ch.rel, Meta: csMeta{Perm: filePerm(ch.rel), UID: -1, GID: -1}}
		if b, ok := files[ch.rel]; ok {
			meta, err := e.files.stat(ch.dir, ch.name)
			if err != nil {
				res.Message = "Could not read the mode and owner of " + ch.rel + "; nothing was changed"
				return res
			}
			fr.Old, fr.Existed, fr.Meta = b, true, meta
			if crowdsecconf.OwnNotification(ch.rel) && !bytes.HasPrefix(b, []byte(crowdsecconf.OwnHeader)) {
				res.Message = ch.rel + " was not written by WeManageIt, so it is not overwritten or removed; nothing was changed"
				return res
			}
		}
		rec.Files = append(rec.Files, fr)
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
	// Keep a copy of every hub item an upgrade or removal replaces, so
	// putting back restores the version that was there.
	budget := csSnapshotMax
	for _, h := range hub {
		if h.op.Action == crowdsecconf.Install {
			continue
		}
		snaps, missing := e.snapshot(ctx, h.op, &budget)
		rec.Snaps = append(rec.Snaps, snaps...)
		for _, m := range missing {
			step("Keep a copy of "+m, false, "No copy could be kept: putting back would leave it at the new version")
		}
	}
	if in.Database != nil {
		rec.DB = &csDBRec{Dir: dbDir, Name: dbName, Postgres: pgRestore, Kept: map[string]csMeta{}}
	}
	if err := e.journal.save(rec); err != nil {
		res.Message = "Could not keep a journal of the change, so nothing was changed: " + err.Error()
		return res
	}
	save := func() { _ = e.journal.save(rec) }
	// Apply.
	rollback := func(reason string) {
		res.RolledBack = true
		uctx, cancel := detached(ctx)
		defer cancel()
		if !e.undo(uctx, rec, step) {
			reason += ". Some steps could not be put back: check CrowdSec on this Server"
		}
		_ = e.journal.clear()
		res.Health, _ = e.healthy(uctx)
		res.Message = reason
	}
	const cancelled = "The change was cancelled before it finished, so everything was put back"
	if in.HubUpdate {
		out, code, err := e.cscli(ctx, "hub", "update")
		ok := err == nil && code == 0
		step("Refresh the hub index", ok, firstLine(out))
		if !ok {
			_ = e.journal.clear()
			res.Message = "cscli hub update failed; nothing was changed"
			return res
		}
	}
	for _, h := range hub {
		if ctx.Err() != nil {
			rollback(cancelled)
			return res
		}
		rec.Hub, rec.Changed = append(rec.Hub, h.op), true
		save()
		out, code, err := e.cscli(ctx, h.args...)
		ok := err == nil && code == 0
		step(fmt.Sprintf("%s %s", h.op.Action, h.op.Name), ok, firstLine(out))
		if !ok {
			rollback("cscli refused " + h.op.Action + " " + h.op.Name + "; everything was put back")
			return res
		}
	}
	for i, ch := range changes {
		if ctx.Err() != nil {
			rollback(cancelled)
			return res
		}
		rec.Files[i].Written, rec.Changed = true, true
		save()
		var err error
		if ch.remove {
			err = e.files.remove(ch.dir, ch.name)
		} else {
			meta := rec.Files[i].Meta
			if class, _ := crowdsecconf.Class(ch.rel); class == crowdsecconf.ClassNotification {
				// Notification files hold webhook secrets: always root's, 0600,
				// whatever the file had before.
				meta = csMeta{Perm: 0o600, UID: 0, GID: 0}
			}
			err = e.files.write(ch.dir, ch.name, ch.content, meta)
		}
		step("Write "+ch.rel, err == nil, errText(err))
		if err != nil {
			rollback("Could not write " + ch.rel + "; everything was put back")
			return res
		}
	}
	if ctx.Err() != nil {
		rollback(cancelled)
		return res
	}
	out, code, err := e.crowdsec(ctx, "-t")
	res.Validated = err == nil && code == 0
	step("CrowdSec configuration test", res.Validated, firstLine(out))
	if !res.Validated {
		if ctx.Err() != nil {
			rollback(cancelled)
			return res
		}
		rollback("CrowdSec's configuration test failed, so CrowdSec was not reloaded and everything was put back: " + firstLine(out))
		return res
	}
	// From here on the change is made: reloading, restarting and checking
	// run to the end with their own time limit.
	uctx, cancel := detached(ctx)
	defer cancel()
	if pgRestore {
		err = e.replacePostgres(uctx, rec, pg, in.Database, save)
		step("Restore the PostgreSQL database with pg_restore", err == nil, errText(err))
	} else if in.Database != nil {
		err = e.replaceDatabase(uctx, rec, in.Database, in.DatabaseWAL, save)
		step("Restore the database", err == nil, errText(err))
	} else {
		rec.Reloading = true
		save()
		since := time.Now()
		err = e.reload(uctx)
		step("Reload CrowdSec", err == nil, errText(err))
		if err == nil {
			if e.waitReload(uctx, since) {
				step("CrowdSec confirmed the reload in its log", true, "")
			} else {
				step("Confirm the reload in CrowdSec's log", false, "The log did not show the reload within 30 seconds; its health was checked after that wait")
			}
		}
	}
	res.Reloaded = err == nil
	h, ok := e.healthy(uctx)
	res.Health = h
	if err != nil || !ok {
		rollback("CrowdSec did not come back after the change, so it was put back")
		return res
	}
	// Registrations removed since the backup, which the restore brought
	// back with their old keys, are removed again.
	for _, d := range []struct {
		kind  string
		names []string
	}{{"bouncers", in.DeleteBouncers}, {"machines", in.DeleteMachines}} {
		for _, n := range d.names {
			out, code, err := e.cscli(uctx, d.kind, "delete", n)
			ok := err == nil && code == 0
			step("Remove "+strings.TrimSuffix(d.kind, "s")+" "+n+" again", ok, firstLine(out))
			if !ok {
				rollback("Could not remove " + strings.TrimSuffix(d.kind, "s") + " " + n + " again after the restore, so the database was put back")
				return res
			}
		}
	}
	_ = e.journal.clear()
	if _, _, hash, _, err := e.state(uctx); err == nil {
		res.StateHash = hash
	}
	res.OK, res.Message = true, "Applied, tested and reloaded"
	return res
}

// replaceDatabase stops CrowdSec, keeps the current database (and its
// -wal and -shm files) in the journal, read only once CrowdSec has
// stopped, removes the -wal and -shm files that belong to it, writes the
// new database and starts CrowdSec again.
func (e *csEngine) replaceDatabase(ctx context.Context, rec *csRecord, db, wal []byte, save func()) error {
	rec.DB.Stopped = true
	save()
	err := e.stop(ctx)
	if err == nil {
		err = e.keepDatabase(rec)
	}
	if err == nil {
		save()
		rec.DB.Written = true
		save()
		meta := csMeta{Perm: 0o600, UID: -1, GID: -1}
		if m, ok := rec.DB.Kept[rec.DB.Name]; ok {
			meta = m
		}
		for _, n := range []string{rec.DB.Name + "-wal", rec.DB.Name + "-shm"} {
			if err == nil {
				err = e.files.remove(rec.DB.Dir, n)
			}
		}
		if err == nil {
			err = e.files.write(rec.DB.Dir, rec.DB.Name, db, meta)
		}
		if err == nil && len(wal) > 0 {
			err = e.files.write(rec.DB.Dir, rec.DB.Name+"-wal", wal, meta)
		}
	}
	if serr := e.start(ctx); err == nil {
		err = serr
	}
	return err
}

// keepDatabase copies the database and its -wal and -shm files into the
// journal.
func (e *csEngine) keepDatabase(rec *csRecord) error {
	for _, n := range []string{rec.DB.Name, rec.DB.Name + "-wal", rec.DB.Name + "-shm"} {
		b, err := e.files.read(rec.DB.Dir, n, csDatabaseMax)
		if errors.Is(err, errCSMissing) {
			continue
		}
		if err != nil {
			return errors.New("Could not keep the current database: " + err.Error())
		}
		meta, err := e.files.stat(rec.DB.Dir, n)
		if err != nil {
			return errors.New("Could not keep the current database: " + err.Error())
		}
		if err := e.journal.keep(n, b); err != nil {
			return errors.New("Could not keep the current database: " + err.Error())
		}
		rec.DB.Kept[n] = meta
	}
	return nil
}

// waitReload waits for CrowdSec's log to show a reload since a time.
func (e *csEngine) waitReload(ctx context.Context, since time.Time) bool {
	if e.reloaded == nil {
		return false
	}
	for i := 0; i <= int(csReloadWait/csReloadPause); i++ {
		if ctx.Err() != nil {
			return false
		}
		if e.reloaded(ctx, since) {
			return true
		}
		if e.sleep != nil {
			e.sleep(csReloadPause)
		}
	}
	return false
}

// installedKeys are the installed hub items from the hub, as kind:name.
func installedKeys(catalog []agentprotocol.CrowdSecHubEntry) []string {
	out := []string{}
	for _, x := range catalog {
		if x.Installed && !x.Local {
			out = append(out, x.Kind+":"+x.Name)
		}
	}
	sort.Strings(out)
	return out
}

// hubFile is a hub item's file in the hub directory, from the relative
// path cscli inspect reports: only a plain YAML path below the item's kind.
func hubFile(kind, rel string) (dir, name string, ok bool) {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || !strings.HasPrefix(rel, kind+"/") || !(strings.HasSuffix(rel, ".yaml") || strings.HasSuffix(rel, ".yml")) {
		return "", "", false
	}
	d, n := path.Split(rel)
	if _, err := idsSegments(d); err != nil || !idsNameOK(n) {
		return "", "", false
	}
	return path.Join(csHubDir, d), n, true
}

// snapshot keeps the hub files of an item (and of every item a collection
// brings, nested collections too) before an upgrade or removal. It reports
// the items no copy could be kept of.
func (e *csEngine) snapshot(ctx context.Context, op agentprotocol.CrowdSecHubOp, budget *int) ([]csSnap, []string) {
	items := []string{op.Kind + ":" + op.Name}
	if op.Kind == "collections" {
		for _, deps := range e.inspect(ctx, []agentprotocol.CrowdSecHubOp{op}) {
			items = append(items, deps...)
		}
	}
	var out []csSnap
	var missing []string
	seen := map[string]bool{}
	for _, key := range items {
		kind, name, _ := strings.Cut(key, ":")
		if seen[key] || !crowdsecconf.ValidKind(kind) || !crowdsecconf.ValidItem(name) {
			continue
		}
		seen[key] = true
		if *budget <= 0 {
			missing = append(missing, name)
			continue
		}
		*budget--
		raw, code, err := e.cscli(ctx, kind, "inspect", name, "-o", "json")
		var it struct {
			Path         string `json:"path"`
			LocalVersion string `json:"local_version"`
		}
		if err != nil || code != 0 || json.Unmarshal([]byte(raw), &it) != nil {
			missing = append(missing, name)
			continue
		}
		dir, file, ok := hubFile(kind, it.Path)
		if !ok {
			missing = append(missing, name)
			continue
		}
		b, err := e.files.read(dir, file, csFileMax)
		if err != nil {
			missing = append(missing, name)
			continue
		}
		meta, err := e.files.stat(dir, file)
		if err != nil {
			meta = csMeta{Perm: 0o644, UID: -1, GID: -1}
		}
		out = append(out, csSnap{Item: key, Version: csText(it.LocalVersion, 40), Dir: dir, Name: file, Data: b, Meta: meta})
	}
	return out, missing
}

// undo puts a journalled change back: hub items to the set installed
// before (removing what the change brought, installing what it removed),
// the kept copies of upgraded or removed items written back, files
// restored, the database put back, and CrowdSec started or reloaded.
// Each step says exactly what was put back. It reports whether every step
// worked.
func (e *csEngine) undo(ctx context.Context, rec *csRecord, step func(name string, ok bool, msg string)) bool {
	ok := true
	note := func(name string, err error) {
		if err != nil {
			ok = false
		}
		step(name, err == nil, errText(err))
	}
	cscli := func(args ...string) error {
		out, code, err := e.cscli(ctx, args...)
		if err == nil && code != 0 {
			err = errors.New(firstLine(out))
		}
		return err
	}
	if len(rec.Hub) > 0 {
		before := map[string]bool{}
		for _, k := range rec.Before {
			before[k] = true
		}
		now := func() map[string]bool {
			out, code, err := e.cscli(ctx, "hub", "list", "-a", "-o", "json")
			m := map[string]bool{}
			if err != nil || code != 0 {
				return nil
			}
			catalog, _, err := parseCatalog([]byte(out))
			if err != nil {
				return nil
			}
			for _, k := range installedKeys(catalog) {
				m[k] = true
			}
			return m
		}
		current := now()
		if current == nil {
			note("Read the installed hub items", errors.New("cscli hub list failed"))
		} else {
			var extra []string
			for k := range current {
				if !before[k] {
					extra = append(extra, k)
				}
			}
			sort.Strings(extra)
			for _, k := range extra {
				kind, name, _ := strings.Cut(k, ":")
				if args, err := crowdsecconf.HubArgs(crowdsecconf.Remove, kind, name, false); err == nil {
					note("Removed "+name+", which the change installed", cscli(args...))
				}
			}
			if current = now(); current != nil {
				for _, k := range rec.Before {
					if current[k] {
						continue
					}
					kind, name, _ := strings.Cut(k, ":")
					if args, err := crowdsecconf.HubArgs(crowdsecconf.Install, kind, name, false); err == nil {
						note("Installed "+name+" again, which the change removed", cscli(args...))
					}
				}
			}
		}
		for _, s := range rec.Snaps {
			_, name, _ := strings.Cut(s.Item, ":")
			label := "Put back " + name
			if s.Version != "" {
				label += " version " + s.Version
			}
			note(label+" from the copy kept before the change", e.files.write(s.Dir, s.Name, s.Data, s.Meta))
		}
	}
	for _, f := range rec.Files {
		if !f.Written {
			continue
		}
		dir, name, err := csSplit(f.Rel)
		if err != nil {
			note("Put back "+f.Rel, err)
			continue
		}
		if f.Existed {
			note("Put back "+f.Rel+" as it was", e.files.write(dir, name, f.Old, f.Meta))
		} else {
			note("Removed "+f.Rel+", which the change added", e.files.remove(dir, name))
		}
	}
	switch {
	case rec.DB != nil && rec.DB.Stopped && rec.DB.Postgres:
		if rec.DB.Written {
			_ = e.stop(ctx)
			note("Put back the PostgreSQL database as it was before the restore", e.undoPostgres(ctx))
		}
		if e.running == nil || !e.running(ctx) {
			note("Started CrowdSec", e.start(ctx))
		}
	case rec.DB != nil && rec.DB.Stopped:
		if rec.DB.Written {
			_ = e.stop(ctx)
			var err error
			for _, n := range []string{rec.DB.Name, rec.DB.Name + "-wal", rec.DB.Name + "-shm"} {
				meta, kept := rec.DB.Kept[n]
				if !kept {
					if rerr := e.files.remove(rec.DB.Dir, n); err == nil {
						err = rerr
					}
					continue
				}
				b, rerr := e.journal.kept(n)
				if rerr == nil {
					rerr = e.files.write(rec.DB.Dir, n, b, meta)
				}
				if err == nil {
					err = rerr
				}
			}
			note("Put back the Local API database as it was before the restore", err)
		}
		if e.running == nil || !e.running(ctx) {
			note("Started CrowdSec", e.start(ctx))
		}
	case rec.Changed && rec.Reloading:
		note("Reloaded CrowdSec with what was put back", e.reload(ctx))
		if e.running != nil && !e.running(ctx) {
			note("Started CrowdSec", e.start(ctx))
		}
	}
	return ok
}

// recoverJournal puts back a change an earlier task left unfinished (the
// agent stopped, or the task was cut short) and says what it did.
func (e *csEngine) recoverJournal(ctx context.Context) string {
	if e.journal == nil {
		return ""
	}
	rec, err := e.journal.load()
	if err != nil {
		_ = e.journal.clear()
		return "The journal of an interrupted CrowdSec change could not be read and was removed: check CrowdSec on this Server"
	}
	if rec == nil {
		return ""
	}
	at := rec.Started.UTC().Format(time.RFC3339)
	if rec.Engine != e.identity() {
		_ = e.journal.clear()
		return "A CrowdSec change interrupted at " + at + " was not put back: CrowdSec now runs somewhere else"
	}
	uctx, cancel := detached(ctx)
	defer cancel()
	var done, failed []string
	ok := e.undo(uctx, rec, func(name string, ok bool, _ string) {
		if ok {
			done = append(done, name)
		} else {
			failed = append(failed, name)
		}
	})
	_ = e.journal.clear()
	msg := "A CrowdSec change interrupted at " + at + " was put back"
	if len(done) > 0 {
		msg += ": " + strings.Join(done, "; ")
	}
	if !ok {
		msg += ". These steps failed, check CrowdSec: " + strings.Join(failed, "; ")
	}
	return csText(msg, 2000)
}

// csRecord is the journal of a change in progress: what to put back
// should it not finish.
type csRecord struct {
	Started time.Time `json:"started"`
	Engine  string    `json:"engine"`
	// Before are the hub items installed before (kind:name).
	Before []string `json:"before"`
	// Hub are the hub actions started, in order.
	Hub   []agentprotocol.CrowdSecHubOp `json:"hub"`
	Snaps []csSnap                      `json:"snaps"`
	Files []csFileRec                   `json:"files"`
	DB    *csDBRec                      `json:"db,omitempty"`
	// Changed says hub items or files changed; Reloading that CrowdSec
	// was asked to load them, so putting back reloads it. A change put
	// back before that never reached the running CrowdSec.
	Changed   bool `json:"changed"`
	Reloading bool `json:"reloading,omitempty"`
}

// csSnap is a hub item's file as it was before an upgrade or removal.
type csSnap struct {
	Item    string `json:"item"`
	Version string `json:"version"`
	Dir     string `json:"dir"`
	Name    string `json:"name"`
	Data    []byte `json:"data"`
	Meta    csMeta `json:"meta"`
}

// csFileRec is a managed file a change writes or removes.
type csFileRec struct {
	Rel     string `json:"rel"`
	Existed bool   `json:"existed"`
	Old     []byte `json:"old,omitempty"`
	Meta    csMeta `json:"meta"`
	Written bool   `json:"written"`
}

// csDBRec is a database restore or copy: Stopped once CrowdSec is being
// stopped, Kept the files kept (in the journal) with their mode and owner,
// Written once the new database is being written.
type csDBRec struct {
	Dir     string            `json:"dir"`
	Name    string            `json:"name"`
	Stopped bool              `json:"stopped"`
	Kept    map[string]csMeta `json:"kept"`
	Written bool              `json:"written"`
	// Postgres marks a PostgreSQL restore: Kept holds postgres.dump, and
	// the connection is read again from config.yaml to put it back.
	Postgres bool `json:"postgres,omitempty"`
}

// csJournal keeps a change's journal.
type csJournal interface {
	load() (*csRecord, error)
	save(*csRecord) error
	clear() error
	keep(name string, b []byte) error
	kept(name string) ([]byte, error)
}

// fileJournal keeps the journal in a directory of the agent's own state
// directory, private to root: it holds copies of credentials files and
// the database while a change runs, and is removed when it ends.
type fileJournal struct{ dir string }

func (j fileJournal) file(name string) string { return filepath.Join(j.dir, name) }

func (j fileJournal) write(name string, b []byte) error {
	if err := os.MkdirAll(j.dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(j.dir, 0o700); err != nil {
		return err
	}
	tmp := j.file(name + ".tmp")
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, j.file(name))
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func (j fileJournal) load() (*csRecord, error) {
	b, err := os.ReadFile(j.file("journal.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec csRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (j fileJournal) save(rec *csRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return j.write("journal.json", b)
}

func (j fileJournal) clear() error { return os.RemoveAll(j.dir) }

func (j fileJournal) keep(name string, b []byte) error {
	if !idsNameOK(name) {
		return errIDSName
	}
	return j.write("db-"+name, b)
}

func (j fileJournal) kept(name string) ([]byte, error) {
	if !idsNameOK(name) {
		return nil, errIDSName
	}
	return os.ReadFile(j.file("db-" + name))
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
	if in.Database {
		// Copying the database stops CrowdSec briefly: not while a change runs.
		if !c.crowdsecBusy.TryLock() {
			return agentprotocol.CrowdSecBackup{Message: "Another CrowdSec change is running on this Server; back up again when it ends", Files: []agentprotocol.CrowdSecBackupFile{}, Hub: []string{}}
		}
		defer c.crowdsecBusy.Unlock()
		if msg := e.recoverJournal(ctx); msg != "" {
			slog.WarnContext(ctx, "CrowdSec: put back an interrupted change", "message", msg)
		}
	}
	return e.backup(ctx, in)
}

func (e *csEngine) backup(ctx context.Context, in agentprotocol.CrowdSecBackupRequest) agentprotocol.CrowdSecBackup {
	res := agentprotocol.CrowdSecBackup{Engine: e.identity(), Files: []agentprotocol.CrowdSecBackupFile{}, Hub: []string{}}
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
		if conn, isPG, err := postgresConfig(files["config.yaml"]); isPG {
			if err != nil {
				res.DatabaseNote = err.Error()
			} else {
				res.Database, res.DatabaseNote = e.dumpPostgres(ctx, conn)
			}
		} else if dir, name, err := databasePath(files["config.yaml"]); err != nil {
			res.DatabaseNote = err.Error()
		} else {
			res.Database, res.DatabaseWAL, res.DatabaseNote = e.copyDatabase(ctx, dir, name)
		}
	}
	res.OK = true
	return res
}

// copyDatabase copies the Local API's database consistently: CrowdSec is
// stopped for the copy (journalled, so an agent that stops meanwhile
// starts it again on its next task) and started again whatever happens.
func (e *csEngine) copyDatabase(ctx context.Context, dir, name string) (db, wal []byte, note string) {
	if e.journal == nil {
		return nil, nil, "The agent has no state directory, so the Local API database was left out"
	}
	if _, err := e.files.stat(dir, name); errors.Is(err, errCSMissing) {
		return nil, nil, "No Local API database here"
	}
	rec := &csRecord{Started: time.Now().UTC(), Engine: e.identity(), Files: []csFileRec{}, Snaps: []csSnap{}, DB: &csDBRec{Dir: dir, Name: name, Stopped: true, Kept: map[string]csMeta{}}}
	if err := e.journal.save(rec); err != nil {
		return nil, nil, "Could not keep a journal, so the Local API database was left out: " + err.Error()
	}
	uctx, cancel := detached(ctx)
	defer cancel()
	defer func() { _ = e.journal.clear() }()
	started := time.Now()
	if err := e.stop(uctx); err != nil {
		_ = e.start(uctx)
		return nil, nil, "Could not stop CrowdSec to copy its database: " + err.Error()
	}
	db, err := e.files.read(dir, name, csDatabaseMax)
	if err == nil {
		wal, err = e.files.read(dir, name+"-wal", csDatabaseMax)
		if errors.Is(err, errCSMissing) {
			wal, err = nil, nil
		}
	}
	serr := e.start(uctx)
	switch {
	case errors.Is(err, errIDSLarge):
		return nil, nil, "The Local API database is larger than 48 MiB and was left out"
	case errors.Is(err, errCSMissing):
		return nil, nil, "No Local API database here"
	case err != nil:
		return nil, nil, "Could not read the Local API database: " + err.Error()
	case !bytes.HasPrefix(db, sqliteHeader):
		return nil, nil, "The Local API database is not a SQLite database and was left out"
	case serr != nil:
		return db, wal, "CrowdSec did not start again after the copy: " + serr.Error()
	}
	return db, wal, fmt.Sprintf("CrowdSec was stopped for %d seconds while its database was copied", int(time.Since(started).Seconds()+0.5))
}
