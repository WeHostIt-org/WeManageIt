# Architecture and roadmap

## Current design

The programs are in `cmd/`: `server` (Core), `agent` (the outbound agent on managed servers), `worker` (`wmi-worker`, which runs Actions and Flow steps natively), `wmi` (the command-line client), and the build tools `openapi`, `clients`, `release` and `searchbench`. Feature code lives in `internal/modules/<name>`, one package per feature with its own routes and migrations; shared libraries without server dependencies (agent protocol, probes, scanners, sandboxes, telemetry storage and query languages) are the other packages under `internal/`. The browser application is `web/src`, with one folder per feature under `web/src/modules` and the workspace areas and pages in `web/src/lib/workspaces.ts`.

One Go control-plane process serves the compiled React application and a JSON API. PostgreSQL stores users, hashed sessions, environment metadata, encrypted credential blobs, encrypted Compose definitions, settings, and audit events. The persisted application master key uses AES-256-GCM. Passwords use bcrypt with cost 12; session tokens use 256 random bits and are stored as SHA-256 digests.

HTTP routes are registered explicitly per module. Authentication middleware reads sessions from PostgreSQL. Modules enforce roles again on the server; hidden UI controls are not the security boundary. Mutating requests require a custom header and reject mismatched browser origins. Cookies use HttpOnly and SameSite=Strict. Secure cookies are enabled at HTTPS deployment time.

Docker connections use an isolated transport per operation. Local access is restricted to the standard mounted socket; direct remote Docker connections require mutual TLS. Agent-managed environments use `agent://<id>` and an injected transport over certificate-signed outbound HTTPS. The API negotiates Docker API versions from 1.41 through 1.47. Compose uses a private temporary directory, a restricted process environment, argument arrays rather than shell interpolation, and temporary TLS files cleaned up after execution. Compose files are intentionally administrator-authored infrastructure instructions, not a sandbox for untrusted tenants.

The initial platform schema remains idempotent. The Jobs module owns a versioned, transactional migration recorded in module_migrations and serialized by a PostgreSQL advisory transaction lock. Workers use a dedicated advisory-lock connection so a second dispatcher cannot recover or execute the first dispatcher’s work. Several Cores may share the database with `WMI_HA=on`: one holds the leader lock and runs the dispatcher and background work, and standbys forward requests to it ([High availability](HIGH-AVAILABILITY.md)).

Jobs use a PostgreSQL queue, a partial unique index to exclude overlapping pending/running work on each resource key, immutable encrypted payload snapshots, encrypted bounded output tails, and transactional execution audit records. At startup, pending jobs remain eligible and previously running jobs become failed/interrupted without automatic retries. Admin permission is checked both at submission and execution. See JOBS.md for semantics and limits.

## Milestones

The original milestones are built; what remains of each is tracked in the feature checklist rather than here:

1. **Docker/Compose core:** protected setup, roles, environment connections, inventory, lifecycle, logs, Compose editor, settings, audit.
2. **Complete Docker operations and remote agents:** per-resource permissions, networks, images and volumes, streaming logs and stats, terminals; outbound agents with enrollment, PKI rotation, heartbeats and host monitoring; Jobs & Executions and container create, edit and redeploy.
3. **Delivery and automation:** registry and Git credentials, builds and Builders, GitOps, signed webhooks, update detection, Procedures, Schedules, shared variables, Actions, Flows, apps, templates, Alerters, backups, the CLI and generated clients.
4. **Swarm and Kubernetes:** Swarm services, tasks, configs, secrets and stacks; Kubernetes clusters by token, kubeconfig, managed provider or in-cluster agent ([Kubernetes](KUBERNETES.md)).
5. **Fleet and governance:** Edge groups and asynchronous agents, change windows, catalog policies, fleet reconciliation, audit export, disaster recovery, migration tooling and documented deployment alternatives ([Deploying Core](DEPLOYMENT.md)).

Later work added the Dashboard, Web views, Websites, Status, Incidents and Observe areas, Inventory with the service map and hardware, compliance and drift, search, Core add-ons and plugin API 6, and in 1.22 Cost, the Change Calendar, Runbooks, Teleport, step-ca, OpenBao, Valkey, Fail2ban, the software inventory and day-to-day Proxmox VE operations (sections below).

Every requirement and its status is tracked in [FEATURE-CHECKLIST.md](FEATURE-CHECKLIST.md). Advanced features must have working implementations and tests before being described as supported. Provider-specific offerings such as paid support contracts are not software parity criteria.

## Before production

Complete live Docker and Compose smoke tests, rehearse the [disaster-recovery runbook](DISASTER-RECOVERY.md) on the real installation, review the [security findings and fixes](security/README.md), test secret handling in error/log output, and test the exact reverse-proxy/TLS deployment. The current test evidence is listed in [VERIFICATION.md](VERIFICATION.md).

Container deployment jobs preserve reviewed encrypted snapshots, compare inspection revisions and serialize against direct container actions on an endpoint. Replacements stage a candidate, retain a stopped backup with restart disabled, and attempt bounded recovery on handled failures. Crash recovery remains manual. See CONTAINERS.md for supported configuration and concurrency limits.

Git integration owns versioned account/repository/delivery migrations. Credentials, immutable queued inputs and saved Compose snapshots use the vault. Temporary bare Git fetches do not check out or execute repository code. Git-backed Compose deployments share the existing endpoint/project job lock. Webhook delivery deduplication and queue insertion commit in one transaction through Jobs.EnqueueTx. See GIT.md for scope, authorization and live acceptance limits.

## Outbound agents

