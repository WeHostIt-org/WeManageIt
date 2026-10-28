# Connection resources and secrets

> **Status:** Built (v1.19.0, the Automation stack !137 merged through !190). User docs: [Connection resources](../../AUTOMATION-RESOURCES.md).

Checklist: WMI-0912–0914, WMI-0919–0926. Reference: Windmill [resources and resource types](https://www.windmill.dev/docs/core_concepts/resources_and_types), [variables and secrets](https://www.windmill.dev/docs/core_concepts/variables_and_secrets) and [workspace secret encryption](https://www.windmill.dev/docs/core_concepts/workspace_secret_encryption), read 2026-10-20.

## What exists

- **Shared configuration** (`stack_values`): installation-wide variables and secrets, sealed with Core's master key, administrator-only. Actions bind environment variables, SQL connections and SSH hosts to it by name.
- **Workspaces** with roles, folders, item permissions, catalog, search and trash.
- Masking of bound values in Compose and container deployment output (`sharedvalues.Redactor`), but not in Action, Flow or app runs.

## What this adds

A **resource** is a named, typed connection in an automation workspace: a JSON object such as `{host, port, user, password, dbname, sslmode}` that scripts, flows and apps use without copying credentials. A **resource type** describes the object with JSON Schema.

| Concept | Scope | Stored as |
|---|---|---|
| Resource type | Built in (read-only), or custom per workspace | JSON Schema (draft 2020-12 subset), with `x-wmi-secret: true` on secret fields |
| Resource | Workspace item (`resource` kind): folders, permissions, tags, search, trash | Plain fields in JSON; secret fields sealed one by one with the workspace key |
| Reference | Inside a resource value | `$var:NAME` (Shared configuration, limited for members to the workspace's allowed shared values), `$res:name` (another resource), `$secret:backend/key` (external backend) |

Resources join the workspace catalog as their own kind. Workspace roles apply: viewers see that a resource exists and its non-secret fields; operators and developers *use* it in runs (level 2, run); developers and workspace admins edit it (level 3). Secret fields are never returned to the browser; the editor shows **Stored** and leaves them blank to keep.

### Using resources

- **Typed inputs.** An input with `format: "resource-<type>"` (for example `resource-postgresql`) gets a resource picker. Runs receive the resolved object; arguments store only `$res:path`, so job snapshots and run history hold references.
- **Client helpers.** `wmi.getResource(path)` and `wmi.getVariable(name)` in Deno, and `GET /api/automation/resources/value?path=…` with `WMI_TOKEN` from any runtime (a `wmi_resources.py` helper is written beside Python scripts). Resolution runs as the run's user with their workspace access, rechecked on each call.
- **Flows and apps.** Flow step inputs accept `$res:` strings and expressions over them; app backends are Actions and resolve the same way. App tables may name a resource instead of a shared secret.

### Masking

Every value a run resolves (a resource's secret fields, a secret variable, an external secret, a Shared configuration binding) is registered against the job. The job's output is masked when it is snapshotted, live and at the end, for local and remote executions. Values of four characters or more are masked as `[REDACTED]`, matching the existing deployment masking. Encoded or transformed values cannot be recognized; the documentation says so.

### Workspace encryption keys

Each workspace gets a 256-bit data key, sealed with Core's master key (envelope encryption). Resource secret fields and custom type data are sealed with it. Workspace admins rotate it from **Workspace settings → Encryption**: a new key is generated, every sealed value in the workspace is re-encrypted in one transaction under an advisory lock (held on a dedicated connection, `platform.LockConn`), and the old key is discarded. Rotation is audited and reports how many values it re-encrypted. Administrators may also import a key (64 hexadecimal characters) to match another installation.

### External secret backends

Administrators configure backends under **Shared configuration → Secret backends**; resources reference them with `$secret:<backend>/<key>`.

| Backend | Configuration | Authentication |
|---|---|---|
| HashiCorp Vault (KV v2) | Address, namespace, mount | Token or AppRole (role ID, secret ID) |
| Azure Key Vault | Vault URL, tenant ID | Client ID with client secret (Entra ID client credentials) |
| AWS Secrets Manager | Region, optional endpoint | Access key and secret key, signed with Signature Version 4 |

Backend credentials are sealed. Each backend lists the workspaces whose resources may refer to it. Reads fail closed: when a backend is unreachable the run fails with the backend's name, never with an empty value. **Test read** reads a named key without returning its value. Values are fetched for each run that uses them and never persisted.

### Cloud database identity

Database resource types gain an **authentication** choice:

- **AWS IAM** (PostgreSQL and MySQL on RDS or Aurora): the password is an RDS authentication token, a Signature Version 4 presigned `connect` request valid for 15 minutes, generated from the resource's region and an AWS credentials resource for each connection.
- **Entra ID** (Azure Database for PostgreSQL and Azure SQL / SQL Server): the password is an access token from Entra ID client credentials (scope `https://ossrdbms-aad.database.windows.net/.default` for PostgreSQL, `https://database.windows.net/.default` for SQL Server), fetched for each connection.

The SQL runtime and app tables use these when they open a connection from a resource.

## Interface

**Data & connections** in the Automation sidebar gains **Resources** and **Resource types**:

- **Resources**: a dense table (name, type with icon, folder, used by, modified). Selecting one opens an inspector with the fields as a form generated from the type's schema, secret fields shown as **Stored**, references shown as chips, and **Test connection** where the type supports it (PostgreSQL, MySQL, SQL Server, S3, HTTP).
- **Resource types**: built-in types and custom ones, with a JSON Schema editor (Monaco) beside a live preview of the generated form.
- **Workspace settings → Encryption**: key fingerprint, created date, last rotation and **Rotate key**.
- **Shared configuration → Secret backends**: one row per backend with its state and **Test connection**.

## Out of scope here

- OAuth resource types with token refresh (no checklist item).
- Per-user resources (`u/<user>/…` paths in Windmill); WeManageIt uses folders and item permissions instead.
- Storing new secrets *into* an external backend; backends are read-only sources.
