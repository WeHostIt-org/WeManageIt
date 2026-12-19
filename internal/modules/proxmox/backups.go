package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const backupSchema = `CREATE TABLE IF NOT EXISTS proxmox_backups(id uuid PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('backup','restore','verify')),node text NOT NULL,vmid integer NOT NULL,type text NOT NULL,storage text NOT NULL DEFAULT '',
 volid text NOT NULL DEFAULT '',mode text NOT NULL DEFAULT '',target_vmid integer NOT NULL DEFAULT 0,status text NOT NULL,consistency text NOT NULL DEFAULT '',
 evidence text NOT NULL DEFAULT '',job_id uuid,requested_by text NOT NULL,created_at timestamptz NOT NULL,finished_at timestamptz);`

// Archive is a Proxmox backup (vzdump archive or Proxmox Backup Server
// snapshot) on a storage, with its verification when the storage keeps
// one, and WeManageIt's own verification.
type Archive struct {
	VolID        string     `json:"volid"`
	Storage      string     `json:"storage"`
	Node         string     `json:"node"`
	VMID         int        `json:"vmid"`
	Format       string     `json:"format"`
	Size         int64      `json:"size"`
	CreatedAt    time.Time  `json:"createdAt"`
	Notes        string     `json:"notes"`
	Protected    bool       `json:"protected"`
	Verification string     `json:"verification"`
	VerifiedAt   *time.Time `json:"verifiedAt"`
	VerifiedBy   string     `json:"verifiedBy"`
}

// BackupRecord is a backup, restore or verification WeManageIt ran, with
// how consistent the copy is and the task log as evidence.
type BackupRecord struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Node        string     `json:"node"`
	VMID        int        `json:"vmid"`
	Type        string     `json:"type"`
	Storage     string     `json:"storage"`
	VolID       string     `json:"volid"`
	Mode        string     `json:"mode"`
	TargetVMID  int        `json:"targetVmid"`
	Status      string     `json:"status"`
	Consistency string     `json:"consistency"`
	Evidence    string     `json:"evidence"`
	JobID       string     `json:"jobId"`
	RequestedBy string     `json:"requestedBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

// BackupListing is the cluster's backups, WeManageIt's records, and the
// storages that could not be read.
type BackupListing struct {
	Archives []Archive      `json:"archives"`
	Records  []BackupRecord `json:"records"`
	Errors   []string       `json:"errors"`
}

// BackupInput backs a guest up to a storage. Mode snapshot (default)
// keeps it running, consistent when the QEMU guest agent freezes its file
// systems; suspend pauses it briefly; stop shuts it down for a fully
// consistent copy and starts it again.
type BackupInput struct {
	VMID    int    `json:"vmid"`
	Storage string `json:"storage"`
	Mode    string `json:"mode"`
}

// RestoreInput restores an archive as a new guest (TargetVMID 0 takes the
// next free ID) on a storage, or over its stopped guest with Overwrite.
type RestoreInput struct {
	VolID      string `json:"volid"`
	Node       string `json:"node"`
	Storage    string `json:"storage"`
	TargetVMID int    `json:"targetVmid"`
	Overwrite  bool   `json:"overwrite"`
	Start      bool   `json:"start"`
}

// VerifyInput verifies an archive by restoring it to a temporary guest on
// a storage, which is then removed.
type VerifyInput struct {
	VolID   string `json:"volid"`
	Node    string `json:"node"`
	Storage string `json:"storage"`
}

var (
	volidPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]+:[A-Za-z0-9._/:+-]+$`)
	storagePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	archiveVMID    = regexp.MustCompile(`vzdump-(qemu|lxc)-(\d+)-|/(vm|ct)/(\d+)/`)
)

// guestOf finds a discovered guest.
func (m *Module) guestOf(ctx context.Context, integration string, vmid int) (Guest, error) {
	inv, err := m.Inventory(ctx, integration)
	if err != nil {
		return Guest{}, errors.New("Discover the cluster first")
	}
	for _, g := range inv.Guests {
		if g.VMID == vmid {
			return g, nil
		}
	}
	return Guest{}, errors.New("No discovered guest has that ID")
}

