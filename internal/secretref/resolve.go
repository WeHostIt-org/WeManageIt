package secretref

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
)

// Unseal, when set, unseals a managed OpenBao (the add-on installation
// named by Backend.Managed) and reports whether it is now unsealed. A read
// that finds the add-on sealed asks once, then tries again.
var Unseal func(ctx context.Context, installation string) bool

// Backoff is the wait before each retry of a temporary failure.
var Backoff = []time.Duration{time.Second, 3 * time.Second}

// ErrNoBackend is returned when no OpenBao or Vault backend is the default.
var ErrNoBackend = errors.New("There is no default OpenBao backend; install the OpenBao add-on or mark an OpenBao or Vault backend as default under Integrations › Secret backends")

// Info is the default backend as people may see it: never its
// credential.
type Info struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Address    string            `json:"address"`
	Managed    bool              `json:"managed"`
	Workspaces []string          `json:"workspaces"`
	Prefixes   map[string]string `json:"prefixes"`
}

type row struct {
	Info
	backend Backend
	sealed  string
	isDef   bool
}

// load reads the default backend: the one marked as default, else the
// OpenBao add-on's, else the only OpenBao or Vault backend.
func load(ctx context.Context, db *pgxpool.Pool) (row, error) {
	rows, err := db.Query(ctx, `SELECT id::text,name,kind,config,secret,workspaces::text[],prefixes,managed,is_default,version FROM secret_backends
 WHERE kind IN ('openbao','vault') ORDER BY is_default DESC,(managed<>'') DESC,name`)
	if err != nil {
		return row{}, errors.New("Could not load the secret backends")
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		var config, prefixes []byte
		err := r.Scan(&x.ID, &x.Name, &x.Kind, &config, &x.sealed, &x.Workspaces, &prefixes, &x.backend.Managed, &x.isDef, &x.backend.Version)
		var c struct {
			Address   string `json:"address"`
			Namespace string `json:"namespace"`
			RoleID    string `json:"roleId"`
			CACert    string `json:"caCert"`
		}
		_ = json.Unmarshal(config, &c)
		_ = json.Unmarshal(prefixes, &x.Prefixes)
		x.Address, x.Managed = c.Address, x.backend.Managed != ""
		x.backend.ID, x.backend.Name, x.backend.Address, x.backend.Namespace, x.backend.RoleID, x.backend.CACert = x.ID, x.Name, c.Address, c.Namespace, c.RoleID, c.CACert
		if x.Workspaces == nil {
			x.Workspaces = []string{}
		}
		if x.Prefixes == nil {
			x.Prefixes = map[string]string{}
		}
		return x, err
	})
	if err != nil {
		return row{}, errors.New("Could not read the secret backends")
	}
	switch {
	case len(list) == 0:
		return row{}, ErrNoBackend
	case list[0].isDef || list[0].Managed || len(list) == 1:
		return list[0], nil
	}
	return row{}, errors.New("Several OpenBao and Vault backends exist; mark one as default under Integrations › Secret backends")
}

// Default describes the default backend.
func Default(ctx context.Context, db *pgxpool.Pool) (Info, error) {
	r, err := load(ctx, db)
	return r.Info, err
}

// Open is a client for the default backend.
func Open(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Client, Info, error) {
	r, err := load(ctx, db)
	if err != nil {
		return nil, Info{}, err
	}
	if r.backend.Credential, err = vault.Open(r.sealed); err != nil {
		return nil, Info{}, fmt.Errorf("Could not decrypt the credentials of backend %s", r.Name)
	}
	c, err := NewClient(r.backend, nil)
	return c, r.Info, err
}

// Allowed checks that a workspace may read a reference: instance
// administrators acting as themselves may read any; others need the
// default backend to list their workspace and, when it gives the
// workspace a path prefix, the reference to fall under it.
func Allowed(ctx context.Context, db *pgxpool.Pool, admin bool, workspace, reference string) error {
	ref, err := Parse(reference)
	if err != nil {
		return err
	}
	if admin {
		return nil
	}
	info, err := Default(ctx, db)
	if err != nil {
		return err
	}
	if !slices.Contains(info.Workspaces, workspace) {
		return fmt.Errorf("This workspace may not read from OpenBao (%s); ask an administrator to allow it", info.Name)
	}
	if prefix := strings.Trim(info.Prefixes[workspace], "/"); prefix != "" && ref.Location() != prefix && !strings.HasPrefix(ref.Location(), prefix+"/") {
		return fmt.Errorf("This workspace may read only references under bao://%s/", prefix)
	}
	return nil
}

