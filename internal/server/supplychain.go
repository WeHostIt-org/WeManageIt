package server

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/registries"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/supplychain"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
)

// supplyChainSources are the modules the supply chain reads.
type supplyChainSources struct {
	permits      func(ctx context.Context, userID, grant string) bool
	environments *environments.Module
	db           *pgxpool.Pool
	registries   *registries.Module
	containers   *containers.Module
	stacks       *stacks.Module
	swarm        *swarm.Module
	kubernetes   *kubernetes.Module
	vulns        *vulnerabilities.Module
	software     *software.Module
}

func (s supplyChainSources) wire(m *supplychain.Module) {
	m.Scope, m.Software, m.SaveSBOM = s.vulns.ServerScope, s.software, s.vulns.SaveSBOM
	m.Content, m.Missing = s.registries.Content, registries.ErrMissing
	m.Configured, m.Digest = s.registries.Configured, s.registries.RemoteDigest
	m.Images = s.containers.ImagesInUse
	m.Inspect = func(ctx context.Context, e environments.Environment, ref string) (containers.UsedImage, error) {
		return s.containers.InspectImage(ctx, e.ID, ref)
	}
	m.Servers = func(ctx context.Context) ([]string, error) {
		rows, err := s.db.Query(ctx, `SELECT id::text FROM environments ORDER BY name`)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	m.StackNames = func(ctx context.Context, stackID, repository string) (found bool, err error) {
		err = s.stacks.Definitions(ctx, func(id, _, _, definition string) {
			if id != stackID {
				return
			}
			pins, _, _ := imageref.Find("compose.yaml", definition)
			for _, p := range pins {
				name, _, _ := imageref.Split(p.Reference)
				found = found || imageref.Full(name) == repository
			}
		})
		return found, err
	}
	m.Permits = s.permits
	m.Suppress = func(ctx context.Context, x supplychain.Suppression) (string, error) {
		return s.vulns.Suppress(ctx, x.Actor, x.Advisory, x.Package, x.Version, x.Artifact, x.Reason, x.Until)
	}
	m.Withdraw, m.Bypassed = s.vulns.Withdraw, vulnerabilities.Bypassed
	m.Audit = func(ctx context.Context, e platform.AuditEntry) error { return platform.WriteAudit(ctx, s.db, e) }

	// The rules come last, after Fleets', the vulnerability gate and
	// compliance: those may still pull the images.
	s.stacks.Admit = func(ctx context.Context, e environments.Environment, project, action string, run func(action string, out io.Writer) error, out io.Writer) (func(context.Context, io.Writer) error, error) {
		on, err := m.Enforced(ctx)
		if err != nil || !on {
			return nil, err
		}
		// What a start brings up exists already, whatever its tags name now.
		before, listErr := s.containers.ProjectContainers(ctx, e.ID, project)
		checked, err := m.Gate(ctx, e, "stack "+project, func() ([]supplychain.Candidate, error) {
			list := []supplychain.Candidate{}
			if action == "start" {
				for _, c := range before {
					list = append(list, supplychain.Candidate{Reference: c.Reference, ID: c.ImageID})
				}
				return list, listErr
			}
			refs, err := composeImages(run, out)
			for _, ref := range refs {
				list = append(list, supplychain.Candidate{Reference: ref})
			}
			return list, err
		}, out)
		if err != nil || !checked.Hold() || action == "start" {
			return nil, err
		}
		if listErr != nil {
			return nil, fmt.Errorf("the Stack's containers could not be listed: %w", listErr)
		}
		return func(ctx context.Context, out io.Writer) error {
			return s.containers.HoldProject(ctx, e.ID, project, before, checked, out)
		}, nil
	}
	// Clusters pull images themselves, so what a registry serves is checked.
	// A Swarm service is then held to the digest; Kubernetes keeps what
	// people wrote, so they have to write it.
	s.swarm.Enforced = m.Enforced
	s.swarm.Admit = func(ctx context.Context, managerID, swarmID, subject string, images []string, out io.Writer) (map[string]string, error) {
		env, _, err := s.environments.Get(ctx, managerID)
		if err != nil {
			return nil, err
		}
		// A rule for any of the Swarm's managers is a rule for the Swarm.
		rows, err := s.db.Query(ctx, `SELECT environment_id::text FROM swarm_managers WHERE swarm_id::text=$1`, swarmID)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		return m.GateRemote(ctx, env, ids, subject, images, false, out)
	}
	s.kubernetes.Admit = func(ctx context.Context, id, subject string, images []string) error {
		env, _, err := s.environments.Get(ctx, id)
		if err != nil {
			return err
		}
		_, err = m.GateRemote(ctx, env, nil, subject, images, true, io.Discard)
		return err
	}
	s.containers.Admit = func(ctx context.Context, e environments.Environment, container, image string, out io.Writer) (string, error) {
		checked, err := m.Gate(ctx, e, "container "+container, func() ([]supplychain.Candidate, error) {
			return []supplychain.Candidate{{Reference: image}}, nil
		}, out)
		return checked[image], err
	}
}

// composeImages pulls a Compose project's images and lists them.
func composeImages(run func(action string, out io.Writer) error, out io.Writer) ([]string, error) {
	if err := run("pull", out); err != nil {
		return nil, fmt.Errorf("could not pull the images first: %w", err)
	}
	var listed bytes.Buffer
	if err := run("images", &listed); err != nil {
		return nil, fmt.Errorf("could not list the images (upgrade the agent?): %w", err)
	}
	refs := []string{}
	for s := bufio.NewScanner(&listed); s.Scan(); {
		if line := strings.TrimSpace(s.Text()); line != "" && !strings.HasPrefix(line, "Running Compose") && !strings.Contains(line, " ") {
			refs = append(refs, line)
		}
	}
	return refs, nil
}
