package pangolin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Blueprint is a Pangolin blueprint: public and private resources, public
// policies and site settings keyed by their stable identifiers (niceId).
type Blueprint map[string]any

var (
	blueprintSections = []string{"public-resources", "private-resources", "public-policies", "sites"}
	blueprintKey      = regexp.MustCompile(`^[a-zA-Z0-9-]{1,255}$`)
)

// ParseBlueprint reads a blueprint's YAML (or JSON), checking its sections
// and that its resources are keyed by valid identifiers.
func ParseBlueprint(content string) (Blueprint, error) {
	if len(content) > 256*1024 {
		return nil, errors.New("A blueprint is at most 256 KiB")
	}
	// Decoded as a plain map, so nested mappings are plain maps too.
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(content), &raw); err != nil {
		return nil, fmt.Errorf("The blueprint is not valid YAML: %v", err)
	}
	b := Blueprint(raw)
	if len(b) == 0 {
		return nil, errors.New("The blueprint is empty")
	}
	for section, value := range b {
		if !slices.Contains(blueprintSections, section) {
			return nil, fmt.Errorf("Unknown blueprint section %q; use %s", section, strings.Join(blueprintSections, ", "))
		}
		entries, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Blueprint section %s must map identifiers to definitions", section)
		}
		for key, def := range entries {
			if !blueprintKey.MatchString(key) {
				return nil, fmt.Errorf("%s: %q is not a valid identifier (letters, digits and hyphens)", section, key)
			}
			if _, ok := def.(map[string]any); !ok {
				return nil, fmt.Errorf("%s.%s must be a mapping", section, key)
			}
		}
	}
	return b, nil
}

