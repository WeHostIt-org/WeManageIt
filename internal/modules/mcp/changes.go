package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"wemanageit/internal/definitions"
	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/delivery"
)

// Propose and act tools. Calling one opens a request a person approves;
// the approved request runs as the person (Execute), checked again.

// mustCan refuses a request the person could not make themselves, before
// it waits for anyone.
func (m *Module) mustCan(r *http.Request, method, path string) error {
	if m.Can != nil && !m.Can(personal(r), method, path) {
		return errors.New("you may not do this yourself, so an AI client may not ask for it")
	}
	return nil
}

// pretty is a value as the approver reads it: all of it, never cut. A
// request too large to show is refused when it opens (ai.MaxShown), and
// the approval also shows every argument it runs with.
func pretty(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// changesDigest is a digest of a dry run's changes: an approved item
// proposal saves only if saving it would still change the same.
func changesDigest(changes []delivery.Change) string {
	b, _ := json.Marshal(summary(changes))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// lifecycle is an act tool that posts to one route.
func (m *Module) post(r *http.Request, path string, body any) (any, error) {
	var out any
	err := m.api(r, "POST", path, body, &out)
	if out == nil && err == nil {
		out = map[string]any{"ok": true}
	}
	return out, err
}

func (m *Module) changeTools() []spec {
	server := str("Server (environment) ID")
	container := str("Container name or ID")
	why := str("Why: shown to the person who approves")
	return []spec{
		// Propose.
		{Tool: Tool{Name: "wmi_plans_propose", Title: "Propose a Plan", Description: "Write a plan (what to change, why and how to undo it) for a person to review and approve. Nothing runs: approving records the reviewed plan.",
			InputSchema: obj(map[string]any{"title": str("Plan title"), "steps": str("The steps, one per line"), "why": why, "rollback": str("How to undo it")}, "title", "steps"), Annotations: changes()},
			Domain: "plans", Tier: "propose", Node: "automation/approvals", Cap: "propose",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				if arg(a, "title") == "" || arg(a, "steps") == "" || len(arg(a, "steps")) > 6000 {
					return ai.RequestInput{}, errors.New("give a title and up to 6,000 characters of steps")
				}
				return ai.RequestInput{Asks: "A plan is for you to read first", Title: "Plan: " + arg(a, "title"), Summary: "Steps:\n" + arg(a, "steps") + "\n\nWhy: " + arg(a, "why") + "\n\nRollback: " + arg(a, "rollback")}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				return map[string]any{"reviewed": true, "title": arg(a, "title")}, nil
			}},
		{Tool: Tool{Name: "wmi_observe_propose_alert_rule", Title: "Propose an Alert Rule", Description: "Draft an Observe alert rule (Grafana-shaped, as POST /api/observe/rules takes it). Once a person approves, it is created paused, for them to review and resume.",
			InputSchema: obj(map[string]any{"rule": map[string]any{"type": "object", "description": "The rule: title, queries, condition, for, labels and annotations"}, "why": why}, "rule"), Annotations: changes()},
			Domain: "observe", Tier: "propose", Node: "observe/alert-rules", Cap: "propose", Probe: "POST /api/observe/rules",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				rule, _ := a["rule"].(map[string]any)
				title, _ := rule["title"].(string)
				if rule == nil || strings.TrimSpace(title) == "" {
					return ai.RequestInput{}, errors.New("give the rule with its title")
				}
				return ai.RequestInput{Asks: ai.AsksNever, Title: "Draft alert rule: " + title, Summary: "Created paused once approved.\n\nWhy: " + arg(a, "why") + "\n\n" + pretty(rule)}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				rule, _ := a["rule"].(map[string]any)
				rule["isPaused"] = true
				return m.post(r, "/api/observe/rules", rule)
			}},
		{Tool: Tool{Name: "wmi_advertising_propose_change", Title: "Propose an Ad Change", Description: "Ask to pause a campaign, ad set or ad, or to change a budget. Once a person approves, it goes through the Publishing Queue as theirs, under every spend limit. It can not start or publish ads.",
			InputSchema: obj(map[string]any{"account": str("Ad account ID, from wmi_advertising_overview"), "level": str("campaign, set or ad"), "id": str("The campaign's, ad set's or ad's own ID at the network"), "name": str("Its name, for the person who approves"),
				"action": str("pause or budget"), "budget": str("The new budget in millionths of the currency, for budget"), "was": str("The budget it has now, in millionths, for budget"), "why": why}, "account", "level", "id", "name", "action", "why"), Annotations: changes()},
			Domain: "advertising", Tier: "propose", Node: "advertising/advertising-campaigns", Cap: "propose", Probe: "GET /api/advertising",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				body, err := adChange(a)
				if err != nil {
					return ai.RequestInput{}, err
				}
				title := "Pause " + arg(a, "name")
				if body["action"] == "budget" {
					title = "Change the budget of " + arg(a, "name")
				}
				return ai.RequestInput{Asks: "A change to ads that spend money always asks", Title: title, Summary: "Why: " + arg(a, "why") + "\n\n" + pretty(body)}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				body, err := adChange(a)
				if err != nil {
					return nil, err
				}
				return m.post(r, "/api/advertising/changes", body)
			}},
		{Tool: Tool{Name: "wmi_dashboards_propose", Title: "Propose a Dashboard", Description: "Draft a dashboard (name, description, widgets and layouts, or a template). Once a person approves, it is created as their own private dashboard.",
			InputSchema: obj(map[string]any{"name": str("Dashboard name"), "description": str("Description"), "template": str("Template ID"), "widgets": map[string]any{"type": "array", "description": "Widgets"},
				"layouts": map[string]any{"type": "object", "description": "Layouts"}, "why": why}, "name"), Annotations: changes()},
			Domain: "dashboards", Tier: "propose", Node: "dashboard/manage-dashboards", Cap: "propose", Probe: "POST /api/dashboards",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				if arg(a, "name") == "" || len(arg(a, "name")) > 60 {
					return ai.RequestInput{}, errors.New("give a name of up to 60 characters")
				}
				body := dashboardBody(a)
				return ai.RequestInput{Asks: ai.AsksNever, Title: "Draft dashboard: " + arg(a, "name"), Summary: "Why: " + arg(a, "why") + "\n\n" + pretty(body)}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				return m.post(r, "/api/dashboards", dashboardBody(a))
			}},
		{Tool: Tool{Name: "wmi_automation_propose_item", Title: "Propose an Action or Flow", Description: "Draft an item (Action, Flow, App, Route, Schedule or Trigger) in the definitions format. It is validated now and the change shown to the approver; once approved it is saved and deployed as a new version, through the workspace's protection rules.",
			InputSchema: obj(map[string]any{"workspace": str("Workspace ID"), "kind": kinds, "name": str("Item name"), "folder": str("Folder name"), "spec": map[string]any{"type": "object"},
				"message": str("Deploy message"), "why": why}, "workspace", "kind", "name", "spec"), Annotations: changes()},
			Domain: "automation", Tier: "propose", Node: "automation", Cap: "propose",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				if m.Delivery == nil {
					return ai.RequestInput{}, errUnknownTool
				}
				it, err := itemOf(a)
				if err != nil {
					return ai.RequestInput{}, err
				}
				changes, err := m.Delivery.Deploy(r.Context(), personalUser(r), arg(a, "workspace"), definitions.Bundle{Items: []definitions.Item{it}},
					delivery.Options{Kinds: []string{it.Kind}, DryRun: true, DeployApps: true})
				if err != nil {
					return ai.RequestInput{}, err
				}
				for _, c := range changes {
					if c.Error != "" {
						return ai.RequestInput{}, errors.New(c.Error)
					}
				}
				return ai.RequestInput{Asks: "Saving Scripts, Flows and other items always asks: they could do anything later", Title: fmt.Sprintf("Save %s %s", it.Kind, it.Name), Summary: "Why: " + arg(a, "why") + "\n\nChanges:\n" + pretty(summary(changes)),
					WorkspaceID: arg(a, "workspace"), Pin: map[string]any{"workspace": arg(a, "workspace"), "kind": it.Kind, "name": it.Name, "changes": changesDigest(changes)}}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				it, err := itemOf(a)
				if err != nil {
					return nil, err
				}
				// The approver saw what saving would change then; if the item
				// or workspace changed since, it is not saved.
				pin := pinOf(r)
				want, _ := pin["changes"].(string)
				if want == "" || pin["workspace"] != arg(a, "workspace") {
					return nil, errors.New("this request was not pinned to the changes its approver saw; ask again")
				}
				dry, err := m.Delivery.Deploy(r.Context(), personalUser(r), arg(a, "workspace"), definitions.Bundle{Items: []definitions.Item{it}},
					delivery.Options{Kinds: []string{it.Kind}, DryRun: true, DeployApps: true})
				if err != nil {
					return nil, err
				}
				if changesDigest(dry) != want {
					return nil, errors.New("the item or its workspace changed since the request was approved: saving it would change something else now; ask again")
				}
				changes, err := m.Delivery.Deploy(r.Context(), personalUser(r), arg(a, "workspace"), definitions.Bundle{Items: []definitions.Item{it}},
					delivery.Options{Kinds: []string{it.Kind}, Message: arg(a, "message"), DeployApps: true})
				if err != nil {
					return nil, err
				}
				for _, c := range changes {
					if c.Error != "" {
						return nil, errors.New(c.Error)
					}
				}
				return map[string]any{"changes": summary(changes)}, nil
			}},
		// Act.
		{Tool: Tool{Name: "wmi_remote_request_access", Title: "Request Remote Access", Description: "Ask, as you, for temporary access to a Remote Access connection: once you approve this, an access request opens for the connection's approvers as usual. It never opens a session and is never break-glass.",
			InputSchema: obj(map[string]any{"connection": str("Connection ID"), "minutes": num("For how many minutes", 5, 1440), "why": str("The reason, at least 10 characters: approvers read it")}, "connection", "minutes", "why"), Annotations: acts()},
			Domain: "remote", Tier: "act", Node: "remote-access/access-requests", Cap: "act", Probe: "POST /api/remote/requests",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				c, err := id(a, "connection")
				if err != nil {
					return ai.RequestInput{}, err
				}
				if len([]rune(strings.TrimSpace(arg(a, "why")))) < 10 {
					return ai.RequestInput{}, errors.New("give a reason of at least 10 characters")
				}
				if err := m.mustCan(r, "POST", "/api/remote/requests"); err != nil {
					return ai.RequestInput{}, err
				}
				minutes, _ := a["minutes"].(float64)
				return ai.RequestInput{Asks: "Access always asks", Title: "Request access to connection " + c, Summary: fmt.Sprintf("Ask for %d minutes of access to Remote Access connection %s.\n\nReason: %s", int(minutes), c, arg(a, "why"))}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				c, err := id(a, "connection")
				if err != nil {
					return nil, err
				}
				minutes, _ := a["minutes"].(float64)
				return m.post(r, "/api/remote/requests", map[string]any{"connectionId": c, "minutes": int(minutes), "reason": arg(a, "why")})
			}},
		{Tool: Tool{Name: "wmi_containers_restart", Title: "Restart a Container", Description: "Ask to restart a container. A person approves before it runs, as them.",
			InputSchema: obj(map[string]any{"server": server, "container": container, "why": why}, "server", "container"), Annotations: acts()},
			Domain: "containers", Tier: "act", Node: "infrastructure/containers", Cap: "act", Probe: "GET /api/environments",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				env, err := id(a, "server")
				if err != nil {
					return ai.RequestInput{}, err
				}
				c, err := id(a, "container")
				if err != nil {
					return ai.RequestInput{}, err
				}
				if err := m.mustCan(r, "POST", "/api/environments/"+env+"/containers/"+c+"/restart"); err != nil {
					return ai.RequestInput{}, err
				}
				return ai.RequestInput{Asks: production(m, r, arg(a, "server")), Title: "Restart container " + arg(a, "container"), Summary: fmt.Sprintf("Restart container %s on server %s.\n\nWhy: %s", arg(a, "container"), arg(a, "server"), arg(a, "why"))}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				env, _ := id(a, "server")
				c, _ := id(a, "container")
				return m.post(r, "/api/environments/"+env+"/containers/"+c+"/restart", nil)
			}},
		{Tool: Tool{Name: "wmi_backups_run_policy", Title: "Run a Backup", Description: "Ask to run a backup policy now. A person approves before it runs, as them.",
			InputSchema: obj(map[string]any{"policy": str("Backup policy ID"), "why": why}, "policy"), Annotations: acts()},
			Domain: "backups", Tier: "act", Node: "backup-recovery/backups", Cap: "act", Probe: "GET /api/backup-policies",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				p, err := id(a, "policy")
				if err != nil {
					return ai.RequestInput{}, err
				}
				if err := m.mustCan(r, "POST", "/api/backup-policies/"+p+"/run"); err != nil {
					return ai.RequestInput{}, err
				}
				return ai.RequestInput{Asks: ai.AsksNever, Title: "Run backup policy " + arg(a, "policy"), Summary: "Back up now with policy " + arg(a, "policy") + ".\n\nWhy: " + arg(a, "why")}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				p, _ := id(a, "policy")
				return m.post(r, "/api/backup-policies/"+p+"/run", nil)
			}},
		{Tool: Tool{Name: "wmi_alerts_resolve", Title: "Resolve an Alert", Description: "Ask to resolve an open alert. A person approves before it runs, as them.",
			InputSchema: obj(map[string]any{"alert": str("Alert ID"), "why": why}, "alert"), Annotations: acts()},
			Domain: "alerts", Tier: "act", Node: "overview/alerts", Cap: "act", Probe: "GET /api/alerts",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				al, err := id(a, "alert")
				if err != nil {
					return ai.RequestInput{}, err
				}
				if err := m.mustCan(r, "POST", "/api/alerts/"+al+"/resolve"); err != nil {
					return ai.RequestInput{}, err
				}
				return ai.RequestInput{Asks: ai.AsksNever, Title: "Resolve alert " + arg(a, "alert"), Summary: "Resolve alert " + arg(a, "alert") + ".\n\nWhy: " + arg(a, "why")}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				al, _ := id(a, "alert")
				return m.post(r, "/api/alerts/"+al+"/resolve", nil)
			}},
		{Tool: Tool{Name: "wmi_incidents_acknowledge", Title: "Acknowledge an Incident", Description: "Ask to acknowledge an incident. A person approves before it runs, as them.",
			InputSchema: obj(map[string]any{"incident": str("Incident ID"), "why": why}, "incident"), Annotations: acts()},
			Domain: "incidents", Tier: "act", Node: "incidents/incidents", Cap: "act", Probe: "GET /api/incidents",
			ask: func(m *Module, r *http.Request, a map[string]any) (ai.RequestInput, error) {
				in, err := id(a, "incident")
				if err != nil {
					return ai.RequestInput{}, err
				}
				if err := m.mustCan(r, "POST", "/api/incidents/"+in+"/acknowledge"); err != nil {
					return ai.RequestInput{}, err
				}
				return ai.RequestInput{Asks: ai.AsksNever, Title: "Acknowledge incident " + arg(a, "incident"), Summary: "Acknowledge incident " + arg(a, "incident") + ".\n\nWhy: " + arg(a, "why")}, nil
			},
			exec: func(m *Module, r *http.Request, a map[string]any) (any, error) {
				in, _ := id(a, "incident")
				return m.post(r, "/api/incidents/"+in+"/acknowledge", map[string]any{})
			}},
	}
}

