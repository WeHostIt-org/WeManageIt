// Package updatebot proposes image updates: it reads where a Git
// repository, a saved Compose Stack or a Server's containers pin image
// versions, asks the registries what is newer, and opens one change for
// review per group of images: a merge request in the Git provider, or a
// proposal inside WeManageIt. Nothing changes by itself unless a source was
// set to apply updates, and every applied update is watched and can be
// rolled back.
//
// Files of repositories and answers of registries are untrusted: only
// strict image references (internal/imageref) reach a file, a commit
// message or a request, and credentials stay in the registries and git
// modules.
package updatebot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/google/uuid"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/updates"
	"wemanageit/internal/platform"
)

// Source kinds.
const (
	Repository = "repository"
	Stack      = "stack"
	Server     = "server"
)

// Module is the update bot. Hooks an edition has no module for stay nil.
type Module struct {
	DB   *pgxpool.Pool
	Jobs *jobs.Module

	// Kinds are the source kinds this edition offers.
	Kinds []string

	// Tags, Digest, Configured and Annotations ask registries, with the
	// credentials saved under Registries for the environment (or for every
	// environment when it is empty).
	Tags        func(ctx context.Context, environmentID, image string) ([]string, error)
	Digest      func(ctx context.Context, environmentID, image string) (string, error)
	Configured  func(ctx context.Context, environmentID, image string) (bool, error)
	Annotations func(ctx context.Context, environmentID, image string) (map[string]string, error)

	// Git reads repositories and proposes changes to them.
	Git *git.Module

	// Stack reads a saved Stack; SaveStack changes its Compose file;
	// RedeployStack deploys it from the images on its Server.
	Stack         func(ctx context.Context, id string) (StackFile, error)
	SaveStack     func(ctx context.Context, id string, version int, definition string, actor platform.User) error
	RedeployStack func(ctx context.Context, id string, services []string) (jobs.Prepared, error)

	// Containers lists a Server's containers as its engine does.
	// ReplaceImage recreates one with another image, keeping the original
	// stopped; RemoveContainer removes that.
	Containers      func(ctx context.Context, environmentID string) ([]map[string]any, error)
	ReplaceImage    ReplaceImage
	RemoveContainer func(ctx context.Context, environmentID, name string) error
	// ContainerResource is the resource work on a container waits for.
	ContainerResource func(ctx context.Context, environmentID, name string) (string, error)
	TagImage          func(ctx context.Context, environmentID, imageID, reference string) error
	// Pull puts an image on a Server.
	Pull func(ctx context.Context, environmentID, image string, out io.Writer) error

	// Updates watches health and keeps data decisions; Decisions says the
	// edition has the page that answers them.
	Updates   *updates.Module
	Decisions bool

	// BackupGate judges an update against the backup gate.
	BackupGate func(ctx context.Context, environmentID, kind, target string) (passed, blocked bool, message string, err error)
	// Policy checks an image against the environment's governance rules.
	Policy func(ctx context.Context, environmentID, name, image string) error
	// Decide asks the change calendar whether a request may be merged now,
	// and records the answer as for any change: a freeze refuses it, and an
	// override or an approved change request lets it through. (Updates of
	// Stacks and containers are executions, which ask it themselves.)
	Decide func(ctx context.Context, c Change) error
	// Blocked says why a freeze that began since then blocks a change that
	// was let through, or returns an empty string.
	Blocked func(ctx context.Context, c Change) (string, error)
	// Vulnerabilities counts an image's open findings, and says whether it
	// was scanned.
	Vulnerabilities func(ctx context.Context, name, digest string) (Counts, bool)
	// Affected lists the Stacks deployed from a file of a repository.
	Affected func(ctx context.Context, repositoryID, branch string, paths []string) ([]Affected, error)
	// Rules says what the deploy policies find in a Stack as the update
	// would leave it. read gives its files after the update, by path.
	Rules func(ctx context.Context, a Affected, read func(path string) (string, bool)) []RuleResult
	// Owner is the group that owns a Stack or container, or empty.
	Owner func(ctx context.Context, a Affected) (id, name string)
	// Readiness is the level reached by the services a Stack or container
	// belongs to, or empty when it belongs to none.
	Readiness func(ctx context.Context, a Affected) []Readiness
	// Monitors lists the monitors that watch these Stacks and Servers.
	Monitors func(ctx context.Context, targets []Affected) ([]Link, error)
	// Notify tells people about a proposal.
	Notify func(ctx context.Context, n Notice)

	// Audit records what the bot does by itself.
	Audit func(ctx context.Context, e platform.AuditEntry) error
	// Owned says why a target is not the platform's own to update, or
	// returns an empty string; Foreign tells a tenant's container on a
	// Server that tenants share.
	Owned   func(ctx context.Context, kind, id string) (string, error)
	Foreign func(labels map[string]string, name string) bool

	notes *noteReader

	// Patience lengthens a round's time limits, and Now is replaced, in tests.
	Patience time.Duration
	Now      func() time.Time
}