// retry runs fn, again after each Backoff while it fails temporarily, and
// once more after unsealing a sealed add-on.
func retry[T any](ctx context.Context, c *Client, fn func() (T, error)) (T, error) {
	unsealed := false
	for attempt := 0; ; attempt++ {
		v, err := fn()
		var e *Error
		if err == nil || !errors.As(err, &e) {
			return v, err
		}
		if e.Sealed && !unsealed && c.B.Managed != "" && Unseal != nil {
			unsealed = true
			if Unseal(ctx, c.B.Managed) {
				continue
			}
		}
		if !e.Temporary || attempt >= len(Backoff) {
			return v, err
		}
		select {
		case <-ctx.Done():
			return v, err
		case <-time.After(Backoff[attempt]):
		}
	}
}

// Resolve reads references from the default backend, each secret once,
// and returns their values by reference as given. Any failure fails the
// whole resolve, naming the reference's location (never a value).
func Resolve(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, references []string) (map[string]string, error) {
	out := map[string]string{}
	if len(references) == 0 {
		return out, nil
	}
	parsed := map[string]Ref{}
	for _, s := range references {
		r, err := Parse(s)
		if err != nil {
			return nil, err
		}
		parsed[s] = r
	}
	c, _, err := Open(ctx, db, vault)
	if err != nil {
		return nil, err
	}
	secrets := map[string]map[string]any{}
	for s, r := range parsed {
		data, ok := secrets[r.Location()]
		if !ok {
			data, err = retry(ctx, c, func() (map[string]any, error) {
				d, _, err := c.Read(ctx, r.Mount, r.Path)
				return d, err
			})
			if err != nil {
				return nil, err
			}
			secrets[r.Location()] = data
		}
		v, ok := Value(data, r.Key)
		if !ok {
			return nil, &Error{Backend: c.B.Name, Reason: fmt.Sprintf("the secret %s has no key %s", r.Location(), r.Key), Managed: c.B.Managed != ""}
		}
		out[s] = v
	}
	return out, nil
}

// TestResult is a resolve test's answer: never the value.
type TestResult struct {
	OK           bool      `json:"ok"`
	Message      string    `json:"message"`
	Reference    string    `json:"reference,omitempty"`
	Backend      string    `json:"backend,omitempty"`
	Version      int       `json:"version,omitempty"`
	UpdatedAt    time.Time `json:"updatedAt,omitzero"`
	Milliseconds int64     `json:"milliseconds"`
}

// Test resolves one reference and says whether it worked, with the
// secret's version and when it was written, never its value.
func Test(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, reference string) TestResult {
	start := time.Now()
	out := TestResult{}
	finish := func(err error) TestResult {
		out.Milliseconds = time.Since(start).Milliseconds()
		if err != nil {
			out.OK, out.Message = false, err.Error()
		}
		return out
	}
	ref, err := Parse(reference)
	if err != nil {
		return finish(err)
	}
	out.Reference = ref.String()
	c, info, err := Open(ctx, db, vault)
	if err != nil {
		return finish(err)
	}
	out.Backend = info.Name
	type read struct {
		data map[string]any
		meta Meta
	}
	got, err := retry(ctx, c, func() (read, error) {
		d, m, err := c.Read(ctx, ref.Mount, ref.Path)
		return read{d, m}, err
	})
	if err != nil {
		return finish(err)
	}
	if _, ok := Value(got.data, ref.Key); !ok {
		return finish(&Error{Backend: c.B.Name, Reason: fmt.Sprintf("the secret %s has no key %s", ref.Location(), ref.Key)})
	}
	out.OK, out.Message, out.Version, out.UpdatedAt = true, "Resolved", got.meta.Version, got.meta.UpdatedAt
	return finish(nil)
}

// Collect returns the references among values, without duplicates.
func Collect(values ...string) []string {
	out := []string{}
	for _, v := range values {
		if Is(v) && !slices.Contains(out, strings.TrimSpace(v)) {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}
