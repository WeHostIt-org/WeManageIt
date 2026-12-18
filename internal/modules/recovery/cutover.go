package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Cutover (RO5, docs/RECOVERY.md#cutover). A cutover step switches the DNS
// records or routes its plan names, through a plugin that contributes
// cutover; a maintenance step shows or takes away a maintenance page in
// front of them. Core holds no provider of its own.
//
// When a run starts, the records are read and the value each holds is
// saved with the step: the person starting it sees exactly which records
// change, from what to what, and how long caches may keep the old value.
// A run with a cutover always needs its Approval and an administrator to
// start it. Before it changes anything the step checks each record still
// holds the saved value; it changes only the records the plan names; it
// goes on only when public DNS servers answer the new value (or, for a
// record no public DNS shows as it is, when the provider reads it back);
// and one revert puts the saved values back. Drills never run it.

// CutoverHooks reach the DNS and route providers plugins offer.
type CutoverHooks interface {
	Providers(ctx context.Context) ([]CutoverProvider, error)
	Records(ctx context.Context, provider string) ([]CutoverZone, error)
	// Apply makes exactly these changes; key is unique to the step's try.
	Apply(ctx context.Context, provider, key string, changes []CutoverChange) ([]CutoverResult, error)
	// Maintenance shows (on) or takes away a maintenance page in front of
	// the records.
	Maintenance(ctx context.Context, provider, key string, on bool, records []CutoverChange) error
}

// CutoverProvider is a configured plugin connection that switches traffic.
type CutoverProvider struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Label       string `json:"label"`
	Maintenance bool   `json:"maintenance"`
}

// CutoverZone is a zone (or a proxy's site) and its records.
type CutoverZone struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Records []CutoverRecord `json:"records"`
}

// CutoverRecord is one record as the provider has it now.
type CutoverRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	// Outside says public DNS answers Content as it is, so a change can be
	// checked from outside.
	Outside bool `json:"outside"`
}

// CutoverChange is one change a provider makes only while the record
// still holds From.
type CutoverChange struct {
	Zone string `json:"zone"`
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
	TTL  int    `json:"ttl"`
}

// CutoverResult is what a provider says about one change.
type CutoverResult struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Error   string `json:"error"`
}

// SavedRecord is one record of a cutover as the run saved it: the value it
// held when the run started (From, FromTTL) and the one it gets.
type SavedRecord struct {
	Zone     string `json:"zone"`
	ZoneName string `json:"zoneName"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	From     string `json:"from"`
	FromTTL  int    `json:"fromTtl"`
	To       string `json:"to"`
	TTL      int    `json:"ttl"`
	Outside  bool   `json:"outside"`
	// Applied says this run changed the record (or found it already
	// changed), so a revert puts From back.
	Applied bool `json:"applied"`
}

// CutoverState is a cutover or maintenance step's saved records and what
// happened to them.
type CutoverState struct {
	Provider     string        `json:"provider"`
	ProviderName string        `json:"providerName"`
	Maintenance  string        `json:"maintenance,omitempty"`
	Records      []SavedRecord `json:"records"`
	// Minutes is how long caches may keep the old values: the longest TTL
	// involved, twice over, and two minutes.
	Minutes    int        `json:"minutes"`
	AppliedAt  *time.Time `json:"appliedAt,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
	RevertedAt *time.Time `json:"revertedAt,omitempty"`
	RevertedBy string     `json:"revertedBy,omitempty"`
	// CanRevert says the person may put the saved values back now.
	CanRevert bool `json:"canRevert"`
}

// CutoverPreview is a cutover or maintenance step as starting the run
// would save it.
type CutoverPreview struct {
	StepID string `json:"stepId"`
	Title  string `json:"title"`
	Type   string `json:"type"`
	CutoverState
	// Key is what the person reviewed; starting must send it back.
	Key     string `json:"key"`
	Problem string `json:"problem,omitempty"`
}

// checkEvery spaces the outside checks of one step.
const checkEvery = 30 * time.Second

// hasCutover reports whether a definition switches production traffic.
func hasCutover(d Definition) bool {
	for _, p := range d.steps() {
		if p.Step.Cutover() {
			return true
		}
	}
	return false
}

