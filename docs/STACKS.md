# Docker Compose stack management

Administrators manage stacks from **Compose stacks**. All deployment and lifecycle actions use the persistent Jobs queue, including service-only actions. Procedures and schedules capture the same advanced stack settings when they submit work.

## Definitions and host files

**Editor / uploaded files** keeps a base `compose.yaml` and up to seven ordered override files. Uploading replaces the editor files; the first selected file becomes the base. Later files override earlier files using native Compose merge semantics. Each file is limited to 256 KiB; combined Compose and `.env` contents are limited to 1 MiB. Definitions and configuration are encrypted in PostgreSQL. Execution writes mode-0600 temporary files and removes its temporary directory on completion or handled cancellation.

**Files on the host** accepts 1–8 absolute Linux paths. It runs on the selected agent host, or inside Core when using Core's local Docker socket. For a containerized Core, explicitly mount the required host directory into Core and enter the path visible inside that container. A remote HTTPS Docker endpoint cannot provide access to that host's filesystem; use an agent for host-file stacks. Upgrade agents alongside Core before using advanced stack settings: they use the new `compose-v2` operation. Old agents reject that operation rather than silently discarding options.

Host paths are captured in a job, but their contents are read by Compose at execution time. They are not immutable content snapshots. The first file's directory is the project working directory, so companion files, relative mounts and build contexts must exist there. Host files are never rewritten or removed. The application checks that the selected files are regular files no larger than 256 KiB each, but host administrators can still change them between checks and execution. Editor/uploaded bundles contain only the supplied YAML files and `.env` contents; arbitrary companion files and build contexts are not uploaded. Git-backed deployment remains its existing single-file workflow.

## Environment and shared values

Stack `.env` contents accept one `KEY=value` assignment per line, with blank lines, comments and single-line quoted values. Multiline quoted values and `export` prefixes are not supported. Compose performs native `${NAME}`, default/required-value and `.env` interpolation. The application always supplies the saved `.env` contents explicitly; it does not load an implicit host `.env`.

**Shared values** manages workspace variables and secrets for Compose. All values are encrypted at rest. Plain variables are visible to administrators; secret values are omitted from list responses and cannot be recovered through this API. Leave the secret field blank when editing to retain its value. API callers may send an explicit empty string to clear a value. Converting a secret into a visible variable requires supplying a replacement value.

Bind an environment name to a shared value using `PASSWORD=PRODUCTION_DB_PASSWORD`, then use `${PASSWORD}` in the Compose YAML. Bound values override matching stack `.env` values and are snapshotted when a direct job or Procedure is submitted. Updating or deleting a shared value does not modify accepted jobs. Deleting a referenced value rejects future submissions until the binding is fixed. Compose/Docker/process-control environment names are reserved, so bindings and `.env` contents cannot override the selected endpoint, project, credential directory or Compose file list.

Bound values are masked in execution output and errors, including matches split across writes. Transformed values and workload logs are not covered; Docker inspection and runtime configuration can still expose environment secrets. Execution output remains encrypted and administrator-only. The same store now supports central management, standalone container bindings and host-file Compose builds; see [Shared configuration](SHARED-CONFIGURATION.md).

## CLI options and service operations

Options are separate argument tokens, never shell commands. Enter one argument per line, using `--flag=value` for options with values:

| Scope | Supported options |
| --- | --- |
| Global | `--profile=name`, `--parallel=1` through `32`, `--compatibility` |
| Deploy | `--pull=always\|missing\|never`, `--force-recreate`, `--no-recreate`, `--no-deps`, `--wait`, `--wait-timeout=1..3600`, `--no-build` |
| Host-file deploy | Also `--build` for an existing host build context |
| Deploy, stop, down | `--timeout=0..600` |

File/project/endpoint overrides, arbitrary subcommands, attached output, volume deletion and unsupported flags are rejected. Compose itself reports conflicting supported options. Whole-stack deploy retains the existing `up -d --remove-orphans` behavior. Service-only deploy uses `up -d --no-deps` and never adds orphan removal. Start/stop can also target selected services. All service and whole-stack jobs share the endpoint/project lock, including Git-backed deployments.

## Services, health and import

**Services** groups engine containers using exact `com.docker.compose.project` and `com.docker.compose.service` labels. One-off containers are excluded. It shows container names, images and states. A service is unhealthy if any discovered container is stopped or unhealthy; health checks still starting produce a starting state. Running containers without a health check count as healthy in this operational summary. Ignored services remain visible and manageable but do not affect the aggregate. With no included containers, health is unknown. This is a discovered-container view: missing or never-created services and desired replica counts are not evaluated. Use refresh to update the view.

**Import project** discovers existing projects on the chosen environment. Select the exact project name, supply its Compose definition or host paths, then save. The server rechecks the project exists. Importing does not reconstruct YAML from containers and does not immediately change workloads. A later deployment can recreate services and adopt existing containers/networks according to Compose semantics. Project name and environment remain fixed after saving; saved definitions remain unique per environment/project. Forgetting a stack leaves its containers and volumes in place.

## API additions

All routes require administrator access; mutations require the normal `X-WMI-Request: 1` header.

- Stack create/update accepts `configuration` with `source`, ordered `files` (`name`, `content`), `hostFiles`, `envFile`, `bindings`, `arguments` and `ignoredServices`; lists return configuration and `version`. Updates with configuration require the current version. Legacy updates that omit configuration preserve settings and use a version read inside that request.
- `POST /api/stacks` optionally accepts `import: true` to require an existing engine project.
- `POST /api/stacks/{id}/{action}` optionally accepts `{"version":1,"services":["web"]}`. Service selection supports deploy/start/stop, up to 64 unique names. An empty service list targets the whole stack. Existing empty-body clients remain supported.
- `GET /api/stacks/{id}/services` returns services and aggregate health.
- `GET /api/environments/{id}/compose-projects` returns discovered project names and counts.
- `GET /api/stack-values` lists variable values and secret metadata.
- `PUT /api/stack-values/{name}` accepts `value`, `secret`, `version` (0 creates; current version updates). Omit `value` to retain a stored secret.
- `DELETE /api/stack-values/{name}` requires `{"version":1}`.

Stack saves and shared-value mutations are transactionally audited. Stack settings and resolved bindings are included in encrypted job input. Resolved bundles are limited to 2 MiB. Cancellation/restart recovery follows [JOBS.md](JOBS.md); changes already made by Docker cannot be rolled back.

## Verification and live acceptance

Automated checks cover encrypted persistence, hidden/retained secrets, stale writes, shared-value snapshots, reserved arguments/environment names, project filtering, health exclusions, imports, service locks, actual subprocess arguments/temp cleanup, and agent v2 routing. An optional `TEST_COMPOSE_BINARY` check runs real `docker compose config` to verify ordered-file merging and interpolation without a daemon. A Linux-only subprocess test checks that host-file execution preserves the working directory and leaves host files intact. Browser tests use the real app API and an HTTPS Docker fixture, with the queue paused; they do not operate real containers.

Run `npm run test:stacks` with a fresh disposable database and the executable-mode variables documented in [PROCEDURES.md](PROCEDURES.md), plus `WMI_FIXTURE_CERT` and `WMI_FIXTURE_KEY` pointing at a disposable test certificate/key with an IP SAN for `127.0.0.1`.

Before production acceptance, upgrade a real Linux agent, deploy a host-file project with companion files, verify `.env` and shared bindings, target individual services, exclude a completed migration from health, import an existing project, and test cancellation/restart and volume preservation. These remain **CS-LIVE** in the feature checklist.
