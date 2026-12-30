package ai

// AI helpers (AI4, docs/AI-ASSISTANT.md, AI Helpers): one-click questions
// on incidents, alerts, Observe, changes, vulnerabilities, backups, costs,
// automation and search. A helper reads what it needs through Core's API
// as the person, so only what they could open; shows what would be shared,
// masked for the reply's provider; and sends nothing until the person sends
// it to the assistant. The reply is labelled AI generated and lists the
// sources the helper read. Helpers never change anything themselves: a
// change the reply suggests goes through the assistant's propose and act
// tools, and so through an Approval.
//
// Every helper is off until an administrator turns it on in the AI policy;
// the permission rules (explain, at the helper's page and item) then decide
// where it is offered.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// schemaV7 is the rest of AI4: the helpers', digests' and Knowledge store's
// switches, any helper's kind on a preview, and the logs it carried.
const schemaV7 = `
ALTER TABLE ai_policy ADD COLUMN helpers jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN digests boolean NOT NULL DEFAULT false,
 ADD COLUMN knowledge boolean NOT NULL DEFAULT false,
 ADD COLUMN knowledge_embedder text NOT NULL DEFAULT 'local',
 ADD COLUMN knowledge_model text NOT NULL DEFAULT '';
ALTER TABLE ai_help_shares DROP CONSTRAINT IF EXISTS ai_help_shares_kind_check,
 ADD CONSTRAINT ai_help_shares_kind_check CHECK(kind ~ '^[a-z_]{1,40}$'),
 ADD COLUMN log_server text NOT NULL DEFAULT '',
 ADD COLUMN log_kind text NOT NULL DEFAULT '',
 ADD COLUMN log_item text NOT NULL DEFAULT '',
 ADD COLUMN provider text NOT NULL DEFAULT '',
 ADD COLUMN model text NOT NULL DEFAULT '',
 ADD COLUMN parts_hash text NOT NULL DEFAULT '',
 ADD COLUMN sources jsonb NOT NULL DEFAULT '[]';
CREATE TABLE ai_digests(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 cadence text NOT NULL CHECK(cadence IN ('daily','weekly')),
 hour integer NOT NULL CHECK(hour BETWEEN 0 AND 23), weekday integer NOT NULL DEFAULT 1 CHECK(weekday BETWEEN 0 AND 6),
 sections text[] NOT NULL, route uuid[] NOT NULL DEFAULT '{}',
 provider text NOT NULL, model text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true, next_at timestamptz NOT NULL, last_at timestamptz,
 last_state text NOT NULL DEFAULT '', last_error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ai_digests_due ON ai_digests(next_at) WHERE enabled;
CREATE TABLE ai_knowledge(
 id bigserial PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `,
 source text NOT NULL CHECK(source IN ('docs','runbook','incident')), ref text NOT NULL,
 title text NOT NULL, restricted boolean NOT NULL DEFAULT false,
 chunk integer NOT NULL, body text NOT NULL, embedder text NOT NULL, vec real[] NOT NULL,
 indexed_at timestamptz NOT NULL DEFAULT now(), UNIQUE(tenant_id, source, ref, chunk));
CREATE TABLE ai_knowledge_state(
 tenant_id bigint PRIMARY KEY DEFAULT ` + tenantDefault + `, state text NOT NULL DEFAULT 'idle',
 started_at timestamptz, finished_at timestamptz, items integer NOT NULL DEFAULT 0,
 chunks integer NOT NULL DEFAULT 0, skipped integer NOT NULL DEFAULT 0, error text NOT NULL DEFAULT '', by_user text NOT NULL DEFAULT '');
