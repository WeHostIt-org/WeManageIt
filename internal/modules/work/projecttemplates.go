package work

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// This file is the project templates: those built in, by the kind of work
// they are for, and those people save from their own projects.

// schemaV39 adds saved templates, and marks the fields a built-in template
// made, so the next project of that template shares them.
const schemaV39 = `
CREATE TABLE IF NOT EXISTS work_project_templates(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 content jsonb NOT NULL,
 created_by text NOT NULL DEFAULT '',
 created_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE work_field_defs ADD COLUMN IF NOT EXISTS made_by_template text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('work',39) ON CONFLICT DO NOTHING;`

const (
	maxSavedTemplates = 50
	savedGroup        = "Your Templates"
)

// ProjectTemplate is what a new project can start from, as Create Project
// shows it.
type ProjectTemplate struct {
	// ID is a built-in template's name, or a saved one's ID.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Description string `json:"description"`
	// IssueTypes, Statuses, Fields and Requests are names, for a preview.
	IssueTypes []TemplateType   `json:"issueTypes"`
	Statuses   []TemplateStatus `json:"statuses"`
	Fields     []string         `json:"fields"`
	Requests   []string         `json:"requests"`
	// Board is the kind of the first board: scrum or kanban.
	Board string `json:"board"`
	// View is the project's tab that opens first.
	View string `json:"view"`
	// Desk says the service desk starts turned on.
	Desk bool `json:"desk"`
	// Saved templates say who made them; CanRemove is for the caller.
	SavedBy   string     `json:"savedBy,omitempty"`
	SavedAt   *time.Time `json:"savedAt,omitempty"`
	CanRemove bool       `json:"canRemove"`
}

// TemplateType is an issue type in a template's preview.
type TemplateType struct {
	Name string `json:"name"`
	Icon string `json:"icon"`
}

// TemplateStatus is a status in a template's preview.
type TemplateStatus struct {
	Name     string `json:"name"`
	Category string `json:"category"`
}

