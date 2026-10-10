# Actions

**Actions** are automation scripts. By default they are TypeScript that Core runs with [Deno](https://deno.com), with a WeManageIt API client that is already authenticated for the run and helpers for running commands and waiting on executions. Actions can also be written in other languages, which run in short-lived containers on a Docker server, or as SQL that Core runs against a database. See [Runtimes](#runtimes). Source product names identify requirements; this is not Komodo API compatibility.

## Writing Actions

Open **Actions** (administrators only) and choose **New Action**. The browser editor is Monaco with the TypeScript language service:

- `wmi.` autocompletes every API operation that a bearer credential may call, with parameter and response types.
- Hovering an operation shows its documentation, method, path and required role. These come from the same catalog as the [OpenAPI contract](openapi.json), so new endpoints appear automatically.
- Type errors, such as unknown operations or missing path parameters, are underlined before saving.

Scripts run as ES modules, so top-level `await` works. Two globals are provided:

| Global | Purpose |
|---|---|
| `wmi` | Authenticated client: one typed method per API operation (for example `wmi.listEnvironments()`, `wmi.queueComposeAction(id, "deploy")`, `wmi.cancelExecution(id)`), plus `wmi.request(method, path, body?)` for any route, `wmi.run(command, args?, options?)` and `wmi.waitForJob(id, { timeoutSeconds? })`. |
| `args` | Read-only arguments: the Action's saved default arguments (a JSON object) merged with values supplied when it is run. |

Failed API calls throw an error with `status`, `method`, `path` and `body`. Deno APIs (`fetch`, `Deno.*`), `npm:` and `jsr:` imports are available. Remote modules are cached under `DATA_DIR/deno`.

```ts
const stacks = await wmi.listSavedComposeStacks();
for (const stack of stacks.filter((s) => s.name.startsWith(String(args.prefix ?? "")))) {
  const job = await wmi.queueComposeAction(stack.id, "deploy", { version: stack.version });
  const done = await wmi.waitForJob(job.id);
  console.log(stack.name, done.state);
}
const df = await wmi.run("df", ["-h", "/"], { quiet: true });
console.log(df.stdout);
```

`wmi.waitForJob` needs a second execution worker. With concurrency set to 1, a queued job cannot start while the Action that waits for it holds the only worker.

## Inputs and main functions

A script can declare a `main` function. WeManageIt reads its parameters as you type, lists them under the **Inputs** tab, and calls `main` with the run's inputs. Whatever `main` returns becomes the run's [result](#results).

```ts
export async function main(host: string, port = 22, mode: "fast" | "safe" = "safe", tags: string[] = []) {
  return { host, port, mode, tags };
}
```

| Runtime | Parameters read from | Called as |
|---|---|---|
| TypeScript (Deno, Bun, Node.js) | `export function main(...)`: types, defaults, optional `?`, string-literal unions as choices, `Date` as a date-time | `main(...inputs)` |
| Python and browser automation | `def main(...)`: `str`, `int`, `float`, `bool`, `list[...]`, `dict`, `Literal[...]`, `X \| None` as optional | `main(**inputs)` |
| PHP | `function main(...)` with type hints and defaults | `main(...inputs)` |
| Ruby | `def main(...)`: defaults; keyword arguments are skipped | `main(*inputs)` |
| Bash | `name="$1"` and `name="${2:-default}"` lines | positional arguments |
| PowerShell | the script's `param(...)` block; `[Parameter(Mandatory)]` makes an input required | named parameters |
| Nushell | `def main [...]` | positional arguments |
| SQL | `-- $1 name (type) = default` comments | bound parameters |

Go, Rust, C#, Java, R, DuckDB, Ansible and container-image Actions have no `main` to read. Their inputs are added by hand on the **Inputs** tab and arrive as `WMI_ARGS` and `/work/args.json`, as before. A script without a `main` (top-level code) still runs as a whole and reads `args`.

Under **Inputs**, each field can be customised. Customisations survive later edits to the signature: a parameter keeps its settings while it exists, new parameters appear, and removed ones disappear.

- **Type**, **Label**, **Description** and **Default**.
- **Required**: parameters without a default start out required.
- **Shown as**: text, multi-line text, password, code, date, date-time, time, email or URL.
- **Choices**: a fixed list of values.
- **Picker**: chooses a Shared configuration secret or a WeManageIt resource (environment, stack, repository, checkout, build, Procedure, Action, schedule or registry). Resource pickers pass the resource's ID.
- Nested objects and lists.
- **JSON Schema**: edits the underlying schema directly (`x-wmi-order`, `x-wmi-resource` and `x-wmi-main` are the extensions).

A form preview shows the generated form as you edit.

**Secret inputs.** For a secret picker, the form stores only the secret's name. The run receives the secret's decrypted value, which is resolved when the run starts and never saved with the run's arguments.

**Validation.** Running checks the inputs against the schema: required fields, types, whole numbers, bounds, lengths, patterns, choices, and nested objects and lists. Defaults are filled in first. Arguments the schema doesn't declare are passed through. Invalid inputs are rejected with 400 before a run is queued.

## Drafts, tests and deploys

Editing a saved Action changes its **draft**. Runs, schedules and Procedure steps keep using the **deployed version** until you deploy.

- **One shared draft per Action.** Everyone editing the Action works on the same draft. The status line shows the deployed version, who saved the draft and when, and whether you have unsaved changes. **Save draft** stores it, and **Discard draft** returns to the deployed version.
- **Test** runs the current editor contents through the generated form without deploying. Test runs are labelled "draft test" in the run list.
- **Compare** shows a side-by-side diff of the draft against the deployed version, or against any earlier version.
- **Deploy** asks for an optional message and creates version N+1. The version history lists each version with its message, who deployed it and when.
- **Stale drafts.** If someone deployed after your draft started, deploying returns 409 ("started from version N") instead of overwriting their work.
- **Run deployed** runs the deployed version with its form, or with JSON under the form's **JSON** toggle.

Saving through `PUT /api/actions/{id}` still deploys directly and records a version, so existing API clients keep working.

## Results

Runs show their result next to their log under **View result**. Results are stored with the run, up to 1 MiB of JSON.

- **Deno, Bun, Node.js, Python, PHP, Ruby and PowerShell:** the value `main` returns.
- **Other languages:** whatever the script writes as JSON to the file named by `WMI_RESULT` (`/work/result.json` in containers).
- **SQL:** the last statement's rows.

Plain values are shown as JSON. An array of objects is shown as a table. These shapes have their own display:

| Result | Shown as |
|---|---|
| `{"table-row": [[columns], [row], ...]}` | A table from rows |
| `{"table-col": {"column": [values], ...}}` | A table from columns |
| `{"html": "..."}` | HTML in a sandboxed frame with no scripts, forms or network access |
| `{"markdown": "..."}` | Markdown (rendered without raw HTML) |
| `{"png" \| "jpeg" \| "gif" \| "webp": "<base64>"}`, `{"svg": "<svg ..."}` | An image |
| `{"file": {"content": "<base64>", "filename": "report.csv"}}` | A download |
| `{"error": {"message": "..."}}` | An error |
| `{"render_all": [...]}` | Several of the above, in order |

## Calling Actions

- **From Procedures:** the **Run an Action** step runs the deployed version, with **Action inputs** given as JSON and checked against the schema when the Procedure runs. See [PROCEDURES.md](PROCEDURES.md).
- **From app backends and other API clients:** `POST /api/actions/{id}/call` runs the deployed version and waits for it, up to `timeoutSeconds` (default 60, at most 300). It returns 200 with `state`, `result` and `output`, or 202 with the `jobId` when the run is still going. Pass `version` to get 409 instead of running a newer version than the one you expect.

## Workspaces and co-editing

Actions belong to an [automation workspace](WORKSPACES.md): **Actions** lists the selected workspace's Actions and creates new ones in it. Names are unique per workspace. Deleting an Action moves it to the workspace's trash, where an administrator can restore it.

When other administrators open the same saved Action, you edit it together. Changes and cursors appear live, the editor lists who else is editing, and each save is announced so everyone's next save builds on it. Unsaved changes last while someone has the Action open. See [WORKSPACES.md](WORKSPACES.md#co-editing-actions).

## Credentials

No API keys are embedded in scripts. For each run, Core creates a random `wmia_` bearer token and stores only its SHA-256 digest, bound to that run's job. The token is accepted only while the job is running without a cancellation request, before its deadline, and while the user who started it is still an active administrator. It is deleted when the run ends, whether it succeeded, failed, timed out or was cancelled.

Requests made with the token act as that user: their role checks and audit records apply. Like API keys, run tokens cannot reach account-security, user or authentication-provider routes. The generated runtime reads the token into module scope and removes it from the process environment, so it is not printed or passed to commands started with `wmi.run`. Treat Action output as sensitive anyway: scripts can print anything they fetch.

## Running and cancelling

**Run deployed** (or **Save and run** for a new Action) asks for the run's inputs through the generated form, or as JSON merged over the defaults, and queues an `action.run` execution. Runs:

- go through Jobs & Executions with the configured concurrency and timeout, and survive the browser closing;
- snapshot the script and arguments when accepted, so later edits never change an accepted run;
- allow one active run per Action at a time (a second request returns 409);
- stream standard output and error, including output from `wmi.run` commands, into the bounded, encrypted execution log;
- fail when the script throws or exits non-zero, and when a command fails, unless `check: false` is passed to `wmi.run`.

Cancel from the run log, **Executions** or `POST /api/jobs/{id}/cancel`. Cancellation, timeouts and Core shutdown kill Deno's whole process group, including any commands it started, and revoke the run's credentials. As with other executions, side effects already applied are not undone. A run interrupted by a Core restart is reported as failed and never replayed.

## Runtimes

Choose the runtime above the editor. Changing it swaps in the new runtime's starter script, unless you have edited the script.

| Runtime | Where it runs | Default image |
|---|---|---|
| TypeScript (Deno) | On Core | — |
| SQL | On Core | — |
| TypeScript (Bun) | Container | `oven/bun:1-alpine` |
| TypeScript (Node.js) | Container | `node:24-alpine` |
| Python | Container | `python:3.13-slim` |
| Go | Container | `golang:1.26-alpine` |
| Rust | Container | `rust:1-slim` |
| PHP | Container | `php:8.4-cli-alpine` |
| C# (.NET file-based program) | Container | `mcr.microsoft.com/dotnet/sdk:10.0` |
| Java (single-file source) | Container | `eclipse-temurin:25-jdk` |
| Ruby | Container | `ruby:3.4-alpine` |
| R | Container | `rocker/r-ver:4` |
| Bash | Container | `bash:5` |
| PowerShell | Container | `mcr.microsoft.com/powershell:7.5-ubuntu-noble` |
| Nushell | Container | `ghcr.io/nushell/nushell:0.116.1-alpine` |
| DuckDB SQL | Container | `duckdb/duckdb:1.5.6` |
| Ansible playbook | Container | `alpine/ansible:2.21.0` |
| Browser automation (Chromium with Python Playwright) | Container | `mcr.microsoft.com/playwright/python:v1.63.0-noble` |
| Container image | Container | The image you choose |

### Container runtimes

Each run starts a container on the **Server** you choose: any Docker environment, through a local socket, TLS or an agent. Each run:

1. Pulls the image if the server doesn't have it, with the matching registry's credentials.
2. Copies the script and its arguments into `/work`.
3. Starts the container, streams its standard output and error into the run log, and records the exit status.
4. Removes the container whether the run succeeded, failed or was cancelled.

Cancelling a run stops and removes its container.

- **Image:** overrides the runtime's default image, such as a different Python version or an image with your libraries installed.
- **Container image:** runs any image. The script is `/work/script`. **Command** runs with `sh -c`; leave it empty to keep the image's own command.
- **Ansible:** the script is the playbook and the arguments are extra variables (`-e @/work/args.json`). **Inventory** is an INI inventory; without one the playbook runs against the container itself.
- **Browser automation:** Chromium with Python Playwright. The template opens a page and prints its title.
- **Environment from shared configuration:** binds environment variables to Shared configuration values. Secrets are decrypted only for the run.
- **Variables for every run:** `WMI_API_URL`, `WMI_TOKEN` (a bearer token valid only while the run lasts, revoked afterwards), `WMI_ARGS` (the arguments as JSON, also in `/work/args.json`) and `WMI_RESULT` (where to write a JSON result). Scripts call the API over HTTP; the generated `wmi.` client is Deno-only. The API address is the public URL from the authentication settings, or Core's own address (`ACTIONS_API_URL`) when none is set, so containers on other servers need a public URL they can reach.
- **Dependencies:** only what the image includes (standard libraries, and Playwright in the browser image). Installing packages per Action is separate work. Use **Image** for an image with your dependencies.

### SQL

SQL Actions run on Core. **Connection secret** names a Shared configuration value that holds the connection:

| Database | Connection | Statements per run |
|---|---|---|
| PostgreSQL | A connection URL | Several |
| MySQL | A DSN; add `multiStatements=true` for several statements | One, or several with `multiStatements` |
| Microsoft SQL Server | `sqlserver://user:password@host:1433?database=db` | A batch |
| Oracle | `oracle://user:password@host:1521/service` | One |
| BigQuery | A service account key (JSON) with `project_id`, optionally `location` | A script |
| Snowflake | JSON with `account`, `user`, `privateKey` (unencrypted PKCS#8 PEM for key-pair authentication), optionally `warehouse`, `database`, `schema`, `role` | One |

Results print as tables in the log, up to 1000 rows each, and statements without rows report the rows affected. The last statement with rows becomes the run's result table. Inputs declared with `-- $1 name (type)` comments are bound in order. Otherwise `{"params": [...]}` in the arguments binds positional parameters to a single statement (`$1` in PostgreSQL, `?` in MySQL and BigQuery, `@p1` in SQL Server, `:1` in Oracle, `?` in Snowflake).

DuckDB is a container runtime instead: its SQL runs in an in-memory DuckDB that can read files and URLs directly.

## Sandbox and security

Actions are administrator-only, and so are their run tokens. Deno runs with:

- `--allow-net`: outbound network, including the WeManageIt API;
- `--allow-run`: commands are permitted;
- `--allow-env` limited to the variables the runtime reads (`WMI_API_URL`, `WMI_TOKEN`, `WMI_ARGS`, `WMI_ORDER`, `WMI_MAIN` and `WMI_RESULT`);
- read and write access only to the run's temporary directory, which is deleted afterwards;
- no FFI, system-information or prompt permissions.

Commands run on **Core**: inside the Core container in the default Docker installation, where the Docker socket is mounted, or on the Core host for a native install. Running commands therefore has the same reach as Core itself. Only give administrator access to people trusted with that. Scripts are encrypted at rest with the master key because they may contain secrets.

Container runtimes run as the image's user (usually root) with the default bridge network and no resource limits. They don't mount the Docker socket or host paths, and they reach only what their network allows. SQL runs on Core with the connection's own database permissions; use a database account limited to what the Action needs.

## Installation

The Docker image installs Deno 2 from Alpine's community repository and sets `DENO_BIN=/usr/bin/deno`. For a native Core, install Deno 2 and either put it on `PATH` or set `DENO_BIN`. Actions call back to Core at its listening address. When Core listens on `0.0.0.0` this becomes `127.0.0.1`; set `ACTIONS_API_URL` if Core must be reached at another address. The Actions page shows a notice when Deno is unavailable. Actions can still be written then, but not run.

## API

See the [OpenAPI contract](openapi.json): `GET/POST /api/actions`, `GET/PUT/DELETE /api/actions/{id}` (versioned), `POST /api/actions/{id}/run` (202 job), `GET /api/actions/{id}/runs`, `GET /api/actions/{id}/runs/{job}/result` and `GET /api/actions/runtime` (editor declarations, the Deno version, the runtimes and the SQL databases). Actions take `runtime`, `settings` (`environmentId`, `image`, `command`, `env`, `inventory`, `connection`, `dialect`) and `schema` (the inputs).

Authoring:

- `POST /api/actions/infer`: reads a script's parameters and merges them into a schema.
- `PUT/DELETE /api/actions/{id}/draft`: saves or discards the shared draft.
- `POST /api/actions/{id}/test`: runs the draft.
- `POST /api/actions/{id}/deploy`: takes `version` and `message`.
- `GET /api/actions/{id}/versions` and `GET /api/actions/{id}/versions/{version}`.
- `POST /api/actions/{id}/call`: runs the deployed version and waits for its result.

## Not included

- Running Actions from schedules (WMI-0171) or Git webhooks (WMI-0145).
- Installing dependencies per Action.
- Apps that call Actions from a UI. App backends can use the call endpoint.
- Reading the inputs of Go, Rust, C#, Java and R programs. Their inputs are defined by hand.

## Verification

- `internal/modules/api` tests check that the generated client covers every bearer-callable route with unique method names, and runs `deno check` on the declarations with a sample Action.
- `internal/server` `TestActionsRunWithDeno` runs real Deno through the full server: authenticated API calls, argument merging, command output capture, account-security routes blocked, credentials hidden and revoked, failure handling, one run per Action, cancellation, version conflicts, listing never-run Actions and audit records.
- `internal/server` `TestActionRuntimes` runs container runtimes on a TLS Docker engine fixture. It covers:
  - image pulls
  - entrypoints and commands
  - `/work` files, arguments and the Ansible inventory
  - shared-secret variables
  - an API call with the run's token, and the token's revocation afterwards
  - exit status, cancellation, and the container's removal in every case
  - SQL on real PostgreSQL: several statements, parameters and errors
  - BigQuery and Snowflake through local fakes of their APIs that check the service-account and key-pair sign-in
  - MySQL, SQL Server and Oracle against real servers when `WMI_TEST_MYSQL_DSN`, `WMI_TEST_MSSQL_DSN` and `WMI_TEST_ORACLE_DSN` are set
- `internal/modules/actions` tests cover:
  - reading parameters in every supported language
  - schema validation and merging customisations
  - each language's entry point
  - running the TypeScript, Python, PHP, Ruby, PowerShell and Bash wrappers on real interpreters when `WMI_TEST_NODE`, `WMI_TEST_PYTHON`, `WMI_TEST_PHP`, `WMI_TEST_RUBY`, `WMI_TEST_PWSH` and `WMI_TEST_BASH` are set
- `internal/server` `TestActionAuthoring` runs real Deno and PostgreSQL. It covers:
  - inference and customisation
  - input validation
  - a secret input's value
  - stored results
  - drafts and draft tests
  - deploys and version history
  - stale drafts
  - the call endpoint
  - the Procedure Action step
  - SQL with inputs declared in comments
- `web/tests/action-authoring.mjs` (`npm run test:action-authoring`) covers:
  - inputs read from `main` and customised, with the form preview
  - draft status and a test run through the generated form
  - result tables
  - comparison
  - deploying with a message, and version history
  - running the deployed version with the form and JSON views
  - sandboxed HTML results
  - the phone layout
- `web/tests/action-runtimes.mjs` covers choosing runtimes, their fields and templates, saving container settings, and a real SQL run against PostgreSQL.
- `web/tests/actions.mjs` (`npm run test:actions`, which needs Deno for the server) covers Monaco hover docs, autocomplete and type errors, saving, a real run with arguments and output, run history, cancellation, viewer restrictions and mobile layout.

Running every runtime's default image on real Docker engines and agents, and SQL against real MySQL, SQL Server, Oracle, BigQuery and Snowflake, is tracked as `RT-LIVE`. Live acceptance (`ACT-LIVE`) still requires the Docker image with Alpine's Deno package, Actions under a TLS reverse proxy with `ACTIONS_API_URL`, and long-running scripts across Core restarts.
