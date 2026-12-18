# Run Playbook

Run Playbook starts a check of an Ansible environment's playbook (check mode), as the Flow's owner, with their rights. A check is not read-only: it connects to the hosts, gathers facts and runs tasks marked to run in check mode. A Flow's check connects to the hosts only as the environment's Check Login, and only when an administrator turned on **Automatic Checks On Hosts** for it; otherwise it checks the syntax and lists the hosts and tasks, connecting to nothing. A Flow never asks for a Check On Hosts.

The node only starts the check and does not wait for it. It never runs the playbook for real: that is asked for on the check and approved by people in the web app ([Infrastructure as Code](../IAC.md#ansible)).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Environment (`environment`) | The environment's ID, from IaC Projects. | none |
| Commit (`commit`) | A full commit SHA to check. | the branch's newest |
| Limit to hosts (`limit`) | Hosts or groups of the environment's inventory, separated by commas, such as `tag_web,db-01`. | all hosts |
| Tags (`tags`) | Playbook tags to run, separated by commas. | all tags |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, one item per input item:

```json
{"run": {"id": "…", "state": "queued", "limit": "tag_web", "...": "..."}, "link": "#IaC%20runs?run=…"}
```

## Limits and Errors

- **Environment** is required.
- At most 50 hosts or groups and 20 tags; each is letters, digits, `.`, `_`, `-` and `*`.
- On an OpenTofu or Terraform environment the node starts a plan and says so in the run log; limits and tags are refused there.
---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Infrastructure as Code](../IAC.md)