// ProjectTemplateInput saves a project's set-up as a template.
type ProjectTemplateInput struct {
	Project     string `json:"project"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type templateField struct {
	name, kind string
	options    []string
}

type templateRequest struct{ name, description, group, issueType string }

// builtinTemplate is a template that comes with Work. Issue types, the
// workflow and fields that Work does not have yet are made when the first
// project uses them.
type builtinTemplate struct {
	id, name, group, about string
	types                  []string
	workflow, board, view  string
	desk                   bool
	fields                 []templateField
	requests               []templateRequest
}

const (
	groupSoftware  = "Software Development"
	groupService   = "IT and Service"
	groupProjects  = "Project Work"
	groupMarketing = "Marketing and Design"
	groupBusiness  = "Sales, People and Finance"
)

func selectField(name string, options ...string) templateField {
	return templateField{name, "select", options}
}

var (
	dateField = func(name string) templateField { return templateField{name: name, kind: "date"} }
	money     = func(name string) templateField { return templateField{name: name, kind: "money"} }
	textField = func(name string) templateField { return templateField{name: name, kind: "text"} }
	urlField  = func(name string) templateField { return templateField{name: name, kind: "url"} }
)

// builtinTemplates are in the order Create Project shows them.
var builtinTemplates = []builtinTemplate{
	{id: "scrum", name: "Scrum", group: groupSoftware, about: "Plan work in sprints from a backlog, and look back on each one.",
		types: []string{"Epic", "Story", "Task", "Bug", "Sub-task"}, workflow: "scrum", board: "scrum", view: "backlog"},
	{id: "kanban", name: "Kanban", group: groupSoftware, about: "Work flows from selected to done on one board, without sprints.",
		types: []string{"Epic", "Task", "Bug", "Sub-task"}, workflow: "kanban", board: "kanban", view: "board"},
	{id: "bugs", name: "Bug Tracking", group: groupSoftware, about: "Bugs are triaged before anyone works on them.",
		types: []string{"Epic", "Bug", "Task", "Sub-task"}, workflow: "bug-triage", board: "kanban", view: "list"},
	{id: "software", name: "Software", group: groupSoftware, about: "Sprints with initiatives above the epics, for larger products.",
		types: []string{"Initiative", "Epic", "Story", "Task", "Bug", "Sub-task"}, workflow: "scrum", board: "scrum", view: "board"},
	{id: "devops", name: "DevOps", group: groupSoftware, about: "Build, review, release and run a service, with its incidents beside its work.",
		types: []string{"Epic", "Story", "Task", "Bug", "Incident", "Sub-task"}, workflow: "devops", board: "kanban", view: "board",
		fields: []templateField{selectField("Environment", "Development", "Staging", "Production")}},
	{id: "roadmap", name: "Product Roadmap", group: groupSoftware, about: "Collect ideas, weigh them and place the chosen ones on a timeline.",
		types: []string{"Idea", "Epic", "Task"}, workflow: "roadmap", board: "kanban", view: "timeline",
		fields: []templateField{selectField("Impact", "High", "Medium", "Low"), selectField("Effort", "High", "Medium", "Low")}},
	{id: "cross-team", name: "Cross-Team Planning", group: groupSoftware, about: "Initiatives and epics that several teams deliver, on one timeline.",
		types: []string{"Initiative", "Epic", "Milestone", "Task"}, workflow: "simple", board: "kanban", view: "timeline"},
	{id: "release", name: "Release Management", group: groupSoftware, about: "Take each release from plan to production with its checks.",
		types: []string{"Release", "Task", "Bug", "Sub-task"}, workflow: "release", board: "kanban", view: "board",
		fields: []templateField{dateField("Release Date"), urlField("Release Notes")}},
	{id: "testing", name: "Acceptance Testing", group: groupSoftware, about: "Run test cases, and follow what failed until it passes.",
		types: []string{"Test Case", "Bug", "Task"}, workflow: "testing", board: "kanban", view: "board",
		fields: []templateField{textField("Expected Result"), selectField("Test Environment", "Staging", "Production")}},

	{id: "servicedesk", name: "Service Desk", group: groupService, about: "An empty service desk with its portal, for requests you set up yourself.",
		types: []string{"Task", "Incident", "Problem", "Change", "Sub-task"}, workflow: "simple", board: "kanban", view: "queues", desk: true},
	{id: "it-service", name: "IT Service Management", group: groupService, about: "Requests, incidents, problems and changes of an IT team.",
		types: []string{"Service Request", "Incident", "Problem", "Change", "Task", "Sub-task"}, workflow: "service-request", board: "kanban", view: "queues", desk: true,
		requests: []templateRequest{{"Report a Problem", "Something is broken or slow.", "Problems", "Incident"}, {"Get Help", "Ask the IT team a question.", "Help", "Service Request"},
			{"Request Access", "Access to a system, folder or application.", "Access", "Service Request"}, {"Request Software", "Install or license an application.", "Equipment", "Service Request"},
			{"Request Hardware", "A computer, phone or accessory.", "Equipment", "Service Request"}}},
	{id: "general-desk", name: "General Service Desk", group: groupService, about: "One place where people ask any team for help.",
		types: []string{"Service Request", "Task", "Sub-task"}, workflow: "service-request", board: "kanban", view: "queues", desk: true,
		requests: []templateRequest{{"Ask a Question", "Anything you want to know.", "Help", "Service Request"}, {"Make a Request", "Something you need from us.", "Help", "Service Request"}}},
	{id: "customer-support", name: "Customer Support", group: groupService, about: "Questions, faults and suggestions from customers.",
		types: []string{"Service Request", "Bug", "Task", "Sub-task"}, workflow: "service-request", board: "kanban", view: "queues", desk: true,
		requests: []templateRequest{{"Technical Support", "Something does not work.", "Support", "Service Request"}, {"Billing Question", "An invoice, a payment or a plan.", "Billing", "Service Request"},
			{"Report a Bug", "Tell us what went wrong.", "Support", "Bug"}, {"Suggest an Improvement", "An idea for the product.", "Feedback", "Service Request"}}},
	{id: "hr-desk", name: "HR Service Desk", group: groupService, about: "Questions and requests of employees to the people team.",
		types: []string{"Service Request", "Task", "Sub-task"}, workflow: "service-request", board: "kanban", view: "queues", desk: true,
		requests: []templateRequest{{"Ask HR", "A question on policies or benefits.", "Questions", "Service Request"}, {"Request a Document", "A letter or a confirmation.", "Documents", "Service Request"},
			{"Change My Details", "An address, a bank account or a name.", "Details", "Service Request"}, {"Leave Question", "Holidays, sickness and other leave.", "Questions", "Service Request"}}},
	{id: "facilities", name: "Facilities Requests", group: groupService, about: "Repairs, moves and access to buildings.",
		types: []string{"Service Request", "Task", "Sub-task"}, workflow: "service-request", board: "kanban", view: "queues", desk: true,
		fields: []templateField{textField("Location")},
		requests: []templateRequest{{"Report a Repair", "Something in the building needs fixing.", "Building", "Service Request"}, {"Access or Keys", "A badge, key or parking place.", "Access", "Service Request"},
			{"Move a Workplace", "A desk, chair or a whole team.", "Workplace", "Service Request"}}},
	{id: "legal", name: "Legal Requests", group: groupService, about: "Contracts to review and questions for the legal team.",
		types: []string{"Service Request", "Task", "Sub-task"}, workflow: "legal", board: "kanban", view: "queues", desk: true,
		fields: []templateField{dateField("Needed By"), textField("Other Party")},
		requests: []templateRequest{{"Review a Contract", "Check a contract before it is signed.", "Contracts", "Service Request"}, {"Ask for Legal Advice", "A question for the legal team.", "Advice", "Service Request"},
			{"Request a Confidentiality Agreement", "An agreement with another party.", "Contracts", "Service Request"}}},
	{id: "incident", name: "Incidents", group: groupService, about: "Detect, mitigate and resolve incidents, then write the postmortem.",
		types: []string{"Incident", "Problem", "Change", "Task", "Sub-task"}, workflow: "incident", board: "kanban", view: "board"},

	{id: "project-management", name: "Project Management", group: groupProjects, about: "Tasks and milestones of one project, on a timeline.",
		types: []string{"Epic", "Milestone", "Task", "Sub-task"}, workflow: "simple", board: "kanban", view: "timeline"},
	{id: "tasks", name: "Task Tracking", group: groupProjects, about: "A plain list of tasks with parts.",
		types: []string{"Task", "Sub-task"}, workflow: "simple", board: "kanban", view: "list"},
	{id: "work-breakdown", name: "Work Breakdown", group: groupProjects, about: "Split a large piece of work into phases, deliverables and tasks.",
		types: []string{"Epic", "Deliverable", "Task", "Sub-task"}, workflow: "simple", board: "kanban", view: "list"},
	{id: "event", name: "Event Planning", group: groupProjects, about: "Everything to arrange before, on and after the day.",
		types: []string{"Milestone", "Task", "Sub-task"}, workflow: "event", board: "kanban", view: "calendar",
		fields: []templateField{textField("Supplier"), money("Cost")}},
	{id: "procurement", name: "Procurement", group: groupProjects, about: "Purchases from request through approval and order to delivery.",
		types: []string{"Purchase", "Task", "Sub-task"}, workflow: "procurement", board: "kanban", view: "board",
		fields: []templateField{textField("Supplier"), money("Cost"), dateField("Delivery Date")}},
	{id: "document-approval", name: "Document Approval", group: groupProjects, about: "Write, review, approve and publish documents.",
		types: []string{"Document", "Task", "Sub-task"}, workflow: "document", board: "kanban", view: "board",
		fields: []templateField{urlField("Document Link")}},
	{id: "policy", name: "Policy Management", group: groupProjects, about: "Policies with their owner, approval and next review.",
		types: []string{"Policy", "Task", "Sub-task"}, workflow: "document", board: "kanban", view: "list",
		fields: []templateField{dateField("Next Review"), urlField("Document Link")}},

	{id: "campaign", name: "Campaign Management", group: groupMarketing, about: "Campaigns with their tasks, dates and channels.",
		types: []string{"Campaign", "Task", "Sub-task"}, workflow: "campaign", board: "kanban", view: "timeline",
		fields: []templateField{selectField("Channel", "Email", "Social Media", "Web", "Events", "Print"), money("Budget")}},
	{id: "content", name: "Content Calendar", group: groupMarketing, about: "Articles, posts and videos by the day they are published.",
		types: []string{"Content", "Task", "Sub-task"}, workflow: "content", board: "kanban", view: "calendar",
		fields: []templateField{selectField("Channel", "Email", "Social Media", "Web", "Events", "Print"), urlField("Published At")}},
	{id: "launch", name: "Product Launch", group: groupMarketing, about: "Every team's part of a launch, up to the day itself.",
		types: []string{"Epic", "Milestone", "Task", "Sub-task"}, workflow: "simple", board: "kanban", view: "timeline"},
	{id: "web-design", name: "Web Design", group: groupMarketing, about: "Pages from brief through design and build to live.",
		types: []string{"Epic", "Page", "Task", "Bug", "Sub-task"}, workflow: "web-design", board: "kanban", view: "board",
		fields: []templateField{urlField("Design Link")}},
	{id: "assets", name: "Asset Creation", group: groupMarketing, about: "Requests for images, video and copy, reviewed before use.",
		types: []string{"Creative", "Task", "Sub-task"}, workflow: "content", board: "kanban", view: "board",
		fields: []templateField{selectField("Format", "Image", "Video", "Copy", "Presentation"), urlField("Design Link")}},

	{id: "sales", name: "Sales Pipeline", group: groupBusiness, about: "Deals from first talk to won or lost, with their value.",
		types: []string{"Deal", "Task", "Sub-task"}, workflow: "sales", board: "kanban", view: "board",
		fields: []templateField{textField("Company"), money("Deal Value"), dateField("Expected Close")}},
	{id: "leads", name: "Lead Tracking", group: groupBusiness, about: "New contacts until they are qualified or let go.",
		types: []string{"Lead", "Task", "Sub-task"}, workflow: "leads", board: "kanban", view: "board",
		fields: []templateField{textField("Company"), selectField("Lead Source", "Website", "Referral", "Event", "Advertising", "Other")}},
	{id: "recruitment", name: "Recruitment", group: groupBusiness, about: "Candidates from application to offer.",
		types: []string{"Candidate", "Task", "Sub-task"}, workflow: "recruitment", board: "kanban", view: "board",
		fields: []templateField{textField("Position"), selectField("Candidate Source", "Careers Page", "Referral", "Agency", "Other")}},
	{id: "onboarding", name: "Employee Onboarding", group: groupBusiness, about: "What each new colleague needs before and after day one.",
		types: []string{"New Hire", "Task", "Sub-task"}, workflow: "onboarding", board: "kanban", view: "board",
		fields: []templateField{dateField("First Day"), textField("Department")}},
	{id: "performance", name: "Performance Reviews", group: groupBusiness, about: "Reviews from self-assessment to the talk and its follow-up.",
		types: []string{"Review", "Task", "Sub-task"}, workflow: "review", board: "kanban", view: "list",
		fields: []templateField{selectField("Review Period", "First Quarter", "Second Quarter", "Third Quarter", "Fourth Quarter", "Full Year")}},
	{id: "budgeting", name: "Budgeting", group: groupBusiness, about: "Budget requests with their amount, checked and approved.",
		types: []string{"Budget Item", "Task", "Sub-task"}, workflow: "approval", board: "kanban", view: "list",
		fields: []templateField{textField("Department"), money("Amount")}},
	{id: "month-end", name: "Month-End Close", group: groupBusiness, about: "The steps that close the books, by day.",
		types: []string{"Milestone", "Task", "Sub-task"}, workflow: "month-end", board: "kanban", view: "calendar"},
	{id: "expenses", name: "Expense Tracking", group: groupBusiness, about: "Expenses from claim through approval to payment.",
		types: []string{"Expense", "Task"}, workflow: "expense", board: "kanban", view: "list",
		fields: []templateField{money("Amount"), selectField("Expense Type", "Travel", "Meals", "Equipment", "Software", "Other"), dateField("Expense Date")}},
}

// templateTypes are the issue types templates bring with them.
var templateTypes = []IssueType{
	{Name: "Idea", Icon: "lightbulb", Description: "Something that may be worth building"},
	{Name: "Milestone", Icon: "flag", Description: "A date that others work toward"},
	{Name: "Release", Icon: "rocket", Description: "A version on its way to production"},
	{Name: "Test Case", Icon: "flask-conical", Description: "Steps to check, and what should happen"},
	{Name: "Service Request", Icon: "inbox", Description: "Something a person asks for"},
	{Name: "Deliverable", Icon: "package", Description: "A result that is handed over"},
	{Name: "Purchase", Icon: "shopping-cart", Description: "Something to buy"},
	{Name: "Document", Icon: "file-text", Description: "A document to write and approve"},
	{Name: "Policy", Icon: "scroll-text", Description: "A rule people follow, reviewed from time to time"},
	{Name: "Campaign", Icon: "megaphone", Description: "Marketing work with one goal"},
	{Name: "Content", Icon: "newspaper", Description: "An article, post or video"},
	{Name: "Page", Icon: "panels-top-left", Description: "A page of a website"},
	{Name: "Creative", Icon: "image", Description: "An image, video or text to make"},
	{Name: "Deal", Icon: "handshake", Description: "A sale that may be won"},
	{Name: "Lead", Icon: "contact", Description: "A person or company that may buy"},
	{Name: "Candidate", Icon: "user-round-search", Description: "A person who applied"},
	{Name: "New Hire", Icon: "user-round-plus", Description: "A colleague who starts soon"},
	{Name: "Review", Icon: "clipboard-check", Description: "One person's review"},
	{Name: "Budget Item", Icon: "wallet", Description: "Money asked for one purpose"},
	{Name: "Expense", Icon: "receipt", Description: "Money spent for work"},
}

// free is a workflow whose statuses are each reachable from any other.
func free(key, name, description string, statuses ...[2]string) builtinWorkflow {
	names := make([]string, len(statuses))
	for i, s := range statuses {
		names[i] = s[0]
	}
	return builtinWorkflow{key, name, description, statuses, globals(names...)}
}

// approved is a workflow in which one status is left only with an approval:
// waiting for it, approved and what follows, and sent back.
func approved(key, name, description string, first, waiting, yes [2]string, after ...[2]string) builtinWorkflow {
	w := builtinWorkflow{key: key, name: name, description: description, statuses: append([][2]string{first, waiting, yes}, after...)}
	w.transitions = []builtinTransition{{name: "Submit", from: []string{first[0]}, to: waiting[0]},
		{name: "Approve", from: []string{waiting[0]}, to: yes[0], edit: func(t *Transition) {
			t.Approval = &TransitionApproval{Roles: []string{"admin", "operator"}, Hours: 168}
		}},
		{name: "Send Back", from: []string{waiting[0], yes[0]}, to: first[0]}}
	last := yes[0]
	for _, s := range after {
		w.transitions = append(w.transitions, builtinTransition{name: s[0], from: []string{last}, to: s[0]})
		last = s[0]
	}
	if len(after) > 0 {
		w.transitions = append(w.transitions, builtinTransition{name: "Reopen", from: []string{last}, to: first[0]})
	}
	return w
}

const (
	stTodo, stDoing, stDone = "todo", "in_progress", "done"
)

// templateWorkflows are made when the first project needs them, unlike
// builtins, which every tenant starts with.
var templateWorkflows = []builtinWorkflow{
	free("devops", "DevOps", "From backlog through review and staging to production.", [2]string{"Backlog", stTodo}, [2]string{"In Progress", stDoing}, [2]string{"In Review", stDoing}, [2]string{"In Staging", stDoing}, [2]string{"In Production", stDone}),
	free("roadmap", "Product Roadmap", "Ideas are weighed, planned and delivered, or parked.", [2]string{"New Idea", stTodo}, [2]string{"Under Consideration", stTodo}, [2]string{"Planned", stTodo}, [2]string{"Building", stDoing}, [2]string{"Released", stDone}, [2]string{"Parked", stDone}),
	free("release", "Release", "A release is prepared, tested, released and watched.", [2]string{"Planned", stTodo}, [2]string{"Preparing", stDoing}, [2]string{"Testing", stDoing}, [2]string{"Releasing", stDoing}, [2]string{"Released", stDone}),
	free("testing", "Acceptance Testing", "Test cases pass, fail or wait for something.", [2]string{"To Test", stTodo}, [2]string{"Testing", stDoing}, [2]string{"Failed", stDoing}, [2]string{"Blocked", stDoing}, [2]string{"Passed", stDone}),
	free("legal", "Legal Request", "A request is taken in, reviewed and answered.", [2]string{"Waiting for Support", stTodo}, [2]string{"In Review", stDoing}, [2]string{"Waiting for Customer", stDoing}, [2]string{"Resolved", stDone}),
	free("event", "Event Planning", "Things to arrange are booked, confirmed and done.", [2]string{"To Do", stTodo}, [2]string{"In Progress", stDoing}, [2]string{"Booked", stDoing}, [2]string{"Confirmed", stDone}),
	approved("procurement", "Procurement", "A purchase is approved before it is ordered.", [2]string{"Requested", stTodo}, [2]string{"Awaiting Approval", stTodo}, [2]string{"Approved", stDoing}, [2]string{"Ordered", stDoing}, [2]string{"Received", stDone}),
	approved("document", "Document Approval", "A document is approved before it is published.", [2]string{"Draft", stTodo}, [2]string{"Awaiting Approval", stDoing}, [2]string{"Approved", stDoing}, [2]string{"Published", stDone}),
	approved("approval", "Approval", "Something asked for is approved or sent back.", [2]string{"Draft", stTodo}, [2]string{"Awaiting Approval", stDoing}, [2]string{"Approved", stDoing}, [2]string{"Done", stDone}),
	approved("expense", "Expense", "A claim is approved before it is paid.", [2]string{"Draft", stTodo}, [2]string{"Awaiting Approval", stDoing}, [2]string{"Approved", stDoing}, [2]string{"Paid", stDone}),
	free("campaign", "Campaign", "A campaign is planned, made ready, live and closed.", [2]string{"Planned", stTodo}, [2]string{"Preparing", stDoing}, [2]string{"Ready", stDoing}, [2]string{"Live", stDoing}, [2]string{"Completed", stDone}),
	free("content", "Content", "A piece is written, reviewed, scheduled and published.", [2]string{"To Do", stTodo}, [2]string{"Drafting", stDoing}, [2]string{"In Review", stDoing}, [2]string{"Scheduled", stTodo}, [2]string{"Published", stDone}),
	free("web-design", "Web Design", "A page goes from brief through design and build to live.", [2]string{"Brief", stTodo}, [2]string{"Designing", stDoing}, [2]string{"In Review", stDoing}, [2]string{"Building", stDoing}, [2]string{"Live", stDone}),
	free("sales", "Sales Pipeline", "A deal is won or lost after a proposal.", [2]string{"New", stTodo}, [2]string{"Contacted", stDoing}, [2]string{"Proposal Sent", stDoing}, [2]string{"Negotiating", stDoing}, [2]string{"Won", stDone}, [2]string{"Lost", stDone}),
	free("leads", "Lead", "A lead is contacted, then qualified or let go.", [2]string{"New", stTodo}, [2]string{"Contacted", stDoing}, [2]string{"Nurturing", stDoing}, [2]string{"Qualified", stDone}, [2]string{"Not Interested", stDone}),
	free("recruitment", "Recruitment", "A candidate is screened and interviewed before an offer.", [2]string{"Applied", stTodo}, [2]string{"Screening", stDoing}, [2]string{"Interviewing", stDoing}, [2]string{"Offer Made", stDoing}, [2]string{"Hired", stDone}, [2]string{"Not Hired", stDone}),
	free("onboarding", "Onboarding", "Before the first day, the first week and the first months.", [2]string{"Before Day One", stTodo}, [2]string{"First Week", stDoing}, [2]string{"First Months", stDoing}, [2]string{"Done", stDone}),
	free("review", "Performance Review", "A self-assessment, the manager's view and the talk.", [2]string{"To Do", stTodo}, [2]string{"Self-Assessment", stDoing}, [2]string{"Manager Review", stDoing}, [2]string{"Meeting Planned", stDoing}, [2]string{"Done", stDone}),
	free("month-end", "Month-End Close", "Each step is prepared, checked and closed.", [2]string{"To Do", stTodo}, [2]string{"In Progress", stDoing}, [2]string{"Checking", stDoing}, [2]string{"Closed", stDone}),
}

func templateOf(id string) (builtinTemplate, bool) {
	if id == customID {
		return customTemplate, true
	}
	i := slices.IndexFunc(builtinTemplates, func(t builtinTemplate) bool { return t.id == id })
	if i < 0 {
		return builtinTemplate{}, false
	}
	return builtinTemplates[i], true
}

// firstView is the tab a template's projects open on.
func firstView(id string) string {
	t, _ := templateOf(id)
	return cmp.Or(t.view, "summary")
}

func templateName(id string) string {
	t, _ := templateOf(id)
	return cmp.Or(t.name, id)
}

func builtinOf(key string) (builtinWorkflow, bool) {
	for _, list := range [][]builtinWorkflow{builtins, templateWorkflows} {
		if i := slices.IndexFunc(list, func(b builtinWorkflow) bool { return b.key == key }); i >= 0 {
			return list[i], true
		}
	}
	return builtinWorkflow{}, false
}

// typeIcon is a built-in issue type's icon.
func typeIcon(types []IssueType, name string) string {
	for _, list := range [][]IssueType{types, templateTypes} {
		if i := slices.IndexFunc(list, func(t IssueType) bool { return strings.EqualFold(t.Name, name) }); i >= 0 {
			return list[i].Icon
		}
	}
	return "square-check"
}

// chosenTemplate finds a built-in template by name, or a saved one by ID
// with the built-in one its project came from.
func (m *Module) chosenTemplate(ctx context.Context, id string) (builtinTemplate, *savedTemplate, error) {
	if b, ok := templateOf(id); ok {
		return b, nil, nil
	}
	if id != "" {
		list, err := m.savedTemplates(ctx, id)
		if err != nil {
			return builtinTemplate{}, nil, err
		}
		if len(list) == 1 {
			b, ok := templateOf(list[0].content.Base)
			if !ok {
				b, _ = templateOf("tasks")
			}
			return b, &list[0].content, nil
		}
	}
	return builtinTemplate{}, nil, refuse(400, "Unknown template; GET /api/work/project-templates lists them")
}

// lockTemplates makes two projects created at once make a type, workflow or
// field only once.
func lockTemplates(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('work-templates:'||$1::bigint::text,0))`, tenantOf(ctx))
	return err
}

