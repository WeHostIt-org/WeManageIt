package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/collector"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/profiles"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/pyroscope"

	"wemanageit/internal/tenancy/workload"
)

// Profiles: the Pyroscope add-on is the profile store. Senders push to
// Core, which checks the ingest token, stamps the labels a sender can't
// set and forwards; collectors read what to profile from Core; Observe ›
// Profiles reads through Core with each person's own scope.

// signalPprof lets a token (the Alloy Gateway's own) scrape Core's pprof
// endpoints. People can't create tokens with it.
const signalPprof = "pprof"

// ProfilerState is an installed Alloy Profiler, as the add-ons module
// reports it.
type ProfilerState struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	Status   string `json:"status"`
}

func (m *Module) registerProfiles(private, public *http.ServeMux) {
	// Token-authenticated, at Core's address like /otlp.
	public.HandleFunc("POST /push.v1.PusherService/Push", m.profilePush)
	public.HandleFunc("POST /ingest", m.profileIngest)
	public.HandleFunc("GET "+collector.PprofPath+"/debug/pprof/{profile}", m.corePprof)
	public.HandleFunc("GET "+collector.TargetsPath, m.profileTargetsSD)

	private.HandleFunc("GET /api/observe/profiles/status", m.profilesStatus)
	private.HandleFunc("GET /api/observe/profiles/types", m.profileTypes)
	private.HandleFunc("GET /api/observe/profiles/labels", m.profileLabels)
	private.HandleFunc("GET /api/observe/profiles/labels/{name}/values", m.profileLabelValues)
	private.HandleFunc("POST /api/observe/profiles/flamegraph", m.profileFlame)
	private.HandleFunc("POST /api/observe/profiles/diff", m.profileDiff)
	private.HandleFunc("POST /api/observe/profiles/series", m.profileSeries)
	private.HandleFunc("GET /api/observe/profiles/targets", m.listProfileTargets)
	private.HandleFunc("POST /api/observe/profiles/targets", m.createProfileTarget)
	private.HandleFunc("PUT /api/observe/profiles/targets/{id}", m.updateProfileTarget)
	private.HandleFunc("DELETE /api/observe/profiles/targets/{id}", m.deleteProfileTarget)
}

// profileStore is the running Pyroscope add-on Core reaches, if any.
func (m *Module) profileStore(ctx context.Context) (AddonState, bool) {
	if m.Addons == nil {
		return AddonState{}, false
	}
	for _, a := range m.Addons(ctx) {
		if a.Signal == "profiles" && a.Installed && a.URL != "" {
			return a, true
		}
	}
	return AddonState{}, false
}

// storeClient sends pushes on to the store, an address Core installed.
var storeClient = guard.Client(guard.Options{AllowPrivate: true, Timeout: 30 * time.Second})

// connectError writes a Connect error, which Alloy and the SDKs log.
func connectError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": msg})
}

// profileStamp is what Core sets on a token's profiles. Core's own
// collectors (Gateway tokens) name the Profile Target they scraped, which
// Core turns into its Server and service.
func (m *Module) profileStamp(ctx context.Context, t *IngestToken) profiles.Stamp {
	s := profiles.Stamp{Environment: t.EnvironmentID, Tenant: t.WorkspaceID, Fixed: t.FixedLabels}
	if strings.HasPrefix(t.ManagedBy, "addon:") && t.EnvironmentID == "" {
		cache := map[string][3]string{}
		s.Target = func(id string) (string, string, bool) {
			if v, ok := cache[id]; ok {
				return v[0], v[1], v[2] != ""
			}
			var env *string
			var service string
			err := m.DB.QueryRow(ctx, `SELECT environment_id::text, service FROM obs_profile_targets WHERE id::text=$1 AND enabled`, id).Scan(&env, &service)
			v := [3]string{"", "", ""}
			if err == nil {
				v[1], v[2] = service, "ok"
				if env != nil {
					v[0] = *env
				}
			}
			cache[id] = v
			return v[0], v[1], v[2] != ""
		}
	}
	return s
}

