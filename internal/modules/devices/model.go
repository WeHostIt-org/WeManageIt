// Package devices manages the computers behind agents, servers and
// workstations alike (docs/DEVICES.md): what they are, which policies they
// keep, how they are patched in order, how somebody is helped at their
// screen, and what Inventory records about buying and retiring them.
//
// It runs nothing on a device by itself. Updates go through the package
// plans of the Hosts module, scripts through Actions and their approvals,
// and terminals through Terminals. Remote assistance starts only when the
// person at the device says yes, and the agent, not Core, asks.
package devices

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// Module is device management. Its functions reach the modules that do the
// work; server.go sets them, and a nil one leaves its feature out.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Clock func() time.Time

	// Ask sends a device command to an agent and reads its answer into out.
	Ask func(ctx context.Context, device, command string, args, out any) error
	// Online, Asleep and Wake are the agent's connection.
	Online func(ctx context.Context, device string) bool
	Asleep func(ctx context.Context, device string) bool
	Wake   func(ctx context.Context, device string) error
	// Install makes a one-use install command that enrols one device.
	Install func(ctx context.Context, actor platform.User, in InstallAsk) (InstallCommand, error)

	// Groups lists the Fleet groups that can hold devices, with who is in
	// them.
	Groups func(ctx context.Context) ([]Group, error)
	// Drift is each device's open differences from its approved compliance
	// baseline, and when it was last compared.
	Drift func(ctx context.Context) (map[string]Drift, error)
	// Script reads an Action that runs on Server hosts, and how its deployed
	// version last ran on each device; RunScript runs it on some.
	Script    func(ctx context.Context, action string) (Script, error)
	RunScript func(ctx context.Context, u platform.User, action string, devices []string) (string, error)
	// Patch checks a device's updates and queues a reviewed update of them;
	// PatchState follows it.
	Patch      func(ctx context.Context, u platform.User, device string, in PatchAsk) (PatchStarted, error)
	PatchState func(ctx context.Context, run string) (status, message string, err error)

	// OpenApproval asks for the approval of a patch run; StepUp requires a
	// recent sign-in and answers the request when there is none.
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	StepUp       func(w http.ResponseWriter, r *http.Request) bool
	// May says whether somebody still manages a device, for the live check of
	// a shared screen; Records whether Remote Access records every session
	// on it.
	May     func(ctx context.Context, u platform.User, device string) bool
	Records func(ctx context.Context, u platform.User, device string) (bool, error)
	// Close ends an assistance session's open viewer.
	Close func(ctx context.Context, session, reason string)
	// Gateway says why graphical sessions cannot open here, or "".
	Gateway func(ctx context.Context) string
	// Personal ends and cancels what the other modules have running or
	// waiting for a device that became personal. They refuse new work for
	// it by themselves.
	Personal func(ctx context.Context, device string) error
	// busy bounds the devices asked at once.
	busy chan struct{}
}

// InstallAsk is what a device's install command turns on.
type InstallAsk struct {
	Name     string
	Windows  bool
	Profile  string
	Hours    int
	Tags     []string
	Core     string
	Updates  bool
	Scripts  bool
	Terminal bool
	Assist   bool
	// Shares are what a workstation may report beyond the basics.
	Shares []string
}

// InstallCommand is the answer: the command holds a one-use code.
type InstallCommand struct {
	KeyID     string    `json:"keyId"`
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Code and Installers are for the Windows installer (MSI).
	Code       string            `json:"code,omitempty"`
	Installers map[string]string `json:"installers,omitempty"`
}

// Group is a Fleet group as devices use it.
type Group struct {
	ID      string
	Name    string
	Devices []string
}

// Drift is how far a device is from its approved baseline.
type Drift struct {
	Open int
	At   time.Time
}

// Script is an Action placed on Server hosts.
type Script struct {
	ID      string
	Name    string
	Version int
	// Runs is the last run of the deployed version by device.
	Runs map[string]ScriptRun
}