// Keys lists a section's identifiers in order.
func (b Blueprint) Keys(section string) []string {
	entries, _ := b[section].(map[string]any)
	out := make([]string, 0, len(entries))
	for k := range entries {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (b Blueprint) entry(section, key string) map[string]any {
	entries, _ := b[section].(map[string]any)
	e, _ := entries[key].(map[string]any)
	return e
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// BlueprintPlan is what applying a blueprint would do: resources it creates,
// drift between Git and Pangolin, and conflicts with other configuration
// owners, which block it.
type BlueprintPlan struct {
	ConnectionID string   `json:"connectionId"`
	Creates      []string `json:"creates"`
	Drift        []string `json:"drift"`
	Conflicts    []string `json:"conflicts"`
}

// describeOwner names a configuration owner for people.
func describeOwner(x Managed) string {
	switch x.Owner {
	case "wemanageit":
		return "WeManageIt publishing (Containers → Networking & access)"
	case "blueprint":
		return "the Pangolin blueprint " + strings.TrimPrefix(x.Workload, "blueprint:") + " in a resource sync"
	case "labels":
		return "Compose labels (" + strings.TrimPrefix(x.Workload, "labels:") + ")"
	}
	return x.Owner
}

// ConnectionByName finds a connection by its name.
func (m *Module) ConnectionByName(ctx context.Context, name string) (Connection, error) {
	var id string
	if m.DB.QueryRow(ctx, `SELECT id::text FROM pangolin_connections WHERE name=$1`, name).Scan(&id) != nil {
		return Connection{}, fmt.Errorf("There is no Pangolin connection %q", name)
	}
	return m.Get(ctx, id)
}

// PlanBlueprint imports the connection's current state and compares the
// blueprint with it. owner names the declaring source, such as
// blueprint:<sync>/<name>.
func (m *Module) PlanBlueprint(ctx context.Context, connectionName, owner string, b Blueprint) (BlueprintPlan, error) {
	plan := BlueprintPlan{Creates: []string{}, Drift: []string{}, Conflicts: []string{}}
	conn, err := m.ConnectionByName(ctx, connectionName)
	if err != nil {
		return plan, err
	}
	plan.ConnectionID = conn.ID
	c, _, err := m.Connect(ctx, conn.ID)
	if err != nil {
		return plan, err
	}
	if err = m.sync(ctx, c, conn); err != nil {
		return plan, err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return plan, err
	}
	if err = p.Require("blueprints", "Applying blueprints"); err != nil {
		return plan, err
	}
	inv, err := m.Inventory(ctx, conn.ID)
	if err != nil {
		return plan, err
	}
	managed, err := m.managed(ctx, conn.ID, "")
	if err != nil {
		return plan, err
	}
	sites := map[int]string{}
	for _, s := range inv.Sites {
		sites[s.SiteID] = s.NiceID
	}
	byKey := map[string]ResourceView{}
	for _, r := range inv.Resources {
		byKey[r.NiceID] = r
	}
	for _, key := range b.Keys("public-resources") {
		want := b.entry("public-resources", key)
		r, exists := byKey[key]
		if !exists {
			plan.Creates = append(plan.Creates, key)
			continue
		}
		if x, found := managed["resource:"+strconv.Itoa(r.ResourceID)]; found && !(x.Owner == "blueprint" && x.Workload == owner) {
			plan.Conflicts = append(plan.Conflicts, fmt.Sprintf("Resource %s is managed by %s; change it there, or stop managing it there first", key, describeOwner(x)))
			continue
		}
		if id, until, contained := m.containedBy(ctx, conn.ID, r.ResourceID); contained {
			plan.Conflicts = append(plan.Conflicts, fmt.Sprintf("Resource %s cannot be applied now: %s", key, containedMessage(id, until)))
			continue
		}
		drift := func(field, live, git string) {
			if git != "" && live != git {
				plan.Drift = append(plan.Drift, fmt.Sprintf("%s: %s is %q in Pangolin, %q in Git", key, field, live, git))
			}
		}
		drift("name", r.Name, text(want["name"]))
		drift("mode", r.Kind(), text(want["mode"]))
		if r.FullDomain != nil {
			drift("full-domain", *r.FullDomain, text(want["full-domain"]))
		} else {
			drift("full-domain", "", text(want["full-domain"]))
		}
		if r.ProxyPort != nil {
			drift("proxy-port", strconv.Itoa(*r.ProxyPort), text(want["proxy-port"]))
		} else {
			drift("proxy-port", "", text(want["proxy-port"]))
		}
		if auth, ok := want["auth"].(map[string]any); ok {
			if sso, ok := auth["sso-enabled"].(bool); ok && sso != r.SSO {
				plan.Drift = append(plan.Drift, fmt.Sprintf("%s: sign-in is %v in Pangolin, %v in Git", key, r.SSO, sso))
			}
		}
		if targets, ok := want["targets"].([]any); ok {
			gitTargets, liveTargets := []string{}, []string{}
			for _, t := range targets {
				tm, _ := t.(map[string]any)
				gitTargets = append(gitTargets, text(tm["hostname"])+":"+text(tm["port"])+"@"+text(tm["site"]))
			}
			for _, t := range r.Targets {
				liveTargets = append(liveTargets, t.IP+":"+strconv.Itoa(t.Port)+"@"+sites[t.SiteID])
			}
			sort.Strings(gitTargets)
			sort.Strings(liveTargets)
			if strings.Join(gitTargets, ",") != strings.Join(liveTargets, ",") {
				plan.Drift = append(plan.Drift, fmt.Sprintf("%s: targets are %s in Pangolin, %s in Git", key, strings.Join(liveTargets, ", "), strings.Join(gitTargets, ", ")))
			}
		}
	}
	privateByKey := map[string]PrivateView{}
	for _, pr := range inv.Private {
		privateByKey[pr.NiceID] = pr
	}
	for _, key := range b.Keys("private-resources") {
		pr, exists := privateByKey[key]
		if !exists {
			plan.Creates = append(plan.Creates, key)
			continue
		}
		if x, found := managed["private:"+strconv.Itoa(pr.SiteResourceID)]; found && !(x.Owner == "blueprint" && x.Workload == owner) {
			plan.Conflicts = append(plan.Conflicts, fmt.Sprintf("Private resource %s is managed by %s; change it there", key, describeOwner(x)))
			continue
		}
		if dest := text(b.entry("private-resources", key)["destination"]); dest != "" && dest != pr.Destination {
			plan.Drift = append(plan.Drift, fmt.Sprintf("%s: destination is %q in Pangolin, %q in Git", key, pr.Destination, dest))
		}
	}
	return plan, nil
}

// ApplyBlueprint applies a blueprint through the Integration API, then
// records its resources as owned by the blueprint, so WeManageIt's
// publishing and other blueprints leave them alone. Pangolin creates and
// updates resources by identifier; it does not delete undeclared ones.
func (m *Module) ApplyBlueprint(ctx context.Context, connectionID, owner string, b Blueprint, out io.Writer) error {
	c, conn, err := m.Connect(ctx, connectionID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	body := map[string]string{"blueprint": base64.StdEncoding.EncodeToString(raw)}
	if err = c.Do(ctx, "PUT", "/org/"+url.PathEscape(conn.OrgID)+"/blueprint", body, nil); err != nil {
		return Explain("Applying the blueprint", err)
	}
	fmt.Fprintf(out, "Pangolin applied the blueprint to %s.\n", conn.Name)
	if err = m.sync(ctx, c, conn); err != nil {
		return err
	}
	inv, err := m.Inventory(ctx, conn.ID)
	if err != nil {
		return err
	}
	keys := map[string]bool{}
	for _, k := range append(b.Keys("public-resources"), b.Keys("private-resources")...) {
		keys[k] = true
	}
	claim := func(kind string, id int) error {
		_, err := m.DB.Exec(ctx, `INSERT INTO pangolin_managed(connection_id,kind,external_id,workload,owner,created) VALUES($1,$2,$3,$4,'blueprint',false)
 ON CONFLICT(connection_id,kind,external_id) DO UPDATE SET workload=EXCLUDED.workload,owner='blueprint',created=false,updated_at=now()`, conn.ID, kind, strconv.Itoa(id), owner)
		return err
	}
	claimed := 0
	for _, r := range inv.Resources {
		if keys[r.NiceID] {
			if err = claim("resource", r.ResourceID); err != nil {
				return err
			}
			claimed++
		}
	}
	for _, pr := range inv.Private {
		if keys[pr.NiceID] {
			if err = claim("private", pr.SiteResourceID); err != nil {
				return err
			}
			claimed++
		}
	}
	fmt.Fprintf(out, "%d resource(s) are now configured from this blueprint.\n", claimed)
	if claimed < len(keys) {
		fmt.Fprintf(out, "%d declared resource(s) were not found after applying; check the blueprint's sites and domains in Pangolin.\n", len(keys)-claimed)
	}
	return nil
}

// ReleaseBlueprint stops treating a blueprint's resources as owned by it;
// Pangolin keeps them as they are.
func (m *Module) ReleaseBlueprint(ctx context.Context, connectionID, owner string) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM pangolin_managed WHERE connection_id::text=$1 AND owner='blueprint' AND workload=$2`, connectionID, owner)
	return err
}

// labelKeys reads the resource identifiers a container's pangolin.* labels
// declare, as Pangolin's connector does.
func labelKeys(labels map[string]string) (public, private []string) {
	seen := map[string]bool{}
	for k := range labels {
		for _, section := range []string{"public-resources", "private-resources"} {
			rest, found := strings.CutPrefix(k, "pangolin."+section+".")
			if !found {
				continue
			}
			key, _, _ := strings.Cut(rest, ".")
			if !blueprintKey.MatchString(key) || seen[section+key] {
				continue
			}
			seen[section+key] = true
			if section == "public-resources" {
				public = append(public, key)
			} else {
				private = append(private, key)
			}
		}
	}
	sort.Strings(public)
	sort.Strings(private)
	return public, private
}

// claimLabels records resources declared by Compose labels on linked
// servers as owned by those labels, and reports resources that labels and
// another owner both claim.
func (m *Module) claimLabels(ctx context.Context, connectionID string, containersOf func(string) []Container, envs []string) ([]string, error) {
	resources, err := m.objects(ctx, connectionID, "resource")
	if err != nil {
		return nil, err
	}
	privates, err := m.objects(ctx, connectionID, "private")
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, raw := range resources {
		var r Resource
		if json.Unmarshal(raw, &r) == nil {
			ids["resource:"+r.NiceID] = strconv.Itoa(r.ResourceID)
		}
	}
	for _, raw := range privates {
		var p PrivateResource
		if json.Unmarshal(raw, &p) == nil {
			ids["private:"+p.NiceID] = strconv.Itoa(p.SiteResourceID)
		}
	}
	managed, err := m.managed(ctx, connectionID, "")
	if err != nil {
		return nil, err
	}
	conflicts := []string{}
	keep := map[string]bool{}
	for _, env := range envs {
		for _, c := range containersOf(env) {
			public, private := labelKeys(c.Labels)
			source := "labels:" + env + "/" + c.Name
			if c.Project != "" {
				source = "labels:" + env + "/" + c.Project
			}
			for kind, keys := range map[string][]string{"resource": public, "private": private} {
				for _, key := range keys {
					id, found := ids[kind+":"+key]
					if !found {
						continue
					}
					if x, owned := managed[kind+":"+id]; owned && x.Owner != "labels" {
						conflicts = append(conflicts, fmt.Sprintf("%s is declared by Compose labels on %s and also managed by %s", key, c.Name, describeOwner(x)))
						continue
					}
					keep[kind+":"+id] = true
					if _, err := m.DB.Exec(ctx, `INSERT INTO pangolin_managed(connection_id,kind,external_id,workload,owner,created) VALUES($1,$2,$3,$4,'labels',false)
 ON CONFLICT(connection_id,kind,external_id) DO UPDATE SET workload=EXCLUDED.workload,updated_at=now() WHERE pangolin_managed.owner='labels'`, connectionID, kind, id, source); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for k, x := range managed {
		if x.Owner == "labels" && !keep[k] {
			kind, id, _ := strings.Cut(k, ":")
			if _, err := m.DB.Exec(ctx, `DELETE FROM pangolin_managed WHERE connection_id::text=$1 AND kind=$2 AND external_id=$3 AND owner='labels'`, connectionID, kind, id); err != nil {
				return nil, err
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts, nil
}
