package proxmox

// Guest management (Phase 3): reading and editing a guest's configuration,
// disks, cloning, converting to a template, deleting (typed name, recent
// sign-in, the Change Calendar, an optional second administrator, refused
// while protected) and creating a guest from scratch. Every change is a
// guest operation (operate.go): one at a time per guest, audited as
// proxmox.guest.<action>, its Proxmox task followed and kept.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

const guestSchema = `
CREATE TABLE IF NOT EXISTS proxmox_guest_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 delete_approver boolean NOT NULL DEFAULT false,
 keep_update_days integer NOT NULL DEFAULT 7,keep_manual_days integer NOT NULL DEFAULT 0,keep_other_days integer NOT NULL DEFAULT 0,
 keep_names text[] NOT NULL DEFAULT '{}',cleanup boolean NOT NULL DEFAULT false,cleanup_hour integer NOT NULL DEFAULT 3,
 old_alert boolean NOT NULL DEFAULT false,old_days integer NOT NULL DEFAULT 30,chain_alert integer NOT NULL DEFAULT 0,
 console_fallback boolean NOT NULL DEFAULT true,version integer NOT NULL DEFAULT 1);
ALTER TABLE proxmox_guest_settings ADD COLUMN IF NOT EXISTS orphan_alert boolean NOT NULL DEFAULT false;
INSERT INTO proxmox_guest_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS proxmox_snapshot_reviews(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 vmid integer NOT NULL,name text NOT NULL,reviewed_by text NOT NULL,reviewed_at timestamptz NOT NULL,UNIQUE(integration_id,vmid,name));
CREATE TABLE IF NOT EXISTS proxmox_snapshot_runs(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 trigger text NOT NULL,removed integer NOT NULL DEFAULT 0,kept integer NOT NULL DEFAULT 0,failed integer NOT NULL DEFAULT 0,
 evidence text NOT NULL DEFAULT '',requested_by text NOT NULL DEFAULT '',at timestamptz NOT NULL);
ALTER TABLE proxmox_operations ADD COLUMN IF NOT EXISTS decided_by text NOT NULL DEFAULT '';
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS snapshots_at timestamptz;`

// GuestSettings are the guest-management settings: a second administrator
// for deletions, snapshot retention and its alerts, and whether a console
// may fall back to the host agent.
type GuestSettings struct {
	DeleteApprover bool `json:"deleteApprover"`
	// Days to keep snapshots WeManageIt takes before updates, ones people
	// take, and ones other tools take; 0 keeps them.
	KeepUpdateDays int `json:"keepUpdateDays"`
	KeepManualDays int `json:"keepManualDays"`
	KeepOtherDays  int `json:"keepOtherDays"`
	// KeepNames are snapshot names (* matches any text) never removed.
	KeepNames       []string `json:"keepNames"`
	Cleanup         bool     `json:"cleanup"`
	CleanupHour     int      `json:"cleanupHour"`
	OldAlert        bool     `json:"oldAlert"`
	OldDays         int      `json:"oldDays"`
	ChainAlert      int      `json:"chainAlert"`
	ConsoleFallback bool     `json:"consoleFallback"`
	// OrphanAlert raises an alert while the orphan scan finds records.
	OrphanAlert bool `json:"orphanAlert"`
	Version     int  `json:"version"`
}

func (m *Module) guestSettings(ctx context.Context) (GuestSettings, error) {
	var s GuestSettings
	err := m.DB.QueryRow(ctx, `SELECT delete_approver,keep_update_days,keep_manual_days,keep_other_days,keep_names,cleanup,cleanup_hour,old_alert,old_days,chain_alert,console_fallback,orphan_alert,version
 FROM proxmox_guest_settings`).Scan(&s.DeleteApprover, &s.KeepUpdateDays, &s.KeepManualDays, &s.KeepOtherDays, &s.KeepNames, &s.Cleanup, &s.CleanupHour,
		&s.OldAlert, &s.OldDays, &s.ChainAlert, &s.ConsoleFallback, &s.OrphanAlert, &s.Version)
	if s.KeepNames == nil {
		s.KeepNames = []string{}
	}
	return s, err
}

var keepNamePattern = regexp.MustCompile(`^[A-Za-z0-9_*-]{1,40}$`)

