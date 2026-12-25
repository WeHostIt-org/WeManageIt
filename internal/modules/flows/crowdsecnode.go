package flows

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// --- CrowdSec: Ban Address ----------------------------------------------------

// crowdsecBanNode bans an address or range as Ban Address on the CrowdSec
// page does: the same right, protected addresses, CrowdSec's own approval
// setting, requests and audit. Core checks each ban before anyone is asked,
// and the node's Approval covers exactly what that check answered. Bans
// within limits someone allowed need no Approval (unattendedban.go).
type crowdsecBanNode struct{}

func init() { registerNode(crowdsecBanNode{}) }

func (crowdsecBanNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.crowdsec.ban", Version: 1, Title: "CrowdSec: Ban Address", Group: "wmi", Mode: "once", Docs: "flow-nodes/crowdsec-ban-address.md",
		Description: "Bans an address or range with CrowdSec on chosen Servers and connections, for a while and with a reason; asks for an Approval on every run, unless Ban Without an Approval allows the ban. Never bans protected addresses.",
		Parameters: withForcedGate(append([]ParamSpec{
			{Name: "address", Label: "Address", Type: "string", Required: true, Description: "An address, or a range such as 203.0.113.0/24."},
			{Name: "servers", Label: "Servers", Type: "servers", Description: "Servers that run CrowdSec."},
			{Name: "connections", Label: "Connections", Type: "list", Description: "CrowdSec connections with a machine login, by name or ID."},
			{Name: "duration", Label: "Duration", Type: "string", Default: "4h", Description: "Such as 30m, 4h or 7d."},
			{Name: "type", Label: "Type", Type: "options", Options: crowdsecBanTypes, Default: "ban"},
			{Name: "reason", Label: "Reason", Type: "string", Description: "One line, kept with the ban."},
			{Name: "wait", Label: "Wait until it finishes", Type: "boolean", Default: true},
		}, unattendedSpecs...)...)}
}

var crowdsecBanTypes = []string{"ban", "captcha", "throttle"}

func (crowdsecBanNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (crowdsecBanNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "address", "give the address to ban")
	if t := paramString(n, "type"); t != "" && !strings.Contains(t, "{{") && !slices.Contains(crowdsecBanTypes, t) {
		problem("choose a type: %s", strings.Join(crowdsecBanTypes, ", "))
	}
	if s := n.Parameters["servers"]; len(strList(s)) == 0 && len(strList(n.Parameters["connections"])) == 0 {
		problem("choose the Servers or connections to ban it on")
	}
	if _, _, bad := unattendedLimits(n); len(bad) > 0 {
		for _, p := range bad {
			problem("%s", p)
		}
	}
	checkGate(n, problem)
}

type crowdsecConnection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Auth string `json:"auth"`
}

// crowdsecRequest is a ban as Core answers it, checked or asked for.
type crowdsecRequest struct {
	ID          string         `json:"id"`
	Value       string         `json:"value"`
	Scope       string         `json:"scope"`
	Params      map[string]any `json:"params"`
	State       string         `json:"state"`
	ApprovalID  string         `json:"approvalId,omitempty"`
	Message     string         `json:"message,omitempty"`
	Fingerprint string         `json:"fingerprint,omitempty"`
	Steps       []struct {
		Kind    string `json:"kind"`
		ID      string `json:"id"`
		Name    string `json:"name"`
		State   string `json:"state"`
		Message string `json:"message,omitempty"`
	} `json:"steps"`
}

// label is what the Approval shows of one ban.
func (q crowdsecRequest) label() string {
	var where []string
	for _, s := range q.Steps {
		where = append(where, map[string]string{"server": "Server ", "connection": "connection "}[s.Kind]+s.Name)
	}
	verb := map[string]string{"captcha": "Ask for a captcha from", "throttle": "Throttle"}[str(q.Params["type"])]
	s := fmt.Sprintf("%s %s for %s on %s", orName(verb, "Ban"), q.Value, str(q.Params["duration"]), strings.Join(where, ", "))
	if r := str(q.Params["reason"]); r != "" {
		s += fmt.Sprintf(" (reason: %s)", r)
	}
	return s
}

// failure says where a ban that ran did not take, or nil.
func (q crowdsecRequest) failure() error {
	if q.State != "failed" && q.State != "partial" && q.State != "rejected" {
		return nil
	}
	var bad []string
	for _, s := range q.Steps {
		if s.State == "failed" {
			bad = append(bad, s.Name+": "+orName(s.Message, "failed"))
		}
	}
	if len(bad) == 0 {
		return fmt.Errorf("the ban of %s was %s: %s", q.Value, q.State, orName(q.Message, "no reason was given"))
	}
	return fmt.Errorf("%s was not banned on %d of %d places: %s", q.Value, len(bad), len(q.Steps), strings.Join(bad, "; "))
}

