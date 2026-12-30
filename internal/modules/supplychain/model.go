// Package supplychain knows what the images that run are made of and where
// they come from: component lists kept per image and taken in from build
// pipelines, signatures and build provenance checked against keys and
// authorities an administrator trusts, rules for what may be deployed,
// licence rules, statements about vulnerabilities (VEX) and images on an old
// base (docs/SUPPLY-CHAIN.md).
//
// Component lists of running images are the vulnerabilities module's SBOMs,
// indexed by the software module; nothing is scanned twice.
package supplychain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/platform"
	"wemanageit/internal/signing"
)

// Suppression is a VEX statement as the vulnerabilities module applies it.
type Suppression struct {
	Advisory, Package, Version, Artifact, Reason string
	Until                                        time.Time
	Actor                                        platform.User
}

// Module is the supply chain.
type Module struct {
	DB    *pgxpool.Pool
	Clock func() time.Time
	// Scope reports the Servers a person may see in vulnerability data.
	Scope func(ctx context.Context, u platform.User) (all bool, envs []string, err error)
	// Software searches the component index.
	Software *software.Module
	// SaveSBOM keeps an SBOM taken in from a pipeline, to be indexed and
	// matched against advisories like any other.
	SaveSBOM func(ctx context.Context, u platform.User, name string, digests []string, content []byte, format string, components int) (artifact string, err error)
	// StackNames reports whether a Stack's definition names a repository.
	StackNames func(ctx context.Context, stackID, repository string) (bool, error)
	// Permits reports whether a person is still there and an administrator,
	// or still holds the grant that let them act as one.
	Permits func(ctx context.Context, userID, grant string) bool
	// Content reads a registry; Configured and Digest are the registries
	// module's.
	Content    func(ctx context.Context, environmentID, image, kind, ref string, limit int64) ([]byte, error)
	Missing    error
	Configured func(ctx context.Context, environmentID, image string) (bool, error)
	Digest     func(ctx context.Context, environmentID, image string) (string, error)
	// Inspect reads an image on a Server, and Images the images its
	// containers use.
	Inspect func(ctx context.Context, env environments.Environment, ref string) (containers.UsedImage, error)
	Images  func(ctx context.Context, environmentID string) ([]containers.UsedImage, error)
	Servers func(ctx context.Context) ([]string, error)
	// Suppress turns a VEX statement into a vulnerability exception, which
	// follows the exceptions' own approval, and Withdraw ends it. An empty ID
	// means that nothing it covers was found.
	Suppress func(ctx context.Context, s Suppression) (id string, err error)
	Withdraw func(ctx context.Context, id string) error
	// Bypassed reports that a deployment puts back what ran before.
	Bypassed func(ctx context.Context) bool
	// Audit writes what a check decided to the audit log.
	Audit func(ctx context.Context, e platform.AuditEntry) error
	// Environment reads a Server, and Tell gives its agent the rules for
	// what starts there; nil sends nothing.
	Environment func(ctx context.Context, id string) (environments.Environment, error)
	Tell        func(ctx context.Context, id string, rules agentprotocol.ImageRules) error
	hand        handedIn
	// asking has one entry for each agent, so that its questions wait for
	// one another.
	asking sync.Map
}

func (m *Module) now() time.Time {
	if m.Clock != nil {
		return m.Clock().UTC()
	}
	return time.Now().UTC()
}

