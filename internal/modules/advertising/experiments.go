package advertising

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// An experiment compares ads that already run, and stops by itself: when
// one side is clearly better, or on its last day.

// Experiment is one.
type Experiment struct {
	Kept
	Name string `json:"name"`
	// Question is what it tests, such as a pattern.
	Question  string `json:"question"`
	AccountID string `json:"accountId"`
	// Level is what the sides hold: campaign, set or ad.
	Level string `json:"level"`
	Sides []Side `json:"sides"`
	// Metric is costPerResult, resultRate or clickRate.
	Metric string `json:"metric"`
	// Needed is how many results (or clicks) each side needs.
	Needed int `json:"needed"`
	// Days is the most it runs.
	Days int `json:"days"`
	// Pause pauses the sides that lost.
	Pause bool `json:"pause"`
	// State is running, decided, open (it ended without a winner) or
	// stopped.
	State     string     `json:"state"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
	Winner    int        `json:"winner"`
	Result    string     `json:"result"`
	OwnerID   string     `json:"ownerId"`
}

// Side is one of 2 to 4 things compared.
type Side struct {
	Name string   `json:"name"`
	IDs  []string `json:"ids"`
}

// SideNow is a side with its numbers so far.
type SideNow struct {
	Name        string  `json:"name"`
	Spend       int64   `json:"spend"`
	Impressions int64   `json:"impressions"`
	Clicks      int64   `json:"clicks"`
	Results     float64 `json:"results"`
	Value       any     `json:"value"`
	// Low and High hold the true value 95 times in 100.
	Low  any `json:"low"`
	High any `json:"high"`
}

// ExperimentRow is an experiment with where it stands.
type ExperimentRow struct {
	Experiment
	Account  string    `json:"account"`
	Currency string    `json:"currency"`
	Now      []SideNow `json:"now"`
	// Percent is how much of what it needs is there, and DaysLeft about how
	// many more days that takes, or 0 when it cannot be said.
	Percent  int     `json:"percent"`
	DaysLeft int     `json:"daysLeft"`
	EndsOn   string  `json:"endsOn"`
	Chance   float64 `json:"chance"`
	MayEdit  bool    `json:"mayEdit"`
}

var experimentMetrics = []string{"costPerResult", "resultRate", "clickRate"}

func (e *Experiment) title() string { return e.Name }

func (e *Experiment) check(ctx context.Context, m *Module, r *http.Request) error {
	e.Name, e.Question = line(e.Name, 120), line(e.Question, 300)
	e.Metric, e.Level = firstOf(e.Metric, "costPerResult"), firstOf(e.Level, "ad")
	if e.Needed == 0 {
		e.Needed = 30
	}
	if e.Days == 0 {
		e.Days = 14
	}
	switch {
	case levelNames[e.Level] == "":
		return bad("Compare campaigns, ad sets or ads")
	case !slices.Contains(experimentMetrics, e.Metric):
		return bad("Decide by the cost per result, results per click or the click rate")
	case !between(e.Needed, 10, 100_000) || !between(e.Days, 3, 60):
		return bad("Each side needs 10 or more, and it runs for 3 to 60 days")
	case len(e.Sides) < 2 || len(e.Sides) > 4:
		return bad("Compare 2 to 4 sides")
	}
	a, err := m.account(r, e.AccountID, "buyer")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range e.Sides {
		s := &e.Sides[i]
		s.Name = firstOf(line(s.Name, 120), "Side "+string(rune('A'+i)))
		if len(s.IDs) == 0 || len(s.IDs) > 50 {
			return bad("Put 1 to 50 in %s", s.Name)
		}
		for _, id := range s.IDs {
			if seen[id] {
				return bad("The same one is on two sides")
			}
			seen[id] = true
			if _, err = m.known(ctx, a.ID, e.Level, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Module) startExperiment(w http.ResponseWriter, r *http.Request) (any, error) {
	v, ok := input[Experiment](w, r)
	if !ok {
		return raw{}, nil
	}
	v.Kept = Kept{}
	v.State, v.StartedAt, v.EndedAt, v.Winner, v.Result, v.OwnerID = "running", m.now(), nil, -1, "", platform.CurrentUser(r).ID
	return &v, saveKept[Experiment](r.Context(), m, r, "experiment", &v)
}

func (m *Module) myExperiment(r *http.Request) (Experiment, Account, error) {
	e, err := oneKept[Experiment](r.Context(), m, "experiment", r.PathValue("id"))
	if err != nil {
		return e, Account{}, err
	}
	a, err := m.account(r, e.AccountID, "buyer")
	return e, a, err
}

func (m *Module) stopExperiment(_ http.ResponseWriter, r *http.Request) (any, error) {
	e, _, err := m.myExperiment(r)
	if err != nil {
		return nil, err
	}
	if e.State != "running" {
		return nil, conflict("It ended already")
	}
	now := m.now()
	e.State, e.EndedAt, e.Result = "stopped", &now, "Stopped by "+who(r)
	if err = m.noteExperiment(r.Context(), e); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.experiment.stop", e.ID, nil, nil)
	return nil, nil
}

func (m *Module) removeExperiment(_ http.ResponseWriter, r *http.Request) (any, error) {
	e, _, err := m.myExperiment(r)
	if err != nil {
		return nil, err
	}
	if _, err = m.DB.Exec(r.Context(), `DELETE FROM advertising_kept WHERE id=$1 AND kind='experiment'`, e.ID); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.experiment.delete", e.ID, e, nil)
	return nil, nil
}

func (m *Module) noteExperiment(ctx context.Context, e Experiment) error {
	tag, err := m.DB.Exec(ctx, `UPDATE advertising_kept SET data=$2,revision=revision+1,updated_at=$3 WHERE id=$1 AND kind='experiment' AND revision=$4`, e.ID, asJSON(e), m.now(), e.Revision)
	if err == nil && tag.RowsAffected() == 0 {
		err = changedMeanwhile
	}
	return err
}

// counts are a side's successes among what they were tried on.
func (e Experiment) counts(f Figures) (hits, tries float64) {
	switch e.Metric {
	case "clickRate":
		return float64(f.Clicks), float64(f.Impressions)
	case "resultRate":
		return f.Results, float64(f.Clicks)
	}
	// Results for each million spent.
	return f.Results, float64(f.Spend) / 1e6
}

// chanceOf is how likely a difference this large is by luck alone, looking
// at both directions.
func (e Experiment) chanceOf(a, b Figures) float64 {
	h1, n1 := e.counts(a)
	h2, n2 := e.counts(b)
	if n1 <= 0 || n2 <= 0 || h1+h2 <= 0 {
		return 1
	}
	var s float64
	if e.Metric == "costPerResult" {
		// Both sides at the same rate: how far apart counts fall by luck.
		s = math.Sqrt((h1 + h2) / (n1 + n2) * (1/n1 + 1/n2))
	} else {
		p := min((h1+h2)/(n1+n2), 1)
		s = math.Sqrt(p * (1 - p) * (1/n1 + 1/n2))
	}
	if s == 0 {
		return 1
	}
	return math.Erfc(math.Abs(h1/n1-h2/n2) / s / math.Sqrt2)
}

func (m *Module) standing(ctx context.Context, e Experiment, a Account) (ExperimentRow, []Figures, error) {
	out := ExperimentRow{Experiment: e, Account: a.Name, Currency: a.Currency, Now: []SideNow{}, Chance: 1}
	end := e.StartedAt.AddDate(0, 0, e.Days)
	out.EndsOn = day(end)
	until := m.now()
	if e.EndedAt != nil {
		until = *e.EndedAt
	}
	col := map[string]string{"campaign": "campaign", "set": "adset", "ad": "external_id"}[e.Level]
	figures := []Figures{}
	least := math.Inf(1)
	for _, s := range e.Sides {
		var f Figures
		if err := m.DB.QueryRow(ctx, `SELECT `+figureSums+` FROM advertising_ad_days n JOIN advertising_ads x ON x.account_id=n.account_id AND x.external_id=n.ad WHERE n.account_id=$1 AND x.`+col+`=ANY($2) AND n.day BETWEEN $3::date AND $4::date`,
			e.AccountID, s.IDs, day(e.StartedAt.UTC()), day(until.UTC())).Scan(f.into()...); err != nil {
			return out, nil, err
		}
		figures = append(figures, f)
		hits, tries := e.counts(f)
		x := SideNow{Name: s.Name, Spend: f.Spend, Impressions: f.Impressions, Clicks: f.Clicks, Results: f.Results, Value: f.values("results", a.Network, 0)[e.Metric]}
		if hits > 0 && tries > 0 {
			spread := 1.96 / math.Sqrt(hits)
			low, high := hits/tries*math.Exp(-spread), hits/tries*math.Exp(spread)
			if e.Metric == "costPerResult" {
				x.Low, x.High = int64(1e6/high), int64(1e6/low)
			} else {
				x.Low, x.High = low, min(high, 1)
			}
		}
		out.Now = append(out.Now, x)
		least = min(least, hits)
	}
	out.Percent = min(100, int(least*100/float64(e.Needed)))
	if ran := until.Sub(e.StartedAt).Hours() / 24; ran >= 1 && least > 0 && out.Percent < 100 {
		out.DaysLeft = min(int(math.Ceil((float64(e.Needed)-least)/(least/ran))), max(int(end.Sub(until).Hours()/24)+1, 0))
	}
	best, next := lead(e, figures)
	if out.Chance = e.chanceOf(figures[best], figures[next]) * float64(len(e.Sides)-1); out.Chance > 1 {
		out.Chance = 1
	}
	if e.State == "running" {
		out.Winner = best
	}
	return out, figures, nil
}

// lead are the best side and the one after it.
func lead(e Experiment, figures []Figures) (int, int) {
	order := make([]int, len(figures))
	rate := func(i int) float64 {
		h, n := e.counts(figures[i])
		if n <= 0 {
			return -1
		}
		return h / n
	}
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case rate(a) > rate(b):
			return -1
		case rate(a) < rate(b):
			return 1
		}
		return 0
	})
	return order[0], order[1]
}

func (m *Module) listExperiments(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := readKept[Experiment](ctx, m, "experiment", "")
	if err != nil {
		return nil, err
	}
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	out := []ExperimentRow{}
	for _, e := range list {
		i := slices.IndexFunc(mine, func(a Account) bool { return a.ID == e.AccountID })
		if i < 0 {
			continue
		}
		x, _, err := m.standing(ctx, e, mine[i])
		if err != nil {
			return nil, err
		}
		x.MayEdit = rank(mine[i].Level) >= rank("buyer")
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b ExperimentRow) int { return b.StartedAt.Compare(a.StartedAt) })
	return out, nil
}

// stepExperiments ends those that are decided or over. Looking every hour
// finds more luck than looking once, so before its last day a side has to
// be ten times as sure.
func (m *Module) stepExperiments(ctx context.Context) error {
	list, err := readKept[Experiment](ctx, m, "experiment", "")
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.State != "running" {
			continue
		}
		accounts, err := m.accountsWhere(ctx, `WHERE a.id::text=$1`, e.AccountID)
		if err != nil {
			return err
		}
		now := m.now()
		if len(accounts) == 0 {
			e.State, e.EndedAt, e.Result = "stopped", &now, "Its ad account is gone"
			if err = m.noteExperiment(ctx, e); err != nil {
				return err
			}
			continue
		}
		a := accounts[0]
		x, _, err := m.standing(ctx, e, a)
		if err != nil {
			return err
		}
		over := !now.Before(e.StartedAt.AddDate(0, 0, e.Days))
		sure := 0.005
		if over {
			sure = 0.05
		}
		enough := x.Percent >= 100 && now.Sub(e.StartedAt) >= 72*time.Hour
		// The last day counts only once it was read.
		if over && (a.ReadAt == nil || a.ReadAt.Before(e.StartedAt.AddDate(0, 0, e.Days))) && now.Before(e.StartedAt.AddDate(0, 0, e.Days+2)) {
			continue
		}
		switch {
		case enough && x.Chance <= sure:
			e.State, e.Winner = "decided", x.Winner
			e.Result = fmt.Sprintf("%s is better. A difference this large would be luck about %s in 100 times", e.Sides[x.Winner].Name, strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", math.Max(x.Chance*100, 0.01)), "0"), "."))
		case over:
			e.State, e.Result = "open", "No side is clearly better. Any difference may be luck"
		default:
			continue
		}
		e.EndedAt = &now
		if err = m.noteExperiment(ctx, e); err != nil {
			if err == error(changedMeanwhile) {
				continue
			}
			return err
		}
		paused := 0
		if u, ok := m.person(ctx, e.OwnerID); e.State == "decided" && e.Pause && ok {
			level, err := m.levelOf(ctx, u, a.ID)
			if err != nil {
				return err
			}
			for i, s := range e.Sides {
				if i == e.Winner || rank(level) < rank("buyer") {
					continue
				}
				for _, id := range s.IDs {
					if t, err := m.known(ctx, a.ID, e.Level, id); err != nil || t.state != "running" {
						continue
					}
					if _, err = m.change(ctx, u, a, Change{AccountID: a.ID, Level: e.Level, ID: id, Action: "pause", Reason: "The experiment " + e.Name + " is decided", Rule: "Experiment " + e.Name}); err != nil {
						if status, _ := words(err); status == 500 {
							return err
						}
						continue
					}
					paused++
				}
			}
		}
		message := e.Result + "."
		if paused > 0 {
			message += " The other sides are being paused."
		}
		m.tell(ctx, "advertising-experiment-"+e.ID, "info", "Experiment "+e.Name+" Ended", message, map[string]string{"Account": a.Name})
	}
	return nil
}

// thingsOf lists what an experiment may compare.
func (m *Module) thingsOf(ctx context.Context, account, level string) ([]Choice, error) {
	table := map[string]string{"campaign": "advertising_campaigns", "set": "advertising_sets", "ad": "advertising_ads"}[level]
	rows, err := m.DB.Query(ctx, `SELECT external_id,name,state FROM `+table+` WHERE account_id=$1 AND state<>'removed' ORDER BY state='running' DESC,lower(name),external_id LIMIT 500`, account)
	return collect(rows, err, func(r pgx.CollectableRow, c *Choice) error { return r.Scan(&c.ID, &c.Name, &c.Kind) })
}

func (m *Module) listThings(_ http.ResponseWriter, r *http.Request) (any, error) {
	level := r.PathValue("level")
	if levelNames[level] == "" {
		return nil, bad("The level is campaign, set or ad")
	}
	a, err := m.account(r, r.PathValue("id"), "viewer")
	if err != nil {
		return nil, err
	}
	return m.thingsOf(r.Context(), a.ID, level)
}
