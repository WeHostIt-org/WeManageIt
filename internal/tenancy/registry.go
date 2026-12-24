package tenancy

import (
	"sort"
	"strings"
)

// Class says who owns a table's rows (docs/TENANCY.md, "Table inventory").
type Class string

const (
	// Platform tables hold the install's own configuration and
	// infrastructure: settings, editions, the plugin catalog, identities,
	// Core's certificates. No tenant ever reads them through a tenant.
	Platform Class = "platform"
	// Tenant tables hold rows that each belong to exactly one tenant:
	// servers, stacks, Flows, credentials, logs, backups.
	Tenant Class = "tenant"
	// Shared tables hold rows the operator publishes for every tenant to
	// read (templates, advisories, built-in benchmarks) beside rows a
	// tenant adds for itself.
	Shared Class = "shared"
)

// Entry is a table's classification.
type Entry struct {
	Class Class
	// Adopt says whether the table gets tenant_id and row-level security
	// policies now. Tenant and shared tables are adopted unless Note says
	// why not yet.
	Adopt bool
	// Pending marks a table another branch adds: it is adopted as soon as
	// it exists.
	Pending bool
	// Note explains an exception.
	Note string
}

// platformTables are platform-global.
const platformTables = `
module_migrations settings tenants tenant_members tenancy_tables tenancy_settings
tenant_invitations tenant_sessions tenant_policies tenant_support_access tenant_sections
tenant_plans tenant_quotas tenant_usage_daily tenant_quota_states tenant_nodes tenant_node_shares
tenant_branding tenant_domains tenant_onboarding tenant_domain_sessions
tenant_billing_settings tenant_billing_links tenant_billing_signals tenant_billing_events
audit_settings auth_settings backup_settings backup_gate_settings backup_queue_settings compliance_settings cost_settings cloud_settings
crowdsec_settings fail2ban_settings file_settings host_package_settings iam_settings image_update_settings incident_settings inventory_settings
monitoring_settings notify_settings obs_settings rightsizing_settings proxmox_guest_settings proxmox_update_settings telemetry_settings terminal_settings uptime_settings
version_settings vuln_settings webview_settings website_settings action_dependency_settings
appcat_sources appcat_apps appcat_installs appcat_tenants
start_pages start_links start_settings start_tenants
core_acme core_acme_cache core_key_check core_replicas core_tls
agent_ca agent_trust agent_trust_anchors agent_anchor_loads agent_nonces stepca_state stepca_revocations
addon_valkey openbao_installations
users sessions auth_mail auth_policy_history auth_identities auth_directory_users auth_released_identities auth_saml_assertions
auth_logout_tokens auth_passkeys auth_totp auth_recovery auth_password_resets auth_devices auth_failures auth_challenges
contact_methods notification_rules user_notification_settings push_settings
plugins plugin_catalogs plugin_uploads plugin_secrets plugin_store plugin_tool_runs
approval_settings approval_notice_tests approval_admin_changes
service_logs queue_samples worker_groups workers worker_events version_upgrades
audit_destinations secret_backends section_policies health_acks search_state search_outbox
file_protocols file_page_settings
`

// sharedTables are shared-readable.
const sharedTables = `
app_templates vuln_intel compliance_frameworks compliance_controls compliance_checks compliance_check_controls
compliance_benchmarks ai_prices cost_rates sec_geoip
`

