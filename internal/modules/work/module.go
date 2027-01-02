// Package work is the Work workspace (docs/WORK.md): projects of issues
// that people track together, with issue types in a hierarchy, custom
// fields, screens, comments, work logs, attachments, links and the
// infrastructure an issue is about.
//
// WK1 is the issue core: projects (key, lead, template, category, icon,
// components, versions, archive), issue types with hierarchy levels,
// statuses, issues with every system field and a history of each change,
// the custom field engine (types, contexts per project and issue type,
// defaults, required rules, validation, field-level access), screens,
// comments (internal or public) with @mentions and reactions, work logs,
// attachments, links, watchers, votes, references to infrastructure and
// development items, and rights per project (browse, create, edit,
// assign, transition, comment, delete, manage watchers, administer) with
// Applies To rules.
//
// Every table is tenant-owned: rows carry tenant_id, every query names the
// caller's tenant (tenant.Of), and the tables are in the tenancy registry.
// The module is closed inside tenants until the service desk opens it.
//
// Text from people is data: Markdown that the web app renders as React
// elements, never as HTML. Core never fetches anything an issue names.
package work

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Tables lists the module's tables, all tenant-owned.
var Tables = []string{"work_settings", "work_projects", "work_project_rules", "work_issue_types", "work_statuses", "work_link_types",
	"work_components", "work_versions", "work_issues", "work_field_defs", "work_field_values", "work_screens", "work_comments",
	"work_reactions", "work_worklogs", "work_attachments", "work_attachment_chunks", "work_links", "work_watchers", "work_votes", "work_history", "work_refs", "work_recent",
	"work_workflows", "work_workflow_versions", "work_workflow_assignments", "work_pending_transitions", "work_actions",
	"work_boards", "work_sprints", "work_sprint_events", "work_status_log", "work_rate",
	"work_filters", "work_filter_subscriptions", "work_dashboards", "work_notify_mutes", "work_alert_links", "work_hooks", "work_email_threads", "work_hook_seen",
	"work_request_types", "work_orgs", "work_org_members", "work_desk_access", "work_queues", "work_sla_calendars", "work_slas", "work_sla_timers",
	"work_canned", "work_csat", "work_kb_feedback",
	"work_teams", "work_team_members", "work_absences", "work_plans", "work_plan_scenarios", "work_plan_changes", "work_plan_risks", "work_goals", "work_goal_issues", "work_import_jobs", "work_import_refs",
	"work_project_marks", "work_security_levels", "work_issue_keys", "work_marks", "work_preferences", "work_dev_rules", "work_deployments", "work_participants", "work_issue_templates", "work_releases", "work_release_versions", "work_request_approvals", "work_schemes", "work_scheme_uses", "work_project_templates", "work_forms", "work_roles", "work_role_members", "work_not_duplicates", "work_cleanups"}

// schemaV1 creates the tables without tenant_id: tenancy.Own adds it with
// its policies, and the indexes that name it come after (indexesV1).
// Rules are Go's: no functions, triggers, identity or generated columns
// (database snapshots refuse them).
const schemaV1 = `
CREATE TABLE work_settings(
 id uuid PRIMARY KEY,
 create_role text NOT NULL DEFAULT 'operator' CHECK(create_role IN ('viewer','operator','admin')),
 max_attachment_mb integer NOT NULL DEFAULT 10 CHECK(max_attachment_mb BETWEEN 1 AND 100),
 attachment_types text[] NOT NULL DEFAULT '{png,jpg,jpeg,gif,webp,pdf,txt,log,md,csv,json,yaml,yml,zip}',
 max_level integer NOT NULL DEFAULT 2 CHECK(max_level BETWEEN 1 AND 5),
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_projects(
 id uuid PRIMARY KEY,
 key text NOT NULL CHECK(key ~ '^[A-Z][A-Z0-9]{1,9}$'),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=2000),
 template text NOT NULL CHECK(template IN ('software','kanban','tasks','incident')),
 category text NOT NULL DEFAULT '' CHECK(length(category)<=60),
 icon text NOT NULL DEFAULT 'folder-kanban' CHECK(icon ~ '^[a-z-]{1,30}$'),
 lead_id text NOT NULL DEFAULT '',
 lead_name text NOT NULL DEFAULT '',
 issue_type_ids uuid[] NOT NULL DEFAULT '{}',
 next_number bigint NOT NULL DEFAULT 1,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 archived_at timestamptz,
 archived_by text NOT NULL DEFAULT '');
CREATE TABLE work_project_rules(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 principal_kind text NOT NULL CHECK(principal_kind IN ('everyone','group','user')),
 principal_id text NOT NULL DEFAULT '',
 principal_name text NOT NULL DEFAULT '',
 permissions text[] NOT NULL DEFAULT '{}',
 deny boolean NOT NULL DEFAULT false,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK((principal_kind='everyone')=(principal_id='')));
CREATE TABLE work_issue_types(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 60),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 icon text NOT NULL DEFAULT 'square-check' CHECK(icon ~ '^[a-z-]{1,30}$'),
 level integer NOT NULL DEFAULT 0 CHECK(level BETWEEN -1 AND 5),
 position integer NOT NULL DEFAULT 0,
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_statuses(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 60),
 category text NOT NULL CHECK(category IN ('todo','in_progress','done')),
 position integer NOT NULL DEFAULT 0,
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_link_types(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 60),
 outward text NOT NULL CHECK(length(outward) BETWEEN 1 AND 60),
 inward text NOT NULL CHECK(length(inward) BETWEEN 1 AND 60),
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_components(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 lead_id text NOT NULL DEFAULT '',
 lead_name text NOT NULL DEFAULT '',
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_versions(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 start_date date,
 release_date date,
 released boolean NOT NULL DEFAULT false,
 archived boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_issues(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 number bigint NOT NULL,
 key text NOT NULL,
 type_id uuid NOT NULL REFERENCES work_issue_types(id) ON DELETE RESTRICT,
 summary text NOT NULL CHECK(length(summary) BETWEEN 1 AND 255),
 description text NOT NULL DEFAULT '',
 status_id uuid NOT NULL REFERENCES work_statuses(id) ON DELETE RESTRICT,
 resolution text NOT NULL DEFAULT '' CHECK(resolution IN ('','done','wont_do','duplicate','cannot_reproduce')),
 priority text NOT NULL DEFAULT 'medium' CHECK(priority IN ('highest','high','medium','low','lowest')),
 reporter_id text NOT NULL DEFAULT '',
 reporter_name text NOT NULL DEFAULT '',
 assignee_id text NOT NULL DEFAULT '',
 assignee_name text NOT NULL DEFAULT '',
 labels text[] NOT NULL DEFAULT '{}' CHECK(cardinality(labels)<=20),
 component_ids uuid[] NOT NULL DEFAULT '{}',
 fix_version_ids uuid[] NOT NULL DEFAULT '{}',
 affected_version_ids uuid[] NOT NULL DEFAULT '{}',
 due_date date,
 original_estimate integer CHECK(original_estimate IS NULL OR original_estimate BETWEEN 0 AND 10000000),
 remaining_estimate integer CHECK(remaining_estimate IS NULL OR remaining_estimate BETWEEN 0 AND 10000000),
 time_spent integer NOT NULL DEFAULT 0,
 parent_id uuid REFERENCES work_issues(id) ON DELETE RESTRICT CHECK(parent_id IS NULL OR parent_id<>id),
 votes integer NOT NULL DEFAULT 0,
 revision integer NOT NULL DEFAULT 1,
 search tsvector,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 resolved_at timestamptz,
 deleted_at timestamptz,
 deleted_by text NOT NULL DEFAULT '');
CREATE TABLE work_field_defs(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 type text NOT NULL CHECK(type IN ('text','longtext','number','date','datetime','select','multiselect','cascading','user','group','label','checkbox','url','version','asset','alert','runbook','money','duration')),
 options jsonb NOT NULL DEFAULT '[]',
 project_ids uuid[] NOT NULL DEFAULT '{}',
 type_ids uuid[] NOT NULL DEFAULT '{}',
 default_value jsonb,
 required boolean NOT NULL DEFAULT false,
 validation jsonb NOT NULL DEFAULT '{}',
 view_access text NOT NULL DEFAULT 'browse' CHECK(view_access IN ('browse','administer')),
 edit_access text NOT NULL DEFAULT 'edit' CHECK(edit_access IN ('edit','administer')),
 position integer NOT NULL DEFAULT 0,
 archived boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_field_values(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 field_id uuid NOT NULL REFERENCES work_field_defs(id) ON DELETE RESTRICT,
 value jsonb NOT NULL,
 text_value text,
 num_value numeric,
 date_value timestamptz,
 PRIMARY KEY(issue_id,field_id));
CREATE TABLE work_screens(
 id uuid PRIMARY KEY,
 project_id uuid REFERENCES work_projects(id) ON DELETE RESTRICT,
 type_id uuid REFERENCES work_issue_types(id) ON DELETE RESTRICT,
 kind text NOT NULL CHECK(kind IN ('create','edit','view','transition')),
 fields text[] NOT NULL DEFAULT '{}' CHECK(cardinality(fields)<=100),
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_comments(
 id uuid PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 body text NOT NULL CHECK(length(body) BETWEEN 1 AND 65536),
 visibility text NOT NULL DEFAULT 'internal' CHECK(visibility IN ('internal','public')),
 author_id text NOT NULL DEFAULT '',
 author_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 edited_at timestamptz,
 deleted_at timestamptz,
 deleted_by text NOT NULL DEFAULT '');
CREATE TABLE work_reactions(
 comment_id uuid NOT NULL REFERENCES work_comments(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 emoji text NOT NULL CHECK(emoji IN ('thumbs-up','thumbs-down','heart','party','eyes','check')),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(comment_id,user_id,emoji));
CREATE TABLE work_worklogs(
 id uuid PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 user_name text NOT NULL DEFAULT '',
 minutes integer NOT NULL CHECK(minutes BETWEEN 1 AND 100000),
 started_at timestamptz NOT NULL,
 note text NOT NULL DEFAULT '' CHECK(length(note)<=2000),
 created_at timestamptz NOT NULL DEFAULT now(),
 deleted_at timestamptz);
CREATE TABLE work_attachments(
 id uuid PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 200),
 content_type text NOT NULL,
 size integer NOT NULL,
 sha256 text NOT NULL,
 created_by text NOT NULL DEFAULT '',
 created_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 deleted_at timestamptz,
 deleted_by text NOT NULL DEFAULT '');
CREATE TABLE work_attachment_chunks(
 attachment_id uuid NOT NULL,
 n integer NOT NULL CHECK(n>=0),
 data bytea NOT NULL,
 PRIMARY KEY(attachment_id,n));
CREATE TABLE work_links(
 id uuid PRIMARY KEY,
 type_id uuid NOT NULL REFERENCES work_link_types(id) ON DELETE RESTRICT,
 source_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 target_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK(source_id<>target_id));
CREATE TABLE work_watchers(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(issue_id,user_id));
CREATE TABLE work_votes(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(issue_id,user_id));
CREATE TABLE work_history(
 id bigserial PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 field text NOT NULL,
 from_value text NOT NULL DEFAULT '',
 to_value text NOT NULL DEFAULT '',
 actor_id text NOT NULL DEFAULT '',
 actor_name text NOT NULL DEFAULT '',
 at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_refs(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 kind text NOT NULL CHECK(kind IN ('asset','alert','runbook','branch','commit','merge_request','pipeline','deployment')),
 ref text NOT NULL CHECK(length(ref) BETWEEN 1 AND 300),
 title text NOT NULL DEFAULT '' CHECK(length(title)<=300),
 url text NOT NULL DEFAULT '' CHECK(length(url)<=2000),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(issue_id,kind,ref));
CREATE TABLE work_recent(
 user_id text NOT NULL,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 viewed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,issue_id));`