// templateTypesTx are the issue types a built-in template enables, made
// when Work has none of that name.
func templateTypesTx(ctx context.Context, tx pgx.Tx, b builtinTemplate, maxLevel int) ([]string, error) {
	t := tenantOf(ctx)
	if err := lockTemplates(ctx, tx); err != nil {
		return nil, err
	}
	for _, ty := range templateTypes {
		if !slices.Contains(b.types, ty.Name) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_issue_types(tenant_id,id,name,description,icon,level,position)
 SELECT $1::bigint,$2,$3::text,$4,$5,0,COALESCE((SELECT max(position)+1 FROM work_issue_types WHERE tenant_id=$1),0)
 WHERE NOT EXISTS(SELECT 1 FROM work_issue_types WHERE tenant_id=$1 AND lower(name)=lower($3))`, t, platform.ID(), ty.Name, ty.Description, ty.Icon); err != nil {
			return nil, err
		}
	}
	names := make([]string, len(b.types))
	for i, n := range b.types {
		names[i] = strings.ToLower(n)
	}
	rows, err := tx.Query(ctx, `SELECT id::text FROM work_issue_types WHERE tenant_id=$1 AND NOT archived AND level<=$2 AND lower(name)=ANY($3) ORDER BY array_position($3,lower(name))`, t, maxLevel, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// savedTypesTx are a saved template's issue types that are still in use.
func savedTypesTx(ctx context.Context, tx pgx.Tx, c savedTemplate) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id::text FROM work_issue_types WHERE tenant_id=$1 AND NOT archived AND id::text=ANY($2) ORDER BY array_position($2,id::text)`, tenantOf(ctx), c.TypeIDs)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err == nil && len(ids) == 0 {
		err = refuse(409, "None of this template's issue types are left; choose another template")
	}
	return ids, err
}

