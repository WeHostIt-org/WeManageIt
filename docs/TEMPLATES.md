# Application templates

**Infrastructure → App templates** deploys applications from templates: Compose stacks to Docker environments and manifests to Kubernetes clusters. Administrators deploy any template anywhere; through published **catalogs**, operators deploy approved templates to the environments of their [groups](FLEETS.md) themselves, within guardrails. Source product names (Portainer's App Templates, Custom Templates and BE catalog features) identify requirements; this is not Portainer compatibility.

## Templates

| Source | What it is |
|---|---|
| Built-in | Shipped with WeManageIt (IDs `builtin:<name>`): NGINX, PostgreSQL, MariaDB, Redis, WordPress, Uptime Kuma, Gitea, Grafana, Prometheus, MinIO, Adminer, and Kubernetes web and Redis applications. Read-only; opening one starts a custom copy. |
| Community | Imported from a template list in the Portainer App Templates format (versions 2 and 3), from an https URL (public addresses only) or pasted JSON. Container templates become Compose templates named `community-<title>` with their environment variables as parameters; importing again updates them. Stack templates that keep their Compose file in Git are skipped with the reason: add the repository and create a custom template. |
| Custom | Written by administrators. |

A template is a Compose file or a Kubernetes manifest (several documents separated by `---`) plus **parameters**: a name, label, description, type (text, number, yes/no, password or choice), default, required flag and options. Reference a parameter as `${NAME}`.

Values are substituted **inside YAML values after the file is parsed**, so a value can never add keys, list items or documents, whatever characters it contains. A value that replaces a whole plain value keeps its type (`replicas: ${REPLICAS}` stays a number); anything else is a string. Because the template is parsed first, quote references inside flow collections: `labels: {app: "${NAME}"}`, not `{app: ${NAME}}`. References to names that are not parameters stay in the file for Compose to resolve. A template must render and parse with its defaults to be saved; **Preview with Defaults** shows the result.

### Predefined values

A parameter marked **Predefined** keeps its default: people deploying can neither see nor change it. A catalog can also predefine values per template (for example a shared database password or an internal registry), overriding the template's. Administrators deploying directly may change any value.

## Catalogs

A catalog is a named set of templates with their predefined values, the groups it deploys to and a published switch.

- **Published** catalogs are visible to everyone. Templates there show their parameters, without definitions or predefined values.
- **Deploys to groups** limits where the catalog deploys. With none chosen, it deploys to any environment the person operates through a group.
- Self-service deployments from a catalog run with the authority of the administrator who last saved it, as Schedules do: it must remain an active administrator. Executions are labelled "requested by" the person.

## Deploying

**Deploy** asks for the environment (Docker environments for Compose templates, clusters for Kubernetes ones), a name and the parameters.

- **Compose**: the rendered file becomes a Compose stack named after the deployment, deployed as an execution. A stack with that name must not exist already.
- **Kubernetes**: objects are applied with server-side apply (field manager `wemanageit`) in the chosen namespace (default: the name), which is created when missing. Objects with their own namespace keep it. Clusters connected through an agent are read-only, so Kubernetes templates need a cluster connected with credentials.

People who are not administrators deploy only from a published catalog, only to environments they **operate through group access** (see [Group-wide access](FLEETS.md#group-wide-access)), and only to the catalog's groups.

### Guardrails

The **self-service guardrails** of the [governance policies](FLEETS.md#governance-policies) covering an environment apply to these deployments, whether or not the policy is enforced (several policies combine, the strictest winning):

- **Disable** self-service deployments there;
- **Allowed catalogs**, by name;
- a required **name prefix**;
- a **limit per person** across the environments of the environment's groups (pending and active deployments count);
- **Require approval**: the deployment waits under **Deployed** (**My Applications** for people who are not administrators) until an administrator approves it (it then runs as that administrator) or rejects it with a note.

Enforced policies also check the rendered definition (registries, Docker setup and Kubernetes setup rules) for everyone, administrators included, and block deployments that break them.

## Following and removing

**My Applications** (**Deployed**, with all deployments, for administrators) lists each deployment with its state: waiting for approval, deploying, deployed, deployment failed, rejected or removed. Administrators open the execution for its output. **Remove** withdraws a pending request, or takes the application down: `docker compose down` (named volumes are kept) and the stack is forgotten, or the Kubernetes objects it applied are deleted (the namespace is kept). The person who deployed it can remove it while they still operate the environment; administrators always can. Removed deployments stay listed for 7 days.

## In the desktop app

The desktop app shows App Templates as the browser does, with the same tabs and counts. Deploying, approving, rejecting, withdrawing and removing deployments, importing a community list, and creating and editing catalogs all happen in the app. The template editor opens in the app's web view, and deleting a template or a catalog stays in the browser because it is permanent.

## API

Routes are under `/api/templates` (templates, `import`, `{id}/preview`, `catalogs`, `deploy`, `deployments`); see the [API reference](API.md) and `docs/openapi.json`.
