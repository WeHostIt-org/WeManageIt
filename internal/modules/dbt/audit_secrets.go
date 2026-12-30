package dbt

import "wemanageit/internal/platform"

// The audit trail leaves out repository tokens and the files' text.
var (
	_ = platform.AuditSecrets("POST /api/workspaces/{id}/dbt-projects", "gitToken", "files.*")
	_ = platform.AuditSecrets("PUT /api/workspaces/{id}/dbt-projects/{project}", "gitToken", "files.*")
	_ = platform.AuditSecrets("PUT /api/workspaces/{id}/dbt-projects/{project}/file", "body")
)
