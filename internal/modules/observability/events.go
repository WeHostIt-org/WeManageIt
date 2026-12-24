package observability

// Event filters narrow the events source to one Server, Stack or container,
// so a page about that object (and its panels) shows only its deploys,
// executions and alerts.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// eventFilter is the part of an events query that picks an object. Stack
// and container widen each other (a container's Stack deploys are its
// deploys too); the environment narrows both.
type eventFilter struct {
	Environment string `json:"environment"` // Server ID (wmi_environment)
	Stack       string `json:"stack"`       // Compose project name
	Container   string `json:"container"`   // Container name
	// Filled from the environment by resolve.
	endpoint, envName string
}

func (f eventFilter) empty() bool {
	return f.Environment == "" && f.Stack == "" && f.Container == ""
}

// resolve reads the Server (by ID, or by name as dashboard variables often
// hold) with its endpoint and name, which jobs carry instead of its ID. An
// unknown Server matches nothing.
func (s eventsSource) resolve(ctx context.Context, f *eventFilter) {
	if f.Environment == "" {
		return
	}
	var id string
	if s.m.DB.QueryRow(ctx, `SELECT id::text, endpoint, name FROM environments WHERE id::text=$1 OR name=$1 ORDER BY (id::text=$1) DESC LIMIT 1`,
		f.Environment).Scan(&id, &f.endpoint, &f.envName) != nil {
		f.endpoint, f.envName = "\x00none", "\x00none"
		return
	}
	f.Environment, f.endpoint = id, strings.TrimRight(f.endpoint, "/")
}

// maxEventPages bounds how many pages of executions one events query reads
// (the jobs API pages by 50).
const maxEventPages = 10

// jobsIn lists the executions created in the range, newest first, as the
// jobs API answers them ({items, nextCursor}), optionally of one resource.
// People who may not list executions see none, rather than an error.
func (s eventsSource) jobsIn(ctx context.Context, from, to time.Time, resource string) ([]any, error) {
	var out []any
	before := int64(0)
	for range maxEventPages {
		// An execution created a little before the range may start in it.
		p := url.Values{"from": {from.Add(-time.Hour).UTC().Format(time.RFC3339)}, "to": {to.UTC().Format(time.RFC3339)}}
		if resource != "" {
			p.Set("resource", resource)
		}
		if before > 0 {
			p.Set("before", strconv.FormatInt(before, 10))
		}
		v, err := inventorySource{s.m, s.r}.get(ctx, "/api/jobs?"+p.Encode())
		if errors.Is(err, errForbidden) {
			return nil, nil
		}
		if err != nil {
			return out, err
		}
		page, _ := v.(map[string]any)
		items, _ := page["items"].([]any)
		out = append(out, items...)
		next, _ := page["nextCursor"].(float64)
		if next <= 0 {
			break
		}
		before = int64(next)
	}
	return out, nil
}

// maxChangePages bounds how many pages of the change timeline one events
// query reads (500 changes each).
const maxChangePages = 4

// changesIn reads the change timeline as the viewer, who sees only what
// they may read, for markers on charts. An edition without the timeline
// has none.
func (s eventsSource) changesIn(ctx context.Context, from, to time.Time, f eventFilter) ([][]any, error) {
	if f.endpoint == "\x00none" {
		return nil, nil
	}
	p := url.Values{"from": {from.UTC().Format(time.RFC3339Nano)}, "to": {to.UTC().Format(time.RFC3339Nano)}, "limit": {"500"}}
	if f.Environment != "" {
		p.Set("server", f.Environment)
	}
	if f.Stack != "" {
		p.Set("stack", f.Stack)
	}
	if f.Container != "" {
		p.Set("container", f.Container)
	}
	var rows [][]any
	for range maxChangePages {
		v, err := inventorySource{s.m, s.r}.get(ctx, "/api/changes/timeline?"+p.Encode())
		if errors.Is(err, errForbidden) {
			return rows, nil
		}
		if err != nil {
			return rows, err
		}
		page, _ := v.(map[string]any)
		list, _ := page["changes"].([]any)
		for _, it := range list {
			c, _ := it.(map[string]any)
			at := tsOf(c, "at")
			if at == 0 {
				continue
			}
			title, _ := c["summary"].(string)
			state, _ := c["state"].(string)
			area, _ := c["area"].(string)
			var end any
			if e := tsOf(c, "finishedAt"); e > 0 {
				end = e
			}
			rows = append(rows, []any{at, end, title, state, "changes," + area})
		}
		next, _ := page["next"].(string)
		if next == "" {
			break
		}
		p.Set("before", next)
	}
	return rows, nil
}

// jobResource is the one job resource a Stack's deploys share, so the jobs
// API can be asked for just those; "" when the filter is wider.
func (f eventFilter) jobResource(typ string) string {
	if typ != "deploys" || f.Stack == "" || f.Container != "" || f.endpoint == "" || f.endpoint == "\x00none" {
		return ""
	}
	return "compose:" + f.endpoint + ":" + f.Stack
}

// deployKind reports whether a job kind changes what runs: Compose
// operations, container creation and replacement, applied updates,
// template deploys and moves.
func deployKind(kind string) bool {
	switch kind {
	case "compose.validate", "compose.images", "compose.pull", "compose.remove-old-directory":
		return false
	case "container.create", "container.replace", "updates.apply", "workload.move", "template.kubernetes":
		return true
	}
	return strings.HasPrefix(kind, "compose.")
}

// onEndpoint reports whether a job resource names the endpoint (or the
// Server's ID) as a whole segment ("compose:<endpoint>:<stack>",
// "containers:<endpoint>", "host:<id>").
func onEndpoint(resource, endpoint string) bool {
	i := strings.Index(resource, endpoint)
	if endpoint == "" || i < 0 {
		return false
	}
	rest := resource[i+len(endpoint):]
	return rest == "" || rest[0] == ':' || rest[0] == '/'
}

// jobMatches reports whether a job (as the jobs API lists it) belongs to
// the object.
func (f eventFilter) jobMatches(job map[string]any) bool {
	if f.empty() {
		return true
	}
	resource, _ := job["resource"].(string)
	label, _ := job["label"].(string)
	if f.Environment != "" && !onEndpoint(resource, f.endpoint) && !onEndpoint(resource, f.Environment) &&
		!strings.HasSuffix(label, " · "+f.envName) {
		return false
	}
	if f.Stack == "" && f.Container == "" {
		return true
	}
	if f.Stack != "" && strings.HasPrefix(resource, "compose:") && strings.HasSuffix(resource, ":"+f.Stack) {
		return true
	}
	return f.Container != "" && strings.HasPrefix(label, f.Container+" · ")
}

// alertMatches reports whether an alert (as the alerts API lists it)
// belongs to the object.
func (f eventFilter) alertMatches(alert map[string]any) bool {
	if f.empty() {
		return true
	}
	env, _ := alert["environmentId"].(string)
	if f.Environment != "" && env != f.Environment {
		return false
	}
	if f.Stack == "" && f.Container == "" {
		return true
	}
	kind, _ := alert["resourceKind"].(string)
	name, _ := alert["resourceName"].(string)
	return (f.Stack != "" && kind == "stack" && name == f.Stack) || (f.Container != "" && kind == "container" && name == f.Container)
}