// ReplaceImage is containers.Module.ReplaceImage.
type ReplaceImage = func(ctx context.Context, environmentID, name, image string, pull bool, out io.Writer) (backup, previous string, err error)

// StackFile is a saved Stack. Refusal says why the bot leaves it alone.
type StackFile struct {
	ID            string
	Name          string
	EnvironmentID string
	Definition    string
	Version       int
	Refusal       string
}

// Counts are an image's open findings by severity.
type Counts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
}

// Affected is a Stack or container an update restarts.
type Affected struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	// Alerts are its open alerts when the proposal was written.
	Alerts int `json:"alerts"`
	// OwnerID and Owner are the group that owns it.
	OwnerID string `json:"ownerId,omitempty"`
	Owner   string `json:"owner,omitempty"`
	// Rules are the deploy policies it would not meet, strictest first.
	Rules     []RuleResult `json:"rules,omitempty"`
	Readiness []Readiness  `json:"readiness,omitempty"`
}

// RuleResult is what a deploy policy says of a Stack. Mode is block,
// approve or warn.
type RuleResult struct {
	Mode    string `json:"mode"`
	Message string `json:"message"`
}

// Readiness is a service's level: Level is empty when it has not reached
// the lowest.
type Readiness struct {
	Service string `json:"service"`
	Level   string `json:"level"`
	Score   int    `json:"score"`
}

// Link names a page of WeManageIt.
type Link struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Change is what a proposal does, for the change calendar.
type Change struct {
	Resource, Label string
	Servers, Stacks []string
	Actor           platform.User
}

// Notice is something people may want to hear about.
type Notice struct {
	// Event is opened, applied, failed, blocked or tampered.
	Event      string
	ProposalID string
	Source     string
	Title      string
	Message    string
	URL        string
}

// Settings are the bot's own.
type Settings struct {
	Enabled bool `json:"enabled"`
	// PublicHosts are registries asked without an account when none is
	// saved for them under Registries. Images elsewhere are skipped.
	PublicHosts []string `json:"publicHosts"`
	Notify      bool     `json:"notify"`
	// RefreshMinutes is how often an open request is read at its provider.
	// One that cannot be read is asked less and less often.
	RefreshMinutes int `json:"refreshMinutes"`
	// ReleaseNotes reads a new version's release notes from GitHub,
	// GitLab.com or Codeberg, when its image says its code is there.
	ReleaseNotes bool `json:"releaseNotes"`
	Version      int  `json:"version"`
}

