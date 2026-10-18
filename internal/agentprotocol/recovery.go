package agentprotocol

import "encoding/json"

// Container and machine sources and their restores (see
// docs/design/backup-sources-and-restore.md).
//
// A container source captures one container: its volumes' data and its
// bind mounts' sources, its configuration (docker inspect), its Compose
// files and, with IncludeImage, its image. The data and a manifest
// (ContainerManifest) are one snapshot, tagged:
//
//	wmi:container:<name>   the container
//	wmi:capture:<id>       one capture: its data and image snapshots share it
//	wmi:part:data          the data and manifest (wmi:part:image for the image)
//	wmi:manifest:<path>    where the manifest is in the snapshot
//
// A machine source captures a whole server: in filesystem mode every local
// file system and the disk layout (MachineManifest), in block mode each
// device as an image; tagged wmi:machine:<host>, wmi:capture:<id> and
// wmi:part:files, wmi:part:layout or wmi:part:disk.

// Snapshot tag prefixes for container and machine captures.
const (
	TagContainer = "wmi:container:"
	TagMachine   = "wmi:machine:"
	TagCapture   = "wmi:capture:"
	TagPart      = "wmi:part:"
	TagManifest  = "wmi:manifest:"
	TagDevice    = "wmi:device:"
)

// Consistency modes of a container source.
var Consistencies = []string{"none", "exec", "pause", "stop"}

// Machine source modes, and how block devices are made consistent.
var (
	MachineModes     = []string{"filesystem", "block"}
	MachineSnapshots = []string{"none", "lvm"}
)

// ContainerManifest is what a container capture records about it.
type ContainerManifest struct {
	Version     int      `json:"version"`
	Capture     string   `json:"capture"`
	Name        string   `json:"name"`
	ID          string   `json:"id"`
	Host        string   `json:"host"`
	CapturedAt  string   `json:"capturedAt"`
	Image       string   `json:"image"`
	ImageID     string   `json:"imageId"`
	RepoDigests []string `json:"repoDigests"`
	// Architecture is the image's, as Docker reports it (amd64, arm64…).
	Architecture string            `json:"architecture"`
	Consistency  string            `json:"consistency"`
	Running      bool              `json:"running"`
	Mounts       []ManifestMount   `json:"mounts"`
	Networks     []string          `json:"networks"`
	Compose      *ManifestCompose  `json:"compose,omitempty"`
	ImageFile    string            `json:"imageFile,omitempty"`
	Labels       map[string]string `json:"labels"`
	// Inspect is the container's docker inspect document, as Docker gave it.
	Inspect json.RawMessage `json:"inspect"`
}