// cutoverProvider finds a configured provider.
func (m *Module) cutoverProvider(ctx context.Context, id string) (CutoverProvider, bool) {
	if m.Cutover == nil {
		return CutoverProvider{}, false
	}
	list, err := m.Cutover.Providers(ctx)
	if err != nil {
		return CutoverProvider{}, false
	}
	for _, p := range list {
		if p.ID == id {
			return p, true
		}
	}
	return CutoverProvider{}, false
}

// verifyMinutes is how long a cutover waits for caches: twice the longest
// TTL involved and two minutes, from 2 to 120 minutes.
func verifyMinutes(recs []SavedRecord) int {
	longest := 0
	for _, r := range recs {
		longest = max(longest, r.FromTTL, r.TTL)
	}
	return min(max((2*longest+59)/60+2, 2), 120)
}

// sameValue compares record values as DNS answers them: without case,
// trailing dots or the quotes of a TXT record.
func sameValue(a, b string) bool {
	norm := func(v string) string {
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"`)
		return strings.TrimSuffix(strings.ToLower(v), ".")
	}
	return norm(a) == norm(b)
}

// findRecord finds a record by zone and ID.
func findRecord(zones []CutoverZone, zone, id string) (CutoverRecord, string, bool) {
	for _, z := range zones {
		if z.ID != zone {
			continue
		}
		for _, r := range z.Records {
			if r.ID == id {
				return r, z.Name, true
			}
		}
	}
	return CutoverRecord{}, "", false
}

// cutoverChoices reads, for each cutover and maintenance step, the records
// it names as they are now, with the run's values filled in.
func (m *Module) cutoverChoices(ctx context.Context, d Definition, values map[string]string) []CutoverPreview {
	out := []CutoverPreview{}
	read := map[string][]CutoverZone{}
	readErr := map[string]error{}
	var providers []CutoverProvider
	var provErr error
	if m.Cutover != nil {
		providers, provErr = m.Cutover.Providers(ctx)
	}
	for _, p := range d.steps() {
		s := fill(p.Step, values)
		if !s.Cutover() {
			continue
		}
		c := CutoverPreview{StepID: s.ID, Title: s.Title, Type: s.Type, CutoverState: CutoverState{Provider: s.Provider, Maintenance: s.Maintenance, Records: []SavedRecord{}}}
		out = append(out, c)
		at := len(out) - 1
		fail := func(why string) { out[at].Problem = why }
		if m.Cutover == nil {
			fail("DNS and route cutovers are not available: no plugin offers them")
			continue
		}
		if provErr != nil {
			fail("Could not read the DNS and route providers")
			continue
		}
		i := slices.IndexFunc(providers, func(x CutoverProvider) bool { return x.ID == s.Provider })
		if i < 0 {
			fail("Its DNS or route provider is no longer configured")
			continue
		}
		out[at].ProviderName = providers[i].Name
		if s.Type == StepMaintenance && !providers[i].Maintenance {
			fail(providers[i].Name + " cannot show a maintenance page")
			continue
		}
		zones, ok := read[s.Provider]
		if !ok && readErr[s.Provider] == nil {
			zones, readErr[s.Provider] = m.Cutover.Records(ctx, s.Provider)
			read[s.Provider] = zones
		}
		if readErr[s.Provider] != nil {
			fail("Could not read the records from " + providers[i].Name + ": " + clip(readErr[s.Provider].Error(), 300))
			continue
		}
		for _, rc := range s.Records {
			cur, zoneName, found := findRecord(zones, rc.Zone, rc.ID)
			switch {
			case !found:
				fail("Record " + rc.Name + " is no longer at " + providers[i].Name)
			case !strings.EqualFold(cur.Type, rc.Type):
				fail("Record " + rc.Name + " is now a " + cur.Type + " record, not " + rc.Type)
			case s.Type == StepCutover && strings.TrimSpace(rc.To) == "":
				fail("Record " + rc.Name + " gets no value in this environment")
			}
			if out[at].Problem != "" {
				break
			}
			out[at].Records = append(out[at].Records, SavedRecord{Zone: rc.Zone, ZoneName: zoneName, ID: rc.ID, Type: rc.Type, Name: cur.Name,
				From: cur.Content, FromTTL: cur.TTL, To: rc.To, TTL: rc.TTL, Outside: cur.Outside})
		}
		if out[at].Problem != "" {
			out[at].Records = []SavedRecord{}
			continue
		}
		out[at].Minutes = verifyMinutes(out[at].Records)
		if s.Type == StepMaintenance {
			out[at].Minutes = 1
		}
		raw, _ := json.Marshal(out[at].CutoverState)
		out[at].Key = hashOf(raw)
	}
	return out
}

