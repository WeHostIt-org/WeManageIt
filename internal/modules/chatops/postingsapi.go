package chatops

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

func (m *Module) listPostings(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	list, err := m.postings(r.Context(), ` ORDER BY lower(p.name),p.id`)
	if err != nil {
		fail(w, r, err)
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) posting(ctx context.Context, id string) (Posting, error) {
	list, err := m.postings(ctx, ` AND p.id::text=$2`, id)
	if err == nil && len(list) == 0 {
		err = refuse(404, "This post was removed")
	}
	if err != nil {
		return Posting{}, err
	}
	return list[0], nil
}

// savePosting creates or changes one. Whoever saves it is who it runs as.
func (m *Module) savePosting(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	var in PostingInput
	if !platform.Decode(w, r, &in) {
		return
	}
	x, err := in.PostingSpec.checkIn(ctx)
	if err != nil {
		fail(w, r, err)
		return
	}
	if _, _, err = m.postingSession(ctx, x.Channel, u.ID); err != nil {
		fail(w, r, err)
		return
	}
	cfg, err := m.config(ctx)
	if err != nil {
		fail(w, r, err)
		return
	}
	if x.Kind == "room" {
		if err := m.takesRooms(ctx, x); err != nil {
			fail(w, r, err)
			return
		}
	}
	spec, _ := json.Marshal(x)
	state, _ := json.Marshal(postingState{Since: m.now()})
	next := m.now()
	if x.Kind == "report" {
		next = x.next(next, cfg.zone())
	}
	status, action := 200, "chatops.post.update"
	var before any
	old := Posting{}
	if id == "" {
		status, action, id = 201, "chatops.post.create", platform.ID()
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM chatops_postings WHERE tenant_id=$1`, tenantOf(ctx)).Scan(&n); err != nil {
				return err
			}
			if inTenant(ctx) && n >= maxTenantPostings {
				return refuse(409, "There are at most 10 boards and reports here")
			}
			if n >= maxPostings {
				return refuse(409, "There are at most 50 boards, reports and incident rooms")
			}
			_, err := tx.Exec(ctx, `INSERT INTO chatops_postings(tenant_id,id,kind,name,channel_id,user_id,enabled,spec,next_at,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				tenantOf(ctx), id, x.Kind, x.Name, x.Channel, u.ID, x.Enabled, spec, next, state)
			return err
		})
	} else {
		if old, err = m.posting(ctx, id); err != nil {
			fail(w, r, err)
			return
		}
		if old.Kind != x.Kind {
			platform.Error(w, 400, "A post keeps its kind. Make another one instead.")
			return
		}
		before = old.PostingSpec
		message, state := old.message, old.state
		state.Shown, state.Tries = "", 0
		if !old.Enabled {
			state.Since = m.now()
		}
		if old.Channel != x.Channel {
			message, state.Pinned = "", false
		}
		if old.When != x.When {
			state.OnCall = nil
		}
		kept, _ := json.Marshal(state)
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(ctx, `UPDATE chatops_postings SET name=$3,channel_id=$4,user_id=$5,enabled=$6,spec=$7,next_at=$8,message=$9,state=$10,problem='',version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$11`,
			tenantOf(ctx), id, x.Name, x.Channel, u.ID, x.Enabled, spec, next, message, kept, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			err = refuse(409, "Someone else changed it. Reload it and try again.")
		}
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	if old.message != "" && old.Channel != x.Channel {
		m.retire(ctx, old)
	}
	m.audit(r, action, x.Name, before, x)
	p, err := m.posting(ctx, id)
	if err != nil {
		fail(w, r, err)
		return
	}
	platform.JSON(w, status, p)
}

// retire says on a board's message that it is not kept up any more, so nobody
// trusts an old one. It is a courtesy: the platform may refuse.
func (m *Module) retire(ctx context.Context, p Posting) {
	s, ch, err := m.postingSession(ctx, p.Channel, p.owner)
	if err != nil || !s.c.Enabled || p.Kind != "board" || p.message == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = providers[s.c.Provider].Edit(ctx, m, s.c, ch.Channel, p.message, s.c.clean(Message{Title: p.Name, Lines: []string{"This board is no longer updated."}}))
}

func (m *Module) removePosting(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.posting(ctx, r.PathValue("id"))
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM chatops_postings WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	m.retire(ctx, p)
	m.audit(r, "chatops.post.delete", p.Name, p.PostingSpec, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// sendNow posts a report, or renews a board, at once.
func (m *Module) sendNow(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	p, err := m.posting(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	if err := m.sendPosting(ctx, p, true); err != nil {
		platform.Error(w, 502, clip(err.Error(), 300))
		return
	}
	m.audit(r, "chatops.post.send", p.Name, nil, nil)
	if p, err = m.posting(ctx, p.ID); err != nil {
		fail(w, r, err)
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) previewPosting(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	var in PostingSpec
	if !platform.Decode(w, r, &in) {
		return
	}
	x, err := in.checkIn(r.Context())
	if err == nil && x.Kind == "room" {
		err = refuse(400, "Incident rooms have no preview")
	}
	if err == nil {
		var p PostingPreview
		if p, err = m.preview(r.Context(), x, platform.CurrentUser(r)); err == nil {
			platform.JSON(w, 200, p)
			return
		}
	}
	fail(w, r, err)
}
