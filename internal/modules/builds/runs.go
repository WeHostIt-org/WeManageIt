package builds

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/imagebuild"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/platform"
)

// MaxSource bounds the archive Core prepares from a repository.
const MaxSource = 1 << 30

// execution is a queued build. Commit, when set, is the exact commit to
// build (from a webhook).
type execution struct {
	ID      string
	Version int
	Commit  string
}

// active lists a build's queued or running executions.
func (m *Module) active(ctx context.Context, id string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM jobs WHERE kind='build.run' AND resource LIKE 'build:' || $1 || ':%' AND state IN ('pending','running') ORDER BY sequence`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil {
			out = append(out, j)
		}
	}
	return out, rows.Err()
}

// prepare builds the execution of a build. Each run gets its own resource
// key so a newer run can be queued while an older one is being cancelled.
func (m *Module) prepare(ctx context.Context, id, commit string) (jobs.Prepared, int, error) {
	b, err := m.Get(ctx, id)
	if err != nil {
		return jobs.Prepared{}, 0, errors.New("Build not found")
	}
	p, err := jobs.Prepare("build.run", "build:"+b.ID+":"+platform.ID(), b.Name, execution{ID: b.ID, Version: b.Version, Commit: commit})
	return p, b.Version, err
}

// PrepareProcedure prepares a build for a Procedure step. It fails while the
// build is already running.
func (m *Module) PrepareProcedure(ctx context.Context, id string) (jobs.Prepared, error) {
	if running, err := m.active(ctx, id); err != nil || len(running) > 0 {
		return jobs.Prepared{}, errors.New("This build is already running")
	}
	p, _, err := m.prepare(ctx, id, "")
	return p, err
}

// PrepareWebhook prepares a build of a pushed commit. Pushes in quick
// succession cancel the build still queued or running, so only the newest
// commit finishes.
func (m *Module) PrepareWebhook(ctx context.Context, id, repositoryID, commit string, actor platform.User) (jobs.Prepared, int, error) {
	b, err := m.Get(ctx, id)
	if err != nil || b.Source != "git" || b.RepositoryID != repositoryID {
		return jobs.Prepared{}, 0, errors.New("Choose a build of this repository")
	}
	running, err := m.active(ctx, id)
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	for _, j := range running {
		if _, err := m.Jobs.Cancel(ctx, actor, j); err != nil {
			return jobs.Prepared{}, 0, fmt.Errorf("Could not cancel the previous build: %w", err)
		}
	}
	return m.prepare(ctx, id, commit)
}

// ValidWebhookTarget reports whether a build reads from a repository.
func (m *Module) ValidWebhookTarget(ctx context.Context, id, repositoryID string) bool {
	b, err := m.Get(ctx, id)
	return err == nil && b.Source == "git" && b.RepositoryID == repositoryID
}

// Targets lists builds for Procedures, with their environment's tags.
func (m *Module) Targets(ctx context.Context) ([]procedures.Target, error) {
	rows, err := m.DB.Query(ctx, `SELECT b.id::text,b.name || ' · ' || COALESCE(e.name,'Builder ' || bl.name),COALESCE(e.tags,'{}') FROM builds b
 LEFT JOIN environments e ON e.id=b.environment_id LEFT JOIN builders bl ON bl.id=b.builder_id ORDER BY b.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []procedures.Target{}
	for rows.Next() {
		t := procedures.Target{Kind: "build"}
		if err = rows.Scan(&t.ID, &t.Name, &t.Tags); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if running, err := m.active(r.Context(), id); err != nil || len(running) > 0 {
		platform.Error(w, 409, "This build is already running; cancel it or wait for it to finish")
		return
	}
	p, _, err := m.prepare(r.Context(), id, "")
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	jobs.Accepted(w, j, err)
}

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in execution
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid build execution")
	}
	b, err := m.Get(ctx, in.ID)
	if err != nil || b.Version != in.Version {
		return errors.New("The build changed or was deleted; start it again")
	}
	envID := b.EnvironmentID
	if b.BuilderID != "" {
		if m.Builders == nil {
			return errors.New("Builders are unavailable")
		}
		lease, err := m.Builders.Acquire(ctx, b.BuilderID, false, out)
		if err != nil {
			return err
		}
		defer lease.Release()
		envID = lease.EnvironmentID
	}
	env, tls, err := m.Environments.Get(ctx, envID)
	if err != nil || env.Kind != "docker" {
		return errors.New("The build's environment is unavailable")
	}
	var number int
	if err = m.DB.QueryRow(ctx, `UPDATE builds SET number=number+1 WHERE id=$1 RETURNING number`, b.ID).Scan(&number); err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "wmi-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)

	// The source: a repository commit, an empty context for an inline
	// Dockerfile, or nothing for a context on the server.
	archive, commit, branch := "", in.Commit, b.Branch
	switch b.Source {
	case "git":
		repo, err := m.Git.Repository(ctx, b.RepositoryID)
		if err != nil {
			return errors.New("The build's repository was deleted")
		}
		if b.Branch != "" {
			repo.Branch = b.Branch
		}
		if b.Commit != "" {
			repo.Commit = b.Commit
		}
		branch = repo.Branch
		source, err := m.Git.Resolve(ctx, repo)
		if err != nil {
			return err
		}
		ref := repo.Branch
		if commit != "" {
			ref = "commit " + commit[:12]
		} else if repo.Commit != "" {
			ref = "pinned commit " + repo.Commit[:12]
		}
		fmt.Fprintf(out, "Build #%d of %s: fetching %s (%s).\n", number, b.Name, repo.Name, ref)
		tree, err := git.OpenTree(ctx, source.Repo, source.Credential, commit)
		if err != nil {
			return err
		}
		defer tree.Close()
		commit = tree.Commit()
		archive = filepath.Join(home, "source.tar")
		f, err := os.Create(archive)
		if err != nil {
			return err
		}
		err = tree.Archive(f, MaxSource)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	case "inline":
		fmt.Fprintf(out, "Build #%d of %s from its Dockerfile.\n", number, b.Name)
		archive = filepath.Join(home, "source.tar")
		f, err := os.Create(archive)
		if err != nil {
			return err
		}
		err = tar.NewWriter(f).Close()
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	default:
		fmt.Fprintf(out, "Build #%d of %s in %s on the server.\n", number, b.Name, b.Context)
	}
	spec := b.spec(number, commit, branch, time.Now())
	// Podman serves the Docker API without BuildKit: build the classic way.
	if engine, err := containers.NewEngine(ctx, env, tls, m.Environments.AgentTransport); err == nil {
		if engine.Podman() {
			fmt.Fprintf(out, "%s is Podman %s: building with docker build without BuildKit, because Podman's Docker-compatible API has no BuildKit.\n", env.Name, engine.Version)
			spec.Legacy = true
			if err = imagebuild.Validate(spec); err != nil {
				engine.Close()
				return err
			}
		}
		engine.Close()
	}
	encoded, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	var dockerConfig []byte
	if m.RegistryConfig != nil {
		if dockerConfig, err = m.RegistryConfig(ctx, env.ID); err != nil {
			return fmt.Errorf("Could not read registry credentials: %w", err)
		}
	}
	if strings.HasPrefix(env.Endpoint, "agent://") {
		if m.Agent == nil {
			return errors.New("Server agents are unavailable")
		}
		fmt.Fprintf(out, "Building on %s.\n", env.Name)
		err = m.Agent(ctx, strings.TrimPrefix(env.Endpoint, "agent://"), encoded, dockerConfig, archive, out)
	} else {
		err = m.local(ctx, spec, env.Endpoint, tls, archive, dockerConfig, home, out)
	}
	if err != nil {
		return err
	}
	images, _ := json.Marshal(spec.Images)
	if _, err = m.DB.Exec(ctx, `UPDATE builds SET last_commit=$2,last_built_at=now(),last_images=$3 WHERE id=$1`, b.ID, commit, images); err != nil {
		return err
	}
	if m.Gate != nil {
		return m.Gate(ctx, env, b.Name, spec.Images, out)
	}
	return nil
}

