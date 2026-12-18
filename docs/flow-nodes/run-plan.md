# Run Plan

Run Plan starts a plan of an infrastructure-as-code environment, as the Flow's owner, with their rights: they must be allowed to start plans of the project and run on its runner. Use it to plan after another system changes, or on a schedule of your own.

The node only starts the plan and does not wait for it. It never applies: an apply is asked for and approved by people in the web app ([Infrastructure as Code](../IAC.md#applies)). An environment of an Ansible project starts a check instead; use [Run Playbook](run-playbook.md) to limit it.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Environment (`environment`) | The environment's ID, from IaC Projects. | none |
| Commit (`commit`) | A full commit SHA to plan. A commit that is not on the project's branch is planned without Credentials or secrets. | the branch's newest |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, one item per input item:

```json
{"run": {"id": "…", "state": "queued", "...": "..."}, "link": "#IaC%20runs?run=…"}
```

`run` is the run as the API returns it, and `link` its address in the app.

## Limits and Errors

- **Environment** is required.
- An environment the owner may not see answers as missing; one whose project already has ten runs waiting fails the node.
---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Infrastructure as Code](../IAC.md)