// indexesV1 are the uniqueness rules and the hot paths, per tenant.
const indexesV1 = `
CREATE UNIQUE INDEX work_settings_tenant ON work_settings(tenant_id);
CREATE UNIQUE INDEX work_projects_key ON work_projects(tenant_id,key);
CREATE UNIQUE INDEX work_rules_principal ON work_project_rules(tenant_id,project_id,principal_kind,principal_id);
CREATE UNIQUE INDEX work_issue_types_name ON work_issue_types(tenant_id,lower(name));
CREATE UNIQUE INDEX work_statuses_name ON work_statuses(tenant_id,lower(name));
CREATE UNIQUE INDEX work_link_types_name ON work_link_types(tenant_id,lower(name));
CREATE UNIQUE INDEX work_components_name ON work_components(tenant_id,project_id,lower(name));
CREATE UNIQUE INDEX work_versions_name ON work_versions(tenant_id,project_id,lower(name));
CREATE UNIQUE INDEX work_issues_number ON work_issues(tenant_id,project_id,number);
CREATE UNIQUE INDEX work_issues_key ON work_issues(tenant_id,key);
CREATE INDEX work_issues_project ON work_issues(tenant_id,project_id,updated_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX work_issues_assignee ON work_issues(tenant_id,assignee_id,updated_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX work_issues_parent ON work_issues(tenant_id,parent_id) WHERE parent_id IS NOT NULL;
CREATE INDEX work_issues_search ON work_issues USING gin(search);
CREATE INDEX work_issues_labels ON work_issues USING gin(labels);
CREATE INDEX work_field_values_text ON work_field_values(tenant_id,field_id,text_value);
CREATE INDEX work_field_values_num ON work_field_values(tenant_id,field_id,num_value);
CREATE INDEX work_field_values_date ON work_field_values(tenant_id,field_id,date_value);
CREATE UNIQUE INDEX work_screens_scope ON work_screens(tenant_id,COALESCE(project_id,'00000000-0000-0000-0000-000000000000'::uuid),COALESCE(type_id,'00000000-0000-0000-0000-000000000000'::uuid),kind);
CREATE INDEX work_comments_issue ON work_comments(tenant_id,issue_id,created_at);
CREATE INDEX work_worklogs_issue ON work_worklogs(tenant_id,issue_id,started_at);
CREATE INDEX work_attachments_issue ON work_attachments(tenant_id,issue_id);
CREATE INDEX work_links_source ON work_links(tenant_id,source_id);
CREATE INDEX work_links_target ON work_links(tenant_id,target_id);
CREATE UNIQUE INDEX work_links_unique ON work_links(tenant_id,type_id,source_id,target_id);
CREATE INDEX work_watchers_user ON work_watchers(tenant_id,user_id);
CREATE INDEX work_history_issue ON work_history(tenant_id,issue_id,at);
CREATE INDEX work_refs_ref ON work_refs(tenant_id,kind,ref);
CREATE INDEX work_recent_user ON work_recent(tenant_id,user_id,viewed_at DESC);
INSERT INTO module_migrations VALUES('work',1);`

// schemaV2 adds workflows (WK2): a workflow is a draft and numbered
// published versions; projects assign one per issue type; each issue
// follows its workflow's published version (work_issues.workflow_id), and
// a transition waiting for an approval is a pending transition.
const schemaV2 = `
CREATE TABLE work_workflows(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=1000),
 builtin text NOT NULL DEFAULT '',
 published integer NOT NULL DEFAULT 0,
 definition jsonb NOT NULL DEFAULT '{}',
 draft jsonb,
 draft_by text NOT NULL DEFAULT '',
 draft_at timestamptz,
 version integer NOT NULL DEFAULT 1,
 archived boolean NOT NULL DEFAULT false,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_workflow_versions(
 id uuid PRIMARY KEY,
 workflow_id uuid NOT NULL REFERENCES work_workflows(id) ON DELETE RESTRICT,
 number integer NOT NULL,
 definition jsonb NOT NULL,
 note text NOT NULL DEFAULT '' CHECK(length(note)<=500),
 moved integer NOT NULL DEFAULT 0,
 published_by text NOT NULL DEFAULT '',
 published_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_workflow_assignments(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 type_id uuid REFERENCES work_issue_types(id) ON DELETE RESTRICT,
 workflow_id uuid NOT NULL REFERENCES work_workflows(id) ON DELETE RESTRICT);
CREATE TABLE work_pending_transitions(
 id uuid PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 workflow_id uuid NOT NULL REFERENCES work_workflows(id) ON DELETE RESTRICT,
 transition text NOT NULL,
 transition_name text NOT NULL DEFAULT '',
 from_status uuid NOT NULL,
 to_status uuid NOT NULL,
 input jsonb NOT NULL DEFAULT '{}',
 approver_groups text[] NOT NULL DEFAULT '{}',
 approval_id text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','applied','rejected','expired','failed','cancelled')),
 message text NOT NULL DEFAULT '',
 requested_by text NOT NULL DEFAULT '',
 requested_name text NOT NULL DEFAULT '',
 decided_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 decided_at timestamptz);
ALTER TABLE work_issues ADD COLUMN workflow_id uuid REFERENCES work_workflows(id) ON DELETE RESTRICT;`

const indexesV2 = `
CREATE UNIQUE INDEX work_workflows_name ON work_workflows(tenant_id,lower(name));
CREATE UNIQUE INDEX work_workflow_versions_number ON work_workflow_versions(tenant_id,workflow_id,number);
CREATE UNIQUE INDEX work_workflow_assignments_scope ON work_workflow_assignments(tenant_id,project_id,COALESCE(type_id,'00000000-0000-0000-0000-000000000000'::uuid));
CREATE INDEX work_workflow_assignments_workflow ON work_workflow_assignments(tenant_id,workflow_id);
CREATE INDEX work_issues_workflow ON work_issues(tenant_id,workflow_id,status_id);
CREATE INDEX work_pending_issue ON work_pending_transitions(tenant_id,issue_id,state);
CREATE INDEX work_pending_approval ON work_pending_transitions(approval_id);
INSERT INTO module_migrations VALUES('work',2);`

// schemaV4 adds boards, the backlog and sprints (WK3): issues get a rank
// (fractional, compared byte by byte), estimates in story points and
// T-shirt sizes, and a sprint. work_sprint_events records what happens to
// a sprint's scope and work after it starts, for burndown and the sprint
// report; work_status_log records every status an issue enters, for flow
// reports.
const schemaV4 = `
CREATE TABLE work_boards(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 kind text NOT NULL CHECK(kind IN ('kanban','scrum')),
 config jsonb NOT NULL DEFAULT '{}',
 archived boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_sprints(
 id uuid PRIMARY KEY,
 board_id uuid NOT NULL REFERENCES work_boards(id) ON DELETE RESTRICT,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 goal text NOT NULL DEFAULT '' CHECK(length(goal)<=1000),
 state text NOT NULL DEFAULT 'future' CHECK(state IN ('future','active','closed')),
 starts_on date,
 ends_on date,
 capacity numeric(10,2) CHECK(capacity IS NULL OR capacity BETWEEN 0 AND 100000),
 position integer NOT NULL DEFAULT 0,
 started_at timestamptz,
 completed_at timestamptz,
 report jsonb,
 retro jsonb NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_sprint_events(
 id bigserial PRIMARY KEY,
 sprint_id uuid NOT NULL REFERENCES work_sprints(id) ON DELETE RESTRICT,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 kind text NOT NULL CHECK(kind IN ('commit','added','removed','done','reopened','estimate')),
 points numeric(10,2) NOT NULL DEFAULT 0,
 minutes integer NOT NULL DEFAULT 0,
 tshirt numeric(10,2) NOT NULL DEFAULT 0,
 at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_status_log(
 id bigserial PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 from_status uuid,
 to_status uuid NOT NULL,
 at timestamptz NOT NULL DEFAULT now());
ALTER TABLE work_issues ADD COLUMN rank text NOT NULL DEFAULT '' CHECK(length(rank)<=128),
 ADD COLUMN story_points numeric(7,2) CHECK(story_points IS NULL OR story_points BETWEEN 0 AND 10000),
 ADD COLUMN size text NOT NULL DEFAULT '' CHECK(size IN ('','xs','s','m','l','xl','xxl')),
 ADD COLUMN sprint_id uuid REFERENCES work_sprints(id) ON DELETE RESTRICT;
UPDATE work_issues SET rank='h'||lpad(number::text,12,'0');`

const indexesV4 = `
CREATE UNIQUE INDEX work_boards_name ON work_boards(tenant_id,project_id,lower(name));
CREATE INDEX work_sprints_board ON work_sprints(tenant_id,board_id,state,position);
CREATE INDEX work_sprint_events_sprint ON work_sprint_events(tenant_id,sprint_id,at);
CREATE INDEX work_status_log_project ON work_status_log(tenant_id,project_id,at);
CREATE INDEX work_status_log_issue ON work_status_log(tenant_id,issue_id,at);
CREATE INDEX work_issues_rank ON work_issues(tenant_id,project_id,rank COLLATE "C") WHERE deleted_at IS NULL;
CREATE INDEX work_issues_sprint ON work_issues(tenant_id,sprint_id) WHERE sprint_id IS NOT NULL;
INSERT INTO module_migrations VALUES('work',4);`

// schemaV5 keeps per-person rate limits (WK3 review): a count per person,
// kind and minute.
const schemaV5 = `
CREATE TABLE work_rate(
 id bigserial PRIMARY KEY,
 user_id text NOT NULL,
 kind text NOT NULL,
 window_start timestamptz NOT NULL,
 count integer NOT NULL DEFAULT 0);`

const indexesV5 = `
CREATE UNIQUE INDEX work_rate_one ON work_rate(tenant_id,user_id,kind);
INSERT INTO module_migrations VALUES('work',5);`