func (crowdsecBanNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	params, err := allParams(c)
	if err != nil {
		return nil, err
	}
	servers, err := r.servers(ctx, u)
	if err != nil {
		return nil, err
	}
	var conns []crowdsecConnection
	type ban struct {
		body  map[string]any
		plan  crowdsecRequest
		first int
	}
	bans := make([]ban, len(params))
	seen := map[string]int{}
	var ops []gateOp
	var planned []plannedBan
	for i, p := range params {
		var on, through []string
		for _, ref := range strList(p["servers"]) {
			s, err := pickRef("Server", ref, servers, func(x serverRef) string { return x.ID }, func(x serverRef) string { return x.Name })
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			on = append(on, s.ID)
		}
		if refs := strList(p["connections"]); len(refs) > 0 {
			if conns == nil {
				if err := r.api(ctx, u, http.MethodGet, "/api/crowdsec/connections", nil, &conns); err != nil {
					return nil, err
				}
			}
			for _, ref := range refs {
				cn, err := pickRef("CrowdSec connection", ref, conns, func(x crowdsecConnection) string { return x.ID }, func(x crowdsecConnection) string { return x.Name })
				if err != nil {
					return nil, fmt.Errorf("item %d: %w", i, err)
				}
				through = append(through, cn.ID)
			}
		}
		slices.Sort(on)
		slices.Sort(through)
		on, through = slices.Compact(on), slices.Compact(through)
		if len(on)+len(through) == 0 {
			return nil, fmt.Errorf("item %d: choose the Servers or connections to ban it on", i)
		}
		address := strings.TrimSpace(str(p["address"]))
		if address == "" {
			return nil, fmt.Errorf("item %d has no address to ban", i)
		}
		// The Approval, which names the address, is the confirmation.
		body := map[string]any{"value": address, "confirm": address, "duration": strings.TrimSpace(str(p["duration"])), "type": str(p["type"]), "reason": str(p["reason"]),
			"servers": on, "connections": through}
		check := map[string]any{"check": true}
		for k, v := range body {
			check[k] = v
		}
		var plan crowdsecRequest
		if err := r.api(ctx, u, http.MethodPost, "/api/crowdsec/ban", check, &plan); err != nil {
			return nil, fmt.Errorf("%s: %w", address, err)
		}
		if plan.State != "checked" || plan.Fingerprint == "" {
			return nil, errors.New("this Core does not check a ban before it runs; update it")
		}
		// Core leaves out places that cannot take the ban; a Flow says so
		// rather than banning in fewer places than it names.
		if len(plan.Steps) != len(on)+len(through) {
			return nil, fmt.Errorf("%s: not every chosen Server runs CrowdSec and lets %s run things, or a connection has no machine login", address, u.Username)
		}
		bans[i] = ban{body, plan, i}
		// The same ban for several items runs once.
		if first, ok := seen[plan.Fingerprint]; ok {
			bans[i].first = first
			continue
		}
		seen[plan.Fingerprint] = i
		planned = append(planned, plannedBan{i, plan})
		ops = append(ops, gateOp{Label: plan.label(), Method: http.MethodPost, Path: "/api/crowdsec/ban", Exact: plan.Fingerprint})
	}
	what := ""
	if len(ops) == 1 {
		what = "Ban " + bans[0].plan.Value + " with CrowdSec"
	} else {
		what = fmt.Sprintf("Ban %d addresses with CrowdSec", len(ops))
	}
	// Whoever allowed the bans stands where an approver would.
	by, unattended, err := r.unattended(ctx, c, planned)
	if err == nil && !unattended {
		by, err = r.gate(ctx, c, u, what, ops)
	}
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(bans))
	var out []Item
	for i, b := range bans {
		if b.first == i {
			wait := true
			if v, ok := params[i]["wait"].(bool); ok {
				wait = v
			}
			var follow func(string) (any, error)
			if wait {
				follow = func(id string) (any, error) { return r.followBan(ctx, u, id) }
			}
			res, err := r.op(ctx, c, i, func() (string, any, error) {
				var q crowdsecRequest
				step := platform.ApprovedStepInfo{By: by.By, ByID: by.ByID, Fingerprint: b.plan.Fingerprint}
				if err := r.api(platform.WithApprovedStep(ctx, step), u, http.MethodPost, "/api/crowdsec/ban", b.body, &q); err != nil {
					return "", nil, err
				}
				r.logf("%s: %s [%s].", c.Node.Name, b.plan.label(), q.ID)
				return q.ID, q, nil
			}, follow)
			details, approver := map[string]any{"address": b.plan.Value, "duration": b.plan.Params["duration"], "type": b.plan.Params["type"], "places": len(b.plan.Steps), "unattended": unattended}, by
			if unattended {
				details["allowedBy"], details["allowedById"], approver = by.By, by.ByID, approved{}
			}
			r.audit(ctx, c, u, "crowdsec.ban", b.plan.Value, outcomeOf(err), approver, details)
			if err != nil {
				return nil, err
			}
			results[i] = toMap(res)
		}
		out = append(out, pairedTo([]Item{{JSON: map[string]any{"ban": results[b.first]}}}, i)...)
	}
	return one(out), nil
}

// followBan waits for a ban to finish and returns it. One that waits for
// CrowdSec's own approval is returned as it is: nobody holds the run for
// days.
func (r *graphRun) followBan(ctx context.Context, u platform.User, id string) (any, error) {
	ticker := time.NewTicker(r.m.Jobs.PollInterval)
	defer ticker.Stop()
	for missed := 0; ; {
		var list []crowdsecRequest
		err := r.api(ctx, u, http.MethodGet, "/api/crowdsec/requests", nil, &list)
		i := slices.IndexFunc(list, func(q crowdsecRequest) bool { return q.ID == id })
		switch {
		case i >= 0 && list[i].State != "queued" && list[i].State != "running":
			return list[i], list[i].failure()
		case i < 0:
			if missed++; missed >= 10 {
				return nil, fmt.Errorf("the ban was asked for, but its result cannot be read (request %s): %v", id, orName(errText(err), "it is no longer among the latest requests"))
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
