# SSH

SSH runs a command on any host by its address, over SSH, and gives you its stdout, stderr and exit code. Use it for hosts that do not run the WeManageIt agent, such as network appliances, rented servers or a jump host. For agent-managed Servers, use [Run Command on Server](run-command-on-server.md).

The node logs in with an [SSH Credential](../CREDENTIALS.md#ssh-credentials), which holds the user, a private key or password, the hosts' pinned host keys and the hosts it may reach. Each run asks for an Approval first, unless the Credential runs unattended ([Approvals](#approvals)).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| SSH Credential (slot `credential`) | Required. The SSH Credential to log in with. | none |
| Host (`host`) | Required. A host name or address, or `host:port`, such as `web1.example.com`. It must be one of the Credential's allowed hosts. | none |
| Port (`port`) | The SSH port, when **Host** gives none. | `22` |
| Command (`command`) | Required. Run by the login's shell; it may span lines, up to 64 KiB. | none |
| Working directory (`cwd`) | Change to this directory before running the command. | none |
| Timeout (seconds) (`timeout`) | How long each command may run, 1 to 3600. | `60` |
| Fail on a non-zero exit code (`failOnError`) | Fail the node when a command exits with a code other than 0, or times out. | off |
| Approvers (`approvers`) | The groups who may approve each run. Empty is the workspace admins. | none |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. | `86400` (24 hours) |
| Not whoever started the run (`approverNotStarter`) | The person the run acts as may not approve it. | on |
| Require Recent Sign-In (`requireRecentSignIn`) | The approver signs in again before approving; the resume link no longer answers it. Always on and locked: SSH runs commands on any host it reaches. | on, locked |

The parameters are evaluated for each input item, so one run can send different commands, or the same command to different hosts.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per command, paired with its input item:

```json
{"host": "web1.example.com", "port": 22, "command": "systemctl is-active nginx", "exitCode": 0, "stdout": "active\n", "stderr": "", "timedOut": false, "durationMs": 184}
```

`stdout` and `stderr` each keep the last 256 KiB; when either was cut, the item has `"truncated": true`. A command that timed out is killed and has `"timedOut": true` and `"exitCode": null`.

The node opens one SSH connection per host and runs each command in a session of its own, one after the other. A command whose outcome was saved is not run again when the run resumes.

### Host Keys

The node connects only when the host shows one of the Credential's pinned host keys. **Host keys** takes `known_hosts` lines (`host key-type key`) or `SHA256:` fingerprints, one per line. A host with an unknown key fails the node with the line to add, for example:

*the host key of web1.example.com:22 (SHA256:…) is not pinned in the SSH Credential ops-ssh; if this is the right host, add this line to its host keys: web1.example.com ssh-ed25519 AAAA…*

Check the fingerprint against the host (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) before you add it. A key that differs from the pinned one fails the node and is never trusted.

### Private Networks

The node reaches only the Credential's allowed hosts, and dials through Core's egress guard, as [HTTP Request](http-request.md#private-networks) does:

- Cloud metadata addresses, such as `169.254.169.254`, are always refused.
- Private, loopback, link-local and carrier-grade NAT addresses are refused, unless an instance administrator saved the Credential last, or an instance administrator allowed the host in **Settings → Flows → Private Hosts**.

### Approvals

SSH is an infrastructure node: every run asks for one Approval for all its commands, titled for example *Run `systemctl restart nginx` on web1.example.com:22 over SSH as deploy*, or *Run titled for example *Run `systemctl restart nginx` on web1.example.com:22*, or *Run &lt;n&gt; commands over SSH*lt;ntitled for example *Run `systemctl restart nginx` on web1.example.com:22*, or *Run &lt;n&gt; commands over SSH*gt; commands over SSH*. The change calendar checks each command as an automation (`ssh.command`). The node fails before asking when the calendar blocks it now.

When an instance administrator saved the SSH Credential last with **Run without an Approval** on, runs skip the Approval; the change calendar still applies. Anyone else who saves the Credential turns this off until an instance administrator saves it again.

Each command is audited as `flow.node.ssh.command`, with the host, user, command, Credential, outcome and who approved it (or that it ran unattended). Secrets never reach items, expressions, logs or the audit.

## Limits and Errors

- At most 100 commands in one run of the node.
- A command that is empty or over 64 KiB fails the node.
- With **Fail on a non-zero exit code**, a non-zero exit fails the node with *the command exited with &lt;code&gt; on &lt;host:port&gt;*, and a timeout with *the command timed out on &lt;host:port&gt;*.
- A host outside the Credential's allowed hosts fails the node, naming the host.
- In [evaluations](../FLOW-EVALUATIONS.md), the node is never run: it reaches hosts outside WeManageIt.

---

[Flow Nodes](README.md) · [SFTP](sftp.md) · [Git](git.md) · [Flows](../FLOWS.md)