type ScriptRun struct {
	Status string
	Reason string
	At     time.Time
	// Rejected is whether somebody refused to approve this version there.
	Rejected bool
}

// PatchAsk is how a patch run updates one device.
type PatchAsk struct {
	SecurityOnly bool
	Restart      string
	ProcedureID  string
	Reason       string
}

// PatchStarted is a queued update, or UpToDate when nothing was pending.
type PatchStarted struct {
	Run      string
	UpToDate bool
	Packages int
}

const schemaV1 = `CREATE TABLE device_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 self_service boolean NOT NULL DEFAULT false,code_hours integer NOT NULL DEFAULT 24 CHECK(code_hours BETWEEN 1 AND 168),
 inventory_hours integer NOT NULL DEFAULT 24 CHECK(inventory_hours BETWEEN 1 AND 168),
 assist boolean NOT NULL DEFAULT false,assist_control boolean NOT NULL DEFAULT false,
 assist_recording text NOT NULL DEFAULT 'optional' CHECK(assist_recording IN ('never','optional','always')),
 assist_minutes integer NOT NULL DEFAULT 30 CHECK(assist_minutes BETWEEN 5 AND 240),
 consent_seconds integer NOT NULL DEFAULT 60 CHECK(consent_seconds BETWEEN 15 AND 300),
 approve_patches boolean NOT NULL DEFAULT true,warranty_days integer NOT NULL DEFAULT 90 CHECK(warranty_days BETWEEN 1 AND 730),
 version integer NOT NULL DEFAULT 1);
INSERT INTO device_settings DEFAULT VALUES;
CREATE TABLE devices(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 ownership text NOT NULL DEFAULT 'company' CHECK(ownership IN ('company','personal')),
 user_id uuid REFERENCES users(id) ON DELETE SET NULL,location text NOT NULL DEFAULT '',
 os_family text NOT NULL DEFAULT '',inventory jsonb,inventory_at timestamptz,capabilities jsonb,
 tried_at timestamptz,wanted_at timestamptz,problem text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
CREATE INDEX devices_user ON devices(user_id);
CREATE TABLE device_codes(key_id uuid PRIMARY KEY REFERENCES agent_keys(id) ON DELETE CASCADE,user_id uuid REFERENCES users(id) ON DELETE CASCADE,
 created_by text NOT NULL,ownership text NOT NULL,location text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE device_group_settings(group_id uuid PRIMARY KEY REFERENCES fleet_groups(id) ON DELETE CASCADE,
 windows jsonb NOT NULL DEFAULT '[]',version integer NOT NULL DEFAULT 1,updated_by text NOT NULL DEFAULT '');
CREATE TABLE device_policies(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',
 kind text NOT NULL CHECK(kind IN ('software','security','baseline','script')),group_ids uuid[] NOT NULL DEFAULT '{}',
 spec jsonb NOT NULL DEFAULT '{}',enabled boolean NOT NULL DEFAULT true,version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '',updated_by_id uuid);
CREATE TABLE device_policy_results(policy_id uuid NOT NULL REFERENCES device_policies(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL CHECK(state IN ('compliant','violation','unknown','not-applicable')),findings jsonb NOT NULL DEFAULT '[]',
 since timestamptz NOT NULL DEFAULT now(),checked_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(policy_id,environment_id));
CREATE INDEX device_policy_results_device ON device_policy_results(environment_id);
CREATE TABLE device_patch_runs(id uuid PRIMARY KEY,name text NOT NULL,status text NOT NULL CHECK(status IN ('approval','active','succeeded','failed','stopped','rejected','expired')),
 options jsonb NOT NULL,approval_id text NOT NULL DEFAULT '',requested_by text NOT NULL,requested_by_id uuid,
 created_at timestamptz NOT NULL,ends_at timestamptz NOT NULL,finished_at timestamptz,message text NOT NULL DEFAULT '');
CREATE INDEX device_patch_runs_active ON device_patch_runs(status) WHERE status IN ('approval','active');
CREATE TABLE device_patch_targets(run_id uuid NOT NULL REFERENCES device_patch_runs(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,name text NOT NULL,group_id uuid NOT NULL,stage integer NOT NULL,position integer NOT NULL,
 status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','starting','running','succeeded','failed','skipped','cancelled')),
 package_run text NOT NULL DEFAULT '',packages integer NOT NULL DEFAULT 0,message text NOT NULL DEFAULT '',changed_at timestamptz NOT NULL,
 PRIMARY KEY(run_id,environment_id));
CREATE INDEX device_patch_targets_device ON device_patch_targets(environment_id);
CREATE TABLE device_assist(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 requested_by text NOT NULL,requested_by_id uuid NOT NULL,reason text NOT NULL,control boolean NOT NULL,recorded boolean NOT NULL,
 status text NOT NULL CHECK(status IN ('asking','active','declined','ended','failed')),
 person text NOT NULL DEFAULT '',port integer NOT NULL DEFAULT 0,secret text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,answered_at timestamptz,ends_at timestamptz,ended_at timestamptz,message text NOT NULL DEFAULT '');
CREATE INDEX device_assist_device ON device_assist(environment_id,created_at DESC);
CREATE UNIQUE INDEX device_assist_open ON device_assist(environment_id) WHERE status IN ('asking','active');`

