// Package proxmox discovers Proxmox VE clusters' nodes, virtual machines,
// LXC containers and storage through scoped API tokens.
package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/terminal"
)

const schema = `CREATE TABLE IF NOT EXISTS proxmox_integrations(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,token_id text NOT NULL,
 token_secret text NOT NULL,fingerprint text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),
 discovered_at timestamptz,inventory jsonb,last_error text NOT NULL DEFAULT '');`

// Module integrates Proxmox VE clusters.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Perf, when set, keeps clusters' read answers for pages for a few
	// seconds (docs/PERFORMANCE.md).
	Perf *perfcache.Layer
	// Guest updates: Jobs runs them; BackupGate judges a linked server's
	// backups; PackageCheck, PackageUpgrade and Reachable act through the
	// WeManageIt agent in a guest (its environment).
	Jobs           *jobs.Module
	BackupGate     func(ctx context.Context, environmentID, kind, target string) (passed, blocked bool, message string, err error)
	PackageCheck   func(ctx context.Context, environmentID string) (family string, pending []string, rebootRequired bool, err error)
	PackageUpgrade func(ctx context.Context, environmentID, family string, packages []string, out io.Writer) error
	Reachable      func(ctx context.Context, environmentID string) bool
	// Alert raises (raise) or resolves a cluster's health alert by key;
	// OpenAlerts lists the open alerts whose keys start with a prefix.
	Alert      func(ctx context.Context, key, cluster, name, level, title, message string, raise bool) error
	OpenAlerts func(ctx context.Context, prefix string) ([]string, error)
	// Now, Poll and HealthClient are replaced in tests; PollEvery is how
	// often clusters are polled and Tick how often that is checked.
	Now          func() time.Time
	Poll         time.Duration
	HealthClient *http.Client
	PollEvery    time.Duration
	Tick         time.Duration
	alerts       alertState
	// Proxmox Backup Server (pbs*.go). Relay reaches a server through a
	// Server's agent; Recent asks for a recent sign-in; ChangeGate asks
	// the Change Calendar; EventAlert raises or resolves an event's alert
	// and FireEvent starts the triggers and Flows listening for it, both
	// under the retired plugin's names so they keep working.
	Relay  func(ctx context.Context, environmentID, method, target string, header http.Header, body []byte) (*http.Response, error)
	Recent func(w http.ResponseWriter, r *http.Request) bool
	// ServerTerminalAllowed applies a Server's terminal restrictions to a
	// console its agent opens.
	ServerTerminalAllowed func(ctx context.Context, serverID string) error
	ChangeGate            func(ctx context.Context, u platform.User, kind, label string) error
	EventAlert            func(ctx context.Context, key, kind, level, title, message string, raise bool) error
	FireEvent             func(ctx context.Context, e PBSFired) (int, error)
	// PBSPollEvery is how often each backup server's health is read.
	PBSPollEvery time.Duration
	// Provisioning (provision.go, bootstrap.go, create.go). Hooks are the
	// Core-side steps other modules offer, by key. HostRun runs a shell
	// script as root through a Server's agent (Host Scripts) and HostAgent
	// says whether a Server's agent can run them.
	Hooks map[string]StepHook
	// WindowsInstall makes a one-use install command of the agent for a new
	// Windows guest (windowsguest.go).
	WindowsInstall func(ctx context.Context, actor platform.User, name string) (string, error)
	HostRun        func(ctx context.Context, serverID, script string, timeoutSeconds int) (exit int, output string, err error)
	// OpenTerminal makes a console a WeManageIt terminal session (the
	// terminals module's Adopt); HostTerminal opens a command in a terminal
	// through a Server's agent, as root on the host.
	// DecommissionSources are what other Core modules register for the
	// decommission checklist and the orphan scan. Plugins cannot register
	// one yet: no plugin API reaches this list.
	DecommissionSources []DecomSource
	OpenTerminal        func(r *http.Request, name, via, serverID string, backend terminal.Session, check func(ctx context.Context) error) (any, error)
	HostTerminal        func(ctx context.Context, serverID string, command []string, cols, rows int) (terminal.Session, error)
	HostAgent           func(ctx context.Context, serverID string) bool
	// CanExecute says whether a person may run things on a Server, for a
	// backup server reached through its agent. ScopeOf and ExplicitScopes
	// check an API key's scopes against a route the request did not come
	// in on (the retired plugin's call route).
	// GitCopy commits files (paths below dir) to a Git repository and
	// returns the commit; SignIns hands Proxmox sign-in events to the
	// firewall's security events.
	GitCopy func(ctx context.Context, repositoryID, dir string, files map[string][]byte, message string) (string, error)
	SignIns func(ctx context.Context, cluster string, events []SignInEvent) error
	// CoreAddresses are Core's own addresses: sign-ins from them make no
	// events.
	CoreAddresses func(ctx context.Context) []netip.Addr
	CanExecute    func(ctx context.Context, userID, kind, id string) bool
	// ProbeTimeout bounds each new connection the firewall's dead-man
	// switch opens to a node (5 seconds when 0).
	ProbeTimeout   time.Duration
	ScopeOf        func(method, path string) string
	ExplicitScopes []string
	// Phase 6 (metrics.go, monitor.go, capacity.go). History writes
	// samples to Observe's metrics store; NodeCosts reads each node's
	// monthly cost from the costs module (display currency, micro-units).
	History   func(ctx context.Context, b ingest.Batch) error
	NodeCosts func(ctx context.Context, cluster string, month time.Time) (costs map[string]int64, currency string, err error)
	metrics   metricState
	// Expose (expose.go): Publishers and PublishCall reach the reverse
	// proxy plugins; HoldsRight checks a person's own rights; MayDeclare and
	// DeclareIntent are Network Paths' intent checks and records.
	Publishers    func(ctx context.Context) ([]Publisher, error)
	PublishCall   func(ctx context.Context, plugin, conn, which string, args map[string]any) (json.RawMessage, error)
	HoldsRight    func(ctx context.Context, userID, right string) bool
	MayDeclare    func(ctx context.Context, u platform.User, env string) bool
	DeclareIntent func(ctx context.Context, by, byID, env, proto string, port int, intent, note string, keep bool) (bool, error)
	// ActiveUser is a person as they are now (false when not active), for
	// requests applied later; PublicURL is WeManageIt's own address, never
	// a name to publish. exposeScan is when exposures were last checked
	// against their guests (Unix seconds).
	ActiveUser func(ctx context.Context, userID string) (platform.User, bool)
	// WithdrawIntent removes an intent an exposure declared, when it still
	// says what it declared (Network Paths).
	WithdrawIntent func(ctx context.Context, by, byID, env, proto string, port int, intent, note, declaredBy string) (bool, error)
	PublicURL      func(ctx context.Context) string
	exposeScan     atomic.Int64
	// recheck spaces out Check Now on the node checks, per cluster.
	recheck monitorState
	monitor monitorState
}

