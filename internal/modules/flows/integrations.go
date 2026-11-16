package flows

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
)

// Database, Object Storage and Send Email talk to their services with
// Core's own drivers: a node's credential slot names a Connection Resource
// of the workspace (postgresql, mysql, mssql, s3 or smtp), which Core opens
// for the run as the run's user, who needs use access to it. Its secrets
// reach only the driver; they are hidden in the run's records and output.
// Each node run's use is audited once (credential.use), and node runs that
// change something also write a flow.node.<operation> entry.

// BackupStorage lets the Object Storage node use S3 backup repositories;
// the backup policies module provides it.
type BackupStorage struct {
	// List lists the enabled S3 backup repositories.
	List func(ctx context.Context) ([]Choice, error)
	// Open opens one, by ID or name.
	Open func(ctx context.Context, ref string) (BackupBucket, error)
}

// BackupBucket is an opened S3 backup repository: a client for its whole
// bucket, and the prefix restic keeps the repository under (empty: the
// whole bucket).
type BackupBucket struct {
	Client   *s3.Client
	ID, Name string
	Prefix   string
}

// errNoResources is what nodes get when Core has no Connection Resources.
var errNoResources = errors.New("Connection Resources are not available")

// Resource opens the node's Connection Resource for slot, of one of
// kinds, as the run's user. The use is audited when the node run ends.
func (c *NodeCall) Resource(ctx context.Context, slot string, kinds ...string) (credentials.Resource, credentials.Use, error) {
	if c.r.m.Resources == nil {
		return credentials.Resource{}, credentials.Use{}, errNoResources
	}
	use, err := c.use(slot)
	if err != nil {
		return credentials.Resource{}, use, err
	}
	if c.creds != nil {
		c.creds.add(use)
	}
	res, err := c.r.m.Resources.Resource(ctx, use, kinds...)
	if err != nil {
		return res, use, err
	}
	c.r.addSecret(resourceSecrets(res.Values)...)
	return res, use, nil
}

// secretKeys are the fields of the built-in resource types that hold
// secrets.
var secretKeys = []string{"password", "secretAccessKey", "sessionToken", "clientSecret", "token"}

func resourceSecrets(v map[string]any) []string {
	var out []string
	for _, k := range secretKeys {
		if s, ok := v[k].(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// scrubSecrets removes secret values from a driver's message.
func scrubSecrets(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, s := range secrets {
		if len(s) >= 4 {
			msg = strings.ReplaceAll(msg, s, "[REDACTED]")
		}
	}
	if msg == err.Error() {
		return err
	}
	return errors.New(msg)
}

// integrationUser is whoever the run acts as, while they are active.
func (r *graphRun) integrationUser(ctx context.Context) (platform.User, error) {
	if r.m.DB == nil {
		return r.actor, nil
	}
	return r.runUser(ctx)
}

// mayCall reports whether u may call an operation of Core's API.
func (r *graphRun) mayCall(ctx context.Context, u platform.User, method, path string) bool {
	if r.m.WMI == nil {
		return u.Role == "admin"
	}
	return r.can(ctx, u, method, path)
}

// changed writes the flow.node.<op> audit entry of a node run that
// changed something.
func (r *graphRun) changed(ctx context.Context, c *NodeCall, op, resource string, err error, details map[string]any) {
	if r.m.DB == nil {
		return
	}
	outcome := "success"
	if details == nil {
		details = map[string]any{}
	}
	if err != nil {
		outcome = "failure"
		details["error"] = err.Error()
	}
	r.audit(context.WithoutCancel(ctx), c, r.actor, op, resource, outcome, approved{}, details)
}

// integrationHTTP is the client the integration nodes reach services
// with: never through a proxy or to metadata addresses, and without
// following redirects. dialer decides private networks (audit 2026-11
// M-4): only for resources an administrator saved, or the Flow settings'
// private hosts (graphRun.egressDialer).
func (m *Module) integrationHTTP(timeout time.Duration, dialer *net.Dialer) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// coreOptions are core node types whose parameters load their choices
// (ParamSpec.Load) from POST /api/flows/node-options.
type coreOptions interface {
	options(ctx context.Context, m *Module, u platform.User, in NodeOptionsInput) (NodeOptions, error)
}

// timeoutParam is a node's timeout parameter in seconds, within 1 and max.
func timeoutParam(n *Node, def, max int) time.Duration {
	t := def
	if f, ok := num(n.Parameters["timeout"]); ok {
		t = min(max, int(f))
		if t < 1 {
			t = 1
		}
	}
	return time.Duration(t) * time.Second
}

// testRoots are extra trusted certificates for the integration nodes'
// TLS, in tests.
var testRoots *x509.CertPool

// itemError names the item an error happened on when there are several.
func itemError(n, i int, err error) error {
	if n > 1 {
		return fmt.Errorf("item %d: %w", i, err)
	}
	return err
}
