package ai

// Local models (AI5, docs/AI-LOCAL-MODELS.md): model servers on the
// private network (Ollama, vLLM, LM Studio, llama.cpp) with their health,
// latency, models, what is loaded and how fast it writes; pulling and
// removing Ollama models; a one-click Ollama on a managed Server through
// the add-on; and metrics and alerts in Observe.
//
// Every address is checked like a local provider's: it must be on the
// private network, never a metadata address, and redirects are checked
// again. Nothing here sends prompts or data to a model except the speed
// test, which sends a fixed sentence. The kill switch stops every call to
// a model server, the watcher's checks included.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/metrics"
	"wemanageit/internal/platform"
)

const schemaV9 = `CREATE TABLE ai_model_servers(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `,
 name text NOT NULL, kind text NOT NULL CHECK(kind IN ('ollama','vllm','lmstudio','llamacpp')),
 endpoint text NOT NULL, enabled boolean NOT NULL DEFAULT true,
 gpu_memory_mb integer NOT NULL DEFAULT 0 CHECK(gpu_memory_mb BETWEEN 0 AND 4194304),
 gpu_alert_percent integer NOT NULL DEFAULT 90 CHECK(gpu_alert_percent BETWEEN 50 AND 100),
 environment_id text NOT NULL DEFAULT '', installation text NOT NULL DEFAULT '', pending_pulls text[] NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 checked_at timestamptz, up boolean NOT NULL DEFAULT false, error text NOT NULL DEFAULT '', latency_ms integer NOT NULL DEFAULT 0,
 models jsonb NOT NULL DEFAULT '[]', loaded jsonb NOT NULL DEFAULT '[]', vram_used bigint NOT NULL DEFAULT 0,
 tokens_per_sec real NOT NULL DEFAULT 0, tps_model text NOT NULL DEFAULT '', tps_at timestamptz,
 pulling text NOT NULL DEFAULT '', pull_error text NOT NULL DEFAULT '', down_since timestamptz, gpu_high boolean NOT NULL DEFAULT false,
 UNIQUE(tenant_id, name));
INSERT INTO module_migrations VALUES('ai',9);`

// schemaV11 is the AI5 security review: a pull's claim, when it started and
// was last seen, and its progress; who created an evaluation (by ID); and
// the definition a run used.
const schemaV11 = `ALTER TABLE ai_model_servers ADD COLUMN pull_claim text NOT NULL DEFAULT '', ADD COLUMN pull_started_at timestamptz,
 ADD COLUMN pull_seen_at timestamptz, ADD COLUMN pull_status text NOT NULL DEFAULT '',
 ADD COLUMN pull_total bigint NOT NULL DEFAULT 0, ADD COLUMN pull_done bigint NOT NULL DEFAULT 0;
ALTER TABLE ai_evals ADD COLUMN created_by_id text NOT NULL DEFAULT '';
ALTER TABLE ai_eval_runs ADD COLUMN eval_version integer NOT NULL DEFAULT 0, ADD COLUMN eval_hash text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('ai',11);`

// Model server kinds.
var modelServerKinds = map[string]string{"ollama": "Ollama", "vllm": "vLLM", "lmstudio": "LM Studio", "llamacpp": "llama.cpp"}

const (
	maxModelServers = 20
	// modelCheckTimeout bounds one check of one server.
	modelCheckTimeout = 10 * time.Second
	// modelPullTimeout bounds one pull.
	modelPullTimeout = 2 * time.Hour
	// pullBeat is how often a pull says it is alive; a claim not seen for
	// pullStale is over (its replica stopped).
	pullBeat  = 20 * time.Second
	pullStale = 2 * time.Minute
)

// Alert types of model servers.
const (
	AlertModelServerDown = "ai_model_server_down"
	AlertModelGPUMemory  = "ai_model_gpu_memory"
)

// ServerModel is a model a server has.
type ServerModel struct {
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	Family       string `json:"family"`
	Parameters   string `json:"parameters"`
	Quantization string `json:"quantization"`
}

// LoadedModel is a model in memory.
type LoadedModel struct {
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	VRAM      int64      `json:"vram"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

// ModelServer is a model server and what was last seen of it.
type ModelServer struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Kind            string        `json:"kind"`
	KindTitle       string        `json:"kindTitle"`
	Endpoint        string        `json:"endpoint"`
	Enabled         bool          `json:"enabled"`
	GPUMemoryMB     int           `json:"gpuMemoryMb"`
	GPUAlertPercent int           `json:"gpuAlertPercent"`
	EnvironmentID   string        `json:"environmentId"`
	Installation    string        `json:"installation"`
	PendingPulls    []string      `json:"pendingPulls"`
	Version         int           `json:"version"`
	CreatedBy       string        `json:"createdBy"`
	CreatedAt       time.Time     `json:"createdAt"`
	CheckedAt       *time.Time    `json:"checkedAt"`
	Up              bool          `json:"up"`
	Error           string        `json:"error"`
	LatencyMs       int           `json:"latencyMs"`
	Models          []ServerModel `json:"models"`
	Loaded          []LoadedModel `json:"loaded"`
	VRAMUsed        int64         `json:"vramUsed"`
	TokensPerSec    float64       `json:"tokensPerSec"`
	TPSModel        string        `json:"tpsModel"`
	TPSAt           *time.Time    `json:"tpsAt"`
	Pulling         string        `json:"pulling"`
	PullError       string        `json:"pullError"`
	PullStartedAt   *time.Time    `json:"pullStartedAt"`
	PullStatus      string        `json:"pullStatus"`
	PullTotal       int64         `json:"pullTotal"`
	PullDone        int64         `json:"pullDone"`
	// CanManageModels says models can be pulled and removed (Ollama).
	CanManageModels bool `json:"canManageModels"`
	// Provider is the provider that uses this server's address now, if
	// any (Ollama or OpenAI-compatible).
	Provider string `json:"provider"`
}

// ModelServerInput adds or changes a model server.
type ModelServerInput struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	Endpoint        string `json:"endpoint"`
	Enabled         bool   `json:"enabled"`
	GPUMemoryMB     int    `json:"gpuMemoryMb"`
	GPUAlertPercent int    `json:"gpuAlertPercent"`
	Version         int    `json:"version"`
}

// ModelInput names a model on a server.
type ModelInput struct {
	Model string `json:"model"`
}

