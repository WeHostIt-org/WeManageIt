// Package builds builds Docker images from Git repositories, Dockerfiles
// written in WeManageIt, or contexts already on a server, and optionally
// pushes them to registries. Builds run on a Docker environment: Core runs
// the docker CLI for engines it reaches directly, and the agent runs it on
// its own server.
package builds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/imagebuild"
	"wemanageit/internal/modules/builders"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Git          *git.Module
	Environments *environments.Module
	// RegistryConfig returns a Docker config.json with the registry
	// credentials scoped to an environment.
	RegistryConfig func(ctx context.Context, environmentID string) ([]byte, error)
	// Agent runs a build on an agent-managed server (agents.Module.Build).
	Agent func(ctx context.Context, id string, spec, dockerConfig []byte, archive string, out io.Writer) error
	// Command starts docker for builds Core runs (exec.CommandContext when
	// nil); tests replace it.
	Command imagebuild.Command
	// Builders runs builds that name a Builder instead of an environment.
	Builders *builders.Module
	// Gate, when set, checks the images a build produced against the
	// vulnerability policy; a blocked build fails.
	Gate func(ctx context.Context, env environments.Environment, build string, images []string, out io.Writer) error
}

// Build is a saved image build.
type Build struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	// BuilderID, instead of EnvironmentID, runs each build on a server the
	// Builder chooses; such builds push their images.
	BuilderID   string `json:"builderId"`
	BuilderName string `json:"builderName"`
	// Source is git (a saved repository), inline (a Dockerfile written here)
	// or host (a context already on the build server).
	Source       string `json:"source"`
	RepositoryID string `json:"repositoryId"`
	Repository   string `json:"repository"`
	// Branch and Commit override the repository's branch or pin.
	Branch            string            `json:"branch"`
	Commit            string            `json:"commit"`
	Context           string            `json:"context"`
	Dockerfile        string            `json:"dockerfile"`
	DockerfileContent string            `json:"dockerfileContent"`
	Builder           string            `json:"builder"`
	Args              map[string]string `json:"args"`
	// Secrets are write-only: listed by name, and an empty value keeps the
	// saved one on update.
	Secrets     map[string]string `json:"secrets,omitempty"`
	SecretNames []string          `json:"secretNames"`
	Labels      map[string]string `json:"labels"`
	Flags       []string          `json:"flags"`
	PreBuild    string            `json:"preBuild"`
	// Image is the repository to tag, such as registry.example.org/team/app.
	Image string `json:"image"`
	// Tags may use {number}, {commit}, {branch} and {date}.
	Tags        []string   `json:"tags"`
	Push        bool       `json:"push"`
	Number      int        `json:"number"`
	Version     int        `json:"version"`
	LastCommit  string     `json:"lastCommit"`
	LastBuiltAt *time.Time `json:"lastBuiltAt"`
	LastImages  []string   `json:"lastImages"`
}