// schemaV2 adds who decides when Windows updates: what a group wants, and
// what its devices last took on.
const schemaV2 = `ALTER TABLE device_group_settings ADD COLUMN updates_by text NOT NULL DEFAULT 'windows' CHECK(updates_by IN ('windows','core'));
ALTER TABLE devices ADD COLUMN updates_by text NOT NULL DEFAULT 'windows' CHECK(updates_by IN ('windows','core')),
 ADD COLUMN updates_problem text NOT NULL DEFAULT '',ADD COLUMN updates_tried_at timestamptz;`

var migrations = []string{schemaV1, schemaV2}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.devices.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='devices' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, sql); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('devices',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, busy: make(chan struct{}, 8)}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Clock != nil {
		return m.Clock().UTC()
	}
	return time.Now().UTC()
}

// Register adds the routes. The API contract asks for any signed-in person
// on what is decided per device here (reach).
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/devices", m.serveList)
	mux.HandleFunc("GET /api/devices/{id}", m.serveOne)
	mux.HandleFunc("PUT /api/devices/{id}", m.serveUpdate)
	mux.HandleFunc("POST /api/devices/{id}/refresh", m.serveRefresh)
	mux.HandleFunc("GET /api/devices/windows/{id}/updates", m.serveWindowsUpdates)
	mux.HandleFunc("GET /api/devices/windows/{id}/live/{what}", m.serveLive)
	mux.HandleFunc("POST /api/devices/windows/{id}/live/{what}", m.changeLive)
	mux.HandleFunc("GET /api/devices/settings", m.serveSettings)
	mux.HandleFunc("PUT /api/devices/settings", m.saveSettings)
	mux.HandleFunc("GET /api/devices/codes", m.serveCodes)
	mux.HandleFunc("POST /api/devices/codes", m.createCode)
	mux.HandleFunc("DELETE /api/devices/codes/{id}", m.revokeCode)
	mux.HandleFunc("GET /api/devices/groups", m.serveGroups)
	mux.HandleFunc("PUT /api/devices/groups/{id}", m.saveGroup)
	mux.HandleFunc("GET /api/devices/policies", m.servePolicies)
	mux.HandleFunc("POST /api/devices/policies", m.savePolicy)
	mux.HandleFunc("GET /api/devices/policies/{id}", m.servePolicy)
	mux.HandleFunc("PUT /api/devices/policies/{id}", m.savePolicy)
	mux.HandleFunc("DELETE /api/devices/policies/{id}", m.removePolicy)
	mux.HandleFunc("POST /api/devices/policies/{id}/run", m.runPolicy)
	mux.HandleFunc("GET /api/devices/patch-runs", m.servePatchRuns)
	mux.HandleFunc("POST /api/devices/patch-runs", m.createPatchRun)
	mux.HandleFunc("POST /api/devices/patch-runs/preview", m.previewPatchRun)
	mux.HandleFunc("GET /api/devices/patch-runs/{id}", m.servePatchRun)
	mux.HandleFunc("POST /api/devices/patch-runs/{id}/stop", m.stopPatchRun)
	mux.HandleFunc("GET /api/devices/assets", m.serveAssets)
	mux.HandleFunc("POST /api/devices/{id}/assist", m.askAssist)
	mux.HandleFunc("GET /api/devices/assist/{session}", m.serveAssist)
	mux.HandleFunc("POST /api/devices/assist/{session}/end", m.endAssist)
}

