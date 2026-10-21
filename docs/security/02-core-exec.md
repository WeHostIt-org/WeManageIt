# Workstream 2: code execution on Core

Audit findings H3, H4 and H5 (October 2026): ways for someone who is not an
instance administrator to run code, or read files, on the Core host.

## H3: unsandboxed Actions

Before: an instance that never configured script isolation ran every Deno
Action unsandboxed with `--allow-run`, so a workspace developer's Action could
start any program on Core and read `/proc/1/environ` (the database DSN and the
vault key).

Now:

- A run whose actor is not an instance administrator (the job carries a
  delegation, or the actor's role is not `admin`) never runs unsandboxed. It
  needs the Action's own sandbox or the instance default, whether or not
  **Require a sandbox for every run** is on. This holds for existing installs
  without any migration: the rule is in code, and an unreadable actor counts as
  delegated. SQL and SSH runs are unchanged (their work happens elsewhere).
- Only unsandboxed runs by instance administrators get `--allow-run`, as
  before, so existing administrators' Actions that use `Deno.Command` (git,
  for example) keep working after the upgrade. Sandboxed runs, and so every
  delegated run, never get it. `allowRun: false` in
  `PUT /api/actions/isolation` takes it from administrators' unsandboxed runs
  too. It is on when never set, including for settings saved before it existed,
  and a request without it keeps the current value.
- The refusal says how to fix it: give the Action a sandbox, or set a default
  under Actions → Isolation.

Fully closing H3 also needs Core to run as a non-root user (workstream 4): a
process sandbox shares the kernel with Core.

## H4: app builds

Before: app builds ran `deno install` and the Svelte compiler with Core's whole
environment, honoured `deno.json`, import maps and `.npmrc` from app sources,
and the compiler could read and write anywhere.

Now:

- Core's builds are `Isolated`: commands get only `PATH`, the locale, proxies,
  `NPM_CONFIG_REGISTRY` and `HOME` set to the build directory; they run in a
  bubblewrap process sandbox when Core has one (installs with the network, the
  compiler without); the Svelte compiler runs with `--no-config`,
  `--allow-read` of the app and Deno's cache, and `--allow-write` of the app;
  esbuild refuses to bundle any file outside the app and Deno's cache.
  `deno install` keeps reading `package.json` (`--no-config` would turn that
  off too) and runs no package scripts.
- App sources cannot contain `deno.json`, `deno.jsonc`, `import_map.json`,
  `.npmrc`, `.yarnrc(.yml)`, `.pnpmfile.cjs`, `pnpm-workspace.yaml` or
  `bunfig.toml`, in any directory. `package.json` cannot use `overrides`,
  `resolutions`, `pnpm`, `workspaces` or bundled dependencies, and its
  dependencies must be registry versions or `npm:`/`jsr:` aliases (no paths,
  `file:`, `link:`, Git or URLs). Saved sources are checked again when they
  build.
- Deploy and preview of an app with npm packages need an instance
  administrator: a delegated request gets 403, and the build checks the job's
  actor again when it runs.

## H5: kubectl output formats

Before: the browser kubectl shell only refused `-o` values containing
`-file`, so `-o templatefile=/proc/1/environ` read Core's files, and short
flags written with `=` (`-otemplatefile=…`) skipped the check.

Now `-o`/`--output` takes only `json`, `yaml`, `wide`, `name`, and inline
`jsonpath=`, `jsonpath-as-json=`, `go-template=` and `custom-columns=`. Short
flags are read the way kubectl reads them (`-ojson`, `-o=json`, `-Ao json`).
`--patch-file` and `--env-file` are refused too. kubectl's environment stays
empty apart from `PATH`, its private `HOME`, kubeconfig and cache.

## Tests

- `internal/modules/actions`: `TestChooseIsolation`
- `internal/sandbox`: `TestDenoFlags`
- `internal/appbuild`: `TestValidateConfiguration`, `TestIsolatedBuild`, `TestPackages`
- `internal/modules/kubernetes`: `TestKubectlOutput`

## API changes

- `GET`/`PUT /api/actions/isolation`: new boolean `allowRun` (default true; leaving it out of a PUT keeps the current value).
- `POST /api/apps/{id}/deploy` and `/preview`: 403 for delegated requests when
  the app has npm packages.
- App source validation (`POST`/`PUT /api/apps…`, preview): 400 for the
  configuration files and `package.json` fields above.
