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

// Model server kinds.
var modelServerKinds = map[string]string{"ollama": "Ollama", "vllm": "vLLM", "lmstudio": "LM Studio", "llamacpp": "llama.cpp"}

const (
	maxModelServers = 20
	// modelCheckTimeout bounds one check of one server.
	modelCheckTimeout = 10 * time.Second
	// modelPullTimeout bounds one pull.
	modelPullTimeout = 2 * time.Hour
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
	mux.HandleFunc("POST /api/ai/model-servers/{id}/remove-model", m.removeModel)
}

const modelServerColumns = `id::text,name,kind,endpoint,enabled,gpu_memory_mb,gpu_alert_percent,environment_id,installation,pending_pulls,version,created_by,created_at,
 checked_at,up,error,latency_ms,models,loaded,vram_used,tokens_per_sec,tps_model,tps_at,pulling,pull_error`

func scanModelServer(row pgx.Row) (ModelServer, error) {
	var s ModelServer
	var models, loaded []byte
	var tps float32
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Endpoint, &s.Enabled, &s.GPUMemoryMB, &s.GPUAlertPercent, &s.EnvironmentID, &s.Installation, &s.PendingPulls,
		&s.Version, &s.CreatedBy, &s.CreatedAt, &s.CheckedAt, &s.Up, &s.Error, &s.LatencyMs, &models, &loaded, &s.VRAMUsed, &tps, &s.TPSModel, &s.TPSAt, &s.Pulling, &s.PullError)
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
	platform.JSON(w, 200, list)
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

func (m *Module) insertModelServer(ctx context.Context, by string, in ModelServerInput, env, installation string, pulls []string) (string, error) {
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_model_servers WHERE tenant_id=$1`, tid(ctx)).Scan(&n); err != nil {
		return "", statusError{500, "Could not add the server"}
	}
	if n >= maxModelServers {
		return "", statusError{409, fmt.Sprintf("At most %d model servers", maxModelServers)}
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
	tag, err := m.DB.Exec(ctx, `UPDATE ai_model_servers SET name=$4,kind=$5,endpoint=$6,enabled=$7,gpu_memory_mb=$8,gpu_alert_percent=$9,version=version+1
 WHERE tenant_id=$1 AND id::text=$2 AND version=$3`, tid(ctx), r.PathValue("id"), in.Version, in.Name, in.Kind, in.Endpoint, in.Enabled, in.GPUMemoryMB, in.GPUAlertPercent)
	if err != nil {
		platform.Error(w, 409, "A model server has that name already")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The server changed since you opened it, or is gone; open it again")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.server.update", "ai/model-servers/"+r.PathValue("id"), "success", nil, map[string]any{"name": in.Name, "kind": in.Kind, "enabled": in.Enabled})
	list, _ := m.modelServers(ctx, r.PathValue("id"))
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
	}
}

func (m *Module) removeModelServer(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `DELETE FROM ai_model_servers WHERE tenant_id=$1 AND id::text=$2`, tid(ctx), r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "No such model server")
		return
	}
	if m.ModelAlert != nil {
		for _, typ := range []string{AlertModelServerDown, AlertModelGPUMemory} {
			_ = m.ModelAlert(ctx, typ+":"+r.PathValue("id"), typ, "", "", "", true)
		}
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.server.remove", "ai/model-servers/"+r.PathValue("id"), "success", nil, nil)
	w.WriteHeader(204)
}

// killed says the kill switch is on (or the policy cannot be read).
func (m *Module) killed(ctx context.Context) bool {
	p, err := m.policy(ctx, nil)
	return err != nil || p.KillSwitch
}

// serverGet reads a JSON answer from a model server, bounded.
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
	res, err := m.client(true).Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the server: %w", unwrapURL(err))
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("the server answered %d: %s", res.StatusCode, clip(strings.TrimSpace(string(raw)), 200))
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
			h.err = err.Error()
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
			h.err = err.Error()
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
		h.err = err.Error()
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
 FROM old WHERE s.tenant_id=$1 AND s.id::text=$2 RETURNING old.down_since, old.gpu_high`,
		tid(ctx), id, h.up, clip(h.err, 300), int(h.latency.Milliseconds()), string(models), string(loaded), h.vram, gpuHigh).Scan(&wasDown, &wasHigh)
	if err != nil || m.ModelAlert == nil {
		return
	}
	switch {
	case !h.up && wasDown == nil && s.CheckedAt != nil:
		_ = m.ModelAlert(ctx, AlertModelServerDown+":"+id, AlertModelServerDown, "critical", "Model server down: "+s.Name,
			"WeManageIt cannot reach the model server "+s.Name+": "+clip(h.err, 200), false)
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
		m.startPull(context.WithoutCancel(ctx), s, s.PendingPulls[0], "")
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
	platform.JSON(w, 200, list[0])
}

// WatchModelServers checks the enabled servers each minute, a few at a
// time, while the kill switch is off.
func (m *Module) WatchModelServers(ctx context.Context) {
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
		var out struct {
			EvalCount    int64 `json:"eval_count"`
			EvalDuration int64 `json:"eval_duration"`
		}
		err := m.serverDo(ctx, "POST", base+"/api/generate", map[string]any{"model": model, "prompt": speedPrompt, "stream": false,
			"options": map[string]any{"num_predict": 64}}, &out)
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
	if s.Pulling != "" {
		platform.Error(w, 409, "The server is pulling "+s.Pulling+" already")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.pull", "ai/model-servers/"+s.ID, "success", nil, map[string]any{"model": in.Model})
	m.startPull(context.WithoutCancel(ctx), s, in.Model, platform.CurrentUser(r).Username)
	list, _ := m.modelServers(ctx, s.ID)
	platform.JSON(w, 202, list[0])
}

// startPull pulls a model in the background, one at a time per server.
func (m *Module) startPull(ctx context.Context, s ModelServer, model, by string) {
	tag, err := m.DB.Exec(ctx, `UPDATE ai_model_servers SET pulling=$3,pull_error='' WHERE tenant_id=$1 AND id::text=$2 AND pulling=''`, tid(ctx), s.ID, model)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pctx, cancel := context.WithTimeout(ctx, modelPullTimeout)
		defer cancel()
		err := m.serverDo(pctx, "POST", serverBase(s.Endpoint)+"/api/pull", map[string]any{"model": model, "stream": false}, nil)
		msg := ""
		if err != nil {
			msg = clip(err.Error(), 300)
		}
		_, _ = m.DB.Exec(ctx, `UPDATE ai_model_servers SET pulling='',pull_error=$3,pending_pulls=array_remove(pending_pulls,$4) WHERE tenant_id=$1 AND id::text=$2`, tid(ctx), s.ID, msg, model)
		m.checkModelServer(ctx, s.ID)
	}()
	if m.ModelsSync {
		<-done
	}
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
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.models.deploy", "ai/model-servers/"+id, "success", nil, map[string]any{"environment": in.EnvironmentID,
		"installation": installation, "gpu": in.GPU, "memory": in.Memory, "cpus": in.CPUs, "models": in.Models})
	list, _ := m.modelServers(ctx, id)
	platform.JSON(w, 202, list[0])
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
	return map[string]string{"BIND_ADDRESS": in.BindAddress, "PORT": strconv.Itoa(in.Port), "KEEP_ALIVE": in.KeepAlive,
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