// Rules, trust, results and settings belong to the installation, so a
// deployment by anyone is checked against them; the rest is the platform's
// own data.
const schema = `CREATE TABLE supply_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 public_hosts text[] NOT NULL DEFAULT '{docker.io,ghcr.io,quay.io,registry.gitlab.com,registry.k8s.io,mcr.microsoft.com,public.ecr.aws,gcr.io,lscr.io}',
 recheck_hours integer NOT NULL DEFAULT 24,allow_licences text[] NOT NULL DEFAULT '{}',deny_licences text[] NOT NULL DEFAULT '{}',
 releases jsonb NOT NULL DEFAULT '[{"system":"alpine 3.16","ends":"2024-05-23"},{"system":"alpine 3.17","ends":"2024-11-22"},{"system":"alpine 3.18","ends":"2025-05-09"},{"system":"alpine 3.19","ends":"2025-11-01"},{"system":"alpine 3.20","ends":"2026-04-01"},{"system":"alpine 3.21","ends":"2026-11-01"},{"system":"centos 7","ends":"2024-06-30"},{"system":"centos 8","ends":"2021-12-31"},{"system":"debian 9","ends":"2022-06-30"},{"system":"debian 10","ends":"2024-06-30"},{"system":"debian 11","ends":"2026-08-31"},{"system":"debian 12","ends":"2028-06-30"},{"system":"ubuntu 18.04","ends":"2023-05-31"},{"system":"ubuntu 20.04","ends":"2025-05-31"},{"system":"ubuntu 22.04","ends":"2027-05-31"}]',
 version integer NOT NULL DEFAULT 1);
INSERT INTO supply_settings DEFAULT VALUES;
CREATE TABLE supply_roots(id uuid PRIMARY KEY,kind text NOT NULL CHECK(kind IN ('key','authority')),name text NOT NULL,content text NOT NULL,logs text NOT NULL DEFAULT '',
 fingerprint text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL,created_by text NOT NULL);
CREATE TABLE supply_rules(id uuid PRIMARY KEY,position integer NOT NULL,name text NOT NULL,enabled boolean NOT NULL,mode text NOT NULL CHECK(mode IN ('warn','block')),
 images text[] NOT NULL,environment_ids text[] NOT NULL DEFAULT '{}',signers jsonb NOT NULL DEFAULT '[]',repositories text[] NOT NULL DEFAULT '{}');
CREATE TABLE supply_checks(repository text NOT NULL,digest text NOT NULL,trust text NOT NULL,result jsonb NOT NULL,checked_at timestamptz NOT NULL,PRIMARY KEY(repository,digest));
CREATE TABLE supply_documents(id uuid PRIMARY KEY,artifact_id uuid NOT NULL REFERENCES vuln_artifacts(id) ON DELETE CASCADE,repository text NOT NULL,digest text NOT NULL,
 stack_id uuid REFERENCES stacks(id) ON DELETE SET NULL,format text NOT NULL,created_at timestamptz NOT NULL,created_by text NOT NULL,UNIQUE(repository,digest,format));
CREATE TABLE supply_images(environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,image_id text NOT NULL,reference text NOT NULL,digests text[] NOT NULL DEFAULT '{}',
 base text NOT NULL DEFAULT '',base_digest text NOT NULL DEFAULT '',base_now text NOT NULL DEFAULT '',base_error text NOT NULL DEFAULT '',seen_at timestamptz NOT NULL,PRIMARY KEY(environment_id,image_id,reference));
CREATE TABLE supply_decisions(id uuid PRIMARY KEY,at timestamptz NOT NULL,environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,environment text NOT NULL,subject text NOT NULL,
 outcome text NOT NULL,reasons text[] NOT NULL DEFAULT '{}');
CREATE INDEX supply_decisions_at ON supply_decisions(at DESC);
CREATE TABLE supply_licence_exceptions(id uuid PRIMARY KEY,component text NOT NULL,licence text NOT NULL,reason text NOT NULL,expires_at timestamptz NOT NULL,created_at timestamptz NOT NULL,created_by text NOT NULL);
CREATE TABLE supply_vex(id uuid PRIMARY KEY,vulnerability text NOT NULL,product text NOT NULL,package text NOT NULL DEFAULT '',status text NOT NULL,justification text NOT NULL DEFAULT '',
 detail text NOT NULL DEFAULT '',author text NOT NULL DEFAULT '',stated_at timestamptz NOT NULL,expires_at timestamptz NOT NULL,created_at timestamptz NOT NULL,created_by text NOT NULL,
 created_by_id text NOT NULL DEFAULT '',exceptions jsonb NOT NULL DEFAULT '{}',UNIQUE(vulnerability,product,package,status,stated_at));`