// forwardProfiles sends a request on to the store. Without one, profiles
// are dropped: collectors installed before Pyroscope keep running quietly.
func (m *Module) forwardProfiles(w http.ResponseWriter, r *http.Request, path, rawQuery, ctype string, body []byte, ok func()) {
	store, found := m.profileStore(r.Context())
	if !found {
		ok()
		return
	}
	u := strings.TrimRight(store.URL, "/") + path
	if rawQuery != "" {
		u += "?" + rawQuery
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		connectError(w, 500, "internal", "the profile could not be forwarded")
		return
	}
	req.Header.Set("Content-Type", ctype)
	resp, err := storeClient.Do(req)
	if err != nil {
		w.Header().Set("Retry-After", "10")
		connectError(w, http.StatusServiceUnavailable, "unavailable", "the profile store is unavailable; retry")
		return
	}
	defer resp.Body.Close()
	msg, _ := guard.ReadLimited(resp.Body, 4096)
	switch {
	case resp.StatusCode < 300:
		ok()
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		w.Header().Set("Retry-After", "10")
		connectError(w, http.StatusServiceUnavailable, "unavailable", "the profile store is busy; retry")
	default:
		connectError(w, http.StatusBadRequest, "invalid_argument", "the profile store refused the profile: "+guard.Scrub(clipText(string(msg), 300)))
	}
}

