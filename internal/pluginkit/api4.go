package pluginkit

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Plugin API 4 adds what large integrations, such as a billing system or a
// help desk, need: chart sections, a detail drawer for one row of a
// table, events that raise alerts and start Flows, Flow steps with typed
// inputs and outputs, and files handlers return for download. See
// docs/design/plugin-api-4.md.

// Series is one series of a chart: the row key holding its values.
type Series struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Detail opens one row of a table: Bind copies row values into the
// input of every section (input name to row key), so a ticket's thread,
// its reply form and its client's invoices all get the ticket's ID.
type Detail struct {
	// Title names the drawer; the row's label follows it.
	Title    string            `json:"title,omitempty"`
	Bind     map[string]string `json:"bind"`
	Sections []View            `json:"sections"`
	// Page opens the row as a page in place of the table, with the table's
	// row actions as its buttons and its sections in tabs (API 24).
	Page bool `json:"page,omitempty"`
}

// Event is something the plugin reports happening in its service, such
// as a new ticket. Alert raises a WeManageIt alert for each one (and an
// event that says resolve resolves it); triggers can start Flows and
// Actions from any event.
type Event struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Fields describe the event's data, for whoever builds a Flow on it.
	Fields []Output    `json:"fields,omitempty"`
	Alert  *EventAlert `json:"alert,omitempty"`
	// Change makes each event of this type a change in the change timeline
	// (API 18, api18.go).
	Change *EventChange `json:"change,omitempty"`
}

// EventAlert is the alert an event raises: info, warning or critical.
// API 5 reads it from the event's data: LevelFrom names the data key and
// Map turns its values into levels (or none, for no alert); Level is the
// fallback.
type EventAlert struct {
	Level     string            `json:"level,omitempty"`
	LevelFrom string            `json:"levelFrom,omitempty"`
	Map       map[string]string `json:"map,omitempty"`
}

// Source is where Core gets events: Poll, a read handler run every Every
// with the cursor it returned last, or Webhook, requests from the service
// that Core authenticates before the handler sees them.
type Source struct {
	ID      string   `json:"id"`
	Label   string   `json:"label,omitempty"`
	Poll    string   `json:"poll,omitempty"`
	Every   string   `json:"every,omitempty"`
	Webhook *Webhook `json:"webhook,omitempty"`
}

// Webhook is an inbound endpoint per connection with a secret Core keeps.
// Verify says how a request proves it knows the secret: hmac-sha256 (the
// body's HMAC in Header, hex, optionally prefixed sha256=), token (the
// secret in Header, by default Authorization: Bearer) or query
// (?token=, for services that only take an address).
type Webhook struct {
	Handler string `json:"handler"`
	Verify  string `json:"verify"`
	Header  string `json:"header,omitempty"`
	// API 6: the signature's prefix (such as "v1=") and encoding (hex or
	// base64) for hmac-sha256; for timestamped-hmac-sha256 the header's
	// format, "t={t},v1={sig}" by default, over "{t}.{body}".
	Prefix   string `json:"prefix,omitempty"`
	Encoding string `json:"encoding,omitempty"`
	Format   string `json:"format,omitempty"`
}

// FlowStep is a step type for Flows: Handler (read or write) runs with the
// step's inputs, checked against Inputs, and its result is checked
// against Outputs.
type FlowStep struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Handler     string   `json:"handler"`
	Inputs      []Field  `json:"inputs,omitempty"`
	Outputs     []Output `json:"outputs,omitempty"`
}

// Output is a typed value a Flow step returns or an event carries.
type Output struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is string, number, boolean, object or list.
	Type string `json:"type"`
}

// OutputTypes are the types of outputs and event fields.
var OutputTypes = []string{"string", "number", "boolean", "object", "list"}

// AlertLevels are the levels an event's alert may have.
var AlertLevels = []string{"info", "warning", "critical"}

// Verifications are the ways Core authenticates a webhook.
var Verifications = []string{"hmac-sha256", "token", "query", "timestamped-hmac-sha256", "hmac-sha1"}

var headerPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// paramNamePattern is a query parameter or body field name a credential
// sets: header characters plus underscores (Beeminder's auth_token).
var paramNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Fingerprint normalizes a SHA-256 certificate fingerprint to 64
// lowercase hex digits, with or without colons or spaces as entered; ""
// when it is not one.
func Fingerprint(v string) string {
	v = strings.ToLower(strings.NewReplacer(":", "", " ", "", "-", "").Replace(strings.TrimSpace(v)))
	if !fingerprintPattern.MatchString(v) {
		return ""
	}
	return v
}

// Event finds a declared event.
func (m *Manifest) Event(id string) (Event, bool) {
	for _, e := range m.Events {
		if e.ID == id {
			return e, true
		}
	}
	return Event{}, false
}

// Source finds a declared event source.
func (m *Manifest) Source(id string) (Source, bool) {
	for _, s := range m.Sources {
		if s.ID == id {
			return s, true
		}
	}
	return Source{}, false
}

// FlowStep finds a contributed Flow step.
func (m *Manifest) FlowStep(id string) (FlowStep, bool) {
	if m.Contributes != nil {
		for _, s := range m.Contributes.FlowSteps {
			if s.ID == id {
				return s, true
			}
		}
	}
	return FlowStep{}, false
}

// Interval is a polling source's interval, or zero when it is not valid.
func (s Source) Interval() time.Duration { return Schedule{Every: s.Every}.Interval() }

func (m *Manifest) chartProblems(w string, v View, bad func(string, ...any)) {
	if m.API < 4 {
		bad("%s: chart sections need api 4", w)
	}
	if v.Chart != "line" && v.Chart != "bar" {
		bad("%s: chart must be line (a time series) or bar", w)
	}
	if strings.TrimSpace(v.X) == "" {
		bad("%s: x names the row key on the x axis", w)
	}
	// Two series, as the design system draws them: cyan solid and
	// magenta dashed or hatched.
	if len(v.Series) == 0 || len(v.Series) > 2 {
		bad("%s: a chart has one or two series", w)
	}
	seen := map[string]bool{}
	for _, s := range v.Series {
		if s.Key == "" || strings.TrimSpace(s.Label) == "" || seen[s.Key] {
			bad("%s: every series needs its own key and a label", w)
		}
		seen[s.Key] = true
	}
	if len(v.Unit) > 12 {
		bad("%s: unit is up to 12 characters", w)
	}
}

func (m *Manifest) detailProblems(w string, v View, inDetail bool, section func(string, View), bad func(string, ...any)) {
	d := v.Detail
	w += " detail"
	if m.API < 4 {
		bad("%s: row details need api 4", w)
	}
	if inDetail {
		bad("%s: a detail's tables cannot open another detail", w)
		return
	}
	if len(d.Title) > 60 {
		bad("%s: title is up to 60 characters", w)
	}
	if len(d.Bind) == 0 || len(d.Bind) > 10 {
		bad("%s: bind 1-10 row values to the sections' input", w)
	}
	for input, key := range d.Bind {
		if !namePattern.MatchString(input) || key == "" {
			bad("%s: bind maps input names to row keys", w)
		}
	}
	// A detail that opens as a page has tabs for more (API 25).
	most := 10
	if d.Page && m.API >= 25 {
		most = 20
	}
	if len(d.Sections) == 0 || len(d.Sections) > most {
		bad("%s: add 1-%d sections", w, most)
	}
	for i, s := range d.Sections {
		section(fmt.Sprintf("%s section %d", w, i+1), s)
	}
}

