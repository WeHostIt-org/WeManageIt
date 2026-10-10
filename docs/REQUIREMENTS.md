The purpose of this document is to brainstorm and plan out the purpose, and features of a piece of software to replace Komodo & Portainer.
This software is meant to run in a docker container, although it could be deployed as podman or kubernetes.

All features of both pieces of software listed below should be integrated into this piece of software. This software is licensed under the GNU Affero General Public License, version 3 only (AGPL-3.0-only).

Your job is to create this software, with a modern, friendly, usable, web UI. All features should have their settings in the UI, rather than in a configuration file that needs to be manually edited.
All features should be coded as "modules" so the code base is easy to review and modules can be edited easily, rather then trying to hunt down where individual settings and features live.

If you require any clarification before you begin, please ask.
## Komodo — comprehensive feature list

- **Multi-server management**

    - Connect an unlimited number of Linux servers through the lightweight **Periphery** agent.
    - Central Core server provides the web UI and API.
    - Servers can be organized using tags.
    - Periphery can connect outbound toward Core, useful when the managed host is behind NAT/firewalls.
    - Automatic Core↔Periphery PKI authentication with generated keys and rotation.
    - Reusable onboarding keys simplify adding new servers.
    - Docker is the primary engine; Podman can also be used through Docker-compatible command aliasing.
- **Host/server monitoring**

    - CPU monitoring.
    - RAM monitoring.
    - Disk utilization monitoring.
    - Historical system metrics.
    - Configurable retention/pruning of historical statistics.
    - Per-server warning and critical alert thresholds.
    - Top-level statistics view with multi-server charts.
    - Server online/offline state monitoring.
- **Docker container management**

    - Create containers through Komodo **Deployment** resources.
    - Start containers.
    - Stop containers.
    - Remove containers.
    - Redeploy containers.
    - View container state.
    - View container logs.
    - Exec into containers.
    - Inspect containers.
    - Configure restart policies.
    - Configure environment variables.
    - Configure port mappings.
    - Configure bind mounts/volumes.
    - Configure Docker networks.
    - Configure labels.
    - Override container commands.
    - Pass arbitrary additional `docker run` arguments.
    - Deploy from a normal registry image.
    - Deploy directly from a Komodo Build resource.
    - Use private registry credentials.
- **Docker Compose stack management**

    - Create and deploy Compose stacks.
    - Edit Compose YAML directly in Komodo.
    - Deploy Compose files already stored on the host.
    - Deploy Compose projects from Git repositories.
    - Use more than one Compose file together with multiple `-f` files.
    - Set a custom Compose project name.
    - Define stack-level environment variables / `.env` contents.
    - Interpolate Komodo variables and secrets into Compose configuration.
    - Pass additional Compose CLI arguments.
    - Ignore selected services during stack health evaluation.
    - View individual services within stacks.
    - Deploy individual stack services.
    - Import/manage existing Compose projects by matching project name.
    - Automatically pull Git changes and redeploy through webhooks.
- **Docker image update monitoring**

    - Poll registries for changed image digests even when the tag is unchanged.
    - Show update-available indicators.
    - Send alerts when newer images are detected.
    - Automatically redeploy containers when an updated image digest is found.
    - Automatically redeploy Compose stacks when images change.
    - Exclude individual Compose services from automatic updates.
    - Global scheduled automatic-update procedure is provided by default.
    - Automatic update checks can be incorporated into your own procedures.
- **Docker resource management**

    - View/manage Docker images.
    - View/manage Docker networks.
    - View/manage Docker volumes.
    - Search and paginate large container/resource inventories.
    - Server-side sorting for large installations.
- **Docker Swarm management**

    - Connect multiple Docker Swarms.
    - Configure one or more manager nodes used to manage each Swarm.
    - View Swarm health.
    - View/manage Swarm nodes.
    - View/manage Swarm services.
    - View task counts and task state.
    - View desired/running/completed tasks.
    - Inspect service configuration.
    - View/search service logs.
    - Grep service logs.
    - Deploy normal Komodo Deployment resources as Swarm services.
    - Deploy Compose-based stacks through `docker stack deploy`.
    - View services/tasks belonging to a Swarm stack.
    - Manage Swarm configs.
    - Manage Swarm secrets.
    - Create configs and secrets with labels.
    - Use optional template drivers.
    - Rotate immutable Swarm configs/secrets automatically while updating dependent services.
    - Attach Swarm configs/secrets to services.
    - Alert when Swarm health becomes unhealthy/down.
