package secrets

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

// What a Flow may do with a secret: name it, and ask for the rotation its
// policy describes. It never gets the value, and a rotation waits for an
// administrator unless the secret's policy says it runs by itself.

// SecretReference is how a Flow, an Action or a binding names a secret.
type SecretReference struct {
	Name string `json:"name"`
	// Reference is what to write where a value is expected.
	Reference string `json:"reference"`
}

// AskedRotation is a rotation that was started or waits.
type AskedRotation struct {
	RunID string `json:"runId"`
	Name  string `json:"name"`
	State string `json:"state"` // awaiting_approval or running
}

func (m *Module) registerFlows(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-references/{name}", m.reference)
	mux.HandleFunc("POST /api/secret-references/{name}/rotate", m.askRotation)
}

// named is the secret with this name in Shared Configuration, for an
// administrator or somebody with one of the rights over it. Others cannot
// tell a missing secret from one they may not use.
func (m *Module) named(w http.ResponseWriter, r *http.Request, rights ...string) (x Secret, ok bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if u.ID == "" || tenant.Of(ctx) != tenant.Platform || platform.RaisedWithoutGrant(ctx) {
		platform.Error(w, 403, "This needs a user of the platform")
		return x, false
	}
	name := r.PathValue("name")
	if !sharedvalues.ValidName(name) {
		platform.Error(w, 400, "Give the name of a secret")
		return x, false
	}
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM secret_inventory WHERE source='shared' AND ref=$1 AND gone_at IS NULL`, name).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 500, "Could not load the secret")
		return x, false
	}
	may := id != "" && u.Role == "admin"
	for _, right := range rights {
		may = may || id != "" && m.holds(ctx, u.ID, id, right)
	}
	if !may {
		platform.Error(w, 404, "Secret not found, or you have no right to it")
		return x, false
	}
	if x, err = m.one(ctx, id); err != nil {
		platform.Error(w, 500, "Could not load the secret")
		return x, false
	}
	return x, true
}

func (m *Module) reference(w http.ResponseWriter, r *http.Request) {
	if x, ok := m.named(w, r, "use", "bind", "manage"); ok {
		platform.JSON(w, 200, SecretReference{Name: x.Name, Reference: "$var:" + x.Name})
	}
}

// RotationReason is why somebody asks.
type RotationReason struct {
	Reason string `json:"reason"`
}

func (m *Module) askRotation(w http.ResponseWriter, r *http.Request) {
	if _, ai := platform.AIPrincipalFrom(r.Context()); ai {
		platform.Error(w, 403, "AI clients cannot rotate secrets")
		return
	}
	x, ok := m.named(w, r, "manage")
	if !ok {
		return
	}
	var in RotationReason
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	p, err := m.policy(ctx, m.DB, x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the rotation policy")
		return
	}
	if p == nil || !p.Enabled {
		platform.Error(w, 409, "Set up and turn on a rotation policy for "+x.Name+" first")
		return
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	// There is no recent sign-in here, so the policy decides: one that
	// waits for approval waits, and never on the word of who asked.
	waits := p.Approval || s.rotationsWait(x)
	start := startInput{trigger: "manual", waits: waits, self: waits, reason: reason, user: platform.CurrentUser(r), record: m.requested(ctx, r, x, "manual", reason)}
	if !waits {
		var author string
		if err = m.DB.QueryRow(ctx, `SELECT updated_by FROM secret_rotation_policies WHERE secret_id::text=$1`, x.ID).Scan(&author); err == nil {
			start.user, err = m.activeAdmin(ctx, author)
		}
	}
	var run Run
	if err == nil {
		run, err = m.start(ctx, x, *p, start)
	}
	if err != nil {
		startError(w, err)
		return
	}
	platform.JSON(w, 202, AskedRotation{RunID: run.ID, Name: x.Name, State: run.State})
}