// api4Problems checks events, their sources and Flow steps.
func (m *Manifest) api4Problems(handler func(where, name, mode string), fields func(where string, list []Field) map[string]Field, bad func(string, ...any)) {
	var steps []FlowStep
	if m.Contributes != nil {
		steps = m.Contributes.FlowSteps
	}
	if len(m.Events) == 0 && len(m.Sources) == 0 && len(steps) == 0 {
		return
	}
	if m.API < 4 {
		bad("events, sources and flowSteps need api 4")
	}
	if len(m.Events) > 50 {
		bad("events: up to 50")
	}
	events := map[string]bool{}
	for _, e := range m.Events {
		w := "event " + strconv.Quote(e.ID)
		if !namePattern.MatchString(e.ID) || events[e.ID] {
			bad("%s: ids are unique names of letters, digits and _, such as ticketOpened", w)
		}
		events[e.ID] = true
		if strings.TrimSpace(e.Label) == "" || len(e.Label) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		outputs(w+" field", e.Fields, bad)
		if e.Alert != nil {
			m.alertProblems(w, e.Alert, e.Fields, bad)
		}
	}
	if len(m.Sources) > 0 && len(m.Events) == 0 {
		bad("sources: declare the events they report")
	}
	if len(m.Sources) > 10 {
		bad("sources: up to 10")
	}
	sources := map[string]bool{}
	for _, s := range m.Sources {
		w := "source " + strconv.Quote(s.ID)
		if !tabPattern.MatchString(s.ID) || sources[s.ID] {
			bad("%s: ids are unique lowercase letters, digits and hyphens", w)
		}
		sources[s.ID] = true
		if len(s.Label) > 60 {
			bad("%s: label is up to 60 characters", w)
		}
		switch {
		case (s.Poll == "") == (s.Webhook == nil):
			bad("%s: give either poll (with every) or webhook", w)
		case s.Poll != "":
			handler(w+" poll", s.Poll, "read")
			if s.Interval() == 0 {
				bad("%s: every must be a duration from 1m to 24h, such as 5m", w)
			}
		default:
			if s.Every != "" {
				bad("%s: every is for polling sources", w)
			}
			if h, ok := m.Handlers[s.Webhook.Handler]; ok && h.Mode == "job" {
				bad("%s webhook: handler %q must be a read or write handler: Core needs its events", w, s.Webhook.Handler)
			} else {
				handler(w+" webhook", s.Webhook.Handler, "")
			}
			if !contains(Verifications, s.Webhook.Verify) {
				bad("%s webhook: verify is hmac-sha256, hmac-sha1, token, query or timestamped-hmac-sha256", w)
			}
			switch {
			case s.Webhook.Header != "" && !headerPattern.MatchString(s.Webhook.Header):
				bad("%s webhook: header is a header name, such as X-Signature", w)
			case s.Webhook.Verify == "hmac-sha1" && m.API < 7:
				bad("%s webhook: hmac-sha1 needs api 7", w)
			case (s.Webhook.Verify == "hmac-sha256" || s.Webhook.Verify == "hmac-sha1" || s.Webhook.Verify == "timestamped-hmac-sha256") && s.Webhook.Header == "":
				bad("%s webhook: %s needs the header that carries the signature", w, s.Webhook.Verify)
			case s.Webhook.Verify == "query" && s.Webhook.Header != "":
				bad("%s webhook: query verification takes no header", w)
			}
			m.webhookProblems6(w, s.Webhook, bad)
		}
	}
	if len(steps) > 50 {
		bad("contributes.flowSteps: up to 50")
	}
	ids := map[string]bool{}
	for _, s := range steps {
		w := "flow step " + strconv.Quote(s.ID)
		if !tabPattern.MatchString(s.ID) || ids[s.ID] {
			bad("%s: ids are unique lowercase letters, digits and hyphens", w)
		}
		ids[s.ID] = true
		if strings.TrimSpace(s.Label) == "" || len(s.Label) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		if len(s.Description) > 300 {
			bad("%s: description is up to 300 characters", w)
		}
		if h, ok := m.Handlers[s.Handler]; ok && h.Mode == "job" {
			bad("%s: handler %q must be a read or write handler: Flows need its result", w, s.Handler)
		} else {
			handler(w, s.Handler, "")
		}
		if len(s.Inputs) > 30 {
			bad("%s: up to 30 inputs", w)
		}
		for _, f := range s.Inputs {
			if f.OptionsFrom != "" {
				bad("%s input %q: Flow step inputs list their options", w, f.ID)
			}
			if f.ID == "connection" {
				bad("%s input %q: connection is the step's own setting", w, f.ID)
			}
		}
		fields(w+" input", s.Inputs)
		outputs(w+" output", s.Outputs, bad)
	}
}

func outputs(w string, list []Output, bad func(string, ...any)) {
	if len(list) > 30 {
		bad("%s: up to 30", w)
	}
	seen := map[string]bool{}
	for _, o := range list {
		if !namePattern.MatchString(o.Key) || seen[o.Key] || strings.TrimSpace(o.Label) == "" || !contains(OutputTypes, o.Type) {
			bad("%s %q: keys are unique names with a label and a type of %s", w, o.Key, strings.Join(OutputTypes, ", "))
		}
		seen[o.Key] = true
	}
}