// tenantTables are tenant-owned.
const tenantTables = `
action_codebases action_dep_caches action_dependency_sets action_host_runs action_host_targets action_host_waivers action_locks
action_results action_tokens action_versions actions agent_certificates agent_keys agents ai_access_keys ai_access_settings ai_assistant_prefs ai_assistant_settings ai_conversation_messages ai_conversations ai_digests ai_eval_runs ai_evals ai_group_limits ai_help_shares ai_keys ai_knowledge ai_knowledge_searches ai_knowledge_state ai_limits ai_log_reads ai_model_servers ai_oauth_clients ai_oauth_codes ai_oauth_grants ai_oauth_requests ai_oauth_tokens ai_policy ai_providers ai_requests ai_reservations ai_rules ai_turns ai_usage ai_usage_alerts
ai_user_limits ai_user_settings ai_user_usage ai_vector_chunks ai_vector_stores alert_attachments alert_deliveries alerters alerts app_build_files app_builds app_catalogs
app_deployments approval_secrets approvals apps asset_runbooks audit auth_api_keys auth_elevations auth_grants auth_invitations
auth_jwt_issuers auth_jwt_revocations auth_jwt_used auth_mapping_versions auth_migrations auth_offboardings auth_providers
auth_review_items auth_reviews auth_role_mappings auth_scim_connectors auth_scim_users backup_download_tickets backup_healthchecks
backup_holds backup_key_reveals backup_limits backup_policies backup_policy_repositories backup_recovery_plans backup_repositories
backup_repository_keys backup_restore_plans backup_restore_tests backup_runs backup_snapshots backup_waits builder_instances
builder_leases builders builds change_events change_freezes change_overrides change_requests chatops_activity chatops_channels chatops_codes chatops_connections chatops_links chatops_posts chatops_rate chatops_requests chatops_seen checkouts ci_runs ci_tests
cloud_catalog_cache cloud_operations cloud_pools cloud_providers cloud_scale_events cloud_servers
compliance_admissions compliance_assignments compliance_baselines compliance_deploy_policies compliance_drift compliance_endpoints compliance_events
compliance_facts compliance_findings compliance_manual compliance_plans compliance_policies compliance_policy_versions
compliance_reports compliance_results compliance_scans compliance_scores compliance_stack_checks compliance_waivers
connection_resources cost_assignments cost_budget_months cost_budgets cost_capacity_daily cost_lines cost_manual cost_sources
cost_usage_daily credential_oauth_states credential_state crowdsec_alerts crowdsec_allowlists crowdsec_bouncers crowdsec_buckets
crowdsec_backups crowdsec_counts crowdsec_decisions crowdsec_events crowdsec_hub crowdsec_hub_holds crowdsec_lapis crowdsec_machines crowdsec_plans crowdsec_requests crowdsec_seen crowdsec_servers dashboard_folder_permissions dashboard_folders dashboard_library_panels
dashboard_preferences dashboard_versions dashboards datatable_assets delivery_settings environments escalation_policies
escalation_steps event_trigger_events event_triggers fail2ban_bans fail2ban_counts fail2ban_events fail2ban_jails fail2ban_requests
fail2ban_servers fw_hosts sec_events fw_collect fw_proxy_hosts fw_proxy_minutes fw_proxy_top fw_cloudflare fw_cloudflare_zones fw_traffic_hosts sec_flows sec_flows_hourly sec_dns_names fw_flow_destinations fw_exposure_hosts fw_exposure_expected fw_cloudflare_dns fw_scans fw_scan_results sec_exposure_findings fw_rulesets fw_ruleset_servers fw_rule_applications fw_path_intents fw_path_settings fw_path_findings fw_path_layers
sec_rules sec_rule_versions sec_detections sec_suppressions sec_rule_seen fim_hosts fim_baselines fim_changes sec_cases sec_case_items sec_assess_hosts sec_assess_history hunt_queries sec_secret_findings sec_reports
sec_behaviour_findings
iac_settings iac_runner_images iac_projects iac_environments iac_variables iac_runs iac_plan_files iac_networks iac_deliveries
iac_state_versions iac_state_locks iac_state_tokens iac_policies iac_policy_results iac_policy_waivers iac_drift_reports iac_resources
fw_threat_feeds fw_threat_entries fw_threat_matches fw_active_response_rules fw_active_responses fw_cloudflare_rules fw_cloudflare_actions fw_ids_hosts sec_ids_alerts sec_ids_packets sec_ids_records sec_tls_fingerprints sec_dns_anomalies fw_ids_rulesets fw_ids_servers fw_ids_changes fw_ip_notes fw_hunts fw_report_schedules fw_report_runs sec_event_hours
file_access_secrets file_connections file_connectors file_share_grants file_share_links file_share_pending
file_shares file_transfer_jobs file_transfers file_upload_parts fleet_deployment_targets fleet_deployments fleet_device_variables
fleet_edge_jobs fleet_edge_run_targets fleet_edge_runs fleet_group_access fleet_groups fleet_policies flow_agent_state
flow_ai_messages flow_binary_blobs flow_binary_files flow_binary_refs flow_eval_cases flow_eval_results flow_eval_runs
flow_evaluations flow_insights flow_listeners flow_node_ops flow_node_runs flow_plugin_hooks flow_plugin_polls flow_responses
flow_runs flow_step_cache flow_templates flow_versions flow_waits flows git_accounts git_deliveries git_repositories
git_stack_deliveries gitops_automations gitops_resources gitops_syncs host_file_changes host_management host_metrics
host_metrics_live host_package_plans host_package_runs host_update_checks http_route_deliveries http_route_files
http_route_listens http_routes iam_group_members iam_groups iam_permissions iam_role_assignments iam_roles image_update_decisions
image_update_events image_update_policies image_update_status imports incident_action_items incident_asset_settings
incident_contact_tests incident_events incident_inbound incident_integrations incident_links incident_pages
incident_paging_providers incident_proposals incident_resources incident_responders incident_reviews incident_rules
incident_signal_queue incident_signals incident_source_seen incidents inventory_assets inventory_attributes inventory_changes
inventory_edges inventory_identifiers inventory_matches inventory_projects inventory_sources inventory_views item_versions
job_leases job_masks jobs kube_access kube_gatekeeper kube_git_syncs kube_helm_repos kube_helm_sources kube_metrics kube_omni
kube_omni_clusters kube_policies kube_policy_runs kube_prometheus kube_protection_plans kube_protection_runs kube_settings
kube_webhooks monitoring_alerts monitoring_targets monitoring_thresholds notify_audience_members notify_audiences notify_digests
notify_event_types notify_events notify_held notify_preferences notify_quiet_hours notify_routes notify_runs notify_seen
notify_source_rejects notify_source_samples notify_sources notify_subscribers notify_templates notify_unsubscribes obs_agent_logs obs_host_collectors
obs_annotations obs_correlations obs_datasource_access obs_datasources obs_ingest_tokens obs_migrations obs_profile_targets
obs_query_history obs_reports obs_rule_groups obs_rule_history obs_rule_state obs_rules obs_scrape_jobs obs_silences obs_slo_breaches obs_slo_buckets obs_slo_exclusions obs_slos
obs_snapshots onboarding_settings onboarding_state oncall_layers oncall_notes oncall_overrides oncall_schedules oncall_swaps oncall_unavailable push_devices pipeline_model_runs pipeline_model_state pipeline_partitions
pipeline_runs pipeline_snapshots pipelines plugin_approval_requests plugin_connection_links plugin_connections plugin_environments
plugin_event_sources plugin_events plugin_hook_keys plugin_imports plugin_reads plugin_schedule_runs plugin_scopes plugin_sessions plugin_tokens
plugin_workspaces procedure_deliveries procedures promotions proxmox_backups proxmox_integrations proxmox_operations
proxmox_pbs_carried proxmox_pbs_carry_runs proxmox_pbs_events proxmox_pbs_servers proxmox_update_plans proxmox_update_runs registries remote_connection_access remote_connection_folders remote_connections
remote_access_requests remote_access_settings remote_favourites remote_gateway_settings remote_instances remote_policies remote_recording_chunks remote_recording_settings remote_recording_shares remote_recordings
remote_sessions resource_metadata resource_types run_links runbook_links
proxmox_addresses proxmox_bootstrap_reports proxmox_bootstrap_tokens proxmox_breakglass proxmox_dependencies proxmox_firewall_changes proxmox_firewall_state proxmox_guest_profiles proxmox_maintenance
proxmox_networks proxmox_profile_versions proxmox_profiles proxmox_provision_settings proxmox_provisions proxmox_snapshot_reviews proxmox_snapshot_runs proxmox_steps proxmox_templates
proxmox_admin_settings proxmox_admin_settings_history proxmox_host_backups proxmox_monitor_settings proxmox_node_facts proxmox_capacity_samples proxmox_node_identity proxmox_notification_events proxmox_signin_addresses
proxmox_exposures rightsizing_items rightsizing_requests
runbook_run_attempts runbook_run_steps runbook_runs runbook_versions runbooks schedule_occurrences schedules search_prefs
search_recent search_saved share_users software_artifacts software_components ssh_hosts ssh_login_rules ssh_servers
stack_deployments stack_image_pulls stack_values stacks storage_assets swarm_managers swarm_stacks swarms teleport_connections
teleport_event_cursor teleport_nodes teleport_requests teleport_rules teleport_sessions uptime_agent_requests uptime_agents
uptime_assets uptime_beats uptime_docker_hosts uptime_domains uptime_imports uptime_incident_updates uptime_incidents uptime_journey_runs
uptime_maintenance uptime_monitor_tags uptime_monitors uptime_page_designs uptime_page_drafts uptime_page_groups
uptime_page_monitors uptime_pages uptime_proxies uptime_state uptime_stats uptime_tags uptime_watchers user_notifications
vuln_artifacts vuln_candidate_findings vuln_candidates vuln_changes vuln_coverage vuln_drafts vuln_events vuln_exceptions
vuln_findings vuln_full_scans vuln_gate_decisions vuln_links vuln_plans vuln_reports vuln_runs vuln_scans webhook_deliveries webhook_tokens
webhook_triggers website_draft_assets website_drafts website_extractions website_members website_previews website_releases
website_reports website_sites webview_addresses webview_boards workflow_outputs workflow_runs workflow_tasks workspace_datatables
workspace_error_handlers workspace_error_runs workspace_folders workspace_forks workspace_groups workspace_invitations
workspace_keys workspace_members workspace_permissions workspace_storage workspace_trash workspaces
recovery_settings recovery_objectives readiness_checks readiness_exemptions readiness_history readiness_rules readiness_services readiness_settings recovery_facts recovery_plans recovery_plan_versions recovery_runs recovery_run_steps recovery_run_events recovery_run_starts recovery_drill_targets recovery_drill_schedules recovery_drill_results recovery_report_exports recovery_production_credentials
docs_settings docs_spaces docs_pages docs_page_versions docs_drafts docs_redirects docs_permissions docs_attachments docs_blobs docs_links docs_recent_searches docs_page_services
docs_import_jobs docs_import_items docs_import_map docs_git_sync docs_git_files docs_public_sites docs_public_pages docs_comments docs_watches docs_digests docs_import_chunks docs_comment_edits docs_notices docs_limits
work_settings work_projects work_project_rules work_issue_types work_statuses work_link_types work_components work_versions work_issues
work_field_defs work_field_values work_screens work_comments work_reactions work_worklogs work_attachments work_attachment_chunks work_links work_watchers
work_votes work_history work_refs work_recent work_workflows work_workflow_versions work_workflow_assignments work_pending_transitions work_actions work_boards work_sprints work_sprint_events work_status_log work_rate work_filters work_filter_subscriptions work_dashboards work_notify_mutes work_alert_links work_hooks work_hook_seen work_email_threads work_request_types work_orgs work_org_members work_desk_access work_queues work_sla_calendars work_slas work_sla_timers work_canned work_csat work_kb_feedback work_teams work_team_members work_absences work_plans work_plan_scenarios work_plan_changes work_plan_risks work_goals work_goal_issues work_import_jobs work_import_refs
`

