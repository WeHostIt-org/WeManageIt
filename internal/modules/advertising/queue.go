package advertising

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The publishing queue. Every change to an ad network is a job of steps
// that run one after another on the Core that leads. A step that makes
// something is written down before it is sent: when the network does not
// answer, or Core stops in between, the queue looks for what was made
// instead of making it again.

// Job is a change to an ad network.
type Job struct {
	ID        string `json:"id"`
	AccountID string `json:"accountId"`
	Account   string `json:"account"`
	Network   string `json:"network"`
	Currency  string `json:"currency"`
	// Kind is publish or change.
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Note  string `json:"note"`
	// State is approval, queued, working, done, failed, unsure, declined
	// or cancelled.
	State   string `json:"state"`
	Message string `json:"message"`
	Steps   []Step `json:"steps"`
	// Done counts the steps that are.
	Done    int    `json:"done"`
	DraftID string `json:"draftId"`
	MadeBy  string `json:"madeBy"`
	// Rule is the rule that asked for it.
	Rule       string     `json:"rule"`
	Reason     string     `json:"reason"`
	ApprovalID string     `json:"approvalId"`
	ApprovedBy string     `json:"approvedBy"`
	MadeAt     time.Time  `json:"madeAt"`
	NextAt     *time.Time `json:"nextAt"`
	EndedAt    *time.Time `json:"endedAt"`
	Attempts   int        `json:"attempts"`
	// Mine says that the reader may cancel, retry and settle it.
	Mine bool `json:"mine"`

	UserID     string  `json:"-"`
	Data       JobData `json:"-"`
	Urgent     bool    `json:"-"`
	connection string
	external   string
	manager    string
	zone       string
	tenant     int64
}

// JobData is what a job works from.
type JobData struct {
	Draft  *Draft  `json:"draft,omitempty"`
	Change *Change `json:"change,omitempty"`
	// Checks counts the looks for what a network may have made.
	Checks int `json:"checks,omitempty"`
}

// Step is one request, or one thing to wait for.
type Step struct {
	// Key names it within its job: campaign, set:<id>, image:<asset>.
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// State is waiting, sending, done, failed or unsure.
	State string `json:"state"`
	// Result is what the network calls what was made.
	Result  string     `json:"result"`
	Message string     `json:"message"`
	SentAt  *time.Time `json:"sentAt"`
	// Once must never be sent again without looking first.
	Once bool `json:"once"`
	// Level and Target are what a change is about.
	Level  string `json:"level,omitempty"`
	Target string `json:"target,omitempty"`
}

// Found is something at a network that a step may have made.
type Found struct {
	ID   string     `json:"id"`
	Name string     `json:"name"`
	At   *time.Time `json:"at"`
}

// work is one step being done.
type work struct {
	m    *Module
	s    session
	x    foundAccount
	job  *Job
	step *Step
	ads  []PlannedAd
}

// made is the result of an earlier step.
func (w *work) made(key string) string {
	for _, s := range w.job.Steps {
		if s.Key == key {
			return s.Result
		}
	}
	return ""
}

// live is something as its network has it now.
type live struct {
	id, name, state string
	budget          *int64
	budgetKind      string
	// Google keeps budgets apart, and some campaigns share one.
	resource, budgetAt string
	shared             bool
}

// later asks for a step to be tried again after a while: nothing went wrong.
type later struct {
	after time.Duration
	why   string
}

func (e *later) Error() string { return e.why }

const jobColumns = `SELECT j.id::text,j.account_id::text,a.name,j.network,a.currency,j.kind,j.title,j.note,j.state,j.message,j.steps,j.draft_id,j.made_by,j.rule,j.reason,j.approval_id,j.approved_by,
 j.made_at,j.next_at,j.ended_at,j.attempts,j.user_id,j.data,j.urgent,a.connection_id::text,a.external_id,a.manager_id,a.zone,j.tenant_id FROM advertising_jobs j JOIN advertising_accounts a ON a.id=j.account_id `