// applyBuiltinTx gives a new project, whose issue types are set, the rest
// of a built-in template.
func applyBuiltinTx(ctx context.Context, tx pgx.Tx, b builtinTemplate, projectID, by string) error {
	t := tenantOf(ctx)
	if err := templateWorkflowTx(ctx, tx, b); err != nil {
		return err
	}
	if b.desk {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET desk=jsonb_build_object('enabled',true) WHERE tenant_id=$1 AND id=$2`, t, projectID); err != nil {
			return err
		}
	}
	// The template's own workflow, or the tenant's first one.
	if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,workflow_id)
 SELECT $1,$2,$3,id FROM work_workflows WHERE tenant_id=$1 AND published>0 AND project_id IS NULL ORDER BY archived,builtin<>$4,created_at LIMIT 1`, t, platform.ID(), projectID, b.workflow); err != nil {
		return err
	}
	// Problems and changes follow their own built-in workflows.
	if err := assignTypeWorkflows(ctx, tx, projectID); err != nil {
		return err
	}
	if err := templateBoardTx(ctx, tx, projectID, b.board, by); err != nil {
		return err
	}
	return templateExtrasTx(ctx, tx, b, projectID, by)
}

// templateBoardTx makes the first board from the statuses as they are in tx,
// where the template may just have added some.
func templateBoardTx(ctx context.Context, tx pgx.Tx, projectID, kind, by string) error {
	rows, err := tx.Query(ctx, `SELECT `+statusColumns+` FROM work_statuses WHERE tenant_id=$1 ORDER BY position,name`, tenantOf(ctx))
	if err != nil {
		return err
	}
	statuses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Status])
	if err != nil {
		return err
	}
	return firstBoardTx(ctx, tx, statuses, projectID, kind, by)
}