// Window is when something may happen: on Days (0 is Sunday; none means
// every day) from Start to End in Timezone. Equal times mean all day; an
// End before Start runs past midnight.
type Window struct {
	Days     []int  `json:"days"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

// Policy is how one source is kept up to date.
type Policy struct {
	// Reach is the biggest change proposed: none, patch, minor or major.
	Reach string `json:"reach"`
	// Pin is keep (a digest stays only where one is written) or digest
	// (every proposal pins the digest too).
	Pin string `json:"pin"`
	// Grouping is image (one proposal per image), file (per file) or
	// source (everything together, such as a weekly batch).
	Grouping      string `json:"grouping"`
	SeparateMajor bool   `json:"separateMajor"`

	ProposeWindow Window `json:"proposeWindow"`
	MaxOpen       int    `json:"maxOpen"`
	MaxPerDay     int    `json:"maxPerDay"`

	// Git only.
	BranchPrefix string   `json:"branchPrefix"`
	Title        string   `json:"title"`
	Message      string   `json:"message"`
	Labels       []string `json:"labels"`
	Reviewers    []string `json:"reviewers"`
	// OwnerReviewers are asked besides Reviewers when their group owns
	// something the update restarts.
	OwnerReviewers []OwnerReviewers `json:"ownerReviewers"`
	AutoRebase     bool             `json:"autoRebase"`

	// Auto applies proposals by itself, no bigger than AutoReach, inside
	// ApplyWindow. Off unless someone turned it on.
	Auto        bool   `json:"auto"`
	AutoReach   string `json:"autoReach"`
	ApplyWindow Window `json:"applyWindow"`
	// AutoWithoutChecks merges requests that have no checks at all.
	AutoWithoutChecks bool `json:"autoWithoutChecks"`
	// RequireBackup applies only when the backup gate passes.
	RequireBackup bool `json:"requireBackup"`
	// WatchMinutes is how long Stacks are watched after a merge.
	WatchMinutes int `json:"watchMinutes"`
	// RevertOnFailure proposes the way back when they turn unhealthy after
	// a merge. (Updates applied by WeManageIt always roll back.)
	RevertOnFailure bool `json:"revertOnFailure"`
}

// OwnerReviewers are a group's user names at the Git provider.
type OwnerReviewers struct {
	GroupID   string   `json:"groupId"`
	Reviewers []string `json:"reviewers"`
}

// DefaultPolicy proposes minor updates one image at a time and applies
// nothing.
func DefaultPolicy() Policy {
	all := Window{Days: []int{}, Start: "00:00", End: "00:00", Timezone: "UTC"}
	return Policy{Reach: imageref.Minor, Pin: "keep", Grouping: "image", SeparateMajor: true, ProposeWindow: all, MaxOpen: 5, MaxPerDay: 5,
		BranchPrefix: "wmi/updates/", Title: "Update {summary}", Message: "{title}", Labels: []string{}, Reviewers: []string{}, OwnerReviewers: []OwnerReviewers{}, AutoRebase: true,
		AutoReach: imageref.Patch, ApplyWindow: all, WatchMinutes: 15, RevertOnFailure: true}
}

// Source is where the bot looks.
type Source struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// TargetID is the repository, Stack or Server.
	TargetID   string `json:"targetId"`
	TargetName string `json:"targetName"`
	// EnvironmentID picks registry credentials saved for one Server; it is
	// the Server itself for Stacks and Servers.
	EnvironmentID string `json:"environmentId"`
	// Branch is the repository's own when empty.
	Branch string `json:"branch"`
	// Include and Exclude are globs of paths (repositories) or names
	// (Servers); nothing included means everything.
	Include         []string `json:"include"`
	Exclude         []string `json:"exclude"`
	Enabled         bool     `json:"enabled"`
	IntervalMinutes int      `json:"intervalMinutes"`
	Policy          Policy   `json:"policy"`
	Version         int      `json:"version"`

	Owner    string     `json:"owner"`
	NextScan time.Time  `json:"nextScan"`
	LastScan *time.Time `json:"lastScan"`
	// Error is why the last scan failed, empty when it did not.
	Error string `json:"error"`
	// Waiting counts proposals held back by the window or the limits.
	Waiting int `json:"waiting"`

	ownerID string
	// base is the branch a repository's proposals merge into, and host its
	// provider's.
	base, host string
}

// Rule changes how matching images are updated. The first enabled rule
// that matches wins; what it leaves empty comes from the source.
type Rule struct {
	ID string `json:"id"`
	// SourceID limits it to one source.
	SourceID string `json:"sourceId"`
	Image    string `json:"image"`
	Reach    string `json:"reach"`
	Pin      string `json:"pin"`
	// Allow is a regular expression (RE2) a new tag must match in full.
	Allow   string `json:"allow"`
	Group   string `json:"group"`
	Enabled bool   `json:"enabled"`
}

// Ignore leaves an image, or one version of it, out until it expires.
type Ignore struct {
	ID        string     `json:"id"`
	Image     string     `json:"image"`
	Tag       string     `json:"tag"`
	Reason    string     `json:"reason"`
	ExpiresAt *time.Time `json:"expiresAt"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	Expired   bool       `json:"expired"`
}

// Image states.
const (
	Current  = "current"
	Outdated = "outdated"
	Ignored  = "ignored"
	Held     = "held"
	Skipped  = "skipped"
	Failed   = "error"
)

// Image is one pin a scan found.
type Image struct {
	SourceID   string `json:"sourceId"`
	Source     string `json:"source"`
	Path       string `json:"path"`
	Where      string `json:"where"`
	Kind       string `json:"kind"`
	Line       int    `json:"line"`
	Reference  string `json:"reference"`
	State      string `json:"state"`
	Change     string `json:"change"`
	Target     string `json:"target"`
	Message    string `json:"message"`
	Scanned    bool   `json:"scanned"`
	Counts     Counts `json:"vulnerabilities"`
	ProposalID string `json:"proposalId"`
	// Since is when the newer version was first seen.
	Since     *time.Time `json:"since"`
	CheckedAt time.Time  `json:"checkedAt"`

	group string
	// digest is the content the target had when it was looked up.
	digest string
}

// Update is one pin a proposal changes.
type Update struct {
	Path   string `json:"path"`
	Where  string `json:"where"`
	Kind   string `json:"kind"`
	From   string `json:"from"`
	To     string `json:"to"`
	Change string `json:"change"`
	Line   int    `json:"line"`
	// Digest is the content To had at the registry when it was proposed:
	// what was reviewed, and what is applied, whether To names it or not.
	Digest string `json:"digest"`
}