// problem is an answer the caller can act on.
type problem struct {
	status int
	text   string
}

func (p *problem) Error() string { return p.text }

func bad(format string, a ...any) error {
	return &problem{status: 400, text: fmt.Sprintf(format, a...)}
}
func clash(format string, a ...any) error {
	return &problem{status: 409, text: fmt.Sprintf(format, a...)}
}

var (
	errMissing = &problem{status: 404, text: "Device not found"}
	errGone    = &problem{status: 404, text: "It no longer exists"}
	errStale   = &problem{status: 409, text: "It changed since you opened it. Reload it and try again"}
)

func answer(w http.ResponseWriter, err error) {
	var p *problem
	switch {
	case errors.As(err, &p):
		platform.Error(w, p.status, p.text)
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, errGone.text)
	default:
		platform.Error(w, 500, "Devices could not be read or saved")
	}
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// clean makes one line of what somebody typed or a device reported:
// control and bidirectional characters go, and it is cut to size.
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError || r == '\n' || r == '\t' || r == '\r':
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	for utf8.RuneCountInString(s) > max {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

// Settings are the choices for every device.
type Settings struct {
	// SelfService lets people who are not administrators make an install
	// code for their own device; it still waits for approval.
	SelfService    bool `json:"selfService"`
	CodeHours      int  `json:"codeHours"`
	InventoryHours int  `json:"inventoryHours"`
	// Assist turns remote assistance on; AssistControl lets it use the mouse
	// and keyboard, not just look.
	Assist          bool   `json:"assist"`
	AssistControl   bool   `json:"assistControl"`
	AssistRecording string `json:"assistRecording"`
	AssistMinutes   int    `json:"assistMinutes"`
	ConsentSeconds  int    `json:"consentSeconds"`
	ApprovePatches  bool   `json:"approvePatches"`
	WarrantyDays    int    `json:"warrantyDays"`
	Version         int    `json:"version"`
	// GatewayProblem is why a shared screen cannot open here yet.
	GatewayProblem string `json:"gatewayProblem"`
	// Approvals says whether this edition can ask for approvals.
	Approvals bool `json:"approvals"`
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT self_service,code_hours,inventory_hours,assist,assist_control,assist_recording,assist_minutes,consent_seconds,approve_patches,warranty_days,version FROM device_settings`).
		Scan(&s.SelfService, &s.CodeHours, &s.InventoryHours, &s.Assist, &s.AssistControl, &s.AssistRecording, &s.AssistMinutes, &s.ConsentSeconds, &s.ApprovePatches, &s.WarrantyDays, &s.Version)
	s.Approvals = m.OpenApproval != nil
	return s, err
}

func (m *Module) serveSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	if m.Gateway != nil && platform.CurrentUser(r).Role == "admin" {
		s.GatewayProblem = m.Gateway(r.Context())
	}
	platform.JSON(w, 200, s)
}

// SettingsInput replaces the settings of the version read.
type SettingsInput struct {
	SelfService     bool   `json:"selfService"`
	CodeHours       int    `json:"codeHours"`
	InventoryHours  int    `json:"inventoryHours"`
	Assist          bool   `json:"assist"`
	AssistControl   bool   `json:"assistControl"`
	AssistRecording string `json:"assistRecording"`
	AssistMinutes   int    `json:"assistMinutes"`
	ConsentSeconds  int    `json:"consentSeconds"`
	ApprovePatches  bool   `json:"approvePatches"`
	WarrantyDays    int    `json:"warrantyDays"`
	Version         int    `json:"version"`
}

func (in SettingsInput) check() error {
	switch {
	case in.CodeHours < 1 || in.CodeHours > 168:
		return bad("An install code lasts 1 to 168 hours")
	case in.InventoryHours < 1 || in.InventoryHours > 168:
		return bad("Read the inventory every 1 to 168 hours")
	case !slices.Contains([]string{"never", "optional", "always"}, in.AssistRecording):
		return bad("Record sessions never, optionally or always")
	case in.AssistMinutes < 5 || in.AssistMinutes > agentprotocol.MaxAssistMinutes:
		return bad("A session lasts 5 to 240 minutes")
	case in.ConsentSeconds < agentprotocol.MinAssistConsent || in.ConsentSeconds > agentprotocol.MaxAssistConsent:
		return bad("Wait 15 to 300 seconds for an answer")
	case in.WarrantyDays < 1 || in.WarrantyDays > 730:
		return bad("Report warranties that end within 1 to 730 days")
	}
	return nil
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		answer(w, err)
		return
	}
	before, err := m.settings(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	// Loosening a protection needs a recent sign-in.
	loosens := in.Assist && !before.Assist || in.AssistControl && !before.AssistControl || before.ApprovePatches && !in.ApprovePatches ||
		in.SelfService && !before.SelfService || before.AssistRecording == "always" && in.AssistRecording != "always"
	if loosens && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE device_settings SET self_service=$1,code_hours=$2,inventory_hours=$3,assist=$4,assist_control=$5,assist_recording=$6,assist_minutes=$7,consent_seconds=$8,approve_patches=$9,warranty_days=$10,version=version+1 WHERE version=$11`,
		in.SelfService, in.CodeHours, in.InventoryHours, in.Assist, in.AssistControl, in.AssistRecording, in.AssistMinutes, in.ConsentSeconds, in.ApprovePatches, in.WarrantyDays, in.Version)
	if err == nil && tag.RowsAffected() == 0 {
		err = errStale
	}
	if err != nil {
		answer(w, err)
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "device.settings", "devices", "success", in))
	if before.Assist && !in.Assist {
		m.endAll(r.Context(), "Remote assistance was turned off")
	}
	m.serveSettings(w, r)
}

