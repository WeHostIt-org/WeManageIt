package iac

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The built-in state backend keeps an environment's state in WeManageIt:
// every version encrypted, with a lock, rollback, import by upload, and a
// Terraform HTTP backend for clients outside WeManageIt.

// StateVersion is one stored version of an environment's state; its body
// is read with its own right.
type StateVersion struct {
	ID        string    `json:"id"`
	Serial    int64     `json:"serial"`
	Lineage   string    `json:"lineage"`
	Bytes     int       `json:"bytes"`
	Source    string    `json:"source"`
	RunID     string    `json:"runId,omitempty"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// StateLock is who holds an environment's state lock.
type StateLock struct {
	Holder    string    `json:"holder"`
	Info      string    `json:"info,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// StateToken authenticates a client using the HTTP backend; the token is
// shown once.
type StateToken struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
	// ExpiresAt is when the token stops working unless it is renewed.
	ExpiresAt time.Time `json:"expiresAt"`
}

// Lifetimes of state tokens, in days.
const (
	stateTokenDays    = 90
	maxStateTokenDays = 365
)

// StateOverview is an environment's state: its versions (newest first, at
// most 50), lock and tokens.
type StateOverview struct {
	Backend  string         `json:"backend"`
	Versions []StateVersion `json:"versions"`
	Lock     *StateLock     `json:"lock,omitempty"`
	Tokens   []StateToken   `json:"tokens"`
	// Path is the HTTP backend's address below Core's public address.
	Path string `json:"path"`
}

// OutputValue is an output an apply recorded; a sensitive one has no value.
type OutputValue struct {
	Name      string          `json:"name"`
	Sensitive bool            `json:"sensitive"`
	Value     json.RawMessage `json:"value,omitempty"`
}

// Outputs are an environment's outputs from its newest apply.
type Outputs struct {
	RunID     string        `json:"runId,omitempty"`
	AppliedAt *time.Time    `json:"appliedAt,omitempty"`
	Values    []OutputValue `json:"values"`
}

// stateHead reads a state file's serial and lineage.
func stateHead(body []byte) (serial int64, lineage string, err error) {
	if len(body) > maxStateFile {
		return 0, "", fmt.Errorf("A state file is at most %d MB", maxStateFile>>20)
	}
	var s struct {
		Version *int   `json:"version"`
		Serial  *int64 `json:"serial"`
		Lineage string `json:"lineage"`
	}
	if json.Unmarshal(body, &s) != nil || s.Version == nil || s.Serial == nil {
		return 0, "", errors.New("This is not a state file: give the JSON state, as `tofu state pull` prints it")
	}
	if *s.Version != 4 {
		return 0, "", errors.New("Only version 4 state files are kept; upgrade the state with a current tool first")
	}
	if *s.Serial < 0 || len(s.Lineage) > 100 {
		return 0, "", errors.New("The state file's serial or lineage is not valid")
	}
	return *s.Serial, s.Lineage, nil
}

// latestState reads an environment's newest state version and its body.
func (m *Module) latestState(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, env string) (StateVersion, []byte, bool, error) {
	var v StateVersion
	var sealed string
	err := q.QueryRow(ctx, `SELECT id::text,serial,lineage,bytes,source,run_id,created_by,created_at,state FROM iac_state_versions WHERE environment_id=$1 ORDER BY created_at DESC,serial DESC LIMIT 1`, env).
		Scan(&v.ID, &v.Serial, &v.Lineage, &v.Bytes, &v.Source, &v.RunID, &v.CreatedBy, &v.CreatedAt, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil, false, nil
	}
	if err != nil {
		return v, nil, false, err
	}
	body, err := m.openState(v.ID, sealed)
	return v, body, true, err
}

func (m *Module) openState(id, sealed string) ([]byte, error) {
	plain, _, err := m.Vault.OpenFor("iac.state", id, sealed)
	if err != nil {
		return nil, errors.New("The state could not be decrypted")
	}
	return base64.StdEncoding.DecodeString(plain)
}

