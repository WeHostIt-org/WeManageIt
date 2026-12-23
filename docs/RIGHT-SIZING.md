# Right-sizing

Right-sizing recommends CPU and memory limits for containers and Stacks, and sizes for Servers, from what they really used. Every recommendation shows the readings it rests on. **Nothing changes by itself:** a person asks for a recommendation to be applied, and by default someone approves it first.

It is under **Infrastructure → Right-Sizing**. Everyone sees the Servers they may read. The full app and the Observe edition have it; the Observe edition recommends only, because it does not manage containers.

Proxmox guests have [their own suggestions](PROXMOX.md), from the readings Proxmox gives.

## Where the numbers come from

The agents' metrics in [Observe](OBSERVABILITY.md), read every 5 minutes over the **Evidence Window** (14 days unless you change it; 30 days are read every 10 minutes):

| Reading | Metric |
|---|---|
| CPU a container used | `container_cpu_usage_seconds_total`, averaged over 15 minutes |
| Memory a container used | `container_memory_working_set_bytes` |
| Its limits | `container_spec_cpu_quota`, `container_spec_cpu_period`, `container_spec_memory_limit_bytes` |
| Time the CPU limit held it back | `container_cpu_cfs_periods_total`, `container_cpu_cfs_throttled_periods_total` |
| Times it ran out of memory | `container_oom_events_total` |
| Times the engine restarted it | `wmi_container_restarts_total` |
| CPU and memory a Server used | `node_cpu_seconds_total`, `node_memory_MemTotal_bytes`, `node_memory_MemAvailable_bytes` |

CPU is an average, so a burst of a few seconds does not show in it. Time held back by the limit does, which is why it counts too.

Agents from before this feature do not report limits, restarts or time held back. Their containers show *Limits Not Reported* until the agent is updated. Containers and Servers without a reading in the last hour are left out.

The recommendations are worked out every 6 hours. Administrators can choose **Refresh**.

## Containers

- **CPU:** the 99th percentile plus the headroom, rounded up to 0.05 CPUs.
- **Memory:** the 99th percentile plus the headroom, or the peak plus 5% when that is more, rounded up to 16 MiB. Memory over the limit stops a container, so the peak always fits.
- **Held back:** when the CPU limit held it back 5% of the time or more, at least a quarter more than the limit now. A container that is held back cannot show how much it needs.
- **Out of memory:** at least half as much again as the limit now.

| Recommendation | Means |
|---|---|
| Raise | A limit is too low |
| Lower | A limit is more than a quarter above the recommended one |
| Set Limits | It runs without a limit, and can take what other containers on the Server need |
| About Right | Nothing to change |
| Limits Not Reported | The agent needs an update |
| Not Enough Readings | Too little of the window has readings |

**Review** shows the use half the time, at the 95th and 99th percentile and at its peak, the dates of the window, the signals and the confidence. **Confidence** is high when 90% of the window has readings, medium from 50%, and low below.

**Stacks** adds up the containers of each Stack on a Server.

## Servers

A Server's size should keep its 95th percentile under a target: 60% of the CPU and 75% of the memory, unless you change it. A Server is **Oversized** when half its CPUs or half its memory would do, and **Too Small** when it is over a target.

**Could Move To** names another Server with the same processor type that has room for all the work, with how busy it would be afterwards. It compares CPU and memory only: check disks, networks, locations and what must stay apart yourself.

**Saving a Month** shows for people with the View Costs right, for Servers with a known [cost](COST.md): the forecast of this month, as if the price followed the larger of the two sizes, or all of it when the work moves. These are estimates; look up the provider's price before you decide. WeManageIt never resizes or combines Servers.

## Applying a recommendation

For a container that belongs to no Stack, an administrator with execute access to the Server chooses **Review → Review Change**. The review shows the limits before and after, whether the container is still what the recommendation was made for, whether an Approval comes first and that the container stops for a moment; nothing is asked yet. **Request Change** (**Replace Container** when the settings need no Approval) asks for it, and for a new sign-in if the last one is more than five minutes ago. Then:

1. An [Approval](APPROVALS.md) opens with the limits before and after and the evidence. Administrators with execute access to the Server may answer it. Turn approvals off in the settings to apply at once.
2. After approval, WeManageIt replaces the container as the person who asked, through the same steps as [editing it](CONTAINERS.md): their permissions as they are then, change freezes, Git locks and the container's own checks all apply, and a refusal fails the request with its reason. It also checks that this is still the same container, in no Stack and with the limits the recommendation was made for, and that the person who asked is still an administrator; if not, nothing changes and the request says why. The container stops for a moment.
3. The memory and swap limit becomes twice the memory, unless swap was unlimited. All other options stay.

A container in a **Stack** gets its limits from the Compose file, and the next deployment would undo any other change. **Review** gives the lines to add, with **Copy Limits** and **Open Stack**.

**Changes** lists every request with its state, and adds up what the applied ones took back or added. Requests, answers and changes are in the audit log.

## Settings

**Infrastructure → Right-Sizing → Settings** (administrators):

| Setting | Default |
|---|---|
| Evidence Window | 14 days (7, 14 or 30) |
| Work Out Every (Hours) | 6 |
| Readings Needed (%) | 50 |
| CPU Headroom (%) | 25 |
| Memory Headroom (%) | 20 |
| Least CPU (Cores) | 0.05 |
| Least Memory (MiB) | 32 |
| Server CPU Target (%) | 60 |
| Server Memory Target (%) | 75 |
| Applying a recommendation needs an Approval | On |
| Whoever asks may not approve their own request | On |
| Groups That May Approve | Every administrator |
| Approvals Wait (Hours) | 72 |

Turning approvals off, or letting people approve their own requests, asks for a recent sign-in.

## Tenants

Right-sizing is closed inside tenants: it compares whole Servers, which tenants share.

## API

`GET /api/right-sizing` gives the recommendations, `GET /api/right-sizing/requests` the changes, and `POST /api/right-sizing/requests` asks for one, repeating the values you saw; `POST /api/right-sizing/requests/review` takes the same body and only says what it would do. See the API reference in the app.
