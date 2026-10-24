package observability

import (
	"net/http"
	"sort"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/arrowipc"
	"wemanageit/internal/telemetry/model"
)

// ArrowEnvelope is carried in each frame's meta.custom so the browser can
// rebuild the JSON envelope from an Arrow response (decision 9).
type ArrowEnvelope struct {
	Panel  string `json:"panel,omitempty"`
	RefID  string `json:"refId"`
	Status int    `json:"status"`
	Error  string `json:"error,omitempty"`
	From   int64  `json:"from,omitempty"`
	To     int64  `json:"to,omitempty"`
	// Inner is the frame's own meta.custom, kept.
	Inner any `json:"inner,omitempty"`
}

// flatten turns a query result into frames tagged with their envelope; a
// query with an error or no frames becomes one empty frame.
func flatten(out QueryResult) []model.Frame {
	var frames []model.Frame
	add := func(panel string, from, to int64, results map[string]RefResult) {
		keys := make([]string, 0, len(results))
		for k := range results {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, ref := range keys {
			res := results[ref]
			env := ArrowEnvelope{Panel: panel, RefID: ref, Status: res.Status, Error: res.Error, From: from, To: to}
			if len(res.Frames) == 0 {
				frames = append(frames, model.Frame{RefID: ref, Meta: model.FrameMeta{Custom: env}})
				continue
			}
			for _, f := range res.Frames {
				e := env
				e.Inner = f.Meta.Custom
				f.Meta.Custom = e
				if f.RefID == "" {
					f.RefID = ref
				}
				frames = append(frames, f)
			}
		}
	}
	add("", 0, 0, out.Results)
	pids := make([]string, 0, len(out.Panels))
	for id := range out.Panels {
		pids = append(pids, id)
	}
	sort.Strings(pids)
	for _, id := range pids {
		p := out.Panels[id]
		add(id, p.From, p.To, p.Results)
	}
	return frames
}

func (m *Module) writeArrow(w http.ResponseWriter, out QueryResult) {
	w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
	w.WriteHeader(200)
	if err := arrowipc.WriteFrames(w, flatten(out)); err != nil {
		// Headers are sent; the client sees a truncated stream and falls
		// back to JSON.
		return
	}
}

var _ = platform.JSON