// Integration is a Proxmox VE cluster WeManageIt reads with an API token.
// The token's secret is write-only.
type Integration struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	URL          string     `json:"url"`
	TokenID      string     `json:"tokenId"`
	Fingerprint  string     `json:"fingerprint"`
	Version      int        `json:"version"`
	DiscoveredAt *time.Time `json:"discoveredAt"`
	Error        string     `json:"error"`
	Nodes        int        `json:"nodes"`
	Guests       int        `json:"guests"`
	// HeaderNames are the custom headers sent to the cluster; their values
	// are never returned.
	HeaderNames []string `json:"headerNames"`
}

// IntegrationInput adds or changes an integration. TokenID is
// user@realm!name; an empty TokenSecret keeps the saved one. Fingerprint
// pins the cluster's TLS certificate (SHA-256) when it is self-signed.
// Headers replaces the custom headers (headers.go); without it they stay.
type IntegrationInput struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	TokenID     string `json:"tokenId"`
	TokenSecret string `json:"tokenSecret"`
	Fingerprint string `json:"fingerprint"`
	Version     int    `json:"version"`

	Headers *[]HeaderInput `json:"headers,omitempty"`
}

// Inventory is what discovery found.
type Inventory struct {
	Nodes        []Node    `json:"nodes"`
	Guests       []Guest   `json:"guests"`
	Storage      []Storage `json:"storage"`
	DiscoveredAt time.Time `json:"discoveredAt"`
}

// Node is a cluster node and its use.
type Node struct {
	Name   string  `json:"name"`
	Status string  `json:"status"`
	CPU    float64 `json:"cpu"`
	MaxCPU int     `json:"maxCpu"`
	Mem    int64   `json:"mem"`
	MaxMem int64   `json:"maxMem"`
	Uptime int64   `json:"uptime"`
}