// production says how YOLO Mode treats a change on a Server: one tagged
// prod or production asks unless the policy lets it run, and one that
// cannot be read counts as production.
func production(m *Module, r *http.Request, server string) string {
	var list []struct {
		ID   string   `json:"id"`
		Tags []string `json:"tags"`
	}
	if err := m.api(r, "GET", "/api/environments", nil, &list); err != nil {
		return ai.AsksProduction
	}
	for _, e := range list {
		if e.ID == server {
			for _, t := range e.Tags {
				if t = strings.ToLower(strings.TrimSpace(t)); t == "prod" || t == "production" || strings.HasSuffix(t, ":prod") || strings.HasSuffix(t, ":production") || strings.HasSuffix(t, "=prod") || strings.HasSuffix(t, "=production") {
					return ai.AsksProduction
				}
			}
			return ai.AsksNever
		}
	}
	return ai.AsksProduction
}

func dashboardBody(a map[string]any) map[string]any {
	body := map[string]any{"name": arg(a, "name"), "description": arg(a, "description")}
	if t := arg(a, "template"); t != "" {
		body["template"] = t
	}
	if w, ok := a["widgets"].([]any); ok {
		body["widgets"] = w
	}
	if l, ok := a["layouts"].(map[string]any); ok {
		body["layouts"] = l
	}
	return body
}

