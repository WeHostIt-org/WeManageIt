# Ansible collection wemanageit.wemanageit

Manage WeManageIt from Ansible, and install its server agent on your hosts. It needs ansible-core 2.13 or later.

```sh
ansible-galaxy collection install /path/to/WeManageIt/integrations/ansible/ansible_collections/wemanageit/wemanageit
# or set ANSIBLE_COLLECTIONS_PATH=/path/to/WeManageIt/integrations/ansible
```

## Modules

Modules connect with `url` and `api_key`, or `WMI_URL` and `WMI_API_KEY`. Add `ca_path`, or `WMI_CA_FILE`, for a private CA.

| Module | Does |
|---|---|
| `wemanageit.wemanageit.environment` | Creates, updates and removes directly connected environments by name. Credentials are sent on creation, or every run with `update_credentials: always`. Supports check mode. |
| `wemanageit.wemanageit.stack` | Saves a Compose definition for an environment or server, by name or ID. Deploys it with `deploy: changed` or `always`, waiting for the result. Supports check mode. |
| `wemanageit.wemanageit.agent_key`, `flow`, `alert_rule`, `alerter`, `monitor`, `status_page`, `tenant`, `tenant_quota`, `plugin_connection`, `section_policy`, `shared_variable` | Creates, changes and removes these objects by name, with check mode. Generated from the same table as the Terraform provider; `ansible-doc` describes each. See [Manage WeManageIt from Code](../../../../../docs/MANAGE-FROM-CODE.md). |
| `wemanageit.wemanageit.call` | Calls any API operation, such as running a Procedure, and can wait for the execution. |

```yaml
- hosts: localhost
  gather_facts: false
  tasks:
    - wemanageit.wemanageit.stack:
        name: web
        environment: edge-01
        definition: "{{ lookup('file', 'web/compose.yaml') }}"
        deploy: changed
    - wemanageit.wemanageit.call:
        method: POST
        path: "/api/procedures/{{ procedure_id }}/run"
        body: { version: 3 }
        wait: true
```

## Inventory: wemanageit.wemanageit.servers

Lists the Servers and environments the API key may see, grouped by tag and kind. Save this as `servers.wemanageit.yml`:

```yaml
plugin: wemanageit.wemanageit.servers
agents_only: true
```

## Role: wemanageit.wemanageit.agent

The role installs the agent binary, its settings, the systemd unit and a drop-in with your options, then enrolls the server with an onboarding key and removes the key. The steps follow [AGENT-SETUP.md](../../../../../docs/AGENT-SETUP.md).

```yaml
- hosts: docker_hosts
  become: true
  roles:
    - role: wemanageit.wemanageit.agent
      vars:
        wemanageit_agent_core: https://manage.example.org
        wemanageit_agent_enrollment_key: "{{ vault_wmi_onboarding_key }}"
        wemanageit_agent_binary_url: https://downloads.example.org/wemanageit-agent-linux-amd64 # from the agent-build CI job
        wemanageit_agent_binary_checksum: "sha256:…"
        wemanageit_agent_checkouts: /var/lib/wemanageit-agent/checkouts
```

Options:

- `wemanageit_agent_terminal`: host shells. This also lifts the unit sandbox.
- `wemanageit_agent_host_root`: host management.
- `wemanageit_agent_checkouts`, with `wemanageit_agent_checkouts_writable_paths`.
- `wemanageit_agent_projects`: a directory for Git deployments with the repository's files.
- `wemanageit_agent_builds`: image builds.
- `wemanageit_agent_plugin_relay`: plugin relays.
- `wemanageit_agent_async` and `wemanageit_agent_checkin`.
- `wemanageit_agent_core_ca`: Core's CA.
- `wemanageit_agent_socket`.

See `roles/agent/defaults/main.yml`.

## Tests

`tests/unit/test_resources.py` checks the generated modules and the inventory against an API in memory, and needs only Python. `tests/integration/modules.yml` runs the modules against a disposable workspace. `tests/integration/role.yml` renders the role into a scratch root (`ROLE_ROOT`, `ROLE_BINARY`) without touching systemd.
