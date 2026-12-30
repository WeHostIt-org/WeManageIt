# Actions

**Actions** are automation scripts. By default they are TypeScript that Core runs with [Deno](https://deno.com), with a WeManageIt API client that is already authenticated for the run and helpers for running commands and waiting on executions. Actions can also be written in other languages, which run in short-lived containers on a Docker server, or as SQL that Core runs against a database. See [Runtimes](#runtimes). Source product names identify requirements; this is not Komodo API compatibility.

## The Scripts workspace

Actions are edited in **Automation → Scripts** (administrators only), a Windmill-style workspace. The page, its links and the API still call them Actions.

- The **script list** on the left: the workspace's scripts grouped by folder, with each script's language and last run, and a filter. **New Script** (+) and **Import From Windmill** sit above it; while there are no scripts, the page offers each once, beside the list. Folders open and close and stay that way in this browser.
- **Editor** in the middle, with tabs: **Code**, **Inputs** (the form built from `main`), **Dependencies**, **Settings** (name, folder, description, where it runs, default arguments and schedules) and **Versions** (compare and history). The status bar shows the runtime, who is editing with you, the cursor position and the editor's problems; select the problems to jump to the first one.
- **Test Inputs** on the right: the generated form for the draft, **Test Draft**, and where and as whom the test runs. Required inputs are checked before anything is saved or run.
- **Results** below: the selected run's log and result side by side, its **Timing** (queue wait, start, finish, duration, worker tag, peak memory) and **History** (runs and workflow runs). A running log follows new output until you scroll up; **Resume Live Output** follows it again. **Cancel** stops an active run, and **Execution Details** opens the full execution.
- The header shows the path, language and state (not saved, unsaved changes, saved draft or deployed), with **Compare**, **Run Deployed**, **Save Draft**, **Test Draft** and **Deploy**. More actions: duplicate, copy in another language, discard the draft, move to the trash.
- **Ctrl+S** (Cmd+S) saves and **Ctrl+Enter** (Cmd+Enter) tests the draft, in the editor or anywhere on the page.
- The list, test inputs and results resize with the handles between them (drag, or focus a handle and use the arrow keys; Shift moves further). The workspace fills the window, so a larger screen gives a larger editor, and each pane keeps its share. Sizes are saved to your account and follow you to other browsers. Below 1100px wide the list opens over the editor from the button beside the tabs; on phones the list, code, test inputs and results are separate views.

**New Script** asks for the name, folder, description and runtime, with the runtime's fields. A saved script keeps its runtime (see [Runtimes](#runtimes)): **Copy in Another Language** (in Settings or the header's more menu) starts a new script with the same inputs and default arguments and leaves the original unchanged; **Duplicate** copies it in the same language. Code is not converted between languages. The runtime choice shows what that runtime supports, and **Compare Languages** shows them all. The dialog opens at once: while the runtimes are still being read it says so, and if they cannot be read it shows why with **Retry**. What you typed stays, and **Create Script** waits for the runtimes.