// putState stores a new state version, encrypted.
func (m *Module) putState(ctx context.Context, q execer, env string, body []byte, source, run, by string) (string, error) {
	serial, lineage, err := stateHead(body)
	if err != nil {
		return "", err
	}
	id := platform.ID()
	_, err = q.Exec(ctx, `INSERT INTO iac_state_versions(id,environment_id,serial,lineage,state,bytes,source,run_id,created_by,tenant_id)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,tenant_id FROM iac_environments WHERE id=$2`,
		id, env, serial, lineage, m.Vault.SealFor("iac.state", id, base64.StdEncoding.EncodeToString(body)), len(body), source, run, by)
	if err != nil {
		return "", err
	}
	// The newest version is the one indexed (see resources.go), best
	// effort: indexing never fails the state write.
	indexBestEffort(ctx, q, env, id, body)
	return id, nil
}

// runHolder is the holder of the lock an apply takes; lock IDs and holders
// starting with run: are Core's own, never a client's.
const runHolder = "run:"

// stateAdvisory takes an environment's state advisory lock for the rest of
// tx: every write of its state and lock (uploads, rollbacks, applies,
// clients) takes it, so a check and the write it guards are one step.
func stateAdvisory(ctx context.Context, tx execer, env string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.iac.state:' || $1))`, env)
	return err
}

