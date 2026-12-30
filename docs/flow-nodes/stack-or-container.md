# Stack or Container

Stack or Container starts, stops, restarts, deploys or lists the Stacks and containers of the tenant the Flow belongs to. It is offered [inside a tenant](../FLOWS.md#inside-a-tenant) only; Flows of the platform use [Stack](stack.md). Use it to restart an application every night, or to deploy a Stack when a webhook says a new version is out.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| What (`kind`) | `stack` or `container`. | `stack` |
| Action (`action`) | `start`, `stop`, `restart`, `deploy` or `list`. Deploy is for Stacks. | `restart` |
| Name (`name`) | The Stack's or container's name. Not for `list`. | none |
| Server (`server`) | The server's name, needed when more than one server has something of that name. With `list` it keeps only that server's. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: `{id, name, server, action}`, or with `list` one item per Stack or container: `{id, name, server, serverId, state}`.

The node runs once per input item by default. It makes the calls the tenant's **Stacks** and **Servers** pages make, as the person the run acts as.

## Limits and Errors

- **Name** is required for every action except `list`, and only a Stack can be deployed.
- A name the tenant does not have fails the node, and so does one that several servers have while **Server** is empty.
- The person's role and servers, the workload policy, the tenant's quotas and the Change Calendar are checked as they are on the pages, and a refusal fails the node with its message.
- `list` leaves out the containers of a server that does not answer, and says so in the run's log.
- On the platform the node fails.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Stacks Inside a Tenant](../TENANTS.md#stacks)
