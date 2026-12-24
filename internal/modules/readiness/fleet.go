package readiness

import (
	"encoding/csv"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Cell is the services of one team and tier, or of a whole team or tier.
type Cell struct {
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName"`
	Tier      int    `json:"tier"`
	Services  int    `json:"services"`
	// Score is the average, rounded down.
	Score int `json:"score"`
	// Below is how many fall short of a rule.
	Below int `json:"below"`
}

// Gap is a check and how many services do not meet it.
type Gap struct {
	Check    string `json:"check"`
	Name     string `json:"name"`
	Services int    `json:"services"`
	// Applies is how many it applies to, exempted ones left out.
	Applies int `json:"applies"`
}

// Slip is a service whose score or level fell within a week.
type Slip struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Tier     int    `json:"tier"`
	From     int    `json:"from"`
	To       int    `json:"to"`
	FromName string `json:"fromLevel"`
	ToName   string `json:"toLevel"`
	// Lost are the names of the checks met then and not met now.
	Lost []string `json:"lost"`
}

// Point is one day of a trend.
type Point struct {
	Day   string `json:"day"`
	Score int    `json:"score"`
	// Level is the level's name that day, for one service.
	Level string `json:"level,omitempty"`
	// Services is how many are averaged, for the fleet.
	Services int `json:"services,omitempty"`
}

// LevelCount is how many services reached a level, and no higher one.
type LevelCount struct {
	LevelRef
	Services int `json:"services"`
}

// Overview is the fleet view, over the services its reader may see.
type Overview struct {
	Services    int          `json:"services"`
	Score       int          `json:"score"`
	Below       int          `json:"below"`
	Levels      []LevelCount `json:"levels"`
	Heatmap     []Cell       `json:"heatmap"`
	Teams       []Cell       `json:"teams"`
	Tiers       []Cell       `json:"tiers"`
	Gaps        []Gap        `json:"gaps"`
	Slipped     []Slip       `json:"slipped"`
	Trend       []Point      `json:"trend"`
	CollectedAt *time.Time   `json:"collectedAt"`
	Manage      bool         `json:"manage"`
}

func cells(cards []Card, key func(Card) (owner, name string, tier int)) []Cell {
	type id struct {
		owner string
		tier  int
	}
	at := map[id]*Cell{}
	for _, c := range cards {
		owner, name, tier := key(c)
		x := at[id{owner, tier}]
		if x == nil {
			x = &Cell{OwnerID: owner, OwnerName: name, Tier: tier}
			at[id{owner, tier}] = x
		}
		x.Services++
		x.Score += c.Score
		if len(c.Shortfalls) > 0 {
			x.Below++
		}
	}
	out := make([]Cell, 0, len(at))
	for _, x := range at {
		x.Score /= x.Services
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		// Services without a team or a tier come last.
		if (a.OwnerID == "") != (b.OwnerID == "") {
			return a.OwnerID != ""
		}
		if x, y := strings.ToLower(a.OwnerName), strings.ToLower(b.OwnerName); x != y {
			return x < y
		}
		if a.OwnerID != b.OwnerID {
			return a.OwnerID < b.OwnerID
		}
		return (a.Tier+4)%5 < (b.Tier+4)%5
	})
	return out
}