// archives lists the backups on the cluster's backup storages, newest
// first, with WeManageIt's verifications.
func (m *Module) archives(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	inv, err := m.Inventory(ctx, id)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	c, _, err := m.Connect(ctx, id)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := BackupListing{[]Archive{}, []BackupRecord{}, []string{}}
	seen := map[string]bool{}
	for _, s := range inv.Storage {
		if !slices.Contains(strings.Split(s.Content, ","), "backup") || s.Status != "available" || (s.Shared && seen[s.Name]) {
			continue
		}
		seen[s.Name] = true
		var content []struct {
			VolID        string `json:"volid"`
			Format       string `json:"format"`
			Size         number `json:"size"`
			CTime        number `json:"ctime"`
			VMID         number `json:"vmid"`
			Notes        string `json:"notes"`
			Protected    number `json:"protected"`
			Verification *struct {
				State string `json:"state"`
			} `json:"verification"`
		}
		if err := c.Get(ctx, "/nodes/"+url.PathEscape(s.Node)+"/storage/"+url.PathEscape(s.Name)+"/content?content=backup", &content); err != nil {
			out.Errors = append(out.Errors, s.Node+"/"+s.Name+": "+err.Error())
			continue
		}
		for _, a := range content {
			x := Archive{VolID: a.VolID, Storage: s.Name, Node: s.Node, VMID: int(a.VMID), Format: a.Format, Size: int64(a.Size),
				CreatedAt: time.Unix(int64(a.CTime), 0).UTC(), Notes: a.Notes, Protected: a.Protected == 1}
			if x.VMID == 0 {
				if mm := archiveVMID.FindStringSubmatch(a.VolID); mm != nil {
					x.VMID, _ = strconv.Atoi(mm[2] + mm[4])
				}
			}
			if a.Verification != nil {
				x.Verification = a.Verification.State
			}
			_ = m.DB.QueryRow(ctx, `SELECT finished_at,requested_by FROM proxmox_backups WHERE integration_id::text=$1 AND kind='verify' AND volid=$2 AND status='succeeded' ORDER BY finished_at DESC LIMIT 1`, id, a.VolID).Scan(&x.VerifiedAt, &x.VerifiedBy)
			out.Archives = append(out.Archives, x)
		}
	}
	slices.SortFunc(out.Archives, func(a, b Archive) int { return b.CreatedAt.Compare(a.CreatedAt) })
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,node,vmid,type,storage,volid,mode,target_vmid,status,consistency,evidence,COALESCE(job_id::text,''),requested_by,created_at,finished_at
 FROM proxmox_backups WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 50`, id)
	if err == nil {
		for rows.Next() {
			var b BackupRecord
			if rows.Scan(&b.ID, &b.Kind, &b.Node, &b.VMID, &b.Type, &b.Storage, &b.VolID, &b.Mode, &b.TargetVMID, &b.Status, &b.Consistency, &b.Evidence, &b.JobID, &b.RequestedBy, &b.CreatedAt, &b.FinishedAt) == nil {
				out.Records = append(out.Records, b)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, out)
}

type backupJob struct {
	Record string `json:"record"`
}

// queue records an operation and enqueues its execution.
func (m *Module) queue(w http.ResponseWriter, r *http.Request, b BackupRecord, label string) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	b.ID, b.Status, b.RequestedBy, b.CreatedAt = platform.ID(), "queued", u.Username, m.now()
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_backups(id,integration_id,kind,node,vmid,type,storage,volid,mode,target_vmid,status,requested_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, b.ID, r.PathValue("id"), b.Kind, b.Node, b.VMID, b.Type, b.Storage, b.VolID, b.Mode, b.TargetVMID, b.Status, b.RequestedBy, b.CreatedAt); err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	j, err := m.Jobs.Enqueue(ctx, u, "proxmox."+b.Kind, fmt.Sprintf("proxmox:%s:%d", r.PathValue("id"), b.VMID), label, backupJob{Record: b.ID})
	if err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_backups SET job_id=$2 WHERE id::text=$1`, b.ID, j.ID)
	} else {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_backups SET status='failed',evidence=$2,finished_at=$3 WHERE id::text=$1`, b.ID, err.Error(), m.now())
	}
	platform.Audit(m.DB, r, "proxmox."+b.Kind, b.ID, map[bool]string{true: "success", false: "failed"}[err == nil])
	jobs.Accepted(w, j, err)
}

// backupStorage checks a storage on a node takes backups.
func (m *Module) backupStorage(ctx context.Context, integration, node, storage string) error {
	inv, err := m.Inventory(ctx, integration)
	if err != nil {
		return err
	}
	for _, s := range inv.Storage {
		if s.Name == storage && (s.Node == node || s.Shared) {
			if !slices.Contains(strings.Split(s.Content, ","), "backup") {
				return errors.New(storage + " does not hold backups; allow the Backup content on it in Proxmox")
			}
			return nil
		}
	}
	return errors.New("No discovered storage " + storage + " on " + node)
}

func (m *Module) backupGuest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BackupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Mode == "" {
		in.Mode = "snapshot"
	}
	if !slices.Contains([]string{"snapshot", "suspend", "stop"}, in.Mode) {
		platform.Error(w, 400, "mode must be snapshot, suspend or stop")
		return
	}
	g, err := m.guestOf(r.Context(), r.PathValue("id"), in.VMID)
	if err == nil && g.Template {
		err = errors.New("Templates are backed up from Proxmox; WeManageIt backs up guests")
	}
	if err == nil && !storagePattern.MatchString(in.Storage) {
		err = errors.New("Choose a storage")
	}
	if err == nil {
		err = m.backupStorage(r.Context(), r.PathValue("id"), g.Node, in.Storage)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.queue(w, r, BackupRecord{Kind: "backup", Node: g.Node, VMID: g.VMID, Type: g.Type, Storage: in.Storage, Mode: in.Mode}, fmt.Sprintf("Back up %s (%d)", g.Name, g.VMID))
}

// archiveFor checks an archive exists on the cluster and returns its
// guest ID and type.
func (m *Module) archiveFor(ctx context.Context, c *Client, integration, node, volid string) (int, string, error) {
	if !volidPattern.MatchString(volid) || strings.Contains(volid, "..") {
		return 0, "", errors.New("Choose a backup")
	}
	storage, _, _ := strings.Cut(volid, ":")
	var content []struct {
		VolID string `json:"volid"`
		VMID  number `json:"vmid"`
	}
	if err := c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/storage/"+url.PathEscape(storage)+"/content?content=backup", &content); err != nil {
		return 0, "", err
	}
	for _, a := range content {
		if a.VolID == volid {
			vmid := int(a.VMID)
			mm := archiveVMID.FindStringSubmatch(volid)
			kind := "qemu"
			if mm != nil {
				if vmid == 0 {
					vmid, _ = strconv.Atoi(mm[2] + mm[4])
				}
				if mm[1] == "lxc" || mm[3] == "ct" {
					kind = "lxc"
				}
			}
			return vmid, kind, nil
		}
	}
	return 0, "", errors.New("No such backup on " + node)
}

func (m *Module) restoreArchive(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestoreInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	vmid, kind, err := m.archiveFor(ctx, c, r.PathValue("id"), in.Node, in.VolID)
	if err == nil && !storagePattern.MatchString(in.Storage) {
		err = errors.New("Choose the storage the guest's disks are restored to")
	}
	if err == nil && in.TargetVMID != 0 && (in.TargetVMID < 100 || in.TargetVMID > 999999999) {
		err = errors.New("Guest IDs are 100 or more")
	}
	if err == nil && in.Overwrite {
		if in.TargetVMID == 0 {
			in.TargetVMID = vmid
		}
		var st struct {
			Status string `json:"status"`
		}
		if gerr := c.Get(ctx, fmt.Sprintf("/nodes/%s/%s/%d/status/current", url.PathEscape(in.Node), kind, in.TargetVMID), &st); gerr != nil {
			err = errors.New("The guest to overwrite was not found on " + in.Node)
		} else if st.Status != "stopped" {
			err = errors.New("Stop the guest before restoring over it")
		}
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	mode := "new"
	if in.Overwrite {
		mode = "overwrite"
	}
	if in.Start {
		mode += "+start"
	}
	m.queue(w, r, BackupRecord{Kind: "restore", Node: in.Node, VMID: vmid, Type: kind, Storage: in.Storage, VolID: in.VolID, Mode: mode, TargetVMID: in.TargetVMID}, fmt.Sprintf("Restore %d from %s", vmid, in.VolID))
}

func (m *Module) verifyArchive(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VerifyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	vmid, kind, err := m.archiveFor(ctx, c, r.PathValue("id"), in.Node, in.VolID)
	if err == nil && !storagePattern.MatchString(in.Storage) {
		err = errors.New("Choose a storage for the temporary guest")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.queue(w, r, BackupRecord{Kind: "verify", Node: in.Node, VMID: vmid, Type: kind, Storage: in.Storage, VolID: in.VolID}, fmt.Sprintf("Verify the backup of %d", vmid))
}

// taskLog reads the end of a task's log.
func (c *Client) taskLog(ctx context.Context, node, upid string) string {
	var lines []struct {
		T string `json:"t"`
	}
	if c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/tasks/"+url.PathEscape(upid)+"/log?limit=500", &lines) != nil {
		return ""
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.T
	}
	return tail(strings.Join(out, "\n"))
}

// consistency judges a backup from its mode and task log.
func consistency(guestType, mode, log string) string {
	switch {
	case mode == "stop":
		return "consistent: the guest was shut down for the backup"
	case guestType == "qemu" && strings.Contains(log, "fs-freeze"):
		return "application-consistent: the QEMU guest agent froze the file systems"
	case guestType == "lxc" && mode == "snapshot" && strings.Contains(log, "create storage snapshot"):
		return "crash-consistent: taken from a storage snapshot of the running container"
	case mode == "suspend":
		return "crash-consistent: the guest was paused for the backup"
	default:
		return "crash-consistent: the guest kept running without freezing its file systems (enable the QEMU guest agent for application consistency)"
	}
}

// runBackupOp runs a backup, restore or verification and records its
// evidence.
func (m *Module) runBackupOp(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j backupJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid Proxmox operation")
	}
	var b BackupRecord
	var integration string
	if err = m.DB.QueryRow(ctx, `SELECT integration_id::text,kind,node,vmid,type,storage,volid,mode,target_vmid FROM proxmox_backups WHERE id::text=$1`, j.Record).
		Scan(&integration, &b.Kind, &b.Node, &b.VMID, &b.Type, &b.Storage, &b.VolID, &b.Mode, &b.TargetVMID); err != nil {
		return errors.New("Operation not found")
	}
	evidence := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		evidence = append(evidence, line)
		fmt.Fprintln(out, line)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_backups SET status='running' WHERE id::text=$1`, j.Record)
	defer func() {
		status := "succeeded"
		if err != nil {
			status = "failed"
			evidence = append(evidence, err.Error())
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_backups SET status=$2,consistency=$3,evidence=$4,volid=CASE WHEN volid='' THEN $5 ELSE volid END,target_vmid=$6,finished_at=$7 WHERE id::text=$1`,
			j.Record, status, b.Consistency, tail(strings.Join(evidence, "\n")), b.VolID, b.TargetVMID, m.now())
	}()
	c, _, err := m.Connect(ctx, integration)
	if err != nil {
		return err
	}
	poll := m.Poll
	if poll == 0 {
		poll = 3 * time.Second
	}
	node := url.PathEscape(b.Node)
	switch b.Kind {
	case "backup":
		note("Backing up %s %d to %s (%s mode).", b.Type, b.VMID, b.Storage, b.Mode)
		var upid string
		if err = c.Post(ctx, "/nodes/"+node+"/vzdump", url.Values{"vmid": {strconv.Itoa(b.VMID)}, "storage": {b.Storage}, "mode": {b.Mode}, "compress": {"zstd"},
			"notes-template": {"{{guestname}} by WeManageIt"}}, &upid); err != nil {
			return errors.New("vzdump: " + err.Error())
		}
		terr := c.task(ctx, b.Node, upid, 12*time.Hour, poll)
		log := c.taskLog(ctx, b.Node, upid)
		fmt.Fprintln(out, log)
		if terr != nil {
			return errors.New("The backup failed: " + terr.Error())
		}
		b.Consistency = consistency(b.Type, b.Mode, log)
		// The log names the archive by its path; the storage lists it by
		// volume ID, newest last.
		var content []struct {
			VolID string `json:"volid"`
			VMID  number `json:"vmid"`
			CTime number `json:"ctime"`
		}
		if c.Get(ctx, "/nodes/"+node+"/storage/"+url.PathEscape(b.Storage)+"/content?content=backup&vmid="+strconv.Itoa(b.VMID), &content) == nil {
			newest := 0.0
			for _, a := range content {
				if int(a.VMID) == b.VMID && float64(a.CTime) >= newest {
					newest, b.VolID = float64(a.CTime), a.VolID
				}
			}
		}
		note("Backed up: %s.", b.Consistency)
	case "restore":
		// Restores, clones, creates and drills take guest IDs one at a
		// time per cluster.
		release, lerr := m.vmidLock(ctx, integration)
		if lerr != nil {
			return lerr
		}
		defer release()
		if b.TargetVMID == 0 {
			var next number
			if err = c.Get(ctx, "/cluster/nextid", &next); err != nil {
				return err
			}
			b.TargetVMID = int(next)
		}
		note("Restoring %s to %s %d on %s (%s).", b.VolID, b.Type, b.TargetVMID, b.Storage, b.Mode)
		if _, err = m.restoreTo(ctx, c, b, strings.HasPrefix(b.Mode, "overwrite"), poll, out); err != nil {
			return err
		}
		if strings.HasSuffix(b.Mode, "+start") {
			var upid string
			if err = c.Post(ctx, fmt.Sprintf("/nodes/%s/%s/%d/status/start", node, b.Type, b.TargetVMID), url.Values{}, &upid); err == nil {
				err = c.task(ctx, b.Node, upid, 10*time.Minute, poll)
			}
			if err != nil {
				return errors.New("Restored, but starting it failed: " + err.Error())
			}
			note("Started %d.", b.TargetVMID)
		}
		note("Restored to %s %d.", b.Type, b.TargetVMID)
	case "verify":
		// The temporary guest takes an ID from the drill range under the
		// cluster's guest ID lock, held until Proxmox accepted the restore
		// (which reserves the ID), not through the long restore task. It is
		// marked as this drill's, set apart from production (no start on
		// boot, network links down or removed) in the same change; only a
		// guest this run's own restore made, with the mark still in its
		// live configuration, is ever removed.
		release, lerr := m.vmidLock(ctx, integration)
		if lerr != nil {
			return lerr
		}
		set := m.adminSettings(ctx, integration)
		if b.TargetVMID, err = drillVMID(ctx, c, set.DrillVMIDStart, set.DrillVMIDEnd); err != nil {
			release()
			return err
		}
		marker := drillMarker(j.Record)
		note("Verifying %s by restoring it to a temporary %s %d on %s.", b.VolID, b.Type, b.TargetVMID, b.Storage)
		upid, perr := m.postRestore(ctx, c, b, false)
		release()
		posted, rerr := perr == nil, perr
		if posted {
			rerr = m.waitRestore(ctx, c, b, upid, poll, out)
		}
		marked := false
		if posted {
			var err2 error
			if marked, err2 = m.setApart(context.WithoutCancel(ctx), c, b, marker); err2 != nil {
				note("%v.", err2)
				if rerr == nil {
					rerr = err2
				}
			}
		}
		if rerr == nil {
			var config map[string]any
			if cerr := c.Get(ctx, fmt.Sprintf("/nodes/%s/%s/%d/config", node, b.Type, b.TargetVMID), &config); cerr != nil || len(config) == 0 {
				rerr = errors.New("the restored guest has no readable configuration")
			} else {
				disks := []string{}
				for k, v := range config {
					if diskKey.MatchString(k) {
						disks = append(disks, k+"="+fmt.Sprint(v))
					}
				}
				slices.Sort(disks)
				note("Restored configuration with %d disk(s): %s.", len(disks), strings.Join(disks, "; "))
				if len(disks) == 0 {
					rerr = errors.New("the restored guest has no disks")
				}
			}
		}
		// The temporary guest is removed whatever happened, but only when
		// this run's restore made it and it still carries this run's mark.
		switch {
		case !posted:
			note("Nothing was restored, so nothing is removed.")
		case !marked:
			note("The temporary guest %d is not marked as this drill's, so it is left in place. Check it and remove it in Proxmox.", b.TargetVMID)
		default:
			if cleanup := m.removeMarked(context.WithoutCancel(ctx), c, b.Node, b.Type, b.TargetVMID, marker, poll); cleanup != nil {
				note("Removing the temporary guest %d failed: %v. Remove it in Proxmox.", b.TargetVMID, cleanup)
			} else {
				note("Removed the temporary guest %d.", b.TargetVMID)
			}
		}
		if rerr != nil {
			return errors.New("Not verified: " + rerr.Error())
		}
		b.Consistency = "verified: the backup restores to a guest with its configuration and disks"
		note("Verified.")
	}
	return nil
}

// restoreTo restores an archive as guest TargetVMID. posted says whether
// Proxmox accepted this restore and started a task: only then may anything
// it made be cleaned up.
func (m *Module) restoreTo(ctx context.Context, c *Client, b BackupRecord, overwrite bool, poll time.Duration, out io.Writer) (posted bool, err error) {
	upid, err := m.postRestore(ctx, c, b, overwrite)
	if err != nil {
		return false, err
	}
	return true, m.waitRestore(ctx, c, b, upid, poll, out)
}

// postRestore asks Proxmox to restore an archive as guest TargetVMID and
// answers its task. A restore to a new guest gets new MAC addresses and
// identifiers (unique), for containers too.
func (m *Module) postRestore(ctx context.Context, c *Client, b BackupRecord, overwrite bool) (string, error) {
	form := url.Values{"vmid": {strconv.Itoa(b.TargetVMID)}, "storage": {b.Storage}}
	path := "/nodes/" + url.PathEscape(b.Node) + "/" + b.Type
	if b.Type == "lxc" {
		form.Set("ostemplate", b.VolID)
		form.Set("restore", "1")
	} else {
		form.Set("archive", b.VolID)
	}
	if overwrite {
		form.Set("force", "1")
	} else {
		form.Set("unique", "1")
	}
	var upid string
	if err := c.Post(ctx, path, form, &upid); err != nil {
		return "", errors.New("The restore failed: " + err.Error())
	}
	if !strings.HasPrefix(upid, "UPID:") {
		return "", errors.New("The restore failed: Proxmox started no task")
	}
	return upid, nil
}

// waitRestore waits for a restore task and writes its log.
func (m *Module) waitRestore(ctx context.Context, c *Client, b BackupRecord, upid string, poll time.Duration, out io.Writer) error {
	terr := c.task(ctx, b.Node, upid, 12*time.Hour, poll)
	fmt.Fprintln(out, c.taskLog(ctx, b.Node, upid))
	if terr != nil {
		return errors.New("The restore failed: " + terr.Error())
	}
	return nil
}

// setApart marks a drill's temporary guest and, in the same change, keeps
// it from starting on boot and from reaching any network: a VM's network
// devices get link_down=1, a container's are removed. When that change
// fails the guest is still marked alone (so it can be removed), and the
// failure is reported: it was not set apart. marked says the mark is on.
func (m *Module) setApart(ctx context.Context, c *Client, b BackupRecord, marker string) (marked bool, err error) {
	path := fmt.Sprintf("/nodes/%s/%s/%d/config", url.PathEscape(b.Node), b.Type, b.TargetVMID)
	form := url.Values{"description": {marker}, "onboot": {"0"}}
	var config map[string]any
	cerr := c.Get(ctx, path, &config)
	if cerr == nil {
		remove := []string{}
		for k, v := range config {
			if !netKey.MatchString(k) {
				continue
			}
			if b.Type == "lxc" {
				remove = append(remove, k)
				continue
			}
			s := fmt.Sprint(v)
			if !strings.Contains(s, "link_down=1") {
				form.Set(k, s+",link_down=1")
			}
		}
		if len(remove) > 0 {
			slices.Sort(remove)
			form.Set("delete", strings.Join(remove, ","))
		}
	}
	if perr := c.Put(ctx, path, form, nil); perr != nil || cerr != nil {
		if perr == nil {
			return true, fmt.Errorf("the temporary guest %d was marked but its network could not be read, so it was not shown to be set apart: %v", b.TargetVMID, cerr)
		}
		if merr := c.Put(ctx, path, url.Values{"description": {marker}}, nil); merr != nil {
			return false, fmt.Errorf("could not mark the temporary guest %d: %v", b.TargetVMID, merr)
		}
		return true, fmt.Errorf("the temporary guest %d could not be set apart from production (no start on boot, network down): %v", b.TargetVMID, perr)
	}
	return true, nil
}

// netKey (firewall.go) names a guest's network devices in its configuration.

// drillMarker is the description a drill's temporary guest carries.
func drillMarker(record string) string { return "wmi-drill-" + record }

// removeMarked deletes a drill's temporary guest after reading its live
// configuration again: a guest without the mark is never removed.
func (m *Module) removeMarked(ctx context.Context, c *Client, node, typ string, vmid int, marker string, poll time.Duration) error {
	var config map[string]any
	if err := c.Get(ctx, fmt.Sprintf("/nodes/%s/%s/%d/config", url.PathEscape(node), typ, vmid), &config); err != nil {
		return errors.New("could not read it again: " + err.Error())
	}
	if d, _ := config["description"].(string); strings.TrimSpace(d) != marker {
		return errors.New("it no longer carries this drill's mark, so it was left in place")
	}
	var upid string
	err := c.change(ctx, "DELETE", fmt.Sprintf("/nodes/%s/%s/%d?purge=1&destroy-unreferenced-disks=1", url.PathEscape(node), typ, vmid), nil, &upid)
	if err == nil && upid != "" {
		err = c.task(ctx, node, upid, 30*time.Minute, poll)
	}
	return err
}

// drillVMID finds a free guest ID in the drill range from the cluster's
// live list.
func drillVMID(ctx context.Context, c *Client, start, end int) (int, error) {
	if start < 100 || end < start || end > 999999999 {
		return 0, errors.New("Set a drill guest ID range under Administration, Settings")
	}
	var list []struct {
		VMID number `json:"vmid"`
	}
	if err := c.Get(ctx, "/cluster/resources?type=vm", &list); err != nil {
		return 0, errors.New("Could not read the guest IDs in use: " + err.Error())
	}
	used := map[int]bool{}
	for _, g := range list {
		used[int(g.VMID)] = true
	}
	for id := start; id <= end; id++ {
		if !used[id] {
			return id, nil
		}
	}
	return 0, errors.New("The drill guest ID range is full")
}

// vmidFree checks a guest ID is free in the cluster's live list.
func vmidFree(ctx context.Context, c *Client, vmid int) error {
	var list []struct {
		VMID number `json:"vmid"`
	}
	if err := c.Get(ctx, "/cluster/resources?type=vm", &list); err != nil {
		return errors.New("Could not read the guest IDs in use: " + err.Error())
	}
	for _, g := range list {
		if int(g.VMID) == vmid {
			return fmt.Errorf("Guest ID %d was taken in the meantime; nothing was made", vmid)
		}
	}
	return nil
}

// vmidLock serialises taking guest IDs per cluster: restores, clones,
// creates and drills hold it while they choose an ID and make the guest.
func (m *Module) vmidLock(ctx context.Context, cluster string) (func(), error) {
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	const key = `hashtext(current_schema() || ':wmi.proxmox.vmid:' || $1)`
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(`+key+`)`, cluster); err != nil {
		conn.Release()
		return nil, errors.New("Could not wait for other guest changes: " + err.Error())
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(`+key+`)`, cluster)
		conn.Release()
	}, nil
}
