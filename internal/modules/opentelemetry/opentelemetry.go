// Package opentelemetry holds the settings that send Core's traces and
// service logs to an OpenTelemetry collector (internal/tracing does the
// work): off until an administrator turns it on, with the collector's
// header values sealed and never shown again.
package opentelemetry

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/tracing"
	"wemanageit/internal/version"
)

// Header is a header sent to the collector. Its value is never returned.
type Header struct {
	Name     string `json:"name"`
	HasValue bool   `json:"hasValue"`
}

// HeaderInput sets a header; an empty value keeps the stored one.
type HeaderInput struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Settings say whether and where traces and service logs are exported.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Endpoint is the collector's OTLP/HTTP base address; traces go to
	// /v1/traces and logs to /v1/logs beneath it.
	Endpoint    string   `json:"endpoint"`
	Headers     []Header `json:"headers"`
	ServiceName string   `json:"serviceName"`
	// SampleRatio is the share of traces Core starts that are exported
	// (0–1); traces that callers started follow their decision.
	SampleRatio float64 `json:"sampleRatio"`
	Traces      bool    `json:"traces"`
	Logs        bool    `json:"logs"`
	Version     int     `json:"version"`
	// Stats are this Core's exports since it started.
	Stats tracing.Stats `json:"stats"`
}

// SettingsInput changes the settings; version must be the current one.
type SettingsInput struct {
	Enabled     bool          `json:"enabled"`
	Endpoint    string        `json:"endpoint"`
	Headers     []HeaderInput `json:"headers"`
	ServiceName string        `json:"serviceName"`
	SampleRatio float64       `json:"sampleRatio"`
	Traces      bool          `json:"traces"`
	Logs        bool          `json:"logs"`
	Version     int           `json:"version"`
}

type storedHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"` // sealed
}

type stored struct {
	Enabled     bool           `json:"enabled"`
	Endpoint    string         `json:"endpoint"`
	Headers     []storedHeader `json:"headers"`
	ServiceName string         `json:"serviceName"`
	SampleRatio float64        `json:"sampleRatio"`
	Traces      bool           `json:"traces"`
	Logs        bool           `json:"logs"`
	Version     int            `json:"version"`
}

// Module serves the settings and applies them to tracing.Default.
type Module struct {
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Tracer *tracing.Tracer
}

// New adds the settings row and applies it.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	if _, err := db.Exec(ctx, `INSERT INTO settings(key,value) VALUES('opentelemetry','{"enabled":false,"serviceName":"wemanageit","sampleRatio":1,"traces":true,"logs":true,"headers":[],"version":1}') ON CONFLICT DO NOTHING`); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Tracer: tracing.Default}
	m.Apply(ctx)
	return m, nil
}

func (m *Module) load(ctx context.Context) (stored, error) {
	var s stored
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='opentelemetry'`).Scan(&raw); err != nil {
		return s, err
	}
	return s, json.Unmarshal(raw, &s)
}

// Apply reads the settings and configures the tracer.
func (m *Module) Apply(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := m.load(ctx)
	if err != nil {
		return
	}
	headers := map[string]string{}
	for _, h := range s.Headers {
		if v, err := m.Vault.Open(h.Value); err == nil {
			headers[h.Name] = v
		}
	}
	host, _ := os.Hostname()
	m.Tracer.Configure(tracing.Config{Enabled: s.Enabled, Endpoint: s.Endpoint, Headers: headers, Service: s.ServiceName, Version: version.Version,
		Instance: host, Ratio: s.SampleRatio, Traces: s.Traces, Logs: s.Logs})
}

// Run applies changes made through other Cores every 30 seconds.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.Apply(ctx)
		}
	}
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/opentelemetry", m.get)
	mux.HandleFunc("PUT /api/opentelemetry", m.put)
	mux.HandleFunc("POST /api/opentelemetry/test", m.test)
}

func (m *Module) view(s stored) Settings {
	out := Settings{Enabled: s.Enabled, Endpoint: s.Endpoint, Headers: []Header{}, ServiceName: s.ServiceName, SampleRatio: s.SampleRatio,
		Traces: s.Traces, Logs: s.Logs, Version: s.Version, Stats: m.Tracer.Stats()}
	for _, h := range s.Headers {
		out.Headers = append(out.Headers, Header{Name: h.Name, HasValue: h.Value != ""})
	}
	return out
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the OpenTelemetry settings")
		return
	}
	platform.JSON(w, 200, m.view(s))
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,100}$`)

