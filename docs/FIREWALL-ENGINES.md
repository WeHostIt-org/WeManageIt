# Firewall Engines

Firewall Management reads firewall engines through adapters. Each engine has a support tier and a set of capabilities;
`GET /api/firewall/engines` lists them.

## Tiers

| Tier | Engines | In this version |
| --- | --- | --- |
| 1 | nftables, UFW, iptables, ip6tables, firewalld, Docker's chains, Fail2ban, CrowdSec | Read |
| 1 | CSF/LFD, APF/BFD, sshguard | Not yet |
| 2 | OPNsense, pfSense, MikroTik RouterOS, OpenWrt, pf, Windows Defender Firewall, cloud firewalls | Not yet |
| 3 | Syslog, CEF and JSON log input | Not yet |

## Capabilities

| Capability | Meaning |
| --- | --- |
| `detect` | Finds the engine and its version |
| `read_state` | Reads default policies and rules |
| `read_logs` | Reads its log lines as events |
| `read_bans` | Its blocked addresses come from another module (Fail2ban) or integration (CrowdSec) |

No engine has a write capability in this version.

## Freshness

Live engines are read within 5 seconds while someone watches (see [Firewall](FIREWALL.md#how-fresh-it-is)). The
exceptions:

- **Fail2ban** bans are as fresh as the Fail2ban module's reads: every 5 minutes, or at once with its **Refresh**.
- **CrowdSec** decisions are as fresh as the CrowdSec module's reads: every 5 minutes by default, or at once with its
  **Refresh**.
- A Server that cannot be read is asked again at most once a minute.
- Agents do not push changes yet: freshness comes from reading again, not from the agent watching the ruleset.

## The agent's task

Core sends the agent a `firewall-state` task (`internal/agentprotocol/firewall.go`) with the log cursor it kept. The
agent answers with every engine, normalised rules (at most 5,000), conflicts, the controlling engine, a digest of the
ruleset (a changed digest is stored as a `ruleset_changed` event), new log lines and the new cursor. An agent older
than this answers "Unknown agent operation", which Core shows as an agent to upgrade.

## Adding an engine adapter

1. Add the engine's ID to `internal/agentprotocol/firewall.go`.
2. Add its fixed read-only commands to the allow list in `internal/agent/firewall.go` (`firewallCommands`). Commands
   are argument lists, never run through a shell, and must not change anything.
3. Write a pure parser in `internal/agent/firewall_parse.go` that turns the engine's output into `FirewallRule`s,
   marking anything it cannot express with `Expressed: false` and keeping the native text.
4. Add a fixture from the engine's real output under `internal/agent/testdata/firewall/`, a test, and a fuzz target.
5. Add the engine to `Engines` in `internal/modules/firewall/http.go` and to `engineLabels` in
   `web/src/modules/firewall/model.ts`.

## Other sources: blocks and events

Other modules and integrations add blocked addresses and events without changing this module.

### Blocks

```go
// internal/modules/firewall/blocks.go
type BlockSource interface {
    Name() string                                  // an event source name, such as "crowdsec"
    Blocks(ctx context.Context) ([]Block, error)   // every block it knows
}
func (m *Module) AddBlockSource(s BlockSource)
```

`Block` carries the address or range, the Server's ID and name, a detail (jail, scenario, chain or set) and optional
start and end times. The **Blocks** tab merges every source per address and keeps only Servers the person may read. A
source whose `Blocks` fails is named on the tab; the others still show.

Core registers the host firewall's own drop and reject rules and, in editions with the Fail2ban module,
`firewall.Fail2banBlocks`, which reads the Fail2ban module's bans read-only.

### Events

```go
// internal/modules/firewall/events.go
func (m *Module) Ingest(ctx context.Context, source string, events []Event) (int, error)

type EventSource interface {
    Name() string
    Since(ctx context.Context, cursor int64, limit int) ([]Event, int64, error)
}
func (m *Module) AddEventSource(s EventSource)
```

`Ingest` is the one writer: it checks the source is known and on, keeps the source within its budget by sampling,
truncates addresses older than the full-address period, adds GeoIP, and skips an event whose `Ref` it already stored.
An `EventSource` is pulled by the background loop from a cursor Core keeps; `firewall.Fail2banEvents` copies the
Fail2ban module's history this way.

The sources are `fail2ban`, `crowdsec`, `pangolin`, `cloudflare`, `traefik`, `host_fw` and `ids`.

### CrowdSec

In editions with the CrowdSec module, Core registers `firewall.CrowdSecSource` as both a block source and an event
source. It reads CrowdSec's active decisions through `crowdsec.DecisionService` (`ActiveDecisions` only) and never bans
or unbans: those stay on the CrowdSec pages and their guarded path. Simulated decisions, community blocklists (origins
`CAPI` and `lists`) and decisions on countries or networks are left out. Each new decision is stored once as a `ban`
event (source `crowdsec`), keyed by where it is held and its ID. Firewall Management does not talk to CrowdSec itself.
