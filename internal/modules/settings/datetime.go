package settings

import (
	"encoding/json"
	"net/http"

	"wemanageit/internal/datetime"
	"wemanageit/internal/platform"
)

// DateTimeSettings is a person's own date and time choice and the instance
// default it falls back to.
type DateTimeSettings struct {
	Own      datetime.Prefs `json:"own"`
	Instance datetime.Prefs `json:"instance"`
}

func (m *Module) registerDateTime(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me/datetime", m.myDateTime)
	mux.HandleFunc("PUT /api/me/datetime", m.saveMyDateTime)
	mux.HandleFunc("GET /api/settings/datetime", m.instanceDateTime)
	mux.HandleFunc("PUT /api/settings/datetime", m.saveInstanceDateTime)
}

func (m *Module) myDateTime(w http.ResponseWriter, r *http.Request) {
	id := platform.CurrentUser(r).ID
	platform.JSON(w, 200, DateTimeSettings{Own: datetime.LoadOwn(r.Context(), m.DB, id), Instance: datetime.LoadInstance(r.Context(), m.DB)})
}

func (m *Module) saveMyDateTime(w http.ResponseWriter, r *http.Request) {
	var in datetime.Prefs
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := in.Normalize()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	b, _ := json.Marshal(p)
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(r.Context(), `UPDATE users SET datetime_prefs=$2 WHERE id::text=$1`, u.ID, b); err != nil {
		platform.Error(w, 500, "Could not save your date and time settings")
		return
	}
	platform.JSON(w, 200, DateTimeSettings{Own: p, Instance: datetime.LoadInstance(r.Context(), m.DB)})
}

func (m *Module) instanceDateTime(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, datetime.LoadInstance(r.Context(), m.DB))
}

// saveInstanceDateTime sets the instance default, audited with the values
// before and after.
func (m *Module) saveInstanceDateTime(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in datetime.Prefs
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := in.Normalize()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	b, _ := json.Marshal(p)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the date and time defaults")
		return
	}
	defer tx.Rollback(r.Context())
	before := datetime.LoadInstance(r.Context(), tx)
	_, err = tx.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, datetime.InstanceKey, b)
	if err == nil {
		err = platform.AuditTx(r.Context(), tx, r, "settings.datetime", "datetime", "success", before, p)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the date and time defaults")
		return
	}
	platform.JSON(w, 200, p)
}
