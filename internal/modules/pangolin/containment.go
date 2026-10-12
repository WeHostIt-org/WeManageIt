package pangolin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

const containmentSchema = `CREATE TABLE IF NOT EXISTS pangolin_containments(exception_id text PRIMARY KEY,connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,
 resource_id integer NOT NULL,spec jsonb NOT NULL,prior jsonb,state text NOT NULL DEFAULT 'pending',detail text NOT NULL DEFAULT '',until timestamptz,applied_at timestamptz,released_at timestamptz);`

// ContainmentSpec restricts a Pangolin resource while a vulnerability is
// mitigated: block blocks all access; sign-in requires Pangolin sign-in,
// limited to RoleIDs when given.
type ContainmentSpec struct {
	ConnectionID string `json:"connectionId"`
	ResourceID   int    `json:"resourceId"`
	Restriction  string `json:"restriction"`
	RoleIDs      []int  `json:"roleIds"`
}

// Containment is a restriction's state: pending, applied, released or
// failed, with the policy it replaced.
type Containment struct {
	ExceptionID  string          `json:"exceptionId"`
	ConnectionID string          `json:"connectionId"`
	ResourceID   int             `json:"resourceId"`
	Spec         ContainmentSpec `json:"spec"`
	Prior        *Prior          `json:"prior"`
	State        string          `json:"state"`
	Detail       string          `json:"detail"`
	Until        *time.Time      `json:"until"`
	AppliedAt    *time.Time      `json:"appliedAt"`
	ReleasedAt   *time.Time      `json:"releasedAt"`
}

func parseContainment(raw json.RawMessage) (ContainmentSpec, error) {
	var spec ContainmentSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return spec, errors.New("The containment is not valid")
	}
	switch {
	case spec.ConnectionID == "" || spec.ResourceID <= 0:
		return spec, errors.New("Choose the Pangolin connection and resource to restrict")
	case spec.Restriction != "block" && spec.Restriction != "sign-in":
		return spec, errors.New("Restrict by blocking access or by requiring Pangolin sign-in")
	case spec.Restriction == "block" && len(spec.RoleIDs) > 0:
		return spec, errors.New("Blocking access takes no roles")
	}
	slices.Sort(spec.RoleIDs)
	return spec, nil
}

// ValidateContainment checks a containment before it is requested: the
// resource exists, and no source that WeManageIt cannot hold back (Compose
// labels, which the connector reapplies) configures it.
func (m *Module) ValidateContainment(ctx context.Context, raw json.RawMessage) error {
	spec, err := parseContainment(raw)
	if err != nil {
		return err
	}
	inv, err := m.Inventory(ctx, spec.ConnectionID)
	if err != nil {
		return err
	}
	found := false
	for _, r := range inv.Resources {
		found = found || r.ResourceID == spec.ResourceID
	}
	if !found {
		return errors.New("The Pangolin resource is not in the connection's inventory; import it first")
	}
	managed, err := m.managed(ctx, spec.ConnectionID, "")
	if err != nil {
		return err
	}
	if x, owned := managed["resource:"+strconv.Itoa(spec.ResourceID)]; owned && x.Owner == "labels" {
		return fmt.Errorf("The resource is configured by %s, which Pangolin's connector reapplies; restrict it in the labels instead", describeOwner(x))
	}
	if id, _, contained := m.containedBy(ctx, spec.ConnectionID, spec.ResourceID); contained {
		return fmt.Errorf("The resource is already contained by mitigation %s", id)
	}
	return nil
}