// ManifestMount is one of a container's mounts. Data says its contents are
// in the snapshot at SnapshotPath; mounts that are not data (sockets,
// devices, single special files, tmpfs) are kept as they were.
type ManifestMount struct {
	Type         string `json:"type"`
	Name         string `json:"name,omitempty"`
	Driver       string `json:"driver,omitempty"`
	Source       string `json:"source"`
	Destination  string `json:"destination"`
	ReadOnly     bool   `json:"readOnly"`
	Data         bool   `json:"data"`
	SnapshotPath string `json:"snapshotPath,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// ManifestCompose is the Compose project a container belongs to, from its
// labels, and where its files are in the snapshot.
type ManifestCompose struct {
	Project     string   `json:"project"`
	Service     string   `json:"service"`
	WorkingDir  string   `json:"workingDir"`
	ConfigFiles []string `json:"configFiles"`
	// Staged maps each saved file's original path to its snapshot path.
	Staged map[string]string `json:"staged"`
}

// MachineManifest is what a machine capture records to rebuild the server.
type MachineManifest struct {
	Version    int    `json:"version"`
	Capture    string `json:"capture"`
	Host       string `json:"host"`
	Hostname   string `json:"hostname"`
	CapturedAt string `json:"capturedAt"`
	Mode       string `json:"mode"`
	// Root is where the server's / is in the snapshot (/ or the agent's
	// host root, such as /host).
	Root     string         `json:"root"`
	Boot     string         `json:"boot"`
	Loader   string         `json:"loader"`
	Kernel   string         `json:"kernel"`
	OS       string         `json:"os"`
	Disks    []MachineDisk  `json:"disks"`
	Mounts   []MachineMount `json:"mounts"`
	LVM      []MachineVG    `json:"lvm"`
	Fstab    string         `json:"fstab"`
	Identity string         `json:"identity"`
	// Unsupported lists why a bare-metal restore cannot rebuild this
	// layout (its files still restore one by one).
	Unsupported []string `json:"unsupported"`
	// Images are block mode's device images: device to snapshot path.
	Images map[string]string `json:"images,omitempty"`
}

// MachineDisk is a disk with its partition table (sfdisk --dump) and
// partitions.
type MachineDisk struct {
	Path       string             `json:"path"`
	Size       int64              `json:"size"`
	Model      string             `json:"model"`
	Serial     string             `json:"serial"`
	Table      string             `json:"table"`
	Dump       string             `json:"dump"`
	Partitions []MachinePartition `json:"partitions"`
}

// MachinePartition is a partition, or an LVM logical volume, with its file
// system.
type MachinePartition struct {
	Path       string `json:"path"`
	Number     int    `json:"number"`
	Size       int64  `json:"size"`
	FSType     string `json:"fstype"`
	UUID       string `json:"uuid"`
	Label      string `json:"label"`
	Mountpoint string `json:"mountpoint"`
}

// MachineMount is a file system the capture saved.
type MachineMount struct {
	Device     string `json:"device"`
	Mountpoint string `json:"mountpoint"`
	FSType     string `json:"fstype"`
}

// MachineVG is an LVM volume group: its physical volumes (device and UUID),
// logical volumes and vgcfgbackup text.
type MachineVG struct {
	Name   string             `json:"name"`
	PVs    []MachinePV        `json:"pvs"`
	LVs    []MachinePartition `json:"lvs"`
	Backup string             `json:"backup"`
}

// MachinePV is an LVM physical volume.
type MachinePV struct {
	Device string `json:"device"`
	UUID   string `json:"uuid"`
}

// BackupContainerRestore restores a container capture: Snapshot (its data
// snapshot) with the manifest at Manifest, and the image from ImageSnapshot
// when there is one. Mode alongside creates it under Name with new volumes
// and bind data under BindRoot; replace (same server) stops the original,
// renames it and takes its name. Test restores it into temporary volumes
// with no network, checks it runs for Window seconds, and removes it.
type BackupContainerRestore struct {
	Snapshot      string `json:"snapshot"`
	Manifest      string `json:"manifest"`
	ImageSnapshot string `json:"imageSnapshot,omitempty"`
	Name          string `json:"name"`
	Mode          string `json:"mode"`
	BindRoot      string `json:"bindRoot,omitempty"`
	// Suffix names new volumes <volume>-restored-<suffix>.
	Suffix    string `json:"suffix"`
	DropPorts bool   `json:"dropPorts,omitempty"`
	Start     bool   `json:"start,omitempty"`
	DryRun    bool   `json:"dryRun,omitempty"`
	Test      bool   `json:"test,omitempty"`
	Window    int    `json:"window,omitempty"`
}

// ContainerRestorePlan is what a container restore does on the server.
type ContainerRestorePlan struct {
	Name     string                 `json:"name"`
	Mode     string                 `json:"mode"`
	Image    ContainerPlanImage     `json:"image"`
	Volumes  []ContainerPlanVolume  `json:"volumes"`
	Binds    []ContainerPlanBind    `json:"binds"`
	Networks []ContainerPlanNetwork `json:"networks"`
	Ports    []string               `json:"ports"`
	// Replaces is the original container's new name in replace mode.
	Replaces  string   `json:"replaces,omitempty"`
	Conflicts []string `json:"conflicts"`
	Warnings  []string `json:"warnings"`
	Files     int64    `json:"files"`
	Bytes     int64    `json:"bytes"`
	Digest    string   `json:"digest"`
}

// ContainerPlanImage is how the image gets there: present, load (from the
// image snapshot) or pull (by digest, or by reference).
type ContainerPlanImage struct {
	Ref    string `json:"ref"`
	Action string `json:"action"`
	Pull   string `json:"pull,omitempty"`
}

// ContainerPlanVolume is a volume the restore creates and fills.
type ContainerPlanVolume struct {
	Original    string `json:"original"`
	Name        string `json:"name"`
	Destination string `json:"destination"`
	Files       int64  `json:"files"`
	Bytes       int64  `json:"bytes"`
}

// ContainerPlanBind is a bind mount: its data restored to Target, or
// passed through (Action keep) when it is not data.
type ContainerPlanBind struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Target      string `json:"target"`
	Action      string `json:"action"`
	Files       int64  `json:"files"`
	Bytes       int64  `json:"bytes"`
}

// ContainerPlanNetwork is a network the container joins, or creates.
type ContainerPlanNetwork struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

// BackupContainerRestoreResult ends a container restore's output: planned,
// restored, passed or failed (a test), or failed. Created lists what the
// restore made (to remove it after a failure), Steps what it did.
type BackupContainerRestoreResult struct {
	Status    string                `json:"status"`
	Error     string                `json:"error,omitempty"`
	Container string                `json:"container,omitempty"`
	Plan      *ContainerRestorePlan `json:"plan,omitempty"`
	Steps     []string              `json:"steps"`
	Created   []string              `json:"created"`
	CleanedUp bool                  `json:"cleanedUp,omitempty"`
	Health    string                `json:"health,omitempty"`
	Seconds   float64               `json:"seconds"`
}

// BackupMachineRestore rebuilds a machine from a capture on a server
// booted into a recovery environment: Snapshot (its files or layout
// snapshot) with the manifest at Manifest, each original disk onto the
// target disk Disks maps it to. NewIdentity removes the restored agent
// identity so the machine enrols as a new server.
type BackupMachineRestore struct {
	Snapshot    string            `json:"snapshot"`
	Manifest    string            `json:"manifest"`
	Disks       map[string]string `json:"disks"`
	NewIdentity bool              `json:"newIdentity,omitempty"`
	DryRun      bool              `json:"dryRun,omitempty"`
	// Images are block mode's device snapshots: original device to
	// snapshot ID.
	Images map[string]string `json:"images,omitempty"`
}

// MachineRestorePlan is a bare-metal restore's plan: the disks it erases
// (as the recovery server sees them now), the steps, and why it cannot run.
type MachineRestorePlan struct {
	Hostname  string          `json:"hostname"`
	Mode      string          `json:"mode"`
	Boot      string          `json:"boot"`
	Erase     []RecoveryDisk  `json:"erase"`
	Mapping   []MachineMapped `json:"mapping"`
	Steps     []string        `json:"steps"`
	Conflicts []string        `json:"conflicts"`
	Warnings  []string        `json:"warnings"`
	Digest    string          `json:"digest"`
}

// MachineMapped is one original disk and the disk it is restored onto.
type MachineMapped struct {
	Original string `json:"original"`
	Size     int64  `json:"size"`
	Target   string `json:"target"`
}

// RecoveryDisk is a disk a server sees: answered by the machine-disks
// action, for mapping a bare-metal restore.
type RecoveryDisk struct {
	Path       string   `json:"path"`
	Size       int64    `json:"size"`
	Model      string   `json:"model"`
	Serial     string   `json:"serial"`
	Partitions []string `json:"partitions"`
	Mounted    []string `json:"mounted"`
	Removable  bool     `json:"removable"`
}

// BackupMachineRestoreResult ends a machine restore's output: planned,
// restored or failed, or for a machine test passed or failed with the
// checks' problems.
type BackupMachineRestoreResult struct {
	Status   string              `json:"status"`
	Error    string              `json:"error,omitempty"`
	Plan     *MachineRestorePlan `json:"plan,omitempty"`
	Steps    []string            `json:"steps"`
	Problems []string            `json:"problems,omitempty"`
	Seconds  float64             `json:"seconds"`
}
