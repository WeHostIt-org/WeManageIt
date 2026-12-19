package proxmox

// Host configuration backups: each node's configuration (/etc/pve, the
// network, corosync, APT sources and chosen units) is captured through
// its agent, sealed with the vault and kept in the database, on a
// schedule and before changes. Captures are compared for drift, checked
// by restore drills, optionally copied (without secrets) to a Git
// repository, and turned into a rebuild runbook draft.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func (m *Module) registerHostBackup(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/host-backups", m.hostBackups)
	mux.HandleFunc("POST /api/proxmox/{id}/host-backups/{node}", m.captureNow)
	mux.HandleFunc("POST /api/proxmox/{id}/host-backups/{backup}/reveal", m.revealHostBackup)
	mux.HandleFunc("POST /api/proxmox/{id}/host-backups/{backup}/drill", m.drillNow)
	mux.HandleFunc("GET /api/proxmox/{id}/host-backups/{backup}/runbook", m.rebuildRunbook)
	m.Jobs.Handle("proxmox.host-backup", m.runCapture)
}

const hostBackupSchema = `CREATE TABLE IF NOT EXISTS proxmox_host_backups(id uuid PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 node text NOT NULL,taken_at timestamptz NOT NULL DEFAULT now(),reason text NOT NULL DEFAULT '',manifest jsonb NOT NULL DEFAULT '{}',archive text NOT NULL,
 size bigint NOT NULL DEFAULT 0,changed integer NOT NULL DEFAULT 0,git_sha text NOT NULL DEFAULT '',git_error text NOT NULL DEFAULT '',
 drill_at timestamptz,drill_ok boolean,drill_message text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS proxmox_host_backups_node ON proxmox_host_backups(integration_id,node,taken_at DESC);`

// hostBackupKeep is how many captures are kept per node.
const hostBackupKeep = 30

// hostFiles are captured on every node; Units adds to them.
var hostFiles = []string{"/etc/pve", "/etc/network/interfaces", "/etc/network/interfaces.d", "/etc/hosts", "/etc/hostname", "/etc/resolv.conf",
	"/etc/corosync", "/etc/vzdump.conf", "/etc/apt/sources.list", "/etc/apt/sources.list.d", "/etc/default/grub", "/etc/modprobe.d",
	"/etc/modules", "/etc/kernel/cmdline", "/etc/fstab", "/etc/sysctl.d", "/etc/crontab", "/etc/cron.d", "/etc/ssh/sshd_config"}

// gitFiles are the only files the Git copy takes: configuration known to
// hold no secret files, and even then redacted by key (redact).
var gitFiles = []string{"etc/network/interfaces", "etc/network/interfaces.d/*", "etc/hosts", "etc/hostname", "etc/resolv.conf",
	"etc/pve/storage.cfg", "etc/pve/datacenter.cfg", "etc/pve/corosync.conf", "etc/pve/user.cfg", "etc/pve/jobs.cfg", "etc/pve/vzdump.cron",
	"etc/pve/firewall/*.fw", "etc/pve/nodes/*/host.fw", "etc/pve/ha/*.cfg", "etc/pve/sdn/*.cfg", "etc/pve/notifications.cfg",
	"etc/pve/nodes/*/qemu-server/*.conf", "etc/pve/nodes/*/lxc/*.conf", "etc/pve/qemu-server/*.conf", "etc/pve/lxc/*.conf",
	"etc/vzdump.conf", "etc/apt/sources.list", "etc/apt/sources.list.d/*.list", "etc/apt/sources.list.d/*.sources", "etc/default/grub",
	"etc/modprobe.d/*.conf", "etc/modules", "etc/kernel/cmdline", "etc/fstab", "etc/sysctl.d/*.conf", "etc/crontab", "etc/cron.d/*",
	"etc/ssh/sshd_config", "etc/corosync/corosync.conf", "etc/systemd/system/*.service", "etc/systemd/system/*.timer",
	"etc/systemd/system/*.socket", "etc/systemd/system/*.mount", "etc/systemd/system/*.path"}