// lockState takes an environment's state lock for holder; it reports who
// holds it when someone else does. A client that already holds the lock
// (the same ID and holder) holds it again; an apply's lock is never
// taken twice, not even by the same run.
func (m *Module) lockState(ctx context.Context, env, lockID, holder, info string) (StateLock, bool, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return StateLock{}, false, err
	}
	defer tx.Rollback(ctx)
	if err = stateAdvisory(ctx, tx, env); err != nil {
		return StateLock{}, false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO iac_state_locks(environment_id,lock_id,holder,info,tenant_id) SELECT $1,$2,$3,$4,tenant_id FROM iac_environments WHERE id=$1
 ON CONFLICT (environment_id) DO NOTHING`, env, lockID, holder, info)
	if err != nil {
		return StateLock{}, false, err
	}
	if tag.RowsAffected() == 1 {
		return StateLock{}, true, tx.Commit(ctx)
	}
	var l heldLock
	if err = tx.QueryRow(ctx, `SELECT lock_id,holder,info,created_at FROM iac_state_locks WHERE environment_id=$1`, env).Scan(&l.lockID, &l.Holder, &l.Info, &l.CreatedAt); err != nil {
		return StateLock{}, false, err
	}
	if l.lockID == lockID && l.Holder == holder && !strings.HasPrefix(holder, runHolder) {
		return l.StateLock, true, tx.Commit(ctx)
	}
	return l.StateLock, false, tx.Commit(ctx)
}

// holderName is who holds a lock, as told to clients and people: never the
// lock's ID.
func holderName(holder string) string {
	if strings.HasPrefix(holder, runHolder) {
		return "a WeManageIt apply"
	}
	return holder
}

// recentPerson checks the caller is a person in a browser session who
// signed in recently: never an AI client or an API key, and never without
// the sign-in check (it fails closed).
func (m *Module) recentPerson(w http.ResponseWriter, r *http.Request) bool {
	if _, ai := platform.AIPrincipalFrom(r.Context()); ai {
		platform.Error(w, 403, "AI clients cannot do this")
		return false
	}
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Use a browser session: API keys cannot do this")
		return false
	}
	if m.StepUp == nil {
		platform.Error(w, 403, "A recent sign-in is needed and cannot be checked")
		return false
	}
	return m.StepUp(w, r)
}

type heldLock struct {
	StateLock
	lockID string
}

func (m *Module) stateLock(ctx context.Context, env string) (heldLock, bool) {
	var l heldLock
	err := m.DB.QueryRow(ctx, `SELECT lock_id,holder,info,created_at FROM iac_state_locks WHERE environment_id=$1`, env).Scan(&l.lockID, &l.Holder, &l.Info, &l.CreatedAt)
	return l, err == nil
}

func (m *Module) unlockState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, err := m.environment(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	l, held := m.stateLock(ctx, e.ID)
	if !held {
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if run, ok := strings.CutPrefix(l.Holder, runHolder); ok {
		var state string
		_ = m.DB.QueryRow(ctx, `SELECT state FROM iac_runs WHERE id::text=$1`, run).Scan(&state)
		if state == "queued" || state == "running" {
			platform.Error(w, 409, "An apply holds the lock and is still going")
			return
		}
		// An apply's lock, kept after its outcome was unknown, is freed only
		// by someone who may apply here, once they have checked.
		person, err := m.person(ctx, caller(ctx).ID)
		if err != nil || !m.holds(ctx, person, "iac.apply") {
			platform.Error(w, 403, "Only someone who may apply in this environment frees an apply's lock")
			return
		}
	}
	if !m.recentPerson(w, r) {
		return
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM iac_state_locks WHERE environment_id=$1 AND lock_id=$2`, e.ID, l.lockID); err != nil {
		platform.Error(w, 500, "Could not unlock the state")
		return
	}
	platform.Audit(m.DB, r, "iac.state.unlock", "iac-environment:"+e.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// stateEnvironment reads an environment with built-in state.
func (m *Module) stateEnvironment(w http.ResponseWriter, r *http.Request) (Environment, Project, bool) {
	e, p, err := m.environment(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return e, p, false
	}
	return e, p, true
}

func (m *Module) stateOverview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, ok := m.stateEnvironment(w, r)
	if !ok {
		return
	}
	out := StateOverview{Backend: e.Backend, Versions: []StateVersion{}, Tokens: []StateToken{}, Path: "/hooks/iac-state/" + e.ID}
	rows, err := m.DB.Query(ctx, `SELECT id::text,serial,lineage,bytes,source,run_id,created_by,created_at FROM iac_state_versions WHERE environment_id=$1 ORDER BY created_at DESC,serial DESC LIMIT 50`, e.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the state")
		return
	}
	for rows.Next() {
		var v StateVersion
		if rows.Scan(&v.ID, &v.Serial, &v.Lineage, &v.Bytes, &v.Source, &v.RunID, &v.CreatedBy, &v.CreatedAt) == nil {
			out.Versions = append(out.Versions, v)
		}
	}
	rows.Close()
	if l, held := m.stateLock(ctx, e.ID); held {
		out.Lock = &l.StateLock
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,name,created_by,created_at,last_used,COALESCE(expires_at,created_at) FROM iac_state_tokens WHERE environment_id=$1 ORDER BY created_at`, e.ID)
	if err == nil {
		for rows.Next() {
			var t StateToken
			if rows.Scan(&t.ID, &t.Name, &t.CreatedBy, &t.CreatedAt, &t.LastUsed, &t.ExpiresAt) == nil {
				out.Tokens = append(out.Tokens, t)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, out)
}

// downloadState serves a state version (the newest, or ?version=): state
// holds secret values, so it needs its own right and is audited.
func (m *Module) downloadState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, ok := m.stateEnvironment(w, r)
	if !ok {
		return
	}
	var id, sealed string
	q := `SELECT id::text,state FROM iac_state_versions WHERE environment_id=$1 AND ($2='' OR id::text=$2) ORDER BY created_at DESC,serial DESC LIMIT 1`
	version := r.URL.Query().Get("version")
	if version != "" && !uuidPattern.MatchString(version) {
		platform.Error(w, 400, "Invalid version")
		return
	}
	if m.DB.QueryRow(ctx, q, e.ID, version).Scan(&id, &sealed) != nil {
		platform.Error(w, 404, "The environment has no state")
		return
	}
	// State holds secret values: a person, signed in recently.
	if !m.recentPerson(w, r) {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: platform.CurrentUser(r).Username, ActorID: platform.CurrentUser(r).ID, Action: "iac.state.download",
			Resource: "iac-environment:" + e.ID, Outcome: "denied", Address: platform.ClientAddress(r), Details: map[string]any{"version": id}})
		return
	}
	body, err := m.openState(id, sealed)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: platform.CurrentUser(r).Username, ActorID: platform.CurrentUser(r).ID, Action: "iac.state.download",
		Resource: "iac-environment:" + e.ID, Outcome: "success", Address: platform.ClientAddress(r), Details: map[string]any{"version": id}})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="state-`+shortID(e.ID)+`.tfstate"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// uploadState imports a state file as the newest version (a migration from
// another backend, or a correction). The lock must be free; a state of
// another lineage, or an older serial, needs replace.
func (m *Module) uploadState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, ok := m.stateEnvironment(w, r)
	if !ok {
		return
	}
	if e.Backend != "builtin" {
		platform.Error(w, 400, "Choose Built-In State as the environment's backend first")
		return
	}
	var in struct {
		State   json.RawMessage `json:"state"`
		Replace bool            `json:"replace"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxStateFile+1<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	serial, _, err := stateHead(in.State)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.recentPerson(w, r) {
		return
	}
	keep := func(StateVersion, bool) ([]byte, error) { return in.State, nil }
	if _, err = m.writeVersion(ctx, e.ID, keep, in.Replace, "upload", "", platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, stateStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "iac.state.upload", "iac-environment:"+e.ID, "success")
	platform.JSON(w, 201, map[string]any{"ok": true, "serial": serial})
}

var (
	errStateLocked  = errors.New("The state is locked; wait for it, or unlock it on the environment's State")
	errStateLineage = errors.New("This state belongs to another lineage than the environment's; choose Replace to keep it anyway")
	errStateSerial  = errors.New("This state is older than the environment's newest version; choose Replace to keep it anyway")
	errStateSame    = errors.New("This state has the serial of the environment's newest version but other content: a new state needs the next serial")
	errStateNotHeld = errors.New("The run no longer holds the state lock, so its state was not stored")
)

func stateStatus(err error) int {
	if errors.Is(err, errStateLocked) || errors.Is(err, errStateLineage) || errors.Is(err, errStateSerial) || errors.Is(err, errStateSame) {
		return 409
	}
	return 500
}

// checkNext checks a state may follow the newest version: the same lineage
// (once there is any version, an empty lineage too), never an older serial,
// and the same serial only with the same content, which stores nothing new
// (same reports it). replace lets a person keep another lineage or an older
// serial; it never allows the same serial with other content.
func checkNext(latest StateVersion, latestBody []byte, have bool, body []byte, replace bool) (same bool, err error) {
	if !have {
		return false, nil
	}
	serial, lineage, err := stateHead(body)
	if err != nil {
		return false, err
	}
	if serial == latest.Serial && lineage == latest.Lineage {
		if string(body) == string(latestBody) {
			return true, nil
		}
		return false, errStateSame
	}
	if replace {
		if serial == latest.Serial {
			return false, errStateSame
		}
		return false, nil
	}
	if lineage != latest.Lineage {
		return false, errStateLineage
	}
	if serial < latest.Serial {
		return false, errStateSerial
	}
	return false, nil
}

// writeVersion stores a version from a person (upload, rollback) while no
// one holds the lock. prepare makes the version from the newest one, under
// the state's advisory lock. It returns the stored serial.
func (m *Module) writeVersion(ctx context.Context, env string, prepare func(latest StateVersion, have bool) ([]byte, error), replace bool, source, run, by string) (int64, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if err = stateAdvisory(ctx, tx, env); err != nil {
		return 0, err
	}
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_state_locks WHERE environment_id=$1)`, env).Scan(&locked); err != nil {
		return 0, err
	}
	if locked {
		return 0, errStateLocked
	}
	latest, latestBody, have, err := m.latestState(ctx, tx, env)
	if err != nil {
		return 0, err
	}
	body, err := prepare(latest, have)
	if err != nil {
		return 0, err
	}
	serial, _, err := stateHead(body)
	if err != nil {
		return 0, err
	}
	same, err := checkNext(latest, latestBody, have, body, replace)
	if err != nil || same {
		return serial, err
	}
	if _, err = m.putState(ctx, tx, env, body, source, run, by); err != nil {
		return 0, err
	}
	return serial, tx.Commit(ctx)
}

// storeRunState stores the state an apply left, under the state's advisory
// lock and only while the run still holds the state lock. source is apply,
// or interrupted for the state read back after an apply that did not end
// normally.
func (m *Module) storeRunState(ctx context.Context, env, run, by string, body []byte, source string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = stateAdvisory(ctx, tx, env); err != nil {
		return err
	}
	var held bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_state_locks WHERE environment_id=$1 AND holder=$2)`, env, runHolder+run).Scan(&held); err != nil {
		return err
	}
	if !held {
		return errStateNotHeld
	}
	latest, latestBody, have, err := m.latestState(ctx, tx, env)
	if err != nil {
		return err
	}
	same, err := checkNext(latest, latestBody, have, body, false)
	if err != nil || same {
		return err
	}
	if _, err = m.putState(ctx, tx, env, body, source, run, by); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// rollbackState makes an earlier version the newest again, with the next
