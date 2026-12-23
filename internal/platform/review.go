package platform

import (
	"net/http"
	"time"
)

// Review is what a create, bulk or recovery action would do, worked out by
// Core before anything is applied. Review endpoints only read: they change
// nothing, start nothing and send nothing. A review never carries a secret;
// credentials appear by name and scope.
type Review struct {
	// Action is the button that applies it, such as Create Container.
	Action string `json:"action"`
	// Target says where it happens: the Server, resource or scope.
	Target []ReviewFact `json:"target"`
	// Changes lists what is created, changed or affected, at most
	// ReviewLimit of them; Total counts all of them.
	Changes []ReviewChange `json:"changes"`
	Total   int            `json:"total"`
	// Hidden counts affected resources the reader may not see.
	Hidden        int               `json:"hidden"`
	Prerequisites []ReviewCheck     `json:"prerequisites"`
	Access        []ReviewAccess    `json:"access"`
	Notifies      []ReviewRecipient `json:"notifies"`
	// Effects are the consequences: restarts, overwritten data, downtime.
	Effects []string `json:"effects"`
	// Runs says what starts as soon as it is applied; empty when nothing
	// does.
	Runs     string          `json:"runs"`
	Approval *ReviewApproval `json:"approval,omitempty"`
	Evidence *ReviewEvidence `json:"evidence,omitempty"`
	// Blocked is set when a prerequisite is not met, so applying it would
	// be refused or fail.
	Blocked bool `json:"blocked"`
}

// ReviewFact is one labelled line about the target.
type ReviewFact struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// ReviewChange is one resource the action creates, changes or affects.
type ReviewChange struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Effect is what happens to it: create, change, replace, remove,
	// start, stop, scan or skip.
	Effect string `json:"effect"`
	Detail string `json:"detail"`
	// Where is the Server or resource it belongs to.
	Where string `json:"where"`
}

// States of a ReviewCheck.
const (
	CheckMet     = "met"
	CheckUnmet   = "unmet"
	CheckWarning = "warning"
	CheckUnknown = "unknown"
)

// ReviewCheck is a prerequisite and whether it is met.
type ReviewCheck struct {
	Label  string `json:"label"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// ReviewAccess is a permission or credential the action uses, by name.
type ReviewAccess struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Scope string `json:"scope"`
}

// ReviewRecipient is somewhere a notification goes. Reach is private,
// public (anyone may read or receive it) or unknown.
type ReviewRecipient struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Reach  string `json:"reach"`
	Detail string `json:"detail"`
}

// ReviewApproval says whether the action needs an approval: none, required,
// pending, approved, rejected or expired.
type ReviewApproval struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// ReviewEvidence is the result of a dry run.
type ReviewEvidence struct {
	At    *time.Time   `json:"at"`
	Lines []ReviewLine `json:"lines"`
}

// ReviewLine is one line of a dry run.
type ReviewLine struct {
	Name   string `json:"name"`
	Ready  bool   `json:"ready"`
	Detail string `json:"detail"`
}

// ReviewLimit is how many changes a review lists.
const ReviewLimit = 200

// Fact adds a line about the target, unless it is empty.
func (r *Review) Fact(label, value string) {
	if value != "" {
		r.Target = append(r.Target, ReviewFact{label, value})
	}
}

// Change adds an affected resource.
func (r *Review) Change(c ReviewChange) {
	r.Total++
	if len(r.Changes) < ReviewLimit {
		r.Changes = append(r.Changes, c)
	}
}

// Check adds a prerequisite; an unmet one blocks the action.
func (r *Review) Check(label, state, detail string) {
	r.Prerequisites = append(r.Prerequisites, ReviewCheck{label, state, detail})
	if state == CheckUnmet {
		r.Blocked = true
	}
}

// Uses adds a permission or credential.
func (r *Review) Uses(label, value, scope string) {
	r.Access = append(r.Access, ReviewAccess{label, value, scope})
}

// Effect adds a consequence.
func (r *Review) Effect(text string) { r.Effects = append(r.Effects, text) }

// Fill makes the lists of a review never null.
func (r *Review) Fill() {
	if r.Target == nil {
		r.Target = []ReviewFact{}
	}
	if r.Changes == nil {
		r.Changes = []ReviewChange{}
	}
	if r.Prerequisites == nil {
		r.Prerequisites = []ReviewCheck{}
	}
	if r.Access == nil {
		r.Access = []ReviewAccess{}
	}
	if r.Notifies == nil {
		r.Notifies = []ReviewRecipient{}
	}
	if r.Effects == nil {
		r.Effects = []string{}
	}
	if r.Evidence != nil && r.Evidence.Lines == nil {
		r.Evidence.Lines = []ReviewLine{}
	}
}

// SendReview answers with a review.
func SendReview(w http.ResponseWriter, r Review) {
	r.Fill()
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, 200, r)
}
