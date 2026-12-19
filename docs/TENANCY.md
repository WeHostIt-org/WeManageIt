# Multi-Tenancy: Design and Phases TN1 to TN4

This is the engineering record for multi-tenancy: how access works today, which data belongs to whom, and what phases TN1 to TN4 put in place. TN1 changed nothing anyone can see. TN2 adds tenants people can be members of, and changes nothing until platform staff turn tenancy on and create one: a single-tenant installation behaves exactly as before, and every row it has belongs to the **platform tenant** (ID 1). How to run tenants is in the user guide, [Tenants](TENANTS.md).

The work is split into phases. TN1 is the inventory, the scoping foundation and the migration. TN2 adds the tenant lifecycle and identity: tenants, members, invitations, sign-in, the request's tenant, suspension, archive and support access. TN3 adds authorisation inside tenants: an allow-list of modules opened to tenant members, their database work confined to the tenant by row-level security, tenant roles mapped to rights, and Sections per tenant ([What TN3 puts in place](#what-tn3-puts-in-place)). Modules open one at a time; the rest stay closed inside tenants until they can be opened completely. TN4 (this branch) adds plans, quotas and metering ([What TN4 puts in place](#what-tn4-puts-in-place)) and is to cover identity per tenant, and TN5 the remaining stores (telemetry, plugins, search). Owner decisions that shape them are listed under [Decisions](#decisions).

## How access works today

Everything below is enforced by Core on every request, before a module runs ([Permissions](PERMISSIONS.md)).