// schemaV6 adds saved filters with their subscriptions, and dashboards
// (WK4). Sharing is a list of principals; results are always computed for
// the person looking.
const schemaV6 = `
CREATE TABLE work_filters(
 id uuid PRIMARY KEY,
 owner_id text NOT NULL,
 owner_name text NOT NULL DEFAULT '',
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 wql text NOT NULL CHECK(length(wql)<=2000),
 shares jsonb NOT NULL DEFAULT '[]',
 columns text[] NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_filter_subscriptions(
 id bigserial PRIMARY KEY,
 filter_id uuid NOT NULL REFERENCES work_filters(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 every text NOT NULL CHECK(every IN ('hour','day','week')),
 only_changes boolean NOT NULL DEFAULT false,
 last_count integer NOT NULL DEFAULT -1,
 next_at timestamptz NOT NULL,
 last_sent_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_dashboards(
 id uuid PRIMARY KEY,
 owner_id text NOT NULL,
 owner_name text NOT NULL DEFAULT '',
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 shares jsonb NOT NULL DEFAULT '[]',
 gadgets jsonb NOT NULL DEFAULT '[]',
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());`

const indexesV6 = `
CREATE UNIQUE INDEX work_filters_name ON work_filters(tenant_id,owner_id,lower(name));
CREATE UNIQUE INDEX work_filter_subscriptions_one ON work_filter_subscriptions(tenant_id,filter_id,user_id);
CREATE INDEX work_filter_subscriptions_due ON work_filter_subscriptions(next_at);
CREATE UNIQUE INDEX work_dashboards_name ON work_dashboards(tenant_id,owner_id,lower(name));
CREATE INDEX work_history_at ON work_history(tenant_id,at DESC);
INSERT INTO module_migrations VALUES('work',6);`

// schemaV7 adds each project's notification rules and the projects people
// muted (WK5).
const schemaV7 = `
ALTER TABLE work_projects ADD COLUMN notify_rules jsonb NOT NULL DEFAULT '{}';
ALTER TABLE work_issues ADD COLUMN due_breached_at timestamptz;
ALTER TABLE work_projects ADD COLUMN alert_intake jsonb NOT NULL DEFAULT '{}';
CREATE TABLE work_alert_links(
 id bigserial PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 fingerprint text NOT NULL,
 source text NOT NULL,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 resolved_at timestamptz);
CREATE TABLE work_hooks(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 kind text NOT NULL CHECK(kind IN ('gitlab','generic','outbound')),
 url text NOT NULL DEFAULT '' CHECK(length(url)<=2000),
 events text[] NOT NULL DEFAULT '{}',
 actor_id text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true,
 secret text NOT NULL,
 last_delivery_at timestamptz,
 last_status text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE work_projects ADD COLUMN email_in jsonb NOT NULL DEFAULT '{}';
CREATE TABLE work_email_threads(
 id bigserial PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 message_id text NOT NULL,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_notify_mutes(
 id bigserial PRIMARY KEY,
 user_id text NOT NULL,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 created_at timestamptz NOT NULL DEFAULT now());`

const indexesV7 = `
CREATE UNIQUE INDEX work_notify_mutes_one ON work_notify_mutes(tenant_id,user_id,project_id);
CREATE UNIQUE INDEX work_alert_links_open ON work_alert_links(tenant_id,project_id,fingerprint) WHERE resolved_at IS NULL;
CREATE INDEX work_hooks_project ON work_hooks(tenant_id,project_id);
CREATE UNIQUE INDEX work_email_threads_message ON work_email_threads(tenant_id,project_id,message_id);
INSERT INTO module_migrations VALUES('work',7);`

// schemaV9 adds the service desk (WK6): a project's desk settings,
// request types, customers' organisations and who may use the desk,
// queues, SLA calendars, goals and timers, canned responses, satisfaction
// ratings and knowledge base feedback. Customers are accounts of kind
// customer; an issue raised through the portal names its request type.
const schemaV9 = `
ALTER TABLE work_projects ADD COLUMN desk jsonb NOT NULL DEFAULT '{}';
ALTER TABLE work_projects DROP CONSTRAINT IF EXISTS work_projects_template_check;
ALTER TABLE work_projects ADD CONSTRAINT work_projects_template_check CHECK(template IN ('software','kanban','tasks','incident','servicedesk'));
ALTER TABLE work_issues ADD COLUMN request_type_id uuid;
ALTER TABLE work_issues ADD COLUMN org_id uuid;
ALTER TABLE work_issues ADD COLUMN first_response_at timestamptz;
ALTER TABLE work_attachments ADD COLUMN portal boolean NOT NULL DEFAULT false;
CREATE TABLE work_request_types(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 grp text NOT NULL DEFAULT '' CHECK(length(grp)<=60),
 icon text NOT NULL DEFAULT 'help' CHECK(icon ~ '^[a-z-]{1,30}$'),
 type_id uuid NOT NULL,
 fields jsonb NOT NULL DEFAULT '[]',
 position integer NOT NULL DEFAULT 0,
 hidden boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_orgs(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_org_members(
 id bigserial PRIMARY KEY,
 org_id uuid NOT NULL REFERENCES work_orgs(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_desk_access(
 id bigserial PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 kind text NOT NULL CHECK(kind IN ('user','org')),
 principal_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_queues(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 wql text NOT NULL DEFAULT '' CHECK(length(wql)<=4000),
 columns text[] NOT NULL DEFAULT '{}',
 position integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_sla_calendars(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 time_zone text NOT NULL DEFAULT 'UTC',
 hours jsonb NOT NULL DEFAULT '[]',
 holidays date[] NOT NULL DEFAULT '{}',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_slas(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 metric text NOT NULL CHECK(metric IN ('first_response','resolution')),
 match jsonb NOT NULL DEFAULT '{}',
 target_minutes integer NOT NULL CHECK(target_minutes BETWEEN 1 AND 525600),
 warn_percent integer NOT NULL DEFAULT 75 CHECK(warn_percent BETWEEN 0 AND 99),
 calendar_id uuid,
 pause_status_ids uuid[] NOT NULL DEFAULT '{}',
 position integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_sla_timers(
 id bigserial PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 sla_id uuid NOT NULL REFERENCES work_slas(id) ON DELETE RESTRICT,
 started_at timestamptz NOT NULL DEFAULT now(),
 running_since timestamptz,
 elapsed_seconds bigint NOT NULL DEFAULT 0,
 stopped_at timestamptz,
 warned_at timestamptz,
 breached_at timestamptz);
CREATE TABLE work_canned(
 id uuid PRIMARY KEY,
 project_id uuid REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 body text NOT NULL CHECK(length(body) BETWEEN 1 AND 16384),
 owner_id text NOT NULL,
 shared boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_csat(
 id bigserial PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 rating smallint NOT NULL CHECK(rating BETWEEN 1 AND 5),
 comment text NOT NULL DEFAULT '' CHECK(length(comment)<=2000),
 user_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE work_kb_feedback(
 id bigserial PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 page_id uuid NOT NULL,
 user_id text NOT NULL,
 helpful boolean NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now());`

const indexesV9 = `
CREATE INDEX work_request_types_project ON work_request_types(tenant_id,project_id,position);
CREATE UNIQUE INDEX work_org_members_one ON work_org_members(tenant_id,org_id,user_id);
CREATE INDEX work_org_members_user ON work_org_members(tenant_id,user_id);
CREATE UNIQUE INDEX work_desk_access_one ON work_desk_access(tenant_id,project_id,kind,principal_id);
CREATE INDEX work_queues_project ON work_queues(tenant_id,project_id,position);
CREATE INDEX work_slas_project ON work_slas(tenant_id,project_id,position);
CREATE UNIQUE INDEX work_sla_timers_one ON work_sla_timers(tenant_id,issue_id,sla_id);
CREATE INDEX work_sla_timers_open ON work_sla_timers(tenant_id,breached_at) WHERE stopped_at IS NULL;
CREATE INDEX work_canned_project ON work_canned(tenant_id,project_id);
CREATE UNIQUE INDEX work_csat_issue ON work_csat(tenant_id,issue_id);
CREATE UNIQUE INDEX work_kb_feedback_one ON work_kb_feedback(tenant_id,project_id,page_id,user_id);
CREATE INDEX work_issues_reporter ON work_issues(tenant_id,reporter_id) WHERE request_type_id IS NOT NULL;
CREATE INDEX work_issues_org ON work_issues(tenant_id,org_id) WHERE org_id IS NOT NULL;
INSERT INTO module_migrations VALUES('work',9);`

// schemaV10 hardens WK6 (review): each SLA timer keeps when it is next
// due, so the sweep reads only those; running timers from before are due
// at once and settle on their real moment.
const schemaV10 = `
ALTER TABLE work_sla_timers ADD COLUMN due_at timestamptz;
UPDATE work_sla_timers SET due_at=now() WHERE stopped_at IS NULL AND breached_at IS NULL AND running_since IS NOT NULL;`

const indexesV10 = `
CREATE INDEX work_sla_timers_due ON work_sla_timers(due_at) WHERE due_at IS NOT NULL AND stopped_at IS NULL AND breached_at IS NULL;
INSERT INTO module_migrations VALUES('work',10);`

// schemaV8 hardens WK5 (review): an alert link is claimed before its
// issue exists, so one Core opens it; email threads remember who wrote;
// queued actions retry with back-off; signed webhook deliveries are
// remembered for their replay window.
const schemaV8 = `
ALTER TABLE work_alert_links ALTER COLUMN issue_id DROP NOT NULL;
ALTER TABLE work_email_threads ADD COLUMN sender text NOT NULL DEFAULT '';
ALTER TABLE work_actions ADD COLUMN attempts integer NOT NULL DEFAULT 0;
ALTER TABLE work_actions ADD COLUMN next_at timestamptz;
ALTER TABLE work_actions ALTER COLUMN issue_id DROP NOT NULL;
CREATE TABLE work_hook_seen(
 id bigserial PRIMARY KEY,
 hook_id uuid NOT NULL,
 delivery text NOT NULL CHECK(length(delivery) BETWEEN 1 AND 200),
 seen_at timestamptz NOT NULL DEFAULT now());`

const indexesV8 = `
CREATE UNIQUE INDEX work_hook_seen_one ON work_hook_seen(tenant_id,hook_id,delivery);
CREATE INDEX work_hook_seen_at ON work_hook_seen(seen_at);
INSERT INTO module_migrations VALUES('work',8);`

// schemaV3 binds a waiting transition to what was asked for (workflow
// version, transition, statuses and issue revision), allows one open
// change per issue, and queues transition webhooks and Flows (WK2 review).
const schemaV3 = `
ALTER TABLE work_pending_transitions DROP CONSTRAINT IF EXISTS work_pending_transitions_state_check;
UPDATE work_pending_transitions SET state='cancelled',message='Closed by an update: ask again',decided_at=now() WHERE state='waiting';
ALTER TABLE work_pending_transitions ADD CONSTRAINT work_pending_transitions_state_check CHECK(state IN ('waiting','applying','applied','rejected','expired','failed','cancelled')),
 ADD COLUMN workflow_version integer NOT NULL DEFAULT 0,
 ADD COLUMN transition_hash text NOT NULL DEFAULT '',
 ADD COLUMN issue_revision bigint NOT NULL DEFAULT 0,
 ADD COLUMN chain text[] NOT NULL DEFAULT '{}',
 ADD COLUMN claimed_at timestamptz;
CREATE TABLE work_actions(
 id bigserial PRIMARY KEY,
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 actor_id text NOT NULL,
 actor_name text NOT NULL DEFAULT '',
 kind text NOT NULL,
 step jsonb NOT NULL,
 event jsonb NOT NULL,
 chain text[] NOT NULL DEFAULT '{}',
 state text NOT NULL DEFAULT 'queued',
 message text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 done_at timestamptz);`