func (m *Module) getGuestSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.guestSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putGuestSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in GuestSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.KeepNames = slices.DeleteFunc(in.KeepNames, func(s string) bool { return strings.TrimSpace(s) == "" })
	if in.KeepNames == nil {
		in.KeepNames = []string{}
	}
	for i := range in.KeepNames {
		in.KeepNames[i] = strings.TrimSpace(in.KeepNames[i])
		if !keepNamePattern.MatchString(in.KeepNames[i]) {
			platform.Error(w, 400, "Name snapshots to keep with letters, digits, - or _, and * for any text")
			return
		}
	}
	switch {
	case in.KeepUpdateDays < 0 || in.KeepManualDays < 0 || in.KeepOtherDays < 0 || in.KeepUpdateDays > 3650 || in.KeepManualDays > 3650 || in.KeepOtherDays > 3650:
		platform.Error(w, 400, "Keep snapshots 0 (always) to 3650 days")
		return
	case len(in.KeepNames) > 50:
		platform.Error(w, 400, "Name at most 50 snapshots to keep")
		return
	case in.CleanupHour < 0 || in.CleanupHour > 23:
		platform.Error(w, 400, "Run the clean-up at an hour from 0 to 23")
		return
	case in.OldDays < 1 || in.OldDays > 3650 || in.ChainAlert < 0 || in.ChainAlert > 100:
		platform.Error(w, 400, "Alert on snapshots 1–3650 days old and chains of 0 (off) to 100")
		return
	}
	// Turning off the second administrator for deletions weakens a
	// safeguard, so it needs a recent sign-in.
	if old, err := m.guestSettings(r.Context()); err == nil && old.DeleteApprover && !in.DeleteApprover && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE proxmox_guest_settings SET delete_approver=$1,keep_update_days=$2,keep_manual_days=$3,keep_other_days=$4,keep_names=$5,
 cleanup=$6,cleanup_hour=$7,old_alert=$8,old_days=$9,chain_alert=$10,console_fallback=$11,orphan_alert=$13,version=version+1 WHERE version=$12`,
		in.DeleteApprover, in.KeepUpdateDays, in.KeepManualDays, in.KeepOtherDays, in.KeepNames, in.Cleanup, in.CleanupHour, in.OldAlert, in.OldDays, in.ChainAlert,
		in.ConsoleFallback, in.Version, in.OrphanAlert)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the settings; reload and try again")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "proxmox.guest.settings", "guest-settings", "success",
		map[string]any{"deleteApprover": in.DeleteApprover, "cleanup": in.Cleanup, "consoleFallback": in.ConsoleFallback, "orphanAlert": in.OrphanAlert}))
	platform.JSON(w, 200, map[string]int{"version": in.Version + 1})
}

func (m *Module) registerGuests(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox-guests/settings", m.getGuestSettings)
	mux.HandleFunc("PUT /api/proxmox-guests/settings", m.putGuestSettings)
	mux.HandleFunc("POST /api/proxmox/{id}/guests", m.createGuest)
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}/config", m.guestConfig)
	mux.HandleFunc("PUT /api/proxmox/{id}/guests/{vmid}/config", m.editGuestConfig)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/disks/resize", m.resizeDisk)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/disks/move", m.moveDisk)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/clone", m.cloneGuest)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/convert", m.convertGuest)
	mux.HandleFunc("DELETE /api/proxmox/{id}/guests/{vmid}", m.deleteGuest)
	mux.HandleFunc("POST /api/proxmox/{id}/operations/{operation}/decision", m.decideOperation)
	mux.HandleFunc("GET /api/proxmox/{id}/tasks", m.tasks)
	mux.HandleFunc("GET /api/proxmox/{id}/tasks/log", m.taskLogRoute)
	mux.HandleFunc("GET /api/proxmox/{id}/snapshots", m.clusterSnapshots)
	mux.HandleFunc("POST /api/proxmox/{id}/snapshots/cleanup", m.cleanupSnapshots)
	mux.HandleFunc("POST /api/proxmox/{id}/snapshots/review", m.reviewSnapshot)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/console", m.openConsole)
	if m.Jobs != nil {
		m.Jobs.Handle("proxmox.snapshot-cleanup", m.runSnapshotCleanup)
	}
}

// Put changes something through an API path with form values.
func (c *Client) Put(ctx context.Context, p string, form url.Values, out any) error {
	return c.do(ctx, "PUT", p, form, out)
}

// ConfigEntry is one key of a guest's configuration: its value, the value
// waiting for a restart (Pending) or that it is removed at the restart.
type ConfigEntry struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Pending  string `json:"pending,omitempty"`
	Delete   bool   `json:"delete,omitempty"`
	Editable bool   `json:"editable"`
	Secret   bool   `json:"secret,omitempty"`
}

// GuestConfig is a guest's configuration. Digest guards against editing
// over someone else's change.
type GuestConfig struct {
	Digest    string        `json:"digest"`
	Entries   []ConfigEntry `json:"entries"`
	Protected bool          `json:"protected"`
	Pending   []string      `json:"pending"`
	Disks     []GuestDisk   `json:"disks"`
}

// GuestDisk is a disk or mount point: its key, volume, storage and size.
type GuestDisk struct {
	Key     string `json:"key"`
	Volume  string `json:"volume"`
	Storage string `json:"storage"`
	Size    string `json:"size"`
	Media   string `json:"media,omitempty"`
	Unused  bool   `json:"unused,omitempty"`
}

// ConfigInput changes keys (Set) and removes keys (Delete). Confirm is the
// guest's name, needed when a removal destroys a disk.
type ConfigInput struct {
	Digest  string            `json:"digest"`
	Set     map[string]string `json:"set"`
	Delete  []string          `json:"delete"`
	Confirm string            `json:"confirm"`
}

// secretKeys are written but never read back.
var secretKeys = map[string]bool{"cipassword": true}

var (
	qemuKeys = regexp.MustCompile(`^(cores|sockets|vcpus|cpu|cpulimit|cpuunits|memory|balloon|shares|numa|onboot|startup|tags|description|agent|boot|name|protection|` +
		`ciuser|cipassword|citype|ciupgrade|ipconfig\d|nameserver|searchdomain|sshkeys|ide2|net\d|serial0|ostype|hotplug|tablet|vga|(scsi|virtio|sata|ide)\d+|unused\d+)$`)
	lxcKeys = regexp.MustCompile(`^(cores|cpulimit|cpuunits|memory|swap|onboot|startup|tags|description|hostname|protection|nameserver|searchdomain|features|net\d|mp\d+|unused\d+)$`)
	// A new disk: storage:size in GiB, then options.
	newDisk     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,62}:\d{1,5}(,[A-Za-z0-9_=./:-]+)*$`)
	diskOptions = regexp.MustCompile(`^(,[A-Za-z0-9_=./:-]+)*$`)
	featureList = regexp.MustCompile(`^((nesting|keyctl|fuse|mknod|force_rw_sys)=[01])(,(nesting|keyctl|fuse|mknod|force_rw_sys)=[01])*$`)
	startupSpec = regexp.MustCompile(`^(order=\d{1,4})?(,?up=\d{1,4})?(,?down=\d{1,4})?$`)
	cdromSpec   = regexp.MustCompile(`^(none|cdrom|[A-Za-z][A-Za-z0-9_.-]{0,62}:iso/[A-Za-z0-9_.+-]+\.iso),media=cdrom$`)
	netSpec     = regexp.MustCompile(`^[A-Za-z0-9_=.,:/-]{1,300}$`)
	pveUPID     = regexp.MustCompile(`^UPID:[A-Za-z0-9._-]+:[0-9A-Fa-f]{8}:[0-9A-Fa-f]{8,9}:[0-9A-Fa-f]{8}:[A-Za-z0-9_.-]+:[^:\s]*:[^:\s]+:$`)
)