// local runs the docker CLI on Core against an engine it reaches directly.
func (m *Module) local(ctx context.Context, spec imagebuild.Spec, endpoint string, tls *environments.TLSCredentials, archive string, dockerConfig []byte, home string, out io.Writer) error {
	if spec.HostContext && !strings.HasPrefix(endpoint, "unix://") {
		return errors.New("Contexts on a server need a server running the agent, or Core's local Docker socket")
	}
	if len(dockerConfig) > 0 {
		if err := os.WriteFile(filepath.Join(home, "config.json"), dockerConfig, 0600); err != nil {
			return err
		}
	}
	env := append(imagebuild.BaseEnv(home), "DOCKER_HOST="+endpoint)
	if strings.HasPrefix(endpoint, "https://") {
		env[len(env)-1] = "DOCKER_HOST=tcp://" + strings.TrimPrefix(endpoint, "https://")
		if tls == nil {
			return errors.New("The environment's TLS credentials are missing")
		}
		certs := filepath.Join(home, "certs")
		if err := os.Mkdir(certs, 0700); err != nil {
			return err
		}
		for name, value := range map[string]string{"ca.pem": tls.CA, "cert.pem": tls.Certificate, "key.pem": tls.Key} {
			if err := os.WriteFile(filepath.Join(certs, name), []byte(value), 0600); err != nil {
				return err
			}
		}
		env = append(env, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+certs)
	}
	source := ""
	if archive != "" {
		source = filepath.Join(home, "source")
		if err := os.Mkdir(source, 0700); err != nil {
			return err
		}
		f, err := os.Open(archive)
		if err != nil {
			return err
		}
		err = imagebuild.Extract(source, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	return imagebuild.Run(ctx, spec, source, env, m.Command, out)
}