// gitSafe says whether a captured file may go to the Git copy.
func gitSafe(name string) bool {
	if secretFile(name) {
		return false
	}
	for _, p := range gitFiles {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

var (
	secretKey     = regexp.MustCompile(`(?im)^(\s*[\w.-]*(?:client-key|password|passwd|token|secret|key|wpa-[\w-]+|cipassword|credentials?)[\w.-]*\s*[:= ]\s*)\S.*$`)
	urlCredential = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`)
	environment   = regexp.MustCompile(`(?m)^(\s*Environment\s*=).*$`)
)

// redact blanks the values of secret-looking keys, credentials in URLs and
// systemd Environment= lines.
func redact(b []byte) []byte {
	b = secretKey.ReplaceAll(b, []byte("${1}<redacted>"))
	b = urlCredential.ReplaceAll(b, []byte("${1}<redacted>@"))
	return environment.ReplaceAll(b, []byte("${1}<redacted>"))
}

// secretFile names what never goes to Git: keys, password and token files.
func secretFile(name string) bool {
	base := path.Base(name)
	return strings.Contains(name, "/priv/") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".pem") && strings.Contains(base, "key") ||
		slices.Contains([]string{"shadow.cfg", "token.cfg", "tfa.cfg", "authkey.key", "authkey.pub.old", "authorized_keys", "known_hosts"}, base) ||
		strings.HasPrefix(name, "etc/corosync/authkey")
}

// captureSecrets are left out of captures unless the administrator opts
// in: the cluster's auth key, the token secrets and the root CA key.
var captureSecrets = []string{"etc/pve/priv/authkey.key", "etc/pve/priv/token.cfg", "etc/pve/priv/pve-root-ca.key"}

func captureScript(units []string, secrets bool) string {
	files := slices.Clone(hostFiles)
	for _, u := range units {
		if strings.HasPrefix(u, "/etc/cron.d/") {
			files = append(files, u)
		} else {
			files = append(files, "/etc/systemd/system/"+u)
		}
	}
	return `set -e
list=""
for f in ` + strings.Join(files, " ") + `; do [ -e "$f" ] && list="$list ${f#/}"; done
cd /
echo "WMI-MANIFEST"
find $list -type f -size -4M ! -path 'etc/pve/.*' ` + excludeFind(secrets) + ` -print0 2>/dev/null | xargs -0 -r sha256sum
echo "WMI-ARCHIVE"
tar --ignore-failed-read --exclude='etc/pve/.*' ` + excludeTar(secrets) + ` -czf - $list 2>/dev/null | base64 -w0
echo
echo "WMI-END"
`
}

// excludeFind and excludeTar leave the secrets out unless opted in.
func excludeFind(secrets bool) string {
	if secrets {
		return ""
	}
	parts := []string{}
	for _, f := range captureSecrets {
		parts = append(parts, "! -path '"+f+"'")
	}
	return strings.Join(parts, " ")
}

func excludeTar(secrets bool) string {
	if secrets {
		return ""
	}
	parts := []string{}
	for _, f := range captureSecrets {
		parts = append(parts, "--exclude='"+f+"'")
	}
	return strings.Join(parts, " ")
}

// HostBackup is a capture of a node's configuration, without its content.
type HostBackup struct {
	ID           string     `json:"id"`
	Node         string     `json:"node"`
	TakenAt      time.Time  `json:"takenAt"`
	Reason       string     `json:"reason"`
	Files        int        `json:"files"`
	Size         int64      `json:"size"`
	Changed      int        `json:"changed"`
	GitSHA       string     `json:"gitSha"`
	GitError     string     `json:"gitError"`
	DrillAt      *time.Time `json:"drillAt"`
	DrillOK      *bool      `json:"drillOk"`
	DrillMessage string     `json:"drillMessage"`
}

// HostBackups lists the captures and the nodes no capture covers.
type HostBackups struct {
	Backups    []HostBackup `json:"backups"`
	NotCovered []string     `json:"notCovered"`
	Drift      []HostDrift  `json:"drift"`
}

// HostDrift is what changed on a node between its last two captures.
type HostDrift struct {
	Node    string   `json:"node"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

func parseCapture(out string) (manifest map[string]string, archive []byte, err error) {
	man, rest, ok := strings.Cut(out, "WMI-ARCHIVE")
	_, man, ok2 := strings.Cut(man, "WMI-MANIFEST")
	enc, _, ok3 := strings.Cut(rest, "WMI-END")
	if !ok || !ok2 || !ok3 {
		return nil, nil, errors.New("The agent's answer was not a capture")
	}
	manifest = map[string]string{}
	for _, l := range strings.Split(man, "\n") {
		sum, name, found := strings.Cut(strings.TrimSpace(l), "  ")
		// sha256sum names files as given (/etc/...); tar stores them
		// without the leading slash, and so does the manifest.
		name = strings.TrimPrefix(name, "/")
		if found && len(sum) == 64 && len(manifest) < 20000 && !strings.Contains(name, "..") {
			manifest[name] = sum
		}
	}
	archive, err = base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
	if err != nil || len(archive) == 0 {
		return nil, nil, errors.New("The capture's archive could not be read")
	}
	if len(manifest) == 0 {
		return nil, nil, errors.New("The capture found no configuration files")
	}
	return manifest, archive, nil
}

// readArchive opens a capture's archive, at most 256 MiB unpacked.
func readArchive(archive []byte) (map[string][]byte, error) {
	z, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	t := tar.NewReader(io.LimitReader(z, 256<<20))
	files := map[string][]byte{}
	for {
		h, err := t.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || strings.Contains(h.Name, "..") || h.Size > 4<<20 {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(t, 4<<20))
		if err != nil {
			return nil, err
		}
		files[strings.TrimPrefix(h.Name, "./")] = b
	}
}

// capture runs a capture of one node and keeps it.
func (m *Module) capture(ctx context.Context, cluster, node, reason string, out io.Writer) (string, error) {
	if m.HostRun == nil {
		return "", errors.New("No agent can reach the nodes")
	}
	set, _ := m.provisionSettings(ctx)
	server := m.nodeServer(set, cluster, node)
	if server == "" {
		return "", errors.New("Set the Server whose agent runs on " + node + " to capture its configuration")
	}
	s := m.adminSettings(ctx, cluster)
	exit, text, err := m.nodeRun(ctx, server, captureScript(s.Units, s.CaptureSecrets), 300)
	if err != nil || exit != 0 {
		return "", fmt.Errorf("The capture failed on %s: %s", node, firstNonEmpty(errString(err), fmt.Sprintf("exit code %d", exit)))
	}
	manifest, archive, err := parseCapture(text)
	if err != nil {
		return "", err
	}
	prev := map[string]string{}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT manifest FROM proxmox_host_backups WHERE integration_id::text=$1 AND node=$2 ORDER BY taken_at DESC LIMIT 1`, cluster, node).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &prev)
	}
	d := diffManifest(prev, manifest)
	changed := len(d.Added) + len(d.Removed) + len(d.Changed)
	man, _ := json.Marshal(manifest)
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_host_backups(id,integration_id,node,reason,manifest,archive,size,changed) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		id, cluster, node, clean(reason, 200), man, m.Vault.SealFor("proxmox.hostbackup", id, base64.StdEncoding.EncodeToString(archive)), len(archive), changed); err != nil {
		return "", errors.New("Could not keep the capture")
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM proxmox_host_backups WHERE integration_id::text=$1 AND node=$2 AND id NOT IN
 (SELECT id FROM proxmox_host_backups WHERE integration_id::text=$1 AND node=$2 ORDER BY taken_at DESC LIMIT $3)`, cluster, node, hostBackupKeep)
	if out != nil {
		fmt.Fprintf(out, "Captured %d files of %s (%d changed since the last capture).\n", len(manifest), node, changed)
	}
	if s.GitRepository != "" && m.GitCopy != nil && (changed > 0 || len(prev) == 0) {
		m.gitCopy(ctx, id, cluster, node, s, archive)
	}
	return id, nil
}

// gitCopy commits the capture's files, without secrets, to the chosen
// repository.
func (m *Module) gitCopy(ctx context.Context, id, cluster, node string, s AdminSettings, archive []byte) {
	files, err := readArchive(archive)
	sha := ""
	if err == nil {
		copyFiles := map[string][]byte{}
		var name string
		_ = m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&name)
		dir := path.Join(strings.Trim(s.GitPath, "/"), safeSegment(name), node)
		for f, b := range files {
			if gitSafe(f) {
				copyFiles[path.Join(dir, f)] = redact(b)
			}
		}
		sha, err = m.GitCopy(ctx, s.GitRepository, dir, copyFiles, "Proxmox configuration of "+node)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_host_backups SET git_sha=$2,git_error=$3 WHERE id=$1`, id, clean(sha, 64), clean(errString(err), 300))
}

func safeSegment(s string) string {
	b := []byte(strings.ToLower(s))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			b[i] = '-'
		}
	}
	return firstNonEmpty(string(b), "cluster")
}

func diffManifest(a, b map[string]string) HostDrift {
	d := HostDrift{Added: []string{}, Removed: []string{}, Changed: []string{}}
	for k, v := range b {
		if old, ok := a[k]; !ok {
			d.Added = append(d.Added, k)
		} else if old != v {
			d.Changed = append(d.Changed, k)
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			d.Removed = append(d.Removed, k)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Changed)
	return d
}

// captureBefore captures a node before a change, noting a failure in the
// job's output without stopping the change.
func (m *Module) captureBefore(ctx context.Context, cluster, node, why string, out io.Writer) {
	if _, err := m.capture(ctx, cluster, node, why, out); err != nil && out != nil {
		fmt.Fprintln(out, "No configuration capture before the change: "+err.Error())
	}
}

func (m *Module) hostBackups(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	rows, err := m.DB.Query(ctx, `SELECT id::text,node,taken_at,reason,manifest,size,changed,git_sha,git_error,drill_at,drill_ok,drill_message
 FROM proxmox_host_backups WHERE integration_id::text=$1 ORDER BY taken_at DESC LIMIT 500`, cluster)
	if err != nil {
		platform.Error(w, 500, "Could not read the captures")
		return
	}
	out := HostBackups{Backups: []HostBackup{}, NotCovered: []string{}, Drift: []HostDrift{}}
	latest := map[string][]map[string]string{}
	for rows.Next() {
		var b HostBackup
		var raw []byte
		if rows.Scan(&b.ID, &b.Node, &b.TakenAt, &b.Reason, &raw, &b.Size, &b.Changed, &b.GitSHA, &b.GitError, &b.DrillAt, &b.DrillOK, &b.DrillMessage) != nil {
			continue
		}
		man := map[string]string{}
		_ = json.Unmarshal(raw, &man)
		b.Files = len(man)
		if len(latest[b.Node]) < 2 {
			latest[b.Node] = append(latest[b.Node], man)
		}
		out.Backups = append(out.Backups, b)
	}
	rows.Close()
	for node, l := range latest {
		if len(l) == 2 {
			d := diffManifest(l[1], l[0])
			d.Node = node
			if len(d.Added)+len(d.Removed)+len(d.Changed) > 0 {
				out.Drift = append(out.Drift, d)
			}
		}
	}
	slices.SortFunc(out.Drift, func(a, b HostDrift) int { return strings.Compare(a.Node, b.Node) })
	out.NotCovered = m.notCovered(ctx, cluster)
	platform.JSON(w, 200, out)
}

// notCovered names the nodes no agent can capture.
func (m *Module) notCovered(ctx context.Context, cluster string) []string {
	list := []string{}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return list
	}
	set, _ := m.provisionSettings(ctx)
	for _, n := range inv.Nodes {
		if m.nodeServer(set, cluster, n.Name) == "" || m.HostRun == nil {
			list = append(list, n.Name)
		}
	}
	return list
}

type captureJob struct {
	Integration string `json:"integration"`
	Node        string `json:"node"`
}

func (m *Module) captureNow(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	if slices.Contains(m.notCovered(ctx, cluster), node) {
		platform.Error(w, 409, "Set the Server whose agent runs on "+node+" under Provisioning settings to capture it")
		return
	}
	j, err := m.Jobs.Enqueue(ctx, platform.CurrentUser(r), "proxmox.host-backup", "proxmox-hostbackup:"+cluster+":"+node, "Capture the configuration of "+node,
		captureJob{Integration: cluster, Node: node})
	m.networkAudit(r, "proxmox.hostbackup.capture", cluster+"/"+node, err, nil)
	jobs.Accepted(w, j, err)
}

func (m *Module) runCapture(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var j captureJob
	if json.Unmarshal(raw, &j) != nil || !nodeName.MatchString(j.Node) {
		return errors.New("Invalid capture")
	}
	_, err := m.capture(ctx, j.Integration, j.Node, "by hand", out)
	return err
}

// openBackup reads a capture's archive.
func (m *Module) openBackup(ctx context.Context, cluster, id string) (node string, manifest map[string]string, files map[string][]byte, err error) {
	var sealed string
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT node,manifest,archive FROM proxmox_host_backups WHERE integration_id::text=$1 AND id::text=$2`, cluster, id).Scan(&node, &raw, &sealed) != nil {
		return "", nil, nil, errors.New("Capture not found")
	}
	_ = json.Unmarshal(raw, &manifest)
	// Sealed bound to its row: a capture copied into another row does not
	// open. An older capture sealed without it is sealed again, bound.
	plain, legacy, err := m.Vault.OpenFor("proxmox.hostbackup", id, sealed)
	if err != nil {
		return node, manifest, nil, errors.New("Could not decrypt the capture")
	}
	if legacy {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_host_backups SET archive=$3 WHERE integration_id::text=$1 AND id::text=$2 AND archive=$4`, cluster, id, m.Vault.SealFor("proxmox.hostbackup", id, plain), sealed)
	}
	archive, err := base64.StdEncoding.DecodeString(plain)
	if err != nil {
		return node, manifest, nil, errors.New("The capture is damaged")
	}
	files, err = readArchive(archive)
	if err != nil {
		return node, manifest, nil, errors.New("The capture is damaged: " + err.Error())
	}
	return node, manifest, files, nil
}

// revealHostBackup shows a capture's files, secrets included. It needs an
// administrator, a recent sign-in and a written reason, and is audited.
func (m *Module) revealHostBackup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Reason string `json:"reason"`
		File   string `json:"file"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(strings.TrimSpace(in.Reason)) < 10 || !plainLine(in.Reason, 500) {
		platform.Error(w, 400, "Write why you need it (10 characters or more)")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	_, manifest, files, err := m.openBackup(r.Context(), r.PathValue("id"), r.PathValue("backup"))
	m.networkAudit(r, "proxmox.hostbackup.reveal", r.PathValue("backup"), err, map[string]any{"reason": clean(in.Reason, 500), "file": clean(in.File, 300)})
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if in.File == "" {
		names := make([]string, 0, len(manifest))
		for k := range manifest {
			names = append(names, k)
		}
		sort.Strings(names)
		platform.JSON(w, 200, map[string]any{"files": names})
		return
	}
	b, ok := files[in.File]
	if !ok {
		platform.Error(w, 404, "No such file in the capture")
		return
	}
	platform.JSON(w, 200, map[string]any{"file": in.File, "content": string(b), "secret": secretFile(in.File)})
}

// drill checks a capture can be restored: every file is there with its
// recorded checksum, and the files a rebuild needs are present.
func (m *Module) drill(ctx context.Context, cluster, id string) (bool, string) {
	_, manifest, files, err := m.openBackup(ctx, cluster, id)
	ok, msg := err == nil, ""
	if err != nil {
		msg = err.Error()
	} else {
		bad := []string{}
		for name, sum := range manifest {
			b, found := files[name]
			h := sha256.Sum256(b)
			if !found || hex.EncodeToString(h[:]) != sum {
				bad = append(bad, name)
			}
		}
		missing := []string{}
		for _, need := range []string{"etc/pve/storage.cfg", "etc/network/interfaces", "etc/hostname"} {
			if _, found := files[need]; !found {
				missing = append(missing, need)
			}
		}
		sort.Strings(bad)
		switch {
		case len(bad) > 0:
			ok, msg = false, fmt.Sprintf("%d files do not match their checksum, such as %s", len(bad), bad[0])
		case len(missing) > 0:
			ok, msg = false, "Missing "+strings.Join(missing, ", ")
		default:
			msg = fmt.Sprintf("All %d files restored and match", len(manifest))
		}
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_host_backups SET drill_at=now(),drill_ok=$3,drill_message=$4 WHERE integration_id::text=$1 AND id::text=$2`, cluster, id, ok, clean(msg, 300))
	return ok, msg
}

func (m *Module) drillNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ok, msg := m.drill(r.Context(), r.PathValue("id"), r.PathValue("backup"))
	m.networkAudit(r, "proxmox.hostbackup.drill", r.PathValue("backup"), nil, map[string]any{"ok": ok})
	platform.JSON(w, 200, map[string]any{"ok": ok, "message": msg})
}

// hostBackupDue captures each covered node when its last capture is older
// than the schedule, and warns about nodes no capture covers.
func (m *Module) hostBackupDue(ctx context.Context, cluster, name string, s AdminSettings) {
	if s.HostBackupHours <= 0 {
		return
	}
	// Each node is due on its own: its newest capture is older than the
	// period. A node that failed is tried again after an hour.
	missing := m.notCovered(ctx, cluster)
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return
	}
	period := time.Duration(s.HostBackupHours) * time.Hour
	failed, ran := []string{}, false
	for _, n := range inv.Nodes {
		if n.Status != "online" || slices.Contains(missing, n.Name) {
			continue
		}
		var last *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT max(taken_at) FROM proxmox_host_backups WHERE integration_id::text=$1 AND node=$2`, cluster, n.Name).Scan(&last)
		if last != nil && m.now().Sub(*last) < period || !captureAttempts.due(cluster+"/"+n.Name, m.now()) {
			continue
		}
		ran = true
		nctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
		_, err := m.capture(nctx, cluster, n.Name, "scheduled", nil)
		cancel()
		if err != nil {
			captureAttempts.failed(cluster+"/"+n.Name, m.now())
			failed = append(failed, n.Name)
		} else {
			_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_admin_settings(integration_id,host_backup_at) VALUES($1,now()) ON CONFLICT (integration_id) DO UPDATE SET host_backup_at=now()`, cluster)
		}
	}
	if !ran && len(missing) == 0 {
		return
	}
	m.alert(ctx, "proxmox-hostbackup:"+cluster+":uncovered", cluster, name, "warning", "Host configuration of "+name+" is not covered",
		"No capture covers "+strings.Join(missing, ", ")+": set the Server whose agent runs on each node under Provisioning settings.", len(missing) > 0)
	m.alert(ctx, "proxmox-hostbackup:"+cluster+":failed", cluster, name, "warning", "Host configuration capture failed on "+name,
		"The scheduled capture failed on "+strings.Join(failed, ", ")+".", len(failed) > 0)
}

// drillDue runs a drill on the oldest undrilled latest capture of a node,
// in rotation, and alerts when no drill passed for too long.
func (m *Module) drillDue(ctx context.Context, cluster, name string, s AdminSettings) {
	if s.DrillDays > 0 {
		var at *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT drill_at FROM proxmox_admin_settings WHERE integration_id::text=$1`, cluster).Scan(&at)
		if at == nil || m.now().Sub(*at) >= time.Duration(s.DrillDays)*24*time.Hour {
			var id string
			// The node whose newest capture was drilled longest ago.
			if m.DB.QueryRow(ctx, `SELECT DISTINCT ON (node) id::text FROM proxmox_host_backups WHERE integration_id::text=$1 ORDER BY node,taken_at DESC`, cluster).Scan(&id) == nil {
				var pick string
				// Nodes take turns by when any of their captures was last
				// drilled: a node captured every day does not stay first.
				_ = m.DB.QueryRow(ctx, `SELECT id FROM (SELECT DISTINCT ON (node) id::text AS id,node FROM proxmox_host_backups WHERE integration_id::text=$1 ORDER BY node,taken_at DESC) l
 ORDER BY (SELECT max(drill_at) FROM proxmox_host_backups b WHERE b.integration_id::text=$1 AND b.node=l.node) NULLS FIRST,l.node LIMIT 1`, cluster).Scan(&pick)
				if pick != "" {
					ok, msg := m.drill(ctx, cluster, pick)
					m.alert(ctx, "proxmox-hostbackup:"+cluster+":drill", cluster, name, "warning", "Restore drill failed on "+name, msg, !ok)
				}
			}
			if err := m.guestDrill(ctx, cluster, s); err != nil {
				m.alert(ctx, "proxmox-hostbackup:"+cluster+":guestdrill", cluster, name, "warning", "Guest restore drill could not start on "+name, err.Error(), true)
			} else {
				m.alert(ctx, "proxmox-hostbackup:"+cluster+":guestdrill", cluster, name, "warning", "", "The guest restore drill started", false)
			}
			_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_admin_settings(integration_id,drill_at) VALUES($1,now()) ON CONFLICT (integration_id) DO UPDATE SET drill_at=now()`, cluster)
		}
	}
	if s.DrillAlertDays > 0 {
		var last *time.Time
		var any bool
		_ = m.DB.QueryRow(ctx, `SELECT max(drill_at) FILTER (WHERE drill_ok),count(*)>0 FROM proxmox_host_backups WHERE integration_id::text=$1`, cluster).Scan(&last, &any)
		stale := any && (last == nil || m.now().Sub(*last) > time.Duration(s.DrillAlertDays)*24*time.Hour)
		m.alert(ctx, "proxmox-hostbackup:"+cluster+":nodrill", cluster, name, "warning", "No restore drill passed on "+name,
			fmt.Sprintf("No host configuration restore drill passed in %d days.", s.DrillAlertDays), stale)
		// Guest drills: the newest one failed, or none passed in the period.
		if s.DrillDays > 0 && s.DrillStorage != "" {
			var lastOK *time.Time
			var lastStatus string
			_ = m.DB.QueryRow(ctx, `SELECT (SELECT max(finished_at) FROM proxmox_backups WHERE integration_id::text=$1 AND kind='verify' AND status='succeeded'),
 COALESCE((SELECT status FROM proxmox_backups WHERE integration_id::text=$1 AND kind='verify' AND status IN ('succeeded','failed') ORDER BY created_at DESC LIMIT 1),')`, cluster).Scan(&lastOK, &lastStatus)
			m.alert(ctx, "proxmox-hostbackup:"+cluster+":guestfail", cluster, name, "warning", "A guest restore drill failed on "+name,
				"The newest restore of a guest backup to a temporary guest failed; see Backups for its evidence.", lastStatus == "failed")
			m.alert(ctx, "proxmox-hostbackup:"+cluster+":guestnone", cluster, name, "warning", "No guest restore drill passed on "+name,
				fmt.Sprintf("No guest backup was restored and checked in %d days.", s.DrillAlertDays), lastOK == nil || m.now().Sub(*lastOK) > time.Duration(s.DrillAlertDays)*24*time.Hour)
		}
	}
}

// guestDrill restores one guest backup to a temporary guest on the drill
// storage, checks it and removes it, as Verify on the Backups tab does.
// Guests take turns: the one whose last drill is oldest goes next, with
// its newest backup. Nothing starts while a verification still runs.
func (m *Module) guestDrill(ctx context.Context, cluster string, s AdminSettings) error {
	if s.DrillStorage == "" {
		return nil
	}
	var busy bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_backups WHERE integration_id::text=$1 AND kind='verify' AND status IN ('queued','running'))`, cluster).Scan(&busy)
	if busy {
		return nil
	}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return err
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return err
	}
	newest := newestBackups(ctx, c, inv)
	// Never drilled first, then the oldest drill; ties go to the lowest ID.
	var chosen backupPick
	var chosenAt time.Time
	for _, vmid := range slices.Sorted(maps.Keys(newest)) {
		g := slices.IndexFunc(inv.Guests, func(g Guest) bool { return g.VMID == vmid })
		if g < 0 || inv.Guests[g].Template {
			continue
		}
		var at *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT max(created_at) FROM proxmox_backups WHERE integration_id::text=$1 AND kind='verify' AND vmid=$2`, cluster, vmid).Scan(&at)
		when := time.Time{}
		if at != nil {
			when = *at
		}
		if chosen.volid == "" || when.Before(chosenAt) {
			chosen, chosenAt = newest[vmid], when
		}
	}
	if chosen.volid == "" {
		return errors.New("No guest backup was found on the backup storages")
	}
	g := inv.Guests[slices.IndexFunc(inv.Guests, func(g Guest) bool { return g.VMID == chosen.vmid })]
	b := BackupRecord{ID: platform.ID(), Kind: "verify", Node: chosen.node, VMID: chosen.vmid, Type: g.Type, Storage: s.DrillStorage, VolID: chosen.volid,
		Status: "queued", RequestedBy: "Restore drill", CreatedAt: m.now()}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_backups(id,integration_id,kind,node,vmid,type,storage,volid,mode,target_vmid,status,requested_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,',0,$9,$10,$11)`, b.ID, cluster, b.Kind, b.Node, b.VMID, b.Type, b.Storage, b.VolID, b.Status, b.RequestedBy, b.CreatedAt); err != nil {
		return errors.New("Could not record the drill")
	}
	j, err := m.Jobs.Enqueue(platform.WithChangeChecked(ctx), platform.User{Username: "Restore drill", Role: "admin"}, "proxmox.verify",
		fmt.Sprintf("proxmox:%s:%d", cluster, b.VMID), fmt.Sprintf("Restore drill of %d", b.VMID), backupJob{Record: b.ID})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_backups SET status='failed',evidence=$2,finished_at=$3 WHERE id::text=$1`, b.ID, err.Error(), m.now())
		return err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_backups SET job_id=$2 WHERE id::text=$1`, b.ID, j.ID)
	return nil
}

