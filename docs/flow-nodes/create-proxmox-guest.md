# Create Proxmox Guest

Create Proxmox Guest makes a Proxmox VE virtual machine or container the way the create wizard does, from a provisioning profile or a template, after an Approval. Use it to add capacity or a test machine as one step of a Flow.

Create Proxmox Guest is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first. Its Approval is fixed, whatever the Flow says: only an administrator who did not start the run approves, signed in as themselves in the app, with a recent sign-in, because that Approval stands in for the recent sign-in the create wizard asks a person for.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Cluster (`cluster`) | The Proxmox cluster, by name or ID. | none |
| Kind (`kind`) | `qemu` (a virtual machine cloned from a template) or `lxc` (a container). | `qemu` |
| Profile (`profile`) | A provisioning profile's ID; its steps run on first boot. Empty creates the guest without one. | none |
| Template ID (`template`) | Virtual machines: the template to clone. | none |
| Container Template (`osTemplate`) | Containers: a volume such as `local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst`. | none |
| Node (`node`), Storage (`storage`), Bridge (`bridge`) | Where it runs, its disk and its network. | `vmbr0` for the bridge |
| VLAN Tag (`vlan`) | The network card's VLAN tag; empty for none. | none |
| Cores (`cores`), Memory (MiB) (`memoryMiB`), Disk (GiB) (`diskGiB`) | Its size. | 2 cores, 2048 MiB |
| Name (`name`) | Empty takes the profile's naming pattern. | none |
| Tags (`tags`) | Proxmox tags. | none |
| Address (`ipMode`), Network (`network`), Static Address (`address`) | DHCP, the next free address of a registry network (`pool`), or a static one. | `dhcp` |
| Start it (`start`) | Start the guest once it is made. | on |
| Wait until it finishes (`wait`) | Follow the creation to its end. Off carries on once it is queued. | on |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. There is no Approvers or Not whoever started the run setting: see above. | `86400` (24 hours) |
| Require Recent Sign-In (`requireRecentSignIn`) | Always on and locked: the approver signs in again before approving, as for every node that changes infrastructure. | on, locked |

Every parameter is evaluated for each input item, so one run can create a guest per item.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, paired with it:

```json
{"job": "<execution ID>", "state": "succeeded", "label": "Create web-01 on pve1", "log": "...", "seconds": 140, "guest": {"name": "web-01", "node": "pve1", "address": "10.0.0.21", "cluster": "<cluster ID>"}}
```

Before asking, the node plans each guest, as **Dry Run** does in the create wizard. The Approval, titled *Create Proxmox guest &lt;name&gt;* or *Create &lt;n&gt; Proxmox guests*, shows each guest's whole plan: name, cluster, kind, template or container template, profile, node, storage, bridge and VLAN, cores, memory and disk, tags, whether it starts, address and gateway, backup job, and every action. Once approved, the node creates each guest with its planned name as the confirmation. Core plans it again then and refuses if anything differs from what was approved, the address included, or if the approver is no longer an active administrator. Each run is audited as `flow.node.proxmox.provision`, and the creation as `proxmox.provisioning.create` with who approved it.

## Limits and Errors

- The guest is internal only: a Flow never publishes it through a proxy. Expose it from its page.
- The node fails before asking when the person the run acts as may not create guests, the change calendar blocks it, the plan fails (an unknown node, template or storage), another guest already has the name, or the profile needs values the node does not give.
- A plan that changed between the Approval and the creation (another address free in the pool, a changed profile) fails the node: run it again for a new Approval.
- A rejected or expired Approval fails the node, and so does a creation that fails while the node waits for it. A lost agent task ends as outcome unknown, never as a success.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Proxmox provisioning](../PROXMOX-PROVISIONING.md)