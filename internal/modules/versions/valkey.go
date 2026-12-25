package versions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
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
	// AcknowledgedUntil is when the header shows the notice again to the
	// administrator who asks, after they acknowledged it; null when it is
	// shown now. Versions always shows it.
	AcknowledgedUntil *time.Time `json:"acknowledgedUntil"`
}

// valkeyAckSchema keeps each administrator's own acknowledgement.
const valkeyAckSchema = `CREATE TABLE IF NOT EXISTS version_valkey_acks(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,acknowledged_at timestamptz NOT NULL);`

// valkeyAckFor is how long an acknowledged notice stays out of the header.
const valkeyAckFor = 7 * 24 * time.Hour

// valkeyAcknowledged is when the person's acknowledgement ends, or nil when
// they have none that still holds.
func (m *Module) valkeyAcknowledged(ctx context.Context, userID string) (*time.Time, error) {
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT acknowledged_at FROM version_valkey_acks WHERE user_id::text=$1`, userID).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if until := at.Add(valkeyAckFor); until.After(m.now()) {
		return &until, nil
	}
	return nil, nil
}

// ValkeyAcknowledged is the answer to an acknowledgement.
type ValkeyAcknowledged struct {
	AcknowledgedUntil time.Time `json:"acknowledgedUntil"`
}

// acknowledgeValkey puts the notice out of the caller's header for seven
// days, in every browser they use. Other administrators still see it.
func (m *Module) acknowledgeValkey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if os.Getenv(selfupgrade.ValkeyMarker) == "" {
		platform.Error(w, 404, "There is no notice to acknowledge")
		return
	}
	now := m.now()
	saved, err := m.DB.Exec(r.Context(), `INSERT INTO version_valkey_acks(user_id,acknowledged_at) SELECT id,$2 FROM users WHERE id::text=$1
 ON CONFLICT(user_id) DO UPDATE SET acknowledged_at=EXCLUDED.acknowledged_at`, platform.CurrentUser(r).ID, now)
	if err != nil {
		platform.Error(w, 500, "Could not save the acknowledgement")
		return
	}
	if saved.RowsAffected() == 0 {
		platform.Error(w, 409, "Only an account can acknowledge the notice")
		return
	}
	platform.JSON(w, 200, ValkeyAcknowledged{AcknowledgedUntil: now.Add(valkeyAckFor)})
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