// serial, so clients and plans take it as current.
func (m *Module) rollbackState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, ok := m.stateEnvironment(w, r)
	if !ok {
		return
	}
	var id, sealed string
	if !uuidPattern.MatchString(r.PathValue("version")) || m.DB.QueryRow(ctx, `SELECT id::text,state FROM iac_state_versions WHERE id=$1 AND environment_id=$2`, r.PathValue("version"), e.ID).Scan(&id, &sealed) != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	body, err := m.openState(id, sealed)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil {
		platform.Error(w, 500, "The version could not be read")
		return
	}
	if !m.recentPerson(w, r) {
		return
	}
	// The next serial is read under the state's advisory lock.
	bump := func(latest StateVersion, _ bool) ([]byte, error) {
		doc["serial"], _ = json.Marshal(latest.Serial + 1)
		return json.MarshalIndent(doc, "", "  ")
	}
	serial, err := m.writeVersion(ctx, e.ID, bump, true, "rollback", "", platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, stateStatus(err), err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: platform.CurrentUser(r).Username, ActorID: platform.CurrentUser(r).ID, Action: "iac.state.rollback",
		Resource: "iac-environment:" + e.ID, Outcome: "success", Address: platform.ClientAddress(r), Details: map[string]any{"from": id, "serial": serial}})
	platform.JSON(w, 201, map[string]any{"ok": true, "serial": serial})
}