`internal/modules/agents` owns enrollment keys, the encrypted Core signing CA, per-host certificates, replay nonces, inventory and an in-memory request broker. `internal/agentprotocol` defines signed requests and streamed result chunks. `cmd/agent` / `internal/agent` hold the agent client (Linux first; other platforms in [Agent setup](AGENT-SETUP.md#platforms)), identity persistence, automatic leaf renewal, local Unix-socket forwarding and Compose execution. No new third-party Go dependency is added.

Environment transport callbacks route container requests and immutable Compose/Git snapshots to the correct agent without global registries. Administrators cannot manually create or change an agent endpoint through environment CRUD. Deleting the environment cascades identity records. Revocation and deletion invalidate captured job connections. Request queues are bounded per host and canceled after heartbeat loss; a task is offered again only as described below, never after it may have run, and they live in the active Core, and standbys forward agent connections to it. See [AGENT-SETUP.md](AGENT-SETUP.md) for PKI semantics and limits.

A task's life in the broker (`pending` in `transport.go`): **queued** until a poll of its agent takes it (a poll whose request is already gone takes nothing); **handed over** when a poll answers it to one agent process (each poll names its process, a new ID at every start); **running** once Core confirms it, by answering that process's first lease 200 (a lease or result from any other process gets 410); then **ended** (finished, canceled, failed, the server offline, or past its deadline), when it leaves the queue. Agents that report the `safe-reoffer` capability keep the IDs of the tasks they accepted on disk, refuse a task whose ID they cannot save, and start nothing before Core confirmed their first lease, so a task Core has not confirmed did not run. Only to them is a hand-over that is not confirmed within 15 seconds offered again (same ID, at most four times; at once when the poll's request was gone as the answer went out, which does not count as an offer), and a task none of those offers confirmed fails as not run. Older agents (before 1.26 they kept task IDs only in memory, before 1.19 not at all) might run a task offered again twice, so they are never offered one again: a hand-over they do not confirm within 150 seconds fails with its outcome unknown. Terminals are the exception: their confirmation is the one WebSocket Core accepts for them, so they are offered again to any agent. A running task whose agent sends no lease and no result for 150 seconds fails with its outcome unknown; the agent itself stops a task none of whose renewals got through for 90 seconds (a renewal may take what is left of that, and at least 30 seconds), so Core never gives up on a task its agent still runs. When Core gives up on an operation that changes the server with its outcome unknown, the same operation on that server waits until the agent reports on the first one, or 150 seconds. Such an operation may have run partly or fully: its error says so, and to check the server before running it again. The agent sends each result with its sequence number until Core takes it, backing off through a short outage: a 409 says an earlier attempt got through, a 410 that Core no longer has the task; it keeps up to 8 MiB of results per running task while the work goes on, and its lease runs until the final result is delivered. Every way a task ends gives its waiters an error with the reason, so no caller waits for the task's deadline (hours). A task queued for an agent wakes only that agent's polls. A database that does not answer in time while an agent request is being checked is answered 503 (try again), not 401.

## Resource syncs

`internal/modules/gitops` owns sync definitions, encrypted plans and resource ownership records in its own versioned migration. It reads TOML through the Git module's isolated `Tree` (one fetched commit, regular files only) and changes resources only through exported operations of the Git, Stacks and Containers modules, so their validation, encryption and audit rules apply unchanged. Plans are deterministic for a given set of commits and current configuration; apply re-fetches the reviewed commits and compares plan digests before changing anything. Steps run sequentially in dependency order. Each step leases its Compose project or container endpoint through Jobs (`job_leases`, serialized with job submission by a per-resource advisory transaction lock), so a long apply cannot overlap ordinary jobs on the resources it is changing. See [GITOPS.md](GITOPS.md).

## Host management

The hosts module reads engine details through the existing engine adapter. It sends opt-in host requests to agents as a `host` task (read-only, except the file changes of the files module; see [FILES.md](FILES.md)), gated by a per-environment switch in Core and the agent's `-host-root` flag. `internal/hostinfo` holds the agent-side readers and wire types, and confines file access with `os.Root`. See [HOSTS.md](HOSTS.md).

## Host/server monitoring

`internal/modules/monitoring` owns settings, per-server thresholds, collection status, samples and the alert log. Its collector starts with the other background workers. On each interval it sends a `stats` task to every agent environment, eight at a time. Each sample is stored with its threshold evaluation in one transaction. A partial unique index keeps one active alert per server and resource. History queries bucket samples with `date_bin`. `internal/hoststats` holds the agent-side `/proc` readers. See [MONITORING.md](MONITORING.md).
`internal/modules/webhooks` owns versioned triggers, encrypted secrets and delivery receipts. Public provider callbacks authenticate and match repository/branch, prepare existing module jobs, lock/recheck mutable state, and commit a receipt plus job atomically. Git adapters pin direct work to the event commit; Resource Sync apply retains exact reviewed-plan approval; Procedures use their established snapshot rules. Jobs migration 3 reconciles the independently merged version-2 parent/lease schemas. See [WEBHOOKS.md](WEBHOOKS.md).

## Actions

`internal/modules/actions` stores encrypted TypeScript scripts and runs them through a Jobs handler. Each run writes the script, a generated `wmi.js` runtime and an entry module to a temporary directory, then starts `deno run` with network, subprocess and scoped environment/file permissions. The process group is isolated so cancellation kills child commands. A per-run `wmia_` token, stored as a digest, is verified through an `auth.Module.RunTokens` hook. It is bound to the running job and deleted at completion. `internal/modules/api` generates the runtime route table and the editor's TypeScript declarations from the OpenAPI catalog. See [ACTIONS.md](ACTIONS.md).

`internal/sandbox` holds sandbox profiles shared by Core and `wmi-worker`: Deno permission flags, the bubblewrap command line for process sandboxes and the Docker HostConfig for container sandboxes. The actions module resolves a run's profile (the Action's own, else the instance default from the `scriptIsolation` setting, refusing unsandboxed runs when required) and applies it on each path: Deno on Core, container runtimes and Deno-in-a-container through the Docker API, and worker packages, which carry sandboxed commands in a separate field so workers that predate sandboxes fail closed. See [SCRIPT-ISOLATION.md](SCRIPT-ISOLATION.md).

## Command-line client

`cmd/wmi` is a thin entry point for `internal/cli`. Remote commands are plain HTTP API calls with a bearer key, so roles, versions, audits and session-only restrictions come from the server unchanged. `wmi call` and `wmi ops` use `api.Operations()`, the same bearer-callable catalog that names the Actions client methods. Queued work is followed by polling `GET /api/jobs/{id}`, which tolerates the bounded output tail. `wmi admin` uses `platform.DatabaseURL()`, shared with Core, for direct database recovery with the same locking, session revocation and audit records as the browser. See [CLI.md](CLI.md).

## Terminals

`internal/terminal` holds the session abstraction shared by Core and the agent: container exec over Docker's upgraded `exec/start` connection, host shells on a pseudo-terminal (Linux, `creack/pty`), and a WebSocket bridge with binary data frames and JSON control frames. `internal/modules/terminals` keeps sessions in Core memory with a 256 KiB scrollback, fans output out to attached viewers (dropping slow ones), serialises marker-delimited command execution, and reaps idle sessions. For agent-managed servers, `agents.Module.Terminal` queues a `terminal` task through the existing poll; the agent dials `GET /agent/v1/terminal/{task}` with a signed upgrade request, and the connection is handed to the waiting session. Terminal tasks bypass the agent's four operation slots. Browser and CLI viewers attach through `GET /api/terminals/{id}/attach`, which reuses the shared WebSocket origin rules in `platform.WebSocketOrigin`. See [TERMINALS.md](TERMINALS.md).

## Container registries

`internal/modules/registries` stores credentials (encrypted, or a path to a file on Core) with an optional environment scope, and resolves them when work runs: `EngineAuth` builds Docker's `X-Registry-Auth` for `containers.executePull`, the single path used by pulls, container create/replace, Procedures and Resource Syncs; `DockerConfig` builds a `config.json` that `stacks` writes into each Compose run's private `DOCKER_CONFIG`. Agent-managed servers receive the header through the existing Docker task (now forwarded by both sides) and the config inside the versioned Compose task, which legacy single-definition runs adopt only when credentials apply. Credentials never enter job payloads. Browsing uses the Registry HTTP API v2 token handshake, the Docker Hub API, or Amazon ECR with a built-in Signature Version 4 signer. See [REGISTRIES.md](REGISTRIES.md).

## Fleets

`internal/modules/fleets` owns environment groups (a SQL view resolves members from chosen environments and tag matches, with Edge groups restricted to agent endpoints), group access grants, encrypted group and device variables, fleet deployments, governance policies and Edge jobs in its own versioned migration. Fleet deployments render each target with `internal/params` (Compose-style interpolation) and change environments only through the Stacks module's exported `SaveDefinition` and `PrepareProcedure`, so encryption, audit and the Compose job lock apply unchanged. Executions are queued as the administrator who last saved the deployment or job, as Schedules do; operators with group access, schedules and reconciliation are checked first and named in the label. Enforcement hooks into Stacks (`Policy`, before the vulnerability gate) and Containers (the image gate); Registries ask for an environment's groups through a hook, so neither depends on Fleets. Edge jobs are `edge.job` executions that run a short-lived container through the Docker API (the agent transport for agents). A background loop starts due Edge job schedules (row-locked, once across replicas) and, every 5 minutes, reconciles Git-sourced deployments and refreshes policy reports. See [FLEETS.md](FLEETS.md).

## Application templates

`internal/modules/templates` stores custom and community templates, catalogs and deployments in its own migration; built-in templates are embedded JSON validated at startup. Rendering parses the definition with yaml.v3 and substitutes parameters inside scalar nodes before encoding it again, so values cannot change the document's structure. Compose deployments go through the Stacks module (`SaveDefinition`, `PrepareProcedure`); Kubernetes deployments are `template.kubernetes` executions that call the Kubernetes module's `Apply` and `Delete`, which find each kind's resource through API discovery and use server-side apply. Self-service requests are authorized through Fleets (group access, guardrails and enforced policies) and executed as the administrator who last saved the catalog. See [TEMPLATES.md](TEMPLATES.md).

`internal/modules/addons` is the Core add-on catalog: one embedded folder per add-on (`addon.json` and a `compose.yaml` with digest-pinned images), validated at startup. It resolves `addon:<id>` templates for the templates module, whose `DeployAddon` and `RemoveDeployment` install and uninstall them as application deployments; the generic template routes and catalogs cannot reach them. Status joins the deployment's execution with `stacks.Module.Health` over each server's container list. See [ADDONS.md](ADDONS.md).

## Image management

`internal/modules/containers/inventory.go` adds image endpoints beside the existing pull: listing joins `/images/json` with `/containers/json` usage, inspection and history pass through the engine, removal untags only references belonging to the image, and pruning runs as an `image.prune` job locked per engine. Update checks call `registries.RemoteDigest`, which `HEAD`s the tag's manifest (index and manifest media types) with a matching registry's credentials or anonymously, and compare the returned digest with the image's `RepoDigests`. See [IMAGES.md](IMAGES.md).

## GitOps automation

`internal/modules/automation` stores one policy per Git repository or Resource Sync and evaluates enabled policies every 30 seconds under a session advisory lock. Polling uses `git.RemoteHead` (`git ls-remote` with the same hardened environment as fetches); due work is prepared through the existing module entry points (`git.PrepareProcedure`, `gitops.PrepareAutomation`) and queued as the policy owner. Resource Syncs gained a `gitops.reconcile` job that plans at the branch head and applies through the shared `applyPlan` when anything differs. Change windows gate automatic runs and, through `webhooks.Module.Defer`, deploy/apply webhook deliveries, which are recorded as deferred and replayed by the automation. Git-only locks are a `platform.Guard` consulted by the stacks, containers and Git HTTP handlers, keyed like Resource Sync ownership. See [GITOPS-AUTOMATION.md](GITOPS-AUTOMATION.md).

## Client libraries and integrations

`api.NodeClient` and `api.RustClient` render client code from the route catalog and schemas that also produce the OpenAPI document (`cmd/clients` writes them). The clients add only transport, errors and job waiting. `integrations/terraform` is a separate Go module on the Terraform Plugin Framework. `integrations/ansible` is a collection whose modules share `module_utils/api.py`. `internal/migrate` converts Komodo resource TOML and the Portainer API into the Resource Sync document, which `gitops.Parse` validates in tests; `wmi import` writes it. See [CLIENTS.md](CLIENTS.md).

## Plugins

`internal/pluginkit` defines plugins without server dependencies, so Core and `wmi` share it: the manifest and its validation, deterministic `.wmip` bundles (gzipped tar, size and path limits), and ed25519-signed catalog indexes listing each bundle's manifest and SHA-256. `internal/modules/plugins` stores catalogs, staged uploads and installed plugins (bundle, manifest, digest, and the connection sealed by the vault). The official catalog is a preconfigured catalog row (fixed ID, address and public key compiled in, overridable through `WMI_OFFICIAL_CATALOG_URL` and `WMI_OFFICIAL_CATALOG_KEY`). The public wemanageit-plugins repository's CI publishes it to its GitLab package registry, and Core reads it anonymously; any catalog can also carry a read token, sent only to the catalog's host. An install is a `plugin.install` execution that refuses a bundle whose manifest digest differs from the one the administrator reviewed. Handler calls write the plugin's files to a temporary directory and run Deno with `--no-remote --no-npm`, read access to that directory only, network access only to the manifest's resolved egress hosts, and no environment; the call's input arrives as the first line on stdin and its JSON result on stdout. When a plugin declares API operations (API 2) or relays hosts through an agent, each call gets a `wmip_` token in `plugin_tokens`, acting as the calling administrator until the call ends: auth's `PluginTokens` hook admits it only for the declared operations and `POST /api/plugin-runtime/relay`, and Core's address joins the call's network access. Relayed hosts are left out of Deno's network access; the wrapper's `fetch` sends them to the relay, which runs an `http` agent task on the server chosen in the plugin's agent field (agents opt in with `-plugin-relay`). The web client draws a plugin's page from its manifest, so plugins never ship browser code. Plugin API 6 lets a plugin take part in Core itself: it can be enabled per automation workspace, and contribute to approvals, search, Inventory and compliance through the hooks those modules expose (see [Plugins inside Core](PLUGINS.md#plugins-inside-core-api-6)). See [PLUGINS.md](PLUGINS.md).

## Image updates

`internal/modules/updates` owns the settings, per-reference results (`image_update_status`), policies and events. `Run` claims a due run by moving `next_run` in one statement, then enqueues an `updates.check` execution as an active administrator. A check reads containers and images through `containers.Module`, asks `registries.Module.RemoteDigest` for each reference (four at a time, 20 seconds each), records results with their redeploy targets, and notifies the webhook once per new digest. For targets with a policy it enqueues `containers.Module.PrepareUpdate` (a `container.replace` with `Pull`) or `stacks.Module.PrepareUpdate` (a deploy with `ExecutionOptions.Pull` and the changed services) as the policy's owner, recording each queued digest set so it runs once. Procedures prepare checks through `updates.Module.PrepareProcedure`. See [IMAGE-UPDATES.md](IMAGE-UPDATES.md).

## Update proposals

`internal/modules/updatebot` raises pinned image versions ([Update proposals](UPDATE-PROPOSALS.md)). `internal/imageref` finds image references in Compose files, Dockerfiles, Kubernetes manifests and Helm values with their exact position, orders version tags, and replaces a reference without touching the rest of the file. A scan reads a source (a Git snapshot, a saved Stack or a Server's containers), looks versions up through `internal/modules/registries` (only saved hosts and the public list), groups what the policy allows and reconciles that with the open proposals: a proposal is opened, rewritten in place, superseded or left alone. `internal/modules/git` pushes branches with a lease on the bot's last commit, and opens, reads and merges requests; a merge names the commit it expects.

Applying is an execution. A Stack or container is saved, pulled and restarted through the same guarded path as Image Updates (`updates/guarded.go`), with its backup gate, health window, rollback and data decision. The loop `update-proposals` claims due sources in one statement, refreshes open requests, applies what a source allows by itself, and watches Stacks after a merge. The parent gives the module its engines, findings, freezes and monitors in `internal/server/updatebot.go`, so it imports none of those modules.

## Network inventory

`internal/modules/ipam` keeps the plan of the network ([Network Inventory](NETWORK-INVENTORY.md)). Its kinds of objects are a table in `model.go`: fields, references and the SQL that says which sites and networks an object belongs to. Lists, forms, search, permissions, deletion and import work from that table, so a new kind is one entry and one migration. Changes of one tenant follow one another behind an advisory lock, so two reservations never take the same address.

The twelve object tables are tenant-owned and open in tenants. Discovery (`discover.go`), DNS (`dns.go`) and their six tables are the platform's. The loop `ipam` asks agents with the `network-facts` task, reads cloud servers and the leases of plugins, and compares them with the plan in one function without a database (`judge`). `internal/server/ipam.go` connects the modules, so none imports another.

## Devices

`internal/modules/devices` manages the computers behind agents ([Devices](DEVICES.md)). It runs nothing itself: updates go through `internal/modules/hosts`, scripts through `actions` and their approvals, screens through `remote`. `internal/agentprotocol/device.go` is the command schema between Core and agents: typed commands with a version, no command lines. The agent's profile decides what a workstation refuses, by a list of what is allowed. `judge` (policies) and `next` (patch runs) hold the rules and take everything they need as arguments, so the tests cover them without a database.

## Supply chain

`internal/modules/supplychain` answers who signed the images that run, what they are built on and which licences they bring ([Supply Chain](SUPPLY-CHAIN.md)). `internal/signing` checks signatures, certificates, transparency log entries and attestations with the standard library, against the keys and authorities an administrator trusts; it makes no requests. What it checks comes through `registries.Module.Content`, which asks only saved hosts and the public list, limits sizes and compares content with its digest.

Component lists stay in the vulnerabilities module: one from a pipeline is saved as an SBOM there and linked to its image in `supply_documents`, so it is matched and indexed like any other. VEX statements become exceptions there, with the same second approval.

Deployment rules are asked in the image gate of Stacks and containers, after a pull and before anything restarts, next to the vulnerability gate. The loop `supply-chain` looks at the images that run every 15 minutes, checks signatures and base images that are due, and removes decisions after a year. `internal/server/supplychain.go` connects the modules, so none imports another.

## Image builds

`internal/imagebuild` runs one build with the docker CLI: an optional pre-build command, `docker buildx build` or `docker build` with BuildKit, and pushes. Secrets reach the CLI only through its environment. Core (`internal/modules/builds`) and the agent (`internal/agent/builds.go`) both use it. A run prepares the source on Core: `git.OpenTree` and `Tree.Archive` for a commit, an empty archive for an inline Dockerfile, or nothing for a host context. It then builds locally with `DOCKER_HOST` set to the engine, or calls `agents.Module.Build`, which reuses the checkout artifact transfer. Each run has its own job resource key, so a webhook can cancel the running build and queue the newest commit. See [BUILDS.md](BUILDS.md).

## Checkouts

`internal/modules/checkouts` stores checkouts (repository, server, scripts, sealed variables) and runs `checkout.pull`, `checkout.run` and `checkout.remove` executions. A pull opens the commit with `git.OpenTree` (bare, depth 1, no checkout) and writes `Tree.Archive` (`git archive`) to a temporary file. It then calls `agents.Module.Checkout`, which queues a `checkout` task with `Artifact` set; the agent downloads the file through the signed `artifact` operation, which only the task's own agent may use while the task is active. `internal/agent/checkouts.go` extracts through `os.Root` below `-checkouts`, keeps a manifest to remove files deleted upstream, and runs scripts with `sh -c`. Procedures get checkout targets from `procedures.Module.Targets`. See [CHECKOUTS.md](CHECKOUTS.md).

## Resource organization

`internal/modules/resources` owns `resource_metadata` (kind, ID, description, tags, links). Its catalog (`GET /api/resources`) is one SQL `UNION` across the resource tables joined to that metadata; environments keep tags in `environments.tags`. The browser's Resources page was replaced by Inventory, which reads and writes the same `resource_metadata` rows. The same query backs the paged catalog, the legacy search and update checks, and saving details deletes metadata whose resource is gone. The legacy search (used by `GET /api/search` only while the search index is empty) adds `stacks.Module.Services` (declared services parsed from decrypted definitions) and `containers.Module.List`, read concurrently under a four-second deadline. `containers.Paging` parses limit, offset, sort and order for the containers page and the catalog. The summary and the attention queue behind Overview read counts directly, with `agents.Module.Asleep` for asynchronous servers. Themes are generated: `web/scripts/themes.mjs` names colours in `styles.css` by role and writes `theme.css`, and `lib/theme.ts` sets `data-theme` and `data-contrast` on the root element. See [RESOURCES.md](RESOURCES.md).

## Connection methods

Environments carry a `kind` (`docker` or `kubernetes`); `containers.NewEngine` refuses clusters so every Docker feature fails clearly. `internal/modules/kubernetes` reads clusters directly (token or client certificate, verified TLS) or through `agents.Module.Kubernetes`, and supplies `environments.Module.KubernetesHealth`. Agents have a mode: standard agents hold the existing long poll; async agents post `checkin` with a snapshot of `agentprotocol.DockerSnapshot` or `KubernetesSnapshot` responses and a stats sample, sealed in `agents.snapshot`. While an async agent is not polling, `RoundTrip` and `Kubernetes` answer snapshot paths from it, `stream` fails fast for interactive requests (after setting `wake`) and lets executions (`jobs.Current`) queue, and `containers.NewEngine` calls `Await` inside executions so later requests run within their timeouts. A check-in that finds `wake` set keeps the agent long-polling until Core has been idle for two minutes, signalled by a `sleep` task: no execution waiting for it (`Await`) and no task queued or running on it, counted from the end of the last one or from its first poll after waking, whichever is later. An open long poll means awake; from the `sleep` task on the agent counts as asleep, so work queued then waits for its next check-in rather than a poll that will not come. Liveness uses each agent's interval; monitoring records async samples through `OnCheckin`. See [CONNECTIONS.md](CONNECTIONS.md).

## Database backups

`internal/backup` writes and restores snapshots of the connection's current schema without external tools. A dump reads `pg_catalog` for sequences, tables, constraints and non-constraint indexes. Index definitions have the schema prefix removed so a snapshot restores into any schema. It then streams each table with `COPY … TO STDOUT` inside one repeatable-read, read-only transaction, and writes a psql-compatible script ending with a summary line. Restore drops the schema's tables and sequences and replays the script in one transaction, feeding `COPY` blocks to `CopyFrom`. A missing summary rolls everything back. Schemas with objects the format does not cover (views, functions, triggers, types, generated columns, row-level security policies) are refused, apart from the functions and triggers Core installs again on every start (usernames, live changes, tenant quotas) and the tenant policies of the tables `internal/tenancy` registers (`backup.TenancyPolicies`), so modules keep derived values in Go instead (Docs sets a page's search vector when it writes the page). `TestSnapshotCoversSchema` (`internal/server`) builds the whole schema and fails, naming the object, when a module adds one. `internal/modules/backups` writes snapshots to `$DATA_DIR/backups` through a temporary file and rename, with a `.json` sidecar for listings. It runs them as `database.backup` executions (resource `database-backup`), applies retention, and creates the default Procedure and Schedule once (`backup_settings.default_procedure`). The CLI's direct restore and copy take the job worker's advisory lock (`:wmi.jobs.worker`), so they cannot run under a live Core. See [BACKUPS.md](BACKUPS.md).

## Uptime monitoring

`internal/probe` runs one check of a monitor type and has no server dependencies, so Core and (later) agents share it: HTTP with JSONata queries (jsonata-js in goja), proxies and authentication, network protocols written against the standard library and `x/net`, database and broker clients, the Chrome DevTools Protocol over a pipe for local Chromium or a WebSocket for remote browsers, and GameDig bundled into one module run by Deno with network access to the game server only. `internal/modules/uptime` stores monitors (settings in JSONB, secrets sealed by the vault), state, beats and minute/hour/day statistics without triggers or partitions, so database snapshots cover them. `Run` takes a session advisory lock (`:wmi.uptime.scheduler`) so one Core schedules; a timer heap dispatches due checks into bounded global, per-type and per-target pools, applies Uptime Kuma's retry and important-beat rules in memory, writes important beats and state at once and everything else in one-second batches (`COPY` into a temporary table), and adds each beat to in-memory statistics deltas flushed with upserts. Monitors of WeManageIt resources reach containers, stacks, servers, Kubernetes workloads and Swarm services through hooks the server wires (`internal/server/uptime.go`). Push is on the public mux at Kuma's path. See [STATUS.md](STATUS.md) and [the design](design/status-monitoring.md).

## Alerting

`internal/modules/alerts` owns Alerters (sealed destinations, rules), alerts (one open row per key, by a partial unique index) and deliveries. `Raise`, `Resolve` and `Notify` serialise on a per-key advisory lock and queue deliveries in the same transaction as the alert. A worker claims due deliveries with `FOR UPDATE SKIP LOCKED`, sends them and records retries with backoff. Sources: `monitoring.Module.OnAlert` reports threshold transitions after their transaction commits, `updates.Module.OnFound` reports new digests, and a poller reads environments, agent liveness, `containers.Module.List` and `stacks.Module.Health` once a minute. The poller keeps the last observed state per key in memory, so containers and stacks alert only on a change from a good state. See [ALERTS.md](ALERTS.md).

## Logs, inspection and commands

`containers.ReadLogs` asks Docker for timestamped lines (tail, since, until, stream), and `FormatLogs` merges, searches and renders them. Stack logs read each service container concurrently and merge them in time order. Access comes from `settings.Load` (`logsRole`, `inspectRole`, `maskEnvironment`) and is checked on every request. Inspections mask `Config.Env` values unless an administrator reveals them. `container.exec` executions create a Docker exec and stream the multiplexed `exec/start` response into the job output, then read the exit code. Additional `docker run` options are translated by a table of known flags into Config/HostConfig keys, stored in a label, and reset by key when removed on replacement. See [LOGS.md](LOGS.md) and [CONTAINERS.md](CONTAINERS.md).

## Vulnerabilities

`internal/vulnscan` holds scanner adapters behind one interface: Trivy, versioned as `trivy/1`. The adapter makes CycloneDX SBOMs offline from a docker save archive or a root filesystem, converts them to SPDX, and matches SBOMs with `trivy sbom --skip-db-update`. It reads Trivy's JSON into normalized findings, merged under their CVE when an advisory has several IDs, and reports coverage: supported, eosl or unsupported.

`internal/modules/vulnerabilities` stores SBOMs in `vuln_artifacts`, keyed by kind and identity (image ID and platform, server ID, or content hash) and gzip-compressed. It links them to containers, images and servers in `vuln_links`, which each scan replaces. Each match is recorded in `vuln_scans` with the scanner, adapter and database.

A scan merges the report into `vuln_findings` (unique per SBOM, advisory, package and version) in one transaction with events in `vuln_events`: detected, changed, resolved (only when the scan's coverage is not unsupported), reopened, disputed. Uncertainty is computed from the status, identifier, severity and coverage. Image SBOMs come from `GET /images/{id}/get` through any engine. Host SBOMs come from the agent's `packages` task, a tar of package databases read through `os.Root` under `-host-root`.

A watcher compares each Docker server's image IDs with its links every five minutes. The jobs module's new `Finished` hook wakes it after image-changing executions. It queues scans as the first active administrator, and database refreshes when the database is due.

Governance is the module's second schema version:

- **Priorities:** `prioritize` is a pure function of the finding's signals. Those are severity and CVSS; KEV and EPSS from `vuln_intel`, which `CopyFrom` loads from the feeds; exposure from `vuln_links` (running, published ports); and the policy's server criticality. `reprioritize` stores the score, bucket, rationale and automatic due date after scans, feed updates and policy changes.
- **Exceptions:** `applyExceptions` links findings to approved acceptances and suppressions whose snapshot still matches, records the changes as events, and expires exceptions. It runs after the same events and in the watcher.
- **Gates:** `GateCompose`, `GateImage` and `GateBuild` are hooks of the stacks, containers and builds modules (Compose's new `pull` and `images` actions provide a deployment's images). They make and scan SBOMs, prioritize as running on the target, apply gate exceptions, and record `vuln_gate_decisions` and audit rows.
- **Plans:** `generatePlan` groups open findings by SBOM into steps, looking up newer scanned images of the same repository and saved builds.

Remediation is the third schema version (`remediation.go`, `reports.go`, `ai.go`, `access.go`, `retention.go`):

- **Runs:** `vuln_runs` holds each run of a reviewed plan, scheduled or queued as a `vulnerability.remediate` execution. `executeRemediation` runs a canary step, then batches, up to the failure limit. Each step asks hooks the server wires from other modules: `Backup` (backup policies' `Recent`, which can run them first), `Redeploy` (the containers and stacks modules' redeploys), `RunBuild`, `OSUpdate` (the agent's `os-update` task) and `Procedure`. It records container states before and after, waits for health, and rolls image steps back by tagging the previous image IDs and redeploying without pulling, with the gate bypassed (`WithoutGate`). It then rescans with `scanEnvironment` and `verify` marks findings verified with events.
- **Windows:** `window` evaluates the policy's maintenance windows in their timezones, across midnight; the watcher starts scheduled runs when one opens.
- **Reports:** `buildReport` computes freshness, risk and readiness (from the backup policies' tables when present) and a table, rendered as JSON, CSV or Markdown. `Notify` sends them through the alerts module as one-time `vulnerability_report` events; `vuln_reports` lists them.
- **AI drafts:** `evidence` builds a JSON document from an allowlist of fields, with `redact` applied; `vulnerability.ai` executions post it to the Messages API and store the result in `vuln_drafts` for review. The API key is sealed in `vuln_settings`.
- **Access:** `scopeOf` reads a user's servers from the policy, and `artifactClause` limits queries to SBOMs linked to them.
- **Retention:** `prune` deletes old rows at most daily, from the watcher.

## Action runtimes

`internal/modules/actions/runtimes.go` lists the runtimes: Deno, SQL, and container runtimes with an image, a script file name and a command. Actions store `runtime` and `settings` (JSONB), and runs snapshot both. `execute` dispatches each run:

- **Deno:** unchanged, on Core.
- **SQL** (`sql.go`): on Core. pgx (the simple protocol for several statements), `database/sql` with the pure-Go MySQL, SQL Server and Oracle drivers, BigQuery's `jobs.query` REST API with service-account OAuth, and Snowflake's SQL API with a key-pair JWT signed by go-jose.
- **Containers** (`container.go`): through `containers.Engine`, built by a hook the server wires to any Docker environment, including agents. Images are pulled through the containers module's `Pull`, so registry credentials apply. A run creates a container with the runtime's entrypoint, copies a tar of `/work` into it, starts it, streams the multiplexed logs into the job output, reads the exit status from `/wait`, and always removes the container.

The run token and the shared-value bindings are resolved when the run starts.

## Action inputs, drafts and results

- **Inputs** (`schema.go`, `infer.go`): `actions.schema` holds a JSON Schema subset. `Infer` reads `main` parameters per language with a small scanner (brackets, strings and defaults; no full parsers). `Merge` keeps customisations by parameter name. Saving, drafts and `POST /api/actions/infer` all go through `InferSchema`. `runPayload` fills defaults and validates arguments before a job is queued. Secret inputs carry a Shared configuration name in the job payload; `inputs()` swaps in the value when the run starts.
- **Invocation** (`invoke.go`): `entry` adds a per-language wrapper next to the script. The wrapper imports or loads the script, calls `main` with the inputs in `WMI_ORDER` order (when `WMI_MAIN` is 1), and writes the return value to `WMI_RESULT`. Bash, POSIX Shell and Nushell get positional arguments, and PowerShell gets named parameters. Containers return `/work/result.json` through the archive API before removal. Deno writes it to the run directory. SQL returns its last result set.
- **Results** are stored in `action_results` (one row per job, `json` so key order survives, cascade-deleted with the job), with whether the run was a draft test and which version it ran.
- **Drafts and versions:** a draft is one sealed `actions.draft` JSON per Action, with the version it started from. Deploying checks both the expected version and that base, then copies the draft into the row, bumps `version` and appends to `action_versions`. `PUT /api/actions/{id}` deploys directly. Co-editing's `Saved` notice says whether a save was a draft.
- **Callers:** Procedures' `PrepareAction` hook is wired to `PrepareRun`, and `call` enqueues and polls the job.

## Action dependencies

- **Manifests** (`deps.go`): `manifestFor` reads a script's imports per ecosystem with regular expressions and standard-library lists taken from the interpreters. It applies the workspace's default set or the requirements block, and names the result by a key: a hash of the installer, image, requirements and registry fingerprint. Shared modules (`shared.go`) are other Actions of the same language in the workspace, found by the module names a script imports, read from their deployed scripts and snapshotted into the run payload.
- **Installers** (`installers.go`): each installer is data: a tool image, a resolve and an install shell script working on `$WORK`, `$DEPS` and `$CACHE`, the lockfiles, and the environment runs need. `manifestFiles` writes the manifest (requirements.in, package.json, composer.json, Gemfile, go.mod, Cargo.toml, packages.txt, modules.txt, requirements.yml) and the registry configuration (environment variables, .npmrc, .netrc, nuget.config, .cargo/config.toml).
- **Locks** (`depsrun.go`): `action_locks` holds one lock per manifest key; the first stored wins, so concurrent resolves agree. `action.lock` executions resolve ahead of runs (queued by deploys), and runs resolve when they find none. Container runtimes resolve and install through `runTool`: a short-lived container with the files copied in, its output streamed, files read back through the archive API, and always removed. Deno resolves with `deno cache` on an entry that imports only the external specifiers, and runs with `--lock --frozen` and an import map for bare names.
- **Caches:** a volume per lock key, image and server (`wmi-deps-<key>`) is filled by an install container under a per-server, per-key PostgreSQL advisory lock and recorded in `action_dep_caches`; runs mount it at `/deps`. With S3 (`internal/s3`, Signature Version 4 with unsigned payloads), the install container's `/deps` is archived to a temporary file and uploaded, and other servers restore it into a new volume through a container that never starts. Pruning removes volumes unused past the retention when a server installs.
- **Codebases** (`codebase.go`): content-addressed, sealed with the vault under `DATA_DIR/actions/codebases`, recorded in `action_codebases` with their top-level names (which inference treats as local modules), and unpacked into `/work` or Deno's run directory before the generated files.

## Flows

`internal/modules/flows` stores OpenFlow definitions, sealed with the vault, in `flows`, with runs in `flow_runs` and cached step results in `flow_step_cache`.

- **Accepting a run** (`plan`): the definition is checked, the inputs are applied to its schema, and every script and Action step is snapshotted through the actions module (`SnapshotScript`, `SnapshotAction`, with their dependencies and shared modules). Subflows are loaded recursively, with cycles refused. The plan is the `flow.run` job's encrypted payload.
- **Running** (`engine.go`): the coordinator walks the plan. Script steps become `action.run` child executions through `jobs.EnqueueChild`, each with its own `flow-step:` resource and an optional timeout, and the coordinator polls them and reads their results from `action_results`. Loops, branches, subflows, retries, sleeps, caching, mocks, skip and stop conditions, early return and the failure handler run in the coordinator. Parallel iterations and branches run in goroutines, bounded by their parallelism.
- **Expressions:** JavaScript, evaluated by goja (`github.com/dop251/goja`) with JSON-copied variables and a one-second interrupt.
- **Progress:** step records are written to `flow_runs.steps` as the run goes.
- **Coordinators:** `jobs.Coordinators` lists `procedure.run` and `flow.run`. Each kind claims up to four slots outside the worker limit, and only coordinators may own children.
- **Workspaces and Schedules:** the workspaces module treats `flow` as an item kind, so it appears in the catalog, search, folders, trash and moves, and adds the Flow constraints in its second migration. Schedules have `procedure_id` or `flow_id` (version 3 of their migration), and webhooks have a `flow.run` action. Both prepare runs through `PrepareSchedule`.

## Durable workflows

`internal/modules/actions/workflow.go` runs Actions whose scripts import the workflow helpers (`sdk/workflow.ts` and `sdk/wmi_workflow.py`, embedded and written beside the script).

- **Starting** (`startWorkflow`): the Action is snapshotted and sealed into `workflow_runs`, and the first replay is queued.
- **Replays:** each replay is an `action.run` execution in orchestrate mode, with the recorded calls in `workflow-state.json`. The SDK returns recorded results and registers the first new calls. It then writes `workflow.json` (requests, `step()` results, or the final result) and exits. The output is stored in `workflow_outputs`.
- **Calls:** tasks are `action.run` executions in task mode with resource `workflow-task:<run>:<seq>`. Action calls are prepared with `PrepareStep`, and Flow calls through the flows module's `PrepareCall`. Each call is a row in `workflow_tasks`.
- **Driver** (`RunWorkflows`, started by `cmd/server`): every second it advances runs. It reads finished replays and calls, wakes sleeps that are due, and queues the next replay (resource `action:<id>`, retried when busy). Runs hold no worker between replays.
- **Determinism:** the SDK refuses a replay whose calls differ from the recorded ones. Flow steps and Procedures refuse workflow Actions.

## Apps

`internal/appbuild` builds apps for Core and the CLI:
- it installs `package.json` with `deno install`, using Deno's hoisted `node_modules/.deno/node_modules` as an esbuild node path;
- it compiles `.svelte` files with the app's own Svelte (a short script run by Deno or Node);
- it bundles with esbuild's Go API, serving the generated `wmi` client module from a plugin;
- it rewrites `index.html` to the bundle.

`internal/modules/apps`:
- **Storage:** sealed sources in `apps`, builds in `app_builds` (sealed backend snapshots, kept without a foreign key so restored apps keep their deployed build), and their files in `app_build_files`.
- **Builds:** `app.build` executions (resource `app:<id>`) run in a temporary directory and snapshot backends with `actions.SnapshotScript`.
- **Backend calls:** `/app-api` checks access (workspace role, or anonymous when allowed) with optional sign-in. Calls run `actions.PrepareStep` executions as the publisher or the viewer and wait for the result.
- **Tables:** operations compile to parameterized SQL against connections from shared secrets.
- **Files:** `/app-files` serves build files with a sandbox CSP that names Core's origin, and CORS for the opaque origin.
- **The page around an app:** the SPA's `AppHost` holds the sandboxed frame and relays its messages.

## Approvals

`internal/modules/approvals` stores approvals in `approvals` (one per run and key, unique), and each run's resume secret, sealed, in `approval_secrets`. Resume tokens are HMAC-SHA256 of the key with the run's secret, so workflows (`approvalUrls`) and Flows (`resume_urls`) build their links before they wait. Permissions use workspace roles and `workspace_groups`. Nothing is notified: waiting runs poll.

- **Workflows:** an `approval` request opens an approval and a `waiting` call; the driver finishes the call once the approval is answered or expires.
- **Flows:** a step with `suspend` opens an approval after it runs. Until it is answered, the engine unwinds with `errSuspended` (parallel branches finish first), saves the step records, marks the run `waiting` and stores its sealed plan in `flow_runs.plan`; the execution succeeds. `RunResumes` (started by `cmd/server`) queues a `flow.run` execution with `RunID` once nothing waits (resource `flow-resume:<run>`) and records it as `current_job`. The resumed engine reloads the records and reuses every finished step by path. Run state is `flow_runs.state` when set, else the current execution's.

## Schedules of Actions

Schedules (version 4) add `action_id`, `args`, `kind` (`cron` or `once`), `run_at`, `is_primary` (one per target), `check_action_id`, `poll_state`, handlers and `failures`; occurrences add `jobs`, `refs`, `check_job`, `followed`, `run_state` and `handler_job`. The workspaces module (version 4) adds the Action foreign keys.

- Targets are prepared through `PrepareAction` and `PrepareFlow` hooks, which return a starter that enqueues in the occurrence's transaction. Durable workflow Actions start workflow runs there.
- `Tick` then follows open occurrences (`followUp`). A finished check starts its runs, and finished runs (followed by reference: `job:`, `flow:` or `workflow:`, through the server's `followRun`) settle the occurrence and start the error or recovery handler.

## HTTP routes

`internal/modules/routes` stores routes (`http_routes`, unique per method and lower-cased path), static files (`http_route_files`) and webhook tokens (`webhook_tokens`, SHA-256 digests with scopes).

- `/r/` on the public mux matches routes, authenticates (tokens, HMAC with the sealed secret, or `auth.Protect` for users), maps the request and starts runs with unique resources through the same starters as Schedules.
- Sync routes and `/wait` endpoints poll `runOutcome`. Streams poll the execution's output, Flow step records and the outcome, and write server-sent events.
- Static files are served with a sandbox CSP.

## Automation workspaces

`internal/modules/workspaces` adds `workspaces`, `workspace_members`, `workspace_invitations`, `workspace_folders` and `workspace_trash`. The default workspace has a fixed ID (`DefaultID`).

**Item tables.** Actions, Flows, Procedures and Schedules add `workspace_id` (defaulting to the default workspace) and `folder_id` in their own migrations, so they still work without this module (as in their own tests). This module then adds the foreign keys and replaces the global name constraints with per-workspace unique indexes. It must start after those modules. There are no triggers or functions, which Core database snapshots do not cover; handlers set `updated_at`.

**Access.** `accessTo` resolves a role per request: `owner` for administrators, otherwise the membership. A workspace you are not a member of is not found. Reads are open to members. Organizing (members, invitations, settings, folders, filing) needs `Manage`, and changing items needs `Items` (administrators), because jobs, workers and Action tokens only accept administrators.

**Catalog.** The catalog is one `UNION ALL` over the kinds in `kinds`, joined with folders, `resource_metadata` tags and each item's latest job (for Schedules, through `schedule_occurrences`). Search decrypts Action scripts and Flow definitions in Go and matches line by line.

**Trash.** `Trash(ctx, tx, kind, id, actor)` is a hook the item modules call inside their delete transaction. It snapshots the row with `to_jsonb`, along with its `resource_metadata` row, which the resources module forgets for missing items. Restore rebuilds the row with `jsonb_populate_record`, drops a vanished folder and disables Schedules. `expire` applies each workspace's retention hourly and when the trash is read.

**Co-editing.** A hub of rooms keyed `action:<id>` relays binary Yjs updates and awareness between administrators. It keeps the update log so late joiners converge, and asks a client for a snapshot after 2000 updates or 4 MiB. The Actions module calls `Saved` and `Deleted` to announce versions and deletion. The browser binds Yjs to Monaco with y-monaco, and Vite aliases `monaco-editor` to the editor core.

## Backup policies

`internal/modules/backuppolicies` stores repositories and policies, with passwords, backend credentials and variables sealed in the vault. A policy with a schedule owns a Procedure (one `backup.run` step) and a Schedule, kept in step in the same transaction as the policy, so runs use the existing scheduler, missed-run policy and occurrence history. A `backup.run` execution builds an `agentprotocol.Backup` task with the repositories' secrets and sends it through `agents.Module.Backup`. Backup tasks may run 24 hours instead of 2. The agent (`internal/agent/backup.go`, enabled by `-backups`) works in five steps:

1. It resolves the sources, listing Docker volumes through the socket when the run starts.
2. It runs pre hooks with only the policy's variables.
3. It opens or creates each repository (`restic cat config`: exit 10 creates it, 12 is a wrong password).
4. It runs `restic backup --json` per source and repository. A command source streams one run of the command into a `restic backup --stdin` per repository; on failure restic's input is held open while it is stopped, so no copy keeps a partial dump.
5. It runs post hooks with the outcome so far.

Output passes through a line-based redactor of every secret value. The run ends with a `BackupResult` line that Core takes out of the output and stores in `backup_runs` with the volumes found, compared with the previous run. See [BACKUP-POLICIES.md](BACKUP-POLICIES.md).

## Moves

`internal/modules/moves` plans and runs `workload.move` executions. The plan reads both engines: the source's containers (by Compose project label or name) and their inspections, mounts, networks and port bindings, plus the destination's containers, volumes and networks for conflicts. The execution stops the source, creates external networks and named volumes on the destination, and switches the saved record. It then creates the workload without starting it: stacks through `jobs.Module.RunNow` with the `compose.create` action (`up --no-start`), Git deployments through `git.Module.Compose` on the last snapshot, and containers from their inspected `Config` and `HostConfig` without runtime addresses. Each mount is copied with `GET /containers/{id}/archive` on the source and `PUT …/archive?copyUIDGID=1` into the matching created container. That is direct for socket and TLS engines; for agents it goes through a temporary file that `agents.Module.Upload` sends as the Docker task's artifact. The agent streams the downloaded artifact as the request body. Then it starts the workload, polls container state and health, and retires the source. Undo steps recorded along the way run in reverse on failure.

## Imports

`internal/migrate` reads a source into an `Inventory`, WeManageIt's view of what the source has. For Komodo it parses resource TOML (from `ExportAllResourcesToToml` over `POST /read` with `X-Api-Key`/`X-Api-Secret`, or uploaded files) and adds accounts, users, running state, networks and volumes from read requests. For Portainer it uses the REST API with `X-API-Key` and the Docker proxy under `/api/endpoints/{id}/docker`. `internal/modules/imports` stores the inventory sealed in the vault, with the server mapping and per-item results. Each read of an import recomputes the plan against current state: database names per resource type, plus each mapped environment's containers, networks, volumes and Compose projects. `import.apply` executions create items in dependency order by calling Core's own API router in-process, with `platform.WithUser` set to the importing administrator. Two operations cannot go through the API from an execution, so they use exported hooks: `containers.Module.CreateNow`, because container creation is otherwise a queued job that serializes per engine, and `auth.Module.ImportUser`, which creates disabled accounts after the apply request passed the recent sign-in check. See [IMPORT.md](IMPORT.md).

## TLS and environment restrictions

`internal/modules/certificates` owns `core_tls`: one row with the served certificate chain, its key and the local certificate authority's key, both sealed by the vault. `cmd/server` serves HTTPS unless `TLS=off`, calls `Start`, and serves with `TLSConfig`, whose `GetCertificate` returns, in order, an ACME certificate for the name, an on-demand certificate from the local authority for a DNS name the generated one does not cover, or the in-memory certificate (re-reading changed certificate files at most every 30 seconds), so uploads, generation and renewals apply to new connections without a restart. `server.Sniff` serves HTTPS and plain HTTP on one listener by the first byte; `server.PlainHTTP` serves loopback and proxy-terminated requests and redirects the rest, and `HSTSFor` adds HSTS only with a publicly trusted certificate. ACME (`acme.go`) wraps `x/crypto/acme/autocert` with a sealed PostgreSQL cache (`core_acme_cache`), settings in `core_acme`, and a background request loop with backoff, answering tls-alpn-01 in `TLSConfig` and http-01 through `ACMEHTTP`. `GetConfigForClient` asks handshakes that offer the agent ALPN name for a client certificate against `ClientCAs` (the agents module's authority). A loopback-only plain listener (`server.LoopbackOnly`) serves health checks and Actions, and `server.RedirectHTTPS` the optional redirect. `Run` renews generated certificates within 30 days of expiry, and `Expiry` feeds the attention queue. `server.CheckCallback` refuses an `ACTIONS_API_URL` whose scheme does not match the listener it names.

`internal/modules/encryption` builds the encryption status from the certificates module (served certificate, plain-HTTP counters from `Observe`), `agents.transport` and `workers.transport` (set from each request by `agents.Transport` and `platform.RequestTransport`), `platform.DatabaseTransport` (`pg_stat_ssl`), the callback and public URLs, and the audit, alerter and plugin destinations it opens with the vault. `resources` adds one attention item while any path is plain. See [design/encryption-in-transit.md](design/encryption-in-transit.md).

Environment restrictions are `environments.Security`, stored in `environments.security` (JSONB) and loaded by every `Get`, so job payload snapshots carry them. `containers.NewEngine` copies them into the `Engine`, whose `Call` checks every `POST /containers/create` body (`CheckContainer`) and exec (`CheckTerminal`) before it reaches Docker; the container editor checks first to answer 403. Compose deployments run `CheckCompose` over each file with variables interpolated, before the vulnerability gate and before Compose runs. See [TLS.md](TLS.md).

## Builders

`internal/modules/builders` owns `builders`, `builder_leases` and `builder_instances`. Builds and checkouts gained a nullable `builder_id` beside `environment_id` (exactly one is set) in their second migrations, and call `Acquire` when they run, then `Release`. For server pools, `take` runs under a per-Builder advisory transaction lock: it deletes leases whose execution is no longer pending or running, then leases the online server with the fewest leases (oldest last use breaking ties) below the slot limit; otherwise the run polls. For AWS, `launch` records the instance under the same lock and the instance limit, issues a one-use onboarding key through `agents.Module.IssueKey`, calls `RunInstances` (Query API, signed by `internal/awssig`, shared with ECR) with a first-boot script that starts the agent container, and waits for an environment with the instance's name to come online. Release revokes the key, `agents.Module.Forget`s the server and calls `TerminateInstances`; `Run` reaps instances and leases whose execution ended every minute. Checkout operations on a Builder get a per-run job resource so they spread, and Git webhooks gained a `checkout.pull` action. See [BUILDERS.md](BUILDERS.md).

## Docker, Podman and Azure containers

`containers.NewEngine` records the engine's product from `/version` (a component named Podman makes it Podman) on the `Engine`, which health reports and image builds read: on Podman, `imagebuild.Spec.Legacy` runs `docker build` with BuildKit off. Local sockets are limited to Docker's and Podman's rootful and rootless paths (`environments.LocalSocket`). Kill is a lifecycle action with an optional signal; `containers/stats.go` reads full stats samples, one container or all running ones eight at a time; `duplicate.go` copies an inspection's Config and HostConfig like replacements do, without Compose labels, hostname, addresses or (unless kept) port bindings, and queues it as `container.create`.

Git deployments with `repositoryFiles` archive the whole commit (`git.deployTree`) and call `stacks.ExecuteTree`. The execution carries the archive path: on Core's local engine, `stacks.materialize` syncs it into `ProjectsDir` with `internal/treesync` (shared with agent checkouts: in-place rewrites, removal of files the previous manifest listed, os.Root confinement) and runs Compose there; on agents, `agents.Module.ComposeTree` sends a `compose-tree` task with the archive as its artifact, and the agent does the same under `-projects`. Git Stacks (`source: "git"` on a Stack) reuse this path: Core fetches the commit with the repository's credentials, runs the Stack's policy and vulnerability gates, and sends the tar to the agent as a signed `compose-tree-v2` task (or materializes it under `$DATA_DIR/projects` for Core's local engine), where the env file is written and Compose runs in the run directory. A Git Stack with a working directory (adopted from another tool, `Configuration.WorkingDirectory`) is written into that directory instead, only below the Server's stack directories (`StackDirs`, `WMI_STACK_DIRS` or the agent's `-stack-dirs`), rewriting tracked files in place and keeping every untracked file ([Adopted Stacks](STACKS.md#adopted-stacks-and-their-working-directory)). See [Git Stacks](STACKS.md#git-stacks).

`internal/modules/aci` keeps `aci_connections` (service principal, sealed secret) and calls the Resource Manager REST API with an `oauth2/clientcredentials` client per request; groups are not stored. See [PODMAN.md](PODMAN.md) and [AZURE-CONTAINERS.md](AZURE-CONTAINERS.md).

## Audit trail

`internal/modules/audit` owns the trail's settings, destinations and chain; the `audit` table itself stays in the platform schema, so every module keeps writing entries (`platform.Audit` after the fact, `platform.AuditTx` inside the change's transaction with redacted before/after values, or plain INSERTs). Two middleware layers record requests: `Inner`, between authentication and the route mux, writes a `started` entry before any operation that can change something (and refuses the request with 503 if it cannot), and `Outer`, around the whole application, completes it with the response status and records 401 and 403 responses nothing else recorded, rate-limited per address. `platform.TrackAudit` lets `Outer` see that a handler already recorded its own refusal. A background loop seals finished entries in commit order under an advisory lock (sequence number plus an HMAC-SHA-256 digest over the previous digest, keyed by `Vault.Derive("audit-chain")`), forwards sealed entries and service logs to syslog and HTTP destinations with per-destination cursors, and prunes past retention once every destination has them, moving the chain's anchor. See [AUDIT.md](AUDIT.md).

## Permissions and roles

Groups, resource permissions, rights, role templates and super administrators live in the auth module (`permissions.go`, `groups.go`, `authorize.go`; tables `iam_*`). `Protect` wraps every authenticated route in `authorize`, which finds the request's operation in the API catalog, classifies the resource it acts on from the path template (servers by `/api/environments/{id}`, stacks, builds, repositories, checkouts, Procedures, registries, backup policies, and terminals through `terminals.Module.Lookup`), and compares the person's effective level (direct, group, Everyone and role-template grants, regular expressions matched against the resource's name) with what the operation needs. A permitted request whose role is too low runs with the role the catalog says it needs, marked by `platform.Delegation`; the audit trail records it and `jobs.EnqueueTx` stores its grant, which `jobs.Module.Permitted` re-checks through `auth.Module.Permits` when the execution starts. List responses are buffered and filtered by the items' IDs. Modules keep their own role checks unchanged. Group roles are materialized into `users.role` with `role_source group:<id>`, so jobs, API-key caps and every SQL role check see them. See [PERMISSIONS.md](PERMISSIONS.md).

Service accounts are rows in `users` with `kind='service'` and an empty password hash, so every sign-in path refuses them; their keys are ordinary `auth_api_keys` with `created_by`, `source` and `rotated_from`. `protectAPI` sends bearer values shaped like JWTs to `verifyJWT` (`federation.go`), which looks up enabled issuers by the unverified `iss`, verifies with go-jose against cached or static key sets, validates issuer, audience, lifetime and revocations, and maps the first matching rule to its service account. `POST /api/auth/federation/token` records each exchanged `jti` in `auth_jwt_used` and issues a key with assurance `workload`, which the factor policy does not apply to.

SCIM (`scim.go`) is served at `/scim/v2` on the public mux and authenticates each request by its connector's `wmis_` token digest. Users are ordinary accounts tracked in `auth_scim_users` (connector, account, externalId, last active state); groups are `iam_groups` with `source scim:<connector>`. Deprovisioning calls `offboardOne` or suspends, and membership changes call `recomputeGroupRole`, so SCIM changes access exactly as an administrator would. `providerCallback` asks `scimMatch` before provisioning a new account, linking an unlinked SCIM account whose externalId equals the connector's identity claim.

SAML providers (`saml.go`) are `auth_providers` rows of kind `saml` whose sealed secret holds the service provider key and certificate and the identity provider metadata. `startSAML` stores the AuthnRequest ID as the flow's nonce; `samlACS` validates with `crewjam/saml` `ServiceProvider.ParseResponse`, records the assertion ID in `auth_saml_assertions`, and stores the result as a `saml-result` challenge; `samlFinish` checks the browser's `wmi_oauth` cookie and hands the subject and attributes to `completeSSO`, the post-authentication path OIDC uses.

## Infrastructure overview

`GET /api/infrastructure/overview` (the monitoring module, `overview.go`) returns every Server the caller may read with its latest usage and agent, counts, and the attention items for servers, containers, stacks, Swarms, image updates and failed deployments, each with the open incident its alert belongs to. Each request marks the overview as watched (`monitoring_settings.live_until`, written at most every five seconds per Core), and while it is watched the active Core samples Servers at the live interval instead of the configured one; the page polls twice per live interval while its tab is visible. See [Monitoring](MONITORING.md).

## Inventory and service map

`internal/modules/inventory` is a projection, not a copy: each module stays the owner of its data and is read through a `Source`, and plugins report assets through the same path. Only what no module has is stored here: attributes (owner group, project, criticality, stage, hardware overrides), manual assets and manual edges, change history and saved views. Edges are typed (`runs-on`, `part-of`, `depends-on`, `routes-to`, `backed-up-by`, `monitored-by`, `stores-on`, `provisions`); assets seen by several sources are correlated rather than duplicated. Collection fingerprints each asset and records history only for real changes. Modules register their disruptive routes with `RegisterOperation`, so confirmations can show the impact (blast radius) of an operation from the graph. Tags, descriptions and links stay in `resource_metadata`. Backstage `catalog-info.yaml` files are imported read-only. See [INVENTORY.md](INVENTORY.md).

## Search

`internal/modules/search` keeps one index of every entity the other modules and plugins register, plus full-text search over records (audit trail, alerts, incidents), sealed execution output and logs. Changes are queued with `Touch` in the writer's transaction, and changes to who may see a document are applied at once with `Sync`, so visibility never waits for the indexer. Every query runs as the caller and applies their scope in SQL before ranking, counting and paging, so nothing they cannot open shows in a result, count, facet or suggestion. Logs come from the Observe log store when it is present, otherwise from Core's service logs. The query language is parsed in `internal/search/query`; `cmd/searchbench` measures the index. See [SEARCH.md](SEARCH.md).

## Incidents and on-call

`internal/modules/incidents` adds ownership, paging and review on top of alerts, which stay the signal store. The alerts module's `OnChange` hook (`QueueAlert`) records each change in the alert's own transaction; rules then run in the background (`ProcessSignals`, shared between Cores), so a slow rule never blocks an alert. Other sources (failed executions, vulnerability and compliance findings, inbound integrations, agents and manual reports) queue signals the same way. A background loop runs due escalations, lapsed acknowledgements and due pages, retrying a page as alert deliveries are retried and reaching people through the alerts module's destination kinds. On-call schedules are layers of rotations with restrictions and overrides. Routing and visibility use the Inventory asset's owner group, stage and project. See [INCIDENTS.md](INCIDENTS.md).

## Compliance and drift

`internal/modules/compliance` scores servers, containers, clusters and TLS endpoints against benchmark catalogs and CEL policies. Facts come from agents (`agents.Module.Facts`), cluster connections, and, on agents started with `-compliance-tools`, Lynis, OpenSCAP or kube-bench. A loop scans each asset on its assignments (read-only daily scans are created once) and soon after its configuration changes (`MarkDue`, coalesced to about five minutes). Drift detectors compare desired with running state and turn differences into findings. Admission policies are evaluated before deploys and can warn, hold the change for approval (valid for a limited time, on that environment only) or block it. Waivers, reviewed remediation plans and reports complete it. See [COMPLIANCE.md](COMPLIANCE.md).

## Observability

`internal/modules/observability` is the Observe area's backend over `internal/telemetry`: `pgstore` keeps WeManageIt's own metrics, logs and traces in a separate Postgres schema (`<schema>_telemetry`), so Core's database snapshots stay small and telemetry has its own retention; Core add-ons (VictoriaMetrics, VictoriaLogs, VictoriaTraces) can take over storage. `query` runs PromQL and LogQL (`promql`, `logql`) over the store, and `sources` reads external data sources (Prometheus, Loki, Graphite, Tempo, Jaeger, Zipkin, Elasticsearch, InfluxDB, CloudWatch, Azure Monitor, Google Cloud Monitoring, Zabbix, SQL databases including SQL Server, ClickHouse and SQLite files, CSV files, Google Sheets and JSON APIs). Ingestion accepts agent check-ins, OpenTelemetry, Prometheus scrapes and remote write, with bearer tokens per signal and body limits before and after decompression. Rule groups are evaluated on the active Core with Grafana's instance states; transitions into and out of firing call `alerts.Raise` and `alerts.Resolve`, so Alerters and incidents see them like any other alert. Silences, SLOs, correlations, annotations, snapshots and Grafana dashboard import are in the same module. Core's own traces and service logs can also go to an OpenTelemetry collector (`internal/modules/opentelemetry`, `internal/tracing`). Continuous profiles are read from the Pyroscope add-on, fed by the Alloy Profiler add-on (`profiles.go`). See [OBSERVABILITY.md](OBSERVABILITY.md).

## Cost

`internal/modules/costs` is the Cost view: what Servers, Stacks, environments, tags and providers cost, with month to date, forecast and trend, budgets that raise alerts through Alerters, and each Server's cost split over its Stacks and containers by CPU, memory or evenly. Costs come from plugins that declare `contributes.costs`, read every few hours, and from manual costs. See [COST.md](COST.md).

`internal/modules/cloud` is Cloud Provisioning: connections to Hetzner Cloud and DigitalOcean with sealed tokens and fixed endpoints, the servers in their accounts (classified by the tags WeManageIt writes and its own records), the providers' catalogs, budget rails and a kill switch. Only the active Core reads providers. Provider adapters are Core code, like Builders' EC2 client, so ownership and idempotency checks never depend on a plugin. See [CLOUD.md](CLOUD.md).

## Change Calendar

`internal/modules/changes` keeps freeze windows, emergency overrides, change requests and a durable ledger of changes, made and refused. Every execution passes one gate, whatever started it, and a freeze window blocks it, holds it for an [Approval](APPROVALS.md) or lets it through with a warning. See [CHANGE-CALENDAR.md](CHANGE-CALENDAR.md).

## Runbooks

`internal/modules/notify` is the Notifications workspace engine. The alerts module's `OnEvent` hook records every alert change as a notification event in the alert's own transaction. It is separate from `OnChange`, so incidents and Flow triggers are unaffected. The module creates all of the workspace's tables in one migration, so its sources, routes, templates and subscribers can be built in parallel. Delivery stays in the alerts module. See [NOTIFICATIONS.md](NOTIFICATIONS.md).

`internal/modules/runbooks` holds step-by-step procedures a person works through: instructions, checks, inputs, approvals and steps that run existing Actions, Procedures and Flows. A run is a record people advance, not a coordinating execution; only Run steps queue executions, through each item's own run path and as the person who runs the step. See [RUNBOOKS.md](RUNBOOKS.md).

## Teleport

`internal/modules/teleport` connects existing Teleport clusters as an opt-in access path: nodes are matched to Servers, Server terminals can run through Teleport's proxy as the signed-in user, access requests become Approvals, and Teleport's audit log reaches Audit and Observe. `internal/teleport` is the client, built on Teleport's Apache-2.0 Go API module only. Nothing runs until an administrator connects a cluster. See [TELEPORT.md](TELEPORT.md) and [design/teleport.md](design/teleport.md).

## Core add-ons used by Core

`internal/modules/addons` installs add-ons as Compose definitions pinned by digest, through the template deployment path, and several are used by Core itself ([ADDONS.md](ADDONS.md)):

- **step-ca** (`internal/modules/stepca`, client `internal/stepca`): Core acts as a registration authority with its own provisioners, issues agent certificates through the authority, keeps Servers' SSH host certificates and signs the short-lived user certificates of Terminals' SSH Login. The authority's keys never leave step-ca.
- **OpenBao** (`internal/secretref`): `bao://<mount>/<path>#<key>` references in Shared Values, Stack env, Action and Procedure inputs, plugin settings and connection resources are read from OpenBao (or HashiCorp Vault) KV version 2 instead of being stored in WeManageIt.
- **Valkey** (`valkey.go`): every Core shares sign-in rate limits, live-update events and execution wake-ups through it. When Core's own Valkey is configured (`VALKEY_ADDR`, required from this version) it is always used; otherwise only when turned on. Without it, Core keeps that state in process and in Postgres.

## Server state cache

`internal/platform/statecache` keeps each Server's containers, images, volumes, networks and host facts in Core's Valkey, sealed with the vault, under `wmi:<schema>:state:v1:<kind>:<server>` with a TTL. `internal/modules/containers/state.go` registers the kinds and serves the list pages from it, with the state's age in `X-WMI-State-*` headers. Reads are stale-while-revalidate: concurrent misses share one load, a lock in Valkey keeps Cores from reading one Server at once, and state someone looks at is refreshed every 15 seconds. `internal/server/statecache.go` forgets a Server's state after API writes and executions that change it, and stores what asynchronous agents send at check-in. A refresh that finds a change publishes a `state` live event ([LIVE-UPDATES.md](LIVE-UPDATES.md#server-state)). Permissions are checked per request, before the cache is used. See [CACHE.md](CACHE.md).

`internal/modules/containers/health.go` answers `GET /api/environments/{id}/health`; with `?wait=` it is bounded and reports an unreachable environment as an answer ([API.md](API.md#environment-health)). Kubernetes clusters are not in the state cache, so it keeps each cluster's last known health in the process and lets requests share one read. The web app's `lib/healthpoll.ts` checks each environment on its own, with a growing wait for unreachable ones.

`internal/platform/timing` measures a request for the `Server-Timing` header: `server.Requests` puts a clock in the request's context, and the database pool's tracer, the Valkey client, the engine client, the agent transport and the Kubernetes client report their waits to it. Work outside a request has no clock and costs one context lookup.

- **Apprise API** and **ntfy**: Alerter kinds and on-call contact methods.

## Fail2ban

`internal/modules/fail2ban` shows each agent-managed Server's Fail2ban jails and banned addresses, keeps their history, bans and unbans addresses as audited executions (behind Approvals when the policy asks), and raises alerts on ban spikes. The agent runs fixed `fail2ban-client` commands on the host or in a Fail2ban container; Core asks every 5 minutes. See [FAIL2BAN.md](FAIL2BAN.md).

## CrowdSec

`internal/modules/crowdsec` reads CrowdSec on agent-managed Servers (fixed `cscli` commands) and on Local APIs reached through the outbound guard with sealed credentials, keeps decisions, alerts and history, bans and unbans as audited requests behind a right, protection checks and Approvals, and raises alerts. `internal/intrusion` holds what it shares with Fail2ban: address matching, protection, approval policy and address truncation. Other features use `crowdsec.DecisionService`. See [CROWDSEC.md](CROWDSEC.md).

## Software inventory

`internal/modules/software` indexes the packages of every SBOM the vulnerabilities module keeps (images once per image ID, and each Server's operating system packages), so they can be listed per Server and Stack, searched across the fleet and exported as CycloneDX or SPDX. Where software runs follows the latest scans. See [VULNERABILITIES.md](VULNERABILITIES.md#software-inventory).

## Proxmox VE

`internal/modules/proxmox` reaches Proxmox VE clusters with scoped API tokens: it polls health, nodes, Guests and storage in the background, starts, stops, migrates, snapshots, backs up, restores and updates Guests as executions, and raises alerts for nodes, quorum and storage. See [PROXMOX.md](PROXMOX.md).
