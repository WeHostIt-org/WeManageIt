package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// maxStream is the longest a stream stays open.
const maxStream = 30 * time.Minute

// eventPrefix marks an output line as a structured event: scripts print
// WMI_EVENT {"type": "token", ...} to stream tokens, tool calls or progress.
const eventPrefix = "WMI_EVENT "

func (m *Module) jobEvents(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if j, err := m.Jobs.Get(r.Context(), r.PathValue("id")); err != nil || !jobs.Visible(r.Context(), j.Kind) {
		platform.Error(w, 404, "Execution unavailable")
		return
	}
	m.stream(w, r, "job:"+r.PathValue("id"))
}

func (m *Module) flowEvents(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.Jobs.Get(r.Context(), r.PathValue("job")); err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	m.stream(w, r, "flow:"+r.PathValue("job"))
}

// stream sends a run as server-sent events until it ends:
//   - output: {"text"}, new output of the execution
//   - event: a structured event the script printed (WMI_EVENT {...})
//   - step: a Flow step's record, whenever it changes
//   - result: {"state", "result", "error"}, last
func (m *Module) stream(w http.ResponseWriter, r *http.Request, ref string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	send := func(event string, data any) {
		raw, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}
	kind, id, _ := strings.Cut(ref, ":")
	sent, partial := 0, ""
	steps := map[string]string{}
	deadline, ping := time.Now().Add(maxStream), time.Now()
	ctx := r.Context()
	for {
		// Whether it ended is asked first: an execution's last output is
		// saved with its state, so what is read next is complete.
		state, message, result := m.Outcome(ctx, ref)
		// The execution's output: the job, or a Flow's coordinator.
		if kind == "job" || kind == "flow" {
			if j, err := m.Jobs.Get(ctx, id); err == nil {
				out := j.Output
				if len(out) < sent {
					sent = 0
				}
				if len(out) > sent {
					chunk := out[sent:]
					sent = len(out)
					send("output", map[string]string{"text": chunk})
					lines := strings.Split(partial+chunk, "\n")
					partial = lines[len(lines)-1]
					for _, l := range lines[:len(lines)-1] {
						if i := strings.Index(l, eventPrefix); i >= 0 {
							var ev any
							if json.Unmarshal([]byte(strings.TrimSpace(l[i+len(eventPrefix):])), &ev) == nil {
								send("event", ev)
							}
						}
					}
				}
			}
		}
		if kind == "flow" && m.Steps != nil {
			if raw, err := m.Steps(ctx, id); err == nil {
				var records []map[string]any
				_ = json.Unmarshal(raw, &records)
				for _, rec := range records {
					path, _ := rec["path"].(string)
					key := fmt.Sprint(rec["state"], rec["note"], rec["attempts"], rec["jobIds"])
					if steps[path] != key {
						steps[path] = key
						send("step", rec)
					}
				}
			}
		}
		if state != "" {
			out := map[string]any{"state": state}
			if len(result) > 0 {
				out["result"] = json.RawMessage(result)
			}
			if message != "" {
				out["error"] = message
			}
			send("result", out)
			return
		}
		if time.Since(ping) > 15*time.Second {
			fmt.Fprint(w, ": still running\n\n")
			flusher.Flush()
			ping = time.Now()
		}
		if time.Now().After(deadline) {
			send("timeout", map[string]string{"error": "The stream closed after 30 minutes; the run continues"})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}
