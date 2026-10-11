# Proxmox VE

WeManageIt reads Proxmox VE clusters: their nodes, virtual machines, LXC containers and storage, and which guests live on which storage. It uses an API token with a read-only role, so discovery cannot change anything on the cluster.

## Create a scoped token

On the cluster (Datacenter → Permissions):

1. Create a user for WeManageIt, such as `wemanageit@pve`.
2. Give it the **PVEAuditor** role on `/`. PVEAuditor reads every node, guest and storage, and changes nothing.
3. Create an API token for it, such as `discovery`. Either turn **Privilege Separation** off, so the token has the user's role, or give the token the same PVEAuditor role on `/`.
4. Copy the token's secret; Proxmox shows it once.

## Add the cluster

In **Infrastructure → Proxmox**, **Add cluster**:

| Field | Value |
|---|---|
| Address | The cluster's HTTPS address, such as `https://pve.example.org:8006`; any node of the cluster |
| Token ID | `user@realm!name`, such as `wemanageit@pve!discovery` |
| Token secret | Write-only: it is sealed like other credentials and never returned. Leave it empty when editing to keep it |
| Certificate fingerprint | For the default self-signed certificate: its SHA-256 fingerprint (node → System → Certificates), with or without colons. WeManageIt then trusts that certificate alone. Empty: the certificate must be publicly trusted |

## Discover

**Discover** reads the cluster now and keeps what it found, with the time:

- **Nodes**: status, CPU use of their cores, memory.
- **Virtual machines and containers**: ID, name, type, node, status (running, stopped, template), tags, CPU and memory use, and their **storage volumes**, from each guest's disks and mount points (`scsi0`, `rootfs`, `mp0`…). CD-ROMs and host bind mounts are not storage volumes. A guest whose configuration the token may not read says so.
- **Storage**: type, content, use, whether it is shared, and the guests with volumes on it (local storage for its own node's guests, shared storage for any node's).

When discovery fails, the cluster shows why: a refused token, a role missing on a path, an unreachable address, or a certificate that does not match the pinned fingerprint. The last inventory is kept.

## API

- `GET /api/proxmox`: clusters, without secrets, with the time and error of the last discovery.
- `POST /api/proxmox`, `PUT /api/proxmox/{id}` (current version), `DELETE /api/proxmox/{id}`.
- `POST /api/proxmox/{id}/discover`: discover now; `GET /api/proxmox/{id}/inventory`: the last inventory.

All need an administrator.

## Verification

Discovery is tested against a fake of the Proxmox VE API over TLS that checks the token header, with a pinned self-signed certificate, a guest the token may not read, local and shared storage, a wrong pin and a refused token. Live acceptance against a real cluster is tracked as PROXMOX-LIVE.
