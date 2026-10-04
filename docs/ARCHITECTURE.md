# Architecture and roadmap

## Current design

One Go control-plane process serves the compiled React application and a JSON API. PostgreSQL stores users, hashed sessions, environment metadata, encrypted credential blobs, encrypted Compose definitions, settings, and audit events. The persisted application master key uses AES-256-GCM. Passwords use bcrypt with cost 12; session tokens use 256 random bits and are stored as SHA-256 digests.

HTTP routes are registered explicitly per module. Authentication middleware reads sessions from PostgreSQL. Modules enforce roles again on the server; hidden UI controls are not the security boundary. Mutating requests require a custom header and reject mismatched browser origins. Cookies use HttpOnly and SameSite=Strict. Secure cookies are enabled at HTTPS deployment time.

Docker connections use an isolated transport per operation. Local access is restricted to the standard mounted socket; direct remote Docker connections require mutual TLS. Agent-managed environments use `agent://<id>` and an injected transport over certificate-signed outbound HTTPS. The API negotiates Docker API versions from 1.41 through 1.47. Compose uses a private temporary directory, a restricted process environment, argument arrays rather than shell interpolation, and temporary TLS files cleaned up after execution. Compose files are intentionally administrator-authored infrastructure instructions, not a sandbox for untrusted tenants.

The initial platform schema remains idempotent. The Jobs module owns a versioned, transactional migration recorded in module_migrations and serialized by a PostgreSQL advisory transaction lock. Workers use a dedicated advisory-lock connection so a second dispatcher cannot recover or execute the first dispatcher’s work. Run a single server replica; full application migration coverage and high availability remain future work.

Jobs use a PostgreSQL queue, a partial unique index to exclude overlapping pending/running work on each resource key, immutable encrypted payload snapshots, encrypted bounded output tails, and transactional execution audit records. At startup, pending jobs remain eligible and previously running jobs become failed/interrupted without automatic retries. Admin permission is checked both at submission and execution. See JOBS.md for semantics and limits.

## Milestones

1. **Docker/Compose core (current):** protected setup, roles, environment connections, inventory, lifecycle, logs, Compose editor, settings, audit foundation. Validate on live Linux Docker before a production pilot.
2. **Complete Docker operations and remote agents:** per-resource permission checks, user disable/edit/remove, broader container editing/recreation coverage, networks/images/volumes, streaming logs/stats, interactive terminals; outbound authenticated agents, enrollment, PKI rotation, heartbeats, host metrics and retention. The durable Jobs & Executions foundation and guided standalone Container Create, Edit & Redeploy module are implemented; live deployment verification is pending.
3. **Delivery and automation:** registry and Git credentials, builds and builder pools, GitOps, signed webhooks, update detection, procedures, scheduling, secrets/variables, TypeScript actions, templates, notifications, backups, CLI and OpenAPI-generated clients.
4. **Swarm and Kubernetes:** cluster adapters, Swarm services/tasks/secrets/configs, kubeconfig enrollment, Kubernetes workloads, namespaces, RBAC, ConfigMaps/secrets, storage/networking, metrics and Helm.
5. **Fleet and governance:** edge/offline queues, device configuration, change windows, catalog policies, quotas/admission integration, fleet reconciliation, audit export, disaster recovery, migration tooling and documented deployment alternatives.

Every original requirement remains in REQUIREMENTS.md and FEATURE-CHECKLIST.md. Advanced features must have working implementations and tests before being described as supported. Provider-specific offerings such as paid support contracts are not software parity criteria.

## Before production

Complete live Docker and Compose smoke tests, add recovery/backup procedures with restore verification, perform a focused security review, extend versioned migrations to future modules, test secret handling in error/log output, and test the exact reverse-proxy/TLS deployment. The current test evidence is listed in VERIFICATION.md.

Container deployment jobs preserve reviewed encrypted snapshots, compare inspection revisions and serialize against direct container actions on an endpoint. Replacements stage a candidate, retain a stopped backup with restart disabled, and attempt bounded recovery on handled failures. Crash recovery remains manual. See CONTAINERS.md for supported configuration and concurrency limits.