func editable(kind, key string) bool {
	if kind == "lxc" {
		return lxcKeys.MatchString(key) || key == "rootfs"
	}
	return qemuKeys.MatchString(key)
}

func isDiskKey(key string) bool { return diskKey.MatchString(key) && key != "ide2" }

// readConfig reads a guest's configuration with what waits for a restart.
func (c *Client) readConfig(ctx context.Context, g Guest) (GuestConfig, error) {
	out := GuestConfig{Entries: []ConfigEntry{}, Pending: []string{}, Disks: []GuestDisk{}}
	var cfg map[string]any
	if err := c.Get(ctx, guestPath(g)+"/config", &cfg); err != nil {
		return out, err
	}
	out.Digest = fmt.Sprint(cfg["digest"])
	var pending []struct {
		Key     string `json:"key"`
		Value   any    `json:"value"`
		Pending any    `json:"pending"`
		Delete  number `json:"delete"`
	}
	values := map[string]ConfigEntry{}
	if c.Get(ctx, guestPath(g)+"/pending", &pending) == nil {
		for _, p := range pending {
			e := ConfigEntry{Key: p.Key, Delete: p.Delete > 0}
			if p.Value != nil {
				e.Value = fmt.Sprint(p.Value)
			}
			if p.Pending != nil {
				e.Pending = fmt.Sprint(p.Pending)
			}
			values[p.Key] = e
		}
	} else {
		for k, v := range cfg {
			values[k] = ConfigEntry{Key: k, Value: fmt.Sprint(v)}
		}
	}
	delete(values, "digest")
	for k, e := range values {
		if !configKey.MatchString(k) {
			continue
		}
		e.Editable = editable(g.Type, k)
		if secretKeys[k] {
			e.Secret = true
			if e.Value != "" {
				e.Value = "set"
			}
			if e.Pending != "" {
				e.Pending = "set"
			}
		}
		if k == "sshkeys" {
			e.Value, _ = url.PathUnescape(e.Value)
			e.Pending, _ = url.PathUnescape(e.Pending)
		}
		e.Value, e.Pending = clean(e.Value, 8192), clean(e.Pending, 8192)
		if e.Pending != "" || e.Delete {
			out.Pending = append(out.Pending, k)
		}
		if k == "protection" && e.Value == "1" {
			out.Protected = true
		}
		if isDiskKey(k) {
			out.Disks = append(out.Disks, parseDisk(k, e.Value))
		}
		out.Entries = append(out.Entries, e)
	}
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Key < out.Entries[j].Key })
	sort.Slice(out.Disks, func(i, j int) bool { return out.Disks[i].Key < out.Disks[j].Key })
	sort.Strings(out.Pending)
	return out, nil
}

// configKey keeps names Proxmox could plausibly send; anything else in a
// hostile answer is dropped.
var configKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// clean drops control characters (but newlines) and caps a value.
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' || r == 127 {
			return -1
		}
		return r
	}, s)
	if len(s) > max {
		s = s[:max]
	}
	return s
}

func parseDisk(key, value string) GuestDisk {
	d := GuestDisk{Key: key, Unused: strings.HasPrefix(key, "unused")}
	parts := strings.Split(value, ",")
	d.Volume = parts[0]
	d.Storage, _, _ = strings.Cut(d.Volume, ":")
	for _, p := range parts[1:] {
		k, v, _ := strings.Cut(p, "=")
		switch k {
		case "size":
			d.Size = v
		case "media":
			d.Media = v
		}
	}
	return d
}

func (m *Module) guestConfig(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	cfg, err := c.readConfig(r.Context(), g)
	if err != nil {
		platform.Error(w, 502, "Could not read the configuration: "+err.Error())
		return
	}
	platform.JSON(w, 200, cfg)
}