// templateWorkflowTx makes a template's workflow when Work lacks it.
func templateWorkflowTx(ctx context.Context, tx pgx.Tx, b builtinTemplate) error {
	t := tenantOf(ctx)
	if err := lockTemplates(ctx, tx); err != nil {
		return err
	}
	i := slices.IndexFunc(templateWorkflows, func(w builtinWorkflow) bool { return w.key == b.workflow })
	if i < 0 {
		return nil
	}
	w := templateWorkflows[i]
	var made bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_workflows WHERE tenant_id=$1 AND builtin=$2)`, t, w.key).Scan(&made); err != nil || made {
		return err
	}
	// A workflow of that name may be the organisation's own.
	name := w.name
	for n := 2; ; n++ {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_workflows WHERE tenant_id=$1 AND project_id IS NULL AND lower(name)=lower($2))`, t, w.name).Scan(&taken); err != nil {
			return err
		}
		if !taken {
			break
		}
		w.name = name + " " + strconv.Itoa(n)
	}
	ids := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT id::text,lower(name) FROM work_statuses WHERE tenant_id=$1 AND project_id IS NULL`, t)
	if err != nil {
		return err
	}
	var id, status string
	if _, err := pgx.ForEachRow(rows, []any{&id, &status}, func() error { ids[status] = id; return nil }); err != nil {
		return err
	}
	position := len(ids)
	for _, s := range w.statuses {
		// A status archived since is in use again.
		if _, err := tx.Exec(ctx, `UPDATE work_statuses SET archived=false WHERE tenant_id=$1 AND lower(name)=lower($2) AND archived AND project_id IS NULL`, t, s[0]); err != nil {
			return err
		}
	}
	return seedBuiltin(ctx, tx, t, w, ids, &position)
}

// templateExtrasTx gives a new project its template's custom fields and
// request types. A field made for one project of a template is shared with
// the next one; a field people made themselves is never opened to a project
// they did not choose.
func templateExtrasTx(ctx context.Context, tx pgx.Tx, b builtinTemplate, projectID, by string) error {
	t := tenantOf(ctx)
	for i, f := range b.fields {
		mark := f.kind + ":" + f.name
		tag, err := tx.Exec(ctx, `UPDATE work_field_defs SET project_ids=project_ids||$3::uuid,version=version+1,updated_at=now() WHERE id=(
 SELECT id FROM work_field_defs WHERE tenant_id=$1 AND made_by_template=$2 AND NOT archived AND cardinality(project_ids) BETWEEN 1 AND 199 ORDER BY created_at DESC LIMIT 1)`, t, mark, projectID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			continue
		}
		var there bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_field_defs WHERE tenant_id=$1 AND NOT archived AND cardinality(project_ids)=0 AND lower(name)=lower($2))`, t, f.name).Scan(&there); err != nil {
			return err
		}
		if there {
			// The organisation's own field already covers every project.
			continue
		}
		options := []Option{}
		for _, o := range f.options {
			options = append(options, Option{ID: slug(o), Value: o})
		}
		raw, _ := json.Marshal(options)
		if _, err := tx.Exec(ctx, `INSERT INTO work_field_defs(tenant_id,id,name,type,options,project_ids,type_ids,view_access,edit_access,position,created_by,made_by_template)
 VALUES($1,$2,$3,$4,$5,ARRAY[$6::uuid],'{}','browse','edit',$7,$8,$9)`, t, platform.ID(), f.name, f.kind, raw, projectID, i, by, mark); err != nil {
			return err
		}
	}
	for i, q := range b.requests {
		if _, err := tx.Exec(ctx, `INSERT INTO work_request_types(tenant_id,id,project_id,name,description,grp,icon,type_id,fields,position)
 SELECT $1,$2,p.id,$4,$5,$6,'help',y.id,'[]',$7 FROM work_projects p JOIN work_issue_types y ON y.tenant_id=p.tenant_id AND y.id=ANY(p.issue_type_ids) AND lower(y.name)=lower($8)
 WHERE p.tenant_id=$1 AND p.id=$3`, t, platform.ID(), projectID, q.name, q.description, q.group, i, q.issueType); err != nil {
			return err
		}
	}
	return nil
}

