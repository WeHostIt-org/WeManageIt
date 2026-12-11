# Multi-Tenancy: Design and Phase TN1

This is the engineering record for multi-tenancy: how access works today, which data belongs to whom, and what phase TN1 put in place. TN1 changes nothing anyone can see. A single-tenant installation behaves exactly as before; every row it has belongs to the **platform tenant** (ID 1).

The work is split into phases. TN1 (this branch) is the inventory, the scoping foundation and the migration. TN2 adds tenant administration and membership, TN3 scopes every module's queries and turns on enforcement table by table, TN4 covers identity per tenant, and TN5 the remaining stores (telemetry, plugins, search). Owner decisions that shape them are listed under [Decisions](#decisions).

## How access works today

Everything below is enforced by Core on every request, before a module runs ([Permissions](PERMISSIONS.md)).

- **Roles.** Every account has an instance role: viewer, operator or administrator. Super administrators are administrators who alone can make administrators and hand out identity administration and the authentication policy.
- **Groups.** Groups hold people (manual, provider-mapped or SCIM memberships) and may carry a role, permissions and role templates. **Everyone** holds the default permissions.
- **Rights** grant features (43 today, listed under [Rights](#rights)). Eight are separated from administration when duties are separated.
- **Resource permissions** give a person or group read, execute or write on one resource, every resource of a kind, or a name pattern, with specific permissions (logs, inspect, processes, terminal, attach) on servers, stacks and Swarms. In **resource mode** they are the boundary for people who are not administrators; **transparent mode** lets everyone read.
- **Applies To** names who a setting is for: Sections policies apply to Everyone, a group or a person; Runbooks apply to Servers, Stacks, assets, tags, alert types and Alerters.
- **Resource visibility.** Lists, the resource catalog and search are filtered to what the person may read in resource mode; workspaces (Automation) have their own members, groups and permissions ([Automation workspaces](API.md#automation-workspaces)).
- **API keys** act as their user with an optional scope list; Action run tokens, service accounts, trusted token issuers and CI/CD workload federation are further callers, all held to the same decision.
- **MCP keys** are API keys used on `/api/mcp`: an administrator key reaches every tool, a workspace member's key the member tools of one workspace; Flow runs call it in-process as their owner ([MCP](MCP.md)).
- **Sections** hide workspaces and pages. They are a preference, never a permission ([Sidebar and sections](SECTIONS.md)).
- **Approvals** pause durable workflows and Flows until named people or groups answer ([Approvals](APPROVALS.md)).

None of this knows about tenants yet. In TN1 there is one tenant, so every check above is also the tenant check.

## Table inventory

Generated from the schema a full Core creates (591 tables in its schema, PostgreSQL 18) and kept in [`internal/tenancy/registry.go`](../internal/tenancy/registry.go). `TestTenancyInventory` builds Core and fails when a table is missing from the registry or the registry names a table Core no longer creates, so a new table must be classified in the same change.

| Class | Count | Meaning |
| --- | --- | --- |
| Platform-global | 85 | The installation's own state: Core's settings singletons, people and their sign-in factors, sessions, Core's TLS and agent PKI, workers, plugins and their store, service logs, migrations and the tenancy tables themselves. No `tenant_id`. |
| Tenant-owned | 479 | Everything a customer creates or that is about what they own: servers, stacks, builds, Automation, Flows, jobs, backups, vulnerabilities, compliance results, incidents, notifications, Observe configuration, inventory, costs, detection rules and hits, file integrity baselines and changes, configuration assessment choices and scores, saved hunting queries, secret findings and sent security reports, the audit trail, groups and permissions. `tenant_id bigint NOT NULL DEFAULT 1`. |
| Shared-readable | 10 | Reference data the platform maintains and every tenant reads: `ai_prices`, `app_templates`, `compliance_benchmarks`, `compliance_check_controls`, `compliance_checks`, `compliance_controls`, `compliance_frameworks`, `cost_rates`, `sec_geoip`, `vuln_intel`. Tenants read the platform's rows and their own, and change only their own. |
| Not adopted yet | 4 | Classified tenant-owned, but left without `tenant_id` for a reason (below). |
| To adopt on rebase | 13 | Tables other branches add: `quick_access`, `quick_access_seeded`, `quick_access_defaults` (tenant-owned per person; adopt with the branch), `change_ical_tokens`, the Observe tables `obs_ingest_sources`, `obs_saved_queries`, `obs_saved_query_shares`, `dashboard_playlists`, `obs_public_dashboards`, `obs_time_intervals` and `obs_notification_policies`, and `database_instances` and `database_settings` (all tenant-owned). They are in the registry as pending, so the branch that adds them only needs a rebase. |

Not adopted, and why:

- `aci_connections`: its `tenant_id` column already holds the Azure tenant (text). Rename it to `azure_tenant_id` first (TN5). `tenancy.Own` refuses a `tenant_id` column of another type.
- `search_docs`, `search_blind`, `search_plugin_docs`: derived search indexes, rebuilt from their source rows and left out of snapshots. Search is scoped in TN3.

Outside Core's schema, Observe's telemetry store (`internal/telemetry/pgstore`, its own schema, partitioned) already carries a `tenant` text column per series; tying it to tenants is TN5.

<details><summary>Full lists</summary>

**Platform-global (85):** `action_dependency_settings`, `addon_valkey`, `agent_anchor_loads`, `agent_ca`, `agent_nonces`, `agent_trust`, `agent_trust_anchors`, `audit_destinations`, `audit_settings`, `auth_challenges`, `auth_devices`, `auth_directory_users`, `auth_failures`, `auth_identities`, `auth_logout_tokens`, `auth_mail`, `auth_passkeys`, `auth_password_resets`, `auth_policy_history`, `auth_recovery`, `auth_released_identities`, `auth_saml_assertions`, `auth_settings`, `auth_totp`, `backup_gate_settings`, `backup_queue_settings`, `backup_settings`, `compliance_settings`, `contact_methods`, `core_acme`, `core_acme_cache`, `core_key_check`, `core_replicas`, `core_tls`, `cost_settings`, `crowdsec_settings`, `fail2ban_settings`, `file_page_settings`, `file_protocols`, `file_settings`, `health_acks`, `host_package_settings`, `iam_settings`, `image_update_settings`, `incident_settings`, `inventory_settings`, `module_migrations`, `monitoring_settings`, `notification_rules`, `notify_settings`, `obs_settings`, `openbao_installations`, `plugin_catalogs`, `plugin_secrets`, `plugin_store`, `plugin_uploads`, `plugins`, `proxmox_update_settings`, `queue_samples`, `search_outbox`, `search_state`, `secret_backends`, `section_policies`, `service_logs`, `sessions`, `settings`, `stepca_revocations`, `stepca_state`, `telemetry_settings`, `tenancy_settings`, `tenancy_tables`, `tenant_members`, `tenants`, `terminal_settings`, `uptime_settings`, `user_notification_settings`, `users`, `version_settings`, `version_upgrades`, `vuln_settings`, `website_settings`, `webview_settings`, `worker_events`, `worker_groups`, `workers`

**Tenant-owned (479):** `action_codebases`, `action_dep_caches`, `action_dependency_sets`, `action_host_runs`, `action_host_targets`, `action_host_waivers`, `action_locks`, `action_results`, `action_tokens`, `action_versions`, `actions`, `agent_certificates`, `agent_keys`, `agents`, `ai_limits`, `ai_usage`, `ai_usage_alerts`, `ai_vector_chunks`, `ai_vector_stores`, `alert_attachments`, `alert_deliveries`, `alerters`, `alerts`, `app_build_files`, `app_builds`, `app_catalogs`, `app_deployments`, `approval_secrets`, `approvals`, `apps`, `asset_runbooks`, `audit`, `auth_api_keys`, `auth_elevations`, `auth_grants`, `auth_invitations`, `auth_jwt_issuers`, `auth_jwt_revocations`, `auth_jwt_used`, `auth_mapping_versions`, `auth_migrations`, `auth_offboardings`, `auth_providers`, `auth_review_items`, `auth_reviews`, `auth_role_mappings`, `auth_scim_connectors`, `auth_scim_users`, `backup_download_tickets`, `backup_healthchecks`, `backup_holds`, `backup_key_reveals`, `backup_limits`, `backup_policies`, `backup_policy_repositories`, `backup_recovery_plans`, `backup_repositories`, `backup_repository_keys`, `backup_restore_plans`, `backup_restore_tests`, `backup_runs`, `backup_snapshots`, `backup_waits`, `builder_instances`, `builder_leases`, `builders`, `builds`, `change_events`, `change_freezes`, `change_overrides`, `change_requests`, `checkouts`, `ci_runs`, `ci_tests`, `compliance_admissions`, `compliance_assignments`, `compliance_baselines`, `compliance_drift`, `compliance_endpoints`, `compliance_events`, `compliance_facts`, `compliance_findings`, `compliance_manual`, `compliance_plans`, `compliance_policies`, `compliance_policy_versions`, `compliance_reports`, `compliance_results`, `compliance_scans`, `compliance_scores`, `compliance_stack_checks`, `compliance_waivers`, `connection_resources`, `cost_assignments`, `cost_budget_months`, `cost_budgets`, `cost_capacity_daily`, `cost_lines`, `cost_manual`, `cost_sources`, `cost_usage_daily`, `credential_oauth_states`, `credential_state`, `crowdsec_alerts`, `crowdsec_allowlists`, `crowdsec_bouncers`, `crowdsec_buckets`, `crowdsec_counts`, `crowdsec_decisions`, `crowdsec_events`, `crowdsec_hub`, `crowdsec_lapis`, `crowdsec_machines`, `crowdsec_requests`, `crowdsec_servers`, `dashboard_folder_permissions`, `dashboard_folders`, `dashboard_library_panels`, `dashboard_preferences`, `dashboard_versions`, `dashboards`, `datatable_assets`, `delivery_settings`, `environments`, `escalation_policies`, `escalation_steps`, `event_trigger_events`, `event_triggers`, `fail2ban_bans`, `fail2ban_counts`, `fail2ban_events`, `fail2ban_jails`, `fail2ban_requests`, `fail2ban_servers`, `file_access_secrets`, `file_connections`, `file_connectors`, `file_share_grants`, `file_share_links`, `file_share_pending`, `file_shares`, `file_transfer_jobs`, `file_transfers`, `file_upload_parts`, `fim_baselines`, `fim_changes`, `fim_hosts`, `fleet_deployment_targets`, `fleet_deployments`, `fleet_device_variables`, `fleet_edge_jobs`, `fleet_edge_run_targets`, `fleet_edge_runs`, `fleet_group_access`, `fleet_groups`, `fleet_policies`, `flow_agent_state`, `flow_ai_messages`, `flow_binary_blobs`, `flow_binary_files`, `flow_binary_refs`, `flow_eval_cases`, `flow_eval_results`, `flow_eval_runs`, `flow_evaluations`, `flow_insights`, `flow_listeners`, `flow_node_ops`, `flow_node_runs`, `flow_plugin_hooks`, `flow_plugin_polls`, `flow_responses`, `flow_runs`, `flow_step_cache`, `flow_templates`, `flow_versions`, `flow_waits`, `flows`, `fw_active_response_rules`, `fw_active_responses`, `fw_cloudflare`, `fw_cloudflare_actions`, `fw_cloudflare_dns`, `fw_cloudflare_rules`, `fw_cloudflare_zones`, `fw_collect`, `fw_exposure_expected`, `fw_exposure_hosts`, `fw_flow_destinations`, `fw_hosts`, `fw_hunts`, `fw_ids_changes`, `fw_ids_hosts`, `fw_ids_rulesets`, `fw_ids_servers`, `fw_ip_notes`, `fw_proxy_hosts`, `fw_proxy_minutes`, `fw_proxy_top`, `fw_report_runs`, `fw_report_schedules`, `fw_rule_applications`, `fw_ruleset_servers`, `fw_rulesets`, `fw_scan_results`, `fw_scans`, `fw_threat_entries`, `fw_threat_feeds`, `fw_threat_matches`, `fw_traffic_hosts`, `git_accounts`, `git_deliveries`, `git_repositories`, `git_stack_deliveries`, `gitops_automations`, `gitops_resources`, `gitops_syncs`, `host_file_changes`, `host_management`, `host_metrics`, `host_metrics_live`, `host_package_plans`, `host_package_runs`, `host_update_checks`, `http_route_deliveries`, `http_route_files`, `http_route_listens`, `http_routes`, `hunt_queries`, `iam_group_members`, `iam_groups`, `iam_permissions`, `iam_role_assignments`, `iam_roles`, `image_update_decisions`, `image_update_events`, `image_update_policies`, `image_update_status`, `imports`, `incident_action_items`, `incident_asset_settings`, `incident_contact_tests`, `incident_events`, `incident_inbound`, `incident_integrations`, `incident_links`, `incident_pages`, `incident_paging_providers`, `incident_proposals`, `incident_resources`, `incident_responders`, `incident_reviews`, `incident_rules`, `incident_signal_queue`, `incident_signals`, `incident_source_seen`, `incidents`, `inventory_assets`, `inventory_attributes`, `inventory_changes`, `inventory_edges`, `inventory_identifiers`, `inventory_matches`, `inventory_projects`, `inventory_sources`, `inventory_views`, `item_versions`, `job_leases`, `job_masks`, `jobs`, `kube_access`, `kube_gatekeeper`, `kube_git_syncs`, `kube_helm_repos`, `kube_helm_sources`, `kube_metrics`, `kube_omni`, `kube_omni_clusters`, `kube_policies`, `kube_policy_runs`, `kube_prometheus`, `kube_protection_plans`, `kube_protection_runs`, `kube_settings`, `kube_webhooks`, `monitoring_alerts`, `monitoring_targets`, `monitoring_thresholds`, `notify_audience_members`, `notify_audiences`, `notify_digests`, `notify_event_types`, `notify_events`, `notify_held`, `notify_preferences`, `notify_quiet_hours`, `notify_routes`, `notify_runs`, `notify_seen`, `notify_source_rejects`, `notify_source_samples`, `notify_sources`, `notify_subscribers`, `notify_templates`, `notify_unsubscribes`, `obs_agent_logs`, `obs_annotations`, `obs_correlations`, `obs_datasource_access`, `obs_datasources`, `obs_ingest_tokens`, `obs_migrations`, `obs_profile_targets`, `obs_query_history`, `obs_reports`, `obs_rule_groups`, `obs_rule_history`, `obs_rule_state`, `obs_rules`, `obs_scrape_jobs`, `obs_silences`, `obs_slos`, `obs_snapshots`, `oncall_layers`, `oncall_overrides`, `oncall_schedules`, `pipeline_model_runs`, `pipeline_model_state`, `pipeline_partitions`, `pipeline_runs`, `pipeline_snapshots`, `pipelines`, `plugin_approval_requests`, `plugin_connection_links`, `plugin_connections`, `plugin_environments`, `plugin_event_sources`, `plugin_events`, `plugin_hook_keys`, `plugin_imports`, `plugin_schedule_runs`, `plugin_scopes`, `plugin_sessions`, `plugin_tokens`, `plugin_workspaces`, `procedure_deliveries`, `procedures`, `promotions`, `proxmox_backups`, `proxmox_integrations`, `proxmox_operations`, `proxmox_update_plans`, `proxmox_update_runs`, `registries`, `remote_instances`, `resource_metadata`, `resource_types`, `run_links`, `runbook_links`, `runbook_run_attempts`, `runbook_run_steps`, `runbook_runs`, `runbook_versions`, `runbooks`, `schedule_occurrences`, `schedules`, `search_prefs`, `search_recent`, `search_saved`, `sec_assess_history`, `sec_assess_hosts`, `sec_case_items`, `sec_cases`, `sec_detections`, `sec_dns_anomalies`, `sec_dns_names`, `sec_event_hours`, `sec_events`, `sec_exposure_findings`, `sec_flows`, `sec_flows_hourly`, `sec_ids_alerts`, `sec_ids_packets`, `sec_ids_records`, `sec_reports`, `sec_rule_seen`, `sec_rule_versions`, `sec_rules`, `sec_secret_findings`, `sec_suppressions`, `sec_tls_fingerprints`, `share_users`, `software_artifacts`, `software_components`, `ssh_hosts`, `ssh_login_rules`, `ssh_servers`, `stack_deployments`, `stack_image_pulls`, `stack_values`, `stacks`, `storage_assets`, `swarm_managers`, `swarm_stacks`, `swarms`, `teleport_connections`, `teleport_event_cursor`, `teleport_nodes`, `teleport_requests`, `teleport_rules`, `teleport_sessions`, `uptime_agent_requests`, `uptime_agents`, `uptime_assets`, `uptime_beats`, `uptime_docker_hosts`, `uptime_domains`, `uptime_imports`, `uptime_incident_updates`, `uptime_incidents`, `uptime_maintenance`, `uptime_monitor_tags`, `uptime_monitors`, `uptime_page_designs`, `uptime_page_drafts`, `uptime_page_groups`, `uptime_page_monitors`, `uptime_pages`, `uptime_proxies`, `uptime_state`, `uptime_stats`, `uptime_tags`, `uptime_watchers`, `user_notifications`, `vuln_artifacts`, `vuln_candidate_findings`, `vuln_candidates`, `vuln_changes`, `vuln_coverage`, `vuln_drafts`, `vuln_events`, `vuln_exceptions`, `vuln_findings`, `vuln_full_scans`, `vuln_gate_decisions`, `vuln_links`, `vuln_plans`, `vuln_reports`, `vuln_runs`, `vuln_scans`, `webhook_deliveries`, `webhook_tokens`, `webhook_triggers`, `website_draft_assets`, `website_drafts`, `website_extractions`, `website_members`, `website_previews`, `website_releases`, `website_reports`, `website_sites`, `webview_addresses`, `webview_boards`, `workflow_outputs`, `workflow_runs`, `workflow_tasks`, `workspace_datatables`, `workspace_error_handlers`, `workspace_error_runs`, `workspace_folders`, `workspace_forks`, `workspace_groups`, `workspace_invitations`, `workspace_keys`, `workspace_members`, `workspace_permissions`, `workspace_storage`, `workspace_trash`, `workspaces`

</details>

Classification notes. Servers (`environments`, `agents`) are tenant-owned even though nodes are shared by default: a shared node is a platform row that tenants are given access to, decided in TN3. Users are platform-global (one person may belong to several tenants through `tenant_members`); their groups, permissions and API keys are tenant-owned. Settings singletons stay platform-global; per-tenant overrides, where needed, come as new tables. Dynamic tables that plugins, Data Tables and Pipelines create at run time are not in Core's registry and are not adopted (TN5).

## Rights

Every right is flagged in [`internal/modules/auth/tenancyscope.go`](../internal/modules/auth/tenancyscope.go). `TestRightScopes` fails when a new right has no flag. **Platform-only** rights act on the whole installation and stay with the platform tenant's people; **tenant-safe** rights act on data a tenant owns and, once queries are scoped (TN3), reach only that tenant's rows. When in doubt a right is platform-only.

| Right | Scope | Why |
| --- | --- | --- |
| `identity.admin` | Platform-only | Providers, mappings and every user. TN2 adds a separate right for a tenant's own members |
| `infrastructure.admin` | Platform-only | Nodes are shared by default |
| `servers.create` | Platform-only | Enrollment keys and clusters are installation-wide |
| `files.share` | Platform-only | Shares folders and disks of shared servers |
| `audit.read` | Platform-only | Includes service logs, which are platform-wide |
| `workers.manage` | Platform-only | Workers run every tenant's executions |
| `observability.admin` | Platform-only | Data sources, ingest tokens and telemetry storage are installation-wide |
| `settings.read` | Platform-only | Instance settings |
| `costs.manage` | Platform-only | Currency rates and Cost settings |
| `recovery.export` | Platform-only | Database backups hold every tenant |
| `auth.policy` | Platform-only | The authentication policy and permission mode |
| `deployment.operate`, `security.analyze`, `compliance.approve`, `compliance.remediate`, `backup.operate`, `inventory.manage`, `intrusion.block`, `firewall.collect`, `firewall.exposure`, `firewall.scan`, `firewall.rules`, `firewall.response`, `firewall.ids`, `firewall.ids.evidence`, `firewall.investigate`, `detections.manage`, `fim.collect`, `assessments.run`, `cases.work`, `observability.write`, `builds.create`, `incidents.manage`, `notifications.read`, `notifications.manage`, `notifications.retry`, `changes.manage`, `changes.override`, `costs.read`, `restore.destructive`, `backup.delete`, `remediation.approve`, `databases.sensitive` | Tenant-safe | Act on resources and records a tenant owns (`databases.sensitive` shows query text and addresses only of databases the person may already read) |

The flag is not part of the API or the UI in TN1.

## What TN1 puts in place

### Tenants

The `tenancy` module (`internal/tenancy`) creates, under its own migration lock and `module_migrations('tenancy',1)`:

- `tenants`: `id`, `slug` (unique, lower-case), `name`, `status` (`active`, `suspended`, `pending`, `archived`), `parent_tenant_id` (a reseller's parent, one level), `external_ref`, `owner_contact`, `data_region`, `version`, timestamps. Row 1 is the platform tenant, `platform`.
- `tenant_members`: `tenant_id`, `user_id`, `role` (`owner`, `admin`, `operator`, `billing`, `viewer`), who added them and when. Empty in TN1: platform membership is implicit until TN2.
- `tenancy_tables`: every adopted table, its class and its row-level security mode.
- `tenancy_settings`: the capability switch (`enabled`, off) and the application role's status.

### Making a table tenant-owned

There is one pattern, in two forms:

1. **The registry.** Add the table to `tenantTables` (or `sharedTables`) in `internal/tenancy/registry.go`. When Core starts, after every module has created its tables, `tenancy.Adopt` adds `tenant_id bigint NOT NULL DEFAULT 1` and the policies of the table's mode. This is how every adopted table except `jobs` and `schedules` gets it.
2. **`tenancy.Own(ctx, tx, "table")`**, called from the module's own migration on every start, for a table whose module code reads or writes `tenant_id` and so needs the column before `Adopt` runs (and in its own package tests). `jobs` and `schedules` use it.

Adding the column is instant whatever the table's size: since PostgreSQL 11 a constant default is stored in the catalog and existing rows read it, so nothing is rewritten or backfilled. `TestAdopt` checks that a 20,000-row table keeps its file (`pg_relation_filenode`) across adoption. No foreign key is added from `tenant_id` to `tenants` (the check trigger would cost every insert and update, and every value is 1), and no index (every row has the same value, so it would not help any query); TN3 adds composite indexes where a module's queries need them.

`Adopt` reads the catalog first and changes only what differs, so a Core that has nothing to change takes no table locks. Changes go in transactions of 50 tables, each waiting at most 3 seconds for a table's lock; a chunk that fails is retried one table at a time, and a table that still fails is skipped, logged as a warning and tried again on the next start. Two Cores starting together serialize on an advisory lock.

### Tenant context

[`internal/platform/tenant`](../internal/platform/tenant/tenant.go) carries a tenant in a `context.Context`. Where it is set and carried:

| Path | How the tenant is set |
| --- | --- |
| HTTP requests | `tenancy.Middleware` wraps Core's handler and sets the platform tenant on every request. Nothing (header, domain, session) can choose another in TN1. A request whose context already carries a tenant (an in-process call) keeps it |
| Database sessions | The pool's `PrepareConn` hook (`platform.PrepareTenant`), the one helper every pooled query passes through: it sets the session's `app.tenant_id` to the context's tenant when the connection's tracked value differs. A context with no tenant uses the platform tenant and is counted (`tenant.Stats().Ambient`) |
| Executions (jobs) | `jobs.tenant_id`: `EnqueueTx` records the queuing context's tenant; the dispatcher reads it back when it claims the execution and runs it as that tenant. Remote workers get it in the claim (`Claimed.Tenant`), and the package is built as that tenant |
| Flow runs | Flow runs are `flow.run` executions, so they carry the tenant like any job |
| Schedules | `schedules.tenant_id`: the poller reads each due Schedule's tenant and dispatches it as that tenant |
| Event bus (Flow events) | `flows.Event.Tenant`: `Fire` takes the tenant from the event, or from its caller's context, and queues runs as it |
| Trash restore | A snapshot taken before its table had `tenant_id` is restored as the restoring request's tenant (the platform) |

Why a pool hook and not `SET LOCAL` in a transaction helper: Core's modules run thousands of queries outside explicit transactions, and a per-transaction helper would have to be adopted call site by call site. The hook covers every pooled connection, costs nothing when the tenant does not change (the value is tracked on the connection) and one `set_config` round trip when it does (see [Performance](#performance)). The setting is a session setting, re-established on every acquire, so a connection never carries one tenant's value into another's work.

What it does not reach yet, honestly:

- **Connections outside the pool's acquire path**: `LockConn`-style dedicated connections, `pgx.Connect` connections (search's own pool, `LISTEN` connections, `pgmaint`), and connections held across many contexts. They run with whatever the session last had or no setting, which in audit mode means unfiltered.
- **Background loops** (health, uptime checks, retention, notifications polling, indexers, agent streams) run with no tenant in their context, so they work as the platform. That is correct while there is one tenant; TN3 gives each loop an explicit tenant per row it handles.
- **Flow matching**: every saved Flow still hears every event; matching a Flow's tenant to the event's comes with TN3.
- **Live updates, WebSockets and SSE**, the in-process caches, and the Valkey channels are not tenant-scoped.
- **The audit chain**: `tenant_id` is not part of the audit trail's hash chain; adding it would change every seal. TN3 decides whether a tenant's chain is separate.

### Row-level security, audit mode

Every adopted table has row-level security enabled (not forced) and a policy:

```sql
CREATE POLICY tenant_audit ON t
 USING (<no tenant set> OR tenant_id = <session tenant>)
 WITH CHECK (<no tenant set> OR tenant_id = <session tenant>);
```

with the session's tenant read once per query (`(SELECT current_setting('app.tenant_id', true))`). Shared tables also get `tenant_shared_audit`, a read policy that adds the platform's rows. In audit mode:

- Core's own database role owns the tables, so policies never filter it: nothing Core does changes.
- A session with no tenant set (`psql`, `pg_dump`, a reporting tool) is not filtered either.
- A role that is not the owner and sets a tenant, such as the application role in the isolation tests, sees and changes only that tenant's rows, and cannot write rows for another tenant.

Would-be violations are countable: `tenant.Stats()` counts database work that ran without an explicit tenant, and `tenancy.Check` counts, per table, rows outside the platform tenant and rows naming a tenant that does not exist. Both are for tests, support and the switch to enforcement; neither is exposed in TN1, and no metric was added, so `/metrics` is unchanged.

**The per-table switch.** `tenancy_tables.mode` is `off`, `audit` (the default) or `enforce`; `tenancy.SetMode` changes one table and applies it, and `Adopt` keeps every table at its recorded mode on each start. Enforcement replaces the audit policy with `tenant_enforce` (no exception for an unset tenant: deny by default) and forces row-level security on the owner too. Nothing in TN1 turns it on, and there is no API for it.

### Database roles

| Role | Used for | Row-level security |
| --- | --- | --- |
| Core's login role (the user in `DATABASE_URL`, `wmi` in the bundled database) | Migrations, adoption, maintenance, backups, and in TN1 everything else | Owns the tables, so it is not filtered in audit mode. In the bundled database it is a superuser, which no policy ever filters |
| `wemanageit_app` (`WMI_DB_APP_ROLE` to rename it) | Requests and jobs once enforcement starts (TN3): Core will `SET ROLE` to it per connection | `NOLOGIN NOBYPASSRLS`, owns nothing, so every policy applies |

At each start `Adopt` prepares the application role: it creates it when Core's role may (superuser or `CREATEROLE`), makes Core's role a member, and grants it `USAGE` on the schema and `SELECT, INSERT, UPDATE, DELETE` on tables and `USAGE, SELECT, UPDATE` on sequences it lacks. Its state is in `tenancy_settings` (`app_role_ready`, `app_role_problem`). Core does not switch to it in TN1.

How installations get it:

- **Docker Compose and the in-app upgrade** (bundled PostgreSQL, `wmi` is a superuser): automatic on the first start of this version.
- **Kubernetes or an external database where Core's role has `CREATEROLE`**: automatic.
- **Native installs and managed databases where Core's role only owns its database**: not automatic. Core starts normally, records why in `tenancy_settings.app_role_problem`, and keeps enforcement off. A superuser runs once: `CREATE ROLE wemanageit_app NOLOGIN NOINHERIT; GRANT wemanageit_app TO wmi;` and Core grants the rest on its next start. TN3 will surface this in Health before enforcement can be turned on.

## Capability switch

`tenancy_settings.enabled`, off by default, read when Core starts (`App.Tenancy.Enabled()`). It has no page, API, CLI command or setting in TN1 and changes nothing yet: requests resolve to the platform tenant either way. TN2 builds the Tenants pages behind it.

## Isolation tests

| Test | Checks |
| --- | --- |
| `internal/tenancy` `TestAdopt` | A populated schema is adopted without a rewrite, every row is the platform's, policies are in audit mode, a second start changes nothing, `tenant_members` is empty, the switch is off |
| `TestRowLevelSecurity` | Raw queries as the application role with the wrong tenant see, update and delete nothing; inserting for another tenant, or with the default, is refused; the right tenant and an unset tenant see everything; Core's role is never filtered |
| `TestPoolSetsTenant` | The pool hook sets `app.tenant_id` from the context, switches back, counts ambient work; tenant 2 through the pool sees nothing as the application role |
| `TestEnforceSwitch`, `TestShared`, `TestOwn`, `TestRollback`, `TestRegistry`, `TestMiddleware` | Enforcement and back, shared reads, the helper, the rollback, the registry's lists, request tenants |
| `internal/server` `TestTenancyInventory` | Every table classified; every adopted table has `tenant_id` and its policy; a restart changes nothing |
| `TestTenancyUpgrade` | A populated database rolled back to before TN1 upgrades with every row unchanged apart from `tenant_id = 1` |
| `TestTenancyRouteIsolation` | One subtest per API route, generated from the API catalog the OpenAPI document is built from. All skipped in TN1 (no second tenant); TN3 fills `routeIsolation` module by module |
| `internal/modules/auth` `TestRightScopes` | Every right has a scope flag |
| `TestAutomationWorkspaces` (extended) | A trash snapshot without `tenant_id` restores, owned by the platform |

They run in CI's existing Go jobs (`go-test` and the sharded `go-test-server`) against the CI PostgreSQL service.

## Performance

Measured on PostgreSQL 18.6 on the development machine (`WMI_TENANCY_PERF=1 go test ./internal/tenancy -run TestPerformance`), mean of 500 runs after 50 warm-up runs, with 25 servers, 25 stacks and 20,000 audit rows:

| Query | Before adoption | After adoption (Core's role) | As the application role, tenant set |
| --- | --- | --- | --- |
| Server by ID | 118 µs | 108 µs | 134 µs |
| Stacks with their server | 174 µs | 165 µs | 201 µs |
| Audit page (100 newest) | 167 µs | 141 µs | 160 µs |
| Audit filter (full scan, 20,000 rows) | 2.22 ms | 2.09 ms | 3.04 ms |

After adoption Core's queries are unchanged (the differences are noise): the owner is not filtered and the plans are identical. The third column is what enforcement will cost on a full scan once Core runs as the application role; reading the setting once per query rather than per row brought that from about 8 ms to 3 ms.

| Pool hook | Mean |
| --- | --- |
| `SELECT 1`, pool without the hook | 105 µs |
| `SELECT 1`, with the hook, same tenant | 91 µs |
| `SELECT 1`, with the hook, tenant changing on every query | 218 µs |

With one tenant the hook never changes the setting after a connection's first use, so it adds nothing. A query on a connection last used by another tenant pays one extra round trip.

Adoption of a full Core (`TestTenancyInventory` and `TestTenancyUpgrade` log it): 415 tables in 1.4 s on a new installation and 2.3 s when upgrading a populated one, once; 33 ms on every later start, when it only reads the catalog. Each Core start in the server tests pays the first figure, which adds roughly two minutes across CI's server shards.

## Expected scale

Designed for tens to low hundreds of tenants per installation, each with up to a few hundred servers, sharing one database and one set of Cores. Row-level security with a `bigint` column and per-tenant composite indexes (TN3) holds at that size; schema-per-tenant or database-per-tenant are not planned. The largest tables (`audit`, `jobs`, `uptime_beats`, `host_metrics`, `notify_runs`, `flow_node_runs`) get `(tenant_id, …)` indexes in TN3 where their queries filter by tenant.

## Valkey keys

Not namespaced by tenant in TN1. With the Valkey add-on, every key and channel starts with `wmi:<schema>:`:

| Key or channel | Holds | Tenant concern |
| --- | --- | --- |
| `limit:auth:<subject>` (`name:<username>`, `user:<id>`, client address, `step-up:…`, `passkey:…`, `invite:…`, `federation:…`, `backchannel:…`, `link:…`, `desktop-token:…`, `route:…`) | Sign-in and token rate limits | People are platform-global, so limits stay global |
| `state:<version>:<kind>:<server>` and `state:<version>:lock:<kind>:<server>` | Each server's cached state ([Cache](CACHE.md)) | Keyed by server UUID; reads are authorized in the database first. Namespace only if a server is ever shared with per-tenant views |
| `live` (channel) | Live-update events | Fan-out to browsers is filtered per person; per-tenant filtering comes with TN3 |
| `jobs.wake` (channel) | Wakes the execution dispatcher | Carries no data |
| Client names `core:<id>` and `cache` | Connection names | None |

## Threat model

Headings from the plan; what TN1 covers and what it does not.

- **Confused deputy via plugins.** Not covered. Plugins call Core with their own tokens and tables (`plugin_*` are tenant-owned, plugin installs platform-global). TN5 binds a plugin's token to a tenant and adopts plugin-created tables.
- **Tenant Flows reaching platform resources.** Partly: Flow runs and the events that start them now carry their tenant, so a future check has the tenant to compare. Every Flow still hears every event, and nodes act with the run owner's permissions; TN3 matches Flows to the event's tenant and refuses platform-only resources.
- **SSRF.** Unchanged by TN1: existing SSRF guards apply ([security record 13](security/13-public-data-probe-ssrf.md), [21](security/21-secrets-ssrf-deps.md)). A tenant reaching Core's own network or the database is a TN3 review item.
- **Log and metric injection.** Not covered. Service logs and telemetry are platform-wide; TN5 ties Observe's telemetry `tenant` label to tenants and refuses ingest that claims another tenant.
- **Side channels via shared templates.** The shared tables are listed above. Their read policy lets tenants read the platform's rows and their own, never each other's. Timing and existence leaks through shared rows are a TN3 review item.
- **Subdomain takeover.** Not covered: no tenant domains exist in TN1. When TN2 adds them, a domain must be verified before it routes and released domains must not resolve.

## Rollback

TN1 is additive. Earlier versions of Core never read `tenant_id`, the tenancy tables or the policies, so moving back to the previous version needs nothing: its queries name their columns, its inserts leave `tenant_id` to its default, and the policies do not filter Core's role.

To remove TN1 from a database entirely (for example before restoring an older snapshot tool's expectations), stop every Core and run `tenancy.RollbackSQL` as Core's role:

```sql
DO $$
DECLARE t record; p record;
BEGIN
 FOR t IN SELECT name FROM tenancy_tables LOOP
  IF to_regclass(quote_ident(t.name)) IS NULL THEN CONTINUE; END IF;
  FOR p IN SELECT polname FROM pg_policy WHERE polrelid=to_regclass(quote_ident(t.name)) AND polname LIKE 'tenant\_%' LOOP
   EXECUTE format('DROP POLICY %I ON %I', p.polname, t.name);
  END LOOP;
  EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY, DISABLE ROW LEVEL SECURITY, DROP COLUMN IF EXISTS tenant_id', t.name);
 END LOOP;
END $$;
DROP TABLE tenancy_tables, tenancy_settings, tenant_members, tenants;
DELETE FROM module_migrations WHERE module='tenancy';
```

It touches only tables listed in `tenancy_tables`, so `aci_connections`' own `tenant_id` is kept. A Core of this version adopts everything again on its next start (`TestTenancyUpgrade` and `TestRollback` run exactly this). The application role is cluster-wide and harmless; `DROP OWNED BY wemanageit_app; DROP ROLE wemanageit_app;` removes it.

Database snapshots ([Backups](BACKUPS.md#snapshots)) taken after TN1 include `tenant_id` and the tenancy tables; policies are recreated by `Adopt` when Core starts on a restored database.

## Upgrade risks

- **Locks on first start.** Adding a column with a constant default is a catalog change, but it still takes a brief exclusive lock per table. On a busy installation with several Cores, a table that is in use for more than 3 seconds is skipped and adopted on the next start. Nothing waits indefinitely.
- **Other database roles.** A reporting or replication role that is not the owner, has no `BYPASSRLS` and sets `app.tenant_id` would be filtered. Roles that do not set it are not.
- **Tools that insert rows with `SELECT *` from an older dump** into a table with `tenant_id` get the default, 1. Restoring an older trash snapshot is handled.
- **Native installs** do not get the application role automatically (see [Database roles](#database-roles)); this blocks only future enforcement, never TN1.

## Decisions

Owner decisions that later phases build on; TN1 only leaves room for them.

- **Identity**: a shared operator identity provider with per-tenant groups, plus bring-your-own OIDC or SAML per tenant (TN4). People stay platform-global; `tenant_members` links them to tenants.
- **Nodes** are shared by default (TN3 decides how a tenant is given a shared node).
- **Suspended tenants** are read-only and keep running: their executions and Schedules continue (`tenants.status`).
- **Resellers**: one level now, `tenants.parent_tenant_id`, with a check that a tenant is not its own parent.
- **No white-labelling.**

## Remaining work by phase

- **TN2**: Tenants pages behind the switch; tenant members and roles; resolving a request's tenant from the session, an `X-WMI-Tenant` header for platform staff and the domain; tenant-scoped identity administration right.
- **TN3**: scope every module's queries and background loops by tenant; Core runs requests and jobs as the application role; turn on enforcement table by table; composite indexes; Flow matching; live updates and caches; health warning for a missing application role; fill in the route isolation suite.
- **TN4**: per-tenant identity providers and groups.
- **TN5**: plugins (tokens and dynamic tables), Data Tables and Pipelines' dynamic tables, Observe telemetry, search indexes, `aci_connections` rename.