func (m *Module) jobs(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, rest string, args ...any) ([]Job, error) {
	rows, err := q.Query(ctx, jobColumns+rest, args...)
	return collect(rows, err, func(row pgx.CollectableRow, j *Job) error {
		var steps, data []byte
		err := row.Scan(&j.ID, &j.AccountID, &j.Account, &j.Network, &j.Currency, &j.Kind, &j.Title, &j.Note, &j.State, &j.Message, &steps, &j.DraftID, &j.MadeBy, &j.Rule, &j.Reason, &j.ApprovalID, &j.ApprovedBy,
			&j.MadeAt, &j.NextAt, &j.EndedAt, &j.Attempts, &j.UserID, &data, &j.Urgent, &j.connection, &j.external, &j.manager, &j.zone, &j.tenant)
		if err == nil {
			err = json.Unmarshal(steps, &j.Steps)
		}
		if err == nil {
			err = json.Unmarshal(data, &j.Data)
		}
		j.count()
		return err
	})
}

func (j *Job) count() {
	j.Done = 0
	for _, s := range j.Steps {
		if s.State == "done" {
			j.Done++
		}
	}
}

func (m *Module) job(ctx context.Context, id string) (Job, error) {
	list, err := m.jobs(ctx, m.DB, `WHERE j.id::text=$1`, id)
	if err == nil && len(list) == 0 {
		err = errMissing
	}
	if err != nil {
		return Job{}, err
	}
	return list[0], nil
}

// queue writes a new job down.
func (m *Module) queue(ctx context.Context, q executor, j *Job) error {
	if j.State == "" {
		j.State = "queued"
	}
	if j.MadeAt = m.now(); j.NextAt == nil {
		j.NextAt = &j.MadeAt
	}
	if j.Steps == nil {
		j.Steps = []Step{}
	}
	for i := range j.Steps {
		j.Steps[i].State = "waiting"
	}
	_, err := q.Exec(ctx, `INSERT INTO advertising_jobs(id,account_id,network,kind,title,note,state,steps,data,draft_id,made_by,user_id,rule,reason,made_at,next_at,urgent,approval_id,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`, j.ID, j.AccountID, j.Network, j.Kind, clip(j.Title, 200), clip(j.Note, 300), j.State, asJSON(j.Steps), asJSON(j.Data), j.DraftID,
		j.MadeBy, j.UserID, j.Rule, clip(j.Reason, 500), j.MadeAt, j.NextAt, j.Urgent, j.ApprovalID, owner(ctx))
	return err
}

// keepJob saves how far a job is. It gives up a job someone cancelled.
func (m *Module) keepJob(ctx context.Context, j *Job) (bool, error) {
	j.count()
	tag, err := m.DB.Exec(ctx, `UPDATE advertising_jobs SET state=$2,message=$3,steps=$4,data=$5,next_at=$6,ended_at=$7,attempts=$8,beat_at=$9 WHERE id=$1 AND state='working'`,
		j.ID, j.State, clip(j.Message, 500), asJSON(j.Steps), asJSON(j.Data), j.NextAt, j.EndedAt, j.Attempts, m.now())
	return err == nil && tag.RowsAffected() == 1, err
}

