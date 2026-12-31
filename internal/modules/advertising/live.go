package advertising

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Change is a change to what already runs, or waits to.
type Change struct {
	AccountID string `json:"accountId"`
	// Level is campaign, set or ad.
	Level string `json:"level"`
	ID    string `json:"id"`
	// Action is start, pause, budget or negatives.
	Action string `json:"action"`
	// Budget is the new one, a day's or in total as it is now, in
	// millionths; Was is the one the person saw.
	Budget int64  `json:"budget"`
	Was    int64  `json:"was"`
	Reason string `json:"reason"`
	// Confirm says the person looked twice at a change above 50%.
	Confirm  bool      `json:"confirm"`
	Keywords []Keyword `json:"keywords"`

	// The rest is for the queue.
	Name string `json:"name"`
	// After is the job whose campaign this starts.
	After string     `json:"after,omitempty"`
	At    *time.Time `json:"at,omitempty"`
	// Amount is the day's budget that was agreed to.
	Amount  int64    `json:"amount"`
	Rule    string   `json:"rule,omitempty"`
	Targets []string `json:"targets,omitempty"`
	// Kind is the budget's: daily or total.
	Kind string `json:"kind,omitempty"`
}

var levelNames = map[string]string{"campaign": "campaign", "set": "ad set", "ad": "ad"}

func (m *Module) mustApproveStart(s Settings, daily int64) bool {
	return s.Approval.Start == "always" || s.Approval.Start == "above" && daily > s.Approval.StartAbove
}

// thingNow is what the last reading knows of a campaign, ad set or ad.
type thingNow struct {
	name, state, budgetKind, campaign string
	budget                            *int64
	// daily is what it and what is in it may spend a day.
	daily int64
	// parents says whether everything above it runs.
	parents bool
}

func (m *Module) known(ctx context.Context, account, level, id string) (thingNow, error) {
	var x thingNow
	var q string
	switch level {
	case "campaign":
		q = `SELECT c.name,c.state,c.budget_kind,c.external_id,c.budget,COALESCE(CASE WHEN c.budget_kind='total' THEN c.budget/30 ELSE c.budget END,(SELECT sum(budget) FROM advertising_sets s WHERE s.account_id=c.account_id AND s.campaign=c.external_id AND s.state<>'removed' AND s.budget_kind='daily'),0)::bigint,true
 FROM advertising_campaigns c WHERE c.account_id=$1 AND c.external_id=$2`
	case "set":
		q = `SELECT s.name,s.state,s.budget_kind,s.campaign,s.budget,COALESCE(CASE WHEN s.budget_kind='total' THEN s.budget/30 ELSE s.budget END,0)::bigint,c.state<>'paused' AND c.state<>'removed'
 FROM advertising_sets s JOIN advertising_campaigns c ON c.account_id=s.account_id AND c.external_id=s.campaign WHERE s.account_id=$1 AND s.external_id=$2`
	case "ad":
		q = `SELECT d.name,d.state,'',d.campaign,NULL::bigint,0::bigint,true FROM advertising_ads d WHERE d.account_id=$1 AND d.external_id=$2`
	default:
		return x, bad("Say whether it is a campaign, an ad set (set) or an ad")
	}
	err := m.DB.QueryRow(ctx, q, account, id).Scan(&x.name, &x.state, &x.budgetKind, &x.campaign, &x.budget, &x.daily, &x.parents)
	if missing(err) {
		err = &refusal{404, "No such " + levelNames[level] + " in this account"}
	} else if err == nil && x.state == "removed" {
		err = conflict("%s was removed at the network", x.name)
	}
	return x, err
}

// changeInput takes a change from a person.
func (m *Module) changeInput(w http.ResponseWriter, r *http.Request) (any, error) {
	c, ok := input[Change](w, r)
	if !ok {
		return raw{}, nil
	}
	need := "buyer"
	if c.Action == "start" {
		need = "publisher"
	}
	a, err := m.account(r, c.AccountID, need)
	if err != nil {
		return nil, err
	}
	// Only what a person may say.
	c = Change{AccountID: a.ID, Level: c.Level, ID: c.ID, Action: c.Action, Budget: c.Budget, Was: c.Was, Reason: c.Reason, Confirm: c.Confirm, Keywords: c.Keywords}
	if c.Reason = line(c.Reason, 500); c.Reason == "" {
		return nil, bad("Give a reason. It is kept in Activity")
	}
	j, err := m.change(r.Context(), platform.CurrentUser(r), a, c)
	if err != nil {
		return nil, err
	}
	m.audited(r, "advertising."+c.Action, j.ID, nil, map[string]any{"account": a.Name, "what": j.Title, "change": j.Note, "reason": c.Reason})
	return j, nil
}

