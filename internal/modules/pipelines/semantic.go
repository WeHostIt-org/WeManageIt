package pipelines

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/datatables"
	"wemanageit/internal/platform"
)

// The semantic layer names a pipeline's canonical measures (aggregates)
// and dimensions (columns to group by) over its models, so everyone asks
// for "revenue by region" the same way. Developers write a measure's SQL
// once; anyone who may read the pipeline queries measures by name, in a
// read-only transaction.

// Semantic is a pipeline's measures and dimensions.
type Semantic struct {
	Measures   []Measure   `json:"measures"`
	Dimensions []Dimension `json:"dimensions"`
}

// Measure is an aggregate over a model, such as sum(total).
type Measure struct {
	Name        string `json:"name"`
	Model       string `json:"model"`
	SQL         string `json:"sql"`
	Description string `json:"description"`
}

// Dimension is a model's column to group by.
type Dimension struct {
	Name        string `json:"name"`
	Model       string `json:"model"`
	Column      string `json:"column"`
	Description string `json:"description"`
}

// MetricsInput asks for measures by dimensions.
type MetricsInput struct {
	Measures   []string `json:"measures"`
	Dimensions []string `json:"dimensions"`
	Limit      int      `json:"limit"`
}

func (s Semantic) check() error {
	if len(s.Measures) > 100 || len(s.Dimensions) > 100 {
		return errors.New("Declare at most 100 measures and 100 dimensions")
	}
	seen := map[string]bool{}
	for _, m := range s.Measures {
		if !ident.MatchString(m.Name) || !qualified.MatchString(m.Model) || seen[m.Name] {
			return fmt.Errorf("measure %q: a unique name and the model it aggregates (schema.table)", m.Name)
		}
		if strings.TrimSpace(m.SQL) == "" || utf8.RuneCountInString(m.SQL) > 500 || strings.Contains(m.SQL, ";") {
			return fmt.Errorf("measure %s: an aggregate expression of up to 500 characters, such as sum(total)", m.Name)
		}
		seen[m.Name] = true
	}
	for _, d := range s.Dimensions {
		if !ident.MatchString(d.Name) || !qualified.MatchString(d.Model) || !ident.MatchString(d.Column) || seen[d.Name] {
			return fmt.Errorf("dimension %q: a unique name, a model and one of its columns", d.Name)
		}
		seen[d.Name] = true
	}
	return nil
}

// query builds the SQL for measures by dimensions, all over one model.
func (s Semantic) query(in MetricsInput) (string, error) {
	if len(in.Measures) == 0 {
		return "", errors.New("Ask for at least one measure")
	}
	model := ""
	var selects, groups []string
	use := func(m string) error {
		if model != "" && model != m {
			return errors.New("Measures and dimensions must be over the same model")
		}
		model = m
		return nil
	}
	for _, name := range in.Dimensions {
		i := slices.IndexFunc(s.Dimensions, func(d Dimension) bool { return d.Name == name })
		if i < 0 {
			return "", fmt.Errorf("There is no dimension %s", name)
		}
		d := s.Dimensions[i]
		if err := use(d.Model); err != nil {
			return "", err
		}
		col := pgx.Identifier{d.Column}.Sanitize()
		selects = append(selects, col+" AS "+pgx.Identifier{d.Name}.Sanitize())
		groups = append(groups, col)
	}
	for _, name := range in.Measures {
		i := slices.IndexFunc(s.Measures, func(m Measure) bool { return m.Name == name })
		if i < 0 {
			return "", fmt.Errorf("There is no measure %s", name)
		}
		m := s.Measures[i]
		if err := use(m.Model); err != nil {
			return "", err
		}
		selects = append(selects, "("+m.SQL+") AS "+pgx.Identifier{m.Name}.Sanitize())
	}
	limit := in.Limit
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	sql := "SELECT " + strings.Join(selects, ", ") + " FROM " + quoted(model)
	if len(groups) > 0 {
		sql += " GROUP BY " + strings.Join(groups, ", ") + " ORDER BY " + strings.Join(groups, ", ")
	}
	return sql + fmt.Sprintf(" LIMIT %d", limit), nil
}

func (m *Module) metrics(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 1)
	if !ok {
		return
	}
	var in MetricsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	sql, err := p.Semantic.query(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if strings.Contains(sql, " FROM "+quoted(lakeSchema + ".")[:len(lakeSchema)+3]) {
		platform.Error(w, 400, "Measures are read from the data tables; build a model there from the DuckLake table")
		return
	}
	conn, _, err := m.Data.Connect(r.Context(), p.WorkspaceID, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	out, err := datatables.Run(r.Context(), conn, sql, nil, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}