// Finding is what is known of an image before and after.
type Finding struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Digest is the content To had when it was looked up.
	Digest string `json:"digest"`
	// Before and After are nil when the image was not scanned.
	Before *Counts `json:"before"`
	After  *Counts `json:"after"`
	// Source is the image's source address, when its publisher gives one.
	Source string `json:"source"`
	// Policy is why a governance policy refuses the new image, or empty.
	Policy string `json:"policy"`
	// Notes are the new version's release notes, when they were found.
	Notes *Notes `json:"notes,omitempty"`
}

// Evidence is what a reviewer needs to decide.
type Evidence struct {
	Findings []Finding  `json:"findings"`
	Affected []Affected `json:"affected"`
	Monitors []Link     `json:"monitors"`
	// DowntimeSeconds is how long the last updates of this source took, or
	// 0 when none was applied yet.
	DowntimeSeconds int `json:"downtimeSeconds"`
	// Rollback says how to go back.
	Rollback string `json:"rollback"`
}

// Proposal states.
const (
	Open       = "open"
	Applying   = "applying"
	Watching   = "watching"
	Applied    = "applied"
	Broken     = "failed"
	RolledBack = "rolled-back"
	Closed     = "closed"
	Superseded = "superseded"
)

// Proposal is a change waiting for, or after, a decision.
type Proposal struct {
	ID       string   `json:"id"`
	SourceID string   `json:"sourceId"`
	Source   string   `json:"source"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	State    string   `json:"state"`
	Change   string   `json:"change"`
	Updates  []Update `json:"updates"`
	Evidence Evidence `json:"evidence"`
	// Revert marks a proposal that undoes another.
	Revert bool `json:"revert"`

	Branch   string `json:"branch"`
	Commit   string `json:"commit"`
	Number   int    `json:"number"`
	URL      string `json:"url"`
	Checks   string `json:"checks"`
	Edited   bool   `json:"edited"`
	Conflict bool   `json:"conflict"`
	// Tampered says how the request is not the one the bot opened any more
	// (another branch or project), or is empty. It is never merged here.
	Tampered string `json:"tampered"`

	// Message is the latest news: why it waits, what went wrong.
	Message   string     `json:"message"`
	JobID     string     `json:"jobId"`
	Actor     string     `json:"actor"`
	Automatic bool       `json:"automatic"`
	Since     *time.Time `json:"since"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	AppliedAt *time.Time `json:"appliedAt"`

	key, signature, base string
	files                map[string]string
	watchUntil           *time.Time
	baseline             []string
	previous             []updates.ContainerState
	// request is what the bot opened.
	request git.Request
	// failures counts reads of the request that failed in a row; autoAt is
	// when applying it automatically is tried again.
	failures int
	autoAt   *time.Time
}

// Event is one line of the bot's activity.
type Event struct {
	At         time.Time `json:"at"`
	SourceID   string    `json:"sourceId"`
	Source     string    `json:"source"`
	ProposalID string    `json:"proposalId"`
	Outcome    string    `json:"outcome"`
	Message    string    `json:"message"`
}