// readOutputs serves an environment's outputs from its newest apply, with
// sensitive values left out; it needs the outputs right.
func (m *Module) readOutputs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, ok := m.stateEnvironment(w, r)
	if !ok {
		return
	}
	out := Outputs{Values: []OutputValue{}}
	var sealed string
	var at time.Time
	if m.DB.QueryRow(ctx, `SELECT id::text,outputs,finished_at FROM iac_runs WHERE environment_id=$1 AND kind='apply' AND state='applied' AND outputs<>'' ORDER BY finished_at DESC LIMIT 1`, e.ID).
		Scan(&out.RunID, &sealed, &at) == nil {
		out.AppliedAt = &at
		if plain, _, err := m.Vault.OpenFor("iac.outputs", out.RunID, sealed); err == nil {
			_ = json.Unmarshal([]byte(plain), &out.Values)
		}
	}
	platform.Audit(m.DB, r, "iac.outputs.read", "iac-environment:"+e.ID, "success")
	platform.JSON(w, 200, out)
}

// readOutputValues turns `output -json` into what is kept: sensitive
// values are dropped, the rest bounded.
func readOutputValues(b []byte) []OutputValue {
	var raw map[string]struct {
		Sensitive bool            `json:"sensitive"`
		Value     json.RawMessage `json:"value"`
	}
	out := []OutputValue{}
	if json.Unmarshal(b, &raw) != nil {
		return out
	}
	for name, o := range raw {
		if !variablePattern.MatchString(name) || len(out) >= 200 {
			continue
		}
		v := OutputValue{Name: name, Sensitive: o.Sensitive}
		if !o.Sensitive && len(o.Value) <= 64<<10 {
			v.Value = o.Value
		}
		out = append(out, v)
	}
	return out
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (m *Module) createStateToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, ok := m.stateEnvironment(w, r)
	if !ok {
		return
	}
	if e.Backend != "builtin" {
		platform.Error(w, 400, "Choose Built-In State as the environment's backend first")
		return
	}
	var in struct {
		Name string `json:"name"`
		Days int    `json:"days"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	name, valid := cleanText(in.Name, 60, false)
	if !valid || name == "" {
		platform.Error(w, 400, "Give the token a name of up to 60 characters")
		return
	}
	days, err := tokenDays(in.Days)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM iac_state_tokens WHERE environment_id=$1`, e.ID).Scan(&n)
	if n >= 10 {
		platform.Error(w, 409, "An environment has at most 10 state tokens; remove one first")
		return
	}
	if !m.recentPerson(w, r) {
		return
	}
	token := "wmis_" + strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	id := platform.ID()
	expires := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if _, err := m.DB.Exec(ctx, `INSERT INTO iac_state_tokens(id,environment_id,name,hash,created_by,created_by_id,expires_at,tenant_id) SELECT $1,$2,$3,$4,$5,$6,$7,tenant_id FROM iac_environments WHERE id=$2`,
		id, e.ID, name, tokenHash(token), platform.CurrentUser(r).Username, platform.CurrentUser(r).ID, expires); err != nil {
		platform.Error(w, 500, "Could not create the token")
		return
	}
	platform.Audit(m.DB, r, "iac.state.token.create", "iac-environment:"+e.ID, "success")
	platform.JSON(w, 201, map[string]any{"id": id, "token": token, "path": "/hooks/iac-state/" + e.ID, "expiresAt": expires})
}