// checkValue checks one key's new value.
func checkValue(g Guest, key, value string, current map[string]string) error {
	if strings.ContainsAny(value, "\r\x00") || (key != "description" && strings.Contains(value, "\n")) {
		return fmt.Errorf("%s: use one line without control characters", key)
	}
	max := 1000
	if key == "description" || key == "sshkeys" {
		max = 8192
	}
	if len(value) > max {
		return fmt.Errorf("%s: keep it under %d characters", key, max)
	}
	number := func(lo, hi int) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < lo || n > hi {
			return fmt.Errorf("%s: give a number from %d to %d", key, lo, hi)
		}
		return nil
	}
	flag := func() error {
		if value != "0" && value != "1" {
			return fmt.Errorf("%s: give 0 or 1", key)
		}
		return nil
	}
	switch {
	case key == "cores" || key == "sockets" || key == "vcpus":
		return number(1, 512)
	case key == "memory":
		return number(16, 4*1024*1024)
	case key == "balloon" || key == "swap":
		return number(0, 4*1024*1024)
	case key == "cpuunits" || key == "shares":
		return number(0, 262144)
	case key == "onboot" || key == "protection" || key == "numa" || key == "tablet" || key == "ciupgrade":
		return flag()
	case key == "agent":
		if !regexp.MustCompile(`^(0|1|enabled=[01](,fstrim_cloned_disks=[01])?(,type=(virtio|isa))?)$`).MatchString(value) {
			return errors.New("agent: give 0, 1 or enabled=1 with options")
		}
	case key == "startup":
		if value == "" || !startupSpec.MatchString(value) {
			return errors.New("startup: give order=N, up=N and down=N, separated by commas")
		}
	case key == "tags":
		for _, t := range strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
			if !tagPattern.MatchString(t) {
				return fmt.Errorf("tags: %q is not a valid tag", t)
			}
		}
	case key == "name" || key == "hostname":
		if !hostnamePattern.MatchString(value) {
			return fmt.Errorf("%s: use lowercase letters, digits and -", key)
		}
	case key == "ide2":
		if !cdromSpec.MatchString(value) {
			return errors.New("ide2: give none,media=cdrom or storage:iso/file.iso,media=cdrom")
		}
	case key == "serial0":
		if value != "socket" {
			return errors.New("serial0: only socket is supported")
		}
	case key == "features":
		if !featureList.MatchString(value) {
			return errors.New("features: give nesting, keyctl, fuse, mknod or force_rw_sys as =0 or =1")
		}
	case key == "sshkeys":
		for _, k := range strings.Split(strings.TrimSpace(value), "\n") {
			if k = strings.TrimSpace(k); k != "" && !sshKeyPattern.MatchString(k) {
				return errors.New("sshkeys: give one public key per line")
			}
		}
	case strings.HasPrefix(key, "net") || strings.HasPrefix(key, "ipconfig"):
		if !netSpec.MatchString(value) {
			return fmt.Errorf("%s: use letters, digits and = , . : / - only", key)
		}
	case isDiskKey(key) || key == "rootfs":
		old, exists := current[key]
		if !exists {
			if strings.HasPrefix(key, "unused") || key == "rootfs" {
				return fmt.Errorf("%s: cannot be added", key)
			}
			if !newDisk.MatchString(value) {
				return fmt.Errorf("%s: give storage:size in GiB, such as local-lvm:32", key)
			}
			if strings.HasPrefix(key, "mp") && !strings.Contains(value, ",mp=/") {
				return fmt.Errorf("%s: give a mount path with ,mp=/path", key)
			}
			return nil
		}
		// An existing disk keeps its volume; only its options change.
		volume, _, _ := strings.Cut(old, ",")
		rest, ok := strings.CutPrefix(value, volume)
		if !ok || !diskOptions.MatchString(rest) || strings.Contains(rest, "size=") && rest != "" && !strings.Contains(old, "size=") {
			return fmt.Errorf("%s: keep the volume %s and change only its options; resize and move disks with their own actions", key, volume)
		}
	case key == "description" || key == "cipassword" || key == "ciuser" || key == "nameserver" || key == "searchdomain" || key == "cpu" || key == "ostype" ||
		key == "boot" || key == "hotplug" || key == "vga" || key == "citype" || key == "cpulimit":
		return nil
	}
	return nil
}

func (m *Module) editGuestConfig(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConfigInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	if len(in.Set) == 0 && len(in.Delete) == 0 {
		platform.Error(w, 400, "Change or remove at least one setting")
		return
	}
	if len(in.Set)+len(in.Delete) > 60 {
		platform.Error(w, 400, "Change at most 60 settings at once")
		return
	}
	ctx := r.Context()
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	cfg, err := c.readConfig(ctx, g)
	if err != nil {
		platform.Error(w, 502, "Could not read the configuration: "+err.Error())
		return
	}
	if in.Digest != cfg.Digest {
		platform.Error(w, 409, "The configuration changed in Proxmox since you opened it; reload and try again")
		return
	}
	current := map[string]string{}
	for _, e := range cfg.Entries {
		current[e.Key] = e.Value
	}
	destroys := false
	for k, v := range in.Set {
		if !editable(g.Type, k) {
			platform.Error(w, 400, k+" cannot be changed here")
			return
		}
		if secretKeys[k] && v == "set" {
			delete(in.Set, k)
			continue
		}
		if err := checkValue(g, k, v, current); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	for _, k := range in.Delete {
		if !editable(g.Type, k) || k == "rootfs" {
			platform.Error(w, 400, k+" cannot be removed here")
			return
		}
		if _, ok := in.Set[k]; ok {
			platform.Error(w, 400, k+" is both changed and removed")
			return
		}
		if strings.HasPrefix(k, "unused") || strings.HasPrefix(k, "mp") {
			destroys = true
		}
	}
	if cfg.Protected && destroys {
		platform.Error(w, 409, guestName(g)+" is protected; turn Protection off first")
		return
	}
	if destroys {
		// Removing an unused disk or a mount point deletes its data.
		if !confirmed(w, g, in.Confirm) {
			return
		}
		if m.Recent != nil && !m.Recent(w, r) {
			return
		}
		if m.ChangeGate != nil {
			if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.guest.config", "Remove disks of "+guestName(g)); err != nil {
				platform.Error(w, 409, err.Error())
				return
			}
		}
	}
	// Secrets are sealed before the operation is stored.
	set := map[string]string{}
	sealed := map[string]string{}
	for k, v := range in.Set {
		if secretKeys[k] {
			sealed[k] = m.Vault.Seal(v)
			continue
		}
		set[k] = v
	}
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range in.Set {
			if !yield(k) {
				return
			}
		}
	})
	sort.Strings(in.Delete)
	options := map[string]any{"set": set, "sealed": sealed, "delete": in.Delete, "digest": in.Digest}
	m.queueOperation(w, r, g, "config", strings.Join(append(keys, in.Delete...), ","), options, fmt.Sprintf("Change the configuration of %s (%d)", guestName(g), g.VMID))
}

// DiskInput resizes a disk (Size: +N or N, in GiB) or moves it to Storage.
type DiskInput struct {
	Disk    string `json:"disk"`
	Size    string `json:"size"`
	Storage string `json:"storage"`
}

var sizeSpec = regexp.MustCompile(`^\+?\d{1,5}G$`)

func (m *Module) diskFor(w http.ResponseWriter, r *http.Request, in *DiskInput) (Guest, bool) {
	g, ok := m.guestFor(w, r)
	if !ok {
		return g, false
	}
	if !isDiskKey(in.Disk) && in.Disk != "rootfs" || strings.HasPrefix(in.Disk, "unused") {
		platform.Error(w, 400, "Choose one of the guest's disks")
		return g, false
	}
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return g, false
	}
	cfg, err := c.readConfig(r.Context(), g)
	if err != nil {
		platform.Error(w, 502, "Could not read the configuration: "+err.Error())
		return g, false
	}
	if !slices.ContainsFunc(cfg.Entries, func(e ConfigEntry) bool { return e.Key == in.Disk }) {
		platform.Error(w, 404, guestName(g)+" has no disk "+in.Disk)
		return g, false
	}
	return g, true
}

