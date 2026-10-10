package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// Portainer reads the Compose stacks of a Portainer instance through its API
// (with an access token, sent as X-API-Key) and converts them into a Resource
// Sync document. environments maps Portainer environment (endpoint) names to
// WeManageIt environment names; unmapped ones keep their names.
//
// Converted: Compose stacks, from Git (repository and file) or from their
// stored file. Stopped stacks are saved without deploying. Reported: Swarm
// and Kubernetes stacks, stack environment variables and the environments
// to connect.
func Portainer(ctx context.Context, client *http.Client, address, token string, environments map[string]string) (Result, error) {
	var r Result
	base, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return r, fmt.Errorf("the Portainer address must be an http or https URL")
	}
	get := func(path string, out any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", base.String()+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-API-Key", token)
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if err := redirected("Portainer", res); err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		if err != nil {
			return err
		}
		if res.StatusCode != 200 {
			var e struct{ Message, Details string }
			_ = json.Unmarshal(body, &e)
			return fmt.Errorf("Portainer returned %d for %s: %s", res.StatusCode, path, strings.TrimSpace(e.Message+" "+e.Details))
		}
		return json.Unmarshal(body, out)
	}
	var endpoints []struct {
		ID   int    `json:"Id"`
		Name string `json:"Name"`
		Type int    `json:"Type"`
	}
	if err := get("/api/endpoints", &endpoints); err != nil {
		return r, err
	}
	names := map[int]string{}
	used := map[int]bool{}
	for _, e := range endpoints {
		names[e.ID] = e.Name
	}
	var stacks []struct {
		ID         int    `json:"Id"`
		Name       string `json:"Name"`
		Type       int    `json:"Type"`
		EndpointID int    `json:"EndpointId"`
		Status     int    `json:"Status"`
		Env        []struct {
			Name string `json:"name"`
		} `json:"Env"`
		GitConfig *struct {
			URL            string `json:"URL"`
			ReferenceName  string `json:"ReferenceName"`
			ConfigFilePath string `json:"ConfigFilePath"`
			ConfigHash     string `json:"ConfigHash"`
			Authentication *struct {
				Username string `json:"Username"`
			} `json:"Authentication"`
		} `json:"GitConfig"`
	}
	if err := get("/api/stacks", &stacks); err != nil {
		return r, err
	}
	sort.Slice(stacks, func(i, j int) bool { return stacks[i].Name < stacks[j].Name })
	for _, s := range stacks {
		switch s.Type {
		case 1:
			r.note("stack %s is a Swarm stack and was skipped; WeManageIt does not manage Swarm yet", s.Name)
			continue
		case 3:
			r.note("stack %s is a Kubernetes stack and was skipped", s.Name)
			continue
		}
		endpoint, ok := names[s.EndpointID]
		if !ok {
			r.note("stack %s belongs to an unknown Portainer environment (%d) and was skipped", s.Name, s.EndpointID)
			continue
		}
		used[s.EndpointID] = true
		stack := Stack{Name: r.name("stack", s.Name), Environment: environment(environments, endpoint)}
		if s.Status == 2 {
			off := false
			stack.Deploy = &off
		}
		if g := s.GitConfig; g != nil && g.URL != "" {
			u, err := url.Parse(g.URL)
			if err != nil || u.Scheme != "https" {
				r.note("stack %s reads %s, which is not an HTTPS Git URL; it was skipped", stack.Name, g.URL)
				continue
			}
			branch := strings.TrimPrefix(g.ReferenceName, "refs/heads/")
			if strings.HasPrefix(branch, "refs/") {
				r.note("stack %s follows %s; WeManageIt follows branches, so set a branch or commit for its repository", stack.Name, g.ReferenceName)
				branch = "main"
			}
			if branch == "" {
				branch = "main"
			}
			account := ""
			if g.Authentication != nil && g.Authentication.Username != "" {
				account = u.Host
			}
			stack.Repository = r.repository(g.URL, u.Host, branch, "", account)
			stack.File = g.ConfigFilePath
			if stack.File == "" {
				stack.File = "docker-compose.yml"
			}
		} else {
			var file struct {
				StackFileContent string `json:"StackFileContent"`
			}
			if err := get(fmt.Sprintf("/api/stacks/%d/file", s.ID), &file); err != nil {
				return r, err
			}
			stack.Compose = file.StackFileContent
		}
		if len(s.Env) > 0 {
			vars := []string{}
			for _, e := range s.Env {
				vars = append(vars, e.Name)
			}
			r.note("stack %s sets %s; add them as shared values (`wmi vars set`) or in its .env settings in the UI — values are not copied", stack.Name, strings.Join(vars, ", "))
		}
		r.Document.Stacks = append(r.Document.Stacks, stack)
	}
	ids := make([]int, 0, len(used))
	for id := range used {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		r.note("Portainer environment %s: connect it to WeManageIt as the environment %q (agent or Docker over TLS) before applying", names[id], environment(environments, names[id]))
	}
	return r, nil
}