const schema = `CREATE TABLE builds(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 source text NOT NULL CHECK(source IN ('git','inline','host')),repository_id uuid REFERENCES git_repositories(id) ON DELETE RESTRICT,
 branch text NOT NULL DEFAULT '',commit_pin text NOT NULL DEFAULT '',context text NOT NULL DEFAULT '.',dockerfile text NOT NULL DEFAULT 'Dockerfile',
 dockerfile_content text NOT NULL DEFAULT '',builder text NOT NULL DEFAULT 'buildx',args jsonb NOT NULL DEFAULT '{}',secrets text NOT NULL DEFAULT '',
 labels jsonb NOT NULL DEFAULT '{}',flags jsonb NOT NULL DEFAULT '[]',pre_build text NOT NULL DEFAULT '',image text NOT NULL,
 tags jsonb NOT NULL DEFAULT '["latest"]',push boolean NOT NULL DEFAULT false,number integer NOT NULL DEFAULT 0,version integer NOT NULL DEFAULT 1,
 owner_id uuid NOT NULL REFERENCES users(id),last_commit text NOT NULL DEFAULT '',last_built_at timestamptz,last_images jsonb NOT NULL DEFAULT '[]');`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, g *git.Module, env *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.builds.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='builds' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('builds',1);`); err != nil {
			return nil, err
		}
	}
	// Version 2: builds may run on a Builder instead of one environment.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='builds' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE builds ALTER COLUMN environment_id DROP NOT NULL;
ALTER TABLE builds ADD COLUMN builder_id uuid REFERENCES builders(id) ON DELETE RESTRICT;
ALTER TABLE builds ADD CONSTRAINT builds_target CHECK ((environment_id IS NULL) <> (builder_id IS NULL));
INSERT INTO module_migrations VALUES('builds',2);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, Git: g, Environments: env}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("build.run", m.execute)
	mux.HandleFunc("GET /api/builds", m.list)
	mux.HandleFunc("POST /api/builds", m.save)
	mux.HandleFunc("PUT /api/builds/{id}", m.save)
	mux.HandleFunc("DELETE /api/builds/{id}", m.remove)
	mux.HandleFunc("POST /api/builds/{id}/run", m.run)
}

const columns = `b.id,b.name,COALESCE(b.environment_id::text,''),COALESCE(e.name,''),COALESCE(b.builder_id::text,''),COALESCE(bl.name,''),b.source,COALESCE(b.repository_id::text,''),COALESCE(r.name,''),b.branch,b.commit_pin,b.context,b.dockerfile,
 b.dockerfile_content,b.builder,b.args,b.secrets,b.labels,b.flags,b.pre_build,b.image,b.tags,b.push,b.number,b.version,b.last_commit,b.last_built_at,b.last_images
 FROM builds b LEFT JOIN environments e ON e.id=b.environment_id LEFT JOIN builders bl ON bl.id=b.builder_id LEFT JOIN git_repositories r ON r.id=b.repository_id`

// get loads a build with its secret values.
func (m *Module) get(ctx context.Context, row pgx.Row) (Build, error) {
	var b Build
	var sealed string
	err := row.Scan(&b.ID, &b.Name, &b.EnvironmentID, &b.Environment, &b.BuilderID, &b.BuilderName, &b.Source, &b.RepositoryID, &b.Repository, &b.Branch, &b.Commit, &b.Context, &b.Dockerfile,
		&b.DockerfileContent, &b.Builder, &b.Args, &sealed, &b.Labels, &b.Flags, &b.PreBuild, &b.Image, &b.Tags, &b.Push, &b.Number, &b.Version, &b.LastCommit, &b.LastBuiltAt, &b.LastImages)
	if err != nil {
		return b, err
	}
	b.Secrets = map[string]string{}
	if sealed != "" {
		raw, err := m.Vault.Open(sealed)
		if err != nil || json.Unmarshal([]byte(raw), &b.Secrets) != nil {
			return b, errors.New("Could not decrypt build secrets")
		}
	}
	b.SecretNames = slices.Sorted(maps.Keys(b.Secrets))
	return b, nil
}

// Get loads a build by ID, with secret values, for execution.
func (m *Module) Get(ctx context.Context, id string) (Build, error) {
	return m.get(ctx, m.DB.QueryRow(ctx, `SELECT `+columns+` WHERE b.id::text=$1`, id))
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` ORDER BY b.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load builds")
		return
	}
	defer rows.Close()
	// A permission on a build does not reveal the server it builds on.
	servers := platform.Reaching(r, "read")
	out := []Build{}
	for rows.Next() {
		b, err := m.get(r.Context(), rows)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		b.Secrets = nil
		if b.EnvironmentID != "" && !servers("server", b.EnvironmentID) {
			b.EnvironmentID, b.Environment = "", ""
		}
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	shaPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	branchName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	tagTemplate = regexp.MustCompile(`^[A-Za-z0-9_{}][A-Za-z0-9_.{}-]{0,127}$`)
)

// render fills a tag template.
func render(tag string, number int, commit, branch string, at time.Time) string {
	short := commit
	if len(short) > 12 {
		short = short[:12]
	}
	if short == "" {
		short = "nocommit"
	}
	b := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, branch)
	if b == "" {
		b = "main"
	}
	return strings.NewReplacer("{number}", fmt.Sprint(number), "{commit}", short, "{branch}", b, "{date}", at.UTC().Format("20060102")).Replace(tag)
}

