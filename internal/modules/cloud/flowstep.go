package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"wemanageit/internal/platform"
)

// Changes asked for by a Flow's node. A run cannot sign in, so the node
// first has the change checked (check in the request: every check, nothing
// saved), asks an administrator for an Approval of exactly that, and then
// sends the same request marked with it (platform.WithApprovedStep). The
// Approval then stands for the recent sign-in and for Cloud's own
// approval; every other check runs again, and what would be done must be
// what was approved, to the price.

// Plan is a change that was only checked.
type Plan struct {
	State string `json:"state"`
	// Label says what would be done, for the Approval to show.
	Label    string `json:"label"`
	Monthly  string `json:"monthly"`
	Currency string `json:"currency"`
	// Fingerprint names exactly this change.
	Fingerprint string `json:"fingerprint"`
}

// asker is how a change is asked for. The zero value asks nobody for a
// sign-in: WeManageIt's own changes.
type asker struct {
	stepUp func() bool
	// check stops before anything is saved, leaving the plan.
	check bool
	plan  *Plan
	// step is the Approval behind a Flow's node, valid once passed.
	step platform.ApprovedStepInfo
	flow bool
}

func (m *Module) asker(w http.ResponseWriter, r *http.Request, check bool) *asker {
	a := &asker{check: check, stepUp: func() bool { return m.StepUp == nil || m.StepUp(w, r) }}
	a.step, a.flow = platform.ApprovedStep(r.Context())
	return a
}

// signedIn asks for the recent sign-in, unless nothing would be done or an
// Approval stands for it.
func (a *asker) signedIn() bool {
	return a == nil || a.check || a.flow || a.stepUp == nil || a.stepUp()
}

// settle ends a check, or compares what would be done with what a Flow's
// Approval showed. done says the caller stops: with code 0 because it was
// only a check.
func (m *Module) settle(ctx context.Context, a *asker, u platform.User, label, currency string, monthly int64, what ...any) (done bool, code int, msg string) {
	if a == nil || !a.check && !a.flow {
		return false, 0, ""
	}
	raw, _ := json.Marshal(append(what, label, monthly))
	sum := sha256.Sum256(raw)
	print := hex.EncodeToString(sum[:])
	if a.check {
		a.plan = &Plan{State: "checked", Label: label, Monthly: formatMicros(monthly), Currency: currency, Fingerprint: print}
		return true, 0, ""
	}
	if a.step.Fingerprint != print {
		return true, 409, "What this would do changed since it was approved; run the Flow again"
	}
	by, ok := platform.User{}, false
	if m.ActiveUser != nil {
		by, ok = m.ActiveUser(ctx, a.step.ByID)
	}
	if !ok || by.Role != "admin" || by.ID == u.ID {
		return true, 403, "A Flow's Cloud change needs the approval of another administrator who is still active"
	}
	return false, 0, ""
}

// approvedBy is who approved a Flow's change, or "". Approver groups set in
// Cloud's settings still decide for themselves.
func (a *asker) approvedBy(s Settings) string {
	if a == nil || !a.flow || len(s.ApprovalGroups) > 0 {
		return ""
	}
	return a.step.By
}

// answer sends what came of a request.
func (a *asker) answer(w http.ResponseWriter, o Operation, code int, msg string) {
	switch {
	case code < 0:
		// The step-up answered the request.
	case code > 0:
		platform.Error(w, code, msg)
	case a.plan != nil:
		platform.JSON(w, 200, a.plan)
	default:
		platform.JSON(w, 202, o)
	}
}
