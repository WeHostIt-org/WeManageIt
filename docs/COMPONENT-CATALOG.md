# Component Catalog

**Automation → Component Catalog** holds scripts, Flows, apps and connection types to reuse. Adding one copies it into the workspace, where it is yours to change.

- **Approved Here**: components your own workspaces shared, approved by an administrator.
- **Community**: components that come with WeManageIt, and those of sources an administrator added.
- **Waiting for Review**: versions people shared that nobody approved yet. Administrators see all of them, others see their own.

Search by words, and filter by kind and source.

## Adding a Component

Workspace developers add components. **Add** first shows the code, what the component asks for (connections, secrets and the addresses in its code) and what to set after adding it. Give it a name, and choose the connection if it is a SQL script.

Added scripts, Flows and apps arrive without any credential, server or environment value. Set those the way you do for your own, then run or publish the item.

**Update** appears when the catalog has another version. It replaces the code and inputs of the workspace's copy and keeps its name, connections, credentials and settings. The copy's earlier versions stay in its history. If somebody edited the copy, the dialog says so and asks before it replaces the changes.

Deleting the copy has no effect on the catalog, and removing a component from the catalog has none on copies.

## Sharing a Component

**Share a Component** takes a script, Flow, app or connection type of the workspace, a sentence on what it does, what somebody sets after adding it, and a note to the reviewer. Workspace developers can share.

What stays in your workspace:

- credentials and connections chosen in Flow steps
- servers, environment values and SSH settings of scripts
- tables, data and publishing settings of apps

The names of environment variables and app tables are listed for whoever adds the component. A component that holds something that looks like a private key, access token or API key is refused. A script with an uploaded codebase cannot be shared; bundle it into one file first.

Sharing the same item again makes the component's next version. It replaces one that still waits; the approved version stays in the catalog until the new one is approved.

## Reviewing

Administrators approve components, version by version. **Review** compares the version with the approved one, file by file, and lists what it asks for. **Approve** offers it to every workspace. **Send Back** needs a note, which the person who shared it sees in **Waiting for Review**.

Whoever shared a version can withdraw it while it waits. An administrator removes a component with **Remove From Catalog** on its page. Sharing, reviews, additions and removals are in the audit log.

## Community Sources

WeManageIt comes with a small set of components that is updated with each release. Administrators add others under **Community → Manage Sources**, by the public `https` address of an index. WeManageIt reads the index when it is added and on **Read Again**. If that fails, what was read before stays and the source shows the error.

A source's components are not reviewed here. Add sources you trust; whoever adds a component sees its code first. Core downloads the index itself and sends nothing about your installation with the request.

### Publishing a Source

An index is one JSON file of at most 32 MiB and 2,000 components:

```json
{
  "components": [
    {
      "id": "check-addresses",
      "kind": "script",
      "name": "Check Web Addresses",
      "description": "Opens each address and lists the ones that fail or are slow.",
      "version": "1.0",
      "body": {
        "runtime": "deno",
        "script": "export async function main(addresses: string[]) { … }",
        "fill": ["The addresses to check"]
      }
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `id` | Small letters, digits and dashes. It stays the same between versions. |
| `kind` | `script`, `flow`, `app` or `resource_type` (a connection type). |
| `version` | Numbers and dots, such as `1.2`. A copy is offered an update when this differs from its own. |
| `body` | For a script `runtime`, `script`, `schema` and, as needed, `dialect`, `image` and `command`; for a Flow `graph` or `definition`; for an app `framework` and `files`; for a connection type `title` and `schema`. |
| `body.fill` | What somebody sets after adding it. |

You do not have to write an entry by hand: open a component and choose **Export** to download it as an entry for an index. Every entry is checked when the index is read, and one that cannot be used is named.

## API

`GET /api/workspaces/{id}/components` lists what a workspace sees, and the routes below it read, share, add, review, export and remove. Administrators manage sources under `/api/component-sources`. See the [API reference](API.md).