// GroupView is a Fleet group with its patch windows.
type GroupView struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Devices   int                  `json:"devices"`
	Pending   int                  `json:"pending"`
	Violation int                  `json:"violation"`
	Windows   []maintenance.Window `json:"windows"`
	Open      bool                 `json:"open"`
	Next      *time.Time           `json:"next"`
	// UpdatesBy is who decides when its Windows devices install updates:
	// windows, by their own schedule, or core, through patch runs.
	UpdatesBy string `json:"updatesBy"`
	Version   int    `json:"version"`
	members   []string
}

// groups lists the groups with the devices the caller reaches; all of them
// for see nil.
func (m *Module) groups(ctx context.Context, see func(string) bool) ([]GroupView, error) {
	out := []GroupView{}
	if m.Groups == nil {
		return out, nil
	}
	list, err := m.Groups(ctx)
	if err != nil {
		return nil, err
	}
	type saved struct {
		ID        string
		Windows   []maintenance.Window
		UpdatesBy string
		Version   int
	}
	rows, err := m.DB.Query(ctx, `SELECT group_id::text,windows,updates_by,version FROM device_group_settings`)
	if err != nil {
		return nil, err
	}
	have, err := pgx.CollectRows(rows, pgx.RowToStructByPos[saved])
	if err != nil {
		return nil, err
	}
	windows := map[string]saved{}
	for _, s := range have {
		windows[s.ID] = s
	}
	for _, g := range list {
		v := GroupView{ID: g.ID, Name: g.Name, Windows: windows[g.ID].Windows, Version: windows[g.ID].Version, UpdatesBy: cmp.Or(windows[g.ID].UpdatesBy, agentprotocol.UpdatesByWindows), members: []string{}}
		for _, d := range g.Devices {
			if see == nil || see(d) {
				v.members = append(v.members, d)
			}
		}
		// Somebody who reaches none of its devices does not learn its name.
		if see != nil && len(v.members) == 0 && len(g.Devices) > 0 {
			continue
		}
		if v.Windows == nil {
			v.Windows = []maintenance.Window{}
		}
		v.Devices = len(v.members)
		v.Open, v.Next = maintenance.Open(v.Windows, m.now())
		if len(v.Windows) == 0 {
			v.Open = true
		}
		out = append(out, v)
	}
	return out, nil
}

