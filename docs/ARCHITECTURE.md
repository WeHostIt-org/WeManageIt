# Architecture and roadmap

## Current design

One Go control-plane process serves the compiled React application and a JSON API. PostgreSQL stores users, hashed sessions, environment metadata, encrypted credential blobs, encrypted Compose definitions, settings, and audit events. The persisted application master key uses AES-256-GCM. Passwords use bcrypt with cost 12; session tokens use 256 random bits and are stored as SHA-256 digests.

HTTP routes are registered explicitly per module. Authentication middleware reads sessions from PostgreSQL. Modules enforce roles again on the server; hidden UI controls are not the security boundary. Mutating requests require a custom header and reject mismatched browser origins. Cookies use HttpOnly and SameSite=Strict. Secure cookies are enabled at HTTPS deployment time.

Docker connections use an isolated transport per operation. Local access is restricted to the standard mounted socket; remote connections require mutual TLS. The API negotiates Docker API versions from 1.41 through 1.47. Compose uses a private temporary directory, a restricted process environment, argument arrays rather than shell interpolation, and temporary TLS files cleaned up after execution. Compose files are intentionally administrator-authored infrastructure instructions, not a sandbox for untrusted tenants.

The built-in database schema is idempotent for the initial release. Before the first schema-changing release, introduce versioned, transactional migrations. Do not scale this release to multiple server replicas.

## Milestones

1. **Docker/Compose core (current):** protected setup, roles, environment connections, inventory, lifecycle, logs, Compose editor, settings, audit foundation. Validate on live Linux Docker before a production pilot.
2. **Complete Docker operations and remote agents:** per-resource permission checks, user disable/edit/remove, full container editing/recreation, networks/images/volumes, streaming logs/stats, interactive terminals; outbound authenticated agents, enrollment, PKI rotation, heartbeats, host metrics and retention. Introduce durable jobs first.
3. **Delivery and automation:** registry and Git credentials, builds and builder pools, GitOps, signed webhooks, update detection, procedures, scheduling, secrets/variables, TypeScript actions, templates, notifications, backups, CLI and OpenAPI-generated clients.
4. **Swarm and Kubernetes:** cluster adapters, Swarm services/tasks/secrets/configs, kubeconfig enrollment, Kubernetes workloads, namespaces, RBAC, ConfigMaps/secrets, storage/networking, metrics and Helm.
5. **Fleet and governance:** edge/offline queues, device configuration, change windows, catalog policies, quotas/admission integration, fleet reconciliation, SSO/LDAP/AD, MFA, audit export, disaster recovery, migration tooling and documented deployment alternatives.

Every original requirement remains in REQUIREMENTS.md and FEATURE-CHECKLIST.md. Advanced features must have working implementations and tests before being described as supported. Provider-specific offerings such as paid support contracts are not software parity criteria.

## Before production

Complete live Docker and Compose smoke tests, add recovery/backup procedures with restore verification, perform a focused security review, implement versioned migrations and durable jobs, test secret handling in error/log output, and test the exact reverse-proxy/TLS deployment. The current test evidence is listed in VERIFICATION.md.