INSERT INTO module_migrations VALUES('ai',7);`

// helperSource is one read a helper makes, as the person. A required one
// that cannot be read stops the helper; the others are left out and said.
type helperSource struct {
	id, title    string
	method, path string
	body         any
	required     bool
	// node and capability, when set, are decided for the person before
	// the read; a source the rules do not allow is left out.
	node, capability string
}

// helperInput is what a helper is asked about.
type helperInput struct {
	Item  *PageItem
	Query string
	Text  string
}

// helperDef is one helper.
type helperDef struct {
	Key, Title, Category, Description string
	// Node is the page it lives on; Any lets it run on any page (Explain
	// This Page), decided at the page it is asked on.
	Node string
	Any  bool
	// ItemKind is the item it needs; Query and Text whether it needs the
	// person's words or text from the page.
	ItemKind      string
	ItemOptional  bool
	NeedsQuery    bool
	NeedsText     bool
	TextTitle     string
	UsesKnowledge bool
	Sources       func(in helperInput) []helperSource
	// Logs, when set, are read like every log read for AI: decided where
	// they live, bounded by the policy, counted and audited. They are left
	// out when logs for AI are off or not allowed.
	Logs     func(in helperInput) *HelpLogs
	Question func(in helperInput) string
}

var helperItemRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

func esc(s string) string { return url.PathEscape(s) }

func incidentSources(in helperInput, changes bool) []helperSource {
	id := esc(in.Item.ID)
	out := []helperSource{
		{id: "incident", title: "Incident " + in.Item.ID, method: "GET", path: "/api/incidents/" + id, required: true},
		{id: "timeline", title: "Its timeline", method: "GET", path: "/api/incidents/" + id + "/timeline"},
	}
	if changes {
		out = append(out,
			helperSource{id: "changes", title: "Recent changes and deploys", method: "GET", path: "/api/changes/events?limit=50"},
			helperSource{id: "alerts", title: "Open alerts", method: "GET", path: "/api/alerts?state=open&limit=100"},
			helperSource{id: "runbooks", title: "Suggested Runbooks", method: "GET", path: "/api/runbooks/suggest?incident=" + url.QueryEscape(in.Item.ID)},
			helperSource{id: "metrics", title: "Scrape targets that were down", method: "POST", path: "/api/observe/query", node: "observe/metrics-browser", capability: "read.metrics",
				body: map[string]any{"from": "now-6h", "to": "now", "queries": []map[string]any{{"refId": "A", "datasource": map[string]string{"uid": "wmi-metrics"}, "expr": "up == 0", "maxDataPoints": 60}}}})
	}
	return out
}

// incidentLogs are the error lines of the policy's log window, from
// Observe's logs (WMI-1805).
func incidentLogs(helperInput) *HelpLogs {
	return &HelpLogs{Kind: "observe", Datasource: "wmi-logs", Query: `{level=~"error|fatal|critical"}`}
}

func datasources(helperInput) []helperSource {
	return []helperSource{{id: "datasources", title: "Data sources you may query", method: "GET", path: "/api/observe/datasources", required: true}}
}

func none(helperInput) []helperSource { return nil }

func fixed(q string) func(helperInput) string { return func(helperInput) string { return q } }

// helpers is every helper, in the plan's order.
var helpers = []helperDef{
	{Key: "incident_summary", Title: "Summarise This Incident", Category: "Incidents and alerts", Node: "incidents/incidents", ItemKind: "incident", UsesKnowledge: true,
		Description: "What changed, correlated with alerts, recent deploys and changes, and the likely cause with evidence.",
		Sources:     func(in helperInput) []helperSource { return incidentSources(in, true) },
		Logs:        incidentLogs,
		Question: fixed("Summarise this incident: what changed and when, how it lines up with the alerts, recent deploys and changes shared here, " +
			"the likely cause with the evidence for it from the error logs and the metrics shared here (name the source of each point), and what to check next. Similar past incidents may help.")},
	{Key: "incident_status_update", Title: "Draft a Status Update", Category: "Incidents and alerts", Node: "incidents/incidents", ItemKind: "incident",
		Description: "A short status page update for this incident, to review before posting.",
		Sources:     func(in helperInput) []helperSource { return incidentSources(in, false) },
		Question: fixed("Draft a short status page update about this incident for the people affected, in plain words: what is affected, what is being done " +
			"and when the next update comes. Keep internal names and details out. Do not post it; I will review it.")},
	{Key: "incident_review", Title: "Draft a Post-Incident Review", Category: "Incidents and alerts", Node: "incidents/incidents", ItemKind: "incident", UsesKnowledge: true,
		Description: "A post-incident review: summary, timeline, impact, cause, lessons and follow-ups.",
		Sources:     func(in helperInput) []helperSource { return incidentSources(in, true) },
		Logs:        incidentLogs,
		Question: fixed("Draft a blameless post-incident review: summary, timeline, impact, the likely root cause with evidence, what went well, " +
			"what to improve and follow-up actions with owners to be named.")},
	{Key: "alert_dedupe", Title: "Group Noisy Alerts", Category: "Incidents and alerts", Node: "overview/alerts",
		Description: "Open alerts that are likely the same problem, and the noisy ones.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "alerts", title: "Open alerts", method: "GET", path: "/api/alerts?state=open&limit=200", required: true}}
		},
		Question: fixed("Group these open alerts that are likely the same underlying problem, name the noisy ones, and suggest which to merge, " +
			"silence or tune, with the alert IDs as evidence. Change nothing.")},
	{Key: "observe_query", Title: "Write a Query", Category: "Observe", Node: "observe/explore", NeedsQuery: true,
		Description: "Turns a question into PromQL, LogQL or TraceQL, shown for you to run.",
		Sources:     datasources,
		Question: func(in helperInput) string {
			return "Write a query for this, for one of the data sources shared here: " + in.Query + "\nUse PromQL for metrics, LogQL for logs or TraceQL " +
				"for traces. Show the query in a code block, name the data source and explain it. Do not run it; I will run it myself."
		}},
	{Key: "observe_log_pattern", Title: "Explain This Log Pattern", Category: "Observe", Node: "observe/logs-browser", NeedsText: true, TextTitle: "Log pattern",
		Description: "What produces a log pattern and whether it signals a problem.", Sources: none,
		Question: fixed("Explain this log pattern: what produces it, whether it signals a problem, and what to check next.")},
	{Key: "observe_dashboard", Title: "Suggest a Dashboard", Category: "Observe", Node: "observe/explore", NeedsQuery: true,
		Description: "Panels and queries for a service's dashboard.", Sources: datasources,
		Question: func(in helperInput) string {
			return "Suggest a dashboard for this service: " + in.Query + "\nList the panels, the query of each for a data source shared here, " +
				"and why each matters. Do not create it; I will."
		}},
	{Key: "observe_anomaly", Title: "Flag Anomalies", Category: "Observe", Node: "observe/explore", NeedsText: true, TextTitle: "Values shown",
		Description: "Unusual values in the series a panel shows.", Sources: none,
		Question: fixed("Look at these values and flag anything anomalous: when, how unusual it is, and what may explain it. Say so if nothing stands out.")},
	{Key: "change_explain", Title: "Explain This Change", Category: "Changes and security", Node: "automation/change-calendar", NeedsText: true, TextTitle: "Diff or drift",
		Description: "What a diff or drift changes, what it affects and the risk.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "changes", title: "Recent changes", method: "GET", path: "/api/changes/events?limit=30"}}
		},
		Question: fixed("Explain this diff or drift: what it changes, what it affects, and the risk of it, using the recent changes for context.")},
	{Key: "plan_risk", Title: "Review the Risk", Category: "Changes and security", Node: "automation/approvals", ItemKind: "approval",
		Description: "A risk review of a plan waiting for approval.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "approval", title: "Approval " + in.Item.ID, method: "GET", path: "/api/approvals/" + esc(in.Item.ID), required: true},
				{id: "changes", title: "Recent changes", method: "GET", path: "/api/changes/events?limit=30"}}
		},
		Question: fixed("Review the risk of this plan before it is approved: what it changes, what could go wrong, how to roll it back, and anything " +
			"missing. Do not approve or reject it; that stays with the approvers.")},
	{Key: "vuln_prioritise", Title: "Prioritise by Exposure", Category: "Changes and security", Node: "security-access/vulnerabilities",
		Description: "Open findings ordered by how exposed they are.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "findings", title: "Open findings", method: "GET", path: "/api/vulnerabilities/findings?state=open", required: true},
				{id: "policy", title: "Vulnerability policy", method: "GET", path: "/api/vulnerabilities/policy"}}
		},
		Question: fixed("Prioritise these open findings by exposure: internet-facing and critical Servers first, known exploitation, then fix availability. " +
			"Give a short ordered list with the finding IDs and why.")},
	{Key: "backup_digest", Title: "Backup Health Digest", Category: "Backups and cost", Node: "backup-recovery/backups",
		Description: "A weekly digest of backup health.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "dashboard", title: "Backup dashboard", method: "GET", path: "/api/backup-dashboard", required: true},
				{id: "points", title: "Recovery points", method: "GET", path: "/api/backup-recovery-points"}}
		},
		Question: fixed("Write a short backup health digest for the past week: what failed, what is late or missing, storage trends, and what to fix first.")},
	{Key: "restore_reminders", Title: "Restore Test Reminders", Category: "Backups and cost", Node: "backup-recovery/recovery",
		Description: "Services whose restores have not been tested recently.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "recovery", title: "Recovery readiness", method: "GET", path: "/api/recovery/overview", required: true},
				{id: "points", title: "Recovery points", method: "GET", path: "/api/backup-recovery-points"}}
		},
		Question: fixed("Which services have no recent restore test or weak recovery evidence? List them by risk, with a suggested restore test for each.")},
	{Key: "cost_spike", Title: "Explain the Cost Change", Category: "Backups and cost", Node: "overview/cost",
		Description: "Why spend rose or fell, from the trend and the breakdown.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "trend", title: "Cost trend", method: "GET", path: "/api/costs/trend?months=6", required: true},
				{id: "summary", title: "This month", method: "GET", path: "/api/costs/summary"}}
		},
		Question: fixed("Explain the latest change in spend: which Servers, Stacks or providers moved it, by how much, and what may have caused it.")},
	{Key: "cloud_spend", Title: "Explain Cloud Spend", Category: "Backups and cost", Node: "infrastructure/cloud",
		Description: "What the cloud accounts cost, what moved it and what is paid for but not used.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "spend", title: "Cloud spend this month", method: "GET", path: "/api/cloud/spend", required: true},
				{id: "customers", title: "Cloud spend by customer", method: "GET", path: "/api/cloud/spend?by=customer"},
				{id: "findings", title: "Billed but maybe not needed", method: "GET", path: "/api/cloud/findings"}}
		},
		Question: fixed("Explain what the cloud accounts cost this month: the largest parts, how the expected total compares with the budgets and the revenue shared here, " +
			"and what is paid for but looks unused, with its price. Say which numbers are estimates. Change nothing.")},
	{Key: "cloud_sizes", Title: "Suggest Cloud Sizes", Category: "Backups and cost", Node: "infrastructure/cloud",
		Description: "Cloud servers that look too large, too small or idle, and what another size would cost.",
		Sources: func(helperInput) []helperSource {
			return []helperSource{{id: "servers", title: "Cloud servers", method: "GET", path: "/api/cloud/servers", required: true},
				{id: "pools", title: "Pools and their last decisions", method: "GET", path: "/api/cloud/pools"},
				{id: "findings", title: "Billed but maybe not needed", method: "GET", path: "/api/cloud/findings"}}
		},
		Question: fixed("Which of these cloud servers and pools look too large, too small or idle? List them by what could be saved, with the evidence for each, " +
			"and leave out any you have no evidence for. Suggest a change only with the tool that proposes Cloud changes: it asks a person and never makes the change.")},
	{Key: "action_script", Title: "Help with This Script", Category: "Automation", Node: "automation/actions", ItemKind: "action", NeedsQuery: true,
		Description: "Explains or improves an Action's script; it is never run.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "action", title: "Action " + in.Item.ID, method: "GET", path: "/api/actions/" + esc(in.Item.ID), required: true}}
		},
		Question: func(in helperInput) string {
			return "Help with this Action's script: " + in.Query + "\nExplain what matters and show any change as a code block. Do not run it."
		}},
	{Key: "runbook_draft", Title: "Draft a Runbook", Category: "Automation", Node: "automation/runbooks", ItemKind: "incident", ItemOptional: true, NeedsQuery: true, UsesKnowledge: true,
		Description: "A Runbook draft for a problem, from an incident when one is named.",
		Sources: func(in helperInput) []helperSource {
			if in.Item == nil {
				return nil
			}
			return incidentSources(in, false)
		},
		Question: func(in helperInput) string {
			return "Draft a Runbook for this: " + in.Query + "\nGive the trigger, the checks, each step with how to verify it, and how to roll back. " +
				"Do not create it; I will review it first."
		}},
	{Key: "run_diagnosis", Title: "Diagnose This Run", Category: "Automation", Node: "automation/executions", ItemKind: "execution",
		Description: "Why a run failed, from its output.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "run", title: "Run " + in.Item.ID, method: "GET", path: "/api/jobs/" + esc(in.Item.ID), required: true}}
		},
		Question: fixed("Diagnose this run: why it failed, the evidence in its output, and what to change before running it again.")},
	{Key: "search_answer", Title: "Answer in Search", Category: "Search", Node: "overview/search", NeedsQuery: true, UsesKnowledge: true,
		Description: "A natural-language answer from what search finds for you.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "search", title: "Search results", method: "GET", path: "/api/search?q=" + url.QueryEscape(clip(in.Query, 200)), required: true}}
		},
		Question: func(in helperInput) string {
			return "Answer this from the search results and knowledge shared here, naming the items you used: " + in.Query
		}},
	{Key: "explain_page", Title: "Explain This Page", Category: "Search", Any: true, NeedsText: true, TextTitle: "What the page shows",
		Description: "What the page you are on shows and what stands out.", Sources: none,
		Question: fixed("Explain this page: what it shows, what stands out, and anything that needs attention.")},
	{Key: "ask_docs", Title: "Ask the Docs", Category: "Search", Node: "docs/docs-search", NeedsQuery: true, UsesKnowledge: true,
		Description: "Answers from Docs pages you may read, with the pages named.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "docs", title: "Docs search", method: "GET", path: "/api/docs/search?q=" + url.QueryEscape(clip(in.Query, 200))}}
		},
		Question: func(in helperInput) string {
			return "Answer from the Docs pages shared here only, and name the pages you used; say so if they do not answer it: " + in.Query
		}},
	{Key: "docs_suggest", Title: "Suggest a Docs Page", Category: "Search", Node: "incidents/incidents", ItemKind: "incident", UsesKnowledge: true,
		Description: "The Docs pages that help with this incident, or the page worth writing from it.",
		Sources:     func(in helperInput) []helperSource { return incidentSources(in, false) },
		Question: fixed("Which Docs pages shared here help with this incident? Name them and say why. If none covers it, suggest a new page: " +
			"its title, the space it belongs in and an outline. Do not create it; I will.")},
	{Key: "docs_from_flow", Title: "Draft Docs for This Flow", Category: "Search", Node: "automation/flows", ItemKind: "flow",
		Description: "A Docs page draft that explains a Flow: what starts it, its steps, inputs and what to do when it fails.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "flow", title: "Flow " + in.Item.ID, method: "GET", path: "/api/flows/" + esc(in.Item.ID), required: true}}
		},
		Question: fixed("Draft a Docs page in Markdown that explains this Flow to the people who run it: what starts it, each step, its inputs " +
			"and outputs, and what to do when it fails. Leave out secrets and keys. Do not create the page; I will review it first.")},
	{Key: "docs_from_runbook", Title: "Draft Docs for This Runbook", Category: "Search", Node: "automation/runbooks", ItemKind: "runbook",
		Description: "A Docs page draft from a Runbook: when to use it, the steps and how to check each.",
		Sources: func(in helperInput) []helperSource {
			return []helperSource{{id: "runbook", title: "Runbook " + in.Item.ID, method: "GET", path: "/api/runbooks/" + esc(in.Item.ID), required: true}}
		},
		Question: fixed("Draft a Docs page in Markdown from this Runbook: when to use it, what it needs, each step with how to check it, and " +
			"how to roll back. Do not create the page; I will review it first.")},
}

// HelperKeys lists every helper's key, in order.
func HelperKeys() []string {
	out := make([]string, 0, len(helpers))
	for _, h := range helpers {
		out = append(out, h.Key)
	}
	return out
}

func helperOf(key string) (helperDef, bool) {
	for _, h := range helpers {
		if h.Key == key {
			return h, true
		}
	}
	return helperDef{}, false
}

// checkHelperSwitches accepts only known helpers.
func checkHelperSwitches(s map[string]bool) error {
	if len(s) > len(helpers) {
		return errors.New("Name each helper once")
	}
	for k := range s {
		if _, ok := helperOf(k); !ok {
			return fmt.Errorf("There is no helper %q", clip(k, 40))
		}
	}
	return nil
}

// helpersWiden says a helper is turned on.
func helpersWiden(before, after map[string]bool) bool {
	for k, on := range after {
		if on && !before[k] {
			return true
		}
	}
	return false
}

// helperOn says the policy has the helper on.
func (m *Module) helperOn(ctx context.Context, key string) error {
	h, ok := helperOf(key)
	if !ok {
		return errors.New("There is no such helper")
	}
	p, err := m.policy(ctx, nil)
	if err != nil {
		return errors.New("Could not read the AI policy")
	}
	if !p.Helpers[key] {
		return errors.New(h.Title + " is off in the AI policy")
	}
	return nil
}

// HelperView is a helper as a page offers it.
type HelperView struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Node        string `json:"node,omitempty"`
	ItemKind    string `json:"itemKind,omitempty"`
	NeedsQuery  bool   `json:"needsQuery"`
	NeedsText   bool   `json:"needsText"`
	// On is the policy's switch for it.
	On bool `json:"on"`
}

// HelperInput asks a helper what it would share.
type HelperInput struct {
	Helper string    `json:"helper"`
	Node   string    `json:"node,omitempty"`
	Item   *PageItem `json:"item,omitempty"`
	// Query is the person's own words; Text what the page shows (a diff, a
	// log pattern, values), read as untrusted data.
	Query    string `json:"query,omitempty"`
	Text     string `json:"text,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

