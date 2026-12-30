# Terraform provider for WeManageIt

The provider manages directly connected environments, Compose stacks, agent keys, Flows, alert rules, Alerters, uptime monitors, status pages, tenants, plugin connections, section settings, Shared Configuration, groups, permissions and role templates, and reads servers. [Manage WeManageIt from Code](../../docs/MANAGE-FROM-CODE.md) explains secrets, imports and versions. It is built on the Terraform Plugin Framework.

```hcl
terraform {
  required_providers {
    wemanageit = { source = "wemanageit/wemanageit" }
  }
}

provider "wemanageit" {
  url = "https://manage.example.org" # or WMI_URL
  # api_key from WMI_API_KEY: an administrator's API key
}

data "wemanageit_environments" "all" {}

locals {
  edge = one([for e in data.wemanageit_environments.all.environments : e.id if e.name == "edge-01"])
}

resource "wemanageit_stack" "web" {
  environment_id = local.edge
  name           = "web"
  definition     = file("${path.module}/web/compose.yaml")
  deploy         = true # deploy after each change and wait for it
}

resource "wemanageit_environment" "build" {
  name     = "build-host"
  endpoint = "https://build.example.org:2376"
  tags     = ["build"]
  tls_ca          = file("ca.pem")
  tls_certificate = file("cert.pem")
  tls_key         = file("key.pem")
}
```

| Kind | Name | Notes |
|---|---|---|
| Resource | `wemanageit_environment` | `name`, `endpoint`, `kind` (`docker` or `kubernetes`, replaces when changed), `tags`, and write-only `tls_ca`, `tls_certificate`, `tls_key` and `tls_token`. Agent-managed servers enroll themselves and are not managed here. |
| Resource | `wemanageit_stack` | `environment_id` and `name` (both replace when changed), `definition`, `deploy` (default false: only save) and computed `version`. Deleting forgets the definition; running services stay. |
| Resource | `wemanageit_agent_key`, `_flow`, `_alert_rule`, `_alerter`, `_monitor`, `_status_page`, `_tenant`, `_tenant_quota`, `_plugin_connection`, `_section_policy`, `_shared_variable`, `_group`, `_group_member`, `_permission`, `_role_template`, `_role_assignment` | See [docs/resources](docs/resources). Secrets are write-only arguments, which need Terraform or OpenTofu 1.11 or later. |
| Data source | `wemanageit_environments` | Every environment and server, with `id`, `name`, `endpoint`, `kind` and `tags`. |
| Data source | `wemanageit_groups`, `wemanageit_roles` | `items` with `id`, `name` and `description`. |
| Data source | `wemanageit_account` | A person or service account by `name`, with `id`, `kind` and `principal`. |

Groups, permissions and roles need the key of a service account that [manages access](../../docs/PERMISSIONS.md#keys-that-manage-access).

The provider also takes `ca_file` (or `WMI_CA_FILE`), a PEM bundle to trust for Core's certificate. `wemanageit_environment` also has a computed `has_tls`: whether WeManageIt holds credentials for it.

Resources import by ID: `terraform import wemanageit_stack.web <id>`. A membership is `<group ID>/<user ID>` and a role assignment `<role ID>/<principal>`. Onboarding keys cannot be imported.

## Building and testing

```sh
go build -o terraform-provider-wemanageit .
```

Until the provider is published, point Terraform at the build with `dev_overrides` in `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides { "registry.terraform.io/wemanageit/wemanageit" = "/path/to/this/directory" }
  direct {}
}
```

`go test ./...` speaks the plugin protocol to the provider and needs neither Terraform nor a Core. In the main module, `WMI_PROVIDER_TEST=1 go test -run TestTerraformProvider ./internal/server` (with `TEST_DATABASE_URL`) starts a throwaway Core and runs the resources against it. `go run ./release -version X.Y.Z` writes the files a registry release needs.

The acceptance test drives the Terraform CLI against a live, disposable workspace:

```sh
TF_ACC=1 WMI_URL=… WMI_API_KEY=… TERRAFORM=terraform go test -run TestAcceptance .
```

It covers apply, a no-change plan, an update in place, recreating a stack deleted outside Terraform, import and destroy.
