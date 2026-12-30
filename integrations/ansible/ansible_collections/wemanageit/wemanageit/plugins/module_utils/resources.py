# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.
"""What the resource modules manage."""

from __future__ import absolute_import, division, print_function

__metaclass__ = type

import json

RESOURCES = dict((r["name"], r) for r in json.loads(r'''
[
  {
    "name": "agent_key",
    "title": "Agent key",
    "doc": "An onboarding key that lets servers enroll with the agent. The key itself is returned once and kept in the state as a sensitive value: use short-lived keys with a use limit, and an encrypted state. Every change replaces the key; destroying it revokes the key, and enrolled servers stay.",
    "path": "/api/agent-keys",
    "input": "AgentKeyInput",
    "output": "AgentKey",
    "key": "name",
    "gone": "revoked",
    "immutable": true,
    "fields": [
      {"name": "name", "kind": "string", "required": true, "doc": "What the key is for."},
      {"name": "days", "kind": "int", "required": true, "inputOnly": true, "doc": "Days until it expires, 1 to 365."},
      {"name": "max_uses", "api": "maxUses", "kind": "int", "default": 1, "doc": "How many servers it may enroll; 0 is no limit."},
      {"name": "tags", "kind": "strings", "doc": "Tags its servers get."},
      {"name": "auto_approve", "api": "autoApprove", "kind": "bool", "default": false, "doc": "Let its servers receive work at once, without approval."},
      {"name": "server_name", "api": "serverName", "kind": "string", "doc": "The only server name it enrolls. Needs max_uses 1."},
      {"name": "server_kind", "api": "serverKind", "kind": "string", "choices": ["docker", "kubernetes"], "doc": "The only kind it enrolls."},
      {"name": "uptime", "kind": "bool", "default": false, "doc": "Make its servers uptime vantage points."},
      {"name": "for_tenant", "api": "forTenant", "kind": "int", "default": 0, "doc": "The number of the tenant its servers belong to, for good; 0 is the platform."}
    ],
    "returns": {"name": "key", "doc": "The key, returned once when it is created."}
  },
  {
    "name": "flow",
    "title": "Flow",
    "doc": "A Flow with its steps. Values of Credentials are never part of a Flow: it refers to them by ID.",
    "path": "/api/flows",
    "read": "item",
    "input": "FlowInput",
    "output": "Flow",
    "ignore": ["note"],
    "key": "name",
    "deleteVersion": true,
    "fields": [
      {"name": "name", "kind": "string", "required": true, "doc": "The Flow's name."},
      {"name": "description", "kind": "string", "doc": "What it does."},
      {"name": "workspace_id", "api": "workspaceId", "kind": "string", "computed": true, "replace": true, "doc": "Its workspace; the default workspace if left out."},
      {"name": "kind", "kind": "string", "default": "graph", "doc": "graph, or openflow for a list of steps."},
      {"name": "graph", "kind": "json", "shape": "dict", "doc": "Nodes and edges of a graph Flow, as Export writes them."},
      {"name": "definition", "kind": "json", "shape": "dict", "doc": "The steps of an openflow Flow."}
    ]
  },
  {
    "name": "alert_rule",
    "title": "Alert rule",
    "doc": "A rule that evaluates metric or log queries and raises alerts, or records a metric.",
    "path": "/api/observe/rules",
    "read": "item",
    "id": "uid",
    "input": "ObserveRuleInput",
    "output": "ObserveRule",
    "ignore": ["dashboardUid", "panelId"],
    "key": "title",
    "fields": [
      {"name": "title", "kind": "string", "required": true, "doc": "The rule's title."},
      {"name": "kind", "kind": "string", "default": "alert", "choices": ["alert", "record"], "doc": "alert or record."},
      {"name": "group", "kind": "json", "shape": "dict", "required": true, "doc": "The evaluation group: name and intervalSeconds."},
      {"name": "queries", "kind": "json", "shape": "list", "required": true, "doc": "The queries and expressions, each with a refId."},
      {"name": "condition", "kind": "string", "computed": true, "doc": "The refId that decides; the last query if left out."},
      {"name": "condition_mode", "api": "conditionMode", "kind": "string", "doc": "presence raises whenever a series exists."},
      {"name": "for", "kind": "string", "shape": "duration", "default": "0s", "doc": "How long it must hold before it raises, such as 5m."},
      {"name": "keep_firing_for", "api": "keepFiringFor", "kind": "string", "shape": "duration", "default": "0s", "doc": "How long it keeps firing after it stops holding, such as 10m."},
      {"name": "no_data_state", "api": "noDataState", "kind": "string", "default": "NoData", "doc": "NoData, Alerting, OK or KeepLast."},
      {"name": "exec_error_state", "api": "execErrState", "kind": "string", "default": "Error", "doc": "Error, Alerting, OK or KeepLast."},
      {"name": "labels", "kind": "json", "shape": "dict", "doc": "Labels of its alerts, which Alerters can match."},
      {"name": "annotations", "kind": "json", "shape": "dict", "doc": "Texts of its alerts, such as summary."},
      {"name": "record", "kind": "json", "shape": "dict", "doc": "For a record rule: metric and from."},
      {"name": "mute_windows", "api": "muteWindows", "kind": "strings", "doc": "IDs of windows in which it stays quiet."},
      {"name": "paused", "kind": "bool", "default": false, "doc": "Stop evaluating it."}
    ]
  },
  {
    "name": "alerter",
    "title": "Alerter",
    "doc": "Where alerts are sent. The destination can hold secrets, so it is write-only.",
    "path": "/api/alerters",
    "input": "AlerterInput",
    "output": "Alerter",
    "ignore": ["configured", "lastError", "lastSent"],
    "key": "name",
    "fields": [
      {"name": "name", "kind": "string", "required": true, "doc": "A unique name."},
      {"name": "kind", "kind": "string", "required": true, "doc": "Such as slack, discord, email, ntfy or webhook."},
      {"name": "destination", "kind": "json", "shape": "dict", "required": true, "secret": true, "doc": "The kind's settings, such as url."},
      {"name": "enabled", "kind": "bool", "default": true, "doc": "Whether it sends."},
      {"name": "min_level", "api": "minLevel", "kind": "string", "default": "warning", "choices": ["info", "warning", "critical"], "doc": "The lowest level it sends."},
      {"name": "types", "kind": "strings", "doc": "Alert types it sends; all if left out."},
      {"name": "allow", "kind": "json", "shape": "list", "doc": "Only alerts about these: objects with kind and id."},
      {"name": "block", "kind": "json", "shape": "list", "doc": "No alerts about these."},
      {"name": "send_resolved", "api": "sendResolved", "kind": "bool", "default": true, "doc": "Also tell when an alert is over."},
      {"name": "uptime_default", "api": "uptimeDefault", "kind": "bool", "default": false, "doc": "Tick it on new uptime monitors."},
      {"name": "ai_digests", "api": "aiDigests", "kind": "bool", "default": false, "doc": "Let people send their AI digests through it."},
      {"name": "technical_details", "api": "technicalDetails", "kind": "bool", "computed": true, "doc": "Put errors, addresses, server names and links into uptime messages. Left out, chat channels get plain messages that customers can read."}
    ]
  },
  {
    "name": "monitor",
    "title": "Uptime monitor",
    "doc": "An uptime monitor of any type, journeys included. Put passwords, tokens, headers and bodies in secret_spec, never in spec.",
    "path": "/api/uptime/monitors",
    "read": "item",
    "input": "UptimeMonitorInput",
    "output": "UptimeMonitor",
    "ignore": ["clearSecrets", "weight"],
    "key": "name",
    "fields": [
      {"name": "name", "kind": "string", "required": true, "doc": "The monitor's name."},
      {"name": "type", "kind": "string", "required": true, "doc": "Such as http, port, ping, dns, journey or group."},
      {"name": "spec", "kind": "json", "shape": "dict", "hidden": "secrets", "doc": "The type's settings, such as url."},
      {"name": "secret_spec", "api": "spec", "merge": true, "kind": "json", "shape": "dict", "secret": true, "doc": "Settings merged into spec that are secret, such as headers or auth."},
      {"name": "description", "kind": "string", "doc": "A note."},
      {"name": "interval_seconds", "api": "intervalSeconds", "kind": "int", "default": 60, "doc": "Seconds between checks."},
      {"name": "retry_interval_seconds", "api": "retryIntervalSeconds", "kind": "int", "default": 60, "doc": "Seconds between retries."},
      {"name": "max_retries", "api": "maxRetries", "kind": "int", "default": 1, "doc": "Failures in a row before it is down."},
      {"name": "resend_every", "api": "resendEvery", "kind": "int", "default": 0, "doc": "Remind after this many failed checks; 0 notifies once."},
      {"name": "active", "kind": "bool", "default": true, "doc": "false pauses it."},
      {"name": "parent_id", "api": "parentId", "kind": "string", "doc": "The group it belongs to."},
      {"name": "proxy_id", "api": "proxyId", "kind": "string", "doc": "The proxy it uses."},
      {"name": "alerters", "kind": "strings", "doc": "IDs of the Alerters it tells."},
      {"name": "tags", "kind": "json", "shape": "list", "doc": "Its tags: objects with id and value."},
      {"name": "resource", "kind": "json", "shape": "dict", "doc": "For types that watch something WeManageIt runs: kind and id."},
      {"name": "vantage", "kind": "json", "shape": "dict", "computed": true, "doc": "Where it is checked from: where, agents, any, tag and quorum."},
      {"name": "cert_expiry", "api": "certExpiry", "kind": "bool", "default": true, "doc": "Warn before its certificate expires."},
      {"name": "domain_expiry", "api": "domainExpiry", "kind": "bool", "default": false, "doc": "Warn before its domain expires."}
    ]
  },
  {
    "name": "status_page",
    "title": "Status page",
    "doc": "A status page with its groups of monitors.",
    "path": "/api/uptime/pages",
    "read": "item",
    "input": "StatusPageInput",
    "output": "StatusPage",
    "ignore": ["logo"],
    "key": "slug",
    "fields": [
      {"name": "slug", "kind": "string", "required": true, "doc": "Its address below /status/."},
      {"name": "title", "kind": "string", "required": true, "doc": "The title visitors see."},
      {"name": "name", "kind": "string", "computed": true, "doc": "Its name inside WeManageIt; the title if left out."},
      {"name": "description", "kind": "string", "doc": "A text below the title."},
      {"name": "footer", "kind": "string", "doc": "A text at the bottom."},
      {"name": "theme", "kind": "string", "computed": true, "doc": "auto, light or dark."},
      {"name": "published", "kind": "bool", "default": false, "doc": "Show it to visitors."},
      {"name": "options", "kind": "json", "shape": "dict", "computed": true, "doc": "What it shows, as the API names it."},
      {"name": "css", "kind": "string", "doc": "Extra CSS."},
      {"name": "groups", "kind": "json", "shape": "list", "doc": "Groups with name and monitors, each with a monitorId."}
    ]
  },
  {
    "name": "tenant",
    "title": "Tenant",
    "doc": "A tenant's record. Destroying it only forgets it here: suspending, archiving and deleting a tenant and its data are done in WeManageIt.",
    "path": "/api/tenants",
    "read": "item",
    "input": "TenantInput",
    "output": "TenantRecord",
    "ignore": ["ownerInvitation", "invitationDays"],
    "key": "slug",
    "unwrap": "tenant",
    "delete": "none",
    "fields": [
      {"name": "slug", "kind": "string", "required": true, "replace": true, "doc": "Its short name, which never changes."},
      {"name": "name", "kind": "string", "required": true, "doc": "Its name."},
      {"name": "owner_contact", "api": "ownerContact", "kind": "string", "doc": "Whom to reach."},
      {"name": "external_ref", "api": "externalRef", "kind": "string", "doc": "Its ID in another system."}
    ]
  },
  {
    "name": "tenant_quota",
    "title": "Tenant quota",
    "doc": "A tenant's plan and its own limits. Destroying it removes both, so the tenant falls back to the defaults.",
    "path": "/api/tenants/{id}/quota",
    "single": "tenant_id",
    "input": "TenantQuotaInput",
    "output": "TenantQuota",
    "delete": "reset",
    "fields": [
      {"name": "tenant_id", "kind": "string", "required": true, "replace": true, "path": true, "doc": "The tenant's ID."},
      {"name": "plan_id", "api": "planId", "kind": "int", "doc": "The ID of its plan."},
      {"name": "overrides", "kind": "json", "shape": "dict", "doc": "Limits that differ from the plan: for each kind, such as servers, a soft (warning) and a hard limit."}
    ]
  },
  {
    "name": "plugin_connection",
    "title": "Plugin connection",
    "doc": "The settings of an installed plugin. Every value is write-only. Destroying it only forgets it here: the plugin keeps its settings until it is removed.",
    "path": "/api/plugins/{id}/connection",
    "item": "/api/plugins/{id}",
    "single": "plugin_id",
    "version": "revision",
    "input": "PluginConnectionInput",
    "output": "Plugin",
    "ignore": ["confirmed"],
    "delete": "none",
    "fields": [
      {"name": "plugin_id", "kind": "string", "required": true, "replace": true, "path": true, "doc": "The installed plugin's ID."},
      {"name": "values", "kind": "json", "shape": "dict", "required": true, "secret": true, "doc": "The plugin's fields by ID, each a string."}
    ]
  },
  {
    "name": "section_policy",
    "title": "Section settings",
    "doc": "Which sections the instance, a group or a person sees. It manages only the sections it names; destroying it leaves those to each person's choice.",
    "path": "/api/sections/policies",
    "special": "sections",
    "input": "SectionPolicyInput",
    "output": "SectionPolicies",
    "fields": [
      {"name": "scope", "kind": "string", "required": true, "replace": true, "choices": ["instance", "group", "user"], "doc": "instance, group or user."},
      {"name": "scope_id", "api": "scopeId", "kind": "string", "replace": true, "doc": "The group's or person's ID."},
      {"name": "modes", "kind": "json", "shape": "dict", "required": true, "doc": "Section keys with shown, hidden or choice."}
    ]
  },
  {
    "name": "shared_variable",
    "title": "Shared Configuration variable",
    "doc": "A variable of Shared Configuration that stacks can use. Give a secret through secret_value, which never reaches the state.",
    "path": "/api/shared-values/{id}",
    "list": "/api/shared-values",
    "id": "name",
    "single": "name",
    "input": "StackValueInput",
    "output": "StackValue",
    "deleteVersion": true,
    "fields": [
      {"name": "name", "kind": "string", "required": true, "replace": true, "path": true, "doc": "The variable's name."},
      {"name": "value", "kind": "string", "doc": "A value anyone who may read the settings can see, or a bao:// reference."},
      {"name": "secret_value", "api": "value", "kind": "string", "secret": true, "doc": "A secret value. Set secret to true with it."},
      {"name": "secret", "kind": "bool", "default": false, "doc": "Never show the value again."},
      {"name": "reference", "kind": "bool", "default": false, "doc": "The value is a bao:// reference."}
    ]
  },
  {
    "name": "group",
    "title": "Group",
    "doc": "A group of people and service accounts. Needs the key of a service account that manages access. Groups that grant administrator are changed in WeManageIt only, and so are the members a sign-in provider or SCIM adds.",
    "since": "0.3.0",
    "path": "/api/iam/groups",
    "input": "GroupInput",
    "output": "Group",
    "key": "name",
    "fields": [
      {"name": "name", "kind": "string", "required": true, "doc": "Its name, unique in WeManageIt."},
      {"name": "description", "kind": "string", "doc": "What it is for."},
      {"name": "role", "kind": "string", "choices": ["viewer", "operator"], "doc": "Raises its members to at least this role, up to the role of the key's service account. Left out, it grants no role."},
      {"name": "managers", "kind": "strings", "part": "id", "doc": "The IDs of accounts that may change its members, up to 20."}
    ]
  },
  {
    "name": "group_member",
    "title": "Group member",
    "doc": "One person or service account in a group. Needs the key of a service account that manages access, which holds everything the group gives.",
    "since": "0.3.0",
    "path": "/api/iam/groups/{group_id}/members/{user_id}",
    "link": {"method": "PUT", "list": "/api/iam/groups/{group_id}/members", "match": "userId"},
    "output": "GroupMember",
    "immutable": true,
    "fields": [
      {"name": "group_id", "kind": "string", "required": true, "path": true, "doc": "The group's ID."},
      {"name": "user_id", "kind": "string", "required": true, "path": true, "doc": "The account's ID."}
    ]
  },
  {
    "name": "permission",
    "title": "Permission",
    "doc": "What a person, service account or group may do with one resource, or every resource of a kind. Needs the key of a service account that manages access, which holds the permission itself. Permissions with an expiry are granted in WeManageIt.",
    "since": "0.3.0",
    "path": "/api/iam/permissions",
    "input": "PermissionInput",
    "output": "Permission",
    "ignore": ["expiresAt"],
    "keys": ["principal", "kind", "target"],
    "immutable": true,
    "fields": [
      {"name": "principal", "kind": "string", "required": true, "doc": "Who gets it: user:<ID> or group:<ID>."},
      {"name": "kind", "kind": "string", "required": true, "doc": "The kind of resource, such as server or stack."},
      {"name": "target", "kind": "string", "required": true, "doc": "The resource's ID, * for every one, or re: and a regular expression for its name or ID."},
      {"name": "level", "kind": "string", "required": true, "choices": ["read", "execute", "write"], "doc": "How much it allows."},
      {"name": "specific", "kind": "strings", "doc": "Specific permissions the kind supports, such as logs or terminal."},
      {"name": "note", "kind": "string", "doc": "Why it is given."}
    ]
  },
  {
    "name": "role_template",
    "title": "Role template",
    "doc": "Rights and permissions given together. Needs the key of a service account that manages access, which holds all of them itself. Built-in templates, and those with identity administration or the authentication policy, are not changed from here.",
    "since": "0.3.0",
    "path": "/api/iam/roles",
    "input": "RoleTemplateInput",
    "output": "RoleTemplate",
    "key": "name",
    "fields": [
      {"name": "name", "kind": "string", "required": true, "doc": "Its name, unique in WeManageIt."},
      {"name": "description", "kind": "string", "doc": "What it is for."},
      {"name": "rights", "kind": "strings", "doc": "Rights from the catalog, such as backup.operate."},
      {"name": "permissions", "kind": "json", "shape": "list", "doc": "Up to 50 permissions, each with kind, target, level and specific."}
    ]
  },
  {
    "name": "role_assignment",
    "title": "Role assignment",
    "doc": "A role template given to a person, service account or group. Needs the key of a service account that manages access, which holds everything the template gives. Assignments with an expiry are made in WeManageIt.",
    "since": "0.3.0",
    "path": "/api/iam/roles/{role_id}/assignments/{principal}",
    "link": {"method": "POST", "path": "/api/iam/roles/{role_id}/assignments", "list": "/api/iam/roles", "in": "assignments", "match": "principal"},
    "input": "AssignmentInput",
    "output": "RoleAssignment",
    "ignore": ["expiresAt"],
    "immutable": true,
    "fields": [
      {"name": "role_id", "kind": "string", "required": true, "path": true, "doc": "The role template's ID."},
      {"name": "principal", "kind": "string", "required": true, "doc": "Who gets it: user:<ID> or group:<ID>."}
    ]
  }
]
'''))
