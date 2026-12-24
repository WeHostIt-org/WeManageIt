package uptime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Monitor is a monitor as the API shows it. Secret settings are never
// returned: Secrets lists which are set.
type Monitor struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	ParentID    *string         `json:"parentId"`
	Description string          `json:"description"`
	Spec        json.RawMessage `json:"spec"`
	// Secrets lists the secret settings that are stored, as paths such as
	// auth.password.
	Secrets              []string  `json:"secrets"`
	IntervalSeconds      int       `json:"intervalSeconds"`
	RetryIntervalSeconds int       `json:"retryIntervalSeconds"`
	MaxRetries           int       `json:"maxRetries"`
	ResendEvery          int       `json:"resendEvery"`
	Active               bool      `json:"active"`
	Weight               int       `json:"weight"`
	Resource             *Resource `json:"resource"`
	ProxyID              *string   `json:"proxyId"`
	Tags                 []Tagged  `json:"tags"`
	Alerters             []string  `json:"alerters"`
	CertExpiry           bool      `json:"certExpiry"`
	DomainExpiry         bool      `json:"domainExpiry"`
	// Vantage is where the monitor is checked from (empty: the default).
	Vantage   Vantage   `json:"vantage"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	State     State     `json:"state"`
	// PushToken is returned once, when a push monitor is created or its
	// token is replaced.
	PushToken string `json:"pushToken,omitempty"`
}

// Tagged is a tag on a monitor, with the monitor's value for it.
type Tagged struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
	Value string `json:"value"`
}

// State is a monitor's current state and recent uptime.
type State struct {
	// Status is up, down, pending, maintenance, paused or unknown.
	Status     string      `json:"status"`
	LastCheck  *time.Time  `json:"lastCheck"`
	LastChange *time.Time  `json:"lastChange"`
	LatencyMs  *int        `json:"latencyMs"`
	Message    string      `json:"message"`
	Cert       *probe.Cert `json:"cert"`
	// Uptime is the share of up checks, 0â€“1, over 24 hours, 30 days and a
	// year; nil when nothing was checked.
	Uptime24h *float64 `json:"uptime24h"`
	Uptime30d *float64 `json:"uptime30d"`
	Uptime1y  *float64 `json:"uptime1y"`
	// AvgLatency24h is the average response time in milliseconds.
	AvgLatency24h *float64 `json:"avgLatency24h"`
	// Recent are the latest beats, oldest first, for the beat bar.
	Recent []Beat `json:"recent,omitempty"`
}

// Beat is one check result.
type Beat struct {
	At        time.Time `json:"at"`
	Status    int       `json:"status"`
	LatencyMs *int      `json:"latencyMs"`
	Message   string    `json:"message"`
	Vantage   string    `json:"vantage"`
	Important bool      `json:"important"`
}

// MonitorInput creates or replaces a monitor.
type MonitorInput struct {
	Name                 string          `json:"name"`
	Type                 string          `json:"type"`
	ParentID             *string         `json:"parentId"`
	Description          string          `json:"description"`
	Spec                 json.RawMessage `json:"spec"`
	IntervalSeconds      int             `json:"intervalSeconds"`
	RetryIntervalSeconds int             `json:"retryIntervalSeconds"`
	MaxRetries           int             `json:"maxRetries"`
	ResendEvery          int             `json:"resendEvery"`
	Active               *bool           `json:"active"`
	Weight               int             `json:"weight"`
	Resource             *Resource       `json:"resource"`
	ProxyID              *string         `json:"proxyId"`
	Tags                 []Tagged        `json:"tags"`
	Alerters             []string        `json:"alerters"`
	CertExpiry           *bool           `json:"certExpiry"`
	DomainExpiry         bool            `json:"domainExpiry"`
	// Vantage is where it is checked from; nil keeps the stored choice
	// (the default for a new monitor).
	Vantage *Vantage `json:"vantage"`
	// ClearSecrets lists secret paths to remove; other secrets left empty
	// keep their stored value.
	ClearSecrets []string `json:"clearSecrets"`
	Version      int      `json:"version"`
}

// secretPaths are the spec settings stored sealed and never returned.
var secretPaths = []string{
	"body", "headers", "remoteBrowser", "databaseConnectionString", "steamApiKey",
	"auth.password", "auth.token", "auth.clientSecret", "auth.tlsKey",
	"grpc.metadata", "grpc.body", "mqtt.password", "kafka.saslPassword",
	"radius.password", "radius.secret", "snmp.community", "snmp.authKey", "snmp.privKey",
	"ssh.password", "ssh.privateKey", "ssh.passphrase", "rabbitmq.password", "globalping.token", "proxy.password",
	journeySecrets,
}

// userinfoPaths are spec addresses whose credentials (user:password@) are
// sealed like the secret paths: the spec keeps the address without them,
// and the secret "<path>@" holds "userinfo@host", put back only while the
// address still names that host.
var userinfoPaths = []string{"url", "rabbitmq.nodes"}

// specParent is the map holding path's last key, or nil.
func specParent(spec map[string]any, p string, create bool) (map[string]any, string) {
	a, b, nested := strings.Cut(p, ".")
	if !nested {
		return spec, p
	}
	child, ok := spec[a].(map[string]any)
	if !ok {
		if !create {
			return nil, ""
		}
		child = map[string]any{}
		spec[a] = child
	}
	return child, b
}

// stripUserinfo removes an address's credentials, returning them as
// "userinfo@host".
func stripUserinfo(raw string) (string, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil || u.Host == "" {
		return raw, "", false
	}
	cred := u.User.String() + "@" + u.Host
	u.User = nil
	return u.String(), cred, true
}

// restoreUserinfo puts cred back into raw when raw has none and names the
// same host.
func restoreUserinfo(raw string, cred string) string {
	i := strings.LastIndex(cred, "@")
	u, err := url.Parse(raw)
	if i < 0 || err != nil || u.User != nil || !strings.EqualFold(u.Host, cred[i+1:]) {
		return raw
	}
	withUser, err := url.Parse("http://" + cred[:i] + "@x")
	if err != nil || withUser.User == nil {
		return raw
	}
	u.User = withUser.User
	return u.String()
}

// splitUserinfo moves the userinfo paths' credentials into secrets.
func splitUserinfo(spec, secrets map[string]any) {
	for _, p := range userinfoPaths {
		parent, key := specParent(spec, p, false)
		if parent == nil {
			continue
		}
		switch v := parent[key].(type) {
		case string:
			if bare, cred, ok := stripUserinfo(v); ok {
				parent[key], secrets[p+"@"] = bare, cred
			}
		case []any:
			creds, found := make([]any, len(v)), false
			for i, x := range v {
				creds[i] = ""
				if s, ok := x.(string); ok {
					if bare, cred, ok := stripUserinfo(s); ok {
						v[i], creds[i], found = bare, cred, true
					}
				}
			}
			if found {
				secrets[p+"@"] = creds
			}
		}
	}
}

// mergeUserinfo puts the sealed credentials back into the addresses.
func mergeUserinfo(spec map[string]any, p string, cred any) {
	parent, key := specParent(spec, strings.TrimSuffix(p, "@"), false)
	if parent == nil {
		return
	}
	switch v := parent[key].(type) {
	case string:
		if c, ok := cred.(string); ok {
			parent[key] = restoreUserinfo(v, c)
		}
	case []any:
		list, _ := cred.([]any)
		for i := range v {
			s, ok := v[i].(string)
			if !ok || i >= len(list) {
				continue
			}
			if c, ok := list[i].(string); ok && c != "" {
				v[i] = restoreUserinfo(s, c)
			}
		}
	}
}

// redactSpec is a stored spec as viewers see it: secrets and address
// credentials left out, also those saved before they were sealed.
func redactSpec(raw []byte) []byte {
	spec := map[string]any{}
	if json.Unmarshal(raw, &spec) != nil {
		return raw
	}
	splitSecrets(spec)
	b, err := json.Marshal(spec)
	if err != nil {
		return raw
	}
	return b
}

var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// splitSecrets moves the secret paths out of spec into a separate map.
func splitSecrets(spec map[string]any) map[string]any {
	secrets := map[string]any{}
	for _, p := range secretPaths {
		parent, key := spec, p
		if a, b, nested := strings.Cut(p, "."); nested {
			child, ok := spec[a].(map[string]any)
			if !ok {
				continue
			}
			parent, key = child, b
		}
		v, ok := parent[key]
		if !ok {
			continue
		}
		delete(parent, key)
		if !empty(v) {
			secrets[p] = v
		}
	}
	splitUserinfo(spec, secrets)
	return secrets
}

func empty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case map[string]any:
		return len(t) == 0
	case []any:
		return len(t) == 0
	}
	return false
}

// mergeSecrets puts secrets back into spec.
func mergeSecrets(spec map[string]any, secrets map[string]any) {
	for p, v := range secrets {
		if strings.HasSuffix(p, "@") {
			continue
		}
		parent, key := spec, p
		if a, b, nested := strings.Cut(p, "."); nested {
			child, ok := spec[a].(map[string]any)
			if !ok {
				child = map[string]any{}
				spec[a] = child
			}
			parent, key = child, b
		}
		parent[key] = v
	}
	for p, v := range secrets {
		if strings.HasSuffix(p, "@") {
			mergeUserinfo(spec, p, v)
		}
	}
}

func (m *Module) openSecrets(sealed string) (map[string]any, error) {
	out := map[string]any{}
	if sealed == "" {
		return out, nil
	}
	plain, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal([]byte(plain), &out)
}

func (m *Module) sealSecrets(secrets map[string]any) (string, error) {
	if len(secrets) == 0 {
		return "", nil
	}
	b, err := json.Marshal(secrets)
	if err != nil {
		return "", err
	}
	return m.Vault.Seal(string(b)), nil
}

func secretNames(secrets map[string]any) []string {
	out := []string{}
	for k, v := range secrets {
		out = append(out, k)
		if names, ok := v.(map[string]any); ok && k == journeySecrets {
			for name := range names {
				out = append(out, k+"."+name)
			}
		}
	}
	slices.Sort(out)
	return out
}

func knownType(t string) bool {
	return slices.Contains(moduleTypes, t) || probe.Known(t)
}

func pushToken() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 32)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			panic(err)
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b)
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// validate checks a monitor and returns its spec and secrets split, with
// the stored secrets kept where the input left them empty.
func (m *Module) validate(ctx context.Context, q pgx.Tx, id string, in *MonitorInput, stored map[string]any) (map[string]any, map[string]any, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 150 {
		return nil, nil, errors.New("Name the monitor in up to 150 characters")
	}
	if !knownType(in.Type) {
		return nil, nil, fmt.Errorf("Unknown monitor type %q", in.Type)
	}
	if utf8.RuneCountInString(in.Description) > 2000 {
		return nil, nil, errors.New("Keep the description under 2000 characters")
	}
	maxInterval := 86400
	if in.Type == TypePush {
		maxInterval = 30 * 86400
	}
	if in.IntervalSeconds == 0 {
		in.IntervalSeconds = 60
	}
	if in.IntervalSeconds < 20 || in.IntervalSeconds > maxInterval {
		return nil, nil, fmt.Errorf("Check every 20 to %d seconds", maxInterval)
	}
	if in.RetryIntervalSeconds == 0 {
		in.RetryIntervalSeconds = in.IntervalSeconds
	}
	if in.RetryIntervalSeconds < 20 || in.RetryIntervalSeconds > maxInterval {
		return nil, nil, fmt.Errorf("Retry every 20 to %d seconds", maxInterval)
	}
	if in.MaxRetries < 0 || in.MaxRetries > 100 {
		return nil, nil, errors.New("Retries must be between 0 and 100")
	}
	if in.ResendEvery < 0 || in.ResendEvery > 10000 {
		return nil, nil, errors.New("Resend every 0 to 10000 down checks")
	}
	spec := map[string]any{}
	if len(in.Spec) > 0 && string(in.Spec) != "null" {
		if err := json.Unmarshal(in.Spec, &spec); err != nil {
			return nil, nil, errors.New("The settings must be a JSON object")
		}
	}
	delete(spec, "type")
	secrets := splitSecrets(spec)
	if err := keepJourneySecrets(secrets, stored); err != nil {
		return nil, nil, err
	}
	for k, v := range stored {
		if k == journeySecrets && !isJourney(in.Type) {
			continue
		}
		if _, given := secrets[k]; !given && !slices.Contains(in.ClearSecrets, k) {
			secrets[k] = v
		}
	}
	// Check the whole spec as the checker will see it.
	full := map[string]any{}
	b, _ := json.Marshal(spec)
	_ = json.Unmarshal(b, &full)
	mergeSecrets(full, secrets)
	full["type"] = in.Type
	var ps probe.Spec
	b, _ = json.Marshal(full)
	if err := json.Unmarshal(b, &ps); err != nil {
		return nil, nil, fmt.Errorf("Invalid settings: %v", err)
	}
	limit := in.IntervalSeconds * 800
	if in.Type == TypePush {
		limit = 0
	}
	if ps.TimeoutMs == 0 && limit > 0 {
		spec["timeoutMs"] = min(limit, 48000)
	} else if limit > 0 && (ps.TimeoutMs < 0 || ps.TimeoutMs > limit) {
		return nil, nil, errors.New("The timeout must be at most 80% of the interval")
	}
	if probe.Known(in.Type) {
		if err := probe.ValidAccepted(ps.AcceptedStatusCodes); err != nil {
			return nil, nil, err
		}
		if in.Type != "docker" {
			if err := probe.Validate(&ps); err != nil {
				return nil, nil, err
			}
		}
		if isJourney(in.Type) {
			if err := checkJourney(in, &ps); err != nil {
				return nil, nil, err
			}
		}
	}
	switch in.Type {
	case "docker", TypeStack, TypeServer, TypeKubernetes, TypeSwarm:
		if err := checkResource(in.Type, in.Resource, ps.Container); err != nil {
			return nil, nil, err
		}
		if err := m.resourceServed(in.Type, in.Resource); err != nil {
			return nil, nil, err
		}
		if hostID := in.Resource.DockerHostID; hostID != "" {
			var ok bool
			if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_docker_hosts WHERE id::text=$1)`, hostID).Scan(&ok); err != nil || !ok {
				return nil, nil, errors.New("Docker socket host not found")
			}
		}
	default:
		in.Resource = nil
	}
	if in.ParentID != nil && *in.ParentID == "" {
		in.ParentID = nil
	}
	if in.ParentID != nil {
		var parentType string
		if err := q.QueryRow(ctx, `SELECT type FROM uptime_monitors WHERE id::text=$1`, *in.ParentID).Scan(&parentType); err != nil || parentType != TypeGroup {
			return nil, nil, errors.New("The parent must be a group monitor")
		}
		// No cycles: walk up from the parent.
		cur := *in.ParentID
		for range 50 {
			if cur == id {
				return nil, nil, errors.New("A group cannot be inside itself")
			}
			var next *string
			if err := q.QueryRow(ctx, `SELECT parent_id::text FROM uptime_monitors WHERE id::text=$1`, cur).Scan(&next); err != nil || next == nil {
				break
			}
			cur = *next
		}
	}
	if in.ProxyID != nil && *in.ProxyID == "" {
		in.ProxyID = nil
	}
	if in.ProxyID != nil {
		var ok bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_proxies WHERE id::text=$1)`, *in.ProxyID).Scan(&ok); err != nil || !ok {
			return nil, nil, errors.New("Proxy not found")
		}
	}
	if in.Alerters == nil {
		in.Alerters = []string{}
	}
	for _, a := range in.Alerters {
		if !uuidPattern.MatchString(a) {
			return nil, nil, errors.New("Alerters are named by their IDs")
		}
	}
	if in.Vantage != nil {
		if err := in.Vantage.clean(in.Type); err != nil {
			return nil, nil, err
		}
	} else if probe.AgentOnly(in.Type) {
		in.Vantage = &Vantage{Where: WhereAgents, Agents: []string{}}
	}
	if len(in.Tags) > 50 {
		return nil, nil, errors.New("Use up to 50 tags")
	}
	for _, t := range in.Tags {
		if !uuidPattern.MatchString(t.ID) || utf8.RuneCountInString(t.Value) > 100 {
			return nil, nil, errors.New("Tags are named by ID with values of up to 100 characters")
		}
	}
	return spec, secrets, nil
}

// resourceModules are the modules a resource monitor needs, by type: a
// container on a Server needs Containers (one on a Docker socket host
// needs nothing more than uptime).
var resourceModules = map[string]string{TypeStack: "stacks", TypeKubernetes: "kubernetes", TypeSwarm: "swarm"}

// ErrTypeNotIncluded is returned for a monitor type Core's edition does
// not run.
var ErrTypeNotIncluded = errors.New("This monitor type is not included in this app: it checks something only the full WeManageIt manages")

// resourceServed refuses a resource monitor whose resource belongs to a
// module the edition does not serve (docs/EDITIONS.md): WeMonitorIt keeps
// Docker socket hosts, Servers and the agents' vantage points.
func (m *Module) resourceServed(kind string, r *Resource) error {
	if m.Serves == nil {
		return nil
	}
	if need, ok := resourceModules[kind]; ok && !m.Serves(need) {
		return ErrTypeNotIncluded
	}
	if kind == "docker" && r != nil && r.EnvironmentID != "" && !m.Serves("containers") {
		return errors.New("Containers on a Server are not included in this app: check the container through a Docker socket host instead")
	}
	return nil
}

func checkResource(kind string, r *Resource, container string) error {
	if r == nil {
		if kind == "docker" {
			return errors.New("Choose the server the container runs on")
		}
		return errors.New("Choose what to check")
	}
	want := map[string]string{"docker": "container", TypeStack: "stack", TypeServer: "server", TypeKubernetes: "kubernetes", TypeSwarm: "swarm"}[kind]
	if r.Kind == "" {
		r.Kind = want
	}
	if r.Kind != want {
		return fmt.Errorf("A %s monitor checks a %s", kind, want)
	}
	if r.EnvironmentID != "" && !uuidPattern.MatchString(r.EnvironmentID) {
		return errors.New("Choose a server")
	}
	if r.DockerHostID != "" && (kind != "docker" || !uuidPattern.MatchString(r.DockerHostID) || r.EnvironmentID != "") {
		return errors.New("Choose a server or a Docker socket host, not both")
	}
	if r.ID != "" && !uuidPattern.MatchString(r.ID) {
		return errors.New("Choose a stack or Swarm")
	}
	switch kind {
	case "docker":
		if r.Name == "" {
			r.Name = container
		}
		if (r.EnvironmentID == "" && r.DockerHostID == "") || r.Name == "" {
			return errors.New("Choose the server and the container")
		}
	case TypeStack:
		if r.ID == "" {
			return errors.New("Choose a stack")
		}
	case TypeServer:
		if r.EnvironmentID == "" {
			return errors.New("Choose a server")
		}
	case TypeKubernetes:
		if r.EnvironmentID == "" || strings.Count(r.Name, "/") != 2 {
			return errors.New("Choose a cluster and a workload")
		}
	case TypeSwarm:
		if r.ID == "" || r.Name == "" {
			return errors.New("Choose a Swarm and a service")
		}
	}
	if utf8.RuneCountInString(r.Name) > 300 || utf8.RuneCountInString(r.Label) > 300 {
		return errors.New("The resource name is too long")
	}
	return nil
}

const monitorColumns = `m.id,m.name,m.type,m.parent_id::text,m.description,m.spec,m.secrets,m.interval_s,m.retry_interval_s,m.max_retries,m.resend_every,
 m.active,m.weight,m.resource,m.proxy_id::text,m.alerters::text[],m.cert_expiry,m.domain_expiry,m.vantage,m.version,m.created_at,m.updated_at,
 COALESCE(s.status,'unknown'),s.last_check,s.last_change,s.latency_ms,COALESCE(s.message,''),s.cert`

const monitorFrom = ` FROM uptime_monitors m LEFT JOIN uptime_state s ON s.monitor_id=m.id`

func (m *Module) scanMonitor(row pgx.Row) (Monitor, error) {
	var mon Monitor
	var spec []byte
	var sealed string
	var cert, vantage []byte
	err := row.Scan(&mon.ID, &mon.Name, &mon.Type, &mon.ParentID, &mon.Description, &spec, &sealed, &mon.IntervalSeconds, &mon.RetryIntervalSeconds,
		&mon.MaxRetries, &mon.ResendEvery, &mon.Active, &mon.Weight, &mon.Resource, &mon.ProxyID, &mon.Alerters, &mon.CertExpiry, &mon.DomainExpiry,
		&vantage, &mon.Version, &mon.CreatedAt, &mon.UpdatedAt, &mon.State.Status, &mon.State.LastCheck, &mon.State.LastChange, &mon.State.LatencyMs, &mon.State.Message, &cert)
	if err != nil {
		return mon, err
	}
	mon.Spec = redactSpec(spec)
	_ = json.Unmarshal(vantage, &mon.Vantage)
	if mon.Vantage.Agents == nil {
		mon.Vantage.Agents = []string{}
	}
	if len(cert) > 0 {
		mon.State.Cert = &probe.Cert{}
		_ = json.Unmarshal(cert, mon.State.Cert)
	}
	secrets, err := m.openSecrets(sealed)
	if err != nil {
		return mon, err
	}
	mon.Secrets = secretNames(secrets)
	if !mon.Active {
		mon.State.Status = "paused"
	}
	if mon.Alerters == nil {
		mon.Alerters = []string{}
	}
	mon.Tags = []Tagged{}
	return mon, nil
}

// load reads monitors with their tags and uptime. where filters m.
func (m *Module) load(ctx context.Context, where string, args ...any) ([]Monitor, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+monitorColumns+monitorFrom+` `+where+` ORDER BY m.weight DESC,m.name`, args...)
	if err != nil {
		return nil, err
	}
	out := []Monitor{}
	index := map[string]int{}
	for rows.Next() {
		mon, err := m.scanMonitor(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[mon.ID] = len(out)
		out = append(out, mon)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, 0, len(out))
	for _, mon := range out {
		ids = append(ids, mon.ID)
	}
	tags, err := m.DB.Query(ctx, `SELECT mt.monitor_id::text,t.id::text,t.name,t.color,mt.value FROM uptime_monitor_tags mt JOIN uptime_tags t ON t.id=mt.tag_id
 WHERE mt.monitor_id::text=ANY($1) ORDER BY t.name,mt.value`, ids)
	if err != nil {
		return nil, err
	}
	for tags.Next() {
		var mid string
		var t Tagged
		if err := tags.Scan(&mid, &t.ID, &t.Name, &t.Color, &t.Value); err != nil {
			tags.Close()
			return nil, err
		}
		out[index[mid]].Tags = append(out[index[mid]].Tags, t)
	}
	tags.Close()
	if err := m.addUptime(ctx, out, index, ids); err != nil {
		return nil, err
	}
	return out, nil
}

func (m *Module) one(ctx context.Context, id string) (Monitor, error) {
	if !uuidPattern.MatchString(id) {
		return Monitor{}, pgx.ErrNoRows
	}
	list, err := m.load(ctx, `WHERE m.id=$1`, id)
	if err != nil {
		return Monitor{}, err
	}
	if len(list) == 0 {
		return Monitor{}, pgx.ErrNoRows
	}
	return list[0], nil
}

// hideServers empties, in each monitor's resource, the server it is on and
// the picker's label (which names the server) for someone who may read the
// monitor but not that server: a permission on a monitor does not reveal
// its server.
func hideServers(list []Monitor, reach platform.Reach) {
	for i := range list {
		if res := list[i].Resource; res != nil && res.EnvironmentID != "" && !reach("server", res.EnvironmentID) {
			hidden := *res
			hidden.EnvironmentID, hidden.Label = "", ""
			list[i].Resource = &hidden
		}
	}
}

// visible is one monitor as the person making r may see it (hideServers).
func visible(r *http.Request, mon Monitor) Monitor {
	list := []Monitor{mon}
	hideServers(list, platform.Reaching(r, "read"))
	return list[0]
}

// keepHiddenServer puts back the server and label of a saved monitor's
// resource that hideServers emptied, when someone who cannot read that
// server saves the monitor without choosing another resource.
func keepHiddenServer(in, before *Resource, reach platform.Reach) {
	if in == nil || before == nil || before.EnvironmentID == "" || reach("server", before.EnvironmentID) {
		return
	}
	if in.EnvironmentID == "" && in.Kind == before.Kind {
		in.EnvironmentID = before.EnvironmentID
		if in.Label == "" {
			in.Label = before.Label
		}
	}
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	where, args := []string{}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "$?", fmt.Sprintf("$%d", len(args))))
	}
	if t := q.Get("type"); t != "" {
		add(`m.type=$?`, t)
	}
	if p := q.Get("parent"); p != "" {
		add(`m.parent_id::text=$?`, p)
	}
	if text := strings.TrimSpace(q.Get("q")); text != "" {
		add(`(m.name ILIKE '%'||$?||'%' OR m.spec->>'url' ILIKE '%'||$?||'%' OR m.spec->>'hostname' ILIKE '%'||$?||'%')`, text)
	}
	if tag := q.Get("tag"); tag != "" {
		add(`EXISTS(SELECT 1 FROM uptime_monitor_tags mt WHERE mt.monitor_id=m.id AND mt.tag_id::text=$?)`, tag)
	}
	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}
	list, err := m.load(r.Context(), clause, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load monitors")
		return
	}
	if state := q.Get("state"); state != "" {
		kept := list[:0]
		for _, mon := range list {
			if mon.State.Status == state {
				kept = append(kept, mon)
			}
		}
		list = kept
	}
	if q.Get("recent") != "" {
		m.addRecent(r.Context(), list, 40)
	}
	hideServers(list, platform.Reaching(r, "read"))
	platform.JSON(w, 200, list)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	mon, err := m.one(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	list := []Monitor{mon}
	m.addRecent(r.Context(), list, 100)
	hideServers(list, platform.Reaching(r, "read"))
	platform.JSON(w, 200, list[0])
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MonitorInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	creating := id == ""
	ctx := r.Context()
	// A new monitor without a choice of Alerters gets the defaults.
	if creating && in.Alerters == nil {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM alerters WHERE uptime_default AND enabled ORDER BY name`)
		if err == nil {
			in.Alerters, _ = pgx.CollectRows(rows, pgx.RowTo[string])
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the monitor")
		return
	}
	defer tx.Rollback(ctx)
	var before *Monitor
	stored := map[string]any{}
	var version int
	var digest *string
	if !creating {
		var sealed, oldType string
		if !uuidPattern.MatchString(id) || tx.QueryRow(ctx, `SELECT secrets,version,type,push_token_digest FROM uptime_monitors WHERE id=$1 FOR UPDATE`, id).Scan(&sealed, &version, &oldType, &digest) != nil {
			platform.Error(w, 404, "Monitor not found")
			return
		}
		if in.Version != version {
			platform.Error(w, 409, "This monitor changed since you opened it; reload and try again")
			return
		}
		if stored, err = m.openSecrets(sealed); err != nil {
			platform.Error(w, 500, "Could not read the monitor's secrets")
			return
		}
		if b, err := m.one(ctx, id); err == nil {
			before = &b
		}
	} else {
		id = platform.ID()
	}
	if before != nil {
		keepHiddenServer(in.Resource, before.Resource, platform.Reaching(r, "read"))
	}
	if err := m.ownJourney(ctx, platform.CurrentUser(r).ID, &in, before); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	spec, secrets, err := m.validate(ctx, tx, id, &in, stored)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if before != nil {
		if kept := keptAcrossHosts(before.Spec, before.ProxyID, &in, stored); len(kept) > 0 {
			platform.Error(w, 400, "The monitor now checks another host or uses another proxy, so its saved secrets are not sent there: re-enter or clear "+strings.Join(kept, ", "))
			return
		}
	}
	// Docker socket hosts are administrators' (resource permissions on a
	// monitor do not reach them).
	if in.Resource != nil && in.Resource.DockerHostID != "" && platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only administrators can use Docker socket hosts")
		return
	}
	sealed, err := m.sealSecrets(secrets)
	if err != nil {
		platform.Error(w, 500, "Could not seal the monitor's secrets")
		return
	}
	specJSON, _ := json.Marshal(spec)
	active := in.Active == nil || *in.Active
	certExpiry := in.CertExpiry == nil || *in.CertExpiry
	var token string
	if in.Type == TypePush && digest == nil {
		token = pushToken()
		d := tokenDigest(token)
		digest = &d
	} else if in.Type != TypePush {
		digest = nil
	}
	u := platform.CurrentUser(r)
	var vantage []byte
	if in.Vantage != nil {
		vantage, _ = json.Marshal(in.Vantage)
	} else if creating {
		vantage = []byte("{}")
	}
	if creating {
		_, err = tx.Exec(ctx, `INSERT INTO uptime_monitors(id,name,type,parent_id,description,spec,secrets,interval_s,retry_interval_s,max_retries,resend_every,
 active,weight,resource,proxy_id,push_token_digest,alerters,cert_expiry,domain_expiry,created_by,vantage)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17::uuid[],$18,$19,NULLIF($20,'')::uuid,$21)`,
			id, in.Name, in.Type, in.ParentID, in.Description, specJSON, sealed, in.IntervalSeconds, in.RetryIntervalSeconds, in.MaxRetries, in.ResendEvery,
			active, in.Weight, in.Resource, in.ProxyID, digest, in.Alerters, certExpiry, in.DomainExpiry, u.ID, vantage)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO uptime_state(monitor_id) VALUES($1)`, id)
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE uptime_monitors SET name=$2,type=$3,parent_id=$4,description=$5,spec=$6,secrets=$7,interval_s=$8,retry_interval_s=$9,
 max_retries=$10,resend_every=$11,active=$12,weight=$13,resource=$14,proxy_id=$15,push_token_digest=$16,alerters=$17::uuid[],cert_expiry=$18,
 domain_expiry=$19,vantage=COALESCE($20,vantage),version=version+1,updated_at=now() WHERE id=$1`,
			id, in.Name, in.Type, in.ParentID, in.Description, specJSON, sealed, in.IntervalSeconds, in.RetryIntervalSeconds, in.MaxRetries, in.ResendEvery,
			active, in.Weight, in.Resource, in.ProxyID, digest, in.Alerters, certExpiry, in.DomainExpiry, vantage)
		if err == nil && !active {
			_, err = tx.Exec(ctx, `UPDATE uptime_state SET status='paused' WHERE monitor_id=$1`, id)
		}
	}
	if err == nil {
		err = m.saveTags(ctx, tx, id, in.Tags)
	}
	if err != nil {
		if strings.Contains(err.Error(), "uptime_monitor_tags_tag_id_fkey") {
			platform.Error(w, 400, "Tag not found")
			return
		}
		platform.Error(w, 500, "Could not save the monitor")
		return
	}
	action := "uptime.monitor.update"
	if creating {
		action = "uptime.monitor.create"
	}
	after := map[string]any{"name": in.Name, "type": in.Type, "spec": spec, "secrets": secretNames(secrets), "intervalSeconds": in.IntervalSeconds, "active": active, "vantage": in.Vantage}
	var beforeAudit any
	if before != nil {
		beforeAudit = map[string]any{"name": before.Name, "type": before.Type, "spec": before.Spec, "secrets": before.Secrets, "intervalSeconds": before.IntervalSeconds, "active": before.Active}
	}
	if err := platform.AuditTx(ctx, tx, r, action, "uptime-monitor:"+id, "success", beforeAudit, after); err != nil {
		platform.Error(w, 500, "Could not record the change")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the monitor")
		return
	}
	m.sched.reload(id)
	mon, err := m.one(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the monitor")
		return
	}
	mon.PushToken = token
	platform.JSON(w, 200, visible(r, mon))
}