// Guest is a virtual machine (qemu) or LXC container (lxc), its status and
// use, and the storage volumes it lives on.
type Guest struct {
	VMID     int     `json:"vmid"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Node     string  `json:"node"`
	Status   string  `json:"status"`
	Template bool    `json:"template"`
	CPU      float64 `json:"cpu"`
	MaxCPU   int     `json:"maxCpu"`
	Mem      int64   `json:"mem"`
	MaxMem   int64   `json:"maxMem"`
	Disk     int64   `json:"disk"`
	MaxDisk  int64   `json:"maxDisk"`
	Uptime   int64   `json:"uptime"`
	// NetIn, NetOut, DiskRead and DiskWrite are Proxmox's byte counters
	// since the guest started; metrics.go turns them into rates.
	NetIn     int64 `json:"netIn,omitempty"`
	NetOut    int64 `json:"netOut,omitempty"`
	DiskRead  int64 `json:"diskRead,omitempty"`
	DiskWrite int64 `json:"diskWrite,omitempty"`
	// Created is a template's creation time (its meta ctime), for the
	// template age alert.
	Created  int64    `json:"created,omitempty"`
	Tags     []string `json:"tags"`
	Volumes  []Volume `json:"volumes"`
	ConfigOK bool     `json:"configOk"`
	// OnBoot and Startup are Proxmox's start-on-boot flag and its
	// startup setting (order=,up=,down=), read with the configuration.
	OnBoot  bool   `json:"onBoot,omitempty"`
	Startup string `json:"startup,omitempty"`
	// SMBIOSUUID (virtual machines) and MACs come from the guest's
	// configuration, for the inventory's correlation.
	SMBIOSUUID string   `json:"smbiosUuid,omitempty"`
	MACs       []string `json:"macs,omitempty"`
	// Bridges are the bridges its network cards use; NICFirewall says
	// whether every card has the Proxmox firewall on (Network Paths).
	Bridges     []string `json:"bridges,omitempty"`
	NICFirewall bool     `json:"nicFirewall,omitempty"`
}

// guestMAC finds a NIC's address in a net<N> value such as
// "virtio=BC:24:11:AA:BB:CC,bridge=vmbr0" or (LXC) "name=eth0,hwaddr=â€¦".
var guestMAC = regexp.MustCompile(`(?i)(?:^|,)(?:[a-z0-9]+|hwaddr)=([0-9a-f]{2}(?::[0-9a-f]{2}){5})(?:,|$)`)

// guestIdentity reads a guest configuration's SMBIOS UUID and NIC
// addresses.
func guestIdentity(config map[string]any) (string, []string) {
	uuid := ""
	if s, _ := config["smbios1"].(string); s != "" {
		for _, part := range strings.Split(s, ",") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(part), "uuid="); ok {
				uuid = strings.ToLower(v)
			}
		}
	}
	macs := []string{}
	keys := make([]string, 0, len(config))
	for k := range config {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !strings.HasPrefix(k, "net") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimPrefix(k, "net")); err != nil {
			continue
		}
		value, _ := config[k].(string)
		if m := guestMAC.FindStringSubmatch(value); m != nil {
			macs = append(macs, strings.ToLower(m[1]))
		}
	}
	return uuid, macs
}

// Volume is a guest's disk or mount point on a storage.
type Volume struct {
	Key     string `json:"key"`
	Storage string `json:"storage"`
	Volume  string `json:"volume"`
	Size    string `json:"size"`
}

// Storage is a storage on a node, its use, and the guests with volumes on
// it.
type Storage struct {
	Name    string `json:"name"`
	Node    string `json:"node"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Status  string `json:"status"`
	Shared  bool   `json:"shared"`
	Used    int64  `json:"used"`
	Total   int64  `json:"total"`
	Guests  []int  `json:"guests"`
}

