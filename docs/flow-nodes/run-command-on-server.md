# Run Command on Server

Run Command on Server runs a one-line command on agent-managed Servers, each in a terminal session of its own that closes afterwards, after an Approval. Use it for a quick operational step, such as restarting a service or clearing a cache, on one Server or a group of them.

Run Command on Server is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Servers (`servers`) | The Servers, by name or ID, as a list or names separated by commas. | none |
| Command (`command`) | One line, up to 4,096 bytes, such as `systemctl restart nginx`. | none |
| Shell (`shell`) | The shell to run it in. Empty is the terminal settings' default. | none |
| Timeout (seconds) (`timeout`) | How long the command may run, 1 to 600. | `60` |
| Fail on a non-zero exit code (`failOnError`) | Fail the node when the command exits with a code other than 0, or times out. | on |
| Approvers (`approvers`) | The groups who may approve each run. Empty is the workspace admins. | none |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. | `86400` (24 hours) |
| Not whoever started the run (`approverNotStarter`) | The person the run acts as may not approve it. | on |
| Require Recent Sign-In (`requireRecentSignIn`) | The approver must have signed in within the last five minutes, or confirm it's them, before approving. This node changes infrastructure, so the switch is always on and locked. | on (locked) |

The parameters are evaluated for each input item.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per Server, paired with its input item:

```json
{"server": {"id": "...", "name": "prod-1"}, "command": "systemctl restart nginx", "exitCode": 0, "output": "...", "timedOut": false}
```

`output` is the last 256 KiB of what the command printed.

All the node's commands share one Approval, titled for example *Run `systemctl restart nginx` on Server prod-1*, or *Run commands on &lt;n&gt; Servers*. Each command is audited as `flow.node.server.command`, with the command. The change calendar checks it as an automation.

A command whose outcome was lost when Core restarted is not run again; the node fails and asks you to check the Server.

## Limits and Errors

- At most 64 Servers in one run of the node.
- A command with a line break, or over 4,096 bytes, is refused at save, or fails the node when it comes from an expression.
- With **Fail on a non-zero exit code**, a non-zero exit fails the node with *the command exited with &lt;code&gt; on Server &lt;name&gt;*, and a timeout with *the command timed out on Server &lt;name&gt;*.
- The node fails before asking when the run's owner may not open a terminal on a Server, or the change calendar blocks it now.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Flows](../FLOWS.md)
