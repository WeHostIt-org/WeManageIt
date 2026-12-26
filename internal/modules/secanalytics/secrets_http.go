package secanalytics

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretscan"
)

func (m *Module) registerSecrets(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-scanning", m.secretOverview)
	mux.HandleFunc("GET /api/secret-scanning/findings", m.listSecrets)
	mux.HandleFunc("POST /api/secret-scanning/findings/{id}/status", m.setSecretStatus)
	mux.HandleFunc("GET /api/secret-scanning/settings", m.getSecretSettings)
	mux.HandleFunc("PUT /api/secret-scanning/settings", m.saveSecretSettings)
}

// mayTriage says whether a person may mark secret findings resolved or
// false positives: administrators, operators, and holders of the Detection
// rules or Security analysis right. Each finding also needs read access to
// its Server.
func (m *Module) mayTriage(ctx context.Context, u platform.User) bool {
	role := u.Role
	if d, ok := platform.DelegationFrom(ctx); ok {
		role = d.Role
	}
	if role == "admin" || role == "operator" {
		return true
	}
	return m.HasRight != nil && (m.HasRight(ctx, u.ID, ManageRight) || m.HasRight(ctx, u.ID, "security.analyze"))
}

// SecretScanState is how the scanner's last scan went.
type SecretScanState struct {
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	Lines     int        `json:"lines"`
	Found     int        `json:"found"`
	TookMs    int64      `json:"tookMs"`
	Note      string     `json:"note"`
}

// SecretOverview is the Secret Scanning page's summary, in the reader's
// scope.
type SecretOverview struct {
	Enabled      bool `json:"enabled"`
	MaskAtIngest bool `json:"maskAtIngest"`
	// Inventory: it also looks for the values Core keeps.
	Inventory bool `json:"inventory"`
	// Available is false where the edition keeps no Observe logs.
	Available     bool              `json:"available"`
	Open          int               `json:"open"`
	New24h        int               `json:"new24h"`
	Resolved      int               `json:"resolved"`
	FalsePositive int               `json:"falsePositives"`
	ByKind        []SecretKindCount `json:"byKind"`
	Kinds         []SecretKindCount `json:"kinds"`
	Scan          SecretScanState   `json:"scan"`
	CanTriage     bool              `json:"canTriage"`
	CanSettings   bool              `json:"canSettings"`
}

func (m *Module) secretOverview(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read secret findings")
		return
	}
	s, err := m.secretSettings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read secret findings")
		return
	}
	o := SecretOverview{Enabled: s.Enabled, MaskAtIngest: s.MaskAtIngest, Inventory: s.Inventory, Available: m.Logs != nil, CanTriage: m.mayTriage(ctx, u), CanSettings: realAdmin(ctx, u), Kinds: []SecretKindCount{}}
	if o.Open, o.New24h, o.Resolved, o.FalsePositive, o.ByKind, err = m.secretCounts(ctx, sc); err != nil {
		platform.Error(w, 500, "Could not read secret findings")
		return
	}
	for _, k := range append(slices.Clone(secretscan.Kinds), secretscan.Inventory) {
		o.Kinds = append(o.Kinds, SecretKindCount{Kind: k, Label: secretscan.Label(k)})
	}
	m.mu.Lock()
	if m.secrets != nil {
		o.Scan = SecretScanState{LastRunAt: m.secrets.lastRun, Lines: m.secrets.lines, Found: m.secrets.found, TookMs: m.secrets.tookMs, Note: m.secrets.note}
	}
	m.mu.Unlock()
	platform.JSON(w, 200, o)
}

func (m *Module) listSecrets(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read secret findings")
		return
	}
	q := r.URL.Query()
	f := secretFilter{scope: sc, Status: q.Get("status"), Kind: q.Get("kind"), Env: q.Get("server")}
	if f.Status == "" {
		f.Status = "open"
	}
	if f.Status != "all" && f.Status != "open" && f.Status != "resolved" && f.Status != "false_positive" {
		platform.Error(w, 400, "status is open, resolved, false_positive or all")
		return
	}
	if f.Kind != "" && f.Kind != secretscan.Inventory && !contains(secretscan.Kinds, f.Kind) {
		platform.Error(w, 400, "Unknown kind")
		return
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	out, err := m.querySecrets(ctx, f)
	if err != nil {
		platform.Error(w, 500, "Could not read secret findings")
		return
	}
	platform.JSON(w, 200, out)
}