// savedTemplate is what a template saved from a project holds. IDs name the
// tenant's own workflows, types and fields; one that is gone is left out.
// Rights and people are not part of it.
type savedTemplate struct {
	Base          string                `json:"base"`
	Key           string                `json:"key"`
	Icon          string                `json:"icon"`
	Category      string                `json:"category"`
	Desk          bool                  `json:"desk"`
	View          string                `json:"view,omitempty"`
	TypeIDs       []string              `json:"typeIds"`
	Workflows     ProjectWorkflows      `json:"workflows"`
	Notifications json.RawMessage       `json:"notifications"`
	NoticeTexts   map[string]NoticeText `json:"noticeTexts"`
	Screens       []ScreenInput         `json:"screens"`
	Boards        []savedBoard          `json:"boards"`
	FieldIDs      []string              `json:"fieldIds"`
	Components    []ComponentFile       `json:"components"`
	Requests      []RequestType         `json:"requests"`
	Statuses      []TemplateStatus      `json:"statuses"`
	// Owned is what the project had of its own.
	Owned *savedOwned `json:"owned,omitempty"`
}

type savedBoard struct {
	Name   string      `json:"name"`
	Kind   string      `json:"kind"`
	Config BoardConfig `json:"config"`
}

type savedRow struct {
	id, name, description, by, byName string
	content                           savedTemplate
	at                                time.Time
}

