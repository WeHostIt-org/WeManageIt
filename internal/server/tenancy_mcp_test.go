package server

import (
	"net/http"
	"slices"
	"strings"
)

// tenantMCP covers AI tools that connect with a key made in a tenant: they
// get that tenant's tools only, by the key's role, and every call is the
// tenant's own route under the gate.
func (f tenancyFixture) tenantMCP(cover func(...string), clean func(string, string, []byte), ann, vera *http.Client, server, container, bravoContainer string, agent *fakeAgent) {
	t := f.t
	cover("POST /api/mcp")
	key := func(c *http.Client, role string) string {
		var out struct{ Key string }
		f.decode(f.expect(c, "POST", "/api/me/api-keys", map[string]any{"name": "AI tool", "role": role, "days": 1}, nil, 201, ""), &out)
		return out.Key
	}
	type answer struct {
		Result struct {
			Instructions string
			IsError      bool
			Tools        []struct{ Name string }
			Content      []struct{ Text string }
		}
		Error *struct {
			Code    int
			Message string
		}
	}
	ask := func(key, method string, params any) answer {
		body := f.expect(anonymous(), "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, map[string]string{"Authorization": "Bearer " + key}, 200, "")
		clean("alpha", "POST /api/mcp "+method, body)
		var out answer
		f.decode(body, &out)
		return out
	}
	names := func(key string) []string {
		out := []string{}
		for _, x := range ask(key, "tools/list", nil).Result.Tools {
			out = append(out, x.Name)
		}
		return out
	}
	call := func(key, tool string, args map[string]any) answer {
		return ask(key, "tools/call", map[string]any{"name": tool, "arguments": args})
	}
	operator, viewer := key(ann, "operator"), key(vera, "viewer")
	if a := ask(viewer, "initialize", map[string]any{"protocolVersion": "2025-06-18"}); !strings.Contains(a.Result.Instructions, "one organization's own") {
		t.Errorf("instructions %+v", a)
	}
	all, some := names(operator), names(viewer)
	for _, want := range []string{"get_organization", "list_servers", "search_logs", "list_errors", "container_action", "stack_action"} {
		if !slices.Contains(all, want) {
			t.Errorf("the operator key lacks %s: %v", want, all)
		}
	}
	for _, no := range []string{"container_action", "stack_action", "list_workspaces", "cloud_overview", "run_action"} {
		if slices.Contains(some, no) {
			t.Errorf("the viewer key has %s", no)
		}
	}
	if slices.Contains(all, "list_workspaces") {
		t.Error("a platform tool inside a tenant")
	}
	// The platform's tools do not exist here, and a viewer's key cannot
	// call what it is not shown.
	for _, x := range []answer{call(operator, "list_workspaces", nil), call(viewer, "container_action", map[string]any{"server": server, "container": container, "action": "stop"})} {
		if x.Error == nil || !strings.HasPrefix(x.Error.Message, "Unknown tool") {
			t.Errorf("answered %+v", x)
		}
	}
	// Every reading tool answers, with alpha's data only.
	for tool, args := range map[string]map[string]any{
		"get_organization": nil, "list_servers": nil, "list_stacks": nil, "list_containers": {"server": server}, "search_logs": {"limit": 5}, "query_metrics": {"query": "up"},
		"list_errors": nil, "list_sites": nil, "search_network": {"q": "10.0.0.0/8"},
	} {
		if a := call(viewer, tool, args); a.Error != nil || a.Result.IsError || len(a.Result.Content) == 0 {
			t.Errorf("%s: %+v", tool, a)
		}
	}
	if a := call(operator, "container_action", map[string]any{"server": server, "container": container, "action": "restart"}); a.Error != nil || a.Result.IsError {
		t.Errorf("restart: %+v", a)
	}
	// Another tenant's container, and a path in place of an ID.
	before := agent.recorded()
	for _, id := range []string{bravoContainer, "../../../servers", container + "/../" + bravoContainer} {
		if a := call(operator, "container_action", map[string]any{"server": server, "container": id, "action": "stop"}); !a.Result.IsError {
			t.Errorf("container %q: %+v", id, a)
		}
	}
	for _, task := range agent.since(before) {
		if strings.HasSuffix(task.Path, "/stop") {
			t.Errorf("a stop reached the agent: %+v", task)
		}
	}
	if a := call(operator, "container_action", map[string]any{"server": server, "container": container, "action": "kill"}); !a.Result.IsError {
		t.Errorf("kill: %+v", a)
	}
}