func itemOf(a map[string]any) (definitions.Item, error) {
	it := definitions.Item{Kind: arg(a, "kind"), Name: arg(a, "name"), Folder: arg(a, "folder")}
	it.Spec, _ = a["spec"].(map[string]any)
	if it.Spec == nil || it.Name == "" || it.Kind == "" || arg(a, "workspace") == "" {
		return it, errors.New("give the workspace, kind, name and spec")
	}
	return it, nil
}

// adChange is the change an AI may ask for at an ad network: to pause, or
// another budget. Never to start.
func adChange(a map[string]any) (map[string]any, error) {
	level, action := arg(a, "level"), arg(a, "action")
	if level != "campaign" && level != "set" && level != "ad" {
		return nil, errors.New("level is campaign, set or ad")
	}
	if arg(a, "account") == "" || arg(a, "id") == "" || arg(a, "name") == "" || arg(a, "why") == "" {
		return nil, errors.New("give the ad account, the ID, the name and why")
	}
	body := map[string]any{"accountId": arg(a, "account"), "level": level, "id": arg(a, "id"), "action": action, "reason": arg(a, "why")}
	switch action {
	case "pause":
	case "budget":
		for _, k := range []string{"budget", "was"} {
			v, err := strconv.ParseInt(arg(a, k), 10, 64)
			if err != nil || v < 0 || k == "budget" && v == 0 {
				return nil, errors.New("give budget and was as whole numbers, in millionths of the currency")
			}
			body[k] = v
		}
		// The person who approves sees both amounts.
		body["confirm"] = true
	default:
		return nil, errors.New("action is pause or budget")
	}
	return body, nil
}