- **Integrated Docker image builds**

    - Build Docker images directly from Komodo.
    - Build from Git repositories.
    - Define a Dockerfile directly in the Komodo UI.
    - Build using Dockerfiles and contexts already stored on a server.
    - Select Git branch.
    - Pin a specific Git commit.
    - Configure build context.
    - Configure Dockerfile path.
    - Docker Buildx support.
    - Standard `docker build` support.
    - Configure regular build arguments.
    - Configure Docker build secrets.
    - Run pre-build commands.
    - Add image labels.
    - Add arbitrary Docker build flags.
    - Cancel running builds.
    - Automatically cancel/restart builds when rapid consecutive webhooks arrive.
    - Push produced images to configured registries.
- **Build workers / Builders**

    - Use an existing managed Komodo server as a Builder.
    - Assign multiple servers to a Builder pool.
    - Distribute simultaneous builds across multiple attached build servers.
    - Launch temporary AWS EC2 build instances.
    - AWS Spot Instance support for elastic build capacity.
    - Tear down temporary builders after builds complete.
- **Container registry support**

    - Push builds to registries.
    - Pull private images.
    - Centrally store registry account credentials.
    - Configure credentials globally or per Periphery server.
    - Custom/self-hosted registry domains.
    - Credentials can be consumed by Builds, Deployments and Stacks.
    - Tokens configured in files cannot be retrieved through the UI/API.
- **Git provider integration**

    - GitHub.
    - GitLab.
    - Bitbucket.
    - Gitea.
    - Forgejo.
    - Other Git providers supporting compatible HTTP/S cloning.
    - Private repositories through stored account/token credentials.
    - Branch selection.
    - Commit pinning.
    - Clone/pull repositories.
    - Git-based configuration/deployment workflows.
- **Repository resources**

    - Clone repositories onto managed servers.
    - Pull repository updates.
    - Store scripts/tools in repositories.
    - Execute repository-based scripts.
    - Execute scripts on a selected server.
    - Execute them via Builder infrastructure.
    - Use repos for arbitrary automation, compilation or binary generation in addition to Docker images.
- **Git webhooks / continuous deployment**

    - GitHub-compatible signed webhooks.
    - GitLab-compatible token webhooks.
    - Gitea/Forgejo compatibility.
    - Branch filtering.
    - Trigger image Builds.
    - Trigger Repo pull.
    - Trigger Repo clone.
    - Trigger Repo build.
    - Trigger Stack deployment.
    - Trigger Stack refresh.
    - Trigger Resource Sync.
    - Trigger Resource Sync refresh.
    - Trigger Procedures.
    - Trigger Actions.
    - Auto-deploy stacks when Git changes.
- **Declarative infrastructure configuration / GitOps**

    - **Resource Sync** lets you define Komodo infrastructure in TOML.
    - Store the resource definitions in Git.
    - Compare Git definitions against current Komodo configuration.
    - Apply configuration changes.
    - Create/update resources from Git.
    - Deploy Stacks when configuration changes.
    - Deploy Deployments when configuration changes.
    - Define cross-server dependency/deployment ordering using `after`.
    - Sync repositories before dependent resources.
    - JSON schema is available for TOML editor autocomplete/documentation.
    - Essentially allows the Komodo configuration itself to be Infrastructure as Code.
- **Procedures / workflow automation**

    - Combine many Komodo actions into one workflow.
    - Examples include build, deploy, stack deploy, repo operations, backups, etc.
    - Organize executions into stages.
    - Executions within a stage run in parallel.
    - Stages execute sequentially.
    - Wait for a stage to finish before moving to the next.
    - Batch execution against multiple resources.
    - Filter batch targets by tags.
    - Run from the UI.
    - Run through the API.
    - Trigger through webhooks.
    - Cancel a running Procedure between stages.
- **Scheduled automation**

    - Procedures can run on schedules.
    - Actions can run on schedules.
    - Cron-like recurring execution.
    - Used internally for such tasks as image update checks and Komodo database backup.
    - Timezone configurable.
- **Actions / scripting**

    - Write custom automation in TypeScript.
    - Runs using Deno.
    - Built-in Komodo API client already authenticated for the script.
    - No need to manually embed API keys in Actions.
    - Browser TypeScript editor.
    - Type-aware autocomplete.
    - Inline API documentation.
    - Call essentially any supported Komodo API operation.
    - Execute terminal commands from Actions.
    - Capture command output.
    - Cancel running Actions.