func (m *Module) saveTags(ctx context.Context, tx pgx.Tx, id string, tags []Tagged) error {
	if _, err := tx.Exec(ctx, `DELETE FROM uptime_monitor_tags WHERE monitor_id=$1`, id); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := tx.Exec(ctx, `INSERT INTO uptime_monitor_tags(monitor_id,tag_id,value) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, t.ID, strings.TrimSpace(t.Value)); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if err := m.delete(r.Context(), r, []string{id}); err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// delete removes monitors; the children of a deleted group move up a level.
func (m *Module) delete(ctx context.Context, r *http.Request, ids []string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, id := range ids {
		if !uuidPattern.MatchString(id) {
			return pgx.ErrNoRows
		}
		if _, err := tx.Exec(ctx, `UPDATE uptime_monitors SET parent_id=(SELECT parent_id FROM uptime_monitors WHERE id=$1) WHERE parent_id=$1`, id); err != nil {
			return err
		}
		var name string
		if tx.QueryRow(ctx, `DELETE FROM uptime_monitors WHERE id=$1 RETURNING name`, id).Scan(&name) != nil {
			return pgx.ErrNoRows
		}
		if err := platform.AuditTx(ctx, tx, r, "uptime.monitor.delete", "uptime-monitor:"+id, "success", map[string]string{"name": name}, nil); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, id := range ids {
		m.sched.forget(id)
	}
	return nil
}

func (m *Module) action(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	ctx := r.Context()
	switch action {
	case "pause", "resume", "check", "status":
		if !platform.RequireRole(w, r, "operator", "admin") {
			return
		}
	case "clone", "push-token":
		if !platform.RequireRole(w, r, "admin") {
			return
		}
	default:
		platform.Error(w, 404, "Unknown action")
		return
	}
	mon, err := m.one(ctx, id)
	if err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	switch action {
	case "pause", "resume":
		active := action == "resume"
		if err := m.setActive(ctx, r, []string{id}, active); err != nil {
			platform.Error(w, 500, "Could not change the monitor")
			return
		}
	case "check":
		if !mon.Active {
			platform.Error(w, 409, "Resume the monitor first")
			return
		}
		m.sched.checkNow(id)
	case "status":
		if mon.Type != TypeManual {
			platform.Error(w, 400, "Only manual monitors are set by hand")
			return
		}
		var in struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}
		if !platform.Decode(w, r, &in) {
			return
		}
		status, ok := map[string]int{"up": Up, "down": Down, "maintenance": Maintenance}[in.Status]
		if !ok || utf8.RuneCountInString(in.Message) > 500 {
			platform.Error(w, 400, "Set the status to up, down or maintenance, with a message of up to 500 characters")
			return
		}
		m.sched.record(id, status, nil, strings.TrimSpace(in.Message))
		platform.Audit(m.DB, r, "uptime.monitor.status", "uptime-monitor:"+id, "success")
	case "clone":
		clone, err := m.clone(ctx, r, id)
		if err != nil {
			platform.Error(w, 500, "Could not clone the monitor")
			return
		}
		platform.JSON(w, 200, visible(r, clone))
		return
	case "push-token":
		if mon.Type != TypePush {
			platform.Error(w, 400, "Only push monitors have a token")
			return
		}
		token := pushToken()
		if _, err := m.DB.Exec(ctx, `UPDATE uptime_monitors SET push_token_digest=$2,version=version+1,updated_at=now() WHERE id=$1`, id, tokenDigest(token)); err != nil {
			platform.Error(w, 500, "Could not replace the token")
			return
		}
		platform.Audit(m.DB, r, "uptime.monitor.push-token", "uptime-monitor:"+id, "success")
		mon, _ = m.one(ctx, id)
		mon.PushToken = token
		platform.JSON(w, 200, visible(r, mon))
		return
	}
	mon, _ = m.one(ctx, id)
	platform.JSON(w, 200, visible(r, mon))
}

func (m *Module) setActive(ctx context.Context, r *http.Request, ids []string, active bool) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	status := "paused"
	if active {
		status = "unknown"
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `UPDATE uptime_monitors SET active=$2,version=version+1,updated_at=now() WHERE id::text=$1`, id, active); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE uptime_state SET status=$2,retries=0,down_count=0 WHERE monitor_id::text=$1`, id, status); err != nil {
			return err
		}
		action := "uptime.monitor.pause"
		if active {
			action = "uptime.monitor.resume"
		}
		if err := platform.AuditTx(ctx, tx, r, action, "uptime-monitor:"+id, "success", nil, nil); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, id := range ids {
		m.sched.reload(id)
	}
	return nil
}

