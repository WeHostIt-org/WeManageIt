package procedures

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const columns = `id,name,description,version,definition,webhook,webhook_secret<>'',workspace_id,folder_id`

func scan(row pgx.Row) (Procedure, error) {
	var p Procedure
	var raw []byte
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Version, &raw, &p.Webhook, &p.HasSecret, &p.WorkspaceID, &p.FolderID)
	if err == nil {
		err = json.Unmarshal(raw, &p.Stages)
	}
	return p, err
}
func (m *Module) Register(private, public *http.ServeMux) {
	m.Jobs.Handle("procedure.run", m.execute)
	private.HandleFunc("GET /api/procedures", m.list)
	private.HandleFunc("GET /api/procedures/targets", m.listTargets)
	private.HandleFunc("POST /api/procedures", m.save)
	private.HandleFunc("PUT /api/procedures/{id}", m.save)
	private.HandleFunc("DELETE /api/procedures/{id}", m.remove)
	private.HandleFunc("POST /api/procedures/{id}/run", m.run)
	private.HandleFunc("POST /api/procedures/{id}/webhook-secret", m.rotate)
	private.HandleFunc("GET /api/procedures/runs/{id}/children", m.children)
	public.HandleFunc("POST /hooks/procedures/{id}", m.webhook)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM procedures WHERE $1='' OR workspace_id::text=$1 ORDER BY name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load procedures")
		return
	}
	defer rows.Close()
	out := []Procedure{}
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read procedure")
			return
		}
		out = append(out, p)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load procedures")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) listTargets(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.targets(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load procedure targets")
		return
	}
	platform.JSON(w, 200, m.servedTargets(out))
}
func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var p Procedure
	if !platform.Decode(w, r, &p) {
		return
	}
	if err := validate(p); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.served(p); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// A workspace developer saves through a request raised to
	// administrator; the steps' targets are checked against their own access.
	ops, err := m.operations(r.Context(), p)
	if err != nil {
		platform.Error(w, 503, "Could not load procedure targets")
		return
	}
	if err = m.mayRun(r.Context(), ops, workspaces.Caller(r.Context()).ID); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	raw, _ := json.Marshal(p.Stages)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Procedure storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	id := r.PathValue("id")
	u := platform.CurrentUser(r)
	if id == "" {
		if p.WorkspaceID == "" {
			p.WorkspaceID = workspaces.DefaultID
		} else if !workspaces.Exists(r.Context(), tx, p.WorkspaceID) {
			platform.Error(w, 400, "Choose an existing workspace")
			return
		}
		id = platform.ID()
		p, err = scan(tx.QueryRow(r.Context(), `INSERT INTO procedures(id,workspace_id,name,description,definition,webhook,owner_id) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+columns, id, p.WorkspaceID, p.Name, p.Description, raw, p.Webhook, u.ID))
	} else {
		p, err = scan(tx.QueryRow(r.Context(), `UPDATE procedures SET name=$2,description=$3,definition=$4,webhook=$5,owner_id=$6,version=version+1,updated_at=now() WHERE id=$1 AND version=$7 RETURNING `+columns, id, p.Name, p.Description, raw, p.Webhook, u.ID, p.Version))
	}
	if err != nil {
		platform.Error(w, 409, "Could not save procedure. Reload stale edits and choose a name unique in its workspace.")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'procedure.save',$2,'success')`, u.Username, id); err != nil {
		platform.Error(w, 500, "Could not audit procedure")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save procedure")
		return
	}
	platform.JSON(w, 200, p)
}
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	// Deleted Procedures go to their workspace's trash. Schedules that run
	// one keep it in place.
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Procedure storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var scheduled bool
	_ = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM schedules WHERE procedure_id::text=$1)`, r.PathValue("id")).Scan(&scheduled)
	if scheduled {
		platform.Error(w, 409, "Schedules run this Procedure; delete them first")
		return
	}
	if m.Trash != nil {
		err = m.Trash(r.Context(), tx, "procedure", r.PathValue("id"), platform.CurrentUser(r).Username)
	}
	if err != nil {
		platform.Error(w, 500, "Could not move the Procedure to the trash")
		return
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM procedures WHERE id=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 || tx.Commit(r.Context()) != nil {
		platform.Error(w, 409, "Procedure changed or was deleted; reload before deleting")
		return
	}
	platform.Audit(m.DB, r, "procedure.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	// Resolve snapshots before holding a transaction/row lock. Preparers use the pool;
	// doing this while locked can exhaust the pool under concurrent submissions.
	p, err := scan(m.DB.QueryRow(r.Context(), `SELECT `+columns+` FROM procedures WHERE id=$1 AND version=$2`, r.PathValue("id"), in.Version))
	if err != nil {
		platform.Error(w, 409, "Procedure changed or was deleted; reload before running")
		return
	}
	plan, err := m.buildPlan(r.Context(), p)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err = m.mayRun(r.Context(), plan.Operations, workspaces.Caller(r.Context()).ID, m.author(r.Context(), p.ID)); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Procedure storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	p, err = scan(tx.QueryRow(r.Context(), `SELECT `+columns+` FROM procedures WHERE id=$1 AND version=$2 FOR UPDATE`, r.PathValue("id"), in.Version))
	if err != nil {
		platform.Error(w, 409, "Procedure changed or was deleted; reload before running")
		return
	}
	j, err := m.Jobs.EnqueueTx(r.Context(), tx, platform.CurrentUser(r), "procedure.run", "procedure:"+p.ID, p.Name, plan)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	jobs.Accepted(w, j, err)
}

// author is whoever last saved a Procedure.
func (m *Module) author(ctx context.Context, id string) string {
	var owner string
	_ = m.DB.QueryRow(ctx, `SELECT owner_id::text FROM procedures WHERE id::text=$1`, id).Scan(&owner)
	return owner
}

func (m *Module) rotate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	secret := strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	tag, err := m.DB.Exec(r.Context(), `UPDATE procedures SET webhook_secret=$2 WHERE id=$1`, r.PathValue("id"), m.Vault.Seal(secret))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Procedure not found")
		return
	}
	platform.Audit(m.DB, r, "procedure.webhook.rotate", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]string{"secret": secret, "path": "/hooks/procedures/" + r.PathValue("id")})
}
func (m *Module) children(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	items, err := m.Jobs.Children(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load child executions")
		return
	}
	platform.JSON(w, 200, items)
}

// The signature binds a timestamp and delivery ID to the exact body. IDs are deduplicated transactionally.
func validSignature(secret, timestamp, delivery, signature string, body []byte, now time.Time) bool {
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || seconds < now.Unix()-300 || seconds > now.Unix()+300 || secret == "" || !uuidPattern.MatchString(delivery) {
		return false
	}
	supplied, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if err != nil || !strings.HasPrefix(signature, "sha256=") {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + delivery + "."))
	mac.Write(body)
	return hmac.Equal(supplied, mac.Sum(nil))
}
func (m *Module) webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		platform.Error(w, 413, "Webhook payload exceeds 64 KiB")
		return
	}
	initial, err := scan(m.DB.QueryRow(r.Context(), `SELECT `+columns+` FROM procedures WHERE id=$1`, r.PathValue("id")))
	if err != nil || !initial.Webhook {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	var initialEncrypted string
	if m.DB.QueryRow(r.Context(), `SELECT webhook_secret FROM procedures WHERE id=$1`, initial.ID).Scan(&initialEncrypted) != nil {
		platform.Error(w, 503, "Webhook unavailable")
		return
	}
	initialSecret, err := m.Vault.Open(initialEncrypted)
	if err != nil || !validSignature(initialSecret, r.Header.Get("X-WMI-Timestamp"), r.Header.Get("X-WMI-Delivery"), r.Header.Get("X-WMI-Signature"), body, time.Now()) {
		platform.Error(w, 401, "Invalid webhook authentication")
		return
	}
	// Keep resolution outside the transaction; revalidate everything under the lock.
	// A duplicate delivery still returns its prior job if targets have since disappeared.
	plan, planErr := m.buildPlan(r.Context(), initial)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Procedure storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	p, err := scan(tx.QueryRow(r.Context(), `SELECT `+columns+` FROM procedures WHERE id=$1 FOR UPDATE`, r.PathValue("id")))
	if err != nil || !p.Webhook {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	var encrypted, owner string
	if tx.QueryRow(r.Context(), `SELECT webhook_secret,owner_id FROM procedures WHERE id=$1`, p.ID).Scan(&encrypted, &owner) != nil {
		platform.Error(w, 503, "Webhook unavailable")
		return
	}
	secret, err := m.Vault.Open(encrypted)
	delivery := r.Header.Get("X-WMI-Delivery")
	if err != nil || !validSignature(secret, r.Header.Get("X-WMI-Timestamp"), delivery, r.Header.Get("X-WMI-Signature"), body, time.Now()) {
		platform.Error(w, 401, "Invalid webhook authentication")
		return
	}
	var u platform.User
	if tx.QueryRow(r.Context(), `SELECT id,username,role FROM users WHERE id=$1 AND role='admin' AND status='active'`, owner).Scan(&u.ID, &u.Username, &u.Role) != nil {
		platform.Error(w, 403, "Webhook owner is no longer an active administrator")
		return
	}
	digest := sha256.Sum256(body)
	hash := hex.EncodeToString(digest[:])
	var prior, priorHash string
	err = tx.QueryRow(r.Context(), `SELECT job_id,digest FROM procedure_deliveries WHERE procedure_id=$1 AND delivery=$2`, p.ID, strings.ToLower(delivery)).Scan(&prior, &priorHash)
	if err == nil {
		if priorHash != hash {
			platform.Error(w, 409, "Delivery ID was already used with another payload")
			return
		}
		platform.JSON(w, 200, map[string]string{"status": "duplicate", "jobId": prior})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 503, "Delivery storage unavailable")
		return
	}
	if p.Version != initial.Version {
		platform.Error(w, 409, "Procedure changed while preparing the run; retry delivery")
		return
	}
	if planErr != nil {
		platform.Error(w, 409, planErr.Error())
		return
	}
	j, err := m.Jobs.EnqueueTx(r.Context(), tx, u, "procedure.run", "procedure:"+p.ID, p.Name+" · webhook", plan)
	if err != nil {
		jobs.Accepted(w, j, err)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO procedure_deliveries VALUES($1,$2,$3,$4)`, p.ID, strings.ToLower(delivery), hash, j.ID); err != nil {
		platform.Error(w, 503, "Could not record delivery")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 503, "Could not accept delivery")
		return
	}
	jobs.Accepted(w, j, nil)
}