func clipText(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// profilePush serves push.v1.PusherService/Push, the Connect call Alloy's
// pyroscope.write and the SDKs make.
func (m *Module) profilePush(w http.ResponseWriter, r *http.Request) {
	t, ok := m.authIngest(w, r, "profiles")
	if !ok {
		return
	}
	body, ok := m.readBody(w, r, t, false)
	if !ok {
		return
	}
	isJSON := profiles.IsJSON(r.Header.Get("Content-Type"))
	push, err := profiles.DecodePush(body, isJSON)
	if err == nil {
		err = push.StampAll(m.profileStamp(r.Context(), t))
	}
	if err != nil {
		connectError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	out, err := push.Encode()
	if err != nil {
		connectError(w, 500, "internal", "the profile could not be forwarded")
		return
	}
	m.forwardProfiles(w, r, "/push.v1.PusherService/Push", "", push.ContentType(), out, func() {
		// PushResponse is empty.
		if isJSON {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{}")
			return
		}
		w.Header().Set("Content-Type", "application/proto")
		w.WriteHeader(http.StatusOK)
	})
}

// legacyParams are the /ingest query parameters passed on.
var legacyParams = []string{"from", "until", "format", "sampleRate", "spyName", "units", "aggregationType"}

// profileIngest serves Pyroscope's older /ingest, used by older SDKs: the
// labels travel in the name parameter, app{key=value,...}.
func (m *Module) profileIngest(w http.ResponseWriter, r *http.Request) {
	t, ok := m.authIngest(w, r, "profiles")
	if !ok {
		return
	}
	body, ok := m.readBody(w, r, t, false)
	if !ok {
		return
	}
	in := r.URL.Query()
	name, err := profiles.ParseLegacyName(in.Get("name"))
	if err == nil {
		name.Labels, err = m.profileStamp(r.Context(), t).Apply(name.Labels)
	}
	var stamped string
	if err == nil {
		stamped, err = name.String()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	q := url.Values{"name": {stamped}}
	for _, k := range legacyParams {
		if v := in.Get(k); v != "" {
			q.Set(k, v)
		}
	}
	ctype := r.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	m.forwardProfiles(w, r, "/ingest", q.Encode(), ctype, body, func() { w.WriteHeader(http.StatusOK) })
}

// pprofProfiles are the profiles Core serves about itself.
var pprofProfiles = []string{"profile", "allocs", "heap", "goroutine"}

// corePprof serves Core's own profiles to the Alloy Gateway: only to a
// token WeManageIt issued it, never to people.
func (m *Module) corePprof(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.authIngest(w, r, signalPprof); !ok {
		return
	}
	name := r.PathValue("profile")
	if !slices.Contains(pprofProfiles, name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if name != "profile" {
		if err := pprof.Lookup(name).WriteTo(w, 0); err != nil {
			http.Error(w, "the profile could not be written", http.StatusInternalServerError)
		}
		return
	}
	secs, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
	if secs <= 0 {
		secs = 10
	}
	secs = min(secs, 30)
	var buf bytes.Buffer
	if err := pprof.StartCPUProfile(&buf); err != nil {
		// Another CPU profile is running in this process.
		http.Error(w, "a CPU profile is already being recorded", http.StatusConflict)
		return
	}
	select {
	case <-time.After(time.Duration(secs) * time.Second):
	case <-r.Context().Done():
	}
	pprof.StopCPUProfile()
	_, _ = w.Write(buf.Bytes())
}

// profileSD is one entry of an HTTP service discovery list.
type profileSD struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}

// profileTargetsSD lists what a collector should profile. It is empty
// while no profile store is in use.
func (m *Module) profileTargetsSD(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	signal := "profiles"
	switch kind {
	case collector.TargetsCore, collector.TargetsHTTP, collector.TargetsHTTPS:
		signal = signalPprof
	case collector.TargetsContainers, collector.TargetsScrape:
	default:
		http.Error(w, "unknown kind of targets", http.StatusBadRequest)
		return
	}
	t, ok := m.authIngest(w, r, signal)
	if !ok {
		return
	}
	out := []profileSD{}
	if _, ok := m.profileStore(r.Context()); ok {
		switch kind {
		case collector.TargetsCore:
			out = m.coreTarget(r.Context())
		case collector.TargetsHTTP, collector.TargetsHTTPS:
			out = m.manualTargets(r.Context(), kind)
		default:
			if t.EnvironmentID == "" {
				http.Error(w, "this token is not bound to a Server", http.StatusForbidden)
				return
			}
			if m.Containers != nil {
				if rows, err := m.Containers(r.Context(), t.EnvironmentID); err == nil {
					out = containerProfileTargets(rows, kind == collector.TargetsScrape)
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

// coreTarget is Core itself, at its public address.
func (m *Module) coreTarget(ctx context.Context) []profileSD {
	u, err := url.Parse(m.coreURL(ctx))
	if err != nil || u.Host == "" {
		return []profileSD{}
	}
	host := u.Host
	if u.Port() == "" {
		port := "443"
		if u.Scheme == "http" {
			port = "80"
		}
		host = net.JoinHostPort(u.Hostname(), port)
	}
	return []profileSD{{Targets: []string{host}, Labels: map[string]string{"service_name": "wemanageit-core",
		"__profile_path_prefix__": strings.TrimRight(u.Path, "/") + collector.PprofPath}}}
}

// manualTargets are the enabled Profile Targets of one scheme. Each names
// itself with wmi_target, which Core turns into its Server at ingest.
func (m *Module) manualTargets(ctx context.Context, scheme string) []profileSD {
	out := []profileSD{}
	list, err := m.profileTargets(ctx, "WHERE enabled")
	if err != nil {
		return out
	}
	for _, pt := range list {
		u, err := url.Parse(pt.URL)
		if err != nil || u.Scheme != scheme {
			continue
		}
		labels := map[string]string{"service_name": pt.Service, profiles.TargetLabel: pt.ID}
		if p := strings.TrimRight(u.Path, "/"); p != "" {
			labels["__profile_path_prefix__"] = p
		}
		out = append(out, profileSD{Targets: []string{u.Host}, Labels: labels})
	}
	return out
}

// Container labels that ask the Profiler to scrape a container's pprof.
const (
	profileScrapeLabel = "wemanageit.profiles.scrape"
	profilePortLabel   = "wemanageit.profiles.port"
	profilePathLabel   = "wemanageit.profiles.path"
)

// containerProfileTargets turns a Server's running containers into eBPF
// targets (by container ID) or, for scrape, the pprof endpoints of the
// containers labelled for it (by their address on the Docker network,
// which the Profiler reaches from the host network).
func containerProfileTargets(rows []map[string]any, scrape bool) []profileSD {
	out := []profileSD{}
	for _, row := range rows {
		if str(row, "State") != "running" {
			continue
		}
		id := str(row, "Id")
		labels := map[string]string{}
		if raw, ok := row["Labels"].(map[string]any); ok {
			for k, v := range raw {
				if s, ok := v.(string); ok {
					labels[k] = s
				}
			}
		}
		name := ""
		if names, ok := row["Names"].([]any); ok && len(names) > 0 {
			name, _ = names[0].(string)
			name = strings.TrimPrefix(name, "/")
		}
		service := labels["com.docker.compose.service"]
		if service == "" {
			service = name
		}
		l := map[string]string{"service_name": service, "container": name}
		if p := labels["com.docker.compose.project"]; p != "" {
			l["compose_project"] = p
		}
		if !scrape {
			if len(id) < 12 {
				continue
			}
			l["__container_id__"] = id
			out = append(out, profileSD{Targets: []string{name}, Labels: l})
			continue
		}
		// A tenant's container chooses its own labels (its image's): it is
		// never scraped on their say.
		if workload.LabelsUntrusted(labels, name) || !strings.EqualFold(labels[profileScrapeLabel], "true") {
			continue
		}
		port, err := strconv.Atoi(labels[profilePortLabel])
		if err != nil || port < 1 || port > 65535 {
			continue
		}
		ip := ""
		if ns, ok := row["NetworkSettings"].(map[string]any); ok {
			if nets, ok := ns["Networks"].(map[string]any); ok {
				names := make([]string, 0, len(nets))
				for n := range nets {
					names = append(names, n)
				}
				slices.Sort(names)
				for _, n := range names {
					nm, _ := nets[n].(map[string]any)
					if a := str(nm, "IPAddress"); a != "" {
						ip = a
						break
					}
				}
			}
		}
		if ip == "" {
			continue
		}
		if p := labels[profilePathLabel]; strings.HasPrefix(p, "/") && !strings.ContainsAny(p, "?#") {
			l["__profile_path_prefix__"] = strings.TrimRight(p, "/")
		}
		out = append(out, profileSD{Targets: []string{net.JoinHostPort(ip, strconv.Itoa(port))}, Labels: l})
	}
	return out
}

// ProfilesStatus is what Observe › Profiles shows about collection.
type ProfilesStatus struct {
	Store struct {
		Installed bool   `json:"installed"`
		ID        string `json:"id"`
		Server    string `json:"server"`
		State     string `json:"state"`
	} `json:"store"`
	Gateways []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Server   string `json:"server"`
		Profiles bool   `json:"profiles"`
	} `json:"gateways"`
	Profilers []ProfilerState `json:"profilers"`
	Admin     bool            `json:"admin"`
}

func (m *Module) profilesStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var s ProfilesStatus
	s.Admin = isAdmin(r)
	if store, ok := m.profileStore(ctx); ok {
		s.Store.Installed, s.Store.ID, s.Store.Server, s.Store.State = true, store.ID, store.Server, store.State
	} else if m.Addons != nil {
		for _, a := range m.Addons(ctx) {
			if a.Signal == "profiles" {
				s.Store.ID, s.Store.Server, s.Store.State = a.ID, a.Server, a.State
			}
		}
	}
	s.Profilers = []ProfilerState{}
	if m.Profilers != nil {
		s.Profilers = m.Profilers(ctx)
	}
	if !s.Admin {
		// Where collection runs is an administrator's business; a person
		// sees the Servers they reach.
		reach := platform.Reaching(r, "read")
		s.Profilers = slices.DeleteFunc(s.Profilers, func(p ProfilerState) bool { return !reach("server", p.ServerID) })
	}
	if s.Admin && m.Collectors != nil {
		for _, c := range m.Collectors(ctx) {
			s.Gateways = append(s.Gateways, struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Server   string `json:"server"`
				Profiles bool   `json:"profiles"`
			}{c.ID, c.Name, c.Server, strings.Contains(c.Config, "pyroscope.write")})
		}
	}
	if s.Gateways == nil {
		s.Gateways = []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Server   string `json:"server"`
			Profiles bool   `json:"profiles"`
		}{}
	}
	platform.JSON(w, 200, s)
}

// errNoStore is the answer while no Pyroscope add-on is in use.
var errNoStore = errors.New("Install the Pyroscope add-on to keep profiles")

// profilesFor is the built-in profiles source, scoped.
func (m *Module) profilesFor(ctx context.Context, sc profiles.Scope) (*pyroscope.Source, error) {
	store, ok := m.profileStore(ctx)
	if !ok {
		return nil, errNoStore
	}
	src, err := pyroscope.NewClient(sources.Config{UID: query.UIDProfiles, Kind: "pyroscope", Name: "WeManageIt profiles", URL: store.URL, AllowPrivate: true},
		sources.Deps{HTTP: guard.Client})
	if err != nil {
		return nil, err
	}
	return src.Scoped(sc), nil
}

// profilesForRequest is the built-in source scoped to the caller.
func (m *Module) profilesForRequest(r *http.Request) (*pyroscope.Source, error) {
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		return nil, err
	}
	return m.profilesFor(r.Context(), profiles.Scope{Scope: scope, Admin: isAdmin(r)})
}

// maxProfileRange is the longest range one flame graph merges.
const maxProfileRange = 7 * 24 * time.Hour

// profileRange reads from and to, defaulting to the last hour.
func profileRange(from, to string) (time.Time, time.Time, error) {
	now := time.Now()
	t, err := ParseTime(to, now, true)
	if err != nil {
		return t, t, err
	}
	f := t.Add(-time.Hour)
	if from != "" {
		if f, err = ParseTime(from, now, false); err != nil {
			return f, t, err
		}
	}
	if !t.After(f) {
		return f, t, errors.New("The end of the range must be after its start")
	}
	if t.Sub(f) > maxProfileRange {
		return f, t, errors.New("Choose at most 7 days of profiles")
	}
	return f, t, nil
}

// profileCall runs one read for the caller, within the query limits.
func (m *Module) profileCall(w http.ResponseWriter, r *http.Request, run func(ctx context.Context, src *pyroscope.Source) (any, error)) {
	src, err := m.profilesForRequest(r)
	if errors.Is(err, errNoStore) {
		platform.Error(w, 404, m.noProfileStore())
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	out, err := run(ctx, src)
	if err != nil {
		writeErr(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) profileTypes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, err := profileRange(q.Get("from"), q.Get("to"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.profileCall(w, r, func(ctx context.Context, src *pyroscope.Source) (any, error) { return src.Types(ctx, from, to) })
}

func (m *Module) profileLabels(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, err := profileRange(q.Get("from"), q.Get("to"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.profileCall(w, r, func(ctx context.Context, src *pyroscope.Source) (any, error) {
		return src.LabelNames(ctx, q.Get("selector"), from, to)
	})
}

func (m *Module) profileLabelValues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, err := profileRange(q.Get("from"), q.Get("to"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	name := r.PathValue("name")
	m.profileCall(w, r, func(ctx context.Context, src *pyroscope.Source) (any, error) {
		return src.LabelValues(ctx, name, q.Get("selector"), from, to)
	})
}

// ProfileQuery selects profiles of one type over a range.
type ProfileQuery struct {
	ProfileType string   `json:"profileType"`
	Selector    string   `json:"selector"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	Spans       []string `json:"spans"`
	MaxNodes    int      `json:"maxNodes"`
	GroupBy     []string `json:"groupBy"`
	Step        float64  `json:"step"`
}

func (q ProfileQuery) rangeOf() (pyroscope.Range, error) {
	from, to, err := profileRange(q.From, q.To)
	if len(q.Spans) > 100 {
		err = errors.New("At most 100 spans")
	}
	return pyroscope.Range{Type: q.ProfileType, Selector: q.Selector, From: from, To: to, Spans: q.Spans, MaxNodes: q.MaxNodes}, err
}

func (m *Module) profileFlame(w http.ResponseWriter, r *http.Request) {
	var in ProfileQuery
	if !platform.Decode(w, r, &in) {
		return
	}
	rg, err := in.rangeOf()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.profileCall(w, r, func(ctx context.Context, src *pyroscope.Source) (any, error) { return src.Flame(ctx, rg) })
}

func (m *Module) profileSeries(w http.ResponseWriter, r *http.Request) {
	var in ProfileQuery
	if !platform.Decode(w, r, &in) {
		return
	}
	rg, err := in.rangeOf()
	if err != nil || len(in.GroupBy) > 5 {
		platform.Error(w, 400, errText(err, "Group by at most 5 labels"))
		return
	}
	// About 300 points, and never more than 600.
	step, span := time.Duration(in.Step*float64(time.Second)), rg.To.Sub(rg.From)
	if step < span/600 {
		step = span / 300
	}
	m.profileCall(w, r, func(ctx context.Context, src *pyroscope.Source) (any, error) {
		return src.Totals(ctx, rg, in.GroupBy, step)
	})
}

func errText(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	return fallback
}

// ProfileDiffInput compares a baseline range with a comparison range.
type ProfileDiffInput struct {
	ProfileType string `json:"profileType"`
	Baseline    struct {
		Selector string `json:"selector"`
		From     string `json:"from"`
		To       string `json:"to"`
	} `json:"baseline"`
	Comparison struct {
		Selector string `json:"selector"`
		From     string `json:"from"`
		To       string `json:"to"`
	} `json:"comparison"`
	MaxNodes int `json:"maxNodes"`
}

func (m *Module) profileDiff(w http.ResponseWriter, r *http.Request) {
	var in ProfileDiffInput
	if !platform.Decode(w, r, &in) {
		return
	}
	left, err := ProfileQuery{ProfileType: in.ProfileType, Selector: in.Baseline.Selector, From: in.Baseline.From, To: in.Baseline.To, MaxNodes: in.MaxNodes}.rangeOf()
	if err != nil {
		platform.Error(w, 400, "Baseline: "+err.Error())
		return
	}
	right, err := ProfileQuery{ProfileType: in.ProfileType, Selector: in.Comparison.Selector, From: in.Comparison.From, To: in.Comparison.To, MaxNodes: in.MaxNodes}.rangeOf()
	if err != nil {
		platform.Error(w, 400, "Comparison: "+err.Error())
		return
	}
	m.profileCall(w, r, func(ctx context.Context, src *pyroscope.Source) (any, error) { return src.Diff(ctx, left, right) })
}

// ProfileTarget is a Go pprof endpoint the Alloy Gateway scrapes.
type ProfileTarget struct {
	ID            string    `json:"id"`
	Service       string    `json:"service"`
	URL           string    `json:"url"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Enabled       bool      `json:"enabled"`
	CreatedBy     string    `json:"createdBy"`
	UpdatedAt     time.Time `json:"updatedAt"`
	Version       int       `json:"version"`
}

// ProfileTargetInput creates or replaces a Profile Target.
type ProfileTargetInput struct {
	Service       string `json:"service"`
	URL           string `json:"url"`
	EnvironmentID string `json:"environmentId"`
	Enabled       bool   `json:"enabled"`
	Version       int    `json:"version"`
}

func (m *Module) profileTargets(ctx context.Context, where string, args ...any) ([]ProfileTarget, error) {
	rows, err := m.DB.Query(ctx, `SELECT t.id::text, t.service, t.url, coalesce(t.environment_id::text,''), coalesce(e.name,''), t.enabled, t.created_by, t.updated_at, t.version
		FROM obs_profile_targets t LEFT JOIN environments e ON e.id=t.environment_id `+strings.Replace(where, "WHERE ", "WHERE t.", 1)+` ORDER BY t.service, t.url`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileTarget{}
	for rows.Next() {
		var t ProfileTarget
		if err := rows.Scan(&t.ID, &t.Service, &t.URL, &t.EnvironmentID, &t.Server, &t.Enabled, &t.CreatedBy, &t.UpdatedAt, &t.Version); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// checkProfileTarget validates an input; the address is where the Gateway
// scrapes, so it may be private.
func (m *Module) checkProfileTarget(ctx context.Context, in *ProfileTargetInput) string {
	in.Service, in.URL = strings.TrimSpace(in.Service), strings.TrimSpace(in.URL)
	if in.Service == "" || len(in.Service) > 120 || strings.ContainsAny(in.Service, "\"\\{}\n\r") {
		return "service: 1–120 characters, without quotes, backslashes or braces"
	}
	u, err := url.Parse(in.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(in.URL) > 500 {
		return "url: an http or https address such as http://10.0.0.5:6060, with an optional path prefix"
	}
	if in.EnvironmentID != "" {
		var ok bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, in.EnvironmentID).Scan(&ok); !ok {
			return "environmentId: no such Server"
		}
	}
	return ""
}

func (m *Module) listProfileTargets(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	list, err := m.profileTargets(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Profile Targets could not be read")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createProfileTarget(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in ProfileTargetInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := m.checkProfileTarget(r.Context(), &in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	id := uuid.NewString()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO obs_profile_targets(id,service,url,environment_id,enabled,created_by) VALUES($1,$2,$3,nullif($4,'')::uuid,$5,$6)`,
		id, in.Service, in.URL, in.EnvironmentID, in.Enabled, user(r).Username); err != nil {
		platform.Error(w, 500, "The Profile Target could not be saved")
		return
	}
	m.audit(r, "observability.profile_target.create", "profile-target:"+id, "success", map[string]any{"service": in.Service, "url": in.URL, "environmentId": in.EnvironmentID})
	m.publishNow("/observe/profiles/targets")
	list, _ := m.profileTargets(r.Context(), "WHERE id::text=$1", id)
	if len(list) == 1 {
		platform.JSON(w, 201, list[0])
		return
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) updateProfileTarget(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in ProfileTargetInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := m.checkProfileTarget(r.Context(), &in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	id := r.PathValue("id")
	ct, err := m.DB.Exec(r.Context(), `UPDATE obs_profile_targets SET service=$2, url=$3, environment_id=nullif($4,'')::uuid, enabled=$5, updated_at=now(), version=version+1
		WHERE id::text=$1 AND version=$6`, id, in.Service, in.URL, in.EnvironmentID, in.Enabled, in.Version)
	if err != nil {
		platform.Error(w, 500, "The Profile Target could not be saved")
		return
	}
	if ct.RowsAffected() == 0 {
		if list, _ := m.profileTargets(r.Context(), "WHERE id::text=$1", id); len(list) == 0 {
			platform.Error(w, 404, "Profile Target not found")
		} else {
			platform.Error(w, 409, "The Profile Target changed elsewhere; reload and try again")
		}
		return
	}
	m.audit(r, "observability.profile_target.update", "profile-target:"+id, "success", map[string]any{"service": in.Service, "url": in.URL, "environmentId": in.EnvironmentID, "enabled": in.Enabled})
	m.publishNow("/observe/profiles/targets")
	list, _ := m.profileTargets(r.Context(), "WHERE id::text=$1", id)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}

// deleteProfileTarget stops scraping an endpoint. Profiles already kept
// stay in the store until its retention removes them.
func (m *Module) deleteProfileTarget(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	ct, err := m.DB.Exec(r.Context(), `DELETE FROM obs_profile_targets WHERE id::text=$1`, id)
	if err != nil {
		platform.Error(w, 500, "The Profile Target could not be removed")
		return
	}
	if ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Profile Target not found")
		return
	}
	m.audit(r, "observability.profile_target.delete", "profile-target:"+id, "success", nil)
	m.publishNow("/observe/profiles/targets")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ProvisionProfiler fills in an Alloy Profiler's provided parameters: its
// configuration, a token bound to its Server that may send only profiles,
// and Core's authority. installed binds the token to the deployment;
// failed deletes it.
func (m *Module) ProvisionProfiler(ctx context.Context, environmentID, name string) (map[string]string, func(context.Context, string), func(context.Context), error) {
	core := m.coreURL(ctx)
	if core == "" {
		return nil, nil, nil, errors.New("Set Core's public address (Settings › Authentication) first: the profiler sends to it")
	}
	if environmentID == "" {
		return nil, nil, nil, errors.New("Choose the Server to profile")
	}
	ca := m.coreCA(ctx, core)
	if len(ca) > maxCA {
		return nil, nil, nil, errors.New("Core's certificate authority is too long to hand to the profiler")
	}
	cfg, err := collector.Profiler(collector.Plan{Name: name, Core: core, CA: ca != ""})
	if err != nil {
		return nil, nil, nil, err
	}
	if len(cfg) > maxProvided {
		return nil, nil, nil, errors.New("The profiler's configuration is too long")
	}
	var server string
	if m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, environmentID).Scan(&server) != nil {
		return nil, nil, nil, errors.New("Server not found")
	}
	tok, d := newToken()
	id := uuid.NewString()
	if _, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,environment_id,created_by,managed_by) VALUES($1,$2,$3,$4,$5,$6::uuid,'WeManageIt','addon:')`,
		id, "Alloy Profiler on "+server, d, tok[:len(tokenPrefix)+4], []string{"profiles"}, environmentID); err != nil {
		return nil, nil, nil, errors.New("The profiler's ingest token could not be created")
	}
	installed := func(ctx context.Context, deployment string) {
		_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET managed_by=$2 WHERE id=$1`, id, "addon:"+deployment)
		m.publishNow("/observe/profiles", "/observe/ingest-tokens")
	}
	failed := func(ctx context.Context) {
		_, _ = m.DB.Exec(ctx, `DELETE FROM obs_ingest_tokens WHERE id=$1`, id)
	}
	return map[string]string{"ALLOY_CONFIG": cfg, "WMI_INGEST_TOKEN": tok, "CORE_CA": ca}, installed, failed, nil
}
