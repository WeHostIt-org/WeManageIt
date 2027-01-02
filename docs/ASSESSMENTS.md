# Assessments

**Security & Access → Assessments** checks how your Servers are set up against hardening packs (SSH, kernel settings,
Docker, sudo, file permissions, time and the Linux audit rules), scores each Server, keeps a daily trend, and ranks
your Servers by risk using what Vulnerabilities, the assessment and the Firewall's exposure review already know. It is
off on every Server until someone turns it on, and it never changes a Server: every result comes with advice on fixing
it, which you apply yourself.

## How it differs from Vulnerabilities and Compliance

| | Assessments | [Vulnerabilities](VULNERABILITIES.md) | [Compliance](COMPLIANCE.md) |
| --- | --- | --- | --- |
| Asks | Is this Server **configured** safely? | Does this software have **known flaws** (CVEs)? | Does this estate meet a **framework**? |
| Looks at | Settings: `sshd`, `sysctl`, file owners and permissions, sudo rules, audit rules | Installed packages and container images, matched against advisories | Benchmarks and policies over servers, containers, Kubernetes, stacks and endpoints |
| Fixed by | Changing a setting | Updating a package or image | Whatever the control needs |
| Work items | Compliance findings and waivers | Vulnerability findings, owners, due dates, exceptions and patch plans | Findings, waivers and remediation plans |

Assessments does not copy either module:

- The packs are Compliance benchmarks, so each failing check is an ordinary Compliance finding. Scores, framework
  controls (CIS, ISO 27001), waivers and the **Compliance** alert work for them as for any benchmark, and the
  Compliance pages show them where they are served.
- Vulnerabilities stays the place for CVEs: the **Risk** tab only counts its open findings (P1, P2, known exploited,
  overdue) and links to them.

## Packs