const indexesV3 = `
CREATE UNIQUE INDEX work_pending_open ON work_pending_transitions(tenant_id,issue_id) WHERE state IN ('waiting','applying');
CREATE INDEX work_actions_queued ON work_actions(created_at) WHERE state='queued';
CREATE INDEX work_actions_done ON work_actions(tenant_id,done_at);
INSERT INTO module_migrations VALUES('work',3);`

// Module serves the Work workspace API.
type Module struct {
	DB *pgxpool.Pool
	// Now is the clock, for tests.
	Now func() time.Time
	// addresses limits what strangers ask of the public forms.
	addresses addressLimits
	// API is Core's API behind authorization and the audit trail: the
	// Infrastructure panel and asset, alert and runbook references read
	// through it as the reader. Nil turns those reads off.
	API http.Handler
	// Inbox puts a notice in a person's notification inbox after the
	// change that caused it has committed. Nil sends none.
	Inbox func(ctx context.Context, n Notice) error
	// Deliver, when set, sends a notice through the person's own
	// Notifications preferences (inbox, email, chat, push; quiet hours,
	// digests and mute) as event type work.issue.<kind>, in place of Inbox.
	Deliver func(ctx context.Context, n Notice, level string) error
	// Event, when set, hears issue and sprint events after they commit
	// (Flows' WeManageIt Event triggers): typ is work.issue.<event> or
	// work.sprint.<event>; kind and id name what the Flow owner must be
	// able to browse: work_issue and the issue, or work_project and the
	// sprint's project.
	Event func(ctx context.Context, typ, kind, id string, data map[string]any)
	// Buttons are the rules an issue offers as buttons, and Press starts
	// one: false when it did not start (Flows).
	Buttons func(ctx context.Context, data map[string]any) ([]IssueButton, error)
	Press   func(ctx context.Context, flowID, issueID string, data map[string]any) bool
	// Vault seals webhook secrets.
	Vault *platform.Vault
	// GitSources are Delivery Metrics' Git connections, whose deliveries
	// come to GitDelivery. Nil without that page.
	GitSources func(ctx context.Context) ([]GitSource, error)
	// Branches makes branches at the Git server (git). Nil offers none.
	Branches BranchServer
	// Customers makes customer accounts for the service desk (auth). Nil
	// refuses to create them.
	Customers CustomerAccounts
	// OrgsChanged hears that customers' organisations or their members
	// changed. Nil without the Business workspace.
	OrgsChanged func(ctx context.Context)
	// FeedOwner and ICal serve the Work calendar feed with the Change
	// Calendar's subscription tokens and iCalendar writer. Nil FeedOwner
	// serves no feed.
	FeedOwner FeedOwner
	ICal      ICal
	// FeedCan says whether a feed's owner may still read the Work
	// calendar (the route right); nil serves no feed.
	FeedCan func(ctx context.Context, userID string) bool
	// FeedTokens make calendar addresses; nil offers none.
	FeedTokens FeedTokens
	// Base is the configured public address of WeManageIt.
	Base func(ctx context.Context) string
	// IssuePanel runs a plugin's issue panel (plugin API 13) for the
	// person of r and writes its answer; nil offers none.
	IssuePanel func(w http.ResponseWriter, r *http.Request, plugin, conn string, args map[string]any)
	// PluginCall runs a plugin's Work extension handler (plugin API 16:
	// kind fieldType, cardBadges or requestForm) for the person of r, or
	// for Core when r is nil, and answers its result. PluginView draws a
	// gadget. PluginForm answers a request form's label and fields.
	PluginCall func(ctx context.Context, r *http.Request, plugin, kind, id string, args map[string]any) (json.RawMessage, error)
	PluginView func(w http.ResponseWriter, r *http.Request, plugin, kind, id string, args map[string]any)
	PluginForm func(ctx context.Context, plugin, id string) (string, json.RawMessage, error)
	// FindAssets answers the inventory assets that identifiers
	// ("scheme:value") name, leaving out those that name none or several.
	FindAssets func(ctx context.Context, identifiers []string) []string
	// Chat posts to an enabled chat Alerter, and ChatName names one ("" for
	// none), for the chat connector.
	Chat     func(ctx context.Context, alerterID string, post ChatPost) error
	ChatName func(ctx context.Context, alerterID string) string
	// AI runs one AI helper call for a person through the AI area's
	// permission engine and policy; nil offers no AI helpers.
	AI func(ctx context.Context, u platform.User, req AIRequest) (AIAnswer, error)
	// AIAllowed says the AI area's permission engine lets a person use a
	// capability on an item, without calling a model.
	AIAllowed func(ctx context.Context, u platform.User, capability, itemKind, itemID string) bool
	// Knowledge reads public Docs spaces for the portal's knowledge base
	// (docs). Nil has no knowledge base.
	Knowledge Knowledge
	// OnCall answers who is on call on a schedule now (alert intake).
	OnCall func(ctx context.Context, scheduleID string) ([]string, error)
	// OnCallExists says whether an on-call schedule exists (desk on-call).
	OnCallExists func(ctx context.Context, scheduleID string) bool
	// PolicyExists says whether an escalation policy exists, and PagePolicy
	// opens an incident that pages it. While an incident with the same key
	// is open nobody is paged again; keys of one group share a limit.
	PolicyExists func(ctx context.Context, policyID string) bool
	PagePolicy   func(ctx context.Context, policyID, group, key, title, summary string) error
	// CanReadAlert says whether a person may read an alert, scoped as the
	// alert list scopes it. Nil refuses every alert to intake.
	CanReadAlert func(ctx context.Context, userID string, a AlertRef) bool
	// intakeMu keeps one alert intake at a time on this Core; the claimed
	// link row keeps it to one across Cores.
	intakeMu sync.Mutex
	// intakeJobs is the bounded queue intake work waits in.
	intakeJobs chan func()
	intakeOnce sync.Once
	// intakeCapped remembers, per project, the minute a cap note was sent.
	intakeCapped sync.Map
	// OpenApproval and CloseApproval are Approvals: transitions with an
	// approval step wait in it. Nil refuses those transitions.
	OpenApproval  func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	CloseApproval func(ctx context.Context, kind, run string)
	// ApprovalByID reads an approval, to close a change whose approval
	// expired or was cancelled. Nil leaves those to Resolved.
	ApprovalByID func(ctx context.Context, id string) (approvals.Approval, error)
	// ActiveUser is a person as they are now (auth.ActiveUser): active,
	// not expired, with an active elevation. Nil reads the users table.
	// StepUp asks for a recent sign-in (auth.Module.Recent).
	StepUp     func(w http.ResponseWriter, r *http.Request) bool
	ActiveUser func(ctx context.Context, userID string) (platform.User, bool)
	// FlowChain and WithFlowChain read and carry the Flows that led to a
	// call (flows.ChainOf, flows.WithChain), so a transition's Flow never
	// starts itself again. Nil knows only the calling Flow.
	FlowChain     func(ctx context.Context) []string
	WithFlowChain func(ctx context.Context, chain []string) context.Context
	// wake starts the sweeper early when a transition queued actions.
	wake chan struct{}
	// transfers limits file uploads and downloads at once.
	transfers transfers
	// seeded remembers the tenants whose defaults exist.
	seeded sync.Map
}