// cutoverProblems are why a person cannot start a run that switches
// traffic: it needs an administrator and the run's Approval.
func (m *Module) cutoverProblems(r *http.Request, d Definition) []string {
	if !hasCutover(d) {
		return nil
	}
	out := []string{}
	if !isAdmin(r) {
		out = append(out, "Cutover and maintenance steps need an administrator to start the run")
	}
	if m.OpenRunApproval == nil {
		out = append(out, "Cutover and maintenance steps need the run's Approval, and Approvals are not available in this edition")
	}
	return out
}

// loadCutover reads a step's saved records.
func (m *Module) loadCutover(ctx context.Context, t int64, runID, stepID string) (CutoverState, error) {
	var raw []byte
	var st CutoverState
	if err := m.DB.QueryRow(ctx, `SELECT cutover FROM recovery_run_steps WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`, t, runID, stepID).Scan(&raw); err != nil {
		return st, err
	}
	err := json.Unmarshal(raw, &st)
	return st, err
}

func (m *Module) saveCutover(ctx context.Context, q platform.Execer, t int64, runID, stepID string, st CutoverState) error {
	st.CanRevert = false
	raw, _ := json.Marshal(st)
	_, err := q.Exec(ctx, `UPDATE recovery_run_steps SET cutover=$4 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`, t, runID, stepID, raw)
	return err
}

// cutoverExec runs cutover and maintenance steps.
type cutoverExec struct{ m *Module }

// Start checks again that an administrator runs the run and it has its
// Approval, checks each record still holds its saved value, and changes
// only the records the plan names.
func (e cutoverExec) Start(ctx context.Context, w Work) (Outcome, error) {
	m := e.m
	if w.Drill {
		return Outcome{}, NotStarted(errors.New("A drill never changes production traffic"))
	}
	if w.User.Role != "admin" {
		return Outcome{}, NotStarted(errors.New("Only a run an administrator started switches traffic, and they are no longer one; nothing was changed"))
	}
	if w.approval == "" {
		return Outcome{}, NotStarted(errors.New("This run started without its Approval, so it switches no traffic; nothing was changed"))
	}
	st, err := m.loadCutover(ctx, w.tenant, w.RunID, w.StepID)
	if err != nil || len(st.Records) == 0 {
		return Outcome{}, NotStarted(errors.New("The run saved no records for this step, so nothing was changed"))
	}
	zones, err := m.Cutover.Records(ctx, st.Provider)
	if err != nil {
		return Outcome{}, NotStarted(errors.New("Could not read the records, so nothing was changed: " + clip(err.Error(), 300)))
	}
	key := fmt.Sprintf("%s:%s:%d", w.RunID, w.StepID, w.Attempt)
	now := m.now()
	if w.Step.Type == StepMaintenance {
		refs := make([]CutoverChange, 0, len(st.Records))
		for _, r := range st.Records {
			if _, _, ok := findRecord(zones, r.Zone, r.ID); !ok {
				return Outcome{}, NotStarted(errors.New("Record " + r.Name + " is no longer at the provider, so nothing was changed"))
			}
			refs = append(refs, CutoverChange{Zone: r.Zone, ID: r.ID, Type: r.Type, Name: r.Name})
		}
		if err := m.Cutover.Maintenance(ctx, st.Provider, key, st.Maintenance == "on", refs); err != nil {
			return Outcome{}, err
		}
		for i := range st.Records {
			st.Records[i].Applied = true
		}
		st.AppliedAt = &now
		_ = m.saveCutover(ctx, m.DB, w.tenant, w.RunID, w.StepID, st)
		what := "shown"
		if st.Maintenance == "off" {
			what = "taken away"
		}
		return Outcome{State: stSucceeded, Message: fmt.Sprintf("The maintenance page is %s for %d records", what, len(st.Records))}, nil
	}
	// Each record must still hold the value saved when the run started, or
	// already hold the new one (an earlier try changed it).
	changes := []CutoverChange{}
	for i, r := range st.Records {
		cur, _, ok := findRecord(zones, r.Zone, r.ID)
		switch {
		case !ok:
			return Outcome{}, NotStarted(errors.New("Record " + r.Name + " is no longer at the provider, so nothing was changed"))
		case sameValue(cur.Content, r.To) && (r.TTL == 0 || cur.TTL == r.TTL):
			st.Records[i].Applied = true
		case !sameValue(cur.Content, r.From) && !sameValue(cur.Content, r.To):
			return Outcome{}, NotStarted(fmt.Errorf("Record %s changed since the run started: it holds %s, not %s. Nothing was changed; check it, then run the step again or skip it",
				r.Name, clip(cur.Content, 200), clip(r.From, 200)))
		default:
			changes = append(changes, CutoverChange{Zone: r.Zone, ID: r.ID, Type: r.Type, Name: r.Name, From: cur.Content, To: r.To, TTL: r.TTL})
		}
	}
	failed := []string{}
	if len(changes) > 0 {
		// Saved before the change: a revert knows the records the run may
		// have changed even if Core stops while the provider works.
		st.AppliedAt = &now
		for i := range st.Records {
			if slices.ContainsFunc(changes, func(c CutoverChange) bool { return c.Zone == st.Records[i].Zone && c.ID == st.Records[i].ID }) {
				st.Records[i].Applied = true
			}
		}
		if err := m.saveCutover(ctx, m.DB, w.tenant, w.RunID, w.StepID, st); err != nil {
			return Outcome{}, NotStarted(errors.New("Could not save the records before changing them, so nothing was changed"))
		}
		results, err := m.Cutover.Apply(ctx, st.Provider, key, changes)
		if err != nil {
			return Outcome{}, err
		}
		for _, c := range changes {
			i := slices.IndexFunc(results, func(x CutoverResult) bool { return x.ID == c.ID })
			if i < 0 || !results[i].OK {
				why := "no answer"
				if i >= 0 && results[i].Error != "" {
					why = results[i].Error
				}
				failed = append(failed, c.Name+" ("+clip(why, 200)+")")
			}
		}
	}
	if st.AppliedAt == nil {
		st.AppliedAt = &now
	}
	_ = m.saveCutover(ctx, m.DB, w.tenant, w.RunID, w.StepID, st)
	if len(failed) > 0 {
		return Outcome{State: stFailed, Message: clip(fmt.Sprintf("Changed %d of %d records; the provider refused %s. Revert puts the saved values back",
			len(changes)-len(failed), len(changes), strings.Join(failed, ", ")), 2000)}, nil
	}
	return Outcome{State: stRunning, Ref: "cutover", Message: fmt.Sprintf("Changed %d records; checking from outside for up to %d minutes", len(st.Records), st.Minutes)}, nil
}