var (
	tokenPattern       = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+![A-Za-z0-9._-]+$`)
	fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	diskKey            = regexp.MustCompile(`^(ide|sata|scsi|virtio|unused|mp)\d+$|^(efidisk0|tpmstate0|rootfs)$`)
)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.proxmox.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+headerSchema+updateSchema+backupSchema+operateSchema+pbsSchema+provisionSchema+bootstrapSchema+addressSchema+createSchema+guestSchema+startSchema+firewallSchema+adminSchema+hostBackupSchema+signInSchema+pveHookSchema+nodeIdentitySchema+monitorSchema+exposeSchema+snapshotSpaceSchema); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox", m.list)
	mux.HandleFunc("POST /api/proxmox", m.save)
	mux.HandleFunc("PUT /api/proxmox/{id}", m.save)
	mux.HandleFunc("DELETE /api/proxmox/{id}", m.remove)
	mux.HandleFunc("POST /api/proxmox/{id}/discover", m.discover)
	mux.HandleFunc("GET /api/proxmox/{id}/inventory", m.inventory)
	mux.HandleFunc("GET /api/proxmox/{id}/update-plans", m.plans)
	mux.HandleFunc("POST /api/proxmox/{id}/update-plans", m.createPlan)
	mux.HandleFunc("POST /api/proxmox-update-plans/{id}/decision", m.decide)
	mux.HandleFunc("POST /api/proxmox-update-plans/{id}/run", m.runPlan)
	mux.HandleFunc("GET /api/proxmox-updates/settings", m.getUpdateSettings)
	mux.HandleFunc("PUT /api/proxmox-updates/settings", m.saveUpdateSettings)
	mux.HandleFunc("GET /api/proxmox/{id}/backups", m.archives)
	mux.HandleFunc("POST /api/proxmox/{id}/backups", m.backupGuest)
	mux.HandleFunc("POST /api/proxmox/{id}/backups/restore", m.restoreArchive)
	mux.HandleFunc("POST /api/proxmox/{id}/backups/verify", m.verifyArchive)
	m.registerOperate(mux)
	m.registerExpose(mux)
	if m.Jobs != nil {
		m.Jobs.Handle("proxmox.update", m.runUpdate)
		for _, kind := range []string{"proxmox.backup", "proxmox.restore", "proxmox.verify"} {
			m.Jobs.Handle(kind, m.runBackupOp)
		}
	}
}

// RegisterBackups adds the clusters' list and their vzdump backups alone,
// for an edition with backups but not the Proxmox area (WeRecoverIt).
func (m *Module) RegisterBackups(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox", m.list)
	mux.HandleFunc("GET /api/proxmox/{id}/inventory", m.inventory)
	mux.HandleFunc("GET /api/proxmox/{id}/backups", m.archives)
	mux.HandleFunc("POST /api/proxmox/{id}/backups", m.backupGuest)
	mux.HandleFunc("POST /api/proxmox/{id}/backups/restore", m.restoreArchive)
	mux.HandleFunc("POST /api/proxmox/{id}/backups/verify", m.verifyArchive)
}

// normalizeFingerprint accepts a SHA-256 fingerprint with or without
// colons, in either case.
func normalizeFingerprint(f string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(f), ":", ""))
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,url,token_id,fingerprint,version,discovered_at,last_error,
 COALESCE(jsonb_array_length(inventory->'nodes'),0),COALESCE(jsonb_array_length(inventory->'guests'),0),header_names FROM proxmox_integrations ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load Proxmox integrations")
		return
	}
	defer rows.Close()
	out := []Integration{}
	for rows.Next() {
		var i Integration
		if err := rows.Scan(&i.ID, &i.Name, &i.URL, &i.TokenID, &i.Fingerprint, &i.Version, &i.DiscoveredAt, &i.Error, &i.Nodes, &i.Guests, &i.HeaderNames); err != nil {
			platform.Error(w, 500, "Could not load Proxmox integrations")
			return
		}
		out = append(out, i)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in IntegrationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.TokenID = strings.TrimSpace(in.Name), strings.TrimSpace(in.TokenID)
	in.Fingerprint = normalizeFingerprint(in.Fingerprint)
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(in.URL), "/"))
	switch {
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Use a name up to 80 characters")
		return
	case err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		platform.Error(w, 400, "Enter the cluster's address, such as https://pve.example.org:8006")
		return
	case !tokenPattern.MatchString(in.TokenID):
		platform.Error(w, 400, "Enter the API token ID as user@realm!name, such as wemanageit@pve!discovery")
		return
	case in.Fingerprint != "" && !fingerprintPattern.MatchString(in.Fingerprint):
		platform.Error(w, 400, "Enter the certificate's SHA-256 fingerprint, 64 hexadecimal digits (colons allowed)")
		return
	case len(in.TokenSecret) > 512 || strings.ContainsAny(in.TokenSecret, "\x00\r\n"):
		platform.Error(w, 400, "Enter the token's secret as Proxmox shows it")
		return
	}
	address := u.Scheme + "://" + u.Host
	id := r.PathValue("id")
	version := 1
	// A new address or pin drops the saved secret, so a token is never sent
	// somewhere it was not entered for; it needs a recent sign-in and is
	// audited with the old and new values.
	changes := map[string]any{"url": address, "fingerprint": in.Fingerprint, "tokenId": in.TokenID}
	headers, savedHeaders := []HeaderInput{}, ""
	if id == "" && in.Headers != nil {
		if headers, err = mergeHeaders(*in.Headers, nil, false); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if len(headers) > 0 {
			changes["headerNames"] = headerNames(headers)
		}
	}
	if id != "" {
		var oldURL, oldPin, oldToken string
		if m.DB.QueryRow(r.Context(), `SELECT url,fingerprint,token_id,headers FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&oldURL, &oldPin, &oldToken, &savedHeaders) != nil {
			platform.Error(w, 404, "Integration not found")
			return
		}
		changes = map[string]any{}
		for _, c := range [][3]string{{"url", oldURL, address}, {"fingerprint", oldPin, in.Fingerprint}, {"tokenId", oldToken, in.TokenID}} {
			if c[1] != c[2] {
				changes[c[0]] = map[string]string{"old": c[1], "new": c[2]}
			}
		}
		moved := oldURL != address || oldPin != in.Fingerprint
		saved, err := m.openHeaders(savedHeaders)
		if err != nil && (in.Headers == nil || moved) {
			// Values that cannot be read any more can still be replaced.
			platform.Error(w, 500, err.Error())
			return
		}
		given := []HeaderInput{}
		if in.Headers != nil {
			given = *in.Headers
		} else {
			for _, n := range headerNames(saved) {
				given = append(given, HeaderInput{Name: n})
			}
		}
		if headers, err = mergeHeaders(given, saved, moved); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if !slices.Equal(saved, headers) {
			// Names only: values are secrets.
			changes["headerNames"] = map[string][]string{"old": headerNames(saved), "new": headerNames(headers)}
		}
		if moved {
			if in.TokenSecret == "" {
				platform.Error(w, 400, "The address or the fingerprint changed: enter the token's secret again")
				return
			}
			if m.Recent != nil && !m.Recent(w, r) {
				return
			}
		}
	}
	if id == "" {
		if in.TokenSecret == "" {
			platform.Error(w, 400, "Enter the token's secret")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO proxmox_integrations(id,name,url,token_id,token_secret,fingerprint,headers,header_names) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.Name, address, in.TokenID, m.Vault.Seal(in.TokenSecret), in.Fingerprint, m.sealHeaders(headers), headerNames(headers))
	} else {
		secret := ""
		if in.TokenSecret != "" {
			secret = m.Vault.Seal(in.TokenSecret)
		}
		err = m.DB.QueryRow(r.Context(), `UPDATE proxmox_integrations SET name=$3,url=$4,token_id=$5,token_secret=CASE WHEN $6='' THEN token_secret ELSE $6 END,fingerprint=$7,
 headers=$8,header_names=$9,version=version+1 WHERE id::text=$1 AND version=$2 RETURNING version`, id, in.Version, in.Name, address, in.TokenID, secret, in.Fingerprint, m.sealHeaders(headers), headerNames(headers)).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This integration changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "proxmox_integrations_name_key") {
			platform.Error(w, 409, "Another integration already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the integration")
		return
	}
	// Answers read with the previous token or address are not served.
	m.Perf.Forget(r.Context(), perfcache.Proxmox, Scope(id))
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "proxmox.save", id, "success", map[string]any{"changes": changes}))
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM proxmox_integrations WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Integration not found")
		return
	}
	forgetTransport("pve:" + r.PathValue("id"))
	m.forgetGuests(r.Context(), r.PathValue("id"), 0)
	// Per-process state about the cluster goes with it.
	m.metrics.forget(r.PathValue("id"))
	m.monitor.forget(r.PathValue("id"))
	m.recheck.forget(r.PathValue("id"))
	m.Perf.Forget(r.Context(), perfcache.Proxmox, Scope(r.PathValue("id")))
	platform.Audit(m.DB, r, "proxmox.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Client reads a cluster's API with its token.
type Client struct {
	base, token string
	http        *http.Client
	// id is the integration; cache, when set, keeps its read answers for
	// pages (docs/PERFORMANCE.md). version names the credential and address
	// the client uses, so answers read with an earlier token are not
	// served.
	id, version string
	cache       *perfcache.Layer
}

// Scope is the performance layer's scope of an integration's answers.
func Scope(id string) string { return "pve:" + id }

// credentialVersion names the token and address an answer was read with,
// without holding them: a hash of the sealed secret and the rest.
func credentialVersion(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:8])
}

