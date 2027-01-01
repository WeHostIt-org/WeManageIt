package business

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Signals is what WeManageIt already measures about a company. A part
// nothing is known about is left out of the score, never counted as bad.
type Signals struct {
	// Up and Down are checks of its monitors in the last 30 days.
	Up, Down int64
	// Met and Missed are its requests' SLA goals in the last 30 days.
	Met, Missed int
	// Ratings and Rating are how many it gave in the last 90 days, and
	// their average from 1 to 5.
	Ratings int
	Rating  float64
	// Requests says it can raise requests; Open counts those that are open,
	// and Waiting those open for more than 7 days.
	Requests      bool
	Open, Waiting int
}

// Weights is how much each part counts.
type Weights struct {
	Uptime   int `json:"uptime"`
	SLAs     int `json:"slas"`
	Ratings  int `json:"ratings"`
	Requests int `json:"requests"`
}

var usualWeights = Weights{Uptime: 35, SLAs: 25, Ratings: 20, Requests: 20}

// Settings are the workspace's own choices.
type Settings struct {
	// Currency is three letters, such as CAD: what deals are counted in.
	Currency string  `json:"currency"`
	Weights  Weights `json:"weights"`
	// Chances are how often a deal of a stage is agreed in the end, in
	// percent, for the forecast.
	Chances Chances `json:"chances"`
	// TaskProject is the project in Work that keeps follow-ups; empty when
	// nobody chose one yet.
	TaskProject string `json:"taskProject"`
}

// Chances are percentages by a deal's stage.
type Chances struct {
	New     int `json:"new"`
	Talking int `json:"talking"`
	Quote   int `json:"quote"`
	Agreed  int `json:"agreed"`
}

var usualChances = Chances{New: 10, Talking: 30, Quote: 60, Agreed: 95}

// Part is one part of a score.
type Part struct {
	// Part is uptime, slas, ratings or requests.
	Part string `json:"part"`
	// Measured says there was something to measure.
	Measured bool `json:"measured"`
	// Points of Most, the part's weight.
	Points int `json:"points"`
	Most   int `json:"most"`
	// Value is what was measured: a percentage for uptime and slas, the
	// average for ratings, and requests waiting over 7 days.
	Value float64 `json:"value"`
	// Count is what it was measured from: goals, ratings or open requests.
	Count int `json:"count"`
}

// Health is how a company is doing, and why.
type Health struct {
	CompanyID string `json:"companyId"`
	// Score is 0 to 100, or null when nothing is measured yet.
	Score *int `json:"score"`
	// Before is the score about 30 days ago, when there was one.
	Before *int   `json:"before"`
	Parts  []Part `json:"parts"`
}

// HealthList is the health of companies.
type HealthList struct {
	Health  []Health `json:"health"`
	Weights Weights  `json:"weights"`
}

// The score: every part gives a share of its points, and the parts nothing
// is known about don't count.
func score(s Signals, w Weights) (*int, []Part) {
	parts := []Part{
		{Part: "uptime", Most: w.Uptime},
		{Part: "slas", Most: w.SLAs},
		{Part: "ratings", Most: w.Ratings},
		{Part: "requests", Most: w.Requests},
	}
	share := make([]float64, len(parts))
	if n := s.Up + s.Down; n > 0 {
		up := 100 * float64(s.Up) / float64(n)
		// 98% or less gives nothing.
		parts[0].Measured, parts[0].Value, share[0] = true, math.Floor(up*100)/100, (up-98)/2
	}
	if n := s.Met + s.Missed; n > 0 {
		parts[1].Measured, parts[1].Count, share[1] = true, n, float64(s.Met)/float64(n)
		parts[1].Value = math.Round(100 * share[1])
	}
	if s.Ratings > 0 {
		parts[2].Measured, parts[2].Count, parts[2].Value, share[2] = true, s.Ratings, math.Round(10*s.Rating)/10, (s.Rating-1)/4
	}
	if s.Requests {
		// Five that wait too long give nothing.
		parts[3].Measured, parts[3].Count, parts[3].Value, share[3] = true, s.Open, float64(s.Waiting), 1-float64(s.Waiting)/5
	}
	var got, most float64
	for i := range parts {
		share[i] = min(1, max(0, share[i]))
		if parts[i].Measured {
			got, most = got+share[i]*float64(parts[i].Most), most+float64(parts[i].Most)
			parts[i].Points = int(math.Round(share[i] * float64(parts[i].Most)))
		}
	}
	if most == 0 {
		return nil, parts
	}
	n := int(math.Round(100 * got / most))
	return &n, parts
}