// tokenDays is a token's lifetime in days: 90 unless given, at most 365.
func tokenDays(days int) (int, error) {
	if days == 0 {
		return stateTokenDays, nil
	}
	if days < 1 || days > maxStateTokenDays {
		return 0, fmt.Errorf("A state token lasts 1 to %d days", maxStateTokenDays)
	}
	return days, nil
}

// renewStateToken extends a token's life from now; the person renewing it
// becomes the one it depends on.
func (m *Module) renewStateToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	var env string
	if !uuidPattern.MatchString(r.PathValue("id")) || m.DB.QueryRow(ctx, `SELECT environment_id::text FROM iac_state_tokens WHERE id=$1 AND tenant_id=$2`, r.PathValue("id"), tenantArg(ctx)).Scan(&env) != nil {
		platform.Error(w, 404, "Token not found")
		return
	}
	if _, _, err := m.environment(ctx, env); err != nil {
		platform.Error(w, 404, "Token not found")
		return
	}
	var in struct {
		Days int `json:"days"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	days, err := tokenDays(in.Days)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.recentPerson(w, r) {
		return
	}
	expires := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if _, err := m.DB.Exec(ctx, `UPDATE iac_state_tokens SET expires_at=$2,created_by=$3,created_by_id=$4 WHERE id=$1`, r.PathValue("id"), expires,
		platform.CurrentUser(r).Username, platform.CurrentUser(r).ID); err != nil {
		platform.Error(w, 500, "Could not renew the token")
		return
	}
	platform.Audit(m.DB, r, "iac.state.token.renew", "iac-environment:"+env, "success")
	platform.JSON(w, 200, map[string]any{"ok": true, "expiresAt": expires})
}

func (m *Module) removeStateToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	var env string
	if !uuidPattern.MatchString(r.PathValue("id")) || m.DB.QueryRow(ctx, `SELECT environment_id::text FROM iac_state_tokens WHERE id=$1 AND tenant_id=$2`, r.PathValue("id"), tenantArg(ctx)).Scan(&env) != nil {
		platform.Error(w, 404, "Token not found")
		return
	}
	if _, _, err := m.environment(ctx, env); err != nil {
		platform.Error(w, 404, "Token not found")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM iac_state_tokens WHERE id=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not remove the token")
		return
	}
	platform.Audit(m.DB, r, "iac.state.token.delete", "iac-environment:"+env, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// httpBackend is the Terraform HTTP backend of an environment with
// built-in state: GET reads the newest version, LOCK and UNLOCK take and
// free the lock, POST stores a new version while its lock is held. State
// is never deleted through it. A state token authenticates (any user
// name, the token as password); it works until it expires, and only while
// the person it depends on may still handle the state.
func (m *Module) httpBackend(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, token, _ := r.BasicAuth()
	if !uuidPattern.MatchString(id) || token == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="WeManageIt state"`)
		platform.Error(w, 401, "Give a state token as the password")
		return
	}
	var envTenant tenant.ID
	var tokenEnv, tokenName, tokenID, hash, creatorID, creator string
	err := m.DB.QueryRow(r.Context(), `SELECT t.id::text,t.environment_id::text,t.name,t.hash,e.tenant_id,t.created_by_id,t.created_by FROM iac_state_tokens t JOIN iac_environments e ON e.id=t.environment_id
 WHERE t.hash=$1 AND e.backend='builtin' AND t.expires_at>now()`, tokenHash(token)).Scan(&tokenID, &tokenEnv, &tokenName, &hash, &envTenant, &creatorID, &creator)
	if err != nil || tokenEnv != id || subtle.ConstantTimeCompare([]byte(hash), []byte(tokenHash(token))) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="WeManageIt state"`)
		platform.Error(w, 401, "Invalid or expired state token")
		return
	}
	ctx := tenant.With(r.Context(), envTenant)
	if !m.tokenOwnerMay(ctx, id, creatorID, creator) {
		w.Header().Set("WWW-Authenticate", `Basic realm="WeManageIt state"`)
		platform.Error(w, 401, "The person this state token depends on may no longer handle this state")
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE iac_state_tokens SET last_used=now() WHERE id=$1`, tokenID)
	holder := "token:" + tokenName
	audit := func(action string, details map[string]any) {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: holder, Action: action, Resource: "iac-environment:" + id, Outcome: "success",
			Address: platform.ClientAddress(r), Details: details})
	}
	switch r.Method {
	case http.MethodGet:
		_, body, have, err := m.latestState(ctx, m.DB, id)
		if err != nil {
			platform.Error(w, 500, "Could not read the state")
			return
		}
		if !have {
			w.WriteHeader(204)
			return
		}
		audit("iac.state.client.read", nil)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	case "LOCK":
		info, lockID, ok := readLockInfo(w, r)
		if !ok {
			return
		}
		l, got, err := m.lockState(ctx, id, lockID, holder, info)
		if err != nil {
			platform.Error(w, 500, "Could not lock the state")
			return
		}
		if !got {
			// Who holds it, by name; never the lock's ID.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(423)
			who := holderName(l.Holder)
			_ = json.NewEncoder(w).Encode(map[string]any{"ID": "", "Who": who, "Info": "Locked by " + who, "Created": l.CreatedAt})
			return
		}
		audit("iac.state.client.lock", nil)
		w.WriteHeader(200)
	case "UNLOCK":
		_, lockID, ok := readLockInfo(w, r)
		if !ok {
			return
		}
		tag, err := m.DB.Exec(ctx, `DELETE FROM iac_state_locks WHERE environment_id=$1 AND lock_id=$2 AND holder=$3`, id, lockID, holder)
		if err != nil {
			platform.Error(w, 500, "Could not unlock the state")
			return
		}
		if tag.RowsAffected() == 0 {
			if _, held := m.stateLock(ctx, id); held {
				platform.Error(w, 423, "Another client or an apply holds the lock; a person unlocks it in WeManageIt")
				return
			}
		}
		audit("iac.state.client.unlock", nil)
		w.WriteHeader(200)
	case http.MethodPost:
		lockID := r.URL.Query().Get("ID")
		if lockID == "" || strings.HasPrefix(lockID, runHolder) {
			platform.Error(w, 409, "Lock the state before writing it (the backend needs lock_address and unlock_address)")
			return
		}
		// Streamed up to the limit; a larger state is refused, never cut.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxStateFile))
		if err != nil {
			platform.Error(w, 413, fmt.Sprintf("A state file is at most %d MB", maxStateFile>>20))
			return
		}
		serial, _, err := stateHead(body)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if err = m.clientWrite(ctx, id, lockID, holder, body); err != nil {
			switch {
			case errors.Is(err, errStateNotHeld):
				platform.Error(w, 409, "Lock the state before writing it (the backend needs lock_address and unlock_address)")
			case stateStatus(err) == 409:
				platform.Error(w, 409, err.Error())
			default:
				platform.Error(w, 500, "Could not store the state")
			}
			return
		}
		audit("iac.state.client.write", map[string]any{"serial": serial})
		w.WriteHeader(200)
	case http.MethodDelete:
		platform.Error(w, 405, "State is never deleted through the backend")
	default:
		platform.Error(w, 405, "Use GET, POST, LOCK or UNLOCK")
	}
}