// SecretStatusInput marks a finding.
type SecretStatusInput struct {
	// Status is open, resolved (the secret was rotated) or false_positive.
	Status string `json:"status"`
	Note   string `json:"note"`
}

func (m *Module) setSecretStatus(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayTriage(ctx, u) {
		platform.Error(w, 403, "Marking secret findings needs an operator, the Detection Rules or Security Analysis right, or an administrator")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		platform.Error(w, 404, "No such finding")
		return
	}
	var in SecretStatusInput
	if !decode(w, r, 8<<10, &in) {
		return
	}
	in.Note = strings.TrimSpace(search0(in.Note))
	switch {
	case in.Status != "open" && in.Status != "resolved" && in.Status != "false_positive":
		platform.Error(w, 400, "status is open, resolved or false_positive")
		return
	case len(in.Note) > 500:
		platform.Error(w, 400, "A note is at most 500 characters")
		return
	}
	in.Note = redactNote(in.Note)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not mark the finding")
		return
	}
	list, err := m.querySecrets(ctx, secretFilter{scope: sc, Status: "all", ID: id, Limit: 1})
	if err != nil {
		platform.Error(w, 500, "Could not mark the finding")
		return
	}
	if len(list) == 0 {
		platform.Error(w, 404, "No such finding")
		return
	}
	f := list[0]
	// Marking a finding changes it: the right alone is not enough, the
	// person also needs write access to its Server (a finding of no Server
	// is for administrators).
	if !realAdmin(ctx, u) && (f.EnvironmentID == "" || !m.mayChangeServer(ctx, u, f.EnvironmentID)) {
		platform.Error(w, 403, "Marking this finding needs write access to its Server")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not mark the finding")
		return
	}
	defer tx.Rollback(ctx)
	now := m.now()
	var key string
	if err = tx.QueryRow(ctx, `UPDATE sec_secret_findings SET status=$2,note=$3,status_by=$4,status_at=$5,updated_at=$5 WHERE id=$1 RETURNING alert_key`,
		id, in.Status, in.Note, actor(u), now).Scan(&key); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "No such finding")
			return
		}
		platform.Error(w, 500, "Could not mark the finding")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "secrets.finding.status", strconv.FormatInt(id, 10), "success",
		map[string]any{"status": f.Status}, map[string]any{"status": in.Status, "note": in.Note, "kind": f.Kind, "server": f.Server}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not mark the finding")
		return
	}
	if in.Status != "open" && key != "" && m.Resolve != nil {
		why := "Marked resolved by " + actor(u)
		if in.Status == "false_positive" {
			why = "Marked a false positive by " + actor(u)
		}
		_ = m.Resolve(context.WithoutCancel(ctx), key, why)
	}
	f.Status, f.Note, f.StatusBy, f.StatusAt = in.Status, in.Note, actor(u), &now
	platform.JSON(w, 200, f)
}

func (m *Module) getSecretSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.secretSettings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secret scanning settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSecretSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SecretSettings
	if !decode(w, r, 8<<10, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the secret scanning settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secanalytics.secrets.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the secret scanning settings")
		return
	}
	before, err := m.secretSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the secret scanning settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The secret scanning settings changed since you opened them; reload and try again")
		return
	}
	// The scan then opens every secret, so a right alone does not turn it on.
	if in.Inventory && !before.Inventory && !realAdmin(ctx, platform.CurrentUser(r)) {
		platform.Error(w, 403, "Looking for the inventory's secrets needs an administrator in their own right")
		return
	}
	in.Version++
	if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, secretSettingsKey, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the secret scanning settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "secrets.settings", secretSettingsKey, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the secret scanning settings")
		return
	}
	m.forgetMask()
	platform.JSON(w, 200, in)
}