func (m *Module) clone(ctx context.Context, r *http.Request, id string) (Monitor, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Monitor{}, err
	}
	defer tx.Rollback(ctx)
	newID := platform.ID()
	var digest *string
	var typ string
	if err := tx.QueryRow(ctx, `SELECT type FROM uptime_monitors WHERE id=$1`, id).Scan(&typ); err != nil {
		return Monitor{}, err
	}
	token := ""
	if typ == TypePush {
		token = pushToken()
		d := tokenDigest(token)
		digest = &d
	}
	_, err = tx.Exec(ctx, `INSERT INTO uptime_monitors(id,name,type,parent_id,description,spec,secrets,interval_s,retry_interval_s,max_retries,resend_every,
 active,weight,resource,proxy_id,push_token_digest,alerters,vantage,cert_expiry,domain_expiry,created_by)
 SELECT $2,left(name||' (copy)',150),type,parent_id,description,spec,secrets,interval_s,retry_interval_s,max_retries,resend_every,
 false,weight,resource,proxy_id,$3,alerters,vantage,cert_expiry,domain_expiry,NULLIF($4,'')::uuid FROM uptime_monitors WHERE id=$1`, id, newID, digest, platform.CurrentUser(r).ID)
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO uptime_state(monitor_id,status) VALUES($1,'paused');
INSERT INTO uptime_monitor_tags(monitor_id,tag_id,value) SELECT $1,tag_id,value FROM uptime_monitor_tags WHERE monitor_id=$2`, newID, id)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.monitor.create", "uptime-monitor:"+newID, "success", nil, map[string]string{"clonedFrom": id})
	}
	if err != nil {
		return Monitor{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Monitor{}, err
	}
	mon, err := m.one(ctx, newID)
	mon.PushToken = token
	return mon, err
}

func (m *Module) bulk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		platform.Error(w, 400, "Choose 1 to 1000 monitors")
		return
	}
	for _, id := range in.IDs {
		if !uuidPattern.MatchString(id) {
			platform.Error(w, 400, "Monitors are named by their IDs")
			return
		}
	}
	var err error
	switch in.Action {
	case "pause", "resume":
		if !platform.RequireRole(w, r, "operator", "admin") || unreached(w, r, in.IDs, nil) {
			return
		}
		err = m.setActive(r.Context(), r, in.IDs, in.Action == "resume")
	case "delete":
		if !platform.RequireRole(w, r, "admin") {
			return
		}
		err = m.delete(r.Context(), r, in.IDs)
	default:
		platform.Error(w, 400, "The action is pause, resume or delete")
		return
	}
	if err != nil {
		platform.Error(w, 400, "Could not apply the change to every monitor; nothing was changed")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) types(w http.ResponseWriter, r *http.Request) {
	type kind struct {
		Type      string `json:"type"`
		AgentOnly bool   `json:"agentOnly"`
	}
	out := []kind{}
	for _, t := range probe.Types() {
		out = append(out, kind{t, probe.AgentOnly(t)})
	}
	for _, t := range moduleTypes {
		out = append(out, kind{Type: t})
	}
	platform.JSON(w, 200, out)
}