// change checks a change and puts it in the queue, behind an approval where
// the settings ask for one. People, rules and AI clients all come this way.
func (m *Module) change(ctx context.Context, u platform.User, a Account, c Change) (Job, error) {
	c.AccountID = a.ID
	b, err := m.brakes(ctx, m.DB)
	if err != nil {
		return Job{}, err
	}
	s, err := m.settings(ctx)
	if err != nil {
		return Job{}, err
	}
	if b.Stopped && c.Action != "pause" {
		return Job{}, conflict("Every ad is paused by %s: %s", b.StoppedBy, b.Why)
	}
	x := thingNow{name: c.Name, daily: c.Amount, parents: true}
	if c.After == "" {
		if !idText.MatchString(c.ID) {
			return Job{}, bad("Give the ID the network shows, in digits")
		}
		if x, err = m.known(ctx, a.ID, c.Level, c.ID); err != nil {
			return Job{}, err
		}
		var open bool
		if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM advertising_jobs WHERE account_id=$1 AND kind='change' AND state IN ('approval','queued','working','unsure') AND data->'change'->>'id'=$2 AND data->'change'->>'action'=$3)`,
			a.ID, c.ID, c.Action).Scan(&open); err != nil {
			return Job{}, err
		}
		if open {
			return Job{}, conflict("The same change to %s is already in the Publishing Queue", x.name)
		}
	}
	c.Name = x.name
	j := Job{ID: platform.ID(), AccountID: a.ID, Account: a.Name, Network: a.Network, Kind: "change", Title: x.name, MadeBy: u.Username, UserID: u.ID, Rule: c.Rule, Reason: c.Reason, NextAt: c.At}
	approve, what := false, ""
	switch c.Action {
	case "pause":
		j.Note, j.Urgent = "Pause the "+levelNames[c.Level], true
	case "start":
		from := m.now()
		if c.At != nil {
			from = *c.At
		}
		if c.Amount = x.daily; c.After == "" && x.state == "running" {
			return Job{}, conflict("%s already runs", x.name)
		}
		if c.Amount > 0 && x.parents {
			if _, err = m.headroom(ctx, a, c.Amount, from); err != nil {
				return Job{}, err
			}
		}
		j.Note = "Start the " + firstOf(levelNames[c.Level], "campaign")
		if c.Amount > 0 {
			j.Note += ", up to " + inMoney(c.Amount, a.Currency) + " a day"
		}
		approve, what = m.mustApproveStart(s, c.Amount), "start "+x.name
		if c.Amount > 0 {
			what += ", which may spend up to " + inMoney(c.Amount, a.Currency) + " a day"
		}
	case "budget":
		switch {
		case x.budget == nil:
			return Job{}, conflict("%s has no budget of its own. Change it where the budget is", x.name)
		case c.Budget <= 0 || c.Budget > 1e15:
			return Job{}, bad("A budget is more than zero")
		case c.Was != 0 && c.Was != *x.budget:
			return Job{}, conflict("The budget changed meanwhile. It is %s now", inMoney(*x.budget, a.Currency))
		case c.Budget == *x.budget:
			return Job{}, bad("That is the budget it has")
		}
		c.Was, c.Kind = *x.budget, x.budgetKind
		more := c.Budget - c.Was
		if off := max(more, -more); off > c.Was/2 && !c.Confirm {
			return Job{}, conflict("This changes the budget by %d%%. Look at the new amount again and confirm it", scaled(off, 100, max(c.Was, 1)))
		}
		if more > 0 && (x.state == "running" || x.state == "review" || x.state == "attention") && x.parents {
			extra := more
			if c.Kind == "total" {
				extra = more / 30
			}
			if _, err = m.headroom(ctx, a, extra, m.now()); err != nil {
				return Job{}, err
			}
		}
		unit := " a day"
		if c.Kind == "total" {
			unit = " in total"
		}
		j.Note = "Budget " + inMoney(c.Was, a.Currency) + " to " + inMoney(c.Budget, a.Currency) + unit
		approve = more > 0 && (s.Approval.Raise == "always" || s.Approval.Raise == "above" && scaled(more, 100, max(c.Was, 1)) > int64(s.Approval.RaisePercent))
		what = "raise the budget of " + x.name + " from " + inMoney(c.Was, a.Currency) + " to " + inMoney(c.Budget, a.Currency) + unit
	case "negatives":
		if c.Keywords = keywords(c.Keywords); a.Network != Google || c.Level != "campaign" {
			return Job{}, bad("Only Google campaigns take negative keywords")
		}
		if len(c.Keywords) == 0 || len(c.Keywords) > 200 {
			return Job{}, bad("Give 1 to 200 negative keywords")
		}
		j.Note = "Add " + plural(len(c.Keywords), "negative keyword")
	default:
		return Job{}, bad("The change is start, pause, budget or negatives")
	}
	if c.After == "" {
		j.Steps = []Step{{Key: c.Action, Kind: c.Action, Title: j.Note, Level: c.Level, Target: c.ID}}
	}
	j.Data.Change = &c
	if approve {
		j.State = "approval"
	}
	if err = m.queue(ctx, m.DB, &j); err != nil {
		return Job{}, err
	}
	if approve {
		// The job is there first: who may answer is read from it.
		if err = m.openApproval(ctx, u, &j, what); err != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM advertising_jobs WHERE id=$1 AND state='approval'`, j.ID)
			return Job{}, err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE advertising_jobs SET approval_id=$2 WHERE id=$1`, j.ID, j.ApprovalID); err != nil {
			return Job{}, err
		}
	}
	m.hurry()
	return m.job(ctx, j.ID)
}

// prepare looks again right before a change is made: the job it waits for,
// the limits, and what the network says now.
func (m *Module) prepare(ctx context.Context, s session, j *Job) error {
	c := j.Data.Change
	a := Account{ID: j.AccountID, Name: j.Account, Network: j.Network, Currency: j.Currency}
	x := foundAccount{id: j.external, manager: j.manager, currency: j.Currency, zone: j.zone}
	if j.Done > 0 {
		return nil
	}
	if c.After != "" && len(j.Steps) == 0 {
		p, err := m.job(ctx, c.After)
		if err != nil {
			return conflict("The campaign it was to start is gone")
		}
		switch p.State {
		case "done":
		case "cancelled", "declined":
			return conflict("The campaign was not published")
		default:
			return &later{5 * time.Minute, "Waits for the campaign to be made"}
		}
		j.Steps = m.startSteps(p)
	}
	w := m.networks[j.Network]
	switch c.Action {
	case "start":
		if c.Level == "campaign" && c.ID != "" {
			// What was published with a campaign starts with it.
			list, err := m.jobs(ctx, m.DB, `WHERE j.account_id=$1 AND j.kind='publish' AND j.state='done' AND NOT j.started ORDER BY j.made_at`, j.AccountID)
			if err != nil {
				return err
			}
			for _, p := range list {
				if p.Data.Draft != nil && (p.Data.Draft.CampaignID == c.ID || slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Key == "campaign" && s.Result == c.ID })) {
					j.Steps = m.startSteps(p)
					break
				}
			}
		}
		amount := c.Amount
		for _, st := range j.Steps {
			if st.Level != "campaign" {
				continue
			}
			now, err := w.current(ctx, s, x, st.Level, st.Target)
			if err != nil {
				return err
			}
			if now.budget != nil && now.budgetKind == "daily" {
				amount = *now.budget
			}
		}
		if amount > c.Amount {
			return conflict("Its budget is now %s a day, more than the %s that was agreed to. Start it again", inMoney(amount, j.Currency), inMoney(c.Amount, j.Currency))
		}
		if amount > 0 {
			if _, err := m.headroom(ctx, a, amount, m.now()); err != nil {
				return err
			}
		}
	case "budget":
		now, err := w.current(ctx, s, x, c.Level, c.ID)
		if err != nil {
			return err
		}
		if now.budget == nil || *now.budget != c.Was {
			said := "none"
			if now.budget != nil {
				said = inMoney(*now.budget, j.Currency)
			}
			return conflict("Someone changed the budget at %s meanwhile: it is %s, not %s", networkLabels[j.Network], said, inMoney(c.Was, j.Currency))
		}
		if more := c.Budget - c.Was; more > 0 && now.state == "running" {
			if c.Kind == "total" {
				more /= 30
			}
			if _, err = m.headroom(ctx, a, more, m.now()); err != nil {
				return err
			}
		}
	}
	return nil
}

// startSteps turn on what a job made, the campaign last.
func (m *Module) startSteps(p Job) []Step {
	out := []Step{}
	for _, level := range []string{"ad", "set", "campaign"} {
		for _, s := range p.Steps {
			if s.Level == level && s.Result != "" && s.State == "done" {
				out = append(out, Step{Key: "start:" + level + ":" + s.Result, Kind: "start", Title: "Start " + strings.TrimPrefix(s.Title, "Make "), State: "waiting", Level: level, Target: s.Result})
			}
		}
	}
	return out
}

// do makes one step of a change.
func (m *Module) do(ctx context.Context, w *work) (string, error) {
	n, c, st := m.networks[w.job.Network], w.job.Data.Change, w.step
	switch st.Kind {
	case "start", "pause":
		return st.Target, n.turn(ctx, w.s, w.x, st.Level, st.Target, st.Kind == "start")
	case "budget":
		return st.Target, n.setBudget(ctx, w.s, w.x, st.Level, st.Target, c.Budget)
	case "negatives":
		return st.Target, m.networks[Google].(*google).addNegatives(ctx, w.s, w.x, st.Target, c.Keywords)
	}
	return "", bad("Unknown change %s", st.Kind)
}

var levelTables = map[string]string{"campaign": "advertising_campaigns", "set": "advertising_sets", "ad": "advertising_ads"}

// finished notes at once what a done job changed, so that the pages and the
// limits do not wait for the next reading.
func (m *Module) finished(ctx context.Context, j *Job) error {
	now := m.now()
	if c := j.Data.Change; c != nil {
		for _, s := range j.Steps {
			table := levelTables[s.Level]
			if table == "" {
				continue
			}
			var err error
			switch s.Kind {
			case "start":
				_, err = m.DB.Exec(ctx, `UPDATE `+table+` SET state='running' WHERE account_id=$1 AND external_id=$2`, j.AccountID, s.Target)
			case "pause":
				_, err = m.DB.Exec(ctx, `UPDATE `+table+` SET state='paused' WHERE account_id=$1 AND external_id=$2`, j.AccountID, s.Target)
			case "budget":
				_, err = m.DB.Exec(ctx, `UPDATE `+table+` SET budget=$3 WHERE account_id=$1 AND external_id=$2`, j.AccountID, s.Target, c.Budget)
			}
			if err != nil {
				return err
			}
			if s.Kind == "start" && s.Level == "campaign" {
				if _, err = m.DB.Exec(ctx, `UPDATE advertising_jobs SET started=true WHERE account_id=$1 AND kind='publish' AND steps @> $2::jsonb`, j.AccountID, asJSON([]map[string]string{{"key": "campaign", "result": s.Target}})); err != nil {
					return err
				}
			}
		}
		if c.After != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE advertising_jobs SET started=true WHERE id::text=$1`, c.After)
		}
	}
	if d := j.Data.Draft; d != nil {
		campaign := d.CampaignID
		sets := map[string]string{}
		for _, s := range d.Sets {
			sets[s.ID] = s.ExternalID
		}
		ads := d.ads(m.assetNames(ctx, d))
		for _, s := range j.Steps {
			var err error
			switch {
			case s.Key == "campaign":
				campaign = s.Result
				var budget *int64
				kind := ""
				if d.BudgetAt == "campaign" {
					budget, kind = &d.Budget, "daily"
				}
				_, err = m.DB.Exec(ctx, `INSERT INTO advertising_campaigns(account_id,external_id,name,state,network_state,objective,budget,budget_kind,seen_at,tenant_id) VALUES($1,$2,$3,'paused','PAUSED',$4,$5,$6,$7,$8) ON CONFLICT(account_id,external_id) DO NOTHING`,
					j.AccountID, campaign, d.Name, d.Objective, budget, kind, now, j.tenant)
			case s.Level == "set":
				i := slices.IndexFunc(d.Sets, func(x AdSet) bool { return s.Key == "set:"+x.ID })
				if i < 0 {
					continue
				}
				sets[d.Sets[i].ID] = s.Result
				var budget *int64
				kind := ""
				if d.BudgetAt == "set" {
					budget, kind = &d.Sets[i].Budget, "daily"
				}
				_, err = m.DB.Exec(ctx, `INSERT INTO advertising_sets(account_id,external_id,campaign,name,state,network_state,goal,budget,budget_kind,seen_at,tenant_id) VALUES($1,$2,$3,$4,'paused','PAUSED',$5,$6,$7,$8,$9) ON CONFLICT(account_id,external_id) DO NOTHING`,
					j.AccountID, s.Result, campaign, d.Sets[i].Name, d.Sets[i].Goal, budget, kind, now, j.tenant)
			case s.Level == "ad":
				i := slices.IndexFunc(ads, func(x PlannedAd) bool { return s.Key == adKey(x) })
				if i < 0 {
					continue
				}
				x := ads[i]
				t := d.Texts[slices.IndexFunc(d.Texts, func(t AdText) bool { return t.ID == x.Text })]
				p := d.Pictures[slices.IndexFunc(d.Pictures, func(p AdPicture) bool { return p.ID == x.Picture })]
				_, err = m.DB.Exec(ctx, `INSERT INTO advertising_ads(account_id,external_id,campaign,adset,name,state,network_state,headline,body,link,button,asset_id,job_id,seen_at,first_at,tenant_id)
 VALUES($1,$2,$3,$4,$5,'paused','PAUSED',$6,$7,$8,$9,$10,$11,$12,$12,$13) ON CONFLICT(account_id,external_id) DO UPDATE SET asset_id=$10,job_id=$11`,
					j.AccountID, s.Result, campaign, sets[x.Set], x.Name, t.Headline, t.Text, d.Link, d.Button, p.Asset, j.ID, now, j.tenant)
			}
			if err != nil {
				return err
			}
		}
		if err := m.draftState(ctx, j, "published"); err != nil {
			return err
		}
	}
	// Read the account soon, to have it as the network does.
	if _, err := m.DB.Exec(ctx, `UPDATE advertising_accounts SET next_at=LEAST(next_at,$2) WHERE id=$1 AND used`, j.AccountID, now.Add(2*time.Minute)); err != nil {
		return err
	}
	title := j.Title + ": " + j.Note
	if j.Kind == "publish" {
		title = j.Title + " Is Published, Paused"
	}
	m.tell(ctx, "advertising-job-"+j.ID, "info", title, "Done at "+networkLabels[j.Network]+" in "+j.Account+".", map[string]string{"By": firstOf(j.Rule, j.MadeBy)})
	return nil
}