func (m *Module) resizeDisk(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DiskInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Size = strings.ToUpper(strings.TrimSpace(in.Size))
	if n := strings.TrimSuffix(in.Size, "G"); n == in.Size || n == "" {
		in.Size += "G"
	}
	if !sizeSpec.MatchString(in.Size) {
		platform.Error(w, 400, "Give the new size in GiB, or +N to grow by N GiB; disks only grow")
		return
	}
	g, ok := m.diskFor(w, r, &in)
	if !ok {
		return
	}
	m.queueOperation(w, r, g, "resize", in.Disk, map[string]any{"size": in.Size}, fmt.Sprintf("Resize %s of %s (%d) to %s", in.Disk, guestName(g), g.VMID, in.Size))
}

func (m *Module) moveDisk(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DiskInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !storageName.MatchString(in.Storage) {
		platform.Error(w, 400, "Choose a storage")
		return
	}
	g, ok := m.diskFor(w, r, &in)
	if !ok {
		return
	}
	m.queueOperation(w, r, g, "move-disk", in.Disk, map[string]any{"storage": in.Storage}, fmt.Sprintf("Move %s of %s (%d) to %s", in.Disk, guestName(g), g.VMID, in.Storage))
}

// CloneInput clones a guest or template. VMID 0 takes the next free ID.
type CloneInput struct {
	Name    string `json:"name"`
	VMID    int    `json:"vmid"`
	Target  string `json:"target"`
	Full    bool   `json:"full"`
	Storage string `json:"storage"`
}

func (m *Module) freeID(ctx context.Context, c *Client, inv Inventory, want int) (int, error) {
	if want != 0 {
		if want < 100 || want > 999999999 {
			return 0, errors.New("Guest IDs run from 100 to 999999999")
		}
		if slices.ContainsFunc(inv.Guests, func(g Guest) bool { return g.VMID == want }) {
			return 0, fmt.Errorf("Guest ID %d is taken", want)
		}
		return want, nil
	}
	var next any
	if err := c.Get(ctx, "/cluster/nextid", &next); err != nil {
		return 0, errors.New("Could not get a free guest ID: " + err.Error())
	}
	id, _ := strconv.Atoi(strings.Trim(fmt.Sprint(next), `"`))
	if id < 100 {
		return 0, errors.New("Proxmox gave no free guest ID")
	}
	return id, nil
}

func (m *Module) onlineNode(inv Inventory, name string) error {
	i := slices.IndexFunc(inv.Nodes, func(n Node) bool { return n.Name == name })
	switch {
	case i < 0:
		return errors.New("Choose a node of the cluster")
	case inv.Nodes[i].Status != "online":
		return errors.New(name + " is not online")
	}
	return nil
}

func (m *Module) cloneGuest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CloneInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	in.Name = strings.TrimSpace(in.Name)
	in.Target = firstNonEmpty(strings.TrimSpace(in.Target), g.Node)
	switch {
	case !hostnamePattern.MatchString(in.Name):
		platform.Error(w, 400, "Name the clone with lowercase letters, digits and -")
		return
	case in.Storage != "" && !storageName.MatchString(in.Storage):
		platform.Error(w, 400, "Choose a storage")
		return
	case in.Storage != "" && !in.Full:
		platform.Error(w, 400, "A linked clone stays on the template's storage; choose a full clone to pick one")
		return
	case !g.Template && !in.Full:
		platform.Error(w, 400, "Only templates make linked clones; choose a full clone")
		return
	}
	inv, _ := m.Inventory(ctx, r.PathValue("id"))
	if err := m.onlineNode(inv, in.Target); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	newID, err := m.freeID(ctx, c, inv, in.VMID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.guest.clone", "Clone "+guestName(g)+" as "+in.Name); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	m.queueOperation(w, r, g, "clone", strconv.Itoa(newID), map[string]any{"name": in.Name, "node": in.Target, "full": in.Full, "storage": in.Storage},
		fmt.Sprintf("Clone %s (%d) as %s (%d)", guestName(g), g.VMID, in.Name, newID))
}

// ConvertInput turns a stopped guest into a template; Confirm is its name.
type ConvertInput struct {
	Confirm string `json:"confirm"`
}

func (m *Module) convertGuest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConvertInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	if g.Template {
		platform.Error(w, 400, guestName(g)+" is already a template. Proxmox cannot turn a template back into a guest; clone it instead")
		return
	}
	if !confirmed(w, g, in.Confirm) {
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx := r.Context()
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if s, err := c.liveStatus(ctx, g); err != nil || s.Status != "stopped" {
		platform.Error(w, 409, "Shut "+guestName(g)+" down before making it a template")
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.guest.template", "Make "+guestName(g)+" a template"); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	m.queueOperation(w, r, g, "template", "", nil, fmt.Sprintf("Make %s (%d) a template", guestName(g), g.VMID))
}

// DeleteInput deletes a guest; Confirm is its name. Purge also removes it
// from backup jobs, replication and HA.
type DeleteInput struct {
	Confirm string `json:"confirm"`
	Purge   bool   `json:"purge"`
}

func (m *Module) deleteGuest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DeleteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	m.deleteWith(w, r, g, in, nil)
}

