# Feature checklist reconciliation

Reviewed on 2026-10-08. This is a planning audit, not implementation or deployment acceptance. The actionable list is [FEATURE-CHECKLIST.md](FEATURE-CHECKLIST.md). Each capability has one canonical checkbox or a reference to documented existing functionality; old IDs below are aliases, not additional work.

## Source and scope

Arkeep was inspected at commit [`e00713feb7b636f2110282196937b8c835d09670`](https://github.com/arkeep-io/arkeep/tree/e00713feb7b636f2110282196937b8c835d09670). The inventory includes its README features, configuration/deployment/recovery sections, published roadmap, API routes, GUI models/forms and backup executor. Source was read as reference data; no upstream scripts or application code were executed. Its Apache-2.0 license does not change WeManageIt's license: this change contains planning requirements, not copied implementation.

Primary evidence:

- [README and roadmap](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/README.md).
- [API surface and authorization](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/server/internal/api/router.go).
- [GUI domain models](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/gui/src/types/index.ts).
- [Policy form: sources, hooks, scheduling and destination selection](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/gui/src/components/policies/PolicySheet.vue).
- [Destination management](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/server/internal/api/destinations.go).
- [Snapshot catalog, access and restore handling](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/server/internal/api/snapshots.go).
- [Agent execution and restore guards](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/agent/internal/executor/executor.go).
- [Core disaster-recovery guidance](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/docs/operations/backup-recovery.md).

**Current** below means Arkeep documents or implements the capability at this snapshot. **Roadmap** means upstream explicitly calls it planned. The CVE scanner adapters, SBOM pipeline, prioritization, exceptions, approvals and verified remediation are WeManageIt extensions; Arkeep's CVE/AI roadmap is not evidence of a working vulnerability-management system.

## Arkeep coverage without duplicated backlog entries

| Source capability | Source maturity / evidence | WeManageIt canonical scope |
|---|---|---|
| Central dashboard, responsive GUI, host/agent health, search, roles | Current; README/API | Reuse MS-005, WMI-0303, WMI-0307, AU-001; backup-specific views WMI-1073 and installable PWA WMI-1103 remain. |
| Outbound agent connection, enrollment, TLS identities, NAT traversal, heartbeat/reconnect | Current; README/API | Reuse MS-001–MS-006 and WMI-0320–0321. No second agent transport or shared enrollment-secret design required. |
| Local login, OIDC providers, user administration, profile/password changes, TOTP/recovery codes/admin reset | Current; README/API | Reuse AU-001–AU-009, [Authentication](AUTHENTICATION.md) and WMI-0277. Missing email reset, QR/admin-reset UI and editable display names are WMI-1100, WMI-1128 and WMI-1129. |
| Docker volume discovery, host/container inventory, CPU/RAM/disk readings | Current basic discovery/metrics; broader inventory roadmap | Reuse WMI-0393–0399, WMI-0400–0412 and WMI-0008–0014; add dynamic backup source binding WMI-1051 and uptime/reboot state WMI-1082. |
| Deduplicated, encrypted snapshots recoverable without the control plane | Current; README | WMI-1049. |
| Policy CRUD, agent selection, source selection, manual/cron runs, exclusions | Current; policy form/API | WMI-1050–1054 extend the existing scheduler and Jobs, rather than duplicating WMI-0170/0172/0174. |
| Command/stdout sources and database dumps | Current; policy form/executor | WMI-1052; gzip Core dumps remain WMI-0289. |
| Pre/post hooks, arguments, deadlines, administrator restrictions | Current; policy form/executor | WMI-1053; existing Actions are reused but do not yet implement backup-specific quiesce/cleanup. |
| Prioritized multi-destination copies / 3-2-1 | Current; models/policy form | WMI-1055. |
| Local, S3-compatible, SFTP, Restic REST and Rclone destinations | Current; README/destinations | WMI-0290, WMI-1056–1059. Rclone includes Drive, OneDrive and Azure Blob; workflow object storage WMI-0903–0911 is a distinct use case. |
| Repository detection/password tests, encrypted write-only credentials, enable/disable | Current; destinations/policy form | WMI-1060–1061 reuse the existing secret store. SFTP host-key verification is an explicit WMI improvement. |
| Import repositories/snapshots and repository size accounting | Current; destinations/models | WMI-1062–1063. |
| Destination retention buckets, maintenance schedules/agents, independent policy/source pools | Current; models/destinations | Expand canonical WMI-0292–0293; do not create an Arkeep-only retention feature. |
| Append-only repositories and disabled destructive maintenance | Current; models | WMI-1064; storage-provider immutability provisioning is not implied. |
| Docker host-path translation, Windows drive mappings, read-only-volume guards | Current; README/executor | WMI-1065 and WMI-1078. |
| Job history/live logs/cancel, per-destination/command/retention results, repository queue/deadline | Current; API/models | Reuse JE-001–JE-009; add backup-specific handlers and repository coordination WMI-1066–1067. |
| Interrupted backup recovery after reconnect | Current; models/executor | WMI-1068 is opt-in and backup-only; do not replay arbitrary existing deployment jobs. |
| Automatic/manual/periodic snapshot reconciliation and imported provenance | Current; README/API | WMI-1069. |
| Snapshot filtering/details, catalog deletion, recoverability after resource removal | Current; snapshots/models | WMI-1070–1072. Upstream DELETE removes a catalog record; it is not proof of repository data erasure. |
| Metadata/sample/full integrity checks with independent schedule and last outcome | Current; destinations/executor | WMI-1074. |
| Snapshot browsing, alternate agents, file/ZIP downloads and one-use tickets | Current; README/API | WMI-1075–1076. |
| Full/selected restore to original/custom path on original/replacement host | Current; snapshots/executor | WMI-1077–1078. Core latest/dated restore remains WMI-0295. |
| Restore testing | Advertised current in README; not an application-level recovery guarantee | WMI-1079; stronger database/application validation is WMI-extension WMI-1080. |
| Backup-aware host/volume coverage map | Roadmap; README | WMI-1081. |
| Proxmox VM/LXC inventory and update orchestration | Roadmap; README | WMI-1083 and WMI-1089. VM/LXC backups WMI-1093 and Kubernetes/database recovery WMI-1094 are explicit extensions. |
| Image digest changes, floating-tag warnings, OS updates and reboot flags | Roadmap; README | Reuse WMI-0050–0057 for existing image updates; add WMI-1084–1085 for missing scope. |
| Verified-backup update gate, health-based rollback, audited changes | Roadmap; README | WMI-1086–1089 extend existing updates/Jobs/auditing. Database rollback is not assumed safe from image rollback alone. |
| Bandwidth controls and BYOK | Roadmap; README | WMI-1090–1091. Repository data keys differ from workspace secret-encryption keys WMI-0921. |
| Core backup scripts, pre-upgrade backups and lost-Core recovery | Current documentation; recovery guide | WMI-0287–0289, WMI-0295 and WMI-1092. Keep PostgreSQL; SQLite and Arkeep-specific CA paths are implementation choices, not new database requirements. |
| In-app notification inbox/read state, email and signed webhooks | Current; API/README | Existing alert channels WMI-0213/WMI-0225 plus new WMI-1095–1096; the Graphite alert-count button is not a full inbox. |
| Event toggles, policy overrides, recipient configuration and retry queue | Current; models/README | WMI-0223, WMI-0225 and WMI-1097. |
| Healthchecks.io lifecycle/test pings, run IDs and summaries | Current; README | WMI-1098. |
| Slack/Discord/n8n/Zapier event recipes | Current; README | WMI-1099 uses the shared webhook channel, not four new transports. |
| Liveness/readiness, Prometheus jobs/agents/HTTP/runtime metrics | Current; README | WMI-1101 and existing WMI-1013. Existing /healthz alone does not prove scheduler readiness. |
| Severity-specific log retention and immediate prune | Current; API/models | WMI-1102. |
| Docker/Compose, binary/systemd, Helm; bundled backup tools and release versions | Current; README | Reuse existing Docker/agent packaging and MS-007; Helm/server portability WMI-0670–0672, backup-agent portability WMI-1104 and release UX WMI-1105. |
| Upgrade compatibility and recovery instructions; broader documentation/tests | Current upgrade guidance; full docs/test coverage roadmap | WMI-1105, WMI-1107–1108 and BK-LIVE; platform build support does not count as hardware testing. |
| Optional anonymous usage telemetry | Current; README | WMI-1106 with explicit bounded scope and user control. |
| CVE correlation | Roadmap; README | WMI-1109; implementation/evidence pipeline is detailed as WMI-extension WMI-1110–1123. |
| AI weekly reports, triage, update risk and runbook drafting | Roadmap; README | WMI-1124; reuse the separate AI provider/tooling backlog rather than implementing another provider framework. |

## Reconciliation rules

- Checked implementation records remain checked; moving a duplicate to an existing completed item never closes its live-acceptance gate.
- Partial overlaps are narrowed to the missing scope. For example, Deno Actions exist but Bun/Node runtimes do not; pod inventory exists but complete Kubernetes application management does not.
- General infrastructure, backup repositories, application data pipelines and vulnerability scanning can share a backend without being the same feature. Their distinct acceptance scopes remain.
- Upstream commercial edition names and database/framework choices are provenance, not requirements to add paywalls, replace PostgreSQL, copy Arkeep protocols or adopt its unsafe defaults.
- Existing IDs are never renumbered or reused. Removed checkbox IDs resolve directly to canonical items or implementation documentation below. Historical scope is also available in Git history.
- This review marked no item implemented. The backup items (WMI-1049–1108, WMI-1128 and WMI-1129) were implemented afterwards and are listed as complete in the checklist; CVE items remain open. BK-LIVE and CVE-LIVE remain separate from implementation completion.

## Retired duplicate IDs

The review retires 196 duplicate IDs and removes the repeated RS-LIVE checkbox while retaining its deployment gate. It adds 81 scoped requirements (WMI-1049–1129) and two new live-acceptance gates.

| Retired ID | Canonical item or evidence | Reason |
|---|---|---|
| GO-001 | GI-006 | Same capability; track it once at the canonical item. |
| GO-002 | GI-007, GI-008 | Same capability; track it once at the canonical item. |
| GO-003 | GI-009 | Same capability; track it once at the canonical item. |
| WMI-0023 | WMI-0187 | Container exec is implemented; retain TERM-LIVE acceptance. |
| WMI-0058 | WMI-0379, WMI-0381, WMI-0382, WMI-0383, WMI-0386 | Replace an aggregate image-management checkbox with its detailed completed operations. |
| WMI-0059 | WMI-0387, WMI-0388, WMI-0389, WMI-0390, WMI-0391, WMI-0392 | Replace aggregate network management with its detailed completed operations. |
| WMI-0060 | WMI-0393, WMI-0394, WMI-0395, WMI-0396, WMI-0397, WMI-0398, WMI-0399 | Replace aggregate volume management with its detailed completed operations. |
| WMI-0061 | WMI-0305 | Same capability; track it once at the canonical item. |
| WMI-0062 | WMI-0306 | Same capability; track it once at the canonical item. |
| WMI-0068 | WMI-0069 | Task counts and desired/running/completed state belong to one Swarm task view. |
| WMI-0070 | WMI-0067 | Service inspection belongs to the canonical Swarm service view. |
| WMI-0072 | WMI-0071 | Search/grep is already included in Swarm service log viewing. |
| WMI-0107 | WMI-0100 | Same capability; track it once at the canonical item. |
| WMI-0147 | RS-001 | Same capability; track it once at the canonical item. |
| WMI-0148 | RS-001 | Same capability; track it once at the canonical item. |
| WMI-0149 | RS-002 | Same capability; track it once at the canonical item. |
| WMI-0150 | RS-004 | Same capability; track it once at the canonical item. |
| WMI-0151 | RS-004 | Same capability; track it once at the canonical item. |
| WMI-0152 | RS-005 | Same capability; track it once at the canonical item. |
| WMI-0153 | RS-005 | Same capability; track it once at the canonical item. |
| WMI-0154 | RS-006 | Same capability; track it once at the canonical item. |
| WMI-0155 | RS-007 | Same capability; track it once at the canonical item. |
| WMI-0156 | RS-010 | Same capability; track it once at the canonical item. |
| WMI-0157 | RS-010 | Same capability; track it once at the canonical item. |
| WMI-0173 | WMI-0288 | Image-update scheduling is implemented at WMI-0056; only default database-backup automation remains. |
| WMI-0199 | CONTAINERS.md | Container log viewing is implemented; live streaming/search extensions remain separate. |
| WMI-0201 | WMI-0071 | Same capability; track it once at the canonical item. |
| WMI-0203 | CONTAINERS.md | Administrator-only Docker inspection is implemented. |
| WMI-0204 | WMI-0240, WMI-0241 | Same capability; track it once at the canonical item. |
| WMI-0205 | WMI-0240, WMI-0241 | Same capability; track it once at the canonical item. |
| WMI-0212 | WMI-0273 | Same capability; track it once at the canonical item. |
| WMI-0218 | WMI-0082 | Same capability; track it once at the canonical item. |
| WMI-0219 | WMI-0052 | Image-update notification delivery already exists. General channel expansion remains WMI-0225. |
| WMI-0274 | WMI-0287 | Same capability; track it once at the canonical item. |
| WMI-0275 | WMI-0295 | Same capability; track it once at the canonical item. |
| WMI-0276 | WMI-0296 | Same capability; track it once at the canonical item. |
| WMI-0279 | WMI-0196 | Same capability; track it once at the canonical item. |
| WMI-0280 | WMI-0197 | Same capability; track it once at the canonical item. |
| WMI-0291 | WMI-0287 | Same capability; track it once at the canonical item. |
| WMI-0294 | WMI-0295 | Same capability; track it once at the canonical item. |
| WMI-0312 | WMI-0063 | Same capability; track it once at the canonical item. |
| WMI-0313 | WMI-0464, WMI-0465, WMI-0479 | Replace the broad Kubernetes umbrella with specific outstanding management work; connections/overview already exist. |
| WMI-0314 | WMI-0007 | Same capability; track it once at the canonical item. |
| WMI-0326 | WMI-0321 | Same capability; track it once at the canonical item. |
| WMI-0338 | WMI-0187 | Container exec is implemented; retain TERM-LIVE acceptance. |
| WMI-0353 | WMI-0443 | Same capability; track it once at the canonical item. |
| WMI-0354 | WMI-0042 | Same capability; track it once at the canonical item. |
| WMI-0355 | WMI-0042 | Same capability; track it once at the canonical item. |
| WMI-0360 | WMI-0046 | Same capability; track it once at the canonical item. |
| WMI-0364 | WMI-0040 | Same capability; track it once at the canonical item. |
| WMI-0378 | WMI-0619 | Same capability; track it once at the canonical item. |
| WMI-0416 | WMI-0398 | Same capability; track it once at the canonical item. |
| WMI-0418 | WMI-0063 | Same capability; track it once at the canonical item. |
| WMI-0419 | WMI-0066 | Same capability; track it once at the canonical item. |
| WMI-0420 | WMI-0421 | Same capability; track it once at the canonical item. |
| WMI-0423 | WMI-0069 | Same capability; track it once at the canonical item. |
| WMI-0424 | WMI-0074 | Same capability; track it once at the canonical item. |
| WMI-0427 | WMI-0076 | Same capability; track it once at the canonical item. |
| WMI-0428 | WMI-0077 | Same capability; track it once at the canonical item. |
| WMI-0429 | WMI-0066 | Same capability; track it once at the canonical item. |
| WMI-0437 | WMI-0384 | Registry repository/tag browsing and pulls are the same implemented capability. |
| WMI-0438 | WMI-0440 | Registry governance tracked once; private registry connectivity is implemented. |
| WMI-0442 | WMI-0443, WMI-0444 | Same capability; track it once at the canonical item. |
| WMI-0449 | CONNECTIONS.md#kubernetes | Existing direct Kubernetes connections. |
| WMI-0450 | WMI-0325 | Kubeconfig import is implemented, with documented provider-plugin restrictions. |
| WMI-0453 | WMI-0316 | Multiple environments/clusters already share the UI. |
| WMI-0455 | CONNECTIONS.md#kubernetes | The read-only cluster overview already exists. |
| WMI-0456 | CONNECTIONS.md#kubernetes | Namespace inventory/counts are already in the cluster overview. |
| WMI-0463 | CONNECTIONS.md#kubernetes | Environment metadata already exists. |
| WMI-0467 | WMI-0372 | Same capability; track it once at the canonical item. |
| WMI-0468 | WMI-0373 | Same capability; track it once at the canonical item. |
| WMI-0485 | WMI-0373 | Same capability; track it once at the canonical item. |
| WMI-0486 | WMI-0471 | Same capability; track it once at the canonical item. |
| WMI-0493 | CONNECTIONS.md#kubernetes | Same capability; track it once at the canonical item. |
| WMI-0497 | WMI-0505 | Same capability; track it once at the canonical item. |
| WMI-0506 | WMI-0501 | Same capability; track it once at the canonical item. |
| WMI-0519 | WMI-0475 | Same capability; track it once at the canonical item. |
| WMI-0526 | WMI-0476 | Same capability; track it once at the canonical item. |
| WMI-0536 | WMI-0535 | One Kubernetes browser-shell/API-proxy work item retains both deliverables. |
| WMI-0539 | WMI-0235, WMI-0544 | Same capability; track it once at the canonical item. |
| WMI-0546 | WMI-0495 | Same capability; track it once at the canonical item. |
| WMI-0548 | AU-001 | Local user administration is implemented. |
| WMI-0549 | WMI-0232 | Same capability; track it once at the canonical item. |
| WMI-0550 | WMI-0232 | Same capability; track it once at the canonical item. |
| WMI-0551 | WMI-0545 | Same capability; track it once at the canonical item. |
| WMI-0552 | WMI-0495 | Same capability; track it once at the canonical item. |
| WMI-0553 | AU-001, AU-007 | Local and directory user administration is implemented; teams remain WMI-0232. |
| WMI-0554 | WMI-0235 | Same capability; track it once at the canonical item. |
| WMI-0562 | WMI-0235 | Same capability; track it once at the canonical item. |
| WMI-0563 | WMI-0545 | Same capability; track it once at the canonical item. |
| WMI-0564 | WMI-0232 | Same capability; track it once at the canonical item. |
| WMI-0565 | WMI-0540 | Same capability; track it once at the canonical item. |
| WMI-0566 | WMI-0541 | Same capability; track it once at the canonical item. |
| WMI-0567 | WMI-0543 | Same capability; track it once at the canonical item. |
| WMI-0568 | WMI-0542 | Same capability; track it once at the canonical item. |
| WMI-0569 | WMI-0545 | Same capability; track it once at the canonical item. |
| WMI-0570 | WMI-0235, WMI-0544 | Same capability; track it once at the canonical item. |
| WMI-0571 | WMI-0544 | Same capability; track it once at the canonical item. |
| WMI-0573 | WMI-0227 | Same capability; track it once at the canonical item. |
| WMI-0577 | WMI-0317, WMI-0584, WMI-0620 | Broad fleet umbrella is represented by grouping, governance and distributed deployments. |
| WMI-0578 | WMI-0317 | Same capability; track it once at the canonical item. |
| WMI-0579 | WMI-0621 | Same capability; track it once at the canonical item. |
| WMI-0580 | WMI-0300 | Resource tags are implemented. |
| WMI-0581 | WMI-0584 | Same capability; track it once at the canonical item. |
| WMI-0582 | WMI-0317, WMI-0584, WMI-0620 | Broad fleet umbrella is represented by grouping, governance and distributed deployments. |
| WMI-0583 | WMI-0584 | Same capability; track it once at the canonical item. |
| WMI-0585 | WMI-0584 | Same capability; track it once at the canonical item. |
| WMI-0586 | WMI-0584 | Fleet-policy drift correction is part of the canonical governance item; GitOps resource reconciliation already exists. |
| WMI-0589 | WMI-0440 | Same capability; track it once at the canonical item. |
| WMI-0590 | WMI-0235 | Same capability; track it once at the canonical item. |
| WMI-0591 | WMI-0584 | Same capability; track it once at the canonical item. |
| WMI-0596 | WMI-0496 | Same capability; track it once at the canonical item. |
| WMI-0597 | WMI-0496 | Same capability; track it once at the canonical item. |
| WMI-0598 | WMI-0496 | Same capability; track it once at the canonical item. |
| WMI-0605 | WMI-0600 | Same capability; track it once at the canonical item. |
| WMI-0609 | WMI-0320 | Same capability; track it once at the canonical item. |
| WMI-0610 | WMI-0321 | Same capability; track it once at the canonical item. |
| WMI-0611 | MS-001 | Same capability; track it once at the canonical item. |
| WMI-0612 | MS-006 | Same capability; track it once at the canonical item. |
| WMI-0613 | WMI-0321 | Same capability; track it once at the canonical item. |
| WMI-0614 | WMI-0621 | Same capability; track it once at the canonical item. |
| WMI-0615 | WMI-0620 | Same capability; track it once at the canonical item. |
| WMI-0616 | WMI-0626 | Same capability; track it once at the canonical item. |
| WMI-0617 | WMI-0619 | Same capability; track it once at the canonical item. |
| WMI-0618 | WMI-0623 | Same capability; track it once at the canonical item. |
| WMI-0622 | WMI-0623 | Same capability; track it once at the canonical item. |
| WMI-0624 | WMI-0619 | Same capability; track it once at the canonical item. |
| WMI-0625 | WMI-0620 | Same capability; track it once at the canonical item. |
| WMI-0627 | WMI-0626 | Same capability; track it once at the canonical item. |
| WMI-0629 | WMI-0447 | Same capability; track it once at the canonical item. |
| WMI-0630 | WMI-0445 | Same capability; track it once at the canonical item. |
| WMI-0631 | WMI-0446 | Same capability; track it once at the canonical item. |
| WMI-0632 | WMI-0479 | Same capability; track it once at the canonical item. |
| WMI-0633 | WMI-0599 | Same capability; track it once at the canonical item. |
| WMI-0635 | WMI-0317 | Same capability; track it once at the canonical item. |
| WMI-0636 | WMI-0300 | Resource tags are implemented. |
| WMI-0638 | WMI-0584 | Same capability; track it once at the canonical item. |
| WMI-0639 | WMI-0621 | Same capability; track it once at the canonical item. |
| WMI-0640 | WMI-0317 | Same capability; track it once at the canonical item. |
| WMI-0641 | WMI-0287 | Same capability; track it once at the canonical item. |
| WMI-0642 | WMI-0295 | Same capability; track it once at the canonical item. |
| WMI-0643 | WMI-0288 | Same capability; track it once at the canonical item. |
| WMI-0644 | WMI-1056, WMI-1059 | Same capability; track it once at the canonical item. |
| WMI-0645 | WMI-1092 | Same capability; track it once at the canonical item. |
| WMI-0649 | WMI-0339 | Same capability; track it once at the canonical item. |
| WMI-0650 | WMI-0530, WMI-0531, WMI-0533 | Same capability; track it once at the canonical item. |
| WMI-0652 | WMI-0457 | Same capability; track it once at the canonical item. |
| WMI-0653 | WMI-0051 | Same capability; track it once at the canonical item. |
| WMI-0655 | WMI-0261 | Same capability; track it once at the canonical item. |
| WMI-0657 | WMI-0182 | Same capability; track it once at the canonical item. |
| WMI-0658 | WMI-0535 | One Kubernetes browser-shell/API-proxy work item retains both deliverables. |
| WMI-0659 | WMI-0182 | Same capability; track it once at the canonical item. |
| WMI-0666 | WMI-0320, WMI-0321 | Outbound standard/async connections already exist. |
| WMI-0667 | README.md#start-with-docker | Server and agent container deployment already exists. |
| WMI-0669 | WMI-0670, WMI-0671 | Same capability; track it once at the canonical item. |
| WMI-0673 | README.md#start-with-docker | Server and agent container deployment already exists. |
| WMI-0674 | WMI-1046 | Consolidate proposed commercial onboarding/support in one source-context entry, without imposing feature paywalls. |
| WMI-0677 | README.md | Self-hosting under the project's license (now AGPL-3.0) already exists; upstream edition names are source context. |
| WMI-0683 | WMI-0303 | Global resource search already exists; content search remains WMI-0685. |
| WMI-0704 | ACTIONS.md | Deno fetch already supports HTTP/REST and GraphQL requests. |
| WMI-0706 | WMI-0179 | The browser script editor already exists; additional language runtimes are separate. |
| WMI-0718 | WMI-0717 | Lockfile requirements include dependency version pinning. |
| WMI-0763 | WMI-0170, WMI-0171 | Same capability; track it once at the canonical item. |
| WMI-0765 | WMI-0172 | Schedule preview and enable/disable already exist. |
| WMI-0768 | WMI-0172 | Schedule preview and enable/disable already exist. |
| WMI-0880 | WMI-0727 | Reuse mixed-language workflow steps for data pipelines. |
| WMI-0916 | WMI-0206 | Same capability; track it once at the canonical item. |
| WMI-0917 | WMI-0207 | Same capability; track it once at the canonical item. |
| WMI-0918 | WMI-0235 | Same capability; track it once at the canonical item. |
| WMI-0929 | WMI-0232, WMI-0235 | Reuse group membership and granular resource permissions. |
| WMI-0931 | WMI-0238 | Same capability; track it once at the canonical item. |
| WMI-0932 | AU-002 | OAuth and generic OIDC providers already exist. |
| WMI-0933 | AU-005 | Scoped/revocable API keys already exist. |
| WMI-0934 | AU-002 | OAuth and generic OIDC providers already exist. |
| WMI-0969 | WMI-0270, WMI-0271 | Same capability; track it once at the canonical item. |
| WMI-0970 | WMI-0271 | Same capability; track it once at the canonical item. |
| WMI-0975 | WMI-0261, WMI-0263 | Same capability; track it once at the canonical item. |
| WMI-0979 | JE-002 | Same capability; track it once at the canonical item. |
| WMI-0981 | JE-005 | Same capability; track it once at the canonical item. |
| WMI-0983 | JE-009 | Same capability; track it once at the canonical item. |
| WMI-0985 | JE-009 | Same capability; track it once at the canonical item. |
| WMI-1001 | WMI-0186 | Same capability; track it once at the canonical item. |
| WMI-1002 | WMI-0772 | One unified future-run/history timeline. |
| WMI-1005 | JE-004 | Same capability; track it once at the canonical item. |
| WMI-1006 | WMI-0160, WMI-0163 | Same capability; track it once at the canonical item. |
| WMI-1018 | WMI-0225 | Same capability; track it once at the canonical item. |
| WMI-1020 | WMI-0213 | Same capability; track it once at the canonical item. |
| WMI-1021 | WMI-0226, WMI-0227 | Same capability; track it once at the canonical item. |
| WMI-1023 | WMI-0575 | Same capability; track it once at the canonical item. |
| WMI-1027 | README.md | Self-hosted Core and agents already run within private infrastructure. |
| WMI-1029 | README.md#start-with-docker | Server and agent container deployment already exists. |
| WMI-1030 | WMI-0670 | Same capability; track it once at the canonical item. |
| WMI-1033 | JE-001 | PostgreSQL-backed platform/queue persistence is implemented. |
| WMI-1040 | WMI-0287 | Same capability; track it once at the canonical item. |
| WMI-1045 | README.md | Self-hosting under the project's license (now AGPL-3.0) already exists; upstream edition names are source context. |
| WMI-1047 | WMI-1046 | Consolidate proposed commercial onboarding/support in one source-context entry, without imposing feature paywalls. |

## Validation performed

- Confirmed 906 unique actionable checkbox IDs, with no duplicate IDs or missing mappings for previously tracked IDs.
- Confirmed all 196 retired-ID mappings resolve to current canonical entries or existing implementation documentation, without alias cycles.
- Checked 44 local Markdown links across the checklist and this record; all target files exist.
- Reviewed near-identical wording in context; distinct resource kinds (for example ConfigMaps versus Secrets, or React versus Svelte apps) retain separate requirements.
- Preserved live-acceptance gates and kept every newly proposed feature unchecked. No application code changed, so runtime tests were not rerun.
