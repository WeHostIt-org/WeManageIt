package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

func init() { registerNode(fileTransferNode{}) }

// FileTransfers copies files between shares and File Connections for the
// File Transfer node; the fileshare module provides it.
type FileTransfers interface {
	Transfer(ctx context.Context, spec TransferSpec) (TransferResult, error)
}

// TransferEnd is one end of a transfer: a share or a File Connection, and
// a folder in it.
type TransferEnd struct {
	Kind string `json:"kind"` // share or connection
	ID   string `json:"id"`
	Path string `json:"path"`
}

// TransferSpec is one transfer, run as UserID.
type TransferSpec struct {
	UserID   string
	Username string
	// FlowID and RunID name the Flow and run, for Activity and the
	// Transfer Job's recent runs.
	FlowID string
	RunID  string
	Source TransferEnd
	Target TransferEnd
	// Mode is copy, move or sync.
	Mode    string
	Include []string
	Exclude []string
	// NewerThan keeps only files modified within it; 0 keeps all.
	NewerThan time.Duration
	// LargerThan keeps only files of more than so many bytes.
	LargerThan int64
	// Overwrite is ifNewer, never or always.
	Overwrite string
	// Verify is size or sha256.
	Verify          string
	MirrorDeletions bool
	DryRun          bool
	Log             func(format string, args ...any)
}

// TransferFailure is a file that could not be transferred.
type TransferFailure struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// TransferAction is what a run did, or a dry run would do, to one file.
type TransferAction struct {
	Path   string `json:"path"`
	Action string `json:"action"` // copy, replace, move, trash
	Bytes  int64  `json:"bytes"`
}

// TransferResult counts what a transfer did.
type TransferResult struct {
	DryRun   bool              `json:"dryRun"`
	Copied   int               `json:"copied"`
	Bytes    int64             `json:"bytes"`
	Skipped  int               `json:"skipped"`
	Moved    int               `json:"moved"`
	Trashed  int               `json:"trashed"`
	Failed   int               `json:"failed"`
	Failures []TransferFailure `json:"failures"`
	// Actions lists the first 1000 files acted on (all a dry run plans).
	Actions []TransferAction `json:"actions,omitempty"`
}

const fileTransferType = "core.fileTransfer"

var (
	transferKinds     = []string{"share", "connection"}
	transferModes     = []string{"copy", "move", "sync"}
	transferOverwrite = []string{"ifNewer", "never", "always"}
	transferVerify    = []string{"sha256", "size"}
)

type fileTransferNode struct{}

func (fileTransferNode) Spec() NodeSpec {
	kinds := []Choice{{Value: "share", Label: "Share"}, {Value: "connection", Label: "File Connection"}}
	return NodeSpec{Type: fileTransferType, Version: 1, Title: "File Transfer", Group: "files", Mode: "once", Icon: "folder-sync", Docs: "flow-nodes/file-transfer.md",
		Description: "Copies, moves or syncs files between shares and File Connections, as the run's user, with filters and verification.",
		Parameters: []ParamSpec{
			{Name: "sourceKind", Label: "Source kind", Type: "options", Options: transferKinds, Default: "connection", Required: true, Choices: kinds},
			{Name: "sourceId", Label: "Source", Type: "string", Required: true, Description: "The share's or File Connection's ID."},
			{Name: "sourcePath", Label: "Source folder", Type: "string", Default: "/"},
			{Name: "targetKind", Label: "Target kind", Type: "options", Options: transferKinds, Default: "share", Required: true, Choices: kinds},
			{Name: "targetId", Label: "Target", Type: "string", Required: true, Description: "The share's or File Connection's ID."},
			{Name: "targetPath", Label: "Target folder", Type: "string", Default: "/"},
			{Name: "mode", Label: "Mode", Type: "options", Options: transferModes, Default: "copy", Required: true, Choices: []Choice{
				{Value: "copy", Label: "Copy"}, {Value: "move", Label: "Move"}, {Value: "sync", Label: "Sync"}}},
			{Name: "include", Label: "Include", Type: "string", Placeholder: "*.csv, reports/*", Description: "Patterns, separated by commas; empty includes everything."},
			{Name: "exclude", Label: "Exclude", Type: "string", Placeholder: "*.tmp", Description: "Patterns, separated by commas."},
			{Name: "newerThanDays", Label: "Only files newer than (days)", Type: "number", Default: 0, Description: "0 transfers files of any age."},
			{Name: "largerThan", Label: "Only files larger than (bytes)", Type: "number", Default: 0},
			{Name: "overwrite", Label: "When a file exists", Type: "options", Options: transferOverwrite, Default: "ifNewer", Choices: []Choice{
				{Value: "ifNewer", Label: "Replace If Newer"}, {Value: "never", Label: "Never Replace"}, {Value: "always", Label: "Always Replace"}}},
			{Name: "verify", Label: "Verify", Type: "options", Options: transferVerify, Default: "sha256", Choices: []Choice{
				{Value: "sha256", Label: "SHA-256"}, {Value: "size", Label: "Size Only"}}},
			{Name: "mirrorDeletions", Label: "Mirror deletions (sync only)", Type: "boolean", Default: false,
				Description: "Files gone from the source are moved to .wmi-trash/<date>/ on the target, never removed."},
			{Name: "dryRun", Label: "Dry run", Type: "boolean", Default: false, Description: "List what would be transferred without changing anything."},
		}}
}

