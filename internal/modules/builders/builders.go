// Package builders runs image builds and checkouts on Builders instead of
// one fixed server. A Builder is either a pool of managed servers, where each
// run takes the least busy server with a free slot, or temporary Amazon EC2
// instances (on-demand or Spot) that start the WeManageIt agent, do one
// run, and are terminated afterwards.
package builders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// AWS configures temporary EC2 build instances.
type AWS struct {
	Region      string `json:"region"`
	AccessKeyID string `json:"accessKeyId"`
	// SecretAccessKey is write-only: empty keeps the saved one.
	SecretAccessKey  string   `json:"secretAccessKey,omitempty"`
	HasSecret        bool     `json:"hasSecret"`
	ImageID          string   `json:"imageId"`
	InstanceType     string   `json:"instanceType"`
	SubnetID         string   `json:"subnetId"`
	SecurityGroupIDs []string `json:"securityGroupIds"`
	KeyName          string   `json:"keyName"`
	InstanceProfile  string   `json:"instanceProfile"`
	// Spot asks for Spot capacity, at SpotMaxPrice (USD per hour) when set;
	// OnDemandFallback launches on-demand when Spot capacity is refused.
	Spot             bool   `json:"spot"`
	SpotMaxPrice     string `json:"spotMaxPrice"`
	OnDemandFallback bool   `json:"onDemandFallback"`
	// MaxInstances limits instances running at once; later runs wait.
	MaxInstances int `json:"maxInstances"`
	// CoreURL is the HTTPS address instances reach Core at (the public URL
	// from Settings when empty); CoreCA is a private CA for it.
	CoreURL    string `json:"coreUrl"`
	CoreCA     string `json:"coreCa"`
	AgentImage string `json:"agentImage"`
	// Setup runs as root before the agent starts, such as docker login.
	Setup string `json:"setup"`
	// BootMinutes bounds the wait for the agent to connect; MaxMinutes is
	// the instance's own lifetime limit, after which it shuts itself down.
	BootMinutes int `json:"bootMinutes"`
	MaxMinutes  int `json:"maxMinutes"`
}

// Builder is a saved Builder.
type Builder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is servers (a pool of managed servers) or aws.
	Kind string `json:"kind"`
	// EnvironmentIDs are the pool's servers; Slots is how many runs each
	// takes at once.
	EnvironmentIDs []string  `json:"environmentIds"`
	Slots          int       `json:"slots"`
	AWS            *AWS      `json:"aws,omitempty"`
	Version        int       `json:"version"`
	UpdatedAt      time.Time `json:"updatedAt"`
	UpdatedBy      string    `json:"updatedBy"`
	// Activity is filled when listing.
	Servers   []Server   `json:"servers,omitempty"`
	Instances []Instance `json:"instances,omitempty"`
}

// Server is one pool server with its current work.
type Server struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Agent         bool   `json:"agent"`
	Online        *bool  `json:"online"`
	Busy          int    `json:"busy"`
}

// Instance is a temporary EC2 instance.
type Instance struct {
	ID         string     `json:"id"`
	InstanceID string     `json:"instanceId"`
	Spot       bool       `json:"spot"`
	State      string     `json:"state"`
	Detail     string     `json:"detail"`
	JobID      string     `json:"jobId"`
	LaunchedAt time.Time  `json:"launchedAt"`
	EndedAt    *time.Time `json:"endedAt"`
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Agent hooks (agents.Module): onboarding keys for instances, liveness
	// and removing terminated instances.
	IssueKey  func(ctx context.Context, name string, tags []string, ttl time.Duration, maxUses int) (string, string, error)
	RevokeKey func(ctx context.Context, id string) error
	Online    func(ctx context.Context, id string) bool
	Forget    func(ctx context.Context, id string) error
	// PublicURL is Core's public address from Settings.
	PublicURL func(ctx context.Context) string
	// CoreCA is the authority of Core's HTTPS certificate when public roots
	// do not trust it (see agents.Module.CoreCA).
	CoreCA func(ctx context.Context) string
	// EC2Endpoint and Poll are replaced in tests.
	EC2Endpoint func(region string) string
	Poll        time.Duration
	Client      *http.Client
}

