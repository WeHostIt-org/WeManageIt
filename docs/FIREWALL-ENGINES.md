# Firewall Engines

Firewall Management reads firewall engines through adapters. Each engine has a support tier and a set of capabilities;
`GET /api/firewall/engines` lists them.

## Tiers

| Tier | Engines | In this version |
| --- | --- | --- |
| 1 | nftables, UFW, iptables and ip6tables, firewalld, CSF/LFD, APF/BFD, Windows Firewall | Read and changed (WeManageIt's own rules only) |
| 1 | Docker's chains | Read; published ports are filtered through a rule set's rules for containers |
| 1 | Proxmox VE firewall | Read here, changed from the Proxmox page |
| 1 | Fail2ban, CrowdSec | Bans read, and made or lifted through their own modules |
| 1 | sshguard | Not yet |
| 2 | Traefik and Pangolin access logs, Cloudflare | Read (requests and security events, not rules) |
| 2 | OPNsense, pfSense, MikroTik RouterOS, OpenWrt, Hetzner Cloud, DigitalOcean, OVHcloud | Read and changed through their APIs (WeManageIt's own rules only) |
| 2 | pf | Not yet |
| 3 | Syslog, CEF and JSON log input | Read (their events, not their rules) |

## Capabilities

| Capability | Meaning |
| --- | --- |
| `detect` | Finds the engine and its version |
| `read_state` | Reads default policies and rules |
| `read_logs` | Reads its log lines as events |
| `stream` | Its changes are pushed by the agent while someone looks |
| `read_bans` | Its blocked addresses come from another module (Fail2ban) or integration (CrowdSec) |
| `diff` | A change shows the exact difference first |
| `validate` | The engine checks a change in a dry run before it is made |
| `apply` | WeManageIt's own rules can be written |
| `rollback` | The previous rules come back unless the change is confirmed |
| `ban`, `unban` | Addresses can be banned and released, through the module that owns the engine |

`reached` says how: `server` (its agent), `device` (its own API), `logs` (only its log lines arrive) or `module`
(another module or integration). The Overview's **Engines** list shows what WeManageIt can do with each.

| Engine | ID | Capabilities |
| --- | --- | --- |
| nftables | `nftables` | `detect`, `read_state`, `read_logs`, `stream`, `diff`, `validate`, `apply`, `rollback` |
| iptables | `iptables` | As nftables. `ip6tables` is read and changed together with it |
| UFW | `ufw` | As nftables, without `validate` |
| firewalld | `firewalld` | As nftables, without `validate` and `read_logs` |
| CSF, APF | `csf`, `apf` | `detect`, `stream`, `diff`, `validate`, `apply`, `rollback`; their rules are read as iptables |
| Windows Firewall | `windows` | `detect`, `read_state`, `read_logs` (when Windows logs what it drops), `diff`, `apply`, `rollback` |
| Docker's chains | `docker` | `detect`, `read_state`, `stream` |
| Fail2ban, CrowdSec | `fail2ban`, `crowdsec` | `detect`, `read_bans`, `ban`, `unban` |
| Cloudflare | `cloudflare` | `read_state`, `read_logs`, `ban`, `unban` |
| Appliances and cloud firewalls | `opnsense`, `pfsense`, `mikrotik`, `openwrt`, `hetzner`, `digitalocean`, `ovh` | `read_state`, `diff`, `apply`, `rollback` |
| Proxmox VE firewall | `proxmox-firewall` | `detect` (`pve-firewall`, or the nftables-based `proxmox-firewall` service, with its version), `read_state` (datacenter, node and Guest levels as scopes, security groups expanded, IP sets and aliases), `read_logs` (`/var/log/pve-firewall.log`, with a cursor) |

Where an engine can be written to, only WeManageIt's own rules are, each in a place of its own
([Rule Sets and Changes](FIREWALL.md#rule-sets-and-changes)). The agent renders them itself (`internal/fwrules`) and
Core and the agent compare digests, so nothing but what was previewed is loaded. The Proxmox VE firewall is changed from
the Proxmox page.

## Freshness

Live engines are read within 5 seconds while someone watches (see [Firewall](FIREWALL.md#how-fresh-it-is)). The
exceptions:

- **Fail2ban** bans are as fresh as the Fail2ban module's reads: every 5 minutes, or at once with its **Refresh**.
- **CrowdSec** decisions are as fresh as the CrowdSec module's reads: every 5 minutes by default, or at once with its
  **Refresh**.
- **Traefik and Pangolin** access logs are read with the background interval, and again while someone watches the
  **Pangolin and Proxy** tab when the last read is older than 5 seconds. A Server without a proxy is looked at again
  every 10 minutes.
- **Cloudflare** is read every 5 minutes by default (60 to 3,600 seconds), within its API's limits.
- A Server that cannot be read is asked again at most once a minute.
- **Appliances and cloud firewalls** are read every 10 minutes, or at once with **Read Now**.
- **Log inputs** are as fresh as the lines that arrive in Observe.

While someone looks at a Server, its agent pushes changes instead of being asked again (`firewall-watch`): a changed
ruleset at once, log lines within a second and counters every 4 seconds. The kernel says when the nftables ruleset
changed, which includes UFW's, firewalld's and iptables' over nftables; anything else is found by the next read. One
Core follows a Server, at most 100 Servers each, and stops 20 seconds after nobody looks any more. An agent that cannot
push is read again every few seconds, as before.

## The agent's task

Core sends the agent a `firewall-state` task (`internal/agentprotocol/firewall.go`) with the log cursor it kept. The
agent answers with every engine, normalised rules (at most 5,000), conflicts, the controlling engine, a digest of the
ruleset (a changed digest is stored as a `ruleset_changed` event), new log lines and the new cursor. An agent older
than this answers "Unknown agent operation", which Core shows as an agent to upgrade.

### Proxy access logs

Core sends a `proxy-log` task (`internal/agentprotocol/proxy.go`) with the cursor it kept and the chosen file, if any.
The agent answers with the source it read (a file or a container), the format (`json` or `clf`), whether Pangolin runs
there, the next cursor, per-minute counts per router, the top keys per minute, and refused requests. The parser
(`internal/agent/proxylog_parse.go`) follows Traefik's access log documentation: JSON field names such as
`ClientHost`, `RequestMethod`, `RequestPath`, `DownstreamStatus`, `RouterName` and `Duration` (nanoseconds), and the
common log format with Traefik's trailing request count, router, backend URL and duration. Its fixtures are in
`internal/agent/testdata/firewall/` and it has fuzz tests. An older agent answers that it does not know the task, and
the page says to upgrade it. The task is not one an unapproved Server may answer.

### Traffic samples

Core sends a `traffic-sample` task (`internal/agentprotocol/traffic.go`) with the most records it wants, whether to
note DNS names and the Server's interval. The agent answers with per-minute flow records, names, the connections it
tracks, what it left out, and what the sample cost (wall time, CPU time and memory kept). The agent enforces its own
limits whatever Core asks: 2,000 records and 500 names per answer, 50,000 tracked connections, a 32 MiB table, a 250 ms
budget and one sample every 4 seconds (a sooner request answers `too_soon`). The first sample only notes counters;
later ones send what changed.

- `internal/agent/traffic_parse.go` reads the connection tracking table in the format of `/proc/net/nf_conntrack` and
  of `conntrack -L -o extended` (conntrack-tools): the first `src=`/`dst=`/`sport=`/`dport=` group is the
  original direction, the second the reply, and `packets=`/`bytes=` appear when `nf_conntrack_acct` is on. It
  reads the socket tables in the kernel's `/proc/net/tcp` format (hex address:port, state, inode).
- `internal/agent/dns_parse.go` reads DNS answers as RFC 1035 describes them (header, question, answers, name
  compression with a jump limit), A and AAAA records only.
- `internal/agent/dnscapture_linux.go` opens a packet socket with a kernel filter that passes only UDP from port 53, so
  no other packet reaches the agent.

Fixtures are in `internal/agent/testdata/firewall/`, and both parsers have fuzz tests. `BenchmarkTrafficSample` samples
a table of 20,000 connections.

### Exposure

Two tasks serve [Exposure](FIREWALL.md#exposure) (`internal/agentprotocol/exposure.go`). Agents from before them answer
that they do not know the request, and the page says to upgrade.

- `exposure-listen` is read-only. The agent reads the socket tables (`/proc/net/tcp`, `tcp6`, `udp`, `udp6`) with the
  same parser as traffic, keeps listening sockets (TCP `LISTEN`, unconnected UDP), names their process and container
  from `/proc/<pid>/fd`, `comm` and `cgroup`, and lists the addresses of interfaces that are up (loopback left out). No
  command runs. It answers at most 2,000 sockets and 256 addresses, and needs `-host-root` in the host's network
  namespace. Fixtures `proc-net-tcp.txt`, `proc-net-tcp6.txt` and `proc-net-udp.txt` cover it.
- `exposure-scan` runs only on an agent started with `-exposure-scanner`; otherwise it answers `unavailable`. It takes
  targets (an IP address, ports and TLS server names) and dials IP literals only: a name as a target, a scoped address
  and every address `ScanRefusal` refuses (private, loopback, link-local, shared, documentation, benchmarking,
  multicast, reserved, NAT64, 6to4 and cloud metadata and platform services) are refused before any connection. Its
  own caps hold whatever Core asks: 16 targets, 1,024 ports a target, 20 connections a second, 8 at once, 3 seconds a
  connection, 180 seconds a task, 256 bytes of banner. A connection refused is `closed`, anything else that does not
  connect is `filtered`. On TLS ports it completes a handshake with the first name as SNI and checks the certificate
  against the system roots for that name; elsewhere, with banners on, it reads up to 256 bytes and keeps printable
  text. It reports the local address it scanned from. Cancelling the task (Stop, or the kill switch) stops it.

`ScanRefusal` is shared by Core and the agent, so both refuse the same addresses. `TestScanRefusesTargets` checks with a
fake dialer that only public IP literals are ever dialled; `FuzzScanRefusal`, `FuzzCleanBanner` and `FuzzValidTLSName`
are fuzz tests.

### Intrusion detection

Four tasks serve [Intrusion Detection](FIREWALL.md#intrusion-detection) (`internal/agentprotocol/ids.go`). Agents from
before them answer that they do not know the request, and the page says to upgrade.

- `ids-read` is read-only. The agent finds the Suricata and Zeek add-on containers by image in Docker's container list,
  reads Suricata's mode (IDS or inline) and interface from its command line, and follows Suricata's hourly
  `eve-YYYYMMDD-HH.json` files in `/var/log/wmi-suricata` and Zeek's JSON logs in `/var/log/wmi-zeek` from a cursor of
  file name, inode and offset, so a rotated or replaced file is read from its start. It answers at most 500 alerts
  (high severity first), 1,000 DNS, TLS and HTTP records, 50 packets of at most 16 KiB and 8 MiB read a task, with
  flows aggregated per minute like traffic samples. It removes regular files older than 24 hours from those two
  folders only. No command runs.
- `ids-apply`, `ids-confirm` and `ids-rollback` run only on an agent started with `-ids-manage`, with `-host-root` and
  Docker; otherwise the agent reports that rule changes are not allowed. The change is a typed rule set that the agent
  renders itself into `disable.conf`, `threshold.config` and `custom.rules` in `/etc/wmi-suricata` (nothing else is
  written). It refuses when Suricata runs inline or is not running, or when the rendered files do not match the digest
  Core previewed. It backs up the merged rules, runs `suricata-update --no-reload` and `suricatasc -c reload-rules` in
  Suricata's container with fixed argument lists (no shell), and checks `ruleset-stats`. If loading fails or loads no
  rules, it restores the previous files at once. Otherwise it keeps a pending record and restores them when the window
  ends without a confirmation from Core over a fresh connection, also after a restart.

`TestIDSApplyConfirmRollback`, `TestIDSApplyFailureRestores` and `TestIDSRecoverAfterRestart` cover the agent side with
a fake engine and clock; no real Suricata runs in tests.

## Adding an engine adapter

1. Add the engine's ID to `internal/agentprotocol/firewall.go`.
2. Add its fixed read-only commands to the allow list in `internal/agent/firewall.go` (`firewallCommands`). Commands
   are argument lists, never run through a shell, and must not change anything.
3. Write a pure parser in `internal/agent/firewall_parse.go` that turns the engine's output into `FirewallRule`s,
   marking anything it cannot express with `Expressed: false` and keeping the native text.
4. Add a fixture from the engine's real output under `internal/agent/testdata/firewall/`, a test, and a fuzz target.
5. Add the engine to `Engines` in `internal/modules/firewall/engines.go` and to `engineLabels` in
   `web/src/modules/firewall/model.ts`. Name only the capabilities it has: the page offers nothing else.
6. To write rules, add the engine to `internal/fwrules/native.go` (how a rule set reads in the engine's words, in a place
   of its own) and a `nativeEngine` in `internal/agent/fwnative.go` (load, and compare what is live). For an appliance or
   a cloud firewall, add it to `internal/fwrules/device.go` and an adapter in `internal/fwdevice`.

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

The sources are `fail2ban`, `crowdsec`, `pangolin`, `cloudflare`, `traefik`, `host_fw`, `ids` and `appliance`
([Log Inputs](FIREWALL.md#log-inputs)).

### CrowdSec

In editions with the CrowdSec module, Core registers `firewall.CrowdSecSource` as both a block source and an event
source. It reads CrowdSec's active decisions through `crowdsec.DecisionService` (`ActiveDecisions` only) and never bans
or unbans: those stay on the CrowdSec pages and their guarded path. Simulated decisions, community blocklists (origins
`CAPI` and `lists`) and decisions on countries or networks are left out. Each new decision is stored once as a `ban`
event (source `crowdsec`), keyed by where it is held and its ID. Firewall Management does not talk to CrowdSec itself.