// Notice is one inbox entry for one person.
type Notice struct {
	UserID, Title, Body, Link string
	// Kind is what happened (assigned, mentioned, notified, commented,
	// transitioned, resolved, updated, created or filter); ActorID who did
	// it, who never hears of their own change.
	Kind, ActorID string
	// FromName and FromAddress are a desk's own, for email to its
	// customers; empty is WeManageIt's.
	FromName, FromAddress string
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.work.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV1); err != nil {
			return nil, err
		}
	}
	var appliedV2 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=2)`).Scan(&appliedV2); err != nil {
		return nil, err
	}
	if !appliedV2 {
		if _, err = tx.Exec(ctx, schemaV2); err != nil {
			return nil, err
		}
	}
	var appliedV3 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=3)`).Scan(&appliedV3); err != nil {
		return nil, err
	}
	if !appliedV3 {
		if _, err = tx.Exec(ctx, schemaV3); err != nil {
			return nil, err
		}
	}
	var appliedV4 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=4)`).Scan(&appliedV4); err != nil {
		return nil, err
	}
	if !appliedV4 {
		if _, err = tx.Exec(ctx, schemaV4); err != nil {
			return nil, err
		}
	}
	var appliedV5 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=5)`).Scan(&appliedV5); err != nil {
		return nil, err
	}
	if !appliedV5 {
		if _, err = tx.Exec(ctx, schemaV5); err != nil {
			return nil, err
		}
	}
	var appliedV6 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=6)`).Scan(&appliedV6); err != nil {
		return nil, err
	}
	if !appliedV6 {
		if _, err = tx.Exec(ctx, schemaV6); err != nil {
			return nil, err
		}
	}
	var appliedV7 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=7)`).Scan(&appliedV7); err != nil {
		return nil, err
	}
	if !appliedV7 {
		if _, err = tx.Exec(ctx, schemaV7); err != nil {
			return nil, err
		}
	}
	var appliedV8 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=8)`).Scan(&appliedV8); err != nil {
		return nil, err
	}
	if !appliedV8 {
		if _, err = tx.Exec(ctx, schemaV8); err != nil {
			return nil, err
		}
	}
	var appliedV9 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=9)`).Scan(&appliedV9); err != nil {
		return nil, err
	}
	if !appliedV9 {
		if _, err = tx.Exec(ctx, schemaV9); err != nil {
			return nil, err
		}
	}
	var appliedV10 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=10)`).Scan(&appliedV10); err != nil {
		return nil, err
	}
	if !appliedV10 {
		if _, err = tx.Exec(ctx, schemaV10); err != nil {
			return nil, err
		}
	}
	var appliedV11 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=11)`).Scan(&appliedV11); err != nil {
		return nil, err
	}
	if !appliedV11 {
		if _, err = tx.Exec(ctx, schemaV11); err != nil {
			return nil, err
		}
	}
	var appliedV12 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=12)`).Scan(&appliedV12); err != nil {
		return nil, err
	}
	if !appliedV12 {
		if _, err = tx.Exec(ctx, schemaV12); err != nil {
			return nil, err
		}
	}
	var appliedV13 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=13)`).Scan(&appliedV13); err != nil {
		return nil, err
	}
	if !appliedV13 {
		if _, err = tx.Exec(ctx, schemaV13); err != nil {
			return nil, err
		}
	}
	var appliedV14 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=14)`).Scan(&appliedV14); err != nil {
		return nil, err
	}
	if !appliedV14 {
		if _, err = tx.Exec(ctx, schemaV14); err != nil {
			return nil, err
		}
	}
	var appliedV15 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=15)`).Scan(&appliedV15); err != nil {
		return nil, err
	}
	if !appliedV15 {
		if _, err = tx.Exec(ctx, schemaV15); err != nil {
			return nil, err
		}
	}
	var appliedV16 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=16)`).Scan(&appliedV16); err != nil {
		return nil, err
	}
	if !appliedV16 {
		if _, err = tx.Exec(ctx, schemaV16); err != nil {
			return nil, err
		}
	}
	var appliedV17 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=17)`).Scan(&appliedV17); err != nil {
		return nil, err
	}
	if !appliedV17 {
		if _, err = tx.Exec(ctx, schemaV17); err != nil {
			return nil, err
		}
	}
	var appliedV18 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=18)`).Scan(&appliedV18); err != nil {
		return nil, err
	}
	if !appliedV18 {
		if _, err = tx.Exec(ctx, schemaV18); err != nil {
			return nil, err
		}
	}
	var appliedV19 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=19)`).Scan(&appliedV19); err != nil {
		return nil, err
	}
	if !appliedV19 {
		if _, err = tx.Exec(ctx, schemaV19); err != nil {
			return nil, err
		}
	}
	var appliedV20 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=20)`).Scan(&appliedV20); err != nil {
		return nil, err
	}
	if !appliedV20 {
		if _, err = tx.Exec(ctx, schemaV20); err != nil {
			return nil, err
		}
	}
	var appliedV21 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=21)`).Scan(&appliedV21); err != nil {
		return nil, err
	}
	if !appliedV21 {
		if _, err = tx.Exec(ctx, schemaV21); err != nil {
			return nil, err
		}
	}
	var appliedV22 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=22)`).Scan(&appliedV22); err != nil {
		return nil, err
	}
	if !appliedV22 {
		if _, err = tx.Exec(ctx, schemaV22); err != nil {
			return nil, err
		}
	}
	var appliedV23 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=23)`).Scan(&appliedV23); err != nil {
		return nil, err
	}
	if !appliedV23 {
		if _, err = tx.Exec(ctx, schemaV23); err != nil {
			return nil, err
		}
	}
	var appliedV24 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=24)`).Scan(&appliedV24); err != nil {
		return nil, err
	}
	if !appliedV24 {
		if _, err = tx.Exec(ctx, schemaV24); err != nil {
			return nil, err
		}
	}
	var appliedV25 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=25)`).Scan(&appliedV25); err != nil {
		return nil, err
	}
	if !appliedV25 {
		if _, err = tx.Exec(ctx, schemaV25); err != nil {
			return nil, err
		}
	}
	var appliedV26 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=26)`).Scan(&appliedV26); err != nil {
		return nil, err
	}
	if !appliedV26 {
		if _, err = tx.Exec(ctx, schemaV26); err != nil {
			return nil, err
		}
	}
	var appliedV27 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=27)`).Scan(&appliedV27); err != nil {
		return nil, err
	}
	if !appliedV27 {
		if _, err = tx.Exec(ctx, schemaV27); err != nil {
			return nil, err
		}
	}
	var appliedV28 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=28)`).Scan(&appliedV28); err != nil {
		return nil, err
	}
	if !appliedV28 {
		if _, err = tx.Exec(ctx, schemaV28); err != nil {
			return nil, err
		}
	}
	var appliedV29 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=29)`).Scan(&appliedV29); err != nil {
		return nil, err
	}
	if !appliedV29 {
		if _, err = tx.Exec(ctx, schemaV29); err != nil {
			return nil, err
		}
	}
	var appliedV30 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=30)`).Scan(&appliedV30); err != nil {
		return nil, err
	}
	if !appliedV30 {
		if _, err = tx.Exec(ctx, schemaV30); err != nil {
			return nil, err
		}
	}
	var appliedV31 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=31)`).Scan(&appliedV31); err != nil {
		return nil, err
	}
	if !appliedV31 {
		if _, err = tx.Exec(ctx, schemaV31); err != nil {
			return nil, err
		}
	}
	var appliedV32 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=32)`).Scan(&appliedV32); err != nil {
		return nil, err
	}
	if !appliedV32 {
		if _, err = tx.Exec(ctx, schemaV32); err != nil {
			return nil, err
		}
	}
	var appliedV33 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=33)`).Scan(&appliedV33); err != nil {
		return nil, err
	}
	if !appliedV33 {
		if _, err = tx.Exec(ctx, schemaV33); err != nil {
			return nil, err
		}
	}
	var appliedV34 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=34)`).Scan(&appliedV34); err != nil {
		return nil, err
	}
	var appliedV35 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=35)`).Scan(&appliedV35); err != nil {
		return nil, err
	}
	if !appliedV35 {
		if _, err = tx.Exec(ctx, schemaV35); err != nil {
			return nil, err
		}
	}
	var appliedV36 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=36)`).Scan(&appliedV36); err != nil {
		return nil, err
	}
	if !appliedV36 {
		if _, err = tx.Exec(ctx, schemaV36); err != nil {
			return nil, err
		}
	}
	var appliedV37 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=37)`).Scan(&appliedV37); err != nil {
		return nil, err
	}
	if !appliedV37 {
		if _, err = tx.Exec(ctx, schemaV37); err != nil {
			return nil, err
		}
	}
	var appliedV38 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=38)`).Scan(&appliedV38); err != nil {
		return nil, err
	}
	if !appliedV38 {
		if _, err = tx.Exec(ctx, schemaV38); err != nil {
			return nil, err
		}
	}
	var appliedV39 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=39)`).Scan(&appliedV39); err != nil {
		return nil, err
	}
	if !appliedV39 {
		if _, err = tx.Exec(ctx, schemaV39); err != nil {
			return nil, err
		}
	}
	var appliedV40 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=40)`).Scan(&appliedV40); err != nil {
		return nil, err
	}
	if !appliedV40 {
		if _, err = tx.Exec(ctx, schemaV40); err != nil {
			return nil, err
		}
	}
	var appliedV41 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=41)`).Scan(&appliedV41); err != nil {
		return nil, err
	}
	if !appliedV41 {
		if _, err = tx.Exec(ctx, schemaV41); err != nil {
			return nil, err
		}
	}
	var appliedV42 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=42)`).Scan(&appliedV42); err != nil {
		return nil, err
	}
	if !appliedV42 {
		if _, err = tx.Exec(ctx, schemaV42); err != nil {
			return nil, err
		}
	}
	var appliedV43 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=43)`).Scan(&appliedV43); err != nil {
		return nil, err
	}
	if !appliedV43 {
		if _, err = tx.Exec(ctx, schemaV43); err != nil {
			return nil, err
		}
	}
	var appliedV44 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=44)`).Scan(&appliedV44); err != nil {
		return nil, err
	}
	if !appliedV44 {
		if _, err = tx.Exec(ctx, schemaV44); err != nil {
			return nil, err
		}
	}
	var appliedV45 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=45)`).Scan(&appliedV45); err != nil {
		return nil, err
	}
	if !appliedV45 {
		if _, err = tx.Exec(ctx, schemaV45); err != nil {
			return nil, err
		}
	}
	var appliedV46 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=46)`).Scan(&appliedV46); err != nil {
		return nil, err
	}
	if !appliedV46 {
		if _, err = tx.Exec(ctx, schemaV46); err != nil {
			return nil, err
		}
	}
	var appliedV47 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=47)`).Scan(&appliedV47); err != nil {
		return nil, err
	}
	if !appliedV47 {
		if _, err = tx.Exec(ctx, schemaV47); err != nil {
			return nil, err
		}
	}
	var appliedV48 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=48)`).Scan(&appliedV48); err != nil {
		return nil, err
	}
	if !appliedV48 {
		if _, err = tx.Exec(ctx, schemaV48); err != nil {
			return nil, err
		}
	}
	var appliedV60 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=60)`).Scan(&appliedV60); err != nil {
		return nil, err
	}
	if !appliedV60 {
		if _, err = tx.Exec(ctx, schemaV60); err != nil {
			return nil, err
		}
	}
	var appliedV61 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=61)`).Scan(&appliedV61); err != nil {
		return nil, err
	}
	if !appliedV61 {
		if _, err = tx.Exec(ctx, schemaV61); err != nil {
			return nil, err
		}
	}
	var appliedV62 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=62)`).Scan(&appliedV62); err != nil {
		return nil, err
	}
	if !appliedV62 {
		if _, err = tx.Exec(ctx, schemaV62); err != nil {
			return nil, err
		}
	}
	var appliedV70 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=70)`).Scan(&appliedV70); err != nil {
		return nil, err
	}
	if !appliedV70 {
		if _, err = tx.Exec(ctx, schemaV70); err != nil {
			return nil, err
		}
	}
	var appliedV80 bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='work' AND version=80)`).Scan(&appliedV80); err != nil {
		return nil, err
	}
	if !appliedV80 {
		if _, err = tx.Exec(ctx, schemaV80); err != nil {
			return nil, err
		}
	}

	// Every start: the tables are the tenant's (tenant_id and its policies).
	for _, t := range Tables {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, t).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if !applied {
		if _, err = tx.Exec(ctx, indexesV1); err != nil {
			return nil, err
		}
	}
	if !appliedV2 {
		if _, err = tx.Exec(ctx, indexesV2); err != nil {
			return nil, err
		}
	}
	if !appliedV3 {
		if _, err = tx.Exec(ctx, indexesV3); err != nil {
			return nil, err
		}
	}
	if !appliedV4 {
		if _, err = tx.Exec(ctx, indexesV4); err != nil {
			return nil, err
		}
	}
	if !appliedV5 {
		if _, err = tx.Exec(ctx, indexesV5); err != nil {
			return nil, err
		}
	}
	if !appliedV6 {
		if _, err = tx.Exec(ctx, indexesV6); err != nil {
			return nil, err
		}
	}
	if !appliedV7 {
		if _, err = tx.Exec(ctx, indexesV7); err != nil {
			return nil, err
		}
	}
	if !appliedV8 {
		if _, err = tx.Exec(ctx, indexesV8); err != nil {
			return nil, err
		}
	}
	if !appliedV9 {
		if _, err = tx.Exec(ctx, indexesV9); err != nil {
			return nil, err
		}
	}
	if !appliedV10 {
		if _, err = tx.Exec(ctx, indexesV10); err != nil {
			return nil, err
		}
	}
	if !appliedV11 {
		if _, err = tx.Exec(ctx, indexesV11); err != nil {
			return nil, err
		}
	}
	if !appliedV12 {
		if _, err = tx.Exec(ctx, indexesV12); err != nil {
			return nil, err
		}
	}
	if !appliedV13 {
		if _, err = tx.Exec(ctx, indexesV13); err != nil {
			return nil, err
		}
	}
	if !appliedV42 {
		if _, err = tx.Exec(ctx, indexesV42); err != nil {
			return nil, err
		}
	}
	if !appliedV14 {
		if _, err = tx.Exec(ctx, indexesV14); err != nil {
			return nil, err
		}
	}
	if !appliedV15 {
		if _, err = tx.Exec(ctx, indexesV15); err != nil {
			return nil, err
		}
	}
	if !appliedV16 {
		if _, err = tx.Exec(ctx, indexesV16); err != nil {
			return nil, err
		}
	}
	if !appliedV33 {
		if _, err = tx.Exec(ctx, indexesV33); err != nil {
			return nil, err
		}
	}
	if !appliedV34 {
		if _, err = tx.Exec(ctx, indexesV34); err != nil {
			return nil, err
		}
	}
	if !appliedV80 {
		if _, err = tx.Exec(ctx, indexesV80); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Now: time.Now, wake: make(chan struct{}, 1)}, nil
}

