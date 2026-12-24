package uptime

// The editor's Reference: every slot (from slotTable), the class names
// Core's markup carries and the custom properties the base theme reads.
// Tests check that each class and property listed here exists in
// statuspage/base.css or page.html, and that every class the comment block
// at the top of base.css names is listed, so the Reference cannot drift.

// ClassReference is a class (or element.class) Core's markup carries.
type ClassReference struct {
	Selector    string `json:"selector"`
	Description string `json:"description"`
}

// VariableReference is a custom property the base theme reads.
type VariableReference struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// DesignReference is what the editor's Reference panel lists.
type DesignReference struct {
	Slots     []SlotReference     `json:"slots"`
	Classes   []ClassReference    `json:"classes"`
	Variables []VariableReference `json:"variables"`
}

var classTable = []ClassReference{
	{"html.wmi-status[data-theme]", "The document; data-theme is auto, dark or light, from the page's theme."},
	{"body.st-body[data-state]", "The body, with the overall verdict for whole-page styling."},
	{".st-skip", "The \"Skip to services\" link of the built-in layout."},
	{".st-shell", "The built-in layout's centred column."},
	{".st-header", "The built-in header."},
	{".st-logo", "The logo image (<wmi-logo>)."},
	{".st-heading", "The built-in title and description block."},
	{".st-title", "The built-in title."},
	{".st-description", "The page's description, Markdown (<wmi-text field=\"description\">)."},
	{".st-overall[data-state]", "The verdict banner (<wmi-overall>): operational, partial, major, maintenance, unchecked or empty."},
	{".st-overall-words", "The verdict in words."},
	{".st-checked", "\"Last check <time>\": when the services were last checked (in <wmi-overall>, and <wmi-updated>)."},
	{".st-updated", "\"Page updated <time>\": when the page was made (in <wmi-overall>, and <wmi-updated>)."},
	{".st-stale", "The notice at the top of the page once the last check is older than Status settings allow; body.st-body then has data-stale=\"true\"."},
	{".st-section", "A section: incidents, maintenance or past incidents."},
	{".st-section-title", "A section's heading."},
	{".st-incidents", "Open incidents (<wmi-incidents>)."},
	{".st-past-incidents", "Resolved incidents (<wmi-incidents state=\"resolved\">)."},
	{".st-incident[data-style][data-state]", "One incident: data-style is info, warning, danger, primary, light or dark; data-state investigating, identified, monitoring or resolved."},
	{".st-incident-title", "An incident's title."},
	{".st-incident-meta", "An incident's state, start or resolution, and what it affects."},
	{".st-affects", "\"Affects …\": the monitors an incident concerns."},
	{".st-timeline", "An incident's updates, newest first."},
	{".st-update[data-state]", "One update."},
	{".st-update-head", "An update's state and time."},
	{".st-update-body", "An update's text, Markdown."},
	{".st-past", "The details element holding resolved incidents."},
	{".st-past-list", "The list inside .st-past."},
	{".st-maintenance", "Maintenance windows (<wmi-maintenance>)."},
	{".st-slos", "The service levels section."},
	{".st-slo-list", "The list of service levels."},
	{".st-slo[data-state]", "One service level: met, missed or unknown."},
	{".st-slo-name", "A service level's name."},
	{".st-slo-result", "What was achieved."},
	{".st-slo-target", "The target and the period."},
	{".st-window[data-state]", "One maintenance window: active or upcoming."},
	{".st-window-title", "A window's title."},
	{".st-window-time", "When a window runs."},
	{".st-services", "The built-in layout's services area."},
	{".st-group[data-state]", "One group of monitors (<wmi-groups>, <wmi-group>), with the group's verdict."},
	{".st-group-head", "A group's name and summary."},
	{".st-group-name", "A group's name."},
	{".st-group-state", "A group's summary in words."},
	{".st-monitors", "The list of a group's monitors."},
	{".st-monitors-single", "The list around one monitor (<wmi-monitor>)."},
	{".st-monitor[data-state][data-monitor]", "One monitor: data-state is up, down, pending, maintenance, paused or unknown; data-monitor its ID."},
	{".st-monitor-head", "A monitor's name, tags and state."},
	{".st-monitor-name", "A monitor's name."},
	{".st-monitor-link", "A monitor's address, when the page links it."},
	{".st-tags", "A monitor's tags."},
	{".st-tag", "One tag."},
	{".st-state[data-state]", "A state with its icon (in a monitor line, and <wmi-status>)."},
	{".st-state-words", "A state in words."},
	{".st-days", "The daily uptime strip (SVG)."},
	{".st-day[data-state]", "One day: up, degraded, down, maintenance or empty."},
	{".st-days-legend", "The strip's legend."},
	{".st-uptime-90", "The strip's uptime over its days."},
	{".st-days-text", "The strip's days in words, folded (details)."},
	{".st-days-key", "What the strip's colours and shapes mean, under a group's monitors."},
	{".st-hidden", "Words for screen readers only."},
	{".st-monitor-meta", "A monitor's recent checks, uptime, response time and certificate."},
	{".st-recent", "The recent checks label and bar."},
	{".st-beats", "The recent checks bar (SVG)."},
	{".st-beat[data-state]", "One check: up, down, pending or maintenance."},
	{".st-beat-cross", "The cross drawn on a failed check or day."},
	{".st-beat-outline", "The outline of a pending or maintenance check."},
	{".st-beat-empty", "A dot where there is no check yet."},
	{".st-uptime[data-range]", "Uptime over a range: 24h, 7d, 30d, 90d or 1y (in a monitor line, and <wmi-uptime>)."},
	{".st-response", "Average response time (in a monitor line, and <wmi-response>)."},
	{".st-cert[data-state]", "Certificate expiry: ok, warn or bad."},
	{".st-chart[data-monitor][data-range]", "A response time chart (<wmi-chart>)."},
	{".st-chart-svg", "The chart's SVG."},
	{".st-chart-axis", "The chart's base line."},
	{".st-chart-area", "The area under the chart's line."},
	{".st-chart-line", "The chart's line."},
	{".st-chart-dot", "A lone sample, drawn as a dot (a line with round caps: style its stroke)."},
	{".st-chart-caption", "The chart's caption."},
	{".st-chart-name", "The monitor's name in the caption."},
	{".st-chart-summary", "Average and highest response time in the caption."},
	{".st-icon[data-state]", "A state icon (SVG)."},
	{".st-icon-fill", "An icon's filled shape."},
	{".st-icon-ring", "An icon's ring."},
	{".st-icon-mark", "An icon's mark (tick, cross, bar)."},
	{".st-chip[data-state]", "A small state label."},
	{".st-prose", "Markdown text: description, footer and incident updates."},
	{".st-empty-note", "\"No services\" notes."},
	{".st-footer", "The built-in footer."},
	{".st-footer-text", "The page's footer, Markdown (<wmi-text field=\"footer\">)."},
	{".st-feeds", "The RSS and Atom links (<wmi-feed-links>)."},
	{".st-powered", "\"Powered by WeManageIt\" (<wmi-powered-by>)."},
}