// stepQueue does what is due at every network. A slow one does not hold up
// the others.
func (m *Module) stepQueue(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	if err := m.recover(ctx); err != nil {
		return err
	}
	var wg sync.WaitGroup
	errs := make([]error, len(networkOrder))
	for i, n := range networkOrder {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				j, err := m.nextJob(ctx, n)
				if err != nil || j == nil {
					errs[i] = err
					return
				}
				if err = m.runJob(tenant.With(ctx, tenant.ID(j.tenant)), j); err != nil {
					errs[i] = err
					return
				}
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// recover takes up jobs a Core left behind when it stopped.
func (m *Module) recover(ctx context.Context) error {
	list, err := m.jobs(ctx, m.DB, `WHERE j.state='working' AND j.beat_at<$1`, m.now().Add(-12*time.Minute))
	if err != nil {
		return err
	}
	for _, j := range list {
		now := m.now()
		j.State, j.NextAt = "queued", &now
		for i := range j.Steps {
			if s := &j.Steps[i]; s.State == "sending" {
				if s.State = "waiting"; s.Once {
					s.State, j.State = "unsure", "unsure"
					j.Message = "Core stopped while " + networkLabels[j.Network] + " was asked. It may have been made."
				}
			}
		}
		if _, err = m.keepJob(tenant.With(ctx, tenant.ID(j.tenant)), &j); err != nil {
			return err
		}
	}
	return nil
}

// nextJob takes the next job of a network. A paused queue and Pause All Ads
// let only what pauses through.
func (m *Module) nextJob(ctx context.Context, network string) (*Job, error) {
	now := m.now()
	var id string
	err := m.DB.QueryRow(ctx, `UPDATE advertising_jobs SET state='working',beat_at=$2,started_at=COALESCE(started_at,$2) WHERE id=(SELECT j.id FROM advertising_jobs j WHERE j.network=$1 AND j.next_at<=$2
 AND (j.state='queued' OR j.state='unsure')
 AND (j.urgent OR j.state='unsure' OR NOT EXISTS(SELECT 1 FROM advertising_brakes b WHERE b.tenant_id=j.tenant_id AND (COALESCE((b.data->>'queuePaused')::boolean,false) OR COALESCE((b.data->>'stopped')::boolean,false))))
 ORDER BY j.urgent DESC,j.next_at,j.made_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id::text`, network, now).Scan(&id)
	if missing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j, err := m.job(ctx, id)
	return &j, err
}

type urgentKey struct{}

func (m *Module) runJob(ctx context.Context, j *Job) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if j.Urgent {
		ctx = context.WithValue(ctx, urgentKey{}, true)
	}
	cfg, err := m.settings(ctx)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(j.Steps, func(s Step) bool { return s.State == "unsure" }); i >= 0 {
		return m.lookAgain(ctx, j, &j.Steps[i])
	}
	s, err := m.open(ctx, j.connection)
	if err != nil {
		return m.stumble(ctx, cfg, j, nil, m.spent(ctx, j.connection, err))
	}
	if j.Kind == "change" {
		if err = m.prepare(ctx, s, j); err != nil {
			return m.stumble(ctx, cfg, j, nil, err)
		}
	}
	w := &work{m: m, s: s, x: foundAccount{id: j.external, manager: j.manager, name: j.Account, currency: j.Currency, zone: j.zone}, job: j}
	if j.Data.Draft != nil {
		w.ads = j.Data.Draft.ads(m.assetNames(ctx, j.Data.Draft))
	}
	for i := range j.Steps {
		st := &j.Steps[i]
		if st.State == "done" {
			continue
		}
		if err = m.gap(ctx, j.Network, time.Duration(cfg.Pace.GapSeconds)*time.Second); err != nil {
			return err
		}
		now := m.now()
		st.State, st.SentAt, st.Message, j.State, j.Message = "sending", &now, "", "working", ""
		if held, err := m.keepJob(ctx, j); err != nil || !held {
			return err
		}
		w.step = st
		var result string
		if j.Kind == "publish" {
			result, err = m.networks[j.Network].take(ctx, w)
		} else {
			result, err = m.do(ctx, w)
		}
		if err != nil {
			return m.stumble(ctx, cfg, j, st, m.spent(ctx, j.connection, err))
		}
		st.State, st.Result, j.Attempts = "done", clip(result, 200), 0
	}
	now := m.now()
	j.State, j.EndedAt, j.NextAt = "done", &now, nil
	if held, err := m.keepJob(ctx, j); err != nil || !held {
		return err
	}
	return m.finished(ctx, j)
}

// gap keeps the changes at a network apart.
func (m *Module) gap(ctx context.Context, network string, gap time.Duration) error {
	m.pace.Lock()
	wait := gap - time.Since(m.pace.last[network])
	m.pace.Unlock()
	if wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	m.pace.Lock()
	m.pace.last[network] = time.Now()
	m.pace.Unlock()
	return nil
}

// answered says whether the network refused, so that nothing was made.
func answered(err error) bool {
	var n *networkError
	var r *refusal
	return errors.As(err, &r) || errors.As(err, &n) && n.status < 500 || errors.Is(err, errSignIn)
}

// stumble decides what an error means for a job.
func (m *Module) stumble(ctx context.Context, cfg Settings, j *Job, st *Step, err error) error {
	// The network's time may be up; what happened is still written down.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	now := m.now()
	status, message := words(err)
	if status == 500 {
		message = capital(clip(err.Error(), 300))
	}
	again := func(after time.Duration) {
		at := now.Add(after)
		if j.State, j.NextAt, j.Message = "queued", &at, message; st != nil {
			st.State, st.Message = "waiting", message
		}
	}
	var soon *later
	var n *networkError
	switch {
	case errors.As(err, &soon):
		message = soon.why
		again(soon.after)
	case errors.As(err, &n) && n.wait > 0:
		again(n.wait)
	case st != nil && st.Once && !answered(err):
		st.State, st.Message, j.State, j.Message = "unsure", message, "unsure", networkLabels[j.Network]+" did not answer. It may have been made."
		at := now.Add(2 * time.Minute)
		j.NextAt, j.Data.Checks = &at, 0
	case !answered(err) && j.Attempts < cfg.Pace.Retries:
		j.Attempts++
		again(30 * time.Second << min(j.Attempts-1, 6))
	default:
		j.State, j.Message, j.EndedAt, j.NextAt = "failed", message, &now, nil
		if st != nil {
			st.State, st.Message = "failed", message
		}
	}
	held, err := m.keepJob(ctx, j)
	if err != nil || !held {
		return err
	}
	switch j.State {
	case "failed":
		m.tell(ctx, "advertising-job-"+j.ID, "warning", j.Title+" Failed at "+networkLabels[j.Network], j.Message, map[string]string{"Account": j.Account, "By": j.MadeBy})
		return m.draftState(ctx, j, "failed")
	case "unsure":
		m.tell(ctx, "advertising-job-"+j.ID, "warning", "Check "+j.Title+" at "+networkLabels[j.Network], j.Message, map[string]string{"Account": j.Account, "By": j.MadeBy})
	}
	return nil
}

func (m *Module) draftState(ctx context.Context, j *Job, state string) error {
	if j.DraftID == "" {
		return nil
	}
	job := j.ID
	if state == "draft" {
		job = ""
	}
	_, err := m.DB.Exec(ctx, `UPDATE advertising_kept SET data=data||jsonb_build_object('state',$2::text,'jobId',$3::text),revision=revision+1,updated_at=$4 WHERE id::text=$1 AND kind='draft'`, j.DraftID, state, job, m.now())
	return err
}

// lookAgain searches for what an unanswered step may have made. Exactly one
// match settles it; anything else is for a person.
func (m *Module) lookAgain(ctx context.Context, j *Job, st *Step) error {
	now := m.now()
	j.State, j.NextAt = "unsure", nil
	list, err := m.candidates(ctx, j, st)
	if err == nil && len(list) == 1 {
		st.State, st.Result, st.Message = "done", list[0].ID, "Found at "+networkLabels[j.Network]+" after it did not answer"
		j.State, j.NextAt, j.Message = "queued", &now, ""
	} else if j.Data.Checks++; j.Data.Checks < 4 {
		at := now.Add(5 * time.Minute)
		j.NextAt = &at
	}
	_, err = m.keepJob(ctx, j)
	return err
}

func (m *Module) candidates(ctx context.Context, j *Job, st *Step) ([]Found, error) {
	s, err := m.open(ctx, j.connection)
	if err != nil {
		return nil, m.spent(ctx, j.connection, err)
	}
	w := &work{m: m, s: s, x: foundAccount{id: j.external, manager: j.manager, currency: j.Currency, zone: j.zone}, job: j, step: st}
	if j.Data.Draft != nil {
		w.ads = j.Data.Draft.ads(m.assetNames(ctx, j.Data.Draft))
	}
	list, err := m.networks[j.Network].look(ctx, w)
	if err != nil {
		return nil, m.spent(ctx, j.connection, err)
	}
	// What was there before it was asked for is something else, and so is
	// what this job already knows about.
	return slices.DeleteFunc(list, func(f Found) bool {
		return f.At != nil && st.SentAt != nil && f.At.Before(st.SentAt.Add(-time.Minute)) || slices.ContainsFunc(j.Steps, func(o Step) bool { return o.Result == f.ID })
	}), nil
}

func (m *Module) assetNames(ctx context.Context, d *Draft) map[string]string {
	out := map[string]string{}
	for _, p := range d.Pictures {
		if a, err := m.asset(ctx, p.Asset); err == nil {
			out[p.Asset] = a.Name
		}
	}
	return out
}

// Queue is the publishing queue, newest first.
type Queue struct {
	Jobs   []Job  `json:"jobs"`
	Total  int    `json:"total"`
	Brakes Brakes `json:"brakes"`
	// Use is how much was asked of each network today.
	Use []NetworkUse `json:"use"`
	// Counts are the jobs by state.
	Counts map[string]int `json:"counts"`
}

// NetworkUse is what was asked of a network on a day.
type NetworkUse struct {
	Network string `json:"network"`
	Day     string `json:"day"`
	Reads   int    `json:"reads"`
	Writes  int    `json:"writes"`
	// Left is what the pace still allows today.
	Left int `json:"left"`
	// HeldUntil is when the network can be asked again, and Why.
	HeldUntil *time.Time `json:"heldUntil"`
	Why       string     `json:"why"`
}

var jobGroups = map[string][]string{"working": {"queued", "working", "approval"}, "failed": {"failed", "declined"}, "unsure": {"unsure"}, "done": {"done", "cancelled"}}

func (m *Module) listJobs(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	limit, err := numberOf(r, "limit", 50, 1, 200)
	if err != nil {
		return nil, err
	}
	offset, err := numberOf(r, "offset", 0, 0, 1_000_000)
	if err != nil {
		return nil, err
	}
	states := jobGroups[r.URL.Query().Get("state")]
	out := Queue{Counts: map[string]int{}}
	if out.Jobs, err = m.jobs(ctx, m.DB, `WHERE j.account_id::text=ANY($1) AND ($2::text[] IS NULL OR j.state=ANY($2)) ORDER BY (j.state IN ('working','unsure','approval')) DESC,j.made_at DESC,j.id LIMIT $3 OFFSET $4`,
		idsOf(mine), states, limit, offset); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT state,count(*) FROM advertising_jobs WHERE account_id::text=ANY($1) GROUP BY 1`, idsOf(mine))
	if err != nil {
		return nil, err
	}
	var state string
	var n int
	if _, err = pgx.ForEachRow(rows, []any{&state, &n}, func() error {
		out.Counts[state] = n
		if states == nil || slices.Contains(states, state) {
			out.Total += n
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for i := range out.Jobs {
		m.own(&out.Jobs[i], mine)
	}
	if out.Brakes, err = m.brakes(ctx, m.DB); err != nil {
		return nil, err
	}
	out.Use, err = m.use(ctx, 1)
	return out, err
}

func (m *Module) own(j *Job, mine []Account) {
	i := slices.IndexFunc(mine, func(a Account) bool { return a.ID == j.AccountID })
	need := "buyer"
	if j.Kind == "publish" || j.Data.Change != nil && j.Data.Change.Action == "start" {
		need = "publisher"
	}
	j.Mine = i >= 0 && rank(mine[i].Level) >= rank(need)
}

// jobFor is a job the person may see, or act on.
func (m *Module) jobFor(r *http.Request, act bool) (Job, error) {
	j, err := m.job(r.Context(), r.PathValue("id"))
	if err != nil {
		return j, err
	}
	mine, err := m.readable(r)
	if err != nil {
		return j, err
	}
	if !slices.ContainsFunc(mine, func(a Account) bool { return a.ID == j.AccountID }) {
		return j, errMissing
	}
	if m.own(&j, mine); act && !j.Mine {
		return j, denied("This needs more access to %s", j.Account)
	}
	return j, nil
}

func (m *Module) readJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	j, err := m.jobFor(r, false)
	return j, err
}

func (m *Module) cancelJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	j, err := m.jobFor(r, true)
	if err != nil {
		return nil, err
	}
	message := "Cancelled by " + who(r)
	if j.Kind == "publish" && j.Done > 0 {
		message += fmt.Sprintf(". %d of %d things were made and stay paused at %s", j.Done, len(j.Steps), networkLabels[j.Network])
	}
	// A request that is out cannot be taken back, so a job ends between
	// its steps.
	tag, err := m.DB.Exec(ctx, `UPDATE advertising_jobs SET state='cancelled',message=$2,ended_at=$3,next_at=NULL WHERE id=$1 AND state IN ('approval','queued','failed','unsure','working')`, j.ID, message, m.now())
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, conflict("It has already ended")
	}
	if j.State == "approval" && m.CloseApproval != nil {
		m.CloseApproval(ctx, ApprovalKind, j.ID)
	}
	if err = m.draftState(ctx, &j, "draft"); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.job.cancel", j.ID, map[string]any{"title": j.Title, "state": j.State}, nil)
	return m.job(ctx, j.ID)
}

// retryJob goes on where a job failed, with the draft as it is now.
func (m *Module) retryJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	j, err := m.jobFor(r, true)
	if err != nil {
		return nil, err
	}
	if j.State != "failed" {
		return nil, conflict("Only a failed job can be tried again")
	}
	if j.Data.Draft != nil {
		d, err := oneKept[Draft](ctx, m, "draft", j.DraftID)
		if err != nil {
			return nil, conflict("Its draft was removed. Cancel it")
		}
		a, err := m.account(r, j.AccountID, "publisher")
		if err != nil {
			return nil, err
		}
		p, err := m.preflight(ctx, a, &d)
		if err != nil {
			return nil, err
		}
		for _, c := range p.Checks {
			if c.State == "error" {
				return nil, conflict("%s", c.Title)
			}
		}
		// What is made stays as it is.
		steps := m.networks[j.Network].steps(&d, p.Ads)
		for i := range steps {
			steps[i].State = "waiting"
			for _, o := range j.Steps {
				if o.Key == steps[i].Key && o.State == "done" {
					steps[i] = o
				}
			}
		}
		j.Steps, j.Data.Draft = steps, &d
	} else {
		for i := range j.Steps {
			if j.Steps[i].State == "failed" {
				j.Steps[i].State = "waiting"
			}
		}
	}
	tag, err := m.DB.Exec(ctx, `UPDATE advertising_jobs SET state='queued',message='',steps=$2,data=$3,next_at=$4,ended_at=NULL,attempts=0 WHERE id=$1 AND state='failed'`, j.ID, asJSON(j.Steps), asJSON(j.Data), m.now())
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, changedMeanwhile
	}
	if err = m.draftState(ctx, &j, "publishing"); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.job.retry", j.ID, nil, map[string]string{"title": j.Title})
	m.hurry()
	return m.job(ctx, j.ID)
}

// lookJob shows what the network has that a step may have made.
func (m *Module) lookJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	j, err := m.jobFor(r, true)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(j.Steps, func(s Step) bool { return s.State == "unsure" })
	if i < 0 {
		return nil, conflict("There is nothing to check")
	}
	list, err := m.candidates(r.Context(), &j, &j.Steps[i])
	if list == nil {
		list = []Found{}
	}
	return list, err
}

// Settlement says what became of an unanswered step.
type Settlement struct {
	// Found is what was made; empty means that it was not made and is to
	// be asked for again.
	Found string `json:"found"`
}

func (m *Module) settleJob(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[Settlement](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	j, err := m.jobFor(r, true)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(j.Steps, func(s Step) bool { return s.State == "unsure" })
	if j.State != "unsure" || i < 0 {
		return nil, conflict("There is nothing to settle")
	}
	st := &j.Steps[i]
	if in.Found != "" {
		if !idText.MatchString(in.Found) {
			return nil, bad("Give the ID the network shows, in digits")
		}
		list, err := m.candidates(ctx, &j, st)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(list, func(f Found) bool { return f.ID == in.Found }) {
			return nil, conflict("%s has nothing with this ID that fits", networkLabels[j.Network])
		}
		st.State, st.Result, st.Message = "done", in.Found, "Settled by "+who(r)
	} else {
		st.State, st.Message = "waiting", ""
	}
	tag, err := m.DB.Exec(ctx, `UPDATE advertising_jobs SET state='queued',message='',steps=$2,next_at=$3 WHERE id=$1 AND state='unsure'`, j.ID, asJSON(j.Steps), m.now())
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, changedMeanwhile
	}
	m.audited(r, "advertising.job.settle", j.ID, nil, in)
	m.hurry()
	return m.job(ctx, j.ID)
}

// QueueSwitch pauses the queue or lets it go on.
type QueueSwitch struct {
	Paused bool `json:"paused"`
}

func (m *Module) switchQueue(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[QueueSwitch](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	b, err := m.brakes(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	if b.QueuePaused, b.QueueBy = in.Paused, ""; in.Paused {
		b.QueueBy = who(r)
	}
	if err = m.setBrakes(ctx, m.DB, b); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.queue.switch", "queue", nil, in)
	m.hurry()
	return b, nil
}

// use reads how much was asked of the networks on the last days.
func (m *Module) use(ctx context.Context, days int) ([]NetworkUse, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	now := m.now().UTC()
	rows, err := m.DB.Query(ctx, `SELECT network,day,reads,writes,held_until,why FROM advertising_use WHERE tenant_id=$1 AND day>$2::date ORDER BY day DESC,array_position(ARRAY['meta','google','tiktok','library'],network)`, owner(ctx), day(now.AddDate(0, 0, -days)))
	return collect(rows, err, func(row pgx.CollectableRow, u *NetworkUse) error {
		var d time.Time
		err := row.Scan(&u.Network, &d, &u.Reads, &u.Writes, &u.HeldUntil, &u.Why)
		u.Day, u.Left = day(d), max(0, s.Pace.PerDay-u.Reads-u.Writes)
		if u.HeldUntil != nil && u.HeldUntil.Before(now) {
			u.HeldUntil, u.Why = nil, ""
		}
		return err
	})
}

// ApprovalKind is what the workspace's approvals are listed as.
const ApprovalKind = "advertising"

const approvalLife = 7 * 24 * time.Hour

// openApproval asks someone else to agree before a job goes on.
func (m *Module) openApproval(ctx context.Context, u platform.User, j *Job, what string) error {
	if m.Approve == nil {
		return conflict("Approvals are not available, so this cannot start")
	}
	life := approvalLife
	if j.NextAt != nil && j.NextAt.After(m.now().Add(time.Hour)) {
		life = max(life, j.NextAt.Sub(m.now())+24*time.Hour)
	}
	by := j.MadeBy
	if j.Rule != "" {
		by = "The rule " + j.Rule
	}
	text := fmt.Sprintf("%s wants to %s.\n\nAd account: %s at %s\n\nReason: %s", by, what, j.Account, networkLabels[j.Network], firstOf(j.Reason, "none given"))
	a, err := m.Approve(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: j.ID, Key: "change", SourceID: j.ID, SourceName: "Advertising", Title: clip(j.Title+": "+j.Note, 200),
		Description: text, DisallowSelf: true, SoleAdmin: true, Timeout: life, StartedBy: u, Binding: string(asJSON(j.Data.Change))})
	if err == nil {
		j.ApprovalID = a.ID
	}
	return err
}

// PermitApproval lets people who may publish in the account answer.
func (m *Module) PermitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	level, err := m.approver(ctx, a, u)
	if err != nil || rank(level) < rank("publisher") {
		return false, "This needs publisher access to the ad account"
	}
	return true, ""
}

// HideApproval keeps it from people who may not see the account.
func (m *Module) HideApproval(ctx context.Context, a approvals.Approval, u platform.User) bool {
	level, err := m.approver(ctx, a, u)
	return err != nil || level == ""
}

func (m *Module) approver(ctx context.Context, a approvals.Approval, u platform.User) (string, error) {
	var account string
	if err := m.DB.QueryRow(ctx, `SELECT account_id::text FROM advertising_jobs WHERE id::text=$1`, a.RunID).Scan(&account); err != nil {
		return "", err
	}
	return m.levelOf(ctx, u, account)
}

// levelOf is a person's level on an account outside their request.
func (m *Module) levelOf(ctx context.Context, u platform.User, account string) (string, error) {
	if u.Role == "admin" || m.UserHoldsRight != nil && m.UserHoldsRight(ctx, u.ID, ManageRight) {
		return "admin", nil
	}
	best := ""
	if m.UserHoldsRight != nil && m.UserHoldsRight(ctx, u.ID, ReadRight) {
		best = "viewer"
	}
	rows, err := m.DB.Query(ctx, `SELECT level FROM advertising_grants WHERE account_id::text=$1 AND ((kind='user' AND subject=$2) OR (kind='group' AND subject IN (SELECT group_id::text FROM iam_group_members WHERE user_id::text=$2)))`, account, u.ID)
	if err != nil {
		return "", err
	}
	var level string
	_, err = pgx.ForEachRow(rows, []any{&level}, func() error {
		if rank(level) > rank(best) {
			best = level
		}
		return nil
	})
	return best, err
}

// ApprovalResolved lets a job go on, or ends it.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	state, message, ended := "queued", "", (*time.Time)(nil)
	now := m.now()
	if a.State != "approved" {
		state, ended = "declined", &now
		message = map[string]string{"rejected": "Declined by " + a.Responder, "cancelled": "The approval was withdrawn"}[a.State]
		if message = firstOf(message, "Nobody approved it in time"); a.Message != "" {
			message += ": " + clip(a.Message, 300)
		}
	}
	if _, err := m.DB.Exec(ctx, `UPDATE advertising_jobs SET state=$2,message=$3,approved_by=CASE WHEN $2='queued' THEN $4 ELSE '' END,ended_at=$5 WHERE id::text=$1 AND state='approval'`, a.RunID, state, message, a.Responder, ended); err != nil {
		slog.ErrorContext(ctx, "Advertising: could not note an approval", "error", err)
	}
	m.hurry()
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	if n := len(one); n > 1 && one[n-1] == 'y' && !strings.ContainsRune("aeou", rune(one[n-2])) {
		return fmt.Sprintf("%d %sies", n, strings.TrimSuffix(one, "y"))
	}
	return fmt.Sprintf("%d %ss", n, one)
}