// Contain applies a containment for an approved mitigation: it records the
// resource's access policy, restricts it and reads it back.
func (m *Module) Contain(ctx context.Context, exceptionID string, raw json.RawMessage, until time.Time) error {
	spec, err := parseContainment(raw)
	if err != nil {
		return err
	}
	if err = m.ValidateContainment(ctx, raw); err != nil {
		return err
	}
	c, conn, err := m.Connect(ctx, spec.ConnectionID)
	if err != nil {
		return err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	res, roles, err := m.live(ctx, c, p, spec.ResourceID)
	if err != nil {
		return Explain("Reading the resource", err)
	}
	prior := Prior{SSO: res.SSO, BlockAccess: res.BlockAccess, RoleIDs: roles}
	rawPrior, _ := json.Marshal(prior)
	rawSpec, _ := json.Marshal(spec)
	if _, err = m.DB.Exec(ctx, `INSERT INTO pangolin_containments(exception_id,connection_id,resource_id,spec,prior,state,until) VALUES($1,$2,$3,$4,$5,'pending',$6)
 ON CONFLICT(exception_id) DO UPDATE SET spec=EXCLUDED.spec,prior=EXCLUDED.prior,state='pending',until=EXCLUDED.until,detail=''`, exceptionID, spec.ConnectionID, spec.ResourceID, rawSpec, rawPrior, until); err != nil {
		return err
	}
	fail := func(err error) error {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_containments SET state='failed',detail=$2 WHERE exception_id=$1`, exceptionID, err.Error())
		return err
	}
	base := fmt.Sprintf("/%s/%d", p.Resources(), spec.ResourceID)
	if spec.Restriction == "block" {
		err = c.Do(ctx, "POST", base, map[string]any{"blockAccess": true}, nil)
	} else {
		err = c.Do(ctx, "POST", base, map[string]any{"sso": true, "blockAccess": false}, nil)
		if err == nil && len(spec.RoleIDs) > 0 {
			err = c.Do(ctx, "POST", base+"/roles", map[string]any{"roleIds": spec.RoleIDs}, nil)
		}
	}
	if err != nil {
		return fail(Explain("Restricting the resource", err))
	}
	after, afterRoles, err := m.live(ctx, c, p, spec.ResourceID)
	switch {
	case err != nil:
		return fail(err)
	case spec.Restriction == "block" && !after.BlockAccess,
		spec.Restriction == "sign-in" && !after.SSO,
		spec.Restriction == "sign-in" && len(spec.RoleIDs) > 0 && !slices.Equal(afterRoles, spec.RoleIDs):
		return fail(errors.New("Pangolin did not keep the restriction"))
	}
	if _, err = m.DB.Exec(ctx, `UPDATE pangolin_containments SET state='applied',applied_at=now(),detail='' WHERE exception_id=$1`, exceptionID); err != nil {
		return err
	}
	return m.sync(ctx, c, conn)
}

// Uncontain restores the policy a containment replaced, once its
// mitigation ends. It does nothing for containments not applied.
func (m *Module) Uncontain(ctx context.Context, exceptionID, reason string) error {
	var connID string
	var resourceID int
	var rawPrior []byte
	var state string
	if err := m.DB.QueryRow(ctx, `SELECT connection_id::text,resource_id,prior,state FROM pangolin_containments WHERE exception_id=$1`, exceptionID).Scan(&connID, &resourceID, &rawPrior, &state); err != nil || state != "applied" {
		return nil
	}
	var prior Prior
	_ = json.Unmarshal(rawPrior, &prior)
	c, conn, err := m.Connect(ctx, connID)
	if err != nil {
		return err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("/%s/%d", p.Resources(), resourceID)
	if err = c.Do(ctx, "POST", base, map[string]any{"sso": prior.SSO, "blockAccess": prior.BlockAccess}, nil); err == nil {
		roles := prior.RoleIDs
		if roles == nil {
			roles = []int{}
		}
		err = c.Do(ctx, "POST", base+"/roles", map[string]any{"roleIds": roles}, nil)
	}
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_containments SET detail=$2 WHERE exception_id=$1`, exceptionID, "Could not restore: "+err.Error())
		return Explain("Restoring the resource", err)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE pangolin_containments SET state='released',released_at=now(),detail=$2 WHERE exception_id=$1`, exceptionID, "Restored: "+reason); err != nil {
		return err
	}
	return m.sync(ctx, c, conn)
}

// containedBy reports the mitigation containing a resource, if any.
func (m *Module) containedBy(ctx context.Context, connectionID string, resourceID int) (string, *time.Time, bool) {
	var id string
	var until *time.Time
	if m.DB.QueryRow(ctx, `SELECT exception_id,until FROM pangolin_containments WHERE connection_id::text=$1 AND resource_id=$2 AND state='applied'`, connectionID, resourceID).Scan(&id, &until) != nil {
		return "", nil, false
	}
	return id, until, true
}

// containedMessage explains why a contained resource is left alone.
func containedMessage(id string, until *time.Time) string {
	s := "it is contained by vulnerability mitigation " + id
	if until != nil {
		s += " until " + until.UTC().Format("2006-01-02 15:04 UTC")
	}
	return s + "; its access returns to what it was when the mitigation ends"
}

func (m *Module) containmentsList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.Containments(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load containments")
		return
	}
	platform.JSON(w, 200, out)
}

// Containments lists a connection's containments.
func (m *Module) Containments(ctx context.Context, connectionID string) ([]Containment, error) {
	rows, err := m.DB.Query(ctx, `SELECT exception_id,connection_id::text,resource_id,spec,prior,state,detail,until,applied_at,released_at FROM pangolin_containments WHERE connection_id::text=$1 ORDER BY applied_at DESC NULLS LAST`, connectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Containment{}
	for rows.Next() {
		var x Containment
		var spec, prior []byte
		if err := rows.Scan(&x.ExceptionID, &x.ConnectionID, &x.ResourceID, &spec, &prior, &x.State, &x.Detail, &x.Until, &x.AppliedAt, &x.ReleasedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(spec, &x.Spec)
		if prior != nil {
			x.Prior = &Prior{}
			_ = json.Unmarshal(prior, x.Prior)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
