package supplychain

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/platform"
)

// Labels an image names its base with.
const (
	labelBase       = "org.opencontainers.image.base.name"
	labelBaseDigest = "org.opencontainers.image.base.digest"
)

// ImageRow is an image that runs, with everything known of its origin.
type ImageRow struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
	// Servers it runs on, and up to ten Stacks and containers.
	Servers []string `json:"servers"`
	Uses    []string `json:"uses"`
	// Check is nil until its signatures were checked.
	Check *Check `json:"check"`
	// SBOMID is the component list its scan made, and Documents those that
	// pipelines handed in.
	SBOMID    string     `json:"sbomId"`
	Documents []Document `json:"documents"`
	Base      Base       `json:"base"`

	environment string
}

// Base is what an image was built on.
type Base struct {
	// Name is the base image it names itself; Outdated that the registry
	// serves a newer build of it.
	Name     string `json:"name"`
	Outdated bool   `json:"outdated"`
	Error    string `json:"error"`
	// System is its operating system release, and Ends the day its updates
	// end or ended.
	System  string `json:"system"`
	Ends    string `json:"ends"`
	Retired bool   `json:"retired"`
	// ProposalID and Proposal are an open update proposal that would change
	// it.
	ProposalID string `json:"proposalId"`
	Proposal   string `json:"proposal"`
}

// Document is a component list a pipeline handed in.
type Document struct {
	ID         string    `json:"id"`
	SBOMID     string    `json:"sbomId"`
	Repository string    `json:"repository"`
	Digest     string    `json:"digest"`
	StackID    string    `json:"stackId"`
	Stack      string    `json:"stack"`
	Format     string    `json:"format"`
	Components int       `json:"components"`
	CreatedAt  time.Time `json:"createdAt"`
	CreatedBy  string    `json:"createdBy"`
}