- **Browser terminals**

    - Persistent interactive server terminals.
    - Container exec terminals.
    - Stack service terminals.
    - Deployment terminals.
    - Multiple named terminal sessions.
    - Reconnect to existing sessions.
    - Shared access where permissions permit.
    - Configure default shell.
    - Execute commands programmatically through the API.
    - Execute through the TypeScript client.
    - CLI `km ssh`.
    - CLI container exec/attach.
    - Globally disable server or container terminals when desired.
- **Logs and inspection**

    - Docker container logs.
    - Compose service logs.
    - Swarm service logs.
    - Search/grep support in applicable log views.
    - Docker inspect support.
    - Permission controls specifically for logs and inspect data.
    - Important because Docker inspection can expose container environment/secrets.
- **Shared configuration variables and secrets**

    - Global variables.
    - Global secrets.
    - Interpolate values into Deployment configurations.
    - Interpolate into Compose files/environments.
    - Interpolate into Dockerfiles/build configuration.
    - Centralized management so values do not need to be duplicated across resources.
    - CLI can update variables programmatically.
- **Alerting**

    - **Alerter** resource type.
    - Server resource usage alerts.
    - Server connectivity/health alerts.
    - Deployment/container state change alerts.
    - Stack state alerts.
    - Swarm unhealthy alerts.
    - Docker image update alerts.
    - Rules per Alerter.
    - Resource allowlists.
    - Resource blocklists.
    - Alert-type filtering.
    - Custom Alerter implementations.
    - Community integrations include Discord, Telegram, ntfy, Gotify, Apprise and email.
- **Audit trail**

    - Records configuration changes.
    - Records operations/executions.
    - Records who performed an action.
    - Records when it happened.
    - Audit history is stored in the Core database.
- **Granular RBAC**

    - Users.
    - User groups.
    - Super Administrators.
    - Administrators.
    - Resource-specific permissions.
    - Resource-type-wide permissions.
    - Regex-based resource permissions.
    - Permission levels including Read, Execute and Write.
    - Additional feature-specific rights.
    - Separate Logs permission.
    - Separate Inspect permission.
    - Separate Terminal permission.
    - Separate Attach permission.
    - Separate process-list permission.
    - Control who may create servers.
    - Control who may create builds.
    - Default group permissions.
    - Users can be disabled without deleting them.
    - Optional transparent/read-access mode.
- **Authentication**

    - Local username/password.
    - GitHub OAuth.
    - Google OAuth.
    - Generic OIDC.
    - Self-hosted OIDC providers are supported.
    - TOTP two-factor authentication.
    - Passkey/WebAuthn-based second factor.
    - Link multiple login methods to a single account.
    - API keys for programmatic access.
    - User registration can be enabled/disabled.
    - Administrators approve/enable users depending on configuration.
- **API**

    - Full REST-style/RPC HTTP API.
    - WebSocket API.
    - Full OpenAPI 3.x specification.
    - Interactive API documentation.
    - API authentication.
    - API-key support.
    - Most UI operations available programmatically.
- **CLI**

    - Dedicated `km` command.
    - Deploy stacks.
    - Run Actions.
    - Run Procedures/executions.
    - Modify resources.
    - Update variables.
    - Back up database.
    - Restore database.
    - Copy databases.
    - Reset user passwords.
    - Promote users to Super Admin.
    - SSH/open terminals through Komodo.
    - Exec into containers.
- **Client libraries / integrations**

    - Official Rust library.
    - Official TypeScript/NPM client.
    - OpenAPI spec usable for other language generators.
    - Community Terraform provider.
    - Community Ansible role.
    - Third-party import/migration tooling.
- **Database backup and restore**

    - Scheduled Core database backups.
    - Default daily backup Procedure on newer installations.
    - Gzip-compressed database snapshots.
    - Local backup storage.
    - Backup from remote systems through the CLI.
    - Configurable number of retained backups.
    - Automatic pruning of old backup snapshots.
    - Restore latest snapshot.
    - Restore a selected dated snapshot.
    - Database copy functionality through CLI.
    - Backup action can be placed inside larger Procedures, such as before an application backup job.
- **Database choices**

    - MongoDB as the recommended native backend.
    - FerretDB backed by PostgreSQL for systems where current MongoDB is not suitable.
