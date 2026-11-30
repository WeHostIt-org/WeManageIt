# Azure Container Instances

**Infrastructure → Azure Containers** manages [Azure Container Instances](https://learn.microsoft.com/azure/container-instances/) container groups beside your servers. It calls the Azure Resource Manager REST API (`Microsoft.ContainerInstance`, API version 2023-05-01); there is no agent or Docker engine involved.

## Connecting a subscription

Create an app registration (service principal) and give it the **Contributor** role, or a custom role allowing `Microsoft.ContainerInstance/*`, on the resource groups you will use. Then **Connect Azure** with:

- tenant ID, client (application) ID and subscription ID;
- the client secret, stored encrypted with Core's master key and never shown again;
- optionally a default resource group and region for new container groups.

**Check Connection** signs in and lists container groups, and reports Azure's error when that fails. Core signs in with the OAuth client-credentials flow at `login.microsoftonline.com` for each use.

The desktop app has the same **Connect Azure** form, on the Azure Container Instances page.

## Container groups

The page lists every container group in the subscription, with its state, address (public IP or DNS name, and ports) and containers with their CPU and memory. Groups that WeManageIt created carry the tag `managed-by=wemanageit` and are marked "created here". Opening a group shows each container's state, restarts and exit code, the group's events, and container logs (the last 500 lines).

| Action | Who |
| --- | --- |
| View groups and details | Everyone signed in |
| Read logs | The roles allowed to read logs in Settings |
| Start, stop, restart | Operators and administrators |
| Create, delete, manage connections | Administrators |

Start and restart are applied by Azure in the background; the state updates when you refresh. Every change is recorded in Activity.

## Creating a group

**New Container Group** takes a name (lowercase letters, digits and hyphens), resource group, region and restart policy (Always, On failure or Never), then one or more containers:

- image, CPU (0.1–4 cores) and memory (0.1–16 GB);
- ports, such as `80, 443` or `53/UDP`;
- variables (`NAME=value`) and secure variables, which Azure keeps hidden and WeManageIt does not store;
- optionally a private registry server, username and password.

**Give the group a public IP address** with the containers' ports, and a **DNS name label** makes it reachable at `<label>.<region>.azurecontainer.io`. An existing group with the same name is never replaced; create returns 409.

## Limits

- Linux container groups only; Windows containers, virtual network (private) deployments, Azure Files volumes, GPUs, managed identities and confidential containers are not offered when creating, though existing groups using them are listed and can be started, stopped and deleted.
- Editing an existing group is not offered: delete and create it again.
- Per-region quotas (cores and memory per group) are Azure's; Azure's error is shown when a request exceeds them.

## API

`/api/aci/connections` (list, create), `/api/aci/connections/{id}` (update with the current `version`, delete), `/api/aci/connections/{id}/check`, `/api/aci/connections/{id}/groups` (list, create), `/api/aci/connections/{id}/groups/{resourceGroup}/{name}` (read, delete), `…/{start|stop|restart}` and `…/containers/{container}/logs?tail=`. See the [OpenAPI contract](openapi.json).

## Verification

`internal/modules/aci` `TestContainerInstances` runs against a fake Azure sign-in and Resource Manager: connection validation and encrypted secrets, the client-credentials sign-in, paged group listing, creation (the exact request body, including secure variables, DNS label, registry credentials and tags), refusal to replace a group, details with events, start, stop and restart, role checks, logs limited by the log setting, deletion, and a wrong secret reported by the check.

Live acceptance (`ACI-LIVE`) still requires a real subscription: creating public and private-registry groups, quotas, and start/stop/restart/delete in several regions.
