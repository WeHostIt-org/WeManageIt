package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
)

// Limits on what a CrowdSec status reports.
const (
	crowdsecMaxOutput     = 16 << 20
	crowdsecMaxDecisions  = 5000
	crowdsecMaxAlerts     = 1000
	crowdsecMaxBouncers   = 500
	crowdsecMaxMachines   = 500
	crowdsecMaxHub        = 2000
	crowdsecMaxAllowlists = 50
	crowdsecMaxCounts     = 500
)

// crowdsecName is what a bouncer, machine or allowlist may be called in a
// request. It starts with a letter or digit, so it is never read as a flag.
var crowdsecName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$`)

// crowdsecRunner finds where CrowdSec runs: on the host (-host-root) when
// it has cscli, else in a running container whose image is named crowdsec.
func (c *Client) crowdsecRunner(ctx context.Context) (run f2bRun, mode, state, message string) {
	return c.toolRunner(ctx, "cscli", "crowdsec", "CrowdSec", crowdsecMaxOutput)
}

// crowdsecStatus answers a CrowdSecStatusTask.
func (c *Client) crowdsecStatus(ctx context.Context) agentprotocol.CrowdSecStatus {
	run, mode, state, message := c.crowdsecRunner(ctx)
	if run == nil {
		return emptyCrowdSec(state, message)
	}
	res := readCrowdSec(ctx, run, time.Now().UTC())
	res.Mode = mode
	return res
}

func emptyCrowdSec(state, message string) agentprotocol.CrowdSecStatus {
	return agentprotocol.CrowdSecStatus{State: state, Message: message, Decisions: []agentprotocol.CrowdSecDecision{}, Alerts: []agentprotocol.CrowdSecAlert{},
		Bouncers: []agentprotocol.CrowdSecBouncer{}, Machines: []agentprotocol.CrowdSecMachine{}, Hub: []agentprotocol.CrowdSecHubItem{},
		Allowlist: []agentprotocol.CrowdSecAllowlist{}, Counts: []agentprotocol.CrowdSecDecisionCount{}, CheckedAt: time.Now().UTC()}
}

// readCrowdSec reads CrowdSec through run with fixed, read-only cscli
// commands. Bouncers, machines and allowlists list only where the Local
// API runs; elsewhere they stay empty.
func readCrowdSec(ctx context.Context, run f2bRun, now time.Time) agentprotocol.CrowdSecStatus {
	res := emptyCrowdSec(agentprotocol.CrowdSecOK, "")
	res.CheckedAt = now
	out, code, err := run(ctx, "version")
	switch {
	case err != nil:
		res.State, res.Message = agentprotocol.CrowdSecError, "Could not run cscli: "+err.Error()
		return res
	case code != 0:
		res.State, res.Message = agentprotocol.CrowdSecError, "cscli version failed: "+firstLine(out)
		return res
	}
	res.Version = parseCrowdSecVersion(out)
	// Decisions need the Local API; when it does not answer CrowdSec is
	// not running (or this machine cannot reach its Local API).
	out, code, err = run(ctx, "decisions", "list", "-o", "json", "--limit", "0")
	if err != nil || code != 0 {
		res.State, res.Message = agentprotocol.CrowdSecNotRunning, "CrowdSec's Local API does not answer: "+firstLine(out)
		return res
	}
	var cut bool
	if res.Decisions, cut, err = parseCrowdSecDecisions([]byte(out), now); err != nil {
		res.State, res.Message = agentprotocol.CrowdSecError, "cscli decisions list answered in a form WeManageIt does not read"
		return res
	}
	res.Truncated = res.Truncated || cut
	if out, code, err = run(ctx, "alerts", "list", "-o", "json", "--since", "24h", "--limit", strconv.Itoa(crowdsecMaxAlerts)); err == nil && code == 0 {
		res.Alerts, _ = parseCrowdSecAlerts([]byte(out))
	}
	if out, code, err = run(ctx, "bouncers", "list", "-o", "json"); err == nil && code == 0 {
		if b, err := parseCrowdSecBouncers([]byte(out)); err == nil {
			res.Bouncers, res.LAPI = b, true
		}
	}
	if out, code, err = run(ctx, "machines", "list", "-o", "json"); err == nil && code == 0 {
		if m, err := parseCrowdSecMachines([]byte(out)); err == nil {
			res.Machines, res.LAPI = m, true
		}
	}
	if out, code, err = run(ctx, "hub", "list", "-o", "json"); err == nil && code == 0 {
		res.Hub, _ = parseCrowdSecHub([]byte(out))
	}
	if res.LAPI {
		res.Allowlist = readCrowdSecAllowlists(ctx, run)
	}
	if out, code, err = run(ctx, "metrics", "-o", "json"); err == nil && code == 0 {
		res.Counts = parseCrowdSecCounts([]byte(out))
	}
	return res
}

var crowdsecVersion = regexp.MustCompile(`v?(\d+\.\d+\.\d+)`)

// parseCrowdSecVersion reads "version: v1.6.3-debian-..." from cscli
// version.
func parseCrowdSecVersion(out string) string {
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(strings.ToLower(k)) == "version" {
			if m := crowdsecVersion.FindStringSubmatch(v); m != nil {
				return m[1]
			}
		}
	}
	if m := crowdsecVersion.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

// csSource is an alert's source as cscli prints it.
type csSource struct {
	Scope    string `json:"scope"`
	Value    string `json:"value"`
	IP       string `json:"ip"`
	Range    string `json:"range"`
	ASName   string `json:"as_name"`
	ASNumber string `json:"as_number"`
	CN       string `json:"cn"`
}

type csDecision struct {
	ID        int64  `json:"id"`
	Origin    string `json:"origin"`
	Type      string `json:"type"`
	Scope     string `json:"scope"`
	Value     string `json:"value"`
	Duration  string `json:"duration"`
	Until     string `json:"until"`
	Scenario  string `json:"scenario"`
	Simulated bool   `json:"simulated"`
}

type csAlert struct {
	ID          int64        `json:"id"`
	Scenario    string       `json:"scenario"`
	Source      *csSource    `json:"source"`
	EventsCount int          `json:"events_count"`
	MachineID   string       `json:"machine_id"`
	CreatedAt   string       `json:"created_at"`
	StartAt     string       `json:"start_at"`
	Decisions   []csDecision `json:"decisions"`
}

// parseTime reads the times cscli prints, RFC 3339 with or without
// fractions; zero and unparsable times are nil.
func parseTime(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			if t.IsZero() || t.Year() < 2000 {
				return nil
			}
			t = t.UTC()
			return &t
		}
	}
	return nil
}

// decisionUntil is when a decision ends: until when cscli gives it, else
// now plus its remaining duration ("3h59m41.3s"; CrowdSec prints days as
// hours).
func decisionUntil(d csDecision, now time.Time) *time.Time {
	if t := parseTime(d.Until); t != nil {
		return t
	}
	if dur, err := time.ParseDuration(strings.TrimSpace(d.Duration)); err == nil {
		t := now.Add(dur).Truncate(time.Second)
		return &t
	}
	return nil
}

// parseCrowdSecDecisions reads cscli decisions list -o json: alerts with
// their decisions (null when there are none). cut reports decisions left
// out past the limit.
func parseCrowdSecDecisions(b []byte, now time.Time) ([]agentprotocol.CrowdSecDecision, bool, error) {
	var alerts []csAlert
	if err := json.Unmarshal(b, &alerts); err != nil {
		return nil, false, err
	}
	out := []agentprotocol.CrowdSecDecision{}
	cut := false
	for _, a := range alerts {
		for _, d := range a.Decisions {
			if len(out) >= crowdsecMaxDecisions {
				cut = true
				break
			}
			if d.Value == "" {
				continue
			}
			x := agentprotocol.CrowdSecDecision{ID: d.ID, Origin: d.Origin, Type: d.Type, Scope: d.Scope, Value: d.Value, Scenario: d.Scenario,
				Until: decisionUntil(d, now), Simulated: d.Simulated, AlertID: a.ID}
			if x.Scenario == "" {
				x.Scenario = a.Scenario
			}
			if a.Source != nil {
				x.Country, x.ASName = a.Source.CN, a.Source.ASName
			}
			out = append(out, x)
		}
	}
	return out, cut, nil
}

// parseCrowdSecAlerts reads cscli alerts list -o json.
func parseCrowdSecAlerts(b []byte) ([]agentprotocol.CrowdSecAlert, error) {
	var alerts []csAlert
	if err := json.Unmarshal(b, &alerts); err != nil {
		return []agentprotocol.CrowdSecAlert{}, err
	}
	out := []agentprotocol.CrowdSecAlert{}
	for _, a := range alerts {
		if len(out) >= crowdsecMaxAlerts {
			break
		}
		x := agentprotocol.CrowdSecAlert{ID: a.ID, Scenario: a.Scenario, EventsCount: a.EventsCount, Decisions: len(a.Decisions), MachineID: a.MachineID, CreatedAt: parseTime(a.CreatedAt)}
		if x.CreatedAt == nil {
			x.CreatedAt = parseTime(a.StartAt)
		}
		if a.Source != nil {
			x.SourceScope, x.SourceValue, x.Country, x.ASName, x.ASNumber = a.Source.Scope, a.Source.Value, a.Source.CN, a.Source.ASName, a.Source.ASNumber
			if x.SourceValue == "" {
				x.SourceValue = a.Source.IP
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// parseCrowdSecBouncers reads cscli bouncers list -o json. API keys are
// never printed by cscli and never read here.
func parseCrowdSecBouncers(b []byte) ([]agentprotocol.CrowdSecBouncer, error) {
	var list []struct {
		Name      string `json:"name"`
		IPAddress string `json:"ip_address"`
		Type      string `json:"type"`
		Version   string `json:"version"`
		AuthType  string `json:"auth_type"`
		Revoked   *bool  `json:"revoked"`
		Valid     *bool  `json:"valid"`
		LastPull  string `json:"last_pull"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	out := []agentprotocol.CrowdSecBouncer{}
	for _, x := range list {
		if len(out) >= crowdsecMaxBouncers {
			break
		}
		valid := true
		switch {
		case x.Valid != nil:
			valid = *x.Valid
		case x.Revoked != nil:
			valid = !*x.Revoked
		}
		out = append(out, agentprotocol.CrowdSecBouncer{Name: x.Name, IPAddress: x.IPAddress, Type: x.Type, Version: x.Version, AuthType: x.AuthType, Valid: valid, LastPull: parseTime(x.LastPull)})
	}
	return out, nil
}

