# Terraform provider for WeManageIt

The provider manages directly connected environments (Docker engines and Kubernetes clusters) and saved Compose stacks, and reads every environment and server. It is built on the Terraform Plugin Framework.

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
| Data source | `wemanageit_environments` | Every environment and server, with `id`, `name`, `endpoint`, `kind` and `tags`. |

The provider also takes `ca_file` (or `WMI_CA_FILE`), a PEM bundle to trust for Core's certificate. `wemanageit_environment` also has a computed `has_tls`: whether WeManageIt holds credentials for it.

Both resources import by ID: `terraform import wemanageit_stack.web <id>`.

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

The acceptance test drives the Terraform CLI against a live, disposable workspace:

```sh
TF_ACC=1 WMI_URL=… WMI_API_KEY=… TERRAFORM=terraform go test -run TestAcceptance .
```

It covers apply, a no-change plan, an update in place, recreating a stack deleted outside Terraform, import and destroy.