func fleet(s *state, v Viewer, cards []Card) Overview {
	o := Overview{Services: len(cards), Levels: []LevelCount{{Services: 0}}, Gaps: []Gap{}, Slipped: []Slip{}, Trend: []Point{},
		Heatmap: cells(cards, func(c Card) (string, string, int) { return c.OwnerID, c.OwnerName, c.Tier }),
		Teams:   cells(cards, func(c Card) (string, string, int) { return c.OwnerID, c.OwnerName, 0 }),
		Tiers:   cells(cards, func(c Card) (string, string, int) { return "", "", c.Tier })}
	for _, l := range s.settings.Levels {
		o.Levels = append(o.Levels, LevelCount{LevelRef: LevelRef{l.ID, l.Name}})
	}
	gaps := map[string]*Gap{}
	for _, c := range cards {
		o.Score += c.Score
		o.Levels[c.Rank].Services++
		if len(c.Shortfalls) > 0 {
			o.Below++
		}
		if c.CollectedAt != nil && (o.CollectedAt == nil || c.CollectedAt.After(*o.CollectedAt)) {
			o.CollectedAt = c.CollectedAt
		}
		for _, r := range c.Checks {
			if r.State != Pass && r.State != Fail && r.State != Unknown {
				continue
			}
			g := gaps[r.Key]
			if g == nil {
				g = &Gap{Check: r.Key, Name: r.Name}
				gaps[r.Key] = g
			}
			g.Applies++
			if r.State != Pass {
				g.Services++
			}
		}
		p, ok := s.before[c.ID]
		if !ok || c.Score >= p.Score && c.Rank >= p.Rank {
			continue
		}
		x := Slip{ID: c.ID, Name: c.Name, Tier: c.Tier, From: p.Score, To: c.Score, FromName: p.Level, Lost: []string{}}
		if c.Level != nil {
			x.ToName = c.Level.Name
		}
		for _, k := range v.keep(c.failing()) {
			if !slices.Contains(p.Failing, k) {
				x.Lost = append(x.Lost, s.checkName(k))
			}
		}
		o.Slipped = append(o.Slipped, x)
	}
	if len(cards) > 0 {
		o.Score /= len(cards)
	}
	for _, g := range gaps {
		if g.Services > 0 {
			o.Gaps = append(o.Gaps, *g)
		}
	}
	sort.Slice(o.Gaps, func(i, j int) bool {
		a, b := o.Gaps[i], o.Gaps[j]
		return a.Services > b.Services || a.Services == b.Services && a.Name < b.Name
	})
	sort.Slice(o.Slipped, func(i, j int) bool {
		a, b := o.Slipped[i], o.Slipped[j]
		x, y := a.From-a.To, b.From-b.To
		return x > y || x == y && a.Name < b.Name
	})
	return o
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	s, v, cards, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load readiness")
		return
	}
	o := fleet(s, v, cards)
	o.Manage = m.may(r)
	ids := make([]string, 0, len(cards))
	for _, c := range cards {
		ids = append(ids, c.ID)
	}
	rows, err := m.DB.Query(r.Context(), `SELECT day,floor(avg(score))::int,count(*)::int FROM readiness_history WHERE service_id::text=ANY($1) AND day>$2 GROUP BY day ORDER BY day`, ids, m.today().AddDate(0, 0, -90))
	if err != nil {
		platform.Error(w, 500, "Could not load the trend")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d time.Time
		var p Point
		if err := rows.Scan(&d, &p.Score, &p.Services); err != nil {
			platform.Error(w, 500, "Could not load the trend")
			return
		}
		p.Day = d.Format("2006-01-02")
		o.Trend = append(o.Trend, p)
	}
	platform.JSON(w, 200, o)
}

// filtered applies a list's filters: owner (none for services without a
// team), tier (0 for none), level (none below the lowest), check (services
// that do not meet it), below=1 and q.
func filtered(r *http.Request, cards []Card) ([]Card, bool) {
	q := r.URL.Query()
	tier := -1
	if t := q.Get("tier"); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 || n > 4 {
			return nil, false
		}
		tier = n
	}
	owner, level, check, words := q.Get("owner"), q.Get("level"), q.Get("check"), strings.ToLower(strings.TrimSpace(q.Get("q")))
	out := []Card{}
	for _, c := range cards {
		switch {
		case tier >= 0 && c.Tier != tier,
			owner == "none" && c.OwnerID != "", owner != "" && owner != "none" && c.OwnerID != owner,
			level == "none" && c.Level != nil, level != "" && level != "none" && (c.Level == nil || c.Level.ID != level),
			check != "" && !slices.Contains(c.failing(), check),
			q.Get("below") == "1" && len(c.Shortfalls) == 0,
			words != "" && !strings.Contains(strings.ToLower(c.Name), words):
			continue
		}
		out = append(out, c)
	}
	return out, true
}

