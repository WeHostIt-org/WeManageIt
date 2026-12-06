# Docker Compose stack management

Administrators manage stacks from **Infrastructure → Compose Stacks**. All deployment and lifecycle actions use the persistent Jobs queue, including service-only actions. Procedures and schedules capture the same advanced stack settings when they submit work.

## The Compose Stacks list

The list shows every saved Stack with its Server, state (**Running**, **Partly Running**, **Stopped** or **Unknown**) and latest deploy, and updates live.

- **Search** matches the Stack's name (also its Compose project name), its Server, its Git repository, branch, run directory and file paths, its host file paths, and its services by name or image. A Stack found by a service lists the matching services under its name.
- **Filters**: **Server**, **Status**, **Source** (Editor, Host Files or Git), **Git Repository** and **Git Branch**, **Auto Update** (on or off), **Show Only** (**Git Behind**, **Drifted from Git**, **Image Updates Available**, **Webhook On**), **Tag** (Stacks with every tag chosen), **Last Deploy** (Succeeded, Failed or Never) and **Deployed Within** (1, 7 or 30 days). Clearing the filters keeps the sort and grouping.
- **Sort** by **Name**, **Server**, **Status** (what needs attention first: partly running, stopped, unknown, then running), **Last Deployed** (newest first) or **Services** (most first); ties fall back to the name. **Group by Server** groups the list by Server.
- The search, filters and sort are kept in the page's address (for example `#Compose%20stacks?server=web-1&status=stopped`), so a filtered list survives a reload and can be linked.
- A Git Stack whose running configuration differs from its repository says **Drifted from Git**, with **Review Git Differences** under its name: the differences and how to resolve them, with **Deploy From Git** and **Keep Server Changes** ([Bringing a Stack back in line with Git](COMPLIANCE.md#bringing-a-stack-back-in-line-with-git)). **Select Drifted Stacks** ticks every drifted Stack shown, to deploy them together.

### Acting on several Stacks at once

Tick the box beside each Stack, or use **Select All Shown** (every Stack the search and filters show), **Select Stacks With Updates** (Stacks with image updates available) or **Select Drifted Stacks** (Git Stacks that differ from their repository; **Deploy** then brings them all back in line with Git). A bar then shows how many are selected and the actions; **Clear Selection** unticks them all. The selection keeps Stacks a filter later hides, and the bar counts them.

- **Update** pulls every image again, then deploys (as **Pull and Redeploy** does). It leads the bar when a selected Stack has image updates.
- **Deploy**, **Pull Images**, **Start** and **Stop** run the same action as on one Stack. **Restart** stops each Stack, then starts it once the stop has finished.

One confirmation names the action and lists the Stacks. Stop and Restart say that services go down. Stacks the action does not apply to are listed as skipped with the reason (Start skips a running Stack or one with no containers yet; Stop skips one that is not running). The impact check and change windows apply to the whole batch, as for one Stack.

Three Stacks run at a time; each is an execution of its own through the single Stack's endpoint (`POST /api/stacks/{id}/{action}`), so it shows in Executions and the audit trail as it would alone. The dialog shows each Stack's outcome: **Done**, **Failed** with the error the execution ended with, or **Skipped** with the reason (including a Stack you may not act on, or one a Git-only lock or freeze window holds), with a link to its execution. **Stop Queueing** lets running executions finish and starts no more. When the batch ends, the Stacks that failed or never started stay selected, so the same action can be tried again.

**Change Repository** points the ticked Git Stacks at another saved repository, after a preview that checks each Stack's files there. Nothing is redeployed; see [One repository per remote](GIT.md#one-repository-per-remote).

The desktop app has the same page, filters, settings and dialogs (Pull Images with its results, Shared Values, Choose OpenBao Secret, Import Project, Adopt Running Directories, Move and Edit Details). Deleting a shared value and Forget open the browser. Ticking several Stacks for one action and **Change Repository** work there too. **Review Git Differences** opens the Stack's page from the web app inside the desktop app's window, where the differences, **Deploy From Git** and **Keep Server Changes** are.

## A Stack's page

Opening a Stack opens its page (`#stack/<stack>/<tab>`). The header shows the services, the Server, health, the saved version and the Stack's **Links**; **Review and Deploy** opens its configuration. A summary strip shows services (and how many are ignored for health), instances running, the source (WeManageIt, host files, the Git repository with the commit deployed or available, or the Resource Sync that owns it, with whether it drifted) and the version. Its tabs:

- **Overview**: **Services** with their containers, **Deployment Source** and **Operational Context**.
- **Info** (Git Stacks): the repository, branch, run directory, files, the commit deployed and the latest one fetched, and the **Drift** panel with **Check Now**, **View Diff**, **Deploy From Git** and **Keep Server Changes** ([Git Stack drift](COMPLIANCE.md#bringing-a-stack-back-in-line-with-git)). On the other tabs, a drifted Stack shows a notice with **Review Git Differences**.
- **Configuration**: the Stack's settings, in **General** (Server, Source, Compose Files, Environment, Image Updates, Git Polling, Links, Webhooks) and **Advanced** (Project Name, Extra Args, Ignore Services, Image Registry, Deploy Steps) sections, and its deploy and lifecycle actions.
- **Software**: the packages in the images the Stack runs, from their SBOMs, with CycloneDX and SPDX exports ([Software inventory](VULNERABILITIES.md#software-inventory)).
- **Logs**: all services' logs together, read live from the engine; **Open in Explore** opens the Stack's stored logs.
- **Observe**: the Stack in [Observe](OBSERVABILITY.md#inventory-and-observe): its containers' CPU and memory with the Stack's deploys marked, its stored logs, **Recent Deploys** and traces, each with **Open in Explore**.
- **Cost**: the Stack's share of its Server's cost ([Cost](COST.md)).

## Definitions and host files

**Editor / uploaded files** keeps a base `compose.yaml` and up to seven ordered override files. Uploading replaces the editor files; the first selected file becomes the base. Later files override earlier files using native Compose merge semantics. Each file is limited to 256 KiB; combined Compose and `.env` contents are limited to 1 MiB. Definitions and configuration are encrypted in PostgreSQL. Execution writes mode-0600 temporary files and removes its temporary directory on completion or handled cancellation.

**Files on the host** accepts 1–8 absolute Linux paths. It runs on the selected agent host, or inside Core when using Core's local Docker socket. For a containerized Core, explicitly mount the required host directory into Core and enter the path visible inside that container. A remote HTTPS Docker endpoint cannot provide access to that host's filesystem; use an agent for host-file stacks. Upgrade agents alongside Core before using advanced stack settings: they use the new `compose-v2` operation. Old agents reject that operation rather than silently discarding options.

Host paths are captured in a job, but their contents are read by Compose at execution time. They are not immutable content snapshots. The first file's directory is the project working directory, so companion files, relative mounts and build contexts must exist there. Host files are never rewritten or removed. The application checks that the selected files are regular files no larger than 256 KiB each, but host administrators can still change them between checks and execution. Editor/uploaded bundles contain only the supplied YAML files and `.env` contents; arbitrary companion files and build contexts are not uploaded. For companion files and build contexts kept in Git, use a Git Stack (below).

## Git Stacks

**Git repository** makes a saved [Git repository](GIT.md) the Stack's source. Choose the repository, an optional branch (the repository's when empty) or a pinned 40-character commit, the **run directory** in the repository (its root when empty) and 1–8 **file paths** relative to it, passed to Compose with `-f` in order. **Reclone** removes the project directory before writing the commit's files, instead of updating them in place. A Stack adopted from another tool keeps its own **working directory** instead; see [Adopted Stacks](#adopted-stacks-and-their-working-directory).

Each deploy, validation, start, stop or down runs this pipeline:

1. **Core** loads the Stack and its credentials, fetches the commit with the repository's account (credentials never leave Core), and reads the Compose files from it. A push of the commit already deployed stops here unless **Force deploy** is on.
2. **Core** checks the Server's restrictions, governance policies (every Compose file) and the vulnerability gate, as for any Stack, and tars the commit.
3. The files go to the **project directory**: on an agent, `<-projects>/<project>` through a signed `compose-tree-v2` task (the agent must run with `-projects`, and must be this version or later; older agents answer that they predate Git Stacks); with Core's local engine, `$DATA_DIR/projects/<environment>/<project>`. Remote Docker connections over TLS cannot hold the files, so Git Stacks are refused on them when saved.
4. The **environment** is written to the env file path in the run directory (`.env` unless set; mode 0600, replacing a file of that name from the repository), and Compose gets `--env-file` for each **additional env file**, in order, then for the env file, so the environment wins.
5. The **deploy steps** run, when turned on: `compose pull` (pre pull), `compose build` (pre build), `compose down` (destroy before deploy, whole-Stack deploys only), then `compose up -d --remove-orphans` with the Stack's arguments, in the run directory.

Relative bind mounts, `env_file`, `configs`, `include` and build contexts resolve in the run directory. Files deleted upstream are removed and files the containers created are kept between deploys, as for [repositories deployed with their files](GIT.md#deploying-with-the-repositorys-files). The first Compose file at the deployed commit is saved as the Stack's definition, for its services, search and drift; saving a Git Stack never changes it. The Stack's page shows the repository, branch, run directory, files, the commit deployed and the latest one fetched.

Pre/post deploy commands and Compose command wrappers (such as `sops exec-env`) are not available yet: they will need the agent's opt-in `-stack-commands` switch and a step-up to change.

### Adopted Stacks and their working directory

A Stack adopted from another tool, such as Komodo, already runs from a directory on its Server: Komodo runs Compose in `/etc/komodo/stacks/<stack>/<run directory>`, and Compose resolves relative paths (`./data`, `./config`, `./letsencrypt`) there. Deploying the same Stack from the projects directory would recreate its containers with empty paths in place of that data.

So a Git Stack can keep its **working directory** (Configuration, Advanced): the absolute directory Compose runs in, ending with the run directory. Deploys write the commit's tracked files into the repository root above it and run Compose there, so relative bind mounts keep pointing at the same data:

- **What is written:** the commit is extracted to a staging directory first. A tracked file where the directory has a directory, or a path through a file, stops the deploy before anything is written. Tracked files are then rewritten in place (containers that bind-mount one see the new content). Files the repository does not track (data, certificates, a hand-written `.env`) are never changed or removed; a file is removed only when a commit WeManageIt deployed there had it and the new one does not. Reclone cannot be used with a working directory.
- **Allowed directories:** the Server allows working directories only below the directories in `WMI_STACK_DIRS` (comma-separated), set for the agent (see [AGENT-SETUP.md](AGENT-SETUP.md#adopted-stacks-and-their-directories)) or for Core's own engine. Agents before this version refuse Git Stack deploys and ask to be upgraded, rather than deploy from the wrong directory.
- **Adopting:** importing a running Stack records its containers' `com.docker.compose.project.working_dir` as its working directory. For Stacks imported before, **Adopt Running Directories** on Compose Stacks lists each Git Stack's running directory and records them (`POST /api/stacks/working-directories`); a Stack's own Working Directory setting also offers the directory its containers run from.
- **Guard:** before a deploy recreates containers, the Server checks the project's existing containers. When they ran from another directory and bind-mount paths inside it, the deploy stops and names the directory to set, whether or not a working directory is set. Absolute bind mounts and named volumes never move, so they do not stop a deploy.

### Info

A Git Stack's page has an **Info** tab showing what is deployed and what Git has now:

- **Deployed:** the repository, branch and run directory, and the commit deployed: its SHA (a link to it on GitHub, GitLab, Gitea, Forgejo and Bitbucket), subject, author and time. It also shows who ran the last successful deploy, and when.
- **Latest:** the branch's head, or the pinned commit. The Stack is **Up to date** or **N commits behind**. Core counts up to 500 commits; beyond that, or when the deployed commit is no longer on the branch, it says so. **Refresh** fetches again and records the latest commit. **Deploy** deploys the branch's head; it needs execute permission on the Stack.
- **Compose Files:** each file (run directory plus file paths), read-only and highlighted, at the deployed or the latest commit, with a line diff between them.
- **Env Files:** the env file and additional env files the repository holds, with keys only: values are masked. **Reveal Values** shows them to administrators, when Settings allow it (not to people reading through a permission). Each reveal is audited.
- **Services:** each service's containers with their image, the registry digest of the image in use, and their status.
- **Deployed Config:** what the last deploy ran, recorded at the deploy: the configuration `docker compose config` rendered on the Server just before `up`, the Compose files, and the env keys (repository env files and the Stack's own environment). Every environment value is masked in the rendered configuration, and values from the environment, env files and shared values are masked wherever they appear; nothing unmasked is kept. Records are sealed like other Stack settings, and each Stack keeps its last 10, listed under **Deploy History** with who deployed which commit and when. A deploy through an agent that does not render the configuration records its files only.

Core fetches the commits with the repository's account, so credentials never reach the browser. It reuses what it fetched for a minute. Counting commits behind fetches commits only, without files, from Git servers that support partial fetches (GitHub, GitLab, Gitea and Forgejo do); others may be slower. Reading the Info needs read permission on the Stack (`GET /api/stacks/{id}/git`).

### Updates, polling and webhooks

- **Image updates:** turn on **Auto update** in the Stack's settings to redeploy it when the image update check finds new images (an automatic update policy). By default only the services with new images are redeployed; **Full stack** redeploys every service but the ignored ones. **Ignore services during auto update** keeps those services' images.
- **Git polling:** polls the branch every 1–1440 minutes. With **Deploy new commits automatically** a new commit is deployed at that commit; without it, the Stack shows that a commit is available. Polling is GitOps automation of kind `stack` and takes change windows and Git-only locks like repository automation.
- **Webhooks:** with **Webhook enabled**, set a secret under Webhooks (generated, or your own of 24–256 characters, such as one a migrated webhook already sends; it is not shown again). The Git provider calls `/hooks/stack/{id}/deploy` to deploy a push to the Stack's branch at the pushed commit, or `/hooks/stack/{id}/refresh` to only record it. Authentication follows the repository's provider, or GitHub signatures or GitLab tokens when chosen. Deliveries are deduplicated; the administrator who set the secret owns the jobs. Pushes to the repository's own webhook, `/hooks/git/{repository-id}`, also deploy its Git Stacks that have webhooks on, so converted repositories keep working. Webhook triggers (`stack.deploy`) can deploy a Git Stack too.

**Links** add addresses to the Stack's page. **Image registry**: pulls and builds log in with the registry credentials saved for the Stack's Server.

### From Git repository deployments

A [Git repository deployment](GIT.md#deploying-compose-from-git) keeps working unchanged. **Convert to Git Stack** on the repository turns it into a Git Stack of the same Server, project and Compose file (`POST /api/git/repositories/{id}/convert`). A saved Stack of that project is adopted, keeping its id, environment, shared values, arguments and update policy; its editor files are replaced. The repository keeps its source settings and webhook; its GitOps automation and deploy triggers move to the Stack; nothing is deployed. Repositories a Resource Sync manages are not converted: their `[[repository]]` declarations keep deploying as before.

## Environment and shared values

Stack `.env` contents accept one `KEY=value` assignment per line, with blank lines, comments and single-line quoted values. Multiline quoted values and `export` prefixes are not supported. Compose performs native `${NAME}`, default/required-value and `.env` interpolation. The application always supplies the saved `.env` contents explicitly; it does not load an implicit host `.env`.

**Shared Values** manages workspace variables and secrets for Compose. All values are encrypted at rest. Plain variables are visible to administrators; secret values are omitted from list responses and cannot be recovered through this API. Leave the secret field blank when editing to retain its value. API callers may send an explicit empty string to clear a value. Converting a secret into a visible variable requires supplying a replacement value.

Bind an environment name to a shared value using `PASSWORD=PRODUCTION_DB_PASSWORD`, then use `${PASSWORD}` in the Compose YAML. Bound values override matching stack `.env` values and are snapshotted when a direct job or Procedure is submitted. Updating or deleting a shared value does not modify accepted jobs. Deleting a referenced value rejects future submissions until the binding is fixed. Compose/Docker/process-control environment names are reserved, so bindings and `.env` contents cannot override the selected endpoint, project, credential directory or Compose file list.

Bound values are masked in execution output and errors, including matches split across writes. Transformed values and workload logs are not covered; Docker inspection and runtime configuration can still expose environment secrets. Execution output remains encrypted and administrator-only. The same store now supports central management, standalone container bindings and host-file Compose builds; see [Shared configuration](SHARED-CONFIGURATION.md).

## CLI options and service operations

Options are separate argument tokens, never shell commands. Enter one argument per line, using `--flag=value` for options with values:

| Scope | Supported options |
| --- | --- |
| Global | `--profile=name`, `--parallel=1` through `32`, `--compatibility` |
| Deploy | `--pull=always\|missing\|never`, `--force-recreate`, `--no-recreate`, `--no-deps`, `--wait`, `--wait-timeout=1..3600`, `--no-build`, `--quiet-pull`, `--always-recreate-deps`, `--renew-anon-volumes` |
| Host-file and Git deploy | Also `--build` for the build contexts there |
| Deploy, stop, down | `--timeout=0..600` |
| Down | `--remove-orphans` |

File/project/endpoint overrides, arbitrary subcommands, attached output, volume deletion and unsupported flags are rejected. Compose itself reports conflicting supported options. Whole-stack deploy retains the existing `up -d --remove-orphans` behavior. Service-only deploy uses `up -d --no-deps` and never adds orphan removal. Start/stop can also target selected services. All service and whole-stack jobs share the endpoint/project lock, including Git-backed deployments.

## Pulling images

Compose's `up` pulls only images that are missing on the Server. A Stack that follows a moving tag such as `latest` therefore kept running the image it was first deployed with, even after a newer one was published and Image Updates reported it: Deploy found the old image under that tag and reused it.

- **Deploy** (and redeploys from Git, webhooks and Procedures) now checks each service's image first. Core asks the registry, with the Server's registry credentials, which digest the image's tag names now, and compares it with the image under that tag on the Server:
  - a newer image in the registry: Core pulls just those services (`compose pull`), then deploys, so `latest` and other moving tags deploy their newest image;
  - the cached image is the latest: it is deployed as it is, without pulling;
  - the registry cannot be reached, or the pull fails: the cached image is deployed and the log says so;
  - images pinned by digest (`@sha256:`), built images, images built or loaded on the Server without a registry digest, and references Core cannot resolve (`${VAR}`) are never pulled by this check; Compose still pulls images that are missing.

  The deploy log has one line per service with the decision, for example `web: nginx:latest has a newer image in its registry (d1 → d2); pulling it.` A Git Stack's services are checked from its running containers, because its Compose files are fetched when the deploy runs. **Recreate** and rollbacks deploy from the images on the Server and skip the check. The API's `pull: true` still pulls every image (`up --pull always`), and `local: true` never pulls.
- **Pull Images** (Stack actions, and **Pull {service}** on each service) pulls the images of the Stack, or of the chosen services, without recreating anything (`compose pull`; a service with both `image` and `build` pulls its image too). The dialog shows each image as Compose pulls it, then a table with the image each service runs, the image its reference named before and after the pull (digest, or ID when there is none), and its state: newer image pulled, already latest, built on the Server, pinned by digest, not on the Server, skipped by Compose (not compared with its registry), or unknown. Services whose containers run an older image than the one now pulled can be recreated from there: **Recreate** deploys just those services from the images on the Server (`up --pull never --no-deps`). **Pull and Redeploy** pulls and deploys in one step.
- Pull Images is queued like other Stack actions: administrators (or people a permission raises), the Git-only lock and the per-project lock apply, and it is audited as `stack.pull` (Pull and Redeploy and Recreate as `stack.redeploy`). The last ten results of each Stack are kept; `GET /api/stacks/{id}/pull` returns the latest, or one execution's with `job=`.
- After a pull, Core checks the Server's images against their registries again, so Image Updates shows the new digest. After every deploy it compares what now runs with the digests it last found (without asking registries), so a recreated service stops showing an update straight away.
- Agents too old for automatic image updates do not know `pull` and fetch only missing images; upgrade them.

## Services, health and import

**Services** groups engine containers using exact `com.docker.compose.project` and `com.docker.compose.service` labels. One-off containers are excluded. It shows container names, images and states. A service is unhealthy if any discovered container is stopped or unhealthy; health checks still starting produce a starting state. Running containers without a health check count as healthy in this operational summary. Ignored services remain visible and manageable but do not affect the aggregate. With no included containers, health is unknown. This is a discovered-container view: missing or never-created services and desired replica counts are not evaluated. Use **Refresh Services** to update the view.

**Import Project** discovers existing projects on the chosen environment. Select the exact project name, supply its Compose definition or host paths, then save. The server rechecks the project exists. Importing does not reconstruct YAML from containers and does not immediately change workloads. A later deployment can recreate services and adopt existing containers/networks according to Compose semantics. Project name and environment remain fixed after saving; saved definitions remain unique per environment/project. Forgetting a stack leaves its containers and volumes in place.

## API additions

All routes require administrator access; mutations require the normal `X-WMI-Request: 1` header.

- Stack create/update accepts `configuration` with `source`, ordered `files` (`name`, `content`), `hostFiles`, `envFile`, `bindings`, `arguments` and `ignoredServices`; lists return configuration and `version`. Updates with configuration require the current version. Legacy updates that omit configuration preserve settings and use a version read inside that request.
- Git Stacks use `source: "git"` with `git` (`repositoryId`, `branch`, `commit`, `runDirectory`, `filePaths`, `reclone`), `envFilePath` and `additionalEnvFiles` (`path`, `track`). Every source takes `links` (`label`, `url`), `prePull`, `destroyBeforeDeploy` and, for host and Git Stacks, `preBuild`; Git Stacks take `webhook` (`enabled`, `auth`: empty, `github` or `gitlab`, `forceDeploy`). Lists also return `gitCommit`, `gitLatest` and whether a webhook secret is set.
- `POST /api/stacks/{id}/webhook/secret` generates a Git Stack's webhook secret (returned once), or sets `{"secret":"…"}` (never returned).
- `POST /api/stacks` optionally accepts `import: true` to require an existing engine project.
- `POST /api/stacks/{id}/{action}` optionally accepts `{"version":1,"services":["web"]}`. Service selection supports deploy/start/stop, up to 64 unique names. An empty service list targets the whole stack. Existing empty-body clients remain supported.
- `GET /api/stacks/{id}/services` returns services and aggregate health.
- `GET /api/stacks/status` returns every saved stack's state (running, partial, stopped or unknown) and latest finished deploy, listing each server's containers once; the Compose Stacks list filters and sorts on it.
- `GET /api/environments/{id}/compose-projects` returns discovered project names and counts.
- `GET /api/stack-values` lists variable values and secret metadata.
- `PUT /api/stack-values/{name}` accepts `value`, `secret`, `version` (0 creates; current version updates). Omit `value` to retain a stored secret.
- `DELETE /api/stack-values/{name}` requires `{"version":1}`.

Stack saves and shared-value mutations are transactionally audited. Stack settings and resolved bindings are included in encrypted job input. Resolved bundles are limited to 2 MiB. Cancellation/restart recovery follows [JOBS.md](JOBS.md); changes already made by Docker cannot be rolled back.

## Freeze windows

Deploy, start, stop, down and Pull Images (`compose.*` executions other than validate and test) are Deploys for [freeze windows](CHANGE-CALENDAR.md). While a freeze holds them, the confirm dialog says so, the Stack shows a **Frozen** chip, and a refused action offers Request Approval or Override Freeze. Pull And Redeploy is held the same way.

## Verification and live acceptance

Git Stack tests cover validation, the pipeline on Core's local engine and on an agent (ordered files, env files, the written environment, deploy steps, reclone, service deploys), a real HTTPS Git fetch with its files, webhook secrets and pushes, conversion and the Komodo importer's mapping. Automated checks also cover encrypted persistence, hidden/retained secrets, stale writes, shared-value snapshots, reserved arguments/environment names, project filtering, health exclusions, imports, service locks, actual subprocess arguments/temp cleanup, and agent v2 routing. An optional `TEST_COMPOSE_BINARY` check runs real `docker compose config` to verify ordered-file merging and interpolation without a daemon. A Linux-only subprocess test checks that host-file execution preserves the working directory and leaves host files intact. Browser tests use the real app API and an HTTPS Docker fixture, with the queue paused; they do not operate real containers.

Run `npm run test:stacks` with a fresh disposable database and the executable-mode variables documented in [PROCEDURES.md](PROCEDURES.md), plus `WMI_FIXTURE_CERT` and `WMI_FIXTURE_KEY` pointing at a disposable test certificate/key with an IP SAN for `127.0.0.1`.

Before production acceptance, upgrade a real Linux agent, deploy a host-file project with companion files, verify `.env` and shared bindings, target individual services, exclude a completed migration from health, import an existing project, and test cancellation/restart and volume preservation. These remain **CS-LIVE** in the feature checklist.