// Connect makes a client for an integration.
func (m *Module) Connect(ctx context.Context, id string) (*Client, string, error) {
	var name, address, tokenID, sealed, fingerprint, sealedHeaders string
	if m.DB.QueryRow(ctx, `SELECT name,url,token_id,token_secret,fingerprint,headers FROM proxmox_integrations WHERE id::text=$1`, id).
		Scan(&name, &address, &tokenID, &sealed, &fingerprint, &sealedHeaders) != nil {
		return nil, "", errors.New("Integration not found")
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, "", errors.New("Could not decrypt the token's secret")
	}
	headers, err := m.openHeaders(sealedHeaders)
	if err != nil {
		return nil, "", err
	}
	return &Client{base: address, token: "PVEAPIToken=" + tokenID + "=" + secret, id: id, cache: m.Perf, version: credentialVersion(address, tokenID, sealed, fingerprint, sealedHeaders),
		// Every connection passes the outbound address guard (transport.go):
		// the address an administrator typed may be private, cloud
		// metadata never.
		http: &http.Client{Timeout: 30 * time.Second, Transport: withHeaders(sharedTransport("pve:"+id, address, fingerprint, "The cluster's certificate does not match the pinned fingerprint"), address, headers),
			CheckRedirect: noRedirect}}, name, nil
}