// Poll checks from outside that each record answers its new value: public
// DNS servers for records public DNS shows as they are, else the provider
// reading the record back.
func (e cutoverExec) Poll(ctx context.Context, w Work, ref string) (Outcome, error) {
	m := e.m
	st, err := m.loadCutover(ctx, w.tenant, w.RunID, w.StepID)
	if err != nil {
		return Outcome{}, err
	}
	now := m.now()
	if st.RevertedAt != nil {
		return Outcome{State: stFailed, Message: "Reverted by " + st.RevertedBy}, nil
	}
	if st.CheckedAt != nil && now.Sub(*st.CheckedAt) < checkEvery {
		return Outcome{State: stRunning}, nil
	}
	st.CheckedAt = &now
	_ = m.saveCutover(ctx, m.DB, w.tenant, w.RunID, w.StepID, st)
	settings, err := m.settings(ctx, m.DB, w.tenant)
	if err != nil {
		return Outcome{}, err
	}
	var zones []CutoverZone
	var zonesErr error
	readBack := func() ([]CutoverZone, error) {
		if zones == nil && zonesErr == nil {
			zones, zonesErr = m.Cutover.Records(ctx, st.Provider)
		}
		return zones, zonesErr
	}
	ev := []Evidence{}
	waiting := []string{}
	for _, r := range st.Records {
		if r.Outside && m.Lookup != nil && slices.Contains([]string{"A", "AAAA", "CNAME", "TXT"}, r.Type) {
			seen := 0
			for _, res := range settings.CutoverResolvers {
				vals, err := m.Lookup(ctx, res, r.Name, r.Type)
				if err == nil && slices.ContainsFunc(vals, func(v string) bool { return sameValue(v, r.To) }) {
					seen++
				}
			}
			if seen < len(settings.CutoverResolvers) {
				waiting = append(waiting, fmt.Sprintf("%s (%d of %d DNS servers)", r.Name, seen, len(settings.CutoverResolvers)))
				continue
			}
			ev = append(ev, Evidence{At: now, Kind: "check", Text: fmt.Sprintf("%s %s answers %s from %s", r.Type, r.Name, r.To, strings.Join(settings.CutoverResolvers, ", "))})
			continue
		}
		zs, err := readBack()
		cur, _, ok := findRecord(zs, r.Zone, r.ID)
		if err != nil || !ok || !sameValue(cur.Content, r.To) {
			waiting = append(waiting, r.Name+" (provider)")
			continue
		}
		ev = append(ev, Evidence{At: now, Kind: "check", Text: fmt.Sprintf("%s %s holds %s at the provider; public DNS does not show it as it is, so it was not checked from outside", r.Type, r.Name, r.To)})
	}
	if len(waiting) == 0 {
		return Outcome{State: stSucceeded, Message: fmt.Sprintf("All %d records answer their new values", len(st.Records)), Evidence: ev}, nil
	}
	if st.AppliedAt != nil && now.After(st.AppliedAt.Add(time.Duration(st.Minutes)*time.Minute)) && w.Step.TimeoutMinutes == 0 {
		return Outcome{State: stFailed, Message: clip(fmt.Sprintf("After %d minutes these still do not answer their new values: %s. The records stay changed; revert them if needed",
			st.Minutes, strings.Join(waiting, ", ")), 2000), Evidence: ev}, nil
	}
	return Outcome{State: stRunning, Message: clip("Waiting for caches: "+strings.Join(waiting, ", "), 2000)}, nil
}

