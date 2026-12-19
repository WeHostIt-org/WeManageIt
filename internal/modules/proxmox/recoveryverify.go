package proxmox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// VerifyGuestBackup starts, as u, a restore verification of a guest's
// newest backup, for a recovery plan's verify step: the backup (on a Proxmox
// Backup Server datastore or any other backup storage) is restored to a
// temporary guest in the cluster's drill storage and drill guest ID range,
// its configuration and disks are checked, and it is removed, exactly as
// Verify on the Backups tab and the scheduled guest restore drill do. The
// guest is never started. Only an administrator may, and one verification
// runs at a time per cluster. The guest itself need not exist any more: a
// backup of a lost guest is what a recovery restores. It answers the
// record and the execution.
func (m *Module) VerifyGuestBackup(ctx context.Context, u platform.User, cluster string, vmid int) (record, job string, err error) {
	if u.Role != "admin" {
		return "", "", errors.New("Verifying a Proxmox backup needs an administrator")
	}
	if m.Jobs == nil {
		return "", "", errors.New("Executions are not available")
	}
	s := m.adminSettings(ctx, cluster)
	if s.DrillStorage == "" {
		return "", "", errors.New("The cluster has no storage for restore drills: set one in its Administration settings")
	}
	var busy bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_backups WHERE integration_id::text=$1 AND kind='verify' AND status IN ('queued','running'))`, cluster).Scan(&busy)
	if busy {
		return "", "", errors.New("A restore verification already runs on this cluster; one runs at a time")
	}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return "", "", err
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return "", "", err
	}
	p, ok := newestBackups(ctx, c, inv)[vmid]
	if !ok {
		return "", "", fmt.Errorf("No backup of guest %d was found on the cluster's backup storages", vmid)
	}
	typ := backupGuestType(p.volid)
	if g := slices.IndexFunc(inv.Guests, func(g Guest) bool { return g.VMID == vmid }); g >= 0 {
		typ = inv.Guests[g].Type
	}
	b := BackupRecord{ID: platform.ID(), Kind: "verify", Node: p.node, VMID: vmid, Type: typ, Storage: s.DrillStorage, VolID: p.volid,
		Status: "queued", RequestedBy: u.Username, CreatedAt: m.now()}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_backups(id,integration_id,kind,node,vmid,type,storage,volid,mode,target_vmid,status,requested_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'',0,$9,$10,$11)`, b.ID, cluster, b.Kind, b.Node, b.VMID, b.Type, b.Storage, b.VolID, b.Status, b.RequestedBy, b.CreatedAt); err != nil {
		return "", "", errors.New("Could not record the verification")
	}
	j, err := m.Jobs.Enqueue(ctx, u, "proxmox.verify", fmt.Sprintf("proxmox:%s:%d", cluster, vmid), fmt.Sprintf("Verify the backup of %d", vmid), backupJob{Record: b.ID})
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_backups SET status='failed',evidence=$2,finished_at=$3 WHERE id::text=$1`, b.ID, err.Error(), m.now())
		return "", "", err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_backups SET job_id=$2 WHERE id::text=$1`, b.ID, j.ID)
	return b.ID, j.ID, nil
}

// VerifyOutcome reads a restore verification: its status (queued,
// running, succeeded or failed), the archive it restored, its evidence,
// and whether its temporary guest may have been left in place.
func (m *Module) VerifyOutcome(ctx context.Context, record string) (status, volid, evidence string, leftover bool, ok bool) {
	err := m.DB.QueryRow(ctx, `SELECT status,volid,evidence FROM proxmox_backups WHERE id::text=$1 AND kind='verify'`, record).Scan(&status, &volid, &evidence)
	if err != nil {
		return "", "", "", false, false
	}
	leftover = strings.Contains(evidence, "Remove it in Proxmox") || strings.Contains(evidence, "left in place")
	return status, volid, evidence, leftover, true
}

// ClusterName names a Proxmox cluster, for people who may see it.
func (m *Module) ClusterName(ctx context.Context, id string) (string, bool) {
	var name string
	err := m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&name)
	return name, err == nil
}

// backupGuestType reads a guest's type from its backup's volume ID, for a
// guest that no longer exists: vzdump-lxc-… and Proxmox Backup Server's
// backup/ct/… are containers, the rest virtual machines.
func backupGuestType(volid string) string {
	if strings.Contains(volid, "vzdump-lxc-") || strings.Contains(volid, "backup/ct/") {
		return "lxc"
	}
	return "qemu"
}