const schema = `CREATE TABLE updatebot_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),enabled boolean NOT NULL DEFAULT true,
 public_hosts text[] NOT NULL DEFAULT '{docker.io,ghcr.io,quay.io,registry.gitlab.com,gcr.io,registry.k8s.io,public.ecr.aws,mcr.microsoft.com}',
 notify boolean NOT NULL DEFAULT true,refresh_minutes integer NOT NULL DEFAULT 5,version integer NOT NULL DEFAULT 1);
INSERT INTO updatebot_settings DEFAULT VALUES;
CREATE TABLE updatebot_sources(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL CHECK(kind IN ('repository','stack','server')),
 repository_id uuid REFERENCES git_repositories(id) ON DELETE CASCADE,stack_id uuid REFERENCES stacks(id) ON DELETE CASCADE,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,branch text NOT NULL DEFAULT '',include text[] NOT NULL DEFAULT '{}',exclude text[] NOT NULL DEFAULT '{}',
 enabled boolean NOT NULL DEFAULT true,interval_minutes integer NOT NULL DEFAULT 1440,policy jsonb NOT NULL,owner_id uuid NOT NULL REFERENCES users(id),
 next_scan timestamptz NOT NULL DEFAULT now(),last_scan timestamptz,error text NOT NULL DEFAULT '',waiting integer NOT NULL DEFAULT 0,version integer NOT NULL DEFAULT 1,
 CHECK((kind='repository')=(repository_id IS NOT NULL)),CHECK((kind='stack')=(stack_id IS NOT NULL)),CHECK(kind<>'server' OR environment_id IS NOT NULL));
CREATE UNIQUE INDEX updatebot_sources_stack ON updatebot_sources(stack_id) WHERE kind='stack';
CREATE UNIQUE INDEX updatebot_sources_server ON updatebot_sources(environment_id) WHERE kind='server';
CREATE UNIQUE INDEX updatebot_sources_repository ON updatebot_sources(repository_id,branch) WHERE kind='repository';
CREATE TABLE updatebot_rules(id uuid PRIMARY KEY,position integer NOT NULL,source_id uuid REFERENCES updatebot_sources(id) ON DELETE CASCADE,image text NOT NULL,
 reach text NOT NULL DEFAULT '',pin text NOT NULL DEFAULT '',allow text NOT NULL DEFAULT '',group_name text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true);
CREATE TABLE updatebot_ignores(id uuid PRIMARY KEY,image text NOT NULL,tag text NOT NULL DEFAULT '',reason text NOT NULL,expires_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL);
CREATE TABLE updatebot_proposals(id uuid PRIMARY KEY,source_id uuid NOT NULL REFERENCES updatebot_sources(id) ON DELETE CASCADE,key text NOT NULL,signature text NOT NULL,
 title text NOT NULL,state text NOT NULL,change text NOT NULL,updates jsonb NOT NULL,evidence jsonb NOT NULL DEFAULT '{}',revert boolean NOT NULL DEFAULT false,
 branch text NOT NULL DEFAULT '',commit text NOT NULL DEFAULT '',base text NOT NULL DEFAULT '',files jsonb NOT NULL DEFAULT '{}',number integer NOT NULL DEFAULT 0,url text NOT NULL DEFAULT '',
 checks text NOT NULL DEFAULT '',edited boolean NOT NULL DEFAULT false,conflict boolean NOT NULL DEFAULT false,request jsonb NOT NULL DEFAULT '{}',tampered text NOT NULL DEFAULT '',refresh_at timestamptz,refresh_failures integer NOT NULL DEFAULT 0,auto_at timestamptz,message text NOT NULL DEFAULT '',job_id uuid,actor text NOT NULL DEFAULT '',
 automatic boolean NOT NULL DEFAULT false,since timestamptz,created_at timestamptz NOT NULL,updated_at timestamptz NOT NULL,applied_at timestamptz,seconds integer NOT NULL DEFAULT 0,
 watch_until timestamptz,baseline text[] NOT NULL DEFAULT '{}',previous jsonb NOT NULL DEFAULT '[]');
CREATE UNIQUE INDEX updatebot_proposals_open ON updatebot_proposals(source_id,key) WHERE state IN ('open','applying','watching');
CREATE INDEX updatebot_proposals_at ON updatebot_proposals(updated_at DESC);
CREATE TABLE updatebot_images(source_id uuid NOT NULL REFERENCES updatebot_sources(id) ON DELETE CASCADE,path text NOT NULL,place text NOT NULL,kind text NOT NULL,line integer NOT NULL DEFAULT 0,
 reference text NOT NULL,state text NOT NULL,change text NOT NULL DEFAULT '',target text NOT NULL DEFAULT '',message text NOT NULL DEFAULT '',scanned boolean NOT NULL DEFAULT false,
 counts jsonb NOT NULL DEFAULT '{}',since timestamptz,checked_at timestamptz NOT NULL,proposal_id uuid REFERENCES updatebot_proposals(id) ON DELETE SET NULL,
 PRIMARY KEY(source_id,path,place,reference));
CREATE TABLE updatebot_events(id bigserial PRIMARY KEY,at timestamptz NOT NULL,source_id uuid REFERENCES updatebot_sources(id) ON DELETE CASCADE,
 proposal_id uuid REFERENCES updatebot_proposals(id) ON DELETE CASCADE,outcome text NOT NULL,message text NOT NULL);
CREATE INDEX updatebot_events_at ON updatebot_events(at DESC);`

