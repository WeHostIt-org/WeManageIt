package versions

import (
	"context"
	"os"
	"time"

	"wemanageit/internal/selfupgrade"
)

// ValkeyNotice is shown to administrators after an in-app upgrade added
// Valkey to a Compose install: Core runs with it, but the Compose file does
// not have the valkey service yet, so the next `docker compose up` would
// recreate Core without Valkey and it would not start. It stays until Core
// is recreated from a file that has the service (which drops the variable
// the upgrade set).
type ValkeyNotice struct {
	// Container is the Valkey container the upgrade added.
	Container string `json:"container"`
	// File is the Compose file Core was started from, when known.
	File string `json:"file"`
	// Service is the valkey service to add under services:, as in the
	// shipped compose.yaml.
	Service string `json:"service"`
}

// valkeyNotice reads whether the notice applies to this Core.
func (m *Module) valkeyNotice(ctx context.Context) *ValkeyNotice {
	container := os.Getenv(selfupgrade.ValkeyMarker)
	if container == "" {
		return nil
	}
	n := &ValkeyNotice{Container: container, Service: ValkeyComposeService}
	if id := selfupgrade.OwnContainer(); id != "" {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if e, err := m.localEngine(ctx); err == nil {
			defer e.Close()
			if c, err := selfupgrade.InspectCore(ctx, e, id); err == nil {
				n.File = c.Labels["com.docker.compose.project.config_files"]
			}
		}
	}
	return n
}

// valkeyPreflight says what an in-app upgrade of Core adds for Valkey: a
// sentence for the confirmation when it adds a container, or an error when
// it cannot and the upgrade must not start.
func valkeyPreflight(c selfupgrade.Core) (string, error) {
	p, err := selfupgrade.PlanValkey(c)
	if err != nil || p == nil {
		return "", err
	}
	return "This upgrade also adds a Valkey container, " + p.Container + ", which Core requires from this version: on " + p.Networks[0] +
		", memory only, with a generated password in the volume " + p.Volume + " and no published port. No data is moved.", nil
}

// ValkeyComposeService is the shipped compose.yaml's valkey service (a test
// keeps them the same).
const ValkeyComposeService = `  valkey:
    # Valkey: Core's cache of each Server's last known state (containers,
    # images, volumes, networks, host facts) and its change signals
    # (docs/CACHE.md). Required. Memory only, with no persistence (Core
    # refills the cache from the Servers), a password, and no published
    # port: only Core reaches it, on this project's network.
    image: ` + selfupgrade.ValkeyImage + `
    restart: unless-stopped
    # The password goes into a config file on a tmpfs, not on the command
    # line; the image's entrypoint then runs Valkey as its valkey user.
    command: ["sh", "-c", "umask 077 && printf 'requirepass \"%s\"\\n' \"$$(cat /run/secrets/valkey_password)\" > /run/valkey/valkey.conf && chown valkey:valkey /run/valkey/valkey.conf && exec docker-entrypoint.sh valkey-server /run/valkey/valkey.conf --save '' --appendonly no --maxmemory ${VALKEY_MEMORY:-256mb} --maxmemory-policy noeviction"]
    secrets:
      - valkey_password
    tmpfs:
      - /run/valkey:size=64k,mode=0755
    security_opt:
      - no-new-privileges:true
    cap_drop:
      - ALL
    cap_add:
      - CHOWN
      - DAC_OVERRIDE
      - SETGID
      - SETUID
    healthcheck:
      test: ["CMD-SHELL", "REDISCLI_AUTH=\"$$(cat /run/secrets/valkey_password)\" valkey-cli ping | grep -q PONG"]
      interval: 5s
      timeout: 5s
      retries: 15
`