// parseCrowdSecMachines reads cscli machines list -o json.
func parseCrowdSecMachines(b []byte) ([]agentprotocol.CrowdSecMachine, error) {
	var list []struct {
		MachineID     string `json:"machineId"`
		IPAddress     string `json:"ipAddress"`
		Version       string `json:"version"`
		AuthType      string `json:"auth_type"`
		IsValidated   bool   `json:"isValidated"`
		LastHeartbeat string `json:"last_heartbeat"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	out := []agentprotocol.CrowdSecMachine{}
	for _, x := range list {
		if len(out) >= crowdsecMaxMachines {
			break
		}
		out = append(out, agentprotocol.CrowdSecMachine{MachineID: x.MachineID, IPAddress: x.IPAddress, Version: x.Version, AuthType: x.AuthType, Validated: x.IsValidated, LastHeartbeat: parseTime(x.LastHeartbeat)})
	}
	return out, nil
}

// parseCrowdSecHub reads cscli hub list -o json: installed items by kind.
// An item has an update when its status says so or its local and latest
// versions differ.
func parseCrowdSecHub(b []byte) ([]agentprotocol.CrowdSecHubItem, error) {
	var kinds map[string][]map[string]any
	if err := json.Unmarshal(b, &kinds); err != nil {
		return []agentprotocol.CrowdSecHubItem{}, err
	}
	str := func(m map[string]any, k string) string {
		if s, ok := m[k].(string); ok {
			return s
		}
		return ""
	}
	out := []agentprotocol.CrowdSecHubItem{}
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, kind := range names {
		for _, it := range kinds[kind] {
			if len(out) >= crowdsecMaxHub {
				return out, nil
			}
			x := agentprotocol.CrowdSecHubItem{Kind: kind, Name: str(it, "name"), Status: str(it, "status"), LocalVersion: str(it, "local_version"), LatestVersion: str(it, "version")}
			if x.Name == "" {
				continue
			}
			status := strings.ToLower(x.Status + " " + str(it, "utf8_status"))
			x.UpdateAvailable = strings.Contains(status, "update") || strings.Contains(status, "outdated") ||
				(x.LocalVersion != "" && x.LatestVersion != "" && x.LocalVersion != x.LatestVersion && x.LocalVersion != "?")
			x.Tainted = strings.Contains(status, "tainted")
			out = append(out, x)
		}
	}
	return out, nil
}

type csAllowlist struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Items       []struct {
		Value       string `json:"value"`
		Comment     string `json:"comment"`
		Description string `json:"description"`
		Expiration  string `json:"expiration"`
	} `json:"items"`
}

func (a csAllowlist) entry() agentprotocol.CrowdSecAllowlist {
	out := agentprotocol.CrowdSecAllowlist{Name: a.Name, Description: a.Description, Items: []agentprotocol.CrowdSecAllowlistItem{}}
	for _, it := range a.Items {
		c := it.Comment
		if c == "" {
			c = it.Description
		}
		out.Items = append(out.Items, agentprotocol.CrowdSecAllowlistItem{Value: it.Value, Comment: c, Expiration: parseTime(it.Expiration)})
	}
	return out
}

// readCrowdSecAllowlists lists the allowlists and, when the list leaves
// their entries out, inspects each. CrowdSec before 1.6.8 has none.
func readCrowdSecAllowlists(ctx context.Context, run f2bRun) []agentprotocol.CrowdSecAllowlist {
	out := []agentprotocol.CrowdSecAllowlist{}
	raw, code, err := run(ctx, "allowlists", "list", "-o", "json")
	if err != nil || code != 0 {
		return out
	}
	var list []csAllowlist
	if json.Unmarshal([]byte(raw), &list) != nil {
		return out
	}
	for _, a := range list {
		if len(out) >= crowdsecMaxAllowlists || !crowdsecName.MatchString(a.Name) {
			continue
		}
		if a.Items == nil {
			if raw, code, err := run(ctx, "allowlists", "inspect", a.Name, "-o", "json"); err == nil && code == 0 {
				var one csAllowlist
				if json.Unmarshal([]byte(raw), &one) == nil {
					one.Name = a.Name
					a = one
				}
			}
		}
		out = append(out, a.entry())
	}
	return out
}

// parseCrowdSecCounts reads the decisions section of cscli metrics -o
// json: {reason: {origin: {action: count}}}.
func parseCrowdSecCounts(b []byte) []agentprotocol.CrowdSecDecisionCount {
	out := []agentprotocol.CrowdSecDecisionCount{}
	var m struct {
		Decisions map[string]map[string]map[string]float64 `json:"decisions"`
	}
	if json.Unmarshal(b, &m) != nil {
		return out
	}
	for reason, origins := range m.Decisions {
		for origin, actions := range origins {
			for action, n := range actions {
				if len(out) < crowdsecMaxCounts {
					out = append(out, agentprotocol.CrowdSecDecisionCount{Reason: reason, Origin: origin, Action: action, Count: int(n)})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Reason+out[i].Origin < out[j].Reason+out[j].Origin
	})
	return out
}

// safeText is free text passed to cscli as one argument: printable, no
// leading dash, at most 200 characters.
func safeText(s string) bool {
	if len(s) > 200 || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// crowdsecValue checks an address or range for a scope.
func crowdsecValue(scope, value string) (string, error) {
	value = strings.TrimSpace(value)
	switch strings.ToLower(scope) {
	case "ip":
		a, err := netip.ParseAddr(value)
		if err != nil || a.Zone() != "" {
			return "", errors.New("Give one IPv4 or IPv6 address")
		}
		return a.Unmap().String(), nil
	case "range":
		p, err := netip.ParsePrefix(value)
		if err != nil {
			return "", errors.New("Give a range such as 203.0.113.0/24")
		}
		return p.Masked().String(), nil
	}
	return "", errors.New("The scope is ip or range")
}

// crowdsecArgs checks an action and turns it into cscli arguments, each
// passed as its own argument (never through a shell).
func crowdsecArgs(in agentprotocol.CrowdSecAction) ([][]string, error) {
	switch in.Op {
	case agentprotocol.CrowdSecBan:
		v, err := crowdsecValue(in.Scope, in.Value)
		if err != nil {
			return nil, err
		}
		d, err := time.ParseDuration(in.Duration)
		if err != nil || d < time.Minute || d > 10*365*24*time.Hour {
			return nil, errors.New("The duration is 1 minute to 10 years")
		}
		typ := in.Type
		if typ == "" {
			typ = "ban"
		}
		if typ != "ban" && typ != "captcha" && typ != "throttle" {
			return nil, errors.New("The type is ban, captcha or throttle")
		}
		if !safeText(in.Reason) {
			return nil, errors.New("Invalid reason")
		}
		flag := "--ip"
		if strings.EqualFold(in.Scope, "range") {
			flag = "--range"
		}
		args := []string{"decisions", "add", flag, v, "--duration", d.String(), "--type", typ}
		if in.Reason != "" {
			args = append(args, "--reason", in.Reason)
		}
		return [][]string{args}, nil
	case agentprotocol.CrowdSecUnban:
		if in.DecisionID > 0 {
			return [][]string{{"decisions", "delete", "--id", strconv.FormatInt(in.DecisionID, 10)}}, nil
		}
		v, err := crowdsecValue(in.Scope, in.Value)
		if err != nil {
			return nil, err
		}
		flag := "--ip"
		if strings.EqualFold(in.Scope, "range") {
			flag = "--range"
		}
		return [][]string{{"decisions", "delete", flag, v}}, nil
	case agentprotocol.CrowdSecAllowlistAdd, agentprotocol.CrowdSecAllowlistRemove:
		if !crowdsecName.MatchString(in.Name) {
			return nil, errors.New("Invalid allowlist name")
		}
		scope := "ip"
		if strings.Contains(in.Value, "/") {
			scope = "range"
		}
		v, err := crowdsecValue(scope, in.Value)
		if err != nil {
			return nil, err
		}
		if in.Op == agentprotocol.CrowdSecAllowlistRemove {
			return [][]string{{"allowlists", "remove", in.Name, v}}, nil
		}
		args := []string{"allowlists", "add", in.Name, v}
		if in.Duration != "" && in.Duration != "0" && in.Duration != "0s" {
			d, err := time.ParseDuration(in.Duration)
			if err != nil || d < time.Minute {
				return nil, errors.New("Invalid expiry")
			}
			args = append(args, "-e", d.String())
		}
		if in.Comment != "" {
			if !safeText(in.Comment) {
				return nil, errors.New("Invalid comment")
			}
			args = append(args, "-d", in.Comment)
		}
		return [][]string{args}, nil
	case agentprotocol.CrowdSecHubUpgrade:
		return [][]string{{"hub", "update"}, {"hub", "upgrade"}}, nil
	case agentprotocol.CrowdSecBouncerAdd:
		if !crowdsecName.MatchString(in.Name) {
			return nil, errors.New("Invalid bouncer name")
		}
		return [][]string{{"bouncers", "add", in.Name, "-o", "raw"}}, nil
	case agentprotocol.CrowdSecBouncerDelete:
		if !crowdsecName.MatchString(in.Name) {
			return nil, errors.New("Invalid bouncer name")
		}
		return [][]string{{"bouncers", "delete", in.Name}}, nil
	case agentprotocol.CrowdSecMachineDelete:
		if !crowdsecName.MatchString(in.Name) {
			return nil, errors.New("Invalid machine name")
		}
		return [][]string{{"machines", "delete", in.Name}}, nil
	case agentprotocol.CrowdSecMachineAdd:
		if !crowdsecName.MatchString(in.Name) {
			return nil, errors.New("Invalid machine name")
		}
		// --auto makes a random password; -f - prints the credentials file
		// instead of writing it, for Core to show once.
		return [][]string{{"machines", "add", in.Name, "--auto", "-f", "-"}}, nil
	}
	return nil, errors.New("Unknown CrowdSec operation")
}

// crowdsecAction answers a CrowdSecActionTask.
func (c *Client) crowdsecAction(ctx context.Context, task agentprotocol.Task) agentprotocol.CrowdSecActionResult {
	var in agentprotocol.CrowdSecAction
	if err := json.Unmarshal(task.Body, &in); err != nil {
		return agentprotocol.CrowdSecActionResult{Message: "Invalid request"}
	}
	run, _, _, message := c.crowdsecRunner(ctx)
	if run == nil {
		return agentprotocol.CrowdSecActionResult{Message: message}
	}
	return runCrowdSecAction(ctx, run, in)
}

// machineCredentials keeps only the credentials file cscli machines add -f
// - prints (url, login and password), re-encoded so nothing else passes.
func machineCredentials(out string) (string, bool) {
	start := strings.Index(out, "url:")
	if i := strings.Index(out, "login:"); start < 0 || (i >= 0 && i < start) {
		start = i
	}
	if start < 0 {
		return "", false
	}
	var c struct {
		URL      string `yaml:"url"`
		Login    string `yaml:"login"`
		Password string `yaml:"password"`
	}
	if yaml.Unmarshal([]byte(out[start:]), &c) != nil || !crowdsecName.MatchString(c.Login) || len(c.Password) < 16 || len(c.Password) > 256 || strings.ContainsAny(c.Password, "\r\n") {
		return "", false
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// bouncerKey is the API key cscli bouncers add -o raw prints.
var bouncerKey = regexp.MustCompile(`^[A-Za-z0-9+/=_-]{16,256}$`)

func runCrowdSecAction(ctx context.Context, run f2bRun, in agentprotocol.CrowdSecAction) agentprotocol.CrowdSecActionResult {
	if in.Op == agentprotocol.CrowdSecHubUpgrade && len(in.Except) > 0 {
		return upgradeExcept(ctx, run, in.Except)
	}
	steps, err := crowdsecArgs(in)
	if err != nil {
		return agentprotocol.CrowdSecActionResult{Message: err.Error()}
	}
	res := agentprotocol.CrowdSecActionResult{}
	for _, args := range steps {
		out, code, err := run(ctx, args...)
		switch {
		case err != nil:
			res.Message = "Could not run cscli: " + err.Error()
			return res
		case code != 0:
			res.Message = fmt.Sprintf("cscli %s refused: %s", strings.Join(args[:2], " "), firstLine(out))
			return res
		}
		if in.Op == agentprotocol.CrowdSecBouncerAdd {
			key := strings.TrimSpace(out)
			if !bouncerKey.MatchString(key) {
				res.Message = "cscli did not print the new bouncer's key"
				return res
			}
			res.Secret = key
			continue
		}
		if in.Op == agentprotocol.CrowdSecMachineAdd {
			creds, ok := machineCredentials(out)
			if !ok {
				res.Message = "cscli did not print the new machine's credentials"
				return res
			}
			res.Secret = creds
			continue
		}
		res.Output = firstLine(out)
	}
	res.OK = true
	return res
}

// upgradeExcept upgrades every outdated hub item one by one, except the
// held ones and the collections that include a held item (directly or
// through nested collections): one held item blocks only itself and what
// would upgrade it. Names come from cscli's own list and are checked.
func upgradeExcept(ctx context.Context, run f2bRun, except []string) agentprotocol.CrowdSecActionResult {
	if len(except) > 500 {
		return agentprotocol.CrowdSecActionResult{Message: "Too many held items"}
	}
	held := map[string]bool{}
	for _, k := range except {
		kind, name, ok := strings.Cut(k, ":")
		if !ok || !crowdsecconf.ValidKind(kind) || !crowdsecconf.ValidItem(name) {
			return agentprotocol.CrowdSecActionResult{Message: "Invalid held item"}
		}
		held[k] = true
	}
	if out, code, err := run(ctx, "hub", "update"); err != nil || code != 0 {
		return agentprotocol.CrowdSecActionResult{Message: "cscli hub update refused: " + firstLine(out) + errText(err)}
	}
	out, code, err := run(ctx, "hub", "list", "-a", "-o", "json")
	if err != nil || code != 0 {
		return agentprotocol.CrowdSecActionResult{Message: "cscli hub list refused: " + firstLine(out) + errText(err)}
	}
	catalog, _, err := parseCatalog([]byte(out))
	if err != nil {
		return agentprotocol.CrowdSecActionResult{Message: "cscli hub list answered in a form the agent does not read"}
	}
	deps := map[string][]string{}
	inspects := 0
	depsOf := func(key string) []string {
		if d, ok := deps[key]; ok {
			return d
		}
		kind, name, _ := strings.Cut(key, ":")
		d := []string{}
		if kind == "collections" && inspects < csInspectMax*3 {
			inspects++
			if raw, code, err := run(ctx, kind, "inspect", name, "-o", "json"); err == nil && code == 0 {
				var m map[string]any
				if json.Unmarshal([]byte(raw), &m) == nil {
					for _, k := range crowdsecconf.Kinds {
						list, _ := m[k].([]any)
						for _, v := range list {
							if n, _ := v.(string); crowdsecconf.ValidItem(n) && len(d) < 200 {
								d = append(d, k+":"+n)
							}
						}
					}
				}
			}
		}
		deps[key] = d
		return d
	}
	var blocked func(key string, depth int) bool
	blocked = func(key string, depth int) bool {
		if held[key] {
			return true
		}
		if depth > 8 {
			return false
		}
		for _, d := range depsOf(key) {
			if blocked(d, depth+1) {
				return true
			}
		}
		return false
	}
	var done, skipped []string
	for _, x := range catalog {
		key := x.Kind + ":" + x.Name
		if !x.Installed || x.UpToDate || x.Local || !crowdsecconf.ValidItem(x.Name) {
			continue
		}
		if blocked(key, 0) {
			skipped = append(skipped, x.Name)
			continue
		}
		if out, code, err := run(ctx, x.Kind, "upgrade", x.Name); err != nil || code != 0 {
			return agentprotocol.CrowdSecActionResult{Message: fmt.Sprintf("cscli %s upgrade %s refused after %d upgrades: %s%s", x.Kind, x.Name, len(done), firstLine(out), errText(err))}
		}
		done = append(done, x.Name)
	}
	msg := fmt.Sprintf("Upgraded %d hub items", len(done))
	if len(skipped) > 0 {
		msg += fmt.Sprintf("; left %d held or including a held item: %s", len(skipped), strings.Join(skipped, ", "))
	}
	return agentprotocol.CrowdSecActionResult{OK: true, Output: csText(msg, 2000)}
}