var variableTable = []VariableReference{
	{"--st-canvas", "The page background."},
	{"--st-surface", "Cards: the verdict, groups, incidents."},
	{"--st-surface-raised", "Raised parts: group heads, chips."},
	{"--st-edge", "Borders."},
	{"--st-divider", "Lines between monitors and sections."},
	{"--st-text", "Text."},
	{"--st-text-muted", "Secondary text."},
	{"--st-accent", "Links, focus rings and charts."},
	{"--st-up", "Up and operational."},
	{"--st-down", "Down and major outage."},
	{"--st-pending", "Pending, degraded and partial outage."},
	{"--st-maintenance", "Maintenance."},
	{"--st-empty", "No data."},
	{"--st-mark", "Marks drawn on coloured shapes (ticks and crosses)."},
	{"--st-radius", "Corner radius of cards."},
	{"--st-font", "The page's font stack."},
	{"--st-mono", "The monospace font stack."},
	{"--st-width", "The built-in layout's column width."},
}

func designReference() DesignReference {
	slots := make([]SlotReference, len(slotTable))
	for i, s := range slotTable {
		if s.Attributes == nil {
			s.Attributes = []SlotAttribute{}
		}
		slots[i] = s
	}
	return DesignReference{Slots: slots, Classes: classTable, Variables: variableTable}
}
