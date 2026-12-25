# Migrating from Windmill

Scripts and Flows can be imported. Resources, variables, schedules and apps are set up again. Nothing runs until you test or run it.

## What becomes what

| Windmill | WeManageIt | How |
|---|---|---|
| Script | [Action](ACTIONS.md), under **Automation → Scripts** | **Import From Windmill** |
| Flow | Outline [Flow](FLOWS.md) | Import its [OpenFlow](FLOWS.md#openflow) document |
| Resource and resource type | [Resource](AUTOMATION-RESOURCES.md) and [Credential](CREDENTIALS.md) | By hand |
| Variable and secret | [Shared value](SHARED-CONFIGURATION.md) | By hand |
| Schedule | [Schedule](SCHEDULES.md) | By hand |
| Webhook and HTTP route | [Trigger](TRIGGERS.md) and [HTTP route](HTTP-ROUTES.md) | By hand; the addresses change |
| App | [App](APPS.md) | Built again |
| Worker group and tags | [Worker groups and tags](WORKERS.md#worker-groups-and-tags) | By hand |
| Data tables | [Data tables](AUTOMATION-DATA-TABLES.md) | By hand |
| Workspace, folders | [Workspace](WORKSPACES.md); a script's folder is kept | Folders come with the scripts |

## Steps

1. Run `wmill sync pull` into an empty folder.
2. Open **Automation → Scripts**, choose **Import From Windmill** and pick the folder. The review lists what needs attention per script.
3. Make the resources, Credentials and shared values your scripts use.
4. Replace calls to Windmill's client, such as `wmill.getResource`. An Action gets its inputs as arguments and calls WeManageIt with its own [client](ACTIONS.md#calling-actions).
5. Import each Flow under **Flows**, **New Flow**, **Import**, and test it.
6. Make the schedules, turn them off in Windmill, and turn them on here.

## What you gain

Scripts and Flows sit next to the servers, Stacks, monitors and incidents they work on, with the same rights, approvals and audit trail.

## What is different

- An Action's code is rarely unchanged when it uses Windmill's client. Plain functions with arguments usually are.
- GraphQL scripts have no runtime here.
- The visual Flow Builder's own format is a [graph Flow](FLOWS.md#graph-flows). An imported Flow is an Outline Flow and can be [converted](FLOWS.md#converting-openflow-flows).

## What does not come over

Apps, run history, lockfiles, workspace members and their rights. [What Actions do not include](ACTIONS.md#not-included) is listed with them.