Git integration owns versioned account/repository/delivery migrations. Credentials, immutable queued inputs and saved Compose snapshots use the vault. Temporary bare Git fetches do not check out or execute repository code. Git-backed Compose deployments share the existing endpoint/project job lock. Webhook delivery deduplication and queue insertion commit in one transaction through Jobs.EnqueueTx. See GIT.md for scope, authorization and live acceptance limits.

## Outbound agents

`internal/modules/agents` owns enrollment keys, the encrypted Core signing CA, per-host certificates, replay nonces, inventory and an in-memory request broker. `internal/agentprotocol` defines signed requests and streamed result chunks. `cmd/agent` / `internal/agent` hold the Linux client, identity persistence, automatic leaf renewal, local Unix-socket forwarding and Compose execution. No new third-party Go dependency is added.

Environment transport callbacks route container requests and immutable Compose/Git snapshots to the correct agent without global registries. Administrators cannot manually create or change an agent endpoint through environment CRUD. Deleting the environment cascades identity records. Revocation and deletion invalidate captured job connections. Request queues are bounded per host, canceled after heartbeat loss, and never replayed; a single Core replica is required. See [AGENT-SETUP.md](AGENT-SETUP.md) for PKI semantics and limits.

## Authentication

The auth module owns transactional schema upgrades for providers, identities, second factors, challenges, API keys and directory ownership. Primary authentication hands off to a five-minute single-use challenge when MFA is enrolled. Account epochs and user locks prevent stale primary proofs from creating sessions after password/factor/status changes. Sensitive browser mutations require a recent session. Secrets use the existing vault; API/recovery tokens are stored as hashes. OAuth callbacks use separate browser-bound state cookies. OIDC validates signed ID tokens; LDAP uses verified TLS and immutable identities. The server's directory worker applies complete snapshots atomically and stops with the server. See AUTHENTICATION.md for configuration and scope.

## Procedures

The Procedures module owns versioned workflow definitions and signed-webhook delivery records. Jobs migration 2 adds parent/stage references. Procedure coordinators occupy a separate bounded pool of four; child operations use the configured worker pool, retaining the existing module handlers, locks, encrypted snapshots and audit records. Each stage is queued atomically while holding the parent row against cancellation. Preparation runs outside acceptance transactions to avoid exhausting the connection pool, then the procedure version and webhook authorization are rechecked under lock. Restart recovery cancels pending children of interrupted coordinators. See [PROCEDURES.md](PROCEDURES.md).
## Scheduled automation

`internal/modules/schedules` owns persisted cron cursors and occurrence history. The server starts its bounded polling loop alongside Jobs and directory synchronization. It prepares current Procedure snapshots outside transactions, then locks/rechecks the schedule, queue pause setting, active administrator and Procedure version before submitting. A savepoint isolates a busy-resource conflict; job insertion, occurrence, cursor advancement and audit commit atomically. Queue pauses preserve cursors, schedule edits reset them, and jobs retain the existing resource locks and recovery rules. IANA timezone data is embedded in the server. See [SCHEDULES.md](SCHEDULES.md).

## Compose stack extensions

The stacks module owns encrypted advanced configuration, versioned stack saves, shared value storage, container-label inventory and service health. Procedures resolve the same immutable prepared payloads as direct actions; only host-file contents remain external and mutable. Agent operations carry bundles in the versioned `compose-v2` task, and both execution paths reuse the Compose runner. CLI options are allowlisted and passed as argument tokens. See [STACKS.md](STACKS.md).


## Management API contract and WebSocket transport

`internal/modules/api` owns an explicit OpenAPI operation catalog and wire schemas, reusing exported Go types where possible. The authenticated endpoint and `cmd/openapi` generate the same contract; tests compare it with all registered management routes and the checked-in export. The React explorer consumes that contract without a CDN or external documentation service.

WebSocket `wmi.v1` requests pass through the existing protected HTTP router with the original cookie or bearer credential, never a client-supplied identity. Resource paths are allowlisted, credentials are revalidated per dispatch and while idle, and existing handlers retain validation, role checks, auditing and job locking. Connections, frame/response sizes, dispatch/write time and lifetime are bounded. A single job subscription samples current state every two seconds; it is not a durable event stream and requires explicit reconnection. Signed hooks and agent protocols stay separate. See API-INTEGRATION.md.