// New applies the module's schema. The Stacks, Git, users and environments
// tables must exist.
func New(ctx context.Context, db *pgxpool.Pool, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.updatebot.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='updatebot' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('updatebot',1);`); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, `ALTER TABLE updatebot_settings ADD COLUMN IF NOT EXISTS release_notes boolean NOT NULL DEFAULT false`); err != nil {
		return nil, err
	}
	return &Module{DB: db, Jobs: queue, Kinds: []string{Repository, Stack, Server}, notes: newNoteReader()}, tx.Commit(ctx)
}

// Register adds the routes and execution kinds.
func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("updatebot.scan", m.runScan)
	m.Jobs.Handle("updatebot.apply", m.runApply)
	m.Jobs.Handle("updatebot.rollback", m.runRollback)
	mux.HandleFunc("GET /api/update-bot", m.overview)
	mux.HandleFunc("PUT /api/update-bot/settings", m.saveSettings)
	mux.HandleFunc("GET /api/update-bot/sources", m.listSources)
	mux.HandleFunc("POST /api/update-bot/sources", m.createSource)
	mux.HandleFunc("PUT /api/update-bot/sources/{id}", m.updateSource)
	mux.HandleFunc("DELETE /api/update-bot/sources/{id}", m.deleteSource)
	mux.HandleFunc("POST /api/update-bot/sources/{id}/scan", m.scanNow)
	mux.HandleFunc("GET /api/update-bot/images", m.listImages)
	mux.HandleFunc("GET /api/update-bot/rules", m.listRules)
	mux.HandleFunc("PUT /api/update-bot/rules", m.saveRules)
	mux.HandleFunc("GET /api/update-bot/ignores", m.listIgnores)
	mux.HandleFunc("POST /api/update-bot/ignores", m.createIgnore)
	mux.HandleFunc("DELETE /api/update-bot/ignores/{id}", m.deleteIgnore)
	mux.HandleFunc("GET /api/update-bot/proposals", m.listProposals)
	mux.HandleFunc("GET /api/update-bot/proposals/{id}", m.getProposal)
	mux.HandleFunc("POST /api/update-bot/proposals/{id}/apply", m.applyNow)
	mux.HandleFunc("POST /api/update-bot/proposals/{id}/close", m.closeNow)
	mux.HandleFunc("POST /api/update-bot/proposals/{id}/rollback", m.rollbackNow)
	mux.HandleFunc("GET /api/update-bot/events", m.listEvents)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT enabled,public_hosts,notify,refresh_minutes,release_notes,version FROM updatebot_settings`).Scan(&s.Enabled, &s.PublicHosts, &s.Notify, &s.RefreshMinutes, &s.ReleaseNotes, &s.Version)
	return s, err
}

func (m *Module) event(ctx context.Context, source, proposal, outcome, message string) {
	if r := []rune(message); len(r) > 1000 {
		message = string(r[:1000])
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO updatebot_events(at,source_id,proposal_id,outcome,message) VALUES($1,NULLIF($2,'')::uuid,NULLIF($3,'')::uuid,$4,$5)`, m.now(), source, proposal, outcome, message)
}

const sourceColumns = `s.id::text,s.name,s.kind,COALESCE(s.repository_id,s.stack_id,s.environment_id)::text,COALESCE(g.name,t.name,e.name,''),
 COALESCE(CASE WHEN s.kind='stack' THEN t.environment_id ELSE s.environment_id END::text,''),s.branch,s.include,s.exclude,s.enabled,s.interval_minutes,s.policy,s.version,COALESCE(u.username,''),s.next_scan,s.last_scan,s.error,s.waiting,s.owner_id::text,COALESCE(NULLIF(s.branch,''),g.branch,''),COALESCE(lower(substring(g.url from '^https://(?:[^/@]*@)?([^/]+)')),'')`
const sourceFrom = ` FROM updatebot_sources s LEFT JOIN git_repositories g ON g.id=s.repository_id LEFT JOIN stacks t ON t.id=s.stack_id
 LEFT JOIN environments e ON e.id=s.environment_id AND s.kind='server' LEFT JOIN users u ON u.id=s.owner_id`

func scanSource(row pgx.Row) (Source, error) {
	var s Source
	s.Policy = DefaultPolicy()
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.TargetID, &s.TargetName, &s.EnvironmentID, &s.Branch, &s.Include, &s.Exclude, &s.Enabled, &s.IntervalMinutes,
		&s.Policy, &s.Version, &s.Owner, &s.NextScan, &s.LastScan, &s.Error, &s.Waiting, &s.ownerID, &s.base, &s.host)
	return s, err
}

func (m *Module) source(ctx context.Context, id string) (Source, error) {
	return scanSource(m.DB.QueryRow(ctx, `SELECT `+sourceColumns+sourceFrom+` WHERE s.id::text=$1`, id))
}

func (m *Module) sources(ctx context.Context) ([]Source, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+sourceColumns+sourceFrom+` ORDER BY lower(s.name),s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Source, error) { return scanSource(r) })
}

const proposalColumns = `p.id::text,p.source_id::text,s.name,s.kind,p.title,p.state,p.change,p.updates,p.evidence,p.revert,p.branch,p.commit,p.number,p.url,p.checks,p.edited,p.conflict,
 p.message,COALESCE(p.job_id::text,''),p.actor,p.automatic,p.since,p.created_at,p.updated_at,p.applied_at,p.key,p.signature,p.base,p.files,p.watch_until,p.baseline,p.previous,p.request,p.tampered,p.refresh_failures,p.auto_at`
const proposalFrom = ` FROM updatebot_proposals p JOIN updatebot_sources s ON s.id=p.source_id`