// spec turns a build into a runner spec for one run.
func (b Build) spec(number int, commit, branch string, at time.Time) imagebuild.Spec {
	images := []string{}
	for _, t := range b.Tags {
		ref := b.Image + ":" + render(t, number, commit, branch, at)
		if !slices.Contains(images, ref) {
			images = append(images, ref)
		}
	}
	s := imagebuild.Spec{Builder: b.Builder, Context: b.Context, HostContext: b.Source == "host", Dockerfile: b.Dockerfile,
		Args: b.Args, Secrets: b.Secrets, Labels: map[string]string{}, Flags: b.Flags, PreBuild: b.PreBuild, Images: images, Push: b.Push}
	if b.Source == "inline" {
		s.DockerfileContent, s.Context, s.Dockerfile = b.DockerfileContent, ".", ""
	}
	for k, v := range b.Labels {
		s.Labels[k] = v
	}
	if commit != "" {
		s.Labels["org.opencontainers.image.revision"] = commit
	}
	s.Labels["org.opencontainers.image.created"] = at.UTC().Format(time.RFC3339)
	return s
}

func (m *Module) validate(ctx context.Context, b *Build) error {
	b.Name = strings.TrimSpace(b.Name)
	if !namePattern.MatchString(b.Name) {
		return errors.New("Use a lowercase name of letters, digits, ., - and _ (up to 63)")
	}
	switch b.Source {
	case "git":
		if b.RepositoryID == "" {
			return errors.New("Choose a Git repository")
		}
		if _, err := m.Git.Repository(ctx, b.RepositoryID); err != nil {
			return errors.New("Choose a Git repository")
		}
		if b.Branch != "" && !branchName.MatchString(b.Branch) {
			return errors.New("Enter a valid branch name")
		}
		b.Commit = strings.ToLower(strings.TrimSpace(b.Commit))
		if b.Commit != "" && !shaPattern.MatchString(b.Commit) {
			return errors.New("Pin a full 40-character commit SHA")
		}
		b.DockerfileContent = ""
	case "inline":
		if strings.TrimSpace(b.DockerfileContent) == "" {
			return errors.New("Write the Dockerfile")
		}
		b.RepositoryID, b.Branch, b.Commit, b.Context, b.Dockerfile = "", "", "", ".", "Dockerfile"
	case "host":
		b.RepositoryID, b.Branch, b.Commit, b.DockerfileContent = "", "", "", ""
	default:
		return errors.New("source must be git, inline or host")
	}
	if b.Context == "" {
		b.Context = "."
	}
	if b.Dockerfile == "" {
		b.Dockerfile = "Dockerfile"
	}
	if b.Builder == "" {
		b.Builder = "buildx"
	}
	if len(b.Tags) == 0 {
		b.Tags = []string{"latest"}
	}
	for _, t := range b.Tags {
		if !tagTemplate.MatchString(t) {
			return fmt.Errorf("Tag %q may use letters, digits, ., _, - and {number}, {commit}, {branch} or {date}", t)
		}
	}
	for _, maps := range []*map[string]string{&b.Args, &b.Labels, &b.Secrets} {
		if *maps == nil {
			*maps = map[string]string{}
		}
	}
	if b.Flags == nil {
		b.Flags = []string{}
	}
	// Check every setting with sample values, as a run would.
	return imagebuild.Validate(b.spec(1, strings.Repeat("0", 40), "main", time.Now()))
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Build
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if id != "" {
		old, err := m.Get(r.Context(), id)
		if err != nil {
			platform.Error(w, 404, "Build not found")
			return
		}
		// Empty secret values keep the saved ones.
		for k, v := range in.Secrets {
			if v == "" {
				in.Secrets[k] = old.Secrets[k]
			}
		}
	}
	for k, v := range in.Secrets {
		if v == "" {
			platform.Error(w, 400, "Secret "+k+" needs a value")
			return
		}
	}
	if err := m.validate(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var endpoint, kind string
	if in.BuilderID != "" {
		switch {
		case in.EnvironmentID != "":
			platform.Error(w, 400, "Build on an environment or a Builder, not both")
			return
		case m.Builders == nil || m.Builders.Exists(r.Context(), in.BuilderID, false) != nil:
			platform.Error(w, 400, "Choose a Builder")
			return
		case in.Source == "host":
			platform.Error(w, 400, "Builders choose the server for each build, so use a Git repository or a Dockerfile written here")
			return
		case !in.Push:
			platform.Error(w, 400, "Builds on a Builder push their images, because the server that built them may be gone; turn on Push")
			return
		}
	} else if m.DB.QueryRow(r.Context(), `SELECT endpoint,kind FROM environments WHERE id::text=$1`, in.EnvironmentID).Scan(&endpoint, &kind) != nil || kind != "docker" {
		platform.Error(w, 400, "Choose a Docker environment or server to build on")
		return
	}
	if in.Source == "host" && strings.HasPrefix(endpoint, "https://") {
		platform.Error(w, 400, "Contexts on a server need a server running the agent, or Core's local Docker socket")
		return
	}
	secrets := ""
	if len(in.Secrets) > 0 {
		raw, _ := json.Marshal(in.Secrets)
		secrets = m.Vault.Seal(string(raw))
	}
	repo, env, builder := any(nil), any(nil), any(nil)
	if in.RepositoryID != "" {
		repo = in.RepositoryID
	}
	if in.EnvironmentID != "" {
		env = in.EnvironmentID
	}
	if in.BuilderID != "" {
		builder = in.BuilderID
	}
	args, _ := json.Marshal(in.Args)
	labels, _ := json.Marshal(in.Labels)
	flags, _ := json.Marshal(in.Flags)
	tags, _ := json.Marshal(in.Tags)
	u := platform.CurrentUser(r)
	var version int
	var err error
	if id == "" {
		id, version = platform.ID(), 1
		_, err = m.DB.Exec(r.Context(), `INSERT INTO builds(id,name,environment_id,source,repository_id,branch,commit_pin,context,dockerfile,dockerfile_content,builder,args,secrets,labels,flags,pre_build,image,tags,push,owner_id,builder_id)
 VALUES($1,$2,$3::uuid,$4,$5::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21::uuid)`,
			id, in.Name, env, in.Source, repo, in.Branch, in.Commit, in.Context, in.Dockerfile, in.DockerfileContent, in.Builder, args, secrets, labels, flags, in.PreBuild, in.Image, tags, in.Push, u.ID, builder)
	} else {
		err = m.DB.QueryRow(r.Context(), `UPDATE builds SET name=$3,environment_id=$4::uuid,source=$5,repository_id=$6::uuid,branch=$7,commit_pin=$8,context=$9,dockerfile=$10,dockerfile_content=$11,
 builder=$12,args=$13,secrets=$14,labels=$15,flags=$16,pre_build=$17,image=$18,tags=$19,push=$20,owner_id=$21,builder_id=$22::uuid,version=version+1 WHERE id::text=$1 AND version=$2 RETURNING version`,
			id, in.Version, in.Name, env, in.Source, repo, in.Branch, in.Commit, in.Context, in.Dockerfile, in.DockerfileContent, in.Builder, args, secrets, labels, flags, in.PreBuild, in.Image, tags, in.Push, u.ID, builder).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This build changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "builds_name_key") {
			platform.Error(w, 409, "Another build already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the build")
		return
	}
	platform.Audit(m.DB, r, "build.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM builds WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Build not found")
		return
	}
	platform.Audit(m.DB, r, "build.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Image returns the image a container deployment uses for a build: the first
// tag its last successful run produced. A build that does not push only
// leaves its image on its own environment.
func (m *Module) Image(ctx context.Context, id, environmentID string) (string, error) {
	b, err := m.Get(ctx, id)
	if err != nil {
		return "", errors.New("Build not found")
	}
	if len(b.LastImages) == 0 {
		return "", fmt.Errorf("Build %s has not produced an image yet; run it first", b.Name)
	}
	if !b.Push && b.EnvironmentID != environmentID {
		return "", fmt.Errorf("Build %s keeps its image on %s; deploy there, or turn on Push", b.Name, b.Environment)
	}
	return b.LastImages[0], nil
}
