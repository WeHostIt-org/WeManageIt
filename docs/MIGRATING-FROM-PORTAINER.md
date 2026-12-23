# Migrating from Portainer

WeManageIt reads a Portainer installation through its API, shows a plan, and creates what you select. Stacks and containers that run are adopted where they are. [Importing](IMPORT.md) describes every screen; this page is the order to do things in.

## What becomes what

| Portainer | WeManageIt |
|---|---|
| Docker environment | [Environment](CONNECTIONS.md): an agent, or Docker over TLS |
| Environment group and tags | Environment tags, and [Fleets](FLEETS.md) for working on many at once |
| Compose stack (editor, upload or Git) | [Stack](STACKS.md) or Git Stack, with its environment variables |
| Standalone container | [Container](CONTAINERS.md), with its settings read from the engine |
| Networks and volumes | The same; data in volumes stays where it is |
| Registry | [Registry](REGISTRIES.md); enter its password again |
| Users | Disabled accounts, which you enable after setting a password or single sign-on |
| Teams and access control | [Groups and rights](PERMISSIONS.md), set up again |
| Kubernetes environment | [Kubernetes cluster](KUBERNETES.md), connected again |
| App templates | [Catalogs](TEMPLATES.md#catalogs): a Portainer-format template list can be added by its address |

## Steps

1. Make an access token for an administrator in Portainer, under **My account → Access tokens**.
2. Install the WeManageIt [agent](AGENT-SETUP.md) on each Docker host. It runs beside the Portainer agent.
3. Open **Integrations → Import**, read the source and map each Portainer environment to its Server here.
4. Review the plan and import.
5. Enter what Portainer never gives out: registry and Git passwords.
6. Manage the Stacks here from now on, and stop Portainer once you no longer need it. The containers it started keep running.

## What you gain

Everything is included: single sign-on, roles and rights, an audit trail and registry management have no paid tier. Beyond containers there are backups, monitoring, status pages, automation, vulnerability scans and a work tracker.

## What is different

- **Rights** are given per action and resource, not by an ownership setting on each container.
- **Edge agents** become ordinary agents, which always connect outbound, or [asynchronous agents](AGENT-SETUP.md#asynchronous-agents-and-kubernetes) for links that come and go.
- **PostgreSQL and Valkey** run beside Core, so WeManageIt is more than one container and needs more memory than Portainer.

## What does not come over

Custom templates, Edge stacks and groups, Swarm and Kubernetes stacks, identity provider settings, webhooks and activity logs. The plan lists what it met.
