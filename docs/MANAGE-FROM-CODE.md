# Manage WeManageIt from Code

Keep WeManageIt's own settings in a repository, and use it from your pipelines:

- the **Terraform and OpenTofu provider** ([integrations/terraform](../integrations/terraform));
- the **Ansible collection** ([integrations/ansible](../integrations/ansible/ansible_collections/wemanageit/wemanageit)), with modules and an inventory of your Servers;
- the **GitLab CI components** ([integrations/gitlab](../integrations/gitlab)).

All three only use the public [API](API.md) with an API key, so a key's role, [permissions](PERMISSIONS.md), the audit trail, freezes and approvals apply as they do in the app. This page is about managing WeManageIt itself. To run your own OpenTofu or Ansible code from WeManageIt, see [Infrastructure as Code](IAC.md).

## What can be managed

| Object | Terraform and OpenTofu | Ansible module | Notes |
|---|---|---|---|
| Direct environments | `wemanageit_environment` | `environment` | |
| Compose stacks | `wemanageit_stack` | `stack` | |
| Agent onboarding keys | `wemanageit_agent_key` | `agent_key` | The key is returned once, when it is made. |
| Flows | `wemanageit_flow` | `flow` | |
| Alert rules | `wemanageit_alert_rule` | `alert_rule` | |
| Alerters | `wemanageit_alerter` | `alerter` | |
| Uptime monitors, [journeys](JOURNEYS.md) included | `wemanageit_monitor` | `monitor` | |
| Status pages | `wemanageit_status_page` | `status_page` | A logo is set in the app. |
| Tenants and their quotas | `wemanageit_tenant`, `wemanageit_tenant_quota` | `tenant`, `tenant_quota` | A tenant is never deleted from here. |
| Plugin connections | `wemanageit_plugin_connection` | `plugin_connection` | The plugin is installed in the app. |
| Section settings | `wemanageit_section_policy` | `section_policy` | |
| Shared Configuration | `wemanageit_shared_variable` | `shared_variable` | |
| Groups and roles | data sources `wemanageit_groups`, `wemanageit_roles` | | Read only, see below. |

Each resource is documented in [integrations/terraform/docs/resources](../integrations/terraform/docs/resources), and each module by `ansible-doc wemanageit.wemanageit.<module>`.

**Groups and roles are read only.** WeManageIt changes who may do what only in a browser session with a recent sign-in, never with an API key, so that a leaked pipeline key cannot give itself more. Look their IDs up by name and use them, for example in `wemanageit_section_policy`.

## Secrets

- **Terraform and OpenTofu:** secrets are **write-only arguments**, named `…_wo`. They are sent to Core and are in neither the plan nor the state. This needs Terraform or OpenTofu 1.11 or later. As a tool cannot see that such a value changed, raise the `…_wo_version` beside it to send it again:

  ```hcl
  resource "wemanageit_alerter" "ops" {
    name                   = "Operations"
    kind                   = "slack"
    destination_wo         = jsonencode({ url = var.slack_url })
    destination_wo_version = 2 # raised when the address changed
  }
  ```

- The exception is the `key` of `wemanageit_agent_key`, which you need to install the agent. It is in the state as a sensitive value: encrypt the state, and keep `days` short and `max_uses` low.
- **Ansible:** options that hold secrets are never logged. Secrets are sent for a new object and together with any other change; `update_secrets: always` sends them on every run, which then always reports a change. Keep them in Ansible Vault. The `agent_key` module returns the new key once, as `key`: set `no_log: true` on that task.

## Terraform and OpenTofu

```hcl
provider "wemanageit" {
  url = "https://wmi.example.com" # or WMI_URL; the key comes from WMI_API_KEY
}

resource "wemanageit_monitor" "shop" {
  name  = "Shop"
  type  = "http"
  spec  = jsonencode({ url = "https://shop.example.com" })
}

resource "wemanageit_status_page" "public" {
  slug      = "status"
  title     = "Example Status"
  published = true
  groups    = jsonencode([{ name = "Shop", monitors = [{ monitorId = wemanageit_monitor.shop.id }] }])
}
```