func scanProposal(row pgx.Row) (Proposal, error) {
	var p Proposal
	err := row.Scan(&p.ID, &p.SourceID, &p.Source, &p.Kind, &p.Title, &p.State, &p.Change, &p.Updates, &p.Evidence, &p.Revert, &p.Branch, &p.Commit, &p.Number, &p.URL, &p.Checks, &p.Edited, &p.Conflict,
		&p.Message, &p.JobID, &p.Actor, &p.Automatic, &p.Since, &p.CreatedAt, &p.UpdatedAt, &p.AppliedAt, &p.key, &p.signature, &p.base, &p.files, &p.watchUntil, &p.baseline, &p.previous, &p.request, &p.Tampered, &p.failures, &p.autoAt)
	return p, err
}

func (m *Module) proposal(ctx context.Context, id string) (Proposal, error) {
	return scanProposal(m.DB.QueryRow(ctx, `SELECT `+proposalColumns+proposalFrom+` WHERE p.id::text=$1`, id))
}

func (m *Module) proposals(ctx context.Context, where string, args ...any) ([]Proposal, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+proposalColumns+proposalFrom+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Proposal, error) { return scanProposal(r) })
}

func (m *Module) rules(ctx context.Context) ([]Rule, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(source_id::text,''),image,reach,pin,allow,group_name,enabled FROM updatebot_rules ORDER BY position,id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rule, error) {
		var x Rule
		err := r.Scan(&x.ID, &x.SourceID, &x.Image, &x.Reach, &x.Pin, &x.Allow, &x.Group, &x.Enabled)
		return x, err
	})
}