- **Resource organization/UI**

    - Resource tags.
    - Resource descriptions.
    - Quick links associated with resources.
    - Global/omni search.
    - Search stack services.
    - Pagination for very large installations.
    - Server-side sorting.
    - Dashboard health/status summaries.
    - Breadcrumb navigation.
    - Dark/high-contrast modern UI.

Komodo’s major limitation relative to Portainer today is **Kubernetes**: Kubernetes/Cluster support remains outside its current production feature set, whereas Docker and Docker Swarm are first-class.

## Portainer — comprehensive feature list

For this section, **CE** means open-source Community Edition and **BE** means Business Edition. BE includes the CE foundation plus business/fleet/governance features. Portainer supports Docker, Swarm and Kubernetes broadly; the official current product also includes Podman capabilities, with exact availability depending on edition/runtime. [Portainer Docs](https://docs.portainer.io/?utm_source=chatgpt.com)

- **Centralized multi-environment management**

    - Manage multiple container environments from one Portainer Server.
    - Docker Standalone.
    - Docker Swarm.
    - Kubernetes.
    - Podman in supported configurations.
    - Azure Container Instances support.
    - Mix different environment types in the same UI.
    - Organize environments with tags/groups.
    - Central dashboard/inventory. [Portainer Docs](https://docs.portainer.io/?utm_source=chatgpt.com)
- **Multiple connection methods**

    - Portainer Agent.
    - Edge Agent Standard.
    - Edge Agent Async.
    - Direct Docker API.
    - Local Docker socket.
    - Kubernetes Agent.
    - kubeconfig-based Kubernetes import.
    - Async Edge mode for intermittently connected or outbound-only environments. [Portainer Docs](https://docs.portainer.io/admin/environments/add/docker?utm_source=chatgpt.com)
- **Docker container management**

    - Create containers.
    - Start.
    - Stop.
    - Restart.
    - Pause/unpause.
    - Kill.
    - Remove.
    - Duplicate/edit containers.
    - Recreate containers.
    - Inspect container configuration.
    - View logs.
    - Live/interactive console access.
    - View container statistics.
    - Attach volumes.
    - Configure bind mounts.
    - Configure networks.
    - Map ports.
    - Configure environment variables.
    - Configure labels.
    - Configure restart policies.
    - Set commands/entrypoints.
    - Configure runtime/resource limits.
    - Pull images as part of deployment.
- **Docker Compose / Stack management**

    - Deploy stacks through the web editor.
    - Upload Compose definitions.
    - Deploy from Git.
    - Deploy using custom templates.
    - Environment variables.
    - `.env` support.
    - Stack lifecycle management.
    - Start/stop services.
    - Edit/update stack Compose configuration.
    - Remove stacks.
    - View services/containers belonging to stacks.
    - Git-backed stack synchronization.
    - Webhook-triggered deployment.
    - Relative-path support in Git-backed stacks where supported.
    - Multiple Compose/manifest files for applicable workflows. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)
- **GitOps deployment**

    - Deploy workloads from Git repositories.
    - Poll repositories periodically for changes.
    - Webhook-triggered updates.
    - Git credentials storage.
    - Branch/reference selection.
    - Path selection inside repository.
    - Git-based Docker stacks.
    - Git-based Kubernetes manifests.
    - Git-based Helm deployments.
    - Continuous synchronization/redeploy.
    - BE: enhanced GitOps functionality.
    - BE: change windows limiting when changes can be applied.
    - BE: deployment governance/code-only deployment options.
    - BE: device-specific configuration with Edge GitOps. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)
- **Docker image management**

    - Browse local images.
    - Pull images.
    - Remove images.
    - Inspect image details.
    - View image layers/history.
    - Search/pull from configured registries.
    - Identify newer-image availability in supported workflows.
    - Image-pruning/cleanup operations through Docker management.
- **Docker network management**

    - View networks.
    - Create networks.
    - Remove networks.
    - Inspect network configuration.
    - Connect containers to networks.
    - Configure Docker network drivers and options where supported.
- **Docker volume management**

    - View volumes.
    - Create volumes.
    - Remove volumes.
    - Inspect volume information.
    - Attach volumes to workloads.
    - Restrict volume management for non-admin users.
    - Browse applicable host storage when Host Management is enabled. [Portainer Docs](https://docs.portainer.io/user/docker/host/setup?utm_source=chatgpt.com)
- **Host management**

    - View hostname.
    - OS/kernel information.
    - CPU count.
    - RAM capacity.
    - Docker/Podman engine version.
    - Storage driver.
    - Logging driver.
    - Docker root directory.
    - Installed volume/network plugins.
    - Browse host filesystem when Agent and `/host` are configured.
    - View PCI devices.
    - View physical disks.
    - Host-management features can be disabled for security. [Portainer Docs](https://docs.portainer.io/user/docker/host/details?utm_source=chatgpt.com)
- **Docker security controls**

    - Disable/restrict bind mounts for non-admin users.
    - Restrict privileged-mode use.
    - Restrict host namespace access and other high-risk Docker capabilities in supported policy/configuration surfaces.
    - Restrict volume management.
    - Environment-level setup/security options. [Portainer Docs](https://docs.portainer.io/user/docker/host/setup?utm_source=chatgpt.com)
- **Docker Swarm management**

    - Connect existing Swarms.
    - View managers/workers.
    - Manage Swarm services.
    - Create/update/remove services.
    - Scale replica counts.
    - View service tasks.
    - Manage Swarm stacks.
    - Manage overlay networks.
    - Manage volumes.
    - Manage Docker configs.
    - Manage Docker secrets.
    - View cluster/node details.
    - Manage service placement/resource configuration.
- **Container registries**

    - Configure Docker Hub.
    - Private Docker registries.
    - GitHub Container Registry and other OCI-compatible services where supported.
    - Cloud registries.
    - Associate credentials with registries.
    - Use registry credentials during deployments.
    - Registry browsing/pulling.
    - BE: private registry management/governance.
    - BE: centralized registry access control.
    - BE: registry governance policies across fleets. [Portainer](https://www.portainer.io/take-3?hsLang=en&utm_source=chatgpt.com)
- **Application templates**

    - Built-in/community application templates.
    - Custom templates.
    - Docker/Compose templates.
    - Kubernetes application templates.
    - Predefined parameters for users.
    - Publish internal application catalogs.
    - Self-service app deployment.
    - BE adds stronger catalog/governance capabilities. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)
- **Kubernetes environment management**

    - Connect existing Kubernetes clusters.
    - Import through kubeconfig.
    - Manage managed-cloud and on-prem Kubernetes environments.
    - Support EKS, AKS, GKE and other distributions.
    - Manage multiple Kubernetes clusters from one UI.
    - BE: provision Talos Kubernetes via Sidero Omni integration.
    - Cluster-level dashboard. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)
- **Kubernetes dashboard**

    - Namespace count/status.
    - Application/workload overview.
    - Service overview.
    - Ingress overview.
    - ConfigMap overview.
    - Secret overview.
    - Volume overview.
    - Environment metadata. [Portainer Docs](https://docs.portainer.io/user/kubernetes/dashboard?utm_source=chatgpt.com)
- **Kubernetes application/workload deployment**

    - Create applications using guided forms.
    - Deploy raw YAML manifests.
    - Web-based manifest editor.
    - Deploy from Git.
    - Deploy via Helm.
    - Edit applications.
    - Inspect applications.
    - Inspect Helm releases.
    - Remove applications.
    - Group multiple applications into a stack.
    - Configure environment variables.
    - Attach ConfigMaps.
    - Attach Secrets.
    - Persist folders through volumes.
    - Webhook-triggered application operations. [Portainer Docs](https://docs.portainer.io/user/kubernetes/applications?utm_source=chatgpt.com)
- **Helm support**

    - Browse configured Helm repositories.
    - Search charts.
    - Select chart versions.
    - View default `values.yaml`.
    - Override Helm values.
    - Preview generated manifest.
    - Install releases.
    - Inspect Helm releases.
    - Upgrade/update releases.
    - BE: deploy Helm charts sourced directly from Git.
    - BE: OCI-based Helm registries where configured.
    - BE: GitOps polling/webhook updates for Helm.
    - BE: enforce Helm release compliance with source. [Portainer Docs](https://docs.portainer.io/user/kubernetes/applications/manifest?utm_source=chatgpt.com)
- **Kubernetes namespaces**

    - Create namespaces.
    - View namespaces.
    - Delete namespaces.
    - Assign user/team access.
    - Apply resource quotas.
    - Control ingress availability per namespace.
    - Restrict access to default namespace.
    - Namespace-level tenancy/RBAC.
- **Kubernetes networking**

    - Manage Services.
    - Manage Ingress resources.
    - Configure allowed ingress controllers/classes.
    - Permit/block external load balancers.
    - Restrict ingress creation to administrators.
    - Configure ingress availability per namespace.
    - Create Ingress resources through forms or manifests. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)
- **Kubernetes storage**

    - View storage classes.
    - Enable/disable available storage options.
    - Create persistent volumes/claims through application workflows.
    - Attach/detach storage.
    - Configure volume sizing.
    - Respect expansion/access-mode capabilities exposed by storage classes.
    - Resource overcommit controls. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)
- **Kubernetes ConfigMaps**

    - View ConfigMaps.
    - Filter by namespace.
    - Create via forms.
    - Create via YAML manifests.
    - Edit/manage them.
    - Attach them to applications.
    - Expose values as environment variables.
    - Mount values into the filesystem. [Portainer Docs](https://docs.portainer.io/user/kubernetes/configurations?utm_source=chatgpt.com)
- **Kubernetes Secrets**

    - View/manage Secrets.
    - Create via forms.
    - Create through manifests.
    - Filter by namespace.
    - Attach to applications.
    - Expose as environment variables.
    - Mount as files.
    - Optionally hide secret contents from non-admins in the Portainer UI. [Portainer Docs](https://docs.portainer.io/user/kubernetes/configurations?utm_source=chatgpt.com)
- **Kubernetes metrics**

    - CPU charts.
    - Memory charts.
    - Cluster/node resource information.
    - Integrates with Kubernetes Metrics API / metrics-server.
    - Prometheus-aware metrics functionality in supported configurations. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)
- **kubectl access**

    - Browser-accessible Kubernetes shell.
    - Portainer acts as an authenticated Kubernetes API proxy in supported configurations.
    - User permissions applied through the Portainer/Kubernetes authorization layer. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)
- **Kubernetes RBAC / tenancy**

    - CE provides basic Admin/User Kubernetes access models.
    - BE provides granular Portainer RBAC.
    - Environment Administrator role.
    - Operator role.
    - User role.
    - Helpdesk role.
    - Roles mapped to appropriate Kubernetes cluster/namespace bindings.
    - Different users/teams can receive different roles per environment.
    - Namespace access control.
    - Cluster-level and environment-level tenancy. [Portainer Docs](https://docs.portainer.io/advanced/kubernetes-roles-and-bindings?utm_source=chatgpt.com)
- **User and team management**

    - Local users.
    - Teams.
    - Associate users with teams.
    - Assign environment access.
    - Assign namespace access.
    - Centralized user management.
    - BE: granular role-based access controls across resources/environments. [Portainer Docs](https://docs.portainer.io/admin/user/roles?utm_source=chatgpt.com)
- **Authentication / SSO**

    - Local authentication.
    - OAuth/OIDC providers.
    - LDAP.
    - BE: Active Directory integration.
    - BE: automatic AD user synchronization.
    - BE: preconfigured SSO provider templates.
    - Centralized enterprise authentication options. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)
- **RBAC — Business Edition**

    - Fine-grained roles.
    - Roles applied per environment.
    - Users and teams.
    - Environment Administrator.
    - Operator.
    - Helpdesk.
    - User roles.
    - Same person can hold different roles on different environments.
    - Central RBAC over Docker/Kubernetes resources.
    - Kubernetes bindings generated/managed by Portainer. [Portainer Docs](https://docs.portainer.io/admin/user/roles?utm_source=chatgpt.com)
- **Activity/audit logs — Business Edition**

    - Authentication logging.
    - User activity logging.
    - Administrative activity trail.
    - Export logs externally.
    - Syslog/SIEM integration. [Portainer Docs](https://docs.portainer.io/admin/logs?utm_source=chatgpt.com)
- **Fleet management — Business Edition**

    - Manage large groups of clusters/hosts from one control plane.
    - Environment groups.
    - Edge groups.
    - Tags.
    - Apply configuration/policy across multiple environments.
    - Docker, Kubernetes and edge fleet management.
    - Governance at fleet/group scope. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)
- **Policy management — Business Edition**

    - Fleet governance policies.
    - Apply policies to environment groups.
    - Automatic reconciliation/remediation of policy drift.
    - Docker setup policies.
    - Kubernetes setup policies.
    - Registry policies/governance.
    - Resource/access policies.
    - Consistent configuration across large fleets. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)
- **Kubernetes admission/security policies — Business Edition**

    - Pod Security Standards.
    - Admission controls.
    - Portainer can deploy/manage OPA Gatekeeper for policy enforcement.
    - Portainer manages policy definitions/reconciliation for administrators. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)
- **Resource quotas — Business Edition**

    - Kubernetes resource quotas.
    - Limit CPU/memory/resources per namespace/team.
    - Quota enforcement.
    - Guardrails for self-service deployments. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)
- **Code-based deployment enforcement — Business/advanced environments**

    - Enforce deployment from declarative code.
    - Hide form-based application creation.
    - Optionally retain the web editor.
    - Optionally allow custom templates.
    - Optionally permit manifest URLs.
    - Helps establish Git/IaC as source of truth. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)
- **Change windows — Business Edition**

    - Define time periods when GitOps changes may be applied.
    - Changes detected outside the permitted window wait until the window.
    - Can align deployments with ITSM/change-management processes. [Portainer Docs](https://docs.portainer.io/user/docker/host/setup?utm_source=chatgpt.com)
- **Edge computing**

    - Edge Agent Standard.
    - Edge Agent Async.
    - Useful for NAT/firewall-restricted sites.
    - Remote Docker environments.
    - Intermittently connected environments.
    - Edge groups.
    - Edge Stacks.
    - Edge Jobs.
    - Edge Configurations.
    - GitOps-based Edge stacks.
    - Per-device/per-group Git-managed configuration in BE. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)
- **Edge Stacks**

    - Deploy Compose/stack definitions to many Edge environments.
    - Target environment/edge groups.
    - Git-based source.
    - GitOps synchronization in BE.
    - Environment-specific configuration.
    - Apply workloads across a distributed fleet. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)
- **Edge Jobs**

    - Execute jobs/scripts across selected Edge nodes.
    - Centralized execution over remote infrastructure.
    - Scheduling/management features depending on edition.
- **Templates / self-service**

    - Allow non-platform teams to deploy pre-approved applications.
    - Parameterized templates.
    - Central app catalog.
    - Helm catalog.
    - Governance through quotas and access controls.
    - Particularly extensive in BE. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)
