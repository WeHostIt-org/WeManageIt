# Agent Library

The Agent Library holds what the AI agents of a workspace share: saved agent configurations, the sandbox templates agents and scripts run in, and the volumes that keep their files between runs. Open it from **Automation**, **Agent Library**.

Members of the workspace see the lists. Developers and administrators of the workspace add and change entries, and only they can read the files in a volume.

## Configurations

A configuration is an [AI Agent](flow-nodes/ai-agent.md) without its prompt: the model Credential, model, system prompt, limits, web search and tools. Make one in either place:

- **New Configuration** on the page, with **Add a Tool** for the Flow nodes the agent may call.
- **Save to Agent Library** in the Node Details of an AI Agent in a saved Flow. The agent's tools go with it, and so do the tools of agents it uses as tools.

In a Flow, choose it under **Configuration** on an AI Agent. The settings it gives then disappear from the node; the prompt, the memory and the reply's form stay with each Flow. Tools connected to that agent are added to the configuration's own.

- **Versions.** Every save makes a version. A Flow uses the newest one when its run starts; **Stay on version**, under Options, keeps it on another. **Versions** on the page lists them and loads one back into the form.
- **Rights.** A run needs the same rights as if the settings were written in the Flow, for the person who runs it and for whoever last saved the configuration.
- **Limits.** The agents inside a configuration cannot use configurations. A configuration that a Flow uses cannot be removed.

**Evaluate** runs an [Evaluation](FLOW-EVALUATIONS.md) of a Flow that uses the configuration with the settings as they are in the form, before you save them. It needs the right to edit that Flow.

## Sandbox Templates

A template says which container something runs in: the image, memory, CPUs, processes, time limit, network, user, container runtime (such as `runsc`), read-only root and Docker server. Choose it in these places:

- A script's **Settings**, under **Isolation**, and the same settings of a script step in a Flow.
- A [Code](flow-nodes/code.md) node that runs in an Action runtime.
- A [Coding Agent](flow-nodes/coding-agent.md).

The run gets the template as it is when it starts, so a change reaches every later run without saving the scripts again. A template in use cannot be removed.

| Setting | Notes |
|---|---|
| Image | Empty uses the script's own image, and `node:24-bookworm` for a Coding Agent. |
| Server | Empty uses the [Default Docker Server](SCRIPT-ISOLATION.md#defaults-and-requirement). To choose one you need the right to run on it. |
| Time Limit | The shorter of this and the script's own timeout applies. |
| Network | Full or none. A Coding Agent needs a network, because it reaches its model through Core. |
| Also readable, Also writable | Folders of the server. Only an instance administrator adds them. |

A script in a template runs on the template's server, also for people who may not use that server elsewhere: whoever chose the server for the template had that right. Every template drops all capabilities and sets `no-new-privileges`, as [container sandboxes](SCRIPT-ISOLATION.md#sandboxes) do. SQL and SSH scripts, scripts on Server hosts and scripts with a worker tag take no template.

## Volumes

A volume is a folder on one Docker server that outlives the run: a Git checkout, a package cache, or a coding agent's memory and session. Scripts in a container mount up to four, at a folder of the run's directory such as `data` or at a path such as `/workspace`. System folders cannot be covered.

- **One run at a time.** While a run uses a volume, the next one that needs it waits, and its log says so.
- **Server.** The runs that use a volume must run on its server. A template or script set to another server is refused with that reason.
- **Limit.** The size is measured after each run. A run does not start while the volume holds more than its limit; raise the limit to let a run in that cleans up. The limit does not stop a run that is already writing.
- **Copy To.** After each run, new and changed files are copied to that folder of the [workspace's storage](AUTOMATION-STORAGE.md), and files deleted from the volume are deleted there. `node_modules`, `.cache` and `.npm` are left out, and so are links. A failed copy shows on the Volumes tab and does not fail the run.
- **Browse** lists the files, and downloads one of up to 16 MB.
- **Delete Volume** deletes the files on the server. When the server is gone, **Forget It** drops only the entry.

A backup of Core or a tenant export does not hold the files in volumes. Use **Copy To** for files you must not lose.

## Artifacts

**Copy Artifacts To** in a script's Isolation settings, or on a Coding Agent, names a folder of the workspace's storage. Files that the run leaves in the folder `WMI_ARTIFACTS` names are copied to `<folder>/<execution>/` when it ends, also when it failed. Up to 10,000 files and 1 GiB are copied. A copy that fails, or a workspace without storage, fails the run, because its files would be lost.

## API

`/api/agent-library/configurations`, `/api/agent-library/sandboxes` and `/api/agent-library/volumes`; see the [API reference](API.md). In a script's settings the fields are `sandboxTemplate` (the template's ID), `volumes` (`[{"name": "orders-repo", "path": "/workspace"}]`) and `artifacts` (`{"to": "builds"}`).