// pendingTables are tenant-owned tables other branches add (Quick Access
// and the change calendar's iCal feed). They are adopted on the first
// start after they exist.
const pendingTables = `quick_access quick_access_seeded quick_access_defaults change_ical_tokens
obs_ingest_sources obs_saved_queries obs_saved_query_shares dashboard_playlists obs_public_dashboards obs_time_intervals obs_notification_policies
database_instances database_settings`

// notAdopted are tenant-owned tables that do not get tenant_id in TN1,
// and why.
var notAdopted = map[string]string{
	"aci_connections":    "Its tenant_id column already holds the Azure tenant (text). Rename it to azure_tenant_id before adopting the table (TN5).",
	"search_docs":        "Derived search index, rebuilt from the source rows and left out of snapshots. Scoped by its own tenant_id, which the indexer copies from each document's source row (TN5); search filters by it in its queries rather than by row-level security.",
	"search_blind":       "Derived search index (blind index of sealed fields), with its own tenant_id from the source row like search_docs (TN5).",
	"search_plugin_docs": "Derived search index of plugin documents; scoped with search and plugins in TN3 and TN5.",
}

// Registry is every table of Core's schema with its classification. A
// table missing from it fails TestTenancyInventory.
var Registry = buildRegistry()

func buildRegistry() map[string]Entry {
	out := map[string]Entry{}
	for _, n := range strings.Fields(platformTables) {
		out[n] = Entry{Class: Platform}
	}
	for _, n := range strings.Fields(sharedTables) {
		out[n] = Entry{Class: Shared, Adopt: true}
	}
	for _, n := range strings.Fields(tenantTables) {
		out[n] = Entry{Class: Tenant, Adopt: true}
	}
	for _, n := range strings.Fields(pendingTables) {
		out[n] = Entry{Class: Tenant, Adopt: true, Pending: true, Note: "Added by another branch; adopted on rebase."}
	}
	for n, why := range notAdopted {
		out[n] = Entry{Class: Tenant, Note: why}
	}
	return out
}

// Adopted lists the tables that get tenant_id, in name order.
func Adopted() []string {
	out := []string{}
	for n, e := range Registry {
		if e.Adopt {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