- **Environment grouping**

    - Environment groups.
    - Tags.
    - Group-wide access.
    - Group-wide policy application.
    - Group-wide Edge workload targeting.
    - Useful for dev/staging/prod, customer, location, or business-unit segmentation.
- **Backups**

    - Portainer data backup.
    - Restore Portainer configuration.
    - BE: scheduled backups.
    - BE: automatic remote backup to supported object stores such as S3/Azure Blob depending on current configuration.
    - Disaster recovery workflows. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)
- **Observability / day-2 operations**

    - Container logs.
    - Pod logs.
    - Exec/console sessions.
    - Container statistics.
    - Kubernetes metrics.
    - Environment status.
    - Workload/application status.
    - New-image indicators.
    - Current enterprise product line includes integrated monitoring/alerting capabilities around Prometheus/Alertmanager. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)
- **API**

    - Portainer HTTP API.
    - Automate environment/container/stack administration.
    - Integrate Portainer into external systems.
    - Kubernetes API proxy functionality.
    - Machine-oriented management integration capabilities.
- **TLS/security**

    - HTTPS for Portainer server.
    - Custom certificates.
    - Self-signed certificate support.
    - TLS to Docker endpoints.
    - Secure Agent communication.
    - Environment-specific security restrictions.
    - Edge connections designed for remote/NAT environments. [Portainer Docs](https://docs.portainer.io/start/install/server/kubernetes/baremetal?utm_source=chatgpt.com)
- **Deployment methods for Portainer itself**

    - Docker Standalone.
    - Docker Swarm.
    - Kubernetes.
    - Helm.
    - Kubernetes YAML manifests.
    - Linux/Windows deployment options depending on runtime.
    - Agent and Server can both run containerized. [Portainer Docs](https://docs.portainer.io/start/install/server/kubernetes/baremetal?utm_source=chatgpt.com)
- **Business support / commercial features**

    - Commercial support.
    - Business Edition licensing.
    - First three BE nodes currently available under Portainer's free three-node offering.
    - CE remains open-source and community-oriented. [Portainer](https://www.portainer.io/install?utm_source=chatgpt.com)
