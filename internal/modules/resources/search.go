package resources

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// Result is one global search match.
type Result struct {
	// Kind is a catalog kind, "service", "container" or "website".
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Context string `json:"context"`
	// Detail says what matched when it is not the name: an image, a tag.
	Detail        string `json:"detail,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	StackID       string `json:"stackId,omitempty"`
}

// Results groups global search matches.
type Results struct {
	Results []Result `json:"results"`
	// Truncated is set when a group had more matches than are shown.
	Truncated bool `json:"truncated"`
	// Unreachable names environments whose containers could not be searched.
	Unreachable []string `json:"unreachable"`
}

const perGroup = 20

// Search finds resources, stack services and containers matching q. Live
// container lists are read concurrently with a short deadline, so one slow
// engine cannot hold up the rest. The search module answers GET /api/search
// with it while its index is first being built.
func (m *Module) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := utf8.RuneCountInString(q); n < 2 || n > 100 {
		platform.Error(w, 400, "Search for 2 to 100 characters")
		return
	}
	admin := platform.CurrentUser(r).Role == "admin"
	needle := strings.ToLower(q)
	out := Results{Results: []Result{}, Unreachable: []string{}}
	scope, readable, err := m.scope(r, admin)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	// Services and containers belong to the server they run on.
	servers := platform.Reaching(r, "read")
	rows, err := m.DB.Query(r.Context(), catalogFor("$9")+`SELECT kind,id,name,context,tags,description,links FROM catalog`+filter("$8")+
		` ORDER BY (lower(name)=lower($6)) DESC,(name ILIKE $7) DESC,lower(name),kind LIMIT $5`, "", admin, "", like(q), perGroup+1, q, escape(q)+"%", scope, readable)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	var found []Result
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Search failed")
			return
		}
		found = append(found, Result{Kind: item.Kind, ID: item.ID, Name: item.Name, Context: item.Context, Detail: why(item, needle)})
	}
	rows.Close()
	if rows.Err() != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	out.add(found)

	if m.Sites != nil {
		if found, err = m.Sites(r.Context(), platform.CurrentUser(r), q, perGroup+1); err == nil {
			out.add(found)
		}
	}

	if admin && m.Services != nil {
		if stacks, err := m.Services(r.Context()); err == nil {
			found = nil
			for _, s := range stacks {
				if !servers("server", s.EnvironmentID) {
					continue
				}
				for _, svc := range s.Services {
					if strings.Contains(strings.ToLower(svc.Name), needle) || strings.Contains(strings.ToLower(svc.Image), needle) {
						found = append(found, Result{Kind: "service", ID: s.ID + "/" + svc.Name, Name: svc.Name, Context: s.Name, Detail: svc.Image, EnvironmentID: s.EnvironmentID, StackID: s.ID})
					}
				}
			}
			out.add(found)
		}
	}

	if m.Containers != nil {
		found = m.containers(r.Context(), needle, servers, &out)
		out.add(found)
	}
	// Results of a kind whose section the person hid are left out, as the
	// search index's are.
	if e, err := sections.ForUser(r.Context(), m.DB, platform.CurrentUser(r).ID); err == nil && e.Hides() {
		kept := []Result{}
		for _, f := range out.Results {
			if e.Visible(sections.ForSearchType(f.Kind)) {
				kept = append(kept, f)
			}
		}
		out.Results = kept
	}
	platform.JSON(w, 200, out)
}

func (o *Results) add(found []Result) {
	if len(found) > perGroup {
		found, o.Truncated = found[:perGroup], true
	}
	o.Results = append(o.Results, found...)
}

// why explains a match that is not in the name.
func why(r Resource, needle string) string {
	switch {
	case strings.Contains(strings.ToLower(r.Name), needle):
		return ""
	case strings.Contains(strings.ToLower(r.Description), needle):
		return r.Description
	}
	for _, t := range r.Tags {
		if strings.Contains(strings.ToLower(t), needle) {
			return "Tag: " + t
		}
	}
	for _, l := range r.Links {
		if strings.Contains(strings.ToLower(l.Title+" "+l.URL), needle) {
			return "Link: " + l.Title
		}
	}
	return ""
}

func (m *Module) containers(ctx context.Context, needle string, reach platform.Reach, out *Results) []Result {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE kind<>'kubernetes' ORDER BY name`)
	if err != nil {
		return nil
	}
	type environment struct{ id, name string }
	var envs []environment
	for rows.Next() {
		var e environment
		if rows.Scan(&e.id, &e.name) == nil && reach("server", e.id) {
			envs = append(envs, e)
		}
	}
	rows.Close()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	found := make([][]Result, len(envs))
	failed := make([]bool, len(envs))
	var wg sync.WaitGroup
	for i, e := range envs {
		wg.Go(func() {
			list, err := m.Containers(ctx, e.id)
			if err != nil {
				failed[i] = true
				return
			}
			for _, c := range list {
				name, image := containers.ContainerName(c), text(c, "Image")
				if strings.Contains(strings.ToLower(name), needle) || strings.Contains(strings.ToLower(image), needle) {
					found[i] = append(found[i], Result{Kind: "container", ID: text(c, "Id"), Name: name, Context: e.name, Detail: image + " · " + text(c, "State"), EnvironmentID: e.id})
				}
			}
		})
	}
	wg.Wait()
	var all []Result
	for i := range envs {
		if failed[i] {
			out.Unreachable = append(out.Unreachable, envs[i].name)
		}
		all = append(all, found[i]...)
	}
	return all
}

func text(row map[string]any, key string) string { s, _ := row[key].(string); return s }