// clientWrite stores a client's state under the state's advisory lock,
// while the client holds the lock with this ID.
func (m *Module) clientWrite(ctx context.Context, env, lockID, holder string, body []byte) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = stateAdvisory(ctx, tx, env); err != nil {
		return err
	}
	var held bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_state_locks WHERE environment_id=$1 AND lock_id=$2 AND holder=$3)`, env, lockID, holder).Scan(&held); err != nil {
		return err
	}
	if !held {
		return errStateNotHeld
	}
	latest, latestBody, have, err := m.latestState(ctx, tx, env)
	if err != nil {
		return err
	}
	same, err := checkNext(latest, latestBody, have, body, false)
	if err != nil || same {
		return err
	}
	if _, err = m.putState(ctx, tx, env, body, "client", "", holder); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// tokenOwnerMay reports whether the person a state token depends on is
// still active, holds the state right and sees the environment's project.
func (m *Module) tokenOwnerMay(ctx context.Context, env, userID, username string) bool {
	if userID == "" {
		// Tokens from before creators were kept by ID.
		if m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, username).Scan(&userID) != nil {
			return false
		}
	}
	u, err := m.person(ctx, userID)
	if err != nil || !m.holds(ctx, u, "iac.state") {
		return false
	}
	var access []string
	if m.DB.QueryRow(ctx, `SELECT p.access FROM iac_projects p JOIN iac_environments e ON e.project_id=p.id WHERE e.id=$1`, env).Scan(&access) != nil {
		return false
	}
	return m.visibleTo(ctx, u, access)
}

// readLockInfo reads the lock information a client sends. Lock IDs that
// start with run: are WeManageIt's own and refused.
func readLockInfo(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		platform.Error(w, 413, "Lock information is at most 16 KB")
		return "", "", false
	}
	var info struct {
		ID string `json:"ID"`
	}
	if json.Unmarshal(b, &info) != nil || info.ID == "" || len(info.ID) > 100 {
		platform.Error(w, 400, "Send the lock information with its ID")
		return "", "", false
	}
	if strings.HasPrefix(strings.ToLower(info.ID), runHolder) {
		platform.Error(w, 400, "Lock IDs starting with run: are WeManageIt's own")
		return "", "", false
	}
	return string(b), info.ID, true
}

// execer is a pool or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}
