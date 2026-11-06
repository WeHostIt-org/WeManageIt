package alerts

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Flow is an alert a Flow's Send Alert node sends (key flow:<key>):
// through the routing rules, or to the Alerters it names.
const Flow = "flow"

func init() { Types = append(Types, Flow) }

// SendInput is an alert a Flow sends. Mode notify sends it once; raise
// opens it until a resolve with the same key closes it.
type SendInput struct {
	Mode     string            `json:"mode"`
	Key      string            `json:"key"`
	Level    string            `json:"level"`
	Title    string            `json:"title"`
	Message  string            `json:"message"`
	Details  map[string]string `json:"details"`
	Alerters []string          `json:"alerters"`
	Source   map[string]any    `json:"source"`
}

// SendResult says what was sent.
type SendResult struct {
	Mode     string   `json:"mode"`
	Key      string   `json:"key"`
	Alerters []string `json:"alerters"`
	Routed   bool     `json:"routed"`
}

// sendFlow raises, notifies or resolves a Flow's alert. Its keys live under
// flow:, so a Flow can only resolve the alerts Flows raised.
func (m *Module) sendFlow(w http.ResponseWriter, r *http.Request) {
	// A Flow run's Send Alert node calls in as the run's owner, who may not
	// be an administrator; the engine has already checked they may run the
	// Flow. Their alerts stay under that Flow's own keys.
	flow, fromRun := platform.FlowRun(r.Context())
	scoped := fromRun && platform.CurrentUser(r).Role != "admin"
	if !scoped && !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SendInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Key = strings.TrimPrefix(strings.TrimSpace(in.Key), Flow+":")
	if scoped && !strings.HasPrefix(in.Key, flow+":") {
		in.Key = flow + ":" + in.Key
	}
	switch {
	case in.Mode != "notify" && in.Mode != "raise" && in.Mode != "resolve":
		platform.Error(w, 400, "Send is notify, raise or resolve")
		return
	case in.Key == "" || len(in.Key) > 400:
		platform.Error(w, 400, "Give the alert a key of up to 400 characters")
		return
	case in.Mode != "resolve" && (strings.TrimSpace(in.Title) == "" || utf8.RuneCountInString(in.Title) > 200):
		platform.Error(w, 400, "Give the alert a title of up to 200 characters")
		return
	case utf8.RuneCountInString(in.Message) > 10000:
		platform.Error(w, 400, "Keep the message under 10000 characters")
		return
	case len(in.Details) > 50:
		platform.Error(w, 400, "Send at most 50 details")
		return
	}
	key := Flow + ":" + in.Key
	out := SendResult{Mode: in.Mode, Key: key, Alerters: []string{}}
	if in.Mode == "resolve" {
		if err := m.Resolve(r.Context(), key, in.Message); err != nil {
			platform.Error(w, 500, "Could not resolve the alert")
			return
		}
		platform.Audit(m.DB, r, "alert.resolve", key, "success")
		platform.JSON(w, 200, out)
		return
	}
	if in.Level == "" {
		in.Level = "warning"
	}
	if levels[in.Level] == 0 {
		platform.Error(w, 400, "The level is info, warning or critical")
		return
	}
	if len(in.Alerters) > 0 {
		all, err := m.alerters(r.Context(), m.DB, false)
		if err != nil {
			platform.Error(w, 503, "Alerters are unavailable")
			return
		}
		for _, ref := range in.Alerters {
			found := ""
			for _, a := range all {
				if a.ID == ref || strings.EqualFold(a.Name, ref) {
					found = a.ID
					break
				}
			}
			if found == "" {
				platform.Error(w, 400, "No enabled Alerter "+ref)
				return
			}
			out.Alerters = append(out.Alerters, found)
		}
	}
	out.Routed = len(out.Alerters) == 0
	details := map[string]string{}
	for k, v := range in.Details {
		details[k] = v
	}
	if name, _ := in.Source["flowName"].(string); name != "" {
		details["flow"] = name
	}
	if node, _ := in.Source["node"].(string); node != "" {
		details["node"] = node
	}
	e := Event{Key: key, Type: Flow, Level: in.Level, Title: strings.TrimSpace(in.Title), Message: in.Message, Details: details, Route: out.Alerters}
	var err error
	if in.Mode == "raise" {
		err = m.Raise(r.Context(), e)
	} else {
		err = m.Notify(r.Context(), e)
	}
	if err != nil {
		platform.Error(w, 500, "Could not send the alert")
		return
	}
	platform.Audit(m.DB, r, "alert.send", key, "success")
	platform.JSON(w, 200, out)
}
