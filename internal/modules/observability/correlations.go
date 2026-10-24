package observability

// Correlations (Explore links between data sources): from a field of a
// source's results to a query on a target source, with optional
// transformations that extract variables (regex, logfmt).

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
)

// CorrelationTarget is the query a correlation opens.
type CorrelationTarget struct {
	DatasourceUID string         `json:"datasourceUid"`
	Query         map[string]any `json:"query"`
}

// CorrelationTransform extracts variables from a field.
type CorrelationTransform struct {
	Type       string `json:"type"` // regex, logfmt
	Field      string `json:"field"`
	Expression string `json:"expression,omitempty"`
	MapValue   string `json:"mapValue,omitempty"`
}

// CorrelationInput creates or changes a correlation.
type CorrelationInput struct {
	SourceUID   string                 `json:"sourceUid"`
	Label       string                 `json:"label"`
	Description string                 `json:"description"`
	Target      CorrelationTarget      `json:"target"`
	Transform   []CorrelationTransform `json:"transform"`
	Field       string                 `json:"field"`
	Version     int                    `json:"version,omitempty"`
}

// Correlation is a correlation as the API shows it.
type Correlation struct {
	ID string `json:"id"`
	CorrelationInput
}

func checkCorrelation(in *CorrelationInput) error {
	in.Label = strings.TrimSpace(in.Label)
	switch {
	case in.SourceUID == "":
		return errors.New("sourceUid is required")
	case in.Label == "" || len(in.Label) > 100:
		return errors.New("label: 1 to 100 characters")
	case len(in.Description) > 1000:
		return errors.New("description: at most 1000 characters")
	case in.Target.DatasourceUID == "":
		return errors.New("target.datasourceUid is required")
	case in.Field == "" || len(in.Field) > 200:
		return errors.New("field: the result field the link appears on (1 to 200 characters)")
	case len(in.Transform) > 10:
		return errors.New("At most 10 transformations")
	}
	if in.Target.Query == nil {
		in.Target.Query = map[string]any{}
	}
	if b, _ := json.Marshal(in.Target.Query); len(b) > 16<<10 {
		return errors.New("target.query: at most 16 KB")
	}
	for i, t := range in.Transform {
		switch t.Type {
		case "regex":
			if t.Expression == "" {
				return errors.New("a regex transformation needs an expression")
			}
			if _, err := regexp.Compile(t.Expression); err != nil {
				return errors.New("transformation " + t.Field + ": " + err.Error())
			}
		case "logfmt":
		default:
			return errors.New("transformation type must be regex or logfmt")
		}
		if in.Transform[i].Field == "" {
			in.Transform[i].Field = in.Field
		}
	}
	if in.Transform == nil {
		in.Transform = []CorrelationTransform{}
	}
	return nil
}

func (m *Module) loadCorrelations(r *http.Request, where string, args ...any) ([]Correlation, error) {
	rows, err := m.DB.Query(r.Context(), `SELECT id::text, source_uid, label, description, target, transform, field, version FROM obs_correlations `+where+` ORDER BY source_uid, label`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Correlation{}
	for rows.Next() {
		var c Correlation
		var target, transform []byte
		if err := rows.Scan(&c.ID, &c.SourceUID, &c.Label, &c.Description, &target, &transform, &c.Field, &c.Version); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(target, &c.Target)
		_ = json.Unmarshal(transform, &c.Transform)
		if c.Transform == nil {
			c.Transform = []CorrelationTransform{}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) listCorrelations(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	list, err := m.loadCorrelations(r, `WHERE ($1='' OR source_uid=$1)`, r.URL.Query().Get("sourceUid"))
	if err != nil {
		platform.Error(w, 500, "Correlations could not be read")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createCorrelation(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in CorrelationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkCorrelation(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := uuid.NewString()
	target, _ := json.Marshal(in.Target)
	transform, _ := json.Marshal(in.Transform)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO obs_correlations(id, source_uid, label, description, target, transform, field) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, in.SourceUID, in.Label, in.Description, target, transform, in.Field); err != nil {
		platform.Error(w, 500, "The correlation could not be saved")
		return
	}
	m.audit(r, "observability.correlation.create", "correlation:"+id, "success", map[string]any{"source": in.SourceUID, "target": in.Target.DatasourceUID})
	in.Version = 1
	platform.JSON(w, 201, Correlation{ID: id, CorrelationInput: in})
}

func (m *Module) updateCorrelation(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in CorrelationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkCorrelation(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	target, _ := json.Marshal(in.Target)
	transform, _ := json.Marshal(in.Transform)
	var version int
	err := m.DB.QueryRow(r.Context(), `UPDATE obs_correlations SET source_uid=$2, label=$3, description=$4, target=$5, transform=$6, field=$7, version=version+1
		WHERE id::text=$1 AND ($8=0 OR version=$8) RETURNING version`, id, in.SourceUID, in.Label, in.Description, target, transform, in.Field, in.Version).Scan(&version)
	if err != nil {
		var exists bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM obs_correlations WHERE id::text=$1)`, id).Scan(&exists)
		if exists {
			platform.Error(w, 409, "The correlation was changed by someone else; reload it")
		} else {
			platform.Error(w, 404, "Correlation not found")
		}
		return
	}
	m.audit(r, "observability.correlation.update", "correlation:"+id, "success", map[string]any{"source": in.SourceUID, "target": in.Target.DatasourceUID})
	in.Version = version
	platform.JSON(w, 200, Correlation{ID: id, CorrelationInput: in})
}

func (m *Module) deleteCorrelation(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	ct, err := m.DB.Exec(r.Context(), `DELETE FROM obs_correlations WHERE id::text=$1`, id)
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Correlation not found")
		return
	}
	m.audit(r, "observability.correlation.delete", "correlation:"+id, "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