// backupPick is a guest's newest backup: where it is and when it was
// taken; storageType is its storage's type (pbs for a Proxmox Backup
// Server datastore).
type backupPick struct {
	node, volid, storage, storageType string
	vmid                              int
	at                                int64
}

// newestBackups finds each guest's newest backup on the cluster's
// available backup storages, a shared storage read once.
func newestBackups(ctx context.Context, c *Client, inv Inventory) map[int]backupPick {
	newest := map[int]backupPick{}
	seen := map[string]bool{}
	for _, st := range inv.Storage {
		if !slices.Contains(strings.Split(st.Content, ","), "backup") || st.Status != "available" || st.Shared && seen[st.Name] {
			continue
		}
		seen[st.Name] = true
		var content []struct {
			VolID string `json:"volid"`
			CTime number `json:"ctime"`
			VMID  number `json:"vmid"`
		}
		if c.Get(ctx, "/nodes/"+url.PathEscape(st.Node)+"/storage/"+url.PathEscape(st.Name)+"/content?content=backup", &content) != nil {
			continue
		}
		for _, a := range content {
			p := backupPick{node: st.Node, volid: a.VolID, storage: st.Name, storageType: st.Type, vmid: int(a.VMID), at: int64(a.CTime)}
			if p.vmid > 0 && len(p.volid) <= 300 && (newest[p.vmid].volid == "" || p.at > newest[p.vmid].at) {
				newest[p.vmid] = p
			}
		}
	}
	return newest
}