// ModelDeployInput deploys Ollama on a managed Server.
type ModelDeployInput struct {
	EnvironmentID string   `json:"environmentId"`
	Name          string   `json:"name"`
	BindAddress   string   `json:"bindAddress"`
	Port          int      `json:"port"`
	GPU           bool     `json:"gpu"`
	GPUMemoryMB   int      `json:"gpuMemoryMb"`
	Memory        string   `json:"memory"`
	CPUs          string   `json:"cpus"`
	KeepAlive     string   `json:"keepAlive"`
	Models        []string `json:"models"`
}

var (
	serverNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,59}$`)
	pullPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,127}(:[A-Za-z0-9._-]{1,64})?$`)
	memPattern        = regexp.MustCompile(`^[1-9][0-9]{0,5}[mg]$`)
	cpusPattern       = regexp.MustCompile(`^(0\.[1-9]|[1-9][0-9]?(\.[0-9])?)$`)
)

func (m *Module) registerModels(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/model-servers", m.listModelServers)
	mux.HandleFunc("POST /api/ai/model-servers", m.addModelServer)
	mux.HandleFunc("POST /api/ai/model-servers/deploy", m.deployModelServer)
	mux.HandleFunc("PUT /api/ai/model-servers/{id}", m.putModelServer)
	mux.HandleFunc("DELETE /api/ai/model-servers/{id}", m.removeModelServer)
	mux.HandleFunc("POST /api/ai/model-servers/{id}/check", m.checkModelServerHTTP)
	mux.HandleFunc("POST /api/ai/model-servers/{id}/speed", m.speedTest)
	mux.HandleFunc("POST /api/ai/model-servers/{id}/pull", m.pullModel)
	mux.HandleFunc("POST /api/ai/model-servers/{id}/pull/cancel", m.cancelPullHTTP)
	mux.HandleFunc("POST /api/ai/model-servers/{id}/remove-model", m.removeModel)
}

const modelServerColumns = `id::text,name,kind,endpoint,enabled,gpu_memory_mb,gpu_alert_percent,environment_id,installation,pending_pulls,version,created_by,created_at,
 checked_at,up,error,latency_ms,models,loaded,vram_used,tokens_per_sec,tps_model,tps_at,pulling,pull_error,pull_started_at,pull_status,pull_total,pull_done`

func scanModelServer(row pgx.Row) (ModelServer, error) {
	var s ModelServer
	var models, loaded []byte
	var tps float32
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Endpoint, &s.Enabled, &s.GPUMemoryMB, &s.GPUAlertPercent, &s.EnvironmentID, &s.Installation, &s.PendingPulls,
		&s.Version, &s.CreatedBy, &s.CreatedAt, &s.CheckedAt, &s.Up, &s.Error, &s.LatencyMs, &models, &loaded, &s.VRAMUsed, &tps, &s.TPSModel, &s.TPSAt, &s.Pulling, &s.PullError,
		&s.PullStartedAt, &s.PullStatus, &s.PullTotal, &s.PullDone)
	if err != nil {
		return s, err
	}
	s.TokensPerSec = float64(tps)
	_ = json.Unmarshal(models, &s.Models)
	_ = json.Unmarshal(loaded, &s.Loaded)
	if s.Models == nil {
		s.Models = []ServerModel{}
	}
	if s.Loaded == nil {
		s.Loaded = []LoadedModel{}
	}
	if s.PendingPulls == nil {
		s.PendingPulls = []string{}
	}
	s.KindTitle = modelServerKinds[s.Kind]
	s.CanManageModels = s.Kind == "ollama"
	return s, nil
}

