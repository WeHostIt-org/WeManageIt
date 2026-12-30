package recovery

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Limits of the pictures kept with a run.
const (
	maxPicture  = 2 << 20
	maxPictures = 100
)

// keepPictures seals the pictures among a step's evidence and stores them
// with the run. Evidence whose picture cannot be kept says so: a missing
// picture never changes what the step's work answered.
func (m *Module) keepPictures(ctx context.Context, t int64, runID string, list []Evidence) []Evidence {
	out := make([]Evidence, 0, len(list))
	for _, e := range list {
		if len(e.Image) > 0 {
			id, err := m.keepPicture(ctx, t, runID, e)
			e.Image = nil
			if err != nil {
				e.Text += " (the picture was not kept: " + err.Error() + ")"
			} else {
				e.Picture = id
			}
		}
		out = append(out, e)
	}
	return out
}

func (m *Module) keepPicture(ctx context.Context, t int64, runID string, e Evidence) (string, error) {
	switch {
	case m.Vault == nil:
		return "", errors.New("nothing to seal it with")
	case len(e.Image) > maxPicture:
		return "", errors.New("it is over 2 MB")
	case !bytes.HasPrefix(e.Image, []byte{0xff, 0xd8, 0xff}):
		return "", errors.New("it is not a JPEG")
	}
	id := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO recovery_run_pictures(tenant_id,id,run_id,at,monitor,private,image)
 SELECT $1,$2,$3::uuid,$4,$5,$6,$7 WHERE (SELECT count(*) FROM recovery_run_pictures WHERE tenant_id=$1 AND run_id=$3::uuid)<$8`,
		t, id, runID, m.now(), e.Monitor, e.Private, m.Vault.Seal(string(e.Image)), maxPictures)
	if err != nil {
		return "", errors.New("it could not be stored")
	}
	if tag.RowsAffected() == 0 {
		return "", errors.New("the run already holds 100 pictures")
	}
	return id, nil
}

// runPicture serves a picture a check step took. The run must be the
// person's to see; a picture a journey took shows what its own account saw,
// so it also takes the right to change the monitor, as in Uptime.
func (m *Module) runPicture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery runs need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the picture")
		return
	}
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, pc.t, r.PathValue("id")))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!pc.rs.visibleRefs(refsFrom(run.Refs)) || run.Kind != kindDrill && !m.may(r, RightView, RightManage, RightRun)) {
		platform.Error(w, 404, runNotFound)
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the picture")
		return
	}
	var monitor, sealed string
	var private bool
	err = m.DB.QueryRow(ctx, `SELECT monitor,private,image FROM recovery_run_pictures WHERE tenant_id=$1 AND run_id::text=$2 AND id::text=$3`,
		pc.t, run.ID, r.PathValue("picture")).Scan(&monitor, &private, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Picture not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the picture")
		return
	}
	if private && !pc.rs.see.Admin {
		it, ok := Item{}, false
		if m.Items != nil {
			it, ok = m.Items(ctx, realUser(r), "uptime-monitor", monitor)
		}
		if !ok || it.Level < 2 {
			platform.Error(w, 403, "You need write permission on this monitor to see its screenshots")
			return
		}
	}
	image, err := m.Vault.Open(sealed)
	if err != nil {
		platform.Error(w, 500, "Could not read the picture")
		return
	}
	if private {
		platform.Audit(m.DB, r, "recovery.run.picture", "recovery-run:"+run.ID, "success")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write([]byte(image))
}