const schema = `CREATE TABLE builders(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,kind text NOT NULL CHECK(kind IN ('servers','aws')),
 environment_ids uuid[] NOT NULL DEFAULT '{}',slots integer NOT NULL DEFAULT 1,aws jsonb NOT NULL DEFAULT '{}',aws_secret text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL);
CREATE TABLE builder_leases(id uuid PRIMARY KEY,builder_id uuid NOT NULL REFERENCES builders(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL,job_id text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE builder_instances(id uuid PRIMARY KEY,builder_id uuid NOT NULL REFERENCES builders(id) ON DELETE CASCADE,
 region text NOT NULL,instance_id text NOT NULL DEFAULT '',agent_name text NOT NULL,key_id text NOT NULL DEFAULT '',environment_id text NOT NULL DEFAULT '',
 job_id text NOT NULL DEFAULT '',spot boolean NOT NULL DEFAULT false,state text NOT NULL,detail text NOT NULL DEFAULT '',
 launched_at timestamptz NOT NULL DEFAULT now(),ended_at timestamptz);
CREATE INDEX builder_instances_open ON builder_instances(builder_id) WHERE ended_at IS NULL;`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.builders.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='builders' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`;INSERT INTO module_migrations VALUES('builders',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/builders", m.list)
	mux.HandleFunc("POST /api/builders", m.save)
	mux.HandleFunc("PUT /api/builders/{id}", m.save)
	mux.HandleFunc("DELETE /api/builders/{id}", m.remove)
	mux.HandleFunc("POST /api/builders/{id}/check", m.check)
}

const columns = `id,name,kind,environment_ids::text[],slots,aws,aws_secret<>'',version,updated_at,updated_by FROM builders`

func scan(row pgx.Row) (Builder, error) {
	var b Builder
	var a AWS
	var hasSecret bool
	err := row.Scan(&b.ID, &b.Name, &b.Kind, &b.EnvironmentIDs, &b.Slots, &a, &hasSecret, &b.Version, &b.UpdatedAt, &b.UpdatedBy)
	if b.Kind == "aws" {
		a.HasSecret, a.SecretAccessKey = hasSecret, ""
		if a.SecurityGroupIDs == nil {
			a.SecurityGroupIDs = []string{}
		}
		b.AWS = &a
	}
	return b, err
}

// Get loads a Builder without its secret.
func (m *Module) Get(ctx context.Context, id string) (Builder, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` WHERE id::text=$1`, id))
}

// Exists reports whether a Builder exists and, when agentOnly, whether every
// server it can use runs the agent (checkouts need one).
func (m *Module) Exists(ctx context.Context, id string, agentOnly bool) error {
	b, err := m.Get(ctx, id)
	if err != nil {
		return errors.New("Choose a Builder")
	}
	if agentOnly && b.Kind == "servers" {
		var direct int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id=ANY($1::uuid[]) AND endpoint NOT LIKE 'agent://%'`, b.EnvironmentIDs).Scan(&direct); err != nil || direct > 0 {
			return errors.New("Checkouts need a Builder whose servers all run the agent")
		}
	}
	return nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load Builders")
		return
	}
	out := []Builder{}
	for rows.Next() {
		b, err := scan(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read Builders")
			return
		}
		out = append(out, b)
	}
	rows.Close()
	for i := range out {
		if err := m.activity(r.Context(), &out[i]); err != nil {
			platform.Error(w, 500, "Could not read Builder activity")
			return
		}
	}
	platform.JSON(w, 200, out)
}

