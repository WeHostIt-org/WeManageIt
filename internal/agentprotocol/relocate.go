package agentprotocol

import (
	"encoding/json"
	"time"
)

// StackRelocateTask moves a Stack out of the directory another tool kept
// it in, into the Server's projects directory (Relocate Stack). Task.Action
// is one of the Relocate* operations and the body a RelocateRequest. It is
// a kind of its own, so an agent predating it refuses it ("Unknown agent
// operation") before anything is stopped or copied.
const StackRelocateTask = "stack-relocate"

// Relocate operations. Preview only reads and answers with a
// RelocatePreview; the others write their progress as text.
const (
	// RelocatePreviewOp looks at both directories and the containers.
	RelocatePreviewOp = "preview"
	// RelocateCopyOp stops the project and copies its directory. When it
	// fails it starts the containers it stopped again.
	RelocateCopyOp = "copy"
	// RelocateCheckOp waits for the started containers to come up and
	// checks that none still mounts the old directory.
	RelocateCheckOp = "check"
	// RelocateRestoreOp sets the copy aside and starts the project again
	// from the old directory.
	RelocateRestoreOp = "restore"
	// RelocateRemoveOp deletes an old directory this Server recorded.
	RelocateRemoveOp = "remove"
)

// RelocateRequest is the body of a "stack-relocate" task.
type RelocateRequest struct {
	// Run identifies one relocation (its execution), so a restore only
	// undoes the copy that run made.
	Run     string `json:"run,omitempty"`
	Project string `json:"project"`
	// EnvironmentID names Core's own per-Server subdirectory of the
	// projects directory; it is empty on agents.
	EnvironmentID string `json:"environmentId,omitempty"`
	// Source is the directory Compose runs in now. RunDirectory is a Git
	// Stack's run directory, kept below the project's new directory.
	Source       string `json:"source"`
	RunDirectory string `json:"runDirectory,omitempty"`
	// Checksums compares the copy by content, not only by size.
	Checksums bool `json:"checksums,omitempty"`
	// Options are the Stack's settings (stacks.ExecutionOptions): the
	// preview reads its Compose files, a restore starts them.
	Options json.RawMessage `json:"options,omitempty"`
	// Definition is the Stack's saved Compose file, read by the preview
	// when the directory has none.
	Definition string `json:"definition,omitempty"`
	// Containers are the project's containers before the move, as the
	// preview reported them.
	Containers []RelocateContainer `json:"containers,omitempty"`
	// ComposeFiles and EnvFiles are the files those containers were created
	// from, as Compose recorded them.
	ComposeFiles []string `json:"composeFiles,omitempty"`
	EnvFiles     []string `json:"envFiles,omitempty"`
	// Stopped is set when the project is left stopped after the move.
	Stopped bool `json:"stopped,omitempty"`
}

// RelocateContainer is one container of the project.
type RelocateContainer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Service string `json:"service"`
	Running bool   `json:"running"`
}

// RelocateMount is something the project's containers mount.
type RelocateMount struct {
	// Kind is bind or volume.
	Kind string `json:"kind"`
	// Source is the path on the Server or the volume's name.
	Source   string   `json:"source"`
	Services []string `json:"services"`
}

// RelocatePreview is what a relocation would do.
type RelocatePreview struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	SizeBytes   int64  `json:"sizeBytes"`
	Files       int64  `json:"files"`
	// FreeBytes is the space free at the destination, -1 when unknown.
	FreeBytes int64 `json:"freeBytes"`
	// DowntimeSeconds is a rough estimate of how long the Stack is stopped.
	DowntimeSeconds int64               `json:"downtimeSeconds"`
	Containers      []RelocateContainer `json:"containers"`
	// Moves are relative bind mounts, whose data moves with the directory;
	// Stays are absolute bind mounts and named volumes, which do not move.
	Moves []RelocateMount `json:"moves"`
	Stays []RelocateMount `json:"stays"`
	// Blockers are why it cannot run; Warnings do not stop it.
	Blockers     []string `json:"blockers"`
	Warnings     []string `json:"warnings"`
	ComposeFiles []string `json:"composeFiles"`
	EnvFiles     []string `json:"envFiles"`
}

// RelocateRecord is what the Server remembers of one move, so it removes
// only a directory it moved a Stack out of itself.
type RelocateRecord struct {
	Run  string    `json:"run"`
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}