func (m *Module) services(w http.ResponseWriter, r *http.Request) {
	_, _, cards, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load readiness")
		return
	}
	out, ok := filtered(r, cards)
	if !ok {
		platform.Error(w, 400, "tier is 0 to 4")
		return
	}
	platform.JSON(w, 200, out)
}

// ServiceView is one service's scorecard with its history.
type ServiceView struct {
	Card
	Trend      []Point     `json:"trend"`
	Exemptions []Exemption `json:"exemptions"`
	Manage     bool        `json:"manage"`
}

func (m *Module) service(w http.ResponseWriter, r *http.Request) {
	s, v, cards, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load readiness")
		return
	}
	id := r.PathValue("id")
	i := slices.IndexFunc(cards, func(c Card) bool { return c.ID == id })
	if i < 0 {
		platform.Error(w, 404, "Service not found")
		return
	}
	out := ServiceView{Card: cards[i], Trend: []Point{}, Exemptions: []Exemption{}, Manage: m.may(r)}
	list, err := m.exemptions(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the exemptions")
		return
	}
	for _, e := range list {
		if v.Source(e.Check) {
			e.CheckName = s.checkName(e.Check)
			out.Exemptions = append(out.Exemptions, e)
		}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT day,score,level FROM readiness_history WHERE service_id::text=$1 ORDER BY day`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the trend")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d time.Time
		var p Point
		if err := rows.Scan(&d, &p.Score, &p.Level); err != nil {
			platform.Error(w, 500, "Could not load the trend")
			return
		}
		p.Day = d.Format("2006-01-02")
		out.Trend = append(out.Trend, p)
	}
	platform.JSON(w, 200, out)
}

// csvSafe keeps a spreadsheet from reading a cell as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		platform.Error(w, 400, "format is csv or json")
		return
	}
	s, _, cards, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load readiness")
		return
	}
	cards, ok := filtered(r, cards)
	if !ok {
		platform.Error(w, 400, "tier is 0 to 4")
		return
	}
	audit(m, r, "readiness.export", "readiness", map[string]any{"format": format, "services": len(cards)})
	name := "readiness-" + m.now().UTC().Format("2006-01-02") + "." + format
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if format == "json" {
		platform.JSON(w, 200, cards)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	cw := csv.NewWriter(w)
	head := []string{"Service", "Team", "Tier", "Stage", "Score", "Level", "Change in a week", "Below a rule", "Not met", "Exempt", "Collected"}
	keys := []string{}
	for _, b := range Built {
		if s.settings.weight(b.Key) > 0 {
			keys, head = append(keys, b.Key), append(head, b.Name)
		}
	}
	for _, c := range s.checks {
		if c.Enabled {
			keys, head = append(keys, c.Key()), append(head, csvSafe(c.Name))
		}
	}
	_ = cw.Write(head)
	for _, c := range cards {
		tier, level, change, at := "", "", "", ""
		if c.Tier > 0 {
			tier = itoa(c.Tier)
		}
		if c.Level != nil {
			level = c.Level.Name
		}
		if c.Change != nil {
			change = itoa(*c.Change)
		}
		if c.CollectedAt != nil {
			at = c.CollectedAt.UTC().Format(time.RFC3339)
		}
		names, exempt, states := []string{}, []string{}, map[string]string{}
		for _, x := range c.Checks {
			states[x.Key] = x.State
			switch x.State {
			case Fail, Unknown:
				names = append(names, x.Name)
			case Exempt:
				exempt = append(exempt, x.Name)
			}
		}
		below := ""
		for i, x := range c.Shortfalls {
			if i > 0 {
				below += "; "
			}
			below += x.Rule
		}
		row := []string{csvSafe(c.Name), csvSafe(c.OwnerName), tier, csvSafe(c.Stage), itoa(c.Score), csvSafe(level), change, csvSafe(below),
			csvSafe(strings.Join(names, "; ")), csvSafe(strings.Join(exempt, "; ")), at}
		for _, k := range keys {
			row = append(row, states[k])
		}
		_ = cw.Write(row)
	}
	cw.Flush()
}