// reach is what the caller may do with a device: read it, or write to it.
func reach(r *http.Request, level string) func(string) bool {
	if platform.CurrentUser(r).Role == "admin" {
		return func(string) bool { return true }
	}
	may := platform.Reaching(r, level)
	return func(id string) bool { return may("server", id) }
}

func (m *Module) serveGroups(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	see := reach(r, "read")
	if platform.CurrentUser(r).Role == "admin" {
		see = nil
	}
	out, err := m.groups(ctx, see)
	if err != nil {
		answer(w, err)
		return
	}
	for i := range out {
		if err := m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM host_update_checks c WHERE c.environment_id::text=ANY($1) AND jsonb_array_length(COALESCE(NULLIF(c.result->'updates','null'::jsonb),'[]'::jsonb))>0),
 (SELECT count(DISTINCT p.environment_id) FROM device_policy_results p WHERE p.environment_id::text=ANY($1) AND p.state='violation')`, out[i].members).Scan(&out[i].Pending, &out[i].Violation); err != nil {
			answer(w, err)
			return
		}
	}
	platform.JSON(w, 200, out)
}

// GroupInput sets when a group's devices may be patched.
type GroupInput struct {
	Windows []maintenance.Window `json:"windows"`
	// UpdatesBy is who decides when its Windows devices install updates;
	// empty keeps what is set.
	UpdatesBy string `json:"updatesBy"`
	Version   int    `json:"version"`
}

func (m *Module) saveGroup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in GroupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	if in.Windows == nil {
		in.Windows = []maintenance.Window{}
	}
	if err := maintenance.Validate(in.Windows); err != nil {
		answer(w, bad("%s", err))
		return
	}
	if in.UpdatesBy != "" && in.UpdatesBy != agentprotocol.UpdatesByWindows && in.UpdatesBy != agentprotocol.UpdatesByCore {
		answer(w, bad("Windows or WeManageIt decides when updates install"))
		return
	}
	raw, _ := json.Marshal(in.Windows)
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO device_group_settings(group_id,windows,updated_by,updates_by) SELECT id,$2::jsonb,$3,COALESCE(NULLIF($5,''),'windows') FROM fleet_groups WHERE id=$1::uuid AND $4=0
 ON CONFLICT(group_id) DO NOTHING`, id, string(raw), platform.CurrentUser(r).Username, in.Version, in.UpdatesBy)
	if err == nil && tag.RowsAffected() == 0 {
		tag, err = m.DB.Exec(r.Context(), `UPDATE device_group_settings SET windows=$2::jsonb,updated_by=$3,updates_by=COALESCE(NULLIF($5,''),updates_by),version=version+1 WHERE group_id=$1::uuid AND version=$4`, id, string(raw), platform.CurrentUser(r).Username, in.Version, in.UpdatesBy)
		if err == nil && tag.RowsAffected() == 0 {
			err = errStale
		}
	}
	if err != nil {
		answer(w, err)
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "device.group.windows", "fleet-group:"+id, "success", map[string]any{"windows": in.Windows, "updatesBy": in.UpdatesBy}))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
