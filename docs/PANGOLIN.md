# Pangolin

[Pangolin](https://docs.pangolin.net) owns routing, tunnels and network access: its sites (Newt connectors) reach your servers, and its public and private resources decide who reaches which workload. WeManageIt connects to an organization through Pangolin's [Integration API](https://docs.pangolin.net/manage/integration-api) to link that routing to the containers, Compose services and servers it manages. Pangolin stays authoritative for routing and access; WeManageIt's inventory stays authoritative for workloads.

## Connections

**Integrations → Pangolin → Add connection** (administrators):

- **Integration API address**: `https://api.your-domain.com/v1` for a self-hosted installation with the Integration API [enabled](https://docs.pangolin.net/self-host/advanced/integration-api), or `https://api.pangolin.net/v1` for Pangolin Cloud. `/v1` is added when missing. Only HTTPS is accepted.
- **Organization ID**: as it appears in Pangolin's addresses, such as `acme`.
- **API key**: create one under the organization's **API Keys** with only the permissions you use. Reading sites, resources, targets and domains is enough to start; later features say which permissions they need. Enter the key, or name a secret **shared value** that holds it, so it rotates with your other secrets. Keys are saved encrypted, never returned by the API, and kept out of error messages, execution logs and the audit log, even when an answer from Pangolin repeats them.
- **Key scope**: an organization key is limited to its organization and is the default. A root key (self-hosted only, from Server Admin → API Keys) reaches every organization. Choosing one is a separate, explicit decision: it requires **allow server-wide operations**, and server-wide operations require a root key.
- **CA certificate**: PEM, for an installation behind a private CA. Leaving it empty when editing keeps the pinned CA; **Remove the pinned CA** returns to public certificates.
- **Dashboard address**: optional, for **Open in Pangolin** links.

**Test connection** only reads. It reads the organization, then its sites and domains. Each check is **ok**, **denied** (the key lacks that permission) or **failed**, and the result is kept with the connection. If a key described as an organization key can list every organization, the test warns that it is broader than it needs to be.

Removing a connection forgets it in WeManageIt; nothing changes in Pangolin. Connections are not part of Resource Sync or other exports.

API: `GET/POST /api/pangolin/connections`, `PUT/DELETE /api/pangolin/connections/{id}`, `POST /api/pangolin/connections/{id}/test`. See [openapi.json](openapi.json).

## Verification

`internal/server` `TestPangolinConnections` runs against `internal/modules/pangolin/pangolintest`, a stand-in for the Integration API built from Pangolin 1.24.0's published OpenAPI document and route handlers. It serves the same paths and `{data, success, error, message, status}` answers, organization and root keys, and per-key permissions. The browser suite `web/tests/pangolin.mjs` drives the page against the stand-in (`go build ./internal/modules/pangolin/pangolintest/standin`, named by `WMI_PANGOLIN_STANDIN`). Real Pangolin installations are covered by PANGOLIN-LIVE.
