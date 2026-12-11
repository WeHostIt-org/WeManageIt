// Package lapitest is a fake CrowdSec Local API for tests, modelled on the
// endpoints of the Local API's swagger (v1, CrowdSec 1.6): bouncers read
// GET /v1/decisions with X-Api-Key; machines sign in with POST
// /v1/watchers/login and, with the token as a bearer, read GET /v1/alerts,
// push POST /v1/alerts and delete DELETE /v1/decisions and
// DELETE /v1/decisions/{id}. It keeps decisions and alerts in memory.
package lapitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Decision is a decision as the Local API answers it.
type Decision struct {
	ID        int64  `json:"id"`
	Origin    string `json:"origin"`
	Type      string `json:"type"`
	Scope     string `json:"scope"`
	Value     string `json:"value"`
	Duration  string `json:"duration"`
	Until     string `json:"until,omitempty"`
	Scenario  string `json:"scenario"`
	Simulated bool   `json:"simulated"`
}

// Source is an alert's source.
type Source struct {
	Scope    string `json:"scope"`
	Value    string `json:"value"`
	IP       string `json:"ip,omitempty"`
	Range    string `json:"range,omitempty"`
	ASName   string `json:"as_name,omitempty"`
	ASNumber string `json:"as_number,omitempty"`
	CN       string `json:"cn,omitempty"`
}

// Alert is an alert as the Local API answers it.
type Alert struct {
	ID          int64      `json:"id"`
	MachineID   string     `json:"machine_id"`
	CreatedAt   string     `json:"created_at"`
	Scenario    string     `json:"scenario"`
	Message     string     `json:"message"`
	EventsCount int        `json:"events_count"`
	StartAt     string     `json:"start_at"`
	StopAt      string     `json:"stop_at"`
	Simulated   bool       `json:"simulated"`
	Source      *Source    `json:"source"`
	Decisions   []Decision `json:"decisions"`
}

// Request is a request the fake received: method, path with query and the
// authentication it carried.
type Request struct {
	Method, Path, APIKey, Bearer string
}

// LAPI is a running fake Local API.
type LAPI struct {
	*httptest.Server
	APIKey, MachineID, Password string

	mu       sync.Mutex
	alerts   []Alert
	nextID   int64
	tokens   map[string]bool
	Requests []Request
	// Down makes every request answer 503.
	Down bool
}

// New starts a fake Local API accepting the bouncer key and the machine
// login given.
func New(apiKey, machineID, password string) *LAPI {
	l := &LAPI{APIKey: apiKey, MachineID: machineID, Password: password, tokens: map[string]bool{}, nextID: 1}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/watchers/login", l.login)
	mux.HandleFunc("GET /v1/decisions", l.bouncer(l.decisions))
	mux.HandleFunc("GET /v1/alerts", l.machine(l.listAlerts))
	mux.HandleFunc("POST /v1/alerts", l.machine(l.pushAlerts))
	mux.HandleFunc("DELETE /v1/decisions", l.machine(l.deleteDecisions))
	mux.HandleFunc("DELETE /v1/decisions/{id}", l.machine(l.deleteDecision))
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		l.Requests = append(l.Requests, Request{Method: r.Method, Path: r.URL.RequestURI(), APIKey: r.Header.Get("X-Api-Key"), Bearer: bearer})
		down := l.Down
		l.mu.Unlock()
		if down {
			http.Error(w, `{"message":"unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	return l
}

// Add keeps an alert with its decisions, as a detection would.
func (l *LAPI) Add(a Alert) Alert {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.add(a)
}

func (l *LAPI) add(a Alert) Alert {
	a.ID = l.nextID
	l.nextID++
	if a.CreatedAt == "" {
		a.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	for i := range a.Decisions {
		a.Decisions[i].ID = l.nextID
		l.nextID++
		if a.Decisions[i].Until == "" {
			if d, err := time.ParseDuration(a.Decisions[i].Duration); err == nil {
				a.Decisions[i].Until = time.Now().UTC().Add(d).Format(time.RFC3339)
			}
		}
	}
	l.alerts = append(l.alerts, a)
	return a
}

// Active is every active decision.
func (l *LAPI) Active() []Decision {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Decision{}
	for _, a := range l.alerts {
		out = append(out, a.Decisions...)
	}
	return out
}

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (l *LAPI) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MachineID string `json:"machine_id"`
		Password  string `json:"password"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.MachineID != l.MachineID || in.Password != l.Password {
		write(w, http.StatusUnauthorized, map[string]any{"code": 401, "message": "incorrect Username or Password"})
		return
	}
	l.mu.Lock()
	token := fmt.Sprintf("token-%d", len(l.tokens)+1)
	l.tokens[token] = true
	l.mu.Unlock()
	write(w, http.StatusOK, map[string]any{"code": 200, "expire": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "token": token})
}

func (l *LAPI) bouncer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != l.APIKey {
			write(w, http.StatusForbidden, map[string]string{"message": "access forbidden"})
			return
		}
		next(w, r)
	}
}

func (l *LAPI) machine(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		l.mu.Lock()
		ok := l.tokens[bearer]
		l.mu.Unlock()
		if !ok {
			write(w, http.StatusUnauthorized, map[string]any{"code": 401, "message": "Token is expired"})
			return
		}
		next(w, r)
	}
}

// decisions answers null when there are none, as the Local API does.
func (l *LAPI) decisions(w http.ResponseWriter, _ *http.Request) {
	d := l.Active()
	if len(d) == 0 {
		write(w, http.StatusOK, nil)
		return
	}
	write(w, http.StatusOK, d)
}

func (l *LAPI) listAlerts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Alert{}
	for _, a := range l.alerts {
		if q.Get("has_active_decision") == "true" && len(a.Decisions) == 0 {
			continue
		}
		if q.Get("include_capi") == "false" && len(a.Decisions) > 0 && strings.EqualFold(a.Decisions[0].Origin, "CAPI") {
			continue
		}
		out = append(out, a)
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n < len(out) {
		out = out[:n]
	}
	write(w, http.StatusOK, out)
}

func (l *LAPI) pushAlerts(w http.ResponseWriter, r *http.Request) {
	var in []Alert
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := []string{}
	for _, a := range in {
		a.MachineID = l.MachineID
		a = l.add(a)
		ids = append(ids, strconv.FormatInt(a.ID, 10))
	}
	write(w, http.StatusCreated, ids)
}

func (l *LAPI) remove(keep func(Decision) bool) int {
	n := 0
	for i := range l.alerts {
		kept := []Decision{}
		for _, d := range l.alerts[i].Decisions {
			if keep(d) {
				kept = append(kept, d)
			} else {
				n++
			}
		}
		l.alerts[i].Decisions = kept
	}
	return n
}

func (l *LAPI) deleteDecisions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	value := q.Get("ip")
	if value == "" {
		value = q.Get("range")
	}
	l.mu.Lock()
	n := l.remove(func(d Decision) bool { return value == "" || d.Value != value })
	l.mu.Unlock()
	write(w, http.StatusOK, map[string]string{"nbDeleted": strconv.Itoa(n)})
}

func (l *LAPI) deleteDecision(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	l.mu.Lock()
	n := l.remove(func(d Decision) bool { return d.ID != id })
	l.mu.Unlock()
	write(w, http.StatusOK, map[string]string{"nbDeleted": strconv.Itoa(n)})
}