**AI** beside the tabs changes the script by conversation and proposes the result as a change to accept; see [AI Sessions](AI-SESSIONS.md#the-ai-panel-in-the-editors).

## Importing from Windmill

**Import From Windmill** reads the folder that `wmill sync pull` writes, or single script files, and creates the scripts it finds:

- Each script's code is paired with its `.script.yaml` (or `.script.json`): the summary and description become the description, the language picks the runtime, and the schema becomes the inputs, keeping descriptions, defaults, choices, required inputs and order. Without metadata the language comes from the file name (`.py`, `.ts`, `.deno.ts`, `.pg.sql` and so on).
- Languages map to runtimes: Python, Deno, Bun (and Windmill's native TypeScript), Go, Bash, PowerShell, PHP, Rust, C#, Java, Ruby, Nushell, DuckDB, Ansible, and PostgreSQL, MySQL, BigQuery, Snowflake, SQL Server and Oracle as SQL. GraphQL is not supported.
- Scripts in `f/<folder>/` go into folders of the same name, created when missing. Scripts from a user's space (`u/<user>/`) have no folder. Names come from the last part of the path; a repeated name gets its folder as a prefix.
- Imports of other Windmill scripts (`from f.shared.helpers import x`, `import … from "/f/shared/helpers.ts"`) are rewritten to import them by name, which is how [shared modules](#shared-modules) work here.
- The review lists what needs attention before a script runs here: calls to the Windmill client (`wmill.getVariable`, `getResource` and so on), resource and file inputs, `$var:` and `$res:` defaults, worker tags, and entry points that differ (Go, Rust, C#, Java, Ansible). One Docker server is chosen for container scripts and one connection secret for SQL scripts; change them per script in Settings.
- Flows, apps, resources, variables, schedules and lockfiles are listed as not imported, with what to do instead. Flows import under **Flows** as OpenFlow.

Imported scripts are created as version 1 with the message "Imported from Windmill <path>". Nothing runs until you test or run them.

## Writing Actions

The browser editor is Monaco with the TypeScript language service:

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
| Bash and POSIX Shell | `name="$1"` and `name="${2:-default}"` lines | positional arguments |
| PowerShell | the script's `param(...)` block; `[Parameter(Mandatory)]` makes an input required | named parameters |
| Nushell | `def main [...]` | positional arguments |
| SQL | `-- $1 name (type) = default` comments | bound parameters |

Go, Rust, C#, Java, R, Perl, Lua, DuckDB, Ansible and container-image Actions have no `main` to read. Their inputs are added by hand on the **Inputs** tab and arrive as `WMI_ARGS` and `/work/args.json`, as before. A script without a `main` (top-level code) still runs as a whole and reads `args`.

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

- **One shared draft per Action.** Everyone editing the Action works on the same draft. The header shows the deployed version, who saved the draft and when, and whether you have unsaved changes. **Save Draft** stores it, and **Discard Draft** returns to the deployed version.
- **Test Draft** saves the editor's contents as the draft and runs it with the test inputs, without deploying; the log and result appear below the editor. Test runs are labelled "draft test" in the history.
- **Compare** shows a side-by-side diff of the draft against the deployed version, or against any earlier version.
- **Deploy** asks for an optional message and creates version N+1. The version history lists each version with its message, who deployed it and when.
- **Stale drafts.** If someone deployed after your draft started, deploying returns 409 ("started from version N") instead of overwriting their work.
- **Run Deployed** runs the deployed version with its form, or with JSON under the form's **JSON** toggle.

Saving through `PUT /api/actions/{id}` still deploys directly and records a version, so existing API clients keep working.

## Results

Runs show their result next to their log. Results are stored with the run, up to 1 MiB of JSON.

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

## Durable workflows

An Action becomes a durable workflow when its script imports the workflow helpers: `./workflow.ts` in TypeScript (Deno, Bun and Node.js) or `wmi_workflow` in Python. The Actions page then marks it **durable workflow**, and the editor type-checks the import.

```ts
import { action, flow, sleep, step, task } from "./workflow.ts";

const resize = task("resize", async (url: string) => {
  // Runs as its own execution, with its own logs.
  return { url, ok: true };
});

export async function main(urls: string[]) {
  const started = await step("started", () => new Date().toISOString());
  const results = await Promise.all(urls.map((u) => resize(u)));
  await sleep(3600); // Holds no worker for the hour.
  const report = await action("send report", { results });
  return { started, report, total: await flow("tally", { results }) };
}
```

```python
import asyncio
from wmi_workflow import action, sleep, step, task

@task
async def resize(url):
    return {"url": url, "ok": True}

async def main(urls: list):
    results = await asyncio.gather(*(resize(u) for u in urls))
    await sleep(3600)
    return await action("send report", {"results": results})
```

The helpers:

| Helper | What it does |
| --- | --- |
| `task(name, fn)` (Python: `@task` or `@task(name=...)`) | Makes a function of the script a task. In a workflow, each call runs as its own execution with the arguments given, and its result is recorded. Called outside a workflow, it runs the function directly. |
| `action(name, input)` | Runs the deployed version of another Action of the workspace. Workflow Actions cannot be called this way. |
| `flow(name, input)` | Runs a [Flow](FLOWS.md) of the workspace and returns its result. |
| `sleep(seconds)` | Waits durably, at most 30 days. The workflow suspends and holds no worker until the time passes. |
| `step(name, fn)` | Runs `fn` inside the workflow once and records its result. |
| `approval(name, options)` | Waits, holding no worker, until someone approves, and returns the response. See [Approvals](APPROVALS.md). |
| `approvalUrls(name)` (Python: `approval_urls`) | An approval's links, before the workflow waits for it. |

Calls made together (`Promise.all`, `asyncio.gather`) run in parallel. A task, Action or Flow that fails throws `TaskError` in the workflow, which can catch it; an uncaught error fails the run.

**How it runs.** Each time a workflow resumes, its `main` runs again from the start: a *replay*. Calls that finished earlier return their recorded results at once. The first calls that have not run yet are queued, and the replay ends. Core starts the next replay once they finish or the sleep ends. Replays and tasks are ordinary executions, in the Action's runtime and execution target. Between them, the run is only a database row, so waiting runs survive restarts and hold no workers. Only one replay of an Action runs at a time.

**Determinism.** A replay must make the same calls in the same order as the runs before it. A replay that finds a different call fails the run with "The workflow changed". Put anything that varies between runs (the time, random numbers, reads from other systems) in `step()` or a task.

**Limits:** 1000 calls and 1000 replays per run.

**Runs.** Running, testing or calling a workflow Action starts a workflow run. The Actions page opens the run, and lists past runs under **Workflow Runs**. The run view shows its state, its replays, and a live diagram of its calls in order, with calls made together side by side. Selecting a call shows its state, its result or error, and its execution. **Cancel the Run** cancels its replay and running calls.

The API: `GET /api/actions/{id}/workflow-runs`, `GET /api/workflow-runs/{id}` (the run with every call) and `POST /api/workflow-runs/{id}/cancel`. Starting a run answers with its first replay's job and the run's ID in the `X-WMI-Workflow-Run` header. `POST /api/actions/{id}/call` waits for the whole run and returns `workflowRunId`.

## Calling Actions

- **From Procedures:** the **Run an Action** step runs the deployed version, with **Action inputs** given as JSON and checked against the schema when the Procedure runs. See [PROCEDURES.md](PROCEDURES.md).
- **From Schedules and HTTP routes:** [Schedules](SCHEDULES.md) run the deployed version with their own arguments, and [HTTP routes](HTTP-ROUTES.md) and the webhook endpoint `POST /hooks/actions/{id}` run it from requests.
- **From a Git push:** a [Git webhook](WEBHOOKS.md) runs it for each push to a branch. Inputs named `commit`, `branch` and `repository` get the push's.
- **From app backends and other API clients:** `POST /api/actions/{id}/call` runs the deployed version and waits for it, up to `timeoutSeconds` (default 60, at most 300). It returns 200 with `state`, `result` and `output`, or 202 with the `jobId` when the run is still going. Pass `version` to get 409 instead of running a newer version than the one you expect.

## Dependencies

Actions install the packages their scripts import. The **Dependencies** tab lists them, where each came from and the lock.

| Runtime | Ecosystem | Packages come from |
|---|---|---|
| TypeScript (Deno) | npm | Bare imports (`import ms from "ms"`) become `npm:` packages through an import map; `npm:`, `jsr:` and URL imports are locked as they are |
| TypeScript (Bun, Node.js) | npm | `import`, `require()` and `import()` of packages; Node.js built-ins are skipped |
| Python, browser automation | pip | `import` and `from … import`; the standard library is skipped and common import names map to their packages (`yaml` → PyYAML, `PIL` → Pillow) |
| PHP | Composer | A requirements block only |
| Ruby | Bundler | `require`; the standard library and default gems are skipped |
| Go | Go modules | Imports of module paths (`github.com/google/uuid`); `go mod tidy` finds the modules |
| Rust | Cargo | `use crate::…` and `extern crate`; crates named with `-` need a requirements block |
| C# | NuGet | `#:package Name@Version` directives |
| PowerShell | PowerShell Gallery | `#Requires -Modules` and `Import-Module` |
| R | CRAN | `library()`, `require()` and `pkg::`; versions come from the image's CRAN snapshot |
| Ansible | Galaxy collections | Modules named by collection (`community.general.timezone`) |

Java, Bash, POSIX Shell, Perl, Lua, Nushell, DuckDB, SQL and container-image Actions install nothing; use an image with what they need. The Perl image has Perl's core modules (`JSON::PP`, `HTTP::Tiny`, without TLS); the Lua image has the standard library only, with no JSON module.

A **requirements block** replaces what the imports say. It is a comment block in the script's own comment style:

```python
# requirements:
# requests==2.32.3
# @data-science
import requests
```

Lines are pip requirements for Python and `name@version` elsewhere (`lodash@^4.17.21`, `github.com/google/uuid@v1.6.0`, `faraday@~> 2.12`). `@name` lines include a dependency set.

### Dependency sets

**Automation → Dependencies** keeps a workspace's shared requirement lists, one per ecosystem and name. A **default** set applies to every Action of its ecosystem in the workspace that has no requirements block: its packages are installed, and its versions pin the packages scripts import. Other sets are included from a requirements block with `@name`.

### Locks

Every set of requirements resolves to a **lock**: the installer's own lockfile, with every package, including indirect ones, pinned to an exact version.

| Installer | Lockfiles |
|---|---|
| pip | `requirements.lock` (from `pip install --dry-run --report`) |
| npm, Bun | `package-lock.json`, `bun.lock` |
| Composer | `composer.lock` |
| Bundler | `Gemfile.lock` |
| Go | `go.mod` and `go.sum` |
| Cargo | `Cargo.lock` |
| NuGet | `packages.lock.json` |
| PowerShell, CRAN, Galaxy | `modules.lock`, `packages.lock`, `requirements.lock.yml` |
| Deno | `deno.lock`, checked with `--frozen` |

- **When locks resolve:** deploying (and saving through the API) queues resolving the lock as a "Dependencies" execution. Container runtimes resolve on the Action's server with its image (Composer uses `composer:2`); Deno resolves on Core. A run that finds no lock resolves one first.
- **Reuse:** the same requirements, image and registry always use the same lock, so runs are reproducible until you change them.
- **Updating:** **Update Lock** resolves again to pick up newer versions; every Action with the same requirements then uses the new lock.

### Installing and caching

Container runtimes install the locked packages into a **cache volume** on the server, one per lock and image, and mount it at `/deps`:

- **Read-only mount:** used for pip (`PYTHONPATH`), npm and Bun (`/work/node_modules` links to it), Composer (the PHP wrapper loads `vendor/autoload.php`), Bundler (`BUNDLE_PATH`, `RUBYOPT=-rbundler/setup`), PowerShell (`PSModulePath`), R (`R_LIBS`) and Ansible (`ANSIBLE_COLLECTIONS_PATH`).
- **Writable mount:** used for Go, Cargo and NuGet, which keep build state there. Rust Actions with crates build with `cargo run --offline`; C# directives are pinned to the locked versions.
- **Reuse:** later runs with the same lock reuse the volume. Package downloads are shared in a `wmi-deps-cache` volume.
- **One install per lock:** a server installs a given lock once, even when several runs need it at the same time.
- **Pruning:** volumes unused for the retention period (30 days by default) are removed when the server next installs. **Caches on Servers** lists them and removes one on request.
- **S3 cache:** with an S3 bucket configured, a server uploads a new cache volume as a `.tar.gz`, and other servers copy it instead of installing. Uploads go under `prefix/wmi-deps/<installer>/<key>.tar.gz`; use a bucket lifecycle rule to expire old copies.

Deno keeps its packages in Core's Deno cache (`DATA_DIR/deno`).

### Private registries

**Dependencies → Private Registries** sets one registry per ecosystem for every workspace. It takes:

- **URL:** a pip index, an npm or Composer registry, a RubyGems source, a GOPROXY, a Cargo sparse index, a NuGet v3 feed, a PowerShell repository, a CRAN-like repository or a Galaxy server.
- **Credential:** a Shared configuration secret holding `user:password` or a token.

The credential reaches only the containers that resolve and install packages. Runs never get it, and lockfiles and run files hold no credentials.

| Ecosystem | How the registry is used |
|---|---|
| Python | An extra index, or the only index when it replaces the public one |
| npm | Serves a scope (`@acme`), or replaces the public registry |
| Go | `GOPROXY`, falling back to the public proxy unless it replaces it; **Scope** sets `GOPRIVATE` and `GONOSUMDB` |
| Cargo, RubyGems | Replaces the public registry; point it at a registry that also mirrors the public one |
| Composer, NuGet, PowerShell, CRAN | Added before the public one, or replaces it |

Resolving never runs package scripts. Installing runs npm and Bun install scripts and builds Python source packages, with the registry credential in the environment, so treat a registry's packages as code you run. Composer never runs package scripts.

## Shared modules

A script can import another Action of the same language in its workspace by file name. Runs get that Action's deployed script as a file next to their own, along with the modules it imports, up to 32 modules and 2 MiB.

| Language | Import |
|---|---|
| Python | `from helpers import slugify` or `import helpers` |
| TypeScript | `import { slugify } from "./helpers.ts"` |
| PHP | `require_once __DIR__ . "/helpers.php"` |
| Ruby | `require_relative "helpers"` |
| Bash | `source ./helpers.sh` |
| PowerShell | `. ./helpers.ps1` |
| R | `source("helpers.R")` |

Imports that name no Action are left alone: they may be packages or codebase files. The packages shared modules import are installed too. Runs snapshot the shared modules when they are accepted.

## Codebases

A **codebase** is a `.tar.gz` of files deployed with an Action: a project directory, or a bundle built locally. Runs unpack it next to the script, which imports from it or reads its files. Script and wrapper files of the same name win.

- **Limits:** up to 50 MiB compressed, 200 MiB unpacked and 10,000 files. Only files and directories are allowed, with relative paths.
- **Upload:** **Dependencies → Upload Codebase** in the editor, `wmi actions push --codebase DIR`, or `POST /api/action-codebases`.
- **Storage:** codebases are stored once per content, encrypted, under `DATA_DIR/actions/codebases`. They are versioned with drafts and deploys.
- **Cleanup:** uploads that no Action, draft or version uses are removed after a day.

## Local development

```sh
wmi actions metadata report.py --server web1        # writes report.py.schema.json and report.py.lock
wmi actions push report.py --server web1 --codebase ./lib --message "Add totals"
```

- **metadata:** reads the script's inputs and resolves its dependencies on the server, the same way deploying does. It writes them next to the file.
- **push:** creates or updates the Action named after the file, or `--name`, and deploys it with the schema, the lock and a codebase. A pushed lock is kept when it matches the Action's requirements, so the server does not resolve again.
- **Runtime:** follows the file extension (`.ts` is Deno) or `--runtime`.

## Workspaces and co-editing

Actions belong to an [automation workspace](WORKSPACES.md): **Scripts** lists the selected workspace's Actions and creates new ones in it. Names are unique per workspace. Deleting an Action moves it to the workspace's trash, where an administrator can restore it.

When other administrators open the same saved Action, you edit it together. Changes and cursors appear live, the editor lists who else is editing, and each save is announced so everyone's next save builds on it. Unsaved changes last while someone has the Action open. See [WORKSPACES.md](WORKSPACES.md#co-editing-actions).

## Credentials

No API keys are embedded in scripts. For each run, Core creates a random `wmia_` bearer token and stores only its SHA-256 digest, bound to that run's job. The token is accepted only while the job is running without a cancellation request, before its deadline, and while the user who started it is still an active administrator. It is deleted when the run ends, whether it succeeded, failed, timed out or was cancelled.

Requests made with the token act as that user: their role checks and audit records apply. Like API keys, run tokens cannot reach account-security, user or authentication-provider routes. The generated runtime reads the token into module scope and removes it from the process environment, so it is not printed or passed to commands started with `wmi.run`. Treat Action output as sensitive anyway: scripts can print anything they fetch.

## Running and cancelling

**Run Deployed** asks for the run's inputs through the generated form, or as JSON merged over the defaults, and queues an `action.run` execution. Runs:

- go through Jobs & Executions with the configured concurrency and timeout, and survive the browser closing;
- snapshot the script and arguments when accepted, so later edits never change an accepted run;
- allow one active run per Action at a time (a second request returns 409);
- stream standard output and error, including output from `wmi.run` commands, into the bounded, encrypted execution log;
- fail when the script throws or exits non-zero, and when a command fails, unless `check: false` is passed to `wmi.run`.

Cancel from the run log, **Executions** or `POST /api/jobs/{id}/cancel`. Cancellation, timeouts and Core shutdown kill Deno's whole process group, including any commands it started, and revoke the run's credentials. As with other executions, side effects already applied are not undone. A run interrupted by a Core restart is reported as failed and never replayed.

## Runtimes

Choose the runtime when you create an Action. Changing it swaps in the new runtime's starter script, unless you have edited the script. A summary beside the choice shows whether anything can run it now, its version, how inputs are read, its packages and its editor support. **Compare Languages** shows every runtime side by side.

**A saved Action keeps its language.** Its runs, schedules, Procedure steps and callers depend on it, so saving, drafting or deploying another runtime is refused (409). Instead, use **Settings → Copy in Another Language**. This opens a new, unsaved Action with the same name (plus the language), description, inputs and default arguments, starting from the new language's template. Code is not converted automatically: port the script, choose where it runs, resolve its dependencies and test it before deploying. The original is unchanged.

### Supported languages

`GET /api/actions/languages` (and **Compare Languages**) is built from what WeManageIt actually runs, not from what the editor can highlight. For each runtime it reports:

- where it runs, and the pinned image or the Deno version on Core;
- whether anything can run it now: Deno on Core, the bundled runner, a Docker server, or a live worker with the interpreter;
- how inputs are read, its package ecosystem, and whether it supports shared modules and durable workflows;
- live workers that report the interpreter;
- the automated tests behind it.

Only TypeScript on Deno has type checking and API completion; every other runtime has syntax highlighting only. A runtime without tests of its own shows "Template and pinned image only". *Conditional* evidence runs only where the test suite has that interpreter configured.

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
| POSIX Shell (BusyBox `sh`) | Container | `alpine:3.24`, pinned by digest |
| Perl 5 | Container | `perl:5.42-slim` |
| Lua 5.4 | Container | `nickblah/lua:5.4-alpine` |
| DuckDB SQL | Container | `duckdb/duckdb:1.5.6` |
| Ansible playbook | Container | `alpine/ansible:2.21.0` |
| Browser automation (Chromium with Python Playwright) | Container | `mcr.microsoft.com/playwright/python:v1.63.0-noble` |
| Container image | Container | The image you choose |

### Where it runs

**Settings → Where It Runs** offers three choices:

| Choice | `settings.placement` | What happens |
|---|---|---|
| **WeManageIt** | `core` | No Server needed: the script reaches APIs by URL (an Authentik or cloud API, say) from WeManageIt itself. The default for new scripts. |
| **Container on a Server** | `container` | As before: a short-lived container on the Docker **Server** you choose. |
| **Server Hosts** | `host` | On each Server itself, through its agent's Host Scripts. POSIX Shell, Bash, Python, Perl and PowerShell only; see [Scripts on Server hosts](#scripts-on-server-hosts). |

TypeScript (Deno), SQL and SSH always run from WeManageIt (on Core). For the other languages, a script set to **WeManageIt** runs:

1. on a worker group with its **Worker tag** (under **Advanced**), when it has one;
2. otherwise on the **bundled runner** (the `wmi-runner` service, worker tag `wmi-runner`), when a live runner has the language's interpreter. The runner runs each script in a process sandbox with outbound network only; see [Workers](WORKERS.md#the-bundled-runner);
3. otherwise in a container on the **Default Docker Server for Container Runtimes** (**Script Isolation**, from **Instance Defaults and Requirement…** in a Script's Settings; `PUT /api/actions/placement`). **Container image** and **Browser automation** scripts always need a real container, so they always use it, and so do scripts with dependencies, since the runner installs no packages yet. A run by someone who is not an instance administrator uses this Server only when that person may run on it (execute access to the Server); otherwise it fails and says so;
4. with neither, the run fails and says what to set up. A Container image or Browser script cannot be saved on WeManageIt without a default Docker Server.

The choice is made when the run is queued: a run waiting for the runner stays queued until a runner claims it (or it times out). The bundled runner offers the interpreters its image ships with; runtimes it lacks (Go, Rust, C#, Java, R, Nushell, DuckDB, Ansible) use the default Docker Server. **Compare Languages** shows what the runner offers now.

Scripts saved before this choice existed keep running where they did: one with a Server becomes **Container on a Server**, one with only a worker tag becomes **WeManageIt** with that tag. Core writes the placement into saved Actions once, at start.

### Scripts on Server hosts

**Server Hosts** runs the script on each target Server itself, outside any container, through the agent's Host Scripts option. Only an **instance administrator** (not a workspace role) creates, edits, deploys, tests or runs such a script, and only with manage (write) access to every target Server.

| Setting | `settings.host` | |
|---|---|---|
| **Language** | the runtime | **POSIX Shell (Host)** (`sh`), **Bash (Host)** (`bash`), **Python (Host)** (`python3`), **Perl (Host)** (`perl`), **PowerShell (Host)** (`pwsh`). The interpreter must be installed on the host. |
| **Run As** | `runAs` | The Unix user on each host, `root` by default. The agent accepts only users in its `-host-script-users`. |
| **Timeout (seconds)** | `timeoutSeconds` | 600 by default, at most 86400 (24 hours). |
| **Servers** | `targets.servers`, `targets.tags`, `targets.fleets` | Servers by ID, Server tags and Fleet groups, shown as chips. The line under them says how many Servers it runs on and which it skips, and why (`POST /api/actions/host-targets`). It lists only Servers you may manage and counts the others, which saving refuses. |

A run starts one script on each target Server, at most 64 at a time, so more Servers run in batches of 64. A run that could take longer than 72 hours (each batch waiting up to 15 minutes for offline Servers and running to the timeout, so more than 128 Servers at the 24-hour timeout) is refused when the script is saved and when a run starts; shorten the timeout or target fewer Servers.

- Servers whose agent does not have Host Scripts turned on are skipped with **Host Scripts Not Enabled**; Servers without an agent, agents in a container and Kubernetes clusters are skipped with their own reason. Skipped Servers do not fail the run; a run where no Server could run fails.
- A Server that is offline is waited for up to 15 minutes, then marked **Server Offline**.
- A Server still running the same script from an earlier run is skipped with **Still Running from an Earlier Run** (one run per script per Server).
- The last 1 MiB of each Server's output (stdout and stderr together) is kept, with its exit code and duration. The run's **Server Results** list each Server's status, reason, exit code and duration, with **Show Output**, and a summary such as *5 Succeeded, 1 Failed, 1 Offline*. Output is kept only there, for instance administrators: the run's execution (kind `action.host`) logs one status line per Server, never the script's output, and only instance administrators see, list or cancel it in **Executions** or share it by link.
- Nothing is caught up: a Core restart marks running host runs **Interrupted**, and the agents stop their scripts when Core stops answering.
- Only the deployed version runs on hosts. **Test** runs the draft, for instance administrators only.
- Inputs arrive as `WMI_ARGS` (JSON). Bash and POSIX Shell scripts whose inputs come from `$1`, `$2` … also get them as positional parameters (and `WMI_ARG_1` …); values are never written into the script. Secret inputs, Shared configuration variables, codebases and dependencies are not sent to hosts.
- Each Server's run is audited as `action.host.run` with the saved script's SHA-256 (`sha256`), the SHA-256 of what the agent ran, with its `set --` line (`agentSha256`), the user and the exit code.

#### Approval and Run Without Approval

Every run on hosts waits for one [Approval](APPROVALS.md#scripts-on-server-hosts) (state **Waiting**) that names the script, its version and SHA-256, its inputs (each value cut at 200 characters), the user and every Server. **Approvers** lists the workspace groups that answer it (`settings.host.approvers`); empty means the workspace's administrators. Whoever started a run cannot approve it unless **Let Whoever Starts a Run Approve It** (`allowStarterApproval`) is on. The Approval covers exactly the Servers, script and inputs it names: if, when it is approved, the deployed version changed, the inputs stored with the run differ, a Server joined or left the runnable set, or the starter lost access, the run fails and nothing runs. The [change calendar](CHANGE-CALENDAR.md#scripts-on-server-hosts) is asked when the run starts and again when it is approved.

**Run Without Approval**, in **Settings** once the script is deployed on hosts, lets runs of the deployed version start at once. Only an instance administrator turns it on, after a confirmation that lists the Servers it will run on and a recent sign-in (`PUT /api/actions/{id}/host-waiver`). It covers those Servers only: a Server that joins a tag or Fleet later is skipped with **Not Covered by Run Without Approval**, shown under the setting with **Review Servers**, until an instance administrator confirms it again; Servers that leave simply stop running it. It applies to that version and its SHA-256 only; deploying or saving a new version turns it off. Test runs of drafts and runs from Procedure steps and Flow nodes always wait for an Approval, and freeze windows still apply. Turning it on, and each run it covers, is audited as `action.approval.waived`.

A Procedure step or Flow node can run a host script; the step waits for every Server, and for the Approval, within its timeout ([Procedures](PROCEDURES.md#actions-and-targets), [Flows](FLOWS-WMI-NODES.md#approvals-on-every-run)). A [Schedule](SCHEDULES.md#flows-and-actions) starts one run per occurrence and shows its per-Server summary. Inline scripts in a Flow cannot run on hosts, and `POST /api/actions/{id}/call` refuses host scripts. [Fleets](FLEETS.md#edge-jobs-and-host-scripts) compares host scripts with Edge jobs; [the trust model](security/22-host-scripts.md) covers what the agent checks.

### Container runtimes

With **Container on a Server**, or on the default Docker Server, each run starts a container on that **Server**: any Docker environment, through a local socket, TLS or an agent. Each run:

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
- **Dependencies:** the packages the script imports are installed into a cache volume mounted at `/deps`. See [Dependencies](#dependencies).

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

#### Results and inputs as files

A comment in the script writes the last query's result to a file in the [workspace's storage](AUTOMATION-STORAGE.md) instead, while the rows arrive, so it is not limited to 1,000 rows:

```sql
-- s3 prefix=exports format=csv name=orders-{date}
SELECT * FROM orders WHERE created_at >= current_date
```

- `format` is `json` (one array, the default), `jsonl` or `csv`. `prefix` is the folder (`results` by default). `name` is the file's name, which may hold `{run}` (the default), `{date}` and `{time}` in UTC. A file with the same name is replaced.
- Numbers, booleans and JSON columns keep their type in JSON files. In CSV files an empty cell stands for `NULL`.
- The run's result is a file reference: `{"s3": "exports/orders-2026-03-04.csv", "rows": 2500, "size": 48210, "contentType": "text/csv; charset=utf-8"}`. The next Flow step or Action can take it as a file input. The log shows the first 20 rows.
- A file holds at most 512 MiB. The run must be by an operator, developer or workspace admin. BigQuery and Snowflake results are fetched page by page.

An input declared as a file reads one from the storage. A CSV, TSV, JSON or JSON Lines file arrives as JSON text, and any other text file as it is:

```sql
-- $1 orders (file)
INSERT INTO orders
SELECT * FROM jsonb_to_recordset($1::jsonb) AS o(id integer, region text, total numeric)
```

Other databases have their own function for this: `JSON_TABLE` in MySQL and Oracle, `OPENJSON` in SQL Server, `JSON_QUERY_ARRAY` in BigQuery and `PARSE_JSON` with `FLATTEN` in Snowflake. CSV values arrive as text, and empty ones as null. A file is at most 64 MiB; read larger ones, and Parquet, with [DuckDB](DUCKDB.md).

DuckDB is a container runtime instead: its SQL runs in an in-memory DuckDB that can read files and URLs directly. It also reaches the workspace's storage, data tables, DuckLake tables and macro libraries: see [DuckDB](DUCKDB.md).

### SSH

The **SSH** runtime runs a shell script on another host from Core. Its **SSH host** names a shared secret with `host:`, `user:`, and `password:` or a PEM private key, and `fingerprint: SHA256:…`, the host key it must present (required: without it the run stops and names the key the host showed). Arguments arrive as `WMI_ARGS` (JSON) and as environment variables; the result is the last line printed as `WMI_RESULT {json}`. See [Workers](WORKERS.md#ssh-hosts).

### Workers, priority and debounce

Under **Routing and Queue**:

- **Worker tag** (under **Advanced**, for scripts on WeManageIt): Deno and container-runtime Actions run on [workers](WORKERS.md) with the tag, natively with the interpreters installed there, instead of on Core or the bundled runner. A tagged script needs no Docker server.
- **Priority** (−100 to 100): higher runs first among waiting work.
- **Debounce** (seconds): a run waits this long, and a newer run of the Action replaces a waiting one. Flow steps that run the Action are not debounced.

Each run reports its peak memory, and scripts can report progress with `WMI_PROGRESS {json}` lines; see [Jobs & Executions](JOBS.md#run-history).

## Sandbox and security

Actions are administrator-only, and so are their run tokens. A [sandbox](SCRIPT-ISOLATION.md) can limit the network, filesystem and resources of a run, per Action or by default. Runs by people who are not instance administrators (delegated workspace developers and operators) always need one. Without one, an administrator's Deno run gets:

- `--allow-net`: outbound network, including the WeManageIt API;
- `--allow-run`: commands are permitted, unless the instance's isolation settings set `allowRun: false` (sandboxed and delegated runs never get it);
- `--allow-env` limited to the variables the runtime reads (`WMI_API_URL`, `WMI_TOKEN`, `WMI_ARGS`, `WMI_ORDER`, `WMI_MAIN` and `WMI_RESULT`);
- read and write access only to the run's temporary directory, which is deleted afterwards;
- no FFI, system-information or prompt permissions.

Commands run on **Core**: inside the Core container in the default Docker installation, where the Docker socket is mounted, or on the Core host for a native install. Running commands therefore has the same reach as Core itself. Only give administrator access to people trusted with that. Scripts are encrypted at rest with the master key because they may contain secrets.

Scripts placed on **WeManageIt** never run their interpreter inside Core: the bundled runner is a separate container with no Docker socket, no database connection and no master key, and it runs every script in a process sandbox (outbound network only, its own run directory, a minimal environment). Without a runner they run in a container on the default Docker Server, as below.

Without a sandbox, container runtimes run as the image's user (usually root) with the default bridge network and no resource limits; a container sandbox drops capabilities and sets limits. They don't mount the Docker socket or host paths, and they reach only what their network allows. SQL runs on Core with the connection's own database permissions; use a database account limited to what the Action needs.

## Installation

The Docker image installs Deno 2 from Alpine's community repository and sets `DENO_BIN=/usr/bin/deno`. For a native Core, install Deno 2 and either put it on `PATH` or set `DENO_BIN`. Actions call back to Core at its listening address. When Core listens on `0.0.0.0` this becomes `127.0.0.1`; set `ACTIONS_API_URL` if Core must be reached at another address. The Actions page shows a notice when Deno is unavailable. Actions can still be written then, but not run.

## API

See the [OpenAPI contract](openapi.json): `GET/POST /api/actions`, `GET/PUT/DELETE /api/actions/{id}` (versioned), `POST /api/actions/{id}/run` (202 job), `GET /api/actions/{id}/runs`, `GET /api/actions/{id}/runs/{job}/result` and `GET /api/actions/runtime` (editor declarations, the Deno version, the runtimes and the SQL databases). Actions take `runtime`, `settings` (`environmentId`, `image`, `command`, `env`, `inventory`, `connection`, `dialect`) and `schema` (the inputs).

Authoring:

- `POST /api/actions/infer`: reads a script's parameters and merges them into a schema.
- `POST /api/actions/import/windmill`: reads the files of a `wmill sync pull` folder (`files`: paths and contents) and returns the scripts as Action definitions with warnings, and the files it skipped. Nothing is saved.
- `PUT/DELETE /api/actions/{id}/draft`: saves or discards the shared draft.
- `POST /api/actions/{id}/test`: runs the draft.
- `POST /api/actions/{id}/deploy`: takes `version` and `message`.
- `GET /api/actions/{id}/versions` and `GET /api/actions/{id}/versions/{version}`.
- `POST /api/actions/{id}/call`: runs the deployed version and waits for its result.

Dependencies:

- `POST /api/action-dependencies`: what a script needs, its shared modules and its lock; `resolve` or `refresh` queue resolving.
- `GET /api/action-dependencies/locks/{key}`: a lock.
- `GET/PUT /api/action-dependencies/settings`: private registries and the cache.
- `GET/POST /api/action-dependency-sets` and `PUT/DELETE /api/action-dependency-sets/{id}`: dependency sets.
- `GET /api/action-dependencies/caches` and `DELETE /api/action-dependencies/caches/{environment}/{key}`: cache volumes.
- `POST /api/action-codebases` (a `.tar.gz` body) and `GET /api/action-codebases/{hash}`: codebases.

Actions also take `codebase` (a hash), `message` (the version's deploy message) and `lock` (a lock from `wmi actions metadata`).

## Not included

- Dependencies for Java, Bash, POSIX Shell, Perl, Lua, Nushell, DuckDB and container-image Actions.
- Build tools in the images: packages that compile native code need an image with a compiler.
- Calling saved Actions by name from an [App](APPS.md): App backends are scripts of their own, and can use the call endpoint.
- Reading the inputs of Go, Rust, C#, Java, R, Perl and Lua programs. Their inputs are defined by hand.
- Workflows in other languages than TypeScript and Python, and workflow Actions as Flow or Procedure steps (start them from Actions or the API).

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
- Dependencies:
  - `internal/modules/actions` `TestInstallers` runs each installer's real resolve and install scripts, then imports the installed packages: pip, npm, Bun, Go, Composer, Bundler and PowerShell (variables listed in the test).
  - `internal/s3` `TestClient` checks the S3 client against rclone's S3 server.
  - `internal/server` `TestActionDependencies` runs the whole flow through a Docker engine that executes containers as local processes with the real tools. It covers a default set, a private pip index that requires credentials, shared modules, a codebase, locks resolved on deploy, installs, reuse, the S3 copy to a second server, pruning, Deno locks and `wmi actions metadata` and `push`.
  - `web/tests/action-dependencies.mjs` covers the settings page and the editor tab.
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
- `web/src/modules/actions/new-script.test.tsx` and `web/tests/browse-first.mjs` (`npm run test:browse-first`, no Core needed) cover New Script and Import while the runtimes are slow or failing, and the empty list.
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

## Desktop app

The desktop app shows Dependencies as the web does: dependency sets, private registries and the dependency cache settings are edited natively, with the caches on Servers listed below. Deleting a set and removing a cache open the browser. Scripts, the Actions studio with its script editor, opens in the embedded web view, in the Automation workspace chosen in the sidebar.