// Validate checks the input and returns the settings to store; current
// supplies the header values kept when a value is left empty.
func Validate(in SettingsInput, current stored, seal func(string) string) (stored, error) {
	out := stored{Enabled: in.Enabled, Endpoint: strings.TrimSpace(in.Endpoint), ServiceName: strings.TrimSpace(in.ServiceName), SampleRatio: in.SampleRatio,
		Traces: in.Traces, Logs: in.Logs, Headers: []storedHeader{}}
	if out.ServiceName == "" {
		out.ServiceName = "wemanageit"
	}
	if len(out.ServiceName) > 100 {
		return out, errors.New("Use a service name of up to 100 characters")
	}
	if in.SampleRatio < 0 || in.SampleRatio > 1 {
		return out, errors.New("The sample ratio is between 0 and 1")
	}
	if out.Endpoint != "" || out.Enabled {
		u, err := url.Parse(out.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.User != nil {
			return out, errors.New("The endpoint is the collector's OTLP/HTTP address, such as https://otel.example.org:4318, without a query or credentials")
		}
	}
	if out.Enabled && !out.Traces && !out.Logs {
		return out, errors.New("Export traces, logs or both")
	}
	if len(in.Headers) > 20 {
		return out, errors.New("Send at most 20 headers")
	}
	kept := map[string]string{}
	for _, h := range current.Headers {
		kept[strings.ToLower(h.Name)] = h.Value
	}
	seen := map[string]bool{}
	for _, h := range in.Headers {
		name := strings.TrimSpace(h.Name)
		if !headerName.MatchString(name) || seen[strings.ToLower(name)] {
			return out, errors.New("Header names are tokens such as Authorization or x-api-key, each once")
		}
		seen[strings.ToLower(name)] = true
		if strings.ContainsAny(h.Value, "\r\n") || len(h.Value) > 4096 {
			return out, errors.New("Header values are one line of up to 4096 characters")
		}
		v := kept[strings.ToLower(name)]
		if h.Value != "" {
			v = seal(h.Value)
		}
		if v == "" {
			return out, errors.New("Give a value for the header " + name)
		}
		out.Headers = append(out.Headers, storedHeader{Name: name, Value: v})
	}
	return out, nil
}

func (m *Module) put(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	current, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the OpenTelemetry settings")
		return
	}
	s, err := Validate(in, current, m.Vault.Seal)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	s.Version = in.Version + 1
	raw, _ := json.Marshal(s)
	tag, err := m.DB.Exec(r.Context(), `UPDATE settings SET value=$1 WHERE key='opentelemetry' AND (value->>'version')::int=$2`, raw, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the OpenTelemetry settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	m.Apply(r.Context())
	platform.Audit(m.DB, r, "opentelemetry.settings", "opentelemetry", "success")
	platform.JSON(w, 200, m.view(s))
}

// test sends a span and a log record now and reports how it went.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the OpenTelemetry settings")
		return
	}
	if !s.Enabled {
		platform.Error(w, 409, "Turn OpenTelemetry export on first")
		return
	}
	ctx, span := m.Tracer.Start(r.Context(), "wemanageit.test", tracing.Internal)
	// A test is always sampled, whatever the ratio.
	span.Force()
	span.Set("wmi.test", true)
	span.End()
	m.Tracer.Log(ctx, time.Now(), "info", "core", "OpenTelemetry test from WeManageIt")
	fctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err = m.Tracer.Flush(fctx); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, m.view(s))
}
