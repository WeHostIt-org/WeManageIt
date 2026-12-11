package backuppolicies

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaGate (version 17) keeps the pre-update backup gate's settings.
const schemaGate = `CREATE TABLE backup_gate_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),mode text NOT NULL DEFAULT 'off',
 max_age_hours integer NOT NULL DEFAULT 24,copies integer NOT NULL DEFAULT 1,verify_days integer NOT NULL DEFAULT 30,version integer NOT NULL DEFAULT 1);
INSERT INTO backup_gate_settings DEFAULT VALUES;
INSERT INTO module_migrations VALUES('backuppolicies',17);`

// GateSettings is the backup gate before updates: off, warn (updates
// proceed, noting what is missing) or block (updates wait until the data
// is backed up). Each resource's data must have a successful copy within
// MaxAgeHours in at least Copies repositories, and a passed restore test
// within VerifyDays; an unverified or unknown backup does not count.
type GateSettings struct {
	Mode        string `json:"mode"`
	MaxAgeHours int    `json:"maxAgeHours"`
	Copies      int    `json:"copies"`
	VerifyDays  int    `json:"verifyDays"`
	Version     int    `json:"version"`
}

// GateResult is the gate's verdict on an update's resources.
type GateResult struct {
	Mode      string      `json:"mode"`
	Passed    bool        `json:"passed"`
	Blocked   bool        `json:"blocked"`
	Message   string      `json:"message"`
	Resources []GateCheck `json:"resources"`
}

// GateCheck is one resource's data: passed, or why not.
type GateCheck struct {
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	Data         string     `json:"data"`
	Passed       bool       `json:"passed"`
	Reason       string     `json:"reason"`
	LastCopy     *time.Time `json:"lastCopy"`
	Copies       int        `json:"copies"`
	LastVerified *time.Time `json:"lastVerified"`
}

// GateInput asks the gate about an update of a container (Target is its
// name), a saved stack (its ID) or the server's packages (host).
type GateInput struct {
	EnvironmentID string `json:"environmentId"`
	Kind          string `json:"kind"`
	Target        string `json:"target"`
}

func (m *Module) gateSettings(ctx context.Context) (GateSettings, error) {
	var s GateSettings
	err := m.DB.QueryRow(ctx, `SELECT mode,max_age_hours,copies,verify_days,version FROM backup_gate_settings`).Scan(&s.Mode, &s.MaxAgeHours, &s.Copies, &s.VerifyDays, &s.Version)
	return s, err
}

func (m *Module) getGate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.gateSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the backup gate")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveGate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !m.GateIncluded() {
		platform.Error(w, 400, gateNotIncluded())
		return
	}
	var in GateSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	switch {
	case !slices.Contains([]string{"off", "warn", "block"}, in.Mode):
		platform.Error(w, 400, "The gate is off, warn or block")
		return
	case in.MaxAgeHours < 1 || in.MaxAgeHours > 8760:
		platform.Error(w, 400, "Require a copy from the last 1–8760 hours")
		return
	case in.Copies < 1 || in.Copies > 5:
		platform.Error(w, 400, "Require 1–5 copies")
		return
	case in.VerifyDays < 1 || in.VerifyDays > 365:
		platform.Error(w, 400, "Require a passed restore test from the last 1–365 days")
		return
	}
	var version int
	err := m.DB.QueryRow(r.Context(), `UPDATE backup_gate_settings SET mode=$1,max_age_hours=$2,copies=$3,verify_days=$4,version=version+1 WHERE version=$5 RETURNING version`,
		in.Mode, in.MaxAgeHours, in.Copies, in.VerifyDays, in.Version).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The gate changed; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the backup gate")
		return
	}
	platform.Audit(m.DB, r, "backup.gate.save", in.Mode, "success")
	in.Version = version
	platform.JSON(w, 200, in)
}

func (m *Module) checkGate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !m.GateIncluded() {
		platform.Error(w, 400, gateNotIncluded())
		return
	}
	var in GateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	res, err := m.Gate(r.Context(), in.EnvironmentID, in.Kind, in.Target)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