- Settings with a structure of their own, such as a monitor's `spec`, are JSON: write them with `jsonencode()`. Settings Core adds by itself are not shown as changes.
- Every object carries its `version`. If someone changed it in the meantime, the change is refused (409) instead of overwritten: plan again.
- **Import** what exists with `terraform import wemanageit_monitor.shop <id>`. The first plan afterwards can show settings you left out as an update in place; applying it changes nothing you did not write.
- Destroying a tenant or a plugin connection only forgets it here. Destroying a quota or section settings sets them back to the defaults.

## Ansible

```yaml
- hosts: localhost
  gather_facts: false
  tasks:
    - wemanageit.wemanageit.monitor:
        name: Shop
        type: http
        spec: { url: "https://shop.example.com" }
```

Objects are found by name, so a second run changes nothing, and `--check` shows what would change without writing. Several objects with the same name are refused rather than guessed at.

The **inventory plugin** lists the Servers and environments the key may see, grouped by tag and kind:

```yaml
# servers.wemanageit.yml, with WMI_URL and WMI_API_KEY set (a viewer key is enough)
plugin: wemanageit.wemanageit.servers
agents_only: true
```

`ansible-inventory -i servers.wemanageit.yml --graph` then shows groups such as `tag_env_prod` and `wemanageit_docker`. A Server's tag `ssh:web-1.example.com` sets the address Ansible connects to. Names and tags that contain a template are left out, so nothing written in WeManageIt runs on your Ansible host.

## GitLab CI

Each component is one job. It signs in with the job's own OIDC token, traded for a key that lasts minutes, so no key is stored in GitLab:

```yaml
include:
  - component: $CI_SERVER_FQDN/example/wemanageit/policy-check@0.2.0
    inputs: { url: https://wmi.example.com, image: registry.example.com/wemanageit:1.42.0, files: compose.yaml }
  - component: $CI_SERVER_FQDN/example/wemanageit/deploy@0.2.0
    inputs: { url: https://wmi.example.com, image: registry.example.com/wemanageit:1.42.0, stack: shop }
```

There are components to check policies, deploy a stack, run a Flow, Action or Procedure, wait for an execution, show the change on the [Change Calendar](CHANGE-CALENDAR.md) and run a restore test. Set up the sign-in as [CI/CD workload federation](PERMISSIONS.md#cicd-workload-federation) describes, with the least role the job needs. The [components' README](../integrations/gitlab/README.md) lists every input.

Other CI systems can use the same commands: `WMI_API_KEY=$(wmi ci-token)` trades the token in `WMI_ID_TOKEN`; see the [CLI](CLI.md).

## Versions

The provider and the collection share a version and follow semantic versioning: a removed or renamed setting raises the first number once they reach 1.0, and the second before that.

| Provider and collection | Core | What it covers |
|---|---|---|
| 0.1.0 | 1.42.0 and earlier | Environments and stacks |
| 0.2.0 | The first release after 1.42.0, and later | All of the above |
| 0.3.0 | The first release after 1.49.1, and later | `technical_details` on Alerters |

An older provider keeps working with a newer Core, as the API only gains settings within a major version. A newer provider on an older Core fails on what that Core does not know.

The resources, the modules and their documentation are generated from one table, `internal/integrations/resources.json`. A pipeline check compares it with the [OpenAPI contract](openapi.json) and fails when a setting is added, removed or changes type and the table does not follow. After changing the table, raise `Version` in `internal/integrations/integrations.go`, add a row above and run `go run ./cmd/clients`.

## Publishing

They are not in a public registry yet. Install them from the repository as their READMEs describe. Publishing needs the publisher's accounts and signing key:

- **Terraform Registry:** a public GitHub repository named `terraform-provider-wemanageit`, a release tagged `v0.2.0` with the files `go run ./release -version 0.2.0` writes, and `SHA256SUMS` signed with a GPG key (RSA or DSA) that is registered under **Signing Keys**.
- **OpenTofu registry:** the same release, submitted with the registry's **Submit new Provider** and **Submit new Provider Signing Key** issue forms.
- **Ansible Galaxy:** set `repository` in `galaxy.yml` to the address of your source (it names an example), run `ansible-galaxy collection build`, then `ansible-galaxy collection publish`, by an owner of the namespace.
- **GitLab CI/CD Catalog:** a project whose root is `integrations/gitlab`, marked as a **CI/CD Catalog project**, with a release for a semantic version tag.