- **Roles.** Every account has an instance role: viewer, operator or administrator. Super administrators are administrators who alone can make administrators and hand out identity administration and the authentication policy.
- **Groups.** Groups hold people (manual, provider-mapped or SCIM memberships) and may carry a role, permissions and role templates. **Everyone** holds the default permissions.
- **Rights** grant features (49 today, listed under [Rights](#rights)). Twelve are separated from administration when duties are separated.
- **Resource permissions** give a person or group read, execute or write on one resource, every resource of a kind, or a name pattern, with specific permissions (logs, inspect, processes, terminal, attach) on servers, stacks and Swarms. In **resource mode** they are the boundary for people who are not administrators; **transparent mode** lets everyone read.
- **Applies To** names who a setting is for: Sections policies apply to Everyone, a group or a person; Runbooks apply to Servers, Stacks, assets, tags, alert types and Alerters.
- **Resource visibility.** Lists, the resource catalog and search are filtered to what the person may read in resource mode; workspaces (Automation) have their own members, groups and permissions ([Automation workspaces](API.md#automation-workspaces)).
- **API keys** act as their user with an optional scope list; Action run tokens, service accounts, trusted token issuers and CI/CD workload federation are further callers, all held to the same decision.
- **MCP keys** are API keys used on `/api/mcp`: an administrator key reaches every tool, a workspace member's key the member tools of one workspace; Flow runs call it in-process as their owner ([MCP](MCP.md)).
- **Sections** hide workspaces and pages. They are a preference, never a permission ([Sidebar and sections](SECTIONS.md)).
- **Approvals** pause durable workflows and Flows until named people or groups answer ([Approvals](APPROVALS.md)).

None of this knows about tenants yet. In TN1 there is one tenant, so every check above is also the tenant check.

## Table inventory

Generated from the schema a full Core creates (821 tables in its schema, PostgreSQL 18) and kept in [`internal/tenancy/registry.go`](../internal/tenancy/registry.go). `TestTenancyInventory` builds Core and fails when a table is missing from the registry or the registry names a table Core no longer creates, so a new table must be classified in the same change.

| Class | Count | Meaning |
| --- | --- | --- |
| Platform-global | 105 | The installation's own state: Core's settings singletons, people and their sign-in factors, sessions, Core's TLS and agent PKI, workers, plugins and their store, service logs, migrations and the tenancy tables themselves. No `tenant_id`. |
| Tenant-owned | 555 | Everything a customer creates or that is about what they own: servers, stacks, builds, Automation, Flows, jobs, backups, vulnerabilities, compliance results, incidents, notifications, Observe configuration, inventory, costs, detection rules and hits, file integrity baselines and changes, configuration assessment choices and scores, saved hunting queries, secret findings and sent security reports, the audit trail, groups and permissions. `tenant_id bigint NOT NULL DEFAULT 1`. |
| Shared-readable | 10 | Reference data the platform maintains and every tenant reads: `ai_prices`, `app_templates`, `compliance_benchmarks`, `compliance_check_controls`, `compliance_checks`, `compliance_controls`, `compliance_frameworks`, `cost_rates`, `sec_geoip`, `vuln_intel`. Tenants read the platform's rows and their own, and change only their own. |
| Not adopted yet | 4 | Classified tenant-owned, but left without `tenant_id` for a reason (below). |
| Pending | 13 | Tables first added on other branches: `quick_access`, `quick_access_seeded`, `quick_access_defaults` (tenant-owned per person), `change_ical_tokens`, the Observe tables `obs_ingest_sources`, `obs_saved_queries`, `obs_saved_query_shares`, `dashboard_playlists`, `obs_public_dashboards`, `obs_time_intervals` and `obs_notification_policies`, and `database_instances` and `database_settings` (all tenant-owned). They are marked pending in the registry and adopted as soon as they exist; all thirteen exist on staging now. |

Not adopted, and why:

- `aci_connections`: its `tenant_id` column already holds the Azure tenant (text). Rename it to `azure_tenant_id` first (TN5). `tenancy.Own` refuses a `tenant_id` column of another type.
- `search_docs`, `search_blind`, `search_plugin_docs`: derived search indexes, rebuilt from their source rows and left out of snapshots. Search is scoped in TN3.

Outside Core's schema, Observe's telemetry store (`internal/telemetry/pgstore`, its own schema, partitioned) already carries a `tenant` text column per series; tying it to tenants is TN5.

<details><summary>Full lists</summary>

**Platform-global (105):** `action_dependency_settings`, `addon_valkey`, `agent_anchor_loads`, `agent_ca`, `agent_nonces`, `agent_trust`, `agent_trust_anchors`, `audit_destinations`, `audit_settings`, `auth_challenges`, `auth_devices`, `auth_directory_users`, `auth_failures`, `auth_identities`, `auth_logout_tokens`, `auth_mail`, `auth_passkeys`, `auth_password_resets`, `auth_policy_history`, `auth_recovery`, `auth_released_identities`, `auth_saml_assertions`, `auth_settings`, `auth_totp`, `backup_gate_settings`, `backup_queue_settings`, `backup_settings`, `cloud_settings`, `compliance_settings`, `contact_methods`, `core_acme`, `core_acme_cache`, `core_key_check`, `core_replicas`, `core_tls`, `cost_settings`, `crowdsec_settings`, `fail2ban_settings`, `file_page_settings`, `file_protocols`, `file_settings`, `health_acks`, `host_package_settings`, `iam_settings`, `image_update_settings`, `incident_settings`, `inventory_settings`, `module_migrations`, `monitoring_settings`, `notification_rules`, `notify_settings`, `obs_settings`, `openbao_installations`, `plugin_catalogs`, `plugin_secrets`, `plugin_store`, `plugin_uploads`, `plugins`, `proxmox_guest_settings`, `proxmox_update_settings`, `queue_samples`, `search_outbox`, `search_state`, `secret_backends`, `section_policies`, `service_logs`, `sessions`, `settings`, `stepca_revocations`, `stepca_state`, `telemetry_settings`, `tenancy_settings`, `tenancy_tables`, `tenant_billing_links`, `tenant_billing_settings`, `tenant_billing_signals`, `tenant_branding`, `tenant_domain_sessions`, `tenant_domains`, `tenant_invitations`, `tenant_members`, `tenant_node_shares`, `tenant_nodes`, `tenant_onboarding`, `tenant_plans`, `tenant_policies`, `tenant_quota_states`, `tenant_quotas`, `tenant_sections`, `tenant_sessions`, `tenant_support_access`, `tenant_usage_daily`, `tenants`, `terminal_settings`, `uptime_settings`, `user_notification_settings`, `users`, `version_settings`, `version_upgrades`, `vuln_settings`, `website_settings`, `webview_settings`, `worker_events`, `worker_groups`, `workers`

**Tenant-owned (555):** `action_codebases`, `action_dep_caches`, `action_dependency_sets`, `action_host_runs`, `action_host_targets`, `action_host_waivers`, `action_locks`, `action_results`, `action_tokens`, `action_versions`, `actions`, `agent_certificates`, `agent_keys`, `agents`, `ai_limits`, `ai_usage`, `ai_usage_alerts`, `ai_vector_chunks`, `ai_vector_stores`, `alert_attachments`, `alert_deliveries`, `alerters`, `alerts`, `app_build_files`, `app_builds`, `app_catalogs`, `app_deployments`, `approval_secrets`, `approvals`, `apps`, `asset_runbooks`, `audit`, `auth_api_keys`, `auth_elevations`, `auth_grants`, `auth_invitations`, `auth_jwt_issuers`, `auth_jwt_revocations`, `auth_jwt_used`, `auth_mapping_versions`, `auth_migrations`, `auth_offboardings`, `auth_providers`, `auth_review_items`, `auth_reviews`, `auth_role_mappings`, `auth_scim_connectors`, `auth_scim_users`, `backup_download_tickets`, `backup_healthchecks`, `backup_holds`, `backup_key_reveals`, `backup_limits`, `backup_policies`, `backup_policy_repositories`, `backup_recovery_plans`, `backup_repositories`, `backup_repository_keys`, `backup_restore_plans`, `backup_restore_tests`, `backup_runs`, `backup_snapshots`, `backup_waits`, `builder_instances`, `builder_leases`, `builders`, `builds`, `change_events`, `change_freezes`, `change_overrides`, `change_requests`, `checkouts`, `ci_runs`, `ci_tests`, `cloud_catalog_cache`, `cloud_operations`, `cloud_pools`, `cloud_providers`, `cloud_scale_events`, `cloud_servers`, `compliance_admissions`, `compliance_assignments`, `compliance_baselines`, `compliance_drift`, `compliance_endpoints`, `compliance_events`, `compliance_facts`, `compliance_findings`, `compliance_manual`, `compliance_plans`, `compliance_policies`, `compliance_policy_versions`, `compliance_reports`, `compliance_results`, `compliance_scans`, `compliance_scores`, `compliance_stack_checks`, `compliance_waivers`, `connection_resources`, `cost_assignments`, `cost_budget_months`, `cost_budgets`, `cost_capacity_daily`, `cost_lines`, `cost_manual`, `cost_sources`, `cost_usage_daily`, `credential_oauth_states`, `credential_state`, `crowdsec_alerts`, `crowdsec_allowlists`, `crowdsec_bouncers`, `crowdsec_backups`, `crowdsec_buckets`, `crowdsec_counts`, `crowdsec_decisions`, `crowdsec_events`, `crowdsec_hub`, `crowdsec_hub_holds`, `crowdsec_lapis`, `crowdsec_machines`, `crowdsec_plans`, `crowdsec_requests`, `crowdsec_seen`, `crowdsec_servers`, `dashboard_folder_permissions`, `dashboard_folders`, `dashboard_library_panels`, `dashboard_preferences`, `dashboard_versions`, `dashboards`, `datatable_assets`, `delivery_settings`, `environments`, `escalation_policies`, `escalation_steps`, `event_trigger_events`, `event_triggers`, `fail2ban_bans`, `fail2ban_counts`, `fail2ban_events`, `fail2ban_jails`, `fail2ban_requests`, `fail2ban_servers`, `file_access_secrets`, `file_connections`, `file_connectors`, `file_share_grants`, `file_share_links`, `file_share_pending`, `file_shares`, `file_transfer_jobs`, `file_transfers`, `file_upload_parts`, `fim_baselines`, `fim_changes`, `fim_hosts`, `fleet_deployment_targets`, `fleet_deployments`, `fleet_device_variables`, `fleet_edge_jobs`, `fleet_edge_run_targets`, `fleet_edge_runs`, `fleet_group_access`, `fleet_groups`, `fleet_policies`, `flow_agent_state`, `flow_ai_messages`, `flow_binary_blobs`, `flow_binary_files`, `flow_binary_refs`, `flow_eval_cases`, `flow_eval_results`, `flow_eval_runs`, `flow_evaluations`, `flow_insights`, `flow_listeners`, `flow_node_ops`, `flow_node_runs`, `flow_plugin_hooks`, `flow_plugin_polls`, `flow_responses`, `flow_runs`, `flow_step_cache`, `flow_templates`, `flow_versions`, `flow_waits`, `flows`, `fw_active_response_rules`, `fw_active_responses`, `fw_cloudflare`, `fw_cloudflare_actions`, `fw_cloudflare_dns`, `fw_cloudflare_rules`, `fw_cloudflare_zones`, `fw_collect`, `fw_exposure_expected`, `fw_exposure_hosts`, `fw_flow_destinations`, `fw_hosts`, `fw_hunts`, `fw_ids_changes`, `fw_ids_hosts`, `fw_ids_rulesets`, `fw_ids_servers`, `fw_ip_notes`, `fw_path_findings`, `fw_path_intents`, `fw_path_layers`, `fw_path_settings`, `fw_proxy_hosts`, `fw_proxy_minutes`, `fw_proxy_top`, `fw_report_runs`, `fw_report_schedules`, `fw_rule_applications`, `fw_ruleset_servers`, `fw_rulesets`, `fw_scan_results`, `fw_scans`, `fw_threat_entries`, `fw_threat_feeds`, `fw_threat_matches`, `fw_traffic_hosts`, `git_accounts`, `git_deliveries`, `git_repositories`, `git_stack_deliveries`, `gitops_automations`, `gitops_resources`, `gitops_syncs`, `host_file_changes`, `host_management`, `host_metrics`, `host_metrics_live`, `host_package_plans`, `host_package_runs`, `host_update_checks`, `http_route_deliveries`, `http_route_files`, `http_route_listens`, `http_routes`, `hunt_queries`, `iac_deliveries`, `iac_drift_reports`, `iac_environments`, `iac_networks`, `iac_plan_files`, `iac_policies`, `iac_policy_results`, `iac_policy_waivers`, `iac_projects`, `iac_resources`, `iac_runner_images`, `iac_runs`, `iac_settings`, `iac_state_locks`, `iac_state_tokens`, `iac_state_versions`, `iac_variables`, `iam_group_members`, `iam_groups`, `iam_permissions`, `iam_role_assignments`, `iam_roles`, `image_update_decisions`, `image_update_events`, `image_update_policies`, `image_update_status`, `imports`, `incident_action_items`, `incident_asset_settings`, `incident_contact_tests`, `incident_events`, `incident_inbound`, `incident_integrations`, `incident_links`, `incident_pages`, `incident_paging_providers`, `incident_proposals`, `incident_resources`, `incident_responders`, `incident_reviews`, `incident_rules`, `incident_signal_queue`, `incident_signals`, `incident_source_seen`, `incidents`, `inventory_assets`, `inventory_attributes`, `inventory_changes`, `inventory_edges`, `inventory_identifiers`, `inventory_matches`, `inventory_projects`, `inventory_sources`, `inventory_views`, `item_versions`, `job_leases`, `job_masks`, `jobs`, `kube_access`, `kube_gatekeeper`, `kube_git_syncs`, `kube_helm_repos`, `kube_helm_sources`, `kube_metrics`, `kube_omni`, `kube_omni_clusters`, `kube_policies`, `kube_policy_runs`, `kube_prometheus`, `kube_protection_plans`, `kube_protection_runs`, `kube_settings`, `kube_webhooks`, `monitoring_alerts`, `monitoring_targets`, `monitoring_thresholds`, `notify_audience_members`, `notify_audiences`, `notify_digests`, `notify_event_types`, `notify_events`, `notify_held`, `notify_preferences`, `notify_quiet_hours`, `notify_routes`, `notify_runs`, `notify_seen`, `notify_source_rejects`, `notify_source_samples`, `notify_sources`, `notify_subscribers`, `notify_templates`, `notify_unsubscribes`, `obs_agent_logs`, `obs_annotations`, `obs_correlations`, `obs_datasource_access`, `obs_datasources`, `obs_ingest_tokens`, `obs_migrations`, `obs_profile_targets`, `obs_query_history`, `obs_reports`, `obs_rule_groups`, `obs_rule_history`, `obs_rule_state`, `obs_rules`, `obs_scrape_jobs`, `obs_silences`, `obs_slos`, `obs_snapshots`, `oncall_layers`, `oncall_overrides`, `oncall_schedules`, `pipeline_model_runs`, `pipeline_model_state`, `pipeline_partitions`, `pipeline_runs`, `pipeline_snapshots`, `pipelines`, `plugin_approval_requests`, `plugin_connection_links`, `plugin_connections`, `plugin_environments`, `plugin_event_sources`, `plugin_events`, `plugin_hook_keys`, `plugin_imports`, `plugin_schedule_runs`, `plugin_scopes`, `plugin_sessions`, `plugin_tokens`, `plugin_workspaces`, `procedure_deliveries`, `procedures`, `promotions`, `proxmox_addresses`, `proxmox_admin_settings`, `proxmox_admin_settings_history`, `proxmox_backups`, `proxmox_bootstrap_reports`, `proxmox_bootstrap_tokens`, `proxmox_breakglass`, `proxmox_capacity_samples`, `proxmox_dependencies`, `proxmox_exposures`, `proxmox_firewall_changes`, `proxmox_firewall_state`, `proxmox_guest_profiles`, `proxmox_host_backups`, `proxmox_integrations`, `proxmox_maintenance`, `proxmox_monitor_settings`, `proxmox_networks`, `proxmox_node_facts`, `proxmox_node_identity`, `proxmox_notification_events`, `proxmox_operations`, `proxmox_pbs_carried`, `proxmox_pbs_carry_runs`, `proxmox_pbs_events`, `proxmox_pbs_servers`, `proxmox_profile_versions`, `proxmox_profiles`, `proxmox_provision_settings`, `proxmox_provisions`, `proxmox_signin_addresses`, `proxmox_snapshot_reviews`, `proxmox_snapshot_runs`, `proxmox_steps`, `proxmox_templates`, `proxmox_update_plans`, `proxmox_update_runs`, `recovery_drill_results`, `recovery_drill_schedules`, `recovery_drill_targets`, `recovery_facts`, `recovery_objectives`, `recovery_plan_versions`, `recovery_plans`, `recovery_run_events`, `recovery_run_starts`, `recovery_run_steps`, `recovery_runs`, `recovery_settings`, `registries`, `remote_instances`, `resource_metadata`, `resource_types`, `run_links`, `runbook_links`, `runbook_run_attempts`, `runbook_run_steps`, `runbook_runs`, `runbook_versions`, `runbooks`, `schedule_occurrences`, `schedules`, `search_prefs`, `search_recent`, `search_saved`, `sec_assess_history`, `sec_assess_hosts`, `sec_behaviour_findings`, `sec_case_items`, `sec_cases`, `sec_detections`, `sec_dns_anomalies`, `sec_dns_names`, `sec_event_hours`, `sec_events`, `sec_exposure_findings`, `sec_flows`, `sec_flows_hourly`, `sec_ids_alerts`, `sec_ids_packets`, `sec_ids_records`, `sec_reports`, `sec_rule_seen`, `sec_rule_versions`, `sec_rules`, `sec_secret_findings`, `sec_suppressions`, `sec_tls_fingerprints`, `share_users`, `software_artifacts`, `software_components`, `ssh_hosts`, `ssh_login_rules`, `ssh_servers`, `stack_deployments`, `stack_image_pulls`, `stack_values`, `stacks`, `storage_assets`, `swarm_managers`, `swarm_stacks`, `swarms`, `teleport_connections`, `teleport_event_cursor`, `teleport_nodes`, `teleport_requests`, `teleport_rules`, `teleport_sessions`, `uptime_agent_requests`, `uptime_agents`, `uptime_assets`, `uptime_beats`, `uptime_docker_hosts`, `uptime_domains`, `uptime_imports`, `uptime_incident_updates`, `uptime_incidents`, `uptime_maintenance`, `uptime_monitor_tags`, `uptime_monitors`, `uptime_page_designs`, `uptime_page_drafts`, `uptime_page_groups`, `uptime_page_monitors`, `uptime_pages`, `uptime_proxies`, `uptime_state`, `uptime_stats`, `uptime_tags`, `uptime_watchers`, `user_notifications`, `vuln_artifacts`, `vuln_candidate_findings`, `vuln_candidates`, `vuln_changes`, `vuln_coverage`, `vuln_drafts`, `vuln_events`, `vuln_exceptions`, `vuln_findings`, `vuln_full_scans`, `vuln_gate_decisions`, `vuln_links`, `vuln_plans`, `vuln_reports`, `vuln_runs`, `vuln_scans`, `webhook_deliveries`, `webhook_tokens`, `webhook_triggers`, `website_draft_assets`, `website_drafts`, `website_extractions`, `website_members`, `website_previews`, `website_releases`, `website_reports`, `website_sites`, `webview_addresses`, `webview_boards`, `workflow_outputs`, `workflow_runs`, `workflow_tasks`, `workspace_datatables`, `workspace_error_handlers`, `workspace_error_runs`, `workspace_folders`, `workspace_forks`, `workspace_groups`, `workspace_invitations`, `workspace_keys`, `workspace_members`, `workspace_permissions`, `workspace_storage`, `workspace_trash`, `workspaces`

</details>

Classification notes. The TN2 to TN6 tables (`tenant_invitations`, `tenant_sessions`, `tenant_policies`, `tenant_support_access`, `tenant_sections`, `tenant_plans`, `tenant_quotas`, `tenant_usage_daily`, `tenant_quota_states`, `tenant_nodes`, `tenant_node_shares`, `tenant_branding`, `tenant_domains`, `tenant_onboarding`, `tenant_domain_sessions`, `tenant_billing_settings`, `tenant_billing_links`, `tenant_billing_signals`) are platform-global although each row names a tenant: only the tenancy module reads and writes them, always with the tenant in the query, and row-level security on them would only hide a tenant's rows from the module that decides who may enter it. Servers (`environments`, `agents`) are tenant-owned even though nodes are shared by default: a shared node is a platform row that tenants are given access to through `tenant_nodes` (TN5, [Dedicated nodes](#dedicated-nodes)). Users are platform-global (one person may belong to several tenants through `tenant_members`); their groups, permissions and API keys are tenant-owned. Settings singletons stay platform-global; per-tenant overrides, where needed, come as new tables. Dynamic tables that plugins, Data Tables and Pipelines create at run time are not in Core's registry and are not adopted (TN5).

The [Docs workspace](DOCS-WORKSPACE.md) adds twenty-six tenant-owned tables, made tenant-owned by its own module through `tenancy.Own` and not yet in the counts above: `docs_settings`, `docs_spaces`, `docs_pages`, `docs_page_versions`, `docs_drafts`, `docs_redirects`, `docs_permissions`, `docs_attachments`, `docs_blobs` (stored bytes shared by attachments with the same content, per tenant), `docs_links` (the links each page holds) `docs_recent_searches` (each person's recent searches) `docs_page_services` (the Inventory assets a page is linked to, by ID only), `docs_import_jobs`, `docs_import_items` and `docs_import_map` (imports, their pages and files, and which page each source path became), `docs_git_sync` (a space's Git sync) and `docs_git_files` (the file each synced page was last written to, with hashes), `docs_public_sites` (a public space's site), `docs_public_pages` (the revision of each page a site serves), `docs_comments` (comments on pages), `docs_watches` (who watches which page) and `docs_digests` (the owners' weekly digests sent) and `docs_import_chunks` (an uploaded archive, stored as it arrives until its import has read it), `docs_comment_edits` (the earlier texts of edited comments), `docs_notices` (mentions, comments and edits waiting to be sent, then kept as sent) and `docs_limits` (per-person and per-recipient limits, so they hold across Core nodes). Every query of the module also names the caller's tenant, except the public site handler and the background work (host name checks, the weekly digest, sending notices and removing the chunks of uploads that never became an import), which read across tenants and then work in each row's tenant. The public site handler finds a site by its address or verified host name (both unique across tenants) and then reads only that site's tenant. The module is not opened to tenants yet.

Artificial intelligence's later tables are tenant-owned too, classified in the registry and not yet in the counts above: `ai_knowledge_searches` (when each person searched the Knowledge store by meaning, for its hourly limit; AI4), `ai_model_servers` (AI Local Models' servers, their state and pulls), `ai_evals` (evaluations) and `ai_eval_runs` (their runs, with the definition each used; AI5). Every query of the module names the caller's tenant, and the area stays closed inside tenants.

[Work](WORK.md) adds sixty-three tenant-owned tables the same way, also not yet in the counts above: `work_settings`, `work_projects`, `work_project_rules`, `work_issue_types`, `work_statuses`, `work_link_types`, `work_components`, `work_versions`, `work_issues`, `work_field_defs`, `work_field_values`, `work_screens`, `work_comments`, `work_reactions`, `work_worklogs`, `work_attachments`, `work_attachment_chunks`, `work_links`, `work_watchers`, `work_votes`, `work_history`, `work_refs` (an issue's links to assets, alerts, Runbooks and development items, by ID) `work_recent` (each person's recently opened issues), `work_workflows`, `work_workflow_versions`, `work_workflow_assignments`, `work_pending_transitions`, `work_actions` (transition webhooks and Flows waiting to run), `work_boards`, `work_sprints`, `work_sprint_events` (what happened to a sprint's scope and work), `work_status_log` (every status an issue entered, for flow reports), `work_rate` (per-person request counts, such as reports a minute), and `work_filters`, `work_filter_subscriptions` and `work_dashboards` (saved filters, their subscriptions and dashboards), `work_notify_mutes` (the projects people muted) `work_alert_links` (which open issue each alert or recovery run opened), `work_hooks` (project webhooks, secrets sealed), `work_hook_seen` (delivery IDs seen in the last minutes, to refuse replays) `work_email_threads` (which issue each email opened, for threading), and the service desk's `work_request_types`, `work_orgs` and `work_org_members` (customers' organisations), `work_desk_access` (who may use a desk), `work_queues`, `work_sla_calendars`, `work_slas`, `work_sla_timers`, `work_canned` (canned responses), `work_csat` (satisfaction ratings), `work_kb_feedback` (article feedback), `work_teams`, `work_team_members` and `work_absences` (teams, capacity and time off), `work_plans`, `work_plan_scenarios`, `work_plan_changes` and `work_plan_risks` (plans), `work_goals` and `work_goal_issues` (goals), and `work_import_jobs` and `work_import_refs` (imports from other trackers, with sealed source tokens, and which item became which issue). Each tenant gets its own issue types, statuses and link types on first use. Every query names the caller's tenant, and Work stays closed inside tenants until it is opened on purpose.

## Rights

Every right is flagged in [`internal/modules/auth/tenancyscope.go`](../internal/modules/auth/tenancyscope.go). `TestRightScopes` fails when a new right has no flag. **Platform-only** rights act on the whole installation and stay with the platform tenant's people; **tenant-safe** rights act on data a tenant owns and, once queries are scoped (TN3), reach only that tenant's rows. When in doubt a right is platform-only.

| Right | Scope | Why |
| --- | --- | --- |
| `identity.admin` | Platform-only | Providers, mappings and every user. A tenant's own members are managed by its Tenant Owners and Tenant Admins (tenant roles, not a right) |
| `tenants.manage` | Platform-only | Tenants, their members and invitations, suspension, archive, export, and the tenancy switch (TN2) |
| `tenants.support` | Platform-only | Entering a tenant for a limited time with a reason (TN2) |
| `tenants.quotas` | Platform-only | Plans, limits and every tenant's usage (TN4) |
| `tenants.billing` | Platform-only | Every tenant's billing link, the usage export, billing signals, automatic suspension and billing overrides (TN7) |
| `infrastructure.admin` | Platform-only | Nodes are shared by default |
| `servers.create` | Platform-only | Enrollment keys and clusters are installation-wide |
| `files.share` | Platform-only | Shares folders and disks of shared servers |
| `audit.read` | Platform-only | Includes service logs, which are platform-wide |
| `workers.manage` | Platform-only | Workers run every tenant's executions |
| `observability.admin` | Platform-only | Data sources, ingest tokens and telemetry storage are installation-wide |
| `settings.read` | Platform-only | Instance settings |
| `costs.manage` | Platform-only | Currency rates and Cost settings |
| `recovery.export` | Platform-only | Database backups hold every tenant |
| `iac.read`, `iac.plan`, `iac.manage`, `iac.plan_files` | Platform-only | [Infrastructure as code](IAC.md) is closed inside tenants: plans run on shared runners |
| `auth.policy` | Platform-only | The authentication policy and permission mode |
| `cloud.read`, `cloud.provision`, `cloud.destroy` | Platform-only | Cloud is installation-wide: one kill switch and settings, every connection shown to readers, and creating and destroying act on any connection's servers |
| `deployment.operate`, `security.analyze`, `compliance.approve`, `compliance.remediate`, `backup.operate`, `inventory.manage`, `intrusion.block`, `firewall.collect`, `firewall.exposure`, `firewall.scan`, `firewall.rules`, `firewall.response`, `firewall.ids`, `firewall.ids.evidence`, `firewall.investigate`, `detections.manage`, `fim.collect`, `assessments.run`, `cases.work`, `observability.write`, `builds.create`, `incidents.manage`, `notifications.read`, `notifications.manage`, `notifications.retry`, `changes.manage`, `changes.override`, `costs.read`, `restore.destructive`, `backup.delete`, `remediation.approve`, `databases.sensitive`, `recovery.view`, `recovery.manage`, `recovery.approve` | Tenant-safe | Act on resources and records a tenant owns (`databases.sensitive` shows query text and addresses only of databases the person may already read) |
| `plugin:<plugin>:<right>` (a plugin's own rights, plugin API 11) | Tenant-safe | Only add to what a person may already do with a plugin connection they can use; a tenant reaches only its own workspaces' connections |

The flag is not part of the API or the UI. Both TN2 rights are separated from administration when duties are separated: an administrator then needs the right granted, like `audit.read`. The handlers check the right themselves as well as the permission layer, so a person who is not an administrator and lacks it is refused (403) even where reads are open to everyone.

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

**The per-table switch.** `tenancy_tables.mode` is `off`, `audit` (the default) or `enforce`; `tenancy.SetMode` changes one table and applies it, and `Adopt` keeps every table at its recorded mode on each start. Enforcement replaces the audit policy with `tenant_enforce` (no exception for an unset tenant: deny by default). It does not force row-level security on the owner: Core's own role is the maintenance role the plan calls for, and backups, adoption and the platform's own work must see every tenant (TN1 forced it; TN3 stopped, see [Where the plan and the code differ](#where-the-plan-and-the-code-differ)). The application role is what enforcement filters. TN3 turns enforcement on for the tables of opened modules at each start; there is no API for it.

### Database roles

| Role | Used for | Row-level security |
| --- | --- | --- |
| Core's login role (the user in `DATABASE_URL`, `wmi` in the bundled database) | Migrations, adoption, maintenance, backups, and in TN1 everything else | Owns the tables, so it is not filtered in audit mode. In the bundled database it is a superuser, which no policy ever filters |
| `wemanageit_app` (`WMI_DB_APP_ROLE` to rename it) | Confined work (TN3): requests of opened modules inside a tenant. Core runs `SET ROLE` on the pooled connection before such work and `RESET ROLE` before any other | `NOLOGIN NOBYPASSRLS`, owns nothing, so every policy applies |

At each start `Adopt` prepares the application role: it creates it when Core's role may (superuser or `CREATEROLE`), makes Core's role a member, grants it `USAGE` on the schema, and makes its privileges on Core's tables exactly `tenancy.AppGrants` (TN3; TN1 granted every table):

| Tables | Privileges | Why |
| --- | --- | --- |
| `user_notifications`, `auth_api_keys` (the opened modules' tables, enforced) | `SELECT, INSERT, UPDATE, DELETE` | The opened modules' own data |
| `alerts`, `environments`, `notify_events` (tenant-owned, filtered to the tenant) | `SELECT` | What an inbox entry is about |
| `sessions`, `auth_settings`, `iam_settings`, `iam_groups`, `iam_group_members`, `iam_permissions`, `iam_roles`, `iam_role_assignments`, `section_policies` | `SELECT` | The sign-in, permission and section checks every confined request runs |
| `auth_challenges` | `SELECT, DELETE` | Single-use step-up proofs |
| `users` | `SELECT (id, username, status, role, section_prefs)`, `UPDATE (last_seen_at)` | The person's own row; `SELECT … FOR UPDATE` needs an update privilege on one column. Never password hashes or factors |
| Sequences of the first row's tables | `USAGE` | `nextval` for inserts |

Every other table, view and sequence of the schema has no privilege for it, and privileges it held from TN1 are revoked; a table created later is closed to it until a module that needs it is opened. The role is refused (not ready, so confined routes answer 503) when it can log in, is a member of any other role, owns tables of the schema, bypasses row-level security, or default privileges grant it anything. Its state is in `tenancy_settings` (`app_role_ready`, `app_role_problem`). From TN3 Core switches to it for confined work only (below).

How installations get it:

- **Docker Compose and the in-app upgrade** (bundled PostgreSQL, `wmi` is a superuser): automatic on the first start of this version.
- **Kubernetes or an external database where Core's role has `CREATEROLE`**: automatic.
- **Native installs and managed databases where Core's role only owns its database**: not automatic. Core starts normally, records why in `tenancy_settings.app_role_problem`, and keeps enforcement off. Single-tenant use is unaffected; inside tenants, the confined modules (notifications, API keys) answer 503 until the role is ready, on every start. A superuser runs once: `CREATE ROLE wemanageit_app NOLOGIN NOINHERIT; GRANT wemanageit_app TO wmi;` and Core grants the rest on its next start. Several installations in one PostgreSQL cluster share the role name; give each its own with `WMI_DB_APP_ROLE`. While tenancy is on or a tenant exists and the role is not ready, **Instance health** shows the warning "Tenant Pages Unavailable" with what to run (TN4).



## Capability switch

`tenancy_settings.enabled`, off by default. Platform staff with `tenants.manage` turn it on under **Security & access → Tenants** (`PUT /api/tenancy/settings`, a browser session with a fresh sign-in, audited as `tenancy.settings`). It is read from the database on every use, so every Core sees a change at once. While it is off no tenant can be created and the Tenants page offers only the switch; turning it off later stops new tenants but leaves existing ones and their members confined to their tenants.

## What TN2 puts in place

TN2 is tenant lifecycle and identity. The plan's recommended option was taken wherever the owner had not decided; each is listed under [Decisions](#decisions). Where the plan and the code disagreed, the code was followed and the difference is noted there too.

### Tables

`module_migrations('tenancy',2)` adds, all platform-global (see [Table inventory](#table-inventory)):

- `tenants`: `status_reason` (up to 500 characters, shown to members while suspended), `status_changed_at`, `status_changed_by`, `archived_at`, `retain_until`, `created_by`.
- `tenant_members`: `removed_at`, `removed_by`, `updated_at`. Members are removed by marking the row, never by deleting it (see [Staff and members](#staff-and-members)).
- `tenant_invitations`: one row per invitation, with the SHA-256 digest of its token (never the token), its role, note, expiry, and who accepted or revoked it.
- `tenant_sessions`: the tenant a browser session chose (`sessions.id`, cascade-deleted with the session).
- `tenant_policies`: each tenant's security policy: second factor required, session lifetime in hours (0 keeps the platform's, up to 720), IP allow-list (up to 50 networks).
- `tenant_support_access`: support access grants, with role (`admin` or `viewer`), reason, start, expiry and end.

### Staff and members

People stay platform-global (`users`); `tenant_members` says which tenants they belong to. Someone is **platform staff**, the platform tenant's people, when they have no membership row at all (everyone who existed before tenants, and everyone made the usual ways since) or an active row for the platform tenant. Everyone else is a **tenant member** only.

- A tenant member never sees anything of the platform: not the instance's pages, not its users, not other tenants, not even the version Core runs (`GET /api/me` leaves it out).
- When platform staff are added to a tenant, Core first gives them an explicit platform row, so joining a tenant never takes their platform access away. Adding someone who is already a member is refused; their role changes through the member, under the owner rules.
- A member removed from their only tenant keeps the (removed) row, so they never fall back to platform staff. Their sessions are deleted: they are signed out everywhere.
- Accounts made by accepting an invitation belong to the invitation's tenant only and are created with the instance role viewer; inside the tenant, their tenant role (owner, admin, operator, billing, viewer) is what counts.

Tenant roles: **Tenant Owners** manage everything about their tenant; **Tenant Admins** manage members, invitations and the security policy, but only owners make, change or remove owners or invite them, and a tenant always keeps one owner. Operators, billing and viewers read the tenant and its members; what they can do with servers and stacks comes with TN3.

### The request's tenant

Every authenticated request passes `auth.Protect`, and from TN2 `Protect` runs the tenancy gate (`tenancy.Gate`, installed with `auth.SetTenantGate`) after the person is known and before permissions. The gate reads the person's standing from the database in one batched round trip on every request (no cache): whether they are staff, their active memberships and open support access with each tenant's status and policy, and the session's chosen tenant and sign-in time. Then it picks the request's tenant:

1. The `X-WMI-Tenant` header (a slug, a tenant ID or `platform`), when sent.
2. An in-process call's tenant (a Flow run or job calling the API keeps the tenant it runs as).
3. The tenant the browser session chose (`POST /api/tenancy/switch`).
4. Otherwise the person's home: the platform for staff, their only tenant for a member of one, and none for a member of several or none, who must choose.

A tenant the person may not act in (another tenant, an archived one, one that does not exist, the platform for a member) is refused with one answer, 403 "You do not have access to that tenant", whichever it is. A session's stored choice that is no longer allowed falls back to the home. Query strings, cookies and paths never choose a tenant.

Outside the platform tenant:

- **Deny by default.** Only the routes in [`internal/tenancy/routes.go`](../internal/tenancy/routes.go) are served: the tenant's own pages (`/api/tenant…`), who the person is and their tenants, the choice, invitations they accept, ending their own support access, client error reports, and the person's own account security (password, factors, sessions). Everything else answers 404 until its module's queries are scoped by tenant (TN3). Unit tests check that list contains nothing of another module.
- **API keys and other tokens** act in the platform tenant only (403 inside a tenant). They were made by platform staff for the platform; per-tenant keys come with TN3.
- **The tenant's policy** applies to its members: an address not on a non-empty allow-list is refused (except reading one's own tenants, `GET /api/tenancy/me`, and the switch, so a session chosen for the tenant can always leave it), a session older than the tenant's lifetime is deleted (401), and without a second factor or passkey in the sign-in only the person's own account security is served (403 with `secondFactorRequired`).
- **Suspension**: reads continue; writes answer 403 with `suspended: true` and "This tenant is suspended, so it is read-only. Its servers keep running. Contact your provider to restore it."; the person's own account security still works.

Someone who must choose is served only their own account and the choice; every other request answers 409 with `chooseTenant: true`.

Because the gate reads the database on every request, suspension, removal, archive and the end of support access take effect on the next request of every open session in every Core, with nothing to invalidate.

### Sign-in

Both sign-in modes are on; there is no setting.

- **Shared sign-in** at the usual address. After sign-in the tenant is derived (staff: the platform; a member of one tenant: that tenant) or the person chooses among their own tenants. Nobody sees a tenant they do not belong to.
- **A tenant's own sign-in address**, `/t/<slug>`. The page shows only the slug typed in the address, never the tenant's name, so it confirms nothing. A password sign-in there sends `tenant` with the credentials: Core checks the password and, whatever the result, whether the person is an active member of that tenant (one query of the same shape for every input). A wrong password, an unknown person, an unknown tenant and someone else's tenant all answer 401 "Invalid username or password", count the same failure towards lockout, and take the same time within noise (`TestTenancyIdentity` measures it). After sign-in the page chooses that tenant. Passkey and single sign-on at a tenant's address sign the person in as usual and then choose the tenant, refused like any other choice when they are not a member. Platform staff use `/t/platform`.

Slugs are enumerable only as far as the sign-in address allows, which is not at all: no route answers differently for a tenant that exists.

### Tenant slugs

3 to 40 characters: lower-case letters, digits and single hyphens, starting with a letter (an all-digit slug would read as a tenant ID) and not ending with a hyphen; no `--` (punycode look-alikes). Reserved: `admin`, `api`, `www`, `static`, `platform`, every top-level route Core serves (`TestSlugsReserveRoutes` parses the routes the server and every module register, route constants such as `/dav`, and the web app's top-level pages, and fails when one is missing from the list in `internal/tenancy/slug.go`) and names that read as staff (`support`, `security`, `operator`…). Compared lower-case, unique, never changed, and never reused: tenants are archived, not deleted, so their slug stays taken and old links can never reach a new tenant.

### Invitations

`wmiti_` and 43 characters of randomness, shown once to whoever made the invitation; only the SHA-256 digest is stored. A link is for one tenant and one role, lasts 1 to 30 days (7 by default) and works once: accepting locks the invitation row, so two people racing for one link cannot both get it. It opens `/?tenant-invite=<token>`; the token travels in request bodies, never in an API path, so it stays out of request logs and the audit trail. A link is not tied to an email address or a person: whoever holds it can use it, so it is sent privately and revoked if it leaks.

- Unauthenticated routes (`POST /api/tenancy/invitations/offer`, `…/accept`) are limited to ten requests a minute per client address and 8 KB bodies, accepting also to ten a minute per link (whatever the address), and give one 404 for every link that cannot be used (unknown, used, revoked, expired, or for a tenant that is not active). An unknown link costs no password hash; hashing for new accounts is bounded like other public sign-up paths.
- Accepting signed in (`POST /api/tenancy/invitations/join`) adds the tenant to the person's own account, ten attempts a minute per person.
- Archiving a tenant revokes its open invitations; suspending it pauses them.

### Lifecycle

| Action | Who | Guard | Audit |
| --- | --- | --- | --- |
| Create (`POST /api/tenants`), optionally with the first owner's invitation | `tenants.manage` | Fresh sign-in for a browser session; tenancy on | `tenancy.tenant.create`, platform and tenant trails |
| Edit name, owner contact, external reference | `tenants.manage` | Fresh sign-in; current version | `tenancy.tenant.update`, both |
| Suspend, with a reason members see | `tenants.manage` | Fresh sign-in | `tenancy.tenant.suspend`, both |
| Resume | `tenants.manage` | Fresh sign-in | `tenancy.tenant.resume`, both |
| Archive | `tenants.manage` | Browser session only, fresh sign-in, the slug typed, retention 30 to 3650 days | `tenancy.tenant.archive`, both |
| Export (JSON) | `tenants.manage` | | `tenancy.tenant.export`, both |
| Members and invitations | `tenants.manage` (platform) or Tenant Owners and Admins (tenant) | Fresh sign-in; owner rules | `tenancy.member.*`, `tenancy.invitation.*`: the tenant's trail, and the platform's for platform actions |
| Security policy | Tenant Owners and Admins | Browser session, fresh sign-in; your own address stays allowed | `tenancy.policy.update`, tenant trail |
| Support access | `tenants.support` | Browser session only, fresh sign-in, a reason, 15 to 480 minutes | `tenancy.support.start`, `.enter`, `.end`, both |

API keys of staff may create, edit, suspend and resume tenants (automation for a provider's own systems); archive, support access and the switch need a browser session.

**Nothing is deleted.** Archive closes a tenant for good: nobody can enter it, its invitations are revoked, support access ends and its sessions leave it. Its row, members and slug stay, and `retain_until` records how long the operator keeps its data. Purging an archived tenant's data is a separate, guarded step that comes once that data is scoped by tenant (TN7 in the plan); TN2 has no purge.

**Workloads keep running while suspended; archive stops them (stage 8).** Suspension changes who may act, not what runs: no execution, Schedule or server is stopped. Archive, since stage 8, also stops the tenant's work and keeps its data: the flows module refuses to queue or start any run of a Flow whose tenant is archived (`flows/tenant.go`, the same check every trigger and the last check before a run pass), and every running container of the tenant on every server ever offered to tenants (each has a `tenant_nodes` row, so a server taken back is covered) is stopped by the platform right after the archive and again with every usage round (`internal/tenancy/archive.go`), which also stops what a restart policy or a reboot brought back and reaches servers that were offline or frozen. A stop follows the Change Calendar like any change on the server and is recorded as `tenancy.tenant.archive.stop` in both trails. Containers, volumes, networks, Stacks, Flows and their history stay. Before stage 8, archive stopped nothing. Executions and Schedules carry their tenant explicitly since TN1; TN2 adds no background loop (expiry of invitations and support access is a timestamp compared on use).

### Support access

Platform staff with `tenants.support` start a grant on a tenant (`POST /api/tenants/{id}/support`) with a reason and a duration, then enter the tenant with the switch. Since TN3 support access is always as a viewer and read-only in opened modules. The tenant's Activity shows who started it, why, until when, and when they entered and ended it. The grant ends at its expiry, when its holder ends it, or when the tenant is archived. It is used only after entering with the switch (the `X-WMI-Tenant` header alone is refused), so every use follows a recorded entry, and it cannot create invitations, which would let it outlive its grant. Support access is not held to the tenant's IP allow-list, session lifetime or second-factor rule (the platform's own sign-in rules apply), which is recorded in its audit entries.

### Audit trails

Platform actions on a tenant write two rows: one in the platform's trail (`audit.tenant_id = 1`, which staff with `audit.read` see on the Audit page) and one in the tenant's (`audit.tenant_id = <tenant>`), which its Owners and Admins read as Activity. A tenant's Activity shows only its own rows and never names another tenant; `TestTenancyIdentity` checks that. Every API call is also recorded in the platform trail by the audit module, as before.

### Request and response limits

Every new route decodes with the usual 2 MB cap and refuses unknown fields; the unauthenticated and sign-in routes add the limits above. List endpoints return `[]`, never `null`.

## What TN3 puts in place

TN3 lets tenant members use modules beyond their tenant's own pages, one module at a time, and only where the module's data can be kept inside the tenant by the database itself. A module is either open inside tenants, completely, or closed there; nothing is half open.

### The allow-list

[`internal/tenancy/open.go`](../internal/tenancy/open.go) lists the opened modules: for each, its routes, the lowest tenant role each route needs, the section of the tenant view it shows in, whether its database work is confined, and the tenant-owned tables it uses. The gate (`tenancy.Gate`, run by `auth.Protect` for every request) serves a request inside a tenant other than the platform only when its method and path match a listed route (or one of the few routes served in every tenant, such as `/api/me`); anything else answers 404, as if the route did not exist. A route below the person's tenant role answers 403. Closed is the default: a new module, or a new route of an opened one, stays closed inside tenants until it is added to the list, and `TestTenancyOpenModules` fails when a listed route has no isolation check.

### The caller's tenant

Handlers read the request's tenant only from the request context (`tenant.Of(ctx)`), which the gate sets after checking the person's membership. Nothing reads a tenant from a request body, a path or a header: the `X-WMI-Tenant` header and the session's choice are inputs to the gate only. An API key belongs to the tenant it was made in (`auth_api_keys.tenant_id`) and acts there only; the gate refuses a key whose header names any other tenant, the platform included, with the same answer as an unknown tenant.

### Confined work

Database work of an opened module's request is **confined**: the gate marks the context (`tenant.Confine`), and the pool hook (`platform.PrepareTenant`) runs it on a connection that has `SET ROLE wemanageit_app` and `app.tenant_id` set to the tenant. Every other piece of work runs `RESET ROLE` first, so a pooled connection never carries the application role into work that is not confined. The opened modules' tables are in enforcement mode (`tenant_enforce`, no exception for an unset tenant), so confined work reads and changes only its tenant's rows whatever its queries say, and a query with no tenant set returns no rows and cannot write. Core's own role is not filtered, so background work, backups and the platform keep working as before.

The `tenant_id` column default became `COALESCE(NULLIF(current_setting('app.tenant_id', true), '')::bigint, 1)`: a row written without naming its tenant belongs to the session's tenant, and to the platform where none is set, as before. Changing the default is a catalog change with no table rewrite.

If the application role is not ready (see [Database roles](#database-roles)), confined routes answer 503 with "This page is not available yet: the platform's database is not ready for tenants. Contact your provider.", rather than run unfiltered. Work confined without the application role fails in the pool hook (`platform.ErrNoAppRole`).

The handlers of opened modules also filter by tenant in their queries, so their answers are right in audit mode too; enforcement is the guarantee, the query filter the courtesy.

### Roles and rights inside a tenant

Inside a tenant a person acts with the instance role their tenant role maps to, and never as an administrator, whatever their platform role:

| Tenant role | Acts as | Rights added (tenant-safe only) |
| --- | --- | --- |
| Tenant Owner | Operator | Every tenant-safe right (19) |
| Tenant Admin | Operator | Every tenant-safe right except `changes.override` and `databases.sensitive` (17) |
| Operator | Operator | `deployment.operate`, `security.analyze`, `backup.operate`, `inventory.manage`, `observability.write`, `builds.create`, `incidents.manage`, `notifications.read`, `changes.manage` (9) |
| Billing | Viewer | `costs.read` (and, as a viewer, the tenant's logs and metrics, read-only) |
| Viewer | Viewer | None |

`auth.TenantRoleRights` holds the table and `TestTenantRoleRights` checks that it grants only tenant-safe rights. A request inside a tenant is capped like a scoped key: groups and resource permissions cannot raise it. An API key acts with the lower of its own role and its maker's mapped role, and can be made only up to that role. Its tenant role is lowered the same way (`keyTenantRole`): an operator key acts as a tenant Operator and a viewer key as a Viewer, whoever made it, so no key passes the route minimums or the tenancy module's checks for Owners and Admins, nor brings their rights. The maker's tenant role is read on every request, so lowering or removing them takes effect on the key at once. Platform rights never apply inside a tenant.

**Support access** is as a viewer: starting it with any other role is refused, a grant made as an admin before TN3 acts as a viewer, and it is read-only in opened modules ("Support access is read-only"), since what it could write would outlive the grant.

### Sections per tenant

The tenant view's sections (`tenancy.SectionCatalog`): Overview, Notifications, Members, Invitations, Activity, Security Policy, Sections, API Keys and Your Account. Overview, Sections and Your Account are always shown; Invitations, Activity, Security Policy and Sections are for Tenant Owners and Tenant Admins only.

- **The platform withholds.** Platform staff with `tenants.manage` withhold sections from a tenant on the Tenants page (`PUT /api/tenants/{id}/sections`, recent sign-in, audited in both trails). A withheld section is closed for every member, owners included: its routes answer 404 in that tenant. This is the plan's maximum set per tenant, and it always wins.
- **The tenant hides.** Tenant Owners and Tenant Admins hide sections from operators, billing members and viewers (`PUT /api/tenant/sections`, audited in the tenant's trail). This tidies the view and is not a permission, like Sections on the platform.

Both live in `tenant_sections` (platform-global, one row per tenant, audience and section; rows are updated, never deleted). `GET /api/tenant` returns the sections the person sees, and the tenant view shows only those tabs.

### Open and closed modules

| Module | Inside tenants | Why |
| --- | --- | --- |
| Tenancy (the tenant view: overview, members, invitations, activity, security policy, sections, usage, and since TN5 its servers, their containers, logs and metrics, its inline Compose Stacks, and start, stop, restart, remove and create of its own containers and Stacks; since TN6 its branding, its own domains and the getting started list) | Open | TN2's pages; the module's queries always name the tenant. Not confined: it reads platform-global tables (memberships, policies) that the gate itself needs |
| Notifications inbox (`/api/notifications`) | Open, confined (`user_notifications` enforced) | A member's inbox in this tenant only. Background producers (alerts, Notifications routes) still write the platform's rows, so a tenant's inbox stays empty until those modules open (below) |
| API keys (`/api/me/api-keys`) | Open, confined (`auth_api_keys` enforced) | Keys made in a tenant act only there, below the maker's tenant role |
| Notification settings, quiet hours, contact methods | Closed | They change platform-global contact methods and delivery |
| Global search, Ctrl+K, saved and recent searches | Closed | Scoped by tenant since TN5 ([Shared services](#shared-services-scoped-by-tenant-tn5-part-two)): documents carry their source row's tenant and every query inside a tenant is limited to it. It stays closed until a module whose documents it would show is open inside tenants; text sources stay refused there |
| Quick Access | Closed | The tenant view has no Quick Access bar, and its page keys name platform pages |
| Live updates (`/api/events`) | Open, confined (no tables of its own) | Since TN5 every event names its tenant, and a stream inside a tenant hears only its own tenant's events, and of those only paths the person could open there ([Shared services](#shared-services-scoped-by-tenant-tn5-part-two)) |
| The WebSocket (`/api/ws`) | Closed | It replays requests to modules that are closed inside tenants, and its job subscriptions name executions, which are closed |
| Groups, IAM, resource permissions | Closed | Groups become per-tenant objects with identity per tenant (TN4) |
| MCP and MCP keys | Closed | Tools reach modules that are still closed |
| Servers, stacks, containers (node-level modules) | Closed (a tenant reads its servers, containers and inline Stacks, and acts on its own containers and Stacks, through the tenant view: [A tenant's servers](#a-tenants-servers-tn5-part-three), [A tenant's Stacks and its own containers](#a-tenants-stacks-and-its-own-containers-tn5-part-four)) | The modules' own pages stay the platform's: the Servers list and a server's page read `environments` and the agents' snapshots as the platform (host facts, every container), the Containers module's deployments, duplicates, volumes, exec, files and image pulls act on the node, and Stacks carry bundles, host files, Git, commands, shared values, bindings and take-over, none of which a tenant may use. The tenant view covers what a tenant may do there with routes of its own instead |
| Swarms, Kubernetes, terminals, files, packages, Fail2ban, CrowdSec, firewall, backups of host paths, Proxmox, host scripts | Closed, and refused by the workload policy | They act on the node, not on a tenant's containers; a shared node cannot give them to a tenant |
| Flows, Actions, Automation, schedules, webhooks | Closed | Runs reach nodes and platform resources; matching Flows to the event's tenant is still to do. A run made in a tenant's context now reaches only nodes offered to the tenant, under the workload policy |
| Observe workspace | Closed (a tenant reads its containers' logs and metrics through the tenant view: [Logs and metrics](#logs-and-metrics-tn5-part-three)) | Dashboards, saved queries, alerts, rules, data sources, tails and the WebSocket panels are the platform's; external data sources cannot be shown to filter by owner |
| Uptime, status pages, incidents, alerts, compliance, vulnerabilities, inventory, costs, changes, builds, databases, websites, plugins, AI | Closed | Each needs its background producers, loops and caches scoped before it can open completely |
| Cloud (provider connections, cloud servers) | Closed | Installation-wide: one kill switch and settings, and its rights are platform-only. Its leader loop runs with no tenant in its context, so it works as the platform tenant; `TestTenancyRouteIsolation` fails if a Cloud route is opened |

Closed modules are not hidden behind a menu only: their routes answer 404 inside tenants, for sessions and keys alike.

### Caches, search, events and rate limits

- **Live updates.** Since TN5 a write inside a tenant publishes an event that names the tenant, which only that tenant's streams and the platform's hear (see [Shared services](#shared-services-scoped-by-tenant-tn5-part-two)).
- **Search.** Since TN5 a write inside a tenant queues its search types as the platform's writes do, and the indexer takes each document's tenant from its source row. Search stays closed inside tenants.
- **Caches.** Opened modules cache nothing outside the database.
- **Rate limits.** Sign-in and token limits are keyed by person and address, which are platform-global, as in TN2. A tenant's API rate is its `api_requests` quota (TN4), counted per Core.

### Audit

Every API call is still recorded by the audit module in the platform's trail, now with the tenant in its details; the entry is written as the platform, so confined work never writes it.
## What TN4 puts in place

TN4 (this branch) adds plans, quotas and metering, and three items from the TN3 review. Per-tenant identity providers, groups, tenant domains and support consent are still to come (see [Remaining work](#remaining-work-by-phase)).

### Plans and quotas

`module_migrations('tenancy',4)` adds four platform-global tables (see [Table inventory](#table-inventory)): `tenant_plans` (a named set of limits, versioned, archived rather than deleted), `tenant_quotas` (each tenant's plan and its own overrides, versioned; never the platform tenant), `tenant_usage_daily` (one count per tenant, day and kind) and `tenant_quota_states` (the level last told per tenant and kind). None holds prices, invoices or payment data: billing is outside Core, and reads the usage API.

A limit has a **warning level** (soft) and a **limit** (hard), each a whole number or none. An override for a kind replaces the plan's limits for that kind entirely. The platform tenant never has limits, and a tenant without a plan or overrides has none, so an installation that sets none behaves exactly as before.

| Kind | Counted from | Enforced |
| --- | --- | --- |
| `members` | `tenant_members` rows not removed | Yes, on `tenant_members` |
| `servers` | `environments` rows | Yes, on `environments` |
| `stacks` | `stacks` rows | Yes, on `stacks` |
| `flows` | `flows` rows | Yes, on `flows` |
| `flow_runs` (per calendar month, UTC) | `jobs` of kind `flow.run` started this month, or the days recorded this month if more (execution retention may delete runs) | Yes, on `jobs` (Flow runs only) |
| `api_keys` | `auth_api_keys` rows not expired | Yes, on `auth_api_keys` |
| `backup_storage` (bytes) | `backup_snapshots.bytes` | Warns only |
| `ai_tokens` (per calendar month) | `ai_usage` input and output tokens this month | Warns only |
| `sessions` | Active sessions of the tenant's members | Warns only |
| `containers`, `container_memory` (bytes), `container_cpus` (thousandths of a CPU), each per server (TN5) | The tenant's containers on the server and the sum of their limits, read from the server's agent ([Caps](#caps-on-a-tenants-containers-tn5-part-four)) | Yes, in Core when the tenant creates a container or deploys a Stack; a limit only, not metered |
| `api_requests` (per minute) | Requests the tenancy gate lets through, per Core, per calendar minute; requests it refuses (address, second factor, closed route, role, suspension), the person's own account, choosing a tenant and the platform's support access are not counted | Yes, in the gate (429 with `Retry-After`, the seconds left in the minute); support access is never refused |

### Where quotas are enforced

Each enforced kind has one place: a `BEFORE INSERT OR UPDATE OF tenant_id` trigger, `wmi_quota_<kind>`, on its table ([`internal/tenancy/quota.go`](../internal/tenancy/quota.go)). It fires only for rows of a tenant other than the platform (`WHEN (NEW.tenant_id <> 1 …)`), reads the tenant's effective limit (`wmi_quota_limit`), takes a transaction advisory lock per tenant and kind, counts the tenant's rows and refuses the row that would pass the limit with SQLSTATE `WQ001`. Because it is the table that refuses, it covers every creation path without new code in the modules: every route, API keys, Flows and automation, bulk and import inserts (earlier rows of the same statement count), trash restores and clones, a row moved between tenants (an update of `tenant_id` counts as a creation there) and a row that starts counting again (a removed member restored, `removed_at` set back to null). Two creations at once queue on the lock and the second counts the first, so both cannot pass. The function runs as its owner, so confined work, which sees only its tenant's rows, is still counted against all of them. The quota functions run with Core's schema and then the session's temporary schema as their search path, so a temporary table never stands in for a table they read, and nobody but their owner (Core's role) may call them: the application role cannot read another tenant's limit through `wmi_quota_limit`. A limited tenant's row is refused outside a read committed transaction (SQLSTATE `0A000`), because only there does the count after the lock see a creation committed meanwhile; Core writes in read committed only. Modules opened later are covered the same way; a kind added later is one more entry in `Kinds`.

The pool's query tracer notices `WQ001`, and the `QuotaRefusals` middleware turns whatever error the handler then wrote into `409` with `{"error": "This tenant has reached its limit of 3 servers. Remove one, or ask the platform for a higher limit. Nothing was removed or stopped.", "quota": {"kind", "limit"}}`. The public invitation page maps it itself.

Core installs the triggers at each start under the tenancy schema lock with a 3 second lock timeout, only when one is missing, disabled or its definition changed (a fingerprint in the trigger's comment), so an unchanged start takes no lock. No code outside tests disables triggers (`TestNothingDisablesQuotas`). A table too busy to lock is skipped and logged; while any tenant has a plan or limits, Instance health warns ("Tenant Limits Not Enforced", administrators only) for every enforced kind whose trigger is missing or disabled, so Core never runs without a limit silently. Database snapshots leave the quota functions and triggers out: a restore recreates the tables without them and loads every row, even a tenant over a limit lowered since, and Core reinstalls them on its next start, which a restore is followed by.

Lowering a limit below current use never removes or stops anything: existing rows stay and run, and only new ones are refused. The Quota tab and `PUT /api/tenants/{id}/quota` (`below`) say which kinds are over.

### Metering

The **tenant-usage** loop runs on the active Core every 15 minutes (`MeterOnce`). It does nothing without an open tenant. Each kind is one grouped scan with a 15 second statement timeout, so one tenant's size never makes another's count slower than the scan itself; it stores only counts. It records each tenant's highest use of the day (Flow runs: the runs started each of the last two days), tells a tenant's active Owners in their tenant inbox and platform staff with an alert of type `tenant_quota` (administrators only, through Notifications and Alerters) when use first reaches the warning level or the limit, records the level so each rise is told once (only the round that changes the recorded level tells, so two Cores metering at once during a leader handover do not both tell), and deletes daily usage older than 400 days in batches.

### API and rights

| Route | Who |
| --- | --- |
| `GET`, `POST /api/tenancy/plans`, `PUT /api/tenancy/plans/{plan}` | `tenants.quotas` (new, separated, platform only); writes need a recent sign-in and are audited (`tenancy.plan.create`, `tenancy.plan.update`; tenants on a changed plan get `tenancy.quota.plan` in their Activity) |
| `GET`, `PUT /api/tenants/{id}/quota` | `tenants.quotas`; the write needs a recent sign-in and the version, and is audited in both trails (`tenancy.quota.update`). `tenants.manage` no longer covers it |
| `GET /api/tenancy/usage` | `tenants.quotas`: the 20 tenants using most of each kind |
| `GET /api/tenancy/usage/daily` | `tenants.quotas`: the usage API for billing, one row per tenant, kind and day, up to 366 days |
| `GET /api/tenant/usage` | Inside a tenant, its Owners, Admins and Billing members: its own plan, limits, use and 90 days of history, from its own rows only. The new section `tenant/usage` (Usage) shows to Billing members as well as Owners and Admins |

A tenant never sees another tenant's usage, plan or limits, or platform totals; the platform routes answer 404 inside tenants like every closed route.

### TN3 review items

- **Identity notices inside a tenant.** Alerts, their deliveries and inbox rows are written as the platform (as `audit.start` does), so a second factor, passkey or recovery codes set up from inside a tenant no longer stamps platform rows, administrators' included, with the tenant. The person's own notice goes to their tenant's inbox when they are a member of that tenant and not platform staff; everyone else's rows stay the platform's.
- **API key audits.** `auth.api-key.create` and `auth.api-key.revoke` carry the tenant in their details.
- **Health warning.** While tenancy is on or a tenant exists and the application role is not ready, Instance health warns ("Tenant Pages Unavailable") and says what to run.
## Isolation tests

| Test | Checks |
| --- | --- |
| `internal/tenancy` `TestAdopt` | A populated schema is adopted without a rewrite, every row is the platform's, policies are in audit mode, a second start changes nothing, `tenant_members` is empty, the switch is off |
| `TestRowLevelSecurity` | Raw queries as the application role with the wrong tenant see, update and delete nothing; inserting for another tenant is refused and a defaulted insert lands in the session's tenant; the right tenant and an unset tenant see everything; Core's role is never filtered |
| `TestPoolSetsTenant` | The pool hook sets `app.tenant_id` from the context, switches back, counts ambient work; tenant 2 through the pool sees nothing as the application role |
| `TestEnforceSwitch`, `TestShared`, `TestOwn`, `TestRollback`, `TestRegistry`, `TestMiddleware` | Enforcement and back, shared reads, the helper, the rollback, the registry's lists, request tenants |
| `internal/server` `TestTenancyInventory` | Every table classified; every adopted table has `tenant_id` and its policy; a restart changes nothing |
| `TestTenancyUpgrade` | A populated database rolled back to before TN1 upgrades with every row unchanged apart from `tenant_id = 1` |
| `TestTenancyIdentity` (TN2) | Tries to break identity isolation with three tenants: slugs that are reserved, malformed, too long or differ only in case; invitation reuse, guessed and malformed tokens, and six people racing for one link (one account made); a tenant member reaching platform routes, other tenants by ID, slug, `platform`, encoded paths, query strings and cookies in the header and the switch (one answer for all); editing another tenant's member; a forged session binding; tenant sign-in addresses for a non-member, an unknown tenant, a wrong password, an unknown person and `platform` (same answer, timing compared); API keys inside a tenant; an operator without `tenants.manage`; joining with an existing account and the choice it forces; owner rules and the last owner; writes racing a suspension (none lands after it); suspension seen by an open session, reads kept, invitations paused; support access in both trails, refused writes as viewer, ending it; removal signing out a member of one tenant who never becomes staff; staff joining a tenant staying staff; archive needing a fresh sign-in and the typed slug, revoking access, keeping members and the slug; nothing of another tenant in a tenant's trail; the gate's cost |
| `internal/tenancy` `TestSlugProblem`, `TestSlugsReserveRoutes`, `TestMatchRoute`, `TestPolicyAllows`, `TestStandingPick`, `TestInvitationTokens` (TN2) | Slug rules; every top-level route Core serves is a reserved slug; route matching with encoded slashes, and that every route served inside tenants is a tenancy route or belongs to a confined module with enforced tables; allow-lists; the tenant choice; tokens |
| `TestTenancyRouteIsolation` | One subtest per API route, generated from the API catalog the OpenAPI document is built from: routes opened inside tenants are tried by `TestTenancyOpenModules`, the rest are closed (404) and skipped |
| `TestTenancyOpenModules` (TN3) | Two tenants with owners, an operator, viewers, someone in both, API keys and platform staff, with data in both and on the platform: lists, guessed IDs (answer, effect and timing), read-all, key deletion and keys used across tenants; closed modules, the live socket and websocket answering 404; sections withheld by the platform (404) and hidden by an owner (view only); every allow-listed read by every role with no marker of the other tenant or the platform; the application role with no tenant reading and writing nothing in the opened tables; suspension (reads work, every write refused with the notice); support access seeing what a viewer sees and changing nothing; platform staff acting in a tenant as their tenant role; the gate's and the guard's cost. Since TN5 part four also a shared server with an enrolled fake agent that verifies, policy-checks and records every task: every opened container and Stack write tried by a hostile owner with each field class the policy refuses (Engine configurations and Compose files), other tenants' IDs, a viewer, suspension and support access, with nothing outside the policy reaching the agent, nothing saved for a refused Compose file, caps refusing at the limit, typed confirmations and volume removal limited to the tenant's own. Fails when a route on the allow-list has no check |
| `internal/tenancy` `TestConfined` (TN3) | Confined work runs as the application role and sees, changes and writes only its tenant's rows of an enforced table; other work and the platform's run as Core's role; a defaulted insert lands in the tenant; without the application role confined work fails |
| `TestAppGrants` (TN3) | The application role ends with exactly `AppGrants` whatever it had before (no closed module's or platform table, no password column, no `setval`), a second start changes nothing in the catalog, and a role that can log in is refused |
| `TestKeyTenantRole` (TN3) | No API key acts as a Tenant Owner or Tenant Admin; a key acts with its maker's tenant role lowered to its own |
| `TestSectionCatalog` (TN3) | The web app names every section; who sees what with sections withheld and hidden |
| `internal/tenancy` `TestQuotaTrigger`, `TestQuotaConcurrent`, `TestQuotaInstall`, `TestNothingDisablesQuotas`, `TestQuotaKinds` (TN4) | A limit refuses the row that would pass it from a single insert, a bulk insert (nothing of it lands), a move between tenants and the application role; updates within a tenant pass; the platform and tenants without a plan are never refused; an override replaces or removes the plan's limit; lowering a limit removes nothing; a removed member restored counts again; eight creations racing for the last slot let exactly one through; installing again changes nothing, a disabled trigger is enabled again, the rollback removes them; no code disables triggers; the web app names the same kinds |
| `internal/server` `TestTenancyQuotas` (TN4) | Every enforced table has its trigger; plans and quotas validated, versioned and audited in both trails; the API key and member limits refusing with the 409 body from a confined route, the public invitation page and the platform's member route; lowering a limit keeping every key; the meter recording the day and telling the owner and platform staff once; the usage API, overview and a tenant's own usage; the TN3 review items (identity notice in the tenant inbox and never on the platform's rows, the tenant in API key audits, the Health warning); the API rate answering 429 with `Retry-After` || `internal/modules/auth` `TestRightScopes` | Every right has a scope flag |
| `TestAutomationWorkspaces` (extended) | A trash snapshot without `tenant_id` restores, owned by the platform |
| `internal/modules/search` `TestSearchByTenant` (TN5) | Servers and containers of the platform and two tenants on one shared node: each document's tenant comes from its row, or from the tenant label and name together (a forged label or a tenant-shaped name alone stays the platform's); inside a tenant every role, query, facet count and guessed ID finds only that tenant's documents; text sources and plugins' live search do not answer there; the platform finds everything |
| `internal/modules/live` `TestTenantStreams` (TN5) | Streams on the platform and in two tenants, with writes through triggers, `Watch` and `Publish` in each: a tenant hears its own events whose paths are open to it, never another's, the platform's or an execution; the platform hears all |
| `TestTenancyOpenModules` (extended, TN5) | Live streams of an owner and a viewer in alpha, an owner in bravo and platform staff, with writes in each: nobody in a tenant hears another tenant's or the platform's change |
| `internal/tenancy` `TestCachesKeyedByTenant`, `TestLabelReaders` (TN5) | Reads Core's code: no process-wide cache of tenant rows without the tenant in its key, platform caches filled as the platform; every reader of WeManageIt's Docker labels is listed with what it does on a tenant's container |
| `TestTenancyOpenModules` (extended, TN6) | Branding, domains and getting started with two tenants, every role, API keys and platform staff: colours that fail contrast, oversized and non-image uploads (SVG with script, HTML) refused; the logo served as PNG with `nosniff` to members only; guessed and foreign domain IDs answering word for word like missing ones; a claim of Core's own name or of another tenant's verified domain getting the one answer; the five-domain cap; on a verified domain, sessions, headers, switches and API keys of another tenant refused, platform staff not staff there, a non-member's password sign-in failing even when the body names their own tenant, another tenant's invitation unusable, routes outside the domain's list answering 404; a session issued on the domain refused on the shared address, on another domain and once the domain is removed; a domain verified behind the cache's back pinning at once; names under and above Core's and public suffixes refused; the public brand only on the domain; suspension and support access refusing every write; the Branding and Domains takedowns; removal unmapping at once; every change in the tenant's Activity |
| `internal/tenancy` `TestContrast`, `TestSignInText`, `TestCleanImage`, `TestNormalizeDomain`, `TestDomainInUse`, `TestRequestHost`, `TestDomainToken`, `TestDomainHosts` (TN6) | Contrast arithmetic and the accent rule (Graphite's own accents pass); plain sign-in text without bidirectional or invisible format characters; images decoded and re-encoded (an appended script is gone), refused when not PNG or JPEG or out of bounds; domain and Host normalisation (IDNA, ports, addresses, wildcards, local names, public suffixes); Core's names and those under and above them refused; what a tenant domain serves and what answers 404, and that what it serves carries `OnDomain` |
| `internal/tenancy/workload` `TestOwnerOf`, `TestLabelsUntrusted`; `internal/modules/containers` `TestTenantLabelsIgnored` (TN5) | Ownership needs the label and the name; any tenant label or tenant-shaped name makes WeManageIt's labels untrusted; shared bindings, run options and build links are ignored and dropped on such a container |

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

Adoption of a full Core (`TestTenancyInventory` and `TestTenancyUpgrade` log it): 511 tables, of which Adopt changes 506 (the other five already have `tenant_id` from their own module, `jobs`, `schedules` and `flows` among them through `tenancy.Own`, so Adopt only records them), in 0.6 s on a new installation and 1.0 s when upgrading a populated one (measured on a busy shared machine), once; 33 ms on every later start, when it only reads the catalog. Each Core start in the server tests pays the first figure, which adds roughly two minutes across CI's server shards.

### TN5

A single-tenant installation sends no tenant work, so the gate in front of every agent task costs it one context lookup: 3.8 ns and no allocation per task (`BenchmarkPlatformTaskGate` in `internal/modules/agents`), against a task round trip of milliseconds. The `tenant_id` indexes are built once, online; the five add one index entry per row written to those tables. Tenant tasks pay one indexed query for the server's offer and, when they publish host ports, one extra round trip to the agent to list the ports in use.

### TN2

`TestTenancyIdentity` logs both. A request inside a tenant (`GET /api/tenant`, through sign-in, the gate and the handler) took 1.8 ms on average over 100 requests on the development machine; the gate adds one batched round trip of three small indexed queries. Sign-in refusals at a tenant's address took 2.7 to 5.0 ms for every kind (the test build hashes with a low cost; in production the password hash, run for every attempt, dominates and is the same for all).

## Expected scale

Designed for tens to low hundreds of tenants per installation, each with up to a few hundred servers, sharing one database and one set of Cores. Row-level security with a `bigint` column and per-tenant composite indexes (TN3) holds at that size; schema-per-tenant or database-per-tenant are not planned. The largest tables (`audit`, `jobs`, `uptime_beats`, `host_metrics`, `notify_runs`, `flow_node_runs`) get `(tenant_id, …)` indexes in TN3 where their queries filter by tenant.

## Valkey keys

Not namespaced by tenant in TN1. In Core's Valkey (once the Valkey add-on, now retired), every key and channel starts with `wmi:<schema>:`:

| Key or channel | Holds | Tenant concern |
| --- | --- | --- |
| `limit:auth:<subject>` (`name:<username>`, `user:<id>`, client address, `step-up:…`, `passkey:…`, `invite:…`, `federation:…`, `backchannel:…`, `link:…`, `desktop-token:…`, `route:…`) | Sign-in and token rate limits | People are platform-global, so limits stay global |
| `state:<version>:<kind>:<server>` and `state:<version>:lock:<kind>:<server>` | Each server's cached state ([Cache](CACHE.md)) | Keyed by server UUID and holding every container on the server, every tenant's included. Only the platform's Servers pages read it; when Servers open inside tenants, a tenant's view must be filtered to its own containers (`workload.OwnerOf`) after the read, not cached per tenant |
| `live` (channel) | Live-update events | Each event carries its tenant (`t`, omitted for the platform); fan-out filters by tenant first, then per person (TN5). The channel carries paths only, never data |
| `jobs.wake` (channel) | Wakes the execution dispatcher | Carries no data |
| Client names `core:<id>` and `cache` | Connection names | None |

## What TN5 puts in place

TN5 (this branch) is the data plane: what a tenant's work may do on a node, enforced by Core and again by the agent. It starts with the threat model below, which was written first.

### The workload policy

One policy, in [`internal/tenancy/workload`](../internal/tenancy/workload), used by every path that sends work to a node, not per module:

- **Core** runs `workload.Prepare` on every agent task sent for a tenant, in the one place every task passes (`agents.Module.start`, which queues tasks for agents). It sets the task's tenant, names what the task creates (`t<tenant>-<name>`, from the tenant's short name; never a full name from the tenant), adds the tenant's label (`io.wemanageit.tenant`), forces list filters to that label, refuses labels under reserved prefixes (`io.wemanageit.`, `com.docker.` and the like), and then checks the result exactly as the agent will. A task is a tenant task when its context's tenant (`tenant.Of`) is not the platform, so a module cannot forget it.
- **The agent** runs `workload.Check` on every task that carries a tenant before anything runs, whatever Core sent, and then checks on the node what Core cannot: every existing container, network or volume the task touches must carry the tenant's label and a name Core gave the tenant (an object of another tenant or of the platform answers exactly as a missing one), and the task then runs against the full ID the agent resolved, so a reused name or a short ID prefix cannot reach another object in between. A container is created only from an image already on the server that carries no reserved label (a container inherits its image's labels), named by its image ID. A Compose task is refused when its project holds a container that is not the tenant's, and the file is read a second time by the agent's Compose restrictions, and as Compose itself resolves it, before anything runs. A published host port must not be one that a running container of anyone else publishes. A tenant task must be signed: an agent with no pinned task key refuses tenant work. Tenant tasks, of all tenants together, run at most three at once on an agent, in slots of their own rather than the four operation slots the platform's work uses, so a tenant's long Compose runs (health checks, grace periods) cannot keep the platform's work on the server waiting; a fourth is refused with "This server is busy with other tenant work".
- **Field by field.** Docker reads JSON field names without regard to case and takes the last of two spellings, so the policy knows each Engine API field by its exact name only: any other key is refused, whatever its value. Fields an empty value changes (`MaskedPaths: []` unmasks `/proc`) are refused when present at all, and fields Docker reads in more than one form (`CapAdd` as one string) must be lists. `TestEngineFields` lists every field of the objects the policy reads and fails when one is neither allowed nor refused. Docker reads a request in the API version its path names, and older versions change defaults the policy relies on, so a tenant request names no version (Core sends none) or 1.44 and later.
- **The task carries the tenant.** `agentprotocol.Task.Tenant` is covered by Core's task signature as a new message version (`wmi-task/2`); platform tasks keep version 1. An agent from before TN5 ignores the field, so it cannot verify a tenant task and refuses it; Core does not send it one anyway (below).

What the policy allows, and nothing else: Docker requests to list, inspect, read the logs, statistics and processes of, start, stop, restart, kill, pause, unpause, wait for and delete the tenant's containers; create containers; create, inspect, list, connect, disconnect and delete the tenant's bridge networks; create, inspect, list and delete the tenant's local volumes; and Compose files sent inline (`compose` tasks: validate, deploy, create, images, down) under a project named `t<tenant>-<name>`. A container must set a memory, CPU and process limit and join only the tenant's networks or none; the full list of what is refused is the threat model's table. Compose files are validated against an allow-list of settings; a setting not on it is refused, so a Compose feature added later is refused until it is reviewed. Images are not pulled for tenants ([Registries and image pulls](#registries-and-image-pulls-tn5-part-three)).

**What the signed tenant protects.** Core holds the task key, so the signature proves a task came from Core, not that Core is honest. It keeps the tenant from being stripped or changed in transit (a `wmi-task/1` message without the tenant no longer verifies), and binds the task to one agent, one deadline and one run (a replay on another agent or later is refused). The agent's own check guards against a mistake in Core's tenant path. It does not guard against a compromised Core: that Core can sign platform tasks, which carry no tenant and may act on any object on the node, tenant objects included, because platform staff operate the node. Only `-docker-restricted` limits what platform tasks can do there ([Security 18](security/18-agent-trust.md)).

**One gate.** `agents.Module.start` is the only function that queues agent tasks and the poll the only place that signs them; `TestTenantGateIsTheOnlyWayToAgents` reads the code and fails when a task is queued or signed anywhere else, so a new module, Flow step, plugin or scheduled job cannot reach agents around the gate. Work done for a tenant must run with the tenant in its context (`tenant.Of`): a job that runs a tenant's work as the platform is not gated.

**Older agents.** Agents report the policy version they enforce (`X-WMI-Agent-Tenancy`); Core sends tenant work only to agents that report at least the current one, so an older agent never receives it. The policy was at version 2 after the TN5 part four review tightened it (CPU, process and health check limits, published port and replica counts, proxy labels, Compose variables without a value). Version 3 (stage 8) requires a bounded log size on every tenant container and Compose service, and the network fence below; an agent reports it only when it runs with `-host-root` (the fence needs the host's `nft`), so agents that enforce an older version, or cannot fence, receive no tenant work.

**The network fence (stage 8).** The agent keeps an nftables table of its own, `wmi_tenants` (`internal/agent/tenantnet.go`), with a set of every tenant network's subnet (a network counts only when its label and its Core-given name agree). On the forward hook it accepts replies and traffic within one network, lets DNS through to the resolvers the node's `resolv.conf` files name, and drops traffic from tenant subnets to link-local and metadata addresses (`169.254.0.0/16`, `100.100.100.200`, `fe80::/10`, `fd00:ec2::254`) and to private ranges (`10/8`, `172.16/12`, `192.168/16`, `100.64/10`, `fc00::/7`); on the input hook it drops tenant traffic to the node itself. A drop in any nftables table drops the packet, so Docker's or the firewall's own tables cannot lift it. The table is replaced in one transaction before every tenant task (a task is refused when it cannot be), after every tenant task, and every minute while tenant networks exist, so it comes back after a reboot. A tenant Compose deploy first creates its networks and containers without starting them, then loads the fence, then starts them, so no tenant container runs on a network the fence does not cover. Built from parsed addresses only.

**Log size (stage 8).** Core sets `json-file` with `max-size` 10m and `max-file` 3 on a tenant container or Compose service that names no logging; a tenant may choose `json-file` with a `max-size` up to 100m, `local` or `none`, and at most 10 files. The agent refuses a tenant container or Compose service without a bounded log size.

**Disk (stage 8).** The plan kind `container_disk` (Container Disk per Server) caps the disk a tenant's containers (writable layers) and volumes take on one server, from Docker's `/system/df` asked as the platform (the report is node-wide, so it is never asked as the tenant), counting an object for a tenant only when its label and name agree. Disk cannot be known before work runs, so once the tenant reaches the cap new containers and Stack deploys there are refused; nothing is stopped or removed.

### Dedicated nodes

Every server is the platform's alone until platform staff offer it. `tenant_nodes` (platform-global, one row per offered server, changed and never deleted) says how: **dedicated** to one tenant, which is the default way to offer a server since stage 8, or **shared** with every tenant, which needs the explicit **Share Between Tenants** choice (`share: true` on `PUT /api/tenancy/nodes/{id}`; without it a shared offer is refused with 400). A server with no row, or with the mode **platform**, takes no tenant work. Core checks the offer, and that the agent enforces the policy, before it queues any tenant task (`agents.Module.TenantNode`), so tenant work is scheduled only where the offer allows; a server that is not offered to the tenant answers exactly as one that does not exist.

Platform staff with `tenants.manage` change offers on the Tenants page, Servers tab (`GET /api/tenancy/nodes`, `PUT /api/tenancy/nodes/{id}`, a recent sign-in required). The rules, with WeManageIt asking the server's agent what runs there first (so the server must be online):

- A server with containers of another tenant cannot be dedicated to a tenant. Move or remove them first.
- Ending a dedication, or taking a server back from tenants, while tenant containers run there needs the server's name typed to confirm. The containers keep running; their tenant loses the server, or its sole use of it.
- An empty server moves freely.

Each change is audited as `tenancy.node.update` in the platform's trail, and in the trail of each tenant that gains or loses the dedication (that tenant sees only its own before and after, never another tenant's name). The workload policy applies to tenant work on a dedicated server as on a shared one in this phase; relaxing it there (host paths, builds, private images) is later work.

**Shares of a shared server (stage 8).** `tenant_node_shares` (platform-global, one row per server and tenant, changed and never deleted) gives a tenant a share of a shared server: at most `containers`, `memory_bytes`, `milli_cpus` and `disk_bytes` there, each null for no share. Platform staff set them (`GET /api/tenancy/nodes/{id}/shares`, `PUT /api/tenancy/nodes/{id}/shares/{tenant}`, `tenants.manage` and a recent sign-in, audited as `tenancy.node.share` in both trails). The cap check (`withinCaps`, `shareOf` in `shares.go`) takes, kind by kind, the lower of the plan's per-server cap and the share, and only while the server is shared. A share is a fixed ceiling: unused room is never lent to another tenant, so one tenant's use never changes another's room. Shares are not checked against the server's capacity: their sum may be more than the server has, which is the platform's choice.

### Indexes on tenant_id

Each start builds, when missing, `environments_tenant`, `stacks_tenant`, `flows_tenant`, `auth_api_keys_tenant` (with `expires_at`) and the partial `jobs_tenant_flow_runs` (Flow runs only), the columns the quota triggers and the meter count by. They are built with `CREATE INDEX CONCURRENTLY`, waiting at most 3 seconds for a lock, so no write waits on them; an interrupted build leaves an invalid index that the next start drops and builds again (`internal/tenancy/indexes.go`). This turns the quota count from a scan of the table into an index range, which answers the TN4 question on counting cost for these tables.

### Shared services scoped by tenant (TN5 part two)

Who owns an object on a node is read from Core's two marks together, never from one alone and never from anything the object says about itself: the tenant label (`io.wemanageit.tenant`) and the `t<tenant>-` name (`workload.OwnerOf`). A container with only one of them is the platform's.

- **Search.** Every document in the index (`search_docs`) and the blind index (`search_blind`) carries `tenant_id`, which the indexer copies from the document's source row (servers, stacks, workspace items, websites, monitors, registries and every other table-backed type; a stack's services take their stack's) or, for containers, from `workload.OwnerOf`; people and plugins are the platform's. Nothing about a request decides it: a write inside a tenant only queues the type, as the platform's writes do. Inside a tenant every entity query, count, facet, suggestion, name lookup, command and recent-item check adds `tenant_id = <the tenant>` to the caller's scope in SQL, whatever the caller's role, so a guessed ID of another tenant's document answers as a missing one. Text sources (the audit trail, alerts, incidents, logs, executions, scripts and plugins' sources) and plugins' live types do not filter by tenant, so inside a tenant none of them answers, with the answer an unknown source gets; the old palette, used while the index is empty after a restore, is not used inside a tenant. Saved searches belong to the tenant they were saved in and are listed, changed and deleted only there. The platform searches every document, as Core's own reads do. Search itself stays closed inside tenants until the modules whose documents it shows open (see [Open and closed modules](#open-and-closed-modules)); `TestSearchByTenant` proves the filter.
- **Live updates.** Every event carries its tenant: the tenant the gate put the writing request in (`Watch`, `live.Publish`), or the `tenant_id` of the row a trigger saw (executions and the vulnerability tables); statement triggers and server state changes carry none and are the platform's. A stream remembers the tenant it was opened in. Inside a tenant it receives only that tenant's events, and of those only the ones whose path the person could open there: an opened GET route, or the nearest GET parent of a path that is only written to, not withheld by the platform and within the person's tenant role (`tenancy.Readable`), as well as the person's usual read check; executions never. It cannot subscribe to anything else: the stream has no topics, and the WebSocket, which has job subscriptions, stays closed inside tenants. The platform's streams hear every tenant's events, as the platform reads every row. A stream inside a tenant is re-checked with the other live sockets (every 30 seconds), not only when it opens: once its person could no longer open it there as they did (removed from the tenant, support access ended or no longer entered from that session, another tenant role, other withheld sections, a key moved), it closes and the browser reconnects through the gate (`tenancy.StreamCheck`, `TestStreamCheck`, `TestTenantStreamRechecked`). One tenant's streams are at most a quarter of the instance's 512, so one tenant's members cannot take every stream. A resync (after missed events) carries nothing and tells every stream to refetch. `TestTenantStreams` and `TestTenancyOpenModules` prove it.
- **Caches.** Process-wide caches of platform settings (the security policy, access settings, trusted proxies, the active Core, upgrade state) are filled as the platform (`tenant.AsPlatform`), so a request confined to a tenant never fills them with what the application role may see, and a refused read cannot loosen them. `TestCachesKeyedByTenant` reads the code and fails for a cache that a function keeps on its module (`time.Since(m.…)`) and fills from a tenant-owned or shared table without naming the tenant (`tenant.Of`), or from platform tables with the caller's context; there are none today. Valkey keys are listed under [Valkey keys](#valkey-keys).
- **Labels on tenant containers.** A tenant's labels are tenant input (its Compose services inherit their images' labels). Every reader of WeManageIt's own Docker labels ignores them on a container whose labels carry the tenant label at all, or whose name has a tenant's form (`workload.LabelsUntrusted`): shared bindings and extra run options are not read and are dropped on recreate, so no shared value resolves into a tenant container; the agent never treats one as a website preview; Observe never scrapes one for profiles on its labels' say; web addresses ignore `wemanageit.web.*` there. The tenant label itself is Core's mark and is read only with the name (`workload.OwnerOf`), except where reading it alone errs toward refusing (a dedication). `TestLabelReaders` lists every reader and fails for a new one.

### Background work (TN5 part three)

Work Core does on its own, away from any request, runs as the tenant that owns what it acts on, read from that row, so its agent tasks pass the tenant gate as that tenant and the rows it writes default to that tenant (the pool hook sets `app.tenant_id` from the context):

- **Jobs.** An execution keeps the tenant it was queued in (`jobs.tenant_id`); the dispatcher runs its handler with that tenant in its context, whatever its own context says, and executions a handler queues keep it. `TestExecutionsRunAsTheirTenant`.
- **Schedules.** An occurrence fires as its Schedule's tenant, and so do the runs its check's result starts and the error and recovery handlers a result starts (these ran as the platform before). `TestSchedulesFireAsTheirTenant`.
- **Flows.** `flows` gets `tenant_id` from the Flows module's own migration (`tenancy.Own`, like jobs and schedules). Every run of a saved Flow is queued with the Flow's own tenant, whatever starts it: a request, a Schedule, a WeManageIt Event, a listener, a plugin poll or event, a retry, a resume, an Error Flow or a sub-Flow call (`ownerContext` and `enqueueRun`). The platform may start a tenant's Flow, which then runs as that tenant; a tenant's work never starts another tenant's Flow or the platform's (it answers as a missing Flow). A Flow hears only its own tenant's WeManageIt Events. The execution refuses to run when its tenant is not its Flow's, whichever path queued it. `TestFlowRunsAsItsTenant`.

`TestSchedulesFireAsTheirTenant` also checks that the platform's own Schedules still run as the platform, so the rows a platform loop writes keep the platform's tenant.

Leader loops of modules that stay closed inside tenants (alerts, uptime, Observe rules, backups, compliance and the like) still act as the platform on the platform's rows; each is checked when its module opens.

### Logs and metrics (TN5 part three)

Who owns a container's telemetry is read from Docker's record of the container, never from what the container emits:

- **The agent** stamps `wmi_owner=<tenant>` on the metrics and log lines it builds for a container (`docker stats`, `docker logs`) when the container carries the tenant label and the tenant's name together (`workload.OwnerOf`), and on nothing else. Host metrics, the node's journal and files, and agent-side scrapes (text a container serves) never carry it.
- **Core** drops every reserved label (`wmi_owner` with `wmi_environment`, `wmi_tenant`, `wmi_source`, `wmi_agent`) from every payload it receives: OTLP, remote write, Loki push, scrapes and the agent's own. It keeps the agent's owner only on the series and lines the agent built itself, only when it is a canonical tenant ID above 1, and only when the agent's server is offered to that tenant (shared, or dedicated to it); an owner claimed on any other server is written as the platform's. Each owner's data is then written with Core's own sender stamp, so a container cannot forge the label: its log text is a line body, and LogQL may not write reserved labels (`label_format`), nor PromQL (`label_replace`, `label_join`, `count_values`).
- **Queries inside a tenant** get their scope on the server (`query.TenantScope`): the servers offered to the tenant, and `wmi_owner=<tenant>`. The matchers are added to every selector of the parsed query (`promql.Restrict`, `logql.Restrict`); a viewer's own matchers on the owner label are ANDed with it, so they can narrow it but never widen or remove it (`wmi_owner=~".*"` still reads only the tenant's). Before running, the engine proves that every selector carries the tenant's owner matcher (`promql.Proven`, `provenLogs`) and refuses the query when it does not, when it reads a virtual metric family, or when an external metrics or logs backend would answer (it cannot be shown to filter by the label). Inside a tenant only Core's own metrics and logs answer; every other data source, traces and profiles are refused there.
- **Routes.** Two narrow routes, not the Observe workspace (whose dashboards, saved queries, alerts and data sources are the platform's): `GET /api/tenant/logs` (text, server and container; newest first; at most seven days and 1,000 lines) and `GET /api/tenant/metrics` (a PromQL range query; at most seven days and 11,000 points a series). A metrics query also runs for at most 30 seconds (less when the workspace's timeout is shorter), returns at most 500,000 points, and is refused before it runs when its range functions and subqueries would walk more than 20 million points (each window's points, raw samples counted as if every ten seconds, times the steps it is evaluated at), so a long window at a fine step, or a subquery over `vector()` with a one-second step, cannot keep Core busy (`TestTenantQueryWork`). Lines and series are checked once more for the tenant's owner before they are returned, and the owner label is not shown. `TestOwnerScope`, `TestContainerOwnerLabel`, `TestReservedLabelsSurviveDecodingButNotStamp` and `TestTenancyOpenModules` (two tenants and the platform writing to one shared server) prove it.

### Registries and image pulls (TN5 part three)

Tenants pull no images. A pull may name any registry the server reaches, internal addresses included, and a per-offered-server list of registries that tenants may pull from is not built yet, so the policy refuses every pull for a tenant: `POST /images/create` (with or without `fromImage`), the Compose `pull` action, and a Compose service whose `pull_policy` is anything but `never`. Core sets `pull_policy: never` on every service that sets none, and the agent requires it, so `docker compose up` never fetches. A tenant's container runs only from an image already on the server (as before, one that carries no reserved label). The `X-Registry-Auth` header is refused on a tenant's Docker request, and `registries.EngineAuth` and `registries.DockerConfig` resolve nothing for work in a tenant: registries are the platform's and tenants have none of their own, so no platform credential, global ones included, reaches a tenant's container or Compose run. `TestDockerHostile`, `TestComposeAllowed`, `TestTenantTaskRefused` and the registries tests prove it. Platform staff pull the images a tenant needs as the platform.

### A tenant's servers (TN5 part three)

`GET /api/tenant/servers` lists the servers offered to the tenant (name, shared or dedicated, whether the agent is connected and enforces the policy). It reads as Core's own role and names the tenant in its query (`tenant_nodes` and `environments` are platform rows that row-level security would hide), and shows no host facts: no address, tags, operating system, agent version or snapshot. `GET /api/tenant/servers/{id}/containers` asks the server's agent for the tenant's containers as the tenant, so the task passes the tenant gate (`agents.Module.start`), Core forces the list filter to the tenant's label and the agent checks it; the answer is filtered again by `workload.OwnerOf` and keeps only the container's ID, name and Compose project without the tenant's prefix, image, state and ports. Live state is not read from Valkey for tenants. A server that is not offered to the tenant, one that does not exist and a malformed ID all answer 404 "Server not found".

### A tenant's Stacks and its own containers (TN5 part four)

The tenant view now writes, on the tenant's own containers and inline Compose Stacks only, in the tenancy module ([`internal/tenancy/workloads.go`](../internal/tenancy/workloads.go)), not in the Containers or Stacks modules (which stay closed: they read and write as the platform). Routes, each in `open.go` with its section and role minimum:

| Route | Least role | Section |
| --- | --- | --- |
| `GET /api/tenant/stacks`, `GET /api/tenant/stacks/{id}` | Viewer | Stacks (`tenant/stacks`, new) |
| `POST /api/tenant/stacks`, `PUT`, `DELETE /api/tenant/stacks/{id}`, `POST /api/tenant/stacks/{id}/{deploy,start,stop,restart}` | Operator | Stacks |
| `POST /api/tenant/servers/{id}/containers`, `POST …/containers/{container}/{start,stop,restart}`, `DELETE …/containers/{container}` | Operator | Servers |

**A Stack is the tenant's** when its `stacks` row has the tenant's `tenant_id`, its name is the tenant's project name (`t<tenant>-<name>`, what Core names the Compose project), it has no settings at all (`configuration` empty: no bundle, host files, Git, commands, environment, bindings or other options), no repository and no webhook, and its server is offered to the tenant. Anything else, another tenant's Stack, the platform's, a Git Stack, answers 404 "Stack not found" exactly as a missing one. Reads run as Core's role and name the tenant, as the servers list does; the list leaves the Compose file out and shows only names, server and services. Rows are written with the tenant's `tenant_id`, so the `stacks` quota trigger counts them.

**How each write is guarded**, in this order, before anything is sent: the gate (an opened route, the role minimum, support access read-only, suspension read-only, the tenant's API rate); the handler checks the same again (`writer`), so a route opened with the wrong minimum still cannot write; the server must be offered to the tenant (otherwise "Server not found"); request bodies are limited (512 KiB for Stacks, 256 KiB for containers, 4 KiB for removals); Core runs the workload policy on what it will send (`workload.PrepareCompose` and `CheckCompose` for Stacks, `workload.Prepare` for a container) and answers 400 with the policy's words; ownership of an existing container is checked in Core from the tenant's own list (label and name together, `workload.OwnerOf`, by full ID only); the Change Calendar is asked (below); the caps are checked (below). The task then reaches the agent only through `agents.Module.start`, which prepares and checks it again for the tenant, and the agent checks it a third time and resolves every object to one carrying the tenant's label and name. Each write is audited in the platform's trail and the tenant's Activity (`tenancy.container.{create,start,stop,restart,remove}`, `tenancy.stack.{create,update,deploy,start,stop,restart,remove}`), with its outcome.

- **Start, stop, restart** of a container are Docker's own calls on the tenant's container. A Stack's start, stop and restart act on its existing containers one by one (the policy's Compose actions stay validate, deploy, create, images and down, so no new task form reached the agent protocol); deploy is `compose up`.
- **Remove** needs the name typed (`confirm`). A container is removed with `force` (stopped first). With `volumes`, Core reads which named volumes it mounts before it goes and then removes only those that carry the tenant's label and name (the agent checks again); a volume still in use is kept and reported. Docker's `v` option is not used, so anonymous volumes are left. A Stack is taken down with `compose down` (containers and networks), its named volumes are removed only with `volumes` and only when they carry the tenant's label and name and the Stack's project label, and its row is deleted.
- **Create**: a container from simple fields that Core turns into an Engine configuration itself (image, memory, CPU and process limits, ports from 1024, environment, command, restart policy, the tenant's network, made when missing, and its named volumes, made when missing), or from `engine`, an Engine configuration the policy checks field by field. Then it is started. A Stack is an inline Compose file (at most 256 KB), saved and deployed. Images are never pulled ([Registries and image pulls](#registries-and-image-pulls-tn5-part-three)): an image not on the server is refused by the agent.
- **The Change Calendar.** Comparable platform actions (Compose actions, container changes) are executions, which the Change Calendar decides. A tenant's actions are not executions (Executions stay closed inside tenants), so the handler asks the calendar itself (`changes.Module.Check`, the server in scope, the action's kind: `compose.deploy`, `container.start` and so on): allowed and warned changes go ahead; a block, or a freeze that asks for approval, is refused with 423, "Changes on this server are paused by your provider right now", since tenants cannot ask for approvals or see the platform's freezes. Nothing is written to the change ledger for tenant actions.

Platform staff may still act on tenant Stacks and containers from the platform's own pages, as before; platform staff who are members of a tenant act there with their tenant role, and support access is read-only.

### Caps on a tenant's containers (TN5 part four)

Three per-server kinds join the TN4 quota kinds: `containers`, `container_memory` (bytes) and `container_cpus` (thousandths of a CPU), set in a plan or a tenant's overrides like the others, with a limit only (a warning level is refused). They are not rows, so the database triggers cannot count them; Core counts on the server when the tenant changes something there (`internal/tenancy/caps.go`):

- **What counts.** Every container of the tenant on that server, running or not (owned by label and name together, as the agent reports them), and the sum of their memory and CPU limits read from Docker's record of each (`/containers/{id}/json`; `NanoCpus`, or `CpuQuota` over `CpuPeriod`). Limits are mandatory on every tenant container (the policy refuses one without memory, CPU and process limits, and refuses `MemorySwap: -1`), so the sum of limits is what a tenant reserves. A stopped container still counts, so starting it needs no check. What a new container adds is read from its configuration; what a Stack adds is each service's limit times its replicas (`scale` or `deploy.replicas`, one by default). A Stack deployed again does not count its own current containers, which the deploy replaces.
- **When.** On creating a container, and on creating, changing or deploying a Stack. Start, stop, restart and remove never need a check. A change that would pass a cap is refused with 409 and `{"quota": {"kind", "limit"}}`, and nothing is sent. Lowering a cap never stops anything.
- **Races.** While a capped change runs, other capped changes of the same tenant on the same server wait on a PostgreSQL advisory lock held on its own connection, so two Cores cannot both pass the last slot. Containers created outside these routes (platform staff, or a tenant's Flow, both run through the gate but not through the caps) are counted, but not refused.
- **Cost.** Without caps nothing is read. With a memory or CPU cap, each capped change inspects every container of the tenant on that server once (one agent round trip each); with only a count cap, one list. Single-tenant installations and the platform's own work never reach this code: the routes answer 404 outside tenants, and the agents module's gate costs the platform one context lookup per task (`BenchmarkPlatformTaskGate`).
- **Usage pages** do not show these kinds (their use is per server and read from the servers, not from rows), and the meter does not notify for them.

## What TN6 puts in place

`module_migrations('tenancy',6)` adds three platform-global tables: `tenant_branding` (one row per tenant: accents, sign-in text, logo and icon as re-encoded PNG, version), `tenant_domains` (one row per claim: domain, token, pending, verified or removed; rows are marked removed, never deleted) and `tenant_onboarding` (the dismissal). Each refuses the platform tenant. `tenant_domain_sessions` (made on every start when missing) records the browser sessions issued on a tenant's domain; a row goes with its session.

### Branding

Tenant Owners and Admins set an accent for the light theme and one for the dark theme, each `#rrggbb` reaching 4.5:1 on every Graphite background of its theme (the canvas, panels, raised panels and selected rows, high contrast included); Core refuses anything else and says by how much. The accent colours links only (stage 8) inside the tenant's pages and on its domain's sign-in page; focus rings, checked controls, tabs and buttons keep Graphite's colours, so a tenant cannot make the controls that show state or focus look unlike the rest of WeManageIt. The sign-in text is plain text, at most 500 characters, shown as text; control characters and invisible format characters (bidirectional overrides and isolates, zero-width spaces, line and paragraph separators) are refused, so the text cannot read differently from what it holds. The zero-width joiner and non-joiner are allowed. Logos and icons are PNG or JPEG, at most 256 KB; Core reads the size from the header before decoding, bounds it (a logo 16 to 1024 pixels a side and at most 8:1, an icon square, 16 to 512), decodes it and stores it re-encoded as PNG, so nothing a tenant uploads is served as it came. Images are served as `image/png` with `nosniff`, a sandbox policy and an ETag naming the tenant. Changes need a browser session with a recent sign-in (not an API key) and are audited in the tenant's Activity with what changed. The platform takes branding down by withholding the Branding section: its routes then answer 404 and it shows nowhere.

### Domains

A tenant's Owners and Admins add up to five domains. Core refuses addresses, single labels, local names, wildcards, public and shared hosting suffixes (`co.uk`, `github.io`, from the Public Suffix List), Core's own names and every name under or above one of them, status page domains and the File Share hostname. Each claim gets a random 32-character token; the tenant publishes `_wemanageit-tenant.<domain>` with the value `wmi-tenant=<token>` and verifies (ten tries a minute per tenant, five seconds a lookup). A domain another tenant has verified gets the same answer as one the installation uses, naming no tenant. Adding, verifying and removing are audited in both trails. Platform staff list every tenant's domains, removed ones included, and disconnect one (`tenants.manage`, step-up), or withhold Domains to disconnect them all.

On a verified domain of an active or suspended tenant whose Domains section is not withheld:

- **The gate pins the tenant.** The request acts in that tenant: the tenant header, an in-process tenant and an API key must name it, or the answer is the usual "no access"; the session's choice and the person's home are ignored. Support access still needs entering the tenant first. Someone who is not a member gets only their own account and the choice, which offers only that tenant, and the switch refuses every other tenant. Live streams end if the pin changes.
- **Sign-in is the tenant's.** A password sign-in names the domain's tenant whatever the body says, so only its members sign in, with the wrong-password answer for anyone else. Invitations of other tenants answer as unusable links there.
- **Its sessions stay there.** A browser session issued on the domain is recorded as the domain's (`tenant_domain_sessions`, in the transaction that makes it) and the gate accepts it on that domain only, while it maps: on the shared address, another tenant's domain or a disconnected domain it answers 401 "This session was started at another address". The tenant controls the domain's DNS and could point it at its own server to receive the cookie; the cookie is then worth that tenant's own pages and the person's account there, nothing of the platform's or another tenant's.
- **Only some routes answer.** `DomainHosts`, in front of every route, serves the web app's pages and files, the API behind sign-in, and sign-in, its second steps, password reset, maintenance, the brand and the tenant invitation pages. Every other route Core serves without a session (agents, workers, ingest, webhooks, single sign-on and SCIM, share links, status pages, registration) answers 404 on a tenant's domain, and the status page, File Sharing and website preview host routers are skipped there even if one of them is later given the same name. This filter reads a cache of verified domains refreshed every 15 seconds and whenever this Core changes one, so for up to 15 seconds after a domain is verified on another Core those other routes still answer there (each needs its own secret or token). Decisions never read the cache: the gate (in the batch it already sends), sign-in, sessions, invitations and the brand look the domain up in the database on every request, so a domain pins from the moment it is verified, and stops the moment it is removed, on every Core.

TLS and routing are the platform's reverse proxy's: route each verified domain to Core with the Host header unchanged. Core issues no certificates for them. Core decides the domain from the Host header (HTTP/2's `:authority`) only; `X-Forwarded-Host` and `Forwarded: host=` are never read, whatever the trusted proxies. Route only the names Core lists as verified (no catch-all route and no on-demand certificates for any name): a name that reaches Core without being a verified tenant domain is served as the shared address, with the platform's sign-in.

### Getting started

A new tenant's Overview shows its Owners and Admins a list: see your servers, run a first Stack, invite your team, require a second factor, add your branding, connect your domain. Steps whose section the platform withheld are left out. Each step is read from what the tenant has, so it is done whoever did it; one Owner or Admin dismissing the list hides it for all of them.

### Routes and rights

Inside tenants: `GET/PUT /api/tenant/branding`, `PUT/DELETE /api/tenant/branding/{asset}` and `GET/POST /api/tenant/domains`, `POST /api/tenant/domains/{id}/verify`, `DELETE /api/tenant/domains/{id}` need a Tenant Admin and the Branding or Domains section; `GET /api/tenant/branding/{asset}` any member; `GET/PUT /api/tenant/onboarding` a Tenant Admin. Without sign-in: `GET /api/tenancy/brand` and `GET /api/tenancy/brand/{asset}` answer from the Host only (`{}` and 404 elsewhere). Platform: `GET /api/tenants/{id}/domains` and `DELETE /api/tenants/{id}/domains/{domain}` under `tenants.manage`, which already covers `/api/tenants*`; no new right. The tenancy module runs unconfined like the rest of the tenant view, so `AppGrants` is unchanged. Bodies are capped (16 KB for branding, 512 KB for an image, 4 KB otherwise).

## What TN7 puts in place

TN7 links tenants to an outside billing system and gives it the usage to invoice from. Core still holds no prices, invoices, payment methods, card data or payment tokens, and never computes money. The integration is generic: any billing system, or a plugin acting as one, uses the same API and signals; Core names none. The integration guide is [BILLING-INTEGRATION.md](BILLING-INTEGRATION.md).

`module_migrations('tenancy',7)` adds three platform-global tables:

- `tenant_billing_settings`, one row: whether signals and automatic suspension are on (both off by default), the grace period (14 days by default, 1 to 90), the signing secret sealed in Core's vault, the secret before a rotation and until when it is accepted, and a count of refused signals with the time and reason of the last.
- `tenant_billing_links`, one row per linked tenant (never the platform): the link ID Core made (`wmibl_` and 26 random base32 characters, never changed), the outside system's customer and subscription references (identifiers of up to 100 letters, digits, dots, colons, underscores and hyphens; unique together), the billing status (`current` or `overdue`), since when it is overdue, any hold, and whether billing suspended the tenant.
- `tenant_billing_signals`, one row per signal that passed its signature: its ID (unique, which makes signals idempotent), a SHA-256 digest of its body, the tenant it reached (none for an unknown reference), the status, when it occurred and was received, and the outcome. Kept 400 days, pruned by the usage loop.

### Links and plans

Platform staff with `tenants.billing` set a tenant's references (`PUT /api/tenants/{id}/billing`); the first save makes its link ID. The existing `external_ref` of TN2 stays a free note under `tenants.manage`: a signal never reads it. A tenant's plan is still set with its quota (`PUT /api/tenants/{id}/quota`, `tenants.quotas`); signals cannot change plans.

References are treated as opaque identifiers the platform chose, not personal data: the pattern refuses spaces, `@` and anything over 100 characters, so a name or an email address cannot be stored. They therefore appear in plain form in the platform's audit trail (`tenancy.billing.link`, before and after) and in the usage export, and never in a tenant's own trail or answers. Do not use identifiers that encode a person (such as a name joined with dots) as references.

What the right gives: a holder of `tenants.billing` can make the signing secret, so they can sign signals themselves. With automatic suspension on, that is a way to suspend a tenant after its grace period (and the brake), and a `current` signal or an override resumes tenants that billing suspended. Grant it like `tenants.manage`.

### Usage export

`GET /api/tenancy/billing/usage?month=YYYY-MM` (or `from` and `to`, at most 366 days; `tenant` for one) sums `tenant_usage_daily` per tenant and kind: days recorded, the highest and last daily value, the sum of the daily values and, for Flow runs and AI tokens, the period's total. Each tenant carries its ID, link, references, plan ID and billing status, and nothing else: no names, addresses or prices. It reads in one repeatable-read, read-only transaction with a 15-second statement limit, a page at a time: up to `limit` tenants (1 to 200, 100 by default) after `after`, by ascending tenant ID, read through `tenant_usage_daily`'s primary key (tenant, day, kind), so a page reads at most limit × 366 days × the kinds; `next` is the following page's `after`, null on the last. Tenant IDs never change, so paging is stable while tenants are added. Staff API keys may read it, so a billing system pulls it on its own schedule; Core sends no webhooks (an outbound call would need the SSRF guard and a target the platform sets; see [Open questions](#open-questions)).

### Signals

`POST /api/tenancy/billing/signal` is the only route TN7 opens without a session. In order, before anything else is read: at most 60 signals a minute from one address and 300 in all per Core (429), a body of at most 8 KB (413), signals on (404 otherwise), one timestamp header of plain digits within five minutes (401), and one signature header, `v1=` and 64 hex digits of HMAC-SHA256 under the signing secret (401), compared in constant time. Refusals up to here are counted in the settings row only, so a flood writes nothing else. A signed body must have exactly `id`, `link`, `customer`, `subscription`, `status` and `occurredAt`, with no other field and no field twice (400). The link must exist and both references must be the ones the platform stored (404 "Unknown billing reference" otherwise, whichever part is wrong, recorded and audited). The same ID again changes nothing and gets the first answer; the same ID with another body is refused (409).

The signing secret is 256 random bits Core makes (`wmibs_` and base64url); staff cannot choose it. It is sealed in Core's vault, returned once with `Cache-Control: no-store`, and never logged or audited. While signals are on, a rotation keeps the secret before valid for 24 hours; turning signals off ends that overlap, and a secret made while signals are off replaces the one before at once, so off, rotate, on cuts off a leaked secret. With signals off the route answers 404 and the sealed secret stays stored for when they are turned on again.

A signal can only set the link's status. Nothing in it names a tenant by ID or slug, and nothing changes a reference, so a signal cannot move a tenant to another customer or reach a tenant whose link it does not hold. `overdue` starts the grace period from when Core received it (a sender cannot backdate it); `current` ends it and resumes the tenant only if billing suspended it. A signal older than one already applied is ignored, as is one for an archived tenant. Every signal that passed its signature is in the platform's trail (`tenancy.billing.signal`); a status change is also in the tenant's, without IDs or references. On a tenant's own domain the route answers 404, like every route without a session (TN6).

### Automatic suspension

Off by default. When platform staff turn it on, the usage loop (every 15 minutes, leader only) suspends an active tenant whose link has been overdue for longer than the grace period and has no hold: the same suspension as by hand, so the tenant is read-only and its servers, Stacks and executions keep running; nothing is deleted. The reason reads "Payment overdue since" and the date; it is audited as `tenancy.billing.suspend` in both trails and platform staff get a Tenant Quota alert. It acts once per overdue period. Overrides, each audited in both trails with a reason:

- **Resume** (the usual button, `tenants.manage`) resumes at once; the same overdue period is not acted on again.
- **Hold** for 1 to 90 days (`tenants.billing`) postpones automatic suspension and resumes a tenant billing suspended; when the hold ends, a tenant still overdue is suspended again.
- **Mark Current** (`tenants.billing`) ends the overdue period and resumes a tenant billing suspended.

A suspension platform staff made for another reason is never lifted by billing.

Two brakes keep a settings change or a bad sender from suspending many tenants at once:

- **The grace period restarts** when automatic suspension is turned on, and when the grace period is shortened while it is on: a tenant is suspended no sooner than the grace period after the later of the moment it became overdue and the change (`auto_since` in the settings row). Turning it on never suspends a tenant overdue for months the same day; each tenant's Billing tab shows the new date (`suspendsAt`) before anything happens.
- **At most 10 tenants are suspended automatically in any 24 hours** (`auto_suspended_at` on the link). Tenants past their grace period beyond that wait, longest overdue first, and platform staff get one critical alert a day, "Automatic Suspension Held Back".

The worst a compromised or broken billing system can do: whoever holds the signing secret can mark every linked tenant overdue, or current. With automatic suspension off (the default) that changes only the status shown. With it on, no tenant is suspended before its grace period has passed on Core's own clock, and then at most 10 a day; nothing is deleted and servers keep running. A `current` signal resumes only tenants that billing itself suspended. To cut a sender off at once, turn signals off and make a new secret (see Signals).

A tenant that platform staff suspended for another reason, and that went past its grace period meanwhile, is suspended by billing in the next round after staff resume it, unless they hold it or mark it current first.

### Inside the tenant

`GET /api/tenant/billing` (the Billing section, Owners, Admins and Billing members, read-only) shows the plan's name, the billing status, since when it is overdue, from when the tenant would become read-only, and whether billing suspended it. Never the references, the link or the signals. The platform can withhold the section. The gate's allow-list names the same rule (minimum `billing`: Owners, Admins and Billing members) for this route and `GET /api/tenant/usage`, so Operators and Viewers are refused at the gate and again in the handler.

### Routes and rights

`GET/PUT /api/tenancy/billing`, `POST /api/tenancy/billing/secret`, `GET /api/tenancy/billing/links`, `GET /api/tenancy/billing/usage`, `GET/PUT /api/tenants/{id}/billing` and `POST /api/tenants/{id}/billing/override` need the new right `tenants.billing` (separated, platform-only) in the platform tenant; inside a tenant they answer 404. Settings, the secret and overrides need a browser session with a recent sign-in; references and the export may be used with a staff API key. `tenants.manage` no longer covers `/api/tenants/{id}/billing`. Bodies are capped at 16 KB. The tenancy module runs unconfined, so `AppGrants` is unchanged.
## Shared nodes: threat model (TN5)

Nodes are shared by default: one Docker server may run containers of several tenants and of the platform. This section says what WeManageIt can and cannot protect two tenants on one node from. It was written before any enforcement, and every row names where the rule lives. Where isolation on a shared node cannot be guaranteed, the answer is a dedicated node or a refusal inside the tenant, never a softer promise.

What everyone on a shared node shares, whatever WeManageIt does: one Linux kernel, one Docker daemon, one image cache, one disk, one set of host ports and one host network stack. A container is a set of kernel namespaces and cgroups, not a virtual machine. A kernel or runtime vulnerability (a container escape) gives the attacker the node and every tenant on it; no policy in Core or the agent can prevent that. Tenants that cannot accept that risk need a dedicated node, or a node that is a virtual machine of their own.

| Threat on a shared node | Protected? | How, and where |
| --- | --- | --- |
| Container escape through a kernel or runtime bug | **No** | Shared kernel. Dedicated node required. The policy below removes the easy escapes (privileged mode, capabilities, host namespaces, devices, unconfined profiles), which is all a shared node can do |
| Privileged containers | Yes: refused | Workload policy, in Core and again in the agent |
| Host network, PID, IPC, UTS, user and cgroup namespaces; joining another container's namespaces | Yes: refused | Workload policy |
| Added capabilities | Yes: only Docker's default set may be named (a no-op); anything else, `ALL` included, is refused. Dropping is allowed | Workload policy |
| Unconfined seccomp or AppArmor, SELinux labels, other security options, sysctls, a cgroup parent, another runtime, masked paths changed, OOM killer disabled or a negative OOM score | Yes: refused; only `no-new-privileges` is accepted | Workload policy |
| The Docker socket and other host paths | Yes: refused. No bind mount of any host path, no `volumes_from`, no volume driver options (the `local` driver's `o=bind` is a bind mount) | Workload policy. A tenant's own managed directory on the host is not offered: named volumes are the tenant's storage |
| Host devices and GPUs | Yes: refused | Workload policy |
| Another tenant's containers, networks and volumes | Yes: every name Core creates for a tenant starts with `t<tenant id>-`, every object carries the label `io.wemanageit.tenant=<tenant id>`, both set by Core and never taken from the tenant, and the agent checks the label of every existing object a tenant command touches | Core (names, labels, list filters) and the agent (label check, list filters forced again) |
| The default bridge network, which every container on a node joins unless told otherwise | Yes: refused. A tenant's containers join only the tenant's own networks (or none), so two tenants' containers cannot reach each other on the node's internal addresses | Workload policy |
| Network drivers that reach the host's LAN (`macvlan`, `ipvlan`), custom subnets (which could overlap and capture host routes), overlay and ingress networks | Yes: refused; only `bridge` networks with Docker's address allocation | Workload policy |
| Docker secrets and configs, Swarm services, plugins, image builds, commits, exports | Yes: refused inside tenants (each reads or changes something node-wide) | Workload policy (deny by default: a Docker path not on the tenant list is refused) |
| Published ports clashing | Partly. Ports below 1024 and "publish all" are refused; one container, or one Compose file with its replicas, publishes at most 100 host ports, the ports Docker chooses included (Docker runs a forwarding process per published port on the node); a host port that a running container of another tenant or of the platform publishes is refused by Core and again by the agent. Ports are first come, first served on a node, and a stopped container of another tenant does not hold its port. A service on the node itself (not in a container) on port 1024 or above is not known to the check: a tenant can publish that port, and Docker's forwarding can then take traffic meant for the service. Keep the node's own services below 1024 or closed to the network, or use a dedicated node. A tenant that needs fixed ports needs a dedicated node | Core and the agent |
| Shared volumes | Yes: a tenant names only volumes created for it (prefix and label); external volumes and explicit volume names in Compose are refused | Workload policy, Compose validator |
| The image cache | **No.** Images are shared per node: a tenant can pull an image by name and learn whether another tenant's private image of that name is cached, or run it without registry credentials. Image lists and deletes are refused inside tenants (a delete would remove another tenant's image), which removes the direct view but not the cache. A pull may name any registry the node can reach, including addresses on the node's own network, so the node makes requests there for the tenant. Private images need a dedicated node | Workload policy (list and delete refused) |
| Labels from images | Yes for containers a tenant creates directly: the image must carry no reserved label, since a container inherits its image's labels. **No** for Compose services: Compose does not check the labels of the images it runs (all already on the server), so an image's labels (other than the tenant label and Compose's own, which are set explicitly) reach the container. WeManageIt features that act on `wemanageit.` or `io.wemanageit.` labels must not trust them on a tenant's container | Agent (direct creates) |
| Labels read by other tools on the node: reverse proxies that would route a hostname of the platform's or another tenant's to the tenant's container, schedulers and updaters that would run jobs or replace containers on a label's say | Partly. A tenant may not set, on a container, Compose service, network or volume, labels under `traefik.`, `caddy`, `swag`, `com.github.nginx-proxy.`, `com.github.jrcs.letsencrypt_nginx_proxy_companion.`, `ofelia.`, `com.centurylinklabs.watchtower.` and `sablier.`, and a container is not created from an image carrying them. Other tools, and tools that read environment variables (nginx-proxy's `VIRTUAL_HOST`), are not known to the policy: on a shared node, configure every such tool to ignore containers that carry `io.wemanageit.tenant` (for Traefik, `exposedByDefault=false` and a provider constraint that excludes containers with that label) | Workload policy; the node's own configuration |
| Node-level logs and metrics (`/info`, `/events`, `/system/df`, host usage, other containers' logs) | Yes: refused. A tenant reads logs and statistics of its own containers only; node-wide views stay with the platform | Workload policy; node-level Observe stays closed |
| Resource exhaustion (memory, CPU, processes, disk) | Partly. Since stage 8 a plan can also cap the disk a tenant's containers and volumes take on each server (`container_disk`), refusing new work once it is reached. Every tenant container must set a memory limit, a CPU limit (`NanoCpus`, or `CpuQuota` over `CpuPeriod`, never both, so a negative quota cannot lift it) and a process limit of at most 100,000, each a positive number set once, and health checks run at most once a second, and limits cannot be changed or removed later (container updates are refused). Since TN5 part four a plan can cap, per server, the number of a tenant's containers and the sum of their memory and CPU limits ([Caps](#caps-on-a-tenants-containers-tn5-part-four)); without caps a tenant may still set a limit as large as the node. Process limits are required but not summed. One Compose file runs at most 100 containers, replicas together. A tenant has at most 8 networks on one server, since every bridge network takes a subnet from the Docker daemon's address pools, which everyone on the node shares (a default daemon has about 30; give shared nodes larger `default-address-pools`). Volumes are not counted. Disk I/O, network bandwidth and the image cache are not limited per tenant on a shared node, and disk is capped by refusal, not reserved: a tenant below its cap can still grow a volume until the node's disk is full. Tenants that need guaranteed capacity need a dedicated node | Workload policy (limits required); caps in Core when the tenant creates or deploys |
| The node's own network: its addresses, services listening on them, cloud metadata (`169.254.169.254`), other hosts on its LAN, WeManageIt Core if it runs there | Yes since stage 8, for private addresses: the agent's network fence drops traffic from tenant networks to the node itself, to link-local and metadata addresses and to private ranges (other tenants' and the platform's container networks and the node's LAN included). **No** for public addresses: a tenant can still reach the node's, or another tenant's, published ports on a public address of the node, and WeManageIt Core if it is reachable on a public address. Still require session tokens for instance metadata with a hop limit of 1, and keep Core off shared nodes | The agent's fence (`wmi_tenants`) |
| Root inside a tenant container | **No.** `user` is the tenant's choice and the policy does not require a non-root user; root in a container is root on the node for anything that escapes it (default capabilities, seccomp and AppArmor only). Run shared nodes with user namespace remapping (`userns-remap` in the daemon's configuration), which the policy cannot turn off | The node's daemon configuration |
| Container logs and writable layers filling the disk | Logs: yes since stage 8, every tenant container and Compose service has a bounded log size (Core sets 3 files of 10 MB when none is given; at most 10 files of 100 MB). Writable layers and volumes: partly, the `container_disk` cap refuses new work once a tenant's containers and volumes reach it, but does not stop one from growing (`storage_opt` is refused and needs filesystem support). Watch the node's disk | Workload policy (logs); caps in Core (disk) |
| Compose files that hide any of the above (`extends`, `include`, environment interpolation, YAML anchors and merge keys, profiles, build contexts, env files, `x-` extensions, a key the validator does not know) | Yes: parsed and validated before anything reaches a node; anything the validator does not understand is refused. `extends`, `include`, `build`, `env_file`, anchors, aliases, merge keys, custom tags, several documents and every unescaped `$` are refused. Profiles are allowed and every service is checked whatever its profile | Compose validator, in Core and again in the agent |
| Core itself sending a tenant command that breaks the rules (a bug, or a compromised Core) | A bug: yes, the agent re-checks every tenant command against the same policy and refuses what Core should not have sent. A compromised Core: **no**. It holds the task key and can send platform commands, which act on any object on the node, tenants' included; only the agent's `-docker-restricted` option limits them ([Security 18](security/18-agent-trust.md)). Tenants that cannot trust the platform's Core need their own installation | Agent |
| An older agent that does not know the policy | Yes: it never receives tenant work. Core sends tenant commands only to agents that report the policy version | Core |

Refused inside a tenant, whatever the node: terminals and commands in containers, file uploads into containers, image builds, Swarm, Kubernetes, host scripts, packages, backups of host paths, Fail2ban, CrowdSec and the host firewall. These act on the node, not on a tenant's containers.

Dedicated node required: protection from container escape, private images, guaranteed disk and network capacity, fixed published ports, and anything host-level (host views, terminals on the server, host paths). A node can be dedicated to one tenant (see [Dedicated nodes](#dedicated-nodes)); the policy above still applies to tenant work on it in this phase.

## Threat model

Headings from the plan; what TN1 covers and what it does not.

- **Confused deputy via plugins.** Not covered. Plugins call Core with their own tokens and tables (`plugin_*` are tenant-owned, plugin installs platform-global). TN5 binds a plugin's token to a tenant and adopts plugin-created tables.
- **Tenant Flows reaching platform resources.** Partly: Flow runs and the events that start them now carry their tenant, so a future check has the tenant to compare. Every Flow still hears every event, and nodes act with the run owner's permissions; TN3 matches Flows to the event's tenant and refuses platform-only resources.
- **SSRF.** Unchanged by TN1: existing SSRF guards apply ([security record 13](security/13-public-data-probe-ssrf.md), [21](security/21-secrets-ssrf-deps.md)). A tenant reaching Core's own network or the database is a TN3 review item.
- **Log and metric injection.** Not covered. Service logs and telemetry are platform-wide; TN5 ties Observe's telemetry `tenant` label to tenants and refuses ingest that claims another tenant.
- **Side channels via shared templates.** The shared tables are listed above. Their read policy lets tenants read the platform's rows and their own, never each other's. No shared table is reachable from an opened module yet; each module that opens and reads one gets the timing and existence checks `TestTenancyOpenModules` applies to IDs.
- **Existence and timing (TN3).** Inside a tenant, another tenant's notification or key answers exactly as one that does not exist, changes nothing, and takes as long (median of nine tries each, compared in `TestTenancyOpenModules`). Closed modules answer 404 rather than 403, so their existence is not confirmed either.
- **Privilege inside a tenant (TN3).** Platform roles and rights never apply inside a tenant; tenant roles map to a fixed list of tenant-safe rights, and requests there are capped like scoped keys, so groups and resource permissions cannot raise them.
- **Subdomain takeover (TN6).** A tenant's domain maps only once its TXT record holds a random token Core issued for that tenant and that claim, and only while it is verified: removing it, withholding the tenant's Domains section or archiving the tenant stops it mapping on the next request. A removed claim's token is never reused; another tenant needs a new token in DNS. One verified owner per domain (a unique index), and Core's own names, status page domains and the File Share hostname are refused. What Core cannot see: a domain whose DNS later moves elsewhere while it stays verified here keeps mapping until removed (see [Open questions](#open-questions)), and the reverse proxy must route only the domains Core lists as verified.
- **Host header (TN6).** Core reads the Host the reverse proxy passes. On a tenant's verified domain the request acts in that tenant only, whatever its tenant header, session choice, in-process tenant or API key names; anything else is the one "no access" answer. Only sign-in, the brand, invitation pages and the API behind sign-in answer there; agents, webhooks, single sign-on, share links and every other route Core serves without a session answer 404. A forged Host can only narrow what a request may do, never widen it: on any other host the request is unchanged, and a session issued on a tenant's domain is refused on every other host.
- **Phishing on a tenant's domain (TN6).** A tenant's domain shows the tenant's logo and text on a sign-in page under a name the tenant chose. Only the tenant's members can sign in there (platform staff and members of other tenants get the wrong-password answer), the page names the tenant by the name the platform gave it, and WeManageIt's own mark stays. Single sign-on, passkey-only sign-in and registration are not offered there. What remains: the tenant controls the domain's DNS, so it can point the name at a server of its own that imitates the page and collects the passwords its members type, and a member who also belongs to other tenants, or is platform staff, uses the same password there. Sessions issued on the domain are good there only, which limits a stolen cookie, not a stolen password. Since stage 8 platform staff are refused on a tenant's domain outright, members of several tenants need a second factor there (a password alone, phished on one tenant's domain, opens nothing of theirs), and passwords and second factors are never changed there.
- **Cross-tenant identity (TN2).** Every session, API key, token and invitation passes the gate, which checks the person's memberships on every request; sessions made by passkey, single sign-on, recovery code or password reset are sessions like any other. API keys act only in the tenant they were made in (TN3); other tokens cannot act inside a tenant at all. Invitations name one tenant and are single-use. File Sharing's WebDAV, SFTP and FTP sign-ins never reach the gate, so they refuse anyone who is not platform staff (`auth.SetTenantStaff`). Routes registered outside `auth.Protect` authenticate no person: they are sign-in steps that end in a session, machine credentials (agents, workers, ingest, webhooks, plugin hooks, SCIM) that act for the platform, and token links (file share links, approval and acknowledgement links, run links, calendar feeds, unsubscribe pages); the ones that can carry a session (`/app-api/…`, `/r/…` routes that run as the person) pass it through `Protect`.
- **Enumeration (TN2).** Unknown and forbidden tenants get one answer everywhere; sign-in at a tenant's address answers like a wrong password; invitation links give one answer for every unusable link. Usernames are global: choosing a taken username when accepting an invitation says it is taken, as creating any account does (see [Open questions](#open-questions)).
- **Suspension racing open sessions (TN2).** The gate reads the tenant's status per request, so the first request after the suspension commits is refused; `TestTenancyIdentity` drives writes concurrently with the suspension.

## Rollback

TN1 is additive. Earlier versions of Core never read `tenant_id`, the tenancy tables or the policies, so moving back to the previous version needs nothing: its queries name their columns, its inserts leave `tenant_id` to its default, and the policies do not filter Core's role.

To remove TN1 from a database entirely (for example before restoring an older snapshot tool's expectations), stop every Core and run `tenancy.RollbackSQL` as Core's role:

```sql
DO $$
DECLARE t record; p record;
BEGIN
 FOR p IN SELECT g.tgname, c.relname FROM pg_trigger g JOIN pg_class c ON c.oid=g.tgrelid WHERE c.relnamespace=current_schema()::regnamespace AND g.tgname LIKE 'wmi\_quota\_%' LOOP
  EXECUTE format('DROP TRIGGER %I ON %I', p.tgname, p.relname);
 END LOOP;
 FOR p IN SELECT o.oid::regprocedure AS f FROM pg_proc o WHERE o.pronamespace=current_schema()::regnamespace AND o.proname LIKE 'wmi\_quota\_%' LOOP
  EXECUTE format('DROP FUNCTION %s', p.f);
 END LOOP;
 FOR t IN SELECT name FROM tenancy_tables LOOP
  IF to_regclass(quote_ident(t.name)) IS NULL THEN CONTINUE; END IF;
  FOR p IN SELECT polname FROM pg_policy WHERE polrelid=to_regclass(quote_ident(t.name)) AND polname LIKE 'tenant\_%' LOOP
   EXECUTE format('DROP POLICY %I ON %I', p.polname, t.name);
  END LOOP;
  EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY, DISABLE ROW LEVEL SECURITY', t.name);
  IF NOT EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=to_regclass(quote_ident(t.name)) AND a.attname='tenant_id' AND NOT a.attisdropped
   AND (EXISTS(SELECT 1 FROM pg_index i WHERE i.indrelid=a.attrelid AND i.indisunique AND a.attnum=ANY(i.indkey::int2[]))
    OR EXISTS(SELECT 1 FROM pg_constraint c WHERE c.contype IN ('p','u','f','x') AND ((c.conrelid=a.attrelid AND a.attnum=ANY(c.conkey)) OR (c.confrelid=a.attrelid AND a.attnum=ANY(c.confkey)))))) THEN
   EXECUTE format('ALTER TABLE %I DROP COLUMN IF EXISTS tenant_id', t.name);
  END IF;
 END LOOP;
END $$;
DROP TABLE IF EXISTS tenant_billing_signals, tenant_billing_links, tenant_billing_settings;
DROP TABLE IF EXISTS tenant_domain_sessions, tenant_branding, tenant_domains, tenant_onboarding;
DROP TABLE IF EXISTS tenant_node_shares, tenant_nodes, tenant_quota_states, tenant_usage_daily, tenant_quotas, tenant_plans;
DROP TABLE IF EXISTS tenant_sessions, tenant_invitations, tenant_policies, tenant_support_access, tenant_sections;
DROP TABLE tenancy_tables, tenancy_settings, tenant_members, tenants;
ALTER TABLE IF EXISTS search_docs DROP COLUMN IF EXISTS tenant_id;
ALTER TABLE IF EXISTS search_blind DROP COLUMN IF EXISTS tenant_id;
DELETE FROM module_migrations WHERE module='tenancy';
```

TN2 is additive in the same way: an earlier Core ignores the new tables and columns. Moving back to TN1 while tenants exist re-admits their members as platform people (TN1 knows no tenant gate), so archive or remove tenant members first, or keep TN2. `sessions.id` already existed (the auth module adds it) and is kept.

TN3 is additive too: an earlier Core ignores `tenant_sections`, and the new column default still gives the platform tenant wherever no tenant is set. Moving back to TN2 leaves the opened modules' tables in enforcement mode, which filters only the application role, which TN2 never uses; API keys made inside tenants stop working there (TN2 keeps keys to the platform tenant) but are not deleted.

TN4 is additive as well: an earlier Core ignores the plan, quota and usage tables, and the quota triggers keep refusing rows past a tenant's limits until the rollback above drops them (or a tenant's quota is cleared).

TN6 is additive: an earlier Core ignores the branding, domain and onboarding tables. Moving back stops tenant domains working as tenant addresses: a request for one is then served like any other host, so remove the domains from the reverse proxy first.

TN7 is additive: an earlier Core ignores the billing tables, stops answering signals (the route is gone, so the outside system's signals fail rather than being half applied) and stops suspending for billing. Tenants that billing suspended stay suspended until resumed by hand.

It touches only tables listed in `tenancy_tables`, so `aci_connections`' own `tenant_id` is kept. A table whose `tenant_id` is part of a key (a primary or unique key, a unique index, or a foreign key to or from it) keeps the column too: its module created the column with the table (Recovery, Docs, Infrastructure as Code, Remote Access and the AI tables), dropping it would drop those keys and the next start would not put them back, and a foreign key from another table would stop the rollback. An earlier Core never reads these tables; their policies and row-level security are removed like the others'. A Core of this version adopts everything again on its next start (`TestTenancyUpgrade` and `TestRollback` run exactly this). The application role is cluster-wide and harmless; `DROP OWNED BY wemanageit_app; DROP ROLE wemanageit_app;` removes it.

Database snapshots ([Backups](BACKUPS.md#snapshots)) taken after TN1 include `tenant_id` and the tenancy tables; policies are recreated by `Adopt` when Core starts on a restored database.

## Upgrade risks

- **Locks on first start.** Adding a column with a constant default is a catalog change, but it still takes a brief exclusive lock per table. On a busy installation with several Cores, a table that is in use for more than 3 seconds is skipped and adopted on the next start. Nothing waits indefinitely.
- **Other database roles.** A reporting or replication role that is not the owner, has no `BYPASSRLS` and sets `app.tenant_id` would be filtered. Roles that do not set it are not.
- **Tools that insert rows with `SELECT *` from an older dump** into a table with `tenant_id` get the default, 1. Restoring an older trash snapshot is handled.
- **Native installs** do not get the application role automatically (see [Database roles](#database-roles)); this blocks only future enforcement, never TN1.

## Decisions

Owner decisions:

- **Login modes**: both a tenant's own sign-in address and shared sign-in, where the tenant is derived or chosen (TN2).
- **Identity**: a shared operator identity provider with per-tenant groups, plus bring-your-own OIDC or SAML per tenant (TN4). People stay platform-global; `tenant_members` links them to tenants.
- **Nodes** are shared by default; a node can be dedicated to one tenant (TN5, [Dedicated nodes](#dedicated-nodes)).
- **Suspended tenants** are read-only and keep running: their executions and Schedules continue (`tenants.status`).
- **Resellers**: one level now, `tenants.parent_tenant_id`, with a check that a tenant is not its own parent.
- **No white-labelling.**

Options taken from the plan's recommendations in TN2:

- The request's tenant is decided per request in the authentication chokepoint, never cached; the header for staff and automation, the session's choice for people.
- Deny by default inside tenants until each module is scoped (TN3), rather than letting unscoped modules serve tenant members.
- API keys stay in the platform tenant in TN2.

Options taken from the plan's recommendations in TN3:

- Open modules completely or not at all, in this order: the tenant's own pages, then a member's own data (notifications, API keys). Node-level modules stay closed because the shared-node rules are TN5's.
- Closed routes answer 404 inside tenants, never 403.
- The database guard is row-level security for the application role, used only for confined work, with enforcement on the opened tables only; everything else keeps running as Core's role.
- Tenant roles map to tenant-safe rights; nobody is an administrator inside a tenant.
- The platform's withholding of sections is enforced; the tenant's hiding is a view preference.
- Support access is a viewer, read-only.
- Tenant roles (owner, admin, operator, billing, viewer) for a tenant's own administration rather than a new instance right; two new platform rights, `tenants.manage` and `tenants.support`, both separated from administration.
- Slugs immutable and never reused; tenants archived with a retention date, never deleted; purge is a later, separate step.
- Support access time-boxed (15 minutes to 8 hours), with a reason, visible to the tenant; no consent step from the tenant in TN2.
- Invitations single-use, 1 to 30 days.
- Tenant security policy: second factor, session lifetime, IP allow-list. Password rules and API key lifetimes stay platform-wide.
- Quotas are not enforced in TN2; the Tenants page shows usage (members, invitations, support access, sessions). Quotas come with TN4.

Options taken from the plan's recommendations in TN4:

- Soft and hard limits per kind; plans plus per-tenant overrides; enforcement where rows are created, in the database, so later modules are covered without new code.
- Usage counted from rows, never from counters; metering bounded, leader-only, counts only, 400 days kept.
- Lowering a limit never removes or stops anything.
- Plans and quotas are a new separated platform right, `tenants.quotas`, rather than part of `tenants.manage`.
- Notices through the existing notification catalog: the tenant inbox for owners, a `tenant_quota` alert for platform staff.
- No billing in Core: no prices, invoices or payment data; a usage API for an outside billing system.

Options taken from the plan's recommendations in TN5:

- One workload policy, an allow-list, in a package both Core and the agent build (`internal/tenancy/workload`), enforced at the one place Core queues agent tasks and again on the agent, rather than checks in each module.
- Names and labels set by Core (`t<tenant>-<name>`, `io.wemanageit.tenant`); the tenant is part of the signed task, and the agent checks it against each object's label.
- Compose files refused when they use anything the validator does not model: `extends`, `include`, interpolation (any `$`), anchors, aliases and merge keys, profiles, `build`, secrets and configs, and every unknown key.
- Shared nodes by default as the owner decided, read as: offering a server to tenants defaults to shared, and dedicated is the option. A server not offered at all takes no tenant work (deny by default).
- A dedication is refused while another tenant's containers run on the server; release with tenant containers present needs the server's name typed; nothing is moved or stopped automatically.
- Agents report the policy version they enforce (`X-WMI-Agent-Tenancy`) and Core gates tenant work on it, so the agent protocol stays compatible.
- tenant_id indexes built online at start, never in a migration transaction.
Where the plan and the code disagreed, the code was followed: the plan placed domain-based tenant resolution and a tenant-scoped identity right in TN2. Domains need verification and a takeover story and the identity providers they would route to are per-tenant (TN4), so TN2 resolves tenants by path, header and session only; tenant administration uses tenant roles because people and providers remain platform-wide until TN4.

Options taken from the plan's recommendations in TN6:

- Branding is a logo, an icon, an accent for each theme and a sign-in text; the tenant's name stays the one the platform gave it, and WeManageIt's own mark always stays (no white-labelling).
- Custom domains verified by a DNS TXT record, routed and given TLS by the platform's reverse proxy; Core maps the Host to the tenant and is strict about it.
- The getting started list is read from what the tenant has, not stored step by step; only its dismissal is stored.

Options taken from the plan's recommendations in TN7:

- Billing lives outside Core; Core keeps opaque references, exports usage and takes signed status signals.
- Usage exported by pull (an API staff keys may read), not pushed.
- Overdue maps to the existing suspension (read-only, running), after a grace period, only when the platform turns it on; never to deletion.
- Signals name tenants by a link Core made, never by an ID or a slug; references are set only by platform staff.

### Where the plan and the code differ

- **Enforcement does not force row-level security on the owner.** TN1 forced it; TN3 stopped. Forcing it would filter Core's own role, which runs backups, adoption and every module that is not yet opened, and the plan asks for a maintenance role that bypasses row-level security; Core's role is that role. The application role, which confined work uses, is what enforcement filters.
- **Groups per tenant.** The plan puts per-tenant groups and Applies To in TN3. Groups are tied to identity providers, which are platform-wide until TN4, so groups stay closed inside tenants; tenant roles carry the rights instead.
- **Search, Ctrl+K, Quick Access and activity feeds scoped.** The plan scopes them in TN3. The search index is not tenant-scoped (TN5 in the code's plan), so they stay closed inside tenants rather than open unscoped. A tenant's own Activity is scoped (TN2).
- **MCP keys.** Closed until the modules their tools reach are open.
- **Quota kinds (TN4).** The plan lists containers, log and metric retention and ingest, plugin instances, concurrent sessions, Flow concurrency and fair queueing, and agent message rates. Containers have no table of their own (they are read from the nodes, which are shared, TN5); retention and ingest are Observe's store (TN5); plugin instances are platform-global; sessions, backup storage and AI tokens are metered and warn but are not refused, because refusing them would sign people out, fail backups or stop Flows midway. Flow concurrency and fair queueing need the job dispatcher to know tenants, which it does not yet. The API rate is per Core, not cluster-wide (no shared counter in Valkey yet).
- **Scoping shared services and opening modules (TN5).** The plan scopes search, live events, caches, background producers, logs and metrics, files, backups and secrets per tenant in TN5 and then opens modules. Part one stopped after the data plane and dedicated nodes; part two scopes search, live events, caches and WeManageIt's labels on tenant containers ([Shared services](#shared-services-scoped-by-tenant-tn5-part-two)) and opens live updates. The rest stays closed inside tenants, so nothing is opened unscoped. See [Remaining work by phase](#remaining-work-by-phase).
- **Branding inside the tenant only (TN6).** The plan lists the tenant's name among its branding. A tenant cannot rename itself: its name shows in the platform's pages and in the switcher of people in several tenants, and a tenant naming itself after another, or after the platform, would be a phishing tool. Branding shows inside the tenant and on its own domain's sign-in page, never on the shared sign-in page or at `/t/<slug>`, which by TN2 confirm nothing about which tenants exist.
- **Email templates, webhooks, the docs space and the status page (TN6).** The plan brands emails and webhooks with the tenant's identity and gives tenants a docs space and a status page. Core sends tenant members no email (sign-in mail and notifications are platform-wide) and tenants have no webhooks; Docs and Uptime are closed inside tenants. Each comes when its module opens; nothing was branded that a tenant cannot yet use.
- **Billing (TN7).** The plan's TN7 also has a reseller hierarchy, support tooling (health scores, audit export, erasure requests) and data portability. The owner limited TN7 to billing links, usage export and signals, at one level and without white-labelling; the rest is listed under [Remaining work by phase](#remaining-work-by-phase). The plan puts billing in a hosting plugin using tenant APIs; Core offers the generic APIs and signals such a plugin, or any outside system, can use, and does not know it.
- **Starter templates (TN6).** The onboarding wizard's "starter template" step needs the templates module, which is closed inside tenants; the list links to Stacks instead.
- **Automatic TLS (TN6).** The plan has automatic TLS for tenant domains. Core's own ACME serves Core's names; tenant domains are terminated by the platform's reverse proxy, which already does TLS for Core, so Core issues no certificates for tenant domains.
- **Where usage shows.** The plan puts tenant usage on the tenant's Overview; it is its own section, Usage, which Billing members see as well as Owners and Admins, and which the platform can withhold.

## Open questions

- **Usernames are global.** Accepting an invitation with a username someone else has answers "taken", which tells the holder of a valid invitation that the username exists. Per-tenant usernames, or email-only sign-up, would close it; both touch sign-in for everyone. Until then it is bounded: only the holder of an open link can ask, ten times a minute per address and per link, and an account's name alone does not sign anyone in (sign-in failures lock the name). A generic message would not help, since any refusal of a well-formed name still means taken.
- **Support consent.** Support access is visible to the tenant but needs no approval from it. A tenant setting that requires an owner's approval could come with TN4.
- **Editions.** The tenancy module is in the full edition and the platform core every standalone edition carries; whether standalone editions should offer tenants at all is a product decision.
- **Purge.** How long the default retention should be, and who may shorten it, is open until purge exists.
- **Quota counting cost.** Each limited row counts its tenant's rows again. Since TN5 the count uses an index on `tenant_id` ([Indexes on tenant_id](#indexes-on-tenant_id)), so it reads only the tenant's own rows, but a bulk insert of n rows into one limited tenant still costs about n²/2 index entries. A statement-level check or a per-tenant counter row would make it linear; both change how the triggers work.
- **Upserts at a limit.** `INSERT … ON CONFLICT DO UPDATE` fires the insert check before the conflict is found, so at a limit it is refused even when it would only update an existing row. No route of a tenant does this today; a module opened later that upserts tenant rows would need an update instead.
- **Cost for single-tenant installations.** The triggers exist whether or not a tenant does; for the platform's rows they cost the `WHEN` test only (measured about 2 µs a row on a bulk insert into `environments`). Installing them only once a tenant has limits would remove that, at the price of DDL while Core runs.
- **Dedicated by default (answered, stage 8).** The owner chose dedicated servers by default, with an explicit Share Between Tenants choice, and the network fence, metadata blocking and disk caps above for tenant work.
- **Ports on shared nodes.** Host ports are first come, first served, and a stopped container does not hold its port. Reserving ports per tenant, or refusing published ports on shared nodes, are product choices.
- **Caps on tenant containers.** Answered in part four from the tenant's plan, per server, for the count, memory and CPU ([Caps](#caps-on-a-tenants-containers-tn5-part-four)). Still open: whether the node's offer should carry its own budget (shared between tenants), whether process limits should be summed, and whether stopped containers should count (they do now, so starting one is never refused).
- **Registries a tenant may pull from.** Tenants pull nothing for now ([Registries and image pulls](#registries-and-image-pulls-tn5-part-three)); creating a container or a Stack works only with images already on the server. The per-offered-server allow-list was not built in part four: doing it safely needs the agent to resolve the registry's name and refuse internal and private addresses at connection time (not only at check time, against DNS rebinding), size and rate caps on pulls, and a way to pull without the platform's credentials, which is more than a small change to the agent. Which registries count as public, and whether a dedicated server may allow private ones, are product choices.
- **Tenant changes and the Change Calendar.** Tenant actions are refused while a blocking or approval freeze covers the server, and are not written to the change ledger (they are in both audit trails). Whether tenants should see that a freeze is on (its window, not its title), and whether their changes belong in the ledger, are product choices.
- **Search inside tenants.** Search stays closed: every source would need to be tenant-scoped, and the servers and containers a tenant now sees are listed by the tenant view, not by modules whose documents the index holds.
- **Platform tasks on tenant objects.** Platform staff may act on tenant containers by design, and a compromised Core can do the same. An agent option that refuses platform tasks on objects that carry a tenant label (with tenant work then the only way to change them) would make the agent a real second line against Core, at the cost of staff operating those objects only through the tenant.
- **Re-checking tenant domains (answered, stage 8).** A verified domain's TXT record is checked again every day (`RecheckDomains`, run with the usage rounds, at most 200 domains a round, oldest check first). The first failure records `recheck_failed_since` and tells the tenant's Owners and Admins and platform staff; a record back clears it; a record still failing 7 days after the first failure unpins the domain: it goes back to `pending`, stops mapping, keeps its token and is recorded as `tenancy.domain.unpin` in both trails. A DNS outage shorter than 7 days disconnects nobody.
- **Look-alike domains (answered, stage 8).** A name with an internationalised (`xn--`) label, or whose own label (the part before the public suffix) reads like the own label of one of Core's names once confusable characters are folded (`0`/`o`, `1`/`l`/`i`, `rn`/`m`, `vv`/`w`, hyphens and others), under another registrable domain, is stored with `needs_approval` (the reason) and maps only once platform staff approve it (`POST /api/tenants/{id}/domains/{domain}/approve`, `approved_at`), as well as being verified. The fold is a heuristic: it catches the common forms, not every confusable character, so staff should still read each approval.
- **Staff and multi-tenant people on tenant domains (answered, stage 8).** Only the tenant's members act on its domain. The gate refuses platform staff there outright, members or not, and support access (used at the shared address only); a member of several tenants needs a session with a second factor (or a key made with one); and the password, second factor, passkey and recovery code changes (`securityChanges` in `access.go`) are refused there, so a domain whose DNS was taken over cannot serve a copy of those pages to collect them.
- **Who may connect domains (TN6).** Tenant Owners and Admins connect domains themselves, at most five a tenant; the platform can take one down or withhold Domains. Whether a domain should also need the platform's approval before it maps is a product choice.
- **Billing webhooks (TN7).** Usage is pulled; Core does not push it or status changes. Pushing needs a target URL the platform sets, the SSRF guard and retries; whether it is worth it next to the pull API is open.
- **What a signal may say (TN7).** Signals say current or overdue. Whether billing should also be able to ask for a plan change, or report a cancelled subscription (and what that should do, short of deletion), are product choices.
- **The grace period's start (TN7).** It starts when Core hears of the overdue status, not when the outside system says it began, so a delayed signal lengthens it. Trusting `occurredAt` would let a sender shorten it.
- **What the API rate counts.** It is a fixed calendar minute per Core, and every request the gate admits counts, including ones a handler then refuses; any member can spend the minute for the others. Per-member shares, or counting writes only, are product choices.

## Remaining work by phase

- **Remote Access** ([REMOTE-ACCESS.md](REMOTE-ACCESS.md)) is closed inside tenants, like Terminals. Its tables (`remote_connections`, `remote_connection_folders`, `remote_connection_access`, `remote_favourites`, and the recording tables `remote_sessions`, `remote_recordings`, `remote_recording_chunks`, `remote_recording_shares` and `remote_recording_settings`, and the access tables `remote_policies`, `remote_access_settings` and `remote_access_requests`) carry `tenant_id` and are in the registry, and its queries are filtered by the request's tenant, so it can open once tenant terminals do. `TestRemoteAccessClosedInTenants` fails if a tenant route opens it first.
- **TN2** (done): see [What TN2 puts in place](#what-tn2-puts-in-place). Tenant domains moved to TN4 with per-tenant identity.
- **TN3** (done): see [What TN3 puts in place](#what-tn3-puts-in-place). Still to open, module by module, with the same harness: every closed module above whose data and background work can be confined; composite `(tenant_id, …)` indexes as each opens.
- **TN4** (this branch, quotas): see [What TN4 puts in place](#what-tn4-puts-in-place). Still to come: per-tenant identity providers and groups, tenant domains (verified), support consent, quotas for containers, retention and Flow concurrency, and a cluster-wide API rate.
- **TN6** (this branch): branding (logo, icon, accents within Graphite's contrast, sign-in text), the tenant's own domains (TXT verification, Host pinning, strict routes on the domain), the domain's branded sign-in page and the getting started list; see [What TN6 puts in place](#what-tn6-puts-in-place). Still to come with their modules: branded email and webhooks, a tenant docs space and status page, starter templates; and periodic domain re-verification.
- **TN7** (this branch, billing links and usage export): see [What TN7 puts in place](#what-tn7-puts-in-place). Still to come from the plan's TN7: the reseller hierarchy (the owner chose one level), support tooling (tenant health score, audit export for a tenant, erasure requests) and data portability (a full tenant export and import); outbound billing webhooks; the desktop client's billing views.
- **TN5** (this branch, parts one to three): the shared-node threat model, the workload policy in Core and the agent, the Core gate on every tenant task, dedicated and shared nodes, and the `tenant_id` indexes; then the search index, live events (the stream opened), the platform caches and WeManageIt's labels on tenant containers, scoped by tenant ([Shared services](#shared-services-scoped-by-tenant-tn5-part-two)); then background work run as its owning tenant (Jobs, Schedules, Flows), container logs and metrics owned from Docker's record with a proven server-side filter, image pulls and registry credentials refused for tenants, and the tenant view's Servers (offered servers and the tenant's containers) and Logs; then (part four) the tenant's inline Compose Stacks, start, stop, restart, remove and create of its own containers and Stacks, and per-server caps from the plan. Still to come, in order: per-offered-server registry allow-lists so tenants can pull; shared bindings; the WebSocket; files, backups and volume archives stay closed; relax the policy on dedicated nodes; plugins (tokens and dynamic tables), Data Tables and Pipelines' dynamic tables, the `aci_connections` rename.
