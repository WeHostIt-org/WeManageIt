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

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/registries"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/supplychain"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
)

// supplyChainSources are the modules the supply chain reads.
type supplyChainSources struct {
	db         *pgxpool.Pool
	registries *registries.Module
	containers *containers.Module
	stacks     *stacks.Module
	vulns      *vulnerabilities.Module
	software   *software.Module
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
	m.Suppress = func(ctx context.Context, x supplychain.Suppression) (string, error) {
		return s.vulns.Suppress(ctx, x.Actor, x.Advisory, x.Package, x.Version, x.Artifact, x.Reason, x.Until)
	}
	m.Withdraw, m.Bypassed = s.vulns.Withdraw, vulnerabilities.Bypassed
	m.Audit = func(ctx context.Context, e platform.AuditEntry) error { return platform.WriteAudit(ctx, s.db, e) }

	// The rules come last, after Fleets', the vulnerability gate and
	// compliance: those may still pull the images.
	compose := s.stacks.Gate
	s.stacks.Gate = func(ctx context.Context, e environments.Environment, project string, run func(action string, out io.Writer) error, out io.Writer) error {
		if compose != nil {
			if err := compose(ctx, e, project, run, out); err != nil {
				return err
			}
		}
		return m.Gate(ctx, e, "stack "+project, func() ([]string, error) { return composeImages(run, out) }, out)
	}
	single := s.containers.Gate
	s.containers.Gate = func(ctx context.Context, e environments.Environment, container, image string, out io.Writer) error {
		if single != nil {
			if err := single(ctx, e, container, image, out); err != nil {
				return err
			}
		}
		return m.Gate(ctx, e, "container "+container, func() ([]string, error) { return []string{image}, nil }, out)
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
