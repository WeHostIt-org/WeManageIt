package settings

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/quickaccess"
)

// Quick Access (docs/QUICK-ACCESS.md): each person's favourite pages, kept
// on their account. Every route reads and writes only the signed-in
// person's own entries; there is no way to name another person.
func (m *Module) registerQuickAccess(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me/quick-access", m.myQuickAccess)
	mux.HandleFunc("PUT /api/me/quick-access", m.saveMyQuickAccess)
	mux.HandleFunc("POST /api/me/quick-access/items", m.addQuickAccess)
	mux.HandleFunc("PUT /api/me/quick-access/items/{id}", m.renameQuickAccess)
	mux.HandleFunc("DELETE /api/me/quick-access/items/{id}", m.removeQuickAccess)
	mux.HandleFunc("POST /api/me/quick-access/items/{id}/move", m.moveQuickAccess)
}

func quickAccessError(w http.ResponseWriter, err error, fallback string) {
	var limit quickaccess.LimitError
	switch {
	case errors.As(err, &limit):
		platform.Error(w, 409, err.Error())
	case errors.Is(err, quickaccess.ErrDuplicate):
		platform.Error(w, 409, err.Error())
	case errors.Is(err, quickaccess.ErrNotFound):
		platform.Error(w, 404, err.Error())
	case errors.Is(err, quickaccess.ErrKind), errors.Is(err, quickaccess.ErrPageKey), errors.Is(err, quickaccess.ErrHref),
		errors.Is(err, quickaccess.ErrPageHref), errors.Is(err, quickaccess.ErrLabel), errors.Is(err, quickaccess.ErrSecret),
		errors.Is(err, quickaccess.ErrRecent):
		platform.Error(w, 400, err.Error())
	default:
		platform.Error(w, 500, fallback)
	}
}

func (m *Module) myQuickAccess(w http.ResponseWriter, r *http.Request) {
	list, err := quickaccess.Load(r.Context(), m.DB, platform.CurrentUser(r).ID, quickaccess.InstanceLimit(r.Context(), m.DB))
	if err != nil {
		platform.Error(w, 500, "Could not load your Quick Access")
		return
	}
	platform.JSON(w, 200, list)
}

// inTx runs fn in a transaction and answers with the list after it.
func (m *Module) inTx(w http.ResponseWriter, r *http.Request, fallback string, fn func(pgx.Tx, string, int) error) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, fallback)
		return
	}
	defer tx.Rollback(ctx)
	if err = fn(tx, u.ID, quickaccess.InstanceLimit(ctx, tx)); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		quickAccessError(w, err, fallback)
		return
	}
	m.myQuickAccess(w, r)
}

func (m *Module) saveMyQuickAccess(w http.ResponseWriter, r *http.Request) {
	var in quickaccess.Save
	if !platform.Decode(w, r, &in) {
		return
	}
	m.inTx(w, r, "Could not save your Quick Access", func(tx pgx.Tx, user string, limit int) error {
		return quickaccess.Replace(r.Context(), tx, user, in, limit)
	})
}

func (m *Module) addQuickAccess(w http.ResponseWriter, r *http.Request) {
	var in quickaccess.Input
	if !platform.Decode(w, r, &in) {
		return
	}
	in.ID = ""
	m.inTx(w, r, "Could not add it to your Quick Access", func(tx pgx.Tx, user string, limit int) error {
		_, err := quickaccess.Add(r.Context(), tx, user, in, limit)
		return err
	})
}

func (m *Module) renameQuickAccess(w http.ResponseWriter, r *http.Request) {
	var in quickaccess.Rename
	if !platform.Decode(w, r, &in) {
		return
	}
	m.inTx(w, r, "Could not rename it", func(tx pgx.Tx, user string, _ int) error {
		return quickaccess.SetLabel(r.Context(), tx, user, r.PathValue("id"), in.Label)
	})
}

func (m *Module) removeQuickAccess(w http.ResponseWriter, r *http.Request) {
	m.inTx(w, r, "Could not remove it from your Quick Access", func(tx pgx.Tx, user string, _ int) error {
		return quickaccess.Remove(r.Context(), tx, user, r.PathValue("id"))
	})
}

func (m *Module) moveQuickAccess(w http.ResponseWriter, r *http.Request) {
	var in quickaccess.Move
	if !platform.Decode(w, r, &in) {
		return
	}
	m.inTx(w, r, "Could not move it", func(tx pgx.Tx, user string, _ int) error {
		return quickaccess.MoveTo(r.Context(), tx, user, r.PathValue("id"), in.Position)
	})
}