// deleteWith deletes a guest after every check: its typed name, a recent
// sign-in, not protected, stopped, the Change Calendar, and a second
// administrator when the settings ask for one. extra goes with the
// operation (a decommission's chosen items).
func (m *Module) deleteWith(w http.ResponseWriter, r *http.Request, g Guest, in DeleteInput, extra map[string]any) {
	if !confirmed(w, g, in.Confirm) {
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx := r.Context()
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	cfg, err := c.readConfig(ctx, g)
	if err != nil {
		platform.Error(w, 502, "Could not read the configuration: "+err.Error())
		return
	}
	if cfg.Protected {
		platform.Error(w, 409, guestName(g)+" is protected; turn Protection off first")
		return
	}
	if s, err := c.liveStatus(ctx, g); err != nil || s.Status != "stopped" {
		platform.Error(w, 409, "Shut "+guestName(g)+" down before deleting it")
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.guest.delete", "Delete "+guestName(g)); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	settings, err := m.guestSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	label := fmt.Sprintf("Delete %s (%d)", guestName(g), g.VMID)
	options := map[string]any{"purge": in.Purge}
	for k, v := range extra {
		options[k] = v
	}
	if !settings.DeleteApprover {
		m.queueOperation(w, r, g, "destroy", "", options, label)
		return
	}
	// A second administrator decides; the operation waits until then.
	u := platform.CurrentUser(r)
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,options,status,requested_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,'destroy','',$7,'approval',$8,$9)`, id, r.PathValue("id"), g.Node, g.VMID, g.Type, g.Name, options, u.Username, m.now()); err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.guest.destroy", fmt.Sprintf("%s/%d", r.PathValue("id"), g.VMID), "success",
		map[string]any{"operation": id, "waiting": "second administrator"}))
	_ = live.Publish(ctx, m.DB, "/proxmox/"+r.PathValue("id")+"/operations")
	platform.JSON(w, 202, Waiting{Operation: id, Status: "approval"})
}

// OperationDecision approves or rejects an operation waiting for a second
// administrator.
type OperationDecision struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

func (m *Module) decideOperation(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in OperationDecision
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var o Operation
	var cluster string
	err := m.DB.QueryRow(ctx, `SELECT id::text,integration_id::text,node,vmid,type,guest,action,status,requested_by FROM proxmox_operations WHERE id::text=$1 AND integration_id::text=$2`,
		r.PathValue("operation"), r.PathValue("id")).Scan(&o.ID, &cluster, &o.Node, &o.VMID, &o.Type, &o.Guest, &o.Action, &o.Status, &o.RequestedBy)
	switch {
	case err != nil:
		platform.Error(w, 404, "Operation not found")
		return
	case o.Status != "approval":
		platform.Error(w, 409, "The operation is not waiting for a decision")
		return
	case o.RequestedBy == u.Username:
		platform.Error(w, 403, "Another administrator decides on your request")
		return
	}
	if in.Approve && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	g := Guest{VMID: o.VMID, Node: o.Node, Type: o.Type, Name: o.Guest}
	resource := fmt.Sprintf("%s/%d", cluster, o.VMID)
	if o.Action == "node-reboot" {
		resource = cluster + "/" + o.Node
	}
	if !in.Approve {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_operations SET status='rejected',decided_by=$2,evidence=$3,finished_at=$4 WHERE id::text=$1 AND status='approval'`,
			o.ID, u.Username, clean("Rejected by "+u.Username+". "+strings.TrimSpace(in.Note), 1000), m.now())
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.guest.reject", resource, "success", map[string]any{"operation": o.ID}))
		_ = live.Publish(ctx, m.DB, "/proxmox/"+cluster+"/operations")
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not record the decision")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE proxmox_operations SET status='queued',decided_by=$2 WHERE id::text=$1 AND status='approval'`, o.ID, u.Username)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The operation is not waiting for a decision")
		return
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, "proxmox.operation", operationKey(cluster, o), operationLabel(o, g), operationJob{Operation: o.ID})
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE proxmox_operations SET job_id=$2 WHERE id=$1`, o.ID, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.guest.approve", resource, map[bool]string{true: "success", false: "failed"}[err == nil],
		map[string]any{"operation": o.ID, "requestedBy": o.RequestedBy}))
	jobs.Accepted(w, j, err)
}

// CreateGuestInput creates a virtual machine or container from scratch.
type CreateGuestInput struct {
	Kind     string `json:"kind"`
	Node     string `json:"node"`
	VMID     int    `json:"vmid"`
	Name     string `json:"name"`
	Cores    int    `json:"cores"`
	Memory   int    `json:"memory"`
	Disk     int    `json:"disk"`
	Storage  string `json:"storage"`
	Bridge   string `json:"bridge"`
	VLAN     int    `json:"vlan"`
	ISO      string `json:"iso"`
	OSType   string `json:"osType"`
	Template string `json:"template"`
	SSHKeys  string `json:"sshKeys"`
	Start    bool   `json:"start"`
	Confirm  string `json:"confirm"`
}

var (
	isoPath    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,62}:iso/[A-Za-z0-9_.+-]+\.iso$`)
	bridgeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,15}$`)
	osTypes    = []string{"l26", "win11", "win10", "win2022", "win2019", "other"}
)

func (m *Module) createGuest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CreateGuestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.SSHKeys = strings.TrimSpace(in.Name), strings.TrimSpace(in.SSHKeys)
	in.OSType = firstNonEmpty(in.OSType, "l26")
	switch {
	case in.Kind != "qemu" && in.Kind != "lxc":
		platform.Error(w, 400, "Choose a virtual machine or a container")
		return
	case !hostnamePattern.MatchString(in.Name):
		platform.Error(w, 400, "Name the guest with lowercase letters, digits and -")
		return
	case in.Cores < 1 || in.Cores > 512 || in.Memory < 64 || in.Memory > 4*1024*1024 || in.Disk < 1 || in.Disk > 65536:
		platform.Error(w, 400, "Give 1–512 cores, at least 64 MiB of memory and a disk of 1–65536 GiB")
		return
	case !storageName.MatchString(in.Storage) || !bridgeName.MatchString(in.Bridge) || in.VLAN < 0 || in.VLAN > 4094:
		platform.Error(w, 400, "Choose a storage, a bridge and a VLAN tag from 0 (none) to 4094")
		return
	case in.Kind == "qemu" && in.ISO != "" && !isoPath.MatchString(in.ISO):
		platform.Error(w, 400, "Choose an ISO image as storage:iso/file.iso")
		return
	case in.Kind == "qemu" && !slices.Contains(osTypes, in.OSType):
		platform.Error(w, 400, "Choose an operating system type")
		return
	case in.Kind == "lxc" && !osTemplatePath.MatchString(in.Template):
		platform.Error(w, 400, "Choose a container template as storage:vztmpl/file")
		return
	case strings.TrimSpace(in.Confirm) != in.Name:
		platform.Error(w, 400, "Type "+in.Name+" to confirm")
		return
	}
	for _, k := range strings.Split(in.SSHKeys, "\n") {
		if k = strings.TrimSpace(k); k != "" && !sshKeyPattern.MatchString(k) {
			platform.Error(w, 400, "Give one public SSH key per line")
			return
		}
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx := r.Context()
	inv, _ := m.Inventory(ctx, r.PathValue("id"))
	if err := m.onlineNode(inv, in.Node); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	vmid, err := m.freeID(ctx, c, inv, in.VMID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.guest.create", "Create "+in.Name+" on "+in.Node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	g := Guest{VMID: vmid, Node: in.Node, Type: in.Kind, Name: in.Name}
	options := map[string]any{"cores": in.Cores, "memory": in.Memory, "disk": in.Disk, "storage": in.Storage, "bridge": in.Bridge, "vlan": in.VLAN,
		"iso": in.ISO, "osType": in.OSType, "template": in.Template, "sshKeys": in.SSHKeys, "start": in.Start}
	m.queueOperation(w, r, g, "create", "", options, fmt.Sprintf("Create %s (%d) on %s", in.Name, vmid, in.Node))
}

// runGuestChange runs the guest-management actions of runOperation. It
// returns the task to follow, or done when the change finished at once.
func (m *Module) runGuestChange(ctx context.Context, c *Client, g Guest, action, target string, options map[string]any, note func(string, ...any)) (upid string, done bool, err error) {
	base := guestPath(g)
	str := func(k string) string { s, _ := options[k].(string); return s }
	num := func(k string) int { f, _ := options[k].(float64); return int(f) }
	flag := func(k string) bool { b, _ := options[k].(bool); return b }
	switch action {
	case "config":
		cfg, err := c.readConfig(ctx, g)
		if err != nil {
			return "", false, errors.New("Could not read the configuration: " + err.Error())
		}
		if digest := str("digest"); digest != "" && digest != cfg.Digest {
			return "", false, errors.New("The configuration changed in Proxmox since the change was asked for; nothing was changed")
		}
		form := url.Values{"digest": {cfg.Digest}}
		set, _ := options["set"].(map[string]any)
		for k, v := range set {
			s := fmt.Sprint(v)
			if k == "sshkeys" {
				s = strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
			}
			form.Set(k, s)
		}
		sealed, _ := options["sealed"].(map[string]any)
		for k, v := range sealed {
			plain, err := m.Vault.Open(fmt.Sprint(v))
			if err != nil {
				return "", false, errors.New("Could not decrypt a secret setting")
			}
			form.Set(k, plain)
		}
		if del, _ := options["delete"].([]any); len(del) > 0 {
			names := []string{}
			for _, d := range del {
				names = append(names, fmt.Sprint(d))
			}
			form.Set("delete", strings.Join(names, ","))
		}
		var out any
		if err := c.Put(ctx, base+"/config", form, &out); err != nil {
			return "", false, errors.New("Proxmox refused: " + err.Error())
		}
		note("Changed %s.", strings.ReplaceAll(target, ",", ", "))
		if after, err := c.readConfig(ctx, g); err == nil && len(after.Pending) > 0 {
			note("Waiting for a restart of %s: %s.", guestName(g), strings.Join(after.Pending, ", "))
		}
		if s, ok := out.(string); ok && strings.HasPrefix(s, "UPID:") {
			return s, false, nil
		}
		return "", true, nil
	case "resize":
		form := url.Values{"disk": {target}, "size": {str("size")}}
		var out any
		if err := c.Put(ctx, base+"/resize", form, &out); err != nil {
			return "", false, errors.New("Proxmox refused: " + err.Error())
		}
		note("Resized %s to %s.", target, str("size"))
		if s, ok := out.(string); ok && strings.HasPrefix(s, "UPID:") {
			return s, false, nil
		}
		return "", true, nil
	case "move-disk":
		form := url.Values{"storage": {str("storage")}, "delete": {"1"}}
		path := base + "/move_disk"
		if g.Type == "lxc" {
			path = base + "/move_volume"
			form.Set("volume", target)
		} else {
			form.Set("disk", target)
		}
		err = c.Post(ctx, path, form, &upid)
	case "clone":
		form := url.Values{"newid": {target}, "target": {str("node")}}
		if g.Type == "lxc" {
			form.Set("hostname", str("name"))
		} else {
			form.Set("name", str("name"))
		}
		if flag("full") {
			form.Set("full", "1")
			if s := str("storage"); s != "" {
				form.Set("storage", s)
			}
		}
		note("Cloning %s to %s (%s) on %s.", guestName(g), str("name"), target, str("node"))
		err = c.Post(ctx, base+"/clone", form, &upid)
	case "template":
		if s, err := c.liveStatus(ctx, g); err != nil || s.Status != "stopped" {
			return "", false, errors.New(guestName(g) + " is not stopped; nothing was changed")
		}
		var out any
		if err := c.Post(ctx, base+"/template", url.Values{}, &out); err != nil {
			return "", false, errors.New("Proxmox refused: " + err.Error())
		}
		note("%s is now a template.", guestName(g))
		if s, ok := out.(string); ok && strings.HasPrefix(s, "UPID:") {
			return s, false, nil
		}
		return "", true, nil
	case "destroy":
		// Checked again now: the guest may have been protected or started
		// while the deletion waited.
		cfg, err := c.readConfig(ctx, g)
		if err != nil {
			return "", false, errors.New("Could not read the configuration: " + err.Error())
		}
		if cfg.Protected {
			return "", false, errors.New(guestName(g) + " is protected; nothing was deleted")
		}
		if s, err := c.liveStatus(ctx, g); err != nil || s.Status != "stopped" {
			return "", false, errors.New(guestName(g) + " is not stopped; nothing was deleted")
		}
		q := "?destroy-unreferenced-disks=1"
		if flag("purge") {
			q += "&purge=1"
		}
		note("Deleting %s (%d).", guestName(g), g.VMID)
		err = c.Delete(ctx, base+q, &upid)
	case "create":
		form := url.Values{"vmid": {strconv.Itoa(g.VMID)}, "cores": {strconv.Itoa(num("cores"))}, "memory": {strconv.Itoa(num("memory"))}}
		net := "bridge=" + str("bridge")
		if v := num("vlan"); v > 0 {
			net += ",tag=" + strconv.Itoa(v)
		}
		path := "/nodes/" + url.PathEscape(g.Node) + "/" + g.Type
		if g.Type == "qemu" {
			form.Set("name", g.Name)
			form.Set("ostype", str("osType"))
			form.Set("scsihw", "virtio-scsi-single")
			form.Set("scsi0", fmt.Sprintf("%s:%d,discard=on", str("storage"), num("disk")))
			form.Set("net0", "virtio,"+net)
			form.Set("agent", "enabled=1")
			form.Set("serial0", "socket")
			if iso := str("iso"); iso != "" {
				form.Set("ide2", iso+",media=cdrom")
				form.Set("boot", "order=scsi0;ide2")
			}
		} else {
			form.Set("hostname", g.Name)
			form.Set("ostemplate", str("template"))
			form.Set("rootfs", fmt.Sprintf("%s:%d", str("storage"), num("disk")))
			form.Set("net0", "name=eth0,ip=dhcp,"+net)
			form.Set("unprivileged", "1")
			if keys := str("sshKeys"); keys != "" {
				form.Set("ssh-public-keys", keys)
			}
		}
		note("Creating %s (%d) on %s.", g.Name, g.VMID, g.Node)
		err = c.Post(ctx, path, form, &upid)
	default:
		return "", false, errors.New("Unknown operation " + action)
	}
	if err != nil {
		return "", false, errors.New("Proxmox refused: " + err.Error())
	}
	return upid, false, nil
}

// TaskLog is a Proxmox task's log.
type TaskLog struct {
	Log string `json:"log"`
}

// Waiting is an operation waiting for a second administrator.
type Waiting struct {
	Operation string `json:"operation"`
	Status    string `json:"status"`
}

// Task is one Proxmox task.
type Task struct {
	UPID    string     `json:"upid"`
	Node    string     `json:"node"`
	Type    string     `json:"type"`
	ID      string     `json:"id"`
	User    string     `json:"user"`
	Status  string     `json:"status"`
	Started *time.Time `json:"started"`
	Ended   *time.Time `json:"ended"`
	Running bool       `json:"running"`
}

func (m *Module) tasks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	node, vmid, errorsOnly := q.Get("node"), q.Get("vmid"), q.Get("errors") == "1"
	inv, _ := m.Inventory(ctx, r.PathValue("id"))
	if node != "" && !slices.ContainsFunc(inv.Nodes, func(n Node) bool { return n.Name == node }) {
		platform.Error(w, 400, "Choose a node of the cluster")
		return
	}
	if vmid != "" {
		if n, err := strconv.Atoi(vmid); err != nil || n <= 0 {
			platform.Error(w, 400, "Give a guest ID")
			return
		}
	}
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var raw []struct {
		UPID      string `json:"upid"`
		Node      string `json:"node"`
		Type      string `json:"type"`
		ID        string `json:"id"`
		User      string `json:"user"`
		Status    string `json:"status"`
		StartTime number `json:"starttime"`
		EndTime   number `json:"endtime"`
	}
	path := "/cluster/tasks"
	if node != "" {
		v := url.Values{"limit": {"200"}}
		if vmid != "" {
			v.Set("vmid", vmid)
		}
		if errorsOnly {
			v.Set("errors", "1")
		}
		path = "/nodes/" + url.PathEscape(node) + "/tasks?" + v.Encode()
	}
	if err := c.Get(ctx, path, &raw); err != nil {
		platform.Error(w, 502, "Could not read the tasks: "+err.Error())
		return
	}
	out := []Task{}
	for _, t := range raw {
		if !pveUPID.MatchString(t.UPID) {
			continue
		}
		task := Task{UPID: t.UPID, Node: clean(t.Node, 64), Type: clean(t.Type, 64), ID: clean(t.ID, 64), User: clean(t.User, 128), Status: clean(t.Status, 300), Running: t.EndTime == 0}
		if t.StartTime > 0 {
			s := time.Unix(int64(t.StartTime), 0).UTC()
			task.Started = &s
		}
		if t.EndTime > 0 {
			e := time.Unix(int64(t.EndTime), 0).UTC()
			task.Ended = &e
		}
		if node == "" && (vmid != "" && task.ID != vmid || errorsOnly && (task.Running || task.Status == "OK")) {
			continue
		}
		out = append(out, task)
		if len(out) >= 500 {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Started, out[j].Started
		return a != nil && (b == nil || a.After(*b))
	})
	platform.JSON(w, 200, out)
}

func (m *Module) taskLogRoute(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	node, upid := r.URL.Query().Get("node"), r.URL.Query().Get("upid")
	inv, _ := m.Inventory(ctx, r.PathValue("id"))
	if !slices.ContainsFunc(inv.Nodes, func(n Node) bool { return n.Name == node }) || !pveUPID.MatchString(upid) || !strings.HasPrefix(upid, "UPID:"+node+":") {
		platform.Error(w, 400, "Choose a task of a node of the cluster")
		return
	}
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, TaskLog{Log: clean(c.taskLog(ctx, node, upid), 1<<20)})
}