// Version 2: what happens to images no rule covers, and rules from before
// signers were required next to an authority, which anyone the authority
// vouched for could meet: they are not enforced until they name signers.
const schemaV2 = `ALTER TABLE supply_settings ADD COLUMN other_images text NOT NULL DEFAULT 'allow' CHECK(other_images IN ('allow','warn','block')),
 ADD COLUMN sbom_limit_mib integer NOT NULL DEFAULT 16 CHECK(sbom_limit_mib BETWEEN 1 AND 64),ADD COLUMN sbom_per_hour integer NOT NULL DEFAULT 120 CHECK(sbom_per_hour BETWEEN 1 AND 10000);
ALTER TABLE supply_vex ADD COLUMN created_grant text NOT NULL DEFAULT '';
ALTER TABLE supply_rules ADD COLUMN needs_signers boolean NOT NULL DEFAULT false;
UPDATE supply_rules SET needs_signers=true WHERE signers='[]' AND EXISTS(SELECT 1 FROM supply_roots WHERE kind='authority');`

// New applies the schema. Call it after the vulnerabilities, stacks and
// software modules'.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.supplychain.schema'))`); err != nil {
		return nil, err
	}
	var applied int
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM module_migrations WHERE module='supplychain'`).Scan(&applied); err != nil {
		return nil, err
	}
	for i, step := range []string{schema, schemaV2, schemaV3} {
		if i < applied {
			continue
		}
		if _, err = tx.Exec(ctx, step+fmt.Sprintf(`INSERT INTO module_migrations VALUES('supplychain',%d);`, i+1)); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

// Release is an operating system release and the day its updates end.
type Release struct {
	System string `json:"system"`
	Ends   string `json:"ends"`
}

// Settings hold for every image.
type Settings struct {
	// PublicHosts are the registries asked without a saved account.
	PublicHosts []string `json:"publicHosts"`
	// RecheckHours is how long a result counts before the registry is asked
	// again.
	RecheckHours int `json:"recheckHours"`
	// AllowLicences and DenyLicences are patterns; with an empty allow list,
	// everything not denied is allowed.
	AllowLicences []string  `json:"allowLicences"`
	DenyLicences  []string  `json:"denyLicences"`
	Releases      []Release `json:"releases"`
	// OtherImages is what happens to an image no rule covers: allow, warn or
	// block. Each is recorded under Decisions.
	OtherImages string `json:"otherImages"`
	// Starts is what agents do about containers that start outside a
	// deployment from images the rules do not accept: allow, warn or stop.
	Starts string `json:"starts"`
	// SBOMLimitMiB is the largest component list taken in, and SBOMPerHour
	// how many one person or API key's owner may hand in.
	SBOMLimitMiB int `json:"sbomLimitMib"`
	SBOMPerHour  int `json:"sbomPerHour"`
	Version      int `json:"version"`
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT public_hosts,recheck_hours,allow_licences,deny_licences,releases,other_images,sbom_limit_mib,sbom_per_hour,starts,version FROM supply_settings`).
		Scan(&s.PublicHosts, &s.RecheckHours, &s.AllowLicences, &s.DenyLicences, &s.Releases, &s.OtherImages, &s.SBOMLimitMiB, &s.SBOMPerHour, &s.Starts, &s.Version)
	return s, err
}

var hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?(:\d{1,5})?$`)

// patterns cleans a list of patterns and checks its size.
func patterns(list []string, most int) ([]string, error) {
	out := []string{}
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if len(p) > 300 || strings.ContainsFunc(p, func(r rune) bool { return r < 32 || r == 127 }) {
			return nil, errors.New("A pattern needs 1 to 300 characters")
		}
		out = append(out, p)
	}
	if len(out) > most {
		return nil, errors.New("The list is too long")
	}
	return out, nil
}

func (s *Settings) validate() error {
	var err error
	if s.PublicHosts, err = patterns(s.PublicHosts, 50); err != nil {
		return err
	}
	for i, h := range s.PublicHosts {
		if s.PublicHosts[i] = strings.ToLower(h); !hostPattern.MatchString(s.PublicHosts[i]) {
			return errors.New("Public registries are host names, such as ghcr.io")
		}
	}
	if s.OtherImages == "" {
		s.OtherImages = "allow"
	}
	if s.OtherImages != "allow" && s.OtherImages != "warn" && s.OtherImages != "block" {
		return errors.New("Allow, warn about or block images without a rule")
	}
	if s.Starts == "" {
		s.Starts = agentprotocol.ImageStartsAllow
	}
	if s.Starts != agentprotocol.ImageStartsAllow && s.Starts != agentprotocol.ImageStartsWarn && s.Starts != agentprotocol.ImageStartsStop {
		return errors.New("Allow, warn about or stop containers that start outside a deployment")
	}
	if s.SBOMLimitMiB < 1 || s.SBOMLimitMiB > 64 || s.SBOMPerHour < 1 || s.SBOMPerHour > 10000 {
		return errors.New("Take component lists of 1 to 64 MiB, and 1 to 10000 an hour")
	}
	if s.RecheckHours < 1 || s.RecheckHours > 720 {
		return errors.New("Check signatures again every 1 to 720 hours")
	}
	if s.AllowLicences, err = patterns(s.AllowLicences, 500); err != nil {
		return err
	}
	if s.DenyLicences, err = patterns(s.DenyLicences, 500); err != nil {
		return err
	}
	if len(s.Releases) > 300 {
		return errors.New("At most 300 releases")
	}
	for i, r := range s.Releases {
		r.System = strings.ToLower(strings.TrimSpace(r.System))
		if _, err := time.Parse(time.DateOnly, r.Ends); err != nil || r.System == "" || len(r.System) > 100 {
			return errors.New("A release is a system and the day its updates end, such as debian 11 and 2026-08-31")
		}
		s.Releases[i] = r
	}
	if s.Releases == nil {
		s.Releases = []Release{}
	}
	return nil
}

// ---- trust ------------------------------------------------------------------

// Root is a key or authority signatures are checked against. What it holds
// is public.
type Root struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Content is the PEM public key, or the authority's certificates; Logs
	// are the PEM keys of the authority's transparency logs.
	Content     string    `json:"content"`
	Logs        string    `json:"logs"`
	Fingerprint string    `json:"fingerprint"`
	Version     int       `json:"version"`
	CreatedAt   time.Time `json:"createdAt"`
	CreatedBy   string    `json:"createdBy"`
}

func (r *Root) validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 100 {
		return errors.New("Name it, in at most 100 characters")
	}
	switch r.Kind {
	case "key":
		k, err := signing.ParseKey(r.Content)
		if err != nil {
			return err
		}
		r.Logs, r.Fingerprint = "", signing.Fingerprint(k)
	case "authority":
		if _, err := signing.ParseAuthority(r.ID, r.Name, r.Content, r.Logs); err != nil {
			return err
		}
		r.Fingerprint = strings.TrimPrefix(signing.Digest([]byte(strings.TrimSpace(r.Content))), "sha256:")
	default:
		return errors.New("Trust a key or an authority")
	}
	return nil
}

func (m *Module) roots(ctx context.Context) ([]Root, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,name,content,logs,fingerprint,version,created_at,created_by FROM supply_roots ORDER BY lower(name),id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Root, error) {
		var x Root
		err := r.Scan(&x.ID, &x.Kind, &x.Name, &x.Content, &x.Logs, &x.Fingerprint, &x.Version, &x.CreatedAt, &x.CreatedBy)
		return x, err
	})
}

// trust is what signatures are checked against now, and a name for it that
// changes when it does.
func (m *Module) trust(ctx context.Context) (signing.Trust, string, error) {
	list, err := m.roots(ctx)
	if err != nil {
		return signing.Trust{}, "", err
	}
	var t signing.Trust
	names := []string{}
	for _, r := range list {
		names = append(names, r.ID+r.Content+r.Logs)
		if r.Kind == "key" {
			if k, err := signing.ParseKey(r.Content); err == nil {
				t.Keys = append(t.Keys, signing.Key{ID: r.ID, Name: r.Name, Public: k})
			}
		} else if a, err := signing.ParseAuthority(r.ID, r.Name, r.Content, r.Logs); err == nil {
			t.Authorities = append(t.Authorities, a)
		}
	}
	return t, signing.Digest([]byte(strings.Join(names, "\x00"))), nil
}

// ---- helpers ------------------------------------------------------------------

func jsonOf(v any) []byte { b, _ := json.Marshal(v); return b }

// sentence is an error for people.
func sentence(err error) string {
	s := strings.TrimSpace(err.Error())
	if s == "" {
		return "It failed."
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// repositoryOf is an image's name in full, without its tag and digest:
// postgres is docker.io/library/postgres.
func repositoryOf(ref string) string {
	name, _, _ := imageref.Split(ref)
	return imageref.Full(name)
}
