package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type execution struct {
	RefreshStackID string
	StackVersion   int
	Actor          platform.User
	Repo           Repo
	Credential     Credential
	Deploy         bool
	Environment    environments.Environment
	TLS            *environments.TLSCredentials
}

func (m *Module) prepare(ctx context.Context, r Repo, deploy bool) (execution, string, error) {
	return m.prepareWith(ctx, m.DB, r, deploy)
}
func (m *Module) prepareWith(ctx context.Context, q querier, r Repo, deploy bool) (execution, string, error) {
	c, err := m.credentialWith(ctx, q, r)
	if err != nil {
		return execution{}, "", err
	}
	in := execution{Repo: r, Credential: c, Deploy: deploy}
	key := "git:" + r.ID
	// Repositories targeting a Compose project share that project's existing job lock.
	if r.EnvironmentID != "" {
		var secret string
		err = q.QueryRow(ctx, "SELECT id,name,endpoint,tags,tls_secret FROM environments WHERE id=$1", r.EnvironmentID).Scan(&in.Environment.ID, &in.Environment.Name, &in.Environment.Endpoint, &in.Environment.Tags, &secret)
		if err == nil && secret != "" {
			var raw string
			raw, err = m.Vault.Open(secret)
			if err == nil {
				in.TLS = &environments.TLSCredentials{}
				err = json.Unmarshal([]byte(raw), in.TLS)
			}
		}
		if err != nil {
			return in, "", errors.New("Deployment environment unavailable")
		}
		key = "compose:" + strings.TrimRight(in.Environment.Endpoint, "/") + ":" + r.Project
	}
	if deploy && (r.ComposePath == "" || r.EnvironmentID == "") {
		return in, "", errors.New("Configure a Compose file, environment and project before deploying")
	}
	return in, key, nil
}
func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	action := r.PathValue("action")
	if action != "sync" && action != "deploy" {
		platform.Error(w, 400, "Choose sync or deploy")
		return
	}
	repo, err := m.getRepo(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Repository not found")
		return
	}
	in, key, err := m.prepare(r.Context(), repo, action == "deploy")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "git."+action, key, repo.Name, in)
	jobs.Accepted(w, j, err)
}
func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in execution
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid Git execution")
	}
	current, err := m.getRepo(ctx, in.Repo.ID)
	if err != nil || current.Version != in.Repo.Version {
		return errors.New("Repository configuration changed or was deleted; submit a new execution")
	}
	if in.Deploy && in.Repo.RepositoryFiles && in.RefreshStackID == "" {
		return m.deployTree(ctx, in, out)
	}
	fetch := m.fetch
	if fetch == nil {
		fetch = fetchRepository
	}
	fmt.Fprintf(out, "Fetching %s (%s).\n", in.Repo.Name, in.Repo.Branch)
	sha, content, err := fetch(ctx, in.Repo, in.Credential)
	if err != nil {
		return err
	}
	if err = m.RecordSync(ctx, in.Repo.ID, in.Repo.Version, sha, content); err != nil {
		return err
	}
	fmt.Fprintf(out, "Resolved commit %s. Snapshot saved.\n", sha)
	if in.RefreshStackID != "" {
		if err = m.Stacks.RefreshDefinition(ctx, in.RefreshStackID, in.StackVersion, content, in.Actor); err != nil {
			return err
		}
		fmt.Fprintln(out, "Saved stack base definition refreshed. No workload was deployed.")
	}
	if in.Deploy {
		fmt.Fprintln(out, "Deploying the fetched Compose file.")
		if m.deploy != nil {
			return m.deploy(ctx, in.Repo.Project, content, in.Environment, in.TLS, out)
		}
		return m.Stacks.ExecuteDefinition(ctx, "deploy", in.Repo.Project, content, in.Environment, in.TLS, out)
	}
	return nil
}