func (fileTransferNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (fileTransferNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "sourceKind", transferKinds, problem)
	checkOption(n, "targetKind", transferKinds, problem)
	checkOption(n, "mode", transferModes, problem)
	checkOption(n, "overwrite", transferOverwrite, problem)
	checkOption(n, "verify", transferVerify, problem)
	required(n, problem, "sourceId", "choose the source")
	required(n, problem, "targetId", "choose the target")
}

// Run transfers once, whatever the input, and gives one item with what
// it did; failed files fail the node after the rest are transferred.
func (fileTransferNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	if c.r.m.Transfers == nil {
		return nil, errors.New("File Transfer needs File Sharing, which is unavailable")
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	spec := TransferSpecOf(p)
	spec.UserID, spec.Username = c.r.actor.ID, c.r.actor.Username
	spec.FlowID, spec.RunID = c.r.p.FlowID, c.r.id
	spec.Log = c.r.logf
	res, err := c.r.m.Transfers.Transfer(ctx, spec)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if b, err := json.Marshal(res); err != nil || json.Unmarshal(b, &out) != nil {
		return nil, errors.New("could not read the transfer's result")
	}
	if res.Failed > 0 {
		first := res.Failures[0]
		return nil, fmt.Errorf("%d file(s) failed, first %s: %s (copied %d, skipped %d)", res.Failed, first.Path, first.Error, res.Copied, res.Skipped)
	}
	return one([]Item{{JSON: out}}), nil
}

// TransferSpecOf reads a File Transfer node's parameters.
func TransferSpecOf(p map[string]any) TransferSpec {
	days := intOf(p["newerThanDays"], 0)
	return TransferSpec{
		Source:          TransferEnd{Kind: orName(str(p["sourceKind"]), "connection"), ID: strings.TrimSpace(str(p["sourceId"])), Path: orName(str(p["sourcePath"]), "/")},
		Target:          TransferEnd{Kind: orName(str(p["targetKind"]), "share"), ID: strings.TrimSpace(str(p["targetId"])), Path: orName(str(p["targetPath"]), "/")},
		Mode:            orName(str(p["mode"]), "copy"),
		Include:         SplitPatterns(str(p["include"])),
		Exclude:         SplitPatterns(str(p["exclude"])),
		NewerThan:       time.Duration(max(days, 0)) * 24 * time.Hour,
		LargerThan:      int64(max(intOf(p["largerThan"], 0), 0)),
		Overwrite:       orName(str(p["overwrite"]), "ifNewer"),
		Verify:          orName(str(p["verify"]), "sha256"),
		MirrorDeletions: boolOf(p["mirrorDeletions"], false),
		DryRun:          boolOf(p["dryRun"], false),
	}
}

// SplitPatterns splits a comma- or newline-separated list of patterns.
func SplitPatterns(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// FileTransferType is the File Transfer node's type, for Transfer Jobs.
const FileTransferType = fileTransferType

// ManagedGraph is a Flow saved for another module (Transfer Jobs): the
// caller builds the graph; SaveGraph checks and saves it as u.
type ManagedGraph struct {
	ID          string
	WorkspaceID string
	Name        string
	Description string
	Version     int
	Graph       *Graph
}

// SaveError is a SaveGraph failure the caller may show as it is.
type SaveError struct {
	Status  int
	Message string
}

func (e *SaveError) Error() string { return e.Message }

// SaveGraph creates or changes (at its current Version) a graph Flow as
// u, syncing its Schedules, and audits it as flow.create or flow.update.
func (m *Module) SaveGraph(ctx context.Context, u platform.User, g ManagedGraph) (Flow, error) {
	in := Input{WorkspaceID: g.WorkspaceID, Name: g.Name, Description: g.Description, Kind: KindGraph, Graph: g.Graph, Version: g.Version}
	f, err := m.saveFlow(ctx, in, g.ID, u)
	if err != nil {
		return f, err
	}
	action := "flow.create"
	if g.ID != "" {
		action = "flow.update"
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: f.ID, Outcome: "success", Category: "change"})
	return f, nil
}

// LoadFlow is a saved Flow.
func (m *Module) LoadFlow(ctx context.Context, id string) (Flow, error) { return m.load(ctx, "", id) }

// RunFlow starts a run of a saved Flow as u, as Run does.
func (m *Module) RunFlow(ctx context.Context, u platform.User, id string) (string, error) {
	return m.RunFlowWith(ctx, u, id, map[string]any{})
}

// RunFlowWith is RunFlow with input for the Flow.
func (m *Module) RunFlowWith(ctx context.Context, u platform.User, id string, input map[string]any) (string, error) {
	f, err := m.load(ctx, "", id)
	if err != nil {
		return "", &SaveError{Status: 404, Message: "Flow not found"}
	}
	p, err := m.planFlow(ctx, f, input, false)
	if err != nil {
		return "", &SaveError{Status: 400, Message: err.Error()}
	}
	p.Source = "run"
	j, err := m.enqueueRun(ctx, nil, u, f, p, "Flow: "+f.Name)
	if err != nil {
		return "", err
	}
	return j.ID, nil
}

// Started reads a run RunFlowWith started. Its record is written when it
// starts, so one that still waits in the queue has none yet: that answers
// a Run that is queued, not that it is gone.
func (m *Module) Started(ctx context.Context, id string) (Run, error) {
	run, err := m.Run(ctx, id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return run, err
	}
	run = Run{}
	run.JobID = id
	if err := m.DB.QueryRow(ctx, `SELECT state FROM jobs WHERE id::text=$1 AND kind='flow.run'`, id).Scan(&run.State); err != nil {
		return run, err
	}
	// It started between the two reads.
	if started, err := m.Run(ctx, id); err == nil {
		return started, nil
	}
	return run, nil
}

// RecentRuns are a Flow's latest runs that were not tests, newest first.
func (m *Module) RecentRuns(ctx context.Context, flowID string, limit int) ([]RunInfo, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+runFrom+` WHERE fr.flow_id::text=$1 AND NOT fr.test ORDER BY j.sequence DESC LIMIT $2`, flowID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunInfo{}
	for rows.Next() {
		var run RunInfo
		if err := rows.Scan(run.targets()...); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// NextRun is when a Flow's own Schedules run next, if any.
func (m *Module) NextRun(ctx context.Context, flowID string) *time.Time {
	if m.Schedules == nil {
		return nil
	}
	list, err := m.Schedules.Managed(ctx, flowID)
	if err != nil {
		return nil
	}
	var next *time.Time
	for _, s := range list {
		if s.Enabled && !s.NextRun.IsZero() && (next == nil || s.NextRun.Before(*next)) {
			t := s.NextRun
			next = &t
		}
	}
	return next
}
