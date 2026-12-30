---
page_title: "wemanageit_agent_key Resource"
description: "Agent key"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_agent_key

An onboarding key that lets servers enroll with the agent. The key itself is returned once and kept in the state as a sensitive value: use short-lived keys with a use limit, and an encrypted state. Every change replaces the key; destroying it revokes the key, and enrolled servers stay.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required, replaces | What the key is for. |
| `days` | Number | required, replaces | Days until it expires, 1 to 365. |
| `max_uses` | Number | optional, default `1`, replaces | How many servers it may enroll; 0 is no limit. |
| `tags` | List of strings | optional, replaces | Tags its servers get. |
| `auto_approve` | Bool | optional, default `false`, replaces | Let its servers receive work at once, without approval. |
| `server_name` | String | optional, replaces | The only server name it enrolls. Needs max_uses 1. |
| `server_kind` | String | optional, replaces | The only kind it enrolls. |
| `uptime` | Bool | optional, default `false`, replaces | Make its servers uptime vantage points. |
| `for_tenant` | Number | optional, default `0`, replaces | The number of the tenant its servers belong to, for good; 0 is the platform. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.
- `key` (sensitive): The key, returned once when it is created.

It cannot be imported.