func adKey(a PlannedAd) string { return "ad:" + a.Set + ":" + a.Picture + ":" + a.Text }

// tell sends an alert. Without alerts it is only on the pages.
func (m *Module) tell(ctx context.Context, key, level, title, message string, details map[string]string) {
	if m.Notify == nil {
		return
	}
	if err := m.Notify(ctx, alerts.Event{Key: key, Type: alerts.Advertising, Level: level, Title: title, Message: message, Details: details}); err != nil {
		slog.WarnContext(ctx, "Advertising: an alert was not sent", "error", err)
	}
}

// pauseAll puts a pause of every running campaign in the queue, in one
// account or all of them, and returns how many there are.
func (m *Module) pauseAll(ctx context.Context, q executor, account, reason, by, user string) (int, error) {
	db, ok := q.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		db = m.DB
	}
	rows, err := db.Query(ctx, `SELECT a.id::text,a.network,c.external_id,c.name FROM advertising_campaigns c JOIN advertising_accounts a ON a.id=c.account_id
 WHERE a.tenant_id=$1 AND a.used AND ($2='' OR a.id::text=$2) AND c.state IN ('running','review','attention')
 AND NOT EXISTS(SELECT 1 FROM advertising_jobs j WHERE j.account_id=a.id AND j.urgent AND j.state IN ('queued','working') AND j.steps @> jsonb_build_array(jsonb_build_object('target',c.external_id)))
 ORDER BY a.network,a.id,lower(c.name)`, owner(ctx), account)
	type row struct{ account, network, id, name string }
	list, err := collect(rows, err, func(r pgx.CollectableRow, x *row) error { return r.Scan(&x.account, &x.network, &x.id, &x.name) })
	if err != nil {
		return 0, err
	}
	jobs := map[string]*Job{}
	order := []*Job{}
	for _, x := range list {
		j := jobs[x.account]
		if j == nil {
			j = &Job{ID: platform.ID(), AccountID: x.account, Network: x.network, Kind: "change", MadeBy: by, UserID: user, Reason: reason, Urgent: true, Data: JobData{Change: &Change{Level: "campaign", Action: "pause", Reason: reason}}}
			jobs[x.account] = j
			order = append(order, j)
		}
		j.Steps = append(j.Steps, Step{Key: "pause:" + x.id, Kind: "pause", Title: "Pause " + x.name, Level: "campaign", Target: x.id})
	}
	for _, j := range order {
		j.Title, j.Note = "Pause All Ads", "Pause "+plural(len(j.Steps), "campaign")
		if err = m.queue(ctx, q, j); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// StopInput pauses every ad, or lets changes go on.
type StopInput struct {
	Stop   bool   `json:"stop"`
	Reason string `json:"reason"`
}

// Stopped says what Pause All Ads did.
type Stopped struct {
	Brakes Brakes `json:"brakes"`
	// Campaigns are being paused.
	Campaigns int `json:"campaigns"`
}

// SetStoppedTx is Pause All Ads: it stops the queue and every rule, and
// pauses every running campaign. Lifting it starts nothing.
func (m *Module) SetStoppedTx(ctx context.Context, tx pgx.Tx, u platform.User, stop bool, reason string) error {
	_, err := m.stopTx(tenant.With(ctx, tenant.Platform), tx, u, stop, reason)
	if err == nil {
		m.hurry()
	}
	return err
}

func (m *Module) stopTx(ctx context.Context, tx pgx.Tx, u platform.User, stop bool, reason string) (Stopped, error) {
	b, err := m.brakes(ctx, tx)
	if err != nil {
		return Stopped{}, err
	}
	now := m.now()
	b.Stopped, b.StoppedBy, b.StoppedAt, b.Why = stop, "", nil, ""
	n := 0
	if stop {
		b.StoppedBy, b.StoppedAt, b.Why = u.Username, &now, clip(reason, 500)
		if n, err = m.pauseAll(ctx, tx, "", firstOf(reason, "Pause All Ads"), u.Username, u.ID); err != nil {
			return Stopped{}, err
		}
	}
	return Stopped{b, n}, m.setBrakes(ctx, tx, b)
}

// ExplainStoppedTx keeps the reason given after Pause All Ads.
func (m *Module) ExplainStoppedTx(ctx context.Context, tx pgx.Tx, _ platform.User, reason string) error {
	ctx = tenant.With(ctx, tenant.Platform)
	b, err := m.brakes(ctx, tx)
	if err != nil || !b.Stopped {
		return err
	}
	b.Why = clip(reason, 500)
	return m.setBrakes(ctx, tx, b)
}

// IsStopped and Running are for the Kill Switches page.
func (m *Module) IsStopped(ctx context.Context) (bool, error) {
	b, err := m.brakes(tenant.With(ctx, tenant.Platform), m.DB)
	return b.Stopped, err
}

func (m *Module) Running(ctx context.Context) (int, error) {
	var n int
	err := m.DB.QueryRow(tenant.With(ctx, tenant.Platform), `SELECT count(*) FROM advertising_campaigns c JOIN advertising_accounts a ON a.id=c.account_id WHERE a.used AND a.tenant_id=$1 AND c.state='running'`, int64(tenant.Platform)).Scan(&n)
	return n, err
}

// stopAds is Pause All Ads on the workspace's own page. Anyone who may
// pause every account may use it; only who manages Advertising lifts it.
func (m *Module) stopAds(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[StopInput](w, r)
	if !ok {
		return raw{}, nil
	}
	if !m.manages(r) {
		return nil, denied("This needs the Manage advertising right")
	}
	if in.Reason = line(in.Reason, 500); in.Reason == "" {
		return nil, bad("Give a reason. It is kept in Activity")
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	out, err := m.stopTx(ctx, tx, platform.CurrentUser(r), in.Stop, in.Reason)
	if err == nil && m.SwitchRecorded != nil {
		err = m.SwitchRecorded(ctx, tx, r, in.Stop, in.Reason)
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.stop", "advertising", nil, map[string]any{"stop": in.Stop, "reason": in.Reason, "campaigns": out.Campaigns})
	m.hurry()
	return out, nil
}

// SetRow is an ad set with its numbers over the period.
type SetRow struct {
	AccountID  string `json:"accountId"`
	Account    string `json:"account"`
	Network    string `json:"network"`
	Currency   string `json:"currency"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	CampaignID string `json:"campaignId"`
	Campaign   string `json:"campaign"`
	State      string `json:"state"`
	Goal       string `json:"goal"`
	Budget     *int64 `json:"budget"`
	BudgetKind string `json:"budgetKind"`
	Numbers
}

// AdRow is an ad with its numbers over the period.
type AdRow struct {
	AccountID    string     `json:"accountId"`
	Account      string     `json:"account"`
	Network      string     `json:"network"`
	Currency     string     `json:"currency"`
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	CampaignID   string     `json:"campaignId"`
	Campaign     string     `json:"campaign"`
	SetID        string     `json:"setId"`
	Set          string     `json:"set"`
	State        string     `json:"state"`
	NetworkState string     `json:"networkState"`
	Message      string     `json:"message"`
	Headline     string     `json:"headline"`
	Body         string     `json:"body"`
	Link         string     `json:"link"`
	AssetID      string     `json:"assetId"`
	FirstAt      *time.Time `json:"firstAt"`
	Numbers
}

// Numbers are what an ad set or ad cost and did.
type Numbers struct {
	Spend         int64   `json:"spend"`
	Impressions   int64   `json:"impressions"`
	Clicks        int64   `json:"clicks"`
	Results       float64 `json:"results"`
	CostPerResult *int64  `json:"costPerResult"`
}

func (n *Numbers) work() {
	if n.Results > 0 {
		v := int64(float64(n.Spend) / n.Results)
		n.CostPerResult = &v
	}
}

// Rows is a page of ad sets or ads.
type Rows[T any] struct {
	Since string `json:"since"`
	Until string `json:"until"`
	Total int    `json:"total"`
	Rows  []T    `json:"rows"`
}

type listing struct {
	since, until   string
	ids            []string
	network, state string
	term, campaign string
	limit, offset  int
	// assets keeps the ads that show one of these pictures or videos, and
	// unlinked those that show none of the library.
	assets   []string
	unlinked bool
}

// listed reads the filters the lists of ad sets and ads share.
func (m *Module) listed(w http.ResponseWriter, r *http.Request) (listing, bool, error) {
	_, since, until, ok := m.period(w, r)
	if !ok {
		return listing{}, false, nil
	}
	q := r.URL.Query()
	l := listing{since: day(since), until: day(until), network: q.Get("network"), state: q.Get("state"), term: strings.ToLower(line(q.Get("q"), 200)), campaign: clip(q.Get("campaign"), 40), ids: []string{}}
	if l.state != "" && l.state != "all" && !slices.Contains(campaignStates, l.state) {
		return l, false, bad("state is all, %s", strings.Join(campaignStates, ", "))
	}
	if v := q.Get("assets"); v != "" {
		l.assets = strings.Split(clip(v, 40*mostChosen), ",")
	}
	l.unlinked = q.Get("unlinked") == "true"
	accounts, err := m.readable(r)
	if err != nil {
		return l, false, err
	}
	for _, a := range accounts {
		if want := q.Get("account"); (want == "" || a.ID == want) && (l.network == "" || a.Network == l.network) {
			l.ids = append(l.ids, a.ID)
		}
	}
	if l.limit, err = numberOf(r, "limit", 50, 1, 200); err == nil {
		l.offset, err = numberOf(r, "offset", 0, 0, 1_000_000)
	}
	return l, err == nil, err
}

const listFilter = ` WHERE a.id::text=ANY($1) AND ($4='all' OR x.state=$4 OR ($4='' AND (x.state IN ('running','attention','review') OR COALESCE(d.spend,0)>0))) AND ($5='' OR strpos(lower(x.name),$5)>0 OR x.external_id=$5) AND ($6='' OR x.campaign=$6)
 ORDER BY COALESCE(d.spend,0) DESC,lower(x.name),x.external_id LIMIT $7 OFFSET $8`

func (m *Module) listSets(w http.ResponseWriter, r *http.Request) (any, error) {
	l, ok, err := m.listed(w, r)
	if !ok {
		return raw{}, err
	}
	out := Rows[SetRow]{Since: l.since, Until: l.until}
	rows, err := m.DB.Query(r.Context(), `SELECT a.id::text,a.name,a.network,a.currency,x.external_id,x.name,x.campaign,COALESCE(c.name,''),x.state,x.goal,x.budget,x.budget_kind,COALESCE(d.spend,0),COALESCE(d.impressions,0),COALESCE(d.clicks,0),COALESCE(d.results,0),count(*) OVER()
 FROM advertising_sets x JOIN advertising_accounts a ON a.id=x.account_id LEFT JOIN advertising_campaigns c ON c.account_id=x.account_id AND c.external_id=x.campaign
 LEFT JOIN (SELECT n.account_id,g.adset,sum(n.spend)::bigint spend,sum(n.impressions)::bigint impressions,sum(n.clicks)::bigint clicks,sum(n.results) results FROM advertising_ad_days n JOIN advertising_ads g ON g.account_id=n.account_id AND g.external_id=n.ad
  WHERE n.account_id::text=ANY($1) AND n.day BETWEEN $2::date AND $3::date GROUP BY 1,2) d ON d.account_id=x.account_id AND d.adset=x.external_id`+listFilter,
		l.ids, l.since, l.until, l.state, l.term, l.campaign, l.limit, l.offset)
	out.Rows, err = collect(rows, err, func(row pgx.CollectableRow, x *SetRow) error {
		err := row.Scan(&x.AccountID, &x.Account, &x.Network, &x.Currency, &x.ID, &x.Name, &x.CampaignID, &x.Campaign, &x.State, &x.Goal, &x.Budget, &x.BudgetKind, &x.Spend, &x.Impressions, &x.Clicks, &x.Results, &out.Total)
		x.work()
		return err
	})
	return out, err
}

func (m *Module) listAds(w http.ResponseWriter, r *http.Request) (any, error) {
	l, ok, err := m.listed(w, r)
	if !ok {
		return raw{}, err
	}
	out := Rows[AdRow]{Since: l.since, Until: l.until}
	rows, err := m.DB.Query(r.Context(), `SELECT a.id::text,a.name,a.network,a.currency,x.external_id,x.name,x.campaign,COALESCE(c.name,''),x.adset,COALESCE(s.name,''),x.state,x.network_state,x.message,x.headline,x.body,x.link,x.asset_id,x.first_at,COALESCE(d.spend,0),COALESCE(d.impressions,0),COALESCE(d.clicks,0),COALESCE(d.results,0),count(*) OVER()
 FROM advertising_ads x JOIN advertising_accounts a ON a.id=x.account_id LEFT JOIN advertising_campaigns c ON c.account_id=x.account_id AND c.external_id=x.campaign
 LEFT JOIN advertising_sets s ON s.account_id=x.account_id AND s.external_id=x.adset
 LEFT JOIN (SELECT account_id,ad,sum(spend)::bigint spend,sum(impressions)::bigint impressions,sum(clicks)::bigint clicks,sum(results) results FROM advertising_ad_days
  WHERE account_id::text=ANY($1) AND day BETWEEN $2::date AND $3::date GROUP BY 1,2) d ON d.account_id=x.account_id AND d.ad=x.external_id`+strings.Replace(listFilter, "\n ORDER", " AND ($9::text[] IS NULL OR x.asset_id=ANY($9)) AND (NOT $10 OR x.asset_id='')\n ORDER", 1),
		l.ids, l.since, l.until, l.state, l.term, l.campaign, l.limit, l.offset, l.assets, l.unlinked)
	out.Rows, err = collect(rows, err, func(row pgx.CollectableRow, x *AdRow) error {
		err := row.Scan(&x.AccountID, &x.Account, &x.Network, &x.Currency, &x.ID, &x.Name, &x.CampaignID, &x.Campaign, &x.SetID, &x.Set, &x.State, &x.NetworkState, &x.Message, &x.Headline, &x.Body, &x.Link, &x.AssetID, &x.FirstAt, &x.Spend, &x.Impressions, &x.Clicks, &x.Results, &out.Total)
		x.work()
		return err
	})
	return out, err
}

// AdLink ties an ad to the picture or video it shows.
type AdLink struct {
	AssetID string `json:"assetId"`
}

func (m *Module) linkAd(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[AdLink](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	a, err := m.account(r, r.PathValue("account"), "creator")
	if err != nil {
		return nil, err
	}
	if in.AssetID != "" {
		if _, err = m.asset(ctx, in.AssetID); err != nil {
			return nil, err
		}
	}
	tag, err := m.DB.Exec(ctx, `UPDATE advertising_ads SET asset_id=$3,asset_by=$4 WHERE account_id=$1 AND external_id=$2`, a.ID, r.PathValue("id"), in.AssetID, who(r))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, errMissing
	}
	m.audited(r, "advertising.ad.link", a.ID+"/"+r.PathValue("id"), nil, in)
	return nil, nil
}

// bringAd puts an ad's picture in the library and ties them together.
func (m *Module) bringAd(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	a, err := m.account(r, r.PathValue("account"), "creator")
	if err != nil {
		return nil, err
	}
	var name, picture, asset, headline, body, button string
	if err = m.DB.QueryRow(ctx, `SELECT name,picture,asset_id,headline,body,button FROM advertising_ads WHERE account_id=$1 AND external_id=$2`, a.ID, r.PathValue("id")).Scan(&name, &picture, &asset, &headline, &body, &button); err != nil {
		return nil, err
	}
	if asset != "" {
		return m.asset(ctx, asset)
	}
	if picture == "" {
		return nil, conflict("%s gave no picture for this ad. Upload it to the library and link it", networkLabels[a.Network])
	}
	f, err := m.fetchPicture(ctx, picture)
	if err != nil {
		return nil, err
	}
	as, err := m.add(ctx, platform.CurrentUser(r), Asset{Name: name, Kind: "image", Source: "imported", Headline: headline, Body: body, Button: button}, f)
	if err != nil {
		return nil, err
	}
	if _, err = m.DB.Exec(ctx, `UPDATE advertising_ads SET asset_id=$3,asset_by=$4 WHERE account_id=$1 AND external_id=$2`, a.ID, r.PathValue("id"), as.ID, who(r)); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.ad.import", a.ID+"/"+r.PathValue("id"), nil, map[string]string{"asset": as.ID})
	return as, nil
}

// fetchPicture downloads a picture of an ad from its network.
func (m *Module) fetchPicture(ctx context.Context, link string) (File, error) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	client := m.Client
	if client == nil {
		client = guardedClient
	}
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return File{}, bad("The network gave no address for the picture")
	}
	res, err := client.Do(req)
	if err != nil {
		return File{}, &refusal{502, "The network's picture could not be downloaded"}
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return File{}, &refusal{502, fmt.Sprintf("The network's picture could not be downloaded (%d). Read the account again, then retry", res.StatusCode)}
	}
	return m.store(ctx, res.Body, "image")
}
