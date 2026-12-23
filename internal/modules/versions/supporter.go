package versions

import (
	"net/http"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/supporter"
)

// The supporter key shows a badge (docs/SUPPORTER-KEY.md). It unlocks
// nothing: no other code asks whether there is one.
const supporterSchema = `CREATE TABLE IF NOT EXISTS supporter_key(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),key text NOT NULL,added_at timestamptz NOT NULL DEFAULT now());`

// Supporter is what everyone signed in may see of the supporter key. The
// key itself is never sent back.
type Supporter struct {
	Supporter bool       `json:"supporter"`
	Name      string     `json:"name"`
	Since     string     `json:"since"`
	AddedAt   *time.Time `json:"addedAt"`
	// Available is false in a build that cannot check supporter keys.
	Available bool `json:"available"`
}

func (m *Module) getSupporter(w http.ResponseWriter, r *http.Request) {
	var s Supporter
	public, err := supporter.PublicKey()
	if err != nil {
		platform.JSON(w, 200, s)
		return
	}
	s.Available = true
	var text string
	var added time.Time
	if m.DB.QueryRow(r.Context(), `SELECT key,added_at FROM supporter_key`).Scan(&text, &added) == nil {
		// Checked each time, so a row nobody signed shows no badge.
		if k, err := supporter.Read(public, text); err == nil {
			s.Supporter, s.Name, s.Since, s.AddedAt = true, k.Name, k.Since, &added
		}
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSupporter(w http.ResponseWriter, r *http.Request) {
	if !platform.RequirePlatformAdmin(w, r, "Only platform administrators can change the supporter key") {
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	public, err := supporter.PublicKey()
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if _, err = supporter.Read(public, in.Key); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO supporter_key(singleton,key) VALUES(true,$1) ON CONFLICT(singleton) DO UPDATE SET key=EXCLUDED.key,added_at=now()`, in.Key); err != nil {
		platform.Error(w, 500, "Could not save the supporter key")
		return
	}
	platform.Audit(m.DB, r, "supporter.add", "supporter", "success")
	m.getSupporter(w, r)
}

func (m *Module) removeSupporter(w http.ResponseWriter, r *http.Request) {
	if !platform.RequirePlatformAdmin(w, r, "Only platform administrators can change the supporter key") {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM supporter_key`); err != nil {
		platform.Error(w, 500, "Could not remove the supporter key")
		return
	}
	platform.Audit(m.DB, r, "supporter.remove", "supporter", "success")
	m.getSupporter(w, r)
}
