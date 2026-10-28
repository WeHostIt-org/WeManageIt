# Compliance and drift

> **Status:** Built (v1.20.0, merged in !198 with the other core features). User docs: [Compliance](../COMPLIANCE.md).

Status: **approved 2026-10-22** (see [Decisions](#19-decisions)); being built. Facts about today's code are from `main` at `4eea9450`.

**Goal.** WeManageIt tells you, per server, stack, container, cluster, endpoint and workspace, how far your infrastructure is from the hardening benchmarks and the rules you wrote, what changed since it was deployed, and what to do about it. It blocks or flags changes that break your rules before they land, fixes what can be fixed through reviewed Procedures and Actions, records accepted risk with an owner and an expiry date, and produces reports an auditor can use.

Five examples drive the design:

- `web-01` scores 71% on the *Linux server hardening* benchmark. Failing checks include *SSH allows password authentication* (CIS 5.2.x, ISO 27001 A.8.5, SOC 2 CC6.1), each with the evidence (`sshd -T` says `passwordauthentication yes`) and a **Fix** that runs the *Harden sshd* Procedure after approval, then rescans.
- An operator deploys a stack with `privileged: true`. The policy *no-privileged-without-approval* stops the deploy and opens an approval. When an administrator approves it, that exact definition deploys, and the approval is recorded as a time-limited waiver.
- Someone runs `docker update --restart=no` and edits a Compose file on the server. Drift shows *shop/web: restart policy changed outside WeManageIt* and *saved definition differs from Git*. You can either re-apply the desired state or adopt the change through a merge request.
- `nginx` on `web-02` starts listening on port 8080, which is not in the server's approved baseline. A drift finding opens. The finding is critical by policy, so it raises a `compliance` alert, which an incident rule turns into an incident.
- `shop.example.com` has a certificate with 9 days left. The policy *certificates-14-days* fails, the finding links to the route that serves the domain, and it is listed in the SOC 2 CC7.1 evidence of the monthly report.

Rules for the whole design. They follow the security model that main now enforces:

1. **Read-only by default.** Scans and drift checks never change anything. Every change, whether a fix, a re-apply or an adoption, goes through a reviewed plan, an approval and the existing execution machinery.
2. **Evidence, not claims.** Every result stores what was observed: the fact, the command or file it came from, and the tool and version. A framework mapping says a check *supports* a control. It never says the control is *satisfied*. WeManageIt is not an audit opinion.
3. **One engine, many inputs.** Built-in checks, user policies, admission rules and drift all produce one kind of record, the **finding**, and are evaluated by one expression engine (CEL, §6). Existing rule sets are kept and adapted, not duplicated: Fleets governance, Kubernetes admission rules, the vulnerability gate and the stack security restrictions.
4. **Same scoping as everything else.** Results are visible only to people who may see the asset, through `serveAs`, resource mode, server-scoped access and workspace roles. Secrets that appear in evidence are redacted before they are stored. Outbound probes go through `internal/probe` guards. Agents receive signed tasks only, and only once the server is approved.

---

## 1. What exists today

All of this stays. The design builds on it.

| Piece | Where | Relevant behaviour today |
|---|---|---|
| Fleet governance policies | `internal/modules/fleets/policies.go`, `rules.go`, table `fleet_policies` | Structured rules: registries; Docker setup (privileged, host namespaces, bind mounts, devices, capabilities, sysctls, restart policy, memory limit, labels); Kubernetes setup; self-service guardrails. *Report only* or *Enforce*. A check every 5 minutes. **Fleet deployment drift** (`changed`/`missing`/`pending`) with *Remediate drift*. Enforcement is wired as `stacks.Module.Policy = fleetModule.ComposePolicy`, `kubernetes.Module.Policy → fleetModule.CheckManifests`, and `ImagePolicy` for container pulls. |
| Stack restrictions | `stacks/restrictions.go` → `environments.Security.CheckCompose` | Per-environment deny lists: bind mounts, privileged, host namespaces, devices, capabilities, terminals. Administrators only. |
| Vulnerability gate | `vulnerabilities/gate.go`, `vuln_gate_decisions` | Gates deployments and builds on findings, with exceptions. Every decision is recorded and audited. Wired as `stackModule.Gate`, the container gate and `buildModule.Gate`. |
| Vulnerability findings, exceptions, plans | `vuln_findings`, `vuln_exceptions`, `vuln_plans`, `vuln_runs`, `review.go`, `remediation.go` | The patterns reused here: findings with first/last seen and workflow; exceptions with expiry and approval; patch plans with dry run, staleness digest, `remediation` approvals (`roles`, separated right `remediation.approve`); runs that verify by rescan; CSV and Markdown reports. |
| Kubernetes policies | `kubernetes/policies.go`, `policydefs.go`, `pss.go`, tables `kube_policies`, `kube_gatekeeper`, `kube_policy_runs` | Pod Security levels and a Go re-implementation of PSS (`podSecurityIssues`). WeManageIt's own admission rules on its writes (`admissionRules`: limits, pinned images, allowed registries). In-cluster admission policies as **ValidatingAdmissionPolicy (CEL)** or **Gatekeeper (Rego)**, reconciled. Gatekeeper `v3.22.2`, pinned by SHA-256. |
| Kubernetes GitOps | `kubernetes/gitops.go`, `kube_git_syncs` | Folder syncs with server-side apply, `heal` (re-apply at every check) and prune. `ApplyObjects(…DryRun…)` returns `Change{Action, Before, After}`: a live-versus-desired diff. |
| Resource Sync GitOps | `internal/modules/gitops`, `gitops_syncs`, `gitops_resources` | `Plan{Steps{Action, Diff, Current, Desired}}` compares Git with the **saved** definition, not the live engine (GITOPS.md: "edits made directly on the engine are not reported as drift"). |
| Stacks | `stacks/inventory.go`, `declarative.go` | Saved definitions (`Saved`, `All`) and health per service. **No comparison of the saved definition with running containers.** |
| Delivery | `delivery/promotion.go` `gates()`, `guard.go` | Promotion gates (reviews, CI, target drift, mocked steps), plus protected targets and bypasses. |
| Approvals | `approvals/approvals.go` | Kinds `workflow`, `flow`, `remediation`. `Request{… Roles, Groups, DisallowSelf, Timeout}`. One `Resolved` hook, wired to the vulnerabilities module. |
| Agents | `internal/agent/client.go`, `agentprotocol.Task` | Ed25519-signed tasks. Kinds include `packages`, `os-check`, `os-processes` and `host`. Agents awaiting approval may run only `readOnlyTask` kinds. **Listening ports, users and firewall rules are not reported.** |
| Uptime probes, Core TLS | `uptime/probe.go` (`NotAfter`, `ChainNotAfter`), `certificates` (Core's own HTTPS only) | Certificate expiry for monitored endpoints. Endpoint TLS posture is not graded. |
| Tags and backups | `environments.tags`, `resource_metadata(kind,id,tags)`, `backuppolicies.Gate`, coverage `protected`/`unverified`/`stale`/`unprotected`/`stateless` | Enough to write *backups required for anything tagged prod*. |
| Authorization | `auth/authorize.go` `serveAs`, `filterList`; `AccessSettings{Mode roles\|resources, SeparateDuties}`; `SecurityPolicy.StepUpOperations` | Core roles `admin`, `operator`, `viewer`; workspace roles `viewer`, `operator`, `developer`, `admin`; step-up by catalog operation string. |
| Audit | `platform.Audit`, `AuditTx`, `WriteAudit`, `platform.AuditSecrets` | Redaction of secret-looking keys, plus per-route write-only fields. |

**What is missing**, and what this design adds:

1. Host and Docker hardening benchmarks, kube-bench and TLS posture grading.
2. One finding model across benchmarks, policies and drift, with scores, history and framework mappings.
3. User-written policies as code that cover more than the fixed Fleets rule set, enforced at admission and evaluated continuously.
4. Live drift: saved stacks against the engine, GitOps against the live engine, host baselines, and Kubernetes manifests and Helm releases against the cluster.
5. Waivers with owners and expiry dates for benchmark and policy findings.
6. Auditor reports in PDF and CSV.

## 2. Concepts

**Asset.** Anything a finding is about, named by the **inventory key** of the [service map and inventory](service-map-inventory.md) design (§4.1 there):

| Kind | Key | Source |
|---|---|---|
| `server` | `server:<environment id>` | `environments` |
| `container` | `container:<environment id>/<name>` | engine inspection |
| `stack` | `stack:<stack id>` | `stacks` |
| `k8s-cluster`, `k8s-workload` | `k8s:<environment id>`, `k8s-wl:<env>/<ns>/<kind>/<name>` | `kubernetes` |
| `domain`, `certificate` | `domain:<fqdn>`, `cert:<sha256 of DER>` | derived, as in the inventory |
| `endpoint` | `endpoint:<host>:<port>`, compliance's own probe target; it attaches to its `domain:` asset | routes, websites, uptime monitors, Pangolin resources, Core |
| `sync`, `kube-git-sync`, `helm-release`, `fleet` | `sync:<id>`, `kube-git:<id>`, `helm:<env>/<ns>/<release>`, `fleet:<group id>` | their modules |
| `workspace` | `workspace:<id>` | `workspaces` (for workspace-level policies such as *Flows must not use mocked steps in production*) |

The inventory owns the asset graph, relationships, ownership and the optional **project label**. Compliance stores the key, asks the inventory for names, owners, project and relationships, and keeps no inventory of its own (§13.1). Keys the inventory does not list yet (`endpoint`, `kube-git`, `helm`) are compliance's own and resolve through their modules.

**Check.** One testable statement about one asset kind, with a severity, a rationale written in WeManageIt's own words, a suggested fix, optional remediation bindings, and framework mappings. Each check has a **source**:

| Source | What runs | Where |
|---|---|---|
| `builtin` | WeManageIt's CEL expressions over **facts** that the agent or Core collects (§5) | Core evaluates facts sent by the agent, or by Core itself for clusters and endpoints |
| `lynis` | Lynis, if installed on the server, read from `lynis-report.dat` | agent (opt-in, §7.3) |
| `openscap` | `oscap xccdf eval` with a SCAP Security Guide datastream installed on the server, read from ARF results | agent (opt-in, §7.3) |
| `kube-bench` | kube-bench as a one-off Job in the cluster, or a kube-bench binary on a node through the agent | Core through the cluster connection, or agent (§5.4) |
| `tls` | Core's guarded TLS prober (§5.5) | Core (or an agent vantage point, as Status does) |
| `policy` | A user-written policy (§6) | Core |
| `drift` | A drift detector (§8) | Core and agent |

**Benchmark (profile).** A named, versioned set of checks for one asset kind with parameters. Examples: *Linux server hardening L1*, *L2*, *Docker host and daemon*, *Docker containers*, *Kubernetes (kube-bench CIS)* and *TLS endpoints (Mozilla intermediate)*. A **scan** runs a benchmark against one asset.

**Framework and control.** A catalog of control identifiers (CIS Controls v8, CIS Benchmark sections, SOC 2 Trust Services Criteria, ISO/IEC 27001:2022 Annex A). Checks map to controls with a strength: `direct` (the check tests the control's technical requirement) or `partial` (it is evidence toward it). Frameworks are data and can be imported (§4.3).

**Result.** One check evaluated on one asset at one time: `pass`, `fail`, `warn`, `na` (not applicable), `error` (could not evaluate) or `manual` (needs a person, such as *a documented access review exists*). Results are stored per scan.

**Finding.** The open state of a failing check, policy or drift item for an asset. It is deduplicated across scans, as `vuln_findings` is. It has a state of `open`, `resolved`, `waived` or `muted`, with `first_seen`, `last_seen`, `resolved_at` and its history.

**Policy.** A user-written rule in CEL. It has subjects (the inputs it reads), a severity, an **admission mode** (`off`, `audit`, `warn`, `approve`, `enforce`) and a **continuous** flag (§6).

**Waiver (exception).** An accepted finding or admission breach with a scope, a reason, an **owner**, an **expiry date**, and an approval where the settings require one (§10).

**Remediation plan.** A reviewed set of fix steps for findings, run through Procedures, Actions or a Core reconcile action, behind approval, then verified by a rescan (§9).

## 3. Data model

A new module, `internal/modules/compliance`, with its schema applied as other modules do: an advisory lock on `:wmi.compliance.schema` and versions in `module_migrations` (`'compliance', n`). There are no triggers and no partitions, as elsewhere. Retention is a daily delete, as in `vulnerabilities/retention.go`.

### 3.1 Migration 1: catalog, scans, results and findings (phase A)

```sql
CREATE TABLE compliance_settings(
  singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
  settings jsonb NOT NULL DEFAULT '{}',      -- §14 Settings tab: schedules, retention, waiver rules, incident thresholds, tools
  version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '');

-- Frameworks and controls. Built-ins are loaded from embedded files at start (origin 'builtin',
-- replaced on upgrade); imported ones are 'custom'.
CREATE TABLE compliance_frameworks(
  id text PRIMARY KEY,                       -- cis-controls-v8, soc2-2017, iso27001-2022, cis-docker, …
  name text NOT NULL, version text NOT NULL, origin text NOT NULL CHECK(origin IN ('builtin','custom')),
  description text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE compliance_controls(
  framework_id text NOT NULL REFERENCES compliance_frameworks(id) ON DELETE CASCADE,
  control text NOT NULL,                     -- "CC6.1", "A.8.9", "5.2.4"
  title text NOT NULL,                       -- WeManageIt's short paraphrase (licensing, §4.3)
  parent text NOT NULL DEFAULT '', sort integer NOT NULL DEFAULT 0,
  PRIMARY KEY(framework_id, control));

-- Checks: builtin ones embedded and versioned; lynis/openscap/kube-bench ones are created on first
-- sight of a tool's test ID (title from the tool's own output, mapping from the embedded crosswalk).
CREATE TABLE compliance_checks(
  id text PRIMARY KEY,                       -- "linux.ssh.password-auth", "lynis.SSH-7408", "kube-bench.1.2.1"
  source text NOT NULL CHECK(source IN ('builtin','lynis','openscap','kube-bench','tls','policy','drift')),
  asset_kind text NOT NULL, title text NOT NULL, rationale text NOT NULL DEFAULT '',
  severity text NOT NULL CHECK(severity IN ('critical','high','medium','low','info')),
  definition jsonb NOT NULL DEFAULT '{}',    -- builtin: {facts:[…], expr:"…", applies:"…"}; §5.1
  fix jsonb NOT NULL DEFAULT '{}',           -- {text, procedure?, action?, reconcile?}; §9
  version integer NOT NULL DEFAULT 1, retired boolean NOT NULL DEFAULT false);
CREATE TABLE compliance_check_controls(
  check_id text NOT NULL REFERENCES compliance_checks(id) ON DELETE CASCADE,
  framework_id text NOT NULL, control text NOT NULL,
  strength text NOT NULL CHECK(strength IN ('direct','partial')),
  FOREIGN KEY(framework_id, control) REFERENCES compliance_controls ON DELETE CASCADE,
  PRIMARY KEY(check_id, framework_id, control));

-- Benchmarks: ordered check lists with parameters (thresholds, allowed values).
CREATE TABLE compliance_benchmarks(
  id text PRIMARY KEY, name text NOT NULL, asset_kind text NOT NULL, origin text NOT NULL,
  checks text[] NOT NULL, params jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1);

-- What runs where: a benchmark assigned to a selector of assets, on a schedule.
CREATE TABLE compliance_assignments(
  id uuid PRIMARY KEY, benchmark_id text NOT NULL REFERENCES compliance_benchmarks(id),
  selector jsonb NOT NULL,                   -- {kinds, environments, groups, tags, workspace}
  params jsonb NOT NULL DEFAULT '{}',        -- overrides of the benchmark's params
  schedule text NOT NULL DEFAULT 'daily',    -- daily|weekly|manual|cron expression
  enabled boolean NOT NULL DEFAULT true, workspace_id uuid,
  version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '');

CREATE TABLE compliance_scans(
  id uuid PRIMARY KEY, assignment_id uuid REFERENCES compliance_assignments(id) ON DELETE SET NULL,
  benchmark_id text NOT NULL, asset text NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
  job_id uuid, source text NOT NULL, tool text NOT NULL DEFAULT '', tool_version text NOT NULL DEFAULT '',
  status text NOT NULL CHECK(status IN ('queued','running','done','failed','partial')),
  error text NOT NULL DEFAULT '', facts_digest text NOT NULL DEFAULT '',  -- sha256 of the redacted facts or raw report
  started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  passed integer NOT NULL DEFAULT 0, failed integer NOT NULL DEFAULT 0, other integer NOT NULL DEFAULT 0);
CREATE INDEX compliance_scans_asset ON compliance_scans(asset, started_at DESC);

-- High volume: kept for settings.retention.resultDays (default 90); scores and findings outlive them.
CREATE TABLE compliance_results(
  scan_id uuid NOT NULL REFERENCES compliance_scans(id) ON DELETE CASCADE,
  check_id text NOT NULL, status text NOT NULL CHECK(status IN ('pass','fail','warn','na','error','manual')),
  evidence jsonb NOT NULL DEFAULT '{}',      -- redacted, ≤ 8 KiB per result (§11.3)
  PRIMARY KEY(scan_id, check_id));

CREATE TABLE compliance_findings(
  id uuid PRIMARY KEY, check_id text NOT NULL, asset text NOT NULL,
  environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, workspace_id uuid,
  source text NOT NULL, severity text NOT NULL,            -- copied, so policy changes do not rewrite history
  state text NOT NULL CHECK(state IN ('open','resolved','waived','muted')),
  title text NOT NULL, evidence jsonb NOT NULL DEFAULT '{}', key text NOT NULL DEFAULT '', -- key: sub-item, e.g. port "tcp/8080"
  first_seen timestamptz NOT NULL DEFAULT now(), last_seen timestamptz NOT NULL DEFAULT now(), resolved_at timestamptz,
  waiver_id uuid, alert_id uuid, last_scan uuid,
  UNIQUE(check_id, asset, key));
CREATE INDEX compliance_findings_open ON compliance_findings(state, severity) WHERE state='open';
CREATE TABLE compliance_events(
  id bigserial PRIMARY KEY, finding_id uuid NOT NULL REFERENCES compliance_findings(id) ON DELETE CASCADE,
  at timestamptz NOT NULL DEFAULT now(), kind text NOT NULL,   -- opened|resolved|reopened|waived|unwaived|remediated|alert|note
  actor text NOT NULL DEFAULT '', detail jsonb NOT NULL DEFAULT '{}');

-- Daily score snapshots for history and trends (one row per scope, framework and day; kept 2 years).
CREATE TABLE compliance_scores(
  day date NOT NULL, scope text NOT NULL,    -- "global", "asset:server:…", "environment:…", "workspace:…", "group:…"
  framework_id text NOT NULL DEFAULT '',     -- '' = all checks
  passed integer NOT NULL, failed integer NOT NULL, waived integer NOT NULL, na integer NOT NULL,
  weighted_score real NOT NULL, raw_score real NOT NULL,
  PRIMARY KEY(day, scope, framework_id));
```

### 3.2 Migration 2: policies, admission, waivers (phase C)

```sql
CREATE TABLE compliance_policies(
  id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
  workspace_id uuid,                         -- NULL = instance policy (administrators); else workspace policy (§11)
  subjects text[] NOT NULL,                  -- compose|container|manifest|image|server|endpoint|stack|backup|flow|…
  selector jsonb NOT NULL DEFAULT '{}',      -- environments, groups, tags, namespaces
  expr text NOT NULL,                        -- CEL; §6
  message text NOT NULL DEFAULT '',          -- CEL string expression for the breach message
  severity text NOT NULL, admission text NOT NULL DEFAULT 'audit'
    CHECK(admission IN ('off','audit','warn','approve','enforce')),
  continuous boolean NOT NULL DEFAULT true, enabled boolean NOT NULL DEFAULT true,
  origin text NOT NULL DEFAULT 'custom',     -- custom|builtin|fleets (adapted Fleets rules, §6.6)
  approval jsonb NOT NULL DEFAULT '{}',      -- for 'approve': {groups, roles, disallowSelf, waiverDays}
  controls jsonb NOT NULL DEFAULT '[]',      -- [{framework, control, strength}]
  version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '');
CREATE TABLE compliance_policy_versions(
  policy_id uuid NOT NULL REFERENCES compliance_policies(id) ON DELETE CASCADE, version integer NOT NULL,
  body jsonb NOT NULL, at timestamptz NOT NULL DEFAULT now(), actor text NOT NULL,
  PRIMARY KEY(policy_id, version));

-- Every admission evaluation that was not a clean pass, plus passes when settings.admission.logPasses.
CREATE TABLE compliance_admissions(
  id uuid PRIMARY KEY, at timestamptz NOT NULL DEFAULT now(), hook text NOT NULL,  -- compose|image|manifest|promotion|build|catalog
  environment_id uuid REFERENCES environments(id) ON DELETE SET NULL, subject text NOT NULL,
  subject_digest text NOT NULL,              -- sha256 of the evaluated input, ties approvals to exact content
  job_id uuid, actor text NOT NULL, outcome text NOT NULL CHECK(outcome IN ('passed','warned','approval','approved','blocked')),
  breaches jsonb NOT NULL DEFAULT '[]',      -- [{policy, version, message, severity}]
  waivers uuid[] NOT NULL DEFAULT '{}', approval_id uuid);
CREATE INDEX compliance_admissions_at ON compliance_admissions(at DESC);

CREATE TABLE compliance_waivers(
  id uuid PRIMARY KEY,
  scope jsonb NOT NULL,                      -- {checks|policies, assets|selector, keys}: §10
  reason text NOT NULL, kind text NOT NULL CHECK(kind IN ('accept','compensating','false-positive','admission')),
  owner_id uuid NOT NULL,                    -- a user; must stay active (§10)
  expires_at timestamptz NOT NULL,
  status text NOT NULL CHECK(status IN ('pending','active','expired','revoked','rejected')),
  approval_id uuid, admission_id uuid REFERENCES compliance_admissions(id) ON DELETE SET NULL,
  workspace_id uuid, created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  decided_by text NOT NULL DEFAULT '', decided_at timestamptz, reminded_at timestamptz);
```

### 3.3 Migration 3: drift and baselines (phase D)

```sql
-- Host baselines: an approved snapshot of packages, users, groups, sudoers, listening ports and enabled units.
CREATE TABLE compliance_baselines(
  id uuid PRIMARY KEY, name text NOT NULL, selector jsonb NOT NULL,   -- one server, or a group/tag (golden baseline)
  snapshot jsonb NOT NULL,                   -- normalised facts, §8.3
  allow jsonb NOT NULL DEFAULT '{}',         -- patterns tolerated as drift (e.g. "ports: tcp/32768-60999 by containerd")
  source_environment uuid, approved_by text NOT NULL, approved_at timestamptz NOT NULL,
  version integer NOT NULL DEFAULT 1);

-- One row per drifted item; findings with source 'drift' point here by (asset, key).
CREATE TABLE compliance_drift(
  id uuid PRIMARY KEY, detector text NOT NULL,  -- stack|container|gitops|kube-git|helm|fleet|host|policy-object
  asset text NOT NULL, key text NOT NULL,       -- "service web: restart", "port tcp/8080", "Deployment shop/web"
  kind text NOT NULL CHECK(kind IN ('changed','missing','extra','ahead','behind')),
  desired text NOT NULL DEFAULT '', actual text NOT NULL DEFAULT '',  -- digests or short values
  diff text NOT NULL DEFAULT '',             -- redacted unified diff, ≤ 64 KiB
  first_seen timestamptz NOT NULL DEFAULT now(), last_seen timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz, UNIQUE(detector, asset, key));
```

### 3.4 Migration 4: remediation and reports (phases F and G)

```sql
CREATE TABLE compliance_plans(
  id uuid PRIMARY KEY, name text NOT NULL,
  status text NOT NULL CHECK(status IN ('draft','pending','approved','rejected','stale','running','done','failed')),
  findings uuid[] NOT NULL, steps jsonb NOT NULL,   -- [{asset, kind procedure|action|reconcile|adopt, target, params, inputs}]
  inputs text NOT NULL,                      -- digest of the findings' evidence and targets (staleness, as vuln_plans)
  dry_run jsonb, dry_run_at timestamptz, approval_id uuid, job_id uuid, result jsonb,
  created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), workspace_id uuid);

CREATE TABLE compliance_reports(
  id uuid PRIMARY KEY, kind text NOT NULL,   -- framework|asset|waivers|drift|admissions|executive
  format text NOT NULL CHECK(format IN ('pdf','csv','json')), params jsonb NOT NULL,
  sha256 text NOT NULL, size integer NOT NULL, actor text NOT NULL, at timestamptz NOT NULL DEFAULT now(),
  schedule_id uuid);                          -- set when produced by a schedule (§12)
```

Other modules' migrations:

- **approvals, version 4:** the kind check gains `'compliance'` (admission approvals, waivers and remediation plans), and `Resolved` becomes a dispatcher by kind so the vulnerabilities and compliance modules each get their own callback (§6.4).
- **No change** to `fleet_policies`, `kube_policies` or `vuln_*`. The compliance module reads them (§6.6, §8).

## 4. Benchmarks and frameworks

### 4.1 Built-in check set (recommended) versus Lynis and OpenSCAP

| Option | For | Against | Decision |
|---|---|---|---|
| **Built-in checks** (facts collected by the agent, CEL in Core) | No extra software on the server, so it works on every agent. One evaluation engine shared with policies. Fast, incremental and testable with recorded facts. Evidence is structured. We control titles and mappings. Works without root for most checks. | We maintain the content. Coverage starts smaller than SSG. | **Default.** Ships with *Linux server hardening L1/L2* (Debian/Ubuntu, RHEL family, Alpine), *Docker host and daemon* and *Docker containers*. |
| **Lynis** (GPL-3, shell) | Broad coverage, popular, runs anywhere. Its test IDs are a well-known vocabulary. | It is a shell script run as root. Its output is a flat `lynis-report.dat` with no stable per-test pass list, only warnings and suggestions. Its scoring (*hardening index*) is its own. We may not bundle it. | **Optional adapter.** Runs only when the user has installed Lynis and the agent runs with `-compliance-tools`. WeManageIt reads warnings and suggestions as findings (`lynis.<TEST-ID>`) and shows the hardening index beside our score, without mixing the two. |
| **OpenSCAP + SCAP Security Guide** (LGPL / BSD-3 content) | Authoritative XCCDF/OVAL content, real CIS/STIG profiles for RHEL, Ubuntu and Debian, and ARF results that auditors know. | Heavy. Distribution-specific datastreams. Root required. Slow (minutes). | **Optional adapter.** It is the way to get *the* CIS profile for an OS when an auditor insists on it. The agent runs `oscap xccdf eval --profile <id> --results-arf` against an installed datastream. Core parses the ARF, maps rule IDs to `openscap.<rule>` checks and keeps the raw ARF (compressed, SHA-256 in the scan) as evidence for the report. |

We will not write our own OVAL interpreter, run remote InSpec, or vendor these tools. Section 16 lists what is deferred.

### 4.2 Content and licensing

- **CIS Benchmarks** are copyrighted, and their redistribution terms forbid copying the text into a product. Checks therefore cite CIS **section numbers** and benchmark versions in mappings (`cis-ubuntu-24.04-v1.0: 5.2.7`), with titles and rationale **written by us**. We never copy recommendation text. The *CIS Controls v8* safeguard IDs are used the same way. The CIS-CAT tool and CIS's own content are not shipped. A user who licenses CIS content can import their own titles as a custom framework (§4.3).
- **SOC 2** criteria (AICPA, *Trust Services Criteria 2017, revised points of focus 2022*) and **ISO/IEC 27001:2022 Annex A** are cited by identifier (`CC6.1`, `A.8.9`) with a short paraphrase.
- Mappings are a **crosswalk file per framework** in `internal/compliance/frameworks/*.yaml`, reviewed like code. Only technical controls get automated mappings. Organisational controls (A.5.x policies, A.6.x people) show as `manual`, with a place to attach evidence (a link or a note) per reporting period.
- Every framework view and report carries the line: *Automated checks support these controls; they do not establish compliance. Control owners and auditors decide.*

### 4.3 Frameworks shipped and importable

| Framework | Coverage |
|---|---|
| CIS Controls v8 (IG1/IG2) | Mappings from all built-in checks |
| CIS Benchmark sections: Linux distributions, Docker, Kubernetes (via kube-bench IDs) | Per-check section references |
| SOC 2 (Security, plus Availability for backups and monitoring) | CC6.x (logical access), CC7.x (system operations, monitoring, vulnerabilities), CC8.1 (change management, from admission and drift), A1.2 (backups) |
| ISO/IEC 27001:2022 Annex A | A.8.5, A.8.8, A.8.9 (configuration management, mostly drift), A.8.13 (backup), A.8.15–16 (logging and monitoring), A.8.20–24 (network, TLS), A.8.32 (change management) |
| **Custom** | Imported YAML: `{framework: {id, name, version}, controls: […], mappings: [{check|policy, control, strength}]}`. Administrators only. Validated, versioned and audited. |

Mappings come from three places: checks (crosswalk), policies (`controls` column) and vulnerability findings (the vulnerabilities module's SLA state maps to CC7.1 and A.8.8 as one synthetic check, `vuln.sla`, read through an exported summary, never copied).

### 4.4 Scores

- **Per asset and benchmark:** `weighted = Σ w(pass) / Σ w(pass + fail)`, with weights critical 10, high 5, medium 3, low 1, info 0. `na`, `error` and `manual` are excluded. `error` is shown separately, because a scan that cannot read is not a pass.
- **Raw versus effective:** *raw* counts waived findings as failures. *Effective* counts them as neither passes nor failures. Both are always shown, and reports print both.
- **Per environment, group, workspace and framework:** the mean of the asset scores (each asset counts once, whatever its number of checks), plus the totals. A framework score uses only the checks mapped to it. A control is *passing* only when every `direct` check on every in-scope asset passes.
- **Project and workspace scope:** project scores cover the assets carrying the inventory's optional **project label** (§13.1); until it exists, a `project` key in `resource_metadata`. Workspace scores cover workspace-owned items (flows, actions, routes).
- **History:** `compliance_scores` holds a snapshot per day, written at 00:30 UTC by the leader loop. Trends (30, 90 and 365 days) and the *new failures this week* list read from it, so they are cheap.

## 5. Scanning

### 5.1 Built-in checks: facts and expressions

The agent never evaluates policy and never runs arbitrary commands for compliance. Core sends a **fact request**: a list of fact names from a fixed vocabulary compiled into the agent. The agent returns values, and Core evaluates each check's CEL expression over them. A check definition (embedded YAML):

```yaml
id: linux.ssh.password-auth
asset: server
severity: high
title: SSH does not accept passwords
facts: [sshd.effective]
applies: has(facts.sshd.effective)            # na when sshd is not installed
expr: facts.sshd.effective.passwordauthentication == "no"
evidence: '{"passwordauthentication": facts.sshd.effective.passwordauthentication}'
fix:
  text: Set PasswordAuthentication no in /etc/ssh/sshd_config.d/ and reload sshd. Make sure keys work first.
  procedure: builtin/harden-sshd                 # §9, optional
controls:
  - {framework: cis-controls-v8, control: "4.1", strength: partial}
  - {framework: iso27001-2022, control: A.8.5, strength: partial}
  - {framework: soc2-2017, control: CC6.1, strength: partial}
  - {framework: cis-ubuntu-24.04-v1.0, control: "5.1.x", strength: direct}
```

The fact vocabulary is versioned with the agent. When an old agent does not know a fact, the check reports `error: agent too old (needs 2026.11)`.

| Fact family | Examples | Collected from |
|---|---|---|
| `os.*` | release, kernel, boot parameters, `uname` | `/etc/os-release`, `/proc/cmdline` |
| `sysctl.*` | `net.ipv4.ip_forward`, `kernel.randomize_va_space` | `/proc/sys` (allowlisted keys) |
| `file.*` | mode, owner, existence, size for an **allowlisted path set** (`/etc/passwd`, `/etc/shadow`, `/etc/ssh/*`, cron dirs, `/etc/docker/daemon.json` …) | `stat` |
| `config.*` | parsed `sshd -T`, `login.defs`, `pam` stack names, `sudoers` *rule shape* (who may run what, never hashes), `daemon.json`, `auditd` rules | fixed parsers |
| `mounts` | options of `/tmp`, `/var/tmp`, `/dev/shm`, `/home` | `/proc/self/mountinfo` |
| `modules` | loaded and blacklisted kernel modules (cramfs, usb-storage …) | `/proc/modules`, `modprobe.d` |
| `units` | enabled and active systemd units and timers | `systemctl list-unit-files --output=json` |
| `packages` | installed names and versions (shared with the vulnerabilities SBOM path) | existing `packages` task |
| `users`, `groups` | names, UIDs, shells, locked or no-password **state**, last change, members of privileged groups | `/etc/passwd`, `/etc/group`, `/etc/shadow` **field 2 reduced to a state enum; the hash is never read into the result** |
| `ports` | listening TCP/UDP sockets, address, port, owning unit and executable | `/proc/net/{tcp,tcp6,udp,udp6}` plus `/proc/<pid>/fd` (needs root or `CAP_SYS_PTRACE`; otherwise ports without owners) |
| `firewall` | nftables or iptables default policies and rule counts per chain | `nft -j list ruleset` (summarised) |
| `docker.*` | `docker info` security options, daemon settings, socket permissions, per-container inspect (user, privileged, caps, read-only rootfs, PID limits, healthcheck, mounts, seccomp/AppArmor, published ports) | the engine API the agent already proxies |
| `time` | NTP sync state | `timedatectl show` |

Each fact has a hard size limit and a timeout. The agent returns `{facts, errors, agentVersion}`.

### 5.2 Docker CIS checks

Docker host and container checks are built-in checks over `docker.*` facts, in the spirit of docker-bench-security, but re-implemented: we do not run docker-bench, because it needs a privileged container with the host's namespaces. They cover daemon settings (live-restore, userns-remap, icc, log driver, `no-new-privileges` default, TLS on TCP sockets), file permissions on the socket and configuration, and per-container posture (non-root user, no privileged mode, no host namespaces, capabilities dropped, read-only rootfs where marked, memory and PID limits, healthcheck, no sensitive host mounts, seccomp and AppArmor not unconfined, images pinned). Container results attach to `container:` assets and roll up to their stack. Swarm services reuse the container checks on their task specs.

### 5.3 Where scans run, and when

- `compliance.scan` is a job kind (registered with `m.Jobs.Handle`), with one job per assignment run fanning out per asset with a concurrency limit (default 4 agents at a time). Each asset's scan is idempotent for the same `facts_digest`: if nothing changed since the last scan, it records a scan with copied results and does not re-evaluate.
- **Schedules:** the leader loop (`leader = append(leader, complianceModule.Start)`) runs due assignments with advisory lock `:wmi.compliance.scan`, so one replica runs it in HA. Defaults: daily for servers and containers, hourly for TLS, and on change for policies and drift (§6.5, §8).
- **On change:** a deploy, a container create, a host update run and an agent upgrade each mark the asset *due*, and the loop scans it within 5 minutes (coalesced).
- **Manual:** *Scan now* on any asset page (operators).

### 5.4 Kubernetes: kube-bench and cluster checks

- **Cluster API checks (built-in):** facts from the cluster connection: RBAC (cluster-admin bindings, wildcard roles, default service account automount), namespaces without Pod Security labels, workloads breaking PSS (reusing `podSecurityIssues`), NetworkPolicy coverage per namespace, secrets mounted as env, image pinning and registries, and API server flags when visible (managed clusters hide them, so they are `na`). These run for every cluster, including clusters reached through an agent (read-only).
- **kube-bench (opt-in per cluster, administrators):** CIS node and control-plane checks need host access. *Run kube-bench* creates a Job in the namespace `wmi-compliance` from the image `docker.io/aquasec/kube-bench@sha256:<pinned>` (pinned in Core like Gatekeeper; upgraded with WeManageIt), with `hostPID: true`, read-only host mounts as in kube-bench's own `job.yaml`, a node selector per node pool, `--json` output, a 5-minute limit and no service account token. Core reads the pod log, parses `Controls[].tests[].results[]` into `kube-bench.<id>` checks on `cluster:` assets with node evidence, then deletes the Job and namespace whatever happened. It needs a cluster connection with credentials that may create Jobs. Clusters reached through an agent cannot run it from Core. Instead, if the node's agent has `-compliance-tools` and a `kube-bench` binary, the agent runs `kube-bench --json` itself.
- **Step-up and audit:** enabling kube-bench on a cluster is a step-up operation (`PUT /api/compliance/assignments/{id}` with source `kube-bench`), because it runs a privileged pod. Every run is audited as `compliance.kube-bench.run`. Clusters where the namespace's Pod Security level is *restricted* by policy get a clear refusal, and the cluster admin must exempt `wmi-compliance`.

### 5.5 TLS and certificate posture

- **Endpoints** are collected, with no manual list needed, from: routes and websites (domains), Pangolin resources (via the exposure contribution), uptime monitors with `https`/`tls`, Core's own `certificates.Status`, and Kubernetes Ingress and Gateway TLS hosts. Users can add more endpoints by hand (operators). Each endpoint is `endpoint:<host>:<port>`, linked to the asset that serves it through the service map.
- **Prober:** Core's guarded dialer from `internal/probe`, the same one uptime uses. It refuses metadata addresses always, and private addresses unless the endpoint came from an internal source (route, ingress) or an administrator marked it internal, the same rule as Status. Since `probe` exports only `IsMetadata`/`IsPrivate`, phase E adds an exported `probe.TLSDial(ctx, target, opts)` built on the existing `dialGuard`. It does not add a second guard. Agents can be **vantage points** for endpoints only reachable inside a network (the Status design's `UptimeProbeTask`, extended with a `tls-posture` mode).
- **Checks:** certificate days left (parameter, default 14 days to fail and 30 days to warn), chain completeness and trust (system roots plus the instance's configured CAs), hostname match, key type and size, signature algorithm, protocol versions offered (TLS 1.0/1.1 fail), weak cipher suites (Go's `tls` handshake per suite group, not a full sslyze), OCSP stapling (warn), HSTS on HTTPS (warn, with `max-age`), and CAA presence (info). The profile follows **Mozilla intermediate** by default, with *modern* and *old* selectable.
- **Kubernetes TLS secrets:** only `tls.crt` is read, and only with the permission the cluster connection already has. The key is never read. Expiry is checked for secrets not served by any probed host.
- **Rate:** at most one handshake per suite group per endpoint per hour, jittered, and the posture check makes at most 12 handshakes per run.

## 6. Policy engine

### 6.1 Decision: CEL

| | **OPA / Rego** | **CEL** (`github.com/google/cel-go`) | **Built-in rule language** |
|---|---|---|---|
| Expressiveness | Full Datalog: joins, sets, partial evaluation | Expressions over typed input with macros (`all`, `exists`, `map`, `filter`), no loops and no recursion | What we build |
| Safety | Can be expensive, and needs bundling of `http.send` and friends to be turned off | **Non-Turing-complete, with a cost limit per evaluation**, no I/O | Safe |
| Embedding in Go | `opa/rego` library: a large dependency tree, plus its own runtime and storage | Small library, used by Kubernetes itself | None |
| Familiarity for our users | Gatekeeper users know it, but it is hard to read | **Kubernetes ValidatingAdmissionPolicy, Kyverno 1.12+ `validate.cel` and Envoy all use it.** Reads like the conditions people already write. | New to everyone |
| Fit with what exists | Gatekeeper engine in `policydefs.go` (in-cluster only) | **VAP engine in `policydefs.go` already emits CEL.** A Kubernetes-subject policy can be pushed into the cluster unchanged. | The Fleets `Rules` struct is effectively this, and it cannot grow without code changes |
| Type checking and good errors at save time | Weak | **Strong**, against declared input types | Strong |

**Recommendation: CEL** for policies and built-in checks, with three supporting pieces:

1. **Typed inputs per subject** (§6.2), declared once in Go and exposed to CEL as declared types, so a policy is type-checked when it is saved and the editor can autocomplete.
2. **A catalog of templates**, ready policies with parameters (the four examples below, every Fleets rule and every Kubernetes catalog rule), so most users never write CEL. A template is just CEL with `params`.
3. **Rego stays where it already is:** Gatekeeper in the cluster. A Kubernetes policy written in CEL can also be **deployed into the cluster as a VAP** (*Also enforce in the cluster*), so clients that bypass WeManageIt are held too. Rego policies are not evaluated by Core (§16).

The decision was made against OPA because it would be a second policy runtime (beside VAP's CEL), a big dependency for a Go binary that ships as one file, and a language most of our users would only meet here. A home-grown language would mean writing parsers, type checkers and documentation that CEL already has.

Limits: each policy is compiled once per version and cached. An evaluation has a cost limit (`cel.CostLimit(100000)`) and a 50 ms deadline. A policy over its limit counts as `error` and, at admission, as **fail-closed for `enforce`** and fail-open with a warning for the other modes. The admission log records which. `cel-go` is added to `go.mod`. It is Apache-2.0, pure Go, and Kubernetes already vets it.

### 6.2 Subjects and inputs

| Subject | `input` | Admission hook | Continuous source |
|---|---|---|---|
| `compose` | the rendered Compose model (`services`, `volumes`, `networks`, x-labels), plus `stack` {name, environment, tags, workspace, owner (service map)} | `stacks.Module.Policy` (compose deploys, fleet deployments, GitOps stacks, Resource Syncs) | saved stacks |
| `container` | the create spec (image, user, privileged, caps, mounts, ports, labels) | container create and replace | running containers (inspect) |
| `image` | {reference, registry, repository, tag, digest, signed?, vulnerabilities summary from the gate} | `ImagePolicy` (pulls), builds | images in use |
| `manifest` | one Kubernetes object, plus the namespace's labels and the cluster's tags | `kubernetes.Module.Policy` (forms, YAML, Helm, GitOps, kubectl proxy) | cluster workloads |
| `server` | the server's facts (§5.1), tags, groups | none | scans |
| `endpoint` | the TLS result (§5.5) | none | TLS scans |
| `asset` | the generic service-map asset {kind, id, tags, owner, relations} with summaries: backup coverage, vulnerability SLA state, monitoring | none | the daily asset sweep |
| `promotion` | the delivery promotion (items, source, target, approvals, tests) | `delivery` `gates()` | none |
| `flow`, `action` | workspace item definitions (steps, secrets referenced by name only, schedules) | delivery `Guard` on save and publish | workspace items |

Every input also has `env` {id, name, tags, groups}, `actor` {id, role, groups} (admission only) and `now`. There are **no functions that do I/O.** Data a policy needs, such as backup coverage, is precomputed into the input by Core, with a declared cost. For example, `asset.backup.status` comes from the backup coverage endpoint.

### 6.3 The four examples

```cel
// no-privileged-without-approval   subjects: [compose, container, manifest]   admission: approve
// (compose shown; the template generates the per-subject variants)
!input.services.exists(s, input.services[s].privileged == true)
// message
"service(s) " + input.services.filter(s, input.services[s].privileged == true).join(", ") + " run privileged"
```

```cel
// approved-registries   subjects: [image, compose, manifest]   admission: enforce   params: {registries: [...]}
params.registries.exists(r, input.registry == r || input.reference.startsWith(r + "/"))
```

```cel
// backups-for-prod   subjects: [asset]   continuous   selector: {tags: [prod]}   severity: high
!(input.kind in ["server","stack","container","k8s-object"]) || input.stateless ||
  input.backup.status in ["protected"]           // "unverified" fails; see message
```

```cel
// certificates-14-days   subjects: [endpoint]   continuous   severity: high
input.certificate.daysLeft > 14
```

### 6.4 Admission

**Modes:**

| Mode | At admission | Continuously |
|---|---|---|
| `off` | nothing | nothing (unless `continuous`) |
| `audit` | evaluated and recorded in `compliance_admissions`, with no message to the user | findings |
| `warn` | the deploy continues, and the execution output and UI show the breach | findings |
| `approve` | **stops the change and opens an approval** (kind `compliance`, key = the policy plus `subject_digest`). After approval, the same actor or job may apply **exactly that content** (same digest) on **the same environment only**, within 24 hours. The approval also creates a waiver for the resulting finding, lasting `approval.waiverDays` (default 30), owned by the requester. | findings |
| `enforce` | refused, with the policy name and message (409, the same shape as the Fleets `policyError`). Only a pre-existing **admission waiver** matching the subject lets it through. | findings |

**Wiring.** The current single hooks become small chains, assembled in `server.go`. Each step keeps its own messages and logs:

```
stacks.Module.Policy     = chain(fleetModule.ComposePolicy, complianceModule.ComposeAdmission)
containers image policy  = chain(fleetModule.ImagePolicy, complianceModule.ImageAdmission)
kubernetes.Module.Policy = chain(fleetModule.CheckManifests, complianceModule.ManifestAdmission)
builds                   : complianceModule.ImageAdmission after vulnModule.GateBuild
delivery gates()         : + complianceModule.PromotionAdmission (one more reason string)
delivery Guard           : + complianceModule.ItemAdmission for flow/action saves in protected targets
```

The vulnerability gate stays where it is. The image input carries its summary, so a policy can say *no image with KEV findings in prod* without re-scanning.

**Approvals.** Approvals migration version 4 adds the kind `compliance`. The `Request` carries:

- the workspace: the policy's workspace, or the settings' `approvalWorkspace` for instance policies;
- `Roles` from the policy (default `{admin}`), `Groups`, `DisallowSelf` (default true) and `Timeout` (default 24 hours);
- the description: the breach messages, the subject, the diff since the last approved digest when there is one, and the asset's owner.

`Resolved` dispatches by kind. On approve, the admission row becomes `approved` and a waiver is written. On reject, it becomes `blocked`. A job waiting on admission does not block a worker: the deploy fails fast with *waiting for approval <link>*. **Deploy again** (or the job's retry once approved) passes. A new separated right, `compliance.approve`, applies under separation of duties, as `remediation.approve` does.

**Where admission does not reach:** host Compose files read on the server (as Fleets says today), changes made directly on the engine or cluster, and Swarm services created outside WeManageIt. Those are caught by continuous evaluation and drift instead, and the docs say so.

### 6.5 Continuous evaluation

Policies with `continuous` produce findings on the matching assets:

- On **policy save**: a full evaluation job for that policy (`compliance.evaluate`), with results shown before activation as *Preview: 12 assets would fail*. This is the same idea as Fleets' *Test the rules*, but against live inventory.
- On **asset change**: the change hooks in §5.3 re-evaluate that asset's policies.
- **Sweep:** every 6 hours, the leader evaluates everything whose input changed (inputs are digested per asset and subject, so unchanged inputs are skipped).

### 6.6 Relationship to Fleets governance and Kubernetes admission rules

These are not removed and not migrated silently:

- Each Fleets rule and each Kubernetes admission rule and catalog policy has an **equivalent built-in template**. The Compliance → Policies page shows the existing Fleets policies and Kubernetes rules **read-only, as their source** (origin `fleets`/`kubernetes`), with their findings included in compliance scores (read from `fleet_policies.report`, `kube_policies` Violations and Gatekeeper counts), so the posture page is complete from day one.
- **Convert to a compliance policy** (administrators) creates the equivalent CEL policies, shows a side-by-side evaluation on current inventory that must match, and then switches the original to *report only*. This is opt-in per policy. Fleet *drift* stays in Fleets and appears in Compliance → Drift (§8.6).
- A later major version may retire the Fleets rule editor. That is a separate decision (§19).

### 6.7 Policies as code

- Policies, benchmarks, assignments and waivers can be declared in a Resource Sync (`gitops`) as a new declarable kind `compliance_policy` (TOML, like the other kinds). Policies under GitOps are read-only in the UI, with a link to their file. Plans show policy changes with a preview of their effect.
- `wmi compliance policy test <file.cel> --subject compose --input stack.yaml` evaluates locally through the API's `POST /api/compliance/policies/test` (no state change).
- Every saved version is kept (`compliance_policy_versions`) and every finding records the policy version that produced it.

## 7. Agent changes

### 7.1 New task kinds

| Kind | Body | Returns | Notes |
|---|---|---|---|
| `facts` | `{facts: ["sshd.effective", "ports", …], params}` | `{facts, errors, agentVersion}` (≤ 4 MiB) | Read-only. Allowlisted paths and parsers. Runs as the agent user. Facts that need root say so when unavailable. |
| `compliance-tool` | `{tool: lynis\|openscap\|kube-bench, profile, datastream?, timeout}` | streamed tool output plus the result file (tar), with SHA-256 | Only with the agent flag `-compliance-tools`, which is off by default. Runs only binaries found at fixed paths or in `PATH`, owned by root and not world-writable. The agent never downloads tools. Lynis runs with `--cronjob --quiet --no-colors`; it is a shell script running as root, which is why the flag is separate. |

Both are signed like every task (`SignTask`/`VerifyTask`). Neither is added to `readOnlyTask`: **servers awaiting approval are not scanned**. Their facts would reach Core before the server is trusted, and their scores would be meaningless.

### 7.2 Shared facts with existing tasks

`packages` stays the source of package lists (the vulnerabilities module already reads it), and `facts.packages` simply calls the same code. `os-check` (pending updates) feeds the *security updates pending for more than N days* check. Container facts reuse the engine proxy the agent already has, with no new privilege.

### 7.3 Privacy and safety in fact collection

- `/etc/shadow` is read only to derive a per-user state (`locked`, `no-password`, `password`, `expired`). The hash never leaves the parser. `authorized_keys` produce key types and fingerprints only.
- `sudoers` produce rule shapes (`user/group → hosts → runas → commands or ALL, NOPASSWD flag`). Environment and secret-looking values are dropped.
- `daemon.json` and other parsed configuration pass through the same `Redact` key list as audit (`secretKey` regex), applied **agent-side** before sending, and Core applies it again before storing.
- Fact names are a compile-time allowlist. An unknown fact name is an error, not a path to read.

### 7.4 Windows and other platforms

Windows agents get no fact collection in this design: their checks are `na` (*not supported on Windows*) until a Windows benchmark exists (§16).

## 8. Configuration drift

Every detector produces `compliance_drift` rows and a finding with source `drift` per asset and key (check IDs `drift.<detector>`). The severity is set per detector in the settings (default *medium*) and can be raised by policy, for example *drift on prod is high*. Detectors use existing comparisons wherever one exists.

### 8.1 Saved stacks against the engine

- **Cheap path:** Compose labels every container with `com.docker.compose.config-hash`. Core renders the saved definition (with its Values and override files) through the agent's `docker compose config --hash=*`, which is a new action on the existing `compose` task and read-only, and compares the hashes per service. Equal hashes mean no drift.
- **Detail path:** when the hashes differ, Core compares the rendered service with the container's inspect output. It reports image (tag and digest), environment **names** (values only when not secret-looking, otherwise *changed*), ports, mounts, restart policy, resources, labels, networks, privileged and capabilities. The diff is redacted.
- **Kinds:** `changed` (a service's config differs, or `docker update` changed limits or restart), `missing` (a service with no container), `extra` (a container with the project label that is not in the definition) and `behind` (a container runs an older digest than the tag that was deployed, when the deployment recorded the digest).
- **Host Compose files** (stacks whose definition lives on the server): the agent sends the file's SHA-256 with the facts. A change since the last deploy is drift `changed`, *edited on the server*.

### 8.2 GitOps desired state against actual

- **Resource Syncs:** a scheduled read-only `gitops.plan` per sync (it exists as a job kind), at most hourly. Steps whose `Action` is not `unchanged` become drift `ahead` (Git has changes not applied). Combined with §8.1 on the stacks a sync owns, this closes the gap GITOPS.md documents: an edit on the engine is now reported as drift `changed`, *changed outside Git*, while Git still matches the saved definition.
- **Repository-owned stacks** (`automation.StackOwner`): the Git file at the branch head against the saved definition (`ahead`), plus §8.1.
- **Pangolin blueprints:** the plugin's existing drift signal ("Pangolin drifted from it") is read through the sync step notes.

### 8.3 Host baselines

- **Capture:** *Create baseline* on a server (or a group or tag, for golden baselines) takes current facts `packages`, `users`, `groups`, privileged group members, `sudoers` shapes, `ports` (with owners), `units` (enabled), `firewall` summary and `authorized_keys` fingerprints, normalises them (sorting, ignoring ephemeral ports and package release suffixes as configured), and stores the snapshot. An administrator approves a baseline, and it is versioned.
- **Compare:** each scan's facts against the assigned baseline. Results are `extra` (a new user, a new listening port, a new enabled unit), `missing` (a removed package or user) and `changed` (a package version, a shell, a port's owner). Package version changes from **reviewed host update plans or vulnerability remediation runs** are recognised by their run's record and auto-accepted into the baseline (version bump, audited as `compliance.baseline.advance`). Everything else needs a person.
- **Accept:** *Accept into baseline* (operators propose, administrators approve, or both may be an administrator without separation) updates the baseline. It is the drift equivalent of a waiver, with no expiry.

### 8.4 Kubernetes manifests against the cluster

- **Kubernetes GitOps syncs** (`kube_git_syncs`): a read-only `ApplyObjects(…, ApplyOptions{DryRun: true})` with the sync's objects at its last commit, scheduled at most every 15 minutes per sync and skipped when `heal` is on (heal already re-applies). Each `Change` with action `update` is drift `changed`, with the redacted Before/After diff. Objects that carry the sync's label but are no longer in Git are `extra`, and objects in Git that are not in the cluster are `missing`.
- **Helm releases with a source:** the rendered manifest of the deployed revision against live objects, through the same dry-run comparison, plus `ahead` when the source moved and the release does not follow it.
- **Policy objects:** VAP and Gatekeeper objects WeManageIt reconciles are already restored. Each restore (`kubernetes.policy.restore` audit) is also recorded as resolved drift, so the history shows that someone changed them.
- Objects managed by Argo CD or Flux are reported only as `na` (*managed by Argo CD*), since those tools own their drift.

### 8.5 Containers deployed by WeManageIt (not in stacks)

Single-container deployments (Container deployments, GitOps `deployment` kind) store their declaration. The comparison against the inspect output follows the §8.1 detail path.

### 8.6 Fleet deployment drift

This is read from `fleet_policies.report` (`Drift{State changed|missing|pending}`) and shown with the others. It is not recomputed. *Remediate* calls the Fleets action (§9.2).

### 8.7 Acting on drift

Each drift item offers a fix that comes from the detector:

| Detector | Re-apply desired | Adopt actual |
|---|---|---|
| stack | redeploy the saved definition (the existing stack deploy, gated as always) | *Save running config*: not offered. Compose cannot be reliably reconstructed from containers. The person edits the definition. |
| gitops / repository | apply the sync's plan, or redeploy | **Propose to Git**: `ProposeGit` (used by vulnerabilities) opens a merge request with the saved definition |
| host baseline | the bound Procedure for the item kind, if any (for example *disable unit*), otherwise manual | accept into the baseline |
| kube-git / helm | sync now, or upgrade to the release's values | Propose to Git (manifests); not offered for Helm |
| fleet | Fleets' *Remediate drift* | not offered |

Both kinds of fix are remediation steps (§9), so they go through plans, approvals and audit. Redeploying through an existing flow keeps every admission check on the way.

## 9. Remediation

### 9.1 Suggested fixes

Every check and policy has a `fix.text` written for a person: what to change, where, and what to verify first (*make sure keys work before turning off passwords*). Policies can supply their own fix text. Lynis and OpenSCAP findings show the tool's own suggestion text, attributed to the tool, and the OpenSCAP rule's fix text when the datastream includes one (as SSG does).

### 9.2 One-click remediation, behind approval

A finding's **Fix** offers what its check or detector binds:

| Binding | Runs as | Notes |
|---|---|---|
| `procedure: <id>` | a Procedure run (`PrepareSchedule` → `jobs.Enqueue`), with the asset as its target and the check's params | WeManageIt ships a **starter library** of Procedures for common hardening: `harden-sshd`, `set-sysctl`, `disable-unit`, `mount-options`, `docker-daemon-defaults`, `remove-user-from-group`. They are installed as normal, editable Procedures in a *Compliance* folder, so nothing runs code the user cannot read. |
| `action: <id>` | an Action run (`PrepareScheduled`) with `{finding, asset, evidence}` arguments | for organisation-specific fixes, such as rotating a certificate through an ACME Action |
| `reconcile: <detector action>` | a Core action: stack redeploy, GitOps apply, Kubernetes sync now, Fleets remediate | §8.7 |
| `adopt` | a Git merge request or a baseline update | §8.7 |

**Flow** (the vulnerability patch-plan pattern, adapted):

1. **Plan:** *Fix* on one finding, or *Fix selected* on a filter, builds a `compliance_plans` row with one step per (asset, binding). Findings that share a binding and asset are grouped. The plan stores an inputs digest of the findings' evidence and the targets' versions.
2. **Dry run:** each Procedure step runs in its dry-run mode when it declares one (the starter library does: it prints the change it would make). Reconcile steps run their existing preview (stack diff, GitOps plan, Kubernetes dry run). The result is saved on the plan.
3. **Approve:** an approval of kind `compliance` (subkind `plan` in the key). Roles come from the settings (default `{admin}`), `DisallowSelf` defaults to true, and the separated right is `compliance.remediate`. Approving never runs the plan.
4. **Run:** *Run now* or *Run in the next maintenance window* (the windows from the vulnerability policy are reused, so there is one place for windows). Running is a **step-up operation**. Before each step the inputs digest is rechecked, and a step whose finding changed is skipped as *stale*.
5. **Verify:** each step's assets are rescanned for the affected checks only, through a `facts` task limited to those facts. A finding that no longer fails is `resolved`, with the plan, run and step as evidence. One that still fails marks the step *Still failing*, with the new evidence.

**Automatic remediation** is not part of the first build. A later opt-in phase (I1) allows it for low-risk bindings only, off by default, with the limits of vulnerability *auto rules*: maintenance windows, at most one plan per rule and asset per day, never on assets tagged prod or criticality 1 unless the rule says so, and never after a failed run on the asset in the last 14 days.

## 10. Exceptions and waivers

- **Scope:** one finding; a check or policy on a set of assets (selector); or a check or policy on a key pattern (for example *port tcp/9100 by node_exporter on group monitoring*). **Admission waivers** match subjects (environment, project or namespace, policy) and let a matching change through `enforce` or `approve`.
- **Required fields:** reason, kind (`accept` risk, `compensating` control (describe it), `false-positive`, `admission`), **owner** (any active user; defaults to the requester), and **expiry date**. Expiry is required, with a maximum set in the settings (default 365 days; 90 for critical). There are no permanent waivers. A false positive that is permanent belongs in a check fix or a policy change.
- **Approval:** set in the settings per severity. The default is that critical and high waivers need an approval (kind `compliance`, subkind `waiver`, roles `{admin}`, no self-approval), and medium and low ones are active at once and audited. Under separation of duties, the separated right is `compliance.waive`.
- **Lifecycle:**
  - Owners are notified (through the Alerters, as vulnerability reports are) 14 days and 1 day before expiry.
  - On expiry the waiver becomes `expired` and its findings reopen with the event *waiver expired*. A critical finding then follows §13.2.
  - If an owner is deactivated, their waivers are flagged *owner left* on the Waivers tab and in the weekly report. They do not expire early, but renewal requires a new owner.
  - *Renew* creates a new waiver that links to the old one, so history is never edited.
- **Scoping:** workspace administrators may waive findings of their workspace's assets for workspace policies. Instance policies and benchmarks need Core administrators.
- **Reuse:** vulnerability exceptions stay in the vulnerabilities module. The waiver list shows them in a read-only section, so an auditor sees all accepted risk in one place.

## 11. Permissions and scoping

### 11.1 Who may do what

| Who | May |
|---|---|
| Viewers (within their server access) | Read scores, results, findings, drift, policies, waivers and admission decisions for assets they may see. Evidence is shown redacted. Diffs hide secret-looking values unless the role may read them, as Kubernetes diffs do. |
| Operators | Scan now; create endpoints; propose baselines; request waivers; build plans and dry runs; request approvals; test policies; download reports for assets they may see |
| Workspace admins | Workspace policies (subjects and selectors limited to the workspace's own items and assets); waivers for them; workspace report schedules |
| Core administrators | Instance policies, benchmarks, assignments and frameworks; settings; approve baselines, waivers and plans (subject to separation of duties); run plans; enable kube-bench and tool adapters; convert Fleets rules |

### 11.2 Scoping rules

- Every list route is registered in `filterList` (`auth/authorize.go`) by asset. The asset's environment decides visibility in resource mode (`ResourceLevel`, `Permits`) and through server-scoped grants. Workspace items (flows, actions) use `workspaces.Role`. A score aggregated over assets the caller cannot see is **recomputed on the visible subset**, so totals never leak the existence or state of hidden assets.
- Reports are generated **as the requesting user**, with the same filter, and the report says *scope: assets visible to <user>*. Scheduled reports run as the user who saved the schedule, checked again at each run, as Kubernetes GitOps syncs do with their owner.
- Admission runs inside the deploying job as its actor. Policy messages must not reveal other assets: CEL inputs contain only the subject and its own precomputed summaries.

### 11.3 Secrets and evidence

- Evidence is redacted at the agent (§7.3) and again by Core (`platform.Redact`) before storage, and capped at 8 KiB per result. Raw tool reports (ARF, kube-bench JSON) are compressed, size-capped (16 MiB) and stored as sealed blobs (`Vault.Seal`), because they can contain host details. They are unsealed only for an administrator's download or a report build.
- Write-only fields are declared with `platform.AuditSecrets` in `compliance/audit_secrets.go` (for example the action params of a plan step), following the existing pattern.
- Nothing in compliance stores a credential. Kube-bench uses the cluster connection's existing credentials. TLS probes send no credentials.

### 11.4 Step-up operations (added to `DefaultStepUp`)

`PUT /api/compliance/settings`, `POST /api/compliance/policies` and `PUT /api/compliance/policies/{id}` when admission is `enforce` or `approve`, `DELETE /api/compliance/policies/{id}`, `POST /api/compliance/plans/{id}/run`, `PUT /api/compliance/assignments/{id}` for `kube-bench`, `lynis` and `openscap` sources, `POST /api/compliance/waivers/{id}/approve` for critical waivers, and `DELETE /api/compliance/baselines/{id}`.

### 11.5 Audit

Audited actions: `compliance.policy.save|delete|convert`, `compliance.assignment.save`, `compliance.scan.start`, `compliance.kube-bench.run`, `compliance.admission.blocked|approved` (system entries per decision, as the vulnerability gate does), `compliance.waiver.request|approve|reject|revoke|expire`, `compliance.baseline.create|approve|accept|advance`, `compliance.plan.create|approve|run`, `compliance.report.download|schedule`, and `compliance.settings.save`.

## 12. API

All routes are under `/api/compliance`, in `internal/modules/api/spec.go`, `openapi.json` and the generated clients and CLI. The proposed `spec.go` entries use the existing tuple order (method, path, summary, request, response, role, status, description):

```go
// Overview, scores and history
{"GET", "/api/compliance/overview", "Compliance overview", "", "ComplianceOverview", "user", 200, "Effective and raw scores for the visible assets, per framework and environment, with open findings by severity, drift counts, waivers expiring within 14 days and the last scans. Scores are recomputed on the assets the caller may see."},
{"GET", "/api/compliance/scores", "Score history", "", "ComplianceScore[]", "user", 200, "Daily snapshots for scope (global, asset:…, environment:…, group:…, workspace:…) and framework, from–to (at most 2 years)."},
{"GET", "/api/compliance/assets/{asset}", "Compliance of one asset", "", "ComplianceAsset", "user", 200, "asset is kind:id. Benchmarks assigned, the latest scan per benchmark, results with evidence, open findings, drift and waivers."},
// Frameworks and checks
{"GET", "/api/compliance/frameworks", "List frameworks", "", "ComplianceFramework[]", "user", 200, "Built-in and imported frameworks with their control counts and, per control, the mapped checks and policies and the visible pass state."},
{"GET", "/api/compliance/frameworks/{id}", "Read a framework", "", "ComplianceFramework", "user", 200, ""},
{"PUT", "/api/compliance/frameworks/{id}", "Import or replace a custom framework", "ComplianceFrameworkImport", "ComplianceFramework", "admin", 200, "Custom frameworks only; built-ins are read-only. Validates control IDs and mappings."},
{"DELETE", "/api/compliance/frameworks/{id}", "Delete a custom framework", "", "OK", "admin", 200, ""},
{"GET", "/api/compliance/checks", "List checks", "", "ComplianceCheck[]", "user", 200, "Filter by source, asset kind, framework and control."},
{"GET", "/api/compliance/benchmarks", "List benchmarks", "", "ComplianceBenchmark[]", "user", 200, ""},
// Assignments and scans
{"GET", "/api/compliance/assignments", "List benchmark assignments", "", "ComplianceAssignment[]", "user", 200, ""},
{"POST", "/api/compliance/assignments", "Assign a benchmark", "ComplianceAssignmentInput", "ComplianceAssignment", "admin", 201, "A benchmark on a selector of assets with params and a schedule. kube-bench, lynis and openscap sources require step-up."},
{"PUT", "/api/compliance/assignments/{id}", "Change an assignment", "ComplianceAssignmentInput", "ComplianceAssignment", "admin", 200, "Version-checked."},
{"DELETE", "/api/compliance/assignments/{id}", "Remove an assignment", "", "OK", "admin", 200, "Results and findings stay until they age out or resolve."},
{"POST", "/api/compliance/scans", "Scan now", "ComplianceScanRequest", "Job", "operator", 202, "{asset? | assignmentId?, checks?}; job compliance.scan. Servers awaiting approval are refused (409)."},
{"GET", "/api/compliance/scans", "List scans", "", "ComplianceScan[]", "user", 200, "Newest first; asset, assignment and status filters."},
{"GET", "/api/compliance/scans/{id}", "Read a scan", "", "ComplianceScan", "user", 200, "With its results and evidence."},
{"GET", "/api/compliance/scans/{id}/raw", "Download a scan's raw tool report", "", "file", "admin", 200, "ARF, Lynis report or kube-bench JSON, unsealed for the download; audited."},
// Findings
{"GET", "/api/compliance/findings", "List findings", "", "ComplianceFinding[]", "user", 200, "Filter by state, severity, source, check, policy, framework, control, asset, environment, group and workspace; paged."},
{"GET", "/api/compliance/findings/{id}", "Read a finding", "", "ComplianceFinding", "user", 200, "With evidence, history, mapped controls, the fix, the waiver and the compliance alert."},
// Policies
{"GET", "/api/compliance/policies", "List policies", "", "CompliancePolicy[]", "user", 200, "Compliance policies and, read-only, Fleets and Kubernetes rules as sources (origin)."},
{"POST", "/api/compliance/policies", "Create a policy", "CompliancePolicyInput", "CompliancePolicy", "admin", 201, "CEL is type-checked against the subjects' inputs; 400 with positions on errors. Workspace admins may create policies in their workspace. Step-up when admission is enforce or approve."},
{"GET", "/api/compliance/policies/{id}", "Read a policy", "", "CompliancePolicy", "user", 200, "With its versions and current finding counts."},
{"PUT", "/api/compliance/policies/{id}", "Change a policy", "CompliancePolicyInput", "CompliancePolicy", "admin", 200, "Version-checked; refused for policies owned by a Resource Sync."},
{"DELETE", "/api/compliance/policies/{id}", "Delete a policy", "", "OK", "admin", 200, "Its findings resolve with the reason policy deleted. Step-up."},
{"POST", "/api/compliance/policies/test", "Test a policy", "CompliancePolicyTest", "CompliancePolicyTestResult", "operator", 200, "Evaluates draft CEL against a pasted input or against the caller's visible inventory (preview: which assets would fail). Changes nothing."},
{"POST", "/api/compliance/policies/convert", "Convert Fleets or Kubernetes rules", "CompliancePolicyConvert", "CompliancePolicyConversion", "admin", 200, "Shows the equivalent CEL policies and a side-by-side evaluation; apply=true creates them and sets the source to report only."},
{"GET", "/api/compliance/policies/templates", "List policy templates", "", "CompliancePolicyTemplate[]", "user", 200, ""},
// Admission
{"GET", "/api/compliance/admissions", "List admission decisions", "", "ComplianceAdmission[]", "user", 200, "Newest first (limit 1–500): hook, environment, subject, outcome, breaches, waivers and the approval."},
// Drift and baselines
{"GET", "/api/compliance/drift", "List drift", "", "ComplianceDrift[]", "user", 200, "Filter by detector, kind, asset and state. Diffs are redacted."},
{"POST", "/api/compliance/drift/check", "Check for drift now", "ComplianceDriftCheck", "Job", "operator", 202, "{asset? | detector?}; job compliance.drift."},
{"GET", "/api/compliance/baselines", "List host baselines", "", "ComplianceBaseline[]", "user", 200, ""},
{"POST", "/api/compliance/baselines", "Create a baseline", "ComplianceBaselineInput", "ComplianceBaseline", "operator", 201, "From a server's current facts; pending until an administrator approves it."},
{"POST", "/api/compliance/baselines/{id}/approve", "Approve a baseline", "", "ComplianceBaseline", "admin", 200, ""},
{"POST", "/api/compliance/baselines/{id}/accept", "Accept drift into a baseline", "ComplianceBaselineAccept", "ComplianceBaseline", "operator", 200, "{drift: [ids]}; a new version, pending approval unless the caller is an administrator without separation of duties."},
{"DELETE", "/api/compliance/baselines/{id}", "Delete a baseline", "", "OK", "admin", 200, "Step-up."},
// Waivers
{"GET", "/api/compliance/waivers", "List waivers", "", "ComplianceWaiver[]", "user", 200, "With owner, expiry and status; includes vulnerability exceptions read-only (source vulnerabilities)."},
{"POST", "/api/compliance/waivers", "Request a waiver", "ComplianceWaiverInput", "ComplianceWaiver", "operator", 201, "Reason, kind, owner and expiry are required; expiry within the settings' maximum for the severity. Opens an approval when the settings require one."},
{"POST", "/api/compliance/waivers/{id}/renew", "Renew a waiver", "ComplianceWaiverInput", "ComplianceWaiver", "operator", 201, "A new waiver linked to the old one."},
{"DELETE", "/api/compliance/waivers/{id}", "Revoke a waiver", "", "OK", "operator", 200, "Administrators and the owner revoke; operators withdraw their own pending requests. Covered findings reopen."},
// Remediation
{"POST", "/api/compliance/plans", "Build a remediation plan", "CompliancePlanInput", "CompliancePlan", "operator", 201, "{findings: [ids]} or a filter; one step per asset and binding."},
{"GET", "/api/compliance/plans", "List remediation plans", "", "CompliancePlan[]", "user", 200, ""},
{"GET", "/api/compliance/plans/{id}", "Read a remediation plan", "", "CompliancePlan", "user", 200, ""},
{"POST", "/api/compliance/plans/{id}/dry-run", "Dry-run a plan", "", "Job", "operator", 202, ""},
{"POST", "/api/compliance/plans/{id}/approval", "Request approval for a plan", "", "Approval", "operator", 201, "409 when one is open or the plan is not a draft."},
{"POST", "/api/compliance/plans/{id}/run", "Run an approved plan", "CompliancePlanRun", "Job", "admin", 202, "{when: now|window}. Step-up. Stale steps are skipped."},
{"DELETE", "/api/compliance/plans/{id}", "Delete a plan", "", "OK", "admin", 200, ""},
// Endpoints (TLS)
{"GET", "/api/compliance/endpoints", "List TLS endpoints", "", "ComplianceEndpoint[]", "user", 200, "Discovered and added endpoints with their latest posture."},
{"POST", "/api/compliance/endpoints", "Add a TLS endpoint", "ComplianceEndpointInput", "ComplianceEndpoint", "operator", 201, "host:port and an optional vantage agent; private addresses need an administrator to mark them internal."},
{"DELETE", "/api/compliance/endpoints/{id}", "Remove an added endpoint", "", "OK", "operator", 200, "Discovered endpoints cannot be removed, only excluded in settings."},
// Reports
{"GET", "/api/compliance/reports/{kind}", "Download a compliance report", "", "file", "user", 200, "kind framework|asset|waivers|drift|admissions|executive; format pdf|csv|json; framework, scope, from, to. Generated as the caller, recorded with its SHA-256 and audited."},
{"GET", "/api/compliance/reports", "List generated reports", "", "ComplianceReport[]", "user", 200, "The caller's own, or all for administrators: kind, format, parameters, SHA-256 and size (for auditors to match a file to its record)."},
// Settings
{"GET", "/api/compliance/settings", "Read compliance settings", "", "ComplianceSettings", "user", 200, ""},
{"PUT", "/api/compliance/settings", "Change compliance settings", "ComplianceSettings", "ComplianceSettings", "admin", 200, "Version-checked. Step-up."},
```

Report schedules use the existing **schedules** module, with a new target kind `compliance-report` (deliver to Alerters or e-mail as the vulnerability reports do). There is no separate scheduler.

CLI: `wmi compliance score [--framework]`, `wmi compliance findings`, `wmi compliance scan <asset>`, `wmi compliance policy test|apply`, `wmi compliance waive <finding> --owner --expires --reason` and `wmi compliance report <kind> --format pdf -o file`, all through the generated operations.

## 13. Interlocks with sibling designs

These are references only. Each sibling design owns its side.

### 13.1 Service map and inventory ([service-map-inventory.md](service-map-inventory.md))

- Compliance uses the inventory's **asset keys** (§2) and does not keep its own inventory. The inventory's asset page, health overlay and map badges read the adapter it expects, `Findings(ctx, assetIDs) map[id]FindingCounts`, which compliance implements over open findings, with drift counts included. The full panel is served by `GET /api/compliance/assets/{asset}`.
- **Project label** (inventory decision Q2): the optional project label on infrastructure decides **project scores** and project-scoped policy selectors (`selector.projects`). Until the label exists, a `project` key in `resource_metadata` is used instead.
- **Owner team** in the inventory is the default waiver owner and the routing hint on compliance alerts.
- **Criticality and stage** are policy inputs (`input.asset.criticality`, `input.asset.stage`).
- **Relationships** provide inputs that are not otherwise available: *an endpoint served by a stack tagged prod*, or *a stack that depends on a database without backups*. They come through the `asset` subject's `relations`, precomputed with a bounded depth of 2.
- Until the inventory module lands, assets resolve through the existing modules and tags. The resolver switches when the inventory's adapter is present, with no migration, because the keys are the same.

### 13.2 Incidents and on-call ([incidents-oncall.md](incidents-oncall.md))

The Incidents design takes compliance signals **as alerts**: drift and findings reach incidents through alert rules, and Incidents adds no separate path for them. Accordingly:

- Compliance raises and resolves alerts of type **`compliance`** through `alerts.Raise`/`alerts.Resolve`. This covers new critical findings (benchmark, policy or drift), by default on assets whose stage is production or that are tagged `prod`, and `blocked` admissions in protected environments when `alerts.onBlocked` is on. One alert per asset groups that asset's critical findings. Its labels are `severity`, `source`, `check`, `asset`, `project` and `stage`, so incident rules (source `alert`, with the label matchers from the Incidents decisions) choose what pages. The alert resolves when the asset has no qualifying open finding left.
- The incident rules' `compliance` source is for **change records**: compliance publishes resolved drift and executed remediation plans as change entries for incident timelines.
- Compliance never opens or closes incidents itself, and keeps no `incident_id`. The finding drawer shows open incidents for its asset through the Incidents module's per-asset API.
- Waiving a finding resolves its alert only when no other qualifying finding remains, and the waiver is recorded in the alert's message.

### 13.3 Search ([search.md](search.md))

- Findings and drift items register as the **`finding` type** in the record corpus, with expression GIN indexes added on `compliance_findings` (title, check, asset) and `compliance_drift` (asset, key) in compliance's own migration. The scope predicate is the one in §11.2: the asset's server, stack or workspace reach.
- Policies, waivers and controls register as entity types (`compliance-policy`, `waiver`, `control`). Only names, IDs, reasons and owners are indexed. Evidence, diffs and CEL source are never indexed.
- The fields `is:drifted`, `has:finding` and `finding.severity` are added to the server, stack and container types.

### 13.4 Observability ([observability-workspace.md](observability-workspace.md))

Metrics are exported through the Platform metrics registry:

- `wmi_compliance_score{scope,framework}`;
- `wmi_compliance_findings{severity,source,state}`;
- `wmi_compliance_drift{detector,kind}`;
- `wmi_compliance_admissions_total{hook,outcome}`;
- `wmi_compliance_waivers_expiring{days}`;
- `wmi_compliance_scan_duration_seconds{source}`.

Labels carry no asset names, so cardinality stays bounded. Per-asset data stays in the API. The observability workspace can chart these, and a *Compliance* dashboard widget (for the dashboard workspace's catalog) reads `GET /api/compliance/overview`.

### 13.5 Vulnerabilities

- **Patterns reused, not shared tables:**
  - findings with first/last seen and events;
  - exceptions → waivers;
  - patch plans → compliance plans (inputs digest, dry run, approval kind, separated right, verification by rescan);
  - gate decisions → admission decisions;
  - CSV/Markdown reports → reports;
  - retention.
- **Data shared by API:**
  - the vulnerability SLA summary per asset for the `asset` subject and the `vuln.sla` synthetic check (§4.3);
  - the image gate's summary for the `image` subject;
  - maintenance windows;
  - vulnerability exceptions, shown read-only among waivers.

### 13.6 Plugins

**Plugin API 6** adds two contributions, agreed with that work: **fact collectors** (a plugin supplies facts for an asset kind, for example Mailcow's DKIM, SPF and DMARC posture as `domain` facts, through its sandboxed host calls) and **check bundles** (CEL checks, benchmarks and crosswalk mappings in the manifest, validated and type-checked at install). Plugin facts are typed by the manifest, size-capped and redacted like agent facts, and plugin checks can only read the facts their bundle declares.

## 14. UI

A new **Compliance** page in the Security area (beside Vulnerabilities), in Graphite Evolution. It lives in `web/src/modules/compliance/` and is registered in `web/src/lib/workspaces.ts` (`Page`, `pageAreas`) and `App.tsx`, with tabs like `Vulnerabilities.tsx`:

| Tab | Shows |
|---|---|
| **Overview** | Effective and raw scores with a 90-day trend line. Scores per framework (tiles). Lowest-scoring environments and assets. New failures this week. Drift counts by detector. Waivers expiring in 14 days. Admission blocks in 7 days. Every number links to a filtered list. |
| **Findings** | A table filtered by severity, source, framework/control, asset, environment, group, workspace and state. Bulk actions: *Fix selected* (plan), *Request waiver*. The finding drawer shows evidence, mapped controls, the fix text and binding, history, the linked waiver, the alert and the open incidents for the asset. |
| **Frameworks** | A framework picker, then the control tree with pass/fail/manual per control, the checks and policies behind each control, and manual evidence entries per period. The disclaimer line sits on top. |
| **Benchmarks** | Benchmarks and assignments (selector, schedule, params), the last runs, *Scan now*, tool adapters (Lynis, OpenSCAP, kube-bench) with their status per server or cluster |
| **Policies** | Compliance policies plus read-only Fleets and Kubernetes sources. The editor has the CEL source, subject picker, typed autocomplete, message expression, admission mode, continuous flag, controls and approval settings. **Test** has a pasted input and an *against inventory* preview. Templates. Versions with diff. |
| **Admission** | The decision log (as the vulnerability Gate tab): outcome, subject, breaches, waiver, approval link |
| **Drift** | Grouped by asset, with detector, kind, desired/actual, the diff viewer (redacted), *Re-apply*, *Propose to Git* and *Accept into baseline*. Baselines sub-tab. |
| **Waivers** | Active, pending, expiring and expired waivers, with owner, reason, kind, scope and expiry. *Renew* and *Revoke*. *Owner left* flags. Vulnerability exceptions appear read-only in their own section. |
| **Remediation** | Plans with steps, dry runs, approval state and runs with verification evidence |
| **Reports** | Generate (kind, framework, scope, period, format), generated reports with SHA-256, schedules |
| **Settings** | Schedules, retention, severities for drift, waiver limits and approvals, alert rules (§13.2), TLS profile and thresholds, tool adapters, the approval workspace |

**Elsewhere in the UI:**

- Server, stack, container, cluster and endpoint pages get a **Compliance** panel: score, failing checks and drift, with *Scan now*.
- Execution output for blocked deploys links to the admission entry and the approval.
- The attention queue gains *critical compliance findings*, *waivers expiring*, and *admissions waiting for approval*.
- The UI is checked at desktop width and at 390 px, as the other pages are.

## 15. Reports

- **Kinds:**
  - **framework**: per control, the state, the mapped checks and their pass rate per asset, waivers with owner and expiry, manual evidence, and the disclaimer;
  - **asset**: per asset, every benchmark result with evidence;
  - **waivers**: all accepted risk, including vulnerability exceptions;
  - **drift**: drift items in a period, how each was resolved, and by whom;
  - **admissions**: change-management evidence for SOC 2 CC8.1 and ISO A.8.32, covering blocked, approved and warned changes with approvers;
  - **executive**: one page of scores and trends.
- **Period:** each report covers a period (from/to) and reads `compliance_scores`, findings with their events, admissions and waivers as they were in that period, so a report for last quarter is reproducible.
- **CSV:** one file per table (findings, results, waivers, admissions, drift) in a ZIP for multi-table kinds, with stable column names, documented in docs/COMPLIANCE.md. Formula injection is prevented: cells starting with `= + - @` are prefixed with `'`.
- **PDF:** generated server-side in Go with a pure-Go PDF library (candidate `github.com/go-pdf/fpdf`, MIT), with the embedded Graphite fonts. The layout is a cover with scope (*assets visible to <user>*), period, generation time, the instance's name and the report's SHA-256 in the footer of each page. There are tables and short charts drawn as vector graphics. Server-side PDF keeps the output identical for schedules and API calls, without a headless browser.
- **Integrity:** each report is recorded (`compliance_reports`) with its SHA-256, size, actor and parameters, and its download is audited. The *Reports* tab lets anyone check a file's hash against the record. Reports are not signed: the hash record is the integrity check (§19).

## 16. Comparison with other tools

| Capability | Wiz / Prisma Cloud (CSPM, self-hosted subset) | Kyverno | Chef InSpec | Lynis Enterprise | Rudder | **This design** |
|---|---|---|---|---|---|---|
| Host hardening benchmarks | agentless snapshot scanning | n/a | yes (profiles) | yes | yes | **Match:** built-in checks plus Lynis/OpenSCAP adapters |
| Docker benchmark | yes | n/a | profile | partial | partial | **Match** (built-in) |
| Kubernetes CIS | yes | n/a | profile | no | no | **Match** via kube-bench, plus API checks |
| Cloud provider posture (AWS/Azure/GCP accounts, IAM graph) | core feature | n/a | via cloud profiles | no | no | **Skip.** WeManageIt manages self-hosted infrastructure. Could come later through plugins. |
| Attack-path / toxic-combination graph | core feature | n/a | no | no | no | **Defer.** The service-map relations allow simple combinations in policies (public + critical vuln + no backup). A graph engine is out of scope. |
| Admission control with policies as code | yes (K8s) | **core feature** (validate, mutate, generate, verifyImages) | no | no | no | **Match** validate (with approve mode) across Compose, containers, images, manifests and promotions. **Defer** mutate/generate. **Skip** in-cluster webhooks of our own (VAP plus Gatekeeper exist). **Defer** image signature verification (cosign) as a policy input. |
| Policy language | proprietary + Rego | YAML + CEL + JMESPath | Ruby DSL | n/a | YAML techniques | **CEL** |
| Continuous compliance with findings | yes | policy reports | per run | yes | yes | **Match** |
| Framework mappings (CIS, SOC 2, ISO, NIST, PCI…) | many | n/a | via profiles | some | some | **Match** CIS, SOC 2 and ISO 27001. **Defer** NIST 800-53, PCI DSS and HIPAA (custom frameworks can be imported meanwhile). |
| Configuration drift against desired state | partial | background scans | n/a | file integrity (some) | **core feature** | **Match** for stacks, GitOps, Kubernetes and host baselines |
| Enforced desired state (configuration management) | no | mutate | no | no | **core feature** (agents converge) | **Skip** continuous convergence on hosts. Fixes are reviewed, one-off Procedures. GitOps, Kubernetes `heal` and Fleets already converge their own resources. |
| Remediation | tickets, some automation | mutate | no | suggestions | automatic | **Match** reviewed one-click remediation with approval and verification |
| Exceptions with expiry and owner | yes | PolicyException | waivers file | partial | partial | **Match** (owners, expiry, approvals, renewals) |
| Auditor reports | yes | policy reports | JSON/HTML | yes | yes | **Match** PDF/CSV with hashes |
| File integrity monitoring | some | no | no | some | some | **Defer** (could be built on the `file.*` facts with hashes of an allowlist) |
| Windows benchmarks | yes | n/a | yes | no | yes | **Defer** |
| Runtime threat detection (Falco-like) | yes | no | no | no | no | **Skip** |
| Secrets scanning in images and repos | yes | no | no | no | no | **Defer.** It belongs with vulnerability scanning (Trivy can do it). |
| IaC scanning (Terraform, Helm charts before deploy) | yes | CLI | no | no | no | **Defer.** Compose and manifests are covered at admission, and `wmi compliance policy test` works in CI. |

## 17. Phases and merge requests

Each phase is its own branch from the latest `main` and its own MR, with tests in the existing style, docs (`docs/COMPLIANCE.md`), FEATURE-CHECKLIST, `openapi.json` and the generated clients. Each MR is reviewed as a stand-alone feature and is useful on its own.

| MR | Covers | Depends on |
|---|---|---|
| **A1. Module, catalog, engine** | `internal/modules/compliance` with migration 1; embedded frameworks, checks and benchmarks with the crosswalk loader; `cel-go` with typed inputs, cost limits and compile cache; scores and daily snapshots; findings with events; read API (overview, scores, assets, frameworks, checks, findings); `filterList` registration; retention | — |
| **A2. Compliance page (read)** | Overview, Findings, Frameworks and Benchmarks tabs; asset panels on server, stack and container pages | A1 |
| **B1. Agent facts** | `facts` task, fact vocabulary, allowlists, agent-side redaction; Core wrapper; `compliance.scan` job; schedules in the leader loop; *Scan now* | A1 |
| **B2. Linux and Docker benchmarks** | *Linux server hardening L1/L2* (Debian/Ubuntu, RHEL family, Alpine), *Docker host and daemon*, *Docker containers*, with mappings | B1 |
| **C1. Policies and continuous evaluation** | Migration 2 (policies, versions); policy CRUD, test, templates (the four examples, Fleets and Kubernetes equivalents); continuous evaluation and preview; Policies tab | A1 |
| **C2. Admission** | Hook chains in `server.go` (compose, image, manifest, build, promotion, item); `compliance_admissions`; approvals migration 4 (kind `compliance`, `Resolved` dispatcher); `approve` mode with digest-bound approvals; admission waivers; Admission tab | C1 |
| **C3. Waivers** | Waivers with owners, expiry, approvals per severity, reminders, renewals, *owner left*; vulnerability exceptions shown read-only; Waivers tab | C1 |
| **C4. Fleets and Kubernetes rules as sources, plus conversion** | Read-only sources in Policies and scores; `POST …/policies/convert` with side-by-side evaluation; *Also enforce in the cluster* (VAP from CEL) | C1, C2 |
| **D1. Stack and container drift** | Migration 3 (drift); `compose config --hash` action; config-hash and detail comparison; host Compose file hashes; single-container deployments | A1, B1 |
| **D2. GitOps and Kubernetes drift** | Scheduled read-only plans for Resource Syncs and repository stacks; Kubernetes sync and Helm dry-run comparisons; policy-object restores as drift; fleet drift read-through; Drift tab | D1 |
| **D3. Host baselines** | Baselines (users, ports, units, packages, sudoers, firewall, keys); approve and accept; auto-advance from reviewed update runs | B1, D1 |
| **E1. TLS posture** | Endpoint discovery; exported `probe.TLSDial` on the existing guard; posture checks and the Mozilla profiles; agent vantage points; Kubernetes TLS secret expiry | A1, C1 |
| **E2. Kubernetes benchmarks** | Cluster API checks; kube-bench Job with pinned digest; agent-side kube-bench | B1 |
| **E3. Tool adapters** | `compliance-tool` task and `-compliance-tools` flag; Lynis and OpenSCAP parsers; sealed raw reports | B1 |
| **F1. Remediation** | Migration 4 (plans); bindings; starter Procedure library; plans, dry run, approval, run in windows, step-up, verification; reconcile and adopt fixes for drift; Remediation tab | C2, D1 |
| **G1. Reports** | CSV (ZIP) and PDF for every kind; report records and hashes; schedule target `compliance-report`; Reports tab | A1, C3 |
| **G2. SOC 2 and ISO 27001 crosswalks, manual evidence** | Full mappings, manual controls with evidence per period, custom framework import | A1, G1 |
| **H1. Interlocks** | Inventory resolver, `Findings` adapter and project label; `compliance` alerts and change records for Incidents; Search `finding` type and fields; metrics; dashboard widget | the sibling designs' first phases |
| **I1. Automatic remediation (later, opt-in)** | Auto rules for low-risk bindings, off by default, with windows and rate limits | F1 |

Phases C and D can run in parallel after A1 and B1. E and G depend only on A, B and C.

## 18. Test plan

The development machine has no Docker. Tests use fakes locally, and anything that needs Linux, Docker or a real cluster runs in the GitLab pipeline, as other features do.

**Unit tests (`internal/modules/compliance`, `internal/agent`):**

- CEL: type-checking errors with positions; cost-limit and deadline enforcement (a policy that exceeds them is `error`; fail-closed for `enforce`, fail-open with a warning for others); every template against golden inputs; the four example policies with passing and failing inputs.
- Built-in checks: every check against recorded fact sets from Debian 12, Ubuntu 24.04, Rocky 9, Alpine 3.20 and a minimal container host (golden files under `testdata/facts/`); `na` when facts are absent; *agent too old*.
- Fact collectors with fake roots (`/proc`, `/etc`, `sshd -T` output): redaction of shadow hashes, sudoers values and daemon.json secrets **must never appear in the output** (a test greps the serialised facts for known secret fixtures); allowlist rejection of unknown facts and paths; size caps.
- Parsers: Lynis `lynis-report.dat`, OpenSCAP ARF (SSG Ubuntu and RHEL samples), kube-bench JSON (v0.8+), `nft -j` output, `/proc/net/tcp*`.
- Scores: weighted and raw, waivers, `error` excluded, visible-subset recomputation, control pass rules.
- Drift: Compose config-hash equality and detail diffs (image, env names, ports, mounts, restart, resources) with secret values hidden; baseline normalisation (ephemeral ports, package release suffixes); auto-advance only from recognised runs.
- TLS: posture grading against a local `httptest` TLS server with configurable versions, suites and certificates (expired, 9 days, wrong host, incomplete chain, RSA 1024); private-address refusal through the probe guard.
- CSV formula-injection escaping; PDF generation is deterministic for the same inputs (byte-identical apart from the timestamp field, which tests fix).

**Server tests (`internal/server`, with the fake engine, fake agent and fake cluster used today):**

- `TestComplianceScan`: assignment → job → facts through a **real enrolled agent** with a fake command runner → results → findings → resolution on rescan; servers awaiting approval are refused; task signatures are verified.
- `TestComplianceAdmission`: compose, image, manifest and promotion hooks chained after Fleets. Cases: `warn` continues with output; `enforce` blocks with 409 and the policy message; `approve` opens an approval, the same digest passes after approval, a changed definition does not, no self-approval, expiry; admission waivers; decisions recorded and audited.
- `TestComplianceWaivers`: required owner and expiry, maximums per severity, approvals for high and critical, expiry reopening findings, reminders, renewals, revocation, owner deactivation.
- `TestComplianceScoping`: viewers in resource mode see only their servers' findings, scores recomputed on the subset, reports scoped to the caller, workspace admins limited to workspace policies, step-up required on the listed operations.
- `TestComplianceDrift`: stack drift from a changed container (fake engine), GitOps `ahead` and `changed outside Git`, Kubernetes sync drift via the fake cluster's dry run, Helm drift, host baseline extra port and user, acceptance, and fleet drift read-through.
- `TestComplianceRemediation`: a plan with a Procedure step and a reconcile step; dry run; approval; run in a window with step-up; stale skip; verification by targeted rescan; *Still failing*.
- `TestComplianceReports`: every kind in CSV and PDF; hash recorded; period reproducibility.
- `TestComplianceKubeBench`: Job creation with the pinned digest, log parsing, clean-up after failure, refusal on agent-reached clusters without the binary.
- `TestComplianceTLSDiscovery`: endpoints from routes, uptime monitors and ingresses; vantage-point probing through an agent.
- Fleets conversion: converted CEL policies produce **identical findings** to the Fleets rules on a shared corpus of Compose files and manifests (`fleets/rules_test.go` cases reused).

**Browser tests (`web/tests/compliance.mjs`):** overview numbers link to filtered lists; the policy editor type-checks and previews; an approval flow from a blocked deploy; waiver request and renewal; drift diff and *Accept into baseline*; report download. Each runs at desktop width and at 390 px.

**Pipeline (Linux and Docker):**

- real agents on Debian and Rocky containers collecting facts;
- Lynis and OpenSCAP installed in a test image;
- kube-bench in kind;
- a real `docker compose config --hash`;
- real `nft`.

**Security review before C2 and F1 merge:** admission bypasses (hooks not covered), approval digest binding, step-up coverage, evidence redaction, and filterList coverage of every list route (the existing route-coverage test fails on any unregistered list route).

## 19. Decisions

The user answered the open questions on 2026-10-22. The design above already reflects these answers.

1. **Sibling designs.** Links and names follow the merged designs: [service-map-inventory.md](service-map-inventory.md), [incidents-oncall.md](incidents-oncall.md), [search.md](search.md) and [observability-workspace.md](observability-workspace.md). Asset keys are the inventory's keys (§2). Incidents receive compliance signals as alerts of type `compliance` (§13.2). Search gets a `finding` record type (§13.3).
2. **Ownership and scoping of infrastructure.** Scores and selectors use the inventory's new optional **project label** (§4.4, §13.1). Until the label exists, a `project` key in `resource_metadata` is used instead. Workspace scores cover only workspace-owned items (flows, actions and routes).
3. **`approve` mode.** An approved digest is valid for **24 hours** and on **one environment only**. A fleet deployment to several environments needs one approval per environment.
4. **Waivers.** As designed: at most 365 days, at most 90 for critical findings, and approvals required for high and critical waivers.
5. **Fleets rules.** Conversion is opt-in now. A later release converts the remaining rules and retires the Fleets rule editor.
6. **PDF.** Generated server-side with `github.com/go-pdf/fpdf`, and schedulable.
7. **Report integrity.** Hash record only. Core holds no report signing key.
8. **Lynis and OpenSCAP.** The per-server agent flag `-compliance-tools` is enough, with no step-up per run.
9. **kube-bench.** Runs as a privileged Job where the cluster allows it, and falls back to the agent on the node otherwise.
10. **Automatic remediation.** A later, opt-in phase (I1) for low-risk bindings, off by default. It is not part of the first build.
11. **Plugin fact collectors and check bundles.** Part of plugin API 6, with the interface agreed with that work.

## 20. As built

Built on branch `claude/compliance-drift-build`. User documentation: [COMPLIANCE.md](../COMPLIANCE.md). The build differs from this design as follows:

- **Asset keys** follow the service map's final scheme: `cluster:<env>` and `k8s-object:<env>/<ns>/<Kind>/<name>`, not `k8s:` and `k8s-wl:`.
- **One migration set.** The module applies versions 1–4 in one migration set.
- **Kept facts.** A `compliance_facts` table keeps each asset's latest redacted facts, for continuous policies, previews and baselines.
- **Approvals.** Version 4 drops the kind check, and `RegisterKind` validates kinds in Go (shared with Incidents).
- **CEL typing.** Policy inputs are dynamic in CEL. A policy is type-checked by compiling it and running it against a sample input of every subject when it is saved, so a misspelt field fails then, not at a deploy.
- **Stack drift** compares each saved service with its container's inspect output. Compose's config hash is not used, and single-container deployments are not compared yet.
- **Containers for drift** are listed through the server's agent, so stack drift needs an agent server.
- **Endpoint discovery** covers Core's own names, HTTPS uptime monitors and website domains. Ingress hosts and Pangolin resources come later, and agent vantage points are not wired yet.
- **kube-bench image.** The default is pinned by tag (`aquasec/kube-bench:v0.10.7`). Administrators should pin it by digest in the settings.
- **Starter Procedures.** The starter library is not shipped yet. Fix bindings resolve to Procedures named `Compliance: <name>` when they exist, and are otherwise steps fixed by hand. Action bindings and the vulnerability maintenance windows are not wired: windows read as open.
- **Report schedules** and the `compliance-report` schedule target are not built. Reports are downloaded on demand.
- **PDF fonts.** PDFs use the core Helvetica fonts, not the Graphite fonts.
- **Step-up defaults** apply to new security policies only, and every assignment save needs step-up, not only tool assignments. Policy saves with admission `enforce` or `approve` do not need step-up: the operation list cannot depend on the request body.
- **Not built yet:**
  - Search registration, metrics and the dashboard widget (§13.3–13.4): they wait for those modules to be merged.
  - The inventory adapter: `Findings(ctx, keys)` is exported, and server wiring waits for the inventory module.
  - Plugin API 6 fact collectors and check bundles: the interface has been sent to the plugin API 6 work.