// savedTemplates reads the saved templates, or one of them.
func (m *Module) savedTemplates(ctx context.Context, id string) ([]savedRow, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,created_by,created_by_name,content,created_at FROM work_project_templates WHERE tenant_id=$1 AND ($2='' OR id::text=$2) ORDER BY lower(name),id`, tenantOf(ctx), id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (savedRow, error) {
		var x savedRow
		var raw []byte
		if err := row.Scan(&x.id, &x.name, &x.description, &x.by, &x.byName, &raw, &x.at); err != nil {
			return x, err
		}
		return x, json.Unmarshal(raw, &x.content)
	})
}

// templateMaker lets through those who may create projects: templates name
// workflows, types and fields.
func (m *Module) templateMaker(w http.ResponseWriter, r *http.Request) (Viewer, bool) {
	v := m.viewer(r)
	s, err := m.settings(r.Context())
	if err != nil {
		fail(w, err, "Templates")
		return v, false
	}
	if !mayCreateProjects(v, s.CreateRole) {
		platform.Error(w, 403, "Your role may not create projects")
		return v, false
	}
	return v, true
}

func (m *Module) listProjectTemplates(w http.ResponseWriter, r *http.Request) {
	v, ok := m.templateMaker(w, r)
	if !ok {
		return
	}
	out, err := m.projectTemplates(r.Context(), v)
	if err != nil {
		fail(w, err, "Templates")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) projectTemplates(ctx context.Context, v Viewer) ([]ProjectTemplate, error) {
	types, err := m.issueTypes(ctx)
	if err != nil {
		return nil, err
	}
	saved, err := m.savedTemplates(ctx, "")
	if err != nil {
		return nil, err
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return nil, err
	}
	out := []ProjectTemplate{}
	for _, x := range saved {
		at, c := x.at, x.content
		p := ProjectTemplate{ID: x.id, Name: x.name, Group: savedGroup, Description: x.description, IssueTypes: []TemplateType{}, Statuses: c.Statuses, Fields: []string{}, Requests: []string{},
			Board: "kanban", View: cmp.Or(c.View, firstView(c.Base)), Desk: c.Desk, SavedBy: x.byName, SavedAt: &at, CanRemove: v.Admin || x.by == v.UserID}
		if len(c.Boards) > 0 {
			p.Board = c.Boards[0].Kind
		}
		for _, t := range types {
			if slices.Contains(c.TypeIDs, t.ID) && !t.Archived {
				p.IssueTypes = append(p.IssueTypes, TemplateType{t.Name, t.Icon})
			}
		}
		for _, f := range fields {
			if slices.Contains(c.FieldIDs, f.ID) && !f.Archived && f.ViewAccess != "administer" {
				p.Fields = append(p.Fields, f.Name)
			}
		}
		if c.Owned != nil {
			for _, f := range c.Owned.Fields {
				if f.ViewAccess != "administer" {
					p.Fields = append(p.Fields, f.Name)
				}
			}
		}
		for _, q := range c.Requests {
			p.Requests = append(p.Requests, q.Name)
		}
		out = append(out, p)
	}
	for _, b := range builtinTemplates {
		p := ProjectTemplate{ID: b.id, Name: b.name, Group: b.group, Description: b.about, IssueTypes: []TemplateType{}, Statuses: []TemplateStatus{}, Fields: []string{}, Requests: []string{}, Board: b.board, View: b.view, Desk: b.desk}
		for _, name := range b.types {
			p.IssueTypes = append(p.IssueTypes, TemplateType{name, typeIcon(types, name)})
		}
		wf, _ := builtinOf(b.workflow)
		for _, s := range wf.statuses {
			p.Statuses = append(p.Statuses, TemplateStatus{s[0], s[1]})
		}
		for _, f := range b.fields {
			p.Fields = append(p.Fields, f.name)
		}
		for _, q := range b.requests {
			p.Requests = append(p.Requests, q.name)
		}
		out = append(out, p)
	}
	return out, nil
}

// captureTemplate reads what a template keeps of a project.
func (m *Module) captureTemplate(ctx context.Context, p projectRow) (savedTemplate, error) {
	t := tenantOf(ctx)
	c := savedTemplate{Base: p.Template, Key: p.Key, Icon: p.Icon, Category: p.Category, Desk: p.Desk, View: p.View, TypeIDs: p.IssueTypeIDs, NoticeTexts: map[string]NoticeText{},
		Boards: []savedBoard{}, FieldIDs: []string{}, Components: []ComponentFile{}, Requests: []RequestType{}, Statuses: []TemplateStatus{}}
	var texts []byte
	if err := m.DB.QueryRow(ctx, `SELECT notify_rules,notice_texts FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, t, p.ID).Scan(&c.Notifications, &texts); err != nil {
		return c, err
	}
	_ = json.Unmarshal(texts, &c.NoticeTexts)
	var err error
	if c.Workflows, err = m.projectWorkflows(ctx, p.ID); err != nil {
		return c, err
	}
	if c.Screens, err = m.ownScreens(ctx, p.ID); err != nil {
		return c, err
	}
	comps, err := m.components(ctx, p.ID)
	if err != nil {
		return c, err
	}
	names := map[string]string{}
	for _, x := range comps {
		if !x.Archived {
			names[x.ID] = x.Name
			c.Components = append(c.Components, ComponentFile{Name: x.Name, Description: x.Description})
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT name,kind,config FROM work_boards WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY created_at,id LIMIT 20`, t, p.ID)
	if err != nil {
		return c, err
	}
	if c.Boards, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (savedBoard, error) {
		var b savedBoard
		var raw []byte
		if err := row.Scan(&b.Name, &b.Kind, &raw); err != nil {
			return b, err
		}
		err := json.Unmarshal(raw, &b.Config)
		// Other projects are not the new one's, nor are this one's epics.
		b.Config.ProjectIDs = []string{}
		b.Config.QuickFilters = slices.DeleteFunc(b.Config.QuickFilters, func(q QuickFilter) bool {
			return q.Field == "epic" || q.Field == "component" && names[q.Value] == ""
		})
		for i, q := range b.Config.QuickFilters {
			if q.Field == "component" {
				b.Config.QuickFilters[i].Value = names[q.Value]
			}
		}
		return b, err
	}); err != nil {
		return c, err
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return c, err
	}
	kinds := map[string]string{}
	for _, f := range fields {
		kinds[f.ID] = f.Type
		if !f.Archived && f.OwnerID == "" && slices.Contains(f.ProjectIDs, p.ID) {
			c.FieldIDs = append(c.FieldIDs, f.ID)
		}
	}
	requests, err := m.requestTypes(ctx, p.ID, true)
	if err != nil {
		return c, err
	}
	for _, q := range requests {
		// The assets a form offers were chosen for this project's customers,
		// and a plugin is allowed for each project.
		q.PluginForm = ""
		gone := map[string]bool{}
		q.Fields = slices.DeleteFunc(q.Fields, func(f RequestField) bool {
			gone[f.FieldID] = kinds[f.FieldID] == "asset" || kinds[f.FieldID] == "" || f.ShowWhen != nil && gone[f.ShowWhen.FieldID]
			return gone[f.FieldID]
		})
		c.Requests = append(c.Requests, q)
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		return c, err
	}
	if c.Owned, err = m.captureOwned(ctx, p.ID, statuses, fields); err != nil {
		return c, err
	}
	def, err := definition(ctx, m.DB, c.Workflows.Default)
	if err != nil {
		return c, err
	}
	for _, id := range normalized(def).Statuses {
		if i := slices.IndexFunc(statuses, func(s Status) bool { return s.ID == id }); i >= 0 {
			c.Statuses = append(c.Statuses, TemplateStatus{statuses[i].Name, statuses[i].Category})
		}
	}
	return c, nil
}

func (m *Module) saveProjectTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, ok := m.templateMaker(w, r)
	if !ok {
		return
	}
	var in ProjectTemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err == nil {
		in.Description, err = clean(in.Description, 500, "Description")
	}
	if err == nil && in.Name == "" {
		err = refuse(400, "Name the template")
	}
	if err != nil {
		fail(w, err, "Template")
		return
	}
	p, can, err := m.project(ctx, v, in.Project)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators save it as a template")
		return
	}
	content, err := m.captureTemplate(ctx, p)
	if err != nil {
		fail(w, err, "Template")
		return
	}
	raw, err := json.Marshal(content)
	if err != nil {
		fail(w, err, "Template")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if err := lockTemplates(ctx, tx); err != nil {
			return err
		}
		var n int
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(bool_or(lower(name)=lower($2)),false) FROM work_project_templates WHERE tenant_id=$1`, t, in.Name).Scan(&n, &taken); err != nil {
			return err
		}
		if taken {
			return refuse(409, "A template of this name exists; choose another name or remove that one")
		}
		if n >= maxSavedTemplates {
			return refuse(409, "At most "+strconv.Itoa(maxSavedTemplates)+" saved templates; remove one first")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_project_templates(tenant_id,id,name,description,content,created_by,created_by_name) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, id, in.Name, in.Description, raw, v.UserID, v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project_template.create", id, "success", nil, map[string]any{"name": in.Name, "project": p.Key})
	})
	if err != nil {
		fail(w, err, "Template")
		return
	}
	list, err := m.projectTemplates(ctx, v)
	if err != nil {
		fail(w, err, "Template")
		return
	}
	i := slices.IndexFunc(list, func(x ProjectTemplate) bool { return x.ID == id })
	if i < 0 {
		fail(w, errNotFound, "Template")
		return
	}
	platform.JSON(w, 201, list[i])
}

