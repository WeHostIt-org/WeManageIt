package work

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/probe"
)

// Guards of imports (WK8 review): transfer slots, cancellation of a
// running read or run, the sweeper that drops tokens and stored source
// data, and the address guard of the GitLab reader.

// schemaV14 adds an import's lease (its running owner) and private address
// choice, the import retention and plugin panel grants of Work Settings,
// and each project's plugin panel switch.
const schemaV14 = `
ALTER TABLE work_import_jobs ADD COLUMN lease text NOT NULL DEFAULT '';
ALTER TABLE work_import_jobs ADD COLUMN allow_private boolean NOT NULL DEFAULT false;
ALTER TABLE work_settings ADD COLUMN import_keep_days integer NOT NULL DEFAULT 14 CHECK(import_keep_days BETWEEN 1 AND 365);
ALTER TABLE work_settings ADD COLUMN panel_plugins text[] NOT NULL DEFAULT '{}';
ALTER TABLE work_projects ADD COLUMN plugin_panels text NOT NULL DEFAULT 'default' CHECK(plugin_panels IN ('default','on','off'));`

const indexesV14 = `INSERT INTO module_migrations VALUES('work',14);`

const (
	// importParseTime bounds reading one uploaded export.
	importParseTime = 5 * time.Minute
	// importTokenIdle is how long a GitLab token is kept on a job nobody
	// moves.
	importTokenIdle = 24 * time.Hour
	// importColumns caps the columns of a CSV export.
	importColumns = 1000
)

// importSlots bounds the exports read at once on this Core (uploads and
// GitLab reads), and importDownloads the attachments copied at once.
var (
	importSlots     = make(chan struct{}, 2)
	importDownloads = make(chan struct{}, 2)
	// importCancels holds the cancel of each read or run on this Core.
	importCancels sync.Map
)

// takeSlot takes a slot of sem, waiting at most wait; release gives it
// back.
func takeSlot(ctx context.Context, sem chan struct{}, wait time.Duration) (release func(), err error) {
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case sem <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-sem }) }, nil
	case <-t.C:
		return nil, refuse(429, "Too many imports are being read or copied right now; try again shortly")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// watchJob registers the cancel of a job's work on this Core.
func watchJob(id string, cancel context.CancelFunc) func() {
	importCancels.Store(id, cancel)
	return func() { importCancels.Delete(id) }
}

// stopJob cancels a job's work when it runs on this Core; others stop at
// their next heartbeat, when they find their lease gone.
func stopJob(id string) {
	if c, ok := importCancels.Load(id); ok {
		c.(context.CancelFunc)()
	}
}

// sweepImports fails jobs whose Core stopped (no heartbeat), drops tokens
// of jobs that ended or sat idle, and drops stored source data after the
// days Work Settings keep it. Issues made stay.
func (m *Module) sweepImports(ctx context.Context) {
	if _, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET state='failed',secret='',lease='',updated_at=now(),
 message='The import stopped before it finished (Core stopped or lost it); run it again to continue where it stopped.'
 WHERE state IN ('running','fetching') AND updated_at<now()-make_interval(secs=>$1)`, importStale.Seconds()); err != nil {
		slog.Warn("work: failing stopped imports failed", "error", err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET secret='' WHERE secret<>'' AND (state IN ('done','failed','cancelled') OR updated_at<now()-make_interval(secs=>$1))`,
		importTokenIdle.Seconds()); err != nil {
		slog.Warn("work: dropping import tokens failed", "error", err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE work_import_jobs j SET data=NULL WHERE data IS NOT NULL AND state NOT IN ('running','fetching')
 AND updated_at<now()-make_interval(days=>COALESCE((SELECT s.import_keep_days FROM work_settings s WHERE s.tenant_id=j.tenant_id),14))`); err != nil {
		slog.Warn("work: dropping old import data failed", "error", err)
	}
}

// importDialLoopback lets tests reach a fake GitLab on this machine; it is
// never set outside tests.
var importDialLoopback = false

var errImportAddress = errors.New("this address is not allowed for imports")

// importAddressAllowed refuses what an import must never reach: cloud
// metadata, loopback, link-local, unspecified and multicast addresses,
// and this Core's own addresses; private ranges only when the
// administrator allowed a private address for the import.
func importAddressAllowed(ip netip.Addr, allowPrivate bool) bool {
	ip = ip.Unmap()
	if probe.IsMetadata(ip) || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.IsLoopback() {
		return importDialLoopback
	}
	if ownAddress(ip) {
		return false
	}
	if probe.IsPrivate(ip) && !allowPrivate {
		return false
	}
	return true
}

// ownAddress says an address is one of this machine's.
func ownAddress(ip netip.Addr) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true // fail closed
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if x, ok := netip.AddrFromSlice(n.IP); ok && x.Unmap() == ip {
				return true
			}
		}
	}
	return false
}

// importDialer checks the address actually dialled, after name resolution.
func importDialer(allowPrivate bool) *net.Dialer {
	return netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
		if strings.HasPrefix(network, "unix") {
			return errImportAddress
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || !importAddressAllowed(ip, allowPrivate) {
			return errImportAddress
		}
		return nil
	}})
}

// pluginIDPattern is a plugin's ID, as manifests name them.
var pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,99}$`)