func (m *Module) registerHelpers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/helpers", m.listHelpers)
	mux.HandleFunc("POST /api/ai/helpers/preview", m.helperPreview)
}

func (m *Module) listHelpers(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	if _, ok := m.user(w, r); !ok {
		return
	}
	p, err := m.policy(r.Context(), nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	out := []HelperView{}
	for _, h := range helpers {
		out = append(out, HelperView{Key: h.Key, Title: h.Title, Category: h.Category, Description: h.Description, Node: h.Node, ItemKind: h.ItemKind,
			NeedsQuery: h.NeedsQuery, NeedsText: h.NeedsText, On: p.Helpers[h.Key]})
	}
	platform.JSON(w, 200, out)
}

// maxHelperSources bounds the knowledge passages a helper adds.
const maxKnowledgePassages = 6

func (m *Module) helperPreview(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in HelperInput
	if !platform.Decode(w, r, &in) {
		return
	}
	h, known := helperOf(in.Helper)
	if !known {
		platform.Error(w, 400, "Name a helper from the list")
		return
	}
	node := h.Node
	if h.Any {
		node = in.Node
		if !pageKeyPattern.MatchString(node) || !knownNode(node) {
			platform.Error(w, 400, "Name the page by its key, such as infrastructure/containers")
			return
		}
	}
	if in.Item != nil && (in.Item.Kind == "" || in.Item.ID == "") {
		in.Item = nil
	}
	if h.ItemKind != "" {
		if in.Item == nil && !h.ItemOptional {
			platform.Error(w, 400, "Name the "+h.ItemKind+" to ask about")
			return
		}
		if in.Item != nil && (in.Item.Kind != h.ItemKind || !helperItemRef.MatchString(in.Item.ID)) {
			platform.Error(w, 400, "Name the "+h.ItemKind+" by its id")
			return
		}
	} else {
		in.Item = nil
	}
	if in.Item != nil {
		in.Item = &PageItem{Kind: in.Item.Kind, ID: in.Item.ID, Name: clip(in.Item.Name, 200)}
	}
	in.Query, in.Text = strings.TrimSpace(in.Query), strings.TrimSpace(in.Text)
	if h.NeedsQuery && in.Query == "" {
		platform.Error(w, 400, "Say what you want to know")
		return
	}
	if utf8.RuneCountInString(in.Query) > 500 {
		platform.Error(w, 400, "Ask in at most 500 characters")
		return
	}
	if h.NeedsText && in.Text == "" {
		platform.Error(w, 400, "Share what the page shows")
		return
	}
	if utf8.RuneCountInString(in.Text) > maxErrorRunes {
		platform.Error(w, 400, "Share at most 8,000 characters from the page")
		return
	}
	if !h.NeedsQuery {
		in.Query = ""
	}
	if !h.NeedsText {
		in.Text = ""
	}
	var err error
	// A rule decides on the item's one true ID, read as the person.
	if in.Item, err = m.canonicalItem(ctx, u, in.Item); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	if err := m.helpAllowed(ctx, u.ID, h.Key, node, in.Item, logTarget{}); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if err := m.capPreviews(ctx, u.ID); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	pv, ok := m.previewProvider(w, r, u, in.Provider, in.Model)
	if !ok {
		return
	}

	hin := helperInput{Item: in.Item, Query: in.Query, Text: in.Text}
	got, err := m.helperParts(ctx, u, h, node, hin, pv.local)
	if err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	parts, sources, skipped := got.parts, got.sources, got.skipped
	question := h.Question(hin)
	if len(skipped) > 0 {
		slices.Sort(skipped)
	}
	title := h.Title
	if in.Item != nil && in.Item.Name != "" {
		title += ": " + in.Item.Name
	}
	m.finishPreview(w, r, u, pv, share{kind: h.Key, node: node, item: in.Item, title: title, question: question, sources: sources, skipped: skipped, logs: got.logs}, parts)
}