// noRedirect answers a redirect as it is: Proxmox sends none, and following
// one could repeat a request, with its token, somewhere else.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Delete removes something through an API path, reading the answer's
// data (often a task's UPID) into out when it is not nil.
func (c *Client) Delete(ctx context.Context, p string, out any) error {
	return c.change(ctx, "DELETE", p, nil, out)
}

// Get reads an API path (below /api2/json) into out's data. A page's read
// may be answered from the cache for a few seconds (docs/PERFORMANCE.md),
// except a task's progress and what an operation needs current.
func (c *Client) Get(ctx context.Context, p string, out any) error {
	if c.cache == nil || !cacheablePath(p) {
		if c.cache == nil || !taskStatus(p) {
			return c.do(ctx, "GET", p, nil, out)
		}
		// A task that finished changed the cluster (a guest started, a
		// backup made): the next page reads it live.
		var data json.RawMessage
		if err := c.do(ctx, "GET", p, nil, &data); err != nil {
			return err
		}
		var st struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(data, &st) == nil && st.Status == "stopped" {
			c.cache.Forget(ctx, perfcache.Proxmox, Scope(c.id))
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(data, out)
	}
	raw, err := c.cache.Remember(ctx, perfcache.Proxmox, Scope(c.id), []string{c.version, p}, func(ctx context.Context) ([]byte, error) {
		var data json.RawMessage
		if err := c.do(ctx, "GET", p, nil, &data); err != nil {
			return nil, err
		}
		return data, nil
	})
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// cacheablePath reports whether a read may be cached: not a task's status
// or log, a guest agent command's status, the next free ID or a migration
// check, which follow an operation as it runs.
// taskStatus reports whether p reads a task's status.
func taskStatus(p string) bool {
	return strings.Contains(p, "/tasks/") && strings.HasSuffix(strings.SplitN(p, "?", 2)[0], "/status")
}

func cacheablePath(p string) bool {
	for _, live := range []string{"/tasks/", "exec-status", "/cluster/nextid", "/migrate"} {
		if strings.Contains(p, live) {
			return false
		}
	}
	return true
}

// Post changes something through an API path with form values, reading
// the answer's data (often a task's UPID) into out when it is not nil.
func (c *Client) Post(ctx context.Context, p string, form url.Values, out any) error {
	return c.change(ctx, "POST", p, form, out)
}

// change sends a change and forgets the integration's cached answers, so
// the next page shows what it did.
func (c *Client) change(ctx context.Context, method, p string, form url.Values, out any) error {
	err := c.do(ctx, method, p, form, out)
	if c.cache != nil {
		c.cache.Forget(ctx, perfcache.Proxmox, Scope(c.id))
	}
	return err
}

func (c *Client) do(ctx context.Context, method, p string, form url.Values, out any) error {
	_, err := c.doFull(ctx, method, p, form, out)
	return err
}

// GetChanges reads an API path like Get, and also the answer's changes
// attribute: the diff Proxmox gives next to a node's pending network.
func (c *Client) GetChanges(ctx context.Context, p string, out any) (string, error) {
	return c.doFull(ctx, "GET", p, nil, out)
}

func (c *Client) doFull(ctx context.Context, method, p string, form url.Values, out any) (string, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api2/json"+p, body)
	if err != nil {
		return "", err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Authorization", c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	switch {
	case res.StatusCode == 401:
		return "", errors.New("Proxmox refused the token; check its ID and secret")
	case res.StatusCode == 403 && method != "GET":
		return "", fmt.Errorf("The token may not change %s; give it the update roles in docs/PROXMOX.md", p)
	case res.StatusCode == 403:
		return "", fmt.Errorf("The token may not read %s; give it the PVEAuditor role on /", p)
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return "", fmt.Errorf("The cluster's address answered %s with a redirect, which WeManageIt does not follow; enter the address the cluster itself answers at", p)
	case res.StatusCode != 200:
		return "", fmt.Errorf("Proxmox answered %s for %s%s", res.Status, p, pveReason(res, raw))
	}
	var envelope struct {
		Data    json.RawMessage
		Changes any `json:"changes"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return "", errors.New("Proxmox answered in a form WeManageIt does not read")
	}
	changes, _ := envelope.Changes.(string)
	if out == nil {
		return changes, nil
	}
	return changes, json.Unmarshal(envelope.Data, out)
}

// pveReason reads why Proxmox refused a request, as ": reason" or "":
// the status line's own reason phrase when it says more than the
// standard text, and the body's message and per-parameter errors. Only
// what Proxmox wrote is used, never the request; it is bounded and kept
// to one line of plain text.
func pveReason(res *http.Response, raw []byte) string {
	parts := []string{}
	add := func(s string) {
		s = cleanText(s)
		if s != "" && !slices.Contains(parts, s) {
			parts = append(parts, s)
		}
	}
	if code, phrase, ok := strings.Cut(res.Status, " "); ok && code == strconv.Itoa(res.StatusCode) && !strings.EqualFold(strings.TrimSpace(phrase), http.StatusText(res.StatusCode)) {
		add(phrase)
	}
	var body struct {
		Message string         `json:"message"`
		Errors  map[string]any `json:"errors"`
	}
	if json.Unmarshal(raw, &body) == nil {
		add(body.Message)
		keys := make([]string, 0, len(body.Errors))
		for k := range body.Errors {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(k + ": " + fmt.Sprint(body.Errors[k]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return ": " + truncate(strings.Join(parts, "; "), 500)
}

// cleanText keeps text from another system to one line of printable
// characters, with runs of space folded.
func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// number reads Proxmox's numbers, which are sometimes strings.
type number float64

func (n *number) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	*n = number(f)
	return err
}

// Discover reads a cluster's inventory.
func (c *Client) Discover(ctx context.Context) (Inventory, error) {
	return c.discoverWith(ctx, nil)
}

// discoverWith reads a cluster's inventory; reuse fills a guest from what
// is already known and returns true, sparing its configuration's read.
func (c *Client) discoverWith(ctx context.Context, reuse func(*Guest) bool) (Inventory, error) {
	inv := Inventory{Nodes: []Node{}, Guests: []Guest{}, Storage: []Storage{}, DiscoveredAt: time.Now().UTC()}
	var resources []struct {
		Type     string `json:"type"`
		Node     string `json:"node"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Storage  string `json:"storage"`
		Plugin   string `json:"plugintype"`
		Content  string `json:"content"`
		Tags     string `json:"tags"`
		VMID     number `json:"vmid"`
		Template number `json:"template"`
		Shared   number `json:"shared"`
		CPU      number `json:"cpu"`
		MaxCPU   number `json:"maxcpu"`
		Mem      number `json:"mem"`
		MaxMem   number `json:"maxmem"`
		Disk     number `json:"disk"`
		MaxDisk  number `json:"maxdisk"`
		Uptime   number `json:"uptime"`
		NetIn    number `json:"netin"`
		NetOut   number `json:"netout"`
		DiskRead number `json:"diskread"`
		DiskWr   number `json:"diskwrite"`
	}
	if err := c.Get(ctx, "/cluster/resources", &resources); err != nil {
		return inv, err
	}
	for _, r := range resources {
		switch r.Type {
		case "node":
			inv.Nodes = append(inv.Nodes, Node{Name: r.Node, Status: r.Status, CPU: float64(r.CPU), MaxCPU: int(r.MaxCPU), Mem: int64(r.Mem), MaxMem: int64(r.MaxMem), Uptime: int64(r.Uptime)})
		case "qemu", "lxc":
			g := Guest{VMID: int(r.VMID), Name: r.Name, Type: r.Type, Node: r.Node, Status: r.Status, Template: r.Template == 1, CPU: float64(r.CPU), MaxCPU: int(r.MaxCPU),
				Mem: int64(r.Mem), MaxMem: int64(r.MaxMem), Disk: int64(r.Disk), MaxDisk: int64(r.MaxDisk), Uptime: int64(r.Uptime), Tags: []string{}, Volumes: []Volume{},
				NetIn: int64(r.NetIn), NetOut: int64(r.NetOut), DiskRead: int64(r.DiskRead), DiskWrite: int64(r.DiskWr)}
			for _, t := range strings.FieldsFunc(r.Tags, func(c rune) bool { return c == ';' || c == ',' || c == ' ' }) {
				g.Tags = append(g.Tags, t)
			}
			inv.Guests = append(inv.Guests, g)
		case "storage":
			inv.Storage = append(inv.Storage, Storage{Name: r.Storage, Node: r.Node, Type: r.Plugin, Content: r.Content, Status: r.Status, Shared: r.Shared == 1,
				Used: int64(r.Disk), Total: int64(r.MaxDisk), Guests: []int{}})
		}
	}
	// Each guest's disks and mount points tie it to storage.
	for i := range inv.Guests {
		g := &inv.Guests[i]
		if reuse != nil && reuse(g) {
			continue
		}
		var config map[string]any
		if err := c.Get(ctx, fmt.Sprintf("/nodes/%s/%s/%d/config", url.PathEscape(g.Node), g.Type, g.VMID), &config); err != nil {
			continue
		}
		g.ConfigOK = true
		keys := []string{}
		for k := range config {
			if diskKey.MatchString(k) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			value, _ := config[k].(string)
			if v, ok := parseVolume(k, value); ok {
				g.Volumes = append(g.Volumes, v)
			}
		}
		// The SMBIOS UUID and NIC addresses identify the guest to the
		// inventory, which merges it with the server its agent reports.
		g.SMBIOSUUID, g.MACs = guestIdentity(config)
		g.OnBoot = fmt.Sprint(config["onboot"]) == "1"
		g.Created = metaCreated(config)
		g.Bridges, g.NICFirewall = guestBridges(config)
		if s, ok := config["startup"].(string); ok && len(s) <= 200 {
			g.Startup = s
		}
	}
	for i := range inv.Storage {
		s := &inv.Storage[i]
		for _, g := range inv.Guests {
			for _, v := range g.Volumes {
				// Shared storage serves every node; local storage its own.
				if v.Storage == s.Name && (s.Shared || g.Node == s.Node) && !contains(s.Guests, g.VMID) {
					s.Guests = append(s.Guests, g.VMID)
				}
			}
		}
	}
	sort.Slice(inv.Guests, func(i, j int) bool { return inv.Guests[i].VMID < inv.Guests[j].VMID })
	sort.Slice(inv.Nodes, func(i, j int) bool { return inv.Nodes[i].Name < inv.Nodes[j].Name })
	sort.Slice(inv.Storage, func(i, j int) bool {
		return inv.Storage[i].Node+"/"+inv.Storage[i].Name < inv.Storage[j].Node+"/"+inv.Storage[j].Name
	})
	return inv, nil
}

func contains(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

// parseVolume reads a disk or mount point setting such as
// "local-lvm:vm-100-disk-0,size=32G": CD-ROMs and passthrough disks are not
// storage volumes.
func parseVolume(key, value string) (Volume, bool) {
	parts := strings.Split(value, ",")
	first := parts[0]
	if strings.HasPrefix(first, "volume=") {
		first = strings.TrimPrefix(first, "volume=")
	}
	storage, volume, ok := strings.Cut(first, ":")
	if !ok || storage == "" || strings.HasPrefix(storage, "/") || first == "none" {
		return Volume{}, false
	}
	v := Volume{Key: key, Storage: storage, Volume: volume}
	for _, p := range parts[1:] {
		if name, val, ok := strings.Cut(p, "="); ok {
			switch name {
			case "size":
				v.Size = val
			case "media":
				if val == "cdrom" {
					return Volume{}, false
				}
			}
		}
	}
	return v, true
}

// discover reads the cluster's inventory, configurations and health now
// and keeps them.
func (m *Module) discover(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	inv, err := m.PollCluster(ctx, r.PathValue("id"), true)
	switch {
	case err != nil && err.Error() == "Integration not found":
		platform.Error(w, 404, err.Error())
	case err != nil && err.Error() == "Could not keep the inventory":
		platform.Error(w, 500, err.Error())
	case err != nil:
		platform.Error(w, 502, "Could not read the cluster: "+err.Error())
	default:
		platform.JSON(w, 200, inv)
	}
}

// Inventory is the last discovered inventory of an integration.
func (m *Module) Inventory(ctx context.Context, id string) (Inventory, error) {
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT inventory FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&raw); err != nil {
		return Inventory{}, errors.New("Integration not found")
	}
	var inv Inventory
	if raw == nil || json.Unmarshal(raw, &inv) != nil {
		return Inventory{}, errors.New("Discover the cluster first")
	}
	return inv, nil
}

func (m *Module) inventory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	inv, err := m.Inventory(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, inv)
}