// activity adds a Builder's servers with their running work, or its recent
// instances.
func (m *Module) activity(ctx context.Context, b *Builder) error {
	if b.Kind == "servers" {
		rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,e.endpoint LIKE 'agent://%',
 (SELECT count(*) FROM builder_leases l JOIN jobs j ON j.id::text=l.job_id AND j.state='running' WHERE l.builder_id=$1 AND l.environment_id=e.id)
 FROM environments e WHERE e.id=ANY($2::uuid[]) ORDER BY e.name`, b.ID, b.EnvironmentIDs)
		if err != nil {
			return err
		}
		defer rows.Close()
		b.Servers = []Server{}
		for rows.Next() {
			var s Server
			if err = rows.Scan(&s.EnvironmentID, &s.Name, &s.Agent, &s.Busy); err != nil {
				return err
			}
			if s.Agent && m.Online != nil {
				on := m.Online(ctx, s.EnvironmentID)
				s.Online = &on
			}
			b.Servers = append(b.Servers, s)
		}
		return rows.Err()
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,instance_id,spot,state,detail,job_id,launched_at,ended_at FROM builder_instances
 WHERE builder_id=$1 AND (ended_at IS NULL OR ended_at>now()-interval '7 days') ORDER BY launched_at DESC LIMIT 20`, b.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	b.Instances = []Instance{}
	for rows.Next() {
		var i Instance
		if err = rows.Scan(&i.ID, &i.InstanceID, &i.Spot, &i.State, &i.Detail, &i.JobID, &i.LaunchedAt, &i.EndedAt); err != nil {
			return err
		}
		b.Instances = append(b.Instances, i)
	}
	return rows.Err()
}

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d$`)
	awsID         = map[string]*regexp.Regexp{
		"Image":          regexp.MustCompile(`^ami-[0-9a-f]{8,17}$`),
		"Subnet":         regexp.MustCompile(`^subnet-[0-9a-f]{8,17}$`),
		"Security group": regexp.MustCompile(`^sg-[0-9a-f]{8,17}$`),
	}
	instanceType = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z0-9]+$`)
	price        = regexp.MustCompile(`^\d{1,4}(\.\d{1,6})?$`)
	keyName      = regexp.MustCompile(`^[A-Za-z0-9 ._+=,@-]{1,255}$`)
	image        = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]{0,255}$`)
)

// DefaultAgentImage is the agent image instances run when none is set.
const DefaultAgentImage = "registry.wehostit.org/wehostit_staff/wemanageit/agent:latest"

func (m *Module) validate(ctx context.Context, b *Builder) error {
	b.Name = strings.TrimSpace(b.Name)
	if !namePattern.MatchString(b.Name) {
		return errors.New("Use a lowercase name of letters, digits, ., - and _ (up to 63)")
	}
	switch b.Kind {
	case "servers":
		b.AWS = nil
		if len(b.EnvironmentIDs) == 0 || len(b.EnvironmentIDs) > 50 {
			return errors.New("Choose 1–50 servers")
		}
		slices.Sort(b.EnvironmentIDs)
		b.EnvironmentIDs = slices.Compact(b.EnvironmentIDs)
		var docker int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text=ANY($1) AND kind='docker'`, b.EnvironmentIDs).Scan(&docker); err != nil || docker != len(b.EnvironmentIDs) {
			return errors.New("Choose Docker servers or engines")
		}
		if b.Slots == 0 {
			b.Slots = 1
		}
		if b.Slots < 1 || b.Slots > 16 {
			return errors.New("Each server takes 1–16 runs at once")
		}
	case "aws":
		b.EnvironmentIDs, b.Slots = []string{}, 1
		a := b.AWS
		if a == nil {
			return errors.New("Configure the AWS account and instances")
		}
		a.Region, a.AccessKeyID = strings.TrimSpace(a.Region), strings.TrimSpace(a.AccessKeyID)
		if !regionPattern.MatchString(a.Region) {
			return errors.New("Enter an AWS region, such as us-east-1")
		}
		if !regexp.MustCompile(`^[A-Z0-9]{16,128}$`).MatchString(a.AccessKeyID) {
			return errors.New("Enter an AWS access key ID")
		}
		if !awsID["Image"].MatchString(a.ImageID) {
			return errors.New("Enter an AMI ID, such as ami-0abcdef1234567890")
		}
		if !instanceType.MatchString(a.InstanceType) {
			return errors.New("Enter an instance type, such as c7i.large")
		}
		if a.SubnetID != "" && !awsID["Subnet"].MatchString(a.SubnetID) {
			return errors.New("Enter a subnet ID, such as subnet-0abc1234")
		}
		if len(a.SecurityGroupIDs) > 5 {
			return errors.New("Use at most 5 security groups")
		}
		for _, g := range a.SecurityGroupIDs {
			if !awsID["Security group"].MatchString(g) {
				return fmt.Errorf("%q is not a security group ID", g)
			}
		}
		if a.KeyName != "" && !keyName.MatchString(a.KeyName) {
			return errors.New("Invalid key pair name")
		}
		if a.InstanceProfile != "" && !keyName.MatchString(a.InstanceProfile) {
			return errors.New("Invalid instance profile name")
		}
		if a.SpotMaxPrice != "" && (!a.Spot || !price.MatchString(a.SpotMaxPrice)) {
			return errors.New("A Spot maximum price is a dollar amount per hour, for Spot instances")
		}
		if !a.Spot {
			a.OnDemandFallback = false
		}
		if a.MaxInstances == 0 {
			a.MaxInstances = 2
		}
		if a.MaxInstances < 1 || a.MaxInstances > 50 {
			return errors.New("Run 1–50 instances at once")
		}
		if a.CoreURL != "" {
			u, err := url.Parse(a.CoreURL)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") {
				return errors.New("Core's address for instances must be an https origin")
			}
			a.CoreURL = strings.TrimRight(a.CoreURL, "/")
		}
		if len(a.CoreCA) > 32<<10 || strings.Contains(a.CoreCA, "WMI_EOF") || (a.CoreCA != "" && !strings.Contains(a.CoreCA, "BEGIN CERTIFICATE")) {
			return errors.New("Paste Core's CA as a PEM certificate")
		}
		if a.AgentImage == "" {
			a.AgentImage = DefaultAgentImage
		}
		if !image.MatchString(a.AgentImage) {
			return errors.New("Enter the agent image, such as " + DefaultAgentImage)
		}
		if len(a.Setup) > 16<<10 || strings.ContainsRune(a.Setup, 0) {
			return errors.New("The setup script is limited to 16 KiB")
		}
		if a.BootMinutes == 0 {
			a.BootMinutes = 10
		}
		if a.MaxMinutes == 0 {
			a.MaxMinutes = 360
		}
		if a.BootMinutes < 2 || a.BootMinutes > 60 || a.MaxMinutes < 10 || a.MaxMinutes > 1440 || a.MaxMinutes <= a.BootMinutes {
			return errors.New("Allow 2–60 minutes to start and 10–1440 minutes in all, longer than the start")
		}
		if a.SecurityGroupIDs == nil {
			a.SecurityGroupIDs = []string{}
		}
	default:
		return errors.New("A Builder is a pool of servers or AWS instances")
	}
	return nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// The form sends the read-only updatedAt back, empty for a new runner,
	// which is not a time: it is taken and ignored.
	var body struct {
		Builder
		UpdatedAt any `json:"updatedAt"`
	}
	if !platform.Decode(w, r, &body) {
		return
	}
	in := body.Builder
	id := r.PathValue("id")
	if err := m.validate(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sealed := ""
	if in.AWS != nil {
		if in.AWS.SecretAccessKey != "" {
			if len(in.AWS.SecretAccessKey) > 256 {
				platform.Error(w, 400, "Invalid secret access key")
				return
			}
			sealed = m.Vault.Seal(in.AWS.SecretAccessKey)
		} else if id != "" {
			_ = m.DB.QueryRow(r.Context(), `SELECT aws_secret FROM builders WHERE id::text=$1`, id).Scan(&sealed)
		}
		if sealed == "" {
			platform.Error(w, 400, "Enter the secret access key")
			return
		}
		in.AWS.SecretAccessKey, in.AWS.HasSecret = "", false
	}
	cfg := []byte("{}")
	if in.AWS != nil {
		cfg, _ = json.Marshal(in.AWS)
	}
	u := platform.CurrentUser(r)
	var version int
	var err error
	if id == "" {
		id, version = platform.ID(), 1
		_, err = m.DB.Exec(r.Context(), `INSERT INTO builders(id,name,kind,environment_ids,slots,aws,aws_secret,updated_by) VALUES($1,$2,$3,$4::uuid[],$5,$6,$7,$8)`,
			id, in.Name, in.Kind, in.EnvironmentIDs, in.Slots, cfg, sealed, u.Username)
	} else {
		err = m.DB.QueryRow(r.Context(), `UPDATE builders SET name=$3,kind=$4,environment_ids=$5::uuid[],slots=$6,aws=$7,aws_secret=$8,updated_by=$9,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$2 RETURNING version`, id, in.Version, in.Name, in.Kind, in.EnvironmentIDs, in.Slots, cfg, sealed, u.Username).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This Builder changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "builders_name_key") {
			platform.Error(w, 409, "Another Builder already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the Builder")
		return
	}
	platform.Audit(m.DB, r, "builder.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var open int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM builder_instances WHERE builder_id::text=$1 AND ended_at IS NULL`, r.PathValue("id")).Scan(&open); err != nil || open > 0 {
		platform.Error(w, 409, "Wait until this Builder's instances are terminated")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM builders WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 409, "Builds or checkouts use this Builder; move them first")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Builder not found")
		return
	}
	platform.Audit(m.DB, r, "builder.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// check verifies an AWS Builder's access with a dry-run launch, which AWS
// answers without starting anything; for server pools it reports which
// servers are reachable.
func (m *Module) check(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	b, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Builder not found")
		return
	}
	if b.Kind == "servers" {
		if err := m.activity(r.Context(), &b); err != nil {
			platform.Error(w, 500, "Could not read the servers")
			return
		}
		ready := 0
		for _, s := range b.Servers {
			if s.Online == nil || *s.Online {
				ready++
			}
		}
		platform.JSON(w, 200, map[string]any{"ok": ready > 0, "message": fmt.Sprintf("%d of %d servers can take work", ready, len(b.Servers))})
		return
	}
	c, err := m.ec2(r.Context(), b)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	_, err = c.run(r.Context(), launch{AWS: *b.AWS, Token: platform.ID(), Name: "wmi-builder-check", Builder: b.Name, UserData: "#!/bin/sh\n", Spot: b.AWS.Spot, DryRun: true})
	var e *awsError
	if errors.As(err, &e) && e.Code == "DryRunOperation" {
		platform.JSON(w, 200, map[string]any{"ok": true, "message": "AWS accepts these launch settings"})
		return
	}
	if err == nil {
		err = errors.New("AWS did not confirm the dry run")
	}
	platform.JSON(w, 200, map[string]any{"ok": false, "message": err.Error()})
}

// ec2 returns a client for an AWS Builder with its secret.
func (m *Module) ec2(ctx context.Context, b Builder) (*ec2, error) {
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT aws_secret FROM builders WHERE id=$1`, b.ID).Scan(&sealed); err != nil {
		return nil, err
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, errors.New("Could not decrypt the AWS secret access key")
	}
	endpoint := "https://ec2." + b.AWS.Region + ".amazonaws.com/"
	if m.EC2Endpoint != nil {
		endpoint = m.EC2Endpoint(b.AWS.Region)
	}
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &ec2{client: client, endpoint: endpoint, region: b.AWS.Region, key: b.AWS.AccessKeyID, secret: secret}, nil
}