| Pack | Checks |
| --- | --- |
| SSH | Weak ciphers, MACs and key exchange, login grace time, idle timeout, user environment, host-based and rhosts authentication, log level, sessions, host key permissions, and the SSH checks of the Linux benchmark |
| Kernel | IP forwarding, redirects, SYN cookies, address space randomization, `ptrace` scope, core dumps, kernel pointer and `dmesg` restrictions, protected links, source routing, reverse path filtering, martian logging, broadcast ICMP and unprivileged BPF |
| Docker | The Docker host checks of the Docker benchmark, where Docker is installed |
| Sudo | Who may use sudo without a password, `sudo` for everyone, and the permissions of `/etc/sudoers` and `/etc/sudoers.d` |
| Files | Owners and permissions of `/etc/passwd`, `/etc/shadow`, `/etc/group`, `/etc/gshadow`, `crontab`, the cron directories and the boot loader configuration |
| Time | Network time turned on and a time service running |
| Windows | The checks of the [Windows baseline](WINDOWS.md#security-baseline). It is the only pack for a Windows computer, and is left out on others |
| Audit | The audit daemon, and audit rules for identity files, sudoers, time changes, kernel modules and logins; whether the rules are locked; what happens when the audit disk fills and when a log is full |

A check that does not apply (Docker is not installed, the Server has no audit rules) is marked **Not Applicable** and
does not count against the score.

## What the agent reads

The agent answers with **facts** from a fixed list (the same facts Compliance uses), never by running something Core
sends: checks are data in WeManageIt's catalogue, not scripts.

- **Settings, not secrets.** `sshd -T` settings, `sysctl` values, unit states and sudo rules; files such as SSH host
  keys and `/etc/shadow` are only looked at for their owner and permissions, never opened.
- **Audit rules** are read from `/etc/audit/audit.rules`, `/etc/audit/rules.d/*.rules` and a few settings of
  `/etc/audit/auditd.conf`. The agent resolves symbolic links as the host sees them and refuses a file that ends up
  outside `/etc/audit` or whose name says it may hold a secret. It reads at most 64 rule files, 256 KiB each and 1 MiB
  in all, within 5 seconds, and reports only the watched paths, the system calls and the lock, not the rules' keys or
  comments.
- **Masked values.** Anything in the results that looks like a password, token or key is masked before it is stored or
  shown.

## Turning it on for a Server

1. Open **Security & Access → Assessments**.
2. On the **Configuration** tab, choose **Configure** for the Server.
3. Turn on **Assess This Server**, choose the packs (none chosen means every pack) and how often it runs (every 24
   hours by default, 1 to 168), and choose **Save**.

The Server needs host management through its agent. The first assessment runs at the next turn of the schedule, or at
once with **Assess Now**.

## Results and exceptions

**Results** shows each pack's last run and its checks: whether each passed, failed, does not apply or could not be
checked, the evidence, why it matters and how to fix it. The score is the weighted share of passing checks (critical
10, high 5, medium 3, low 1), the same as Compliance's; waived failures count as neither passed nor failed. The chart
shows the last 90 days of daily scores; a year is kept by default ([Retention](DETECTIONS.md#retention): 30 to 1,095
days).

To accept a failing check for a while, choose **Ask for an Exception**: give a reason, the kind (accepted risk,
compensating control or false positive), an owner and an end date. An exception is a Compliance waiver of that check
on that Server, so Compliance's rules apply: at most a year (90 days for critical checks), and high and critical ones
wait for an approval on the **Approvals** page by someone with **Compliance approval**. When it ends, the finding opens again.

**What This Score Counts** stands beside every score, for one Server and for the average: the packs it comes from, how
many Servers and checks counted, what was left out, and when the Servers were assessed. **Show Findings in Compliance**
opens the findings behind it.

## Risk

The **Risk** tab puts the Servers that most need someone first. Each gets a rank from 0 to 100, from:

| From | Points |
| --- | --- |
| Known exploited vulnerabilities | 25 if there is any |
| P1 vulnerabilities | 10 each, at most 40 |
| P2 vulnerabilities | 3 each, at most 15 |
| Overdue vulnerabilities | 2 each, at most 10 |
| Failing critical and high configuration checks | 10 and 5 each, at most 30 |
| Exposure | An open high exposure finding multiplies the sum by 1.5; any other open exposure finding by 1.25 |

Levels are **Act Now** (60 or more), **Soon** (30 to 59) and **Watch**. A Server with neither a vulnerability scan nor
an assessment is **Not Assessed** and listed last. Each Server lists the reasons for its rank and links to its
vulnerabilities, its assessment results and the Firewall's exposure review. Vulnerability counts appear only for
Servers you may see in Vulnerabilities.

## Settings

Administrators can stop every assessment, scheduled or started by hand, with **Stop All Assessments** on the
**Settings** tab, and choose how many Servers are assessed at once (2 by default, at most 8).

## Who can do what

| Action | Who |
| --- | --- |
| See the page, results and risk | Anyone, for the Servers they may read |
| Turn assessment on or off, choose packs, Assess Now | Administrators, or the **Configuration assessment** right, on Servers they may change |
| Ask for an exception | Administrators, operators, or the **Security analysis** right, on Servers they may read |
| Approve an exception | **Compliance approval** (high and critical ones) |
| Stop all assessments | Administrators |

Every change is in the [audit trail](AUDIT.md): `assessment.configure`, `assessment.run`, `assessment.exception`,
`assessment.settings`, and Compliance's `compliance.waiver.request`.

## Agents

The audit pack needs an agent that collects the `audit` facts. An older agent still runs the other packs; its audit
checks show **The agent is too old to collect audit; upgrade it**. Upgrade the agent from **Agents** to clear them.

## Editions

The full WeManageIt and WeSecureIt include Assessments. WeSecureIt does not serve the Compliance pages: there,
exceptions are asked for from Assessments, approved on the **Approvals** page, and still end on time.

## API

| Method | Path | Does |
| --- | --- | --- |
| GET | `/api/assessments` | Servers, their state and score, the packs, the kill switch and what you may do |
| GET | `/api/assessments/risk` | Servers ranked by risk, with reasons |
| GET, PUT | `/api/assessments/settings` | The kill switch and how many Servers run at once (administrators) |
| POST | `/api/assessments/exceptions` | Ask for an exception to checks on one Server |
| GET, PUT | `/api/environments/{id}/assessment` | A Server's choices (version checked) |
| POST | `/api/environments/{id}/assessment/run` | Assess a Server now |
| GET | `/api/environments/{id}/assessment/results` | A Server's pack results and daily scores |

See [the API reference](API.md) for the full schemas.