// Register adds the Work API to the private mux.
// RegisterPublic adds the routes that take no session: inbound webhook
// deliveries, whose secret is their only credential.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	// Outside /api, whose browser protection refuses requests without
	// WeManageIt's own X-WMI-Request header, which GitLab and others do not
	// send. The first address keeps working for senders that were given the
	// header.
	mux.HandleFunc("POST /hooks/work/{id}", m.receiveHook)
	mux.HandleFunc("POST /api/work/hooks/{id}", m.receiveHook)
	// The Work calendar feed: the subscription token is the credential.
	mux.HandleFunc("GET /api/work/calendar.ics", m.icsFeed)
	m.registerPublicForms(mux)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/work/settings", m.getSettings)
	mux.HandleFunc("PUT /api/work/settings", m.putSettings)
	mux.HandleFunc("GET /api/work/versions/{id}/release", m.releaseCheck)
	mux.HandleFunc("POST /api/work/versions/{id}/release", m.releaseVersion)
	mux.HandleFunc("POST /api/work/versions/{id}/merge", m.mergeVersion)
	mux.HandleFunc("GET /api/work/releases", m.listSharedReleases)
	mux.HandleFunc("POST /api/work/releases", m.putSharedRelease)
	mux.HandleFunc("PUT /api/work/releases/{id}", m.putSharedRelease)
	mux.HandleFunc("GET /api/work/choices", m.getChoices)
	mux.HandleFunc("PUT /api/work/choices", m.putChoices)
	mux.HandleFunc("GET /api/work/ai/search", m.askAllowed)
	mux.HandleFunc("POST /api/work/ai/search", m.askSearch)
	mux.HandleFunc("GET /api/work/principals", m.principals)
	mux.HandleFunc("GET /api/work/my-work", m.myWork)
	mux.HandleFunc("GET /api/work/projects", m.listProjects)
	mux.HandleFunc("POST /api/work/projects", m.createProject)
	mux.HandleFunc("GET /api/work/projects/{project}", m.getProject)
	mux.HandleFunc("GET /api/work/project-templates", m.listProjectTemplates)
	mux.HandleFunc("POST /api/work/project-templates", m.saveProjectTemplate)
	mux.HandleFunc("DELETE /api/work/project-templates/{id}", m.removeProjectTemplate)
	mux.HandleFunc("PUT /api/work/projects/{project}", m.updateProject)
	mux.HandleFunc("GET /api/work/projects/{project}/summary", m.projectSummary)
	mux.HandleFunc("POST /api/work/projects/{project}/star", m.starProject)
	mux.HandleFunc("DELETE /api/work/projects/{project}/star", m.unstarProject)
	mux.HandleFunc("POST /api/work/projects/{project}/visit", m.visitProject)
	mux.HandleFunc("POST /api/work/projects/{project}/archive", m.archiveProject)
	mux.HandleFunc("POST /api/work/projects/{project}/restore", m.restoreProject)
	mux.HandleFunc("GET /api/work/projects/{project}/rules", m.getRules)
	mux.HandleFunc("PUT /api/work/projects/{project}/rules", m.putRules)
	mux.HandleFunc("POST /api/work/projects/{project}/rules/preview", m.previewRules)
	mux.HandleFunc("GET /api/work/projects/{project}/components", m.listComponents)
	mux.HandleFunc("POST /api/work/projects/{project}/components", m.createComponent)
	mux.HandleFunc("PUT /api/work/components/{id}", m.updateComponent)
	mux.HandleFunc("GET /api/work/projects/{project}/security-levels", m.listSecurityLevels)
	mux.HandleFunc("POST /api/work/projects/{project}/security-levels", m.createSecurityLevel)
	mux.HandleFunc("PUT /api/work/security-levels/{id}", m.updateSecurityLevel)
	mux.HandleFunc("GET /api/work/projects/{project}/comment-limits", m.listCommentLimits)
	mux.HandleFunc("GET /api/work/projects/{project}/templates", m.listTemplates)
	mux.HandleFunc("POST /api/work/projects/{project}/templates", m.createTemplate)
	mux.HandleFunc("PUT /api/work/templates/{id}", m.updateTemplate)
	mux.HandleFunc("GET /api/work/projects/{project}/versions", m.listVersions)
	mux.HandleFunc("POST /api/work/projects/{project}/versions", m.createVersion)
	mux.HandleFunc("PUT /api/work/versions/{id}", m.updateVersion)
	mux.HandleFunc("GET /api/work/issue-types", m.listIssueTypes)
	mux.HandleFunc("POST /api/work/issue-types", m.createIssueType)
	mux.HandleFunc("PUT /api/work/issue-types/{id}", m.updateIssueType)
	mux.HandleFunc("GET /api/work/statuses", m.listStatuses)
	mux.HandleFunc("POST /api/work/statuses", m.createStatus)
	mux.HandleFunc("PUT /api/work/statuses/{id}", m.updateStatus)
	mux.HandleFunc("GET /api/work/link-types", m.listLinkTypes)
	mux.HandleFunc("POST /api/work/link-types", m.createLinkType)
	mux.HandleFunc("PUT /api/work/link-types/{id}", m.updateLinkType)
	mux.HandleFunc("GET /api/work/fields", m.listFields)
	mux.HandleFunc("POST /api/work/fields", m.createField)
	mux.HandleFunc("PUT /api/work/fields/{id}", m.updateField)
	mux.HandleFunc("GET /api/work/schemes", m.listSchemes)
	mux.HandleFunc("POST /api/work/schemes", m.saveScheme)
	mux.HandleFunc("PUT /api/work/schemes/{id}", m.saveScheme)
	mux.HandleFunc("POST /api/work/schemes/{id}/apply", m.applyScheme)
	mux.HandleFunc("GET /api/work/screens", m.getScreen)
	mux.HandleFunc("PUT /api/work/screens", m.putScreen)
	mux.HandleFunc("GET /api/work/issues", m.listIssues)
	mux.HandleFunc("POST /api/work/issues", m.createIssue)
	mux.HandleFunc("GET /api/work/issues/{issue}", m.getIssue)
	mux.HandleFunc("PUT /api/work/issues/{issue}", m.updateIssue)
	mux.HandleFunc("POST /api/work/issues/{issue}/transition", m.transitionIssue)
	mux.HandleFunc("DELETE /api/work/issues/{issue}", m.deleteIssue)
	mux.HandleFunc("POST /api/work/issues/{issue}/restore", m.restoreIssue)
	mux.HandleFunc("POST /api/work/issues/{issue}/clone", m.cloneIssue)
	mux.HandleFunc("GET /api/work/issues/{issue}/move", m.movePlan)
	mux.HandleFunc("POST /api/work/issues/{issue}/move", m.moveIssue)
	mux.HandleFunc("PUT /api/work/issues/{issue}/flag", m.flagIssue)
	mux.HandleFunc("POST /api/work/issues/{issue}/archive", m.archiveIssue)
	mux.HandleFunc("GET /api/work/issues/{issue}/buttons", m.issueButtons)
	mux.HandleFunc("POST /api/work/issues/{issue}/buttons/{id}", m.pressButton)
	mux.HandleFunc("DELETE /api/work/issues/{issue}/archive", m.unarchiveIssue)
	mux.HandleFunc("GET /api/work/issues/{issue}/history", m.history)
	mux.HandleFunc("GET /api/work/issues/{issue}/comments", m.listComments)
	mux.HandleFunc("POST /api/work/issues/{issue}/comments", m.addComment)
	mux.HandleFunc("PUT /api/work/comments/{id}", m.editComment)
	mux.HandleFunc("DELETE /api/work/comments/{id}", m.deleteComment)
	mux.HandleFunc("POST /api/work/comments/{id}/reactions", m.react)
	mux.HandleFunc("GET /api/work/issues/{issue}/worklogs", m.listWorklogs)
	mux.HandleFunc("POST /api/work/issues/{issue}/worklogs", m.addWorklog)
	mux.HandleFunc("DELETE /api/work/worklogs/{id}", m.deleteWorklog)
	mux.HandleFunc("GET /api/work/issues/{issue}/attachments", m.listAttachments)
	mux.HandleFunc("PUT /api/work/attachments/{id}/portal", m.setPortalFile)
	// The service desk (WK6).
	mux.HandleFunc("GET /api/work/projects/{project}/desk", m.getDesk)
	mux.HandleFunc("PUT /api/work/projects/{project}/desk", m.putDesk)
	mux.HandleFunc("GET /api/work/projects/{project}/desk-access", m.getDeskAccess)
	mux.HandleFunc("PUT /api/work/projects/{project}/desk-access", m.putDeskAccess)
	mux.HandleFunc("GET /api/work/projects/{project}/request-types", m.listRequestTypes)
	mux.HandleFunc("POST /api/work/projects/{project}/request-types", m.createRequestType)
	mux.HandleFunc("PUT /api/work/projects/{project}/request-types/{id}", m.updateRequestType)
	mux.HandleFunc("DELETE /api/work/projects/{project}/request-types/{id}", m.deleteRequestType)
	mux.HandleFunc("GET /api/work/roles", m.listRoles)
	mux.HandleFunc("POST /api/work/roles", m.createRole)
	mux.HandleFunc("PUT /api/work/roles/{id}", m.updateRole)
	mux.HandleFunc("DELETE /api/work/roles/{id}", m.deleteRole)
	mux.HandleFunc("GET /api/work/projects/{project}/roles", m.projectRoles)
	mux.HandleFunc("PUT /api/work/projects/{project}/roles/{role}", m.putRoleMembers)
	mux.HandleFunc("GET /api/work/projects/{project}/forms", m.listForms)
	mux.HandleFunc("POST /api/work/projects/{project}/forms", m.createForm)
	mux.HandleFunc("PUT /api/work/projects/{project}/forms/{id}", m.updateForm)
	mux.HandleFunc("DELETE /api/work/projects/{project}/forms/{id}", m.deleteForm)
	mux.HandleFunc("PUT /api/work/projects/{project}/forms/{id}/link", m.linkForm)
	mux.HandleFunc("POST /api/work/projects/{project}/forms/{id}/answers", m.submitForm)
	mux.HandleFunc("GET /api/work/projects/{project}/queues", m.listQueues)
	mux.HandleFunc("POST /api/work/projects/{project}/queues", m.saveQueue)
	mux.HandleFunc("PUT /api/work/projects/{project}/queues/{id}", m.saveQueue)
	mux.HandleFunc("DELETE /api/work/projects/{project}/queues/{id}", m.deleteQueue)
	mux.HandleFunc("GET /api/work/projects/{project}/slas", m.listSLAs)
	mux.HandleFunc("POST /api/work/projects/{project}/slas", m.saveSLA)
	mux.HandleFunc("PUT /api/work/projects/{project}/slas/{id}", m.saveSLA)
	mux.HandleFunc("DELETE /api/work/projects/{project}/slas/{id}", m.deleteSLA)
	mux.HandleFunc("GET /api/work/projects/{project}/sla-status", m.projectSLAStates)
	mux.HandleFunc("GET /api/work/projects/{project}/sla-report", m.slaReport)
	mux.HandleFunc("GET /api/work/projects/{project}/kb-feedback", m.kbFeedback)
	mux.HandleFunc("GET /api/work/issues/{issue}/sla", m.issueSLA)
	mux.HandleFunc("GET /api/work/issues/{issue}/customer", m.issueCustomer)
	mux.HandleFunc("POST /api/work/issues/{issue}/customer/{plugin}", m.customerPlugin)
	mux.HandleFunc("POST /api/work/issues/{issue}/article", m.issueArticle)
	mux.HandleFunc("GET /api/work/sla-calendars", m.listCalendars)
	mux.HandleFunc("POST /api/work/sla-calendars", m.saveCalendar)
	mux.HandleFunc("PUT /api/work/sla-calendars/{id}", m.saveCalendar)
	mux.HandleFunc("GET /api/work/canned", m.listCanned)
	mux.HandleFunc("POST /api/work/canned", m.saveCanned)
	mux.HandleFunc("PUT /api/work/canned/{id}", m.saveCanned)
	mux.HandleFunc("DELETE /api/work/canned/{id}", m.deleteCanned)
	mux.HandleFunc("GET /api/work/orgs", m.listOrgs)
	mux.HandleFunc("POST /api/work/orgs", m.createOrg)
	mux.HandleFunc("PUT /api/work/orgs/{id}/members/{user}", m.orgMember)
	mux.HandleFunc("DELETE /api/work/orgs/{id}/members/{user}", m.orgMember)
	mux.HandleFunc("GET /api/work/customers", m.listCustomers)
	// Roadmaps and planning (WK7).
	mux.HandleFunc("GET /api/work/timeline", m.getTimeline)
	mux.HandleFunc("PUT /api/work/issues/{issue}/schedule", m.scheduleIssue)
	mux.HandleFunc("GET /api/work/issues/{issue}/review", m.getReview)
	mux.HandleFunc("PUT /api/work/issues/{issue}/review", m.putReview)
	mux.HandleFunc("GET /api/work/issues/{issue}/major", m.getMajor)
	mux.HandleFunc("POST /api/work/issues/{issue}/major", m.declareMajor)
	mux.HandleFunc("POST /api/work/issues/{issue}/major/notes", m.noteMajor)
	mux.HandleFunc("POST /api/work/issues/{issue}/major/status", m.statusMajor)
	mux.HandleFunc("POST /api/work/issues/{issue}/major/end", m.endMajor)
	mux.HandleFunc("GET /api/work/teams", m.listTeams)
	mux.HandleFunc("POST /api/work/teams", m.saveTeam)
	mux.HandleFunc("PUT /api/work/teams/{id}", m.saveTeam)
	mux.HandleFunc("GET /api/work/teams/{id}/capacity", m.teamCapacity)
	mux.HandleFunc("GET /api/work/absences", m.listAbsences)
	mux.HandleFunc("POST /api/work/absences", m.createAbsence)
	mux.HandleFunc("DELETE /api/work/absences/{id}", m.removeAbsence)
	mux.HandleFunc("GET /api/work/imports", m.listImports)
	mux.HandleFunc("POST /api/work/imports/upload", m.uploadImport)
	mux.HandleFunc("POST /api/work/imports/gitlab", m.gitlabImport)
	mux.HandleFunc("POST /api/work/imports/jira", m.jiraImport)
	mux.HandleFunc("GET /api/work/imports/resolve", m.resolveImport)
	mux.HandleFunc("GET /api/work/imports/{id}", m.getImport)
	mux.HandleFunc("POST /api/work/imports/{id}/check", m.checkImport)
	mux.HandleFunc("POST /api/work/imports/{id}/run", m.runImport)
	mux.HandleFunc("POST /api/work/imports/{id}/close", m.cancelImport)
	mux.HandleFunc("GET /api/work/plans", m.listPlans)
	mux.HandleFunc("POST /api/work/plans", m.createPlan)
	mux.HandleFunc("GET /api/work/plans/{id}", m.getPlan)
	mux.HandleFunc("PUT /api/work/plans/{id}", m.updatePlan)
	mux.HandleFunc("POST /api/work/plans/{id}/scenarios", m.saveScenario)
	mux.HandleFunc("PUT /api/work/plans/{id}/scenarios/{scenario}", m.saveScenario)
	mux.HandleFunc("DELETE /api/work/plans/{id}/scenarios/{scenario}", m.archiveScenario)
	mux.HandleFunc("POST /api/work/plans/{id}/scenarios/{scenario}/apply", m.applyScenarioDates)
	mux.HandleFunc("POST /api/work/plans/{id}/schedule", m.schedulePlan)
	mux.HandleFunc("PUT /api/work/plans/{id}/scenarios/{scenario}/moves/{issue}", m.moveInScenario)
	mux.HandleFunc("DELETE /api/work/plans/{id}/scenarios/{scenario}/moves/{issue}", m.moveInScenario)
	mux.HandleFunc("POST /api/work/issues/{issue}/plugin-panels/{plugin}", m.issuePanel)
	mux.HandleFunc("POST /api/work/issues/{issue}/ai", m.aiHelper)
	mux.HandleFunc("GET /api/work/issues/{issue}/ai", m.aiHelperList)
	mux.HandleFunc("GET /api/work/issues/{issue}/duplicates", m.duplicates)
	mux.HandleFunc("GET /api/work/duplicates", m.listDuplicates)
	mux.HandleFunc("POST /api/work/duplicates/clean", m.cleanDuplicates)
	mux.HandleFunc("POST /api/work/duplicates/undo", m.undoCleanup)
	mux.HandleFunc("POST /api/work/duplicates/not", m.notDuplicates)
	mux.HandleFunc("POST /api/work/ai/thread", m.aiThread)
	mux.HandleFunc("GET /api/work/ai/thread", m.aiThreadAllowed)
	mux.HandleFunc("GET /api/work/issues/{issue}/plugin-panels", m.issuePanelList)
	mux.HandleFunc("POST /api/work/projects/{project}/card-badges", m.cardBadges)
	mux.HandleFunc("PUT /api/work/projects/{project}/desk/logo", m.putDeskLogo)
	mux.HandleFunc("POST /api/work/projects/{project}/desk/logo/clear", m.clearDeskLogo)
	mux.HandleFunc("GET /api/work/projects/{project}/chat", m.getChat)
	mux.HandleFunc("PUT /api/work/projects/{project}/chat", m.putChat)
	mux.HandleFunc("POST /api/work/dashboards/{id}/gadgets/{gadget}/plugin", m.pluginGadget)
	mux.HandleFunc("GET /api/work/projects/{project}/plugin-panels", m.getPluginPanels)
	mux.HandleFunc("PUT /api/work/projects/{project}/plugin-panels", m.putPluginPanels)
	mux.HandleFunc("GET /api/work/ical-token", m.feedTokenStatus)
	mux.HandleFunc("POST /api/work/ical-token", m.makeFeedToken)
	mux.HandleFunc("POST /api/work/plans/{id}/risks", m.saveRisk)
	mux.HandleFunc("PUT /api/work/plans/{id}/risks/{risk}", m.saveRisk)
	mux.HandleFunc("GET /api/work/goals", m.listGoals)
	mux.HandleFunc("POST /api/work/goals", m.saveGoal)
	mux.HandleFunc("PUT /api/work/goals/{id}", m.saveGoal)
	mux.HandleFunc("GET /api/work/calendar", m.getCalendar)
	mux.HandleFunc("POST /api/work/customers", m.createCustomer)
	mux.HandleFunc("POST /api/work/customers/{id}/setup", m.resendSetup)
	mux.HandleFunc("POST /api/work/issues/{issue}/attachments", m.upload)
	mux.HandleFunc("GET /api/work/attachments/{id}", m.download)
	mux.HandleFunc("DELETE /api/work/attachments/{id}", m.deleteAttachment)
	mux.HandleFunc("GET /api/work/issues/{issue}/links", m.listLinks)
	mux.HandleFunc("POST /api/work/issues/{issue}/links", m.addLink)
	mux.HandleFunc("DELETE /api/work/links/{id}", m.removeLink)
	mux.HandleFunc("POST /api/work/projects/{project}/requests", m.raiseForCustomer)
	mux.HandleFunc("GET /api/work/projects/{project}/notice-texts", m.noticeWording)
	mux.HandleFunc("PUT /api/work/projects/{project}/notice-texts", m.noticeWording)
	mux.HandleFunc("GET /api/work/issues/{issue}/customer-approvals", m.issueApprovals)
	mux.HandleFunc("POST /api/work/issues/{issue}/customer-approvals", m.issueApprovals)
	mux.HandleFunc("DELETE /api/work/issues/{issue}/customer-approvals/{id}", m.issueApprovals)
	mux.HandleFunc("POST /api/work/issues/{issue}/ai/breakdown", m.aiBreakdown)
	mux.HandleFunc("GET /api/work/issues/{issue}/participants", m.issueParticipants)
	mux.HandleFunc("POST /api/work/issues/{issue}/participants", m.issueParticipants)
	mux.HandleFunc("DELETE /api/work/issues/{issue}/participants/{user}", m.issueParticipants)
	mux.HandleFunc("GET /api/work/issues/{issue}/watchers", m.listWatchers)
	mux.HandleFunc("POST /api/work/issues/{issue}/watchers", m.watch)
	mux.HandleFunc("DELETE /api/work/issues/{issue}/watchers", m.unwatch)
	mux.HandleFunc("GET /api/work/issues/{issue}/voters", m.listVoters)
	mux.HandleFunc("POST /api/work/issues/{issue}/vote", m.vote)
	mux.HandleFunc("DELETE /api/work/issues/{issue}/vote", m.unvote)
	mux.HandleFunc("GET /api/work/issues/{issue}/refs", m.listRefs)
	mux.HandleFunc("POST /api/work/issues/{issue}/refs", m.addRef)
	mux.HandleFunc("DELETE /api/work/issues/{issue}/refs", m.removeRef)
	mux.HandleFunc("GET /api/work/issues/{issue}/infrastructure", m.infrastructure)
	mux.HandleFunc("GET /api/work/issues/{issue}/transitions", m.listTransitions)
	mux.HandleFunc("POST /api/work/pending/{id}/cancel", m.cancelPending)
	mux.HandleFunc("GET /api/work/workflows", m.listWorkflows)
	mux.HandleFunc("POST /api/work/workflows", m.createWorkflow)
	mux.HandleFunc("GET /api/work/workflows/{id}", m.getWorkflow)
	mux.HandleFunc("PUT /api/work/workflows/{id}", m.updateWorkflow)
	mux.HandleFunc("PUT /api/work/workflows/{id}/draft", m.saveDraft)
	mux.HandleFunc("POST /api/work/workflows/{id}/discard", m.discardDraft)
	mux.HandleFunc("POST /api/work/workflows/{id}/publish", m.publish)
	mux.HandleFunc("POST /api/work/workflows/{id}/simulate", m.simulate)
	mux.HandleFunc("GET /api/work/workflows/{id}/export", m.exportWorkflow)
	mux.HandleFunc("GET /api/work/workflows/{id}/yaml", m.workflowYAML)
	mux.HandleFunc("POST /api/work/workflows/import", m.importWorkflow)
	mux.HandleFunc("GET /api/work/projects/{project}/config", m.projectYAML)
	mux.HandleFunc("POST /api/work/projects/import", m.importProject)
	mux.HandleFunc("GET /api/work/projects/{project}/workflows", m.getProjectWorkflows)
	mux.HandleFunc("PUT /api/work/projects/{project}/workflows", m.putProjectWorkflows)
	mux.HandleFunc("GET /api/work/search", m.search)
	mux.HandleFunc("POST /api/work/search", m.search)
	mux.HandleFunc("GET /api/work/search/export", m.export)
	mux.HandleFunc("GET /api/work/wql/suggest", m.suggest)
	mux.HandleFunc("GET /api/work/quick", m.quick)
	mux.HandleFunc("POST /api/work/bulk", m.bulk)
	mux.HandleFunc("GET /api/work/projects/{project}/notifications", m.getProjectNotifications)
	mux.HandleFunc("PUT /api/work/projects/{project}/notifications", m.putProjectNotifications)
	mux.HandleFunc("PUT /api/work/projects/{project}/mute", m.muteProject)
	mux.HandleFunc("GET /api/work/projects/{project}/hooks", m.listHooks)
	mux.HandleFunc("POST /api/work/projects/{project}/hooks", m.createHook)
	mux.HandleFunc("PUT /api/work/projects/{project}/hooks/{id}", m.updateHook)
	mux.HandleFunc("DELETE /api/work/projects/{project}/hooks/{id}", m.deleteHook)
	mux.HandleFunc("GET /api/work/projects/{project}/email-in", m.getEmailIn)
	mux.HandleFunc("PUT /api/work/projects/{project}/email-in", m.putEmailIn)
	mux.HandleFunc("POST /api/work/projects/{project}/email", m.receiveEmail)
	mux.HandleFunc("GET /api/work/versions/{id}/notes", m.releaseNotes)
	mux.HandleFunc("GET /api/work/projects/{project}/alert-intake", m.getIntake)
	mux.HandleFunc("PUT /api/work/projects/{project}/alert-intake", m.putIntake)
	mux.HandleFunc("PUT /api/work/worklogs/{id}", m.updateWorklog)
	mux.HandleFunc("GET /api/work/time", m.timeReport)
	mux.HandleFunc("GET /api/work/projects/{project}/dev-rules", m.getDevRules)
	mux.HandleFunc("PUT /api/work/projects/{project}/dev-rules", m.putDevRules)
	mux.HandleFunc("GET /api/work/projects/{project}/delivery", m.deliveryReport)
	mux.HandleFunc("GET /api/work/projects/{project}/development", m.development)
	mux.HandleFunc("GET /api/work/projects/{project}/branch-repositories", m.getBranchRepos)
	mux.HandleFunc("PUT /api/work/projects/{project}/branch-repositories", m.putBranchRepos)
	mux.HandleFunc("GET /api/work/issues/{issue}/branches", m.issueBranch)
	mux.HandleFunc("POST /api/work/issues/{issue}/branches", m.issueBranch)
	mux.HandleFunc("GET /api/work/projects/{project}/git-sources", m.listGitSources)
	mux.HandleFunc("GET /api/work/preferences", m.getPreferences)
	mux.HandleFunc("PUT /api/work/preferences", m.putPreferences)
	mux.HandleFunc("GET /api/work/marks", m.listMarks)
	mux.HandleFunc("POST /api/work/marks/{kind}/{id}/star", m.starItem)
	mux.HandleFunc("DELETE /api/work/marks/{kind}/{id}/star", m.unstarItem)
	mux.HandleFunc("POST /api/work/marks/{kind}/{id}/visit", m.visitItem)
	mux.HandleFunc("GET /api/work/filters", m.listFilters)
	mux.HandleFunc("POST /api/work/filters", m.createFilter)
	mux.HandleFunc("GET /api/work/filters/{id}", m.getFilter)
	mux.HandleFunc("PUT /api/work/filters/{id}", m.updateFilter)
	mux.HandleFunc("DELETE /api/work/filters/{id}", m.deleteFilter)
	mux.HandleFunc("PUT /api/work/filters/{id}/subscription", m.subscribe)
	mux.HandleFunc("DELETE /api/work/filters/{id}/subscription", m.unsubscribe)
	mux.HandleFunc("GET /api/work/dashboards", m.listDashboards)
	mux.HandleFunc("POST /api/work/dashboards", m.createDashboard)
	mux.HandleFunc("GET /api/work/dashboards/{id}", m.getDashboard)
	mux.HandleFunc("PUT /api/work/dashboards/{id}", m.updateDashboard)
	mux.HandleFunc("DELETE /api/work/dashboards/{id}", m.deleteDashboard)
	mux.HandleFunc("GET /api/work/dashboards/{id}/gadgets/{gadget}", m.gadget)
	mux.HandleFunc("GET /api/work/projects/{project}/outline", m.outline)
	mux.HandleFunc("GET /api/work/boards", m.listBoards)
	mux.HandleFunc("POST /api/work/boards", m.createBoard)
	mux.HandleFunc("GET /api/work/boards/{id}", m.getBoard)
	mux.HandleFunc("PUT /api/work/boards/{id}", m.updateBoard)
	mux.HandleFunc("GET /api/work/boards/{id}/cards", m.cards)
	mux.HandleFunc("POST /api/work/boards/{id}/move", m.moveCard)
	mux.HandleFunc("GET /api/work/boards/{id}/sprints", m.listSprints)
	mux.HandleFunc("POST /api/work/boards/{id}/sprints", m.createSprint)
	mux.HandleFunc("GET /api/work/boards/{id}/backlog", m.backlog)
	mux.HandleFunc("GET /api/work/boards/{id}/reports/{kind}", m.report)
	mux.HandleFunc("GET /api/work/sprints/{id}", m.getSprint)
	mux.HandleFunc("PUT /api/work/sprints/{id}", m.updateSprint)
	mux.HandleFunc("POST /api/work/sprints/{id}/start", m.startSprint)
	mux.HandleFunc("POST /api/work/sprints/{id}/complete", m.completeSprint)
	mux.HandleFunc("POST /api/work/sprints/{id}/issues", m.sprintIssues)
	mux.HandleFunc("PUT /api/work/sprints/{id}/retro", m.putRetro)
	mux.HandleFunc("POST /api/work/issues/{issue}/rank", m.rankIssue)
}