// RunbookDraft is a rebuild runbook for a node, for POST /api/runbooks.
type RunbookDraft struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Steps       []RunbookStep `json:"steps"`
}

// RunbookStep matches the runbooks module's step.
type RunbookStep struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Title   string          `json:"title"`
	Section string          `json:"section"`
	Body    string          `json:"body"`
	Answers []RunbookAnswer `json:"answers,omitempty"`
	Minutes int             `json:"minutes"`
}

// RunbookAnswer is a check step's answer.
type RunbookAnswer struct {
	Label string `json:"label"`
	Pass  bool   `json:"pass"`
}

func (m *Module) rebuildRunbook(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	node, manifest, files, err := m.openBackup(r.Context(), r.PathValue("id"), r.PathValue("backup"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, rebuildDraft(node, r.PathValue("backup"), manifest, files))
}

// rebuildDraft links to the capture's files instead of copying them: a
// runbook is read by more people than the capture.
func rebuildDraft(node, backup string, manifest map[string]string, files map[string][]byte) RunbookDraft {
	has := func(f string) bool { _, ok := files[f]; return ok }
	fence := func(f string) string {
		sum := manifest[f]
		if len(sum) > 12 {
			sum = sum[:12]
		}
		return "Put back `/" + f + "` from capture " + backup + " (Proxmox, Administration, Host Configuration Backups, View File), and check its SHA-256 starts with `" + sum + "`."
	}
	steps := []RunbookStep{
		{Kind: "instruction", Section: "Prepare", Title: "Install Proxmox VE", Body: "Install the same Proxmox VE major version on the replacement hardware, with the host name `" + node + "`.", Minutes: 30},
	}
	if has("etc/network/interfaces") {
		steps = append(steps, RunbookStep{Kind: "instruction", Section: "Network", Title: "Restore the network", Body: fence("etc/network/interfaces") + "\n\nApply it with `ifreload -a`.", Minutes: 10})
	}
	for _, f := range []string{"etc/hosts", "etc/resolv.conf"} {
		if has(f) {
			steps = append(steps, RunbookStep{Kind: "instruction", Section: "Network", Title: "Restore /" + f, Body: fence(f), Minutes: 2})
		}
	}
	if has("etc/apt/sources.list") || len(prefixed(manifest, "etc/apt/sources.list.d/")) > 0 {
		steps = append(steps, RunbookStep{Kind: "instruction", Section: "Packages", Title: "Restore the package sources", Body: "Restore " + strings.Join(append(prefixed(manifest, "etc/apt/sources.list"), ""), " ") + "then run `apt update && apt full-upgrade`.", Minutes: 15})
	}
	if has("etc/pve/corosync.conf") {
		steps = append(steps, RunbookStep{Kind: "instruction", Section: "Cluster", Title: "Join the cluster again", Body: "Remove the old node from the cluster with `pvecm delnode " + node + "` on a healthy node, then join this one with `pvecm add <address of a healthy node>`. The cluster's configuration in /etc/pve then returns by itself.", Minutes: 15})
	} else {
		steps = append(steps, RunbookStep{Kind: "instruction", Section: "Cluster", Title: "Restore the storage configuration", Body: fence("etc/pve/storage.cfg"), Minutes: 10})
	}
	steps = append(steps, RunbookStep{Kind: "check", Section: "Verify", Title: "Check the node", Body: "Open the node in WeManageIt: it is online, its storage is active and its guests are listed.", Minutes: 5,
		Answers: []RunbookAnswer{{Label: "Yes", Pass: true}, {Label: "No", Pass: false}}})
	for i := range steps {
		steps[i].ID = fmt.Sprintf("s%d", i+1)
	}
	return RunbookDraft{Name: "Rebuild " + node, Description: "Rebuild the Proxmox node " + node + " from its configuration capture.", Steps: steps}
}

func prefixed(manifest map[string]string, prefix string) []string {
	out := []string{}
	for k := range manifest {
		if strings.HasPrefix(k, prefix) {
			out = append(out, "/"+k)
		}
	}
	sort.Strings(out)
	return out
}

// attemptLog paces retries of failed scheduled captures per node.
type attemptLog struct {
	mu sync.Mutex
	at map[string]time.Time
}

var captureAttempts = &attemptLog{at: map[string]time.Time{}}

func (a *attemptLog) due(key string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.at[key]
	return !ok || now.Sub(t) >= time.Hour
}

func (a *attemptLog) failed(key string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.at[key] = now
}
