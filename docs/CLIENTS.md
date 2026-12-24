# Client libraries and integrations

WeManageIt can be driven from code, infrastructure-as-code tools and configuration management, all through the [API](API.md) with API keys:

| What | Where | For |
|---|---|---|
| TypeScript client `@wemanageit/client` | [clients/typescript](../clients/typescript) | Node.js 18+, Deno, Bun and browsers |
| Rust crate `wemanageit` | [clients/rust](../clients/rust) | Async Rust (reqwest and Tokio) |
| Python package `wemanageit` | [clients/python](../clients/python) | Python 3.8+, standard library only |
| VS Code extension | [clients/vscode](../clients/vscode) | Editing, checking, deploying and running workspace definitions |
| MCP server | [`/api/mcp`](MCP.md) | AI tools (Claude, editors, agents) running and developing items |
| Terraform provider | [integrations/terraform](../integrations/terraform) | WeManageIt's own objects as Terraform and OpenTofu resources ([Manage WeManageIt from Code](MANAGE-FROM-CODE.md)) |
| Ansible collection `wemanageit.wemanageit` | [integrations/ansible](../integrations/ansible/ansible_collections/wemanageit/wemanageit) | Modules for the same objects, an inventory of your Servers, and a role that installs and enrolls the server agent |
| GitLab CI components | [integrations/gitlab](../integrations/gitlab) | Policy checks, deploys, runs, restore tests and Change Calendar entries from a pipeline |
| `wmi import` | [CLI](CLI.md#migrating-from-komodo-or-portainer) | Converting Komodo and Portainer configuration into Resource Sync TOML |

Other tools already available:

- the [`wmi` CLI](CLI.md);
- the [Actions](ACTIONS.md) client in scripts;
- the [OpenAPI contract](openapi.json), for generating clients in any other language.

## How the clients stay current

The clients are generated from the same catalog as the OpenAPI document:

- **Generated files:** `go run ./cmd/clients` writes `clients/typescript/src/generated.ts` (every schema as an exported type, the operation interface and its route table), `clients/rust/src/operations.rs` and `clients/python/wemanageit/_operations.py` (one method per operation), the `wmi` CLI's operation list (`internal/cli/operations.json`), and the VS Code extension's schemas of definition files (`clients/vscode/schemas`).
- **Freshness check:** `TestClientsFresh` and `TestEditorSchemasFresh` fail when any is stale, so a route change can't leave the clients behind.
- **Naming:** operations have the same names everywhere (`listEnvironments`, `queueComposeAction`, `searchWorkspace`…). Rust and Python use snake case.

Each client adds request handling, typed errors (status, message and body), waiting for executions, and a generic request method for anything else.

## Terraform and Ansible

The Terraform provider and the Ansible modules cover agent keys, Flows, alerting, monitors, status pages, tenants, plugin connections, section settings and Shared Configuration ([Manage WeManageIt from Code](MANAGE-FROM-CODE.md)), and:

- directly connected environments (Docker over TLS, local sockets and Kubernetes clusters), with write-only credentials;
- saved Compose stacks, optionally deployed after a change, with the result awaited.

Both find environments and servers by name. Ansible's `call` module, and the clients, reach every other operation.

Servers running the agent enroll themselves. Install them with the Ansible role `wemanageit.wemanageit.agent`:

- it installs the binary (copied or downloaded with a checksum), `agent.env`, the systemd unit and a drop-in carrying the options (Core CA, terminals, host management, checkouts, async check-ins);
- it enrolls the server with an onboarding key kept in Ansible Vault, waits for the identity, then removes the key.

## Migrating from Komodo or Portainer

To move a whole installation in one go, including registries, Git accounts, shared values, containers, networks, volumes, builds, Procedures, Alerters and users, use **Integrations → Import** in the app. See [Import](IMPORT.md). `wmi import` is for GitOps: it covers stacks, deployments and repositories as Resource Sync files.

`wmi import` converts another tool's configuration into [Resource Sync](GITOPS.md) TOML. It reads only the source and writes a file; nothing changes in WeManageIt. Commit the file to Git, create a Resource Sync for it, and review the plan before applying.

```sh
wmi import komodo komodo/*.toml --map server-01=production --out wemanageit.toml
WMI_PORTAINER_TOKEN=ptr_… wmi import portainer --url https://portainer.example.org:9443 --map local=production --out wemanageit.toml
```

**Komodo** (resource TOML, as in Komodo resource syncs and exports):

- **Converted:**
  - stacks with inline file contents or Compose files in Git (as repositories and stacks);
  - deployments of images, with environment, ports, volumes, labels, restart policy, network and command.
- **Reported:**
  - servers to connect, and repos to turn into [checkouts](CHECKOUTS.md) (with their on-clone and on-pull commands);
  - variables to recreate with `wmi vars set` (secret values are never copied), and Git accounts to save;
  - stacks with several files or files on the host, and images built by Komodo;
  - every other resource kind (procedures, actions, builds, alerters…).

**Portainer** (its API, with an access token sent as `X-API-Key`):

- **Converted:**
  - Compose stacks, from their stored file or from Git (as repositories and stacks);
  - stopped stacks, which are saved without deploying.
- **Reported:**
  - environments to connect;
  - stack environment variables (names only; values are never copied);
  - Swarm and Kubernetes stacks.

`--map source=environment` names the WeManageIt environment for a Komodo server or Portainer environment. Unmapped names stay the same. Names WeManageIt does not accept, such as `Web App`, become valid names (`web-app`) and are reported. Everything goes to standard output or `--out`, and the report to standard error.

## Not included

- **Publishing:** the npm package, the crate, the Python package, the VS Code extension, the Terraform Registry entry, Ansible Galaxy and the GitLab components are not published yet. Install from this repository (`pip install ./clients/python`, `npx @vscode/vsce package` in `clients/vscode`).
- **More resource types:** Terraform and Ansible resources for repositories, Procedures, schedules and the other resources; and changing groups and roles, which needs a browser session. The clients and Ansible's `call` module reach them through the API.
- **Applying imports directly:** imports always go through a Resource Sync's reviewed plan.

## Verification

- **TypeScript:** `npm test` (mock server: every operation present, headers, encoding, queries, bodies, waiting and errors). `test/live.mjs` runs against a real workspace.
- **Rust:** `cargo test` (unit, mock-server and documentation tests). `examples/live.rs` runs against a real workspace.
- **Python:** `python -m unittest discover -s tests` (mock server).
- **VS Code:** `npm test` (mock server).
- **Terraform:** `go test` in `integrations/terraform` runs every resource over the plugin protocol, and `TestTerraformProvider` against a real Core. `internal/integrations` fails when a resource and the API contract drift apart. `TestAcceptance` drives the Terraform CLI against a real workspace: apply, no-change plan, update, recreating after outside deletion, import and destroy.
- **Ansible:** `tests/unit/test_resources.py` checks the generated modules and the inventory. `tests/integration/modules.yml` runs the modules against a real workspace (idempotency, check mode, updates, waits and errors). `tests/integration/role.yml` renders the agent role and checks files, modes and a no-change second run. The CI job checks syntax and module documentation.
- **Imports:** `internal/migrate` tests convert Komodo and Portainer fixtures and check that the output passes the Resource Sync parser. `internal/cli` covers `wmi import`.
- **Generated code:** `TestClientsFresh` keeps it current.

Live acceptance (`CLIENT-LIVE`) still requires:

- the packages installed from their registries once published;
- Terraform and Ansible runs against a production-like workspace with real engines;
- imports of real Komodo exports and Portainer instances.
