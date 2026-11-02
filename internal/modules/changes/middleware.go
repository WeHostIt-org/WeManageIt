package changes

import (
	"context"
	"encoding/json"
	"net/http"

	"wemanageit/internal/platform"
)

// Refusals lets every API operation explain a change the calendar refused:
// whatever error the handler wrote for it (handlers wrap enqueue errors in
// their own ways), the response becomes 423 Locked, or 409 when an
// approval would let it through, with the decision.
func Refusals(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(platform.WithChangeHolder(r.Context()))
		next.ServeHTTP(&refusalWriter{ResponseWriter: w, ctx: r.Context()}, r)
	})
}

type refusalWriter struct {
	http.ResponseWriter
	ctx      context.Context
	replaced bool
}

func (w *refusalWriter) WriteHeader(code int) {
	if code >= 400 && !w.replaced {
		if ref := platform.ChangeRefused(w.ctx); ref != nil {
			w.replaced = true
			w.Header().Set("Content-Type", "application/json")
			w.Header().Del("Content-Length")
			w.ResponseWriter.WriteHeader(ref.Status)
			_ = json.NewEncoder(w.ResponseWriter).Encode(ref.Body)
			return
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *refusalWriter) Write(b []byte) (int, error) {
	if w.replaced {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func (w *refusalWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *refusalWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// RunbookGate decides a Runbook's change. Starting a run is refused only
// by freezes that block (its steps that change something ask on their
// own). A Run step passes here: its execution is checked and recorded
// when it is queued, so an approval for it matches the execution. A
// manual step that changes something is decided and recorded here.
func (m *Module) RunbookGate(ctx context.Context, req Request, start, manual bool) (bool, string, error) {
	req.Origin, req.Class = platform.OriginRunbook, Runbooks
	switch {
	case start:
		d, err := m.Check(ctx, req)
		if err != nil {
			return false, "", err
		}
		if d.Outcome == Block {
			platform.RefuseChange(ctx, platform.ChangeRefusal{Status: 423, Body: map[string]any{"error": d.Reason, "code": "frozen", "decision": d}})
			return false, d.Reason, nil
		}
		return true, "", nil
	case !manual:
		return true, "", nil
	}
	d, record, err := m.Decide(ctx, m.DB, req)
	var frozen *FrozenError
	if err != nil && !asFrozen(err, &frozen) {
		return false, "", err
	}
	if record != nil {
		if err = record(""); err != nil {
			return false, "", err
		}
	}
	return d.Allowed(), d.Reason, nil
}

func asFrozen(err error, target **FrozenError) bool {
	f, ok := err.(*FrozenError)
	if ok {
		*target = f
	}
	return ok
}
