# Network Quality

**Observe → Network Quality** (`#observe/network-quality`) shows how good the network between your Servers is: latency, packet loss and jitter for every pair you choose, measured by the Servers' own agents all the time, and the path packets take when a link gets worse. It is in the full WeManageIt and in [WeObserveIt](WEOBSERVEIT.md).

Nothing is measured until you turn it on in two places: in the agent of each Server that measures, and by making a group.

## Set it up

1. **Turn on network probes in the agents.** On the Server, use **Change Agent Options** and tick **Network Probes**, or start the agent with `-network-probes` ([Agent setup](AGENT-SETUP.md#network-probes)). Core cannot turn this on by itself. The **Servers** tab lists who has it.
2. **Make a group** with **New Group**: choose the Servers by name or by tag, who measures whom, and how. Before you save, the form says how many links the group has and how much the busiest Server would send.
3. Wait a minute. Each agent collects its plan from Core and starts; the **Overview** fills in.

A Server without network probes can still be in a group: the others measure it, but it measures nobody, so its links exist in one direction only.

## Groups

| Setting | What it does |
| --- | --- |
| Full Mesh | Every Server measures every other |
| Hub and Spoke | Every Server and each hub measure each other; the spokes do not measure one another |
| Custom Pairs | Only the pairs you name, in both directions |
| External Targets | Up to 50 hosts outside your Servers, by name or address. Every Server of the group measures them, or only the hubs in a hub and spoke group |
| Method | **ICMP Echo** (a ping), **TCP Connect** (the time a connection to a port takes; a refused connection counts as an answer) or **UDP Echo** (between agents started with `-network-echo-port` and the group's **UDP Echo Port**; external targets are measured with ICMP instead) |
| Seconds Between Rounds | 5 to 60 |
| Packets a Round | 1 to 20 |
| Packet Size | Up to 1,400 bytes, filled with a counter and never with your data |
| Most Links | 200 by default, 2,000 at most, counting both directions |

A full mesh grows with the square of its Servers: 50 Servers make 2,450 links. Past **Most Links**, Core measures a fixed sample instead. Every Server stays in the sample, and it stays the same from day to day, so history has no gaps. The group says how many links it was sampled from.

Servers with a tag join and leave the group as the tag is added and removed.

## Addresses and NAT

The others measure a Server at the address its agent connects to WeManageIt from, or at the one an administrator sets with **Set Address** in the **Servers** tab. Set one when Servers should measure each other over a private network or a VPN, and for Servers that share one public address behind NAT: such an address does not say which of them is meant, so they are not measured until each has its own.

The **Servers** tab also shows the addresses each agent reports, to choose from. They are never used by themselves, and neither is the echo port an agent reports: one compromised Server could otherwise have its whole group probe any address it likes.

Links are measured in each direction separately, and shown that way. When A reaches B but B does not reach A, the link is marked **One Way**. That is normal for a Server behind NAT; otherwise look for a firewall or route that treats the two directions differently.

Loopback, link-local, multicast and cloud metadata addresses are never measured. Both Core and the agent refuse them, also when a name resolves to one.

## Reading the page

- **Overview**: links by state, the ten worst, and the **Matrix**: sources down, targets across, coloured against the group's limits. Choose a window from 15 minutes to 30 days, and latency, loss or jitter; each cell also says how it changed against the window before.
- **Links**: every link with its latest numbers, filtered by group, state and Server.
- **Map**: the same links drawn between Servers and external targets, in the state of the worse direction.
- **Groups**, **Servers** and **Settings**.

Open a link for its history over the window before it, its paths and the link back.

| State | Meaning |
| --- | --- |
| Healthy | Answers within the group's limits |
| Degraded | Loss, latency (95th percentile) or jitter was past a limit for several rounds in a row |
| Down | It answered before, and stopped answering |
| Unreachable | It has never answered: check the address and the firewall between the two |
| Not Measured | No results: the agent is offline, has no network probes, or has no usable address for the target |

A link changes state only after a number of rounds in a row, 3 by default, so a single lost packet changes nothing. When an agent stops reporting, its links become **Not Measured**, not **Down**: Core does not know.

## Paths

When a link degrades or stops answering, the agent takes the path to the target hop by hop, and the agent at the other end takes the path back. Core also keeps a healthy path of each link and takes it again from time to time, so there is something to compare with. The link's **Paths** panel shows two of them side by side and marks each hop that is another router. A hop that did not answer is shown as that, not as a change, since many routers do not answer.

**Capture Path** takes one now. Paths are taken with ICMP, which the agent must be allowed to send.

## Alerts and objectives

With **Raise Alerts** on, a link that is degraded raises a **Network quality** alert at warning, and one that is down at critical ([Alerts](ALERTS.md)). When at least three links of one Server, and at least half of them, are in trouble, you get a single alert that names the Server instead of one for each link. Links that never answered raise none. An alert resolves when its links recover.

**Create SLO** on a link makes an [objective](OBSERVABILITY.md#alerting) that 99.5% of its rounds are answered over 28 days, which you can change under SLOs.

## Metrics

Each result is written to Observe's metrics, for Explore, dashboards and alert rules:

| Metric | Value |
| --- | --- |
| `wmi_netmesh_up` | 1 when the round got an answer, otherwise 0 |
| `wmi_netmesh_loss_ratio` | The share of packets lost, 0 to 1 |
| `wmi_netmesh_rtt_p50_seconds`, `wmi_netmesh_rtt_p95_seconds` | Median and 95th percentile round trip |
| `wmi_netmesh_jitter_seconds` | Mean difference between one packet's round trip and the next |

Labels: `link_id`, `group`, `target`, `target_id` (when the target is a Server) and `method`, with the labels every agent metric has for the Server that measured.

The page keeps its own history as well: each minute for 7 days and each hour for 90 days, both under **Settings**. Percentiles over a longer window are averages of the rounds' percentiles, weighted by packets, not percentiles of every packet.

## Limits and safety

- An agent sends at most 100 packets a second in total, whatever Core asks. Core's own limit is lower, 20 a second for each Server (**Settings**); past it, a Server measures its links less often and its row says **Slowed**.
- An agent measures at most 500 links and stops by itself when Core has not confirmed its plan for an hour.
- The UDP echo answers only requests signed with a key that Core gave the Servers of its groups, and an answer is never larger than its request, so it cannot be used to flood others. A request says when it was made: one more than 30 seconds old or ahead is not answered, so a recorded one is of no use. Each source gets at most 200 answers a second.
- External targets are contacted only by the agents, never by Core. Add only hosts you may probe.

## Who may do what

Everyone sees the links between Servers they may read; a link to a Server you may not read is not shown. Changing groups, addresses and settings, and capturing a path, need the **Network quality** right ([Permissions](PERMISSIONS.md)) or an administrator. Every change is in the [audit trail](AUDIT.md). Network Quality measures shared Servers, so it is not offered inside [tenants](TENANTS.md).

## API, CLI and AI clients

`GET /api/network-quality`, `/links`, `/matrix` and `/links/{id}/history` read what the page shows; the [API reference](API-INTEGRATION.md) lists every route, and `wmi` has the same operations. The [MCP](MCP.md) tools `wmi_network_quality`, `wmi_network_quality_links` and `wmi_network_quality_paths` only read.

## Troubleshooting

| What you see | What to do |
| --- | --- |
| **Network Probes Off** | Turn on **Network Probes** in the agent's options |
| **Waiting for Its Plan** | The agent collects its plan within a minute. If it stays, check that the Server is online and its agent is as new as Core |
| "sending ICMP is not permitted" | The agent needs `CAP_NET_RAW`, or its group in `net.ipv4.ping_group_range`. A TCP group needs neither |
| **Unreachable** with ICMP but the Server works | A firewall drops ICMP. Allow it, or measure with TCP to an open port |
| **Unreachable** with UDP | Start the target's agent with `-network-echo-port` and the group's port, and open that UDP port to the group's Servers. The two Servers' clocks must agree to within 30 seconds |
| The echo port is not the group's | The agent answers on another port than the group's **UDP Echo Port**: change one of them |
| No usable address | Several Servers connect from the same address, or it is one that is never measured: use **Set Address** |
| Every link of one Server is one way | Set the address the others can reach it at under **Servers** |