func (m *Module) removeProjectTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, ok := m.templateMaker(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	list, err := m.savedTemplates(ctx, id)
	if err != nil || id == "" || len(list) != 1 {
		fail(w, cmp.Or(err, errNotFound), "Template")
		return
	}
	if !v.Admin && list[0].by != v.UserID {
		platform.Error(w, 403, "Only its author or an administrator removes a template")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM work_project_templates WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project_template.remove", id, "success", map[string]any{"name": list[0].name}, nil)
	})
	if err != nil {
		fail(w, err, "Template")
		return
	}
	w.WriteHeader(204)
}

// applySavedTx gives a new project, whose issue types are set, the rest of
// a saved template.
func applySavedTx(ctx context.Context, tx pgx.Tx, c savedTemplate, projectID, key, by string) error {
	t := tenantOf(ctx)
	c, err := copyOwnedTx(ctx, tx, c, projectID, by)
	if err != nil {
		return err
	}
	// Both are written from what the project's own settings had accepted.
	if len(c.Notifications) == 0 {
		c.Notifications = json.RawMessage(`{}`)
	}
	texts, _ := json.Marshal(c.NoticeTexts)
	if _, err := tx.Exec(ctx, `UPDATE work_projects SET notify_rules=$3,notice_texts=$4,desk=CASE WHEN $5 THEN jsonb_build_object('enabled',true) ELSE desk END,free_moves=$6,view=$7 WHERE tenant_id=$1 AND id::text=$2`, t, projectID, c.Notifications, texts, c.Desk, c.Workflows.Free != nil && *c.Workflows.Free, c.View); err != nil {
		return err
	}
	for _, a := range append([]WorkflowAssignment{{WorkflowID: c.Workflows.Default}}, c.Workflows.Types...) {
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,type_id,workflow_id)
 SELECT p.tenant_id,$3::uuid,p.id,NULLIF($4,'')::uuid,w.id FROM work_projects p JOIN work_workflows w ON w.tenant_id=p.tenant_id AND w.id::text=$5 AND w.published>0 AND NOT w.archived AND (w.project_id IS NULL OR w.project_id=p.id)
 WHERE p.tenant_id=$1 AND p.id::text=$2 AND ($4='' OR NULLIF($4,'')::uuid=ANY(p.issue_type_ids))`, t, projectID, platform.ID(), a.TypeID, a.WorkflowID); err != nil {
			return err
		}
	}
	for _, s := range c.Screens {
		if _, err := tx.Exec(ctx, `INSERT INTO work_screens(tenant_id,id,project_id,type_id,kind,fields,updated_by)
 SELECT $1,$2,$3::uuid,y.id,$5,$6,$7 FROM (SELECT NULLIF($4,'')::uuid AS id) y WHERE y.id IS NULL OR EXISTS(SELECT 1 FROM work_issue_types x WHERE x.tenant_id=$1 AND x.id=y.id)`,
			t, platform.ID(), projectID, s.TypeID, s.Kind, s.Fields, by); err != nil {
			return err
		}
	}
	if len(c.FieldIDs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE work_field_defs SET project_ids=project_ids||$3::uuid,version=version+1,updated_at=now()
 WHERE tenant_id=$1 AND id::text=ANY($2) AND NOT archived AND cardinality(project_ids) BETWEEN 1 AND 199`, t, c.FieldIDs, projectID); err != nil {
			return err
		}
	}
	comps := map[string]string{}
	for _, x := range c.Components {
		comps[x.Name] = platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO work_components(tenant_id,id,project_id,name,description) VALUES($1,$2,$3,$4,$5)`, t, comps[x.Name], projectID, x.Name, x.Description); err != nil {
			return err
		}
	}
	for _, q := range c.Requests {
		fields, _ := json.Marshal(q.Fields)
		if _, err := tx.Exec(ctx, `INSERT INTO work_request_types(tenant_id,id,project_id,name,description,grp,icon,type_id,fields,position,hidden)
 SELECT $1,$2,p.id,$4,$5,$6,$7,y.id,$9,$10,$11 FROM work_projects p JOIN work_issue_types y ON y.tenant_id=p.tenant_id AND y.id=ANY(p.issue_type_ids) AND y.id::text=$8
 WHERE p.tenant_id=$1 AND p.id::text=$3`, t, platform.ID(), projectID, q.Name, q.Description, q.Group, q.Icon, q.TypeID, fields, q.Position, q.Hidden); err != nil {
			return err
		}
	}
	// Queries on a board may name the project they were written for.
	old := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(c.Key) + `\b`)
	renamed := func(wql string) string { return old.ReplaceAllString(wql, key) }
	for _, b := range c.Boards {
		cfg := b.Config
		cfg.Filter = renamed(cfg.Filter)
		for i := range cfg.Lanes {
			cfg.Lanes[i].WQL = renamed(cfg.Lanes[i].WQL)
		}
		for i := range cfg.Colours {
			cfg.Colours[i].WQL = renamed(cfg.Colours[i].WQL)
		}
		for i, q := range cfg.QuickFilters {
			if q.Field == "component" {
				cfg.QuickFilters[i].Value = comps[q.Value]
			}
		}
		raw, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_boards(tenant_id,id,project_id,name,kind,config,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, platform.ID(), projectID, b.Name, b.Kind, raw, by); err != nil {
			return err
		}
	}
	return nil
}