// tenantOf is the caller's tenant, which every query names.
func tenantOf(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

var (
	uuidPattern    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	projectKeyPat  = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	issueKeyPat    = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-([1-9][0-9]{0,11})$`)
	iconPattern    = regexp.MustCompile(`^[a-z-]{1,30}$`)
	labelPattern   = regexp.MustCompile(`^[\p{L}\p{N}_.:/+-]{1,50}$`)
	mentionPattern = regexp.MustCompile(`(?:^|[\s(])@([A-Za-z0-9_.@-]{1,64})`)
	refPattern     = regexp.MustCompile(`^[A-Za-z0-9_.:/@#+=-]{1,300}$`)
)

// errNotFound answers 404 for anything the caller may not see, so an issue
// they may not browse is indistinguishable from one that does not exist.
var errNotFound = errors.New("not found")

type httpError struct {
	status  int
	message string
}

func (e httpError) Error() string { return e.message }

func refuse(status int, message string) error { return httpError{status, message} }

// reportsPerMinute is how many reports a person may ask for a minute.
const reportsPerMinute = 30

// allow counts a person's request of a kind in the database (so every
// Core shares the count) and refuses past perMinute in a minute.
func (m *Module) allow(ctx context.Context, userID, kind string, perMinute int) error {
	// A demo limits its visitors itself, and its database is read-only.
	if platform.DatabaseReadOnly(ctx) {
		return nil
	}
	var n int
	if err := m.DB.QueryRow(ctx, `INSERT INTO work_rate(tenant_id,user_id,kind,window_start,count) VALUES($1,$2,$3,date_trunc('minute',now()),1)
 ON CONFLICT(tenant_id,user_id,kind) DO UPDATE SET count=CASE WHEN work_rate.window_start=date_trunc('minute',now()) THEN work_rate.count+1 ELSE 1 END,window_start=date_trunc('minute',now())
 RETURNING count`, tenantOf(ctx), userID, kind).Scan(&n); err != nil {
		return err
	}
	if n > perMinute {
		return refuse(429, "Too many requests; wait a minute and try again")
	}
	return nil
}

// fail answers an error from the helpers.
func fail(w http.ResponseWriter, err error, what string) {
	var he httpError
	switch {
	case errors.Is(err, errNotFound), errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, what+" not found")
	case errors.As(err, &he):
		platform.Error(w, he.status, he.message)
	case isUnique(err):
		platform.Error(w, 409, what+" already exists")
	default:
		slog.Error("work: request failed", "what", what, "error", err)
		platform.Error(w, 500, "Work could not complete the request")
	}
}

func isUnique(err error) bool {
	type coded interface{ SQLState() string }
	var c coded
	return errors.As(err, &c) && c.SQLState() == "23505"
}

// clean trims text and refuses control characters other than tabs and line
// breaks, and text longer than max runes.
func clean(s string, max int, what string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		return "", refuse(400, what+" is not valid text")
	}
	if utf8.RuneCountInString(s) > max {
		return "", refuse(400, what+" is too long")
	}
	for _, r := range s {
		if r < 32 && r != '\n' && r != '\t' && r != '\r' {
			return "", refuse(400, what+" holds a control character")
		}
	}
	return s, nil
}

// line is clean for one-line text: line breaks are refused too.
func line(s string, max int, what string) (string, error) {
	s, err := clean(s, max, what)
	if err == nil && strings.ContainsAny(s, "\r\n") {
		return "", refuse(400, what+" must be one line")
	}
	return s, err
}

// Cut keeps at most n characters of s, cutting on character boundaries
// (never inside a UTF-8 sequence); invalid bytes are dropped.
func Cut(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
