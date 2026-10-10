# Actions

**Actions** are TypeScript automation scripts that Core runs with [Deno](https://deno.com). Each script gets a WeManageIt API client that is already authenticated for the run, plus helpers for running commands and waiting on executions. Source product names identify requirements; this is not Komodo API compatibility.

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

## Workspaces and co-editing

Actions belong to an [automation workspace](WORKSPACES.md): **Actions** lists the selected workspace's Actions and creates new ones in it. Names are unique per workspace. Deleting an Action moves it to the workspace's trash, where an administrator can restore it.

When other administrators open the same saved Action, you edit it together. Changes and cursors appear live, the editor lists who else is editing, and each save is announced so everyone's next save builds on it. Unsaved changes last while someone has the Action open. See [WORKSPACES.md](WORKSPACES.md#co-editing-actions).

## Credentials

No API keys are embedded in scripts. For each run, Core creates a random `wmia_` bearer token and stores only its SHA-256 digest, bound to that run's job. The token is accepted only while the job is running without a cancellation request, before its deadline, and while the user who started it is still an active administrator. It is deleted when the run ends, whether it succeeded, failed, timed out or was cancelled.

Requests made with the token act as that user: their role checks and audit records apply. Like API keys, run tokens cannot reach account-security, user or authentication-provider routes. The generated runtime reads the token into module scope and removes it from the process environment, so it is not printed or passed to commands started with `wmi.run`. Treat Action output as sensitive anyway: scripts can print anything they fetch.

## Running and cancelling

**Save and run** asks for per-run arguments (JSON, merged over the defaults) and queues an `action.run` execution. Runs:

- go through Jobs & Executions with the configured concurrency and timeout, and survive the browser closing;
- snapshot the script and arguments when accepted, so later edits never change an accepted run;
- allow one active run per Action at a time (a second request returns 409);
- stream standard output and error, including output from `wmi.run` commands, into the bounded, encrypted execution log;
- fail when the script throws or exits non-zero, and when a command fails, unless `check: false` is passed to `wmi.run`.

Cancel from the run log, **Executions** or `POST /api/jobs/{id}/cancel`. Cancellation, timeouts and Core shutdown kill Deno's whole process group, including any commands it started, and revoke the run's credentials. As with other executions, side effects already applied are not undone. A run interrupted by a Core restart is reported as failed and never replayed.

## Sandbox and security

Actions are administrator-only, and so are their run tokens. Deno runs with:

- `--allow-net`: outbound network, including the WeManageIt API;
- `--allow-run`: commands are permitted;
- `--allow-env` limited to the three variables the runtime reads;
- read and write access only to the run's temporary directory, which is deleted afterwards;
- no FFI, system-information or prompt permissions.

Commands run on **Core**: inside the Core container in the default Docker installation, where the Docker socket is mounted, or on the Core host for a native install. Running commands therefore has the same reach as Core itself. Only give administrator access to people trusted with that. Scripts are encrypted at rest with the master key because they may contain secrets.

## Installation

The Docker image installs Deno 2 from Alpine's community repository and sets `DENO_BIN=/usr/bin/deno`. For a native Core, install Deno 2 and either put it on `PATH` or set `DENO_BIN`. Actions call back to Core at its listening address. When Core listens on `0.0.0.0` this becomes `127.0.0.1`; set `ACTIONS_API_URL` if Core must be reached at another address. The Actions page shows a notice when Deno is unavailable. Actions can still be written then, but not run.

## API

See the [OpenAPI contract](openapi.json): `GET/POST /api/actions`, `GET/PUT/DELETE /api/actions/{id}` (versioned), `POST /api/actions/{id}/run` (202 job), `GET /api/actions/{id}/runs` and `GET /api/actions/runtime` (editor declarations and Deno version).

## Not included

Running Actions from Procedures, schedules (WMI-0171) or Git webhooks (WMI-0145), and on agent-managed servers rather than Core, remain separate work.

## Verification

- `internal/modules/api` tests check that the generated client covers every bearer-callable route with unique method names, and runs `deno check` on the declarations with a sample Action.
- `internal/server` `TestActionsRunWithDeno` runs real Deno through the full server: authenticated API calls, argument merging, command output capture, account-security routes blocked, credentials hidden and revoked, failure handling, one run per Action, cancellation, version conflicts, listing never-run Actions and audit records.
- `web/tests/actions.mjs` (`npm run test:actions`, which needs Deno for the server) covers Monaco hover docs, autocomplete and type errors, saving, a real run with arguments and output, run history, cancellation, viewer restrictions and mobile layout.

Live acceptance (`ACT-LIVE`) still requires the Docker image with Alpine's Deno package, Actions under a TLS reverse proxy with `ACTIONS_API_URL`, and long-running scripts across Core restarts.