func (m *Module) ignores(ctx context.Context) ([]Ignore, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,image,tag,reason,expires_at,created_at,created_by,COALESCE(expires_at<=$1,false) FROM updatebot_ignores ORDER BY created_at DESC,id`, m.now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Ignore, error) {
		var x Ignore
		err := r.Scan(&x.ID, &x.Image, &x.Tag, &x.Reason, &x.ExpiresAt, &x.CreatedAt, &x.CreatedBy, &x.Expired)
		return x, err
	})
}

// ---- validation -------------------------------------------------------------

var (
	clock       = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	prefix      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,60}$`)
	labelText   = regexp.MustCompile(`^[^,\x00-\x1f]{1,60}$`)
	hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?(:\d{1,5})?$`)
	reaches     = []string{"none", imageref.Patch, imageref.Minor, imageref.Major}
)

func (w Window) validate(name string) error {
	if !clock.MatchString(w.Start) || !clock.MatchString(w.End) {
		return fmt.Errorf("The %s window needs times such as 02:00", name)
	}
	if len(w.Days) > 7 {
		return fmt.Errorf("The %s window names too many days", name)
	}
	for _, d := range w.Days {
		if d < 0 || d > 6 {
			return fmt.Errorf("The %s window's days are 0 (Sunday) to 6", name)
		}
	}
	if len(w.Timezone) > 64 {
		return fmt.Errorf("The %s window's time zone is not known", name)
	}
	if _, err := time.LoadLocation(w.Timezone); err != nil {
		return fmt.Errorf("The %s window's time zone is not known", name)
	}
	return nil
}

// Contains reports whether t is inside the window.
func (w Window) Contains(t time.Time) bool {
	loc, err := time.LoadLocation(w.Timezone)
	if err != nil {
		return false
	}
	t = t.In(loc)
	on := func(d time.Weekday) bool { return len(w.Days) == 0 || slices.Contains(w.Days, int(d)) }
	at := t.Format("15:04")
	switch {
	case w.Start == w.End:
		return on(t.Weekday())
	case w.Start < w.End:
		return on(t.Weekday()) && at >= w.Start && at < w.End
	}
	// Past midnight, the window belongs to the day it began.
	return at >= w.Start && on(t.Weekday()) || at < w.End && on((t.Weekday()+6)%7)
}

func template(name, s string, max int) error {
	if s == "" || len(s) > max || strings.ContainsAny(s, "\x00\r") {
		return fmt.Errorf("The %s needs 1 to %d characters", name, max)
	}
	return nil
}

func (p *Policy) validate() error {
	if !slices.Contains(reaches, p.Reach) {
		return errors.New("Updates are none, patch, minor or major")
	}
	if p.Pin != "keep" && p.Pin != "digest" {
		return errors.New("Pinning is keep or digest")
	}
	if !slices.Contains([]string{"image", "file", "source"}, p.Grouping) {
		return errors.New("Grouping is image, file or source")
	}
	if p.MaxOpen < 1 || p.MaxOpen > 100 || p.MaxPerDay < 1 || p.MaxPerDay > 100 {
		return errors.New("The limits are 1 to 100 proposals")
	}
	if p.WatchMinutes < 1 || p.WatchMinutes > 1440 {
		return errors.New("Watch health for 1 to 1440 minutes after a merge")
	}
	if p.AutoReach != imageref.Digest && p.AutoReach != imageref.Patch && p.AutoReach != imageref.Minor && p.AutoReach != imageref.Major {
		return errors.New("Automatic updates are digest, patch, minor or major")
	}
	if !prefix.MatchString(p.BranchPrefix) || !git.ValidBranch(p.BranchPrefix+"x") {
		return errors.New("The branch prefix needs letters, numbers, dashes and slashes, such as wmi/updates/")
	}
	if err := template("title", p.Title, 200); err != nil || strings.Contains(p.Title, "\n") {
		return errors.New("The title needs 1 to 200 characters on one line")
	}
	if err := template("commit message", p.Message, 2000); err != nil {
		return err
	}
	if len(p.Labels) > 20 || len(p.Reviewers) > 20 {
		return errors.New("At most 20 labels and 20 reviewers")
	}
	for _, l := range p.Labels {
		if !labelText.MatchString(l) {
			return errors.New("A label needs 1 to 60 characters without commas")
		}
	}
	for _, r := range p.Reviewers {
		if !git.ValidProviderUser(r) {
			return errors.New("Reviewers are user names at the Git provider")
		}
	}
	if len(p.OwnerReviewers) > 50 {
		return errors.New("At most 50 teams with reviewers")
	}
	teams := map[string]bool{}
	for _, o := range p.OwnerReviewers {
		if uuid.Validate(o.GroupID) != nil || teams[o.GroupID] {
			return errors.New("Choose each team with reviewers once")
		}
		teams[o.GroupID] = true
		if len(o.Reviewers) == 0 || len(o.Reviewers) > 20 {
			return errors.New("A team needs 1 to 20 reviewers")
		}
		for _, r := range o.Reviewers {
			if !git.ValidProviderUser(r) {
				return errors.New("Reviewers are user names at the Git provider")
			}
		}
	}
	if p.OwnerReviewers == nil {
		p.OwnerReviewers = []OwnerReviewers{}
	}
	if p.Labels == nil {
		p.Labels = []string{}
	}
	if p.Reviewers == nil {
		p.Reviewers = []string{}
	}
	if err := p.ProposeWindow.validate("proposal"); err != nil {
		return err
	}
	return p.ApplyWindow.validate("apply")
}

func validGlobs(list []string) error {
	if len(list) > 50 {
		return errors.New("At most 50 patterns")
	}
	for _, g := range list {
		if g == "" || len(g) > 200 || strings.ContainsAny(g, "\x00\r\n") {
			return errors.New("A pattern needs 1 to 200 characters")
		}
	}
	return nil
}

func (r Rule) validate() error {
	if err := validGlobs([]string{r.Image}); err != nil {
		return errors.New("A rule needs an image, such as postgres or ghcr.io/team/*")
	}
	if r.Reach != "" && !slices.Contains(reaches, r.Reach) {
		return errors.New("Updates are none, patch, minor or major")
	}
	if r.Pin != "" && r.Pin != "keep" && r.Pin != "digest" {
		return errors.New("Pinning is keep or digest")
	}
	if len(r.Group) > 60 || strings.ContainsAny(r.Group, "\x00\r\n") {
		return errors.New("A group's name has at most 60 characters")
	}
	if _, err := allowPattern(r.Allow); err != nil {
		return err
	}
	return nil
}

// allowPattern compiles a rule's tag pattern. Go's regular expressions run
// in linear time, so a hostile tag cannot stall them.
func allowPattern(s string) (*regexp.Regexp, error) {
	if s == "" {
		return nil, nil
	}
	if len(s) > 200 {
		return nil, errors.New("A tag pattern has at most 200 characters")
	}
	re, err := regexp.Compile(`^(?:` + s + `)$`)
	if err != nil {
		return nil, errors.New("The tag pattern is not a regular expression")
	}
	return re, nil
}

// glob matches * with anything, slashes included.
func glob(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	re, err := regexp.Compile(`(?s)^` + strings.Join(parts, ".*") + `$`)
	return err == nil && re.MatchString(s)
}

// matchImage matches an image's name as it is written, and in full with
// its registry: postgres is docker.io/library/postgres.
func matchImage(pattern, name string) bool {
	full := name
	if imageref.Host(name) == "docker.io" {
		short := strings.TrimPrefix(name, "docker.io/")
		full = "docker.io/" + short
		if !strings.Contains(short, "/") {
			full = "docker.io/library/" + short
		}
	}
	return glob(pattern, name) || glob(pattern, full)
}

func included(s Source, name string) bool {
	in := len(s.Include) == 0
	for _, g := range s.Include {
		in = in || glob(g, name)
	}
	for _, g := range s.Exclude {
		if glob(g, name) {
			return false
		}
	}
	return in
}

func jsonOf(v any) []byte { b, _ := json.Marshal(v); return b }

// Decision is what applying and rolling back both answer with: the proposal,
// or the execution that does the work. Their other fields come along.
type Decision struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`
}