func (m *Module) documents(ctx context.Context) ([]Document, error) {
	rows, err := m.DB.Query(ctx, `SELECT d.id::text,d.artifact_id::text,d.repository,d.digest,COALESCE(d.stack_id::text,''),COALESCE(s.name,''),d.format,a.components,d.created_at,d.created_by
 FROM supply_documents d JOIN vuln_artifacts a ON a.id=d.artifact_id LEFT JOIN stacks s ON s.id=d.stack_id ORDER BY d.created_at DESC,d.id LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Document, error) {
		var d Document
		err := r.Scan(&d.ID, &d.SBOMID, &d.Repository, &d.Digest, &d.StackID, &d.Stack, &d.Format, &d.Components, &d.CreatedAt, &d.CreatedBy)
		return d, err
	})
}

// release finds the release an operating system is, and whether it ended.
// "debian 12.5" is debian 12; "alpine 3.19.1" is alpine 3.19.
func (s Settings) release(system string, now time.Time) (ends string, retired bool) {
	system = strings.ToLower(strings.TrimSpace(system))
	for _, r := range s.Releases {
		if system == r.System || strings.HasPrefix(system, r.System+".") {
			return r.Ends, now.Format(time.DateOnly) > r.Ends
		}
	}
	return "", false
}

// images lists what runs on the Servers u may see.
func (m *Module) images(ctx context.Context, u platform.User) ([]ImageRow, error) {
	all, envs, err := m.Scope(ctx, u)
	if err != nil {
		return nil, err
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	_, trust, err := m.trust(ctx)
	if err != nil {
		return nil, err
	}
	documents, err := m.documents(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT i.reference,i.digests,i.environment_id::text,e.name,i.base,i.base_digest,i.base_now,i.base_error,
 COALESCE(a.id::text,''),COALESCE(a.os,''),COALESCE((SELECT array_agg(DISTINCT CASE WHEN l.project<>'' THEN l.project ELSE l.resource END) FROM vuln_links l WHERE l.artifact_id=a.id AND l.environment_id=i.environment_id AND l.kind='container'),'{}'),
 COALESCE(p.id::text,''),COALESCE(p.title,'')
 FROM supply_images i JOIN environments e ON e.id=i.environment_id
 LEFT JOIN LATERAL (SELECT a.id,a.os FROM vuln_artifacts a WHERE a.kind='image' AND a.identity=i.image_id ORDER BY a.created_at DESC LIMIT 1) a ON true
 LEFT JOIN LATERAL (SELECT p.id,p.title FROM updatebot_images b JOIN updatebot_proposals p ON p.id=b.proposal_id AND p.state='open'
  WHERE b.reference=i.reference OR (i.base<>'' AND b.kind='dockerfile' AND split_part(regexp_replace(b.reference,':[^/]*$',''),'@',1)=split_part(regexp_replace(i.base,':[^/]*$',''),'@',1)) ORDER BY p.created_at DESC LIMIT 1) p ON true
 WHERE $1 OR i.environment_id::text=ANY($2) ORDER BY i.reference,e.name`, all, envs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImageRow{}
	at := map[string]int{}
	for rows.Next() {
		var x ImageRow
		var digests, uses []string
		var server, was, now string
		if err = rows.Scan(&x.Reference, &digests, &x.environment, &server, &x.Base.Name, &was, &now, &x.Base.Error, &x.SBOMID, &x.Base.System, &uses, &x.Base.ProposalID, &x.Base.Proposal); err != nil {
			return nil, err
		}
		x.Digest = digestIn(digests, repositoryOf(x.Reference))
		key := x.Reference + "\x00" + x.Digest
		if x.Digest == "" {
			key += x.SBOMID + x.environment
		}
		i, ok := at[key]
		if !ok {
			x.Base.Outdated = was != "" && now != "" && was != now
			x.Base.Ends, x.Base.Retired = settings.release(x.Base.System, m.now())
			x.Documents = []Document{}
			for _, d := range documents {
				if x.Digest != "" && d.Digest == x.Digest {
					x.Documents = append(x.Documents, d)
				}
			}
			i, at[key] = len(out), len(out)
			out = append(out, x)
		}
		if !slices.Contains(out[i].Servers, server) {
			out[i].Servers = append(out[i].Servers, server)
		}
		for _, use := range uses {
			if len(out[i].Uses) < 10 && !slices.Contains(out[i].Uses, use) {
				out[i].Uses = append(out[i].Uses, use)
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	checks := map[string]Check{}
	found, err := m.DB.Query(ctx, `SELECT result FROM supply_checks WHERE trust=$1`, trust)
	if err != nil {
		return nil, err
	}
	results, err := pgx.CollectRows(found, pgx.RowTo[Check])
	if err != nil {
		return nil, err
	}
	for _, c := range results {
		checks[c.Repository+"@"+c.Digest] = c
	}
	for i := range out {
		if out[i].Uses == nil {
			out[i].Uses = []string{}
		}
		if c, ok := checks[repositoryOf(out[i].Reference)+"@"+out[i].Digest]; ok {
			out[i].Check = &c
		}
	}
	return out, nil
}

// refresh reads which images a Server's containers use.
func (m *Module) refresh(ctx context.Context, environment string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	list, err := m.Images(ctx, environment)
	if err != nil {
		return err
	}
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, i := range list {
		// Labels are whatever the image's publisher wrote.
		base, digest := i.Labels[labelBase], i.Labels[labelBaseDigest]
		if !imageref.Valid(base) {
			base = ""
		}
		if base == "" || !imageref.ValidDigest(digest) {
			digest = ""
		}
		if _, err = tx.Exec(ctx, `INSERT INTO supply_images(environment_id,image_id,reference,digests,base,base_digest,seen_at) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(environment_id,image_id,reference) DO UPDATE SET digests=EXCLUDED.digests,base=EXCLUDED.base,base_digest=EXCLUDED.base_digest,seen_at=EXCLUDED.seen_at`, environment, i.ID, i.Reference, i.Digests, base, digest, now); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM supply_images WHERE environment_id::text=$1 AND seen_at<$2`, environment, now); err != nil {
		return err
	}
	// An image that is gone is judged again when it comes back.
	if _, err = tx.Exec(ctx, `DELETE FROM supply_allowed a WHERE environment_id::text=$1 AND created_at<$2 AND NOT EXISTS(SELECT 1 FROM supply_images i WHERE i.environment_id=a.environment_id AND i.image_id=a.image_id)`, environment, now.Add(-24*time.Hour)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// bases asks registries which build of each base image they serve now.
func (m *Module) bases(ctx context.Context) error {
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT base,min(environment_id::text) FROM supply_images WHERE base<>'' AND base_digest<>'' GROUP BY base ORDER BY base LIMIT 500`)
	if err != nil {
		return err
	}
	type base struct{ Name, Environment string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[base])
	if err != nil {
		return err
	}
	for _, b := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name, tag, _ := imageref.Split(b.Name)
		digest, problem := "", ""
		err := m.asks(ctx, b.Environment, name, settings.PublicHosts)
		if err == nil {
			digest, err = m.Digest(ctx, b.Environment, imageref.Join(name, tag, ""))
		}
		if err != nil {
			problem = sentence(err)
		}
		if _, err = m.DB.Exec(ctx, `UPDATE supply_images SET base_now=$2,base_error=$3 WHERE base=$1`, b.Name, digest, problem); err != nil {
			return err
		}
	}
	return nil
}

// Run keeps the images, their checks and the statements current.
func (m *Module) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		m.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// perRound bounds the signature checks of one round.
const perRound = 50

// Tick does one round of Run.
func (m *Module) Tick(ctx context.Context) {
	servers, err := m.Servers(ctx)
	if err != nil {
		return
	}
	for _, id := range servers {
		if err = m.refresh(ctx, id); err != nil && ctx.Err() == nil {
			slog.InfoContext(ctx, "Supply chain: a Server's images could not be read", "environment_id", id, "error", err)
		}
	}
	if err = m.bases(ctx); err == nil {
		err = m.checkAll(ctx)
	}
	if err == nil {
		err = m.sendStarts(ctx, nil)
	}
	if err == nil {
		err = m.settle(ctx)
	}
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM supply_decisions WHERE at<$1`, m.now().AddDate(-1, 0, 0))
	}
	if err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "Supply chain: a round did not finish", "error", err)
	}
}

// checkAll checks the signatures of what runs, once something is trusted:
// before that, there is nothing to check them against.
func (m *Module) checkAll(ctx context.Context) error {
	trust, _, err := m.trust(ctx)
	if err != nil || len(trust.Keys)+len(trust.Authorities) == 0 {
		return err
	}
	list, err := m.images(ctx, platform.User{Role: "admin"})
	if err != nil {
		return err
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	done, down := 0, map[string]bool{}
	for _, i := range list {
		repository := repositoryOf(i.Reference)
		if i.Digest == "" || down[imageref.Host(repository)] || (i.Check != nil && i.Check.CheckedAt.After(m.now().Add(-time.Duration(settings.RecheckHours)*time.Hour))) {
			continue
		}
		if ctx.Err() != nil || done == perRound {
			return ctx.Err()
		}
		done++
		if _, err = m.checked(ctx, i.environment, repository, i.Digest, true); err != nil {
			// A registry that does not answer is left alone this round.
			down[imageref.Host(repository)] = true
			slog.InfoContext(ctx, "Supply chain: signatures could not be checked", "image", repository, "error", err)
		}
	}
	return nil
}