// Cancel cannot take a DNS change back: a revert does, with the saved
// values.
func (e cutoverExec) Cancel(ctx context.Context, w Work, ref string) Stop {
	return Stop{Stopped: true, Message: "The records stay changed; revert the step to put the saved values back"}
}

// RevertInput puts a cutover's saved values back.
type RevertInput struct {
	Reason string `json:"reason"`
}

// revertStep puts back, in one step, the values a cutover saved when its
// run started, or takes back a maintenance step. Only records this run
// changed are touched, and only while they still hold the new value.
func (m *Module) revertStep(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightRun) {
		platform.Error(w, 403, "Working recovery runs needs the Recovery run right")
		return
	}
	if !isAdmin(r) {
		platform.Error(w, 403, "Reverting a cutover needs an administrator")
		return
	}
	var in RevertInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 1000 || secretLike(in.Reason) {
		platform.Error(w, 400, "Say why you revert, in up to 1000 characters, without secrets")
		return
	}
	if m.Cutover == nil {
		platform.Error(w, 409, "DNS and route cutovers are not available: no plugin offers them")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not revert the step")
		return
	}
	tx, run, ok := m.lockRun(w, r, pc, true)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	s, row, _, ok := stepFor(ctx, tx, pc, run, r.PathValue("step"))
	if !ok {
		platform.Error(w, 404, "Step not found")
		return
	}
	var st CutoverState
	_ = json.Unmarshal(row.Cutover, &st)
	switch {
	case run.Kind != kindLive:
		platform.Error(w, 409, "A drill changes no traffic, so there is nothing to revert")
		return
	case !s.Cutover():
		platform.Error(w, 409, "Only cutover and maintenance steps are reverted")
		return
	case row.State == stStarting:
		platform.Error(w, 409, "The step is starting; revert it when it has started")
		return
	case st.RevertedAt != nil:
		platform.Error(w, 409, "The step was already reverted")
		return
	case st.AppliedAt == nil || !slices.ContainsFunc(st.Records, func(x SavedRecord) bool { return x.Applied }):
		platform.Error(w, 409, "The step changed nothing, so there is nothing to revert")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	key := "revert:" + run.ID + ":" + s.ID
	msg := ""
	if s.Type == StepMaintenance {
		refs := []CutoverChange{}
		for _, x := range st.Records {
			refs = append(refs, CutoverChange{Zone: x.Zone, ID: x.ID, Type: x.Type, Name: x.Name})
		}
		if err := m.Cutover.Maintenance(ctx, st.Provider, key, st.Maintenance != "on", refs); err != nil {
			platform.Error(w, 502, "The provider did not take the maintenance step back: "+clip(err.Error(), 300))
			return
		}
		msg = "Maintenance page taken back"
	} else {
		zones, err := m.Cutover.Records(ctx, st.Provider)
		if err != nil {
			platform.Error(w, 502, "Could not read the records, so nothing was put back: "+clip(err.Error(), 300))
			return
		}
		// Every record is checked before any is changed: one that holds
		// neither value stops the whole revert.
		changes := []CutoverChange{}
		for _, x := range st.Records {
			if !x.Applied {
				continue
			}
			cur, _, ok := findRecord(zones, x.Zone, x.ID)
			switch {
			case !ok:
				platform.Error(w, 409, "Record "+x.Name+" is no longer at the provider; nothing was put back")
				return
			case sameValue(cur.Content, x.From):
			case !sameValue(cur.Content, x.To):
				platform.Error(w, 409, fmt.Sprintf("Record %s changed since the cutover: it holds %s. Nothing was put back; set it by hand, then revert again", x.Name, clip(cur.Content, 200)))
				return
			default:
				ttl := 0
				if x.TTL != 0 {
					ttl = x.FromTTL
				}
				changes = append(changes, CutoverChange{Zone: x.Zone, ID: x.ID, Type: x.Type, Name: x.Name, From: cur.Content, To: x.From, TTL: ttl})
			}
		}
		if len(changes) > 0 {
			results, err := m.Cutover.Apply(ctx, st.Provider, key, changes)
			if err != nil {
				platform.Error(w, 502, "The provider did not answer; check the records, then revert again: "+clip(err.Error(), 300))
				return
			}
			refused := []string{}
			for _, c := range changes {
				i := slices.IndexFunc(results, func(x CutoverResult) bool { return x.ID == c.ID })
				if i < 0 || !results[i].OK {
					refused = append(refused, c.Name)
				}
			}
			if len(refused) > 0 {
				_ = m.event(ctx, m.DB, pc.t, run.ID, pc.u.Username, pc.u.ID, "step.revert_failed", s.ID, s.Title+": the provider refused to put back "+strings.Join(refused, ", "))
				platform.Error(w, 502, "The provider refused to put back "+strings.Join(refused, ", ")+"; revert again or set them by hand")
				return
			}
		}
		msg = fmt.Sprintf("Put back the saved values of %d records", len(changes))
	}
	now := m.now()
	st.RevertedAt, st.RevertedBy = &now, pc.u.Username
	if err := m.saveCutover(ctx, tx, pc.t, run.ID, s.ID, st); err != nil {
		platform.Error(w, 500, "Could not record the revert; the records were put back")
		return
	}
	// A step still checking from outside stops: what it checks for is gone.
	if row.State == stRunning || row.State == stDecision {
		if _, err := tx.Exec(ctx, `UPDATE recovery_run_steps SET state='failed',finished_at=$4,message=$5,fence=fence+1,lease_until=NULL WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`,
			pc.t, run.ID, s.ID, now, clip("Reverted by "+pc.u.Username+": "+in.Reason, 2000)); err != nil {
			platform.Error(w, 500, "Could not record the revert; the records were put back")
			return
		}
	}
	if m.finishAction(w, r, tx, pc, run, "step.reverted", s.ID, s.Title+": "+msg+" by "+pc.u.Username+". Reason: "+in.Reason, map[string]any{"records": len(st.Records)}) {
		m.respondRun(w, r, pc, run.ID)
	}
}

// listCutoverProviders lists the providers a cutover step may use.
func (m *Module) listCutoverProviders(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	out := []CutoverProvider{}
	if m.Cutover != nil {
		list, err := m.Cutover.Providers(r.Context())
		if err != nil {
			platform.Error(w, 502, "Could not read the DNS and route providers")
			return
		}
		out = list
	}
	platform.JSON(w, 200, out)
}

// listCutoverRecords lists a provider's zones and records, for choosing
// what a step changes. Only administrators read them: they show where
// production traffic goes.
func (m *Module) listCutoverRecords(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) || !isAdmin(r) {
		platform.Error(w, 403, "Choosing records needs an administrator")
		return
	}
	if _, ok := m.cutoverProvider(r.Context(), r.PathValue("id")); !ok {
		platform.Error(w, 404, "DNS or route provider not found")
		return
	}
	zones, err := m.Cutover.Records(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, "Could not read the records: "+clip(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, zones)
}