func (m *Module) modelServers(ctx context.Context, id string) ([]ModelServer, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+modelServerColumns+` FROM ai_model_servers WHERE tenant_id=$1 AND ($2='' OR id::text=$2) ORDER BY name LIMIT 100`, tid(ctx), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelServer{}
	for rows.Next() {
		s, err := scanModelServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// providersUsing says which provider points at each server now.
func (m *Module) providersUsing(ctx context.Context, list []ModelServer) {
	rows, err := m.DB.Query(ctx, `SELECT provider,endpoint FROM ai_providers WHERE tenant_id=$1 AND endpoint<>''`, tid(ctx))
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var name, ep string
		if rows.Scan(&name, &ep) != nil {
			continue
		}
		for i := range list {
			if serverBase(ep) == serverBase(list[i].Endpoint) {
				list[i].Provider = name
			}
		}
	}
}

func (m *Module) listModelServers(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	if !m.manager(r) {
		platform.Error(w, 403, "This needs Manage AI")
		return
	}
	list, err := m.modelServers(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not read the model servers")
		return
	}
	m.providersUsing(r.Context(), list)
	platform.JSON(w, 200, serverView(r, list))
}

// serverView leaves the servers' own words (an error's body, a pull's
// error) to administrators: a server's answer may hold anything, and
// holders of Manage AI see the state only.
func serverView(r *http.Request, list []ModelServer) []ModelServer {
	if realAdmin(r) {
		return list
	}
	for i := range list {
		if list[i].Error != "" {
			list[i].Error = "The server did not answer the check"
		}
		if list[i].PullError != "" {
			list[i].PullError = "The pull did not finish"
		}
	}
	return list
}

// serverBase is a server's address without a trailing slash or /v1.
func serverBase(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	return strings.TrimSuffix(raw, "/v1")
}

// checkServerInput checks a server's fields and its address, which must be
// on the private network.
func (m *Module) checkServerInput(ctx context.Context, in *ModelServerInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if !serverNamePattern.MatchString(in.Name) {
		return statusError{400, "Name the server with 1 to 60 letters, digits, spaces, dots, dashes or underscores"}
	}
	if _, ok := modelServerKinds[in.Kind]; !ok {
		return statusError{400, "Choose Ollama, vLLM, LM Studio or llama.cpp"}
	}
	if in.GPUAlertPercent == 0 {
		in.GPUAlertPercent = 90
	}
	if in.GPUMemoryMB < 0 || in.GPUMemoryMB > 4194304 || in.GPUAlertPercent < 50 || in.GPUAlertPercent > 100 {
		return statusError{400, "GPU memory is 0 to 4,194,304 MB and its alert 50 to 100 percent"}
	}
	base := serverBase(in.Endpoint)
	if len(base) > 300 {
		return statusError{400, "The address is too long"}
	}
	u, local, err := m.checkEndpoint(ctx, base)
	if err != nil {
		return statusError{400, err.Error()}
	}
	if !local {
		return statusError{400, "A model server must have an address on your own network"}
	}
	in.Endpoint = serverBase(u)
	return nil
}

func (m *Module) addModelServer(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in ModelServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if err := m.checkServerInput(ctx, &in); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	id, err := m.insertModelServer(ctx, platform.CurrentUser(r).Username, in, "", "", nil)
	if err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.server.add", "ai/model-servers/"+id, "success", nil, map[string]any{"name": in.Name, "kind": in.Kind})
	m.checkModelServer(ctx, id)
	list, _ := m.modelServers(ctx, id)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.Error(w, 500, "Could not read the server")
}

// roomFor says a server of that name may be added: the limit is not
// reached and no server has the name.
func (m *Module) roomFor(ctx context.Context, name string) error {
	var n int
	var taken bool
	if err := m.DB.QueryRow(ctx, `SELECT count(*), coalesce(bool_or(name=$2),false) FROM ai_model_servers WHERE tenant_id=$1`, tid(ctx), name).Scan(&n, &taken); err != nil {
		return statusError{500, "Could not add the server"}
	}
	if n >= maxModelServers {
		return statusError{409, fmt.Sprintf("At most %d model servers", maxModelServers)}
	}
	if taken {
		return statusError{409, "A model server has that name already"}
	}
	return nil
}

func (m *Module) insertModelServer(ctx context.Context, by string, in ModelServerInput, env, installation string, pulls []string) (string, error) {
	if err := m.roomFor(ctx, in.Name); err != nil {
		return "", err
	}
	if pulls == nil {
		pulls = []string{}
	}
	id := newID()
	_, err := m.DB.Exec(ctx, `INSERT INTO ai_model_servers(id,tenant_id,name,kind,endpoint,enabled,gpu_memory_mb,gpu_alert_percent,environment_id,installation,pending_pulls,created_by)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, tid(ctx), in.Name, in.Kind, in.Endpoint, in.Enabled, in.GPUMemoryMB, in.GPUAlertPercent, env, installation, pulls, by)
	if err != nil {
		if strings.Contains(err.Error(), "23505") || strings.Contains(err.Error(), "duplicate") {
			return "", statusError{409, "A model server has that name already"}
		}
		return "", statusError{500, "Could not add the server"}
	}
	return id, nil
}

func (m *Module) putModelServer(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in ModelServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if err := m.checkServerInput(ctx, &in); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	// A new address or kind is another server: what was seen of the old one
	// (its models, state, pending and running pulls, speed and alerts) goes.
	var moved bool
	var claim string
	err := m.DB.QueryRow(ctx, `WITH old AS (SELECT endpoint, kind, pull_claim FROM ai_model_servers WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE)
 UPDATE ai_model_servers s SET name=$4,kind=$5,endpoint=$6,enabled=$7,gpu_memory_mb=$8,gpu_alert_percent=$9,version=s.version+1,
 checked_at=CASE WHEN m.moved THEN NULL ELSE s.checked_at END, up=s.up AND NOT m.moved, error=CASE WHEN m.moved THEN '' ELSE s.error END,
 latency_ms=CASE WHEN m.moved THEN 0 ELSE s.latency_ms END, models=CASE WHEN m.moved THEN '[]'::jsonb ELSE s.models END,
 loaded=CASE WHEN m.moved THEN '[]'::jsonb ELSE s.loaded END, vram_used=CASE WHEN m.moved THEN 0 ELSE s.vram_used END,
 tokens_per_sec=CASE WHEN m.moved THEN 0 ELSE s.tokens_per_sec END, tps_model=CASE WHEN m.moved THEN '' ELSE s.tps_model END,
 tps_at=CASE WHEN m.moved THEN NULL ELSE s.tps_at END, pending_pulls=CASE WHEN m.moved THEN '{}'::text[] ELSE s.pending_pulls END,
 pulling=CASE WHEN m.moved THEN '' ELSE s.pulling END, pull_claim=CASE WHEN m.moved THEN '' ELSE s.pull_claim END,
 pull_error=CASE WHEN m.moved THEN '' ELSE s.pull_error END, pull_status=CASE WHEN m.moved THEN '' ELSE s.pull_status END,
 pull_started_at=CASE WHEN m.moved THEN NULL ELSE s.pull_started_at END, pull_seen_at=CASE WHEN m.moved THEN NULL ELSE s.pull_seen_at END,
 pull_total=CASE WHEN m.moved THEN 0 ELSE s.pull_total END, pull_done=CASE WHEN m.moved THEN 0 ELSE s.pull_done END,
 down_since=CASE WHEN m.moved THEN NULL ELSE s.down_since END, gpu_high=s.gpu_high AND NOT m.moved
 FROM (SELECT (old.endpoint<>$6 OR old.kind<>$5) AS moved, old.pull_claim FROM old) m
 WHERE s.tenant_id=$1 AND s.id::text=$2 AND s.version=$3 RETURNING m.moved, m.pull_claim`,
		tid(ctx), r.PathValue("id"), in.Version, in.Name, in.Kind, in.Endpoint, in.Enabled, in.GPUMemoryMB, in.GPUAlertPercent).Scan(&moved, &claim)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The server changed since you opened it, or is gone; open it again")
		return
	}
	if err != nil {
		platform.Error(w, 409, "A model server has that name already")
		return
	}
	if moved {
		m.cancelPull(claim)
		m.resolveServerAlerts(ctx, r.PathValue("id"), "The model server's address or kind changed")
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.server.update", "ai/model-servers/"+r.PathValue("id"), "success", nil,
		map[string]any{"name": in.Name, "kind": in.Kind, "enabled": in.Enabled, "addressOrKindChanged": moved})
	list, _ := m.modelServers(ctx, r.PathValue("id"))
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
	}
}

// resolveServerAlerts resolves a server's open alerts.
func (m *Module) resolveServerAlerts(ctx context.Context, id, why string) {
	if m.ModelAlert == nil {
		return
	}
	for _, typ := range []string{AlertModelServerDown, AlertModelGPUMemory} {
		_ = m.ModelAlert(ctx, typ+":"+id, typ, "", "", why, true)
	}
}

func (m *Module) removeModelServer(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	ctx := r.Context()
	var claim string
	if err := m.DB.QueryRow(ctx, `DELETE FROM ai_model_servers WHERE tenant_id=$1 AND id::text=$2 RETURNING pull_claim`, tid(ctx), r.PathValue("id")).Scan(&claim); err != nil {
		platform.Error(w, 404, "No such model server")
		return
	}
	m.cancelPull(claim)
	m.resolveServerAlerts(ctx, r.PathValue("id"), "The model server was removed")
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.server.remove", "ai/model-servers/"+r.PathValue("id"), "success", nil, nil)
	w.WriteHeader(204)
}

// killed says the kill switch is on (or the policy cannot be read).
func (m *Module) killed(ctx context.Context) bool {
	p, err := m.policy(ctx, nil)
	return err != nil || p.KillSwitch
}

// modelClient is the model servers' own client. It reaches only private
// addresses, never metadata ones, and follows no redirect, like a local
// provider's; but it has no header or overall timeout of its own, so a
// pull, a slow first token or a large model's load is bounded by its
// context alone (a check's ten seconds, a speed test's two minutes, a
// pull's two hours).
func modelClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         guardedDialer(true).DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConnsPerHost: 2,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// unreachable is a model server that could not be reached.
type unreachable struct{ err error }

func (e unreachable) Error() string { return "could not reach the server: " + e.err.Error() }
func (e unreachable) Unwrap() error { return e.err }

// answered is a model server's answer that was not a success.
type answered struct {
	status int
	body   string
}

func (e answered) Error() string { return fmt.Sprintf("the server answered %d: %s", e.status, e.body) }

// alertPhrase is what an alert says about a failed check: a fixed phrase
// or a status, never the server's own words (an alert reaches every
// alerter and person it is routed to; the body stays on the page for
// administrators).
func alertPhrase(msg string, err error) string {
	var a answered
	var u unreachable
	switch {
	case errors.As(err, &a):
		return fmt.Sprintf("it answered HTTP %d", a.status)
	case errors.As(err, &u):
		if errors.Is(err, context.DeadlineExceeded) {
			return "it did not answer in time"
		}
		return "it could not be reached"
	case msg != "":
		return "its answer could not be read"
	}
	return "it did not answer"
}

// serverDo reads a JSON answer from a model server, bounded by ctx.
func (m *Module) serverDo(ctx context.Context, method, url string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return errors.New("the address is not valid")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := modelClient().Do(req)
	if err != nil {
		return unreachable{unwrapURL(err)}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode/100 != 2 {
		return answered{res.StatusCode, clip(strings.TrimSpace(string(raw)), 200)}
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("the server gave an answer WeManageIt cannot read")
	}
	return nil
}

// health is what one check found.
type health struct {
	up      bool
	err     string
	cause   error
	latency time.Duration
	models  []ServerModel
	loaded  []LoadedModel
	vram    int64
}

// probeServer checks one server now.
func (m *Module) probeServer(ctx context.Context, s ModelServer) health {
	ctx, cancel := context.WithTimeout(ctx, modelCheckTimeout)
	defer cancel()
	base := serverBase(s.Endpoint)
	var h health
	start := time.Now()
	if s.Kind == "ollama" {
		var ver struct {
			Version string `json:"version"`
		}
		if err := m.serverDo(ctx, "GET", base+"/api/version", nil, &ver); err != nil {
			h.err, h.cause = err.Error(), err
			return h
		}
		h.latency = time.Since(start)
		var tags struct {
			Models []struct {
				Name    string `json:"name"`
				Size    int64  `json:"size"`
				Details struct {
					Family       string `json:"family"`
					Parameters   string `json:"parameter_size"`
					Quantization string `json:"quantization_level"`
				} `json:"details"`
			} `json:"models"`
		}
		if err := m.serverDo(ctx, "GET", base+"/api/tags", nil, &tags); err != nil {
			h.err, h.cause = err.Error(), err
			return h
		}
		for _, x := range tags.Models {
			if len(h.models) < 200 {
				h.models = append(h.models, ServerModel{Name: clip(x.Name, 200), Size: x.Size, Family: clip(x.Details.Family, 60), Parameters: clip(x.Details.Parameters, 30), Quantization: clip(x.Details.Quantization, 30)})
			}
		}
		var ps struct {
			Models []struct {
				Name      string     `json:"name"`
				Size      int64      `json:"size"`
				VRAM      int64      `json:"size_vram"`
				ExpiresAt *time.Time `json:"expires_at"`
			} `json:"models"`
		}
		if err := m.serverDo(ctx, "GET", base+"/api/ps", nil, &ps); err == nil {
			for _, x := range ps.Models {
				if len(h.loaded) < 50 {
					h.loaded = append(h.loaded, LoadedModel{Name: clip(x.Name, 200), Size: x.Size, VRAM: x.VRAM, ExpiresAt: x.ExpiresAt})
					h.vram += x.VRAM
				}
			}
		}
		h.up = true
		return h
	}
	// vLLM, LM Studio and llama.cpp answer the OpenAI-compatible list; what
	// they list is what they serve.
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := m.serverDo(ctx, "GET", base+"/v1/models", nil, &list); err != nil {
		h.err, h.cause = err.Error(), err
		return h
	}
	h.latency = time.Since(start)
	for _, x := range list.Data {
		if len(h.models) < 200 && x.ID != "" {
			h.models = append(h.models, ServerModel{Name: clip(x.ID, 200)})
			h.loaded = append(h.loaded, LoadedModel{Name: clip(x.ID, 200)})
		}
	}
	h.up = true
	return h
}

// checkModelServer checks a server and records it, raising or resolving
// its alerts.
func (m *Module) checkModelServer(ctx context.Context, id string) {
	if m.killed(ctx) {
		return
	}
	list, err := m.modelServers(ctx, id)
	if err != nil || len(list) != 1 {
		return
	}
	s := list[0]
	h := m.probeServer(ctx, s)
	models, _ := json.Marshal(nonNil(h.models))
	loaded, _ := json.Marshal(nonNilLoaded(h.loaded))
	gpuHigh := h.up && s.GPUMemoryMB > 0 && h.vram*100 >= int64(s.GPUMemoryMB)*1024*1024*int64(s.GPUAlertPercent)
	var wasDown *time.Time
	var wasHigh bool
	err = m.DB.QueryRow(ctx, `WITH old AS (SELECT down_since, gpu_high FROM ai_model_servers WHERE tenant_id=$1 AND id::text=$2)
 UPDATE ai_model_servers s SET checked_at=now(),up=$3,error=$4,latency_ms=$5,
 models=CASE WHEN $3 THEN $6::jsonb ELSE s.models END, loaded=CASE WHEN $3 THEN $7::jsonb ELSE '[]'::jsonb END, vram_used=$8,
 down_since=CASE WHEN $3 THEN NULL ELSE COALESCE(s.down_since, now()) END, gpu_high=$9
 FROM old WHERE s.tenant_id=$1 AND s.id::text=$2 AND s.endpoint=$10 AND s.kind=$11 RETURNING old.down_since, old.gpu_high`,
		tid(ctx), id, h.up, clip(h.err, 300), int(h.latency.Milliseconds()), string(models), string(loaded), h.vram, gpuHigh, s.Endpoint, s.Kind).Scan(&wasDown, &wasHigh)
	if err != nil || m.ModelAlert == nil {
		return
	}
	switch {
	case !h.up && wasDown == nil && s.CheckedAt != nil:
		_ = m.ModelAlert(ctx, AlertModelServerDown+":"+id, AlertModelServerDown, "critical", "Model server down: "+s.Name,
			"The model server "+s.Name+" did not answer its check: "+alertPhrase(h.err, h.cause)+". Its own answer is on the AI Local Models page for administrators.", false)
	case h.up && wasDown != nil:
		_ = m.ModelAlert(ctx, AlertModelServerDown+":"+id, AlertModelServerDown, "", "", "The model server "+s.Name+" answers again", true)
	}
	switch {
	case gpuHigh && !wasHigh:
		_ = m.ModelAlert(ctx, AlertModelGPUMemory+":"+id, AlertModelGPUMemory, "warning", "GPU memory high on "+s.Name,
			fmt.Sprintf("Loaded models use %d MB of the %d MB of GPU memory on %s (alert at %d%%)", h.vram/(1024*1024), s.GPUMemoryMB, s.Name, s.GPUAlertPercent), false)
	case !gpuHigh && wasHigh:
		_ = m.ModelAlert(ctx, AlertModelGPUMemory+":"+id, AlertModelGPUMemory, "", "", "GPU memory on "+s.Name+" is below its alert again", true)
	}
	// A deployed server pulls its chosen models once it answers.
	if h.up && s.Kind == "ollama" && len(s.PendingPulls) > 0 && s.Pulling == "" {
		m.startPull(context.WithoutCancel(ctx), s, s.PendingPulls[0])
	}
}

func nonNil(v []ServerModel) []ServerModel {
	if v == nil {
		return []ServerModel{}
	}
	return v
}

func nonNilLoaded(v []LoadedModel) []LoadedModel {
	if v == nil {
		return []LoadedModel{}
	}
	return v
}

func (m *Module) checkModelServerHTTP(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	if !m.manager(r) {
		platform.Error(w, 403, "This needs Manage AI")
		return
	}
	ctx := r.Context()
	if m.killed(ctx) {
		platform.Error(w, 403, "The AI kill switch is on")
		return
	}
	m.checkModelServer(ctx, r.PathValue("id"))
	list, err := m.modelServers(ctx, r.PathValue("id"))
	if err != nil || len(list) != 1 {
		platform.Error(w, 404, "No such model server")
		return
	}
	m.providersUsing(ctx, list)
	platform.JSON(w, 200, serverView(r, list)[0])
}

// WatchModelServers checks the enabled servers each minute, a few at a
// time, while the kill switch is off.
func (m *Module) WatchModelServers(ctx context.Context) {
	// Pulls a stopped replica left claimed are over.
	m.ClearStalePulls(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.CheckModelServers(ctx)
		}
	}
}

// CheckModelServers checks every enabled server once.
func (m *Module) CheckModelServers(ctx context.Context) {
	m.ClearStalePulls(ctx)
	if m.killed(ctx) {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM ai_model_servers WHERE tenant_id=$1 AND enabled ORDER BY name LIMIT $2`, tid(ctx), maxModelServers)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			m.checkModelServer(ctx, id)
		}()
	}
	wg.Wait()
}