func settings(ctx context.Context, q querier) (Settings, error) {
	s := Settings{Currency: "USD", Weights: usualWeights, Chances: usualChances}
	var raw, chances []byte
	err := q.QueryRow(ctx, `SELECT currency,weights,chances,task_project FROM business_settings WHERE tenant_id=$1`, owner(ctx)).Scan(&s.Currency, &raw, &chances, &s.TaskProject)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, errors.Join(json.Unmarshal(raw, &s.Weights), json.Unmarshal(chances, &s.Chances))
}

func (m *Module) readSettings(_ http.ResponseWriter, r *http.Request) (any, error) {
	return settings(r.Context(), m.DB)
}

var currencyText = regexp.MustCompile(`^[A-Z]{3}$`)

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[Settings](w, r)
	if !ok {
		return answered{}, nil
	}
	if in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency)); !currencyText.MatchString(in.Currency) {
		return nil, bad("The currency is three letters, such as CAD")
	}
	x := in.Weights
	for _, n := range []int{x.Uptime, x.SLAs, x.Ratings, x.Requests} {
		if n < 0 || n > 100 {
			return nil, bad("Each part counts for 0 to 100 points")
		}
	}
	if x == (Weights{}) {
		return nil, bad("At least one part has to count")
	}
	for _, n := range []int{in.Chances.New, in.Chances.Talking, in.Chances.Quote, in.Chances.Agreed} {
		if n < 0 || n > 100 {
			return nil, bad("A chance is 0 to 100 percent")
		}
	}
	var err error
	if in.TaskProject, err = line("The project", in.TaskProject, 40); err != nil {
		return nil, err
	}
	ctx := r.Context()
	return in, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		before, err := settings(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_settings(tenant_id,currency,weights,chances,task_project,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id) DO UPDATE SET currency=excluded.currency,weights=excluded.weights,chances=excluded.chances,task_project=excluded.task_project,updated_by=excluded.updated_by,updated_at=now()`, owner(ctx), in.Currency, plain(x), plain(in.Chances), in.TaskProject, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.settings.update", "Business", before, in)
	})
}

// healthOf scores the companies, in their order.
func (m *Module) healthOf(ctx context.Context, ids []string, w Weights) ([]Health, error) {
	out := make([]Health, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	known := map[string]Signals{}
	if m.Signals != nil {
		var err error
		if known, err = m.Signals(ctx, ids); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		h := Health{CompanyID: id}
		h.Score, h.Parts = score(known[id], w)
		out = append(out, h)
	}
	return out, nil
}

func (m *Module) customers(ctx context.Context, id string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM business_companies WHERE tenant_id=$1 AND ($2='' AND archived_at IS NULL AND kind='customer' OR id::text=$2) ORDER BY lower(name),id LIMIT 5000`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (m *Module) listHealth(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	set, err := settings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	ids, err := m.customers(ctx, r.URL.Query().Get("company"))
	if err != nil {
		return nil, err
	}
	list, err := m.healthOf(ctx, ids, set.Weights)
	if err != nil {
		return nil, err
	}
	// The score kept closest to 30 days ago, from the week before that on.
	month := m.now().UTC().AddDate(0, 0, -30)
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON(company_id) company_id::text,score::int FROM business_health WHERE tenant_id=$1 AND day BETWEEN $2 AND $3 ORDER BY company_id,day DESC`,
		owner(ctx), month.AddDate(0, 0, -7).Format(time.DateOnly), month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	before := map[string]int{}
	var id string
	var n int
	if _, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { before[id] = n; return nil }); err != nil {
		return nil, err
	}
	for i := range list {
		if n, ok := before[list[i].CompanyID]; ok {
			list[i].Before = &n
		}
	}
	return HealthList{Health: list, Weights: set.Weights}, nil
}

// keepHealth is how long daily scores stay.
const keepHealth = 400 * 24 * time.Hour

// Snapshot keeps today's score of every customer, for the trend.
func (m *Module) Snapshot(ctx context.Context) error {
	set, err := settings(ctx, m.DB)
	if err != nil {
		return err
	}
	ids, err := m.customers(ctx, "")
	if err != nil {
		return err
	}
	list, err := m.healthOf(ctx, ids, set.Weights)
	if err != nil {
		return err
	}
	batch := &pgx.Batch{}
	for _, h := range list {
		if h.Score != nil {
			// A company deleted meanwhile has no score to keep.
			batch.Queue(`INSERT INTO business_health(tenant_id,company_id,day,score) SELECT $1,c.id,$3::date,$4 FROM business_companies c WHERE c.tenant_id=$1 AND c.id::text=$2
 ON CONFLICT(company_id,day) DO UPDATE SET score=excluded.score`, owner(ctx), h.CompanyID, m.today(), *h.Score)
		}
	}
	batch.Queue(`DELETE FROM business_health WHERE tenant_id=$1 AND day<$2::date`, owner(ctx), m.now().UTC().Add(-keepHealth).Format(time.DateOnly))
	if err = m.DB.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	return m.watch(ctx, list)
}