// Gate judges whether an update of a container, a saved stack or the
// server's packages may go ahead: every piece of data it affects must be
// backed up recently enough, in enough repositories, and verified.
func (m *Module) Gate(ctx context.Context, environmentID, kind, target string) (GateResult, error) {
	s, err := m.gateSettings(ctx)
	if err != nil {
		return GateResult{}, err
	}
	res := GateResult{Mode: s.Mode, Passed: true, Resources: []GateCheck{}}
	if s.Mode == "off" {
		res.Message = "The backup gate is off"
		return res, nil
	}
	// A stack is on its own server.
	project := ""
	if kind == "stack" {
		var stackEnv string
		if m.DB.QueryRow(ctx, `SELECT name,environment_id::text FROM stacks WHERE id::text=$1`, target).Scan(&project, &stackEnv) != nil {
			return res, errors.New("Stack not found")
		}
		if environmentID == "" {
			environmentID = stackEnv
		}
	}
	var server string
	if m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, environmentID).Scan(&server) != nil {
		return res, errors.New("Choose a server")
	}
	rows, err := m.DB.Query(ctx, `SELECT `+policyColumns+` WHERE p.enabled AND p.environment_id::text=$1 ORDER BY p.name`, environmentID)
	if err != nil {
		return res, err
	}
	policies := []Policy{}
	for rows.Next() {
		if p, _, err := m.scanPolicy(rows); err == nil {
			policies = append(policies, p)
		}
	}
	rows.Close()
	since := time.Now().Add(-time.Duration(s.MaxAgeHours) * time.Hour)
	verifiedSince := time.Now().Add(-time.Duration(s.VerifyDays) * 24 * time.Hour)
	// judge checks the data the keys cover.
	judge := func(c *GateCheck, keys []coverageKey) {
		if len(keys) == 0 {
			c.Reason = "No enabled policy backs it up"
			return
		}
		repositories := map[string]bool{}
		for _, k := range keys {
			var at *time.Time
			var repos []string
			_ = m.DB.QueryRow(ctx, `SELECT max(time),COALESCE(array_agg(DISTINCT repository_id::text) FILTER (WHERE time>$4 AND repository_id IS NOT NULL),'{}')
 FROM backup_snapshots WHERE policy_id::text=$1 AND source=$2 AND volume=$3 AND provenance='backup'`, k.policy, k.source, k.volume, since).Scan(&at, &repos)
			c.LastCopy = newer(c.LastCopy, at)
			for _, r := range repos {
				repositories[r] = true
			}
			var tested *time.Time
			_ = m.DB.QueryRow(ctx, `SELECT max(t.finished_at) FROM backup_restore_tests t JOIN backup_snapshots s ON s.id=t.snapshot_id
 WHERE t.status='passed' AND s.policy_id::text=$1 AND s.source=$2 AND s.volume=$3`, k.policy, k.source, k.volume).Scan(&tested)
			c.LastVerified = newer(c.LastVerified, tested)
		}
		c.Copies = len(repositories)
		switch {
		case c.LastCopy == nil:
			c.Reason = "Never backed up successfully"
		case c.Copies == 0:
			c.Reason = fmt.Sprintf("No copy in the last %d hours; the last is from %s", s.MaxAgeHours, c.LastCopy.UTC().Format("2006-01-02 15:04 UTC"))
		case c.Copies < s.Copies:
			c.Reason = fmt.Sprintf("Only %d of %d required copies in the last %d hours", c.Copies, s.Copies, s.MaxAgeHours)
		case c.LastVerified == nil:
			c.Reason = "Not verified: no passed restore test of its data"
		case c.LastVerified.Before(verifiedSince):
			c.Reason = fmt.Sprintf("Not verified: no passed restore test in the last %d days", s.VerifyDays)
		default:
			c.Passed = true
		}
	}
	pathKeys := func(p string) []coverageKey {
		keys := []coverageKey{}
		for _, pol := range policies {
			for _, src := range pol.Sources {
				if (src.Kind == "path" && slices.ContainsFunc(src.Paths, func(sp string) bool { return pathCovers(sp, p) })) || (src.Kind == "machine" && src.Mode != "block") {
					keys = append(keys, coverageKey{pol.ID, src.Name, ""})
				}
			}
		}
		return keys
	}
	volumeKeys := func(name, mountpoint string) []coverageKey {
		keys := []coverageKey{}
		for _, pol := range policies {
			for _, src := range pol.Sources {
				switch {
				case src.Kind == "volume" && src.Volume == name, src.Kind == "volumes" && !slices.Contains(src.Skip, name):
					keys = append(keys, coverageKey{pol.ID, src.Name, name})
				case src.Kind == "machine" && src.Mode != "block",
					src.Kind == "path" && mountpoint != "" && slices.ContainsFunc(src.Paths, func(sp string) bool { return pathCovers(sp, mountpoint) }):
					keys = append(keys, coverageKey{pol.ID, src.Name, ""})
				}
			}
		}
		return keys
	}
	// A container source copies all of its container's data.
	containerKeys := func(name string) []coverageKey {
		keys := []coverageKey{}
		for _, pol := range policies {
			for _, src := range pol.Sources {
				if src.Kind == "container" && src.Container == name {
					keys = append(keys, coverageKey{pol.ID, src.Name, ""})
				}
			}
		}
		return keys
	}
	switch kind {
	case "host":
		c := GateCheck{Kind: "host", Name: server, Data: "Files backed up from the server"}
		keys := []coverageKey{}
		for _, pol := range policies {
			for _, src := range pol.Sources {
				if src.Kind == "path" || src.Kind == "command" || src.Kind == "machine" {
					keys = append(keys, coverageKey{pol.ID, src.Name, ""})
				}
			}
		}
		judge(&c, keys)
		res.Resources = append(res.Resources, c)
	case "container", "stack":
		inventory := m.LiveInventory
		if inventory == nil {
			inventory = m.Inventory
		}
		if inventory == nil {
			return res, errors.New("Container inventory is unavailable")
		}
		containers, volumes, err := inventory(ctx, environmentID)
		if err != nil {
			return res, fmt.Errorf("Could not list the server's containers: %v", err)
		}
		mountpoints := map[string]string{}
		for _, v := range volumes {
			name, _ := v["Name"].(string)
			mountpoints[name], _ = v["Mountpoint"].(string)
		}
		found := false
		for _, ct := range containers {
			names, _ := ct["Names"].([]any)
			name := ""
			if len(names) > 0 {
				name, _ = names[0].(string)
			}
			name = strings.TrimPrefix(name, "/")
			labels, _ := ct["Labels"].(map[string]any)
			composed, _ := labels["com.docker.compose.project"].(string)
			if (kind == "container" && name != target) || (kind == "stack" && composed != project) {
				continue
			}
			found = true
			mounts, _ := ct["Mounts"].([]any)
			data := 0
			for _, raw := range mounts {
				mt, _ := raw.(map[string]any)
				mk, _ := mt["Type"].(string)
				source, _ := mt["Source"].(string)
				volume, _ := mt["Name"].(string)
				destination, _ := mt["Destination"].(string)
				if (mk != "volume" && mk != "bind") || destination == "/var/run/docker.sock" {
					continue
				}
				data++
				c := GateCheck{Kind: "container", Name: name, Data: destination}
				if mk == "volume" {
					c.Data += " (volume " + volume + ")"
					judge(&c, append(volumeKeys(volume, mountpoints[volume]), containerKeys(name)...))
				} else {
					c.Data += " (" + source + ")"
					judge(&c, append(pathKeys(source), containerKeys(name)...))
				}
				res.Resources = append(res.Resources, c)
			}
			if data == 0 {
				res.Resources = append(res.Resources, GateCheck{Kind: "container", Name: name, Data: "No volumes or bind mounts", Passed: true, Reason: "Nothing to back up"})
			}
		}
		if !found {
			return res, fmt.Errorf("No container of %s runs on %s", target, server)
		}
	default:
		return res, errors.New("The gate judges a container, a stack or the host")
	}
	failed := []string{}
	for _, c := range res.Resources {
		if !c.Passed {
			res.Passed = false
			failed = append(failed, c.Name+" "+c.Data+": "+c.Reason)
		}
	}
	switch {
	case res.Passed:
		res.Message = "The backup gate passed: every affected piece of data is backed up and verified"
	case s.Mode == "block":
		res.Blocked = true
		res.Message = "The backup gate blocks this update: " + strings.Join(failed, "; ")
	default:
		res.Message = "The backup gate warns: " + strings.Join(failed, "; ")
	}
	return res, nil
}