// speedTest asks a model for a short fixed answer and records its tokens
// per second. It sends nothing but the fixed sentence.
func (m *Module) speedTest(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in ModelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if m.killed(ctx) {
		platform.Error(w, 403, "The AI kill switch is on")
		return
	}
	list, err := m.modelServers(ctx, r.PathValue("id"))
	if err != nil || len(list) != 1 {
		platform.Error(w, 404, "No such model server")
		return
	}
	s := list[0]
	if !modelPattern.MatchString(in.Model) {
		platform.Error(w, 400, "Choose a model")
		return
	}
	known := false
	for _, x := range s.Models {
		known = known || x.Name == in.Model
	}
	if !known {
		platform.Error(w, 400, "Choose one of the server's models")
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	tps, err := m.measure(tctx, s, in.Model)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.speed", "ai/model-servers/"+s.ID, outcome, nil, map[string]any{"model": in.Model, "tokensPerSecond": tps})
	if err != nil {
		platform.Error(w, 502, "Could not test the model: "+clip(err.Error(), 200))
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE ai_model_servers SET tokens_per_sec=$3,tps_model=$4,tps_at=now() WHERE tenant_id=$1 AND id::text=$2`, tid(ctx), s.ID, tps, in.Model)
	list, _ = m.modelServers(ctx, s.ID)
	platform.JSON(w, 200, list[0])
}

const speedPrompt = "Count from one to twenty in words, separated by commas."

// measure runs the speed test on one model.
func (m *Module) measure(ctx context.Context, s ModelServer, model string) (float64, error) {
	base := serverBase(s.Endpoint)
	if s.Kind == "ollama" {
		// Streamed, so a model that takes long to load is bounded by the
		// test's own two minutes, not by when its first byte arrives.
		var out struct {
			Done         bool   `json:"done"`
			Error        string `json:"error"`
			EvalCount    int64  `json:"eval_count"`
			EvalDuration int64  `json:"eval_duration"`
		}
		err := m.serverStream(ctx, base+"/api/generate", map[string]any{"model": model, "prompt": speedPrompt, "stream": true,
			"options": map[string]any{"num_predict": 64}}, func(line []byte) (bool, error) {
			if json.Unmarshal(line, &out) != nil {
				return false, nil
			}
			if out.Error != "" {
				return true, errors.New("the server could not run the model: " + clip(out.Error, 200))
			}
			return out.Done, nil
		})
		if err != nil {
			return 0, err
		}
		if out.EvalCount <= 0 || out.EvalDuration <= 0 {
			return 0, errors.New("the server did not say how many tokens it wrote")
		}
		return round1(float64(out.EvalCount) / (float64(out.EvalDuration) / 1e9)), nil
	}
	start := time.Now()
	var out struct {
		Usage struct {
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	err := m.serverDo(ctx, "POST", base+"/v1/chat/completions", map[string]any{"model": model, "max_tokens": 64,
		"messages": []map[string]string{{"role": "user", "content": speedPrompt}}}, &out)
	if err != nil {
		return 0, err
	}
	d := time.Since(start).Seconds()
	if out.Usage.Completion <= 0 || d <= 0 {
		return 0, errors.New("the server did not say how many tokens it wrote")
	}
	return round1(float64(out.Usage.Completion) / d), nil
}

func round1(f float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'f', 1, 64), 64)
	return v
}

// pullModel starts pulling a model on an Ollama server.
func (m *Module) pullModel(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in ModelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, ok := m.ollamaServer(w, r)
	if !ok {
		return
	}
	in.Model = strings.TrimSpace(in.Model)
	if !pullPattern.MatchString(in.Model) {
		platform.Error(w, 400, "Name the model as Ollama does, such as llama3.1:8b")
		return
	}
	if !m.startPull(context.WithoutCancel(ctx), s, in.Model) {
		platform.Error(w, 409, "The server is pulling a model already; wait for it or cancel it")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.pull", "ai/model-servers/"+s.ID, "success", nil, map[string]any{"model": in.Model})
	list, _ := m.modelServers(ctx, s.ID)
	if len(list) != 1 {
		platform.Error(w, 404, "No such model server")
		return
	}
	platform.JSON(w, 202, serverView(r, list)[0])
}

// cancelPullHTTP cancels a server's pull: its claim is cleared at once, so
// the replica pulling it stops at its next progress line or beat, and this
// replica's pull stops now.
func (m *Module) cancelPullHTTP(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	ctx := r.Context()
	var model, claim string
	err := m.DB.QueryRow(ctx, `WITH old AS (SELECT pulling, pull_claim FROM ai_model_servers WHERE tenant_id=$1 AND id::text=$2 AND pulling<>'' FOR UPDATE)
 UPDATE ai_model_servers s SET pulling='',pull_claim='',pull_status='',pull_total=0,pull_done=0,pull_started_at=NULL,pull_seen_at=NULL,
 pull_error='Cancelled by '||$3, pending_pulls=array_remove(s.pending_pulls, old.pulling)
 FROM old WHERE s.tenant_id=$1 AND s.id::text=$2 RETURNING old.pulling, old.pull_claim`, tid(ctx), r.PathValue("id"), clip(platform.CurrentUser(r).Username, 60)).Scan(&model, &claim)
	if err != nil {
		platform.Error(w, 409, "The server is not pulling a model")
		return
	}
	m.cancelPull(claim)
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.pull.cancel", "ai/model-servers/"+r.PathValue("id"), "success", nil, map[string]any{"model": model})
	list, _ := m.modelServers(ctx, r.PathValue("id"))
	if len(list) == 1 {
		platform.JSON(w, 200, serverView(r, list)[0])
	}
}

// cancelPull stops this replica's pull of a claim, if it runs here.
func (m *Module) cancelPull(claim string) {
	if claim == "" {
		return
	}
	if c, ok := m.pulls.Load(claim); ok {
		c.(context.CancelFunc)()
	}
}

// ClearStalePulls ends claims whose pull stopped saying it is alive (its
// replica stopped) or that outlived the pull's bound.
func (m *Module) ClearStalePulls(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `UPDATE ai_model_servers SET pulling='',pull_claim='',pull_status='',pull_total=0,pull_done=0,pull_started_at=NULL,pull_seen_at=NULL,
 pull_error='The pull stopped: WeManageIt lost track of it'
 WHERE tenant_id=$1 AND pulling<>'' AND (pull_seen_at IS NULL OR pull_seen_at < now() - $2::interval OR pull_started_at < now() - $3::interval)`,
		tid(ctx), pullStale.String(), (modelPullTimeout + pullStale).String())
}

// startPull claims the server's one pull and runs it in the background.
// A claim nobody has seen for pullStale is taken over. It says whether it
// claimed the server.
func (m *Module) startPull(ctx context.Context, s ModelServer, model string) bool {
	claim := newID()
	tag, err := m.DB.Exec(ctx, `UPDATE ai_model_servers SET pulling=$3,pull_claim=$4,pull_error='',pull_status='',pull_total=0,pull_done=0,
 pull_started_at=now(),pull_seen_at=now()
 WHERE tenant_id=$1 AND id::text=$2 AND endpoint=$5 AND kind='ollama' AND (pulling='' OR pull_seen_at IS NULL OR pull_seen_at < now() - $6::interval)`,
		tid(ctx), s.ID, model, claim, s.Endpoint, pullStale.String())
	if err != nil || tag.RowsAffected() == 0 {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, modelPullTimeout)
	m.pulls.Store(claim, cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer m.pulls.Delete(claim)
		defer cancel()
		// mine records progress while the claim is still this pull's; when
		// it is not (cancelled, cleared as stale, the server changed or
		// went), the pull stops.
		mine := func(status string, total, completed int64) bool {
			tag, err := m.DB.Exec(ctx, `UPDATE ai_model_servers SET pull_seen_at=now(),pull_status=$4,pull_total=$5,pull_done=$6 WHERE tenant_id=$1 AND id::text=$2 AND pull_claim=$3`,
				tid(ctx), s.ID, claim, status, total, completed)
			return err != nil || tag.RowsAffected() == 1
		}
		beat := time.NewTicker(pullBeat)
		defer beat.Stop()
		var mu sync.Mutex
		last := struct {
			status      string
			total, done int64
			at          time.Time
		}{}
		go func() {
			for {
				select {
				case <-pctx.Done():
					return
				case <-beat.C:
					mu.Lock()
					st, tt, dd := last.status, last.total, last.done
					mu.Unlock()
					if !mine(st, tt, dd) {
						cancel()
						return
					}
				}
			}
		}()
		err := m.serverStream(pctx, serverBase(s.Endpoint)+"/api/pull", map[string]any{"model": model, "stream": true}, func(line []byte) (bool, error) {
			var p struct {
				Status    string `json:"status"`
				Error     string `json:"error"`
				Total     int64  `json:"total"`
				Completed int64  `json:"completed"`
			}
			if json.Unmarshal(line, &p) != nil {
				return false, nil
			}
			if p.Error != "" {
				return true, errors.New("the server could not pull it: " + clip(p.Error, 200))
			}
			if p.Status == "success" {
				return true, nil
			}
			mu.Lock()
			last.status, last.total, last.done = clip(printableStatus(p.Status), 80), p.Total, p.Completed
			due := time.Since(last.at) >= 2*time.Second
			if due {
				last.at = time.Now()
			}
			st, tt, dd := last.status, last.total, last.done
			mu.Unlock()
			if due && !mine(st, tt, dd) {
				return true, errPullLost
			}
			return false, nil
		})
		if errors.Is(err, errPullLost) || (err != nil && pctx.Err() == context.Canceled) {
			// Someone else ended the claim (a cancel, or the server
			// changed); what they wrote stays.
			return
		}
		msg := ""
		if err != nil {
			msg = clip(err.Error(), 300)
		}
		tag, _ := m.DB.Exec(ctx, `UPDATE ai_model_servers SET pulling='',pull_claim='',pull_status='',pull_total=0,pull_done=0,pull_started_at=NULL,pull_seen_at=NULL,
 pull_error=$4,pending_pulls=array_remove(pending_pulls,$5) WHERE tenant_id=$1 AND id::text=$2 AND pull_claim=$3`, tid(ctx), s.ID, claim, msg, model)
		if tag.RowsAffected() == 1 {
			m.checkModelServer(ctx, s.ID)
		}
	}()
	if m.ModelsSync {
		<-done
	}
	return true
}

var errPullLost = errors.New("the pull's claim was lost")

// printableStatus keeps a progress status to printable characters.
func printableStatus(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// serverStream posts to a model server and hands each line of its
// streamed answer to each until each says it is done. Only ctx bounds it.
func (m *Module) serverStream(ctx context.Context, url string, body any, each func(line []byte) (bool, error)) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return errors.New("the address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := modelClient().Do(req)
	if err != nil {
		return unreachable{unwrapURL(err)}
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return answered{res.StatusCode, clip(strings.TrimSpace(string(raw)), 200)}
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		done, err := each(sc.Bytes())
		if err != nil || done {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return unreachable{unwrapURL(err)}
	}
	if ctx.Err() != nil {
		return unreachable{ctx.Err()}
	}
	return errors.New("the server ended its answer before it finished")
}

// removeModel removes a model from an Ollama server.
func (m *Module) removeModel(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in ModelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, ok := m.ollamaServer(w, r)
	if !ok {
		return
	}
	known := false
	for _, x := range s.Models {
		known = known || x.Name == in.Model
	}
	if !known {
		platform.Error(w, 400, "Choose one of the server's models")
		return
	}
	dctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	err := m.serverDo(dctx, "DELETE", serverBase(s.Endpoint)+"/api/delete", map[string]any{"model": in.Model}, nil)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.remove", "ai/model-servers/"+s.ID, outcome, nil, map[string]any{"model": in.Model})
	if err != nil {
		platform.Error(w, 502, "Could not remove the model: "+clip(err.Error(), 200))
		return
	}
	m.checkModelServer(ctx, s.ID)
	list, _ := m.modelServers(ctx, s.ID)
	platform.JSON(w, 200, list[0])
}

// ollamaServer reads the path's server, which must be Ollama, with the
// kill switch off.
func (m *Module) ollamaServer(w http.ResponseWriter, r *http.Request) (ModelServer, bool) {
	ctx := r.Context()
	if m.killed(ctx) {
		platform.Error(w, 403, "The AI kill switch is on")
		return ModelServer{}, false
	}
	list, err := m.modelServers(ctx, r.PathValue("id"))
	if err != nil || len(list) != 1 {
		platform.Error(w, 404, "No such model server")
		return ModelServer{}, false
	}
	if list[0].Kind != "ollama" {
		platform.Error(w, 400, "Only Ollama servers pull and remove models through WeManageIt")
		return ModelServer{}, false
	}
	return list[0], true
}

// deployModelServer installs the Ollama add-on on a managed Server on a
// private address, registers it and pulls the chosen models once it
// answers.
func (m *Module) deployModelServer(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in ModelDeployInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if m.InstallOllama == nil {
		platform.Error(w, 501, "Add-ons are not available in this edition")
		return
	}
	if m.killed(ctx) {
		platform.Error(w, 403, "The AI kill switch is on")
		return
	}
	values, err := deployValues(&in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	endpoint := fmt.Sprintf("http://%s:%d", hostPort(in.BindAddress), in.Port)
	srv := ModelServerInput{Name: in.Name, Kind: "ollama", Endpoint: endpoint, Enabled: true, GPUMemoryMB: in.GPUMemoryMB, GPUAlertPercent: 90}
	if err := m.checkServerInput(ctx, &srv); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	// Before anything is installed: the name and the limit, and that the
	// address is the chosen Server's own.
	if err := m.roomFor(ctx, srv.Name); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	if err := m.bindOnServer(ctx, in.EnvironmentID, in.BindAddress); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	installation, err := m.InstallOllama(ctx, r, in.EnvironmentID, "wmi-ollama-"+strings.ToLower(strings.NewReplacer(" ", "-", ".", "-", "_", "-").Replace(in.Name)), values)
	if err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	id, err := m.insertModelServer(ctx, u.Username, srv, in.EnvironmentID, installation, in.Models)
	if err != nil {
		// Another deployment took the name or the last place meanwhile:
		// the add-on just installed is removed again, not left running
		// with no model server to show it.
		// Removal runs as a job; the audit entry names it.
		removed, job := "not removed: no way to remove it here", ""
		if m.RemoveOllama != nil {
			var rerr error
			if job, rerr = m.RemoveOllama(r, installation); rerr != nil {
				removed = "not removed: " + rerr.Error()
			} else {
				removed = "removal queued"
			}
		}
		_ = platform.AuditTx(context.WithoutCancel(ctx), m.DB, r, "ai.models.deploy", "ai/model-servers", "failure", nil, map[string]any{"environment": in.EnvironmentID,
			"installation": installation, "addon": removed, "removalJob": job, "reason": err.Error()})
		msg := err.Error()
		if removed != "removal queued" {
			msg += ". The Ollama add-on that was installed is still there (" + installation + "): remove it in Add-ons"
		} else {
			msg += ". Removal of the Ollama add-on that was installed is queued; Add-ons shows when it is gone"
		}
		platform.Error(w, StatusOf(err), msg)
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.deploy", "ai/model-servers/"+id, "success", nil, map[string]any{"environment": in.EnvironmentID,
		"installation": installation, "gpu": in.GPU, "memory": in.Memory, "cpus": in.CPUs, "models": in.Models})
	list, _ := m.modelServers(ctx, id)
	platform.JSON(w, 202, list[0])
}

// bindOnServer checks a deployment's address against the chosen Server: a
// loopback address only on the host Core runs on (where Core itself
// reaches it), and otherwise an address WeManageIt knows that Server has,
// so Core never registers, and checks, an address of another machine.
func (m *Module) bindOnServer(ctx context.Context, environmentID, bind string) error {
	if m.ServerAddresses == nil {
		return statusError{501, "Servers are not available in this edition"}
	}
	ip, err := netip.ParseAddr(bind)
	if err != nil {
		return statusError{400, "Give the address as an IP address"}
	}
	coreHost, addrs, err := m.ServerAddresses(ctx, environmentID)
	if err != nil {
		return statusError{StatusOf(err), err.Error()}
	}
	if ip.IsLoopback() {
		if !coreHost {
			return statusError{400, "Use 127.0.0.1 only on the Server WeManageIt runs on; on another Server, choose one of its private addresses"}
		}
		return nil
	}
	known := []string{}
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		if a == ip.Unmap() {
			return nil
		}
		if localAddr(a) && !a.IsLoopback() && len(known) < 8 {
			known = append(known, a.String())
		}
	}
	if len(known) == 0 {
		return statusError{400, "WeManageIt knows no private address of this Server yet. Its agent reports its addresses once host management is on; or choose another Server"}
	}
	return statusError{400, "Choose a private address of this Server: " + strings.Join(known, ", ")}
}

// hostPort writes an address for a URL.
func hostPort(addr string) string {
	if ip, err := netip.ParseAddr(addr); err == nil && ip.Is6() {
		return "[" + addr + "]"
	}
	return addr
}

// deployValues checks a deployment and answers the add-on's values. The
// bind address must be private: the API has no authentication.
func deployValues(in *ModelDeployInput) (map[string]string, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = "Ollama"
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(in.BindAddress))
	if err != nil || ip.IsUnspecified() || !(ip.IsPrivate() || ip.IsLoopback()) {
		return nil, errors.New("Publish Ollama on a private address of the Server, such as 10.0.0.5; its API has no authentication")
	}
	in.BindAddress = ip.String()
	if in.Port == 0 {
		in.Port = 11434
	}
	if in.Port < 1024 || in.Port > 65535 {
		return nil, errors.New("Choose a port from 1024 to 65535")
	}
	if in.Memory == "" {
		in.Memory = "16g"
	}
	if in.CPUs == "" {
		in.CPUs = "4"
	}
	if !memPattern.MatchString(in.Memory) || !cpusPattern.MatchString(in.CPUs) {
		return nil, errors.New("Give the memory limit like 16g and the CPU limit like 4")
	}
	switch in.KeepAlive {
	case "":
		in.KeepAlive = "5m"
	case "5m", "1h", "-1":
	default:
		return nil, errors.New("Keep models loaded for 5m, 1h or always (-1)")
	}
	if len(in.Models) > 5 {
		return nil, errors.New("Choose at most 5 models to pull")
	}
	for _, x := range in.Models {
		if !pullPattern.MatchString(x) {
			return nil, errors.New("Name each model as Ollama does, such as llama3.1:8b")
		}
	}
	runtime, devices := "runc", "none"
	if in.GPU {
		runtime, devices = "nvidia", "all"
	}
	// Compose writes an IPv6 address of a published port in brackets.
	return map[string]string{"BIND_ADDRESS": hostPort(in.BindAddress), "PORT": strconv.Itoa(in.Port), "KEEP_ALIVE": in.KeepAlive,
		"RUNTIME": runtime, "GPU_DEVICES": devices, "MEMORY_LIMIT": in.Memory, "CPU_LIMIT": in.CPUs}, nil
}

// ModelSamples are the model servers' metrics for Observe.
func (m *Module) ModelSamples(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := m.modelServers(ctx, "")
	if err != nil {
		return nil
	}
	var out []metrics.Sample
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		labels := []string{"server", s.Name, "kind", s.Kind}
		up := 0.0
		if s.Up {
			up = 1
		}
		out = append(out,
			metrics.Sample{Name: "wmi_ai_model_server_up", Help: "Whether a model server answered its last check.", Labels: labels, Value: up},
			metrics.Sample{Name: "wmi_ai_model_server_latency_seconds", Help: "How long a model server took to answer its last check.", Labels: labels, Value: float64(s.LatencyMs) / 1000},
			metrics.Sample{Name: "wmi_ai_model_server_models", Help: "Models a model server has.", Labels: labels, Value: float64(len(s.Models))},
			metrics.Sample{Name: "wmi_ai_model_server_loaded_models", Help: "Models a model server has loaded.", Labels: labels, Value: float64(len(s.Loaded))},
			metrics.Sample{Name: "wmi_ai_model_server_gpu_memory_used_bytes", Help: "GPU memory the loaded models use.", Labels: labels, Value: float64(s.VRAMUsed)},
		)
		if s.GPUMemoryMB > 0 {
			out = append(out, metrics.Sample{Name: "wmi_ai_model_server_gpu_memory_bytes", Help: "GPU memory of a model server, as an administrator gave it.", Labels: labels, Value: float64(s.GPUMemoryMB) * 1024 * 1024})
		}
		if s.TPSModel != "" {
			out = append(out, metrics.Sample{Name: "wmi_ai_model_server_tokens_per_second", Help: "Tokens per second of the last speed test.", Labels: append(labels, "model", s.TPSModel), Value: s.TokensPerSec})
		}
	}
	return out
}
