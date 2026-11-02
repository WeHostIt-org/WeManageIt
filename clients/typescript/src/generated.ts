// Generated from the WeManageIt API catalog by `go run ./cmd/clients`. Do not edit.
/* eslint-disable */

export type AIDraft = { content: string; createdAt: string; createdBy: string; error: string; evidence: unknown; id: string; kind: string; model: string; note: string; reviewedAt: string | null; reviewedBy: string; status: string; subject: string; title: string; };
export type APIKey = { expiresAt: string; id: string; lastUsed: string; name: string; role: "viewer" | "operator" | "admin"; };
export type AccessCatalog = { kinds: ({ label: string; name: string; specific: string[] | null; })[] | null; levels: string[] | null; rights: ({ description: string; label: string; name: string; separated: boolean; })[] | null; specifics: Record<string, string> | null; };
export type AccessReview = { closedAt: string | null; closedBy: string; createdAt: string; createdBy: string; decided: number; dueAt: string; id: string; items: ({ appliedAt: string | null; decidedAt: string | null; decidedBy: string; decision: string; dueAt: string; note: string; review: string; reviewId: string; reviewer: string; snapshot: Record<string, unknown> | null; userId: string; username: string; })[] | null; name: string; repeatDays: number; revoked: number; scope: { dueDays: number; name: string; providerId: string; repeatDays: number; role: string; workspace: string; }; total: number; };
export type AccessSettings = { mode?: string; separateDuties?: boolean; transparent?: boolean; version?: number; };
export type Account = { displayName: string; email: string; local: boolean; nameManaged: boolean; role: string; username: string; };
export type AccountStatus = { reactivate?: boolean; reason?: string; status: "active" | "disabled"; };
export type Action = { arguments: Record<string, unknown> | null; codebase: string; description: string; draft: { arguments: Record<string, unknown> | null; baseVersion: number; codebase: string; description: string; name: string; runtime: string; schema: Record<string, unknown> | null; script: string; settings: { command: string; connection: string; debounceSeconds: number; dialect: string; env: Record<string, string> | null; environmentId: string; image: string; inventory: string; priority: number; sandbox: { cpus: number; hosts: string[] | null; memoryMb: number; mode: string; network: string; pids: number; readOnlyRoot: boolean; readPaths: string[] | null; runtime: string; user: string; writePaths: string[] | null; } | null; ssh: string; tag: string; volumes: ({ name: string; path: string; })[] | null; }; updatedAt: string; updatedBy: string; } | null; folderId: string | null; id: string; name: string; runtime: string; schema: Record<string, unknown> | null; script: string; settings: { command: string; connection: string; debounceSeconds: number; dialect: string; env: Record<string, string> | null; environmentId: string; image: string; inventory: string; priority: number; sandbox: { cpus: number; hosts: string[] | null; memoryMb: number; mode: string; network: string; pids: number; readOnlyRoot: boolean; readPaths: string[] | null; runtime: string; user: string; writePaths: string[] | null; } | null; ssh: string; tag: string; volumes: ({ name: string; path: string; })[] | null; }; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type ActionCall = { arguments?: Record<string, unknown> | null; timeoutSeconds?: number; version?: number; };
export type ActionCallResult = { jobId: string; output: string; result: unknown; state: string; workflowRunId: string; };
export type ActionCodebase = { files: number; hash: string; list: string[] | null; size: number; top: string[] | null; unpacked: number; uploadedAt: string; uploadedBy: string; };
export type ActionDependencies = { ecosystem: string; jobId: string; lock: { ecosystem: string; files: Record<string, string> | null; installer: string; key: string; packages: ({ from: string; name: string; version: string; })[] | null; resolvedAt: string; } | null; manifest: { deps: ({ from: string; name: string; version: string; })[] | null; ecosystem: string; image: string; installer: string; key: string; registry: string; } | null; registry: string; shared: string[] | null; };
export type ActionDependencyCache = { createdAt: string; environment: string; environmentId: string; fromS3: boolean; image: string; installer: string; key: string; packages: number; ready: boolean; usedAt: string; volume: string; };
export type ActionDependencyInput = { actionId?: string; codebase?: string; refresh?: boolean; resolve?: boolean; runtime: string; script: string; settings?: { command?: string; connection?: string; debounceSeconds?: number; dialect?: string; env?: Record<string, string> | null; environmentId?: string; image?: string; inventory?: string; priority?: number; sandbox?: { cpus?: number; hosts?: string[] | null; memoryMb?: number; mode?: string; network?: string; pids?: number; readOnlyRoot?: boolean; readPaths?: string[] | null; runtime?: string; user?: string; writePaths?: string[] | null; } | null; ssh?: string; tag?: string; volumes?: ({ name?: string; path?: string; })[] | null; }; workspaceId?: string; };
export type ActionDependencySet = { content: string; default: boolean; ecosystem: string; id: string; name: string; updatedAt: string; updatedBy: string; workspaceId: string; };
export type ActionDependencySetInput = { content: string; default?: boolean; ecosystem: string; name: string; workspaceId?: string; };
export type ActionDependencySettings = { cache: { retentionDays: number; s3: { accessKey: string; bucket: string; endpoint: string; pathStyle: boolean; prefix: string; region: string; secretKey: string; } | null; }; ecosystems: ({ id: string; infers: boolean; label: string; runtimes: string[] | null; syntax: string; })[] | null; registries: Record<string, { credential: string; exclusive: boolean; scope: string; url: string; }> | null; };
export type ActionDependencySettingsInput = { cache?: { retentionDays?: number; s3?: { accessKey?: string; bucket?: string; endpoint?: string; pathStyle?: boolean; prefix?: string; region?: string; secretKey?: string; } | null; }; registries?: Record<string, { credential?: string; exclusive?: boolean; scope?: string; url?: string; }> | null; };
export type ActionDeploy = { message?: string; version: number; };
export type ActionInfer = { runtime: string; schema?: Record<string, unknown> | null; script: string; };
export type ActionInferred = { main: boolean; schema: Record<string, unknown> | null; supported: boolean; };
export type ActionInput = { arguments?: Record<string, unknown> | null; codebase?: string; description?: string; lock?: { ecosystem?: string; files?: Record<string, string> | null; installer?: string; key?: string; packages?: ({ from?: string; name?: string; version?: string; })[] | null; resolvedAt?: string; } | null; message?: string; name: string; runtime?: string; schema?: Record<string, unknown> | null; script: string; settings?: { command?: string; connection?: string; debounceSeconds?: number; dialect?: string; env?: Record<string, string> | null; environmentId?: string; image?: string; inventory?: string; priority?: number; sandbox?: { cpus?: number; hosts?: string[] | null; memoryMb?: number; mode?: string; network?: string; pids?: number; readOnlyRoot?: boolean; readPaths?: string[] | null; runtime?: string; user?: string; writePaths?: string[] | null; } | null; ssh?: string; tag?: string; volumes?: ({ name?: string; path?: string; })[] | null; }; version?: number; workspaceId?: string; };
export type ActionItem = { createdAt: string; doneAt: string | null; dueOn: string; externalUrl: string; id: string; incidentId: string; number: number; owner: string; ownerId: string; priority: string; state: string; title: string; version: number; };
export type ActionItemInput = { dueOn?: string | null; externalUrl?: string | null; ownerId?: string | null; priority?: string | null; state?: string | null; title?: string | null; version?: number; };
export type ActionLanguage = { available: boolean; editor: string; evidence: ({ conditional: boolean; proves: string; test: string; })[] | null; id: string; inputs: boolean; kind: string; label: string; packages: string; reason: string; runs: string; sharedModules: boolean; typeChecks: boolean; version: string; workers: number; workflows: boolean; };
export type ActionLock = { ecosystem: string; files: Record<string, string> | null; installer: string; key: string; packages: ({ from: string; name: string; version: string; })[] | null; resolvedAt: string; };
export type ActionRun = { arguments?: Record<string, unknown> | null; version: number; };
export type ActionRunResult = { result: unknown; test: boolean; version: number; };
export type ActionRunSummary = { actor: string; cancelRequested: boolean; createdAt: string; finishedAt: string | null; hasResult: boolean; id: string; startedAt: string | null; state: "pending" | "running" | "succeeded" | "failed" | "cancelled"; test: boolean; version: number; };
export type ActionRuntime = { declarations: string; denoVersion: string; dialects: string[] | null; ecosystems: ({ id: string; infers: boolean; label: string; runtimes: string[] | null; syntax: string; })[] | null; runtimes: ({ command: string[] | null; file: string; id: string; image: string; kind: string; label: string; language: string; template: string; })[] | null; workflow: string; };
export type ActionSummary = { description: string; folderId: string | null; id: string; lastRun: { actor: string; cancelRequested: boolean; createdAt: string; finishedAt: string | null; hasResult: boolean; id: string; startedAt: string | null; state: string; test: boolean; version: number; } | null; name: string; runtime: string; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type ActionVersion = { arguments: Record<string, unknown> | null; codebase: string; deployedAt: string; deployedBy: string; description: string; message: string; name: string; runtime: string; schema: Record<string, unknown> | null; script: string; settings: { command: string; connection: string; debounceSeconds: number; dialect: string; env: Record<string, string> | null; environmentId: string; image: string; inventory: string; priority: number; sandbox: { cpus: number; hosts: string[] | null; memoryMb: number; mode: string; network: string; pids: number; readOnlyRoot: boolean; readPaths: string[] | null; runtime: string; user: string; writePaths: string[] | null; } | null; ssh: string; tag: string; volumes: ({ name: string; path: string; })[] | null; }; version: number; };
export type ActionWindmillImport = { scripts: ({ description: string; dialect: string; folder: string; language: string; name: string; path: string; runtime: string; schema: Record<string, unknown> | null; script: string; warnings: string[] | null; })[] | null; skipped: ({ path: string; reason: string; })[] | null; };
export type ActionWindmillImportInput = { files: ({ content?: string; path?: string; })[] | null; };
export type Addon = { category: string; connect: string[] | null; definition: string; footprint: { cpu: string; disk: string; memory: string; note: string; }; generated: string[] | null; heavy: boolean; id: string; images: string[] | null; improves: string; installations: ({ containers: number; createdAt: string; detail: string; environment: string; environmentId: string; execution: string; id: string; jobId: string; name: string; requestedBy: string; running: number; status: string; })[] | null; integration: { design: string; state: string; summary: string; usedBy: ({ feature: string; state: string; })[] | null; }; license: string; lifecycle: string; limits: { cpus: string; memory: string; pids: number; } | null; managed: string[] | null; name: string; note: string; optIn: boolean; parameters: ({ default: string; description: string; label: string; name: string; options: ({ label: string; value: string; })[] | null; preset: boolean; required: boolean; type: string; })[] | null; provided: string[] | null; source: string; status: string; summary: string; upstream: string; version: string; };
export type AddonInstallInput = { environmentId: string; name?: string; values?: Record<string, string> | null; };
export type AddonInstallation = { containers: number; createdAt: string; detail: string; environment: string; environmentId: string; execution: string; id: string; jobId: string; name: string; requestedBy: string; running: number; status: string; };
export type AddonList = { addons: ({ category: string; connect: string[] | null; definition: string; footprint: { cpu: string; disk: string; memory: string; note: string; }; generated: string[] | null; heavy: boolean; id: string; images: string[] | null; improves: string; installations: ({ containers: number; createdAt: string; detail: string; environment: string; environmentId: string; execution: string; id: string; jobId: string; name: string; requestedBy: string; running: number; status: string; })[] | null; integration: { design: string; state: string; summary: string; usedBy: ({ feature: string; state: string; })[] | null; }; license: string; lifecycle: string; limits: { cpus: string; memory: string; pids: number; } | null; managed: string[] | null; name: string; note: string; optIn: boolean; parameters: ({ default: string; description: string; label: string; name: string; options: ({ label: string; value: string; })[] | null; preset: boolean; required: boolean; type: string; })[] | null; provided: string[] | null; source: string; status: string; summary: string; upstream: string; version: string; })[] | null; version: number; };
export type AddonUninstall = { id: string; jobId: string; state: string; };
export type AdminMoveInput = { fromUserId: string; providerId: string; retire?: boolean; toUserId: string; };
export type AdminSession = { address: string; amr: string[]; assurance: string; createdAt: string; current: boolean; expiresAt: string; id: string; lastSeen: string; method: string; userAgent: string; userId: string; username: string; };
export type AdoptDirectoriesInput = { apply?: boolean; };
export type AdoptedDirectory = { id: string; message: string; name: string; outcome: string; workingDirectory: string; };
export type Agent = { asleep: boolean; certificateExpires: string; checkinSeconds: number; id: string; install: string; kind: string; lastSeen: string; mode: "standard" | "async"; name: string; online: boolean; revoked: boolean; snapshotAt: string; tags: string[]; transport: string; trustMode: string; trustProblem: AgentTrustProblem; };
export type AgentApprove = { fingerprint?: string; };
export type AgentInput = { name: string; tags?: string[]; };
export type AgentInstall = { command: string; core: string; expiresAt: string; ipxe: string; keyId: string; name: string; pinnedAuthority: boolean; };
export type AgentInstallInput = { backups?: boolean; builds?: boolean; core?: string; hostManagement?: boolean; hours?: number; initrd?: string; kernel?: string; machineBackups?: boolean; method: string; name?: string; osUpdates?: boolean; sshCertificates?: boolean; tags?: string[]; terminal?: boolean; uptime?: boolean; };
export type AgentKey = { expiresAt: string; id: string; maxUses: number; name: string; revoked: boolean; tags: string[]; uses: number; };
export type AgentKeyInput = { days: number; maxUses?: number; name: string; tags?: string[]; };
export type AgentMigration = { builtIn: number; requested: number; servers: number; stepCa: number; };
export type AgentRenewGrace = { days: number; };
export type AgentRenewal = { servers: number; };
export type AgentRenewalInput = { all?: boolean; ids?: string[]; tag?: string; };
export type AgentTrust = { mode: string; public: { checkedAt: string; error: string; issuer: string; trusted: boolean; url: string; } | null; servers: ({ id: string; lastSeen: string; name: string; online: boolean; problem: { at: string; issuer: string; } | null; trust: string; })[] | null; updatedAt: string | null; updatedBy: string; warning: string; };
export type AgentTrustAnchor = { addedAt: string; addedBy: string; fingerprint: string; id: string; notAfter: string; retiredAt: string | null; retiredBy: string; role: string; servers: number; source: string; state: string; subject: string; };
export type AgentTrustAnchors = { anchors: AgentTrustAnchor[]; issuer: string; migration: AgentMigration; renewGraceDays: number; };
export type AgentTrustInput = { mode: "" | "pinned" | "both" | "public"; };
export type AgentTrustProblem = { at: string; issuer: string; };
export type AgentWake = { next: string; ok: boolean; };
export type Alert = { deliveries: ({ alerter: string; attempts: number; error: string; event: string; sentAt: string | null; state: string; })[] | null; details: Record<string, string> | null; environment: string; environmentId: string; id: number; level: "info" | "warning" | "critical"; message: string; resolvedAt: string | null; resourceId: string; resourceKind: string; resourceName: string; startedAt: string; title: string; type: "server_usage" | "server_unreachable" | "container_state" | "stack_state" | "image_update" | "vulnerability_report" | "backup_run" | "backup_maintenance" | "identity" | "swarm_health" | "proxmox_health" | "uptime_monitor" | "uptime_certificate" | "uptime_path" | "uptime_core" | "instance_health" | "compliance" | "incident_unrouted" | "observability_rule" | "observability_datasource" | "observability_report" | "secret_backend" | "fail2ban" | "change_freeze"; };
export type AlertDeliveries = { deliveries: ({ alertId: number; alertTitle: string; alerter: string; alerterId: string; attempts: number; createdAt: string; event: string; id: number; lastError: string; level: string; maxAttempts: number; nextAttempt: string | null; sentAt: string | null; state: string; })[] | null; exhausted: number; failed: number; pending: number; };
export type Alerter = { allow: ({ id: string; kind: string; name: string; })[] | null; block: ({ id: string; kind: string; name: string; })[] | null; configured: string[] | null; destination: { chatId: string; fields: Record<string, string> | null; from: string; headers: Record<string, string> | null; host: string; password: string; port: number; secret: string; security: string; tag: string; targets: string; to: string[] | null; token: string; url: string; username: string; }; enabled: boolean; id: string; kind: "slack" | "discord" | "telegram" | "ntfy" | "gotify" | "apprise" | "email" | "webhook" | "360messenger" | "46elks" | "alerta" | "alertnow" | "aliyun-sms" | "amootsms" | "bale" | "bark" | "bearsms" | "bitrix24" | "brevo" | "callmebot" | "cellsynt" | "clicksendsms" | "clickup" | "dingtalk" | "egosms" | "evolution" | "feishu" | "flashduty" | "flowtriq" | "fluxer" | "freemobile" | "goalert" | "google-sheets" | "googlechat" | "gorush" | "grafanaoncall" | "gtx-messaging" | "halopsa" | "heii-oncall" | "homeassistant" | "indigo" | "jiraservicemanagement" | "keep" | "kook" | "line" | "lunasea" | "matrix" | "max" | "milky" | "nextcloudtalk" | "notifery" | "notifyapp" | "octopush" | "onebot" | "onechat" | "onesender" | "ooredoo" | "openwa" | "opsgenie" | "pagerduty" | "pagertree" | "pinglet" | "plivo" | "promosms" | "pumble" | "pushbullet" | "pushdeer" | "pushover" | "pushplus" | "pushy" | "resend" | "rocketchat" | "sendgrid" | "serverchan" | "serwersms" | "sevenio" | "signal" | "signalgrid" | "signl4" | "sms-gateway" | "sms-planet" | "smsc" | "smseagle" | "smsir" | "smsmanager" | "smspartner" | "splunkoncall" | "spugpush" | "squadcast" | "stackfield" | "teams" | "techulus-push" | "telnyx" | "teltonika" | "template" | "threema" | "turbosmtp" | "twilio" | "vk" | "vkteams" | "waha" | "wecom" | "whapi" | "wpush" | "wxpusher" | "yzj" | "zohocliq"; lastError: string; lastSent: string | null; minLevel: "info" | "warning" | "critical"; name: string; sendResolved: boolean; types: string[] | null; uptimeDefault: boolean; version: number; };
export type AlerterInput = { allow?: ({ id?: string; kind?: string; name?: string; })[] | null; block?: ({ id?: string; kind?: string; name?: string; })[] | null; configured?: string[] | null; destination: { chatId?: string; fields?: Record<string, string> | null; from?: string; headers?: Record<string, string> | null; host?: string; password?: string; port?: number; secret?: string; security?: string; tag?: string; targets?: string; to?: string[] | null; token?: string; url?: string; username?: string; }; enabled?: boolean; id?: string; kind: "slack" | "discord" | "telegram" | "ntfy" | "gotify" | "apprise" | "email" | "webhook" | "360messenger" | "46elks" | "alerta" | "alertnow" | "aliyun-sms" | "amootsms" | "bale" | "bark" | "bearsms" | "bitrix24" | "brevo" | "callmebot" | "cellsynt" | "clicksendsms" | "clickup" | "dingtalk" | "egosms" | "evolution" | "feishu" | "flashduty" | "flowtriq" | "fluxer" | "freemobile" | "goalert" | "google-sheets" | "googlechat" | "gorush" | "grafanaoncall" | "gtx-messaging" | "halopsa" | "heii-oncall" | "homeassistant" | "indigo" | "jiraservicemanagement" | "keep" | "kook" | "line" | "lunasea" | "matrix" | "max" | "milky" | "nextcloudtalk" | "notifery" | "notifyapp" | "octopush" | "onebot" | "onechat" | "onesender" | "ooredoo" | "openwa" | "opsgenie" | "pagerduty" | "pagertree" | "pinglet" | "plivo" | "promosms" | "pumble" | "pushbullet" | "pushdeer" | "pushover" | "pushplus" | "pushy" | "resend" | "rocketchat" | "sendgrid" | "serverchan" | "serwersms" | "sevenio" | "signal" | "signalgrid" | "signl4" | "sms-gateway" | "sms-planet" | "smsc" | "smseagle" | "smsir" | "smsmanager" | "smspartner" | "splunkoncall" | "spugpush" | "squadcast" | "stackfield" | "teams" | "techulus-push" | "telnyx" | "teltonika" | "template" | "threema" | "turbosmtp" | "twilio" | "vk" | "vkteams" | "waha" | "wecom" | "whapi" | "wpush" | "wxpusher" | "yzj" | "zohocliq"; lastError?: string; lastSent?: string | null; minLevel?: "info" | "warning" | "critical"; name: string; sendResolved?: boolean; types?: string[] | null; uptimeDefault?: boolean; version?: number; };
export type AlerterKind = { builtin: boolean; docs: string; fields: ({ default: string; hint: string; key: string; label: string; multiline: boolean; options: string[] | null; placeholder: string; required: boolean; type: string; })[] | null; group: string; label: string; name: string; preset: boolean; };
export type ApiScope = { explicit: boolean; routes: number; scope: string; };
export type App = { access: string; backends: ({ file: string; name: string; runtime: string; schema: Record<string, unknown> | null; })[] | null; builds: ({ backends: string[] | null; createdAt: string; createdBy: string; error: string; finishedAt: string | null; id: string; jobId: string | null; preview: boolean; state: string; version: number; })[] | null; deployed: { backends: string[] | null; createdAt: string; createdBy: string; error: string; finishedAt: string | null; id: string; jobId: string | null; preview: boolean; state: string; version: number; } | null; description: string; files: Record<string, string> | null; folderId: string | null; framework: string; id: string; name: string; path: string; publisher: string; runAs: string; settings: { environmentId: string; guestGroups: string[] | null; guestProviders: string[] | null; timeoutSeconds: number; }; tables: ({ columns: string[] | null; connection: string; dialect: string; name: string; operations: string[] | null; table: string; })[] | null; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type AppBackendTest = { args?: Record<string, unknown> | null; file?: string; script?: string; };
export type AppBuild = { backends: string[] | null; createdAt: string; createdBy: string; error: string; finishedAt: string | null; id: string; jobId: string | null; preview: boolean; state: string; version: number; };
export type AppCallResult = { error: string; jobId: string; result: unknown; };
export type AppCatalog = { description?: string; entries?: ({ presets?: Record<string, string> | null; templateId?: string; })[] | null; groupIds?: string[] | null; id?: string; name?: string; published?: boolean; templates?: ({ categories?: string[] | null; definition?: string; description?: string; id?: string; kind?: string; logo?: string; name?: string; note?: string; parameters?: ({ default?: string; description?: string; label?: string; name?: string; options?: ({ label?: string; value?: string; })[] | null; preset?: boolean; required?: boolean; type?: string; })[] | null; source?: string; sourceUrl?: string; title?: string; updatedAt?: string | null; updatedBy?: string; version?: number; })[] | null; updatedAt?: string; updatedBy?: string; version?: number; };
export type AppDeployInput = { catalogId?: string; environmentId: string; name: string; namespace?: string; templateId: string; values?: Record<string, string> | null; };
export type AppDeployment = { catalogId: string; createdAt: string; decidedBy: string; environment: string; environmentId: string; execution: string; id: string; jobId: string; kind: string; name: string; namespace: string; note: string; requestedBy: string; state: string; templateId: string; templateTitle: string; updatedAt: string; };
export type AppInput = { access?: string; description?: string; files?: Record<string, string> | null; framework?: string; name: string; path: string; runAs?: string; settings?: { environmentId?: string; guestGroups?: string[] | null; guestProviders?: string[] | null; timeoutSeconds?: number; }; tables?: ({ columns?: string[] | null; connection?: string; dialect?: string; name?: string; operations?: string[] | null; table?: string; })[] | null; version?: number; workspaceId?: string; };
export type AppPreview = { files?: Record<string, string>; };
export type AppReject = { note?: string; };
export type AppSettings = { anonymous?: boolean; };
export type AppTemplate = { categories?: string[] | null; definition?: string; description?: string; id?: string; kind?: string; logo?: string; name?: string; note?: string; parameters?: ({ default?: string; description?: string; label?: string; name?: string; options?: ({ label?: string; value?: string; })[] | null; preset?: boolean; required?: boolean; type?: string; })[] | null; source?: string; sourceUrl?: string; title?: string; updatedAt?: string | null; updatedBy?: string; version?: number; };
export type AppTemplateImport = { json?: string; url?: string; };
export type AppTemplateImported = { imported: number; skipped: ({ reason: string; title: string; })[]; };
export type AppTemplateRendered = { definition: string; };
export type AppTemplateValues = { values?: Record<string, string>; };
export type AppTemplates = Record<string, Record<string, string>>;
export type AppTypes = { types: string; };
export type AppTypesInput = { files?: Record<string, string> | null; tables?: string[] | null; };
export type Approval = { canRespond: boolean; createdAt: string; description: string; disallowSelf: boolean; expiresAt: string; form: unknown; groups: string[] | null; id: string; key: string; kind: string; message: string; requireAuth: boolean; resolvedAt: string | null; responder: string; response: Record<string, unknown> | null; roles: string[] | null; runId: string; sourceId: string; sourceName: string; startedBy: string; state: string; title: string; urls: { cancel: string; page: string; resume: string; } | null; why: string; workspaceId: string; };
export type ApproveInput = { payload?: Record<string, unknown> | null; };
export type ArtifactDetail = { components: number; coverage: string; createdAt: string; digests: string[] | null; ecosystems: string[] | null; format: string; generator: string; id: string; identity: string; kind: string; lastScan: { adapter: string; advisories: number; at: string; db: { downloadedAt: string | null; nextUpdate: string | null; source: string; updatedAt: string | null; version: string; } | null; error: string; findings: number; id: string; jobId: string; new: number; resolved: number; scanner: string; scannerVersion: string; status: string; } | null; name: string; notes: string[] | null; open: Record<string, number> | null; os: string; platform: string; resources: ({ environment: string; environmentId: string; kind: string; name: string; reference: string; seenAt: string; })[] | null; scans: ({ adapter: string; advisories: number; at: string; db: { downloadedAt: string | null; nextUpdate: string | null; source: string; updatedAt: string | null; version: string; } | null; error: string; findings: number; id: string; jobId: string; new: number; resolved: number; scanner: string; scannerVersion: string; status: string; })[] | null; };
export type AssetRunbook = { alertTypes: string[] | null; assetId: string; id: string; kind: string; position: number; refId: string; title: string; url: string; };
export type AssetRunbookList = { runbooks?: ({ alertTypes?: string[] | null; assetId?: string; id?: string; kind?: string; position?: number; refId?: string; title?: string; url?: string; })[] | null; };
export type AssignmentInput = { expiresAt?: string | null; principal?: string; };
export type Attention = { generatedAt: string; items: ({ at: string; detail: string; environmentId: string; id: string; level: string; page: string; reason: string; resourceId: string; resourceKind: string; resourceName: string; source: string; title: string; })[] | null; unavailable: string[] | null; };
export type AuditDestination = { address: string; auditCursor: number; ca: string; categories: string[] | null; createdBy: string; enabled: boolean; failures: number; format: string; hasHeader: boolean; headerName: string; id: string; kind: string; lag: number; lastError: string; lastSuccess: string | null; logCursor: number; name: string; sources: string[] | null; transport: string; version: number; };
export type AuditDestinationInput = { address?: string; backfill?: boolean; ca?: string; categories?: string[] | null; clearHeader?: boolean; enabled?: boolean; format?: string; headerName?: string; headerValue?: string; kind?: string; name?: string; sources?: string[] | null; transport?: string; version?: number; };
export type AuditEvent = { action: string; actor: string; actorId: string; address: string; at: string; category: string; details: unknown; digest: string; id: number; outcome: string; resource: string; seq: number | null; };
export type AuditExport = string;
export type AuditFacets = { actions: string[] | null; actors: string[] | null; categories: string[] | null; };
export type AuditSettings = { anchorSeq?: number; recordReads?: boolean; retentionDays?: number; version?: number; };
export type AuditVerification = { anchor: number; at: string; head: string; headSeq: number; ok: boolean; problems: ({ id: number; reason: string; seq: number; })[] | null; signingKey: string; unsealed: number; verified: number; };
export type AuthSettings = { approval?: boolean; environmentProxies?: string[] | null; proxyWarning?: string; publicURL?: string; registration?: boolean; signupMode?: string; trustedProxies?: string[] | null; };
export type AuthStatus = { approval: boolean; passwordless: boolean; providers: ({ default: boolean; icon: string; id: string; kind: string; name: string; })[]; registration: boolean; setupRequired: boolean; };
export type AuthUser = { email: string; emergency: boolean; expiresAt: string | null; id: string; kind: string; lastSeen: string | null; mfa: boolean; offboarded: string | null; owner: string; ownerId: string; role: "viewer" | "operator" | "admin"; roleSource: string; status: string; statusReason: string; username: string; };
export type AzureConnection = { clientId?: string; clientSecret?: string; hasSecret?: boolean; id?: string; location?: string; name?: string; resourceGroup?: string; subscriptionId?: string; tenantId?: string; updatedAt?: string; updatedBy?: string; version?: number; };
export type AzureGroup = { containers: ({ cpu: number; detail: string; exitCode: number | null; image: string; memoryGb: number; name: string; ports: ({ port: number; protocol: string; })[] | null; restartCount: number; startTime: string; state: string; })[] | null; events: ({ count: number; lastTimestamp: string; message: string; name: string; type: string; })[] | null; fqdn: string; id: string; ip: string; location: string; managed: boolean; name: string; osType: string; ports: ({ port: number; protocol: string; })[] | null; provisioningState: string; resourceGroup: string; restartPolicy: string; state: string; };
export type AzureGroupInput = { containers: ({ command?: string[] | null; cpu?: number; env?: Record<string, string> | null; image?: string; memoryGb?: number; name?: string; ports?: ({ port?: number; protocol?: string; })[] | null; secrets?: Record<string, string> | null; })[] | null; dnsLabel?: string; location?: string; name: string; public?: boolean; registry?: { password?: string; server?: string; username?: string; } | null; resourceGroup?: string; restartPolicy?: string; tags?: Record<string, string> | null; };
export type AzureLogs = { content: string; };
export type BackupCaptureManifest = { kind: string; manifest: Record<string, unknown>; server: string; };
export type BackupContainerPlanInput = { bindRoot?: string; dropPorts?: boolean; environmentId?: string; mode: string; name?: string; snapshotId: string; start?: boolean; };
export type BackupContainerTestInput = { environmentId?: string; window?: number; };
export type BackupCoverage = { servers: ({ error: string; id: string; name: string; resources: ({ detail: string; kind: string; lastCopy: string | null; lastVerified: string | null; name: string; policies: string[] | null; reason: string; status: string; })[] | null; })[] | null; staleHours: number; totals: Record<string, number> | null; verifyDays: number; };
export type BackupDashboard = { attention: ({ lastRun: string | null; policyId: string; policyName: string; reason: string; server: string; })[] | null; enabledPolicies: number; measured: number; policies: number; recent: ({ bytesAdded: number; error: string; finishedAt: string | null; id: string; jobId: string; policyId: string; policyName: string; server: string; startedAt: string; status: string; trigger: string; })[] | null; repositories: number; servers: number; snapshots: number; storedBytes: number; trend: ({ bytesAdded: number; day: string; failed: number; partial: number; succeeded: number; })[] | null; };
export type BackupDownloadInput = { archive?: boolean; confirmServer?: string; environmentId?: string; path: string; };
export type BackupDownloadTicket = { expiresAt: string; filename: string; server: string; url: string; };
export type BackupGate = { copies: number; maxAgeHours: number; mode: string; verifyDays: number; version: number; };
export type BackupGateInput = { environmentId: string; kind: string; target?: string; };
export type BackupGateResult = { blocked: boolean; message: string; mode: string; passed: boolean; resources: ({ copies: number; data: string; kind: string; lastCopy: string | null; lastVerified: string | null; name: string; passed: boolean; reason: string; })[] | null; };
export type BackupHealthcheck = { configured: boolean; host: string; lastError: string; lastEvent: string; lastPingAt: string | null; };
export type BackupHealthcheckInput = { url: string; };
export type BackupHoldInput = { expiresAt?: string; reason: string; };
export type BackupHolds = ({ createdAt: string; createdBy: string; expiresAt: string | null; policy: string; reason: string; repository: string; snapshot: string; snapshotId: string; time: string; })[];
export type BackupImportResult = { added: number; hosts: string[] | null; policies: string[] | null; snapshots: number; };
export type BackupItem = { kind: string; path: string; protected: boolean; reason: string; source: string; target: string; };
export type BackupKeyReveal = { reason: string; };
export type BackupKeyRevealed = { password: string; repository: string; version: number; };
export type BackupKeyRotated = { added: string; keys: ({ created: string; current: boolean; host: string; id: string; user: string; })[] | null; removed: string; version: number; };
export type BackupKeyRotation = { environmentId: string; newPassword?: string; };
export type BackupKeyServer = { environmentId: string; };
export type BackupKeysResult = { added: string; error: string; keys: ({ created: string; current: boolean; host: string; id: string; user: string; })[] | null; removed: string; };
export type BackupLimit = { downloadKiB?: number; name?: string; scope: string; target: string; uploadKiB?: number; };
export type BackupLimits = { effective: ({ downloadFrom: string; downloadKiB: number; repository: string; repositoryId: string; uploadFrom: string; uploadKiB: number; })[] | null; limits: ({ downloadKiB: number; name: string; scope: string; target: string; uploadKiB: number; })[] | null; };
export type BackupListing = { entries: ({ gid: number; group: string; link: string; modTime: string; mode: string; name: string; path: string; size: number; type: string; uid: number; user: string; })[] | null; environmentId: string; error: string; host: string; id: string; missing: boolean; origin: boolean; path: string; paths: string[] | null; server: string; time: string; truncated: boolean; };
export type BackupMachinePlanInput = { disks: Record<string, string> | null; environmentId: string; newIdentity?: boolean; snapshotId: string; };
export type BackupMachineTestInput = { environmentId?: string; };
export type BackupMaintenance = { environmentId: string; mode?: string; sample?: number; };
export type BackupOverview = { directory: string; schedules: ({ enabled: boolean; expression: string; id: string; name: string; nextRun: string; timezone: string; })[] | null; settings: { retention: number; version: number; }; snapshots: ({ actor: string; created: string; name: string; rows: number; size: number; tables: number; trigger: string; version: string; })[] | null; };
export type BackupPolicy = { destinations: ({ name: string; repositoryId: string; })[] | null; enabled: boolean; envKeys: string[] | null; environmentId: string; excludes: string[] | null; healthcheck: { configured: boolean; host: string; lastError: string; lastEvent: string; lastPingAt: string | null; } | null; hooks: ({ args: string[] | null; command: string; name: string; onFailure: string; phase: string; timeout: number; })[] | null; id: string; lastRun: { added: string[] | null; error: string; finishedAt: string | null; id: string; jobId: string; removed: string[] | null; result: { destinations: ({ error: string; id: string; initialized: boolean; name: string; retention: { error: string; forgotten: string[] | null; kept: number; pruned: boolean; reason: string; status: string; } | null; snapshots: ({ bytes: number; bytesAdded: number; error: string; files: number; filesChanged: number; filesNew: number; id: string; seconds: number; source: string; status: string; target: string; })[] | null; status: string; })[] | null; error: string; hooks: ({ error: string; exitCode: number; name: string; phase: string; seconds: number; status: string; })[] | null; items: ({ kind: string; path: string; protected: boolean; reason: string; source: string; target: string; })[] | null; status: string; } | null; startedAt: string; status: string; trigger: string; } | null; name: string; nextRun: string | null; procedureId: string; recovery: { attempts: number; waitMinutes: number; } | null; retention: { daily: number; hold: string[] | null; hourly: number; last: number; monthly: number; prune: boolean; weekly: number; yearly: number; } | null; schedule: string; scheduleId: string; server: string; sources: ({ args: string[] | null; command: string; consistency: string; container: string; devices: string[] | null; filename: string; includeImage: boolean; kind: string; mode: string; name: string; paths: string[] | null; postExec: string[] | null; preExec: string[] | null; skip: string[] | null; snapshot: string; timeout: number; volume: string; })[] | null; timezone: string; version: number; };
export type BackupPolicyDetail = { destinations: ({ name: string; repositoryId: string; })[] | null; enabled: boolean; envKeys: string[] | null; environmentId: string; excludes: string[] | null; healthcheck: { configured: boolean; host: string; lastError: string; lastEvent: string; lastPingAt: string | null; } | null; hooks: ({ args: string[] | null; command: string; name: string; onFailure: string; phase: string; timeout: number; })[] | null; id: string; lastRun: { added: string[] | null; error: string; finishedAt: string | null; id: string; jobId: string; removed: string[] | null; result: { destinations: ({ error: string; id: string; initialized: boolean; name: string; retention: { error: string; forgotten: string[] | null; kept: number; pruned: boolean; reason: string; status: string; } | null; snapshots: ({ bytes: number; bytesAdded: number; error: string; files: number; filesChanged: number; filesNew: number; id: string; seconds: number; source: string; status: string; target: string; })[] | null; status: string; })[] | null; error: string; hooks: ({ error: string; exitCode: number; name: string; phase: string; seconds: number; status: string; })[] | null; items: ({ kind: string; path: string; protected: boolean; reason: string; source: string; target: string; })[] | null; status: string; } | null; startedAt: string; status: string; trigger: string; } | null; name: string; nextRun: string | null; procedureId: string; recovery: { attempts: number; waitMinutes: number; } | null; retention: { daily: number; hold: string[] | null; hourly: number; last: number; monthly: number; prune: boolean; weekly: number; yearly: number; } | null; runs: ({ added: string[] | null; error: string; finishedAt: string | null; id: string; jobId: string; removed: string[] | null; result: { destinations: ({ error: string; id: string; initialized: boolean; name: string; retention: { error: string; forgotten: string[] | null; kept: number; pruned: boolean; reason: string; status: string; } | null; snapshots: ({ bytes: number; bytesAdded: number; error: string; files: number; filesChanged: number; filesNew: number; id: string; seconds: number; source: string; status: string; target: string; })[] | null; status: string; })[] | null; error: string; hooks: ({ error: string; exitCode: number; name: string; phase: string; seconds: number; status: string; })[] | null; items: ({ kind: string; path: string; protected: boolean; reason: string; source: string; target: string; })[] | null; status: string; } | null; startedAt: string; status: string; trigger: string; })[] | null; schedule: string; scheduleId: string; server: string; sources: ({ args: string[] | null; command: string; consistency: string; container: string; devices: string[] | null; filename: string; includeImage: boolean; kind: string; mode: string; name: string; paths: string[] | null; postExec: string[] | null; preExec: string[] | null; skip: string[] | null; snapshot: string; timeout: number; volume: string; })[] | null; timezone: string; version: number; };
export type BackupPolicyInput = { destinations: ({ name?: string; repositoryId?: string; })[] | null; enabled?: boolean; env?: Record<string, string> | null; environmentId: string; excludes?: string[] | null; hooks?: ({ args?: string[] | null; command?: string; name?: string; onFailure?: string; phase?: string; timeout?: number; })[] | null; name: string; recovery?: { attempts?: number; waitMinutes?: number; } | null; retention?: { daily?: number; hold?: string[] | null; hourly?: number; last?: number; monthly?: number; prune?: boolean; weekly?: number; yearly?: number; } | null; schedule?: string; sources: ({ args?: string[] | null; command?: string; consistency?: string; container?: string; devices?: string[] | null; filename?: string; includeImage?: boolean; kind?: string; mode?: string; name?: string; paths?: string[] | null; postExec?: string[] | null; preExec?: string[] | null; skip?: string[] | null; snapshot?: string; timeout?: number; volume?: string; })[] | null; timezone?: string; version?: number; };
export type BackupPreviewInput = { environmentId: string; excludes?: string[] | null; sources: ({ args?: string[] | null; command?: string; consistency?: string; container?: string; devices?: string[] | null; filename?: string; includeImage?: boolean; kind?: string; mode?: string; name?: string; paths?: string[] | null; postExec?: string[] | null; preExec?: string[] | null; skip?: string[] | null; snapshot?: string; timeout?: number; volume?: string; })[] | null; };
export type BackupQueueSettings = { deadlineSeconds: number; syncError?: string; syncHours?: number; version: number; };
export type BackupRecoveryItems = { items: ({ bytes: number; host: string; kind: string; latest: string; latestId: string; mode: string; name: string; points: number; policies: string[] | null; testStatus: string; testedAt: string | null; } | null)[] | null; };
export type BackupRecoveryPlan = { confirm: string; container: { binds: ({ action: string; bytes: number; destination: string; files: number; source: string; target: string; })[] | null; bytes: number; conflicts: string[] | null; digest: string; files: number; image: { action: string; pull: string; ref: string; }; mode: string; name: string; networks: ({ action: string; name: string; })[] | null; ports: string[] | null; replaces: string; volumes: ({ bytes: number; destination: string; files: number; name: string; original: string; })[] | null; warnings: string[] | null; } | null; createdBy: string; digest: string; environmentId: string; expiresAt: string; host: string; id: string; jobId: string; kind: string; machine: { boot: string; conflicts: string[] | null; digest: string; erase: ({ model: string; mounted: string[] | null; partitions: string[] | null; path: string; removable: boolean; serial: string; size: number; })[] | null; hostname: string; mapping: ({ original: string; size: number; target: string; })[] | null; mode: string; steps: string[] | null; warnings: string[] | null; } | null; repository: string; result: unknown; server: string; snapshot: string; snapshotId: string; status: string; time: string; };
export type BackupRecoveryPointList = { points: ({ bytes: number; capture: string; files: number; held: boolean; host: string; id: string; image: boolean; part: string; policy: string; repository: string; repositoryId: string; snapshot: string; testStatus: string; testedAt: string | null; time: string; })[] | null; selected: string | null; };
export type BackupRecoveryPoints = { generatedAt: string; policies: ({ copies: ({ immutability: string; kind: string; latest: string | null; repository: string; repositoryId: string; snapshots: number; verifiedAt: string | null; verifyStatus: string; })[] | null; enabled: boolean; id: string; lastError: string; lastRunAt: string | null; lastStatus: string; name: string; nextRun: string | null; runs: ({ bytesAdded: number; startedAt: string; status: string; })[] | null; schedule: string; server: string; testStatus: string; tested: string | null; })[] | null; };
export type BackupRemoveRecord = { confirm: string; };
export type BackupReplication = { copiedAt?: string | null; environmentId?: string; from?: string; fromName?: string; message?: string; status?: string; };
export type BackupRepository = { active: { id: string; label: string; reason: string; state: string; } | null; check: { at: string; message: string; server: string; state: string; } | null; config: Record<string, unknown> | null; createdAt: string; enabled: boolean; envKeys: string[] | null; hasPassword: boolean; id: string; immutability: string; importedAt: string | null; importedBy: string; kind: string; name: string; passwordSecret: string; policies: number; queue: ({ id: string; label: string; reason: string; state: string; })[] | null; sharedEnv: Record<string, string> | null; size: { at: string; bytes: number; server: string; snapshots: number; uncompressed: number; } | null; snapshots: number; syncError: string; syncedAt: string | null; url: string; verify: { at: string; guidance: string[] | null; message: string; mode: string; packs: string[] | null; server: string; status: string; } | null; verifySchedule: { environmentId: string; mode: string; nextRun: string | null; sample: number; schedule: string; timezone: string; } | null; version: number; };
export type BackupRepositoryCheck = { at: string; message: string; server: string; state: string; };
export type BackupRepositoryImport = { environmentId: string; };
export type BackupRepositoryInput = { config?: Record<string, unknown> | null; enabled?: boolean | null; env?: Record<string, string> | null; immutability?: string; kind?: string; name: string; password?: string; passwordSecret?: string; sharedEnv?: Record<string, string> | null; url?: string; version?: number; };
export type BackupRepositoryKeys = { error: string; keys: ({ created: string; current: boolean; host: string; id: string; user: string; })[] | null; reveals: ({ at: string; reason: string; revealedBy: string; version: number; })[] | null; shared: boolean; versions: ({ createdAt: string; createdBy: string; message: string; resticKey: string; retiredAt: string | null; state: string; version: number; })[] | null; };
export type BackupRepositorySaved = { id: string; reattached: number; version: number; };
export type BackupRepositoryTest = { environmentId: string; id?: string; repository?: { config?: Record<string, unknown> | null; enabled?: boolean | null; env?: Record<string, string> | null; immutability?: string; kind?: string; name?: string; password?: string; passwordSecret?: string; sharedEnv?: Record<string, string> | null; url?: string; version?: number; } | null; };
export type BackupRestore = { environmentId: string; include?: string[] | null; path?: string; snapshot?: string; target: string; };
export type BackupRestorePlan = { confirm: string; createdBy: string; destination: string; digest: string; environmentId: string; expiresAt: string; id: string; jobId: string; origin: boolean; overwrite: string; paths: string[] | null; plan: { bytes: number; digest: string; items: ({ action: string; path: string; size: number; })[] | null; restored: number; truncated: boolean; unchanged: number; updated: number; }; repository: string; server: string; snapshot: string; snapshotId: string; sources: ({ bytes: number; files: number; path: string; reason: string; status: string; })[] | null; status: string; target: string; };
export type BackupRestorePlanInput = { confirmServer?: string; destination: string; environmentId?: string; overwrite?: string; paths?: string[] | null; snapshotId: string; target?: string; };
export type BackupRestoreTest = { checks: ({ error: string; exitCode: number; name: string; output: string; seconds: number; status: string; })[] | null; cleanedUp: boolean; error: string; evidence: { bytes: number; checkSeconds: number; files: number; manifestDigest: string; readSeconds: number; restoreSeconds: number; totalSeconds: number; } | null; files: number; finishedAt: string | null; id: string; jobId: string; policy: string; policyId: string; problemCount: number; problems: string[] | null; repository: string; seconds: number; server: string; snapshot: string; snapshotId: string; startedAt: string; status: string; trigger: string; verified: number; verifiedBytes: number; };
export type BackupRestoreTestInput = { environmentId?: string; paths?: string[] | null; };
export type BackupRetentionPreview = { destinations: ({ error: string; id: string; keep: ({ held: boolean; id: string; paths: string[] | null; time: string; })[] | null; name: string; reason: string; remove: ({ held: boolean; id: string; paths: string[] | null; time: string; })[] | null; })[] | null; held: number; prune: boolean; retention: { daily: number; hold: string[] | null; hourly: number; last: number; monthly: number; prune: boolean; weekly: number; yearly: number; } | null; };
export type BackupRetentionPreviewInput = { retention?: Record<string, unknown>; };
export type BackupRunPlan = { confirm?: string; digest: string; };
export type BackupSettings = { retention: number; version: number; };
export type BackupSnapshotPage = { detached: ({ key: string; name: string; snapshots: number; url: string; })[] | null; hosts: string[] | null; items: ({ added: number; bytes: number; files: number; hold: { by: string; expiresAt: string | null; reason: string; } | null; host: string; id: string; jobId: string; lastTest: { at: string; status: string; } | null; paths: string[] | null; policyId: string; policyName: string; provenance: string; recordedAt: string; recordedBy: string; repositoryId: string; repositoryName: string; repositoryUrl: string; runId: string; snapshot: string; source: string; tags: string[] | null; time: string; volume: string; })[] | null; nextCursor: string; };
export type BackupSyncResult = { queued: string[] | null; skipped: ({ name: string; reason: string; })[] | null; };
export type BackupVerifySchedule = { environmentId?: string; mode?: string; nextRun?: string | null; sample?: number; schedule: string; timezone?: string; };
export type Builder = { aws: { accessKeyId: string; agentImage: string; bootMinutes: number; coreCa: string; coreUrl: string; hasSecret: boolean; imageId: string; instanceProfile: string; instanceType: string; keyName: string; maxInstances: number; maxMinutes: number; onDemandFallback: boolean; region: string; secretAccessKey: string; securityGroupIds: string[] | null; setup: string; spot: boolean; spotMaxPrice: string; subnetId: string; } | null; environmentIds: string[] | null; id: string; instances: ({ detail: string; endedAt: string | null; id: string; instanceId: string; jobId: string; launchedAt: string; spot: boolean; state: string; })[] | null; kind: string; name: string; servers: ({ agent: boolean; busy: number; environmentId: string; name: string; online: boolean | null; })[] | null; slots: number; updatedAt: string; updatedBy: string; version: number; };
export type BuilderCheck = { message: string; ok: boolean; };
export type BuilderInput = { aws?: { accessKeyId?: string; agentImage?: string; bootMinutes?: number; coreCa?: string; coreUrl?: string; hasSecret?: boolean; imageId?: string; instanceProfile?: string; instanceType?: string; keyName?: string; maxInstances?: number; maxMinutes?: number; onDemandFallback?: boolean; region?: string; secretAccessKey?: string; securityGroupIds?: string[] | null; setup?: string; spot?: boolean; spotMaxPrice?: string; subnetId?: string; } | null; environmentIds?: string[] | null; id?: string; instances?: ({ detail?: string; endedAt?: string | null; id?: string; instanceId?: string; jobId?: string; launchedAt?: string; spot?: boolean; state?: string; })[] | null; kind: string; name: string; servers?: ({ agent?: boolean; busy?: number; environmentId?: string; name?: string; online?: boolean | null; })[] | null; slots?: number; updatedAt?: string; updatedBy?: string; version?: number; };
export type CIRun = { action: string; actionId: string; createdAt: string; finishedAt: string | null; hash: string; jobId: string; kind: string; name: string; number: number; state: string; };
export type CITest = { action?: string; actionId: string; kind: string; name: string; workspaceId: string; };
export type CandidateCheck = { artifactId?: string; environmentId?: string; findingId?: string; };
export type Challenge = { mfaRequired: boolean; passkey: boolean; totp: boolean; };
export type ChangeAction = { makesChanges: boolean; };
export type ChangeCalendar = { bands: ({ from: string; id: string; link: string; source: string; title: string; to: string; })[] | null; events: ({ actor: string; at: string; class: string; decision: string; finishedAt: string | null; freezeIds: string[] | null; id: string; jobId: string; kind: string; label: string; origin: string; overrideId: string; requestId: string; runbookRunId: string; servers: string[] | null; stacks: string[] | null; state: string; })[] | null; freezes: ({ freezeId: string; from: string; mode: string; title: string; to: string; })[] | null; from: string; overrides: ({ active: boolean; actor: string; changes: number; classes: string[] | null; endsAt: string; freezeIds: string[] | null; freezes: string[] | null; id: string; incidentId: string; number: number; reason: string; revokedAt: string | null; revokedBy: string; scope: { environments: string[] | null; everything: boolean; servers: string[] | null; stacks: string[] | null; tags: string[] | null; }; startsAt: string; })[] | null; planned: ({ at: string; automatic: boolean; class: string; conflict: string; freezes: ({ id: string; mode: string; title: string; until: string | null; })[] | null; id: string; kind: string; label: string; link: string; servers: string[] | null; source: string; stacks: string[] | null; until: string | null; })[] | null; requests: ({ approvalId: string; class: string; createdAt: string; freezeIds: string[] | null; freezes: string[] | null; id: string; jobId: string; kind: string; label: string; number: number; origin: string; passUntil: string | null; reason: string; requestedBy: string; resolvedAt: string | null; resource: string; responder: string; servers: string[] | null; stacks: string[] | null; state: string; })[] | null; to: string; truncated: boolean; };
export type ChangeCheck = { class?: string; kind?: string; label?: string; resource?: string; servers?: string[] | null; stacks?: string[] | null; };
export type ChangeDecision = { canOverride: boolean; change: { class: string; kind: string; label: string; origin: string; reason: string; resource: string; servers: string[] | null; stacks: string[] | null; } | null; class: string; deferred: string; freezes: ({ id: string; mode: string; title: string; until: string | null; })[] | null; outcome: string; override: string; reason: string; request: string; requireIncident: boolean; until: string | null; };
export type ChangeEvent = { actor: string; at: string; class: string; decision: string; finishedAt: string | null; freezeIds: string[] | null; id: string; jobId: string; kind: string; label: string; origin: string; overrideId: string; requestId: string; runbookRunId: string; servers: string[] | null; stacks: string[] | null; state: string; };
export type ChangeOverride = { active: boolean; actor: string; changes: number; classes: string[] | null; endsAt: string; freezeIds: string[] | null; freezes: string[] | null; id: string; incidentId: string; number: number; reason: string; revokedAt: string | null; revokedBy: string; scope: { environments: string[] | null; everything: boolean; servers: string[] | null; stacks: string[] | null; tags: string[] | null; }; startsAt: string; };
export type ChangeOverrideInput = { classes?: string[] | null; freezeIds?: string[] | null; incident?: string; minutes?: number; reason: string; scope?: { environments?: string[] | null; everything?: boolean; servers?: string[] | null; stacks?: string[] | null; tags?: string[] | null; }; };
export type ChangeRequest = { approvalId: string; class: string; createdAt: string; freezeIds: string[] | null; freezes: string[] | null; id: string; jobId: string; kind: string; label: string; number: number; origin: string; passUntil: string | null; reason: string; requestedBy: string; resolvedAt: string | null; resource: string; responder: string; servers: string[] | null; stacks: string[] | null; state: string; };
export type ChangeRequestInput = { class?: string; kind: string; label?: string; origin?: string; reason: string; resource?: string; servers?: string[] | null; stacks?: string[] | null; };
export type Checkout = { builderId: string; builderName: string; command: string; env: Record<string, string> | null; environmentId: string; id: string; lastCommit: string; name: string; onClone: string; onPull: string; repository: string; repositoryId: string; server: string; syncedAt: string | null; version: number; };
export type CheckoutInput = { builderId?: string; command?: string; env?: Record<string, unknown>; environmentId?: string; name: string; onClone?: string; onPull?: string; repositoryId: string; version?: number; };
export type CheckoutRun = { command?: string; };
export type Code = { code: string; };
export type CodebaseArchive = string;
export type ComplianceAdmission = { actor: string; approvalId: string; approvedUntil: string | null; at: string; breaches: ({ error: string; message: string; mode: string; name: string; policyId: string; severity: string; version: number; })[] | null; environmentId: string; hook: string; id: string; jobId: string; outcome: string; subject: string; subjectDigest: string; waivers: string[] | null; };
export type ComplianceAsset = { asset: { criticality: number; environmentId: string; groups: string[] | null; key: string; kind: string; name: string; owner: string; project: string; relations: string[] | null; stage: string; tags: string[] | null; }; benchmarks: ({ asset: string; assignmentId: string; benchmarkId: string; environmentId: string; error: string; factsDigest: string; failed: number; finishedAt: string | null; hasRaw: boolean; id: string; jobId: string; other: number; passed: number; results: ({ checkId: string; evidence: unknown; key: string; severity: string; status: string; title: string; })[] | null; source: string; startedAt: string; status: string; tool: string; toolVersion: string; })[] | null; drift: ({ actual: string; asset: string; assetName: string; desired: string; detector: string; diff: string; environmentId: string; firstSeen: string; fixes: string[] | null; id: string; key: string; kind: string; lastSeen: string; resolvedAt: string | null; })[] | null; findings: ({ alertKey: string; asset: string; assetName: string; checkId: string; environmentId: string; evidence: unknown; firstSeen: string; id: string; key: string; lastSeen: string; resolvedAt: string | null; severity: string; source: string; state: string; title: string; waiverId: string; workspaceId: string; })[] | null; score: { assets: number; effective: number | null; errors: number; failed: number; na: number; passed: number; raw: number | null; waived: number; }; waivers: ({ admissionId: string; approvalId: string; covered: number; createdAt: string; createdBy: string; decidedAt: string | null; decidedBy: string; expiresAt: string; id: string; kind: string; ownerActive: boolean; ownerId: string; ownerName: string; reason: string; renews: string; scope: { admission: { digest: string; environments: string[] | null; policies: string[] | null; subjects: string[] | null; } | null; checks: string[] | null; items: ({ asset: string; checkId: string; key: string; })[] | null; keys: string[] | null; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; }; severity: string; source: string; status: string; workspaceId: string; })[] | null; };
export type ComplianceAssignment = { benchmarkId: string; enabled: boolean; id: string; lastRun: string | null; params: Record<string, unknown> | null; schedule: string; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type ComplianceAssignmentInput = { benchmarkId: string; enabled?: boolean | null; params?: Record<string, unknown> | null; schedule?: string; selector?: { assets?: string[] | null; environments?: string[] | null; groups?: string[] | null; kinds?: string[] | null; namespaces?: string[] | null; projects?: string[] | null; tags?: string[] | null; }; version?: number; };
export type ComplianceBaseline = { allow: Record<string, string[] | null> | null; approvedAt: string | null; approvedBy: string; createdBy: string; differences: number; id: string; name: string; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; snapshot: Record<string, string[] | null> | null; sourceEnvironmentId: string; status: string; version: number; };
export type ComplianceBaselineAccept = { drift: string[] | null; };
export type ComplianceBaselineInput = { allow?: Record<string, string[] | null> | null; environmentId: string; name: string; selector?: { assets?: string[] | null; environments?: string[] | null; groups?: string[] | null; kinds?: string[] | null; namespaces?: string[] | null; projects?: string[] | null; tags?: string[] | null; }; };
export type ComplianceBenchmark = { assetKind: string; checks: string[] | null; extends: string; id: string; name: string; origin: string; params: Record<string, unknown> | null; source: string; };
export type ComplianceCheck = { applies: string; assetKind: string; controls: ({ control: string; framework: string; strength: string; })[] | null; evidence: string; expr: string; facts: string[] | null; fix: { action: string; procedure: string; reconcile: string; text: string; }; id: string; level: string; rationale: string; severity: string; source: string; title: string; version: number; };
export type ComplianceDrift = { actual: string; asset: string; assetName: string; desired: string; detector: string; diff: string; environmentId: string; firstSeen: string; fixes: string[] | null; id: string; key: string; kind: string; lastSeen: string; resolvedAt: string | null; };
export type ComplianceDriftCheck = { asset?: string; detector?: string; };
export type ComplianceEndpoint = { createdBy: string; daysLeft: number | null; environmentId: string; excluded: boolean; host: string; id: string; internal: boolean; port: number; posture: { asset: string; assignmentId: string; benchmarkId: string; environmentId: string; error: string; factsDigest: string; failed: number; finishedAt: string | null; hasRaw: boolean; id: string; jobId: string; other: number; passed: number; results: ({ checkId: string; evidence: unknown; key: string; severity: string; status: string; title: string; })[] | null; source: string; startedAt: string; status: string; tool: string; toolVersion: string; } | null; source: string; vantage: string; };
export type ComplianceEndpointInput = { host: string; internal?: boolean; port?: number; vantage?: string; };
export type ComplianceEvidence = { evidence: string; link?: string; period: string; };
export type ComplianceFinding = { alertKey: string; asset: string; assetName: string; checkId: string; controls: ({ control: string; framework: string; strength: string; })[] | null; environmentId: string; events: ({ actor: string; at: string; detail: unknown; kind: string; })[] | null; evidence: unknown; firstSeen: string; fix: { action: string; procedure: string; reconcile: string; text: string; }; id: string; key: string; lastSeen: string; rationale: string; resolvedAt: string | null; severity: string; source: string; state: string; title: string; waiverId: string; workspaceId: string; };
export type ComplianceFindingPage = { items: ({ alertKey: string; asset: string; assetName: string; checkId: string; environmentId: string; evidence: unknown; firstSeen: string; id: string; key: string; lastSeen: string; resolvedAt: string | null; severity: string; source: string; state: string; title: string; waiverId: string; workspaceId: string; })[] | null; total: number; };
export type ComplianceFramework = { controls: ({ checks: string[] | null; control: string; evidence: ({ actor: string; at: string; evidence: string; link: string; period: string; })[] | null; failed: number; manual: boolean; parent: string; passed: number; state: string; title: string; waived: number; })[] | null; description: string; id: string; name: string; origin: string; version: string; };
export type ComplianceFrameworkImport = { controls: ({ checks?: string[] | null; control?: string; evidence?: ({ actor?: string; at?: string; evidence?: string; link?: string; period?: string; })[] | null; failed?: number; manual?: boolean; parent?: string; passed?: number; state?: string; title?: string; waived?: number; })[] | null; description?: string; mappings?: ({ check?: string; control?: string; strength?: string; })[] | null; name: string; version?: string; };
export type ComplianceOverview = { blockedLast7Days: number; drift: Record<string, number> | null; environments: ({ key: string; name: string; score: { assets: number; effective: number | null; errors: number; failed: number; na: number; passed: number; raw: number | null; waived: number; }; })[] | null; frameworks: ({ controls: number; failing: number; id: string; manual: number; name: string; passing: number; score: { assets: number; effective: number | null; errors: number; failed: number; na: number; passed: number; raw: number | null; waived: number; }; })[] | null; lastScans: ({ asset: string; assignmentId: string; benchmarkId: string; environmentId: string; error: string; factsDigest: string; failed: number; finishedAt: string | null; hasRaw: boolean; id: string; jobId: string; other: number; passed: number; results: ({ checkId: string; evidence: unknown; key: string; severity: string; status: string; title: string; })[] | null; source: string; startedAt: string; status: string; tool: string; toolVersion: string; })[] | null; lowestAssets: ({ key: string; name: string; score: { assets: number; effective: number | null; errors: number; failed: number; na: number; passed: number; raw: number | null; waived: number; }; })[] | null; newThisWeek: number; open: Record<string, number> | null; pendingApprovals: number; projects: ({ key: string; name: string; score: { assets: number; effective: number | null; errors: number; failed: number; na: number; passed: number; raw: number | null; waived: number; }; })[] | null; score: { assets: number; effective: number | null; errors: number; failed: number; na: number; passed: number; raw: number | null; waived: number; }; waiversExpiring: ({ admissionId: string; approvalId: string; covered: number; createdAt: string; createdBy: string; decidedAt: string | null; decidedBy: string; expiresAt: string; id: string; kind: string; ownerActive: boolean; ownerId: string; ownerName: string; reason: string; renews: string; scope: { admission: { digest: string; environments: string[] | null; policies: string[] | null; subjects: string[] | null; } | null; checks: string[] | null; items: ({ asset: string; checkId: string; key: string; })[] | null; keys: string[] | null; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; }; severity: string; source: string; status: string; workspaceId: string; })[] | null; };
export type CompliancePlan = { approvalId: string; createdAt: string; createdBy: string; dryRun: unknown; dryRunAt: string | null; findings: string[] | null; id: string; inputs: string; jobId: string; name: string; result: unknown; stale: boolean; status: string; steps: ({ asset: string; checks: string[] | null; findings: string[] | null; inputs: string; kind: string; label: string; name: string; output: string; params: Record<string, unknown> | null; status: string; target: string; verified: boolean; })[] | null; };
export type CompliancePlanInput = { asset?: string; check?: string; findings?: string[] | null; name?: string; severity?: string; };
export type CompliancePlanRun = { when?: string; };
export type CompliancePolicy = { admission: string; approval: { disallowSelf: boolean | null; groups: string[] | null; roles: string[] | null; waiverDays: number; workspaceId: string; }; continuous: boolean; controls: ({ control: string; framework: string; strength: string; })[] | null; description: string; enabled: boolean; expr: string; id: string; message: string; name: string; openFindings: number; origin: string; owner: string; params: Record<string, unknown> | null; readOnly: boolean; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; severity: string; subjects: string[] | null; template: string; updatedAt: string; updatedBy: string; version: number; versions: ({ actor: string; at: string; body: unknown; version: number; })[] | null; workspaceId: string; };
export type CompliancePolicyConversion = { agree: boolean; applied: string[] | null; comparison: ({ agree: boolean; cel: string[] | null; fleets: string[] | null; subject: string; })[] | null; policies: ({ admission: string; approval: { disallowSelf: boolean | null; groups: string[] | null; roles: string[] | null; waiverDays: number; workspaceId: string; }; continuous: boolean | null; controls: ({ control: string; framework: string; strength: string; })[] | null; description: string; enabled: boolean | null; expr: string; message: string; name: string; params: Record<string, unknown> | null; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; severity: string; subjects: string[] | null; template: string; version: number; workspaceId: string; })[] | null; };
export type CompliancePolicyConvert = { apply?: boolean; fleetPolicyId: string; };
export type CompliancePolicyInput = { admission?: string; approval?: { disallowSelf?: boolean | null; groups?: string[] | null; roles?: string[] | null; waiverDays?: number; workspaceId?: string; }; continuous?: boolean | null; controls?: ({ control?: string; framework?: string; strength?: string; })[] | null; description?: string; enabled?: boolean | null; expr?: string; message?: string; name?: string; params?: Record<string, unknown> | null; selector?: { assets?: string[] | null; environments?: string[] | null; groups?: string[] | null; kinds?: string[] | null; namespaces?: string[] | null; projects?: string[] | null; tags?: string[] | null; }; severity?: string; subjects?: string[] | null; template?: string; version?: number; workspaceId?: string; };
export type CompliancePolicyTemplate = { admission: string; approval: { disallowSelf: boolean | null; groups: string[] | null; roles: string[] | null; waiverDays: number; workspaceId: string; } | null; continuous: boolean; controls: ({ control: string; framework: string; strength: string; })[] | null; description: string; expr: string; fleetsRule: string; id: string; message: string; name: string; params: Record<string, unknown> | null; severity: string; subjects: string[] | null; };
export type CompliancePolicyTest = { compose?: string; expr: string; input?: unknown; inventory?: boolean; manifest?: string; message?: string; params?: Record<string, unknown> | null; selector?: { assets?: string[] | null; environments?: string[] | null; groups?: string[] | null; kinds?: string[] | null; namespaces?: string[] | null; projects?: string[] | null; tags?: string[] | null; }; subject: string; };
export type CompliancePolicyTestResult = { checked: number; error: string; failing: ({ asset: string; message: string; name: string; })[] | null; message: string; pass: boolean | null; };
export type ComplianceRawReport = string;
export type ComplianceReport = { disclaimer: string; from: string; generatedAt: string; instance: string; kind: string; scope: string; summary: Record<string, string> | null; tables: ({ columns: string[] | null; name: string; rows: (string[] | null)[] | null; })[] | null; title: string; to: string; };
export type ComplianceReportRecord = { actor: string; at: string; format: string; id: string; kind: string; params: unknown; sha256: string; size: number; };
export type ComplianceScan = { asset: string; assignmentId: string; benchmarkId: string; environmentId: string; error: string; factsDigest: string; failed: number; finishedAt: string | null; hasRaw: boolean; id: string; jobId: string; other: number; passed: number; results: ({ checkId: string; evidence: unknown; key: string; severity: string; status: string; title: string; })[] | null; source: string; startedAt: string; status: string; tool: string; toolVersion: string; };
export type ComplianceScanRequest = { asset?: string; assignmentId?: string; benchmarks?: string[] | null; checks?: string[] | null; };
export type ComplianceScorePoint = { day: string; effective: number | null; failed: number; passed: number; raw: number | null; waived: number; };
export type ComplianceSettings = { admission?: { approvalWorkspace?: string; logPasses?: boolean; }; admissionDays?: number; alerts?: { enabled?: boolean; minSeverity?: string; onBlocked?: boolean; stages?: string[] | null; tags?: string[] | null; }; driftMinutes?: number; driftSeverity?: Record<string, string> | null; excludedEndpoints?: string[] | null; gitStacks?: { behindAlertHours?: number; graceMinutes?: number; }; kubeBenchImage?: string; remediation?: { disallowSelf?: boolean; roles?: string[] | null; }; resultDays?: number; scanHours?: number; scoreDays?: number; tls?: { failDays?: number; profile?: string; warnDays?: number; }; tlsHours?: number; version: number; waivers?: { approvalFor?: string[] | null; approvalTimeoutHours?: number; disallowSelf?: boolean; maxCriticalDays?: number; maxDays?: number; reminderDays?: number[] | null; roles?: string[] | null; }; };
export type ComplianceWaiver = { admissionId: string; approvalId: string; covered: number; createdAt: string; createdBy: string; decidedAt: string | null; decidedBy: string; expiresAt: string; id: string; kind: string; ownerActive: boolean; ownerId: string; ownerName: string; reason: string; renews: string; scope: { admission: { digest: string; environments: string[] | null; policies: string[] | null; subjects: string[] | null; } | null; checks: string[] | null; items: ({ asset: string; checkId: string; key: string; })[] | null; keys: string[] | null; selector: { assets: string[] | null; environments: string[] | null; groups: string[] | null; kinds: string[] | null; namespaces: string[] | null; projects: string[] | null; tags: string[] | null; }; }; severity: string; source: string; status: string; workspaceId: string; };
export type ComplianceWaiverDecision = { approve: boolean; note?: string; };
export type ComplianceWaiverInput = { expiresAt: string; findings?: string[] | null; kind: string; ownerId?: string; reason: string; scope?: { admission?: { digest?: string; environments?: string[] | null; policies?: string[] | null; subjects?: string[] | null; } | null; checks?: string[] | null; items?: ({ asset?: string; checkId?: string; key?: string; })[] | null; keys?: string[] | null; selector?: { assets?: string[] | null; environments?: string[] | null; groups?: string[] | null; kinds?: string[] | null; namespaces?: string[] | null; projects?: string[] | null; tags?: string[] | null; }; }; workspaceId?: string; };
export type ComposeProject = { containers: number; name: string; services: number; };
export type ComposeService = { containers: ({ Digests: string[] | null; Id: string; Image: string; ImageID: string; Labels: Record<string, string> | null; Names: string[] | null; State: string; Status: string; })[] | null; ignored: boolean; name: string; state: string; };
export type ConnectionResource = { access: string; description: string; folder: string; folderId: string | null; id: string; name: string; secrets: string[] | null; type: string; updatedAt: string; updatedBy: string; value: Record<string, unknown> | null; version: number; workspaceId: string; };
export type ConnectionResourceInput = { clear?: string[] | null; description?: string; folderId?: string | null; name: string; type: string; value?: Record<string, unknown> | null; version?: number; workspaceId?: string; };
export type ConnectionResourceTest = { message: string; milliseconds: number; ok: boolean; };
export type ConnectionResourceValue = { name: string; type: string; value: Record<string, unknown>; };
export type ContactMethod = { fields: Record<string, string> | null; hint: string; id: string; kind: string; label: string; lastResult: string; lastSentAt: string | null; verified: boolean; verifiedAt: string | null; version: number; };
export type ContactMethodInput = { fields?: Record<string, string> | null; kind: string; label: string; version?: number; };
export type ContactSummary = { methods: ({ fields: Record<string, string> | null; hint: string; id: string; kind: string; label: string; lastResult: string; lastSentAt: string | null; verified: boolean; verifiedAt: string | null; version: number; })[] | null; rules: number; };
export type ContainerDefinition = { input: ContainerInput; revision: string; };
export type ContainerInput = { args?: string[] | null; bindings?: Record<string, string> | null; build?: string; command?: string[] | null; env?: string[] | null; image?: string; labels?: Record<string, string> | null; mounts?: ({ readOnly?: boolean; source?: string; target?: string; type?: string; })[] | null; name?: string; network?: string; ports?: ({ bind?: string; container?: number; host?: number; protocol?: string; })[] | null; pull?: boolean; restart?: string; start?: boolean; };
export type ContainerPage = { items: Record<string, unknown>; limit: number; offset: number; states: Record<string, unknown>; total: number; };
export type ContainerRegistry = { address: string; environmentIds: string[] | null; groupIds: string[] | null; hasCA: boolean; hasSecret: boolean; id: string; name: string; provider: "dockerhub" | "ghcr" | "quay" | "gitlab" | "google" | "azure" | "ecr" | "custom"; secretFile: string; updatedAt: string; updatedBy: string; username: string; version: number; };
export type ContainerRegistryInput = { address: string; ca?: string; environmentIds?: string[] | null; groupIds?: string[] | null; name: string; provider: "dockerhub" | "ghcr" | "quay" | "gitlab" | "google" | "azure" | "ecr" | "custom"; secret?: string; secretFile?: string; username: string; version?: number; };
export type ContainerReplacement = { args?: string[] | null; bindings?: Record<string, string> | null; build?: string; command?: string[] | null; confirm: true; env?: string[] | null; image: string; labels?: Record<string, string> | null; mounts?: ({ readOnly?: boolean; source?: string; target?: string; type?: string; })[] | null; name: string; network?: string; ports?: ({ bind?: string; container?: number; host?: number; protocol?: string; })[] | null; pull?: boolean; restart?: string; revision: string; start?: boolean; };
export type ContainerStats = { error: string; id: string; image: string; name: string; stats: { at: string; blockRead: number; blockWrite: number; cpu: number; memoryLimit: number; memoryPercent: number; memoryUsed: number; networkRx: number; networkTx: number; networks: ({ name: string; rxBytes: number; rxDropped: number; rxErrors: number; rxPackets: number; txBytes: number; txDropped: number; txErrors: number; txPackets: number; })[] | null; pids: number; } | null; };
export type ContainerSummary = { cpuLimit: number; created: string; error: string; exitCode: number; finishedAt: string | null; health: string; id: string; image: string; imageId: string; memoryLimit: number; mounts: ({ destination: string; name: string; readOnly: boolean; source: string; type: string; })[] | null; name: string; networks: ({ ip: string; name: string; })[] | null; ports: ({ hostIp: string; private: number; protocol: string; public: number; })[] | null; project: string; restartCount: number; restartPolicy: string; service: string; startedAt: string | null; state: string; status: string; usage: { at: string; cpu: number; memoryLimit: number; memoryUsed: number; } | null; };
export type CreateUser = { password: string; role: "viewer" | "operator" | "admin"; username: string; };
export type Credentials = { password: string; username: string; };
export type Dashboard = { access: string; annotations: unknown; canEdit: boolean; columns: number; compact: boolean; description: string; folderId: string; id: string; keepColours: boolean; layouts: Record<string, ({ h: number; hidden: boolean; i: string; locked: boolean; w: number; x: number; y: number; })[] | null> | null; links: unknown; locked: boolean; look: unknown; name: string; owner: string; ownerId: string; position: number; provenance: unknown; provisionedFrom: string; slug: string; tags: string[] | null; template: string; time: unknown; uid: string; updatedAt: string; variables: unknown; version: number; widgets: ({ config: unknown; id: string; style: unknown; title: string; type: string; })[] | null; };
export type DashboardData = { at: string; keys: Record<string, { data: unknown; error: string; status: number; }> | null; widgets: Record<string, string[] | null> | null; };
export type DashboardFolder = { access: string; createdAt: string; dashboards: number; id: string; owner: string; ownerId: string; parentId: string; provisionedFrom: string; title: string; uid: string; updatedAt: string; version: number; };
export type DashboardFolderInput = { parentId?: string; title: string; uid?: string; version?: number; };
export type DashboardFolderPermissions = { permissions?: ({ level?: string; name?: string; principalId?: string; principalKind?: string; })[] | null; };
export type DashboardInput = { annotations?: unknown; columns?: number; compact?: boolean | null; description?: string; folderId?: string | null; from?: string; keepColours?: boolean | null; layouts?: Record<string, ({ h?: number; hidden?: boolean; i?: string; locked?: boolean; w?: number; x?: number; y?: number; })[] | null> | null; links?: unknown; locked?: boolean; look?: unknown; message?: string; name: string; tags?: string[] | null; template?: string; time?: unknown; uid?: string; variables?: unknown; version?: number; widgets?: ({ config?: unknown; id?: string; style?: unknown; title?: string; type?: string; })[] | null; };
export type DashboardLibraryConnections = { count: number; dashboards: ({ access: string; columns: number; description: string; folderId: string; id: string; name: string; owner: string; ownerId: string; position: number; slug: string; tags: string[] | null; uid: string; updatedAt: string; version: number; widgets: number; })[] | null; };
export type DashboardLibraryPanel = { access: string; createdBy: string; folderId: string; model: unknown; name: string; type: string; uid: string; updatedAt: string; updatedBy: string; version: number; };
export type DashboardLibraryPanelInput = { folderId?: string; model?: unknown; name: string; type: string; uid?: string; version?: number; };
export type DashboardOrder = { ids: string[]; };
export type DashboardPreferences = { defaultDashboardId?: string; startPage?: string; };
export type DashboardSummary = { access: string; columns: number; description: string; folderId: string; id: string; name: string; owner: string; ownerId: string; position: number; slug: string; tags: string[] | null; uid: string; updatedAt: string; version: number; widgets: number; };
export type DashboardTemplate = { description: string; key: string; layouts: Record<string, ({ h: number; hidden: boolean; i: string; locked: boolean; w: number; x: number; y: number; })[] | null> | null; name: string; widgets: ({ config: unknown; id: string; style: unknown; title: string; type: string; })[] | null; };
export type DashboardVersion = { createdAt: string; createdBy: string; createdByName: string; data: unknown; message: string; version: number; };
export type DashboardWidgets = { categories: string[] | null; widgets: ({ category: string; container: boolean; description: string; h: number; minH: number; minW: number; name: string; panel: boolean; role: string; type: string; w: number; })[] | null; };
export type DataTables = { configured: boolean; configuredAt: string | null; configuredBy: string; error: string; resource: string; resourceId: string; searchPath: string[] | null; };
export type DataTablesAsset = { lastReadAt: string | null; lastReadBy: string; lastReadJob: string | null; lastWriteAt: string | null; lastWriteBy: string; lastWriteJob: string | null; name: string; reads: number; writes: number; };
export type DataTablesChange = { action: string; column?: string; columns?: ({ default?: string; key?: boolean; name?: string; nullable?: boolean; type?: string; })[] | null; newName?: string; preview?: boolean; schema?: string; table?: string; };
export type DataTablesChanged = { applied: boolean; sql: string; };
export type DataTablesInput = { resourceId: string; searchPath?: string[] | null; };
export type DataTablesQuery = { params?: unknown[] | null; readOnly?: boolean; sql: string; };
export type DataTablesResult = { affected: number; columns: ({ name: string; type: string; })[] | null; milliseconds: number; reads: string[] | null; rows: (unknown[] | null)[] | null; truncated: boolean; writes: string[] | null; };
export type DataTablesRow = { key?: Record<string, unknown> | null; schema: string; table: string; values?: Record<string, unknown> | null; };
export type DataTablesSchema = { name: string; tables: ({ columns: ({ default: string | null; name: string; nullable: boolean; type: string; })[] | null; key: string[] | null; kind: string; name: string; rows: number; })[] | null; };
export type DatabaseArchive = string;
export type DefinitionBundle = { items: ({ folder: string; kind: string; name: string; spec: Record<string, unknown> | null; })[] | null; variables: ({ name: string; secret: boolean; value: string | null; })[] | null; };
export type DefinitionChanges = { changes: Record<string, unknown>; };
export type DefinitionImport = { bundle?: { items?: ({ folder?: string; kind?: string; name?: string; spec?: Record<string, unknown> | null; })[] | null; variables?: ({ name?: string; secret?: boolean; value?: string | null; })[] | null; } | null; dryRun?: boolean; env?: string; files?: Record<string, string> | null; kinds?: string[] | null; message?: string; prune?: boolean; };
export type Delivery = { commit: string; delivery: string; detail: string; jobId: string; jobState: string; outcome: string; receivedAt: string; ref: string; sequence: number; };
export type DeliveryPage = { items: Delivery[]; nextCursor: number; };
export type DeliveryRules = { bypassGroups?: string[] | null; bypassUsers?: string[] | null; git?: { commit?: string; error?: string; intervalSeconds?: number; path?: string; prune?: boolean; pull?: boolean; push?: boolean; repositoryId?: string | null; status?: string; syncedAt?: string | null; webhook?: string; }; pathPrefix?: string; promotesFrom?: string; promotesTo?: string | null; protected?: boolean; requireApprovals?: number; requireCi?: boolean; restrictForks?: boolean; restrictPublicApps?: boolean; restrictPublicLinks?: boolean; version?: number; workspaceId?: string; };
export type DevOpsInput = { devops?: boolean; };
export type DirectorySync = { accounts: number; };
export type Disk = { model: string; name: string; partitions: ({ name: string; sizeBytes: number; })[] | null; path: string; removable: boolean; rotational: boolean; serial: string; sizeBytes: number; transport: string; vendor: string; };
export type Dispute = { disputed: boolean; note?: string; };
export type DockerContainer = { Id: string; Image: string; Names: string[]; State: string; Status: string; };
export type DockerNetwork = { attachable: boolean; containers: ({ id: string; ipv4: string; ipv6: string; mac: string; name: string; })[] | null; created: string; driver: string; id: string; internal: boolean; ipv6: boolean; labels: Record<string, string> | null; name: string; options: Record<string, string> | null; predefined: boolean; scope: string; subnets: ({ gateway: string; ipRange: string; subnet: string; })[] | null; };
export type DockerObject = Record<string, unknown>;
export type DockerVolume = { anonymous: boolean; containers: ({ id: string; name: string; readOnly: boolean; state: string; target: string; })[] | null; created: string; driver: string; labels: Record<string, string> | null; mountpoint: string; name: string; options: Record<string, string> | null; scope: string; size: number; };
export type DraftRequest = { kind: string; subject?: string; };
export type DraftReview = { approve: boolean; note?: string; };
export type DuplicateInput = { keepPorts?: boolean; name: string; start?: boolean; };
export type EffectiveAccess = { devops: boolean; grants: ({ expiresAt: string | null; kind: string; level: string; source: string; specific: string[] | null; target: string; })[] | null; groups: ({ id: string; name: string; role: string; source: string; via: string; })[] | null; rights: ({ label: string; name: string; sources: string[] | null; })[] | null; role: string; roleSource: string; settings: { mode: string; separateDuties: boolean; transparent: boolean; version: number; }; superAdmin: boolean; userId: string; username: string; };
export type Elevation = { activatedAt: string | null; approvals: ({ at: string; by: string; byId: string; note: string; })[] | null; baseRole: string; endedAt: string | null; endedBy: string; expiresAt: string | null; id: string; justification: string; minutes: number; note: string; requestedAt: string; requiredApprovals: number; role: string; state: string; usage: ({ action: string; actor: string; at: string; outcome: string; resource: string; })[] | null; userId: string; username: string; };
export type ElevationActive = { minutes: number; role: string; };
export type ElevationDecided = { approvals: number; required: number; state: string; };
export type ElevationDecision = { approve: boolean; note?: string; };
export type ElevationInput = { justification: string; minutes: number; role: string; };
export type ElevationRequested = { id: string; requiredApprovals: number; };
export type Email = { email: string; };
export type EmailInput = { current?: string; email?: string; };
export type EmailRoute = { email: string; };
export type EmergencyInput = { emergency: boolean; };
export type EmergencyResult = { emergency: boolean; };
export type EncryptionReport = { checks: ({ area: string; detail: string; fix: string; id: string; items: string[] | null; name: string; page: string; state: string; })[] | null; counts: Record<string, number> | null; generatedAt: string; };
export type Environment = { connection: { asleep: boolean; checkinSeconds: number; lastSeen: string; mode: string; snapshotAt: string | null; } | null; endpoint: string; hasTLS: boolean; id: string; kind: string; name: string; security: { denyBindMounts: boolean; denyCapabilities: boolean; denyDevices: boolean; denyHostNamespaces: boolean; denyPrivileged: boolean; denyTerminals: boolean; }; tags: string[] | null; };
export type EnvironmentInput = { endpoint?: string; kind?: string; name?: string; tags?: string[] | null; tls?: { ca?: string; certificate?: string; cloud?: { accessKeyId?: string; clientId?: string; clientSecret?: string; cluster?: string; location?: string; project?: string; provider?: string; region?: string; resourceGroup?: string; secretAccessKey?: string; serviceAccountJson?: string; subscriptionId?: string; tenantId?: string; } | null; key?: string; token?: string; } | null; };
export type EnvironmentSecurity = { denyBindMounts?: boolean; denyCapabilities?: boolean; denyDevices?: boolean; denyHostNamespaces?: boolean; denyPrivileged?: boolean; denyTerminals?: boolean; };
export type Error = { error: string; };
export type EscalationPolicy = { ackTimeoutMinutes?: number; alerterIds?: string[] | null; description?: string; fallback?: string; id?: string; name: string; now?: ({ delayMinutes?: number; people?: ({ id?: string; name?: string; schedule?: string; until?: string | null; })[] | null; position?: number; problems?: string[] | null; })[] | null; repeats?: number; steps: ({ delayMinutes?: number; position?: number; targets?: ({ id?: string; kind?: string; })[] | null; })[] | null; team?: string; teamId?: string; updatedAt?: string; version?: number; warnings?: string[] | null; };
export type EventStream = string;
export type ExceptionDecision = { approve: boolean; note?: string; };
export type ExceptionRequest = { advisory?: string; containment?: unknown; expiresAt: string; justification: string; kind: string; mitigation?: string; package?: string; residualRisk?: string; restoreWhen?: string; scope: string; scopeId?: string; };
export type ExceptionStatus = { status: string; };
export type ExcludeRequest = { container?: string; environmentId?: string; project?: string; reason?: string; steps?: number[] | null; };
export type ExecInput = { args?: string[] | null; command?: string; shell?: boolean; user?: string; workdir?: string; };
export type Fail2banActionInput = { address: string; jail?: string; servers?: string[] | null; };
export type Fail2banAddress = { address: string; firstSeen: string; lastSeen: string; places: ({ bannedAt: string | null; endsAt: string | null; environmentId: string; jail: string; server: string; })[] | null; servers: number; };
export type Fail2banEvent = { actor: string; address: string; at: string; id: number; jail: string; kind: string; server: string; source: string; };
export type Fail2banFleet = { banned: number; bans24h: number; hourly: ({ at: string; bans: number; })[] | null; running: number; servers: ({ banned: number; bans24h: number; checkedAt: string | null; environmentId: string; jails: number; message: string; mode: string; name: string; recent: number; spiking: boolean; state: string; version: string; })[] | null; spiking: number; };
export type Fail2banRequest = { address: string; approvalId: string; createdAt: string; finishedAt: string | null; id: string; jail: string; message: string; op: string; requestedBy: string; startedAt: string | null; state: string; steps: ({ environmentId: string; jail: string; message: string; server: string; state: string; })[] | null; };
export type Fail2banServer = { bans: ({ address: string; bannedAt: string | null; endsAt: string | null; firstSeen: string; jail: string; })[] | null; checkedAt: string | null; hostManagement: boolean; hourly: ({ at: string; bans: number; })[] | null; jails: ({ banTime: number | null; currentBanned: number; currentFailed: number; findTime: number | null; maxRetry: number | null; name: string; totalBanned: number; totalFailed: number; updatedAt: string; })[] | null; message: string; mode: string; more: boolean; okAt: string | null; requests: ({ address: string; approvalId: string; createdAt: string; finishedAt: string | null; id: string; jail: string; message: string; op: string; requestedBy: string; startedAt: string | null; state: string; steps: ({ environmentId: string; jail: string; message: string; server: string; state: string; })[] | null; })[] | null; state: string; truncated: boolean; version: string; };
export type Fail2banSettings = { approval?: { expiresHours?: number; groups?: string[] | null; mode?: string; noSelfApproval?: boolean; workspace?: string; }; countDays?: number; eventDays?: number; protected?: string[] | null; spikeFactor?: number; spikeMinimum?: number; stepUpFleet?: boolean; version: number; };
export type File = string;
export type Finding = { advisory: string; aliases: string[] | null; artifact: { id: string; kind: string; name: string; os: string; platform: string; }; bucket: string; disputeNote: string; disputed: boolean; dueAt: string | null; ecosystem: string; epss: number | null; exception: { approvedBy: string; expiresAt: string | null; id: string; justification: string; kind: string; } | null; firstSeen: string; fixState: string; fixed: string; id: string; ingress: string; installed: string; kev: boolean; lastSeen: string; overdue: boolean; owner: { id: string; username: string; }; package: string; priority: number; published: string | null; purl: string; rationale: ({ asOf: string | null; detail: string; factor: string; points: number; source: string; })[] | null; recheckAt: string | null; resolvedAt: string | null; resources: ({ environment: string; environmentId: string; kind: string; name: string; reference: string; seenAt: string; })[] | null; scanners: string[] | null; score: number; severity: string; source: string; sourceUrl: string; status: string; title: string; uncertain: string; url: string; workflow: string; workflowNote: string; };
export type FindingDetail = { advisory: string; aliases: string[] | null; artifact: { id: string; kind: string; name: string; os: string; platform: string; }; bucket: string; disputeNote: string; disputed: boolean; dueAt: string | null; ecosystem: string; epss: number | null; events: ({ actor: string; at: string; detail: string; kind: string; })[] | null; evidence: Record<string, { adapter: string; db: { downloadedAt: string | null; nextUpdate: string | null; source: string; updatedAt: string | null; version: string; } | null; fixed: string; seenAt: string; severity: string; source: string; status: string; version: string; }> | null; exception: { approvedBy: string; expiresAt: string | null; id: string; justification: string; kind: string; } | null; firstSeen: string; fixState: string; fixed: string; id: string; ingress: string; installed: string; kev: boolean; lastSeen: string; overdue: boolean; owner: { id: string; username: string; }; package: string; priority: number; published: string | null; purl: string; rationale: ({ asOf: string | null; detail: string; factor: string; points: number; source: string; })[] | null; recheckAt: string | null; resolvedAt: string | null; resources: ({ environment: string; environmentId: string; kind: string; name: string; reference: string; seenAt: string; })[] | null; scanners: string[] | null; score: number; severity: string; source: string; sourceUrl: string; status: string; title: string; uncertain: string; url: string; workflow: string; workflowNote: string; };
export type FindingPage = { items: ({ advisory: string; aliases: string[] | null; artifact: { id: string; kind: string; name: string; os: string; platform: string; }; bucket: string; disputeNote: string; disputed: boolean; dueAt: string | null; ecosystem: string; epss: number | null; exception: { approvedBy: string; expiresAt: string | null; id: string; justification: string; kind: string; } | null; firstSeen: string; fixState: string; fixed: string; id: string; ingress: string; installed: string; kev: boolean; lastSeen: string; overdue: boolean; owner: { id: string; username: string; }; package: string; priority: number; published: string | null; purl: string; rationale: ({ asOf: string | null; detail: string; factor: string; points: number; source: string; })[] | null; recheckAt: string | null; resolvedAt: string | null; resources: ({ environment: string; environmentId: string; kind: string; name: string; reference: string; seenAt: string; })[] | null; scanners: string[] | null; score: number; severity: string; source: string; sourceUrl: string; status: string; title: string; uncertain: string; url: string; workflow: string; workflowNote: string; })[] | null; total: number; };
export type FixCandidate = { artifactId: string; candidate: string; candidateArtifactId: string; checkedAt: string | null; clears: number; current: string; detail: { app: { app: string; connection: string; current: string; images: Record<string, string> | null; label: string; plugin: string; pluginName: string; project: string; security: boolean; update: boolean; url: string; version: string; } | null; change: string; containers: ({ name: string; project: string; service: string; })[] | null; digest: string; imageId: string; introduces: ({ advisory: string; kev: boolean; package: string; severity: string; })[] | null; platform: string; plugin: { current: string; digest: string; name: string; plugin: string; service: string; source: string; version: string; } | null; reference: string; removed: boolean; scan: string; stale: boolean; }; environment: string; environmentId: string; error: string; foundAt: string; id: string; risk: string; source: string; state: string; stillAffected: number; subjectKey: string; subjectKind: string; verdicts: ({ advisory: string; evidence: string; findingId: string; package: string; verdict: string; })[] | null; };
export type FixInfo = { candidates: ({ artifactId: string; candidate: string; candidateArtifactId: string; checkedAt: string | null; clears: number; current: string; detail: { app: { app: string; connection: string; current: string; images: Record<string, string> | null; label: string; plugin: string; pluginName: string; project: string; security: boolean; update: boolean; url: string; version: string; } | null; change: string; containers: ({ name: string; project: string; service: string; })[] | null; digest: string; imageId: string; introduces: ({ advisory: string; kev: boolean; package: string; severity: string; })[] | null; platform: string; plugin: { current: string; digest: string; name: string; plugin: string; service: string; source: string; version: string; } | null; reference: string; removed: boolean; scan: string; stale: boolean; }; environment: string; environmentId: string; error: string; foundAt: string; id: string; risk: string; source: string; state: string; stillAffected: number; subjectKey: string; subjectKind: string; verdicts: ({ advisory: string; evidence: string; findingId: string; package: string; verdict: string; })[] | null; })[] | null; checkedAt: string | null; findingId: string; fixed: string; recheckAt: string | null; state: string; suggestions: ({ detail: string; kind: string; })[] | null; };
export type FleetAccessInput = { grants?: FleetGrant[]; };
export type FleetCancelled = { cancelled: number; };
export type FleetDeployInput = { commit?: string; environmentIds?: string[]; redeploy?: boolean; };
export type FleetDeployment = { autoReconcile?: boolean; commit?: string; compose?: string; configDir?: string; description?: string; environmentIds?: string[] | null; file?: string; groupIds?: string[] | null; id?: string; name?: string; project?: string; reconciledAt?: string | null; repositoryId?: string; source?: string; targets?: ({ commit?: string; deployedAt?: string | null; deployedBy?: string; digest?: string; environment?: string; environmentId?: string; jobId?: string; state?: string; })[] | null; updatedAt?: string; updatedBy?: string; variables?: Record<string, string> | null; version?: number; };
export type FleetEdgeJob = { description?: string; enabled?: boolean; environmentIds?: string[] | null; groupIds?: string[] | null; hostAccess?: boolean; id?: string; image?: string; lastRun?: { actor?: string; id?: string; startedAt?: string; summary?: Record<string, number> | null; targets?: ({ environment?: string; environmentId?: string; executionId?: string; problem?: string; state?: string; })[] | null; trigger?: string; } | null; name?: string; nextRun?: string | null; schedule?: string; script?: string; timeoutSeconds?: number; timezone?: string; updatedAt?: string; updatedBy?: string; version?: number; };
export type FleetEdgeRun = { actor: string; id: string; startedAt: string; summary: Record<string, number> | null; targets: ({ environment: string; environmentId: string; executionId: string; problem: string; state: string; })[] | null; trigger: string; };
export type FleetFinding = { message: string; resource: string; rule: string; };
export type FleetGrant = { role: string; userId: string; username?: string; };
export type FleetGroup = { access: ({ role: string; userId: string; username: string; })[] | null; description: string; environmentIds: string[] | null; id: string; kind: string; matchMode: string; matchTags: string[] | null; members: ({ edge: boolean; explicit: boolean; id: string; kind: string; name: string; })[] | null; name: string; purpose: string; role: string; updatedAt: string; updatedBy: string; variables: Record<string, string> | null; version: number; };
export type FleetGroupInput = { description?: string; environmentIds?: string[] | null; kind?: string; matchMode?: string; matchTags?: string[] | null; name: string; purpose?: string; variables?: Record<string, string> | null; version?: number; };
export type FleetMember = { edge: boolean; explicit: boolean; id: string; kind: string; name: string; };
export type FleetPlan = { commit: string; summary: Record<string, number> | null; targets: ({ action: string; diff: string; digest: string; environment: string; environmentId: string; findings: ({ message: string; resource: string; rule: string; })[] | null; missing: string[] | null; problem: string; })[] | null; };
export type FleetPolicy = { autoRemediate?: boolean; checkedAt?: string | null; description?: string; enforce?: boolean; groupIds?: string[] | null; id?: string; name?: string; report?: { compliant?: number; drift?: ({ deployment?: string; deploymentId?: string; environment?: string; environmentId?: string; state?: string; })[] | null; environments?: number; findings?: ({ environment?: string; environmentId?: string; message?: string; resource?: string; rule?: string; source?: string; })[] | null; problems?: string[] | null; } | null; rules?: { docker?: { allowedBindPaths?: string[] | null; forbidBindMounts?: boolean; forbidCapabilities?: boolean; forbidDevices?: boolean; forbidHostNamespaces?: boolean; forbidPrivileged?: boolean; forbidSysctls?: boolean; requireMemoryLimit?: boolean; requireRestartPolicy?: boolean; requiredLabels?: string[] | null; }; kubernetes?: { allowedNamespaces?: string[] | null; allowedServiceTypes?: string[] | null; forbidDefaultNamespace?: boolean; forbidHostNamespaces?: boolean; forbidHostPath?: boolean; forbidPrivileged?: boolean; requireNonRoot?: boolean; requireResourceLimits?: boolean; requiredLabels?: string[] | null; }; registries?: { allowed?: string[] | null; forbidLatest?: boolean; requireDigest?: boolean; }; selfService?: { allowedCatalogs?: string[] | null; disabled?: boolean; maxPerUser?: number; namePrefix?: string; requireApproval?: boolean; }; }; updatedAt?: string; updatedBy?: string; version?: number; };
export type FleetRemediation = { jobs: ({ commit: string; deployedAt: string | null; deployedBy: string; digest: string; environment: string; environmentId: string; jobId: string; state: string; })[]; };
export type FleetReport = { compliant: number; drift: ({ deployment: string; deploymentId: string; environment: string; environmentId: string; state: string; })[] | null; environments: number; findings: ({ environment: string; environmentId: string; message: string; resource: string; rule: string; source: string; })[] | null; problems: string[] | null; };
export type FleetRulesTest = { kind?: "compose" | "kubernetes"; rules?: { docker?: { allowedBindPaths?: string[] | null; forbidBindMounts?: boolean; forbidCapabilities?: boolean; forbidDevices?: boolean; forbidHostNamespaces?: boolean; forbidPrivileged?: boolean; forbidSysctls?: boolean; requireMemoryLimit?: boolean; requireRestartPolicy?: boolean; requiredLabels?: string[] | null; }; kubernetes?: { allowedNamespaces?: string[] | null; allowedServiceTypes?: string[] | null; forbidDefaultNamespace?: boolean; forbidHostNamespaces?: boolean; forbidHostPath?: boolean; forbidPrivileged?: boolean; requireNonRoot?: boolean; requireResourceLimits?: boolean; requiredLabels?: string[] | null; }; registries?: { allowed?: string[] | null; forbidLatest?: boolean; requireDigest?: boolean; }; selfService?: { allowedCatalogs?: string[] | null; disabled?: boolean; maxPerUser?: number; namePrefix?: string; requireApproval?: boolean; }; }; text?: string; };
export type FleetStarted = { commit: string; jobs: ({ commit: string; deployedAt: string | null; deployedBy: string; digest: string; environment: string; environmentId: string; jobId: string; state: string; })[] | null; skipped: ({ action: string; diff: string; digest: string; environment: string; environmentId: string; findings: ({ message: string; resource: string; rule: string; })[] | null; missing: string[] | null; problem: string; })[] | null; };
export type FleetVariables = { variables?: Record<string, string>; };
export type Flow = { definition: { description: string; schema: Record<string, unknown> | null; summary: string; value: { early_return: string; failure_module: Record<string, unknown> | null; groups: ({ collapsed: boolean; color: string; id: string; modules: string[] | null; summary: string; })[] | null; modules: (Record<string, unknown>)[] | null; notes: ({ color: string; id: string; text: string; width: number; x: number; y: number; })[] | null; }; } | null; description: string; folderId: string | null; id: string; lastRun: { actor: string; createdAt: string; finishedAt: string | null; jobId: string; skipped: boolean; state: string; test: boolean; version: number; } | null; name: string; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type FlowCall = { input?: Record<string, unknown> | null; timeoutSeconds?: number; version?: number; };
export type FlowCallResult = { early: boolean; jobId: string; result: unknown; state: string; };
export type FlowCheck = { definition: { description?: string; schema?: Record<string, unknown> | null; summary?: string; value?: { early_return?: string; failure_module?: Record<string, unknown> | null; groups?: ({ collapsed?: boolean; color?: string; id?: string; modules?: string[] | null; summary?: string; })[] | null; modules?: (Record<string, unknown>)[] | null; notes?: ({ color?: string; id?: string; text?: string; width?: number; x?: number; y?: number; })[] | null; }; }; flowId?: string; workspaceId?: string; };
export type FlowInput = { definition: { description?: string; schema?: Record<string, unknown> | null; summary?: string; value?: { early_return?: string; failure_module?: Record<string, unknown> | null; groups?: ({ collapsed?: boolean; color?: string; id?: string; modules?: string[] | null; summary?: string; })[] | null; modules?: (Record<string, unknown>)[] | null; notes?: ({ color?: string; id?: string; text?: string; width?: number; x?: number; y?: number; })[] | null; }; }; description?: string; name: string; version?: number; workspaceId?: string; };
export type FlowLanguage = { language: string; runtime: string; };
export type FlowParsed = { definition: { description: string; schema: Record<string, unknown> | null; summary: string; value: { early_return: string; failure_module: Record<string, unknown> | null; groups: ({ collapsed: boolean; color: string; id: string; modules: string[] | null; summary: string; })[] | null; modules: (Record<string, unknown>)[] | null; notes: ({ color: string; id: string; text: string; width: number; x: number; y: number; })[] | null; }; }; problems: string[] | null; };
export type FlowProblems = { problems: string[] | null; };
export type FlowRestart = { from: string; latest?: boolean; };
export type FlowRun = { actor: string; createdAt: string; currentJob: string; definition: { description: string; schema: Record<string, unknown> | null; summary: string; value: { early_return: string; failure_module: Record<string, unknown> | null; groups: ({ collapsed: boolean; color: string; id: string; modules: string[] | null; summary: string; })[] | null; modules: (Record<string, unknown>)[] | null; notes: ({ color: string; id: string; text: string; width: number; x: number; y: number; })[] | null; }; } | null; earlyResult: unknown; finishedAt: string | null; flowId: string; jobId: string; result: unknown; skipped: boolean; state: string; steps: ({ attempts: number; error: string; finishedAt: string | null; id: string; jobIds: string[] | null; note: string; path: string; result: unknown; startedAt: string; state: string; summary: string; type: string; })[] | null; test: boolean; version: number; };
export type FlowRunInfo = { actor: string; createdAt: string; finishedAt: string | null; jobId: string; skipped: boolean; state: string; test: boolean; version: number; };
export type FlowRunInput = { input?: Record<string, unknown> | null; version: number; };
export type FlowTest = { definition: { description?: string; schema?: Record<string, unknown> | null; summary?: string; value?: { early_return?: string; failure_module?: Record<string, unknown> | null; groups?: ({ collapsed?: boolean; color?: string; id?: string; modules?: string[] | null; summary?: string; })[] | null; modules?: (Record<string, unknown>)[] | null; notes?: ({ color?: string; id?: string; text?: string; width?: number; x?: number; y?: number; })[] | null; }; }; flowId?: string; input?: Record<string, unknown> | null; name?: string; workspaceId?: string; };
export type FlowText = { text: string; };
export type Fork = { changes: ({ conflict: boolean; diff: string; fork: string; kind: string; name: string; parent: string; })[] | null; createdAt: string; createdBy: string; forkId: string; parentId: string; parentName: string; };
export type ForkCreated = { changes: Record<string, unknown>; id: string; };
export type ForkInput = { description?: string; name: string; pathPrefix?: string; };
export type ForkUpdate = { changes: Record<string, unknown>; conflicts: string[]; };
export type Freeze = { appliesTo: string; approval: { allowSelf: boolean; expiresHours: number; groups: string[] | null; passMinutes: number; roles: string[] | null; workspace: string; }; archivedAt: string | null; archivedBy: string; classes: string[] | null; createdAt: string; createdBy: string; current: { from: string; to: string; } | null; deferred: string; description: string; enabled: boolean; id: string; mode: string; next: { from: string; to: string; } | null; on: boolean; override: { allowed: boolean; maxMinutes: number; requireIncident: boolean; }; schedule: { active: boolean; cron: string; daysOfMonth: number[] | null; durationMinutes: number; endTime: string; ends: string | null; intervalDays: number; startTime: string; starts: string | null; strategy: string; timezone: string; weekdays: number[] | null; }; scope: { environments: string[] | null; everything: boolean; servers: string[] | null; stacks: string[] | null; tags: string[] | null; }; title: string; updatedAt: string; updatedBy: string; version: number; };
export type FreezeInput = { appliesTo?: string; approval?: { allowSelf?: boolean; expiresHours?: number; groups?: string[] | null; passMinutes?: number; roles?: string[] | null; workspace?: string; }; archivedAt?: string | null; archivedBy?: string; classes?: string[] | null; createdAt?: string; createdBy?: string; current?: { from?: string; to?: string; } | null; deferred?: string; description?: string; enabled?: boolean; id?: string; mode?: string; next?: { from?: string; to?: string; } | null; on?: boolean; override?: { allowed?: boolean; maxMinutes?: number; requireIncident?: boolean; }; schedule: { active?: boolean; cron?: string; daysOfMonth?: number[] | null; durationMinutes?: number; endTime?: string; ends?: string | null; intervalDays?: number; startTime?: string; starts?: string | null; strategy?: string; timezone?: string; weekdays?: number[] | null; }; scope: { environments?: string[] | null; everything?: boolean; servers?: string[] | null; stacks?: string[] | null; tags?: string[] | null; }; title: string; updatedAt?: string; updatedBy?: string; version?: number; };
export type GateDecision = { at: string; environment: string; exceptions: string[] | null; id: string; jobId: string; kind: string; outcome: string; reasons: string[] | null; subject: string; };
export type GitAccount = { address: string; hasCA: boolean; hasToken: boolean; id: string; kind: string; name: string; username: string; };
export type GitAccountInput = { address: string; ca?: string; name: string; token?: string; username?: string; };
export type GitConvert = { adopted: boolean; stackId: string; };
export type GitConvertInput = { version?: number; };
export type GitOpsAutomation = { autoApply: boolean; enabled: boolean; gitOnly: boolean; headCommit: string; id: string; inWindow: boolean; lastCheckedAt: string | null; lastJobId: string; lastJobState: string; lastRunAt: string | null; message: string; owner: string; pending: boolean; pollMinutes: number; reconcileMinutes: number; status: "idle" | "current" | "waiting" | "queued" | "error"; targetId: string; targetKind: "repository" | "sync"; targetName: string; timezone: string; version: number; windows: ({ days: string[] | null; end: string; start: string; })[] | null; };
export type GitOpsAutomationInput = { autoApply?: boolean; enabled: boolean; gitOnly?: boolean; pollMinutes?: number; reconcileMinutes?: number; timezone?: string; version: number; windows?: ({ days?: string[] | null; end?: string; start?: string; })[] | null; };
export type GitSnapshot = { commit: string; content: string; };
export type GrafanaImportInput = { constants?: Record<string, string> | null; dashboard?: unknown; dryRun?: boolean; folderId?: string; gnetId?: number; inputs?: Record<string, string> | null; keepColours?: boolean; revision?: number; };
export type GrafanaImportResult = { dashboard: { access: string; annotations: unknown; canEdit: boolean; columns: number; compact: boolean; description: string; folderId: string; id: string; keepColours: boolean; layouts: Record<string, ({ h: number; hidden: boolean; i: string; locked: boolean; w: number; x: number; y: number; })[] | null> | null; links: unknown; locked: boolean; look: unknown; name: string; owner: string; ownerId: string; position: number; provenance: unknown; provisionedFrom: string; slug: string; tags: string[] | null; template: string; time: unknown; uid: string; updatedAt: string; variables: unknown; version: number; widgets: ({ config: unknown; id: string; style: unknown; title: string; type: string; })[] | null; } | null; plan: { inputs: ({ declared: boolean; description: string; kind: string; label: string; name: string; pluginId: string; pluginName: string; type: string; usedBy: string[] | null; value: string; })[] | null; missing: string[] | null; result: { annotations: (Record<string, unknown> | null)[] | null; columns: number; description: string; draftRules: ({ conditions: unknown; datasource: unknown; execErrState: string; for: string; frequency: string; labels: Record<string, string> | null; message: string; noDataState: string; notes: string[] | null; panelId: number; targets: unknown; title: string; widgetId: string; })[] | null; keepColours: boolean; layout: ({ h: number; i: string; w: number; x: number; y: number; })[] | null; links: (Record<string, unknown> | null)[] | null; report: { asIs: number; changed: number; panels: ({ grafanaType: string; notes: string[] | null; outcome: string; panelId: number; title: string; widgetId: string; widgetType: string; })[] | null; placeholders: number; warnings: string[] | null; }; tags: string[] | null; time: { fiscalYearStartMonth: number; from: string; hidePicker: boolean; refresh: string; refreshIntervals: string[] | null; timezone: string; to: string; weekStart: string; }; title: string; uid: string; variables: (Record<string, unknown> | null)[] | null; widgets: ({ config: unknown; id: string; title: string; type: string; })[] | null; } | null; schemaVersion: number; title: string; uid: string; warnings: string[] | null; } | null; problems: string[] | null; };
export type Group = { canManage: boolean; createdAt: string; createdBy: string; description: string; everyone: boolean; externalId: string; id: string; managers: ({ id: string; username: string; })[] | null; members: number; name: string; role: string; source: string; version: number; };
export type GroupInput = { description?: string; managers?: string[] | null; name?: string; role?: string; version?: number; };
export type GroupMember = { addedAt: string; addedBy: string; source: string; status: string; userId: string; username: string; via: string; };
export type HTTPRoute = { actionId: string; auth: string; createdAt: string; description: string; enabled: boolean; files: number; flowId: string; hasSecret: boolean; id: string; kind: string; legacySignature: boolean; maxConcurrent: number; method: string; mode: string; name: string; owner: string; path: string; preprocessorId: string; rateLimit: number; rawResponse: boolean; requestArg: string; timeoutSeconds: number; updatedAt: string; version: number; workspaceId: string; };
export type HTTPRouteInput = { actionId?: string; auth?: string; description?: string; enabled?: boolean; flowId?: string; kind?: string; legacySignature?: boolean | null; maxConcurrent?: number | null; method: string; mode?: string; name: string; path: string; preprocessorId?: string; rateLimit?: number | null; rawResponse?: boolean; requestArg?: string; timeoutSeconds?: number; version?: number; workspaceId?: string; };
export type Health = { containers: number; cpus: number; memory: number; name: string; os: string; running: number; version: string; };
export type Held = { held: boolean; };
export type HostDetails = { apiVersion: string; architecture: string; cgroupDriver: string; cgroupVersion: string; containers: number; cpus: number; defaultRuntime: string; driverStatus: (string[] | null)[] | null; engine: string; engineVersion: string; hostname: string; images: number; kernel: string; loggingDriver: string; management: { available: boolean; enabled: boolean; reason: string; }; memory: number; operatingSystem: string; osType: string; plugins: { authorization: string[] | null; log: string[] | null; managed: ({ enabled: boolean; name: string; types: string[] | null; })[] | null; network: string[] | null; volume: string[] | null; }; rootDir: string; runtimes: string[] | null; securityOptions: string[] | null; status: { bootTime: string; rebootPackages: string[] | null; rebootReasons: string[] | null; rebootRequired: boolean; runningKernel: string; uptimeSeconds: number; } | null; storageDriver: string; };
export type HostFile = { content: string; modified: string; name: string; path: string; size: number; };
export type HostListing = { entries: ({ mode: string; modified: string; name: string; size: number; target: string; type: "directory" | "file" | "symlink" | "other"; })[]; path: string; truncated: boolean; };
export type HostPackagePlan = { checkedAt: string; commands: string[] | null; createdAt: string; createdBy: string; digest: string; environmentId: string; family: string; id: string; manager: string; packages: ({ available: string; current: string; name: string; repository: string; security: boolean; })[] | null; procedureId: string; reboot: string; runs: ({ createdAt: string; evidence: { bootAfter: string | null; bootBefore: string | null; gate: string; procedureJob: string; procedureState: string; rebootRequired: boolean; rebootRequiredAfter: boolean; rebooted: boolean; remaining: string[] | null; upgraded: string[] | null; verified: boolean; }; finishedAt: string | null; id: string; jobId: string; message: string; override: string; planId: string; requestedBy: string; scheduledFor: string | null; startedAt: string | null; status: string; })[] | null; stale: boolean; };
export type HostPackagePlanInput = { packages?: string[] | null; procedureId?: string; reboot?: string; };
export type HostPackageRunInput = { digest: string; override?: string; when?: string; };
export type HostPackageSettings = { nextWindow: string | null; open: boolean; rebootMinutes: number; requireWindow: boolean; version: number; windows: ({ days: number[] | null; end: string; name: string; start: string; timezone: string; })[] | null; };
export type HostPackageSettingsInput = { nextWindow?: string | null; open?: boolean; rebootMinutes: number; requireWindow?: boolean; version: number; windows?: ({ days?: number[] | null; end?: string; name?: string; start?: string; timezone?: string; })[] | null; };
export type HostSettings = { enabled: boolean; };
export type HostStatus = { bootTime: string; rebootPackages: string[] | null; rebootReasons: string[] | null; rebootRequired: boolean; runningKernel: string; uptimeSeconds: number; };
export type HostUpdateCheck = { checkedAt: string; command: string; distribution: string; error: string; evidence: string; family: string; manager: string; metadataAt: string | null; rebootReasons: string[] | null; rebootRequired: boolean; security: number; updates: ({ available: string; current: string; name: string; repository: string; security: boolean; })[] | null; };
export type ICSFeed = { url: string; };
export type ID = { id: string; };
export type IDList = { ids: string[] | null; };
export type IDResponse = { id: string; };
export type IDVersion = { id: string; version: number; };
export type ImageBuild = { args: Record<string, string> | null; branch: string; builder: string; builderId: string; builderName: string; commit: string; context: string; dockerfile: string; dockerfileContent: string; environment: string; environmentId: string; flags: string[] | null; id: string; image: string; labels: Record<string, string> | null; lastBuiltAt: string | null; lastCommit: string; lastImages: string[] | null; name: string; number: number; preBuild: string; push: boolean; repository: string; repositoryId: string; secretNames: string[] | null; secrets: Record<string, string> | null; source: string; tags: string[] | null; version: number; };
export type ImageBuildInput = { args?: Record<string, unknown>; branch?: string; builder?: string; builderId?: string; commit?: string; context?: string; dockerfile?: string; dockerfileContent?: string; environmentId?: string; flags?: string[]; image: string; labels?: Record<string, unknown>; name: string; preBuild?: string; push?: boolean; repositoryId?: string; secrets?: Record<string, unknown>; source: string; tags?: string[]; version?: number; };
export type ImageLayer = { comment: string; created: string; createdBy: string; id: string; size: number; tags: string[] | null; };
export type ImagePrune = { all?: boolean; };
export type ImagePull = { image: string; };
export type ImageRemoval = { force?: boolean; tag?: string; };
export type ImageRemovalResult = { Deleted: string; Untagged: string; };
export type ImageUpdate = { imageId: string; message: string; remote: string; status: "current" | "available" | "local" | "error"; tag: string; };
export type ImageUpdateApply = { environmentId?: string; kind: string; target: string; };
export type ImageUpdateCheck = { apply?: boolean; environmentId?: string; };
export type ImageUpdateDecision = { at: string; containers: ({ dataMounts: number; health: string; image: string; imageId: string; name: string; running: boolean; })[] | null; decidedAt: string | null; decidedBy: string; decision: string; environment: string; environmentId: string; id: string; jobId: string; kind: string; name: string; note: string; reason: string; target: string; };
export type ImageUpdateDecisionInput = { decision: string; note?: string; };
export type ImageUpdatePolicyInput = { environmentId?: string; excluded?: string[]; fullStack?: boolean; kind: string; target: string; };
export type ImageUpdateSettings = { enabled: boolean; healthSeconds: number; intervalMinutes: number; lastRun: string | null; nextRun: string; notify: boolean; version: number; };
export type ImageUpdateSettingsInput = { clearNotify?: boolean; enabled?: boolean; healthSeconds?: number; intervalMinutes: number; notifyUrl?: string; version: number; };
export type ImageUpdates = { decisions: ({ at: string; containers: ({ dataMounts: number; health: string; image: string; imageId: string; name: string; running: boolean; })[] | null; decidedAt: string | null; decidedBy: string; decision: string; environment: string; environmentId: string; id: string; jobId: string; kind: string; name: string; note: string; reason: string; target: string; })[] | null; events: ({ at: string; environment: string; environmentId: string; image: string; jobId: string; kind: string; message: string; outcome: string; target: string; })[] | null; images: ({ availableSince: string | null; checkedAt: string; containers: string[] | null; environment: string; environmentId: string; image: string; message: string; outdated: string[] | null; pinning: { kind: string; pinned: string; risk: string; }; remoteDigest: string; state: string; targets: ({ id: string; kind: string; name: string; })[] | null; })[] | null; policies: ({ environment: string; environmentId: string; excluded: string[] | null; fullStack: boolean; id: string; kind: string; owner: string; target: string; targetName: string; })[] | null; risky: number; settings: { enabled: boolean; healthSeconds: number; intervalMinutes: number; lastRun: string | null; nextRun: string; notify: boolean; version: number; }; };
export type Import = { address: string; appliedAt: string | null; createdAt: string; createdBy: string; id: string; items: ({ detail: string; key: string; kind: string; name: string; notes: string[] | null; result: { id: string; message: string; status: string; } | null; selected: boolean; server: string; status: string; })[] | null; jobId: string; notes: string[] | null; servers: ({ connection: string; environment: string; environmentId: string; kind: string; name: string; tags: string[] | null; })[] | null; source: "komodo" | "portainer"; title: string; version: number; };
export type ImportApply = { deploy?: boolean; items: string[] | null; version: number; };
export type ImportMapping = { servers: Record<string, string> | null; version: number; };
export type ImportSource = { address?: string; files?: ({ content?: string; name?: string; })[] | null; key?: string; secret?: string; source: "komodo" | "portainer"; token?: string; };
export type ImportSummary = { address: string; appliedAt: string | null; createdAt: string; createdBy: string; id: string; items: number; source: "komodo" | "portainer"; };
export type Inbox = { items: ({ alertId: number; createdAt: string; environment: string; event: string; id: number; level: string; message: string; readAt: string | null; title: string; type: string; })[] | null; unread: number; };
export type InboxSettings = { minLevel: string; types?: string[] | null; };
export type Incident = { acknowledgedAt: string | null; acknowledgedBy: string; can: string[] | null; commander: string; createdBy: string; dedupKey: string; escalationPolicy: string; escalationPolicyId: string; escalationRound: number; escalationStep: number; id: string; integrationId: string; lastSignalAt: string; mergedInto: string; mitigatedAt: string | null; nextEscalationAt: string | null; number: number; pages: { failed: number; pending: number; sent: number; } | null; resolveReason: string; resolvedAt: string | null; resolvedBy: string; resources: ({ assetId: string; environmentId: string; id: string; kind: string; name: string; })[] | null; responders: ({ acknowledgedAt: string | null; addedAt: string; addedBy: string; role: string; userId: string; username: string; })[] | null; ruleId: string; runbooks: ({ alertTypes: string[] | null; assetId: string; id: string; kind: string; position: number; refId: string; title: string; url: string; })[] | null; severity: number; signalCount: number; source: string; state: string; suggestedRunbooks: unknown; summary: string; suppressed: string; title: string; triggeredAt: string; updatedAt: string; urgency: string; version: number; workspaceId: string; };
export type IncidentAssetSettings = { assetId?: string; defaultSeverity?: number; escalationPolicyId?: string; runbooks?: ({ alertTypes?: string[] | null; assetId?: string; id?: string; kind?: string; position?: number; refId?: string; title?: string; url?: string; })[] | null; updatedAt?: string; version?: number; };
export type IncidentContext = { impact: unknown; incident: { acknowledgedAt: string | null; acknowledgedBy: string; can: string[] | null; commander: string; createdBy: string; dedupKey: string; escalationPolicy: string; escalationPolicyId: string; escalationRound: number; escalationStep: number; id: string; integrationId: string; lastSignalAt: string; mergedInto: string; mitigatedAt: string | null; nextEscalationAt: string | null; number: number; pages: { failed: number; pending: number; sent: number; } | null; resolveReason: string; resolvedAt: string | null; resolvedBy: string; resources: ({ assetId: string; environmentId: string; id: string; kind: string; name: string; })[] | null; responders: ({ acknowledgedAt: string | null; addedAt: string; addedBy: string; role: string; userId: string; username: string; })[] | null; ruleId: string; runbooks: ({ alertTypes: string[] | null; assetId: string; id: string; kind: string; position: number; refId: string; title: string; url: string; })[] | null; severity: number; signalCount: number; source: string; state: string; suggestedRunbooks: unknown; summary: string; suppressed: string; title: string; triggeredAt: string; updatedAt: string; urgency: string; version: number; workspaceId: string; } | null; onCall: ({ delayMinutes: number; people: ({ id: string; name: string; schedule: string; until: string | null; })[] | null; position: number; problems: string[] | null; })[] | null; proposals: ({ approvalId: string; arguments: unknown; createdAt: string; decidedAt: string | null; decidedBy: string; expiresAt: string; id: string; incidentId: string; jobId: string; kind: string; proposedBy: string; rationale: string; result: string; state: string; target: unknown; })[] | null; runbooks: ({ alertTypes: string[] | null; assetId: string; id: string; kind: string; position: number; refId: string; title: string; url: string; })[] | null; signals: ({ alertId: number; details: Record<string, string> | null; level: string; message: string; resolvedAt: string | null; startedAt: string; title: string; type: string; })[] | null; similar: ({ number: number; resolvedAt: string | null; reviewSummary: string; title: string; })[] | null; timeline: ({ actor: string; at: string; data: Record<string, unknown> | null; event: { actorId: string; actorKind: string; actorName: string; at: string; body: string; data: Record<string, unknown> | null; deleted: boolean; editedAt: string | null; id: number; kind: string; pinned: boolean; } | null; kind: string; link: string; outcome: string; source: string; title: string; })[] | null; };
export type IncidentEvent = { actorId: string; actorKind: string; actorName: string; at: string; body: string; data: Record<string, unknown> | null; deleted: boolean; editedAt: string | null; id: number; kind: string; pinned: boolean; };
export type IncidentInput = { assetIds?: string[] | null; escalationPolicyId?: string; resources?: ({ assetId?: string; environmentId?: string; id?: string; kind?: string; name?: string; })[] | null; responders?: ({ page?: boolean; role?: string; userId?: string; })[] | null; severity: number; summary?: string; title: string; };
export type IncidentIntegration = { assetId?: string; defaultSeverity?: number; enabled?: boolean; endpoint?: string; escalationPolicyId?: string; eventsTotal?: number; format: string; id?: string; lastError?: string; lastEventAt?: string | null; name: string; tokenHint?: string; version?: number; };
export type IncidentIntegrationCreated = { assetId: string; defaultSeverity: number; enabled: boolean; endpoint: string; escalationPolicyId: string; eventsTotal: number; format: string; id: string; lastError: string; lastEventAt: string | null; name: string; token: string; tokenHint: string; version: number; };
export type IncidentPage = { items: ({ acknowledgedAt: string | null; acknowledgedBy: string; can: string[] | null; commander: string; createdBy: string; dedupKey: string; escalationPolicy: string; escalationPolicyId: string; escalationRound: number; escalationStep: number; id: string; integrationId: string; lastSignalAt: string; mergedInto: string; mitigatedAt: string | null; nextEscalationAt: string | null; number: number; pages: { failed: number; pending: number; sent: number; } | null; resolveReason: string; resolvedAt: string | null; resolvedBy: string; resources: ({ assetId: string; environmentId: string; id: string; kind: string; name: string; })[] | null; responders: ({ acknowledgedAt: string | null; addedAt: string; addedBy: string; role: string; userId: string; username: string; })[] | null; ruleId: string; runbooks: ({ alertTypes: string[] | null; assetId: string; id: string; kind: string; position: number; refId: string; title: string; url: string; })[] | null; severity: number; signalCount: number; source: string; state: string; suggestedRunbooks: unknown; summary: string; suppressed: string; title: string; triggeredAt: string; updatedAt: string; urgency: string; version: number; workspaceId: string; } | null)[] | null; next: number; };
export type IncidentPageDelivery = { alerter: string; attempts: number; due: string; error: string; event: string; hint: string; id: number; kind: string; provider: string; round: number; sentAt: string | null; state: string; step: number; username: string; };
export type IncidentPatch = { assetIds?: string[] | null; escalationPolicyId?: string | null; severity?: number | null; summary?: string | null; title?: string | null; urgency?: string | null; version: number; };
export type IncidentProposal = { approvalId: string; arguments: unknown; createdAt: string; decidedAt: string | null; decidedBy: string; expiresAt: string; id: string; incidentId: string; jobId: string; kind: string; proposedBy: string; rationale: string; result: string; state: string; target: unknown; };
export type IncidentReport = { from: string; groups: ({ ackWithin5Minutes: number; count: number; key: string; medianTta: number; medianTtr: number; mtta: number; mttm: number; mttr: number; p90Tta: number; p90Ttr: number; })[] | null; people: ({ offHours: number; pages: number; username: string; })[] | null; to: string; total: { ackWithin5Minutes: number; count: number; key: string; medianTta: number; medianTtr: number; mtta: number; mttm: number; mttr: number; p90Tta: number; p90Ttr: number; }; };
export type IncidentReview = { dueAt?: string | null; incidentId?: string; owner?: string; ownerId?: string; pinned?: ({ actorId?: string; actorKind?: string; actorName?: string; at?: string; body?: string; data?: Record<string, unknown> | null; deleted?: boolean; editedAt?: string | null; id?: number; kind?: string; pinned?: boolean; })[] | null; publishedAt?: string | null; publishedBy?: string; sections?: Record<string, string> | null; state?: string; statusPageIncidentId?: string; updatedAt?: string; version?: number; };
export type IncidentRule = { action: string; assetId?: string; autoResolve?: boolean; builtin?: string; conditions?: { assets?: string[] | null; detailEquals?: Record<string, string> | null; environments?: string[] | null; fixAvailable?: boolean | null; folders?: string[] | null; integrations?: string[] | null; items?: string[] | null; kev?: boolean | null; labelMatchers?: ({ label?: string; op?: string; value?: string; })[] | null; minCvss?: number; minLevel?: string; minSeverity?: number; monitorTags?: string[] | null; monitors?: string[] | null; owners?: string[] | null; projects?: string[] | null; sourceMatches?: string[] | null; stacks?: string[] | null; stages?: string[] | null; tags?: string[] | null; types?: string[] | null; workspace?: string; }; enabled?: boolean; escalationPolicyId?: string; groupKey?: string; groupMinutes?: number | null; id?: string; name: string; position?: number; severity?: number; source: string; stop?: boolean; title?: string; updatedAt?: string; version?: number; };
export type IncidentSettings = { groupMinutes?: number; linkHours?: number; privateHosts?: string[] | null; reopenMinutes?: number; retentionDays?: number; timelineAuditDetails?: boolean; updatedAt?: string; version?: number; };
export type IncidentTestResult = { codeSent: boolean; message: string; ok: boolean; };
export type IncidentTransition = { message?: string; };
export type InfrastructureOverview = { counts: { critical: number; failedDeployments: number; firing: number; imageUpdates: number; offline: number; online: number; servers: number; warnings: number; }; generatedAt: string; intervalSeconds: number; items: ({ at: string; category: string; detail: string; environment: string; environmentId: string; id: string; incident: { number: number; state: string; title: string; } | null; jobId: string; level: string; page: string; resourceId: string; resourceKind: string; resourceName: string; source: string; title: string; })[] | null; liveSeconds: number; servers: ({ agent: { approved: boolean; lastSeen: string; mode: string; online: boolean; revoked: boolean; } | null; alerts: ({ environment: string; environmentId: string; id: number; level: string; resolvedAt: string | null; resource: string; startedAt: string; threshold: number; value: number; })[] | null; environmentId: string; kind: string; lastAttempt: string | null; lastError: string; latest: { at: string; cpu: number; diskTotal: number; diskUsed: number; disks: ({ device: string; fsType: string; mount: string; total: number; used: number; })[] | null; memoryTotal: number; memoryUsed: number; } | null; name: string; supported: boolean; tags: string[] | null; thresholds: { cpuCritical: number; cpuWarning: number; diskCritical: number; diskWarning: number; memoryCritical: number; memoryWarning: number; }; })[] | null; unavailable: string[] | null; };
export type InstanceConfig = { document: string; };
export type InstanceConfigInput = { document: string; prune?: boolean; };
export type InstanceConfigPlan = { applied: boolean; changes: ({ action: string; error: string; fields: ({ field: string; from: unknown; to: unknown; })[] | null; name: string; section: string; })[] | null; problems: string[] | null; };
export type InstanceHealth = { alerts: ({ acknowledged: boolean; acknowledgedBy: string[] | null; id: number; level: string; message: string; startedAt: string; title: string; })[] | null; checkedAt: string | null; checks: ({ action: string; detail: string; key: string; level: string; ok: boolean; since: string | null; title: string; })[] | null; };
export type InstanceWorkspaces = { defaults: { color: string; members: ({ role: string; userId: string; username: string; })[] | null; trashDays: number; version: number; }; superAdmin: boolean; workspaces: ({ admins: number; color: string; default: boolean; id: string; items: number; members: number; name: string; trashDays: number; version: number; })[] | null; };
export type InstanceWorkspacesChange = { addMembers?: ({ role?: string; userId?: string; username?: string; })[] | null; color?: string | null; ids?: string[] | null; removeMembers?: string[] | null; trashDays?: number | null; };
export type InstanceWorkspacesChanged = { changed: number; instance: { defaults: { color: string; members: ({ role: string; userId: string; username: string; })[] | null; trashDays: number; version: number; }; superAdmin: boolean; workspaces: ({ admins: number; color: string; default: boolean; id: string; items: number; members: number; name: string; trashDays: number; version: number; })[] | null; }; };
export type IntelFile = string;
export type IntelLoaded = { loaded: string; };
export type InventoryAsset = { atRisk: boolean; attributes: { assetTag: string; cost: number | null; criticality: number; currency: string; description: string; discovered: Record<string, string> | null; endOfLife: string; lifecycle: string; links: ({ title: string; url: string; })[] | null; location: string; manufacturer: string; model: string; notes: string; orderRef: string; overrides: string[] | null; ownerGroup: string; ownerUser: string; projectId: string; purchaseDate: string; rack: string; rackUnit: number; serial: string; site: string; stage: string; supplier: string; supportEnd: string; tags: string[] | null; updatedAt: string | null; updatedBy: string; version: number; warrantyEnd: string; }; canEdit: boolean; criticality: number; criticalityFrom: { id: string; name: string; } | null; description: string; effectiveCriticality: number; facets: ({ facts: Record<string, unknown> | null; id: string; key: string; kind: string; name: string; source: string; })[] | null; facts: Record<string, unknown> | null; findings: { critical: number; drift: number; high: number; low: number; medium: number; } | null; firstSeen: string; health: string; healthDetail: { atRisk: boolean; id: string; reasons: ({ level: string; signal: string; text: string; })[] | null; state: string; unprotected: boolean; unwatched: boolean; }; id: string; identifiers: ({ scheme: string; strength: number; trusted: boolean; value: string; })[] | null; incidents: ({ id: string; number: string; severity: string; title: string; })[] | null; key: string; kind: string; lastSeen: string; links: ({ title: string; url: string; })[] | null; location: string; name: string; owner: { id: string; name: string; } | null; project: { id: string; name: string; } | null; source: string; stage: string; state: string; tags: string[] | null; workspace: { id: string; name: string; } | null; };
export type InventoryAttributes = { assetTag?: string; cost?: number | null; criticality?: number; currency?: string; description?: string; discovered?: Record<string, string> | null; endOfLife?: string; lifecycle?: string; links?: ({ title?: string; url?: string; })[] | null; location?: string; manufacturer?: string; model?: string; notes?: string; orderRef?: string; overrides?: string[] | null; ownerGroup?: string; ownerUser?: string; projectId?: string; purchaseDate?: string; rack?: string; rackUnit?: number; serial?: string; site?: string; stage?: string; supplier?: string; supportEnd?: string; tags?: string[] | null; updatedAt?: string | null; updatedBy?: string; version?: number; warrantyEnd?: string; };
export type InventoryBackstage = { repositories?: ({ entities?: number; errors?: string[] | null; paths?: string[] | null; repositoryId?: string; })[] | null; };
export type InventoryBulkInput = { addTags?: string[] | null; criticality?: number | null; ids?: string[] | null; ownerGroup?: string | null; projectId?: string | null; removeTags?: string[] | null; stage?: string | null; };
export type InventoryBulkResult = { changed: number; refused: Record<string, string> | null; };
export type InventoryChange = { actor: string; actorKind: string; assetId: string; assetName: string; at: string; change: string; diff: unknown; id: number; };
export type InventoryDecision = { decision?: string; reason?: string; };
export type InventoryEdge = { confidence: number; createdBy: string; evidence: Record<string, unknown> | null; firstSeen: string; from: string; id: string; label: string; lastSeen: string; origin: string; reason: string; source: string; state: string; to: string; type: string; via: string; };
export type InventoryEdgeInput = { from?: string; reason?: string; to?: string; type?: string; via?: string; };
export type InventoryExport = string;
export type InventoryGraph = { edges: ({ confidence: number; createdBy: string; evidence: Record<string, unknown> | null; firstSeen: string; from: string; id: string; label: string; lastSeen: string; origin: string; reason: string; source: string; state: string; to: string; type: string; via: string; })[] | null; focus: string; groupEdges: ({ count: number; from: string; to: string; })[] | null; grouped: boolean; groups: ({ count: number; expanded: boolean; health: Record<string, number> | null; id: string; label: string; })[] | null; nodes: ({ atRisk: boolean; changed: string | null; criticality: number; effectiveCriticality: number; facets: number; findings: number; group: string; health: string; id: string; incidents: number; key: string; kind: string; location: string; name: string; owner: { id: string; name: string; } | null; project: { id: string; name: string; } | null; stage: string; unprotected: boolean; unwatched: boolean; })[] | null; truncated: boolean; };
export type InventoryHealth = { atRisk: boolean; id: string; reasons: ({ level: string; signal: string; text: string; })[] | null; state: string; unprotected: boolean; unwatched: boolean; };
export type InventoryImpact = { atRisk: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; down: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; hidden: number; highestCriticality: number; incidents: ({ id: string; number: string; severity: string; title: string; })[] | null; incomplete: boolean; interrupted: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; maintenance: string[] | null; onCall: string[] | null; operation: string; owners: ({ id: string; name: string; })[] | null; policy: { requireReason: boolean; typedConfirmation: boolean; }; provisionedBy: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; recentChanges: ({ actor: string; actorKind: string; assetId: string; assetName: string; at: string; change: string; diff: unknown; id: number; })[] | null; reduced: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; targets: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; unprotected: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; willAlert: ({ criticality: number; id: string; key: string; kind: string; name: string; why: string; })[] | null; };
export type InventoryImpactInput = { operation?: string; route?: { method?: string; path?: string; } | null; targets?: string[] | null; };
export type InventoryImportInput = { csv?: string; dryRun?: boolean; };
export type InventoryImportResult = { created: number; dryRun: boolean; errors: ({ message: string; row: number; })[] | null; updated: number; };
export type InventoryKinds = { edgeTypes: string[] | null; kinds: ({ category: string; facts: ({ key: string; label: string; tracked: boolean; })[] | null; hardware: boolean; hidden: boolean; icon: string; kind: string; label: string; manual: boolean; plugin: string; })[] | null; };
export type InventoryManualInput = { attributes?: { assetTag?: string; cost?: number | null; criticality?: number; currency?: string; description?: string; discovered?: Record<string, string> | null; endOfLife?: string; lifecycle?: string; links?: ({ title?: string; url?: string; })[] | null; location?: string; manufacturer?: string; model?: string; notes?: string; orderRef?: string; overrides?: string[] | null; ownerGroup?: string; ownerUser?: string; projectId?: string; purchaseDate?: string; rack?: string; rackUnit?: number; serial?: string; site?: string; stage?: string; supplier?: string; supportEnd?: string; tags?: string[] | null; updatedAt?: string | null; updatedBy?: string; version?: number; warrantyEnd?: string; }; kind?: string; name?: string; };
export type InventoryMatch = { a: { id: string; name: string; }; aKind: string; b: { id: string; name: string; }; bKind: string; conflict: boolean; createdAt: string; decidedBy: string; id: string; identifiers: (Record<string, string> | null)[] | null; state: string; };
export type InventoryNoteInput = { kind?: string; text?: string; };
export type InventoryPage = { attention: { conflicts: number; matches: number; noOwner: number; staleEdges: number; suggestedEdges: number; unprotected: number; unwatched: number; warrantyEnding: number; }; groups: ({ count: number; health: Record<string, number> | null; key: string; label: string; })[] | null; items: ({ atRisk: boolean; criticality: number; effectiveCriticality: number; facets: number; health: string; id: string; key: string; kind: string; location: string; name: string; owner: { id: string; name: string; } | null; project: { id: string; name: string; } | null; source: string; stage: string; state: string; tags: string[] | null; })[] | null; kinds: Record<string, number> | null; limit: number; offset: number; total: number; };
export type InventoryProject = { assets: number; createdAt: string; createdBy: string; description: string; id: string; name: string; ownerGroup: string; };
export type InventoryProjectInput = { description?: string; name?: string; ownerGroup?: string; };
export type InventoryRelationships = { asset: string; edges: ({ confidence: number; createdBy: string; evidence: Record<string, unknown> | null; firstSeen: string; from: string; id: string; label: string; lastSeen: string; origin: string; reason: string; source: string; state: string; to: string; type: string; via: string; })[] | null; nodes: ({ atRisk: boolean; changed: string | null; criticality: number; effectiveCriticality: number; facets: number; findings: number; group: string; health: string; id: string; incidents: number; key: string; kind: string; location: string; name: string; owner: { id: string; name: string; } | null; project: { id: string; name: string; } | null; stage: string; unprotected: boolean; unwatched: boolean; })[] | null; truncated: boolean; };
export type InventorySettings = { collectSeconds?: number; dnsEnrichment?: boolean; impactPolicy?: { blockUnattended?: boolean; requireReason?: boolean; typedConfirmation?: number; }; inference?: boolean; networkInference?: boolean; requireOwnerFor?: number; warrantyAlertDays?: number[] | null; };
export type InventorySource = { assets: number; durationMs: number; edges: number; error: string; lastFinished: string | null; lastStarted: string | null; source: string; unreachable: string[] | null; };
export type InventorySplitInput = { facets?: string[] | null; };
export type InventoryTimelineEntry = { at: string; detail: unknown; kind: string; level: string; title: string; };
export type InventoryView = { canEdit: boolean; createdBy: string; id: string; kind: string; name: string; ownerId: string; ownerKind: string; positions: unknown; query: unknown; updatedAt: string; version: number; };
export type InventoryViewInput = { kind?: string; name?: string; ownerId?: string; ownerKind?: string; positions?: unknown; query?: unknown; version?: number; };
export type Invitation = { acceptedAt: string | null; acceptedBy: string; accountDays: number; createdAt: string; createdBy: string; email: string; expiresAt: string; id: string; note: string; provider: string; providerId: string; revokedAt: string | null; role: string; state: string; workspaces: ({ id: string; role: string; })[] | null; };
export type InvitationInput = { accountDays?: number; days: number; email?: string; note?: string; providerId?: string; role: string; workspaces?: ({ id?: string; role?: string; })[] | null; };
export type InvitationOffer = { accountDays: number; expiresAt: string; note: string; provider: string; providerId: string; role: string; workspaces: number; };
export type InvitationStart = { providerId?: string; };
export type ItemDiff = { diff: string; from: Record<string, unknown>; to: Record<string, unknown>; };
export type ItemVersion = { author: string; createdAt: string; hash: string; id: string; item: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; itemId: string; kind: string; message: string; name: string; number: number; secret: boolean; value: string | null; workspaceId: string | null; };
export type JWTIssuer = { algorithms?: string[] | null; audience?: string; createdBy?: string; enabled?: boolean; exchangeMinutes?: number; id?: string; issuer?: string; jwksUrl?: string; keys?: string; kind?: string; lastError?: string; lastUsed?: string | null; maxMinutes?: number; name?: string; rules?: ({ allowPullRequests?: boolean; conditions?: ({ claim?: string; op?: string; values?: string[] | null; })[] | null; environments?: string[] | null; namespaceId?: string; projectId?: string; refs?: string[] | null; repository?: string; repositoryId?: string; repositoryOwnerId?: string; requireProtectedRef?: boolean; role?: string; serviceAccount?: string; serviceAccountId?: string; subject?: string; })[] | null; version?: number; };
export type Job = { actor: string; cancelRequested: boolean; createdAt: string; finishedAt: string | null; id: string; interrupted: boolean; kind: string; label: string; output: string; parentId: string; peakMemory: number | null; priority: number; progress: { data: Record<string, unknown> | null; events: number; message: string; percent: number | null; } | null; remote: boolean; resolution: string; resolvedAt: string | null; resolvedBy: string; resource: string; runAfter: string | null; scrubbed: boolean; sequence: number; stageIndex: number | null; startedAt: string | null; state: "pending" | "running" | "succeeded" | "failed" | "cancelled"; tag: string; waiting: { code: string; link: string; linkLabel: string; reason: string; } | null; };
export type JobDetails = { actor: string; cancelRequested: boolean; createdAt: string; finishedAt: string | null; id: string; inputs: unknown; interrupted: boolean; kind: string; label: string; output: string; parentId: string; peakMemory: number | null; priority: number; progress: { data: Record<string, unknown> | null; events: number; message: string; percent: number | null; } | null; remote: boolean; resolution: string; resolvedAt: string | null; resolvedBy: string; resource: string; result: unknown; runAfter: string | null; scrubbed: boolean; sequence: number; stageIndex: number | null; startedAt: string | null; state: string; tag: string; waiting: { code: string; link: string; linkLabel: string; reason: string; } | null; };
export type JobDispatcher = { action: string; error: string; heartbeat: string | null; holder: string; leader: boolean; ok: boolean; problem: string; repaired: number; restarts: number; running: number; since: string; state: string; stuck: ({ holding: boolean; id: string; label: string; since: string; })[] | null; };
export type JobPage = { items: Job[]; nextCursor: number; searched: number; };
export type JobResolve = { note?: string; resolved?: boolean; };
export type JobSettings = { concurrency?: number; coreTags?: string[] | null; paused?: boolean; problemRetentionDays?: number | null; retentionDays?: number; timeoutMinutes?: number; };
export type JobSummary = { day: { cancelled: number; failed: number; p95Seconds: number | null; succeeded: number; successRate: number | null; }; dispatcher: { action: string; error: string; heartbeat: string | null; holder: string; leader: boolean; ok: boolean; problem: string; repaired: number; restarts: number; running: number; since: string; state: string; stuck: ({ holding: boolean; id: string; label: string; since: string; })[] | null; }; kinds: string[] | null; oldestPendingAt: string | null; paused: boolean; pending: number; people: string[] | null; running: number; slots: { busy: number; stuck: number; total: number; }; tags: string[] | null; unresolved: number; waiting: Record<string, { code: string; link: string; linkLabel: string; reason: string; }> | null; };
export type KubeContext = { auth: string; cluster: string; current: boolean; name: string; namespace: string; problem: string; server: string; user: string; };
export type KubeconfigImport = { context?: string; kubeconfig: string; name?: string; tags?: string[]; };
export type KubeconfigInput = { kubeconfig: string; };
export type KubernetesAPIObject = Record<string, unknown>;
export type KubernetesAccess = { entries: ({ createdAt: string; createdBy: string; expiresAt: string | null; id: string; name: string; namespaces: string[] | null; principal: string; role: string; })[] | null; me: { admin: boolean; cluster: string[] | null; grants: ({ namespaces: string[] | null; role: string; source: string; })[] | null; namespaces: Record<string, string[] | null> | null; role: string; }; roles: ({ name: string; verbs: string[] | null; })[] | null; settings: { bindings: boolean; blockLatest: boolean; blockLoadBalancers: boolean; blockNodePorts: boolean; codeOnly: { admins: boolean; editor: boolean; enabled: boolean; namespaces: string[] | null; templates: boolean; urls: boolean; }; defaultNamespaceAdminOnly: boolean; ingressAdminOnly: boolean; ingressClasses: string[] | null; ingressNamespaces: Record<string, string[] | null> | null; overcommitLimit: number; podSecurity: string; registries: string[] | null; requireLimits: boolean; restricted: boolean; showSecrets: boolean; storageClasses: Record<string, { accessModes: string[] | null; capacity: string; disabled: boolean; maxSize: string; }> | null; updatedAt: string | null; version: number; }; };
export type KubernetesAccessEntry = { expiresAt?: string | null; namespaces?: string[] | null; principal: string; role: string; };
export type KubernetesAccessResult = { id: string; ok: boolean; problem: string; };
export type KubernetesAppDetail = { created: string; desired: number; detail: { events: ({ count: number; last: string; message: string; reason: string; type: string; })[] | null; jobs: ({ active: number; app: string; available: number; created: string; desired: number; failed: number; images: string[] | null; kind: string; lastRun: string | null; lastSuccess: string | null; manager: string; name: string; namespace: string; owner: string; problems: string[] | null; ready: number; revision: string; schedule: string; selector: Record<string, string> | null; stack: string; state: string; succeeded: number; suspended: boolean; updated: number; })[] | null; pods: ({ created: string; name: string; node: string; owner: string; phase: string; ready: string; reason: string; restarts: number; })[] | null; workload: { active: number; app: string; available: number; created: string; desired: number; failed: number; images: string[] | null; kind: string; lastRun: string | null; lastSuccess: string | null; manager: string; name: string; namespace: string; owner: string; problems: string[] | null; ready: number; revision: string; schedule: string; selector: Record<string, string> | null; stack: string; state: string; succeeded: number; suspended: boolean; updated: number; }; }; editable: boolean; hooks: ({ action: string; anyImage: boolean; createdAt: string; createdBy: string; id: string; lastResult: string; lastUsedAt: string | null; path: string; })[] | null; images: string[] | null; kind: string; manager: string; name: string; namespace: string; objects: ({ kind: string; name: string; })[] | null; ready: number; services: string[] | null; spec: { args: string[] | null; command: string[] | null; env: ({ from: string; key: string; name: string; source: string; value: string; })[] | null; envFrom: ({ from: string; prefix: string; source: string; })[] | null; expose: string; health: { path: string; port: number; } | null; image: string; ingress: { class: string; host: string; path: string; tls: boolean; tlsSecret: string; } | null; kind: string; labels: Record<string, string> | null; name: string; ports: ({ name: string; port: number; protocol: string; })[] | null; pullSecret: string; replicas: number; resources: { limitCpu: string; limitMemory: string; requestCpu: string; requestMemory: string; }; stack: string; volumes: ({ accessMode: string; keys: string[] | null; mountPath: string; name: string; readOnly: boolean; size: string; source: string; storageClass: string; type: string; })[] | null; } | null; stack: string; state: string; status: string; urls: string[] | null; };
export type KubernetesAppInput = { dryRun?: boolean; spec: { args?: string[] | null; command?: string[] | null; env?: ({ from?: string; key?: string; name?: string; source?: string; value?: string; })[] | null; envFrom?: ({ from?: string; prefix?: string; source?: string; })[] | null; expose?: string; health?: { path?: string; port?: number; } | null; image?: string; ingress?: { class?: string; host?: string; path?: string; tls?: boolean; tlsSecret?: string; } | null; kind?: string; labels?: Record<string, string> | null; name?: string; ports?: ({ name?: string; port?: number; protocol?: string; })[] | null; pullSecret?: string; replicas?: number; resources?: { limitCpu?: string; limitMemory?: string; requestCpu?: string; requestMemory?: string; }; stack?: string; volumes?: ({ accessMode?: string; keys?: string[] | null; mountPath?: string; name?: string; readOnly?: boolean; size?: string; source?: string; storageClass?: string; type?: string; })[] | null; }; };
export type KubernetesAppRemoved = { kept: ({ kind: string; name: string; })[]; removed: ({ kind: string; name: string; })[]; };
export type KubernetesAppResult = { changes: ({ action: string; after: string; before: string; kind: string; name: string; namespace: string; })[] | null; dryRun: boolean; kept: ({ kind: string; name: string; })[] | null; removed: ({ kind: string; name: string; })[] | null; };
export type KubernetesApplication = { created: string; desired: number; editable: boolean; images: string[] | null; kind: string; manager: string; name: string; namespace: string; ready: number; services: string[] | null; stack: string; state: string; status: string; urls: string[] | null; };
export type KubernetesApplyInput = { dryRun?: boolean; namespace?: string; url?: string; yaml: string; };
export type KubernetesApplyResult = { changes: ({ action: string; after: string; before: string; kind: string; name: string; namespace: string; })[] | null; dryRun: boolean; };
export type KubernetesAttachInput = { as: string; container?: string; keys?: Record<string, string> | null; mountPath?: string; name: string; override?: boolean; prefix?: string; source: string; };
export type KubernetesBindingPlan = { bindings: (Record<string, unknown> | null)[] | null; clusterRoles: (Record<string, unknown> | null)[] | null; stale: string[] | null; };
export type KubernetesChartInfo = { readme: string; values: string; };
export type KubernetesChartSearch = { charts: ({ appVersion: string; created: string; deprecated: boolean; description: string; icon: string; name: string; repository: string; version: string; })[]; problems: string[]; };
export type KubernetesChartVersion = { appVersion: string; created: string; deprecated: boolean; description: string; icon: string; name: string; repository: string; version: string; };
export type KubernetesClaimInput = { accessModes?: string[] | null; name: string; size: string; storageClass?: string; volumeMode?: string; };
export type KubernetesClaimSize = { size: string; };
export type KubernetesCloudImport = { auth: { accessKeyId?: string; clientId?: string; clientSecret?: string; cluster?: string; location?: string; project?: string; provider?: string; region?: string; resourceGroup?: string; secretAccessKey?: string; serviceAccountJson?: string; subscriptionId?: string; tenantId?: string; }; name: string; tags?: string[] | null; };
export type KubernetesConfig = { created: string; immutable: boolean; keys: string[] | null; manager: string; name: string; namespace: string; size: number; type: string; };
export type KubernetesConfigCreated = { name: string; };
export type KubernetesConfigDetail = { binary: string[] | null; canEdit: boolean; canReveal: boolean; created: string; data: Record<string, string> | null; hidden: boolean; immutable: boolean; labels: Record<string, string> | null; manager: string; name: string; namespace: string; resourceVersion: string; type: string; usedBy: ({ how: string; kind: string; name: string; })[] | null; yaml: string; };
export type KubernetesConfigInput = { data?: Record<string, string> | null; immutable?: boolean; labels?: Record<string, string> | null; name: string; registry?: { email?: string; password?: string; server?: string; username?: string; } | null; tls?: { certificate?: string; key?: string; } | null; type?: string; };
export type KubernetesConfigUpdate = { labels?: Record<string, string> | null; remove?: string[] | null; resourceVersion?: string; set?: Record<string, string> | null; };
export type KubernetesDrain = { blocked: ({ pod: string; reason: string; })[] | null; evicted: string[] | null; skipped: ({ pod: string; reason: string; })[] | null; };
export type KubernetesDrift = { checked: string; cluster: ({ kind: string; name: string; reason: string; })[] | null; inSync: boolean; newer: string; source: ({ kind: string; name: string; reason: string; })[] | null; };
export type KubernetesExecInput = { cols?: number; container?: string; rows?: number; shell?: string; };
export type KubernetesExecTicket = { expires: string; id: string; path: string; };
export type KubernetesForm = { ingress: { annotations: Record<string, string> | null; class: string; labels: Record<string, string> | null; name: string; rules: ({ host: string; path: string; pathType: string; port: string; service: string; })[] | null; tls: ({ hosts: string[] | null; secret: string; })[] | null; }; manager: string; service: { externalName: string; labels: Record<string, string> | null; name: string; ports: ({ name: string; nodePort: number; port: number; protocol: string; targetPort: string; })[] | null; selector: Record<string, string> | null; type: string; }; };
export type KubernetesGatekeeper = { audit: string; available: string; controller: string; installed: boolean; installedAt: string | null; installedBy: string; managed: boolean; problem: string; ready: boolean; templates: number; version: string; };
export type KubernetesGitOps = { deployments: ({ auto: boolean; commit: string; heal: boolean; hookPath: string; id: string; lastCheck: string | null; lastCommit: string; lastLog: string; lastResult: string; name: string; namespace: string; objects: ({ apiVersion: string; kind: string; name: string; namespace: string; })[] | null; owner: string; path: string; prune: boolean; repository: string; })[] | null; releases: ({ namespace: string; release: string; source: { chart: string; deployedCommit: string; deployedVersion: string; enforce: boolean; follow: boolean; git: { commit: string; path: string; repository: string; } | null; hookPath: string; id: string; lastCheck: string | null; lastResult: string; owner: string; repository: string; version: string; }; })[] | null; };
export type KubernetesGitSyncInput = { auto?: boolean; commit?: string; heal?: boolean; name: string; namespace: string; path?: string; prune?: boolean; repository: string; };
export type KubernetesGitSyncRemoved = { removed: ({ apiVersion: string; kind: string; name: string; namespace: string; })[]; };
export type KubernetesGitSyncResult = { changes: ({ action: string; after: string; before: string; kind: string; name: string; namespace: string; })[] | null; commit: string; dryRun: boolean; pruned: ({ apiVersion: string; kind: string; name: string; namespace: string; })[] | null; };
export type KubernetesGitSyncSaved = { id: string; problem: string; result: { changes: ({ action: string; after: string; before: string; kind: string; name: string; namespace: string; })[] | null; commit: string; dryRun: boolean; pruned: ({ apiVersion: string; kind: string; name: string; namespace: string; })[] | null; }; };
export type KubernetesHelmDetail = { appVersion: string; chart: string; chartVersion: string; description: string; history: ({ appVersion: string; chartVersion: string; description: string; revision: number; status: string; updated: string; })[] | null; manifest: string; name: string; namespace: string; notes: string; objects: ({ kind: string; name: string; })[] | null; revision: number; source: { chart: string; deployedCommit: string; deployedVersion: string; enforce: boolean; follow: boolean; git: { commit: string; path: string; repository: string; } | null; hookPath: string; id: string; lastCheck: string | null; lastResult: string; owner: string; repository: string; version: string; } | null; status: string; updated: string; values: string; valuesHidden: boolean; };
export type KubernetesHelmRelease = { appVersion: string; chart: string; chartVersion: string; description: string; name: string; namespace: string; revision: number; status: string; updated: string; };
export type KubernetesHelmRepo = { hasPassword: boolean; id: string; name: string; oci: boolean; url: string; username: string; version: number; };
export type KubernetesHelmRepoInput = { name: string; password?: string; url: string; username?: string; version?: number; };
export type KubernetesIngress = { addresses: string[] | null; class: string; hosts: string[] | null; manager: string; name: string; namespace: string; paths: ({ host: string; path: string; port: string; service: string; })[] | null; tls: string[] | null; };
export type KubernetesIngressClass = { allowed: boolean; controller: string; default: boolean; name: string; };
export type KubernetesIngressInput = { annotations?: Record<string, string> | null; class?: string; labels?: Record<string, string> | null; name?: string; rules?: ({ host?: string; path?: string; pathType?: string; port?: string; service?: string; })[] | null; tls?: ({ hosts?: string[] | null; secret?: string; })[] | null; };
export type KubernetesKubectlInput = { command?: string; input?: string; };
export type KubernetesKubectlResult = { exitCode: number; output: string; seconds: number; truncated: boolean; };
export type KubernetesLifecycle = { cluster: string; kubelet: string; location: string; managed: boolean; nodePools: ({ autoscaling: boolean; machine: string; max: number; min: number; name: string; nodes: number; status: string; version: string; })[] | null; os: string; platform: string; problem: string; provider: string; status: string; upgrades: string[] | null; version: string; };
export type KubernetesLimitsInput = { defaults?: { limitCpu?: string; limitMemory?: string; maxCpu?: string; maxMemory?: string; requestCpu?: string; requestMemory?: string; }; quota?: { claims?: number; cpu?: string; limitsCpu?: string; limitsMemory?: string; memory?: string; pods?: number; services?: number; storage?: string; }; };
export type KubernetesMetricSeries = { cpu: ({ at: string; value: number | null; })[] | null; cpuMax: number; memory: ({ at: string; value: number | null; })[] | null; memoryMax: number; problems: string[] | null; source: string; };
export type KubernetesMountInput = { claim: string; container?: string; mountPath: string; override?: boolean; readOnly?: boolean; subPath?: string; };
export type KubernetesNamespace = { claims: ({ capacity: string; name: string; phase: string; storageClass: string; })[] | null; ingresses: ({ class: string; hosts: string[] | null; name: string; })[] | null; name: string; pods: ({ created: string; name: string; node: string; owner: string; phase: string; ready: string; reason: string; restarts: number; })[] | null; readAt: string; services: ({ name: string; ports: string[] | null; selector: Record<string, string> | null; type: string; })[] | null; workloads: ({ active: number; app: string; available: number; created: string; desired: number; failed: number; images: string[] | null; kind: string; lastRun: string | null; lastSuccess: string | null; manager: string; name: string; namespace: string; owner: string; problems: string[] | null; ready: number; revision: string; schedule: string; selector: Record<string, string> | null; stack: string; state: string; succeeded: number; suspended: boolean; updated: number; })[] | null; };
export type KubernetesNamespaceAccess = { access?: ({ principal?: string; role?: string; })[] | null; };
export type KubernetesNamespaceInput = { access?: ({ principal?: string; role?: string; })[] | null; defaults?: { limitCpu?: string; limitMemory?: string; maxCpu?: string; maxMemory?: string; requestCpu?: string; requestMemory?: string; }; labels?: Record<string, string> | null; name: string; quota?: { claims?: number; cpu?: string; limitsCpu?: string; limitsMemory?: string; memory?: string; pods?: number; services?: number; storage?: string; }; };
export type KubernetesNamespaceResult = { name: string; problem: string; };
export type KubernetesNamespaces = { capacity: { cpu: number; limit: number; memory: number; quotaCpu: number; quotaMemory: number; unbounded: number; } | null; namespaces: ({ access: ({ entry: string; group: boolean; name: string; role: string; })[] | null; created: string; defaults: { limitCpu: string; limitMemory: string; maxCpu: string; maxMemory: string; requestCpu: string; requestMemory: string; } | null; labels: Record<string, string> | null; name: string; phase: string; quota: { claims: number; cpu: string; limitsCpu: string; limitsMemory: string; memory: string; pods: number; services: number; storage: string; } | null; quotas: ({ hard: Record<string, string> | null; name: string; used: Record<string, string> | null; })[] | null; system: boolean; verbs: string[] | null; })[] | null; readAt: string; };
export type KubernetesObject = { hidden: boolean; manager: string; object: Record<string, unknown> | null; yaml: string; };
export type KubernetesOmni = { clusters: ({ checkedAt: string | null; createdAt: string; createdBy: string; environmentId: string | null; id: string; message: string; name: string; state: string; template: string; })[] | null; connected: boolean; endpoint: string; machineClasses: string[] | null; problem: string; updatedAt: string | null; updatedBy: string; };
export type KubernetesOmniClusterInput = { controlPlaneClass: string; controlPlanes: number; kubernetesVersion: string; name: string; talosVersion: string; workerClass?: string; workers?: number; };
export type KubernetesOmniConnection = { endpoint: string; key: string; };
export type KubernetesOverview = { namespaces: string[] | null; nodes: ({ architecture: string; cpus: number; kubeletVersion: string; memory: number; name: string; osImage: string; ready: boolean; roles: string[] | null; runtime: string; unschedulable: boolean; })[] | null; platform: string; podTotal: number; pods: Record<string, number> | null; snapshotAt: string | null; truncated: boolean; version: string; };
export type KubernetesPod = { conditions: ({ message: string; reason: string; status: string; type: string; })[] | null; console: boolean; containers: ({ image: string; imageId: string; init: boolean; lastExitCode: number | null; lastReason: string; lastState: string; limits: Record<string, string> | null; name: string; ready: boolean; reason: string; requests: Record<string, string> | null; restartCount: number; state: string; })[] | null; created: string; events: ({ count: number; last: string; message: string; reason: string; type: string; })[] | null; ip: string; name: string; namespace: string; node: string; owner: string; phase: string; qos: string; ready: string; reason: string; restarts: number; };
export type KubernetesPodSecurity = { default: string; namespaces: ({ audit: string; baseline: number; enforce: string; findings: ({ issues: string[] | null; level: string; pod: string; })[] | null; manage: boolean; name: string; pods: number; restricted: number; warn: string; })[] | null; };
export type KubernetesPodSecurityInput = { audit?: string; enforce?: string; warn?: string; };
export type KubernetesPolicies = { checkedAt: string | null; engines: Record<string, { available: boolean; reason: string; }> | null; manage: boolean; policies: ({ action: string; appliedAt: string | null; createdAt: string; createdBy: string; custom: string; enabled: boolean; engine: string; id: string; message: string; name: string; namespaces: string[] | null; params: Record<string, string[] | null> | null; state: string; template: string; violations: number | null; })[] | null; templates: ({ description: string; id: string; name: string; params: ({ help: string; label: string; name: string; })[] | null; })[] | null; };
export type KubernetesPolicy = { action: string; appliedAt: string | null; createdAt: string; createdBy: string; custom: string; enabled: boolean; engine: string; id: string; message: string; name: string; namespaces: string[] | null; params: Record<string, string[] | null> | null; state: string; template: string; violations: number | null; };
export type KubernetesPolicyInput = { action?: string; custom?: string; dryRun?: boolean; enabled?: boolean | null; engine: string; name: string; namespaces?: string[] | null; params?: Record<string, string[] | null> | null; template: string; };
export type KubernetesPrometheusInput = { ca?: string; token?: string; url?: string; };
export type KubernetesProtectionPlan = { createdAt?: string; createdBy?: string; environmentId?: string; id?: string; keep: number; mode: string; name: string; namespace: string; pvcs: string[] | null; runs?: ({ consistency?: string; createdAt?: string; evidence?: string; finishedAt?: string | null; id?: string; jobId?: string; kind?: string; requestedBy?: string; snapshots?: ({ pvc?: string; ready?: boolean; restoreSize?: string; snapshot?: string; storageClass?: string; })[] | null; sourceRun?: string; status?: string; targetNamespace?: string; })[] | null; snapshotClass?: string; verified?: boolean; verify?: { command?: string[] | null; image?: string; timeoutSeconds?: number; } | null; version?: number; workloads?: string[] | null; };
export type KubernetesReleaseHook = { path: string; secret: string; };
export type KubernetesReleaseInput = { name?: string; reuseValues?: boolean; source?: { chart?: string; deployedCommit?: string; deployedVersion?: string; enforce?: boolean; follow?: boolean; git?: { commit?: string; path?: string; repository?: string; } | null; hookPath?: string; id?: string; lastCheck?: string | null; lastResult?: string; owner?: string; repository?: string; version?: string; }; values?: string; };
export type KubernetesReleaseResult = { commit: string; manifest: string; objects: ({ kind: string; name: string; })[] | null; output: string; version: string; };
export type KubernetesResources = { metrics: string; namespaces: ({ name: string; pods: number; requestCpu: number; requestMemory: number; usageCpu: number | null; usageMemory: number | null; })[] | null; nodes: ({ conditions: string[] | null; cpu: number; created: string; kubeletVersion: string; limitCpu: number; limitMemory: number; memory: number; name: string; podLimit: number; pods: number; ready: boolean; requestCpu: number; requestMemory: number; roles: string[] | null; taints: string[] | null; unschedulable: boolean; usageCpu: number | null; usageMemory: number | null; })[] | null; prometheus: { hasCA: boolean; hasToken: boolean; url: string; } | null; readAt: string; };
export type KubernetesRestoreRequest = { sourceRun?: string; targetNamespace?: string; };
export type KubernetesScale = { replicas?: number; };
export type KubernetesService = { clusterIP: string; endpoints: number | null; external: string[] | null; manager: string; name: string; namespace: string; ports: string[] | null; selector: Record<string, string> | null; type: string; };
export type KubernetesServiceInput = { externalName?: string; labels?: Record<string, string> | null; name?: string; ports?: ({ name?: string; nodePort?: number; port?: number; protocol?: string; targetPort?: string; })[] | null; selector?: Record<string, string> | null; type?: string; };
export type KubernetesSettings = { bindings?: boolean; blockLatest?: boolean; blockLoadBalancers?: boolean; blockNodePorts?: boolean; codeOnly?: { admins?: boolean; editor?: boolean; enabled?: boolean; namespaces?: string[] | null; templates?: boolean; urls?: boolean; }; defaultNamespaceAdminOnly?: boolean; ingressAdminOnly?: boolean; ingressClasses?: string[] | null; ingressNamespaces?: Record<string, string[] | null> | null; overcommitLimit?: number; podSecurity?: string; registries?: string[] | null; requireLimits?: boolean; restricted?: boolean; showSecrets?: boolean; storageClasses?: Record<string, { accessModes?: string[] | null; capacity?: string; disabled?: boolean; maxSize?: string; }> | null; updatedAt?: string | null; version?: number; };
export type KubernetesSettingsResult = { problem: string; settings: KubernetesSettings; };
export type KubernetesSourceUpdate = { enforce?: boolean; follow?: boolean; };
export type KubernetesStorage = { claims: ({ accessModes: string[] | null; capacity: string; name: string; namespace: string; phase: string; requested: string; storageClass: string; usedBy: string[] | null; volume: string; })[] | null; readAt: string; volumes: ({ accessModes: string[] | null; capacity: string; claim: string; name: string; phase: string; reclaimPolicy: string; storageClass: string; })[] | null; volumesHidden: boolean; };
export type KubernetesStorageClass = { accessModes: string[] | null; bindingMode: string; capacity: string; claimed: number; default: boolean; enabled: boolean; expansion: boolean; maxSize: string; modesKnown: boolean; name: string; parameters: Record<string, string> | null; provisioner: string; reclaimPolicy: string; };
export type KubernetesSyncResult = { applied: number; log: string[] | null; removed: number; };
export type KubernetesUpgradeInput = { nodePool?: string; version: string; };
export type KubernetesUpgradeStarted = { status: string; };
export type KubernetesWebhookCreated = { id: string; path: string; token: string; };
export type KubernetesWebhookInput = { action: string; anyImage?: boolean; };
export type KubernetesWorkload = { events: ({ count: number; last: string; message: string; reason: string; type: string; })[] | null; jobs: ({ active: number; app: string; available: number; created: string; desired: number; failed: number; images: string[] | null; kind: string; lastRun: string | null; lastSuccess: string | null; manager: string; name: string; namespace: string; owner: string; problems: string[] | null; ready: number; revision: string; schedule: string; selector: Record<string, string> | null; stack: string; state: string; succeeded: number; suspended: boolean; updated: number; })[] | null; pods: ({ created: string; name: string; node: string; owner: string; phase: string; ready: string; reason: string; restarts: number; })[] | null; workload: { active: number; app: string; available: number; created: string; desired: number; failed: number; images: string[] | null; kind: string; lastRun: string | null; lastSuccess: string | null; manager: string; name: string; namespace: string; owner: string; problems: string[] | null; ready: number; revision: string; schedule: string; selector: Record<string, string> | null; stack: string; state: string; succeeded: number; suspended: boolean; updated: number; }; };
export type KubernetesWorkloads = { apps: ({ name: string; namespace: string; state: string; workloads: string[] | null; })[] | null; health: { failing: number; healthy: number; idle: number; progressing: number; }; missing: string[] | null; readAt: string; workloads: ({ active: number; app: string; available: number; created: string; desired: number; failed: number; images: string[] | null; kind: string; lastRun: string | null; lastSuccess: string | null; manager: string; name: string; namespace: string; owner: string; problems: string[] | null; ready: number; revision: string; schedule: string; selector: Record<string, string> | null; stack: string; state: string; succeeded: number; suspended: boolean; updated: number; })[] | null; };
export type KumaHeartbeats = { heartbeatList: Record<string, ({ msg: string; ping: number | null; status: number; time: string; })[] | null> | null; uptimeList: Record<string, number> | null; };
export type KumaStatusPage = { config: { analyticsId: string | null; analyticsScriptUrl: string | null; analyticsType: string | null; autoRefreshInterval: number; customCSS: string; description: string; footerText: string; googleAnalyticsId: string | null; icon: string; published: boolean; showCertificateExpiry: boolean; showPoweredBy: boolean; showTags: boolean; slug: string; theme: string; title: string; }; incident: { content: string; createdDate: string; id: string; lastUpdatedDate: string; pin: boolean; style: string; title: string; } | null; maintenanceList: ({ active: boolean; description: string; id: string; status: string; strategy: string; timeslotList: ({ endDate: string; startDate: string; })[] | null; timezone: string; title: string; })[] | null; publicGroupList: ({ id: string; monitorList: ({ certExpiryDaysRemaining: number | null; id: string; name: string; sendUrl: boolean; tags: ({ color: string; name: string; tag_id: string; value: string; })[] | null; type: string; url: string; validCert: boolean | null; })[] | null; name: string; weight: number; })[] | null; };
export type Lifecycle = { dormant: ({ createdAt: string; expiresAt: string | null; id: string; lastSeen: string | null; owner: string; reason: string; role: string; status: string; username: string; })[] | null; dormantDays: number; expiring: ({ createdAt: string; expiresAt: string | null; id: string; lastSeen: string | null; owner: string; reason: string; role: string; status: string; username: string; })[] | null; pending: ({ createdAt: string; expiresAt: string | null; id: string; lastSeen: string | null; owner: string; reason: string; role: string; status: string; username: string; })[] | null; suspended: ({ createdAt: string; expiresAt: string | null; id: string; lastSeen: string | null; owner: string; reason: string; role: string; status: string; username: string; })[] | null; unowned: ({ createdAt: string; expiresAt: string | null; id: string; lastSeen: string | null; owner: string; reason: string; role: string; status: string; username: string; })[] | null; };
export type LinkConflict = { autoCreated: boolean; movable: boolean; ownerId: string; provider: string; providerId: string; reason: string; releasable: boolean; state: string; username: string; };
export type ListedUser = { displayName: string; email: string; id: string; mfa: boolean; role: string; username: string; };
export type LocalImage = { containers: number; created: string; dangling: boolean; digests: string[] | null; id: string; size: number; tags: string[] | null; };
export type Logs = { limited: boolean; lines: number; logs: string; matched: number; };
export type MCPMessage = Record<string, unknown>;
export type MFAReset = { removed: number; username: string; };
export type MFAResetInput = { reason: string; };
export type MailServer = { configured: boolean; from: string; hasPassword: boolean; host: string; password: string; port: number; security: string; username: string; version: number; };
export type MailServerInput = { clearPassword?: boolean; from?: string; host?: string; password?: string; port?: number; security?: string; username?: string; version: number; };
export type MailTest = { to: string; };
export type MappingChange = { before: string; decision: { added: string[] | null; changed: boolean; denied: boolean; noAccess: boolean; reason: string; removed: string[] | null; role: string; source: string; stale: boolean; }; groups: string[] | null; userId: string; username: string; };
export type MappingRestore = { pending: number; rules: number; };
export type MappingSimulation = { claims?: Record<string, unknown> | null; groups?: string[] | null; providerId: string; rules?: ({ allowAdmin?: boolean; conditions?: ({ claim?: string; op?: string; values?: string[] | null; })[] | null; effect?: string; group?: string; note?: string; providerId?: string; role?: string; target?: string; })[] | null | null; userId?: string; };
export type MappingSimulationResult = { affected: ({ before: string; decision: { added: string[] | null; changed: boolean; denied: boolean; noAccess: boolean; reason: string; removed: string[] | null; role: string; source: string; stale: boolean; }; groups: string[] | null; userId: string; username: string; })[] | null; incomplete: number; missing: string[] | null; subject: { capped: boolean; denied: boolean; groups: Record<string, boolean> | null; matched: ({ allowAdmin: boolean; approvedBy: string; conditions: ({ claim: string; op: string; values: string[] | null; })[] | null; createdAt: string; createdBy: string; effect: string; group: string; id: string; note: string; provider: string; providerId: string; role: string; status: string; target: string; targetName: string; })[] | null; problems: string[] | null; role: string; workspaces: Record<string, string> | null; }; subjectClaims: ({ name: string; type: string; value: string; })[] | null; unread: number; };
export type MappingVersion = { actor: string; createdAt: string; id: number; reason: string; rules: ({ allowAdmin: boolean; approvedBy: string; conditions: ({ claim: string; op: string; values: string[] | null; })[] | null; createdAt: string; createdBy: string; effect: string; group: string; id: string; note: string; provider: string; providerId: string; role: string; status: string; target: string; targetName: string; })[] | null; };
export type Marketplace = { catalogs: ({ channel: string; error: string; expires: string | null; fetchedAt: string | null; id: string; name: string; official: boolean; plugins: number; publicKey: string; serial: number; tier: string; tokenSaved: boolean; tokenType: string; url: string; })[] | null; installed: ({ configured: boolean; digest: string; id: string; installedAt: string; installedBy: string; manifest: { api: number; category: string; connection: { auth: ({ clientId: string; clientSecret: string; host: string; login: string; name: string; password: string; scopes: string[] | null; style: string; token: string; tokenUrl: { field: string; map: Record<string, string> | null; }; ttl: string; type: string; username: string; value: string; when: Record<string, string[] | null> | null; })[] | null; fields: (Record<string, unknown>)[] | null; multiple: boolean; scopes: { label: string; source: string; } | null; share: { fields: Record<string, string> | null; kind: string; } | null; test: string; }; contributes: { alerts: ({ label: string; type: string; })[] | null; apps: ({ id: string; images: string[] | null; label: string; project: string; releases: string; update: string; })[] | null; assets: { interval: string; relations: ({ id: string; label: string; reverse: boolean; type: string; })[] | null; source: string; types: ({ bind: string; category: string; class: string; detail: string; facts: ({ format: string; key: string; label: string; track: boolean; })[] | null; hardware: boolean; hardwareFacts: Record<string, string> | null; health: { default: string; key: string; map: Record<string, string> | null; } | null; icon: string; id: string; identifiers: string[] | null; label: string; })[] | null; } | null; complianceBenchmarks: ({ assetKind: string; checks: string[] | null; id: string; name: string; })[] | null; complianceChecks: ({ applies: string; assetKind: string; controls: string[] | null; evidence: string; expr: string; facts: string[] | null; fix: { text: string; } | null; id: string; rationale: string; severity: string; title: string; })[] | null; complianceFacts: ({ assetKind: string; family: string; handler: string; maxBytes: number; schema: unknown; })[] | null; containerPanel: { label: string; source: string; } | null; containment: { apply: string; fields: (Record<string, unknown>)[] | null; label: string; release: string; validate: string; } | null; exposure: { source: string; } | null; flowSteps: ({ description: string; handler: string; id: string; inputs: (Record<string, unknown>)[] | null; label: string; outputs: ({ key: string; label: string; type: string; })[] | null; })[] | null; identityTab: { label: string; source: string; } | null; images: ({ reference: string; service: string; })[] | null; imports: ({ fields: (Record<string, unknown>)[] | null; id: string; label: string; scan: string; })[] | null; procedureSteps: ({ id: string; label: string; run: string; targets: string; })[] | null; provisioners: ({ consumers: string[] | null; fields: (Record<string, unknown>)[] | null; handler: string; id: string; kind: string; label: string; })[] | null; search: ({ access: { from: string; kind: string; } | null; fields: ({ facet: boolean; kind: string; name: string; })[] | null; handler: string; icon: string; label: string; link: string; mode: string; type: string; })[] | null; syncKinds: ({ apply: string; kind: string; label: string; plan: string; release: string; })[] | null; } | null; description: string; egress: string[] | null; events: ({ alert: { level: string; levelFrom: string; map: Record<string, string> | null; } | null; fields: ({ key: string; label: string; type: string; })[] | null; id: string; label: string; })[] | null; handlers: Record<string, { approval: { approvers: string; expires: string; when: string; } | null; export: string; file: string; label: string; mode: string; stepUp: boolean; timeout: number; workspaceRole: string; }> | null; homepage: string; hooks: ({ actAs: string; authorization: boolean; handler: string; host: string[] | null; id: string; })[] | null; host: string[] | null; id: string; install: string; license: string; name: string; page: { capabilities: string; tabs: ({ id: string; label: string; requires: string; sections: ({ actions: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; args: Record<string, unknown> | null; chart: string; columns: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; confirm: string; confirmText: string; danger: boolean; detail: Record<string, unknown> | null; empty: string; fields: (Record<string, unknown>)[] | null; filters: (Record<string, unknown>)[] | null; handler: string; help: string; items: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; key: string; pageSize: number; paging: string; requires: string; search: string; series: ({ key: string; label: string; })[] | null; source: string; submit: string; title: string; toolbar: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; type: string; unit: string; values: string; x: string; })[] | null; })[] | null; title: string; } | null; permissions: { operations: string[] | null; } | null; publisher: string; schedules: ({ every: string; handler: string; })[] | null; sources: ({ every: string; id: string; label: string; poll: string; webhook: { encoding: string; format: string; handler: string; header: string; prefix: string; verify: string; } | null; })[] | null; startup: string; summary: string; version: string; }; operations: ({ access: string; method: string; name: string; path: string; title: string; })[] | null; revision: number; saved: string[] | null; sha256: string; source: string; sourceName: string; testError: string; testOk: boolean | null; testedAt: string | null; tier: string; updatedAt: string; values: Record<string, string> | null; version: string; })[] | null; notes: string[] | null; offers: ({ digest: string; manifest: { api: number; category: string; connection: { auth: ({ clientId: string; clientSecret: string; host: string; login: string; name: string; password: string; scopes: string[] | null; style: string; token: string; tokenUrl: { field: string; map: Record<string, string> | null; }; ttl: string; type: string; username: string; value: string; when: Record<string, string[] | null> | null; })[] | null; fields: (Record<string, unknown>)[] | null; multiple: boolean; scopes: { label: string; source: string; } | null; share: { fields: Record<string, string> | null; kind: string; } | null; test: string; }; contributes: { alerts: ({ label: string; type: string; })[] | null; apps: ({ id: string; images: string[] | null; label: string; project: string; releases: string; update: string; })[] | null; assets: { interval: string; relations: ({ id: string; label: string; reverse: boolean; type: string; })[] | null; source: string; types: ({ bind: string; category: string; class: string; detail: string; facts: ({ format: string; key: string; label: string; track: boolean; })[] | null; hardware: boolean; hardwareFacts: Record<string, string> | null; health: { default: string; key: string; map: Record<string, string> | null; } | null; icon: string; id: string; identifiers: string[] | null; label: string; })[] | null; } | null; complianceBenchmarks: ({ assetKind: string; checks: string[] | null; id: string; name: string; })[] | null; complianceChecks: ({ applies: string; assetKind: string; controls: string[] | null; evidence: string; expr: string; facts: string[] | null; fix: { text: string; } | null; id: string; rationale: string; severity: string; title: string; })[] | null; complianceFacts: ({ assetKind: string; family: string; handler: string; maxBytes: number; schema: unknown; })[] | null; containerPanel: { label: string; source: string; } | null; containment: { apply: string; fields: (Record<string, unknown>)[] | null; label: string; release: string; validate: string; } | null; exposure: { source: string; } | null; flowSteps: ({ description: string; handler: string; id: string; inputs: (Record<string, unknown>)[] | null; label: string; outputs: ({ key: string; label: string; type: string; })[] | null; })[] | null; identityTab: { label: string; source: string; } | null; images: ({ reference: string; service: string; })[] | null; imports: ({ fields: (Record<string, unknown>)[] | null; id: string; label: string; scan: string; })[] | null; procedureSteps: ({ id: string; label: string; run: string; targets: string; })[] | null; provisioners: ({ consumers: string[] | null; fields: (Record<string, unknown>)[] | null; handler: string; id: string; kind: string; label: string; })[] | null; search: ({ access: { from: string; kind: string; } | null; fields: ({ facet: boolean; kind: string; name: string; })[] | null; handler: string; icon: string; label: string; link: string; mode: string; type: string; })[] | null; syncKinds: ({ apply: string; kind: string; label: string; plan: string; release: string; })[] | null; } | null; description: string; egress: string[] | null; events: ({ alert: { level: string; levelFrom: string; map: Record<string, string> | null; } | null; fields: ({ key: string; label: string; type: string; })[] | null; id: string; label: string; })[] | null; handlers: Record<string, { approval: { approvers: string; expires: string; when: string; } | null; export: string; file: string; label: string; mode: string; stepUp: boolean; timeout: number; workspaceRole: string; }> | null; homepage: string; hooks: ({ actAs: string; authorization: boolean; handler: string; host: string[] | null; id: string; })[] | null; host: string[] | null; id: string; install: string; license: string; name: string; page: { capabilities: string; tabs: ({ id: string; label: string; requires: string; sections: ({ actions: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; args: Record<string, unknown> | null; chart: string; columns: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; confirm: string; confirmText: string; danger: boolean; detail: Record<string, unknown> | null; empty: string; fields: (Record<string, unknown>)[] | null; filters: (Record<string, unknown>)[] | null; handler: string; help: string; items: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; key: string; pageSize: number; paging: string; requires: string; search: string; series: ({ key: string; label: string; })[] | null; source: string; submit: string; title: string; toolbar: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; type: string; unit: string; values: string; x: string; })[] | null; })[] | null; title: string; } | null; permissions: { operations: string[] | null; } | null; publisher: string; schedules: ({ every: string; handler: string; })[] | null; sources: ({ every: string; id: string; label: string; poll: string; webhook: { encoding: string; format: string; handler: string; header: string; prefix: string; verify: string; } | null; })[] | null; startup: string; summary: string; version: string; }; operations: ({ access: string; method: string; name: string; path: string; title: string; })[] | null; size: number; source: string; sourceName: string; tier: string; })[] | null; };
export type Me = { displayName: string; id: string; role: string; username: string; };
export type MergeInput = { into: string; };
export type Message = { message?: string; };
export type MetricHistory = { bucketSeconds: number; range: "1h" | "6h" | "24h" | "7d" | "30d"; series: ({ environmentId: string; points: ({ at: string; cpu: number; disk: number | null; memory: number; })[] | null; })[] | null; };
export type MetricsSettings = { enabled: boolean; hasToken: boolean; issuedAt: string | null; lastScrape: string | null; lastScrapeFrom: string; loopback: boolean; networks: string[] | null; version: number; };
export type MetricsSettingsInput = { enabled?: boolean; loopback?: boolean; networks?: string[] | null; version?: number; };
export type MetricsText = string;
export type MetricsToken = { settings: { enabled: boolean; hasToken: boolean; issuedAt: string | null; lastScrape: string | null; lastScrapeFrom: string; loopback: boolean; networks: string[] | null; version: number; }; token: string; };
export type MonitoredServer = { alerts: ({ environment: string; environmentId: string; id: number; level: string; resolvedAt: string | null; resource: string; startedAt: string; threshold: number; value: number; })[] | null; environmentId: string; lastAttempt: string | null; lastError: string; latest: { at: string; cpu: number; diskTotal: number; diskUsed: number; disks: ({ device: string; fsType: string; mount: string; total: number; used: number; })[] | null; memoryTotal: number; memoryUsed: number; } | null; name: string; supported: boolean; tags: string[] | null; thresholds: { cpuCritical: number; cpuWarning: number; diskCritical: number; diskWarning: number; memoryCritical: number; memoryWarning: number; }; };
export type MonitoringAlert = { environment: string; environmentId: string; id: number; level: "warning" | "critical"; resolvedAt: string | null; resource: "cpu" | "memory" | "disk"; startedAt: string; threshold: number; value: number; };
export type MonitoringSettings = { intervalSeconds: number; retentionDays: number; };
export type MoveInput = { retire?: boolean; };
export type MovePlan = { binds: ({ copy: boolean; reason: string; source: string; target: string; })[] | null; blockers: string[] | null; containers: ({ image: string; name: string; service: string; state: string; })[] | null; deployed: boolean; destination: { id: string; name: string; }; kind: string; name: string; networks: ({ action: string; name: string; })[] | null; ports: string[] | null; source: { id: string; name: string; }; volumes: ({ copy: boolean; driver: string; name: string; reason: string; target: string; })[] | null; warnings: string[] | null; };
export type MoveRequest = { container?: string; destination: string; environmentId?: string; id?: string; kind: "stack" | "git" | "container"; removeSource?: boolean; };
export type MoveResult = { from: string; moved: boolean; provider: string; retired: boolean; to: string; };
export type MyOnCall = { actionItems: ({ createdAt: string; doneAt: string | null; dueOn: string; externalUrl: string; id: string; incidentId: string; number: number; owner: string; ownerId: string; priority: string; state: string; title: string; version: number; })[] | null; incidents: ({ acknowledgedAt: string | null; acknowledgedBy: string; can: string[] | null; commander: string; createdBy: string; dedupKey: string; escalationPolicy: string; escalationPolicyId: string; escalationRound: number; escalationStep: number; id: string; integrationId: string; lastSignalAt: string; mergedInto: string; mitigatedAt: string | null; nextEscalationAt: string | null; number: number; pages: { failed: number; pending: number; sent: number; } | null; resolveReason: string; resolvedAt: string | null; resolvedBy: string; resources: ({ assetId: string; environmentId: string; id: string; kind: string; name: string; })[] | null; responders: ({ acknowledgedAt: string | null; addedAt: string; addedBy: string; role: string; userId: string; username: string; })[] | null; ruleId: string; runbooks: ({ alertTypes: string[] | null; assetId: string; id: string; kind: string; position: number; refId: string; title: string; url: string; })[] | null; severity: number; signalCount: number; source: string; state: string; suggestedRunbooks: unknown; summary: string; suppressed: string; title: string; triggeredAt: string; updatedAt: string; urgency: string; version: number; workspaceId: string; } | null)[] | null; onCallNow: boolean; shifts: ({ ends: string; layer: string; name: string; starts: string; userId: string; })[] | null; };
export type MyReviews = { items: Record<string, unknown>; people: Record<string, unknown>; };
export type Name = { name: string; };
export type Names = string[];
export type NetworkConnection = { aliases?: string[] | null; container: string; force?: boolean; ipv4?: string; ipv6?: string; };
export type NetworkCreated = { id: string; warning: string; };
export type NetworkInput = { attachable?: boolean; driver?: string; internal?: boolean; ipv6?: boolean; labels?: Record<string, string> | null; name: string; options?: Record<string, string> | null; subnets?: ({ gateway?: string; ipRange?: string; subnet?: string; })[] | null; };
export type NetworkPrune = { removed: string[]; };
export type NewAPIKey = { days: number; name: string; role: "viewer" | "operator" | "admin"; };
export type NewInvitation = { id: string; link: string; token: string; };
export type NewKey = { id: string; key: string; };
export type NewServiceKey = { expiresAt: string; id: string; key: string; oldExpiresAt: string | null; };
export type NoteInput = { body: string; pinned?: boolean; };
export type NotificationRules = { high?: ({ contactMethodId?: string; delayMinutes?: number; })[] | null; low?: ({ contactMethodId?: string; delayMinutes?: number; })[] | null; };
export type OK = { ok: boolean; };
export type ObserveAgentLogs = { allowPaths?: string[] | null; default?: boolean; environmentId?: string; metricsIntervalSeconds?: number; mode?: string; name?: string; redact?: boolean; sources?: ({ kind?: string; labels?: string[] | null; mode?: string; multilineStart?: string; paths?: string[] | null; units?: string[] | null; })[] | null; version?: number; };
export type ObserveAnnotation = { createdBy: string; dashboardId: string; environmentId: string; id: number; panelId: string; tags: string[] | null; text: string; time: number; timeEnd: number | null; };
export type ObserveAnnotationInput = { dashboardId?: string; environmentId?: string; panelId?: string; tags?: string[] | null; text?: string; time?: number; timeEnd?: number | null; };
export type ObserveAny = Record<string, unknown>;
export type ObserveBackendInput = { addon?: string; allowPrivate?: boolean; experimental?: boolean; kind: string; migrate?: boolean; token?: string; url?: string; };
export type ObserveBackends = { logs: { addon: string; allowPrivate: boolean; experimental: boolean; hasToken: boolean; kind: string; migration: string; url: string; }; metrics: { addon: string; allowPrivate: boolean; experimental: boolean; hasToken: boolean; kind: string; migration: string; url: string; }; traces: { addon: string; allowPrivate: boolean; experimental: boolean; hasToken: boolean; kind: string; migration: string; url: string; }; };
export type ObserveCardinality = Record<string, unknown>;
export type ObserveCollectorConfig = { config: string; format: string; };
export type ObserveCollectorRender = { format: string; signals: string[] | null; syslog?: string; };
export type ObserveCollectors = { collectors: ({ configHash: string; configLoaded: boolean | null; detail: string; flows: Record<string, { accepted: number | null; failed: number | null; refused: number | null; }> | null; grpcUrl: string; httpUrl: string; id: string; lastSeen: string | null; memoryBytes: number | null; memoryLimit: string; name: string; reportedHash: string; server: string; settings: Record<string, string> | null; status: string; tokenPrefix: string; version: string; })[] | null; core: string; grpc: boolean; };
export type ObserveCorrelation = { description: string; field: string; id: string; label: string; sourceUid: string; target: { datasourceUid: string; query: Record<string, unknown> | null; }; transform: ({ expression: string; field: string; mapValue: string; type: string; })[] | null; version: number; };
export type ObserveCorrelationInput = { description?: string; field?: string; label?: string; sourceUid?: string; target?: { datasourceUid?: string; query?: Record<string, unknown> | null; }; transform?: ({ expression?: string; field?: string; mapValue?: string; type?: string; })[] | null; version?: number; };
export type ObserveDatasource = { allowPrivate: boolean; builtin: boolean; canEdit: boolean; capabilities: { adHoc: boolean; alerting: boolean; annotations: boolean; logs: boolean; metrics: boolean; tables: boolean; traces: boolean; }; groups: string[] | null; health: { at: string | null; error: string; failures: number; ok: boolean | null; }; id: string; isDefault: boolean; kind: string; name: string; pluginConnection: string; pluginId: string; provisionedFrom: string; queryLanguage: string; secrets: Record<string, boolean> | null; settings: Record<string, unknown> | null; uid: string; url: string; users: string[] | null; version: number; viaAgent: string; workspaceId: string; };
export type ObserveDatasourceInput = { allowPrivate?: boolean; groups?: string[] | null; isDefault?: boolean; kind?: string; name: string; pluginConnection?: string; pluginId?: string; secrets?: Record<string, string | null> | null; settings?: Record<string, unknown> | null; url?: string; users?: string[] | null; version?: number; viaAgent?: string; workspaceId?: string; };
export type ObserveEvents = string;
export type ObserveFrames = (Record<string, unknown>)[];
export type ObserveHealth = { at: string | null; error: string; failures: number; ok: boolean | null; };
export type ObserveHistory = { at: string; comment: string; datasource: string; id: number; queries: unknown; starred: boolean; };
export type ObserveHistoryInput = { datasource?: string; queries?: Record<string, unknown>; };
export type ObserveHistoryUpdate = { comment?: string; starred?: boolean; };
export type ObserveIngestStats = Record<string, unknown>;
export type ObserveIngestToken = { bytesPerSecond: number; createdAt: string; createdBy: string; environmentId: string; expiresAt: string | null; fixedLabels: Record<string, string> | null; id: string; lastUsedAt: string | null; managedBy: string; name: string; prefix: string; revokedAt: string | null; seriesLimit: number; signals: string[] | null; workspaceId: string; };
export type ObserveIngestTokenCreated = { id: string; token: string; };
export type ObserveIngestTokenInput = { bytesPerSecond?: number; environmentId?: string; expiresInDays?: number; fixedLabels?: Record<string, string> | null; name: string; seriesLimit?: number; signals: string[] | null; workspaceId?: string; };
export type ObserveKind = { builtin: boolean; capabilities: { adHoc: boolean; alerting: boolean; annotations: boolean; logs: boolean; metrics: boolean; tables: boolean; traces: boolean; }; description: string; id: string; name: string; pluginCredentials: boolean; queryLanguage: string; secretFields: string[] | null; settingFields: ({ help: string; label: string; name: string; options: string[] | null; type: string; })[] | null; urlRequired: boolean; };
export type ObserveMigration = Record<string, unknown>;
export type ObserveMigrationApply = { contactPoints?: boolean; create?: Record<string, Record<string, string> | null> | null; dashboards?: string[] | null; datasources?: Record<string, string> | null; keepColours?: boolean; rules?: boolean; };
export type ObserveMigrationInput = { allowPrivate?: boolean; token: string; url: string; };
export type ObserveQueryRequest = { adhoc?: ({ key?: string; operator?: string; value?: string; })[] | null; dashboard?: string; from?: string; panels?: ({ id?: string; intervalMs?: number; maxDataPoints?: number; queries?: unknown[] | null; timeFrom?: string; timeShift?: string; })[] | null; queries?: unknown[] | null; timezone?: string; to?: string; vars?: Record<string, { all?: boolean; allValue?: string; values?: string[] | null; }> | null; };
export type ObserveQueryResult = { panels: Record<string, { from: number; results: Record<string, { error: string; frames: ({ fields: ({ config: Record<string, unknown> | null; labels: Record<string, string> | null; name: string; type: string; values: unknown[] | null; })[] | null; meta: { custom: unknown; executedQueryString: string; notices: ({ severity: string; text: string; })[] | null; preferredVisualisationType: string; stats: ({ displayName: string; unit: string; value: number; })[] | null; type: string; }; name: string; refId: string; })[] | null; status: number; }> | null; to: number; }> | null; results: Record<string, { error: string; frames: ({ fields: ({ config: Record<string, unknown> | null; labels: Record<string, string> | null; name: string; type: string; values: unknown[] | null; })[] | null; meta: { custom: unknown; executedQueryString: string; notices: ({ severity: string; text: string; })[] | null; preferredVisualisationType: string; stats: ({ displayName: string; unit: string; value: number; })[] | null; type: string; }; name: string; refId: string; })[] | null; status: number; }> | null; };
export type ObserveReport = { createdBy?: string; dashboardId?: string; enabled?: boolean; id?: string; lastError?: string; lastRun?: string | null; name?: string; panelsCsv?: string[] | null; range?: string; recipients?: string[] | null; schedule?: string; version?: number; };
export type ObserveRule = { annotations: Record<string, string> | null; condition: string; conditionMode: string; covers: { all: boolean; environments: string[] | null; instance: boolean; sources: string[] | null; }; dashboardUid: string; execErrState: string; for: number; group: { folderId: string; id: string; intervalSeconds: number; name: string; }; health: string; keepFiringFor: number; kind: string; labels: Record<string, string> | null; lastDurationMs: number; lastError: string; lastEval: string | null; muteWindows: string[] | null; noDataState: string; panelId: string; paused: boolean; provisionedFrom: string; queries: unknown[] | null; record: { from: string; metric: string; } | null; sloId: string; state: Record<string, number> | null; title: string; uid: string; updatedAt: string; updatedBy: string; version: number; };
export type ObserveRuleImport = { content?: string; datasources?: Record<string, string> | null; dryRun?: boolean; folderId?: string; format?: string; };
export type ObserveRuleInput = { annotations?: Record<string, string> | null; condition?: string; conditionMode?: string; dashboardUid?: string; execErrState?: string; for?: number; group?: { folderId?: string; id?: string; intervalSeconds?: number; name?: string; }; keepFiringFor?: number; kind?: string; labels?: Record<string, string> | null; muteWindows?: string[] | null; noDataState?: string; panelId?: string; paused?: boolean; queries?: unknown[] | null; record?: { from?: string; metric?: string; } | null; title?: string; version?: number; };
export type ObserveSLO = { alerting: { annotations: Record<string, string> | null; fastBurn: boolean; labels: Record<string, string> | null; slowBurn: boolean; }; createdBy: string; description: string; folderId: string; id: string; labels: Record<string, string> | null; name: string; rules: string[] | null; sli: { good: string; op: string; query: string; threshold: number; total: string; type: string; }; target: number; updatedAt: string; version: number; windowDays: number; };
export type ObserveSLOInput = { alerting?: { annotations?: Record<string, string> | null; fastBurn?: boolean; labels?: Record<string, string> | null; slowBurn?: boolean; }; description?: string; folderId?: string; labels?: Record<string, string> | null; name?: string; sli?: { good?: string; op?: string; query?: string; threshold?: number; total?: string; type?: string; }; target?: number; version?: number; windowDays?: number; };
export type ObserveSLOReport = { achieved: number | null; budgetRemaining: number | null; burnRates: Record<string, number | null> | null; errors: string[] | null; sli: { good: string; op: string; query: string; threshold: number; total: string; type: string; }; target: number; window: string; };
export type ObserveScrapeJob = { agentServer: string; allowPrivate: boolean; auth: Record<string, boolean> | null; basicUser: string; discovery: { containers: boolean; httpSd: string; }; enabled: boolean; environmentId: string; honorLabels: boolean; id: string; intervalSeconds: number; lastError: string; lastScrape: string | null; metricRelabel: ({ action: string; modulus: number; regex: string; replacement: string; separator: string; source_labels: string[] | null; target_label: string; })[] | null; metricsPath: string; name: string; relabel: ({ action: string; modulus: number; regex: string; replacement: string; separator: string; source_labels: string[] | null; target_label: string; })[] | null; sampleLimit: number; scheme: string; scraper: string; targets: string[] | null; targetsDown: number; targetsUp: number; timeoutSeconds: number; version: number; };
export type ObserveScrapeJobInput = { agentServer?: string; allowPrivate?: boolean; auth?: Record<string, boolean> | null; basicPassword?: string | null; basicUser?: string; bearerToken?: string | null; discovery?: { containers?: boolean; httpSd?: string; }; enabled?: boolean; environmentId?: string; honorLabels?: boolean; id?: string; intervalSeconds?: number; lastError?: string; lastScrape?: string | null; metricRelabel?: ({ action?: string; modulus?: number; regex?: string; replacement?: string; separator?: string; source_labels?: string[] | null; target_label?: string; })[] | null; metricsPath?: string; name: string; relabel?: ({ action?: string; modulus?: number; regex?: string; replacement?: string; separator?: string; source_labels?: string[] | null; target_label?: string; })[] | null; sampleLimit?: number; scheme?: string; scraper: string; targets?: string[] | null; targetsDown?: number; targetsUp?: number; timeoutSeconds?: number; version?: number; };
export type ObserveSettings = { agentLogs?: string; backends?: { logs?: { addon?: string; allowPrivate?: boolean; experimental?: boolean; hasToken?: boolean; kind?: string; migration?: string; url?: string; }; metrics?: { addon?: string; allowPrivate?: boolean; experimental?: boolean; hasToken?: boolean; kind?: string; migration?: string; url?: string; }; traces?: { addon?: string; allowPrivate?: boolean; experimental?: boolean; hasToken?: boolean; kind?: string; migration?: string; url?: string; }; }; budgets?: { concurrentPerInstance?: number; concurrentPerUser?: number; maxLines?: number; maxPoints?: number; maxSamples?: number; maxSeries?: number; seriesPerSender?: number; timeoutSeconds?: number; }; enabled?: boolean; grafanaCom?: boolean; localTraces?: boolean; retention?: { fiveMinDays?: number; hourDays?: number; logDays?: number; rawDays?: number; traceDays?: number; }; selfMetrics?: boolean; version?: number; };
export type ObserveSilence = { comment: string; createdAt: string; createdBy: string; endsAt: string; expiredAt: string | null; folderId: string; id: string; matchers: ({ name: string; op: string; value: string; })[] | null; startsAt: string; state: string; };
export type ObserveSilenceInput = { comment?: string; endsAt?: string; folderId?: string; matchers?: ({ name?: string; op?: string; value?: string; })[] | null; startsAt?: string; };
export type ObserveSnapshot = { createdAt: string; createdBy: string; expiresAt: string; id: string; name: string; };
export type ObserveSnapshotCreated = { id: string; key: string; url: string; };
export type ObserveSnapshotData = Record<string, unknown>;
export type ObserveSnapshotInput = { acknowledgeDataSharing: boolean; dashboard?: unknown; expiresHours?: number; name: string; panels?: Record<string, ({ fields?: ({ config?: Record<string, unknown> | null; labels?: Record<string, string> | null; name?: string; type?: string; values?: unknown[] | null; })[] | null; meta?: { custom?: unknown; executedQueryString?: string; notices?: ({ severity?: string; text?: string; })[] | null; preferredVisualisationType?: string; stats?: ({ displayName?: string; unit?: string; value?: number; })[] | null; type?: string; }; name?: string; refId?: string; })[] | null> | null; };
export type ObserveStorage = Record<string, unknown>;
export type ObserveTarget = { at: string; durationSeconds: number; error: string; samples: number; target: string; up: boolean; };
export type ObserveThresholdRule = { annotations?: Record<string, string> | null; datasourceUid?: string; folderId?: string; for?: number; group?: string; intervalSeconds?: number; labels?: Record<string, string> | null; op?: string; query?: unknown; reducer?: string; threshold?: number; title?: string; };
export type Occurrence = { checkJobId: string; detail: string; due: string; handlerJobId: string; id: number; jobId: string; jobState: string; jobs: string[] | null; outcome: string; recordedAt: string; runState: string; };
export type OffboardImpact = { apiKeys: number; applied: boolean; blocked: string; challenges: number; elevations: number; identities: number; invitations: number; jobs: number; owned: ({ count: number; label: string; table: string; })[] | null; role: string; sessions: number; status: string; terminals: number; userId: string; username: string; workspaces: number; };
export type OffboardInput = { jobs?: string; providerId?: string; reason?: string; transferTo?: string; userIds: string[] | null; };
export type OffboardResult = { id: string; impacts: Record<string, unknown>; };
export type OnCallNow = { steps: ({ delayMinutes: number; people: ({ id: string; name: string; schedule: string; until: string | null; })[] | null; position: number; problems: string[] | null; })[] | null; };
export type OnCallSchedule = { description?: string; ics?: boolean; id?: string; layers: ({ ends?: string | null; handoff?: string; id?: string; name?: string; participants?: string[] | null; position?: number; restrictions?: ({ days?: number[] | null; from?: string; to?: string; })[] | null; rotation?: string; shiftMinutes?: number; starts?: string | null; })[] | null; name: string; next?: { ends?: string; layer?: string; name?: string; starts?: string; userId?: string; } | null; onCall?: { id?: string; name?: string; schedule?: string; until?: string | null; } | null; overrides?: ({ createdAt?: string; createdBy?: string; ends?: string; id?: string; reason?: string; replaces?: string; starts?: string; userId?: string; username?: string; })[] | null; team?: string; teamId?: string; timezone?: string; updatedAt?: string; version?: number; warnings?: string[] | null; };
export type OpenAPI = Record<string, unknown>;
export type OpenBaoInit = { recoveryKit: string[] | null; status: { address: string; backend: { default: boolean; id: string; name: string; workspaces: number; } | null; coreHoldsKeys: boolean; detail: string; initialized: boolean; initializedAt: string | null; initializedBy: string; installation: string; progress: number; sealed: boolean; shares: number; snapshot: { container: string; environmentId: string; path: string; preExec: string[] | null; }; state: string; threshold: number; unsealedAt: string | null; version: string; }; threshold: number; warning: string; };
export type OpenBaoShare = { share?: string; };
export type OpenBaoStatus = { address: string; backend: { default: boolean; id: string; name: string; workspaces: number; } | null; coreHoldsKeys: boolean; detail: string; initialized: boolean; initializedAt: string | null; initializedBy: string; installation: string; progress: number; sealed: boolean; shares: number; snapshot: { container: string; environmentId: string; path: string; preExec: string[] | null; }; state: string; threshold: number; unsealedAt: string | null; version: string; };
export type OpenFlow = { description: string; schema: Record<string, unknown> | null; summary: string; value: { early_return: string; failure_module: Record<string, unknown> | null; groups: ({ collapsed: boolean; color: string; id: string; modules: string[] | null; summary: string; })[] | null; modules: (Record<string, unknown>)[] | null; notes: ({ color: string; id: string; text: string; width: number; x: number; y: number; })[] | null; }; };
export type OpenTelemetry = { enabled: boolean; endpoint: string; headers: ({ hasValue: boolean; name: string; })[] | null; logs: boolean; sampleRatio: number; serviceName: string; stats: { droppedLogs: number; droppedSpans: number; lastError: string; lastExport: string | null; logs: number; spans: number; }; traces: boolean; version: number; };
export type OpenTelemetryInput = { enabled?: boolean; endpoint?: string; headers?: ({ name?: string; value?: string; })[] | null; logs?: boolean; sampleRatio?: number; serviceName?: string; traces?: boolean; version?: number; };
export type Override = { createdAt: string; createdBy: string; ends: string; id: string; reason: string; replaces: string; starts: string; userId: string; username: string; };
export type OverrideInput = { ends: string; reason?: string; starts: string; userId?: string; };
export type OwnerInput = { ownerId?: string; };
export type PCIDevice = { address: string; class: string; className: string; deviceId: string; deviceName: string; driver: string; vendorId: string; vendorName: string; };
export type PEMFile = string;
export type PagingProvider = { channel: string; configured: string[] | null; enabled: boolean; fields: Record<string, string> | null; id: string; kind: string; lastError: string; lastSentAt: string | null; name: string; scope: string; scopeId: string; scopeName: string; version: number; };
export type PagingProviderInput = { channel: string; destination?: { chatId?: string; fields?: Record<string, string> | null; from?: string; headers?: Record<string, string> | null; host?: string; password?: string; port?: number; secret?: string; security?: string; tag?: string; targets?: string; to?: string[] | null; token?: string; url?: string; username?: string; }; enabled?: boolean | null; kind: string; name: string; scope: string; scopeId?: string; version?: number; };
export type PasskeyFinish = { clientExtensionResults?: Record<string, unknown>; id: string; rawId: string; response: Record<string, unknown>; type: "public-key"; };
export type PasskeyOptions = { challenge: string; options: Record<string, unknown>; };
export type Password = { current?: string; password: string; };
export type PasswordResetConfirm = { password: string; token: string; };
export type PasswordResetRequest = { account: string; };
export type Permission = { createdAt: string; createdBy: string; expiresAt: string | null; id: string; kind: string; level: string; note: string; principal: string; principalName: string; specific: string[] | null; target: string; targetName: string; };
export type PermissionInput = { expiresAt?: string | null; kind?: string; level?: string; note?: string; principal?: string; specific?: string[] | null; target?: string; };
export type PinInput = { pinned?: boolean; };
export type Pipeline = { access: string; autoRefresh: boolean; description: string; folder: string; folderId: string | null; id: string; name: string; owner: string; runOnSourceChange: boolean; semantic: { dimensions: ({ column: string; description: string; model: string; name: string; })[] | null; measures: ({ description: string; model: string; name: string; sql: string; })[] | null; }; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type PipelineBackfill = { from: string; model: string; to: string; };
export type PipelineDetail = { access: string; autoRefresh: boolean; description: string; error: string; folder: string; folderId: string | null; id: string; models: ({ action: string; actionId: string; columns: ({ name: string; type: string; })[] | null; contract: ({ name: string; type: string; })[] | null; error: string; fresh: string; freshness: string; key: string[] | null; lastRows: number | null; lastSuccess: string | null; lineage: Record<string, string[] | null> | null; materialize: string; name: string; partition: { column: string; grain: string; } | null; partitions: ({ at: string; partition: string; rows: number; })[] | null; reads: string[] | null; requires: ({ columns: string[] | null; table: string; })[] | null; sql: string; tests: ({ columns: string[] | null; kind: string; ref: string; values: string[] | null; })[] | null; upstream: string[] | null; version: number; })[] | null; name: string; owner: string; problems: ({ action: string; actionId: string; contract: ({ name: string; type: string; })[] | null; error: string; freshness: string; key: string[] | null; lineage: Record<string, string[] | null> | null; materialize: string; name: string; partition: { column: string; grain: string; } | null; reads: string[] | null; requires: ({ columns: string[] | null; table: string; })[] | null; sql: string; tests: ({ columns: string[] | null; kind: string; ref: string; values: string[] | null; })[] | null; upstream: string[] | null; version: number; })[] | null; runOnSourceChange: boolean; runs: ({ actor: string; createdAt: string; error: string; finishedAt: string | null; id: string; job: { actor: string; cancelRequested: boolean; createdAt: string; finishedAt: string | null; id: string; interrupted: boolean; kind: string; label: string; output: string; parentId: string; peakMemory: number | null; priority: number; progress: { data: Record<string, unknown> | null; events: number; message: string; percent: number | null; } | null; remote: boolean; resolution: string; resolvedAt: string | null; resolvedBy: string; resource: string; runAfter: string | null; scrubbed: boolean; sequence: number; stageIndex: number | null; startedAt: string | null; state: string; tag: string; waiting: { code: string; link: string; linkLabel: string; reason: string; } | null; } | null; jobId: string | null; models: string[] | null; partitions: string[] | null; reason: string; state: string; steps: ({ columns: ({ name: string; type: string; })[] | null; error: string; finishedAt: string | null; model: string; partition: string; rows: number | null; startedAt: string; state: string; tests: ({ failing: number; passed: boolean; test: { columns: string[] | null; kind: string; ref: string; values: string[] | null; }; })[] | null; })[] | null; })[] | null; semantic: { dimensions: ({ column: string; description: string; model: string; name: string; })[] | null; measures: ({ description: string; model: string; name: string; sql: string; })[] | null; }; sources: string[] | null; updatedAt: string; updatedBy: string; version: number; workspaceId: string; };
export type PipelineInput = { autoRefresh?: boolean; description?: string; folderId: string; name: string; runOnSourceChange?: boolean; semantic?: { dimensions?: ({ column?: string; description?: string; model?: string; name?: string; })[] | null; measures?: ({ description?: string; model?: string; name?: string; sql?: string; })[] | null; }; version?: number; workspaceId?: string; };
export type PipelineMetrics = { dimensions?: string[] | null; limit?: number; measures: string[] | null; };
export type PipelineRollback = { model: string; version: number; };
export type PipelineRolledBack = { rows: number; version: number; };
export type PipelineRun = { actor: string; createdAt: string; error: string; finishedAt: string | null; id: string; job: { actor: string; cancelRequested: boolean; createdAt: string; finishedAt: string | null; id: string; interrupted: boolean; kind: string; label: string; output: string; parentId: string; peakMemory: number | null; priority: number; progress: { data: Record<string, unknown> | null; events: number; message: string; percent: number | null; } | null; remote: boolean; resolution: string; resolvedAt: string | null; resolvedBy: string; resource: string; runAfter: string | null; scrubbed: boolean; sequence: number; stageIndex: number | null; startedAt: string | null; state: string; tag: string; waiting: { code: string; link: string; linkLabel: string; reason: string; } | null; } | null; jobId: string | null; models: string[] | null; partitions: string[] | null; reason: string; state: string; steps: ({ columns: ({ name: string; type: string; })[] | null; error: string; finishedAt: string | null; model: string; partition: string; rows: number | null; startedAt: string; state: string; tests: ({ failing: number; passed: boolean; test: { columns: string[] | null; kind: string; ref: string; values: string[] | null; }; })[] | null; })[] | null; };
export type PipelineRunInput = { downstream?: boolean; models?: string[] | null; partitions?: string[] | null; };
export type PipelineSnapshot = { columns: ({ name: string; type: string; })[] | null; createdAt: string; model: string; reason: string; rows: number; runId: string | null; table: string; version: number; };
export type PlanAmendment = { override?: string; procedures?: Record<string, string> | null; };
export type PlanApproval = { digest: string; };
export type PlanBatch = { done: string[] | null; skipped: ({ id: string; name: string; reason: string; })[] | null; };
export type PlanRequest = { filter?: { artifact?: string; environment?: string; findings?: string[] | null; priority?: string[] | null; severity?: string[] | null; }; name: string; };
export type PlanReview = { note?: string; };
export type PlanSelection = { ids: string[] | null; };
export type Plugin = { configured: boolean; digest: string; id: string; installedAt: string; installedBy: string; manifest: { api: number; category: string; connection: { auth: ({ clientId: string; clientSecret: string; host: string; login: string; name: string; password: string; scopes: string[] | null; style: string; token: string; tokenUrl: { field: string; map: Record<string, string> | null; }; ttl: string; type: string; username: string; value: string; when: Record<string, string[] | null> | null; })[] | null; fields: (Record<string, unknown>)[] | null; multiple: boolean; scopes: { label: string; source: string; } | null; share: { fields: Record<string, string> | null; kind: string; } | null; test: string; }; contributes: { alerts: ({ label: string; type: string; })[] | null; apps: ({ id: string; images: string[] | null; label: string; project: string; releases: string; update: string; })[] | null; assets: { interval: string; relations: ({ id: string; label: string; reverse: boolean; type: string; })[] | null; source: string; types: ({ bind: string; category: string; class: string; detail: string; facts: ({ format: string; key: string; label: string; track: boolean; })[] | null; hardware: boolean; hardwareFacts: Record<string, string> | null; health: { default: string; key: string; map: Record<string, string> | null; } | null; icon: string; id: string; identifiers: string[] | null; label: string; })[] | null; } | null; complianceBenchmarks: ({ assetKind: string; checks: string[] | null; id: string; name: string; })[] | null; complianceChecks: ({ applies: string; assetKind: string; controls: string[] | null; evidence: string; expr: string; facts: string[] | null; fix: { text: string; } | null; id: string; rationale: string; severity: string; title: string; })[] | null; complianceFacts: ({ assetKind: string; family: string; handler: string; maxBytes: number; schema: unknown; })[] | null; containerPanel: { label: string; source: string; } | null; containment: { apply: string; fields: (Record<string, unknown>)[] | null; label: string; release: string; validate: string; } | null; exposure: { source: string; } | null; flowSteps: ({ description: string; handler: string; id: string; inputs: (Record<string, unknown>)[] | null; label: string; outputs: ({ key: string; label: string; type: string; })[] | null; })[] | null; identityTab: { label: string; source: string; } | null; images: ({ reference: string; service: string; })[] | null; imports: ({ fields: (Record<string, unknown>)[] | null; id: string; label: string; scan: string; })[] | null; procedureSteps: ({ id: string; label: string; run: string; targets: string; })[] | null; provisioners: ({ consumers: string[] | null; fields: (Record<string, unknown>)[] | null; handler: string; id: string; kind: string; label: string; })[] | null; search: ({ access: { from: string; kind: string; } | null; fields: ({ facet: boolean; kind: string; name: string; })[] | null; handler: string; icon: string; label: string; link: string; mode: string; type: string; })[] | null; syncKinds: ({ apply: string; kind: string; label: string; plan: string; release: string; })[] | null; } | null; description: string; egress: string[] | null; events: ({ alert: { level: string; levelFrom: string; map: Record<string, string> | null; } | null; fields: ({ key: string; label: string; type: string; })[] | null; id: string; label: string; })[] | null; handlers: Record<string, { approval: { approvers: string; expires: string; when: string; } | null; export: string; file: string; label: string; mode: string; stepUp: boolean; timeout: number; workspaceRole: string; }> | null; homepage: string; hooks: ({ actAs: string; authorization: boolean; handler: string; host: string[] | null; id: string; })[] | null; host: string[] | null; id: string; install: string; license: string; name: string; page: { capabilities: string; tabs: ({ id: string; label: string; requires: string; sections: ({ actions: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; args: Record<string, unknown> | null; chart: string; columns: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; confirm: string; confirmText: string; danger: boolean; detail: Record<string, unknown> | null; empty: string; fields: (Record<string, unknown>)[] | null; filters: (Record<string, unknown>)[] | null; handler: string; help: string; items: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; key: string; pageSize: number; paging: string; requires: string; search: string; series: ({ key: string; label: string; })[] | null; source: string; submit: string; title: string; toolbar: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; type: string; unit: string; values: string; x: string; })[] | null; })[] | null; title: string; } | null; permissions: { operations: string[] | null; } | null; publisher: string; schedules: ({ every: string; handler: string; })[] | null; sources: ({ every: string; id: string; label: string; poll: string; webhook: { encoding: string; format: string; handler: string; header: string; prefix: string; verify: string; } | null; })[] | null; startup: string; summary: string; version: string; }; operations: ({ access: string; method: string; name: string; path: string; title: string; })[] | null; revision: number; saved: string[] | null; sha256: string; source: string; sourceName: string; testError: string; testOk: boolean | null; testedAt: string | null; tier: string; updatedAt: string; values: Record<string, string> | null; version: string; };
export type PluginApprovalRequest = { approvalId: string; approver: string; approvers: string; connection: string; createdAt: string; digest: string; error: string; handler: string; id: string; jobId: string; label: string; requester: string; resolvedAt: string | null; result: unknown; scope: string; state: string; workspace: string; };
export type PluginBundle = string;
export type PluginCallInput = { args?: Record<string, unknown> | null; confirmed?: string; connection?: string; scope?: string; };
export type PluginCatalog = { channel: string; error: string; expires: string | null; fetchedAt: string | null; id: string; name: string; official: boolean; plugins: number; publicKey: string; serial: number; tier: string; tokenSaved: boolean; tokenType: string; url: string; };
export type PluginCatalogInput = { name: string; publicKey: string; tier?: string; token?: string; tokenType?: string; url: string; };
export type PluginConnectionInput = { revision: number; values: Record<string, string> | null; };
export type PluginConnectionSaved = { id: string; revision: number; };
export type PluginContribution = { connections: ({ id: string; name: string; })[] | null; description: string; fields: (Record<string, unknown>)[] | null; id: string; kind: string; label: string; level: string; name: string; outputs: ({ key: string; label: string; type: string; })[] | null; plugin: string; };
export type PluginEvent = { at: string; connection: string; connectionName: string; data: unknown; id: string; key: string; label: string; outcome: string; resolve: boolean; source: string; title: string; type: string; };
export type PluginImport = { appliedAt: string | null; createdAt: string; createdBy: string; error: string; id: string; items: ({ body: unknown; detail: string; key: string; kind: string; name: string; notes: string[] | null; plan: string; refs: string[] | null; result: { id: string; message: string; status: string; } | null; status: string; })[] | null; jobId: string; notes: string[] | null; plugin: string; provider: string; report: string; state: string; version: number; };
export type PluginImportApplyInput = { items: string[] | null; version: number; };
export type PluginImportScanInput = { connection?: string; fields?: Record<string, unknown> | null; };
export type PluginImportStarted = { import: string; job: string; };
export type PluginInstallInput = { allowDowngrade?: boolean; digest: string; grants?: string[] | null; id: string; replaceSource?: boolean; source: string; version: string; };
export type PluginLegacy = { connections: number; installed: boolean; plugin: string; rows: number; };
export type PluginNamedConnection = { configured: boolean; id: string; managedBy: string; name: string; revision: number; saved: string[] | null; testError: string; testOk: boolean | null; testedAt: string | null; values: Record<string, string> | null; workspace: string; };
export type PluginNamedConnectionInput = { name: string; revision?: number; values: Record<string, string> | null; workspace?: string; };
export type PluginPanelInput = { args?: Record<string, unknown> | null; connection?: string; };
export type PluginProvisionInput = { connection: string; consumer: string; fields?: Record<string, unknown> | null; name: string; };
export type PluginProvisioned = { consumer: string; id: string; };
export type PluginProvisioner = { connections: ({ id: string; name: string; })[] | null; fields: (Record<string, unknown>)[] | null; id: string; kind: string; label: string; plugin: string; pluginName: string; };
export type PluginRelayInput = { body?: string; headers?: (string[] | null)[] | null; method?: string; url?: string; };
export type PluginRelayOutput = { body: string; headers: (string[] | null)[] | null; status: number; };
export type PluginResult = { error: string; logs: string; result: unknown; };
export type PluginRevision = { revision: number; };
export type PluginScheduleRun = { connection: string; error: string; handler: string; lastAt: string | null; ok: boolean | null; };
export type PluginScope = { id: string; name: string; workspace: string; };
export type PluginScopeBindings = { bindings: Record<string, string> | null; };
export type PluginSecretInput = { connection?: string; };
export type PluginSharedConnection = { connId: string; name: string; pluginId: string; };
export type PluginSource = { connection: string; connectionName: string; error: string; events: number; every: string; header: string; kind: string; label: string; lastAt: string | null; lastEventAt: string | null; lastRejectedAt: string | null; ok: boolean | null; rejected: number; secretSet: boolean; source: string; url: string; verify: string; };
export type PluginTest = { at: string; error: string; ok: boolean; result: unknown; };
export type PluginTokenInput = { token?: string; tokenType?: string; };
export type PluginUpload = { digest: string; grants: string[] | null; id: string; manifest: { api: number; category: string; connection: { auth: ({ clientId: string; clientSecret: string; host: string; login: string; name: string; password: string; scopes: string[] | null; style: string; token: string; tokenUrl: { field: string; map: Record<string, string> | null; }; ttl: string; type: string; username: string; value: string; when: Record<string, string[] | null> | null; })[] | null; fields: (Record<string, unknown>)[] | null; multiple: boolean; scopes: { label: string; source: string; } | null; share: { fields: Record<string, string> | null; kind: string; } | null; test: string; }; contributes: { alerts: ({ label: string; type: string; })[] | null; apps: ({ id: string; images: string[] | null; label: string; project: string; releases: string; update: string; })[] | null; assets: { interval: string; relations: ({ id: string; label: string; reverse: boolean; type: string; })[] | null; source: string; types: ({ bind: string; category: string; class: string; detail: string; facts: ({ format: string; key: string; label: string; track: boolean; })[] | null; hardware: boolean; hardwareFacts: Record<string, string> | null; health: { default: string; key: string; map: Record<string, string> | null; } | null; icon: string; id: string; identifiers: string[] | null; label: string; })[] | null; } | null; complianceBenchmarks: ({ assetKind: string; checks: string[] | null; id: string; name: string; })[] | null; complianceChecks: ({ applies: string; assetKind: string; controls: string[] | null; evidence: string; expr: string; facts: string[] | null; fix: { text: string; } | null; id: string; rationale: string; severity: string; title: string; })[] | null; complianceFacts: ({ assetKind: string; family: string; handler: string; maxBytes: number; schema: unknown; })[] | null; containerPanel: { label: string; source: string; } | null; containment: { apply: string; fields: (Record<string, unknown>)[] | null; label: string; release: string; validate: string; } | null; exposure: { source: string; } | null; flowSteps: ({ description: string; handler: string; id: string; inputs: (Record<string, unknown>)[] | null; label: string; outputs: ({ key: string; label: string; type: string; })[] | null; })[] | null; identityTab: { label: string; source: string; } | null; images: ({ reference: string; service: string; })[] | null; imports: ({ fields: (Record<string, unknown>)[] | null; id: string; label: string; scan: string; })[] | null; procedureSteps: ({ id: string; label: string; run: string; targets: string; })[] | null; provisioners: ({ consumers: string[] | null; fields: (Record<string, unknown>)[] | null; handler: string; id: string; kind: string; label: string; })[] | null; search: ({ access: { from: string; kind: string; } | null; fields: ({ facet: boolean; kind: string; name: string; })[] | null; handler: string; icon: string; label: string; link: string; mode: string; type: string; })[] | null; syncKinds: ({ apply: string; kind: string; label: string; plan: string; release: string; })[] | null; } | null; description: string; egress: string[] | null; events: ({ alert: { level: string; levelFrom: string; map: Record<string, string> | null; } | null; fields: ({ key: string; label: string; type: string; })[] | null; id: string; label: string; })[] | null; handlers: Record<string, { approval: { approvers: string; expires: string; when: string; } | null; export: string; file: string; label: string; mode: string; stepUp: boolean; timeout: number; workspaceRole: string; }> | null; homepage: string; hooks: ({ actAs: string; authorization: boolean; handler: string; host: string[] | null; id: string; })[] | null; host: string[] | null; id: string; install: string; license: string; name: string; page: { capabilities: string; tabs: ({ id: string; label: string; requires: string; sections: ({ actions: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; args: Record<string, unknown> | null; chart: string; columns: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; confirm: string; confirmText: string; danger: boolean; detail: Record<string, unknown> | null; empty: string; fields: (Record<string, unknown>)[] | null; filters: (Record<string, unknown>)[] | null; handler: string; help: string; items: ({ format: string; key: string; label: string; tones: Record<string, string> | null; })[] | null; key: string; pageSize: number; paging: string; requires: string; search: string; series: ({ key: string; label: string; })[] | null; source: string; submit: string; title: string; toolbar: ({ args: Record<string, unknown> | null; bind: Record<string, string> | null; confirm: string; confirmText: string; danger: boolean; fields: (Record<string, unknown>)[] | null; handler: string; label: string; then: string; values: Record<string, string> | null; when: Record<string, string> | null; })[] | null; type: string; unit: string; values: string; x: string; })[] | null; })[] | null; title: string; } | null; permissions: { operations: string[] | null; } | null; publisher: string; schedules: ({ every: string; handler: string; })[] | null; sources: ({ every: string; id: string; label: string; poll: string; webhook: { encoding: string; format: string; handler: string; header: string; prefix: string; verify: string; } | null; })[] | null; startup: string; summary: string; version: string; }; operations: ({ access: string; method: string; name: string; path: string; title: string; })[] | null; sha256: string; size: number; source: string; };
export type PluginWebhookSecret = { secret: string; url: string; };
export type PluginWorkspace = { connections: number; enabledAt: string; enabledBy: string; privateNetworks: boolean; workspace: string; };
export type PluginWorkspaceInput = { privateNetworks?: boolean; };
export type PolicyChange = { actor: string; after: unknown; before: unknown; createdAt: string; id: number; kind: string; target: string; };
export type Procedure = { description?: string; folderId?: string | null; hasSecret?: boolean; id?: string; name?: string; stages?: ({ name?: string; steps?: ({ action?: string; arguments?: Record<string, unknown> | null; image?: string; tags?: string[] | null; targets?: string[] | null; })[] | null; })[] | null; version?: number; webhook?: boolean; workspaceId?: string; };
export type ProcedureTarget = { id: string; kind: string; name: string; tags: string[] | null; };
export type Processes = { processes: (string[] | null)[] | null; titles: string[] | null; };
export type ProfileInput = { displayName?: string; };
export type Promotion = { appliedAt: string | null; changes: ({ after: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; before: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; diff: string; error: string; kind: string; name: string; notes: string[] | null; op: string; })[] | null; createdAt: string; createdBy: string; drift: string[] | null; gates: string[] | null; id: string; items: ({ kind: string; name: string; })[] | null; message: string; remoteId: string | null; remoteWorkspace: string; result: ({ after: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; before: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; diff: string; error: string; kind: string; name: string; notes: string[] | null; op: string; })[] | null; reviews: ({ approve: boolean; at: string; comment: string; reviewer: string; reviewerId: string; })[] | null; runAs: string; sourceId: string; sourceName: string; status: string; targetId: string | null; targetName: string; tests: ({ kind: string; name: string; runs: ({ action: string; actionId: string; createdAt: string; finishedAt: string | null; hash: string; jobId: string; kind: string; name: string; number: number; state: string; })[] | null; state: string; })[] | null; version: number; };
export type PromotionInput = { items?: ({ kind?: string; name?: string; })[] | null; message?: string; remoteId?: string; remoteWorkspace?: string; runAs?: string; sourceId: string; targetId?: string; };
export type PromotionReview = { approve?: boolean; comment?: string; };
export type ProposalInput = { arguments?: Record<string, unknown> | null; expiresMinutes?: number; kind: string; rationale: string; target: unknown; };
export type Provider = { clientId: string; directory: { baseDN: string; bindDN: string; filter: string; groups: string; idAttribute: string; nestedGroups: boolean; provision: boolean; syncMinutes: number; userAttribute: string; }; enabled: boolean; hasCA: boolean; hasSecret: boolean; health: { lastError: string; lastFailure: string | null; lastSuccess: string | null; test: { account: { displayName: string; email: string; emailClaim: string; emailUnverified: boolean; username: string; usernameClaim: string; } | null; at: string; by: string; claims: ({ name: string; type: string; value: string; })[] | null; error: string; groups: string[] | null; groupsComplete: boolean; mapping: { capped: boolean; denied: boolean; groups: Record<string, boolean> | null; matched: ({ allowAdmin: boolean; approvedBy: string; conditions: ({ claim: string; op: string; values: string[] | null; })[] | null; createdAt: string; createdBy: string; effect: string; group: string; id: string; note: string; provider: string; providerId: string; role: string; status: string; target: string; targetName: string; })[] | null; problems: string[] | null; role: string; workspaces: Record<string, string> | null; } | null; ok: boolean; staged: boolean; subject: string; tenant: string; tenantAllowed: boolean; usernameTaken: boolean; version: number; } | null; }; id: string; issuer: string; kind: string; lastSync: string; name: string; policy: { approval: string; default: boolean; domains: string[] | null; emailClaim: string; enforceRoles: string[] | null; enforceWorkspaces: string[] | null; entitlementHours: number; guests: boolean; icon: string; maxAuthAgeMinutes: number; maxRole: string; mfaValues: string[] | null; order: number; phishingResistantValues: string[] | null; provisioning: string; reauthHours: number; requireMapping: boolean; secretExpires: string; syncProfile: boolean; tenantClaim: string; tenants: string[] | null; trustMfa: boolean; usernameClaim: string; }; rollback: boolean; saml: { acsUrl: string; certificates: ({ notAfter: string; subject: string; })[] | null; entityId: string; fetchedAt: string | null; idpEntityId: string; idpSsoUrl: string; metadataFrom: string; metadataUrl: string; } | null; signup: { open: boolean; reason: string; } | null; staged: boolean; syncError: string; version: number; warnings: string[] | null; };
export type ProviderAccessHints = { claims: ({ claim: string; looksLikeIds: boolean; values: ({ people: number; value: string; })[] | null; })[] | null; groupsClaim: string; incomplete: number; recent: ({ lastLogin: string | null; userId: string; username: string; })[] | null; sampled: number; unread: number; };
export type ProviderCheck = { detail: string; name: string; ok: boolean; };
export type ProviderInput = { bindPassword?: string; ca?: string; clearCA?: boolean; clientId?: string; clientSecret?: string; directory?: { baseDN?: string; bindDN?: string; filter?: string; groups?: string; idAttribute?: string; nestedGroups?: boolean; provision?: boolean; syncMinutes?: number; userAttribute?: string; }; enabled?: boolean; hasCA?: boolean; hasSecret?: boolean; health?: { lastError?: string; lastFailure?: string | null; lastSuccess?: string | null; test?: { account?: { displayName?: string; email?: string; emailClaim?: string; emailUnverified?: boolean; username?: string; usernameClaim?: string; } | null; at?: string; by?: string; claims?: ({ name?: string; type?: string; value?: string; })[] | null; error?: string; groups?: string[] | null; groupsComplete?: boolean; mapping?: { capped?: boolean; denied?: boolean; groups?: Record<string, boolean> | null; matched?: ({ allowAdmin?: boolean; approvedBy?: string; conditions?: ({ claim?: string; op?: string; values?: string[] | null; })[] | null; createdAt?: string; createdBy?: string; effect?: string; group?: string; id?: string; note?: string; provider?: string; providerId?: string; role?: string; status?: string; target?: string; targetName?: string; })[] | null; problems?: string[] | null; role?: string; workspaces?: Record<string, string> | null; } | null; ok?: boolean; staged?: boolean; subject?: string; tenant?: string; tenantAllowed?: boolean; usernameTaken?: boolean; version?: number; } | null; }; id?: string; issuer?: string; kind?: string; lastSync?: string; name?: string; policy?: { approval?: string; default?: boolean; domains?: string[] | null; emailClaim?: string; enforceRoles?: string[] | null; enforceWorkspaces?: string[] | null; entitlementHours?: number; guests?: boolean; icon?: string; maxAuthAgeMinutes?: number; maxRole?: string; mfaValues?: string[] | null; order?: number; phishingResistantValues?: string[] | null; provisioning?: string; reauthHours?: number; requireMapping?: boolean; secretExpires?: string; syncProfile?: boolean; tenantClaim?: string; tenants?: string[] | null; trustMfa?: boolean; usernameClaim?: string; }; rollback?: boolean; saml?: { acsUrl?: string; certificates?: ({ notAfter?: string; subject?: string; })[] | null; entityId?: string; fetchedAt?: string | null; idpEntityId?: string; idpSsoUrl?: string; metadataFrom?: string; metadataUrl?: string; } | null; samlMetadata?: string; samlMetadataUrl?: string; signup?: { open?: boolean; reason?: string; } | null; staged?: boolean; syncError?: string; version?: number; warnings?: string[] | null; };
export type ProviderMigration = { items: ({ identityId?: string; ready?: boolean; roleBefore?: string; status?: string; subject?: string; userId?: string; username?: string; })[] | null; targetId: string; transferRoles?: boolean; };
export type ProviderMigrationPreview = { items: Record<string, unknown>; ready: boolean; };
export type ProviderMigrationRecord = { createdAt: string; createdBy: string; id: string; items: ({ identityId: string; ready: boolean; roleBefore: string; status: string; subject: string; userId: string; username: string; })[] | null; rolledBackAt: string | null; rolledBackBy: string; sourceId: string; target: string; targetId: string; };
export type ProviderMigrationResult = { id: string; items: Record<string, unknown>; };
export type ProviderRenamePlan = { applied: boolean; renames: ({ claim: string; from: string; reason: string; to: string; userId: string; })[] | null; skipped: ({ claim: string; from: string; reason: string; to: string; userId: string; })[] | null; };
export type ProviderRoute = { id: string; kind: string; name: string; };
export type ProviderTestInput = { password?: string; staged?: boolean; username?: string; };
export type ProxmoxApproval = { approval: string; };
export type ProxmoxBackupInput = { mode?: string; storage: string; vmid: number; };
export type ProxmoxBackups = { archives: ({ createdAt: string; format: string; node: string; notes: string; protected: boolean; size: number; storage: string; verification: string; verifiedAt: string | null; verifiedBy: string; vmid: number; volid: string; })[] | null; errors: string[] | null; records: ({ consistency: string; createdAt: string; evidence: string; finishedAt: string | null; id: string; jobId: string; kind: string; mode: string; node: string; requestedBy: string; status: string; storage: string; targetVmid: number; type: string; vmid: number; volid: string; })[] | null; };
export type ProxmoxGuest = { current: string; errors: string[] | null; guest: { configOk: boolean; cpu: number; disk: number; macs: string[] | null; maxCpu: number; maxDisk: number; maxMem: number; mem: number; name: string; node: string; smbiosUuid: string; status: string; tags: string[] | null; template: boolean; type: string; uptime: number; vmid: number; volumes: ({ key: string; size: string; storage: string; volume: string; })[] | null; }; haState: string; ips: string[] | null; lock: string; operations: ({ action: string; createdAt: string; evidence: string; finishedAt: string | null; guest: string; id: string; jobId: string; node: string; requestedBy: string; status: string; target: string; type: string; vmid: number; })[] | null; qmpStatus: string; server: { id: string; name: string; } | null; snapshots: ({ description: string; name: string; parent: string; ram: boolean; takenAt: string | null; })[] | null; status: string; uptime: number; };
export type ProxmoxInput = { fingerprint?: string; name: string; tokenId: string; tokenSecret?: string; url: string; version?: number; };
export type ProxmoxIntegration = { discoveredAt: string | null; error: string; fingerprint: string; guests: number; id: string; name: string; nodes: number; tokenId: string; url: string; version: number; };
export type ProxmoxInventory = { discoveredAt: string; guests: ({ configOk: boolean; cpu: number; disk: number; macs: string[] | null; maxCpu: number; maxDisk: number; maxMem: number; mem: number; name: string; node: string; smbiosUuid: string; status: string; tags: string[] | null; template: boolean; type: string; uptime: number; vmid: number; volumes: ({ key: string; size: string; storage: string; volume: string; })[] | null; })[] | null; nodes: ({ cpu: number; maxCpu: number; maxMem: number; mem: number; name: string; status: string; uptime: number; })[] | null; storage: ({ content: string; guests: number[] | null; name: string; node: string; shared: boolean; status: string; total: number; type: string; used: number; })[] | null; };
export type ProxmoxMigrateCheck = { ha: boolean; localDisks: string[] | null; localResources: string[] | null; nodes: ({ allowed: boolean; name: string; reason: string; })[] | null; running: boolean; };
export type ProxmoxMigrateInput = { target: string; };
export type ProxmoxOperation = { action: string; createdAt: string; evidence: string; finishedAt: string | null; guest: string; id: string; jobId: string; node: string; requestedBy: string; status: string; target: string; type: string; vmid: number; };
export type ProxmoxOverview = { busy: Record<string, string> | null; error: string; failures: number; polledAt: string | null; servers: Record<string, { id: string; name: string; }> | null; status: { capabilities: Record<string, { allowed: boolean; partial: boolean; privilege: string; }> | null; checkedAt: string; ha: { manager: string; quorum: string; resources: ({ node: string; sid: string; state: string; vmid: number; })[] | null; }; name: string; nodes: ({ cpu: number; ip: string; kernel: string; load: number; maxCpu: number; maxMem: number; mem: number; name: string; online: boolean; rootTotal: number; rootUsed: number; uptime: number; version: string; })[] | null; quorate: boolean; standalone: boolean; version: string; } | null; };
export type ProxmoxPowerInput = { action: string; confirm?: string; };
export type ProxmoxRestoreInput = { node: string; overwrite?: boolean; start?: boolean; storage: string; targetVmid?: number; volid: string; };
export type ProxmoxSnapshotChange = { confirm: string; start?: boolean; };
export type ProxmoxSnapshotInput = { description?: string; name: string; ram?: boolean; };
export type ProxmoxUpdateDecision = { approve: boolean; note?: string; };
export type ProxmoxUpdatePlan = { approval: string; approvedAt: string | null; approvedBy: string; commands: string[] | null; createdAt: string; createdBy: string; digest: string; environmentId: string; family: string; guest: string; healthUrl: string; id: string; integrationId: string; method: string; node: string; note: string; reboot: string; rollback: boolean; runs: ({ createdAt: string; finishedAt: string | null; id: string; jobId: string; override: string; planId: string; report: { approval: string; gate: string; health: string[] | null; healthy: boolean; message: string; output: string; rebooted: boolean; recovered: boolean; rolledBack: boolean; seconds: number; snapshot: string; upgraded: boolean; }; requestedBy: string; startedAt: string | null; status: string; })[] | null; type: string; vmid: number; };
export type ProxmoxUpdatePlanInput = { environmentId?: string; healthUrl?: string; method: string; reboot?: string; rollback?: boolean | null; vmid: number; };
export type ProxmoxUpdateRunInput = { digest: string; override?: string; };
export type ProxmoxUpdateSettings = { healthSeconds: number; nextWindow?: string | null; open?: boolean; rebootMinutes: number; requireWindow?: boolean; secondApprover?: boolean; version: number; windows?: ({ days?: number[] | null; end?: string; name?: string; start?: string; timezone?: string; })[] | null; };
export type ProxmoxVerifyInput = { node: string; storage: string; volid: string; };
export type PruneCount = { pruned: number; };
export type Queue = { at: string; delay: ({ at: string; max: number; p50: number; p95: number; started: number; where: string; })[] | null; pools: ({ dedicated: string; kind: string; lost: number; name: string; oldestSeconds: number; paused: boolean; pending: number; running: number; slots: number; tags: string[] | null; workers: number; })[] | null; tags: ({ oldestSeconds: number; pending: number; tag: string; })[] | null; unserved: string[] | null; waiting: number; waitingSeconds: number; };
export type QueueHistory = { bucketSeconds: number; delay: ({ at: string; max: number; p50: number; p95: number; started: number; where: string; })[] | null; from: string; pools: ({ name: string; points: ({ at: string; oldestSeconds: number; pending: number; running: number; slots: number; })[] | null; })[] | null; range: string; to: string; };
export type ReadCount = { read: number; };
export type RecoveryCodes = { recoveryCodes: string[]; };
export type RecoveryDisk = { model: string; mounted: string[] | null; partitions: string[] | null; path: string; removable: boolean; serial: string; size: number; };
export type Registration = { message: string; pending: boolean; };
export type RegistryMessage = { message: string; };
export type RegistryRepositories = { browsable: boolean; message: string; repositories: string[] | null; };
export type RegistryTags = { image: string; repository: string; tags: string[] | null; };
export type RejectInput = { message?: string; };
export type ReleaseInput = { confirmProvider: string; confirmSubject: string; reason: string; };
export type ReleaseResult = { provider: string; released: boolean; username: string; };
export type RemediationPlan = { amendedBy: string; approvalId: string; archivedAt: string | null; archivedBy: string; auto: string; createdAt: string; createdBy: string; dryRun: { at: string; jobId: string; ok: boolean; steps: ({ action: string; changes: string[] | null; checks: ({ detail: string; name: string; ok: boolean; })[] | null; environment: string; index: number; ok: boolean; reboot: boolean; restarts: string[] | null; simulation: string; target: string; })[] | null; } | null; exclusions: ({ at: string; auto: boolean; by: string; containers: string[] | null; environment: string; environmentId: string; project: string; reason: string; step: number; })[] | null; filter: { artifact: string; environment: string; findings: string[] | null; priority: string[] | null; severity: string[] | null; }; id: string; includedBy: string; items: ({ action: string; app: { app: string; connection: string; current: string; images: Record<string, string> | null; label: string; plugin: string; pluginName: string; project: string; security: boolean; update: boolean; url: string; version: string; } | null; artifactId: string; artifacts: string[] | null; buildId: string; buildName: string; candidateId: string; change: string; changes: ({ detail: string; environmentId: string; images: Record<string, string> | null; kind: string; path: string; repository: string; repositoryName: string; services: string[] | null; stackId: string; target: string; })[] | null; command: string; detail: string; findings: ({ advisory: string; bucket: string; fixed: string; id: string; installed: string; kev: boolean; package: string; status: string; })[] | null; fixedArtifactId: string; fixedImage: string; inputs: string; kind: string; packages: ({ compare: string; evidence: string; fixed: string; from: string; name: string; repository: string; security: boolean; to: string; })[] | null; places: ({ containers: string[] | null; environment: string; environmentId: string; })[] | null; plugin: { current: string; digest: string; name: string; plugin: string; service: string; source: string; version: string; } | null; risk: string; target: string; })[] | null; lastRun: { createdAt: string; finishedAt: string | null; status: string; } | null; name: string; override: string; procedures: Record<string, string> | null; reviewNote: string; reviewedAt: string | null; reviewedBy: string; status: string; summary: { clears: ({ advisory: string; bucket: string; id: string; kev: boolean; package: string; reason: string; step: number; target: string; })[] | null; downtime: { basis: string; longest: number; seconds: number; }; likely: ({ advisory: string; bucket: string; id: string; kev: boolean; package: string; reason: string; step: number; target: string; })[] | null; remains: ({ advisory: string; bucket: string; id: string; kev: boolean; package: string; reason: string; step: number; target: string; })[] | null; risk: string; steps: number; }; version: number; };
export type RemediationRun = { createdAt: string; finishedAt: string | null; id: string; jobId: string; override: string; plan: string; planId: string; procedures: Record<string, string> | null; requestedBy: string; scheduledFor: string | null; startedAt: string | null; status: string; steps: ({ action: string; after: ({ health: string; id: string; image: string; imageId: string; name: string; running: boolean; })[] | null; backup: { finishedAt: string; policy: string; policyId: string; ran: boolean; runId: string; } | null; batch: number; before: ({ health: string; id: string; image: string; imageId: string; name: string; running: boolean; })[] | null; detail: string; environment: string; extra: Record<string, string> | null; findings: ({ advisory: string; bucket: string; fixed: string; id: string; installed: string; kev: boolean; package: string; status: string; })[] | null; finishedAt: string | null; host: { bootAfter: string | null; bootBefore: string | null; containers: string[] | null; failed: string[] | null; other: string[] | null; pending: boolean; reboot: string; restarted: string[] | null; } | null; index: number; manual: string[] | null; procedure: string; remaining: string[] | null; resolved: string[] | null; rollback: { attempted: boolean; condition: string; result: string; }; startedAt: string | null; status: string; target: string; })[] | null; };
export type RemoteInstance = { ca?: string; createdAt?: string; id?: string; name?: string; requireApprovals?: number; requireCi?: boolean; token?: string; url?: string; };
export type Removed = { removed: number; };
export type ReplicaList = { current: string; highAvailability: boolean; replicas: ({ current: boolean; id: string; role: string; seenAt: string; stale: boolean; startedAt: string; url: string; version: string; })[] | null; };
export type ReportDelivery = { actor: string; at: string; channel: string; id: string; kind: string; summary: string; };
export type ReportSent = { sent: string; };
export type Repository = { accountId?: string; autoDeploy?: boolean; branch?: string; commit?: string; composePath?: string; environmentId?: string; id?: string; lastCommit?: string; name?: string; project?: string; provider?: string; repositoryFiles?: boolean; syncedAt?: string; url?: string; version?: number; webhook?: boolean; };
export type ResourceAccess = { access: string; blocked: ({ expires: string | null; keys: number; role: string; source: string; status: string; userId: string; username: string; via: string; })[] | null; holders: ({ expires: string | null; keys: number; role: string; source: string; status: string; userId: string; username: string; via: string; })[] | null; notes: string[] | null; resource: string; };
export type ResourceDetails = { description?: string; links?: ({ title?: string; url?: string; })[] | null; tags?: string[] | null; };
export type ResourceExport = { toml: string; };
export type ResourceHolders = { holders: ({ level: string; role: string; sources: string[] | null; specific: string[] | null; userId: string; username: string; })[] | null; id: string; kind: string; mode: string; name: string; notes: string[] | null; };
export type ResourcePage = { items: ({ context: string; description: string; id: string; kind: string; links: ({ title: string; url: string; })[] | null; name: string; tags: string[] | null; })[] | null; kinds: Record<string, number> | null; limit: number; offset: number; tags: string[] | null; total: number; };
export type ResourcePlan = { commit: string; digest: string; files: string[] | null; sources: ({ commit: string; repository: string; })[] | null; steps: ({ action: string; adopt: boolean; after: string[] | null; current: string; deploy: boolean; desired: string; diff: string; environment: string; kind: string; name: string; notes: string[] | null; })[] | null; summary: Record<string, number> | null; };
export type ResourceSync = { appliedAt: string; appliedCommit: string; appliedDigest: string; id: string; name: string; path: string; planCommit: string; planDigest: string; plannedAt: string; prune: boolean; repositoryId: string; summary: Record<string, number> | null; version: number; };
export type ResourceSyncInput = { name: string; path?: string; prune?: boolean; repositoryId: string; version?: number; };
export type ResourceType = { builtin: boolean; description: string; id: string; name: string; schema: Record<string, unknown> | null; testable: boolean; title: string; updatedAt: string | null; updatedBy: string; version: number; workspaceId: string; };
export type ResourceTypeInput = { description?: string; name: string; schema: Record<string, unknown> | null; title?: string; version?: number; workspaceId?: string; };
export type ResponderInput = { page?: boolean; role?: string; userId: string; };
export type ReviewClosed = { next: string; suspended: string[]; };
export type ReviewDecision = { decision: string; note?: string; };
export type ReviewInput = { dueDays: number; name: string; providerId?: string; repeatDays?: number; role?: string; workspace?: string; };
export type ReviewStarted = { accounts: number; id: string; };
export type Revoked = { revoked: number; };
export type RoleInput = { role: string; };
export type RoleMapping = { allowAdmin: boolean; approvedBy: string; conditions: ({ claim: string; op: string; values: string[] | null; })[] | null; createdAt: string; createdBy: string; effect: string; group: string; id: string; note: string; provider: string; providerId: string; role: string; status: string; target: string; targetName: string; };
export type RoleMappingInput = { allowAdmin?: boolean; conditions?: ({ claim?: string; op?: string; values?: string[] | null; })[] | null; effect?: string; group: string; note?: string; providerId: string; role: string; target?: string; };
export type RoleResult = { role: string; source: string; };
export type RoleTemplate = { assignments: ({ assignedAt: string; assignedBy: string; expiresAt: string | null; principal: string; principalName: string; })[] | null; builtin: boolean; createdBy: string; description: string; id: string; name: string; permissions: ({ kind: string; level: string; specific: string[] | null; target: string; })[] | null; rights: string[] | null; version: number; };
export type RoleTemplateInput = { description?: string; name?: string; permissions?: ({ kind?: string; level?: string; specific?: string[] | null; target?: string; })[] | null; rights?: string[] | null; version?: number; };
export type RotationInput = { overlapHours?: number; };
export type RouteFile = { content: string; contentType: string; path: string; size: number; };
export type RouteFileUpload = { files: ({ content?: string; contentType?: string; path?: string; size?: number; })[]; };
export type RouteSecret = { secret: string; };
export type RuleTest = { alertId?: number; details?: Record<string, string> | null; level?: string; source?: string; title?: string; type?: string; };
export type RuleTestResult = { action: string; dedupKey: string; escalationPolicyId: string; joinNumber: number; matched: { action: string; assetId: string; autoResolve: boolean; builtin: string; conditions: { assets: string[] | null; detailEquals: Record<string, string> | null; environments: string[] | null; fixAvailable: boolean | null; folders: string[] | null; integrations: string[] | null; items: string[] | null; kev: boolean | null; labelMatchers: ({ label: string; op: string; value: string; })[] | null; minCvss: number; minLevel: string; minSeverity: number; monitorTags: string[] | null; monitors: string[] | null; owners: string[] | null; projects: string[] | null; sourceMatches: string[] | null; stacks: string[] | null; stages: string[] | null; tags: string[] | null; types: string[] | null; workspace: string; }; enabled: boolean; escalationPolicyId: string; groupKey: string; groupMinutes: number | null; id: string; name: string; position: number; severity: number; source: string; stop: boolean; title: string; updatedAt: string; version: number; } | null; severity: number; title: string; };
export type RunLink = { createdAt: string; createdBy: string; expiresAt: string; url: string; };
export type RunLinkInput = { hours?: number; };
export type RunRequest = { override?: string; procedures?: Record<string, string> | null; when: string; };
export type Runbook = { can: string[] | null; definition: { steps: ({ answers: ({ label: string; pass: boolean; })[] | null; arguments: Record<string, unknown> | null; body: string; changes: boolean | null; fields: ({ choices: string[] | null; label: string; name: string; required: boolean; type: string; })[] | null; groups: string[] | null; hours: number; id: string; item: string; kind: string; minutes: number; noteRequired: boolean; onFail: string; optional: boolean; passWhen: string; roles: string[] | null; section: string; title: string; })[] | null; } | null; deletedAt: string | null; description: string; draft: { steps: ({ answers: ({ label: string; pass: boolean; })[] | null; arguments: Record<string, unknown> | null; body: string; changes: boolean | null; fields: ({ choices: string[] | null; label: string; name: string; required: boolean; type: string; })[] | null; groups: string[] | null; hours: number; id: string; item: string; kind: string; minutes: number; noteRequired: boolean; onFail: string; optional: boolean; passWhen: string; roles: string[] | null; section: string; title: string; })[] | null; } | null; draftAt: string | null; draftBy: string; folderId: string | null; id: string; lastRun: { id: string; number: number; progress: { current: string; done: number; total: number; }; startedAt: string; state: string; } | null; links: ({ kind: string; name: string; ref: string; })[] | null; name: string; openRuns: number; owner: string; published: number; updatedAt: string; version: number; workspaceId: string; };
export type RunbookFinish = { failed?: boolean; note?: string; rev?: number; };
export type RunbookInput = { description?: string; draft?: { steps?: ({ answers?: ({ label?: string; pass?: boolean; })[] | null; arguments?: Record<string, unknown> | null; body?: string; changes?: boolean | null; fields?: ({ choices?: string[] | null; label?: string; name?: string; required?: boolean; type?: string; })[] | null; groups?: string[] | null; hours?: number; id?: string; item?: string; kind?: string; minutes?: number; noteRequired?: boolean; onFail?: string; optional?: boolean; passWhen?: string; roles?: string[] | null; section?: string; title?: string; })[] | null; } | null; folderId?: string | null; name: string; version?: number; workspaceId?: string; };
export type RunbookLinks = { links: ({ kind?: string; name?: string; ref?: string; })[] | null; };
export type RunbookOutput = { output: string; state: string; };
export type RunbookPublish = { changeNote?: string; version: number; };
export type RunbookRun = { can: string[] | null; current: number; definition: { steps: ({ answers: ({ label: string; pass: boolean; })[] | null; arguments: Record<string, unknown> | null; body: string; changes: boolean | null; fields: ({ choices: string[] | null; label: string; name: string; required: boolean; type: string; })[] | null; groups: string[] | null; hours: number; id: string; item: string; kind: string; minutes: number; noteRequired: boolean; onFail: string; optional: boolean; passWhen: string; roles: string[] | null; section: string; title: string; })[] | null; } | null; finishNote: string; finishedAt: string | null; finishedBy: string; id: string; incident: { id: string; number: number; } | null; inputs: Record<string, unknown> | null; number: number; participants: string[] | null; progress: { current: string; done: number; total: number; }; rev: number; runbookId: string; runbookName: string; startedAt: string; startedBy: string; state: string; steps: ({ actor: string; answer: unknown; approvalId: string; attempt: number; attempts: ({ actor: string; answer: unknown; attempt: number; finishedAt: string | null; jobId: string; message: string; note: string; startedAt: string | null; state: string; })[] | null; claimedBy: string; finishedAt: string | null; jobId: string; message: string; note: string; output: string; position: number; result: unknown; startedAt: string | null; state: string; stepId: string; })[] | null; subject: { id: string; kind: string; name: string; serverId: string; } | null; test: boolean; title: string; version: number; workspaceId: string; };
export type RunbookRunList = { runs: ({ can: string[] | null; current: number; definition: { steps: ({ answers: ({ label: string; pass: boolean; })[] | null; arguments: Record<string, unknown> | null; body: string; changes: boolean | null; fields: ({ choices: string[] | null; label: string; name: string; required: boolean; type: string; })[] | null; groups: string[] | null; hours: number; id: string; item: string; kind: string; minutes: number; noteRequired: boolean; onFail: string; optional: boolean; passWhen: string; roles: string[] | null; section: string; title: string; })[] | null; } | null; finishNote: string; finishedAt: string | null; finishedBy: string; id: string; incident: { id: string; number: number; } | null; inputs: Record<string, unknown> | null; number: number; participants: string[] | null; progress: { current: string; done: number; total: number; }; rev: number; runbookId: string; runbookName: string; startedAt: string; startedBy: string; state: string; steps: ({ actor: string; answer: unknown; approvalId: string; attempt: number; attempts: ({ actor: string; answer: unknown; attempt: number; finishedAt: string | null; jobId: string; message: string; note: string; startedAt: string | null; state: string; })[] | null; claimedBy: string; finishedAt: string | null; jobId: string; message: string; note: string; output: string; position: number; result: unknown; startedAt: string | null; state: string; stepId: string; })[] | null; subject: { id: string; kind: string; name: string; serverId: string; } | null; test: boolean; title: string; version: number; workspaceId: string; })[] | null; };
export type RunbookStart = { draft?: boolean; incident?: string; subjectId?: string; subjectKind?: string; title?: string; };
export type RunbookStepInput = { answer?: string; note?: string; rev?: number; user?: string; values?: Record<string, unknown> | null; };
export type RunbookSuggestions = { runbooks: ({ can: string[] | null; description: string; name: string; reason: string; runbookId: string; score: number; })[] | null; runs: ({ can: string[] | null; current: number; definition: { steps: ({ answers: ({ label: string; pass: boolean; })[] | null; arguments: Record<string, unknown> | null; body: string; changes: boolean | null; fields: ({ choices: string[] | null; label: string; name: string; required: boolean; type: string; })[] | null; groups: string[] | null; hours: number; id: string; item: string; kind: string; minutes: number; noteRequired: boolean; onFail: string; optional: boolean; passWhen: string; roles: string[] | null; section: string; title: string; })[] | null; } | null; finishNote: string; finishedAt: string | null; finishedBy: string; id: string; incident: { id: string; number: number; } | null; inputs: Record<string, unknown> | null; number: number; participants: string[] | null; progress: { current: string; done: number; total: number; }; rev: number; runbookId: string; runbookName: string; startedAt: string; startedBy: string; state: string; steps: ({ actor: string; answer: unknown; approvalId: string; attempt: number; attempts: ({ actor: string; answer: unknown; attempt: number; finishedAt: string | null; jobId: string; message: string; note: string; startedAt: string | null; state: string; })[] | null; claimedBy: string; finishedAt: string | null; jobId: string; message: string; note: string; output: string; position: number; result: unknown; startedAt: string | null; state: string; stepId: string; })[] | null; subject: { id: string; kind: string; name: string; serverId: string; } | null; test: boolean; title: string; version: number; workspaceId: string; })[] | null; };
export type RunbookVersion = { changeNote: string; definition: { steps: ({ answers: ({ label: string; pass: boolean; })[] | null; arguments: Record<string, unknown> | null; body: string; changes: boolean | null; fields: ({ choices: string[] | null; label: string; name: string; required: boolean; type: string; })[] | null; groups: string[] | null; hours: number; id: string; item: string; kind: string; minutes: number; noteRequired: boolean; onFail: string; optional: boolean; passWhen: string; roles: string[] | null; section: string; title: string; })[] | null; } | null; publishedAt: string; publishedBy: string; version: number; };
export type RunbookVersionRef = { version: number; };
export type SBOMDocument = Record<string, unknown>;
export type SBOMImport = { content: string; name: string; };
export type SSHHost = { certExpires: string | null; enabled: boolean; environmentId: string; hostKey: string; lastError: string; logins: string[] | null; port: number; principals: string[] | null; requireSsh: boolean; state: string; updatedAt: string | null; updatedBy: string; };
export type SSHHostInput = { requireSsh: boolean; };
export type SSHLogin = { login: string; stepUp: boolean; };
export type SSHLoginRule = { createdAt: string; createdBy: string; id: string; logins: string[] | null; serverTags: string[] | null; stepUp: boolean; subject: string; subjectKind: string; subjectName: string; updatedAt: string; };
export type SSHLoginRuleInput = { logins: string[]; serverTags?: string[]; stepUp?: boolean; subject: string; subjectKind: string; };
export type SSHLoginsMine = { enabled: boolean; logins: SSHLogin[]; ready: boolean; requireSsh: boolean; };
export type SavedSearch = { createdAt: string; id: string; mine: boolean; name: string; pinned: boolean; query: string; scope: string; sharedWith: string[] | null; updatedAt: string; version: number; };
export type SavedSearchInput = { name?: string; pinned?: boolean; query?: string; scope?: string; sharedWith?: string[] | null; version?: number; };
export type SavedSearchList = { items: ({ createdAt: string; id: string; mine: boolean; name: string; pinned: boolean; query: string; scope: string; sharedWith: string[] | null; updatedAt: string; version: number; })[] | null; };
export type Schedule = { actionId: string; args: Record<string, unknown> | null; checkActionId: string; enabled: boolean; errorHandlerId: string; expression: string; failures: number; flowId: string; folderId: string | null; id: string; kind: string; missedPolicy: string; name: string; nextRun: string; owner: string; pollState: unknown; primary: boolean; procedureId: string; recoveryHandlerId: string; runAt: string | null; timezone: string; version: number; workspaceId: string; };
export type ScheduleInput = { actionId?: string; args?: Record<string, unknown>; checkActionId?: string; enabled?: boolean; errorHandlerId?: string; expression?: string; flowId?: string; kind?: "cron" | "once"; missedPolicy: "skip" | "once"; name: string; primary?: boolean; procedureId?: string; recoveryHandlerId?: string; runAt?: string; timezone?: string; version?: number; };
export type SchedulePreview = { expression: string; timezone: string; };
export type ScimConnector = { createdBy?: string; deprovision?: string; enabled?: boolean; groups?: number; id?: string; identityClaim?: string; lastError?: string; lastUsed?: string | null; name?: string; provider?: string; providerId?: string; token?: string; users?: number; version?: number; };
export type ScimReport = { drift: string[] | null; groups: number; users: Record<string, number> | null; };
export type ScimToken = { token: string; };
export type ScriptIsolation = { allowRun?: boolean; default?: { cpus?: number; hosts?: string[] | null; memoryMb?: number; mode?: string; network?: string; pids?: number; readOnlyRoot?: boolean; readPaths?: string[] | null; runtime?: string; user?: string; writePaths?: string[] | null; }; process?: string; required?: boolean; };
export type SearchCommands = { commands: ({ body: unknown; confirm: string; id: string; keywords: string[] | null; method: string; page: string; path: string; target: { id: string; name: string; type: string; } | null; title: string; })[] | null; };
export type SearchPage = { facets: Record<string, ({ count: number; label: string; value: string; })[] | null> | null; hits: ({ context: ({ id: string; name: string; type: string; })[] | null; detail: string; highlight: (number[] | null)[] | null; id: string; name: string; nav: { container: string; environmentId: string; link: string; plugin: string; stackId: string; tab: string; workspaceId: string; }; source: string; type: string; })[] | null; nextCursor: string; rebuilding: boolean; total: number; };
export type SearchRecentInput = { id?: string; type?: string; };
export type SearchResults = { commands: ({ body: unknown; confirm: string; id: string; keywords: string[] | null; method: string; page: string; path: string; target: { id: string; name: string; type: string; } | null; title: string; })[] | null; groups: ({ hits: ({ context: ({ id: string; name: string; type: string; })[] | null; detail: string; highlight: (number[] | null)[] | null; id: string; name: string; nav: { container: string; environmentId: string; link: string; plugin: string; stackId: string; tab: string; workspaceId: string; }; source: string; type: string; })[] | null; icon: string; label: string; more: boolean; type: string; })[] | null; rebuilding: boolean; };
export type SearchSettings = { auditQueryText?: boolean; };
export type SearchStatus = { blind: number; documents: number; generation: number; indexes: ({ name: string; ready: boolean; table: string; })[] | null; lag: number; lastError: string; lastReconcile: string | null; mismatches: number; outbox: number; rebuildDone: string | null; rebuildStarted: string | null; rebuilding: boolean; trigram: boolean; types: Record<string, number> | null; warning: string; };
export type SearchSuggestions = { values: ({ count: number; label: string; value: string; })[] | null; };
export type SearchTypes = { common: ({ facet: boolean; kind: string; label: string; name: string; ref: string; })[] | null; sources: string[] | null; types: ({ fields: ({ facet: boolean; kind: string; label: string; name: string; ref: string; })[] | null; icon: string; label: string; name: string; source: string; } | null)[] | null; };
export type Secret = { path: string; secret: string; };
export type SecretBackend = { config: { accessKeyId: string; address: string; authorityHost: string; caCert: string; clientId: string; endpoint: string; mount: string; namespace: string; region: string; roleId: string; tenantId: string; vaultUrl: string; }; default: boolean; hasSecret: boolean; id: string; kind: string; managed: boolean; name: string; prefixes: Record<string, string> | null; updatedAt: string; updatedBy: string; version: number; workspaces: string[] | null; };
export type SecretBackendInput = { config?: { accessKeyId?: string; address?: string; authorityHost?: string; caCert?: string; clientId?: string; endpoint?: string; mount?: string; namespace?: string; region?: string; roleId?: string; tenantId?: string; vaultUrl?: string; }; default?: boolean; kind: string; name: string; prefixes?: Record<string, string> | null; secret?: string; version?: number; workspaces?: string[] | null; };
export type SecretBackendTest = { key: string; };
export type SecretReferenceBackend = { available: boolean; kind: string; managed: boolean; message: string; name: string; prefix: string; };
export type SecretReferenceCreate = { data: Record<string, string> | null; path: string; workspaceId?: string; };
export type SecretReferenceCreated = { reference: string; version: number; };
export type SecretReferenceFolder = { folders: string[] | null; path: string; secrets: string[] | null; };
export type SecretReferenceKeys = { keys: string[] | null; path: string; updatedAt: string; version: number; };
export type SecretReferenceTest = { reference: string; workspaceId?: string; };
export type SecretReferenceTestResult = { backend: string; message: string; milliseconds: number; ok: boolean; reference: string; updatedAt: string; version: number; };
export type SecretStage = { bindPassword?: string; ca?: string; clientSecret?: string; };
export type SecurityInfo = { identities: ({ id: string; kind: string; name: string; })[]; localPassword: boolean; passkey: boolean; passkeys: ({ id: string; name: string; })[]; providers: ({ id: string; kind: string; name: string; })[]; recoveryRemaining: number; totp: boolean; };
export type SecurityPolicy = { historyDays?: number; idleMinutes?: number; maxElevationMinutes?: number; mfaRoles?: string[] | null; passwordless?: boolean; phishingResistantRoles?: string[] | null; sessionHours?: number; stepUpOperations?: string[] | null; twoPersonAdmin?: boolean; };
export type SecuritySummary = { activeElevations: number; activeWithoutMfa: number; administrators: number; adminsFromMappings: string[] | null; adminsWithoutMfa: string[] | null; dormantAdmins: string[] | null; emergencyAccounts: ({ active: boolean; hasFactor: boolean; username: string; verifiedAt: string | null; })[] | null; findings: string[] | null; localAdmins: number; mfaRequiredMissing: string[] | null; pendingElevations: number; staleProviders: string[] | null; suspiciousSignIns: number; unusedApiKeys: string[] | null; };
export type ServiceAccount = { createdAt: string; expiresAt: string | null; id: string; keys: number; lastUsed: string | null; name: string; owner: string; ownerId: string; purpose: string; role: string; roleSource: string; status: string; };
export type ServiceAccountInput = { expiresAt?: string | null; name?: string; ownerId: string; purpose: string; role: string; status?: string; };
export type ServiceKey = { createdAt: string; createdBy: string; expiresAt: string; id: string; lastUsed: string | null; name: string; role: string; rotatedFrom: string | null; source: string; };
export type ServiceKeyInput = { days: number; name: string; role?: string; };
export type ServiceLogArchive = { accessKey: string; bucket: string; enabled: boolean; endpoint: string; error: string; hasSecret: boolean; lastRun: string | null; objects: number; pathStyle: boolean; prefix: string; region: string; through: string | null; version: number; };
export type ServiceLogArchiveInput = { accessKey?: string; bucket?: string; clearSecret?: boolean; enabled?: boolean; endpoint?: string; pathStyle?: boolean; prefix?: string; region?: string; secretKey?: string; version?: number; };
export type ServiceLogLine = { at: string; id: number; level: string; message: string; source: string; };
export type ServiceLogSettings = { retentionDays?: number; };
export type Session = { address: string; amr: string[] | null; assurance: string; createdAt: string; current: boolean; expiresAt: string; id: string; lastSeen: string; method: string; userAgent: string; };
export type SessionAssurance = { amr: string[] | null; assurance: string; required: string; stepUpAt: string | null; };
export type Settings = { allowContainerRemoval?: boolean; inspectRole?: "viewer" | "operator" | "admin"; instanceName?: string; logsRole?: "viewer" | "operator" | "admin"; maskEnvironment?: boolean; refreshSeconds?: number; };
export type Setup = { password: string; setupToken: string; username: string; };
export type ShiftList = { final: ({ ends: string; layer: string; name: string; starts: string; userId: string; })[] | null; from: string; layers: Record<string, ({ ends: string; layer: string; name: string; starts: string; userId: string; })[] | null> | null; to: string; };
export type SignalInput = { alertId: number; };
export type SoftwareFleetPage = { indexed: string | null; items: ({ ecosystem: string; licenses: string[] | null; name: string; purl: string; servers: number; stacks: number; uses: ({ kind: string; resource: string; serverId: string; serverName: string; stack: string; stackId: string; })[] | null; version: string; })[] | null; servers: number; total: number; };
export type SoftwareInventory = { artifacts: ({ components: number; error: string; id: string; indexed: string | null; kind: string; name: string; os: string; uses: ({ kind: string; resource: string; serverId: string; serverName: string; stack: string; stackId: string; })[] | null; })[] | null; ecosystems: string[] | null; host: string; hostError: string; id: string; kind: string; name: string; packages: ({ artifactId: string; ecosystem: string; layer: string; licenses: string[] | null; name: string; purl: string; ref: string; source: string; version: string; })[] | null; scanned: string | null; serverId: string; total: number; };
export type Stack = { configuration: { additionalEnvFiles: ({ path: string; track: boolean; })[] | null; arguments: Record<string, string[] | null> | null; bindings: Record<string, string> | null; destroyBeforeDeploy: boolean; envFile: string; envFilePath: string; files: ({ content: string; name: string; })[] | null; git: { branch: string; commit: string; filePaths: string[] | null; reclone: boolean; repositoryId: string; runDirectory: string; } | null; hostFiles: string[] | null; ignoredServices: string[] | null; links: ({ label: string; url: string; })[] | null; preBuild: boolean; prePull: boolean; source: string; webhook: { auth: string; enabled: boolean; forceDeploy: boolean; } | null; workingDirectory: string; }; definition: string; environmentId: string; gitCommit: string; gitLatest: string; id: string; name: string; services: ({ build: boolean; image: string; name: string; })[] | null; updated: string; version: number; webhookSecret: boolean; };
export type StackConfiguration = { additionalEnvFiles: ({ path: string; track: boolean; })[] | null; arguments: Record<string, string[] | null> | null; bindings: Record<string, string> | null; destroyBeforeDeploy: boolean; envFile: string; envFilePath: string; files: ({ content: string; name: string; })[] | null; git: { branch: string; commit: string; filePaths: string[] | null; reclone: boolean; repositoryId: string; runDirectory: string; } | null; hostFiles: string[] | null; ignoredServices: string[] | null; links: ({ label: string; url: string; })[] | null; preBuild: boolean; prePull: boolean; source: "" | "editor" | "host" | "git"; webhook: { auth: string; enabled: boolean; forceDeploy: boolean; } | null; workingDirectory: string; };
export type StackDriftFile = { commit: string; env: boolean; git: string | null; gitError: string; gitLabel: string; path: string; server: string | null; serverError: string; };
export type StackDriftSummary = { behind: number; behindUnknown: boolean; checkedAt: string | null; compared: string; counts: Record<string, number> | null; deployed: string; directory: string; diskCommit: string; diskSource: string; error: string; filesChecked: number; head: string; items: ({ actual: string; asset: string; assetName: string; category: string; desired: string; detector: string; diff: string; environmentId: string; firstSeen: string; fixes: string[] | null; id: string; key: string; kind: string; lastSeen: string; pending: boolean; resolvedAt: string | null; })[] | null; note: string; pinned: string; };
export type StackGitInfo = { behind: number; branch: string; deployed: { author: string; message: string; sha: string; time: string; url: string; } | null; deployedAt: string | null; deployedBy: string; deployments: ({ actor: string; branch: string; commit: string; config: string; deployedAt: string; env: ({ content: string; path: string; })[] | null; files: ({ content: string; path: string; })[] | null; id: number; rendered: boolean; })[] | null; fetchedAt: string; files: ({ deployed: string | null; deployedError: string; kind: string; latest: string | null; latestError: string; missingAtLatest: boolean; path: string; })[] | null; latest: { author: string; message: string; sha: string; time: string; url: string; } | null; pinned: string; repository: string; repositoryId: string; revealed: boolean; runDirectory: string; unknown: boolean; url: string; };
export type StackInput = { configuration?: StackConfiguration; definition?: string; environmentId: string; import?: boolean; name: string; version?: number; };
export type StackRun = { services?: string[]; version?: number; };
export type StackServices = { health: string; services: ComposeService[]; };
export type StackSource = { files: string[] | null; git: { branch: string; deployed: string; latest: string; pinned: string; repository: string; repositoryId: string; runDirectory: string; url: string; } | null; hostFiles: string[] | null; mode: string; owner: { appliedAt: string | null; appliedCommit: string; branch: string; drift: boolean; gitOnly: boolean; id: string; kind: string; name: string; path: string; repository: string; url: string; } | null; updated: string; version: number; };
export type StackStatus = { containers: number; health: string; id: string; lastDeploy: { finished: string; state: string; } | null; running: number; state: string; };
export type StackValue = { name: string; reference: boolean; secret: boolean; value: string; version: number; };
export type StackValueInput = { reference?: boolean; secret?: boolean; value?: string; version: number; };
export type StackWebhook = { deploy: string; refresh: string; secret: string; };
export type StackWebhookSecretInput = { secret?: string; };
export type Stats = { at: string; blockRead: number; blockWrite: number; cpu: number; memoryLimit: number; memoryPercent: number; memoryUsed: number; networkRx: number; networkTx: number; networks: ({ name: string; rxBytes: number; rxDropped: number; rxErrors: number; rxPackets: number; txBytes: number; txDropped: number; txErrors: number; txPackets: number; })[] | null; pids: number; };
export type StatusDesign = { draft: { author: string; css: string; template: string; theme: string; updatedAt: string; version: number | null; } | null; published: { author: string; css: string; template: string; theme: string; updatedAt: string; version: number | null; } | null; reference: { classes: ({ description: string; selector: string; })[] | null; slots: ({ attributes: ({ description: string; name: string; values: string; })[] | null; description: string; example: string; name: string; })[] | null; variables: ({ description: string; name: string; })[] | null; }; starters: ({ css: string; description: string; id: string; name: string; template: string; theme: string; })[] | null; };
export type StatusDesignDraft = { draft: { author: string; css: string; template: string; theme: string; updatedAt: string; version: number | null; }; findings: ({ column: number; kind: string; line: number; message: string; })[] | null; };
export type StatusDesignInput = { css?: string; template?: string; theme?: string; };
export type StatusDesignPreview = { findings: ({ column: number; kind: string; line: number; message: string; })[] | null; html: string; };
export type StatusDesignPublishInput = { expectedDraftUpdatedAt: string; };
export type StatusDesignPublished = { published: { author: string; css: string; template: string; theme: string; updatedAt: string; version: number | null; }; };
export type StatusDesignVersion = { author: string; createdAt: string; theme: string; version: number; };
export type StatusDomain = { auto: boolean; certificate: { error: string; issuer: string; mode: string; notAfter: string | null; state: string; } | null; check: { advice: string[] | null; dns: { cloudflare: { a: string[] | null; aaaa: string[] | null; cname: string; error: string; }; google: { a: string[] | null; aaaa: string[] | null; cname: string; error: string; }; system: { a: string[] | null; aaaa: string[] | null; cname: string; error: string; }; }; pointsAtCore: boolean; proxied: string; routing: { error: string; ok: boolean; status: number; via: string; }; targets: string[] | null; txt: { found: boolean; ok: boolean; }; }; checkedAt: string | null; hostname: string; id: string; state: string; tls: string; token: string; verifiedAt: string | null; };
export type StatusDomainInput = { hostname: string; sameSite?: boolean; tls?: string; };
export type StatusDomainTLS = { tls: string; };
export type StatusPage = { assets: ({ contentType: string; id: string; name: string; size: number; })[] | null; css: string; description: string; footer: string; groups: ({ id: string; monitors: ({ displayName: string; monitorId: string; showUrl: boolean; })[] | null; name: string; })[] | null; id: string; logo: string | null; monitorCount: number; name: string; options: { analytics: { id: string; integrity: string; provider: string; url: string; } | null; embed: boolean; externalImages: boolean; incidentDays: number; noindex: boolean; refreshSeconds: number; showCertExpiry: boolean; showDetails: boolean; showPoweredBy: boolean; showTags: boolean; }; published: boolean; slug: string; theme: string; title: string; updatedAt: string; version: number; };
export type StatusPageAsset = { contentType: string; id: string; name: string; size: number; };
export type StatusPageAssetInput = { data: string; name?: string; };
export type StatusPageInput = { css?: string; description?: string; footer?: string; groups?: ({ id?: string; monitors?: ({ displayName?: string; monitorId?: string; showUrl?: boolean; })[] | null; name?: string; })[] | null; logo?: string | null; name?: string; options?: { analytics?: { id?: string; integrity?: string; provider?: string; url?: string; } | null; embed?: boolean; externalImages?: boolean; incidentDays?: number; noindex?: boolean; refreshSeconds?: number; showCertExpiry?: boolean; showDetails?: boolean; showPoweredBy?: boolean; showTags?: boolean; }; published?: boolean; slug: string; theme?: string; title: string; version?: number; };
export type StatusPageLink = { body?: string; monitorIds?: string[] | null; pageIds?: string[] | null; state?: string; title?: string; uptimeIncidentId?: string; };
export type StepCAInit = { recoveryKit: StepCARecoveryKit; status: StepCAStatus; warning: string; };
export type StepCAInitInput = { installation?: string; };
export type StepCARecoveryKit = { password: string; rootFingerprint: string; sshHostCa: string; sshUserCa: string; };
export type StepCASettings = { access: string; address?: string; agentLifetimeDays: number; useAgents: boolean; useSsh: boolean; };
export type StepCAStatus = { access: string; address: string; agentLifetimeDays: number; builtInActive: boolean; checkedAt: string | null; detail: string; environment: string; healthyAt: string | null; initializedAt: string | null; initializedBy: string; installation: string; installations: ({ address: string; environment: string; id: string; status: string; })[] | null; intermediate: { fingerprint: string; notAfter: string; subject: string; } | null; issuerReady: boolean; migration: { builtIn: number; requested: number; servers: number; stepCa: number; } | null; pendingRevocations: number; root: { fingerprint: string; notAfter: string; subject: string; } | null; sshFailed: number; sshHostCa: string; sshHosts: number; sshUserCa: string; state: string; updatedAt: string | null; updatedBy: string; useAgents: boolean; useSsh: boolean; };
export type StepUpFinish = { challenge?: string; code?: string; password?: string; };
export type StepUpInput = { operation?: string; };
export type StepUpOptions = { challenge: string; options: Record<string, unknown>; passkey: boolean; password: boolean; totp: boolean; };
export type StepUpResult = { assurance: string; method: string; proof: string; };
export type StorageFile = { contentType: string; s3: string; size: number; };
export type StorageListing = { next: string; objects: ({ contentType: string; key: string; modified: string; readAt: string | null; readJob: string | null; reads: number; size: number; writtenAt: string | null; writtenBy: string; writtenJob: string | null; })[] | null; };
export type Summary = { alerts: { critical: number; open: number; }; automation: { failing: number; total: number; waiting: number; } | null; backups: { attention: number; failing: number; policies: number; } | null; certificates: { expiring: number; } | null; environments: { docker: number; kubernetes: number; total: number; }; executions: { failed: number; queued: number; running: number; succeeded: number; } | null; generatedAt: string; imageUpdates: { containers: number; images: number; }; schedules: { enabled: number; failed: number; } | null; servers: { asleep: number; offline: number; online: number; revoked: number; total: number; }; };
export type SuperAdminInput = { superAdmin?: boolean; };
export type Swarm = { checkedAt: string | null; clusterId: string; createdAt: string; createdBy: string; description: string; health: string; healthSummary: string; id: string; managers: ({ environmentId: string; name: string; })[] | null; name: string; version: number; };
export type SwarmConfig = { base: string; binary: boolean; createdAt: string; data: string | null; driver: string; id: string; labels: Record<string, string> | null; name: string; stack: string; templating: string; updatedAt: string; usedBy: string[] | null; version: number; };
export type SwarmConfigInput = { data?: string; driver?: string; driverOptions?: Record<string, string> | null; labels?: Record<string, string> | null; name: string; templating?: string; };
export type SwarmConverted = { id: string; input: { args: string[] | null; command: string[] | null; configs: ({ gid: string; mode: string; name: string; target: string; uid: string; })[] | null; containerLabels: Record<string, string> | null; env: string[] | null; image: string; labels: Record<string, string> | null; mode: string; mounts: ({ readOnly: boolean; source: string; target: string; type: string; })[] | null; name: string; networks: ({ aliases: string[] | null; target: string; })[] | null; placement: { constraints: string[] | null; maxReplicas: number; preferences: string[] | null; }; ports: ({ mode: string; protocol: string; published: number; target: number; })[] | null; replicas: number | null; resources: { cpuLimit: number; cpuReservation: number; memoryLimit: number; memoryReservation: number; pidsLimit: number; }; restart: { condition: string; delay: string; maxAttempts: number; window: string; }; rollback: { delay: string; failureAction: string; monitor: string; order: string; parallelism: number; }; secrets: ({ gid: string; mode: string; name: string; target: string; uid: string; })[] | null; update: { delay: string; failureAction: string; monitor: string; order: string; parallelism: number; }; user: string; version: number; workdir: string; }; skipped: string[] | null; warnings: string[] | null; };
export type SwarmFromContainer = { container?: string; deployment?: { args?: string[] | null; bindings?: Record<string, string> | null; build?: string; command?: string[] | null; env?: string[] | null; image?: string; labels?: Record<string, string> | null; mounts?: ({ readOnly?: boolean; source?: string; target?: string; type?: string; })[] | null; name?: string; network?: string; ports?: ({ bind?: string; container?: number; host?: number; protocol?: string; })[] | null; pull?: boolean; restart?: string; start?: boolean; } | null; environmentId?: string; name?: string; networks?: ({ aliases?: string[] | null; target?: string; })[] | null; preview?: boolean; replicas?: number | null; };
export type SwarmHealth = { checkedAt: string; clusterId: string; engineVersion: string; managers: ({ environmentId: string; error: string; leader: boolean; name: string; nodeId: string; reachable: boolean; })[] | null; nodes: { down: number; drained: number; managers: number; managersReachable: number; paused: number; ready: number; total: number; }; problems: string[] | null; quorum: boolean; services: number; servicesDegraded: number; state: string; summary: string; tasks: { completed: number; desired: number; running: number; }; via: string; };
export type SwarmInput = { description?: string; managers: string[] | null; name: string; version?: number; };
export type SwarmJoin = { address: string; manager: string; worker: string; };
export type SwarmLabels = { labels?: Record<string, string> | null; version?: number; };
export type SwarmNetwork = { attachable: boolean; created: string; driver: string; encrypted: boolean; id: string; ingress: boolean; internal: boolean; labels: Record<string, string> | null; name: string; options: Record<string, string> | null; services: string[] | null; stack: string; subnets: ({ gateway: string; subnet: string; })[] | null; };
export type SwarmNetworkInput = { attachable?: boolean; driver?: string; encrypted?: boolean; internal?: boolean; labels?: Record<string, string> | null; name: string; options?: Record<string, string> | null; subnets?: ({ gateway?: string; subnet?: string; })[] | null; };
export type SwarmNode = { addr: string; architecture: string; availability: string; cpus: number; createdAt: string; engineLabels: Record<string, string> | null; engineVersion: string; hostname: string; id: string; labels: Record<string, string> | null; leader: boolean; managerAddr: string; memory: number; message: string; os: string; reachability: string; role: string; state: string; updatedAt: string; version: number; via: boolean; };
export type SwarmNodeInput = { availability?: string; labels?: Record<string, string> | null | null; role?: string; };
export type SwarmRotate = { data: string; labels?: Record<string, string> | null; removeOld?: boolean; };
export type SwarmRotation = { failed: Record<string, string> | null; id: string; name: string; removed: boolean; retained: string; updated: string[] | null; };
export type SwarmSaved = { swarm: Swarm; warnings: string[]; };
export type SwarmScale = { replicas: number; };
export type SwarmSecret = { base: string; binary: boolean; createdAt: string; data: string | null; driver: string; id: string; labels: Record<string, string> | null; name: string; stack: string; templating: string; updatedAt: string; usedBy: string[] | null; version: number; };
export type SwarmSecretInput = { data?: string; driver?: string; driverOptions?: Record<string, string> | null; labels?: Record<string, string> | null; name: string; templating?: string; };
export type SwarmService = { completed: number; createdAt: string; desired: number; id: string; image: string; labels: Record<string, string> | null; mode: string; name: string; ports: ({ mode: string; protocol: string; published: number; target: number; })[] | null; replicas: number | null; rollback: boolean; running: number; stack: string; updateDetail: string; updateState: string; updatedAt: string; version: number; };
export type SwarmServiceDetail = { completed: number; createdAt: string; desired: number; id: string; image: string; input: { args: string[] | null; command: string[] | null; configs: ({ gid: string; mode: string; name: string; target: string; uid: string; })[] | null; containerLabels: Record<string, string> | null; env: string[] | null; image: string; labels: Record<string, string> | null; mode: string; mounts: ({ readOnly: boolean; source: string; target: string; type: string; })[] | null; name: string; networks: ({ aliases: string[] | null; target: string; })[] | null; placement: { constraints: string[] | null; maxReplicas: number; preferences: string[] | null; }; ports: ({ mode: string; protocol: string; published: number; target: number; })[] | null; replicas: number | null; resources: { cpuLimit: number; cpuReservation: number; memoryLimit: number; memoryReservation: number; pidsLimit: number; }; restart: { condition: string; delay: string; maxAttempts: number; window: string; }; rollback: { delay: string; failureAction: string; monitor: string; order: string; parallelism: number; }; secrets: ({ gid: string; mode: string; name: string; target: string; uid: string; })[] | null; update: { delay: string; failureAction: string; monitor: string; order: string; parallelism: number; }; user: string; version: number; workdir: string; }; labels: Record<string, string> | null; mode: string; name: string; ports: ({ mode: string; protocol: string; published: number; target: number; })[] | null; replicas: number | null; rollback: boolean; running: number; stack: string; tasks: ({ containerId: string; desiredState: string; error: string; exitCode: number | null; id: string; image: string; message: string; node: string; nodeId: string; service: string; serviceId: string; slot: number; state: string; timestamp: string; })[] | null; updateDetail: string; updateState: string; updatedAt: string; version: number; };
export type SwarmServiceInput = { args?: string[] | null; command?: string[] | null; configs?: ({ gid?: string; mode?: string; name?: string; target?: string; uid?: string; })[] | null; containerLabels?: Record<string, string> | null; env?: string[] | null; image: string; labels?: Record<string, string> | null; mode?: string; mounts?: ({ readOnly?: boolean; source?: string; target?: string; type?: string; })[] | null; name: string; networks?: ({ aliases?: string[] | null; target?: string; })[] | null; placement?: { constraints?: string[] | null; maxReplicas?: number; preferences?: string[] | null; }; ports?: ({ mode?: string; protocol?: string; published?: number; target?: number; })[] | null; replicas?: number | null; resources?: { cpuLimit?: number; cpuReservation?: number; memoryLimit?: number; memoryReservation?: number; pidsLimit?: number; }; restart?: { condition?: string; delay?: string; maxAttempts?: number; window?: string; }; rollback?: { delay?: string; failureAction?: string; monitor?: string; order?: string; parallelism?: number; }; secrets?: ({ gid?: string; mode?: string; name?: string; target?: string; uid?: string; })[] | null; update?: { delay?: string; failureAction?: string; monitor?: string; order?: string; parallelism?: number; }; user?: string; version?: number; workdir?: string; };
export type SwarmServiceSaved = { id: string; warnings: string[]; };
export type SwarmStack = { configs: number; desired: number; lastJob: string; name: string; networks: number; running: number; saved: boolean; secrets: number; services: number; updatedAt: string | null; updatedBy: string; };
export type SwarmStackDetail = { configList: ({ detail: string; id: string; name: string; })[] | null; configs: number; definition: { compose: string; prune: boolean; resolveImage: string; variables: Record<string, string> | null; } | null; desired: number; lastJob: string; name: string; networkList: ({ detail: string; id: string; name: string; })[] | null; networks: number; running: number; saved: boolean; secretList: ({ detail: string; id: string; name: string; })[] | null; secrets: number; serviceList: ({ completed: number; createdAt: string; desired: number; id: string; image: string; labels: Record<string, string> | null; mode: string; name: string; ports: ({ mode: string; protocol: string; published: number; target: number; })[] | null; replicas: number | null; rollback: boolean; running: number; stack: string; updateDetail: string; updateState: string; updatedAt: string; version: number; })[] | null; services: number; tasks: ({ containerId: string; desiredState: string; error: string; exitCode: number | null; id: string; image: string; message: string; node: string; nodeId: string; service: string; serviceId: string; slot: number; state: string; timestamp: string; })[] | null; updatedAt: string | null; updatedBy: string; };
export type SwarmStackInput = { compose: string; name: string; prune?: boolean; resolveImage?: string; variables?: Record<string, string> | null; };
export type SwarmStackRemoved = { failed: string[]; removed: string[]; };
export type SwarmTasks = { desired: Record<string, number> | null; states: Record<string, number> | null; tasks: ({ containerId: string; desiredState: string; error: string; exitCode: number | null; id: string; image: string; message: string; node: string; nodeId: string; service: string; serviceId: string; slot: number; state: string; timestamp: string; })[] | null; };
export type SwarmVolumeAvailability = { availability: string; };
export type SwarmVolumeInput = { availability?: string; driver: string; group?: string; labels?: Record<string, string> | null; limitBytes?: number; name: string; options?: Record<string, string> | null; requiredBytes?: number; scope?: string; sharing?: string; };
export type SwarmVolumes = { cluster: ({ availability: string; capacityBytes: number; createdAt: string; driver: string; group: string; id: string; labels: Record<string, string> | null; limitBytes: number; name: string; published: ({ node: string; state: string; })[] | null; requiredBytes: number; scope: string; services: string[] | null; sharing: string; version: number; })[] | null; local: ({ name: string; services: string[] | null; })[] | null; supported: boolean; };
export type SyncResult = { changed: boolean; changes: ({ after: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; before: { folder: string; kind: string; name: string; spec: Record<string, unknown> | null; } | null; diff: string; error: string; kind: string; name: string; notes: string[] | null; op: string; })[] | null; commit: string; };
export type TLSACME = { acceptTerms?: boolean; domains?: string[] | null; email?: string; enabled: boolean; version: number; };
export type TLSACMEStatus = { available: boolean; directory: string; domains: string[] | null; email: string; enabled: boolean; names: ({ domain: string; error: string; nextAttempt: string | null; notAfter: string | null; source: string; state: string; })[] | null; source: string; suggested: string; updatedAt: string | null; updatedBy: string; version: number; };
export type TLSGenerate = { days?: number; hostnames: string[] | null; version: number; };
export type TLSRotate = { action: "stage" | "activate" | "cancel"; version: number; };
export type TLSStatus = { acme: { available: boolean; directory: string; domains: string[] | null; email: string; enabled: boolean; names: ({ domain: string; error: string; nextAttempt: string | null; notAfter: string | null; source: string; state: string; })[] | null; source: string; suggested: string; updatedAt: string | null; updatedBy: string; version: number; }; authority: { chain: number; dnsNames: string[] | null; fingerprint: string; ipAddresses: string[] | null; issuer: string; notAfter: string; notBefore: string; selfSigned: boolean; subject: string; } | null; authorityConstrained: boolean; certFile: string; certificate: { chain: number; dnsNames: string[] | null; fingerprint: string; ipAddresses: string[] | null; issuer: string; notAfter: string; notBefore: string; selfSigned: boolean; subject: string; } | null; enabled: boolean; error: string; hostnames: string[] | null; hsts: string; keyFile: string; nextAuthority: { chain: number; dnsNames: string[] | null; fingerprint: string; ipAddresses: string[] | null; issuer: string; notAfter: string; notBefore: string; selfSigned: boolean; subject: string; } | null; nextAuthorityAt: string | null; plainHttp: Record<string, { count: number; last: string | null; }> | null; serving: boolean; source: string; trusted: boolean; updatedAt: string | null; updatedBy: string; version: number; warnings: string[] | null; };
export type TLSUpload = { certificate: string; key: string; version: number; };
export type TOTPEnrollment = { challenge: string; secret: string; uri: string; };
export type TOTPFinish = { challenge: string; code: string; };
export type Telemetry = { collector: string; enabled: boolean; error: string; lastReport: { agentPlatforms: Record<string, string> | null; arch: string; counts: Record<string, string> | null; database: string; features: Record<string, boolean> | null; installation: string; os: string; schema: number; version: string; } | null; sentAt: string | null; version: number; };
export type TelemetryInput = { collector: string; enabled?: boolean; version: number; };
export type TelemetryReport = { agentPlatforms: Record<string, string> | null; arch: string; counts: Record<string, string> | null; database: string; features: Record<string, boolean> | null; installation: string; os: string; schema: number; version: string; };
export type TerminalCommand = { command: string; timeoutSeconds?: number; };
export type TerminalInput = { cols?: number; container?: string; environmentId: string; login?: string; name?: string; rows?: number; shell?: string; target: "server" | "container"; };
export type TerminalResult = { exitCode: number | null; output: string; timedOut: boolean; };
export type TerminalSession = { attached: number; container: string; createdAt: string; environment: string; environmentId: string; exitCode: number | null; id: string; lastActivity: string; login: string; name: string; owner: string; ownerId: string; shell: string; state: "starting" | "running" | "exited"; target: "server" | "container"; };
export type TerminalSettings = { containerEnabled: boolean; defaultShell: string; idleMinutes: number; serverEnabled: boolean; };
export type TextSearchPage = { histogram: { counts: number[] | null; from: string; step: string; } | null; items: ({ at: string; fields: Record<string, string> | null; id: string; level: string; line: string; link: string; live: boolean; matches: (number[] | null)[] | null; server: { id: string; name: string; type: string; } | null; source: string; title: string; })[] | null; nextCursor: string; notes: string[] | null; partial: boolean; };
export type Thresholds = { cpuCritical: number; cpuWarning: number; diskCritical: number; diskWarning: number; memoryCritical: number; memoryWarning: number; };
export type TimelineEntry = { at: string; detail: string; jobId: string; jobState: string; name: string; outcome: string; runState: string; scheduleId: string; target: string; upcoming: boolean; };
export type TimelinePage = { before: string; items: ({ actor: string; at: string; data: Record<string, unknown> | null; event: { actorId: string; actorKind: string; actorName: string; at: string; body: string; data: Record<string, unknown> | null; deleted: boolean; editedAt: string | null; id: number; kind: string; pinned: boolean; } | null; kind: string; link: string; outcome: string; source: string; title: string; })[] | null; };
export type Timestamp = string;
export type TokenExchange = { minutes?: number; token: string; };
export type TokenExchanged = { expiresAt: string; key: string; role: string; serviceAccount: string; };
export type TokenRevocation = { id?: string; jti?: string; reason?: string; revokedAt?: string; revokedBy?: string; subject?: string; until?: string; };
export type TokenTest = { claims: Record<string, unknown> | null; error: string; ok: boolean; role: string; rule: number; serviceAccount: string; subject: string; };
export type TokenTestInput = { token: string; };
export type Trigger = { actionId: string; address: string; argument: string; config: Record<string, unknown> | null; description: string; enabled: boolean; endpoint: string; events: number; flowId: string; folderId: string | null; id: string; kind: string; lastError: string; lastEventAt: string | null; name: string; owner: string; secret: string; status: string; version: number; workspaceId: string; };
export type TriggerInput = { actionId?: string; argument?: string; config?: Record<string, unknown>; description?: string; enabled?: boolean; flowId?: string; kind: string; name: string; secret?: string; version?: number; workspaceId?: string; };
export type URL = { url: string; };
export type UptimeApplied = { monitors: number; };
export type UptimeBadge = string;
export type UptimeBeat = { at: string; important: boolean; latencyMs: number | null; message: string; status: number; vantage: string; };
export type UptimeBulk = { action: string; ids: string[]; };
export type UptimeDockerCheck = { apiVersion: string; containers: number; ok: boolean; public: boolean; steps: ({ id: string; message: string; name: string; state: string; })[] | null; version: string; };
export type UptimeDockerContainer = { image: string; name: string; state: string; status: string; };
export type UptimeDockerHost = { ca?: string; certificate?: string; check?: { apiVersion?: string; containers?: number; ok?: boolean; public?: boolean; steps?: ({ id?: string; message?: string; name?: string; state?: string; })[] | null; version?: string; } | null; checkedAt?: string | null; clear?: string[] | null; createdAt?: string; hasCa?: boolean; hasCertificate?: boolean; hasKey?: boolean; id?: string; key?: string; monitors?: number; name: string; plain?: boolean; public?: boolean; url: string; version?: number; };
export type UptimeHistory = { avgLatency: number | null; bucketSeconds: number; buckets: ({ at: string; avgLatency: number | null; down: number; maintenance: number; maxLatency: number | null; minLatency: number | null; up: number; })[] | null; range: string; uptime: number | null; };
export type UptimeImport = { address: string; appliedAt: string | null; appriseUrl: string; createdAt: string; createdBy: string; dockerHosts: ({ daemon: string; environmentId: string; id: string; monitors: number; name: string; })[] | null; historyBeats: number; historyDays: number; id: string; items: ({ action: string; actions: string[] | null; detail: string; existingId: string; key: string; kind: string; name: string; notes: string[] | null; reasons: string[] | null; result: { id: string; message: string; status: string; } | null; status: string; })[] | null; jobId: string; kumaVersion: string; notes: string[] | null; source: string; targets: ({ id: string; kind: string; name: string; })[] | null; version: number; };
export type UptimeImportApply = { actions?: Record<string, string> | null; history?: boolean; paused?: boolean; version?: number; };
export type UptimeImportMapping = { appriseUrl?: string; dockerHosts?: Record<string, string> | null; version?: number; };
export type UptimeImportSummary = { address: string; applied: number; appliedAt: string | null; createdAt: string; createdBy: string; id: string; source: string; };
export type UptimeIncident = { id: string; monitorIds: string[] | null; pageIds: string[] | null; pinned: boolean; resolvedAt: string | null; startedAt: string; state: string; style: string; title: string; updatedAt: string; updates: ({ at: string; author: string; body: string; id: number; state: string; })[] | null; version: number; };
export type UptimeIncidentInput = { body?: string; monitorIds?: string[] | null; pageIds?: string[] | null; pinned?: boolean | null; state?: string; style?: string; title: string; version?: number; };
export type UptimeKumaBackup = { dockerHostList: (Record<string, unknown>)[]; monitorList: (Record<string, unknown>)[]; notificationList: (Record<string, unknown>)[]; proxyList: (Record<string, unknown>)[]; version: string; };
export type UptimeKumaSource = { address?: string; database?: string; file?: string; historyDays?: number; host?: string; password?: string; port?: number; source: string; tls?: boolean; token?: string; username?: string; };
export type UptimeMetrics = string;
export type UptimeMonitor = { active: boolean; alerters: string[] | null; certExpiry: boolean; createdAt: string; description: string; domainExpiry: boolean; id: string; intervalSeconds: number; maxRetries: number; name: string; parentId: string | null; proxyId: string | null; pushToken: string; resendEvery: number; resource: { dockerHostId: string; environmentId: string; id: string; kind: string; label: string; name: string; } | null; retryIntervalSeconds: number; secrets: string[] | null; spec: unknown; state: { avgLatency24h: number | null; cert: { chainNotAfter: string; error: string; issuer: string; names: string[] | null; notAfter: string; notBefore: string; subject: string; valid: boolean; } | null; lastChange: string | null; lastCheck: string | null; latencyMs: number | null; message: string; recent: ({ at: string; important: boolean; latencyMs: number | null; message: string; status: number; vantage: string; })[] | null; status: string; uptime1y: number | null; uptime24h: number | null; uptime30d: number | null; }; tags: ({ color: string; id: string; name: string; value: string; })[] | null; type: string; updatedAt: string; vantage: { agents: string[] | null; any: number; quorum: string; secrets: boolean; tag: string; where: string; }; version: number; weight: number; };
export type UptimeMonitorInput = { active?: boolean | null; alerters?: string[] | null; certExpiry?: boolean | null; clearSecrets?: string[] | null; description?: string; domainExpiry?: boolean; intervalSeconds?: number; maxRetries?: number; name: string; parentId?: string | null; proxyId?: string | null; resendEvery?: number; resource?: { dockerHostId?: string; environmentId?: string; id?: string; kind?: string; label?: string; name?: string; } | null; retryIntervalSeconds?: number; spec?: unknown; tags?: ({ color?: string; id?: string; name?: string; value?: string; })[] | null; type: string; vantage?: { agents?: string[] | null; any?: number; quorum?: string; secrets?: boolean; tag?: string; where?: string; } | null; version?: number; weight?: number; };
export type UptimeMonitorVantage = { decision: { agents: ({ at: string; id: string; message: string; name: string; up: boolean; })[] | null; core: { at: string; id: string; message: string; name: string; up: boolean; } | null; degraded: boolean; note: string; quorum: string; result: string; } | null; decisionAt: string | null; degraded: boolean; points: ({ assigned: boolean; at: string | null; fresh: boolean; id: string; late: boolean; latencyMs: number | null; message: string; name: string; online: boolean; status: number | null; })[] | null; quorum: string; vantage: { agents: string[] | null; any: number; quorum: string; secrets: boolean; tag: string; where: string; }; where: string; };
export type UptimeOverview = { attention: ({ kind: string; message: string; monitorId: string; name: string; since: string | null; status: string; })[] | null; checks: number; counts: Record<string, number> | null; maintenance: ({ active: boolean; cron: string; daysOfMonth: number[] | null; description: string; durationMinutes: number; endTime: string; ends: string | null; from: string | null; id: string; intervalDays: number; monitorIds: string[] | null; on: boolean; pageAfter: boolean | null; startTime: string; starts: string | null; strategy: string; suppressPaging: boolean | null; targets: ({ id: string; kind: string; })[] | null; timezone: string; title: string; to: string | null; updatedAt: string; version: number; weekdays: number[] | null; })[] | null; overran: number; scheduler: boolean; uptime24h: number | null; };
export type UptimeProxy = { applyToAll?: boolean; default?: boolean; hasPassword?: boolean; host: string; id?: string; monitors?: number; name: string; password?: string; port: number; protocol: string; username?: string; version?: number; };
export type UptimeProxyID = { id: string; };
export type UptimePushResult = { msg: string; ok: boolean; };
export type UptimeResponse = { body: string; };
export type UptimeScreenshot = string;
export type UptimeSettings = { baseDomain?: string; baseTls?: string; canaries?: string[] | null; certDays?: number[] | null; chromium?: string; clearDeadman?: boolean; concurrency?: number; deadmanAt?: string | null; deadmanError?: string; deadmanSeconds?: number; deadmanUrl?: string; domainTargets?: string[] | null; hasDeadman?: boolean; retentionDays?: number; updatedAt?: string; version?: number; };
export type UptimeStatusInput = { message?: string; status?: string; };
export type UptimeTag = { color?: string; id?: string; monitors?: number; name: string; };
export type UptimeType = { agentOnly: boolean; type: string; };
export type UptimeVantageAgentSettings = { enabled?: boolean; trusted?: boolean; };
export type UptimeVantageDefaults = { any?: number; quorum?: string; tag?: string; };
export type UptimeVantagePoints = { agents: ({ coreAddress: string; enabled: boolean; enabledAt: string | null; enabledBy: string; id: string; lastResults: string | null; lastSeen: string; late: number; mode: string; monitors: number; name: string; names: string[] | null; online: boolean; plan: number; planError: string; planSentAt: string | null; results: number; runningPlan: number; state: string; tags: string[] | null; trusted: boolean; watcher: number; })[] | null; core: { canaries: ({ at: string; latencyMs: number; message: string; skipped: boolean; target: string; up: boolean; })[] | null; canariesOnly: boolean; capped: boolean; checks: number; cleanSince: string | null; degraded: boolean; failing: number; holdUntil: string | null; since: string | null; }; defaults: { any: number; quorum: string; tag: string; }; requests: ({ firstAt: string; id: string; lastAt: string; name: string; posts: number; tags: string[] | null; })[] | null; scheduler: boolean; watchers: ({ agentId: string; alerters: string[] | null; name: string; priority: number; })[] | null; };
export type UptimeWatcherList = ({ agentId: string; alerters: string[] | null; name: string; priority: number; })[];
export type UptimeWatchers = { kinds: string[]; watchers: UptimeWatcherList; };
export type UptimeWatchersInput = { watchers: UptimeWatcherList; };
export type UptimeWindow = { active?: boolean; cron?: string; daysOfMonth?: number[] | null; description?: string; durationMinutes?: number; endTime?: string; ends?: string | null; id?: string; intervalDays?: number; monitorIds?: string[] | null; pageAfter?: boolean | null; startTime?: string; starts?: string | null; strategy: string; suppressPaging?: boolean | null; targets?: ({ id?: string; kind?: string; })[] | null; timezone?: string; title: string; updatedAt?: string; version?: number; weekdays?: number[] | null; };
export type UptimeWindowStatus = { active: boolean; cron: string; daysOfMonth: number[] | null; description: string; durationMinutes: number; endTime: string; ends: string | null; from: string | null; id: string; intervalDays: number; monitorIds: string[] | null; on: boolean; pageAfter: boolean | null; startTime: string; starts: string | null; strategy: string; suppressPaging: boolean | null; targets: ({ id: string; kind: string; })[] | null; timezone: string; title: string; to: string | null; updatedAt: string; version: number; weekdays: number[] | null; };
export type User = { id: string; role: "viewer" | "operator" | "admin"; username: string; };
export type UserAccess = { allowed: number; apiKeys: ({ expiresAt: string; lastUsed: string | null; name: string; role: string; })[] | null; createdAt: string; denied: ({ access: string; method: string; path: string; title: string; })[] | null; email: string; emergency: boolean; expiresAt: string | null; explanation: string[] | null; history: ({ action: string; actor: string; at: string; outcome: string; resource: string; })[] | null; id: string; identities: ({ denied: boolean; groups: string[] | null; groupsAt: string | null; groupsState: string; kind: string; lastLogin: string | null; matched: string[] | null; provider: string; providerId: string; releasable: boolean; stale: boolean; subject: string; })[] | null; lastSeen: string | null; offboarded: string | null; owner: string; ownerId: string; passkeys: number; reviews: ({ appliedAt: string | null; decidedAt: string | null; decidedBy: string; decision: string; dueAt: string; note: string; review: string; reviewId: string; reviewer: string; snapshot: Record<string, unknown> | null; userId: string; username: string; })[] | null; role: string; roleSource: string; roleSourceName: string; scope: string; sessions: ({ address: string; amr: string[] | null; assurance: string; createdAt: string; current: boolean; expiresAt: string; id: string; lastSeen: string; method: string; userAgent: string; })[] | null; status: string; statusReason: string; totp: boolean; username: string; workspaces: ({ id: string; name: string; role: string; via: string; })[] | null; };
export type ValkeyInput = { address?: string; enabled?: boolean; installation?: string; };
export type ValkeyStatus = { address: string; appendOnly: boolean; clients: number; cores: ({ id: string; role: string; url: string; })[] | null; current: string; detail: string; memoryLimit: number; memoryPolicy: string; memoryUsed: number; settings: { address: string; enabled: boolean; installation: string; updatedAt: string; updatedBy: string; }; since: string; state: string; uptimeSeconds: number; version: string; };
export type VerifyInput = { code: string; };
export type Version = { version: number; };
export type VersionSettings = { autoCheck?: boolean; clearToken?: boolean; feed?: string; token?: string; version: number; };
export type VersionUpgrade = { detail: string; finishedAt: string | null; from: string; id: string; kind: string; log: string; name: string; stage: string; startedAt: string; status: string; target: string; to: string; };
export type VersionUpgradeAgents = { ids: string[]; };
export type VersionUpgradeCore = { backup?: boolean; };
export type VersionUpgradesStarted = { upgrades: ({ detail: string; finishedAt: string | null; from: string; id: string; kind: string; log: string; name: string; stage: string; startedAt: string; status: string; target: string; to: string; })[] | null; };
export type Versions = { agentUpgrade: { eligible: boolean; image: string; method: string; reason: string; }; agents: ({ id: string; lastSeen: string; lastUpgrade: { detail: string; finishedAt: string | null; from: string; id: string; kind: string; log: string; name: string; stage: string; startedAt: string; status: string; target: string; to: string; } | null; missing: string[] | null; name: string; platform: string; status: string; upgrade: { eligible: boolean; image: string; method: string; reason: string; }; version: string; })[] | null; autoCheck: boolean; core: string; coreUpgrade: { eligible: boolean; image: string; method: string; reason: string; }; development: boolean; feed: string; latest: { checkedAt: string | null; error: string; releasedAt: string | null; url: string; version: string; }; tokenSet: boolean; update: string; upgrade: { detail: string; finishedAt: string | null; from: string; id: string; kind: string; log: string; name: string; stage: string; startedAt: string; status: string; target: string; to: string; } | null; version: number; };
export type VolumeAttachment = { container: string; readOnly?: boolean; target: string; };
export type VolumeInput = { driver?: string; labels?: Record<string, string> | null; name: string; options?: Record<string, string> | null; };
export type VolumePrune = { removed: string[]; spaceReclaimed: number; };
export type VolumePruneInput = { all?: boolean; };
export type VulnerabilityException = { advisory: string; containment: unknown; decidedAt: string | null; decidedBy: string; decisionNote: string; expiresAt: string; findings: number; id: string; justification: string; kind: string; mitigation: string; package: string; requestedAt: string; requester: string; residualRisk: string; restoreWhen: string; review: string; scope: string; scopeId: string; scopeName: string; snapshot: { findings: number; fixed: string[] | null; installed: string[] | null; kev: boolean; severity: string; }; status: string; };
export type VulnerabilityOverview = { accepted: number; artifacts: ({ components: number; coverage: string; createdAt: string; digests: string[] | null; ecosystems: string[] | null; format: string; generator: string; id: string; identity: string; kind: string; lastScan: { adapter: string; advisories: number; at: string; db: { downloadedAt: string | null; nextUpdate: string | null; source: string; updatedAt: string | null; version: string; } | null; error: string; findings: number; id: string; jobId: string; new: number; resolved: number; scanner: string; scannerVersion: string; status: string; } | null; name: string; notes: string[] | null; open: Record<string, number> | null; os: string; platform: string; resources: ({ environment: string; environmentId: string; kind: string; name: string; reference: string; seenAt: string; })[] | null; })[] | null; buckets: Record<string, number> | null; coverage: ({ agent: boolean; environment: string; environmentId: string; failed: number; host: string; hostError: string; images: number; sboms: number; scannedAt: string | null; scope: string; stale: number; unsupported: number; })[] | null; database: { adapter: string; db: { downloadedAt: string | null; nextUpdate: string | null; source: string; updatedAt: string | null; version: string; } | null; error: string; installed: boolean; origin: string; refreshError: string; refreshedAt: string | null; scanner: string; stale: boolean; version: string; }; disputed: number; exploited: number; intel: { epssCount: number; epssDate: string | null; epssFetched: string | null; epssModel: string; error: string; kevCount: number; kevFetched: string | null; kevReleased: string | null; kevVersion: string; origin: string; }; mitigated: number; open: Record<string, number> | null; overdue: number; pendingExceptions: number; people: ({ id: string; username: string; })[] | null; policy: { access: Record<string, string[] | null> | null; ai: { apiKey: string; baseUrl: string; clearKey: boolean; enabled: boolean; hasKey: boolean; model: string; weekly: boolean; }; criticality: Record<string, string> | null; epssUrl: string; gate: { builds: string; deployments: string; failed: string; kev: boolean; priority: string; stale: string; unsupported: string; }; kevUrl: string; patching: { approval: { expiresHours: number; groups: string[] | null; mode: string; noSelfApproval: boolean; workspace: string; }; auto: ({ maxRisk: string; name: string; priorities: string[] | null; reboot: boolean; sources: string[] | null; })[] | null; autoCheck: boolean; keepPulled: boolean; maxPerImage: number; osv: boolean; reboot: string; recheckDays: number; refresh: boolean; tags: string; }; remediation: { backupFirst: boolean; backupMaxAgeHours: number; batchSize: number; failureLimit: number; healthSeconds: number; requireWindow: boolean; stepMinutes: number; }; reports: { day: number; hour: number; timezone: string; weekly: boolean; }; retention: { backupRunDays: number; decisionDays: number; draftDays: number; planArchiveDays: number; planDeleteDays: number; reportDays: number; resolvedDays: number; runDays: number; scanDays: number; }; secondApprover: boolean; sla: Record<string, number> | null; version: number; windows: ({ days: number[] | null; end: string; name: string; start: string; timezone: string; })[] | null; }; settings: { autoRefresh: boolean; autoScan: boolean; dbRepository: string; maxAgeHours: number; scope: string; version: number; }; suppressed: number; uncertain: number; };
export type VulnerabilityPolicy = { access?: Record<string, string[] | null> | null; ai?: { apiKey?: string; baseUrl?: string; clearKey?: boolean; enabled?: boolean; hasKey?: boolean; model?: string; weekly?: boolean; }; criticality?: Record<string, string> | null; epssUrl?: string; gate?: { builds?: string; deployments?: string; failed?: string; kev?: boolean; priority?: string; stale?: string; unsupported?: string; }; kevUrl?: string; patching?: { approval?: { expiresHours?: number; groups?: string[] | null; mode?: string; noSelfApproval?: boolean; workspace?: string; }; auto?: ({ maxRisk?: string; name?: string; priorities?: string[] | null; reboot?: boolean; sources?: string[] | null; })[] | null; autoCheck?: boolean; keepPulled?: boolean; maxPerImage?: number; osv?: boolean; reboot?: string; recheckDays?: number; refresh?: boolean; tags?: string; }; remediation?: { backupFirst?: boolean; backupMaxAgeHours?: number; batchSize?: number; failureLimit?: number; healthSeconds?: number; requireWindow?: boolean; stepMinutes?: number; }; reports?: { day?: number; hour?: number; timezone?: string; weekly?: boolean; }; retention?: { backupRunDays?: number; decisionDays?: number; draftDays?: number; planArchiveDays?: number; planDeleteDays?: number; reportDays?: number; resolvedDays?: number; runDays?: number; scanDays?: number; }; secondApprover?: boolean; sla?: Record<string, number> | null; version: number; windows?: ({ days?: number[] | null; end?: string; name?: string; start?: string; timezone?: string; })[] | null; };
export type VulnerabilityReport = { columns: string[] | null; freshness: { advisoryStale: boolean; advisoryUpdated: string | null; epssScored: string | null; kevReleased: string | null; neverScanned: string[] | null; scans: ({ at: string | null; server: string; })[] | null; }; generatedAt: string; kind: string; readiness: ({ ageHours: number; lastSuccess: string | null; policies: number; repositories: number; server: string; status: string; })[] | null; risk: { accepted: number; expiringSoon: number; exploited: number; mitigated: number; open: Record<string, number> | null; overdue: number; residualRisk: Record<string, number> | null; suppressed: number; uncertain: number; }; rows: (string[] | null)[] | null; scope: string; title: string; };
export type VulnerabilityScanRequest = { environmentId: string; host?: boolean; trigger?: string; };
export type VulnerabilitySettings = { autoRefresh?: boolean; autoScan?: boolean; dbRepository?: string; maxAgeHours: number; scope: string; version: number; };
export type WebSocketMessage = { body?: unknown; id: string; method?: string; path?: string; type: "request" | "subscribe" | "unsubscribe"; };
export type WebSocketReply = { body: unknown; id: string; location?: string; status: number; type: string; };
export type WebViewAddress = { address?: string; };
export type WebViewBoard = { id: string; items: ({ blocked: string; h: number; icon: string; id: string; refresh: number; sandbox: string; source: { container: string; environmentId: string; via: string; } | null; title: string; url: string; w: number; zoom: number; })[] | null; layout: string; name: string; position: number; updatedAt: string; version: number; };
export type WebViewBoardInput = { items?: ({ blocked?: string; h?: number; icon?: string; id?: string; refresh?: number; sandbox?: string; source?: { container?: string; environmentId?: string; via?: string; } | null; title?: string; url?: string; w?: number; zoom?: number; })[]; layout?: "grid" | "tabs"; name: string; version?: number; };
export type WebViewBoardOrder = { ids: string[]; };
export type WebViewDiscovery = { address: string; addressSource: string; apps: ({ container: string; containerId: string; health: string; image: string; name: string; project: string; service: string; state: string; status: string; unaddressed: number[] | null; urls: ({ allowed: boolean; blocked: string; detail: string; likely: boolean; port: number; source: string; url: string; })[] | null; })[] | null; environment: string; environmentId: string; notes: string[] | null; states: Record<string, { health: string; state: string; }> | null; };
export type WebViewProbe = { error: string; finalUrl: string; framing: string; icon: string; reachable: boolean; reason: string; status: number; title: string; };
export type WebViewProbeInput = { origin?: string; url: string; };
export type WebViewSettings = { allowHttp?: boolean; allowedHosts?: string[] | null; anyUrlRole?: string; probe?: boolean; updatedAt?: string; version?: number; };
export type Webhook = { action: string; enabled: boolean; hasSecret: boolean; id: string; name: string; planDigest: string; repositoryId: string; targetId: string; version: number; };
export type WebhookInput = { action: string; enabled?: boolean; name: string; planDigest?: string; repositoryId: string; targetId?: string; version?: number; };
export type WebhookSecret = { path: string; secret: string; version: number; };
export type WebhookToken = { createdAt: string; createdBy: string; expiresAt: string | null; id: string; lastUsed: string | null; name: string; scopes: string[] | null; token: string; workspaceId: string; };
export type WebhookTokenInput = { expiresAt?: string | null; name: string; scopes: string[] | null; workspaceId?: string; };
export type WebsiteAISettings = { apiKey?: string; baseUrl?: string; clearKey?: boolean; enabled?: boolean; hasKey?: boolean; model?: string; };
export type WebsiteAssets = { assets: ({ draft: boolean; path: string; references: ({ file: string; pointer: string; })[] | null; size: number; url: string; })[] | null; commit: string; };
export type WebsiteCodeInput = { content: string; };
export type WebsiteCodeSource = { content: boolean; draft: string | null; exists: boolean; live: string; path: string; };
export type WebsiteCodeTree = { commit: string; files: ({ draft: boolean; path: string; size: number; })[] | null; };
export type WebsiteContent = { branch: string; commit: string; files: ({ error: string; label: string; path: string; schema: Record<string, unknown>; source: string; value: unknown; })[] | null; schema: boolean; };
export type WebsiteDraft = { approvedBy: string; assets: ({ new: boolean; path: string; sha256: string; size: number; })[] | null; baseCommit: string; changes: ({ after: unknown; before: unknown; changed: boolean; op: string; path: string; pointer: string; })[] | null; code: ({ new: boolean; path: string; sha256: string; size: number; })[] | null; files: ({ path: string; source: string; value: unknown; })[] | null; headCommit: string; operations: ({ base: unknown; op: string; path: string; pointer: string; value: unknown; })[] | null; requestedBy: string; reviewNote: string; reviewState: string; updatedAt: string | null; updatedBy: string; version: number; };
export type WebsiteDraftInput = { baseCommit: string; operations: WebsiteOperation[]; version: number; };
export type WebsiteExtraction = { appliedAt: string | null; appliedBy: string; commit: string; createdAt: string; createdBy: string; error: string; files: ({ content: string; new: boolean; path: string; reason: string; })[] | null; id: string; model: string; omitted: string[] | null; rejected: ({ path: string; reason: string; })[] | null; sent: string[] | null; state: string; summary: string; };
export type WebsiteExtractionStarted = { extraction: string; };
export type WebsiteImage = string;
export type WebsiteImageFile = string;
export type WebsiteMember = { role: string; userId: string; username?: string; };
export type WebsiteMembersInput = { members: WebsiteMember[]; };
export type WebsiteOperation = { base?: unknown; op: string; path: string; pointer: string; value?: unknown; };
export type WebsitePreview = { commit: string; createdAt: string; createdBy: string; draftVersion: number; environment: string; error: string; expiresAt: string; id: string; log: string; readyAt: string | null; source: string; state: string; step: string; url: string; };
export type WebsitePreviewInput = { source: string; };
export type WebsitePreviewSettings = { domain?: string; minutes?: number; };
export type WebsitePublishInput = { message: string; version: number; };
export type WebsitePublished = { release: string; };
export type WebsiteRebaseInput = { version: number; };
export type WebsiteRelease = { approvedBy: string; author: string; changes: ({ after: unknown; before: unknown; changed: boolean; op: string; path: string; pointer: string; })[] | null; commit: string; createdAt: string; deployedAt: string | null; digest: string; error: string; id: string; image: string; log: string; message: string; state: string; updatedAt: string; };
export type WebsiteReport = { baseImages: string[] | null; build: string; ci: string; commit: string; commitTags: boolean; contentFiles: number; deployment: string; dockerfile: boolean; findings: ({ detail: string; file: string; path: string; pointer: string; severity: string; title: string; })[] | null; framework: string; generatedAt: string; images: number; packageManager: string; schema: boolean; };
export type WebsiteReviewInput = { action: string; note?: string; version: number; };
export type WebsiteSite = { assetDirs: string[] | null; branch: string; checkUrl: string; container: string; contentDir: string; domains: string[] | null; environment: string; environmentId: string; id: string; image: string; name: string; previewDockerfile: string; previewEnvironmentId: string; previewPort: number; repository: string; repositoryId: string; role: string; updatedAt: string; version: number; };
export type WebsiteSiteInput = { assetDirs?: string[]; branch?: string; checkUrl?: string; container?: string; contentDir?: string; domains?: string[]; environmentId?: string; image?: string; name: string; previewDockerfile?: string; previewEnvironmentId?: string; previewPort?: number; repositoryId: string; version?: number; };
export type WorkerEvent = { at: string; id: number; kind: string; message: string; };
export type WorkerGroup = { autoscale?: { actionId?: string; cooldownSeconds?: number; enabled?: boolean; max?: number; min?: number; }; concurrency?: number; createdAt?: string; dedicated?: string; description?: string; hasToken?: boolean; initScript?: string; name?: string; pending?: number; periodicMinutes?: number; periodicScript?: string; running?: number; tags?: string[] | null; version?: number; workers?: ({ alive?: boolean; arch?: string; hostname?: string; id?: string; lastSeen?: string; name?: string; os?: string; running?: number; runtimes?: string[] | null; startedAt?: string; version?: string; })[] | null; };
export type WorkerToken = { token: string; };
export type WorkflowRun = { actionId: string; actor: string; createdAt: string; error: string; finishedAt: string | null; id: string; name: string; replayJob: string | null; replays: number; result: unknown; state: string; tasks: ({ approvalId: string; error: string; finishedAt: string | null; jobId: string | null; kind: string; name: string; replay: number; result: unknown; seq: number; startedAt: string; state: string; wakeAt: string | null; })[] | null; test: boolean; updatedAt: string; version: number; };
export type WorkflowUpdate = { dueAt?: string | null; note?: string; ownerId?: string | null; resetDue?: boolean; state?: string; };
export type Workspace = { color: string; createdAt: string; createdBy: string; default: boolean; description: string; id: string; items: number; members: number; name: string; role: string; trashDays: number; version: number; };
export type WorkspaceDefaults = { color?: string; members?: ({ role?: string; userId?: string; username?: string; })[] | null; trashDays?: number; version?: number; };
export type WorkspaceErrorHandler = { action: string; actionId: string; includeTests: boolean; owner: string; recent: ({ at: string; handlerJob: string; item: string; itemId: string; jobId: string; kind: string; problem: string; state: string; })[] | null; since: string | null; skip: string[] | null; version: number; };
export type WorkspaceErrorHandlerInput = { actionId?: string; includeTests?: boolean; skip?: string[] | null; version?: number; };
export type WorkspaceFolder = { canManage: boolean; createdAt: string; createdBy: string; description: string; id: string; items: number; name: string; owners: ({ id: string; username: string; })[] | null; restricted: boolean; version: number; workspaceId: string; };
export type WorkspaceFolderAssignment = { folderId?: string | null; };
export type WorkspaceFolderInput = { description?: string; name: string; owners?: string[] | null; restricted?: boolean; version?: number; };
export type WorkspaceGitSecret = { path: string; secret: string; webhook: string; };
export type WorkspaceGroup = { createdAt: string; createdBy: string; description: string; id: string; members: ({ id: string; username: string; })[] | null; name: string; version: number; workspaceId: string; };
export type WorkspaceGroupInput = { description?: string; members?: string[] | null; name: string; version?: number; };
export type WorkspaceInput = { color?: string; description?: string; name: string; trashDays?: number; version?: number; };
export type WorkspaceInvitation = { createdAt: string; expiresAt: string; id: string; invitedBy: string; role: string; userId: string; username: string; workspace: string; workspaceId: string; };
export type WorkspaceInvitationInput = { role: string; username: string; };
export type WorkspaceItem = { description: string; detail: string; folder: string; folderId: string | null; id: string; kind: string; lastRun: { actor: string; at: string; id: string; state: string; } | null; name: string; tags: string[] | null; updatedAt: string; updatedBy: string; };
export type WorkspaceItemDetail = { arguments: Record<string, unknown> | null; description: string; detail: string; flow: unknown; folder: string; folderId: string | null; id: string; kind: string; lastRun: { actor: string; at: string; id: string; state: string; } | null; name: string; runs: ({ actor: string; at: string; id: string; state: string; })[] | null; schedule: { enabled: boolean; expression: string; flow: string; flowId: string; missedPolicy: string; nextRun: string; owner: string; procedure: string; procedureId: string; timezone: string; } | null; script: string; stages: unknown; tags: string[] | null; updatedAt: string; updatedBy: string; version: number; webhook: boolean; };
export type WorkspaceJoined = { workspaceId: string; };
export type WorkspaceKeyRotate = { fingerprint?: string; key?: string; };
export type WorkspaceKeyRotated = { canImport: boolean; canRotate: boolean; createdAt: string; fingerprint: string; reencrypted: number; resources: number; rotatedAt: string | null; rotatedBy: string; values: number; };
export type WorkspaceKeyStatus = { canImport: boolean; canRotate: boolean; createdAt: string; fingerprint: string; resources: number; rotatedAt: string | null; rotatedBy: string; values: number; };
export type WorkspaceList = (Record<string, unknown>)[];
export type WorkspaceMembers = { invitations: ({ createdAt: string; expiresAt: string; id: string; invitedBy: string; role: string; userId: string; username: string; workspace: string; workspaceId: string; })[] | null; members: ({ addedAt: string; addedBy: string; role: string; userId: string; username: string; })[] | null; };
export type WorkspaceMove = { workspaceId: string; };
export type WorkspaceMoveResult = { moved: ({ description: string; detail: string; folder: string; folderId: string | null; id: string; kind: string; lastRun: { actor: string; at: string; id: string; state: string; } | null; name: string; tags: string[] | null; updatedAt: string; updatedBy: string; })[] | null; };
export type WorkspacePermission = { createdAt: string; createdBy: string; id: string; level: string; principal: string; principalName: string; targetId: string; targetKind: string; targetName: string; };
export type WorkspacePermissionInput = { level: string; principal: string; targetId: string; targetKind: string; };
export type WorkspaceRole = { role: string; };
export type WorkspaceSearchResult = { folder: string; id: string; kind: string; matches: ({ field: string; line: number; snippet: string; })[] | null; name: string; tags: string[] | null; workspace: string; workspaceId: string; };
export type WorkspaceSharedValues = { names: string[] | null; version: number; };
export type WorkspaceSharedValuesInput = { names: string[] | null; version: number; };
export type WorkspaceStorage = { configured: boolean; configuredAt: string | null; configuredBy: string; error: string; prefix: string; resource: string; resourceId: string; type: string; };
export type WorkspaceStorageInput = { prefix?: string; resourceId: string; };
export type WorkspaceTrashEntry = { deletedAt: string; deletedBy: string; folder: string; id: string; itemId: string; kind: string; name: string; purgeAt: string; };

/** Query parameters for GET operations. */
export type Query = Record<string, string | number | boolean | undefined>;

/** Every API operation an API key may call, named as in `wmi call`. */
export interface Operations {
  /**
   * List Git webhook triggers.
   * Secrets are never returned.
   * `GET /api/webhooks` · requires administrator.
   */
  listGitWebhookTriggers(query?: Query): Promise<Webhook[]>;
  /**
   * Create a Git webhook trigger.
   * Generate a secret separately. action checkout.pull targets a checkout of the repository and pulls the pushed commit; on a Builder with a saved command it runs that command after a fresh clone.
   * `POST /api/webhooks` · requires administrator.
   */
  createGitWebhookTrigger(body: WebhookInput): Promise<Webhook>;
  /**
   * Update a Git webhook trigger.
   * Current version required; saving assigns ownership to the current administrator.
   * `PUT /api/webhooks/{id}` · requires administrator.
   */
  updateGitWebhookTrigger(id: string, body: WebhookInput): Promise<Webhook>;
  /**
   * Delete a Git webhook trigger.
   * Deletes history; accepted jobs continue.
   * `DELETE /api/webhooks/{id}` · requires administrator.
   */
  deleteGitWebhookTrigger(id: string, body: Version): Promise<OK>;
  /**
   * Rotate webhook secret.
   * Returned once; invalidates the old secret immediately and increments version.
   * `POST /api/webhooks/{id}/secret` · requires administrator.
   */
  rotateWebhookSecret(id: string, body: Version): Promise<WebhookSecret>;
  /**
   * Read webhook deliveries.
   * Newest first, 50 per page; nextCursor=0 ends pagination.
   * `GET /api/webhooks/{id}/deliveries` · requires administrator.
   */
  readWebhookDeliveries(id: string, query?: Query): Promise<DeliveryPage>;
  /**
   * List Resource Syncs.
   * `GET /api/gitops/syncs` · requires administrator.
   */
  listResourceSyncs(query?: Query): Promise<ResourceSync[]>;
  /**
   * Create a Resource Sync.
   * `POST /api/gitops/syncs` · requires administrator.
   */
  createResourceSync(body: ResourceSyncInput): Promise<ID>;
  /**
   * Update a Resource Sync.
   * Current version required.
   * `PUT /api/gitops/syncs/{id}` · requires administrator.
   */
  updateResourceSync(id: string, body: ResourceSyncInput): Promise<ID>;
  /**
   * Delete a Resource Sync.
   * `DELETE /api/gitops/syncs/{id}` · requires administrator.
   */
  deleteResourceSync(id: string): Promise<OK>;
  /**
   * Read a Resource Sync plan.
   * `GET /api/gitops/syncs/{id}/plan` · requires administrator.
   */
  readResourceSyncPlan(id: string, query?: Query): Promise<ResourcePlan>;
  /**
   * Queue a Resource Sync plan.
   * `POST /api/gitops/syncs/{id}/refresh` · requires administrator.
   */
  queueResourceSyncPlan(id: string): Promise<Job>;
  /**
   * Apply a reviewed Resource Sync plan.
   * Requires the exact reviewed digest; current state is rechecked.
   * `POST /api/gitops/syncs/{id}/apply` · requires administrator.
   */
  applyReviewedResourceSyncPlan(id: string, body: PlanApproval): Promise<Job>;
  /**
   * List GitOps automation.
   * Polling, reconciliation, change windows and Git-only locks for Git repositories and Resource Syncs, with each target's latest automatic run.
   * `GET /api/gitops/automations` · requires administrator.
   */
  listGitOpsAutomation(query?: Query): Promise<GitOpsAutomation[]>;
  /**
   * Save GitOps automation.
   * kind is repository, sync or stack (a Git Stack). version=0 creates; updates require the current version. pollMinutes 1–1440 and reconcileMinutes 5–10080 (0 turns either off). autoApply applies Resource Sync plans without review, and deploys a Git Stack's new commits (without it a new commit is only reported; reconciliation needs it). Windows use days sun–sat and HH:MM in timezone. Saving makes you the actor for automatic runs.
   * `PUT /api/gitops/automations/{kind}/{id}` · requires administrator.
   */
  saveGitOpsAutomation(kind: string, id: string, body: GitOpsAutomationInput): Promise<GitOpsAutomation>;
  /**
   * Delete GitOps automation.
   * Current version required. Removes polling, reconciliation, windows and Git-only locks for the target.
   * `DELETE /api/gitops/automations/{kind}/{id}` · requires administrator.
   */
  deleteGitOpsAutomation(kind: string, id: string, body: Version): Promise<OK>;
  /**
   * Run GitOps automation now.
   * Queues the automatic action as you: a repository's deploy (or sync), or a sync's reconcile (or plan). Manual runs are not limited by change windows.
   * `POST /api/gitops/automations/{kind}/{id}/run` · requires administrator.
   */
  runGitOpsAutomationNow(kind: string, id: string): Promise<Job>;
  /**
   * Export declarative configuration.
   * `GET /api/gitops/export` · requires administrator.
   */
  exportDeclarativeConfiguration(query?: Query): Promise<ResourceExport>;
  /**
   * Read current identity.
   * API keys return their effective role, capped by the owner's current role.
   * `GET /api/me` · requires any role.
   */
  readCurrentIdentity(query?: Query): Promise<Me>;
  /**
   * Reset a person's second factors.
   * Removes another person's authenticator, passkeys and recovery codes and signs them out everywhere. Needs a sign-in within five minutes and a reason (5–500 characters), recorded in the audit log; 400 for your own account.
   * `POST /api/users/{id}/mfa/reset` · requires administrator.
   */
  resetPersonSSecondFactors(id: string, body: MFAResetInput): Promise<MFAReset>;
  /**
   * Set a person's email address.
   * Needs a sign-in within five minutes. Empty removes it.
   * `PUT /api/users/{id}/email` · requires administrator.
   */
  setPersonSEmailAddress(id: string, body: EmailInput): Promise<Email>;
  /**
   * Read the mail server.
   * The SMTP server account email is sent through; the password is never returned (hasPassword).
   * `GET /api/authentication/mail` · requires administrator.
   */
  readMailServer(query?: Query): Promise<MailServer>;
  /**
   * Save the mail server.
   * Current version required; needs a sign-in within five minutes. security starttls, tls or none; an empty password keeps the stored one, clearPassword removes it; an empty host turns mail off.
   * `PUT /api/authentication/mail` · requires administrator.
   */
  saveMailServer(body: MailServerInput): Promise<MailServer>;
  /**
   * Send a test message.
   * 502 with the SMTP error when sending fails.
   * `POST /api/authentication/mail/test` · requires administrator.
   */
  sendTestMessage(body: MailTest): Promise<OK>;
  /**
   * Explain a user's access.
   * Role and where it comes from (manual, default or a provider's role mappings, with the matched groups), linked identities with the groups they last reported, automation workspace memberships (direct or through a group), sessions, API keys (no secrets), second factors, and the operations the role may not call.
   * `GET /api/authentication/users/{id}/access` · requires administrator.
   */
  explainUserSAccess(id: string, query?: Query): Promise<UserAccess>;
  /**
   * List role mappings.
   * provider filters by provider ID.
   * `GET /api/authentication/mappings` · requires administrator.
   */
  listRoleMappings(query?: Query): Promise<RoleMapping[]>;
  /**
   * Simulate role mappings.
   * Evaluates the saved rules, or a draft rules list, for a test subject's groups, and lists the users (from their recorded groups) whose role would change and why. Users without recorded groups are counted in unread. Changes nothing.
   * `POST /api/authentication/mappings/simulate` · requires administrator.
   */
  simulateRoleMappings(body: MappingSimulation): Promise<MappingSimulationResult>;
  /**
   * Suggest values for access rules.
   * The list-valued claims (and the groups claim) the provider's 200 most recent sign-ins and its last test reported, with each value and how many people reported it, flagged when they look like IDs rather than names; the 20 most recent sign-ins, to try rules against; and how many group lists were incomplete or not yet read.
   * `GET /api/authentication/providers/{id}/access-hints` · requires administrator.
   */
  suggestValuesForAccessRules(id: string, query?: Query): Promise<ProviderAccessHints>;
  /**
   * Preview renaming generated account names.
   * Lists the provider's linked accounts whose username is still the generated <kind>-<16 hex> name, with the name the claims of their last sign-in give them (suffixed when taken) and the accounts that cannot be renamed. Usernames set any other way are never listed.
   * `GET /api/authentication/providers/{id}/renames` · requires administrator.
   */
  previewRenamingGeneratedAccountNames(id: string, query?: Query): Promise<ProviderRenamePlan>;
  /**
   * Check a provider's connection.
   * Discovery, endpoints, callback address, client credentials or directory bind, and CA validity, without signing anyone in. staged=true checks staged credentials.
   * `POST /api/authentication/providers/{id}/check` · requires administrator.
   */
  checkProviderSConnection(id: string): Promise<ProviderCheck[]>;
  /**
   * Preview moving people to another provider.
   * Each person needs an explicit subject at the target; emails and names are never matched. Lists conflicts (already linked, not linked to the source, listed twice). Changes nothing.
   * `POST /api/authentication/providers/{id}/migrations/preview` · requires administrator.
   */
  previewMovingPeopleToAnotherProvider(id: string, body: ProviderMigration): Promise<ProviderMigrationPreview>;
  /**
   * List provider migrations.
   * `GET /api/authentication/providers/{id}/migrations` · requires administrator.
   */
  listProviderMigrations(id: string, query?: Query): Promise<ProviderMigrationRecord[]>;
  /**
   * List role mapping history.
   * provider selects the provider. Each version is the full rule set after one change, with who made it and why.
   * `GET /api/authentication/mappings/versions` · requires administrator.
   */
  listRoleMappingHistory(query?: Query): Promise<MappingVersion[]>;
  /**
   * List invitations.
   * Tokens are never returned.
   * `GET /api/authentication/invitations` · requires administrator.
   */
  listInvitations(query?: Query): Promise<Invitation[]>;
  /**
   * Inspect who can use a resource.
   * method and path (a concrete path or the catalog template) name an operation; workspace names an automation workspace. Lists holders with where their access comes from, and accounts blocked by status or expiry. Without parameters, lists the operation catalog.
   * `GET /api/authentication/access` · requires administrator.
   */
  inspectWhoCanUseResource(query?: Query): Promise<ResourceAccess>;
  /**
   * Preview offboarding.
   * Per account: sessions, API keys, pending sign-ins, live terminals, queued and running jobs, workspace memberships, open invitations they created, active elevations, linked identities and everything they own (found through owner columns), with why it cannot proceed (owned items without transferTo, yourself, the last administrator). providerId limits it to one linked sign-in.
   * `POST /api/authentication/offboarding/preview` · requires administrator.
   */
  previewOffboarding(body: OffboardInput): Promise<OffboardImpact[]>;
  /**
   * Report account lifecycle.
   * dormantDays (default 90): active accounts not seen for that long; accounts expiring within 14 days; pending, suspended and ownerless (non-administrator) accounts.
   * `GET /api/authentication/lifecycle` · requires administrator.
   */
  reportAccountLifecycle(query?: Query): Promise<Lifecycle>;
  /**
   * List access reviews.
   * Open reviews first, with progress counts.
   * `GET /api/authentication/reviews` · requires administrator.
   */
  listAccessReviews(query?: Query): Promise<AccessReview[]>;
  /**
   * Read an access review.
   * With every item, its snapshot at the start, decision, note and who decided.
   * `GET /api/authentication/reviews/{id}` · requires administrator.
   */
  readAccessReview(id: string, query?: Query): Promise<AccessReview>;
  /**
   * Decide a review item.
   * retain or revoke, with an optional note. The assigned reviewer or an administrator decides while the review is open; nobody decides about their own account (403). Takes effect when the review closes.
   * `PUT /api/authentication/reviews/{id}/items/{user}` · requires any role.
   */
  decideReviewItem(id: string, user: string, body: ReviewDecision): Promise<OK>;
  /**
   * Read the security policy.
   * Session lifetimes, factor requirements by role, passwordless sign-in, step-up operations, elevation limits and history retention.
   * `GET /api/authentication/policy` · requires administrator.
   */
  readSecurityPolicy(query?: Query): Promise<SecurityPolicy>;
  /**
   * List security policy changes.
   * Before and after of security policy, provider policy and manual role changes, with who made them. kind filters. Kept for historyDays.
   * `GET /api/authentication/policy/history` · requires administrator.
   */
  listSecurityPolicyChanges(query?: Query): Promise<PolicyChange[]>;
  /**
   * Summarize identity security.
   * Administrators (without a second factor, granted by mappings, dormant), people who cannot meet the factor policy, failing providers, unused API keys, emergency accounts and when they were last tested, local administrators, elevations and suspicious sign-ins, with findings in words.
   * `GET /api/authentication/security-summary` · requires administrator.
   */
  summarizeIdentitySecurity(query?: Query): Promise<SecuritySummary>;
  /**
   * List every session.
   * Signed-in sessions of every account, with browser, address, method and assurance. Tokens are never returned.
   * `GET /api/authentication/sessions` · requires administrator.
   */
  listEverySession(query?: Query): Promise<AdminSession[]>;
  /**
   * List elevation requests.
   * Every request with its approvals, state and timing, and the audited actions taken while it was active.
   * `GET /api/authentication/elevations` · requires administrator.
   */
  listElevationRequests(query?: Query): Promise<Elevation[]>;
  /**
   * List environments.
   * Never returns TLS credentials.
   * `GET /api/environments` · requires any role.
   */
  listEnvironments(query?: Query): Promise<Environment[]>;
  /**
   * Create an environment.
   * `POST /api/environments` · requires administrator.
   */
  createEnvironment(body: EnvironmentInput): Promise<Environment>;
  /**
   * Update an environment.
   * Omit tls to retain credentials.
   * `PUT /api/environments/{id}` · requires administrator.
   */
  updateEnvironment(id: string, body: EnvironmentInput): Promise<Environment>;
  /**
   * Forget an environment.
   * Does not remove engine workloads; referenced environments cannot be removed.
   * `DELETE /api/environments/{id}` · requires administrator.
   */
  forgetEnvironment(id: string): Promise<OK>;
  /**
   * Set security restrictions.
   * Docker environments only (404 otherwise). Each deny flag refuses, for everyone including administrators: bind mounts (named volumes stay allowed), privileged containers, host network/PID/IPC/UTS/user namespaces, host devices and GPUs, added capabilities with security options and sysctls, and container and server terminals and commands. Container creates and replacements answer 403; Compose deployments, Git deployments, Resource Syncs, Procedures and moves fail with the reason. Audited.
   * `PUT /api/environments/{id}/security` · requires administrator.
   */
  setSecurityRestrictions(id: string, body: EnvironmentSecurity): Promise<EnvironmentSecurity>;
  /**
   * Read Docker engine health.
   * engine is Docker or Podman (from the engine's version components) with its apiVersion.
   * `GET /api/environments/{id}/health` · requires any role.
   */
  readDockerEngineHealth(id: string, query?: Query): Promise<Health>;
  /**
   * Read all running containers' statistics.
   * One sample per running container, like docker stats: CPU (percent of one core), memory without reclaimable cache and its limit, cumulative network and block I/O, and processes. Sampled eight at a time; a container whose sample fails carries error instead of stats.
   * `GET /api/environments/{id}/stats` · requires any role.
   */
  readAllRunningContainersStatistics(id: string, query?: Query): Promise<ContainerStats[]>;
  /**
   * Read a container's statistics.
   * One sample: CPU, memory, per-interface network counters (bytes, packets, errors, drops), block I/O and processes. Counters are cumulative since the container started; compare samples for rates.
   * `GET /api/environments/{id}/containers/{container}/stats` · requires any role.
   */
  readContainerSStatistics(id: string, container: string, query?: Query): Promise<Stats>;
  /**
   * Duplicate a container.
   * Queues a container.create execution with a copy of the full configuration, including settings the editor does not show, under name. Named volumes and bind mounts are shared with the original and anonymous volumes start empty; the copy leaves its Compose project and gets its own hostname and addresses. keepPorts keeps the published host ports (which must be free); otherwise none are published. start starts it. Environment restrictions apply (403).
   * `POST /api/environments/{id}/containers/{container}/duplicate` · requires administrator.
   */
  duplicateContainer(id: string, container: string, body: DuplicateInput): Promise<Job>;
  /**
   * List Docker containers.
   * Engine response fields may vary by API version.
   * `GET /api/environments/{id}/containers` · requires any role.
   */
  listDockerContainers(id: string, query?: Query): Promise<DockerContainer[]>;
  /**
   * Page Docker containers.
   * Filtered, sorted and paged by Core for very large hosts. q matches name, image or ID; state filters (states counts every match by state); sort name, image, state or created; order asc or desc; limit 1–200 (default 50); offset.
   * `GET /api/environments/{id}/containers/page` · requires any role.
   */
  pageDockerContainers(id: string, query?: Query): Promise<ContainerPage>;
  /**
   * Queue container creation.
   * Supports optional image pull and startup. Credentials from a matching container registry are applied to the pull.
   * `POST /api/environments/{id}/containers` · requires administrator.
   */
  queueContainerCreation(id: string, body: ContainerInput): Promise<Job>;
  /**
   * Read editable container definition.
   * May contain secrets. Use returned revision for replacement.
   * `GET /api/environments/{id}/containers/{container}/definition` · requires administrator.
   */
  readEditableContainerDefinition(id: string, container: string, query?: Query): Promise<ContainerDefinition>;
  /**
   * Queue container replacement.
   * Requires current revision and confirm=true. Preserves unsupported settings and existing storage.
   * `POST /api/environments/{id}/containers/{container}/replace` · requires administrator.
   */
  queueContainerReplacement(id: string, container: string, body: ContainerReplacement): Promise<Job>;
  /**
   * Run a container lifecycle action.
   * start, stop, restart, pause, unpause, kill or remove. kill sends SIGKILL, or ?signal= a name (SIGHUP, HUP) or number (1–64). remove requires administrator role and workspace removal setting.
   * `POST /api/environments/{id}/containers/{container}/{action}` · requires operator or administrator.
   */
  runContainerLifecycleAction(id: string, container: string, action: string): Promise<OK>;
  /**
   * Read bounded container logs.
   * The last tail lines (default 500, at most 10000) in the since–until range, from stdout, stderr or both, optionally filtered by q (a substring, or a regular expression with regex=true; ignoreCase, invert). lines counts the lines read and matched those returned; limited means older lines exist. Readable by the role chosen in Settings (operators and administrators by default).
   * `GET /api/environments/{id}/containers/{container}/logs` · requires any role.
   */
  readBoundedContainerLogs(id: string, container: string, query?: Query): Promise<Logs>;
  /**
   * List a container's processes.
   * docker top: titles and one row per process. For operators and above, or people with the processes permission on the server.
   * `GET /api/environments/{id}/containers/{container}/processes` · requires operator or administrator.
   */
  listContainerSProcesses(id: string, container: string, query?: Query): Promise<Processes>;
  /**
   * Inspect a container.
   * Raw Docker inspection with environment values masked. reveal=true shows them to administrators unless Settings forbid it, and is audited. Readable by the role chosen in Settings (administrators by default).
   * `GET /api/environments/{id}/containers/{container}/inspect` · requires any role.
   */
  inspectContainer(id: string, container: string, query?: Query): Promise<DockerObject>;
  /**
   * Read a container's runtime identity.
   * Image and image ID, state, health, start and exit, restart count and policy, CPU and memory limits, Compose project and service, ports, networks and mounts, with a CPU and memory sample when running (usage is absent when the engine gives none). No environment values, command line or other labels. Bind-mount host paths are for administrators.
   * `GET /api/environments/{id}/containers/{container}/summary` · requires any role.
   */
  readContainerSRuntimeIdentity(id: string, container: string, query?: Query): Promise<ContainerSummary>;
  /**
   * Run a command in a container.
   * Runs once without a terminal, like docker exec, as a container.exec execution with streamed output. shell=true runs command with /bin/sh -c; otherwise args, or command split on spaces, run directly. A non-zero exit status fails the execution; cancelling stops following but may leave the command running. 403 when container terminals are disabled; 409 when the container is not running.
   * `POST /api/environments/{id}/containers/{container}/exec` · requires administrator.
   */
  runCommandInContainer(id: string, container: string, body: ExecInput): Promise<Job>;
  /**
   * Queue a public-image pull.
   * Despite the historical name, private images work too: credentials from a container registry matching the image host and environment are applied when the pull runs.
   * `POST /api/environments/{id}/images/pull` · requires administrator.
   */
  queuePublicImagePull(id: string, body: ImagePull): Promise<Job>;
  /**
   * List local images.
   * Newest first. containers counts the containers (running or not) using each image; dangling images have no tags.
   * `GET /api/environments/{id}/images` · requires any role.
   */
  listLocalImages(id: string, query?: Query): Promise<LocalImage[]>;
  /**
   * Inspect an image.
   * Raw Docker inspection; may contain build arguments or environment values baked into the image.
   * `GET /api/environments/{id}/images/{image}/inspect` · requires administrator.
   */
  inspectImage(id: string, image: string, query?: Query): Promise<DockerObject>;
  /**
   * Read image layers.
   * Build history, newest layer first. createdBy may contain build arguments.
   * `GET /api/environments/{id}/images/{image}/history` · requires administrator.
   */
  readImageLayers(id: string, image: string, query?: Query): Promise<ImageLayer[]>;
  /**
   * Remove an image.
   * Body optional. tag untags one reference of this image instead of removing it. Images used by containers or with several tags return 409 unless force is set.
   * `DELETE /api/environments/{id}/images/{image}` · requires administrator.
   */
  removeImage(id: string, image: string, body: ImageRemoval): Promise<ImageRemovalResult[]>;
  /**
   * Queue an image prune.
   * Body optional. Removes dangling images, or with all=true every image no container uses. The job reports reclaimed space.
   * `POST /api/environments/{id}/images/prune` · requires administrator.
   */
  queueImagePrune(id: string, body: ImagePrune): Promise<Job>;
  /**
   * Check images for updates.
   * Compares each tagged image's pulled digest with the digest its registry serves now (at most 100 tags), using matching registry credentials or anonymous access. Nothing is pulled. status is current, available, local or error.
   * `POST /api/environments/{id}/images/updates` · requires operator or administrator.
   */
  checkImagesForUpdates(id: string): Promise<ImageUpdate[]>;
  /**
   * List Docker networks.
   * Every network with its driver, scope, flags, subnets, options, labels and attached containers with their addresses. predefined marks bridge, host and none.
   * `GET /api/environments/{id}/networks` · requires any role.
   */
  listDockerNetworks(id: string, query?: Query): Promise<DockerNetwork[]>;
  /**
   * Create a Docker network.
   * driver defaults to bridge (macvlan, ipvlan and plugin drivers work where the engine supports them; overlay needs Swarm). subnets take CIDR subnets with an optional gateway and IP range inside them. options are driver options, such as parent for macvlan.
   * `POST /api/environments/{id}/networks` · requires administrator.
   */
  createDockerNetwork(id: string, body: NetworkInput): Promise<NetworkCreated>;
  /**
   * Remove unused Docker networks.
   * Removes every network no container uses; predefined networks stay.
   * `POST /api/environments/{id}/networks/prune` · requires administrator.
   */
  removeUnusedDockerNetworks(id: string): Promise<NetworkPrune>;
  /**
   * Inspect a Docker network.
   * Docker's raw network inspection, by ID or name.
   * `GET /api/environments/{id}/networks/{network}` · requires any role.
   */
  inspectDockerNetwork(id: string, network: string, query?: Query): Promise<DockerObject>;
  /**
   * Remove a Docker network.
   * 409 while containers are attached; predefined networks cannot be removed.
   * `DELETE /api/environments/{id}/networks/{network}` · requires administrator.
   */
  removeDockerNetwork(id: string, network: string): Promise<OK>;
  /**
   * List Docker volumes.
   * Every volume with its driver, mountpoint, options, labels and the containers mounting it. Query sizes=true also measures disk usage (slow on large hosts); size is -1 when not measured. anonymous marks volumes Docker named itself.
   * `GET /api/environments/{id}/volumes` · requires any role.
   */
  listDockerVolumes(id: string, query?: Query): Promise<DockerVolume[]>;
  /**
   * Create a Docker volume.
   * driver defaults to local. options are driver options, such as type, device and o for NFS through the local driver. 409 when the name exists.
   * `POST /api/environments/{id}/volumes` · requires administrator.
   */
  createDockerVolume(id: string, body: VolumeInput): Promise<DockerVolume>;
  /**
   * Remove unused Docker volumes.
   * Removes unused anonymous volumes, or every unused volume with all=true (Docker API 1.42 and later). Body is optional.
   * `POST /api/environments/{id}/volumes/prune` · requires administrator.
   */
  removeUnusedDockerVolumes(id: string, body: VolumePruneInput): Promise<VolumePrune>;
  /**
   * Inspect a Docker volume.
   * Docker's raw volume inspection.
   * `GET /api/environments/{id}/volumes/{volume}` · requires any role.
   */
  inspectDockerVolume(id: string, volume: string, query?: Query): Promise<DockerObject>;
  /**
   * Remove a Docker volume.
   * 409 while a container (running or stopped) uses it. Deletes the volume's data.
   * `DELETE /api/environments/{id}/volumes/{volume}` · requires administrator.
   */
  removeDockerVolume(id: string, volume: string): Promise<OK>;
  /**
   * Attach a volume to a container.
   * Queues a container replacement that adds the mount at target and keeps every other setting. container is a name or ID. 409 when the target is taken, the volume is already mounted or a Git deployment manages the container.
   * `POST /api/environments/{id}/volumes/{volume}/attach` · requires administrator.
   */
  attachVolumeToContainer(id: string, volume: string, body: VolumeAttachment): Promise<Job>;
  /**
   * Connect or disconnect a container.
   * action connect (optional aliases and fixed ipv4 or ipv6 addresses) or disconnect (force for containers that are not running cleanly). container is a name or ID.
   * `POST /api/environments/{id}/networks/{network}/{action}` · requires administrator.
   */
  connectOrDisconnectContainer(id: string, network: string, action: string, body: NetworkConnection): Promise<OK>;
  /**
   * Read image update status.
   * Each image has pinning: digest, version, floating (a tag that moves: latest, a major or minor version, a channel or codename) or untagged, with the risk and the reference pinned to the registry digest; risky counts flagged images. Settings of the scheduled check (the notification address is never returned), the latest result for every image containers use, automatic update policies, the last 50 events and data decisions (pending, then the 20 latest made) left by rollbacks after the new version could write data. state is current, available, local or error; outdated lists containers still running the old digest.
   * `GET /api/image-updates` · requires any role.
   */
  readImageUpdateStatus(query?: Query): Promise<ImageUpdates>;
  /**
   * Save image update settings.
   * Current version required. intervalMinutes 15–10080. notifyUrl (http or https) receives JSON with a text summary for newly found updates; it is encrypted and never listed. clearNotify removes it. healthSeconds 0–1800 (kept when omitted) is how long updated containers must stay healthy.
   * `PUT /api/image-updates/settings` · requires administrator.
   */
  saveImageUpdateSettings(body: ImageUpdateSettingsInput): Promise<ImageUpdateSettings>;
  /**
   * Queue an image update check.
   * Body optional. Checks one environment (environmentId) or all Docker environments. apply also queues automatic updates. Operators can use the on-demand per-environment check instead.
   * `POST /api/image-updates/check` · requires administrator.
   */
  queueImageUpdateCheck(body?: ImageUpdateCheck): Promise<Job>;
  /**
   * Turn on automatic image updates.
   * kind container (target is the container name, with environmentId) or stack (target is the saved stack ID; excluded lists services never updated automatically; fullStack redeploys every other service when any has a new image, instead of only those that do). Automatic updates run as you.
   * `PUT /api/image-updates/policies` · requires administrator.
   */
  turnOnAutomaticImageUpdates(body: ImageUpdatePolicyInput): Promise<ID>;
  /**
   * Turn off automatic image updates.
   * `DELETE /api/image-updates/policies/{id}` · requires administrator.
   */
  turnOffAutomaticImageUpdates(id: string): Promise<OK>;
  /**
   * Update with fresh images now.
   * Pulls the images again and redeploys one container (with its current configuration) or stack (except excluded services), then watches the containers for the health window and rolls back to the previous images when they stop running or turn unhealthy. 409 when the backup gate blocks it, with why, or while a data decision for it is pending.
   * `POST /api/image-updates/apply` · requires administrator.
   */
  updateWithFreshImagesNow(body: ImageUpdateApply): Promise<Job>;
  /**
   * Decide about data after a rollback.
   * decision keep (the data as the new version left it) or restore (from the backup before the update, done as a reviewed restore); note optional. Updates of the container or stack resume. 409 once decided.
   * `POST /api/image-updates/decisions/{id}` · requires administrator.
   */
  decideAboutDataAfterRollback(id: string, body: ImageUpdateDecisionInput): Promise<ImageUpdateDecision>;
  /**
   * List volume protection plans.
   * The cluster's plans with their 20 latest snapshot, drill and restore runs (consistency, snapshots, evidence). verified marks a plan whose latest snapshot set passed a restore drill.
   * `GET /api/environments/{id}/kubernetes/protection` · requires administrator.
   */
  listVolumeProtectionPlans(id: string, query?: Query): Promise<KubernetesProtectionPlan[]>;
  /**
   * Create a volume protection plan.
   * Directly connected clusters only. namespace, pvcs (1–50), mode quiesce (workloads deployment/NAME or statefulset/NAME scaled to 0 while snapshots are taken) or crash, snapshotClass optional, keep 1–100, verify optional (image, command, timeoutSeconds 10–21600).
   * `POST /api/environments/{id}/kubernetes/protection` · requires administrator.
   */
  createVolumeProtectionPlan(id: string, body: KubernetesProtectionPlan): Promise<ID>;
  /**
   * Change a volume protection plan.
   * Current version required.
   * `PUT /api/kubernetes-protection/{plan}` · requires administrator.
   */
  changeVolumeProtectionPlan(plan: string, body: KubernetesProtectionPlan): Promise<ID>;
  /**
   * Remove a volume protection plan.
   * Its snapshots stay in the cluster.
   * `DELETE /api/kubernetes-protection/{plan}` · requires administrator.
   */
  removeVolumeProtectionPlan(plan: string): Promise<OK>;
  /**
   * Snapshot a plan's claims.
   * CSI volume snapshots of every claim, after stopping the writers in quiesce mode (scaled back afterwards); waits until they are ready and prunes sets beyond keep.
   * `POST /api/kubernetes-protection/{plan}/snapshot` · requires administrator.
   */
  snapshotPlanSClaims(plan: string): Promise<Job>;
  /**
   * Run a restore drill.
   * Restores a snapshot set (sourceRun, or the latest) into an isolated namespace, runs the plan's check with the claims mounted at /restore/<claim>, keeps its output and removes the namespace. 409 without a snapshot set.
   * `POST /api/kubernetes-protection/{plan}/drill` · requires administrator.
   */
  runRestoreDrill(plan: string, body: KubernetesRestoreRequest): Promise<Job>;
  /**
   * Restore a snapshot set.
   * Creates the claims, same names, in targetNamespace of the same cluster (created when missing); refuses claims that exist.
   * `POST /api/kubernetes-protection/{plan}/restore` · requires administrator.
   */
  restoreSnapshotSet(plan: string, body: KubernetesRestoreRequest): Promise<Job>;
  /**
   * Read a Kubernetes cluster overview.
   * Kubernetes environments only: version, nodes with capacity and readiness, namespaces and pod phases (first 2000 pods; truncated is set beyond). snapshotAt is set when an asynchronous agent answered from its last check-in.
   * `GET /api/environments/{id}/kubernetes` · requires any role.
   */
  readKubernetesClusterOverview(id: string, query?: Query): Promise<KubernetesOverview>;
  /**
   * Read Kubernetes access.
   * Your role in the cluster (helpdesk, operator, user or admin), where it comes from, and what you may do cluster-wide and in each namespace (read, logs, exec, operate, deploy, secrets, manage). Cluster administrators also get the settings and access entries. 403 without any access.
   * `GET /api/environments/{id}/kubernetes/access` · requires any role.
   */
  readKubernetesAccess(id: string, query?: Query): Promise<KubernetesAccess>;
  /**
   * Give Kubernetes access.
   * Cluster administrators only. principal is user:<id> or group:<id>; role helpdesk, operator, user or admin (admin is cluster-wide); namespaces limit the role (none: the whole cluster); expiresAt optional. problem is set when the cluster role bindings could not be updated.
   * `POST /api/environments/{id}/kubernetes/access` · requires any role.
   */
  giveKubernetesAccess(id: string, body: KubernetesAccessEntry): Promise<KubernetesAccessResult>;
  /**
   * Remove Kubernetes access.
   * Cluster administrators only.
   * `DELETE /api/environments/{id}/kubernetes/access/{entry}` · requires any role.
   */
  removeKubernetesAccess(id: string, entry: string): Promise<KubernetesAccessResult>;
  /**
   * Change Kubernetes cluster settings.
   * Cluster administrators only. restricted (only access entries, server permissions and administrators reach the cluster), defaultNamespaceAdminOnly, showSecrets (users and operators may read Secret values) and bindings (keep wemanageit ClusterRoles and role bindings in the cluster). version must be the current one (409 otherwise).
   * `PUT /api/environments/{id}/kubernetes/settings` · requires any role.
   */
  changeKubernetesClusterSettings(id: string, body: KubernetesSettings): Promise<KubernetesSettingsResult>;
  /**
   * Preview Kubernetes role bindings.
   * Cluster administrators only. The wemanageit:<role> ClusterRoles, the bindings of the groups impersonated requests carry (wemanageit:cluster:<role>, wemanageit:ns:<namespace>:<role>) and stale managed bindings that a sync removes.
   * `GET /api/environments/{id}/kubernetes/access/bindings` · requires any role.
   */
  previewKubernetesRoleBindings(id: string, query?: Query): Promise<KubernetesBindingPlan>;
  /**
   * Apply Kubernetes role bindings.
   * Cluster administrators only. Applies the ClusterRoles and bindings with server-side apply and removes stale ones. Directly connected clusters only.
   * `POST /api/environments/{id}/kubernetes/access/sync` · requires any role.
   */
  applyKubernetesRoleBindings(id: string): Promise<KubernetesSyncResult>;
  /**
   * List Kubernetes namespaces.
   * The namespaces you may read, with phase, labels, system flag, the WeManageIt quota and container defaults, every ResourceQuota's hard limits and use, the people and groups given access to each, and what you may do there (verbs). capacity (people with a cluster-wide role) compares node allocatable CPU and memory with what quotas promise, the namespaces without a CPU and memory quota, and the overcommit limit.
   * `GET /api/environments/{id}/kubernetes/namespaces` · requires any role.
   */
  listKubernetesNamespaces(id: string, query?: Query): Promise<KubernetesNamespaces>;
  /**
   * Create a Kubernetes namespace.
   * Cluster administrators only. name, labels, an optional quota (CPU, memory, CPU and memory limits, storage, pods, Services, claims) as ResourceQuota wemanageit-quota, container defaults (default requests and limits, largest per container) as LimitRange wemanageit-limits, and access for people or groups (helpdesk, operator or user) in the new namespace. 409 when it exists or its quota passes the overcommit limit.
   * `POST /api/environments/{id}/kubernetes/namespaces` · requires any role.
   */
  createKubernetesNamespace(id: string, body: KubernetesNamespaceInput): Promise<KubernetesNamespaceResult>;
  /**
   * Delete a Kubernetes namespace.
   * Cluster administrators only, with confirm set to the namespace name. Deletes everything in it. System namespaces (default, kube-system, kube-public, kube-node-lease) are refused. Access entries lose the namespace.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}` · requires any role.
   */
  deleteKubernetesNamespace(id: string, ns: string): Promise<KubernetesAccessResult>;
  /**
   * Set a namespace quota and container defaults.
   * Cluster administrators only. Replaces the WeManageIt quota and container defaults; empty ones are removed. 409 when the quota passes the overcommit limit.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/limits` · requires any role.
   */
  setNamespaceQuotaAndContainerDefaults(id: string, ns: string, body: KubernetesLimitsInput): Promise<OK>;
  /**
   * Set who may use a namespace.
   * Cluster administrators only. Replaces the namespace-limited access entries naming this namespace with one entry per person or group (helpdesk, operator or user). Cluster-wide entries are not affected.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/access` · requires any role.
   */
  setWhoMayUseNamespace(id: string, ns: string, body: KubernetesNamespaceAccess): Promise<KubernetesAccessResult>;
  /**
   * Apply Kubernetes manifests.
   * YAML or JSON documents (List kinds are flattened, at most 200 objects and 1 MiB), or url: an https address on the public internet to read them from; namespace fills in objects without one. Where the cluster deploys from Git only, the YAML editor and URLs are refused (409) unless its code-only settings allow them. Each object needs deploy in its namespace (user role), and cluster-scoped objects, Roles, RoleBindings, quotas and limit ranges need a cluster administrator (403). The cluster's rules and the governance policies of the environment's groups are checked first (409). Applied with server-side apply as field manager wemanageit; dryRun applies with dryRun=All and changes nothing. Each change has its action (create, update, unchanged) and the object before and after as YAML, with Secret values hidden unless you may read them.
   * `POST /api/environments/{id}/kubernetes/apply` · requires any role.
   */
  applyKubernetesManifests(id: string, body: KubernetesApplyInput): Promise<KubernetesApplyResult>;
  /**
   * Read a Kubernetes object.
   * Any namespaced kind; apiVersion is required for kinds other than the common ones. The object without server-managed fields, as JSON and YAML, and the controller managing it. Secret values are hidden (hidden) unless you may read them.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}` · requires any role.
   */
  readKubernetesObject(id: string, ns: string, kind: string, name: string, query?: Query): Promise<KubernetesObject>;
  /**
   * Delete a Kubernetes object.
   * Needs deploy in the namespace (cluster administrators for Roles, RoleBindings, quotas and limit ranges). Objects a controller manages (Helm, Argo CD, Flux) are refused with 409 unless override=true.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}` · requires any role.
   */
  deleteKubernetesObject(id: string, ns: string, kind: string, name: string): Promise<OK>;
  /**
   * Create a ConfigMap.
   * name, data (keys of letters, digits, '-', '_' and '.'), labels and immutable. Needs deploy in the namespace. 409 when it exists or a policy refuses it.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps` · requires any role.
   */
  createConfigMap(id: string, ns: string, body: KubernetesConfigInput): Promise<KubernetesConfigCreated>;
  /**
   * Read a ConfigMap.
   * Values, binary keys, labels, immutability, manager, resourceVersion, YAML and the workloads using it (usedBy: env for all keys as variables, key for chosen keys, files for a volume).
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}` · requires any role.
   */
  readConfigMap(id: string, ns: string, name: string, query?: Query): Promise<KubernetesConfigDetail>;
  /**
   * Change a ConfigMap.
   * set adds or replaces keys, remove deletes them, labels replaces the labels; resourceVersion detects changes made meanwhile (409). Immutable ConfigMaps are refused, and controller-managed ones unless override=true.
   * `PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}` · requires any role.
   */
  changeConfigMap(id: string, ns: string, name: string, body: KubernetesConfigUpdate): Promise<OK>;
  /**
   * Use a ConfigMap or Secret in a workload.
   * kind is Deployment, StatefulSet, DaemonSet, CronJob or Job. Adds source (ConfigMap or Secret) name to the pod template as env (every key as a variable, with an optional prefix), keys (chosen keys as named variables) or files (a read-only volume at mountPath, optionally only some keys), in one container or all, which rolls the workload out. Refused (409) for controller-managed workloads unless override, and when a variable or mount path is already used.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/attach` · requires any role.
   */
  useConfigMapOrSecretInWorkload(id: string, ns: string, kind: string, name: string, body: KubernetesAttachInput): Promise<OK>;
  /**
   * Create a Secret.
   * Needs deploy in the namespace. type Opaque (data keys and values), kubernetes.io/basic-auth (username, password), kubernetes.io/ssh-auth (ssh-privatekey), kubernetes.io/dockerconfigjson (registry: server, username, password, email) or kubernetes.io/tls (tls: PEM certificate and key); labels and immutable. Values are base64-encoded for the cluster and never logged.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/secrets` · requires any role.
   */
  createSecret(id: string, ns: string, body: KubernetesConfigInput): Promise<KubernetesConfigCreated>;
  /**
   * Read a Secret.
   * Keys, type, labels, manager, resourceVersion and the workloads using it (env, key, files, pull). Values are included only when your role may read Secret values (cluster administrators, or users and operators when the cluster allows it); otherwise hidden is set and values are empty. Reads that return values are audited.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}` · requires any role.
   */
  readSecret(id: string, ns: string, name: string, query?: Query): Promise<KubernetesConfigDetail>;
  /**
   * Change a Secret.
   * Needs deploy in the namespace, not the right to read it: set adds or replaces keys, remove deletes them, other keys stay as they are. resourceVersion detects changes made meanwhile (409); immutable Secrets are refused, and controller-managed ones unless override=true.
   * `PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}` · requires any role.
   */
  changeSecret(id: string, ns: string, name: string, body: KubernetesConfigUpdate): Promise<OK>;
  /**
   * List ingress classes.
   * The cluster's IngressClasses with their controller, whether each is the default, and whether the cluster settings allow people below cluster administrator to use it.
   * `GET /api/environments/{id}/kubernetes/ingressclasses` · requires any role.
   */
  listIngressClasses(id: string, query?: Query): Promise<KubernetesIngressClass[]>;
  /**
   * Create a Service.
   * Needs deploy in the namespace. type ClusterIP, NodePort, LoadBalancer (selector and 1-50 ports: name, port, targetPort as a number or container port name, protocol TCP, UDP or SCTP, nodePort 30000-32767) or ExternalName (externalName). The cluster may refuse load balancers and node ports below cluster administrator, and governance policies may refuse Service types (409).
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/services` · requires any role.
   */
  createService(id: string, ns: string, body: KubernetesServiceInput): Promise<KubernetesConfigCreated>;
  /**
   * Read a Service form.
   * The Service in the shape the create and change forms take, and the controller managing it.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}` · requires any role.
   */
  readServiceForm(id: string, ns: string, name: string, query?: Query): Promise<KubernetesForm>;
  /**
   * Change a Service.
   * As creating, for an existing Service; controller-managed Services need override=true.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}` · requires any role.
   */
  changeService(id: string, ns: string, name: string, body: KubernetesServiceInput): Promise<KubernetesConfigCreated>;
  /**
   * Create an Ingress.
   * Needs deploy in the namespace. class, routes (host, path, pathType Prefix, Exact or ImplementationSpecific, Service and port number or name), TLS (hosts and a TLS Secret), annotations and labels. Refused (409) when the cluster keeps Ingresses to administrators, does not allow the class (or the default class) in the namespace, or makes Ingress unavailable there.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses` · requires any role.
   */
  createIngress(id: string, ns: string, body: KubernetesIngressInput): Promise<KubernetesConfigCreated>;
  /**
   * Read an Ingress form.
   * The Ingress in the shape the create and change forms take, and the controller managing it.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}` · requires any role.
   */
  readIngressForm(id: string, ns: string, name: string, query?: Query): Promise<KubernetesForm>;
  /**
   * Change an Ingress.
   * As creating, for an existing Ingress; controller-managed Ingresses need override=true.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}` · requires any role.
   */
  changeIngress(id: string, ns: string, name: string, body: KubernetesIngressInput): Promise<KubernetesConfigCreated>;
  /**
   * List storage classes.
   * Storage classes with provisioner, default, volume expansion, reclaim policy, binding mode, parameters, the access modes they support (from the cluster settings, a wemanageit.io/access-modes annotation or known provisioners; modesKnown is false for a guess), the cluster rules (enabled, maxSize, capacity) and the size every claim of the class requests. People below cluster administrator see only enabled classes.
   * `GET /api/environments/{id}/kubernetes/storageclasses` · requires any role.
   */
  listStorageClasses(id: string, query?: Query): Promise<KubernetesStorageClass[]>;
  /**
   * Create a volume claim.
   * Needs deploy in the namespace. name, storageClass (the default when empty), size, accessModes and volumeMode (Filesystem or Block). Refused (409) for disabled classes, access modes the class does not support, sizes over the class maximum and claims past the class capacity times the overcommit limit.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/claims` · requires any role.
   */
  createVolumeClaim(id: string, ns: string, body: KubernetesClaimInput): Promise<KubernetesConfigCreated>;
  /**
   * Resize a volume claim.
   * Grows a claim to size. Refused (409) when the storage class does not allow volume expansion, for shrinking, over the class maximum or past its capacity.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/claims/{name}/size` · requires any role.
   */
  resizeVolumeClaim(id: string, ns: string, name: string, body: KubernetesClaimSize): Promise<OK>;
  /**
   * Attach a volume claim to a workload.
   * Mounts claim at mountPath (optionally subPath and readOnly) in one container or all, adding the volume once; the workload rolls out. Mount paths in use are refused, as are controller-managed workloads unless override.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims` · requires any role.
   */
  attachVolumeClaimToWorkload(id: string, ns: string, kind: string, name: string, body: KubernetesMountInput): Promise<OK>;
  /**
   * Detach a volume claim from a workload.
   * Removes the claim's volume and its mounts from the workload; the claim and its data stay. override=true for controller-managed workloads.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims/{claim}` · requires any role.
   */
  detachVolumeClaimFromWorkload(id: string, ns: string, kind: string, name: string, claim: string): Promise<OK>;
  /**
   * List Kubernetes applications.
   * Deployments, StatefulSets and DaemonSets as applications, every namespace or one with namespace: stack (app.kubernetes.io/part-of), images, state and status words, ready and desired replicas, the Services selecting them, URLs from their Ingresses, the managing controller, and editable when made with the application form.
   * `GET /api/environments/{id}/kubernetes/applications` · requires any role.
   */
  listKubernetesApplications(id: string, query?: Query): Promise<KubernetesApplication[]>;
  /**
   * Create a Kubernetes application.
   * Needs deploy in the namespace. spec: name, kind (Deployment, StatefulSet or DaemonSet), image, replicas, stack, command and args, env (values or ConfigMap or Secret keys), envFrom (every key of a ConfigMap or Secret, with a prefix), ports, expose (ClusterIP, NodePort, LoadBalancer) as a Service, an Ingress (host, path, class, TLS), volumes (claim: a new claim of a size, class and access mode, one per replica for StatefulSets; existing claim; configmap; secret; scratch), resources, an HTTP health check, a pull Secret and labels. The objects are checked like any manifest; dryRun returns the changes without storing anything. 409 when a workload of that name exists.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications` · requires any role.
   */
  createKubernetesApplication(id: string, ns: string, body: KubernetesAppInput): Promise<KubernetesAppResult>;
  /**
   * Read a Kubernetes application.
   * The application, its form (spec, when made with the form), its objects, the workload with pods and events, and its webhooks.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}` · requires any role.
   */
  readKubernetesApplication(id: string, ns: string, name: string, query?: Query): Promise<KubernetesAppDetail>;
  /**
   * Change a Kubernetes application.
   * Applications made with the form only (409 otherwise; edit their YAML). The kind cannot change. Objects the new form no longer has are removed (removed), except volume claims, which keep their data (kept). dryRun previews.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}` · requires any role.
   */
  changeKubernetesApplication(id: string, ns: string, name: string, body: KubernetesAppInput): Promise<KubernetesAppResult>;
  /**
   * Remove a Kubernetes application.
   * Deletes the application's objects and webhooks; volume claims only with claims=true. Controller-managed workloads need override=true.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}` · requires any role.
   */
  removeKubernetesApplication(id: string, ns: string, name: string): Promise<KubernetesAppRemoved>;
  /**
   * Create an application webhook.
   * action restart (operate) or image (deploy; rolls the first container to the image a delivery names, a new tag of the same repository unless anyImage). The token is shown once; deliveries POST to /hooks/kubernetes/{id} with X-WMI-Token (or ?token=) and act with the creator's role, checked again each time. Deliveries are audited and at most one every 5 seconds.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks` · requires any role.
   */
  createApplicationWebhook(id: string, ns: string, name: string, body: KubernetesWebhookInput): Promise<KubernetesWebhookCreated>;
  /**
   * Delete an application webhook.
   * Needs operate in the namespace.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks/{hook}` · requires any role.
   */
  deleteApplicationWebhook(id: string, ns: string, name: string, hook: string): Promise<OK>;
  /**
   * Remove a Kubernetes stack.
   * Removes every application of the stack made with the form in the namespace; volume claims only with claims=true.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/stacks/{stack}` · requires any role.
   */
  removeKubernetesStack(id: string, ns: string, stack: string): Promise<KubernetesAppRemoved>;
  /**
   * Restart or scale a workload.
   * Needs operate in the namespace. action restart rolls the pods out again; scale sets replicas (0-1000; not for DaemonSets).
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/{action}` · requires any role.
   */
  restartOrScaleWorkload(id: string, ns: string, kind: string, name: string, action: string, body: KubernetesScale): Promise<OK>;
  /**
   * List Helm releases.
   * Every namespace, or one with namespace: each release's latest revision with status, chart, chart and app version and when it was deployed, read from Helm's release Secrets.
   * `GET /api/environments/{id}/kubernetes/helm/releases` · requires any role.
   */
  listHelmReleases(id: string, query?: Query): Promise<KubernetesHelmRelease[]>;
  /**
   * Read a Helm release.
   * The release with its revision history, notes, the objects in its manifest and the manifest. Values (and Secret values in the manifest) are shown only to people who may read Secret values; reads that show values are audited.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}` · requires any role.
   */
  readHelmRelease(id: string, ns: string, name: string, query?: Query): Promise<KubernetesHelmDetail>;
  /**
   * List Helm repositories.
   * Classic chart repositories (https) and OCI registries (oci://), with their username and whether a password is stored; passwords are never returned.
   * `GET /api/kubernetes/helm/repositories` · requires any role.
   */
  listHelmRepositories(query?: Query): Promise<KubernetesHelmRepo[]>;
  /**
   * Add a Helm repository.
   * name, url (https://… with an index.yaml, or oci://registry/path), username and password (sealed). Plain http only for loopback addresses.
   * `POST /api/kubernetes/helm/repositories` · requires administrator.
   */
  addHelmRepository(body: KubernetesHelmRepoInput): Promise<ID>;
  /**
   * Change a Helm repository.
   * An empty password keeps the stored one; version must be current (409). Clears the cached index.
   * `PUT /api/kubernetes/helm/repositories/{repo}` · requires administrator.
   */
  changeHelmRepository(repo: string, body: KubernetesHelmRepoInput): Promise<ID>;
  /**
   * Remove a Helm repository.
   * Releases installed from it keep running; they can no longer be upgraded from it.
   * `DELETE /api/kubernetes/helm/repositories/{repo}` · requires administrator.
   */
  removeHelmRepository(repo: string): Promise<OK>;
  /**
   * Search Helm charts.
   * q matches chart names and descriptions in classic repositories (indexes are cached for ten minutes; repository limits one). Each chart at its newest version; problems name repositories that could not be read. OCI registries cannot be searched; name the chart.
   * `GET /api/kubernetes/helm/charts` · requires any role.
   */
  searchHelmCharts(query?: Query): Promise<KubernetesChartSearch>;
  /**
   * List chart versions.
   * repo is an ID or name. Versions newest first, with app version, creation and deprecation (classic) or registry tags (OCI).
   * `GET /api/kubernetes/helm/repositories/{repo}/charts/{chart}` · requires any role.
   */
  listChartVersions(repo: string, chart: string, query?: Query): Promise<KubernetesChartVersion[]>;
  /**
   * Read a chart's default values.
   * version is required. The chart's values.yaml and README.md, from its archive.
   * `GET /api/kubernetes/helm/repositories/{repo}/charts/{chart}/values` · requires any role.
   */
  readChartSDefaultValues(repo: string, chart: string, query?: Query): Promise<KubernetesChartInfo>;
  /**
   * Preview a Helm release.
   * Needs deploy in the namespace. Renders the chart (helm template) with the values and checks every object like a manifest (403, 409). source is a repository and chart with an optional version (the newest stable when empty), or git (a saved repository you may read, a folder and an optional pinned commit). Secret values in the manifest are hidden unless you may read them.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview` · requires any role.
   */
  previewHelmRelease(id: string, ns: string, body: KubernetesReleaseInput): Promise<KubernetesReleaseResult>;
  /**
   * Install a Helm release.
   * As the preview, then helm upgrade --install with the chart archive (credentials never reach helm). The source and values (sealed) are recorded. 409 when the release exists.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases` · requires any role.
   */
  installHelmRelease(id: string, ns: string, body: KubernetesReleaseInput): Promise<KubernetesReleaseResult>;
  /**
   * Upgrade a Helm release.
   * As installing, for an existing release; reuseValues keeps the values recorded at its last deployment from WeManageIt.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}` · requires any role.
   */
  upgradeHelmRelease(id: string, ns: string, name: string, body: KubernetesReleaseInput): Promise<KubernetesReleaseResult>;
  /**
   * Uninstall a Helm release.
   * Needs deploy in the namespace. helm uninstall, and the recorded source is removed.
   * `DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}` · requires any role.
   */
  uninstallHelmRelease(id: string, ns: string, name: string): Promise<OK>;
  /**
   * Check a Helm release against its source.
   * Releases WeManageIt installed only (404 otherwise). source lists objects whose rendering at the deployed version or commit differs from the deployed release; cluster lists objects changed in or missing from the cluster; newer is a newer chart version or commit for unpinned sources.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/drift` · requires any role.
   */
  checkHelmReleaseAgainstItsSource(id: string, ns: string, name: string, query?: Query): Promise<KubernetesDrift>;
  /**
   * Change how a Helm release follows its source.
   * follow upgrades to newer chart versions or commits; enforce re-applies the deployed version when the release drifts. Checked every 5 minutes and on webhook calls, acting with your role (you become the release's owner).
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/source` · requires any role.
   */
  changeHowHelmReleaseFollowsItsSource(id: string, ns: string, name: string, body: KubernetesSourceUpdate): Promise<OK>;
  /**
   * Read a Helm release webhook.
   * Needs deploy in the namespace. The path and secret of the release's webhook: POST /hooks/kubernetes-helm/{id} with X-WMI-Token, X-Gitlab-Token or a GitHub-style X-Hub-Signature-256 checks the release at once. Audited.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/hook` · requires any role.
   */
  readHelmReleaseWebhook(id: string, ns: string, name: string, query?: Query): Promise<KubernetesReleaseHook>;
  /**
   * List GitOps deployments.
   * deployments: manifests from Git folders synced into the cluster (in namespaces you may read), with their repository, folder, pin, default namespace, pruning, automatic sync and self-healing, owner, last commit, check, result, log and applied objects. releases: Helm releases WeManageIt installed, with their sources.
   * `GET /api/environments/{id}/kubernetes/gitops` · requires any role.
   */
  listGitOpsDeployments(id: string, query?: Query): Promise<KubernetesGitOps>;
  /**
   * Create a GitOps deployment.
   * Needs deploy in namespace (where objects without a namespace go) and read on the Git repository. Every .yaml, .yml and .json manifest in the folder (Kustomize overlays are refused) is labelled wemanageit.io/gitops=<id>, checked like any manifest and applied at once; the result or problem is returned. auto syncs when the branch moves (checked every 5 minutes); heal re-applies at every check; prune deletes objects removed from Git that this deployment made. Syncs act with your role from now on.
   * `POST /api/environments/{id}/kubernetes/gitops` · requires any role.
   */
  createGitOpsDeployment(id: string, body: KubernetesGitSyncInput): Promise<KubernetesGitSyncSaved>;
  /**
   * Preview a GitOps deployment.
   * What a deployment would apply and prune, as a dry run, without saving it; sync names an existing deployment to compare with.
   * `POST /api/environments/{id}/kubernetes/gitops/preview` · requires any role.
   */
  previewGitOpsDeployment(id: string, body: KubernetesGitSyncInput): Promise<KubernetesGitSyncResult>;
  /**
   * Change a GitOps deployment.
   * As creating; also needs deploy where it deployed before. Syncs at once.
   * `PUT /api/environments/{id}/kubernetes/gitops/{sync}` · requires any role.
   */
  changeGitOpsDeployment(id: string, sync: string, body: KubernetesGitSyncInput): Promise<KubernetesGitSyncSaved>;
  /**
   * Remove a GitOps deployment.
   * Stops syncing. With prune=true also deletes the objects it applied that still carry its label.
   * `DELETE /api/environments/{id}/kubernetes/gitops/{sync}` · requires any role.
   */
  removeGitOpsDeployment(id: string, sync: string): Promise<KubernetesGitSyncRemoved>;
  /**
   * Sync a GitOps deployment.
   * Needs operate in its namespace. Applies the folder now, as the deployment's owner.
   * `POST /api/environments/{id}/kubernetes/gitops/{sync}/sync` · requires any role.
   */
  syncGitOpsDeployment(id: string, sync: string): Promise<KubernetesGitSyncResult>;
  /**
   * Read a GitOps deployment webhook.
   * Needs deploy in its namespace. POST /hooks/kubernetes-git/{id} with X-WMI-Token, X-Gitlab-Token or a GitHub-style X-Hub-Signature-256 syncs it at once. Audited.
   * `GET /api/environments/{id}/kubernetes/gitops/{sync}/hook` · requires any role.
   */
  readGitOpsDeploymentWebhook(id: string, sync: string, query?: Query): Promise<KubernetesReleaseHook>;
  /**
   * Read Kubernetes node resources.
   * Nodes with readiness, cordoning, roles, conditions under pressure, taints, allocatable CPU, memory and pods, what running pods request and limit, and current usage from the Kubernetes Metrics API (metrics is metrics-server when it answered); namespaces (those you may read) with pods, requests and usage; and the cluster's Prometheus server, without its token.
   * `GET /api/environments/{id}/kubernetes/resources` · requires any role.
   */
  readKubernetesNodeResources(id: string, query?: Query): Promise<KubernetesResources>;
  /**
   * Read Kubernetes CPU and memory history.
   * scope cluster (a cluster-wide role), node (name), namespace (name) or pod (name as namespace/pod); range 1h, 6h, 24h or 7d. CPU in cores and memory in bytes, up to 240 points, with the capacity they are measured against (allocatable, or a namespace quota). From Prometheus when the cluster has one (source prometheus), otherwise from WeManageIt's minute samples of the Metrics API, kept for 7 days (pods need Prometheus). problems explains missing data.
   * `GET /api/environments/{id}/kubernetes/metrics` · requires any role.
   */
  readKubernetesCPUAndMemoryHistory(id: string, query?: Query): Promise<KubernetesMetricSeries>;
  /**
   * Connect Prometheus to a Kubernetes cluster.
   * Cluster administrators only. url (http or https), an optional bearer token (sealed; empty keeps the stored one) and CA certificate. Checked with a query before saving (502 when it does not answer). An empty url removes it.
   * `PUT /api/environments/{id}/kubernetes/prometheus` · requires any role.
   */
  connectPrometheusToKubernetesCluster(id: string, body: KubernetesPrometheusInput): Promise<OK>;
  /**
   * List Kubernetes workloads.
   * Deployments, StatefulSets, DaemonSets, Jobs (except those a CronJob started) and CronJobs across every namespace, or one with namespace. Each has a state (healthy, progressing, failing or idle) counted in health, and the application or stack it belongs to (app.kubernetes.io part-of, instance or name) grouped in apps with its worst state. Kinds the connection cannot list are named in missing.
   * `GET /api/environments/{id}/kubernetes/workloads` · requires any role.
   */
  listKubernetesWorkloads(id: string, query?: Query): Promise<KubernetesWorkloads>;
  /**
   * List Kubernetes Services.
   * Every namespace, or one with namespace: type, cluster IP, ports, selector, external addresses (external IPs, load balancer, external name), the controller managing it and ready endpoints from EndpointSlices (null when they cannot be read).
   * `GET /api/environments/{id}/kubernetes/services` · requires any role.
   */
  listKubernetesServices(id: string, query?: Query): Promise<KubernetesService[]>;
  /**
   * List Kubernetes Ingresses.
   * Every namespace, or one with namespace: class, hosts, routes (host, path, Service and port), TLS hosts and load balancer addresses.
   * `GET /api/environments/{id}/kubernetes/ingresses` · requires any role.
   */
  listKubernetesIngresses(id: string, query?: Query): Promise<KubernetesIngress[]>;
  /**
   * List Kubernetes ConfigMaps.
   * Every namespace, or one with namespace: key names, total size, immutability and manager. Never values.
   * `GET /api/environments/{id}/kubernetes/configmaps` · requires any role.
   */
  listKubernetesConfigMaps(id: string, query?: Query): Promise<KubernetesConfig[]>;
  /**
   * List Kubernetes Secrets.
   * Every namespace, or one with namespace: type, key names, approximate decoded size, immutability and manager. Never values.
   * `GET /api/environments/{id}/kubernetes/secrets` · requires any role.
   */
  listKubernetesSecrets(id: string, query?: Query): Promise<KubernetesConfig[]>;
  /**
   * List Kubernetes volumes.
   * Persistent volume claims (every namespace, or one with namespace) with phase, requested and bound capacity, class, access modes, bound volume and the pods mounting them; and PersistentVolumes (with a namespace, those bound to it). volumesHidden is set when the connection cannot list PersistentVolumes.
   * `GET /api/environments/{id}/kubernetes/storage` · requires any role.
   */
  listKubernetesVolumes(id: string, query?: Query): Promise<KubernetesStorage>;
  /**
   * Read a Kubernetes namespace.
   * Deployments, StatefulSets and DaemonSets with desired, ready, updated and available replicas, rollout revision, images, selector, the controller managing the manifest (Helm, Argo CD, Flux) and failing conditions; pods with readiness, restarts, node, owner and waiting reason; services, ingresses and persistent volume claims. Read-only; ingresses and claims are left out when the cluster role does not grant them.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}` · requires any role.
   */
  readKubernetesNamespace(id: string, ns: string, query?: Query): Promise<KubernetesNamespace>;
  /**
   * Read a Kubernetes workload.
   * kind is Deployment, StatefulSet, DaemonSet, Job or CronJob. The workload with its rollout state, the pods its selector matches (a Job's pods; a CronJob's recent Jobs, newest first, in jobs, and their pods) and its 50 most recent events.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}` · requires any role.
   */
  readKubernetesWorkload(id: string, ns: string, kind: string, name: string, query?: Query): Promise<KubernetesWorkload>;
  /**
   * Read a Kubernetes pod.
   * Node, IP, QoS class, conditions, each container's image and image ID, readiness, restarts, current and last state with reasons and exit code, requests and limits, and recent events.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}` · requires any role.
   */
  readKubernetesPod(id: string, ns: string, pod: string, query?: Query): Promise<KubernetesPod>;
  /**
   * Ask for a pod console.
   * Needs exec in the namespace (operator role and above), container terminals enabled in the terminal settings and an environment that allows terminals; clusters connected through an agent are refused. container is required; shell is an absolute path (default bash, else sh); cols and rows size the terminal. Returns a single-use ticket, valid for one minute, for you on this cluster.
   * `POST /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/exec` · requires any role.
   */
  askForPodConsole(id: string, ns: string, pod: string, body: KubernetesExecInput): Promise<KubernetesExecTicket>;
  /**
   * Read through the Kubernetes API proxy.
   * The Kubernetes API for kubectl and other clients, as you: path is the API path (api/v1/…, apis/…, version). Authenticate with a WeManageIt API key as a bearer token (the request protection header is not needed then). Needs a role in the cluster, role bindings kept in the cluster (409 otherwise) and a direct connection. Requests impersonate you (user wemanageit:<username>, groups for your roles); your own Authorization and Impersonate-* headers are dropped. Creates, replacements and server-side apply pass the cluster's WeManageIt rules and governance policies (403); exec, attach and port forwarding follow the terminal settings. Writes are audited as kubernetes.proxy. Responses, including watches and upgrades, are the cluster's.
   * `GET /api/environments/{id}/kubernetes/proxy/{path}` · requires any role.
   */
  readThroughKubernetesAPIProxy(id: string, path: string, query?: Query): Promise<KubernetesAPIObject>;
  /**
   * Post through the Kubernetes API proxy.
   * See GET; the same checks apply.
   * `POST /api/environments/{id}/kubernetes/proxy/{path}` · requires any role.
   */
  postThroughKubernetesAPIProxy(id: string, path: string): Promise<KubernetesAPIObject>;
  /**
   * Put through the Kubernetes API proxy.
   * See GET; the same checks apply.
   * `PUT /api/environments/{id}/kubernetes/proxy/{path}` · requires any role.
   */
  putThroughKubernetesAPIProxy(id: string, path: string): Promise<KubernetesAPIObject>;
  /**
   * Patch through the Kubernetes API proxy.
   * See GET; the same checks apply.
   * `PATCH /api/environments/{id}/kubernetes/proxy/{path}` · requires any role.
   */
  patchThroughKubernetesAPIProxy(id: string, path: string): Promise<KubernetesAPIObject>;
  /**
   * Delete through the Kubernetes API proxy.
   * See GET; the same checks apply.
   * `DELETE /api/environments/{id}/kubernetes/proxy/{path}` · requires any role.
   */
  deleteThroughKubernetesAPIProxy(id: string, path: string): Promise<KubernetesAPIObject>;
  /**
   * Run a kubectl command.
   * command without the leading kubectl, split like a shell (quotes, backslashes); input is what -f - reads. Runs kubectl on Core through the API proxy as you, with the same requirements, for at most 2 minutes, keeping 1 MiB of output. Available: get, describe, logs, top, explain, api-resources, api-versions, version, cluster-info, auth, events, create, apply, delete, replace, patch, label, annotate, scale, rollout, set, expose, run, autoscale, cordon, uncordon, drain, taint, exec, wait, diff, certificate. Refused (400): other credentials or servers (--kubeconfig, --context, --server, --token, --as…), local files (-f other than -, -k, --from-file, -o …-file), interactive flags (-i, -t, --attach) and following (-w, --watch, logs -f). Audited as kubernetes.kubectl.
   * `POST /api/environments/{id}/kubernetes/kubectl` · requires any role.
   */
  runKubectlCommand(id: string, body: KubernetesKubectlInput): Promise<KubernetesKubectlResult>;
  /**
   * Read Pod Security levels.
   * For each namespace you can read: its enforce, audit and warn levels (privileged, baseline, restricted or none), its running pods, how many of them the baseline and restricted levels would refuse, and why (up to 50 pods). default is the level namespaces WeManageIt creates get.
   * `GET /api/environments/{id}/kubernetes/podsecurity` · requires any role.
   */
  readPodSecurityLevels(id: string, query?: Query): Promise<KubernetesPodSecurity>;
  /**
   * Set Pod Security levels.
   * Needs manage in the namespace. Sets the pod-security.kubernetes.io labels (with -version latest); an empty level removes the label. Kubernetes keeps running pods; new ones must meet the enforce level.
   * `PUT /api/environments/{id}/kubernetes/namespaces/{ns}/podsecurity` · requires any role.
   */
  setPodSecurityLevels(id: string, ns: string, body: KubernetesPodSecurityInput): Promise<OK>;
  /**
   * Read Gatekeeper's state.
   * Whether Gatekeeper's ConstraintTemplate API is served, its controller and audit deployments, the running and offered version, and whether WeManageIt installed it.
   * `GET /api/environments/{id}/kubernetes/gatekeeper` · requires any role.
   */
  readGatekeeperSState(id: string, query?: Query): Promise<KubernetesGatekeeper>;
  /**
   * Install or upgrade Gatekeeper.
   * Cluster administrators. Downloads the pinned Gatekeeper release manifest, refuses it unless its SHA-256 matches, and applies it with server-side apply, labelled as WeManageIt's. Audited.
   * `POST /api/environments/{id}/kubernetes/gatekeeper` · requires any role.
   */
  installOrUpgradeGatekeeper(id: string): Promise<KubernetesGatekeeper>;
  /**
   * Remove Gatekeeper.
   * Cluster administrators. Deletes the objects WeManageIt installed, which removes every constraint. 409 while policies use the gatekeeper engine, or when WeManageIt did not install it.
   * `DELETE /api/environments/{id}/kubernetes/gatekeeper` · requires any role.
   */
  removeGatekeeper(id: string): Promise<KubernetesGatekeeper>;
  /**
   * List admission policies.
   * Policy definitions with their state in the cluster (pending, applied, waiting, error, disabled), message, Gatekeeper violations and last application; the rule catalog; which engines the cluster offers; when policies were last reconciled.
   * `GET /api/environments/{id}/kubernetes/policies` · requires any role.
   */
  listAdmissionPolicies(id: string, query?: Query): Promise<KubernetesPolicies>;
  /**
   * Create an admission policy.
   * Cluster administrators. template is require-limits, allowed-registries (params.registries), no-latest, no-privileged, required-labels (params.labels) or custom (custom: YAML of ValidatingAdmissionPolicies and bindings, or Gatekeeper ConstraintTemplates and constraints). engine vap or gatekeeper (409 when the cluster lacks it); action deny, warn or audit; namespaces limits it (otherwise all but kube-system). dryRun returns {yaml} with the objects instead. Applied at once and kept in step by the background loop.
   * `POST /api/environments/{id}/kubernetes/policies` · requires any role.
   */
  createAdmissionPolicy(id: string, body: KubernetesPolicyInput): Promise<KubernetesPolicy>;
  /**
   * Change an admission policy.
   * As creating; the name stays. enabled false removes it from the cluster and keeps the definition.
   * `PUT /api/environments/{id}/kubernetes/policies/{policy}` · requires any role.
   */
  changeAdmissionPolicy(id: string, policy: string, body: KubernetesPolicyInput): Promise<KubernetesPolicy>;
  /**
   * Delete an admission policy.
   * Cluster administrators. Removes it from WeManageIt and the cluster.
   * `DELETE /api/environments/{id}/kubernetes/policies/{policy}` · requires any role.
   */
  deleteAdmissionPolicy(id: string, policy: string): Promise<OK>;
  /**
   * Reconcile admission policies now.
   * Cluster administrators. Applies every enabled policy, restores objects changed in the cluster (reported in the policy's message and audited as kubernetes.policy.restore), removes ones no policy wants and reads Gatekeeper violations. The background loop does the same at the check interval.
   * `POST /api/environments/{id}/kubernetes/policies/reconcile` · requires any role.
   */
  reconcileAdmissionPoliciesNow(id: string): Promise<KubernetesPolicies>;
  /**
   * Read a cluster's platform and lifecycle.
   * platform is detected from the nodes (Amazon EKS, Azure AKS, Google GKE, Talos, k3s, RKE2, OpenShift or Kubernetes) with an OS image and kubelet version. For clusters connected with cloud credentials (managed), the provider's view: state, control plane version, offered upgrades and node pools; problem explains a provider error.
   * `GET /api/environments/{id}/kubernetes/lifecycle` · requires any role.
   */
  readClusterSPlatformAndLifecycle(id: string, query?: Query): Promise<KubernetesLifecycle>;
  /**
   * Upgrade a managed cluster.
   * Cluster administrators, for clusters connected with cloud credentials (409 otherwise). Starts a control plane upgrade, or a node pool's when nodePool is set, at the provider (EKS UpdateClusterVersion and UpdateNodegroupVersion, AKS managed cluster and agent pool versions, GKE updateMaster and node pool update). Audited.
   * `POST /api/environments/{id}/kubernetes/lifecycle/upgrade` · requires any role.
   */
  upgradeManagedCluster(id: string, body: KubernetesUpgradeInput): Promise<Job>;
  /**
   * Cordon, uncordon or drain a node.
   * Cluster administrators. action cordon or uncordon sets whether new pods are scheduled there ({ok}); drain cordons the node and evicts its pods through the Eviction API, so PodDisruptionBudgets are respected: evicted pods, blocked ones with the reason, and skipped DaemonSet and static pods.
   * `POST /api/environments/{id}/kubernetes/nodes/{node}/{action}` · requires any role.
   */
  cordonUncordonOrDrainNode(id: string, node: string, action: string): Promise<KubernetesDrain>;
  /**
   * Connect a managed cluster.
   * auth.provider eks (region, accessKeyId, secretAccessKey), aks (tenantId, clientId, clientSecret of a service principal, subscriptionId, resourceGroup) or gke (project, location, serviceAccountJson); auth.cluster is its name at the provider. Core reads the API address and CA from the provider, stores the credentials sealed and signs in with short-lived tokens: a presigned STS request for EKS, an Entra ID token for AKS, a Google OAuth token for GKE. The connection is checked before it is kept (502 with the reason).
   * `POST /api/kubernetes/cloud` · requires administrator.
   */
  connectManagedCluster(body: KubernetesCloudImport): Promise<Environment>;
  /**
   * Read the Sidero Omni connection.
   * Whether Omni is connected, its address, its machine classes, and the Talos clusters WeManageIt provisioned with their state (provisioning, ready, error) and the environment each became.
   * `GET /api/kubernetes/omni` · requires administrator.
   */
  readSideroOmniConnection(query?: Query): Promise<KubernetesOmni>;
  /**
   * Connect Sidero Omni.
   * endpoint is Omni's https address; key a service account key (omnictl serviceaccount create). Checked by listing machine classes (502 when refused); the key is stored sealed. Audited.
   * `PUT /api/kubernetes/omni` · requires administrator.
   */
  connectSideroOmni(body: KubernetesOmniConnection): Promise<KubernetesOmni>;
  /**
   * Disconnect Sidero Omni.
   * Forgets the address and key. Clusters stay in Omni.
   * `DELETE /api/kubernetes/omni` · requires administrator.
   */
  disconnectSideroOmni(): Promise<OK>;
  /**
   * Provision a Talos cluster with Omni.
   * Builds an Omni cluster template (Kubernetes and Talos versions, 1, 3 or 5 control plane machines and up to 200 workers from machine classes), validates and syncs it with omnictl. The background loop watches it; when Omni reports it ready, WeManageIt fetches a service account kubeconfig and connects it as a Kubernetes environment tagged talos and omni.
   * `POST /api/kubernetes/omni/clusters` · requires administrator.
   */
  provisionTalosClusterWithOmni(body: KubernetesOmniClusterInput): Promise<KubernetesOmni>;
  /**
   * Check a Talos cluster now.
   * Asks Omni for the cluster's state at once, and connects it when ready.
   * `POST /api/kubernetes/omni/clusters/{cluster}/check` · requires administrator.
   */
  checkTalosClusterNow(cluster: string): Promise<KubernetesOmni>;
  /**
   * Delete a Talos cluster.
   * Deletes the cluster template in Omni, which tears the cluster down and frees its machines, and removes its environment from WeManageIt. Audited.
   * `DELETE /api/kubernetes/omni/clusters/{cluster}` · requires administrator.
   */
  deleteTalosCluster(cluster: string): Promise<OK>;
  /**
   * Read a pod container's logs.
   * container is required. The same options as container logs: tail 1–10000 lines (default 500), since, timestamps, and q with regex, ignoreCase and invert; previous=true reads the instance before the last restart. Uses the logs role from Settings.
   * `GET /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/logs` · requires any role.
   */
  readPodContainerSLogs(id: string, ns: string, pod: string, query?: Query): Promise<Logs>;
  /**
   * List Docker Swarms.
   * Connected Swarms with their manager servers in the order Core tries them, and the health recorded by the last check (healthy, degraded, down or unknown) with its summary and time.
   * `GET /api/swarms` · requires any role.
   */
  listDockerSwarms(query?: Query): Promise<Swarm[]>;
  /**
   * Connect a Docker Swarm.
   * managers are 1–7 Docker servers on the Swarm's manager nodes, tried in order. Every reachable one must be an active manager of the same Swarm, and at least one must answer so the Swarm can be identified; unreachable ones are accepted and listed in warnings. Each Swarm is connected once.
   * `POST /api/swarms` · requires administrator.
   */
  connectDockerSwarm(body: SwarmInput): Promise<SwarmSaved>;
  /**
   * Read a Docker Swarm.
   * The Swarm with its managers and recorded health.
   * `GET /api/swarms/{id}` · requires any role.
   */
  readDockerSwarm(id: string, query?: Query): Promise<Swarm>;
  /**
   * Change a Docker Swarm.
   * Renames the Swarm or changes its managers; the current version is required. 409 when the managers now belong to a different Swarm.
   * `PUT /api/swarms/{id}` · requires administrator.
   */
  changeDockerSwarm(id: string, body: SwarmInput): Promise<SwarmSaved>;
  /**
   * Disconnect a Docker Swarm.
   * Forgets the Swarm and resolves its alert. Nothing changes on the Swarm itself; the manager servers stay.
   * `DELETE /api/swarms/{id}` · requires administrator.
   */
  disconnectDockerSwarm(id: string): Promise<OK>;
  /**
   * Check a Swarm's health.
   * Reads the Swarm now: each manager server's reachability, node readiness and availability, manager quorum, services below their desired task count and paused updates. down when no manager answers or quorum is lost, degraded with any problem, otherwise healthy. The result is recorded, and a swarm_health alert is raised (warning when degraded, critical when down) or resolved.
   * `GET /api/swarms/{id}/health` · requires any role.
   */
  checkSwarmSHealth(id: string, query?: Query): Promise<SwarmHealth>;
  /**
   * Read the Swarm join commands.
   * docker swarm join commands for a new worker and a new manager, with the join tokens and a manager address. The tokens are secrets; every read is audited.
   * `GET /api/swarms/{id}/join` · requires administrator.
   */
  readSwarmJoinCommands(id: string, query?: Query): Promise<SwarmJoin>;
  /**
   * List Swarm nodes.
   * Managers first, then workers by hostname: role, availability, state with its message, address, leader and manager reachability, engine version, platform, CPUs, memory and labels. via marks the node Core is connected through.
   * `GET /api/swarms/{id}/nodes` · requires any role.
   */
  listSwarmNodes(id: string, query?: Query): Promise<SwarmNode[]>;
  /**
   * Inspect a Swarm node.
   * Docker's raw node inspection, by ID or hostname.
   * `GET /api/swarms/{id}/nodes/{node}` · requires any role.
   */
  inspectSwarmNode(id: string, node: string, query?: Query): Promise<DockerObject>;
  /**
   * Change a Swarm node.
   * availability active, pause or drain (drain moves its tasks elsewhere); role worker or manager (promote or demote); labels replace the node's labels, used by placement constraints. Empty fields keep their value. The manager Core is connected through cannot demote itself.
   * `PUT /api/swarms/{id}/nodes/{node}` · requires administrator.
   */
  changeSwarmNode(id: string, node: string, body: SwarmNodeInput): Promise<OK>;
  /**
   * Remove a Swarm node.
   * Removes a node that has left the Swarm. A node that is still up needs force=1; managers must be demoted first.
   * `DELETE /api/swarms/{id}/nodes/{node}` · requires administrator.
   */
  removeSwarmNode(id: string, node: string): Promise<OK>;
  /**
   * List Swarm services.
   * Every service with its image, mode (replicated, global, replicated-job, global-job) and replicas, Docker's running, desired and completed task counts, published ports, labels, the stack it belongs to, update state, and whether it can be rolled back. stack=<name> keeps one stack's services.
   * `GET /api/swarms/{id}/services` · requires any role.
   */
  listSwarmServices(id: string, query?: Query): Promise<SwarmService[]>;
  /**
   * Create a Swarm service.
   * name, image and mode with replicas; command, args, env, workdir, user, service and container labels; ports (target, published, protocol tcp/udp/sctp, mode ingress or host); networks with aliases; mounts (volume, bind, tmpfs or cluster); configs and secrets by name as files (target, uid, gid, octal mode); placement (constraints such as node.role==worker, spread preferences, maxReplicas per node); resources (cpuLimit and cpuReservation in CPUs, memoryLimit and memoryReservation in bytes, pidsLimit); restart, update and rollback policies (durations such as 10s). Registry credentials for the manager server apply to the image. Security restrictions of every manager server apply: bind mounts, the host network, added capabilities, sysctls and unconfined profiles can be refused (403).
   * `POST /api/swarms/{id}/services` · requires administrator.
   */
  createSwarmService(id: string, body: SwarmServiceInput): Promise<SwarmServiceSaved>;
  /**
   * Read a Swarm service.
   * The service row, its definition as the form reads it (input; environment values masked for people who are not administrators) and its tasks, current first.
   * `GET /api/swarms/{id}/services/{service}` · requires any role.
   */
  readSwarmService(id: string, service: string, query?: Query): Promise<SwarmServiceDetail>;
  /**
   * Change a Swarm service.
   * The same fields as create, with the version read. Settings the form does not cover (health checks, DNS, extra hosts and others) are kept; masked environment values keep their current value. 409 when the service changed since it was read. Docker rolls the change out with the update policy.
   * `PUT /api/swarms/{id}/services/{service}` · requires administrator.
   */
  changeSwarmService(id: string, service: string, body: SwarmServiceInput): Promise<SwarmServiceSaved>;
  /**
   * Remove a Swarm service.
   * Removes the service and its tasks.
   * `DELETE /api/swarms/{id}/services/{service}` · requires administrator.
   */
  removeSwarmService(id: string, service: string): Promise<OK>;
  /**
   * Inspect a Swarm service.
   * Docker's raw service object, with its previous definition; environment values are masked for people who are not administrators.
   * `GET /api/swarms/{id}/services/{service}/inspect` · requires any role.
   */
  inspectSwarmService(id: string, service: string, query?: Query): Promise<DockerObject>;
  /**
   * Read and search a service's logs.
   * docker service logs across all its tasks, each line prefixed with its task (service.slot@node). The same options as container logs: tail 1–10000 lines (default 500), since, until, timestamps, stream, and q with regex, ignoreCase and invert. Uses the logs role from Settings. 409 for services whose log driver Docker cannot read back.
   * `GET /api/swarms/{id}/services/{service}/logs` · requires any role.
   */
  readAndSearchServiceSLogs(id: string, service: string, query?: Query): Promise<Logs>;
  /**
   * Scale a Swarm service.
   * Sets a replicated service's replicas (0–1000). 409 for global services and jobs.
   * `POST /api/swarms/{id}/services/{service}/scale` · requires operator or administrator.
   */
  scaleSwarmService(id: string, service: string, body: SwarmScale): Promise<SwarmServiceSaved>;
  /**
   * Restart a Swarm service.
   * Replaces every task with the same definition, as docker service update --force does, following the update policy.
   * `POST /api/swarms/{id}/services/{service}/restart` · requires operator or administrator.
   */
  restartSwarmService(id: string, service: string): Promise<SwarmServiceSaved>;
  /**
   * Roll back a Swarm service.
   * Returns to the definition before the last update, following the rollback policy. 409 when there is none.
   * `POST /api/swarms/{id}/services/{service}/rollback` · requires operator or administrator.
   */
  rollBackSwarmService(id: string, service: string): Promise<SwarmServiceSaved>;
  /**
   * List Swarm tasks.
   * Tasks of every service (or service=<name or ID>) with their service, slot, node, desired and current state, message, error, container and exit code, and counts of current and desired states across them. state=<state> keeps one current state; state=current keeps tasks not being shut down.
   * `GET /api/swarms/{id}/tasks` · requires any role.
   */
  listSwarmTasks(id: string, query?: Query): Promise<SwarmTasks>;
  /**
   * Deploy a container as a Swarm service.
   * Deploys a container deployment as a service: a container's settings on a server (environmentId and container, by ID or name) or a container definition as the container editor saves it (deployment). Image, command, environment, labels, ports (through the routing mesh), mounts, restart policy, and memory, CPU and process limits, working directory, user and entrypoint from docker run options carry over; name, replicas and networks (overlay networks to join instead of the container's network) can be set. skipped lists what could not be carried over. preview=true converts without creating; 200.
   * `POST /api/swarms/{id}/services/from-container` · requires administrator.
   */
  deployContainerAsSwarmService(id: string, body: SwarmFromContainer): Promise<SwarmConverted>;
  /**
   * List Swarm stacks.
   * Stacks found by Docker's com.docker.stack.namespace label on services, networks, configs and secrets, with their service and task counts, plus stacks whose definition WeManageIt keeps (saved), with who deployed them last, when and the execution.
   * `GET /api/swarms/{id}/stacks` · requires any role.
   */
  listSwarmStacks(id: string, query?: Query): Promise<SwarmStack[]>;
  /**
   * Deploy a Swarm stack.
   * Saves the Compose definition (variables sealed) and runs docker stack deploy through the first reachable manager server: directly for local-socket and TLS servers, through a loopback proxy for agent-managed ones. variables are interpolated into the file (masked values keep the saved ones); prune removes services no longer in the file; resolveImage is always (default), changed or never. Registry credentials for the manager server are passed with --with-registry-auth. Security restrictions of every manager server are checked against the file (403) before queueing and again when it runs.
   * `POST /api/swarms/{id}/stacks` · requires administrator.
   */
  deploySwarmStack(id: string, body: SwarmStackInput): Promise<Job>;
  /**
   * Read a Swarm stack.
   * The stack's services, their tasks, networks, configs and secrets; administrators also get the saved definition with variable values masked.
   * `GET /api/swarms/{id}/stacks/{stack}` · requires any role.
   */
  readSwarmStack(id: string, stack: string, query?: Query): Promise<SwarmStackDetail>;
  /**
   * Remove a Swarm stack.
   * Removes the stack's services, then its networks, configs and secrets, as docker stack rm does, and forgets the saved definition. failed lists what Docker refused, such as a network still in use while tasks stop.
   * `DELETE /api/swarms/{id}/stacks/{stack}` · requires administrator.
   */
  removeSwarmStack(id: string, stack: string): Promise<SwarmStackRemoved>;
  /**
   * List Swarm configs.
   * Every config with its labels, template driver, stack, the name its versions share (base) and the services that use it, versions of one config together, newest first.
   * `GET /api/swarms/{id}/configs` · requires any role.
   */
  listSwarmConfigs(id: string, query?: Query): Promise<SwarmConfig[]>;
  /**
   * Create a Swarm config.
   * name, data (text, up to 500 KiB), labels and an optional template driver (templating, such as golang, which renders the file per task).
   * `POST /api/swarms/{id}/configs` · requires administrator.
   */
  createSwarmConfig(id: string, body: SwarmConfigInput): Promise<ID>;
  /**
   * Read a Swarm config.
   * The config with its content (data, when it is text; binary is set otherwise) and the services that use it.
   * `GET /api/swarms/{id}/configs/{object}` · requires any role.
   */
  readSwarmConfig(id: string, object: string, query?: Query): Promise<SwarmConfig>;
  /**
   * Change a Swarm config's labels.
   * Swarm configs are immutable except their labels. The stack and rotation labels are kept. version, when given, must match.
   * `PUT /api/swarms/{id}/configs/{object}` · requires administrator.
   */
  changeSwarmConfigSLabels(id: string, object: string, body: SwarmLabels): Promise<OK>;
  /**
   * Remove a Swarm config.
   * 409 while a service uses it.
   * `DELETE /api/swarms/{id}/configs/{object}` · requires administrator.
   */
  removeSwarmConfig(id: string, object: string): Promise<OK>;
  /**
   * Rotate a Swarm config.
   * Creates the next version (<base>.v<n>, labelled with its base and kept in its stack) with new data, then moves every service using the old version onto it, each rolling out with its update policy. removeOld removes the old version once every service moved; otherwise it is kept for rollback. failed lists services Docker refused to update.
   * `POST /api/swarms/{id}/configs/{object}/rotate` · requires administrator.
   */
  rotateSwarmConfig(id: string, object: string, body: SwarmRotate): Promise<SwarmRotation>;
  /**
   * List Swarm secrets.
   * Every secret with its labels, template driver, external driver, stack, the name its versions share (base) and the services that use it, versions of one secret together, newest first. Secret data is never returned.
   * `GET /api/swarms/{id}/secrets` · requires any role.
   */
  listSwarmSecrets(id: string, query?: Query): Promise<SwarmSecret[]>;
  /**
   * Create a Swarm secret.
   * name, data (text, up to 500 KiB), labels and an optional template driver (templating, such as golang, which renders the file per task). driver and driverOptions keep the secret in an external secret store plugin instead of data.
   * `POST /api/swarms/{id}/secrets` · requires administrator.
   */
  createSwarmSecret(id: string, body: SwarmSecretInput): Promise<ID>;
  /**
   * Read a Swarm secret.
   * The secret's labels, drivers and the services that use it; its data is never returned.
   * `GET /api/swarms/{id}/secrets/{object}` · requires any role.
   */
  readSwarmSecret(id: string, object: string, query?: Query): Promise<SwarmSecret>;
  /**
   * Change a Swarm secret's labels.
   * Swarm secrets are immutable except their labels. The stack and rotation labels are kept. version, when given, must match.
   * `PUT /api/swarms/{id}/secrets/{object}` · requires administrator.
   */
  changeSwarmSecretSLabels(id: string, object: string, body: SwarmLabels): Promise<OK>;
  /**
   * Remove a Swarm secret.
   * 409 while a service uses it.
   * `DELETE /api/swarms/{id}/secrets/{object}` · requires administrator.
   */
  removeSwarmSecret(id: string, object: string): Promise<OK>;
  /**
   * Rotate a Swarm secret.
   * Creates the next version (<base>.v<n>, labelled with its base and kept in its stack) with new data, then moves every service using the old version onto it, each rolling out with its update policy. removeOld removes the old version once every service moved; otherwise it is kept for rollback. failed lists services Docker refused to update. Secrets kept by an external driver are rotated in their store (409).
   * `POST /api/swarms/{id}/secrets/{object}/rotate` · requires administrator.
   */
  rotateSwarmSecret(id: string, object: string, body: SwarmRotate): Promise<SwarmRotation>;
  /**
   * List Swarm networks.
   * Swarm-scoped networks (overlay networks and the ingress network first) with driver, attachable, internal and encrypted flags, subnets, labels, options, stack and the services attached; services publishing through the routing mesh count as using ingress.
   * `GET /api/swarms/{id}/networks` · requires any role.
   */
  listSwarmNetworks(id: string, query?: Query): Promise<SwarmNetwork[]>;
  /**
   * Create an overlay network.
   * driver defaults to overlay. attachable lets standalone containers join; internal cuts it off from outside; encrypted encrypts traffic between nodes (IPsec). subnets take CIDR subnets with an optional gateway inside them.
   * `POST /api/swarms/{id}/networks` · requires administrator.
   */
  createOverlayNetwork(id: string, body: SwarmNetworkInput): Promise<NetworkCreated>;
  /**
   * Inspect a Swarm network.
   * Docker's raw network inspection, by ID or name.
   * `GET /api/swarms/{id}/networks/{network}` · requires any role.
   */
  inspectSwarmNetwork(id: string, network: string, query?: Query): Promise<DockerObject>;
  /**
   * Remove a Swarm network.
   * 409 while services use it. The ingress network and the manager's local networks are not removed from here (400).
   * `DELETE /api/swarms/{id}/networks/{network}` · requires administrator.
   */
  removeSwarmNetwork(id: string, network: string): Promise<OK>;
  /**
   * List Swarm volumes.
   * cluster: CSI cluster volumes with driver, group, access mode (scope single or multi; sharing none, readonly, onewriter or all), availability, capacity range and capacity, the nodes they are published to with state, labels and the services that mount them. local: named local volumes services mount, which exist separately on each node running a task. supported is false when the manager's Docker is older than API 1.42 (Docker 23).
   * `GET /api/swarms/{id}/volumes` · requires any role.
   */
  listSwarmVolumes(id: string, query?: Query): Promise<SwarmVolumes>;
  /**
   * Create a cluster volume.
   * A CSI cluster volume: name, driver (the CSI plugin installed on the nodes), group, scope, sharing, availability, requiredBytes and limitBytes, driver options and labels. 409 on managers older than Docker 23.
   * `POST /api/swarms/{id}/volumes` · requires administrator.
   */
  createClusterVolume(id: string, body: SwarmVolumeInput): Promise<Name>;
  /**
   * Change a cluster volume's availability.
   * active, pause (no new tasks) or drain (tasks moved off, so it can be removed); the only setting Docker lets change.
   * `PUT /api/swarms/{id}/volumes/{volume}` · requires administrator.
   */
  changeClusterVolumeSAvailability(id: string, volume: string, body: SwarmVolumeAvailability): Promise<OK>;
  /**
   * Remove a cluster volume.
   * Drain it first; force=1 removes it anyway. Local volumes are managed on their servers.
   * `DELETE /api/swarms/{id}/volumes/{volume}` · requires administrator.
   */
  removeClusterVolume(id: string, volume: string): Promise<OK>;
  /**
   * List kubeconfig contexts.
   * Parses a kubeconfig and reports each context's cluster, server and authentication, with the reason a context cannot be imported (exec plugins, file paths, disabled verification).
   * `POST /api/kubeconfig/contexts` · requires administrator.
   */
  listKubeconfigContexts(body: KubeconfigInput): Promise<KubeContext[]>;
  /**
   * Import a kubeconfig context.
   * Creates a Kubernetes environment from one context (default: the current context) after the cluster answers with its credentials. Credentials are stored encrypted; the kubeconfig itself is not kept.
   * `POST /api/kubeconfig/import` · requires administrator.
   */
  importKubeconfigContext(body: KubeconfigImport): Promise<Environment>;
  /**
   * Read engine host details.
   * Hostname, OS/kernel, CPU/RAM, engine version, storage and logging drivers, root directory, plugins and host-management status.
   * `GET /api/environments/{id}/host` · requires any role.
   */
  readEngineHostDetails(id: string, query?: Query): Promise<HostDetails>;
  /**
   * Enable or disable host management.
   * Agent-managed servers only; disabled by default. The agent must also run with -host-root.
   * `PUT /api/environments/{id}/host/settings` · requires administrator.
   */
  enableOrDisableHostManagement(id: string, body: HostSettings): Promise<HostSettings>;
  /**
   * List host PCI devices.
   * Requires enabled host management.
   * `GET /api/environments/{id}/host/devices` · requires administrator.
   */
  listHostPCIDevices(id: string, query?: Query): Promise<PCIDevice[]>;
  /**
   * Read the Marketplace.
   * Plugins that can be installed (offers: the newest version of each, with the manifest to review and its digest), installed plugins, catalogs, and notes: why official plugins are missing, or a plugin a catalog offers under an ID another source already provides. Every installation has the official catalog (official, tier official), published by WeHostIt and read with a token; it is fetched when it is more than six hours old. Other catalogs carry their tier (community or private).
   * `GET /api/marketplace` · requires administrator.
   */
  readMarketplace(query?: Query): Promise<Marketplace>;
  /**
   * List plugin catalogs.
   * The official catalog first, then catalogs added by administrators, with when each was last fetched and the last error. Read tokens are never returned.
   * `GET /api/marketplace/catalogs` · requires administrator.
   */
  listPluginCatalogs(query?: Query): Promise<PluginCatalog[]>;
  /**
   * Add a plugin catalog.
   * url is the index.json address (https, or http to this machine); its ed25519 signature is read from url + .sig and checked against publicKey (ed25519: and base64) before the catalog is saved. tier is community (default) or private for your organization's own catalog. token and tokenType set an optional read token, as for PUT .../token. The official catalog's name and address are refused. Audited.
   * `POST /api/marketplace/catalogs` · requires administrator.
   */
  addPluginCatalog(body: PluginCatalogInput): Promise<ID>;
  /**
   * Remove a plugin catalog.
   * Installed plugins from it stay installed. The official catalog cannot be removed. Audited.
   * `DELETE /api/marketplace/catalogs/{id}` · requires administrator.
   */
  removePluginCatalog(id: string): Promise<OK>;
  /**
   * Set a plugin catalog's read token.
   * Sets or (with an empty token) clears the token sent when reading a catalog behind authentication, such as the official catalog in WeHostIt's GitLab package registry. tokenType is deploy (Deploy-Token header, the default), private (PRIVATE-TOKEN, for GitLab personal, project or group access tokens) or bearer. The token is encrypted, never returned (tokenSaved says one is saved) and only sent to the catalog's own host. The catalog is then fetched again; 400 when that fails, with the token kept. Audited.
   * `PUT /api/marketplace/catalogs/{id}/token` · requires administrator.
   */
  setPluginCatalogSReadToken(id: string, body: PluginTokenInput): Promise<OK>;
  /**
   * Refresh a plugin catalog.
   * Fetches and verifies the index again. On failure the last verified index is kept and the error recorded.
   * `POST /api/marketplace/catalogs/{id}/refresh` · requires administrator.
   */
  refreshPluginCatalog(id: string): Promise<OK>;
  /**
   * Upload a plugin bundle.
   * The body is a .wmip bundle (gzipped tar, at most 5 MiB). It is checked and staged for review for a day; install it with source upload:<id>. Official plugin IDs are refused.
   * `POST /api/plugins/uploads` · requires administrator.
   */
  uploadPluginBundle(body: PluginBundle): Promise<PluginUpload>;
  /**
   * Install or update a plugin.
   * Queues plugin.install for the offer reviewed: source (a catalog ID, or upload:<id>), id, version and the manifest digest the review showed. 409 when the offer changed since. The execution downloads the bundle, checks its sha256 against the signed catalog and its manifest against the digest, then installs it; an update keeps the connection.
   * `POST /api/plugins/install` · requires administrator.
   */
  installOrUpdatePlugin(body: PluginInstallInput): Promise<Job>;
  /**
   * List installed plugins.
   * Each with its manifest (page, handlers, connection fields), source and tier. Secret connection values are never returned: saved names the secret fields with a value; configured says every required field has one.
   * `GET /api/plugins` · requires administrator.
   */
  listInstalledPlugins(query?: Query): Promise<Plugin[]>;
  /**
   * List integrations waiting for their plugin.
   * Integrations an earlier WeManageIt had built in and that are official plugins now, such as Proxmox Backup Server and Pangolin, whose kept tables still hold rows: how many, whether the plugin is installed and how many connections it has. Installing the plugin carries the rows over; nothing is deleted.
   * `GET /api/plugins/legacy` · requires administrator.
   */
  listIntegrationsWaitingForTheirPlugin(query?: Query): Promise<PluginLegacy[]>;
  /**
   * Read an installed plugin.
   * As in the list. 404 when it is not installed.
   * `GET /api/plugins/{id}` · requires administrator.
   */
  readInstalledPlugin(id: string, query?: Query): Promise<Plugin>;
  /**
   * Uninstall a plugin.
   * Removes the plugin, its page and its saved connection. Nothing it changed in other systems is undone. Audited.
   * `DELETE /api/plugins/{id}` · requires administrator.
   */
  uninstallPlugin(id: string): Promise<OK>;
  /**
   * Save a plugin's connection.
   * values are the manifest's connection fields; a blank secret keeps the saved one. Encrypted at rest. revision must be current (409 otherwise). Clears the last test. Audited.
   * `PUT /api/plugins/{id}/connection` · requires administrator.
   */
  savePluginSConnection(id: string, body: PluginConnectionInput): Promise<PluginRevision>;
  /**
   * Test a plugin's connection.
   * Runs the manifest's test handler and records the outcome.
   * `POST /api/plugins/{id}/connection/test` · requires administrator.
   */
  testPluginSConnection(id: string): Promise<PluginTest>;
  /**
   * Call a plugin handler.
   * Runs the handler in Deno with no environment, read access to the plugin's own files only and network access to the hosts its manifest declares. Reads time out after 30 seconds, writes after 2 minutes. A handler's own failure is returned as error with the end of its logs; 409 when the plugin is not connected. Write handlers are audited with their outcome. API 4: a result {file: {name, type, base64 or text}} (bytes from a Uint8Array) is checked: up to 5 MiB, a name without paths, and types a browser could run as a page sent as application/octet-stream; every call returning a file is audited.
   * `POST /api/plugins/{id}/call/{handler}` · requires administrator.
   */
  callPluginHandler(id: string, handler: string, body: PluginCallInput): Promise<PluginResult>;
  /**
   * List what plugins add outside their pages.
   * Container panels, Identity & Access tabs, Procedure steps, Resource Sync tables, containment and alert types that installed API 3 plugins add, and the Flow steps (with their inputs and outputs) and events (with their fields and alert level) of API 4 plugins, with each plugin's configured connections. Others than administrators see container panels only.
   * `GET /api/plugins/contributions` · requires any role.
   */
  listWhatPluginsAddOutsideTheirPages(query?: Query): Promise<PluginContribution[]>;
  /**
   * List a plugin's connections.
   * For a plugin with several named connections (connection.multiple). Secret values are never returned: saved names the secret fields that have one.
   * `GET /api/plugins/{id}/connections` · requires administrator.
   */
  listPluginSConnections(id: string, query?: Query): Promise<PluginNamedConnection[]>;
  /**
   * Add a plugin connection.
   * name is unique for the plugin. values are the manifest's connection fields. Audited.
   * `POST /api/plugins/{id}/connections` · requires administrator.
   */
  addPluginConnection(id: string, body: PluginNamedConnectionInput): Promise<PluginConnectionSaved>;
  /**
   * Change a plugin connection.
   * Current revision required; a blank secret keeps the saved one. Clears the last test. Audited.
   * `PUT /api/plugins/{id}/connections/{conn}` · requires administrator.
   */
  changePluginConnection(id: string, conn: string, body: PluginNamedConnectionInput): Promise<PluginConnectionSaved>;
  /**
   * Remove a plugin connection.
   * Nothing changes in the service it reached. Audited.
   * `DELETE /api/plugins/{id}/connections/{conn}` · requires administrator.
   */
  removePluginConnection(id: string, conn: string): Promise<OK>;
  /**
   * Test a plugin connection.
   * Runs the manifest's test handler for this connection and records the outcome.
   * `POST /api/plugins/{id}/connections/{conn}/test` · requires administrator.
   */
  testPluginConnection(id: string, conn: string): Promise<PluginTest>;
  /**
   * List a plugin's schedule runs.
   * Each schedule's last run per connection: when, and whether it failed.
   * `GET /api/plugins/{id}/schedules` · requires administrator.
   */
  listPluginSScheduleRuns(id: string, query?: Query): Promise<PluginScheduleRun[]>;
  /**
   * List a plugin's event sources.
   * API 4: each polling or webhook source per connection, with its last run, error, event count and, for webhooks, the public address, how requests are verified, whether a secret is set and how many were rejected. Secrets are never returned.
   * `GET /api/plugins/{id}/sources` · requires administrator.
   */
  listPluginSEventSources(id: string, query?: Query): Promise<PluginSource[]>;
  /**
   * Make a plugin webhook secret.
   * API 4: replaces the webhook source's secret for the connection at once and returns it once, with the address to give the service. Until a secret exists the address answers 404. Needs a recent sign-in. Audited as plugin.webhook.secret.
   * `POST /api/plugins/{id}/sources/{source}/secret` · requires administrator.
   */
  makePluginWebhookSecret(id: string, source: string, body: PluginSecretInput): Promise<PluginWebhookSecret>;
  /**
   * List a plugin's events.
   * API 4: the latest events its sources reported (limit, default 50, up to 200), with what Core did: alerts raised or resolved and triggers started. Events are kept 30 days; each is also in Activity as plugin.event.
   * `GET /api/plugins/{id}/events` · requires administrator.
   */
  listPluginSEvents(id: string, query?: Query): Promise<PluginEvent[]>;
  /**
   * Draw a plugin's Identity & Access tab.
   * Runs the tab's view handler for the chosen connection; the result holds blocks.
   * `POST /api/plugins/{id}/identity-tab` · requires administrator.
   */
  drawPluginSIdentityAccessTab(id: string, body: PluginPanelInput): Promise<PluginResult>;
  /**
   * Draw a plugin's container panel.
   * Anyone who may read the server's containers may read it. args name the container (container, project, service); environmentId is added. The panel's actions are handler calls, which need an administrator.
   * `POST /api/environments/{id}/plugin-panels/{plugin}` · requires any role.
   */
  drawPluginSContainerPanel(id: string, plugin: string, body: PluginPanelInput): Promise<PluginResult>;
  /**
   * Relay a plugin request through an agent.
   * For running plugin handlers only: needs the call's wmip_ token. url must be on a host the plugin's manifest relays through an agent (egress "host via {field}"); the server chosen in that field makes the request, without following redirects. body is base64, at most 2 MiB; the response body is at most 8 MiB. 502 when the agent cannot relay, such as one started without -plugin-relay.
   * `POST /api/plugin-runtime/relay` · requires administrator.
   */
  relayPluginRequestThroughAgent(body: PluginRelayInput): Promise<PluginRelayOutput>;
  /**
   * List the workspaces a plugin is enabled for.
   * API 6: instance administrators only. Each workspace whose administrators may keep their own connections of the plugin, whether those may name private networks, who enabled it and how many connections it has.
   * `GET /api/plugins/{id}/workspaces` · requires administrator.
   */
  listWorkspacesPluginIsEnabledFor(id: string, query?: Query): Promise<PluginWorkspace[]>;
  /**
   * Enable a plugin for a workspace.
   * API 6, plugins with several connections: the workspace's administrators may then add, change, test and remove its own connections, and its members call them by their own role there (operator for reads and writes marked workspaceRole operator, admin for other writes, step-up and approval handlers). privateNetworks lets those connections name hosts on private networks; this machine never. Instance administrators acting as themselves only; needs a recent sign-in. Audited as plugin.workspace.enable.
   * `PUT /api/plugins/{id}/workspaces/{ws}` · requires administrator.
   */
  enablePluginForWorkspace(id: string, ws: string, body: PluginWorkspaceInput): Promise<OK>;
  /**
   * Disable a plugin for a workspace.
   * API 6: the workspace's connections are kept but hidden from everyone but instance administrators, their schedules stop and the inventory stops collecting them. Audited.
   * `DELETE /api/plugins/{id}/workspaces/{ws}` · requires administrator.
   */
  disablePluginForWorkspace(id: string, ws: string): Promise<OK>;
  /**
   * List a connection's scopes.
   * API 6 (connection.scopes): the parts of a connection, such as UniFi sites, with the workspace each is bound to. Instance administrators and members of the connection's workspace see all; others the scopes bound to workspaces where they may call it.
   * `GET /api/plugins/{id}/connections/{conn}/scopes` · requires any role.
   */
  listConnectionSScopes(id: string, conn: string, query?: Query): Promise<PluginScope[]>;
  /**
   * Read a connection's scopes again.
   * API 6: runs the manifest's scope source. Instance administrators, or the administrators of the connection's workspace. Scopes no longer listed go, with their bindings.
   * `POST /api/plugins/{id}/connections/{conn}/scopes/refresh` · requires any role.
   */
  readConnectionSScopesAgain(id: string, conn: string): Promise<PluginScope[]>;
  /**
   * Bind a connection's scopes to workspaces.
   * API 6: bindings maps scope IDs to workspace IDs ("" unbinds), for an instance connection and workspaces the plugin is enabled for. A call naming a bound scope may be made by that workspace's members, and what the plugin reports for it belongs to that workspace. Audited as plugin.scope.bind.
   * `PUT /api/plugins/{id}/connections/{conn}/scopes` · requires administrator.
   */
  bindConnectionSScopesToWorkspaces(id: string, conn: string, body: PluginScopeBindings): Promise<PluginScope[]>;
  /**
   * List a plugin's gated calls.
   * API 6: calls of handlers with approval, newest first: who asked, the input's digest, the approval and its state, and the result once run. Instance administrators see all; others their own and those of workspaces they administer (results only for their own).
   * `GET /api/plugins/{id}/approvals` · requires any role.
   */
  listPluginSGatedCalls(id: string, query?: Query): Promise<PluginApprovalRequest[]>;
  /**
   * List plugin connections a data source may use.
   * API 6 (connection.share): kind is the data source kind. Connections of plugins sharing that kind which the caller may use: instance administrators, or administrators of the connection's workspace.
   * `GET /api/plugins/shared-connections` · requires any role.
   */
  listPluginConnectionsDataSourceMayUse(query?: Query): Promise<PluginSharedConnection[]>;
  /**
   * List plugin provisioners.
   * API 6 (contributes.provisioners): what plugins can create for Core's editors, filtered by consumer (backup-repository, log-archive or workspace-storage), with the connections the caller may use.
   * `GET /api/plugins/provisioners` · requires any role.
   */
  listPluginProvisioners(query?: Query): Promise<PluginProvisioner[]>;
  /**
   * Provision storage through a plugin.
   * API 6: runs the provisioner's handler as the caller, who must administer the connection; its result, with credentials, goes to Core's consumer only, which seals them into what it creates (a backup repository, with a password Core generates). The response names what was created. Audited on both sides.
   * `POST /api/plugins/{id}/provisioners/{prov}` · requires any role.
   */
  provisionStorageThroughPlugin(id: string, prov: string, body: PluginProvisionInput): Promise<PluginProvisioned>;
  /**
   * Scan another system through a plugin.
   * API 6 (contributes.imports): queues the provider's scan as an Execution; fields are passed once and not kept. The items it finds are sealed and planned.
   * `POST /api/plugins/{id}/imports/{imp}` · requires administrator.
   */
  scanAnotherSystemThroughPlugin(id: string, imp: string, body: PluginImportScanInput): Promise<Job>;
  /**
   * Read a plugin import plan.
   * API 6: each item with its kind and plan: apply, unsupported (its module is not built yet) or invalid, and what applying did.
   * `GET /api/plugins/{id}/imports/{imp}/{importId}` · requires administrator.
   */
  readPluginImportPlan(id: string, imp: string, importId: string, query?: Query): Promise<PluginImport>;
  /**
   * Apply a plugin import.
   * API 6: creates the chosen items through Core's own API as the caller, in dependency order, replacing {{ref:<key>}} with created IDs. version must be the plan's.
   * `POST /api/plugins/{id}/imports/{imp}/{importId}/apply` · requires administrator.
   */
  applyPluginImport(id: string, imp: string, importId: string, body: PluginImportApplyInput): Promise<Job>;
  /**
   * List Proxmox clusters.
   * Clusters read with API tokens; token secrets are never returned. nodes and guests count the last discovery; error is why the last one failed.
   * `GET /api/proxmox` · requires administrator.
   */
  listProxmoxClusters(query?: Query): Promise<ProxmoxIntegration[]>;
  /**
   * Add a Proxmox cluster.
   * url is the cluster's HTTPS address; tokenId is user@realm!name and tokenSecret its write-only secret (a read-only PVEAuditor role is enough); fingerprint pins a self-signed certificate (SHA-256).
   * `POST /api/proxmox` · requires administrator.
   */
  addProxmoxCluster(body: ProxmoxInput): Promise<IDVersion>;
  /**
   * Update a Proxmox cluster.
   * Current version required. An empty tokenSecret keeps the saved one.
   * `PUT /api/proxmox/{id}` · requires administrator.
   */
  updateProxmoxCluster(id: string, body: ProxmoxInput): Promise<IDVersion>;
  /**
   * Remove a Proxmox cluster.
   * Removes it from WeManageIt; nothing changes on the cluster.
   * `DELETE /api/proxmox/{id}` · requires administrator.
   */
  removeProxmoxCluster(id: string): Promise<OK>;
  /**
   * Discover a Proxmox cluster.
   * Polls the cluster now instead of waiting for the background poll: nodes, virtual machines, LXC containers and storage, every guest's configuration (storage volumes and each storage's guests), health and the token's capabilities, and keeps them. 502 with why when the cluster cannot be read.
   * `POST /api/proxmox/{id}/discover` · requires administrator.
   */
  discoverProxmoxCluster(id: string): Promise<ProxmoxInventory>;
  /**
   * Read a Proxmox cluster's inventory.
   * The last discovered inventory; 404 before the first discovery.
   * `GET /api/proxmox/{id}/inventory` · requires administrator.
   */
  readProxmoxClusterSInventory(id: string, query?: Query): Promise<ProxmoxInventory>;
  /**
   * Read a Proxmox cluster's health.
   * The last background poll (every 30 seconds): quorum, version, each node's health, HA resources and what the token may do (capabilities, from /access/permissions), why polling fails and how many times in a row, the WeManageIt Servers the inventory matched guests with (servers, by guest ID), and the guests an operation is queued or running on (busy).
   * `GET /api/proxmox/{id}/status` · requires administrator.
   */
  readProxmoxClusterSHealth(id: string, query?: Query): Promise<ProxmoxOverview>;
  /**
   * List Proxmox guest operations.
   * The 50 latest power changes, migrations and snapshot changes, newest first; vmid filters to one guest.
   * `GET /api/proxmox/{id}/operations` · requires administrator.
   */
  listProxmoxGuestOperations(id: string, query?: Query): Promise<ProxmoxOperation[]>;
  /**
   * Read a Proxmox guest.
   * The discovered guest and what Proxmox says now: status, lock, HA state, IP addresses (QEMU guest agent or container interfaces), snapshots and the one it runs from (current), its WeManageIt Server and its 10 latest operations. errors lists what could not be read.
   * `GET /api/proxmox/{id}/guests/{vmid}` · requires administrator.
   */
  readProxmoxGuest(id: string, vmid: string, query?: Query): Promise<ProxmoxGuest>;
  /**
   * Change a Proxmox guest's power state.
   * action start, shutdown, reboot, stop, reset (virtual machines), suspend or resume. stop and reset need confirm, the guest's name. Templates are refused; 409 while another execution works on the guest.
   * `POST /api/proxmox/{id}/guests/{vmid}/power` · requires administrator.
   */
  changeProxmoxGuestSPowerState(id: string, vmid: string, body: ProxmoxPowerInput): Promise<Job>;
  /**
   * Check where a Proxmox guest can move.
   * Each other node, whether Proxmox allows the move and why not, the guest's local disks and resources, whether it runs and whether HA manages it.
   * `GET /api/proxmox/{id}/guests/{vmid}/migrate` · requires administrator.
   */
  checkWhereProxmoxGuestCanMove(id: string, vmid: string, query?: Query): Promise<ProxmoxMigrateCheck>;
  /**
   * Migrate a Proxmox guest.
   * Moves the guest to target, an online node: a running virtual machine live, with its local disks; a running container by restarting it.
   * `POST /api/proxmox/{id}/guests/{vmid}/migrate` · requires administrator.
   */
  migrateProxmoxGuest(id: string, vmid: string, body: ProxmoxMigrateInput): Promise<Job>;
  /**
   * Take a Proxmox snapshot.
   * name: 2–40 letters, digits, - or _, starting with a letter. ram keeps a running virtual machine's memory.
   * `POST /api/proxmox/{id}/guests/{vmid}/snapshots` · requires administrator.
   */
  takeProxmoxSnapshot(id: string, vmid: string, body: ProxmoxSnapshotInput): Promise<Job>;
  /**
   * Roll a Proxmox guest back to a snapshot.
   * confirm is the guest's name; start starts it afterwards. Everything written since the snapshot is lost.
   * `POST /api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}/rollback` · requires administrator.
   */
  rollProxmoxGuestBackToSnapshot(id: string, vmid: string, snapshot: string, body: ProxmoxSnapshotChange): Promise<Job>;
  /**
   * Delete a Proxmox snapshot.
   * confirm is the guest's name.
   * `DELETE /api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}` · requires administrator.
   */
  deleteProxmoxSnapshot(id: string, vmid: string, snapshot: string, body: ProxmoxSnapshotChange): Promise<Job>;
  /**
   * List Proxmox backups.
   * Backups on the cluster's backup storages, newest first, with Proxmox Backup Server's verification and WeManageIt's last successful verification, and WeManageIt's 50 latest backup, restore and verification records. errors lists storages that could not be read.
   * `GET /api/proxmox/{id}/backups` · requires administrator.
   */
  listProxmoxBackups(id: string, query?: Query): Promise<ProxmoxBackups>;
  /**
   * Back up a Proxmox guest.
   * vzdump of a discovered guest to a storage that holds backups. mode snapshot (default), suspend or stop. The record's consistency says whether the QEMU guest agent froze the file systems, the guest was stopped, or the copy is crash-consistent.
   * `POST /api/proxmox/{id}/backups` · requires administrator.
   */
  backUpProxmoxGuest(id: string, body: ProxmoxBackupInput): Promise<Job>;
  /**
   * Verify a Proxmox backup.
   * Restores the backup to a temporary guest (next free ID, unique MACs, not started) on storage, checks its configuration and disks, then removes it with its disks.
   * `POST /api/proxmox/{id}/backups/verify` · requires administrator.
   */
  verifyProxmoxBackup(id: string, body: ProxmoxVerifyInput): Promise<Job>;
  /**
   * Restore a Proxmox backup.
   * As a new guest (targetVmid, or 0 for the next free ID) on storage, or with overwrite over the original guest, which must be stopped. start starts it afterwards.
   * `POST /api/proxmox/{id}/backups/restore` · requires administrator.
   */
  restoreProxmoxBackup(id: string, body: ProxmoxRestoreInput): Promise<Job>;
  /**
   * List guest update plans.
   * The cluster's 50 latest plans with their runs and recovery reports.
   * `GET /api/proxmox/{id}/update-plans` · requires administrator.
   */
  listGuestUpdatePlans(id: string, query?: Query): Promise<ProxmoxUpdatePlan[]>;
  /**
   * Plan a guest update.
   * A discovered guest (not a template). method guest-agent (virtual machines; reads the system through the QEMU guest agent) or agent (environmentId of the WeManageIt agent in the guest; needed for LXC). reboot never, if-required (default) or always; healthUrl optional http(s); rollback defaults to true. commands lists the steps; the plan waits for approval.
   * `POST /api/proxmox/{id}/update-plans` · requires administrator.
   */
  planGuestUpdate(id: string, body: ProxmoxUpdatePlanInput): Promise<ProxmoxUpdatePlan>;
  /**
   * Approve or reject a guest update plan.
   * 403 when a second approver is required and you made the plan; 409 once decided.
   * `POST /api/proxmox-update-plans/{id}/decision` · requires administrator.
   */
  approveOrRejectGuestUpdatePlan(id: string, body: ProxmoxUpdateDecision): Promise<ProxmoxApproval>;
  /**
   * Update a guest.
   * Needs the plan's digest and approval; 409 outside required maintenance windows without override (a reason) or while the guest is updating. Takes a Proxmox snapshot, upgrades, restarts when the plan says, checks health within the health window and, on failure with rollback on, rolls back to the snapshot; the run's report records each step.
   * `POST /api/proxmox-update-plans/{id}/run` · requires administrator.
   */
  updateGuest(id: string, body: ProxmoxUpdateRunInput): Promise<Job>;
  /**
   * Read guest update rules.
   * `GET /api/proxmox-updates/settings` · requires administrator.
   */
  readGuestUpdateRules(query?: Query): Promise<ProxmoxUpdateSettings>;
  /**
   * Save guest update rules.
   * Current version required. secondApprover; windows as in remediation policies; requireWindow needs one; healthSeconds 10–3600; rebootMinutes 2–60.
   * `PUT /api/proxmox-updates/settings` · requires administrator.
   */
  saveGuestUpdateRules(body: ProxmoxUpdateSettings): Promise<ProxmoxUpdateSettings>;
  /**
   * Check pending package updates.
   * Lists the server's pending package updates with its package manager (apt, dnf, apk or zypper, recognized from /etc/os-release) from its cached package lists, read-only, with when they were refreshed (metadataAt), security updates, restart needs and the command's output as evidence; keeps the result. Needs host management on and the agent's -host-root.
   * `POST /api/environments/{id}/host/updates/check` · requires administrator.
   */
  checkPendingPackageUpdates(id: string): Promise<HostUpdateCheck>;
  /**
   * Read the last package update check.
   * 404 before the first check.
   * `GET /api/environments/{id}/host/updates` · requires administrator.
   */
  readLastPackageUpdateCheck(id: string, query?: Query): Promise<HostUpdateCheck>;
  /**
   * Read a Server's Fail2ban.
   * Jails, banned addresses (at most 10,000; more is set beyond), bans per hour over 7 days and the latest Ban and Unban requests, as last read through the agent (every 5 minutes while host management is on). state is unknown before the first read, then ok, not_installed, not_running, unavailable or error.
   * `GET /api/environments/{id}/fail2ban` · requires any role.
   */
  readServerSFail2ban(id: string, query?: Query): Promise<Fail2banServer>;
  /**
   * List a Server's Fail2ban history.
   * Newest first: bans and expiries Fail2ban made, and bans and unbans made from WeManageIt (source wemanageit, with who). limit (default 200, at most 1,000), before (an event id) pages; q filters to one address or jail. Kept 30 days by default.
   * `GET /api/environments/{id}/fail2ban/events` · requires any role.
   */
  listServerSFail2banHistory(id: string, query?: Query): Promise<Fail2banEvent[]>;
  /**
   * Read a Server's Fail2ban now.
   * Runs read-only fail2ban-client commands through the agent and keeps the result. Needs host management on and the agent's -host-root, or Fail2ban in a container.
   * `POST /api/environments/{id}/fail2ban/refresh` · requires any role.
   */
  readServerSFail2banNow(id: string): Promise<Fail2banServer>;
  /**
   * Ban an address with Fail2ban.
   * Bans one IPv4 or IPv6 address in jail, as a request that runs in the background and records each step (see Fail2ban requests). Addresses on the Never Ban list, WeManageIt's own and the caller's are refused. Waits for an approval when the Fail2ban approval policy asks (state approval). Audited.
   * `POST /api/environments/{id}/fail2ban/ban` · requires operator or administrator.
   */
  banAddressWithFail2ban(id: string, body: Fail2banActionInput): Promise<Job>;
  /**
   * Unban an address with Fail2ban.
   * Lifts the address's ban in jail, or in every jail of the Server without one, as a request that runs in the background. Waits for an approval when the policy asks. Audited.
   * `POST /api/environments/{id}/fail2ban/unban` · requires operator or administrator.
   */
  unbanAddressWithFail2ban(id: string, body: Fail2banActionInput): Promise<Job>;
  /**
   * Read the fleet's Fail2ban.
   * Servers whose Fail2ban was read (only those the caller may read), with banned addresses, bans in 24 hours, the busiest jail's bans in 15 minutes and whether that is a spike, and bans per hour over 7 days.
   * `GET /api/fail2ban` · requires any role.
   */
  readFleetSFail2ban(query?: Query): Promise<Fail2banFleet>;
  /**
   * List addresses Fail2ban bans across the fleet.
   * Each address with the Servers and jails banning it, most widely banned first, at most 1,000. q narrows to an address or range.
   * `GET /api/fail2ban/addresses` · requires any role.
   */
  listAddressesFail2banBansAcrossFleet(query?: Query): Promise<Fail2banAddress[]>;
  /**
   * List Fail2ban Ban and Unban requests.
   * Newest first, at most 100; environment narrows to one Server. Only requests whose every Server the caller may read.
   * `GET /api/fail2ban/requests` · requires any role.
   */
  listFail2banBanAndUnbanRequests(query?: Query): Promise<Fail2banRequest[]>;
  /**
   * Ban an address on several Servers.
   * Ban Everywhere: bans the address in jail on each of servers that has it and the caller may run things on. Several Servers need a recent sign-in unless the settings turn that off. Same protection, approvals and audit as on one Server.
   * `POST /api/fail2ban/ban` · requires operator or administrator.
   */
  banAddressOnSeveralServers(body: Fail2banActionInput): Promise<Job>;
  /**
   * Unban an address on several Servers.
   * Unban Everywhere: lifts the address's bans on servers, or on every Server banning it without servers, optionally in one jail.
   * `POST /api/fail2ban/unban` · requires operator or administrator.
   */
  unbanAddressOnSeveralServers(body: Fail2banActionInput): Promise<Job>;
  /**
   * Read the Fail2ban settings.
   * History and count retention, ban spike thresholds, the Never Ban list and the approval policy.
   * `GET /api/fail2ban/settings` · requires administrator.
   */
  readFail2banSettings(query?: Query): Promise<Fail2banSettings>;
  /**
   * Save the Fail2ban settings.
   * Current version required. Audited.
   * `PUT /api/fail2ban/settings` · requires administrator.
   */
  saveFail2banSettings(body: Fail2banSettings): Promise<Fail2banSettings>;
  /**
   * List package update plans.
   * The server's 10 latest reviewed plans, newest first, with their runs and evidence. stale marks plans a newer check replaced.
   * `GET /api/environments/{id}/host/update-plans` · requires administrator.
   */
  listPackageUpdatePlans(id: string, query?: Query): Promise<HostPackagePlan[]>;
  /**
   * Review a package update plan.
   * From the latest check: packages it lists as pending (empty: all), reboot never, if-required (default) or always, and an optional Procedure that verifies the server afterwards. Returns the exact commands and the digest a run needs. 409 without a successful check.
   * `POST /api/environments/{id}/host/update-plans` · requires administrator.
   */
  reviewPackageUpdatePlan(id: string, body: HostPackagePlanInput): Promise<HostPackagePlan>;
  /**
   * Run a package update plan.
   * digest of the reviewed plan required. when now (202 Job; 409 outside required maintenance windows unless override gives a reason) or window (200 with the scheduled run, started when the next window opens). 409 when the plan is stale or another run of the server is scheduled or running. The run passes the backup gate, upgrades through the agent (-os-updates), restarts when the plan says and waits for a new boot time, checks again and runs the Procedure; it succeeds only when the packages are no longer pending and the Procedure succeeded.
   * `POST /api/host-update-plans/{id}/run` · requires administrator.
   */
  runPackageUpdatePlan(id: string, body: HostPackageRunInput): Promise<Job>;
  /**
   * Cancel a scheduled package update.
   * 409 unless scheduled.
   * `POST /api/host-update-runs/{id}/cancel` · requires administrator.
   */
  cancelScheduledPackageUpdate(id: string): Promise<OK>;
  /**
   * Read package update settings.
   * Maintenance windows, whether runs require them, minutes allowed for a restart, and whether a window is open (nextWindow is when the next starts).
   * `GET /api/host-updates/settings` · requires administrator.
   */
  readPackageUpdateSettings(query?: Query): Promise<HostPackageSettings>;
  /**
   * Save package update settings.
   * Current version required. windows as in remediation policies (at most 32); requireWindow needs one; rebootMinutes 2–120.
   * `PUT /api/host-updates/settings` · requires administrator.
   */
  savePackageUpdateSettings(body: HostPackageSettingsInput): Promise<HostPackageSettings>;
  /**
   * Read host uptime and restart needs.
   * Uptime, boot time, running kernel and whether a restart is needed (the distribution's flag with the packages that asked, or a kernel installed after the running one). Needs host management on and the agent's -host-root.
   * `GET /api/environments/{id}/host/status` · requires administrator.
   */
  readHostUptimeAndRestartNeeds(id: string, query?: Query): Promise<HostStatus>;
  /**
   * List physical disks.
   * Requires enabled host management. Loop, RAM, device-mapper and software RAID devices are excluded.
   * `GET /api/environments/{id}/host/disks` · requires administrator.
   */
  listPhysicalDisks(id: string, query?: Query): Promise<Disk[]>;
  /**
   * Browse a host directory.
   * Requires enabled host management. Read-only; at most 5000 entries.
   * `GET /api/environments/{id}/host/files` · requires administrator.
   */
  browseHostDirectory(id: string, query?: Query): Promise<HostListing>;
  /**
   * Download a host file.
   * Requires enabled host management. Regular files up to 8 MiB; content is base64. Audited.
   * `GET /api/environments/{id}/host/files/content` · requires administrator.
   */
  downloadHostFile(id: string, query?: Query): Promise<HostFile>;
  /**
   * Read server monitoring status.
   * Latest CPU, memory and disk sample, thresholds, active alerts and collection status per environment. Only agent-managed servers report metrics.
   * `GET /api/monitoring` · requires any role.
   */
  readServerMonitoringStatus(query?: Query): Promise<MonitoredServer[]>;
  /**
   * Read the Infrastructure Overview.
   * Servers the caller may read with their latest usage (a live sample while someone has the overview open, refreshed every liveSeconds), thresholds and agent connection, what needs attention (open server, container, stack, Kubernetes and swarm alerts, threshold breaches, offline agents, waiting image updates and failed deployments, each with its open incident) and counts. unavailable names sources that could not be read. Calling it asks the active Core to sample usage live for 30 seconds.
   * `GET /api/infrastructure/overview` · requires any role.
   */
  readInfrastructureOverview(query?: Query): Promise<InfrastructureOverview>;
  /**
   * Read historical server metrics.
   * Query range: 1h, 6h, 24h (default), 7d or 30d; environment limits it to one server. Percentages are averaged per bucket of about 300 per range.
   * `GET /api/monitoring/history` · requires any role.
   */
  readHistoricalServerMetrics(query?: Query): Promise<MetricHistory>;
  /**
   * List threshold alerts.
   * Active alerts first, then the latest resolved alerts; at most 200.
   * `GET /api/monitoring/alerts` · requires any role.
   */
  listThresholdAlerts(query?: Query): Promise<MonitoringAlert[]>;
  /**
   * Read monitoring settings.
   * `GET /api/monitoring/settings` · requires any role.
   */
  readMonitoringSettings(query?: Query): Promise<MonitoringSettings>;
  /**
   * Save monitoring settings.
   * intervalSeconds 15–3600; retentionDays 1–365. Older samples and resolved alerts are pruned hourly.
   * `PUT /api/monitoring/settings` · requires administrator.
   */
  saveMonitoringSettings(body: MonitoringSettings): Promise<MonitoringSettings>;
  /**
   * Save server alert thresholds.
   * Percentages 1–100; each warning must be below its critical level.
   * `PUT /api/monitoring/{id}/thresholds` · requires administrator.
   */
  saveServerAlertThresholds(id: string, body: Thresholds): Promise<Thresholds>;
  /**
   * List managed servers.
   * trustMode is what the agent reports it trusts for Core's certificate (pinned, both or public); trustProblem is its latest report that it cannot verify Core's certificate although the system's authorities trust it, until it reaches Core again; install is systemd for agents that upgrade their own binary.
   * `GET /api/agents` · requires any role.
   */
  listManagedServers(query?: Query): Promise<Agent[]>;
  /**
   * Read Agent Trust.
   * Which authorities Core tells agents to trust for its certificate (mode: empty, pinned, both or public), what each server's agent reports, trust problems, and whether Core's public address is publicly trusted (checked at most hourly), with a warning when agents that pin Core's authority would refuse it.
   * `GET /api/agents/trust` · requires administrator.
   */
  readAgentTrust(query?: Query): Promise<AgentTrust>;
  /**
   * Set Agent Trust.
   * Sets the mode Core sends agents in its trust answer: both before moving Core to a publicly trusted certificate, public after, pinned for Core's own authority only, or empty to send nothing. Agents take it at start and hourly, only when Core's current certificate verifies under it. Needs a recent sign-in (step-up). Audited (agents.trust).
   * `PUT /api/agents/trust` · requires administrator.
   */
  setAgentTrust(body: AgentTrustInput): Promise<AgentTrust>;
  /**
   * Update server name and tags.
   * `PUT /api/agents/{id}` · requires administrator.
   */
  updateServerNameAndTags(id: string, body: AgentInput): Promise<OK>;
  /**
   * Revoke a server identity.
   * Permanent; active requests are canceled.
   * `POST /api/agents/{id}/revoke` · requires administrator.
   */
  revokeServerIdentity(id: string): Promise<OK>;
  /**
   * Approve a server waiting for approval.
   * A server enrolled with a key that does not approve servers at once gets no tags and only read requests until approved; approval applies its key's tags. fingerprint is what the server printed at enrolment (at least its first 8 hex digits): required for recovery servers, checked whenever given, 400 when it does not match. 409 for a revoked server. Audited.
   * `POST /api/agents/{id}/approve` · requires administrator.
   */
  approveServerWaitingForApproval(id: string, body: AgentApprove): Promise<OK>;
  /**
   * Wake an asynchronous server.
   * Asks an asynchronous (Edge Async) server to stay connected after its next check-in; next is when that check-in is expected. Executions wake servers automatically.
   * `POST /api/agents/{id}/wake` · requires operator or administrator.
   */
  wakeAsynchronousServer(id: string): Promise<AgentWake>;
  /**
   * List onboarding-key metadata.
   * Never returns stored key material.
   * `GET /api/agent-keys` · requires administrator.
   */
  listOnboardingKeyMetadata(query?: Query): Promise<AgentKey[]>;
  /**
   * Create an onboarding key.
   * days 1–365; maxUses=0 means unlimited. Key is returned once.
   * `POST /api/agent-keys` · requires administrator.
   */
  createOnboardingKey(body: AgentKeyInput): Promise<NewKey>;
  /**
   * Revoke an onboarding key.
   * Enrolled servers remain enrolled.
   * `DELETE /api/agent-keys/{id}` · requires administrator.
   */
  revokeOnboardingKey(id: string): Promise<OK>;
  /**
   * Create an agent install command.
   * Creates a single-use onboarding key (expiry hours 1–168, default 24) and returns the curl | sudo sh command that installs and enrols an agent on a Linux host with it. method is systemd (the binary is downloaded from Core), docker, or recovery: the agent runs in the foreground of a live system booted on a machine to restore bare-metal, tagged recovery, with a key valid 1–24 hours (default 4), and ipxe is a netboot script for a Debian live system (kernel and initrd addresses) that starts it. machineBackups adds -machine-backups (implies backups). uptime adds -uptime (the agent runs uptime checks for Status). terminal needs systemd. Core is the public URL from Settings, else core, and must be HTTPS. The key is in the command, which is returned once. When public authorities do not trust Core's certificate, the command first fetches Core's authority from /agent/v1/ca.pem, accepts it only with its SHA-256 digest, and verifies the script, the agent download and the agent's connection against it (pinnedAuthority).
   * `POST /api/agents/install` · requires administrator.
   */
  createAgentInstallCommand(body: AgentInstallInput): Promise<AgentInstall>;
  /**
   * List saved Compose stacks.
   * Definitions and saved environment may contain secrets.
   * `GET /api/stacks` · requires administrator.
   */
  listSavedComposeStacks(query?: Query): Promise<Stack[]>;
  /**
   * Create or import a stack.
   * import=true requires an existing project with the exact name. Saving does not deploy.
   * `POST /api/stacks` · requires administrator.
   */
  createOrImportStack(body: StackInput): Promise<IDVersion>;
  /**
   * Update a Compose stack.
   * Include current version when supplying configuration. Name/environment are immutable.
   * `PUT /api/stacks/{id}` · requires administrator.
   */
  updateComposeStack(id: string, body: StackInput): Promise<IDVersion>;
  /**
   * Forget a Compose stack.
   * Preserves running workloads and volumes.
   * `DELETE /api/stacks/{id}` · requires administrator.
   */
  forgetComposeStack(id: string): Promise<OK>;
  /**
   * Queue a Compose action.
   * Body is optional for older callers. services selects individual services for deploy/start/stop. down is always whole-project and preserves volumes.
   * `POST /api/stacks/{id}/{action}` · requires administrator.
   */
  queueComposeAction(id: string, action: string, body?: StackRun): Promise<Job>;
  /**
   * Set a Git Stack's webhook secret.
   * Without a secret, generates one and returns it once; a custom secret (24–256 characters) is never returned. deploy and refresh are the webhook paths: /hooks/stack/{id}/deploy deploys a push to the Stack's branch at its commit (skipping the deployed commit unless Force Deploy is on), refresh records it. The setter becomes the actor for webhook runs.
   * `POST /api/stacks/{id}/webhook/secret` · requires administrator.
   */
  setGitStackSWebhookSecret(id: string, body: StackWebhookSecretInput): Promise<StackWebhook>;
  /**
   * Read every stack's state.
   * For the list's filters: state is running, partial, stopped or unknown (the server did not answer within a few seconds, or may not be read), counted without ignored services, with the latest finished deploy (succeeded or failed). Lists each server's containers once.
   * `GET /api/stacks/status` · requires administrator.
   */
  readEveryStackSState(query?: Query): Promise<StackStatus[]>;
  /**
   * Adopt Git Stacks' running directories.
   * For each Git Stack without a working directory, reads the directory its containers run from (com.docker.compose.project.working_dir) and, with apply=true, records it as its working directory, so deploys keep relative bind mounts where they are. Outcomes: found (apply=false), set, unchanged, none (no containers) or failed.
   * `POST /api/stacks/working-directories` · requires administrator.
   */
  adoptGitStacksRunningDirectories(body: AdoptDirectoriesInput): Promise<AdoptedDirectory[]>;
  /**
   * Read a Git Stack's commits and files.
   * The commit deployed and the branch's latest (subject, author, time, a link on the Git host), how many commits behind the Stack is (unknown beyond 500 or off the branch), who deployed it and when, and its Compose and repository env files at both commits. Core fetches them with the repository's account and reuses them for a minute; fresh=true fetches again and records the latest commit. Env values are masked; reveal=true shows them to administrators (not through a permission) when Settings allow, and is audited. deployments are the last 10 deploy records, newest first; the newest carries its Compose files, env keys and the configuration docker compose config rendered on the Server before up, with values masked.
   * `GET /api/stacks/{id}/git` · requires administrator.
   */
  readGitStackSCommitsAndFiles(id: string, query?: Query): Promise<StackGitInfo>;
  /**
   * Read a Git Stack's drift.
   * The last drift check (commits compared, the directory read on the Server, how far behind the branch the Stack is) and its open drift: behind, commit, files, env and unchecked items from the git-stack detector, images and services from the stack detector. Items within the grace period are pending (no finding yet). Env values are never included: env items name keys only.
   * `GET /api/stacks/{id}/drift` · requires any role.
   */
  readGitStackSDrift(id: string, query?: Query): Promise<StackDriftSummary>;
  /**
   * Check a Stack for drift now.
   * Execution compliance.drift for the Stack (stack and git-stack detectors). The Server is read through its agent, read-only: tracked files as Git blob hashes, env values as HMACs.
   * `POST /api/stacks/{id}/drift/check` · requires operator or administrator.
   */
  checkStackForDriftNow(id: string): Promise<Job>;
  /**
   * Diff a drifted file.
   * path (a file the repository tracks, or one of the Stack's env files) as in Git (against=deployed, the default, or head) and as on the Server, read on demand through the agent and audited. Env files are masked on both sides.
   * `GET /api/stacks/{id}/drift/file` · requires administrator.
   */
  diffDriftedFile(id: string, query?: Query): Promise<StackDriftFile>;
  /**
   * Read stack services and health.
   * Observed containers only; ignored services do not affect aggregate health. digests=true adds each container's image registry digests.
   * `GET /api/stacks/{id}/services` · requires administrator.
   */
  readStackServicesAndHealth(id: string, query?: Query): Promise<StackServices>;
  /**
   * Read where a stack's definition comes from.
   * mode is editor (edited in WeManageIt), host (files on the server) or git (a Git Stack; git has its repository, branch, run directory and the commits deployed and latest fetched). owner names the Resource Sync or Git repository deployment that manages the Compose project, with its repository, branch and path, whether a Git-only automation locks manual saves, and for syncs the last applied commit and whether the saved definition has drifted from what the sync applied.
   * `GET /api/stacks/{id}/source` · requires administrator.
   */
  readWhereStackSDefinitionComesFrom(id: string, query?: Query): Promise<StackSource>;
  /**
   * Read Compose service logs.
   * Merges the logs of the stack's containers, or of one service, in time order like docker compose logs; each line starts with the container name and the newest tail lines are kept. Takes the container log query parameters; readable by the role chosen in Settings.
   * `GET /api/stacks/{id}/logs` · requires any role.
   */
  readComposeServiceLogs(id: string, query?: Query): Promise<Logs>;
  /**
   * Discover Compose projects.
   * Uses engine Compose labels; excludes one-off containers.
   * `GET /api/environments/{id}/compose-projects` · requires administrator.
   */
  discoverComposeProjects(id: string, query?: Query): Promise<ComposeProject[]>;
  /**
   * List shared configuration values.
   * Secret values are never returned.
   * `GET /api/shared-values` · requires administrator.
   */
  listSharedConfigurationValues(query?: Query): Promise<StackValue[]>;
  /**
   * Save shared configuration value.
   * Versioned create/update. Omit value to retain an existing secret.
   * `PUT /api/shared-values/{name}` · requires administrator.
   */
  saveSharedConfigurationValue(name: string, body: StackValueInput): Promise<Version>;
  /**
   * Delete shared configuration value.
   * Future deployments referencing a deleted value fail.
   * `DELETE /api/shared-values/{name}` · requires administrator.
   */
  deleteSharedConfigurationValue(name: string, body: Version): Promise<OK>;
  /**
   * List shared stack values.
   * Secret values are never returned.
   * `GET /api/stack-values` · requires administrator.
   */
  listSharedStackValues(query?: Query): Promise<StackValue[]>;
  /**
   * Create or update a shared value.
   * version=0 creates; updates require current version. Omit value to retain it; converting secret to plain requires a new value.
   * `PUT /api/stack-values/{name}` · requires administrator.
   */
  createOrUpdateSharedValue(name: string, body: StackValueInput): Promise<Version>;
  /**
   * Delete a shared value.
   * Accepted jobs retain resolved values; future submissions with unresolved bindings fail.
   * `DELETE /api/stack-values/{name}` · requires administrator.
   */
  deleteSharedValue(name: string, body: Version): Promise<OK>;
  /**
   * List Git accounts.
   * Credentials are omitted.
   * `GET /api/git/accounts` · requires administrator.
   */
  listGitAccounts(query?: Query): Promise<GitAccount[]>;
  /**
   * Create a Git account.
   * HTTPS server address; optional token and custom CA.
   * `POST /api/git/accounts` · requires administrator.
   */
  createGitAccount(body: GitAccountInput): Promise<ID>;
  /**
   * Update a Git account.
   * Omit token/ca to retain; empty string clears.
   * `PUT /api/git/accounts/{id}` · requires administrator.
   */
  updateGitAccount(id: string, body: GitAccountInput): Promise<ID>;
  /**
   * Delete a Git account.
   * Referenced accounts cannot be deleted.
   * `DELETE /api/git/accounts/{id}` · requires administrator.
   */
  deleteGitAccount(id: string): Promise<OK>;
  /**
   * List Git repositories.
   * `GET /api/git/repositories` · requires administrator.
   */
  listGitRepositories(query?: Query): Promise<Repository[]>;
  /**
   * Create a Git repository.
   * repositoryFiles deploys with the commit's files in a project directory on the server, so relative bind mounts, env_file, configs, includes and build contexts resolve; it needs a server whose agent runs with -projects, or Core's local engine.
   * `POST /api/git/repositories` · requires administrator.
   */
  createGitRepository(body: Repository): Promise<ID>;
  /**
   * List Azure connections.
   * Service principals for Azure Container Instances. Client secrets are never returned; hasSecret says one is saved.
   * `GET /api/aci/connections` · requires any role.
   */
  listAzureConnections(query?: Query): Promise<AzureConnection[]>;
  /**
   * Create an Azure connection.
   * tenantId, clientId and subscriptionId (GUIDs), clientSecret (stored encrypted), and the default resourceGroup and location for new container groups. The service principal needs Contributor (or a custom role with Microsoft.ContainerInstance/*) on the resource groups used. Audited.
   * `POST /api/aci/connections` · requires administrator.
   */
  createAzureConnection(body: AzureConnection): Promise<IDVersion>;
  /**
   * Update an Azure connection.
   * Current version required. An empty clientSecret keeps the saved one.
   * `PUT /api/aci/connections/{id}` · requires administrator.
   */
  updateAzureConnection(id: string, body: AzureConnection): Promise<IDVersion>;
  /**
   * Delete an Azure connection.
   * Container groups in Azure are left alone.
   * `DELETE /api/aci/connections/{id}` · requires administrator.
   */
  deleteAzureConnection(id: string): Promise<OK>;
  /**
   * Check an Azure connection.
   * Signs in and lists container groups; ok is false with Azure's error otherwise.
   * `POST /api/aci/connections/{id}/check` · requires administrator.
   */
  checkAzureConnection(id: string): Promise<BuilderCheck>;
  /**
   * List container groups.
   * Every container group in the subscription, with state, address, ports and containers (image, CPU, memory, state, restarts).
   * `GET /api/aci/connections/{id}/groups` · requires any role.
   */
  listContainerGroups(id: string, query?: Query): Promise<AzureGroup[]>;
  /**
   * Create a container group.
   * name, resourceGroup and location (the connection's defaults when empty), restartPolicy (Always, OnFailure or Never), containers (name, image, cpu 0.1–4, memoryGb 0.1–16, ports, env, secrets as secure variables, command), public with an optional dnsLabel, and registry credentials. Tagged managed-by=wemanageit. 409 when the group exists; it is never replaced. Audited.
   * `POST /api/aci/connections/{id}/groups` · requires administrator.
   */
  createContainerGroup(id: string, body: AzureGroupInput): Promise<AzureGroup>;
  /**
   * Read a container group.
   * With its events.
   * `GET /api/aci/connections/{id}/groups/{rg}/{name}` · requires any role.
   */
  readContainerGroup(id: string, rg: string, name: string, query?: Query): Promise<AzureGroup>;
  /**
   * Delete a container group.
   * Audited.
   * `DELETE /api/aci/connections/{id}/groups/{rg}/{name}` · requires administrator.
   */
  deleteContainerGroup(id: string, rg: string, name: string): Promise<OK>;
  /**
   * Start, stop or restart a container group.
   * start, stop or restart. Azure applies it asynchronously; read the group for its state. Audited.
   * `POST /api/aci/connections/{id}/groups/{rg}/{name}/{action}` · requires operator or administrator.
   */
  startStopOrRestartContainerGroup(id: string, rg: string, name: string, action: string): Promise<Job>;
  /**
   * Read a container group's logs.
   * tail lines (1–10000, default 200). Limited to the roles allowed to read logs in Settings.
   * `GET /api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs` · requires any role.
   */
  readContainerGroupSLogs(id: string, rg: string, name: string, container: string, query?: Query): Promise<AzureLogs>;
  /**
   * Update a Git repository.
   * Current version required. Saving clears its previous snapshot.
   * `PUT /api/git/repositories/{id}` · requires administrator.
   */
  updateGitRepository(id: string, body: Repository): Promise<ID>;
  /**
   * Delete a Git repository.
   * `DELETE /api/git/repositories/{id}` · requires administrator.
   */
  deleteGitRepository(id: string): Promise<OK>;
  /**
   * Read a fetched Compose snapshot.
   * May contain secrets.
   * `GET /api/git/repositories/{id}/snapshot` · requires administrator.
   */
  readFetchedComposeSnapshot(id: string, query?: Query): Promise<GitSnapshot>;
  /**
   * Rotate a Git webhook secret.
   * Returned once; invalidates the previous secret.
   * `POST /api/git/repositories/{id}/webhook-secret` · requires administrator.
   */
  rotateGitWebhookSecret(id: string): Promise<Secret>;
  /**
   * Convert a repository deployment to a Git Stack.
   * The saved Stack of the same Server and project is adopted (keeping its id, environment, shared values, arguments and update policy) or created. The repository keeps its source settings and webhook; its automation and deploy triggers move to the Stack. Nothing is deployed. Refused for repositories a Resource Sync manages.
   * `POST /api/git/repositories/{id}/convert` · requires administrator.
   */
  convertRepositoryDeploymentToGitStack(id: string, body: GitConvertInput): Promise<GitConvert>;
  /**
   * Queue Git sync or deployment.
   * Resolves the current repository into an immutable accepted snapshot; no automatic retries.
   * `POST /api/git/repositories/{id}/{action}` · requires administrator.
   */
  queueGitSyncOrDeployment(id: string, action: string): Promise<Job>;
  /**
   * List checkouts.
   * Git repositories checked out on agent-managed servers, with their scripts, variables (secrets included), last commit and sync time.
   * `GET /api/checkouts` · requires administrator.
   */
  listCheckouts(query?: Query): Promise<Checkout[]>;
  /**
   * Create a checkout.
   * name is the directory under the agent's -checkouts directory. environmentId must be a server running the agent; or set builderId to run on a Builder whose servers all run the agent. Scripts up to 64 KiB; up to 64 variables (not WMI_*). Saving does not clone.
   * `POST /api/checkouts` · requires administrator.
   */
  createCheckout(body: CheckoutInput): Promise<IDVersion>;
  /**
   * Update a checkout.
   * Current version required. Changing the name or server leaves the old copy in place and clones afresh on the next pull.
   * `PUT /api/checkouts/{id}` · requires administrator.
   */
  updateCheckout(id: string, body: CheckoutInput): Promise<IDVersion>;
  /**
   * Delete a checkout.
   * Files stay on the server; queue remove first to delete them.
   * `DELETE /api/checkouts/{id}` · requires administrator.
   */
  deleteCheckout(id: string): Promise<OK>;
  /**
   * List websites.
   * Administrators see every site; others see the sites they are members of. role is the caller's: admin, publisher or editor.
   * `GET /api/websites/sites` · requires any role.
   */
  listWebsites(query?: Query): Promise<WebsiteSite[]>;
  /**
   * Connect a website.
   * repositoryId is a saved Git repository; branch defaults to the repository's. contentDir holds the site's content files (default src/content); assetDirs its images (default public). environmentId, container (a container or Compose service) and image (the repository CI pushes, tagged by commit, without a tag) describe where the site runs; a container that belongs to a Compose project is deployed through the project's saved stack. checkUrl (http or https) is fetched after each release runs and must answer below 400, or the release goes back; empty uses the first domain over HTTPS. Connecting changes nothing in the repository or the running site.
   * `POST /api/websites/sites` · requires administrator.
   */
  connectWebsite(body: WebsiteSiteInput): Promise<IDVersion>;
  /**
   * Read a website.
   * Members and administrators; others receive 404.
   * `GET /api/websites/sites/{id}` · requires any role.
   */
  readWebsite(id: string, query?: Query): Promise<WebsiteSite>;
  /**
   * Update a website.
   * Current version required; 409 when the site changed.
   * `PUT /api/websites/sites/{id}` · requires administrator.
   */
  updateWebsite(id: string, body: WebsiteSiteInput): Promise<IDVersion>;
  /**
   * Disconnect a website.
   * Removes the site and its members from WeManageIt. The repository and the running container are left as they are.
   * `DELETE /api/websites/sites/{id}` · requires administrator.
   */
  disconnectWebsite(id: string): Promise<OK>;
  /**
   * List website members.
   * Members and administrators. Editors edit content and assets and request review; publishers also approve and publish. Administrators hold every permission on every site.
   * `GET /api/websites/sites/{id}/members` · requires any role.
   */
  listWebsiteMembers(id: string, query?: Query): Promise<WebsiteMember[]>;
  /**
   * Read website content.
   * Members and administrators. Reads every JSON file in the site's content directory at the head of its branch, with the commit read and an editor schema inferred from each file (text, longtext, number, boolean, url, image, enum, object, list or json) in document order. wmi.content.json in the content directory can set labels, types, enum options, help, record titles and read-only fields by pointer pattern, where * matches any list item. id and slug fields are read-only unless the schema sets readOnly false. source is the exact text. Files that are not valid JSON carry error. 502 when the repository cannot be read.
   * `GET /api/websites/sites/{id}/content` · requires any role.
   */
  readWebsiteContent(id: string, query?: Query): Promise<WebsiteContent>;
  /**
   * Read the website draft.
   * Members and administrators. The site's one shared draft: its base commit, the branch head now, the operations in order, the changed files with the draft applied (source is their exact text) and each change with the value it replaces. version 0 means there is no draft. 502 when the repository cannot be read.
   * `GET /api/websites/sites/{id}/draft` · requires any role.
   */
  readWebsiteDraft(id: string, query?: Query): Promise<WebsiteDraft>;
  /**
   * Save the website draft.
   * Editors, publishers and administrators. Replaces the operations; version is the draft's current version (0 to start one) and baseCommit the commit they apply to. Each operation is set (replace a value or add an object member), insert (add a list item at an index or - to append) or remove, on a content file by JSON pointer, with an optional base: the value the editor saw (filled from the base commit when missing). Only the changed values' bytes are rewritten. At most 1000 operations. 400 for operations that do not apply; 409 when someone else saved first. Saving withdraws a review request or approval.
   * `PUT /api/websites/sites/{id}/draft` · requires any role.
   */
  saveWebsiteDraft(id: string, body: WebsiteDraftInput): Promise<WebsiteDraft>;
  /**
   * Discard the website draft.
   * Editors, publishers and administrators. Nothing was published, so nothing else changes.
   * `DELETE /api/websites/sites/{id}/draft` · requires any role.
   */
  discardWebsiteDraft(id: string): Promise<OK>;
  /**
   * Move the draft to the branch head.
   * Reapplies the draft's operations to the current head of the site's branch. 409 when a changed value was also changed upstream, naming the change to discard or redo, or when someone else saved the draft first.
   * `POST /api/websites/sites/{id}/draft/rebase` · requires any role.
   */
  moveDraftToBranchHead(id: string, body: WebsiteRebaseInput): Promise<WebsiteDraft>;
  /**
   * Review the website draft.
   * action request (members, with an optional note), approve or reject (publishers and administrators; reject needs a note saying what to change) or withdraw. version is the draft version reviewed; 409 when the draft changed since, when nobody asked for a review, or when it is already waiting, approved or being published. Editing the draft afterwards withdraws a request or approval.
   * `POST /api/websites/sites/{id}/draft/review` · requires any role.
   */
  reviewWebsiteDraft(id: string, body: WebsiteReviewInput): Promise<WebsiteDraft>;
  /**
   * Publish the website draft.
   * Publishers and administrators. Starts publishing in the background: the draft at version is applied to the current head of the site's branch and the changed content files are committed as one commit with message, authored by the caller; follow it on the release. A draft nobody approved is published as approved by the caller. The commit is refused, never forced, when an edited value changed upstream; the release then records the failure and the draft can be edited again. The draft cannot be edited while publishing; it is removed once committed. Returns the release ID. A publish interrupted by a restart fails with a note to check the branch history.
   * `POST /api/websites/sites/{id}/publish` · requires any role.
   */
  publishWebsiteDraft(id: string, body: WebsitePublishInput): Promise<Job>;
  /**
   * List website releases.
   * Members and administrators. The 100 latest releases, newest first: state, commit, message, author, approver, the changes published, any error and the log of what publishing and deploying did. States: publishing, committed (no deployment target), waiting (for CI's image tagged with the commit: its 8- or 7-character short SHA or the full SHA), deploying, live (image and digest running, since deployedAt), replaced (by a later live release) and failed.
   * `GET /api/websites/sites/{id}/releases` · requires any role.
   */
  listWebsiteReleases(id: string, query?: Query): Promise<WebsiteRelease[]>;
  /**
   * Deploy a website release.
   * Publishers and administrators. Deploys a committed release again: to retry a failed deployment or to go back to an earlier release. Waits up to 45 minutes for the image tagged with the release's commit, replaces the site's container with its configuration and that image (the previous one is kept until the new one runs), waits up to 90 seconds for it to run and pass its health check, and otherwise goes back to the image that ran before. 409 without a server, container and image, or while another release of the site is publishing or deploying.
   * `POST /api/websites/sites/{id}/releases/{release}/deploy` · requires any role.
   */
  deployWebsiteRelease(id: string, release: string): Promise<Job>;
  /**
   * List website images.
   * Members and administrators. Images (PNG, JPEG, GIF, WebP, AVIF, ICO, SVG) in the site's asset directories at the head of its branch, with their size, the URL the site serves them at (the asset directory is not part of it: public/images/a.png is /images/a.png), whether the draft replaces or adds them, and the content values that name them.
   * `GET /api/websites/sites/{id}/assets` · requires any role.
   */
  listWebsiteImages(id: string, query?: Query): Promise<WebsiteAssets>;
  /**
   * Read a website image.
   * Members and administrators. path is the image's repository path; draft=1 serves the draft's replacement when there is one. Images are served inert (a sandboxing Content-Security-Policy and nosniff), so an SVG opened directly runs nothing.
   * `GET /api/websites/sites/{id}/assets/file` · requires any role.
   */
  readWebsiteImage(id: string, query?: Query): Promise<WebsiteImageFile>;
  /**
   * Add or replace a website image.
   * Editors, publishers and administrators. The body is the image, up to 8 MiB, at path in one of the site's asset directories; its bytes must match its extension. The image joins the draft (starting one at the branch head when needed) and is committed when the draft is published, refused when the file changed on the branch since. At most 50 images per draft. Withdraws a review request or approval.
   * `PUT /api/websites/sites/{id}/assets/file` · requires any role.
   */
  addOrReplaceWebsiteImage(id: string, body: WebsiteImage): Promise<WebsiteDraft>;
  /**
   * Keep a website image as it is.
   * Editors, publishers and administrators. Removes path's replacement from the draft. 404 when the draft does not change it.
   * `DELETE /api/websites/sites/{id}/assets/file` · requires any role.
   */
  keepWebsiteImageAsItIs(id: string): Promise<WebsiteDraft>;
  /**
   * Read the website onboarding report.
   * Members and administrators. Describes the head of the site's branch: framework, build command and package manager, Dockerfile base images, CI and whether it tags images with the commit, content files, schema, images and the deployment target, with findings (warn or info) such as images not tagged by commit, missing content files, placeholder text, overrides in use, duplicate record IDs and images that do not exist; content findings carry file and pointer. Stored per commit; refresh=1 rebuilds it.
   * `GET /api/websites/sites/{id}/report` · requires any role.
   */
  readWebsiteOnboardingReport(id: string, query?: Query): Promise<WebsiteReport>;
  /**
   * List website repository files.
   * Administrators. Every file of the site's repository at the head of its branch (at most 5000) except the images in its asset directories, which are managed as assets, with its size and whether the draft changes it.
   * `GET /api/websites/sites/{id}/code` · requires administrator.
   */
  listWebsiteRepositoryFiles(id: string, query?: Query): Promise<WebsiteCodeTree>;
  /**
   * Read a website repository file.
   * Administrators. path is a repository file; live is its text at the branch head and draft the draft's text when the draft changes it. content marks files in the content directory. 415 for binary files.
   * `GET /api/websites/sites/{id}/code/file` · requires administrator.
   */
  readWebsiteRepositoryFile(id: string, query?: Query): Promise<WebsiteCodeSource>;
  /**
   * Change a website repository file.
   * Administrators. content is the file's new text, up to 1 MiB; a new path adds a file. The change joins the draft and is committed when it is published, refused when the file changed on the branch since. Saving the original text removes the change. A content file changed in Content's forms cannot also be changed here (409), and images are replaced in Assets. Withdraws a review request or approval.
   * `PUT /api/websites/sites/{id}/code/file` · requires administrator.
   */
  changeWebsiteRepositoryFile(id: string, body: WebsiteCodeInput): Promise<WebsiteDraft>;
  /**
   * Discard a website file change.
   * Administrators. Removes path's change from the draft. 404 when the draft does not change it.
   * `DELETE /api/websites/sites/{id}/code/file` · requires administrator.
   */
  discardWebsiteFileChange(id: string): Promise<WebsiteDraft>;
  /**
   * List content extraction proposals.
   * Administrators. The 20 latest proposals, newest first. state is running, ready, failed or applied. files are the proposed files with their complete new text, the reason for each and whether it is new; sent lists the files Claude read, omitted those left out to stay within the request's size, and rejected the proposed files that were not kept and why.
   * `GET /api/websites/sites/{id}/extractions` · requires administrator.
   */
  listContentExtractionProposals(id: string, query?: Query): Promise<WebsiteExtraction[]>;
  /**
   * Propose content files with AI.
   * Administrators. Starts a proposal in the background: the site's source files at the head of its branch (pages and components first, at most 120 files and 700 KiB; images, dependencies and build output are never sent) go to the Claude API with instructions to move hardcoded text, prices, links and image references into JSON files in the content directory without changing what the site shows, keeping discrepancies as fields ending in Override. Only files that were sent can change and new files are only created in the content directory; package.json never changes. Nothing changes until the proposal is added to the draft. 400 when extraction is off or has no API key; 409 while a proposal for the site is being written. A proposal interrupted by a restart fails.
   * `POST /api/websites/sites/{id}/extractions` · requires administrator.
   */
  proposeContentFilesWithAI(id: string): Promise<Job>;
  /**
   * Add a proposal to the website draft.
   * Administrators. Adds a ready proposal's files to the draft as code changes, to be reviewed and published like any other change. The draft must start from the commit the proposal read (409 otherwise: publish or discard the draft, or propose again), and content files the draft changes in Content's forms cannot be replaced (409). A proposal is added once.
   * `POST /api/websites/sites/{id}/extractions/{extraction}/apply` · requires administrator.
   */
  addProposalToWebsiteDraft(id: string, extraction: string): Promise<WebsiteDraft>;
  /**
   * List website previews.
   * Members and administrators. The 20 latest previews, newest first. state is building, starting, ready, failed or expired; step says what a building or starting preview is doing; log is its fetch, build and start output; url is set while it is ready.
   * `GET /api/websites/sites/{id}/previews` · requires any role.
   */
  listWebsitePreviews(id: string, query?: Query): Promise<WebsitePreview[]>;
  /**
   * Preview a website.
   * Editors, publishers and administrators. source live builds the deployed commit (the branch head before any release); draft builds the draft's base commit with its content, image and code changes. The site's Dockerfile is built on the preview server's agent (the site's server unless the connection names another; it must run the agent with -builds) without registry pushes, build secrets or the site's runtime settings, then run on an internal network with no route out, bounded memory and CPU and no published ports. 200 returns the same source already building or running, with its time extended. 409 when previews are off (no preview domain), the server has no agent, or there is no draft; 429 at 4 previews per site or 20 in all.
   * `POST /api/websites/sites/{id}/previews` · requires any role.
   */
  previewWebsite(id: string, body: WebsitePreviewInput): Promise<Job>;
  /**
   * Stop a website preview.
   * Editors, publishers and administrators. Removes the container and image; the preview's address answers 404 from then on.
   * `DELETE /api/websites/sites/{id}/previews/{preview}` · requires any role.
   */
  stopWebsitePreview(id: string, preview: string): Promise<OK>;
  /**
   * Read website preview settings.
   * domain is the parent of every preview's host (p-<random>.<domain>); empty means previews are off. minutes is how long a preview runs once ready.
   * `GET /api/websites/preview-settings` · requires administrator.
   */
  readWebsitePreviewSettings(query?: Query): Promise<WebsitePreviewSettings>;
  /**
   * Update website preview settings.
   * domain must be a domain apart from WeManageIt's own address, with a wildcard DNS record (and certificate) pointing at WeManageIt. Only previews answer at its hosts: GET and HEAD, without cookies, under a sandboxing Content-Security-Policy. minutes is 10 to 1440 (default 60).
   * `PUT /api/websites/preview-settings` · requires administrator.
   */
  updateWebsitePreviewSettings(body: WebsitePreviewSettings): Promise<WebsitePreviewSettings>;
  /**
   * Read Websites settings.
   * Content extraction through the Claude API: whether it is on, the model, the API address and whether an API key is set. The key is never returned.
   * `GET /api/websites/settings` · requires administrator.
   */
  readWebsitesSettings(query?: Query): Promise<WebsiteAISettings>;
  /**
   * Update Websites settings.
   * enabled, model (default claude-opus-5-5) and baseUrl (default https://api.anthropic.com, http or https). apiKey sets the key, which is stored encrypted and never returned; clearKey removes it; hasKey is ignored.
   * `PUT /api/websites/settings` · requires administrator.
   */
  updateWebsitesSettings(body: WebsiteAISettings): Promise<WebsiteAISettings>;
  /**
   * List your dashboards.
   * The caller's own dashboards, in their order, without their widgets. Dashboards are private to the person who made them.
   * `GET /api/dashboards` · requires any role.
   */
  listYourDashboards(query?: Query): Promise<DashboardSummary[]>;
  /**
   * Create a dashboard.
   * name (up to 60 characters), optional description, look, widgets (up to 150) and layouts. template (from GET /api/dashboards/templates) or from (the ID of one of your dashboards, to copy it) fills the widgets and layouts. Each person keeps up to 100 dashboards. slug is made from the name and is unique among your dashboards.
   * `POST /api/dashboards` · requires any role.
   */
  createDashboard(body: DashboardInput): Promise<Dashboard>;
  /**
   * Read a dashboard.
   * By ID or slug. Only the owner; others receive 404.
   * `GET /api/dashboards/{id}` · requires any role.
   */
  readDashboard(id: string, query?: Query): Promise<Dashboard>;
  /**
   * Update a dashboard.
   * Replaces the name, description, look, widgets and layouts. Current version required; 409 when the dashboard changed elsewhere. Every widget's settings are checked against its type (GET /api/dashboards/widgets). layouts holds the lg layout (12 columns), which places every widget, and optionally xl, md, sm and xs layouts people arranged themselves; items are {i, x, y, w, h} in columns and rows.
   * `PUT /api/dashboards/{id}` · requires any role.
   */
  updateDashboard(id: string, body: DashboardInput): Promise<Dashboard>;
  /**
   * Delete a dashboard.
   * Only the owner.
   * `DELETE /api/dashboards/{id}` · requires any role.
   */
  deleteDashboard(id: string): Promise<OK>;
  /**
   * Reorder your dashboards.
   * ids lists the caller's dashboards in their new order.
   * `PUT /api/dashboards/order` · requires any role.
   */
  reorderYourDashboards(body: DashboardOrder): Promise<OK>;
  /**
   * Read your dashboard preferences.
   * defaultDashboardId is the dashboard the Dashboard area opens; startPage is overview or dashboard, the page WeManageIt opens after sign-in.
   * `GET /api/dashboards/preferences` · requires any role.
   */
  readYourDashboardPreferences(query?: Query): Promise<DashboardPreferences>;
  /**
   * Update your dashboard preferences.
   * defaultDashboardId must be one of your dashboards, or empty; startPage overview or dashboard.
   * `PUT /api/dashboards/preferences` · requires any role.
   */
  updateYourDashboardPreferences(body: DashboardPreferences): Promise<DashboardPreferences>;
  /**
   * List dashboard widgets.
   * The widget types the caller may add, by category, with their smallest and default sizes in columns (of 12) and rows.
   * `GET /api/dashboards/widgets` · requires any role.
   */
  listDashboardWidgets(query?: Query): Promise<DashboardWidgets>;
  /**
   * List dashboard templates.
   * Starter dashboards, keeping only the widgets the caller may add.
   * `GET /api/dashboards/templates` · requires any role.
   */
  listDashboardTemplates(query?: Query): Promise<DashboardTemplate[]>;
  /**
   * Read one widget's data.
   * For a widget being set up: type and config (its settings as JSON, up to 16 KiB). Each API read the widget needs is made as the caller, with the caller's permissions; keys holds each read's status and data or error.
   * `GET /api/dashboards/data` · requires any role.
   */
  readOneWidgetSData(query?: Query): Promise<DashboardData>;
  /**
   * Read a dashboard's data.
   * Every API read the dashboard's widgets need, each made once and as the caller, with the caller's permissions, so a widget shows only what the caller may see. widgets lists the reads each widget uses; widgets=<id,id> limits it to those widgets.
   * `GET /api/dashboards/{id}/data` · requires any role.
   */
  readDashboardSData(id: string, query?: Query): Promise<DashboardData>;
  /**
   * List a dashboard's versions.
   * Newest first, the last 50. Needs view.
   * `GET /api/dashboards/{id}/versions` · requires any role.
   */
  listDashboardSVersions(id: string, query?: Query): Promise<DashboardVersion[]>;
  /**
   * Read a dashboard version.
   * With data. Needs view.
   * `GET /api/dashboards/{id}/versions/{version}` · requires any role.
   */
  readDashboardVersion(id: string, version: string, query?: Query): Promise<DashboardVersion>;
  /**
   * Restore a dashboard version.
   * Saves it as a new version; the folder stays. Needs edit.
   * `POST /api/dashboards/{id}/versions/{version}/restore` · requires any role.
   */
  restoreDashboardVersion(id: string, version: string): Promise<Dashboard>;
  /**
   * List dashboard folders.
   * Folders the caller can access, with access view, edit or admin.
   * `GET /api/dashboard-folders` · requires any role.
   */
  listDashboardFolders(query?: Query): Promise<DashboardFolder[]>;
  /**
   * Create a dashboard folder.
   * The creator owns it. parentId needs edit; 8 levels deep at most.
   * `POST /api/dashboard-folders` · requires any role.
   */
  createDashboardFolder(body: DashboardFolderInput): Promise<DashboardFolder>;
  /**
   * Update a dashboard folder.
   * Rename or move; needs folder admin.
   * `PUT /api/dashboard-folders/{id}` · requires any role.
   */
  updateDashboardFolder(id: string, body: DashboardFolderInput): Promise<DashboardFolder>;
  /**
   * Delete a dashboard folder.
   * Must be empty; needs folder admin.
   * `DELETE /api/dashboard-folders/{id}` · requires any role.
   */
  deleteDashboardFolder(id: string): Promise<OK>;
  /**
   * Read folder permissions.
   * Needs folder admin.
   * `GET /api/dashboard-folders/{id}/permissions` · requires any role.
   */
  readFolderPermissions(id: string, query?: Query): Promise<DashboardFolderPermissions>;
  /**
   * Replace folder permissions.
   * Up to 100 user or group entries with view, edit or admin, inherited by subfolders. Needs folder admin.
   * `PUT /api/dashboard-folders/{id}/permissions` · requires any role.
   */
  replaceFolderPermissions(id: string, body: DashboardFolderPermissions): Promise<DashboardFolderPermissions>;
  /**
   * List library panels.
   * folderId=, q= and type= filter them.
   * `GET /api/dashboard-library-panels` · requires any role.
   */
  listLibraryPanels(query?: Query): Promise<DashboardLibraryPanel[]>;
  /**
   * Create a library panel.
   * A folder needs edit.
   * `POST /api/dashboard-library-panels` · requires any role.
   */
  createLibraryPanel(body: DashboardLibraryPanelInput): Promise<DashboardLibraryPanel>;
  /**
   * Read a library panel.
   * Needs view on its folder.
   * `GET /api/dashboard-library-panels/{uid}` · requires any role.
   */
  readLibraryPanel(uid: string, query?: Query): Promise<DashboardLibraryPanel>;
  /**
   * Update a library panel.
   * Version required; 409 when stale. Every dashboard that uses it shows the change.
   * `PUT /api/dashboard-library-panels/{uid}` · requires any role.
   */
  updateLibraryPanel(uid: string, body: DashboardLibraryPanelInput): Promise<DashboardLibraryPanel>;
  /**
   * Delete a library panel.
   * 409 while dashboards use it.
   * `DELETE /api/dashboard-library-panels/{uid}` · requires any role.
   */
  deleteLibraryPanel(uid: string): Promise<OK>;
  /**
   * List dashboards using a library panel.
   * Only dashboards the caller can see are named.
   * `GET /api/dashboard-library-panels/{uid}/connections` · requires any role.
   */
  listDashboardsUsingLibraryPanel(uid: string, query?: Query): Promise<DashboardLibraryConnections>;
  /**
   * Import a Grafana dashboard.
   * A Grafana dashboard JSON, or gnetId and revision when fetching from grafana.com is on. inputs map its data source inputs to local data sources. dryRun returns the plan and a per-panel report only.
   * `POST /api/dashboard-import/grafana` · requires any role.
   */
  importGrafanaDashboard(body: GrafanaImportInput): Promise<GrafanaImportResult>;
  /**
   * Export a dashboard as Grafana JSON.
   * format=grafana. Needs view.
   * `GET /api/dashboards/{id}/export` · requires any role.
   */
  exportDashboardAsGrafanaJSON(id: string, query?: Query): Promise<ObserveAny>;
  /**
   * List alert and recording rules.
   * Rules with their group, state counts, health and last evaluation.
   * `GET /api/observe/rules` · requires any role.
   */
  listAlertAndRecordingRules(query?: Query): Promise<ObserveRule[]>;
  /**
   * Create a rule.
   * Queries (Grafana-shaped, with relativeTimeRange), expressions (math, reduce, resample, threshold, classic conditions), the condition, pending period, keep firing for, no data and error states, labels and annotations. The rule evaluates with the environments its editor can read, recorded on save. Firing instances raise alerts of type observability_rule (key obs:<fingerprint>) unless a silence matches; Alerters and Incidents' rules take them from there.
   * `POST /api/observe/rules` · requires operator or administrator.
   */
  createRule(body: ObserveRuleInput): Promise<ObserveRule>;
  /**
   * Preview a rule.
   * Evaluates once without saving: instances with state and value, and the frames.
   * `POST /api/observe/rules/preview` · requires operator or administrator.
   */
  previewRule(body: ObserveRuleInput): Promise<ObserveAny>;
  /**
   * Import rules.
   * A Prometheus rule file or Grafana alerting provisioning; dryRun returns the parsed rules and errors without saving.
   * `POST /api/observe/rules/import` · requires operator or administrator.
   */
  importRules(body: ObserveRuleImport): Promise<ObserveAny>;
  /**
   * Create a rule from a threshold.
   * A query, a reducer and a threshold (gt, lt, ge, le, eq, ne) become a rule; used to migrate imported Zabbix triggers.
   * `POST /api/observe/rules/from-threshold` · requires operator or administrator.
   */
  createRuleFromThreshold(body: ObserveThresholdRule): Promise<ID>;
  /**
   * Read a rule.
   * With its queries and state counts.
   * `GET /api/observe/rules/{uid}` · requires any role.
   */
  readRule(uid: string, query?: Query): Promise<ObserveRule>;
  /**
   * Update a rule.
   * Current version required. SLO rules change through their SLO.
   * `PUT /api/observe/rules/{uid}` · requires operator or administrator.
   */
  updateRule(uid: string, body: ObserveRuleInput): Promise<ObserveRule>;
  /**
   * Delete a rule.
   * Resolves the alerts it raised.
   * `DELETE /api/observe/rules/{uid}` · requires operator or administrator.
   */
  deleteRule(uid: string): Promise<OK>;
  /**
   * Pause a rule.
   * Stops evaluation and resolves the alerts it raised.
   * `POST /api/observe/rules/{uid}/pause` · requires operator or administrator.
   */
  pauseRule(uid: string): Promise<OK>;
  /**
   * Resume a rule.
   * Evaluation starts again at the next interval.
   * `POST /api/observe/rules/{uid}/resume` · requires operator or administrator.
   */
  resumeRule(uid: string): Promise<OK>;
  /**
   * Read a rule's instances.
   * Each instance's labels, state, value, since and whether it is silenced.
   * `GET /api/observe/rules/{uid}/state` · requires any role.
   */
  readRuleSInstances(uid: string, query?: Query): Promise<ObserveAny>;
  /**
   * Read a rule's state history.
   * State changes of the last 30 days.
   * `GET /api/observe/rules/{uid}/history` · requires any role.
   */
  readRuleSStateHistory(uid: string, query?: Query): Promise<ObserveAny>;
  /**
   * List silences.
   * Active, pending and expired silences.
   * `GET /api/observe/silences` · requires any role.
   */
  listSilences(query?: Query): Promise<ObserveSilence[]>;
  /**
   * Create a silence.
   * Label matchers (=, !=, =~, !~) and a time range; matching instances update their state but raise no alert.
   * `POST /api/observe/silences` · requires operator or administrator.
   */
  createSilence(body: ObserveSilenceInput): Promise<ObserveSilence>;
  /**
   * Update a silence.
   * Change the matchers, end or comment.
   * `PUT /api/observe/silences/{id}` · requires operator or administrator.
   */
  updateSilence(id: string, body: ObserveSilenceInput): Promise<ObserveSilence>;
  /**
   * Expire a silence.
   * It stops at once.
   * `DELETE /api/observe/silences/{id}` · requires operator or administrator.
   */
  expireSilence(id: string): Promise<OK>;
  /**
   * List SLOs.
   * Service level objectives with their targets and windows.
   * `GET /api/observe/slos` · requires any role.
   */
  listSLOs(query?: Query): Promise<ObserveSLO[]>;
  /**
   * Create an SLO.
   * A ratio (good and total) or threshold SLI, a target and a window of 7, 28 or 30 days. Recording rules and multi-window burn-rate alert rules are generated.
   * `POST /api/observe/slos` · requires operator or administrator.
   */
  createSLO(body: ObserveSLOInput): Promise<ObserveSLO>;
  /**
   * Read an SLO.
   * With its generated rules.
   * `GET /api/observe/slos/{id}` · requires any role.
   */
  readSLO(id: string, query?: Query): Promise<ObserveSLO>;
  /**
   * Update an SLO.
   * Its generated rules are replaced.
   * `PUT /api/observe/slos/{id}` · requires operator or administrator.
   */
  updateSLO(id: string, body: ObserveSLOInput): Promise<ObserveSLO>;
  /**
   * Delete an SLO.
   * Its generated rules are removed.
   * `DELETE /api/observe/slos/{id}` · requires operator or administrator.
   */
  deleteSLO(id: string): Promise<OK>;
  /**
   * Read an SLO's report.
   * Achieved over the window, error budget remaining and burn rates over 1 h, 6 h, 1 d and 3 d.
   * `GET /api/observe/slos/{id}/report` · requires any role.
   */
  readSLOSReport(id: string, query?: Query): Promise<ObserveSLOReport>;
  /**
   * List annotations.
   * Native annotations in a range (from, to in ms), by dashboard or tags; those tied to a server need read on it.
   * `GET /api/observe/annotations` · requires any role.
   */
  listAnnotations(query?: Query): Promise<ObserveAnnotation[]>;
  /**
   * Create an annotation.
   * A point or region with text and tags, on a dashboard or for the organization (organization-wide needs alerting rights).
   * `POST /api/observe/annotations` · requires any role.
   */
  createAnnotation(body: ObserveAnnotationInput): Promise<ObserveAnnotation>;
  /**
   * Update an annotation.
   * Its author or an operator.
   * `PUT /api/observe/annotations/{id}` · requires any role.
   */
  updateAnnotation(id: string, body: ObserveAnnotationInput): Promise<ObserveAnnotation>;
  /**
   * Delete an annotation.
   * Its author or an operator.
   * `DELETE /api/observe/annotations/{id}` · requires any role.
   */
  deleteAnnotation(id: string): Promise<OK>;
  /**
   * List correlations.
   * Links from a field of one data source to a query of another.
   * `GET /api/observe/correlations` · requires any role.
   */
  listCorrelations(query?: Query): Promise<ObserveCorrelation[]>;
  /**
   * Create a correlation.
   * Source data source and field, target data source and query template, and transformations (regex, logfmt).
   * `POST /api/observe/correlations` · requires administrator.
   */
  createCorrelation(body: ObserveCorrelationInput): Promise<ObserveCorrelation>;
  /**
   * Update a correlation.
   * Current version required.
   * `PUT /api/observe/correlations/{id}` · requires administrator.
   */
  updateCorrelation(id: string, body: ObserveCorrelationInput): Promise<ObserveCorrelation>;
  /**
   * Delete a correlation.
   * Links that used it disappear.
   * `DELETE /api/observe/correlations/{id}` · requires administrator.
   */
  deleteCorrelation(id: string): Promise<OK>;
  /**
   * Run observability queries.
   * Runs up to 26 queries (or a batch of up to 200 panels) against data sources the caller may query. WeManageIt metrics, logs and traces are cut to the caller's servers and workspaces by matchers added after parsing; external sources are queried with their own credentials, which are never returned. Variables, ad hoc filters and $__interval and friends are interpolated on the server. Send Accept: application/vnd.apache.arrow.stream for Arrow IPC frames. Budgets: 30 s, 10 000 series, 11 000 points per series.
   * `POST /api/observe/query` · requires any role.
   */
  runObservabilityQueries(body: ObserveQueryRequest): Promise<ObserveQueryResult>;
  /**
   * Follow logs live.
   * Server-sent events: line (a log line) and end, for a LogQL log query over WeManageIt's logs (query=). Needs the logs permission on each server; at most 2 per person, 30 minutes each.
   * `GET /api/observe/tail` · requires any role.
   */
  followLogsLive(query?: Query): Promise<ObserveEvents>;
  /**
   * Read a trace.
   * The spans of one trace in WeManageIt's trace store that the caller may see, as a trace frame.
   * `GET /api/observe/traces/{traceId}` · requires any role.
   */
  readTrace(traceId: string, query?: Query): Promise<ObserveFrames>;
  /**
   * List your query history.
   * Queries you ran in Explore, starred first (q= filters). Unstarred entries are kept 14 days.
   * `GET /api/observe/history` · requires any role.
   */
  listYourQueryHistory(query?: Query): Promise<ObserveHistory[]>;
  /**
   * Save a query to your history.
   * datasource and queries (as run).
   * `POST /api/observe/history` · requires any role.
   */
  saveQueryToYourHistory(body: ObserveHistoryInput): Promise<ID>;
  /**
   * Star or comment a history entry.
   * starred and comment (up to 500 characters).
   * `PUT /api/observe/history/{id}` · requires any role.
   */
  starOrCommentHistoryEntry(id: string, body: ObserveHistoryUpdate): Promise<OK>;
  /**
   * Delete a history entry.
   * Only your own.
   * `DELETE /api/observe/history/{id}` · requires any role.
   */
  deleteHistoryEntry(id: string): Promise<OK>;
  /**
   * List data source kinds.
   * Built-in and external kinds with their capabilities, query language, credential fields and settings.
   * `GET /api/observe/datasource-kinds` · requires any role.
   */
  listDataSourceKinds(query?: Query): Promise<ObserveKind[]>;
  /**
   * List data sources.
   * Built-in sources and those the caller may query. Credentials appear only as has-flags in secrets; non-administrators do not see addresses or access lists.
   * `GET /api/observe/datasources` · requires any role.
   */
  listDataSources(query?: Query): Promise<ObserveDatasource[]>;
  /**
   * Add a data source.
   * Needs observability administration. Credentials are sealed and never returned. Addresses go through the outbound guard: private addresses only with allowPrivate, metadata addresses never. Credentials, allowPrivate, viaAgent and a plugin connection link need a recent step-up sign-in.
   * `POST /api/observe/datasources` · requires administrator.
   */
  addDataSource(body: ObserveDatasourceInput): Promise<ObserveDatasource>;
  /**
   * Read a data source.
   * 404 when the caller may not query it.
   * `GET /api/observe/datasources/{uid}` · requires any role.
   */
  readDataSource(uid: string, query?: Query): Promise<ObserveDatasource>;
  /**
   * Update a data source.
   * Current version required (409 otherwise). An empty secret keeps the stored value; null removes it. Provisioned sources are changed where they are provisioned.
   * `PUT /api/observe/datasources/{uid}` · requires administrator.
   */
  updateDataSource(uid: string, body: ObserveDatasourceInput): Promise<ObserveDatasource>;
  /**
   * Delete a data source.
   * Panels that use it then show an error.
   * `DELETE /api/observe/datasources/{uid}` · requires administrator.
   */
  deleteDataSource(uid: string): Promise<OK>;
  /**
   * Test a data source.
   * Runs the health check now and records it.
   * `POST /api/observe/datasources/{uid}/test` · requires administrator.
   */
  testDataSource(uid: string): Promise<ObserveHealth>;
  /**
   * Read data source metadata.
   * For query editors and variables: what= metrics, labels, values (label=), services, tables and the like, with match= and q= filters; cut to the caller's scope.
   * `GET /api/observe/datasources/{uid}/metadata` · requires any role.
   */
  readDataSourceMetadata(uid: string, query?: Query): Promise<Names>;
  /**
   * Read observability settings.
   * Whether it is on and the retention; administrators also see budgets and storage engines.
   * `GET /api/observe/settings` · requires any role.
   */
  readObservabilitySettings(query?: Query): Promise<ObserveSettings>;
  /**
   * Update observability settings.
   * Retention in days (raw 15, 5-minute 90, hourly 400, logs 7 and traces 3 by default), budgets, the agent log default (errors), grafana.com fetching, Core's own metrics and traces. Current version required. Storage engines change through /storage/backends.
   * `PUT /api/observe/settings` · requires administrator.
   */
  updateObservabilitySettings(body: ObserveSettings): Promise<ObserveSettings>;
  /**
   * Read telemetry storage.
   * Sizes, active series, counters, whether pg_trgm is available, the thresholds for moving to an optional engine with a recommendation, and installed engine add-ons.
   * `GET /api/observe/storage` · requires administrator.
   */
  readTelemetryStorage(query?: Query): Promise<ObserveStorage>;
  /**
   * Choose a storage engine.
   * signal is metrics, logs or traces; kind postgres, victoriametrics, victorialogs, jaeger or victoriatraces (experimental: true required). An installed add-on can be named instead of a URL. migrate copies history while writing to both. Needs a recent step-up sign-in.
   * `POST /api/observe/storage/backends/{signal}` · requires administrator.
   */
  chooseStorageEngine(signal: string, body: ObserveBackendInput): Promise<ObserveBackends>;
  /**
   * Read series cardinality.
   * Active series by metric and distinct values by label for the last hour (metric= narrows it).
   * `GET /api/observe/cardinality` · requires administrator.
   */
  readSeriesCardinality(query?: Query): Promise<ObserveCardinality>;
  /**
   * List ingest tokens.
   * Tokens for OTLP, remote write and text import, without their values.
   * `GET /api/observe/ingest-tokens` · requires administrator.
   */
  listIngestTokens(query?: Query): Promise<ObserveIngestToken[]>;
  /**
   * Create an ingest token.
   * Needs a recent step-up sign-in. The token is shown once and stored hashed. Data sent with it is labelled with its server and workspace whatever the payload says.
   * `POST /api/observe/ingest-tokens` · requires administrator.
   */
  createIngestToken(body: ObserveIngestTokenInput): Promise<ObserveIngestTokenCreated>;
  /**
   * Revoke an ingest token.
   * Takes effect within 5 seconds on every Core.
   * `DELETE /api/observe/ingest-tokens/{id}` · requires administrator.
   */
  revokeIngestToken(id: string): Promise<OK>;
  /**
   * Read ingestion statistics.
   * Samples, lines and spans written and dropped, and active series by sender.
   * `GET /api/observe/ingest/stats` · requires administrator.
   */
  readIngestionStatistics(query?: Query): Promise<ObserveIngestStats>;
  /**
   * List collectors.
   * Installed collector add-ons (the Alloy Gateway) with their state, the version and configuration they report, memory, and per-signal throughput from their own metrics; grpc says whether OTLP over gRPC at Core's address reaches one.
   * `GET /api/observe/collectors` · requires administrator.
   */
  listCollectors(query?: Query): Promise<ObserveCollectors>;
  /**
   * Read a collector's configuration.
   * The Alloy configuration Core rendered for an installed collector, with its SHA-256. It holds no secrets: the token and Core's authority come from the environment.
   * `GET /api/observe/collectors/{id}/config` · requires administrator.
   */
  readCollectorSConfiguration(id: string, query?: Query): Promise<ObserveCollectorConfig>;
  /**
   * Render collector configuration.
   * Configuration for a collector you run yourself: Grafana Alloy (alloy) or the OpenTelemetry Collector (otelcol), sending the chosen signals, and optionally syslog, to Core with the token in WMI_INGEST_TOKEN.
   * `POST /api/observe/collectors/render` · requires administrator.
   */
  renderCollectorConfiguration(body: ObserveCollectorRender): Promise<ObserveCollectorConfig>;
  /**
   * List agent log collection.
   * Per server the caller may see: mode (all, errors or off; errors by default), sources, allowed paths, redaction and the metrics interval.
   * `GET /api/observe/agent-logs` · requires any role.
   */
  listAgentLogCollection(query?: Query): Promise<ObserveAgentLogs[]>;
  /**
   * Set a server's log collection.
   * Needs write access to the server. File sources must be under allowed paths; secret files are never readable.
   * `PUT /api/observe/agent-logs/{environmentId}` · requires any role.
   */
  setServerSLogCollection(environmentId: string, body: ObserveAgentLogs): Promise<OK>;
  /**
   * List scrape jobs.
   * Prometheus scrape jobs run by Core or by an agent, with their last result.
   * `GET /api/observe/scrape-jobs` · requires administrator.
   */
  listScrapeJobs(query?: Query): Promise<ObserveScrapeJob[]>;
  /**
   * Create a scrape job.
   * Targets are host:port; Core-side targets go through the outbound guard. Credentials and allowPrivate need a recent step-up sign-in.
   * `POST /api/observe/scrape-jobs` · requires administrator.
   */
  createScrapeJob(body: ObserveScrapeJobInput): Promise<ObserveScrapeJob>;
  /**
   * Update a scrape job.
   * Current version required.
   * `PUT /api/observe/scrape-jobs/{id}` · requires administrator.
   */
  updateScrapeJob(id: string, body: ObserveScrapeJobInput): Promise<ObserveScrapeJob>;
  /**
   * Delete a scrape job.
   * Removes the job; its stored series stay until retention.
   * `DELETE /api/observe/scrape-jobs/{id}` · requires administrator.
   */
  deleteScrapeJob(id: string): Promise<OK>;
  /**
   * Read scrape targets.
   * Each target's last scrape on this Core.
   * `GET /api/observe/scrape-jobs/{id}/targets` · requires administrator.
   */
  readScrapeTargets(id: string, query?: Query): Promise<ObserveTarget[]>;
  /**
   * List snapshots.
   * Your snapshots (all for administrators) that have not expired.
   * `GET /api/observe/snapshots` · requires any role.
   */
  listSnapshots(query?: Query): Promise<ObserveSnapshot[]>;
  /**
   * Create a snapshot.
   * Stores the data you see now; any signed-in person with the link can read it until it expires (at most 30 days). acknowledgeDataSharing must be true.
   * `POST /api/observe/snapshots` · requires any role.
   */
  createSnapshot(body: ObserveSnapshotInput): Promise<ObserveSnapshotCreated>;
  /**
   * Read a snapshot.
   * Signed-in users only.
   * `GET /api/observe/snapshots/{key}` · requires any role.
   */
  readSnapshot(key: string, query?: Query): Promise<ObserveSnapshotData>;
  /**
   * Delete a snapshot.
   * Its creator or an administrator.
   * `DELETE /api/observe/snapshots/{id}` · requires any role.
   */
  deleteSnapshot(id: string): Promise<OK>;
  /**
   * List scheduled reports.
   * Your reports (all for administrators); dashboard= narrows them.
   * `GET /api/observe/reports` · requires any role.
   */
  listScheduledReports(query?: Query): Promise<ObserveReport[]>;
  /**
   * Create a scheduled report.
   * A link to a snapshot of the dashboard and CSV of chosen panels, sent to Alerters on a schedule (hourly, daily HH:MM or weekly DAY HH:MM, UTC). The report runs with your access.
   * `POST /api/observe/reports` · requires any role.
   */
  createScheduledReport(body: ObserveReport): Promise<ID>;
  /**
   * Update a scheduled report.
   * Current version required.
   * `PUT /api/observe/reports/{id}` · requires any role.
   */
  updateScheduledReport(id: string, body: ObserveReport): Promise<ID>;
  /**
   * Delete a scheduled report.
   * Its creator or an administrator.
   * `DELETE /api/observe/reports/{id}` · requires any role.
   */
  deleteScheduledReport(id: string): Promise<OK>;
  /**
   * Run a report now.
   * Returns the snapshot link.
   * `POST /api/observe/reports/{id}/run` · requires any role.
   */
  runReportNow(id: string): Promise<URL>;
  /**
   * Start a migration from Grafana.
   * Reads folders, dashboards, data sources (without secrets), library panels, alert rules, contact points, policies and mute timings with a Grafana service account token, through the outbound guard. Needs a recent step-up sign-in.
   * `POST /api/observe/migrations/grafana` · requires administrator.
   */
  startMigrationFromGrafana(body: ObserveMigrationInput): Promise<Job>;
  /**
   * Read a migration.
   * Its state, plan and report.
   * `GET /api/observe/migrations/{id}` · requires administrator.
   */
  readMigration(id: string, query?: Query): Promise<ObserveMigration>;
  /**
   * Apply a migration.
   * Imports the chosen dashboards with data source mapping and maps contact points to Alerters; lists what was not migrated. Needs a recent step-up sign-in.
   * `POST /api/observe/migrations/{id}/apply` · requires administrator.
   */
  applyMigration(id: string, body: ObserveMigrationApply): Promise<ObserveAny>;
  /**
   * Fetch a dashboard from grafana.com.
   * When grafana.com fetching is on: the dashboard JSON (revision= or the latest), its title and inputs.
   * `GET /api/observe/grafana-com/{id}` · requires any role.
   */
  fetchDashboardFromGrafanaCom(id: string, query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible instant query.
   * For Grafana and other Prometheus clients during migration; results are cut to the caller's servers.
   * `GET /api/prom/api/v1/query` · requires any role.
   */
  prometheusCompatibleInstantQuery(query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible instant query (form).
   * As the GET form.
   * `POST /api/prom/api/v1/query` · requires any role.
   */
  prometheusCompatibleInstantQueryForm(): Promise<ObserveAny>;
  /**
   * Prometheus-compatible range query.
   * start, end and step as Prometheus takes them.
   * `GET /api/prom/api/v1/query_range` · requires any role.
   */
  prometheusCompatibleRangeQuery(query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible range query (form).
   * As the GET form.
   * `POST /api/prom/api/v1/query_range` · requires any role.
   */
  prometheusCompatibleRangeQueryForm(): Promise<ObserveAny>;
  /**
   * Prometheus-compatible exemplar query.
   * query, start and end as Prometheus takes them: the exemplars of the query's series selectors, within the caller's environments.
   * `GET /api/prom/api/v1/query_exemplars` · requires any role.
   */
  prometheusCompatibleExemplarQuery(query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible exemplar query (form).
   * As the GET form.
   * `POST /api/prom/api/v1/query_exemplars` · requires any role.
   */
  prometheusCompatibleExemplarQueryForm(): Promise<ObserveAny>;
  /**
   * Prometheus-compatible series.
   * match[] selectors.
   * `GET /api/prom/api/v1/series` · requires any role.
   */
  prometheusCompatibleSeries(query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible series (form).
   * As the GET form.
   * `POST /api/prom/api/v1/series` · requires any role.
   */
  prometheusCompatibleSeriesForm(): Promise<ObserveAny>;
  /**
   * Prometheus-compatible label names.
   * Label names of the caller's series.
   * `GET /api/prom/api/v1/labels` · requires any role.
   */
  prometheusCompatibleLabelNames(query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible label names (form).
   * As the GET form.
   * `POST /api/prom/api/v1/labels` · requires any role.
   */
  prometheusCompatibleLabelNamesForm(): Promise<ObserveAny>;
  /**
   * Prometheus-compatible label values.
   * Values of one label in the caller's series.
   * `GET /api/prom/api/v1/label/{name}/values` · requires any role.
   */
  prometheusCompatibleLabelValues(name: string, query?: Query): Promise<ObserveAny>;
  /**
   * Prometheus-compatible build information.
   * For clients that check the server's version.
   * `GET /api/prom/api/v1/status/buildinfo` · requires any role.
   */
  prometheusCompatibleBuildInformation(query?: Query): Promise<ObserveAny>;
  /**
   * Loki-compatible range query.
   * LogQL over WeManageIt's logs, cut to the caller's servers; needs the logs permission.
   * `GET /api/loki/loki/api/v1/query_range` · requires any role.
   */
  lokiCompatibleRangeQuery(query?: Query): Promise<ObserveAny>;
  /**
   * Loki-compatible instant query.
   * As the range query, at one time.
   * `GET /api/loki/loki/api/v1/query` · requires any role.
   */
  lokiCompatibleInstantQuery(query?: Query): Promise<ObserveAny>;
  /**
   * Loki-compatible label names.
   * Label names of the caller's log streams.
   * `GET /api/loki/loki/api/v1/labels` · requires any role.
   */
  lokiCompatibleLabelNames(query?: Query): Promise<ObserveAny>;
  /**
   * Loki-compatible label values.
   * Values of one label in the caller's log streams.
   * `GET /api/loki/loki/api/v1/label/{name}/values` · requires any role.
   */
  lokiCompatibleLabelValues(name: string, query?: Query): Promise<ObserveAny>;
  /**
   * List your web view boards.
   * The caller's own boards, in their order, with their pages. Boards are private: nobody else, administrators included, sees them. blocked on a page says why the current embed policy no longer allows its address; it stays on the board.
   * `GET /api/web-views/boards` · requires any role.
   */
  listYourWebViewBoards(query?: Query): Promise<WebViewBoard[]>;
  /**
   * Create a web view board.
   * name (up to 60 characters), layout grid or tabs, and up to 48 items. Each item has its own id, an http(s) url without credentials that the embed policy allows, an optional title and icon (a data: URI image of up to 48 KiB), w (2–12 columns, default 6), h (3–20 rows, default 8), sandbox standard or isolated, zoom 50–100 and refresh 0 or 30–86400 seconds. Pages on WeManageIt's own address always run isolated. Up to 50 boards each.
   * `POST /api/web-views/boards` · requires any role.
   */
  createWebViewBoard(body: WebViewBoardInput): Promise<IDVersion>;
  /**
   * Read a web view board.
   * Only the board's owner; others receive 404.
   * `GET /api/web-views/boards/{id}` · requires any role.
   */
  readWebViewBoard(id: string, query?: Query): Promise<WebViewBoard>;
  /**
   * Update a web view board.
   * Replaces the name, layout and items. Current version required; 409 when the board changed elsewhere. Addresses already on the board are kept even when the embed policy has since tightened; new or changed ones must pass it.
   * `PUT /api/web-views/boards/{id}` · requires any role.
   */
  updateWebViewBoard(id: string, body: WebViewBoardInput): Promise<IDVersion>;
  /**
   * Delete a web view board.
   * Only the board's owner.
   * `DELETE /api/web-views/boards/{id}` · requires any role.
   */
  deleteWebViewBoard(id: string): Promise<OK>;
  /**
   * Reorder your web view boards.
   * ids lists the caller's boards in their new order.
   * `PUT /api/web-views/board-order` · requires any role.
   */
  reorderYourWebViewBoards(body: WebViewBoardOrder): Promise<OK>;
  /**
   * Check a page for embedding.
   * Core fetches url (following up to 3 redirects) and reports whether it answers, whether its Content-Security-Policy frame-ancestors or X-Frame-Options let origin (the browser's WeManageIt address) frame it, and its title and icon as a data: URI. Core never connects to loopback, link-local or cloud metadata addresses. The browser's network can differ from Core's, so the result is advice. 403 when the embed policy refuses the address; 429 after 30 checks a minute. With checks turned off in the policy, framing is unknown.
   * `POST /api/web-views/probe` · requires any role.
   */
  checkPageForEmbedding(body: WebViewProbeInput): Promise<WebViewProbe>;
  /**
   * Read the embed policy.
   * anyUrlRole is the lowest role that may embed any address; others may embed the allowedHosts (example.com or *.example.com), the servers' own addresses and WeManageIt's. allowHttp allows plain http:// addresses. probe lets Core check pages.
   * `GET /api/web-views/settings` · requires any role.
   */
  readEmbedPolicy(query?: Query): Promise<WebViewSettings>;
  /**
   * Update the embed policy.
   * anyUrlRole viewer, operator or admin; up to 100 allowedHosts; allowHttp; probe. Current version required; 409 when it changed. Pages already on boards stay, shown as blocked when the policy no longer allows them.
   * `PUT /api/web-views/settings` · requires administrator.
   */
  updateEmbedPolicy(body: WebViewSettings): Promise<WebViewSettings>;
  /**
   * Read the Status overview.
   * Monitor counts by status, monitors that are down or pending and certificates expiring within the warning days, uptime over 24 hours across active monitors, maintenance windows on now or within 7 days, and the scheduler's state (checks run, and checks skipped because the previous one was still running).
   * `GET /api/uptime/overview` · requires any role.
   */
  readStatusOverview(query?: Query): Promise<UptimeOverview>;
  /**
   * List monitor types.
   * Every monitor type this Core can check; agentOnly types run on an agent with -uptime.
   * `GET /api/uptime/types` · requires any role.
   */
  listMonitorTypes(query?: Query): Promise<UptimeType[]>;
  /**
   * List uptime monitors.
   * Filters: type, parent (a group's ID), tag (a tag ID), state (up, down, pending, maintenance, paused, unknown) and q (name, URL or host). recent=1 adds each monitor's last 40 beats. Secret settings are never returned; secrets names those that are stored. In resource mode, only monitors the caller may read.
   * `GET /api/uptime/monitors` · requires any role.
   */
  listUptimeMonitors(query?: Query): Promise<UptimeMonitor[]>;
  /**
   * Create an uptime monitor.
   * name (up to 150 characters), type (see /api/uptime/types), spec (the type's settings, with Uptime Kuma's field names), intervalSeconds 20–86400 (push up to 30 days; default 60), retryIntervalSeconds, maxRetries 0–100, resendEvery 0–10000 down checks, parentId (a group), resource (the WeManageIt container, stack, server, Kubernetes workload or Swarm service for those types), proxyId, tags ({id, value}), alerters, certExpiry and domainExpiry. A push monitor's pushToken is returned once.
   * `POST /api/uptime/monitors` · requires administrator.
   */
  createUptimeMonitor(body: UptimeMonitorInput): Promise<UptimeMonitor>;
  /**
   * Change several monitors.
   * action pause or resume (operators) or delete (administrators) for 1–1000 ids, in one transaction.
   * `POST /api/uptime/monitors/bulk` · requires operator or administrator.
   */
  changeSeveralMonitors(body: UptimeBulk): Promise<OK>;
  /**
   * Read an uptime monitor.
   * With its state, uptime over 24 hours, 30 days and a year, and its last 100 beats.
   * `GET /api/uptime/monitors/{id}` · requires any role.
   */
  readUptimeMonitor(id: string, query?: Query): Promise<UptimeMonitor>;
  /**
   * Update an uptime monitor.
   * Replaces the monitor, tags included. Secret settings left out keep their stored value; clearSecrets names those to remove. Current version required; 409 when it changed. Needs write on the monitor.
   * `PUT /api/uptime/monitors/{id}` · requires administrator.
   */
  updateUptimeMonitor(id: string, body: UptimeMonitorInput): Promise<UptimeMonitor>;
  /**
   * Delete an uptime monitor.
   * With its history. A deleted group's monitors move to its parent. Needs write on the monitor.
   * `DELETE /api/uptime/monitors/{id}` · requires administrator.
   */
  deleteUptimeMonitor(id: string): Promise<OK>;
  /**
   * Act on an uptime monitor.
   * pause, resume, check (now) and status (manual monitors: {status: up, down or maintenance, message}) need execute on the monitor; clone (a paused copy) and push-token (a new push token, returned once) need write.
   * `POST /api/uptime/monitors/{id}/{action}` · requires operator or administrator.
   */
  actOnUptimeMonitor(id: string, action: string, body: UptimeStatusInput): Promise<UptimeMonitor>;
  /**
   * List a monitor's beats.
   * Newest first over the last hours (1–24, default 1), at most 5000. status 0 down, 1 up, 2 pending, 3 maintenance.
   * `GET /api/uptime/monitors/{id}/beats` · requires any role.
   */
  listMonitorSBeats(id: string, query?: Query): Promise<UptimeBeat[]>;
  /**
   * Read a monitor's history.
   * range 1h, 6h, 24h (default), 7d, 30d or 1y: about 300 buckets of up, down and maintenance counts with average, minimum and maximum response times, and the range's uptime. Pending counts as up; maintenance is left out of uptime.
   * `GET /api/uptime/monitors/{id}/stats` · requires any role.
   */
  readMonitorSHistory(id: string, query?: Query): Promise<UptimeHistory>;
  /**
   * List a monitor's events.
   * Important beats (status changes), newest first, 100 at a time; before (an RFC 3339 time) pages back.
   * `GET /api/uptime/monitors/{id}/events` · requires any role.
   */
  listMonitorSEvents(id: string, query?: Query): Promise<UptimeBeat[]>;
  /**
   * Clear a monitor's history.
   * what=events deletes the events only; what=stats also deletes the uptime statistics; otherwise every beat.
   * `DELETE /api/uptime/monitors/{id}/beats` · requires administrator.
   */
  clearMonitorSHistory(id: string): Promise<OK>;
  /**
   * Read the last saved response.
   * The start of the last response body, kept when the monitor saves responses (sealed at rest). Needs write on the monitor.
   * `GET /api/uptime/monitors/{id}/response` · requires administrator.
   */
  readLastSavedResponse(id: string, query?: Query): Promise<UptimeResponse>;
  /**
   * Read a monitor's vantage points.
   * How the monitor is checked now (where: core, agents or core+agents; quorum), each vantage point's latest result (Core, and every agent that checked it in the last 7 days) with whether it is assigned, online and fresh (within 2 × interval + 30 s), and the latest decision: the agreement recorded with the last beat vantage points decided.
   * `GET /api/uptime/monitors/{id}/vantage` · requires any role.
   */
  readMonitorSVantagePoints(id: string, query?: Query): Promise<UptimeMonitorVantage>;
  /**
   * Read the last screenshot.
   * The real-browser monitor's last JPEG screenshot.
   * `GET /api/uptime/monitors/{id}/screenshot` · requires any role.
   */
  readLastScreenshot(id: string, query?: Query): Promise<UptimeScreenshot>;
  /**
   * List uptime tags.
   * With how many monitors carry each.
   * `GET /api/uptime/tags` · requires any role.
   */
  listUptimeTags(query?: Query): Promise<UptimeTag[]>;
  /**
   * Create an uptime tag.
   * name (up to 60 characters, unique) and color (#rrggbb).
   * `POST /api/uptime/tags` · requires administrator.
   */
  createUptimeTag(body: UptimeTag): Promise<UptimeTag>;
  /**
   * Update an uptime tag.
   * `PUT /api/uptime/tags/{id}` · requires administrator.
   */
  updateUptimeTag(id: string, body: UptimeTag): Promise<UptimeTag>;
  /**
   * Delete an uptime tag.
   * Removes it from every monitor.
   * `DELETE /api/uptime/tags/{id}` · requires administrator.
   */
  deleteUptimeTag(id: string): Promise<OK>;
  /**
   * List uptime proxies.
   * Passwords are never returned; hasPassword says whether one is stored.
   * `GET /api/uptime/proxies` · requires any role.
   */
  listUptimeProxies(query?: Query): Promise<UptimeProxy[]>;
  /**
   * Create an uptime proxy.
   * protocol http, https, socks4, socks5 or socks5h; host; port; optional username and password (sealed). default makes it the choice for new HTTP monitors; applyToAll sets it on every HTTP, keyword and JSON query monitor.
   * `POST /api/uptime/proxies` · requires administrator.
   */
  createUptimeProxy(body: UptimeProxy): Promise<UptimeProxyID>;
  /**
   * Update an uptime proxy.
   * An empty password keeps the stored one. Current version required; 409 when it changed.
   * `PUT /api/uptime/proxies/{id}` · requires administrator.
   */
  updateUptimeProxy(id: string, body: UptimeProxy): Promise<UptimeProxyID>;
  /**
   * Delete an uptime proxy.
   * Monitors using it connect directly.
   * `DELETE /api/uptime/proxies/{id}` · requires administrator.
   */
  deleteUptimeProxy(id: string): Promise<OK>;
  /**
   * List maintenance windows.
   * Each window, whether it is on now, and its current or next occurrence.
   * `GET /api/uptime/maintenance` · requires any role.
   */
  listMaintenanceWindows(query?: Query): Promise<UptimeWindowStatus[]>;
  /**
   * Create a maintenance window.
   * strategy manual (on while active), single (starts to ends), recurring-interval (every intervalDays from starts), recurring-weekday (weekdays 0–6, Sunday first), recurring-day-of-month (daysOfMonth 1–31, -1 for the last day) or cron (5 fields, lasting durationMinutes). Recurring windows run from startTime to endTime (HH:MM, crossing midnight when the end is earlier) in timezone (IANA), between the optional starts and ends dates. monitorIds are silenced, with a group's monitors: their beats are maintenance and nothing is notified.
   * `POST /api/uptime/maintenance` · requires operator or administrator.
   */
  createMaintenanceWindow(body: UptimeWindow): Promise<UptimeWindow>;
  /**
   * Update a maintenance window.
   * Current version required; 409 when it changed.
   * `PUT /api/uptime/maintenance/{id}` · requires operator or administrator.
   */
  updateMaintenanceWindow(id: string, body: UptimeWindow): Promise<UptimeWindow>;
  /**
   * Delete a maintenance window.
   * `DELETE /api/uptime/maintenance/{id}` · requires operator or administrator.
   */
  deleteMaintenanceWindow(id: string): Promise<OK>;
  /**
   * Add an Alerter to every monitor.
   * Uptime Kuma's apply on all existing monitors: the Alerter is added to every monitor that does not have it; monitors returns how many changed.
   * `POST /api/uptime/alerters/{id}/apply` · requires administrator.
   */
  addAlerterToEveryMonitor(id: string): Promise<UptimeApplied>;
  /**
   * Read uptime metrics for Prometheus.
   * Prometheus text format with Uptime Kuma's metric names: monitor_status (0 down, 1 up, 2 pending, 3 maintenance), monitor_response_time (ms), monitor_cert_days_remaining and monitor_cert_is_valid, labelled with monitor_id, monitor_name, monitor_type, monitor_url (without credentials, query string or fragment), monitor_hostname and monitor_port. Paused monitors are left out. Scrape with an API key as a bearer token.
   * `GET /api/uptime/metrics` · requires any role.
   */
  readUptimeMetricsForPrometheus(query?: Query): Promise<UptimeMetrics>;
  /**
   * List status pages.
   * Every page without its groups and files; in resource mode, the pages the caller may read.
   * `GET /api/uptime/pages` · requires any role.
   */
  listStatusPages(query?: Query): Promise<StatusPage[]>;
  /**
   * Create a status page.
   * title (up to 150 characters), name (internal, unique; defaults to the title), slug (the address /status/<slug>: 1–64 lower-case letters, digits and dashes, unique), description and footer (Markdown), logo (one of the page's images), theme auto, dark or light, published, options (showTags, showPoweredBy, showCertExpiry, refreshSeconds 0 or 20–86400, noindex, externalImages, incidentDays 1–365, embed, showDetails (show checks' own messages instead of generic words), analytics {provider google, umami, plausible or matomo, id, url, integrity: the script's SRI hash, required for a self-hosted server}), css (sanitized on save; up to 256 KiB) and groups of monitors ({id, name, monitors: [{monitorId, displayName, showUrl}]}).
   * `POST /api/uptime/pages` · requires administrator.
   */
  createStatusPage(body: StatusPageInput): Promise<StatusPage>;
  /**
   * Read a status page.
   * With its groups and files.
   * `GET /api/uptime/pages/{id}` · requires any role.
   */
  readStatusPage(id: string, query?: Query): Promise<StatusPage>;
  /**
   * Update a status page.
   * Replaces the page, groups included. Current version required; 409 when it changed. Needs write on the page.
   * `PUT /api/uptime/pages/{id}` · requires administrator.
   */
  updateStatusPage(id: string, body: StatusPageInput): Promise<StatusPage>;
  /**
   * Delete a status page.
   * With its files. Needs write on the page.
   * `DELETE /api/uptime/pages/{id}` · requires administrator.
   */
  deleteStatusPage(id: string): Promise<OK>;
  /**
   * Upload a status page file.
   * name and data (base64, up to 1 MiB): PNG, JPEG, GIF, WebP, ICO, SVG without scripts or external links, WOFF or WOFF2, recognised by their bytes; up to 50 per page. CSS refers to them as assets/<id>.
   * `POST /api/uptime/pages/{id}/assets` · requires administrator.
   */
  uploadStatusPageFile(id: string, body: StatusPageAssetInput): Promise<StatusPageAsset>;
  /**
   * Delete a status page file.
   * A logo that was this file is cleared.
   * `DELETE /api/uptime/pages/{id}/assets/{asset}` · requires administrator.
   */
  deleteStatusPageFile(id: string, asset: string): Promise<OK>;
  /**
   * List a status page's domains.
   * The page's custom domains and its base domain name (auto), each with its state (pending until the routing proof and the DNS or TXT ownership proof succeed, verified, or failed when a verified domain stops answering), certificate mode (tls acme, internal or proxy), token, the last check (what the system resolver, 1.1.1.1 and 8.8.8.8 see, whether that points at this Core or Cloudflare's proxy, the routing proof, the optional TXT record and advice in plain words) and, once verified, the certificate's state.
   * `GET /api/uptime/pages/{id}/domains` · requires any role.
   */
  listStatusPageSDomains(id: string, query?: Query): Promise<StatusDomain[]>;
  /**
   * Add a status page domain.
   * hostname (a DNS name with at least one dot, IDNA allowed; no wildcards, IP addresses or Core's own names; one page per name), tls (acme, default for public names; internal, default otherwise; or proxy) and sameSite (true to allow a name under Core's own registrable domain, otherwise refused). Up to 100 per page. The page is served on the name once GET http://<hostname>/.well-known/wemanageit-status/<token> reaches this Core and the name is shown to be yours (DNS pointing at the domain targets, or a TXT record _wemanageit-status.<hostname> holding the token): run a check, or wait for the next (every 10 minutes while pending, daily once verified). Needs write on the page.
   * `POST /api/uptime/pages/{id}/domains` · requires administrator.
   */
  addStatusPageDomain(id: string, body: StatusDomainInput): Promise<StatusDomain>;
  /**
   * Change a status page domain.
   * tls acme, internal or proxy. Base domain names take their mode from the Status Settings page. domain is the domain's ID or name.
   * `PUT /api/uptime/pages/{id}/domains/{domain}` · requires administrator.
   */
  changeStatusPageDomain(id: string, domain: string, body: StatusDomainTLS): Promise<StatusDomain>;
  /**
   * Remove a status page domain.
   * The name stops serving the page at once and its certificate is no longer requested. Base domain names are removed by clearing the base domain or unpublishing the page.
   * `DELETE /api/uptime/pages/{id}/domains/{domain}` · requires administrator.
   */
  removeStatusPageDomain(id: string, domain: string): Promise<OK>;
  /**
   * Check a status page domain.
   * Checks DNS, the routing proof and the TXT record now and returns the domain. Only the routing proof verifies a domain.
   * `POST /api/uptime/pages/{id}/domains/{domain}/check` · requires administrator.
   */
  checkStatusPageDomain(id: string, domain: string): Promise<StatusDomain>;
  /**
   * Read a status page's design.
   * published (the live template and CSS with its version, starter theme, author and time; null when the page uses the built-in layout and has no CSS), draft (or null), the starter designs (id, name, description, template, css) and the editor's reference: every slot with its attributes and allowed values, the class names Core's markup carries and the CSS custom properties the base theme reads. Needs write on the page.
   * `GET /api/uptime/pages/{id}/design` · requires administrator.
   */
  readStatusPageSDesign(id: string, query?: Query): Promise<StatusDesign>;
  /**
   * Save a status page's design draft.
   * template (HTML with wmi-* slots, up to 128 KiB), css (up to 256 KiB) and theme (the starter it began from, or empty; a label only). The template is sanitized on save; the CSS is kept as written until it is clean. Answers the draft and findings ({kind removed-element, removed-attribute, removed-url, css, slot or limit, message, line, column}). 400 with error and findings only when the template cannot be read at all (too large, not UTF-8). Not live until published.
   * `PUT /api/uptime/pages/{id}/design/draft` · requires administrator.
   */
  saveStatusPageSDesignDraft(id: string, body: StatusDesignInput): Promise<StatusDesignDraft>;
  /**
   * Discard a status page's design draft.
   * The published design stays.
   * `DELETE /api/uptime/pages/{id}/design/draft` · requires administrator.
   */
  discardStatusPageSDesignDraft(id: string): Promise<OK>;
  /**
   * Publish a status page's design draft.
   * expectedDraftUpdatedAt is the draft's updatedAt the editor saw; 409 when the draft changed or is gone. The draft becomes a new version and the page's live template and CSS; the draft is cleared and the public page shows it at once. 400 with error and findings when the CSS is not clean. An empty template publishes the built-in layout.
   * `POST /api/uptime/pages/{id}/design/publish` · requires administrator.
   */
  publishStatusPageSDesignDraft(id: string, body: StatusDesignPublishInput): Promise<StatusDesignPublished>;
  /**
   * List a status page's design versions.
   * Published versions, newest first, up to 100: version, author, createdAt and theme.
   * `GET /api/uptime/pages/{id}/design/versions` · requires administrator.
   */
  listStatusPageSDesignVersions(id: string, query?: Query): Promise<StatusDesignVersion[]>;
  /**
   * Restore a status page design version.
   * Loads the version into the draft (replacing any draft) with its findings; it is not live until published.
   * `POST /api/uptime/pages/{id}/design/versions/{version}/restore` · requires administrator.
   */
  restoreStatusPageDesignVersion(id: string, version: string): Promise<StatusDesignDraft>;
  /**
   * Preview a status page design.
   * html is the full page document as the public page would render it with this template and CSS and the page's live data (files as /status/<slug>/assets/<id>), for an <iframe sandbox srcdoc>; findings as for a draft. Saves nothing. Up to 20 previews per user in 10 seconds (429 beyond).
   * `POST /api/uptime/pages/{id}/design/preview` · requires administrator.
   */
  previewStatusPageDesign(id: string, body: StatusDesignInput): Promise<StatusDesignPreview>;
  /**
   * List incidents.
   * Open incidents first, then those resolved within days (default 90), with their updates newest first; page limits them to one status page.
   * `GET /api/uptime/incidents` · requires any role.
   */
  listIncidents(query?: Query): Promise<UptimeIncident[]>;
  /**
   * Open an incident.
   * title, style (info, warning, danger, primary, light, dark), state (investigating, identified, monitoring, resolved), pinned (default true), pageIds, monitorIds and body, the first update in Markdown.
   * `POST /api/uptime/incidents` · requires operator or administrator.
   */
  openIncident(body: UptimeIncidentInput): Promise<UptimeIncident>;
  /**
   * Update an incident.
   * Replaces its title, style, state, pinning, pages and monitors; body adds an update (a state change without one records "Marked <state>."). resolved closes it. Current version required.
   * `PUT /api/uptime/incidents/{id}` · requires operator or administrator.
   */
  updateIncident(id: string, body: UptimeIncidentInput): Promise<UptimeIncident>;
  /**
   * Delete an incident.
   * With its updates.
   * `DELETE /api/uptime/incidents/{id}` · requires operator or administrator.
   */
  deleteIncident(id: string): Promise<OK>;
  /**
   * List Docker socket hosts.
   * Docker hosts outside WeManageIt, read through a read-only socket proxy, with the last Test connection result. Certificates, keys and CAs are never returned; hasCertificate, hasKey and hasCa say which are stored. plain is true for tcp:// to a public address.
   * `GET /api/uptime/docker-hosts` · requires administrator.
   */
  listDockerSocketHosts(query?: Query): Promise<UptimeDockerHost[]>;
  /**
   * Add a Docker socket host.
   * name; url tcp://host:port or https://host:port (no path); for https, an optional client certificate and key (PEM, together) and CA (PEM), sealed. Core only sends GET to /_ping, /version, /info, /containers/json and /containers/{id}/json on these hosts.
   * `POST /api/uptime/docker-hosts` · requires administrator.
   */
  addDockerSocketHost(body: UptimeDockerHost): Promise<UptimeDockerHost>;
  /**
   * Update a Docker socket host.
   * An empty certificate, key or CA keeps the stored one; clear lists those to remove (certificate, key, ca). Changing the address drops the last test result. Current version required; 409 when it changed.
   * `PUT /api/uptime/docker-hosts/{id}` · requires administrator.
   */
  updateDockerSocketHost(id: string, body: UptimeDockerHost): Promise<UptimeDockerHost>;
  /**
   * Delete a Docker socket host.
   * 409 while container monitors read it.
   * `DELETE /api/uptime/docker-hosts/{id}` · requires administrator.
   */
  deleteDockerSocketHost(id: string): Promise<OK>;
  /**
   * Test a Docker socket host.
   * Checks /_ping and /version (API 1.41–1.47; outside is a warning), lists containers, then confirms the proxy refuses GET /secrets, GET /images/json and POST /containers/wmi-probe-does-not-exist/start (a 404 there means the proxy lets writes through), and flags plain tcp:// to a public address. Each step has a state (good, warning, bad or skipped) and a message; the result is stored on the host.
   * `POST /api/uptime/docker-hosts/{id}/test` · requires administrator.
   */
  testDockerSocketHost(id: string): Promise<UptimeDockerCheck>;
  /**
   * List a Docker socket host's containers.
   * Every container, stopped ones included, for the container monitor picker. 502 when the proxy does not answer.
   * `GET /api/uptime/docker-hosts/{id}/containers` · requires administrator.
   */
  listDockerSocketHostSContainers(id: string, query?: Query): Promise<UptimeDockerContainer[]>;
  /**
   * Read Status settings.
   * `GET /api/uptime/settings` · requires any role.
   */
  readStatusSettings(query?: Query): Promise<UptimeSettings>;
  /**
   * Read the vantage points.
   * Core's network (canaries, Core's checks failing while agents report up in the last minute, degraded mode), every agent that runs uptime checks (-uptime) with its state (fresh, stale, offline or revoked), plan versions, results and the monitors it checks, the watchers, and the defaults for monitors left at the default vantage.
   * `GET /api/uptime/vantage` · requires any role.
   */
  readVantagePoints(query?: Query): Promise<UptimeVantagePoints>;
  /**
   * Update the vantage defaults.
   * Monitors left at the default vantage are checked by any `any` (1–10) of the uptime agents, with tag when set, agreeing by quorum (all, majority or any). Agents' plans are rebuilt. Audited.
   * `PUT /api/uptime/vantage` · requires administrator.
   */
  updateVantageDefaults(body: UptimeVantageDefaults): Promise<UptimeVantageDefaults>;
  /**
   * List the Core-down watchers.
   * Watchers in priority order with the Alerters they may send through, and the Alerter kinds watchers may use.
   * `GET /api/uptime/watchers` · requires any role.
   */
  listCoreDownWatchers(query?: Query): Promise<UptimeWatchers>;
  /**
   * Replace the Core-down watchers.
   * Up to 3 agents that run uptime checks, in priority order, each with 1–10 enabled Alerters of plain HTTPS kinds (webhook, template webhook, ntfy, Gotify, Slack, Discord, Telegram, Teams, Google Chat, Matrix, Pushover, PagerDuty, Opsgenie). Their destinations are added, sealed, to the watchers' plans. An empty list removes every watcher. Only trusted uptime vantage points can be watchers. Audited.
   * `PUT /api/uptime/watchers` · requires administrator.
   */
  replaceCoreDownWatchers(body: UptimeWatchersInput): Promise<UptimeWatchers>;
  /**
   * Approve or trust an uptime vantage point.
   * Agents become vantage points only when approved here (or by their install key): enabled gives the server a check plan and counts its results; trusted also sends it monitors' credentials and lets it be a watcher. Disabling drops its trust and its watcher role. Agents' plans are rebuilt. Audited.
   * `PUT /api/uptime/vantage/agents/{id}` · requires administrator.
   */
  approveOrTrustUptimeVantagePoint(id: string, body: UptimeVantageAgentSettings): Promise<UptimeVantageAgentSettings>;
  /**
   * Dismiss an uptime vantage request.
   * Forgets that a server's agent posted uptime results without approval; it is listed again if it posts again. Audited.
   * `DELETE /api/uptime/vantage/requests/{id}` · requires administrator.
   */
  dismissUptimeVantageRequest(id: string): Promise<OK>;
  /**
   * Update Status settings.
   * canaries (up to 10: gateway, public, host:port over TCP or an http(s) URL; omitted keeps them) are what Core checks every 30 seconds to tell its own network trouble from services'. retentionDays 1–365 for raw beats (statistics are kept 26 hours by minute, 92 days by hour and 5 years by day); certDays (1–365, up to 10) before a certificate expires to warn; concurrency 8–4096 checks at once (applies when the scheduler restarts); chromium, an absolute path for real-browser checks; baseDomain (every published page is also served at <slug>.<baseDomain>, verified like any domain; empty for none) with baseTls (acme, internal or proxy); domainTargets (up to 10 IP addresses or host names status domains should point at; empty uses the public URL's host). Current version required.
   * `PUT /api/uptime/settings` · requires administrator.
   */
  updateStatusSettings(body: UptimeSettings): Promise<UptimeSettings>;
  /**
   * List Uptime Kuma imports.
   * The last 100 reads of Uptime Kuma, newest first; applied counts items created or updated.
   * `GET /api/uptime/imports` · requires administrator.
   */
  listUptimeKumaImports(query?: Query): Promise<UptimeImportSummary[]>;
  /**
   * Read Uptime Kuma.
   * Reads Kuma once and saves what it found, sealed, with a plan. source backup: file, a Kuma 1.x backup's JSON (or WeManageIt's export). source live: address, username, password and token (the 2FA code) of Kuma 1.x or 2.x, over Socket.IO; Kuma 2.x's SQLite database is read this way. source mariadb: host, port, username, password, database and tls of Kuma 2.x's MariaDB, read-only. historyDays (1–365, live and mariadb) also reads heartbeats. Credentials are not stored. 400 says why Kuma could not be read (wrong password, a 2FA code is needed or was refused, unreachable).
   * `POST /api/uptime/imports` · requires administrator.
   */
  readUptimeKuma(body: UptimeKumaSource): Promise<UptimeImport>;
  /**
   * Read an Uptime Kuma import plan.
   * Every item (tags, proxies, notifications, monitors, maintenance, status pages, incidents, domains) with its status (new, exists by name, attention with reasons), planned action (create, update or skip), the allowed actions, notes and the last result; Kuma's Docker hosts with their environments. Secrets are never returned.
   * `GET /api/uptime/imports/{id}` · requires administrator.
   */
  readUptimeKumaImportPlan(id: string, query?: Query): Promise<UptimeImport>;
  /**
   * Map an Uptime Kuma import.
   * dockerHosts maps Kuma Docker host IDs to Docker environment IDs (empty leaves one unmapped; by default names are matched); appriseUrl is the Apprise API address for Kuma's Apprise notifications. Current version required.
   * `PUT /api/uptime/imports/{id}/mapping` · requires administrator.
   */
  mapUptimeKumaImport(id: string, body: UptimeImportMapping): Promise<UptimeImport>;
  /**
   * Apply an Uptime Kuma import.
   * Runs an uptime.import execution that creates or updates items in dependency order through the API as you, and records a result per item: created, updated, skipped, attention (with the reason) or failed. actions maps item keys to create, update or skip (others keep the planned action); history imports the heartbeats read with the import into the checks and statistics of monitors it creates; paused creates monitors paused. Applying again skips what now exists. Current version required.
   * `POST /api/uptime/imports/{id}/apply` · requires administrator.
   */
  applyUptimeKumaImport(id: string, body: UptimeImportApply): Promise<Job>;
  /**
   * Delete an Uptime Kuma import.
   * Removes what was read, with its secrets; imported items stay.
   * `DELETE /api/uptime/imports/{id}` · requires administrator.
   */
  deleteUptimeKumaImport(id: string): Promise<OK>;
  /**
   * Export monitors in Uptime Kuma's format.
   * An Uptime Kuma 1.x backup (Settings → Backup) of WeManageIt's monitors, Alerters as notifications, tags, proxies and Docker hosts. Secrets (passwords, headers, bodies, tokens, webhook addresses) are left out unless secrets=true. Push tokens are never included. Monitor types Kuma lacks are listed under wemanageit.skipped.
   * `GET /api/uptime/export` · requires administrator.
   */
  exportMonitorsInUptimeKumaSFormat(query?: Query): Promise<UptimeKumaBackup>;
  /**
   * Find a server's web interfaces.
   * Containers with a web interface: published TCP ports (at the server's address: the saved one, the endpoint's host, or WeManageIt's own host for a local socket; ports bound to loopback are left out, as are well-known database, mail and broker ports, and other ports are marked likely false), Traefik router Host rules, Caddy and Homepage labels, a wemanageit.web.url label and plugins' public Pangolin routes. Each link says whether the embed policy allows it. Published web ports are listed in unaddressed while the address is unknown. Kubernetes clusters are not searched. Needs read access to the server.
   * `GET /api/environments/{id}/web-apps` · requires any role.
   */
  findServerSWebInterfaces(id: string, query?: Query): Promise<WebViewDiscovery>;
  /**
   * Set a server's web address.
   * address is the host name or IP address browsers reach the server's published ports at, without a scheme or port; empty clears it. Needs write access to the server.
   * `PUT /api/environments/{id}/web-address` · requires administrator.
   */
  setServerSWebAddress(id: string, body: WebViewAddress): Promise<WebViewAddress>;
  /**
   * Replace website members.
   * members is the full list of userId and role (editor or publisher); username is ignored.
   * `PUT /api/websites/sites/{id}/members` · requires administrator.
   */
  replaceWebsiteMembers(id: string, body: WebsiteMembersInput): Promise<OK>;
  /**
   * Queue a checkout operation.
   * pull fetches the repository's branch or pinned commit in Core, sends it to the server and runs the on-clone script the first time or the on-pull script after. run runs command (or the saved command) in the checkout. remove deletes the checkout from the server. On a Builder, each pull or run takes a server, clones afresh (on-clone script), runs the command for run, then removes the directory; remove is refused. Scripts run as the agent's user.
   * `POST /api/checkouts/{id}/{action}` · requires administrator.
   */
  queueCheckoutOperation(id: string, action: string, body?: CheckoutRun): Promise<Job>;
  /**
   * List Builders.
   * Server pools with each server's running work and connection, and AWS Builders with their instances from the last 7 days. The AWS secret access key is never returned; hasSecret says whether one is saved.
   * `GET /api/builders` · requires administrator.
   */
  listBuilders(query?: Query): Promise<Builder[]>;
  /**
   * Create a Builder.
   * kind servers: environmentIds (1–50 Docker servers or engines) and slots (runs per server at once, 1–16); each run takes the least busy online server with a free slot and waits while all are busy. kind aws: aws.region, accessKeyId, secretAccessKey (write-only), imageId (an AMI; Docker is installed on first boot when missing), instanceType, optional subnetId, securityGroupIds, keyName and instanceProfile; spot with optional spotMaxPrice and onDemandFallback; maxInstances (1–50, default 2); coreUrl (https, default the public URL from Settings) and coreCa; agentImage; setup (a root shell script run before the agent, such as docker login); bootMinutes (2–60) and maxMinutes (10–1440, after which an instance shuts itself down). Each run launches one instance with a one-time onboarding key, waits for its agent, and terminates and forgets it afterwards. Audited.
   * `POST /api/builders` · requires administrator.
   */
  createBuilder(body: BuilderInput): Promise<IDVersion>;
  /**
   * Update a Builder.
   * Current version required. An empty secretAccessKey keeps the saved one.
   * `PUT /api/builders/{id}` · requires administrator.
   */
  updateBuilder(id: string, body: BuilderInput): Promise<IDVersion>;
  /**
   * Delete a Builder.
   * 409 while builds or checkouts use it, or its instances are not yet terminated.
   * `DELETE /api/builders/{id}` · requires administrator.
   */
  deleteBuilder(id: string): Promise<OK>;
  /**
   * Check a Builder.
   * For AWS, a dry-run launch with the saved settings, which AWS answers without starting anything; for server pools, how many servers can take work.
   * `POST /api/builders/{id}/check` · requires administrator.
   */
  checkBuilder(id: string): Promise<BuilderCheck>;
  /**
   * List image builds.
   * Builds with their source, settings, last commit, images and build number. Secret values are never returned; secretNames lists them.
   * `GET /api/builds` · requires administrator.
   */
  listImageBuilds(query?: Query): Promise<ImageBuild[]>;
  /**
   * Create an image build.
   * source git (repositoryId, optional branch and full commit overrides, context and dockerfile in the repository), inline (dockerfileContent) or host (an absolute context on a server running the agent, or on Core with the local socket). builder buildx or docker. Set environmentId, or builderId to build on a Builder (Git or inline sources, with push). tags may use {number}, {commit}, {branch} and {date}. push uses matching registry credentials. Saving does not build.
   * `POST /api/builds` · requires administrator.
   */
  createImageBuild(body: ImageBuildInput): Promise<IDVersion>;
  /**
   * Update an image build.
   * Current version required. An empty secret value keeps the saved one; omit a secret to remove it.
   * `PUT /api/builds/{id}` · requires administrator.
   */
  updateImageBuild(id: string, body: ImageBuildInput): Promise<IDVersion>;
  /**
   * Delete an image build.
   * Built images are left alone.
   * `DELETE /api/builds/{id}` · requires administrator.
   */
  deleteImageBuild(id: string): Promise<OK>;
  /**
   * Queue an image build.
   * 409 while the build is running. Cancel a running build by cancelling its execution. Builds on agent-managed servers need the agent started with -builds.
   * `POST /api/builds/{id}/run` · requires administrator.
   */
  queueImageBuild(id: string): Promise<Job>;
  /**
   * List Actions.
   * Scripts are omitted; includes each Action's latest run. workspace filters by workspace ID.
   * `GET /api/actions` · requires administrator.
   */
  listActions(query?: Query): Promise<ActionSummary[]>;
  /**
   * Read script isolation.
   * The sandbox Actions get when they choose none, whether every run must be sandboxed, and process: whether Core can run process sandboxes (available, or why not).
   * `GET /api/actions/isolation` · requires administrator.
   */
  readScriptIsolation(query?: Query): Promise<ScriptIsolation>;
  /**
   * Set script isolation.
   * default is a sandbox profile: mode process (bubblewrap namespaces around Deno on Core or a native run on a Linux worker, with Deno's permissions) or container (a container with no capabilities, no privilege escalation and the limits below, on a Docker server; Deno Actions then run in denoland/deno); network full, none or allowlist (hosts; Deno only); readPaths and writePaths on the host; memoryMb, cpus, pids; and for containers readOnlyRoot, runtime (such as runsc) and user. An Action's own settings.sandbox replaces the default. required refuses runs without a sandbox. SQL and SSH Actions are never sandboxed. Workers that predate sandboxes refuse sandboxed runs.
   * `PUT /api/actions/isolation` · requires administrator.
   */
  setScriptIsolation(body: ScriptIsolation): Promise<ScriptIsolation>;
  /**
   * Read the Actions runtime.
   * TypeScript declarations for the authenticated wmi client and the Deno version on Core (empty when unavailable).
   * `GET /api/actions/runtime` · requires administrator.
   */
  readActionsRuntime(query?: Query): Promise<ActionRuntime>;
  /**
   * Read the supported-language matrix.
   * For each runtime: where it runs, the pinned image or Deno version, whether anything can run it now (Deno on Core, a Docker server, or a live worker with the interpreter), input inference, the package ecosystem, shared modules, durable workflows, live workers reporting the interpreter, and the automated tests behind it. Conditional evidence runs only where the interpreter is configured for the test suite.
   * `GET /api/actions/languages` · requires administrator.
   */
  readSupportedLanguageMatrix(query?: Query): Promise<ActionLanguage[]>;
  /**
   * Create an Action.
   * TypeScript run with Deno. Script up to 256 KiB; default arguments up to 16 KiB. workspaceId places it (the default workspace when empty); names are unique per workspace.
   * `POST /api/actions` · requires administrator.
   */
  createAction(body: ActionInput): Promise<Action>;
  /**
   * Read an Action.
   * Scripts are encrypted at rest and may contain secrets.
   * `GET /api/actions/{id}` · requires administrator.
   */
  readAction(id: string, query?: Query): Promise<Action>;
  /**
   * Update an Action.
   * Current version required. The runtime cannot change (409); create a copy in another language.
   * `PUT /api/actions/{id}` · requires administrator.
   */
  updateAction(id: string, body: ActionInput): Promise<Action>;
  /**
   * Delete an Action.
   * Current version required. Moves it to its workspace's trash; run history remains in Executions.
   * `DELETE /api/actions/{id}` · requires administrator.
   */
  deleteAction(id: string, body: Version): Promise<OK>;
  /**
   * Run an Action.
   * Current version required. Supplied arguments override defaults and are checked against the inputs schema (400 lists what is wrong); secret inputs name Shared Configuration values, resolved when the run starts. The script is snapshotted; one run per Action at a time. Cancel with POST /api/jobs/{id}/cancel.
   * `POST /api/actions/{id}/run` · requires administrator.
   */
  runAction(id: string, body: ActionRun): Promise<Job>;
  /**
   * List Action runs.
   * Latest 50 runs, with whether each was a test run of the draft, the deployed version it used and whether it has a result; read output through GET /api/jobs/{id}.
   * `GET /api/actions/{id}/runs` · requires administrator.
   */
  listActionRuns(id: string, query?: Query): Promise<ActionRunSummary[]>;
  /**
   * Read an Action run's result.
   * What the script's main function returned, or wrote to WMI_RESULT, as JSON (up to 1 MiB); SQL returns its last result as {"table-row": [[columns], rows...]}. result is null when there is none.
   * `GET /api/actions/{id}/runs/{job}/result` · requires administrator.
   */
  readActionRunSResult(id: string, job: string, query?: Query): Promise<ActionRunResult>;
  /**
   * Read an Action's inputs from its script.
   * Reads main's parameters (TypeScript, Python, PHP, Ruby), a PowerShell param() block, Nushell def main, Bash "${1:-default}" variables or SQL -- $1 name (type) = default comments, and merges them into schema, keeping titles, descriptions, formats, pickers, defaults and required set by hand.
   * `POST /api/actions/infer` · requires administrator.
   */
  readActionSInputsFromItsScript(body: ActionInfer): Promise<ActionInferred>;
  /**
   * Read Windmill scripts for importing.
   * files are the contents of a wmill sync pull folder (paths relative to it) or single scripts. Each script's code is paired with its .script.yaml, its language mapped to a runtime and its schema to inputs; warnings list what to change, such as Windmill client calls. Nothing is saved: create each script with POST /api/actions. Flows, resources, variables and other files are listed as skipped with the reason.
   * `POST /api/actions/import/windmill` · requires administrator.
   */
  readWindmillScriptsForImporting(body: ActionWindmillImportInput): Promise<ActionWindmillImport>;
  /**
   * Save the draft.
   * The shared draft; runs keep using the deployed version. version is the deployed version the draft starts from.
   * `PUT /api/actions/{id}/draft` · requires administrator.
   */
  saveDraft(id: string, body: ActionInput): Promise<Action>;
  /**
   * Discard the draft.
   * `DELETE /api/actions/{id}/draft` · requires administrator.
   */
  discardDraft(id: string): Promise<OK>;
  /**
   * Deploy the draft.
   * Makes the draft the next version with a message and keeps it in the history. 409 when the deployed version is not version or not the one the draft started from.
   * `POST /api/actions/{id}/deploy` · requires administrator.
   */
  deployDraft(id: string, body: ActionDeploy): Promise<Action>;
  /**
   * Test the draft.
   * Runs the draft (or the deployed version when there is no draft) as a test run, with arguments checked against its inputs.
   * `POST /api/actions/{id}/test` · requires administrator.
   */
  testDraft(id: string, body: ActionRun): Promise<Job>;
  /**
   * List deployed versions.
   * Newest first, with messages; scripts are omitted.
   * `GET /api/actions/{id}/versions` · requires administrator.
   */
  listDeployedVersions(id: string, query?: Query): Promise<ActionVersion[]>;
  /**
   * Read a deployed version.
   * With its script, arguments and inputs, for comparison.
   * `GET /api/actions/{id}/versions/{version}` · requires administrator.
   */
  readDeployedVersion(id: string, version: string, query?: Query): Promise<ActionVersion>;
  /**
   * Run an Action and wait for its result.
   * Runs the deployed version and waits up to timeoutSeconds (default 60, at most 300). 200 with the result and output when it finished; 202 with the job while it still runs. For a durable workflow it waits for the whole run and returns workflowRunId.
   * `POST /api/actions/{id}/call` · requires administrator.
   */
  runActionAndWaitForItsResult(id: string, body: ActionCall): Promise<ActionCallResult>;
  /**
   * List apps.
   * Full-code apps, without their files; workspace filters.
   * `GET /api/apps` · requires administrator.
   */
  listApps(query?: Query): Promise<App[]>;
  /**
   * Create an app.
   * framework react, svelte or vanilla; path is where it is served (/apps/<path>), unique. Without files, it starts from the framework's template.
   * `POST /api/apps` · requires administrator.
   */
  createApp(body: AppInput): Promise<App>;
  /**
   * List resource types.
   * Workspace members. The built-in types and the workspace's own (workspaceId; the default workspace when absent). Fields with the password format are secret.
   * `GET /api/resource-types` · requires any role.
   */
  listResourceTypes(query?: Query): Promise<ResourceType[]>;
  /**
   * Create a resource type.
   * Workspace developers and admins. The schema is a JSON Schema object, the subset Action inputs use.
   * `POST /api/resource-types` · requires any role.
   */
  createResourceType(body: ResourceTypeInput): Promise<ResourceType>;
  /**
   * Update a resource type.
   * Workspace developers and admins. Current version required.
   * `PUT /api/resource-types/{id}` · requires any role.
   */
  updateResourceType(id: string, body: ResourceTypeInput): Promise<ResourceType>;
  /**
   * Delete a resource type.
   * Workspace developers and admins; only types no resource uses.
   * `DELETE /api/resource-types/{id}` · requires any role.
   */
  deleteResourceType(id: string): Promise<OK>;
  /**
   * List connection resources.
   * The resources of a workspace (workspaceId) the caller may read, optionally of one type. Secret fields are named in secrets; their values are never returned.
   * `GET /api/connection-resources` · requires any role.
   */
  listConnectionResources(query?: Query): Promise<ConnectionResource[]>;
  /**
   * Create a connection resource.
   * Workspace developers and admins. Values are checked against the type; secret fields are sealed with the workspace key. $res:name refers to another resource; $var:NAME to Shared Configuration, for administrators only.
   * `POST /api/connection-resources` · requires any role.
   */
  createConnectionResource(body: ConnectionResourceInput): Promise<ConnectionResource>;
  /**
   * Resolve a connection resource.
   * For running Actions, with their run token only (wmi.getResource): the resource's fields with secrets decrypted and references followed, as the run's user, who needs use access. The values are hidden in the run's output.
   * `GET /api/connection-resources/value` · requires any role.
   */
  resolveConnectionResource(query?: Query): Promise<ConnectionResourceValue>;
  /**
   * Read a connection resource.
   * Members who may read it. Secret values are never returned.
   * `GET /api/connection-resources/{id}` · requires any role.
   */
  readConnectionResource(id: string, query?: Query): Promise<ConnectionResource>;
  /**
   * Update a connection resource.
   * Members who may edit it. Secret fields left out keep their value; clear empties them. Current version required.
   * `PUT /api/connection-resources/{id}` · requires any role.
   */
  updateConnectionResource(id: string, body: ConnectionResourceInput): Promise<ConnectionResource>;
  /**
   * Delete a connection resource.
   * Members who may edit it. Moves it to the workspace's trash.
   * `DELETE /api/connection-resources/{id}` · requires any role.
   */
  deleteConnectionResource(id: string): Promise<OK>;
  /**
   * List pipelines.
   * Pipelines of a workspace (workspaceId) the caller may read.
   * `GET /api/pipelines` · requires any role.
   */
  listPipelines(query?: Query): Promise<Pipeline[]>;
  /**
   * Create a pipeline.
   * Workspace developers and admins. folderId is the folder whose SQL Actions are the models; automatic runs act as whoever saved the pipeline last.
   * `POST /api/pipelines` · requires any role.
   */
  createPipeline(body: PipelineInput): Promise<PipelineDetail>;
  /**
   * Read a pipeline.
   * Members who may read it. Its models in dependency order (annotations, reads, upstream, column lineage, freshness, latest rows and columns, built partitions), sources, scripts that are not valid models, and recent runs.
   * `GET /api/pipelines/{id}` · requires any role.
   */
  readPipeline(id: string, query?: Query): Promise<PipelineDetail>;
  /**
   * Update a pipeline.
   * Members who may edit it. Current version required.
   * `PUT /api/pipelines/{id}` · requires any role.
   */
  updatePipeline(id: string, body: PipelineInput): Promise<PipelineDetail>;
  /**
   * Delete a pipeline.
   * Members who may edit it. Moves it to the trash; its tables stay.
   * `DELETE /api/pipelines/{id}` · requires any role.
   */
  deletePipeline(id: string): Promise<OK>;
  /**
   * Run a pipeline.
   * Members who may run it. Every model, or models (with downstream, their dependents too); partitions for partitioned models (YYYY-MM-DD, YYYY-MM or key values).
   * `POST /api/pipelines/{id}/run` · requires any role.
   */
  runPipeline(id: string, body: PipelineRunInput): Promise<Job>;
  /**
   * Backfill a pipeline.
   * Members who may run it. Rebuilds a day- or month-partitioned model's partitions from from to to (at most 366) and its downstream models.
   * `POST /api/pipelines/{id}/backfill` · requires any role.
   */
  backfillPipeline(id: string, body: PipelineBackfill): Promise<Job>;
  /**
   * Read a pipeline run.
   * Members who may read it. Each model's (and partition's) state, rows, tests, columns and error.
   * `GET /api/pipelines/{id}/runs/{run}` · requires any role.
   */
  readPipelineRun(id: string, run: string, query?: Query): Promise<PipelineRun>;
  /**
   * List table versions.
   * Members who may read it. The last five versions of each table model (model filters), with rows and columns.
   * `GET /api/pipelines/{id}/snapshots` · requires any role.
   */
  listTableVersions(id: string, query?: Query): Promise<PipelineSnapshot[]>;
  /**
   * Query a table version.
   * Members who may read it. Rows of model at version (limit, at most 1000), read-only.
   * `GET /api/pipelines/{id}/snapshots/rows` · requires any role.
   */
  queryTableVersion(id: string, query?: Query): Promise<DataTablesResult>;
  /**
   * Roll a table back.
   * Members who may edit it. Publishes an earlier version's rows as the model's table, as a new version.
   * `POST /api/pipelines/{id}/rollback` · requires any role.
   */
  rollTableBack(id: string, body: PipelineRollback): Promise<PipelineRolledBack>;
  /**
   * Query measures.
   * Members who may read it. Measures by dimensions from the pipeline's semantic layer, over one model, read-only.
   * `POST /api/pipelines/{id}/metrics` · requires any role.
   */
  queryMeasures(id: string, body: PipelineMetrics): Promise<DataTablesResult>;
  /**
   * Read the workspace's data tables.
   * Members. The PostgreSQL resource the workspace's data tables live in, its search path, who chose it, and error when it cannot be used now.
   * `GET /api/workspaces/{id}/datatables` · requires any role.
   */
  readWorkspaceSDataTables(id: string, query?: Query): Promise<DataTables>;
  /**
   * Choose the data tables database.
   * Workspace admins, who must be able to use the PostgreSQL resource: queries use it as them, checked each time. searchPath lists the schemas unqualified names resolve in.
   * `PUT /api/workspaces/{id}/datatables` · requires any role.
   */
  chooseDataTablesDatabase(id: string, body: DataTablesInput): Promise<DataTables>;
  /**
   * Stop using data tables.
   * Workspace admins. The database is not changed.
   * `DELETE /api/workspaces/{id}/datatables` · requires any role.
   */
  stopUsingDataTables(id: string): Promise<DataTables>;
  /**
   * Query the data tables.
   * Developers, workspace admins, and runs (wmi.datatable) of operators and above. One statement with $1… parameters, 30-second timeout, at most 1000 rows; readOnly runs it in a read-only transaction. reads and writes name the tables the SQL text refers to, which are recorded.
   * `POST /api/workspaces/{id}/datatables/query` · requires any role.
   */
  queryDataTables(id: string, body: DataTablesQuery): Promise<DataTablesResult>;
  /**
   * List data table schemas.
   * Developers and workspace admins. Schemas in the search path and those the database user owns, with tables, views, columns, primary keys and row estimates.
   * `GET /api/workspaces/{id}/datatables/schema` · requires any role.
   */
  listDataTableSchemas(id: string, query?: Query): Promise<DataTablesSchema[]>;
  /**
   * Browse a table.
   * Developers and workspace admins. Read-only; schema and table, optional where/equals, order, descending, limit (100, at most 1000) and offset.
   * `GET /api/workspaces/{id}/datatables/rows` · requires any role.
   */
  browseTable(id: string, query?: Query): Promise<DataTablesResult>;
  /**
   * Insert a row.
   * Developers and workspace admins. Returns the row as stored.
   * `POST /api/workspaces/{id}/datatables/rows` · requires any role.
   */
  insertRow(id: string, body: DataTablesRow): Promise<DataTablesResult>;
  /**
   * Update a row.
   * Developers and workspace admins. key must match exactly one row (409 otherwise, and nothing changes).
   * `PUT /api/workspaces/{id}/datatables/rows` · requires any role.
   */
  updateRow(id: string, body: DataTablesRow): Promise<DataTablesResult>;
  /**
   * Delete a row.
   * Developers and workspace admins. key must match exactly one row.
   * `DELETE /api/workspaces/{id}/datatables/rows` · requires any role.
   */
  deleteRow(id: string, body: DataTablesRow): Promise<DataTablesResult>;
  /**
   * Change the data tables' schema.
   * Developers and workspace admins. Creates schemas and tables, adds, renames and drops columns, renames and drops tables, from checked names and offered types; preview returns the statement without running it.
   * `POST /api/workspaces/{id}/datatables/change` · requires any role.
   */
  changeDataTablesSchema(id: string, body: DataTablesChange): Promise<DataTablesChanged>;
  /**
   * Read the tables' history.
   * Members. How often each table was read and written through WeManageIt, and by which run or person last.
   * `GET /api/workspaces/{id}/datatables/assets` · requires any role.
   */
  readTablesHistory(id: string, query?: Query): Promise<DataTablesAsset[]>;
  /**
   * Read the workspace's object storage.
   * Members. The connection resource (s3, azure_blob or gcs) the workspace stores files in, its prefix, who chose it, and error when it cannot be used now.
   * `GET /api/workspaces/{id}/storage` · requires any role.
   */
  readWorkspaceSObjectStorage(id: string, query?: Query): Promise<WorkspaceStorage>;
  /**
   * Choose the workspace's object storage.
   * Workspace admins, who must be able to use the resource: storage reads and writes run as them, checked each time. prefix places the workspace's files in the bucket.
   * `PUT /api/workspaces/{id}/storage` · requires any role.
   */
  chooseWorkspaceSObjectStorage(id: string, body: WorkspaceStorageInput): Promise<WorkspaceStorage>;
  /**
   * Stop using object storage.
   * Workspace admins. Files stay in the bucket.
   * `DELETE /api/workspaces/{id}/storage` · requires any role.
   */
  stopUsingObjectStorage(id: string): Promise<WorkspaceStorage>;
  /**
   * List stored files.
   * Members. Files under prefix in key order (page continues a listing), with the run and person that last wrote each and how often it was read.
   * `GET /api/workspaces/{id}/storage/objects` · requires any role.
   */
  listStoredFiles(id: string, query?: Query): Promise<StorageListing>;
  /**
   * Upload a file.
   * Operators, developers, workspace admins and runs. The body is the file (at most 512 MiB) with its Content-Type. Returns the file reference {s3: key} that runs, flows and apps pass on.
   * `PUT /api/workspaces/{id}/storage/file` · requires any role.
   */
  uploadFile(id: string): Promise<StorageFile>;
  /**
   * Delete a stored file.
   * Developers and workspace admins.
   * `DELETE /api/workspaces/{id}/storage/file` · requires any role.
   */
  deleteStoredFile(id: string): Promise<OK>;
  /**
   * List secret backends.
   * Administrators acting as themselves. HashiCorp Vault (KV version 2), Azure Key Vault and AWS Secrets Manager backends; credentials are never returned (hasSecret).
   * `GET /api/secret-backends` · requires administrator.
   */
  listSecretBackends(query?: Query): Promise<SecretBackend[]>;
  /**
   * Create a secret backend.
   * Administrators acting as themselves. secret is the Vault token (or AppRole secret ID with config.roleId), the Azure client secret, or the AWS secret access key; it is sealed. workspaces lists the workspaces whose resources may refer to the backend ($secret:<name>/<key>).
   * `POST /api/secret-backends` · requires administrator.
   */
  createSecretBackend(body: SecretBackendInput): Promise<SecretBackend>;
  /**
   * Update a secret backend.
   * Administrators acting as themselves. An empty secret keeps the stored credentials. Current version required.
   * `PUT /api/secret-backends/{id}` · requires administrator.
   */
  updateSecretBackend(id: string, body: SecretBackendInput): Promise<SecretBackend>;
  /**
   * Delete a secret backend.
   * Administrators acting as themselves. Resources that refer to it fail at their next run.
   * `DELETE /api/secret-backends/{id}` · requires administrator.
   */
  deleteSecretBackend(id: string): Promise<OK>;
  /**
   * Test a secret backend.
   * Administrators acting as themselves. Reads one key and says whether that worked, never with the value.
   * `POST /api/secret-backends/{id}/test` · requires administrator.
   */
  testSecretBackend(id: string, body: SecretBackendTest): Promise<ConnectionResourceTest>;
  /**
   * Get the default OpenBao backend.
   * Which backend bao://<mount>/<path>#<key> references read: the backend marked as default, else the OpenBao add-on's, else the only OpenBao or Vault backend. available is false, with a message, when there is none or the workspace (workspaceId, required unless an administrator acting as themselves asks) may not use it; prefix is the workspace's path prefix. Never credentials.
   * `GET /api/secret-references/backend` · requires any role.
   */
  getDefaultOpenBaoBackend(query?: Query): Promise<SecretReferenceBackend>;
  /**
   * Browse OpenBao secrets.
   * Names under path (<mount>[/<path>], default secret, or the workspace's prefix): folders and secrets, never values. Administrators acting as themselves browse everything; workspace admins and developers (workspaceId) browse what the default backend serves their workspace, within its prefix.
   * `GET /api/secret-references/browse` · requires any role.
   */
  browseOpenBaoSecrets(query?: Query): Promise<SecretReferenceFolder>;
  /**
   * List a secret's keys.
   * The key names of the secret at path (<mount>/<path>), with its version and when it was written. Core reads the secret and answers with names only. Same access as browse.
   * `GET /api/secret-references/keys` · requires any role.
   */
  listSecretSKeys(query?: Query): Promise<SecretReferenceKeys>;
  /**
   * Test a bao:// reference.
   * Resolves the reference as a run of workspaceId would (workspace list and path prefix included) and says whether that worked, with the secret's version and when it was written: never the value or its length. Audited as secret.reference.test.
   * `POST /api/secret-references/test` · requires any role.
   */
  testBaoReference(body: SecretReferenceTest): Promise<SecretReferenceTestResult>;
  /**
   * Create an OpenBao secret.
   * Writes a new KV version 2 secret at path (<mount>/<path>) in the default backend with data's keys (1–32, values up to 64 KiB) and returns its reference (key value when given, else the first key). Never overwrites: 409 when a secret exists there. Values never reach WeManageIt's storage or audit trail. Same access as browse.
   * `POST /api/secret-references` · requires any role.
   */
  createOpenBaoSecret(body: SecretReferenceCreate): Promise<SecretReferenceCreated>;
  /**
   * Get an OpenBao installation's state.
   * Reads seal status from the installation (5 seconds at most): state is unreachable, uninitialized, sealed or unsealed. coreHoldsKeys is set once Core initialised it; backend is the managed secret backend; snapshot is the container source a backup policy uses for raft snapshots.
   * `GET /api/addons/openbao/installations/{installation}/status` · requires administrator.
   */
  getOpenBaoInstallationSState(installation: string, query?: Query): Promise<OpenBaoStatus>;
  /**
   * Initialise an OpenBao installation.
   * Once: creates 5 unseal key shares (threshold 3), keeps them sealed with Core's master key and unseals, enables KV version 2 at secret/, AppRole and a stdout audit device, creates Core's AppRole (policy wmi-core) and the snapshot token (policy wmi-snapshot), registers the managed secret backend (default unless another is), then revokes the root token. recoveryKit, the 5 shares, is shown only in this answer; warning is set when a step after initialisation failed. 400 when it is already initialised or unreachable; 409 while another Initialise runs.
   * `POST /api/addons/openbao/installations/{installation}/init` · requires administrator.
   */
  initialiseOpenBaoInstallation(installation: string): Promise<OpenBaoInit>;
  /**
   * Unseal OpenBao.
   * Without a share, Unseal Now: Core unseals it with the keys it holds. With one, for when those cannot: sends the share to OpenBao, never stores it, and answers with the new state and progress.
   * `POST /api/addons/openbao/installations/{installation}/unseal` · requires administrator.
   */
  unsealOpenBao(installation: string, body: OpenBaoShare): Promise<OpenBaoStatus>;
  /**
   * Read the workspace key's status.
   * Members. The fingerprint, when it was created and last rotated, and how many sealed values it protects; never the key.
   * `GET /api/workspaces/{id}/encryption-key` · requires any role.
   */
  readWorkspaceKeySStatus(id: string, query?: Query): Promise<WorkspaceKeyStatus>;
  /**
   * Rotate the workspace key.
   * Workspace admins (by their own role). Generates a new key, re-encrypts every sealed value of the workspace's resources and trash in one transaction, and discards the old key. key (64 hexadecimal characters) imports a key instead, for administrators only. fingerprint, when given, must be the current key's (409 otherwise).
   * `POST /api/workspaces/{id}/encryption-key` · requires any role.
   */
  rotateWorkspaceKey(id: string, body: WorkspaceKeyRotate): Promise<WorkspaceKeyRotated>;
  /**
   * Test a connection resource.
   * Members who may use it. Connects (PostgreSQL, MySQL, SQL Server, S3, HTTP) and says whether it worked, never with the resource's values.
   * `POST /api/connection-resources/{id}/test` · requires any role.
   */
  testConnectionResource(id: string): Promise<ConnectionResourceTest>;
  /**
   * Read app settings.
   * `GET /api/apps/settings` · requires administrator.
   */
  readAppSettings(query?: Query): Promise<AppSettings>;
  /**
   * Save app settings.
   * anonymous lets apps with access anonymous be used without signing in.
   * `PUT /api/apps/settings` · requires administrator.
   */
  saveAppSettings(body: AppSettings): Promise<AppSettings>;
  /**
   * Read app templates.
   * The starting files of each framework.
   * `GET /api/apps/templates` · requires administrator.
   */
  readAppTemplates(query?: Query): Promise<AppTemplates>;
  /**
   * Generate an app's types.
   * wmi.d.ts for source files and table names: the wmi module's backend functions, typed from each backend's main, and its tables.
   * `POST /api/apps/types` · requires administrator.
   */
  generateAppSTypes(body: AppTypesInput): Promise<AppTypes>;
  /**
   * Read an app.
   * With its files, backends (and their inputs) and deployed build.
   * `GET /api/apps/{id}` · requires administrator.
   */
  readApp(id: string, query?: Query): Promise<App>;
  /**
   * Update an app.
   * Current version required. Without files, the files stay. access members, anonymous or guests (members, and guest accounts from settings.guestProviders, 1-10 provider IDs, optionally only those in settings.guestGroups; runAs must be publisher); runAs publisher (whoever deployed it) or viewer (administrators only); tables are what the app may select, insert, update and delete, through connections in shared secrets.
   * `PUT /api/apps/{id}` · requires administrator.
   */
  updateApp(id: string, body: AppInput): Promise<App>;
  /**
   * Delete an app.
   * Current version required. Moves it to its workspace's trash.
   * `DELETE /api/apps/{id}` · requires administrator.
   */
  deleteApp(id: string, body: Version): Promise<OK>;
  /**
   * Deploy an app.
   * Builds the saved version (installing its npm packages, compiling Svelte, bundling with esbuild and snapshotting its backends); once it succeeds, /apps/<path> serves it and its backends run as you. The build ID is in X-WMI-Build.
   * `POST /api/apps/{id}/deploy` · requires administrator.
   */
  deployApp(id: string, body: Version): Promise<Job>;
  /**
   * Preview an app.
   * Builds the given files (or the saved ones) without deploying; administrators open /apps/<path>?preview=<build>. The build ID is in X-WMI-Build.
   * `POST /api/apps/{id}/preview` · requires administrator.
   */
  previewApp(id: string, body: AppPreview): Promise<Job>;
  /**
   * List an app's builds.
   * The latest 30, deployed and previews.
   * `GET /api/apps/{id}/builds` · requires administrator.
   */
  listAppSBuilds(id: string, query?: Query): Promise<AppBuild[]>;
  /**
   * Run a backend from source.
   * Runs a backend's local source as you, for wmi apps dev. 400 for bad inputs, 500 with error when it fails.
   * `POST /api/apps/{id}/backends/{name}/test` · requires administrator.
   */
  runBackendFromSource(id: string, name: string, body: AppBackendTest): Promise<AppCallResult>;
  /**
   * List approvals.
   * Approvals in your workspaces that durable workflows and Flows wait for, newest first: waiting ones, or all recent ones with state=all. workspace and run (a workflow run, or a Flow run's first execution) filter. canRespond and why say whether you may answer.
   * `GET /api/approvals` · requires any role.
   */
  listApprovals(query?: Query): Promise<Approval[]>;
  /**
   * Read an approval.
   * With its links: the approval page, and the resume and cancel endpoints (POST /hooks/approvals/{kind}/{run}/{key}/resume or /cancel with the token, a JSON body as the response).
   * `GET /api/approvals/{id}` · requires any role.
   */
  readApproval(id: string, query?: Query): Promise<Approval>;
  /**
   * Approve.
   * payload is checked against the approval's form and passed to the run. 403 when you may not respond (not a member, the run's starter when self-approval is off, or outside its groups); 409 when already answered or expired.
   * `POST /api/approvals/{id}/approve` · requires any role.
   */
  approve(id: string, body: ApproveInput): Promise<Approval>;
  /**
   * Reject.
   * The waiting call or step fails with the message; a workflow can catch it.
   * `POST /api/approvals/{id}/reject` · requires any role.
   */
  reject(id: string, body: RejectInput): Promise<Approval>;
  /**
   * List groups.
   * Members and administrators.
   * `GET /api/workspaces/{id}/groups` · requires any role.
   */
  listGroups(id: string, query?: Query): Promise<WorkspaceGroup[]>;
  /**
   * Create a group.
   * Workspace administrators and administrators. members are member user IDs. Approvals can be limited to a group's members.
   * `POST /api/workspaces/{id}/groups` · requires any role.
   */
  createGroup(id: string, body: WorkspaceGroupInput): Promise<WorkspaceGroup>;
  /**
   * Update a group.
   * Current version required.
   * `PUT /api/workspaces/{id}/groups/{group}` · requires any role.
   */
  updateGroup(id: string, group: string, body: WorkspaceGroupInput): Promise<WorkspaceGroup>;
  /**
   * Delete a group.
   * Current version required.
   * `DELETE /api/workspaces/{id}/groups/{group}` · requires any role.
   */
  deleteGroup(id: string, group: string, body: Version): Promise<OK>;
  /**
   * Cancel a flow run.
   * A run waiting for an approval stops waiting; a running one's current execution is cancelled. 409 when it already ended.
   * `POST /api/flow-runs/{job}/cancel` · requires administrator.
   */
  cancelFlowRun(job: string): Promise<FlowRun>;
  /**
   * Read the schedule timeline.
   * Past occurrences and upcoming ones together, in time order, for hours before and after now (24 by default, at most 168). workspace filters.
   * `GET /api/schedules/timeline` · requires administrator.
   */
  readScheduleTimeline(query?: Query): Promise<TimelineEntry[]>;
  /**
   * List HTTP routes.
   * Routes answer under /r on Core's address. workspace filters.
   * `GET /api/http-routes` · requires administrator.
   */
  listHTTPRoutes(query?: Query): Promise<HTTPRoute[]>;
  /**
   * Create an HTTP route.
   * kind run (an Action or Flow, mode async, sync or stream) or static (files). auth none, token (a webhook token scoped to the route or *), signature (HMAC-SHA256 of the body in X-WMI-Signature or X-Hub-Signature-256) or user. Paths take :parameters; a method and path belong to one route. Runs go as the route's owner.
   * `POST /api/http-routes` · requires administrator.
   */
  createHTTPRoute(body: HTTPRouteInput): Promise<HTTPRoute>;
  /**
   * Read an HTTP route.
   * `GET /api/http-routes/{id}` · requires administrator.
   */
  readHTTPRoute(id: string, query?: Query): Promise<HTTPRoute>;
  /**
   * Update an HTTP route.
   * Current version required; saving makes you its owner.
   * `PUT /api/http-routes/{id}` · requires administrator.
   */
  updateHTTPRoute(id: string, body: HTTPRouteInput): Promise<HTTPRoute>;
  /**
   * Delete an HTTP route.
   * Current version required.
   * `DELETE /api/http-routes/{id}` · requires administrator.
   */
  deleteHTTPRoute(id: string, body: Version): Promise<OK>;
  /**
   * Rotate a route's signing secret.
   * Returned once.
   * `POST /api/http-routes/{id}/secret` · requires administrator.
   */
  rotateRouteSSigningSecret(id: string): Promise<RouteSecret>;
  /**
   * List a static route's files.
   * `GET /api/http-routes/{id}/files` · requires administrator.
   */
  listStaticRouteSFiles(id: string, query?: Query): Promise<RouteFile[]>;
  /**
   * Replace a static route's files.
   * Up to 500 files and 10 MiB, base64 encoded. A folder serves its index.html; files are served sandboxed.
   * `PUT /api/http-routes/{id}/files` · requires administrator.
   */
  replaceStaticRouteSFiles(id: string, body: RouteFileUpload): Promise<RouteFile[]>;
  /**
   * List webhook tokens.
   * workspace filters. Token values are never returned.
   * `GET /api/webhook-tokens` · requires administrator.
   */
  listWebhookTokens(query?: Query): Promise<WebhookToken[]>;
  /**
   * Create a webhook token.
   * scopes are route:<id>, action:<id>, flow:<id> or * (every route and endpoint of the workspace). The token is returned once. Send it as Authorization: Bearer or ?token=. Action and Flow endpoints (POST /hooks/actions/{id}, /hooks/flows/{id}, and /wait for the result) run as the token's creator.
   * `POST /api/webhook-tokens` · requires administrator.
   */
  createWebhookToken(body: WebhookTokenInput): Promise<WebhookToken>;
  /**
   * Revoke a webhook token.
   * `DELETE /api/webhook-tokens/{id}` · requires administrator.
   */
  revokeWebhookToken(id: string): Promise<OK>;
  /**
   * List workflow runs.
   * Runs of a durable workflow Action (one whose script imports ./workflow.ts or wmi_workflow), newest first. Starting one (run, test or call) answers with its first replay's job and the run's ID in the X-WMI-Workflow-Run header.
   * `GET /api/actions/{id}/workflow-runs` · requires administrator.
   */
  listWorkflowRuns(id: string, query?: Query): Promise<WorkflowRun[]>;
  /**
   * Read a workflow run.
   * Its state (replaying, waiting, succeeded, failed or cancelled), result or error, and every call in order: tasks, Actions, Flows, sleeps and steps, with their execution, result or error. Calls with the same replay ran in parallel.
   * `GET /api/workflow-runs/{id}` · requires administrator.
   */
  readWorkflowRun(id: string, query?: Query): Promise<WorkflowRun>;
  /**
   * Cancel a workflow run.
   * Cancels its replay and running calls; it does not resume. 409 when it already ended.
   * `POST /api/workflow-runs/{id}/cancel` · requires administrator.
   */
  cancelWorkflowRun(id: string): Promise<WorkflowRun>;
  /**
   * Read an Action's dependencies.
   * What a script needs installed: its requirements block, or the workspace's default set plus the packages its imports name; the shared modules it imports; and the lock, when resolved. resolve queues resolving (jobId) when there is no lock; refresh replaces the lock to pick up newer versions. Container runtimes resolve on settings.environmentId, Deno on Core.
   * `POST /api/action-dependencies` · requires administrator.
   */
  readActionSDependencies(body: ActionDependencyInput): Promise<ActionDependencies>;
  /**
   * Read a dependency lock.
   * The lockfiles and pinned packages for a manifest key. 404 until resolved.
   * `GET /api/action-dependencies/locks/{key}` · requires administrator.
   */
  readDependencyLock(key: string, query?: Query): Promise<ActionLock>;
  /**
   * Read dependency settings.
   * Private registries by ecosystem, the cache retention and the S3 cache bucket. Credentials are Shared Configuration secret names.
   * `GET /api/action-dependencies/settings` · requires administrator.
   */
  readDependencySettings(query?: Query): Promise<ActionDependencySettings>;
  /**
   * Update dependency settings.
   * Registry URLs carry no credentials; credential names a shared secret holding user:password or a token. npm registries need a scope unless exclusive; Cargo and RubyGems registries replace the public one.
   * `PUT /api/action-dependencies/settings` · requires administrator.
   */
  updateDependencySettings(body: ActionDependencySettingsInput): Promise<ActionDependencySettings>;
  /**
   * List dependency sets.
   * A workspace's shared requirement lists (?workspace=, the default workspace otherwise).
   * `GET /api/action-dependency-sets` · requires administrator.
   */
  listDependencySets(query?: Query): Promise<ActionDependencySet[]>;
  /**
   * Create a dependency set.
   * content holds one requirement per line in the ecosystem's syntax. A default set applies to every Action of its ecosystem in the workspace without a requirements block; others are named with @name lines. 409 for a duplicate name or a second default.
   * `POST /api/action-dependency-sets` · requires administrator.
   */
  createDependencySet(body: ActionDependencySetInput): Promise<ActionDependencySet>;
  /**
   * Update a dependency set.
   * `PUT /api/action-dependency-sets/{id}` · requires administrator.
   */
  updateDependencySet(id: string, body: ActionDependencySetInput): Promise<ActionDependencySet>;
  /**
   * Delete a dependency set.
   * `DELETE /api/action-dependency-sets/{id}` · requires administrator.
   */
  deleteDependencySet(id: string): Promise<OK>;
  /**
   * List dependency caches.
   * Cache volumes with installed packages, by server; fromS3 marks ones copied from the S3 cache.
   * `GET /api/action-dependencies/caches` · requires administrator.
   */
  listDependencyCaches(query?: Query): Promise<ActionDependencyCache[]>;
  /**
   * Remove a dependency cache.
   * Removes the volume from the server; the next run installs again. 409 while a container uses it.
   * `DELETE /api/action-dependencies/caches/{environment}/{key}` · requires administrator.
   */
  removeDependencyCache(environment: string, key: string): Promise<OK>;
  /**
   * Upload a codebase.
   * The request body is a .tar.gz of files and directories (no links), up to 50 MiB, unpacking to at most 200 MiB and 10,000 files. Set codebase on an Action or draft to the returned hash; runs unpack it next to the script. Unused uploads are removed after a day.
   * `POST /api/action-codebases` · requires administrator.
   */
  uploadCodebase(body: CodebaseArchive): Promise<ActionCodebase>;
  /**
   * Read a codebase.
   * Its size, top-level names and first 500 files.
   * `GET /api/action-codebases/{hash}` · requires administrator.
   */
  readCodebase(hash: string, query?: Query): Promise<ActionCodebase>;
  /**
   * List terminals.
   * Open and recently ended sessions from every administrator. Sessions live in Core's memory: they survive browser disconnects but end when Core restarts.
   * `GET /api/terminals` · requires administrator.
   */
  listTerminals(query?: Query): Promise<TerminalSession[]>;
  /**
   * Open a terminal.
   * target server opens a host shell on an agent-managed server started with -terminal; target container opens an exec session on any engine. Omit shell for the default. login (target server, step-ca add-on) opens an SSH Login instead: Core logs in to the server's sshd through its agent as that Unix login with a 5-minute certificate, when an SSH Login rule allows it (403 asking for a recent sign-in when the rule does); a Server set to Require SSH Login refuses host shells (403). At most 32 open terminals, 8 per environment.
   * `POST /api/terminals` · requires administrator.
   */
  openTerminal(body: TerminalInput): Promise<TerminalSession>;
  /**
   * Read terminal settings.
   * `GET /api/terminals/settings` · requires administrator.
   */
  readTerminalSettings(query?: Query): Promise<TerminalSettings>;
  /**
   * Save terminal settings.
   * Disabling server or container terminals also closes the open ones. idleMinutes 5–10080 applies to sessions nobody is attached to.
   * `PUT /api/terminals/settings` · requires administrator.
   */
  saveTerminalSettings(body: TerminalSettings): Promise<TerminalSettings>;
  /**
   * Read a terminal.
   * `GET /api/terminals/{id}` · requires administrator.
   */
  readTerminal(id: string, query?: Query): Promise<TerminalSession>;
  /**
   * Close a terminal.
   * Hangs up the shell and disconnects attached viewers.
   * `DELETE /api/terminals/{id}` · requires administrator.
   */
  closeTerminal(id: string): Promise<OK>;
  /**
   * Run a command in a terminal.
   * Runs one command line in the session's shell (POSIX sh syntax) and returns its output and exit status, waiting up to timeoutSeconds (1–600, default 60). On timeout the command keeps running. One command at a time per terminal.
   * `POST /api/terminals/{id}/execute` · requires administrator.
   */
  runCommandInTerminal(id: string, body: TerminalCommand): Promise<TerminalResult>;
  /**
   * List environment groups.
   * Administrators see every group; others see the groups they were granted access to, without variables or access lists. members are the environments the group holds now: those chosen explicitly plus those whose tags match (any or all of matchTags). Edge groups only hold agent-managed servers. role is the caller's: admin, operator or viewer.
   * `GET /api/fleets/groups` · requires any role.
   */
  listEnvironmentGroups(query?: Query): Promise<FleetGroup[]>;
  /**
   * Create an environment group.
   * kind environment or edge; purpose stage, customer, site, business-unit or other. environmentIds and matchTags (matchMode any or all) choose the members. variables are per-group configuration, stored encrypted, substituted into fleet deployments for the group's environments. Tags remain separate from groups.
   * `POST /api/fleets/groups` · requires administrator.
   */
  createEnvironmentGroup(body: FleetGroupInput): Promise<FleetGroup>;
  /**
   * Update an environment group.
   * Current version required; 409 when the group changed.
   * `PUT /api/fleets/groups/{id}` · requires administrator.
   */
  updateEnvironmentGroup(id: string, body: FleetGroupInput): Promise<FleetGroup>;
  /**
   * Delete an environment group.
   * 409 while a fleet deployment, policy or Edge job targets it. Environments are unaffected.
   * `DELETE /api/fleets/groups/{id}` · requires administrator.
   */
  deleteEnvironmentGroup(id: string): Promise<OK>;
  /**
   * Set group-wide access.
   * Replaces who may use every environment in the group: viewer sees its fleet deployments and Edge jobs, operator also deploys them, runs Edge jobs and deploys catalog applications to the group. Platform viewers never operate, whatever the grant.
   * `PUT /api/fleets/groups/{id}/access` · requires administrator.
   */
  setGroupWideAccess(id: string, body: FleetAccessInput): Promise<OK>;
  /**
   * Preview group members.
   * The environments a draft group would hold. Changes nothing.
   * `POST /api/fleets/preview` · requires administrator.
   */
  previewGroupMembers(body: FleetGroupInput): Promise<FleetMember[]>;
  /**
   * Read device variables.
   * An environment's own variables, layered over its groups' in fleet deployments.
   * `GET /api/fleets/devices/{id}/variables` · requires administrator.
   */
  readDeviceVariables(id: string, query?: Query): Promise<FleetVariables>;
  /**
   * Set device variables.
   * Replaces the environment's variables (up to 200), stored encrypted.
   * `PUT /api/fleets/devices/{id}/variables` · requires administrator.
   */
  setDeviceVariables(id: string, body: FleetVariables): Promise<OK>;
  /**
   * List fleet deployments.
   * Administrators see every deployment; others see those on environments they can access, without the definition or variables. targets are the environments deployed to, with their last execution's state.
   * `GET /api/fleets/deployments` · requires any role.
   */
  listFleetDeployments(query?: Query): Promise<FleetDeployment[]>;
  /**
   * Create a fleet deployment.
   * One Compose project on every Docker environment of groupIds plus environmentIds. source inline (compose) or git (repositoryId and file; configDir holds groups/<group>.env and devices/<environment>.env). Variables layer: the deployment's, WMI_ENVIRONMENT, WMI_ENVIRONMENT_ID, WMI_DEPLOYMENT and WMI_GROUPS, each targeted group's variables then its Git file, then the environment's device variables then its Git file. autoReconcile redeploys when the branch moves or a target drifts. Saving does not deploy.
   * `POST /api/fleets/deployments` · requires administrator.
   */
  createFleetDeployment(body: FleetDeployment): Promise<FleetDeployment>;
  /**
   * Update a fleet deployment.
   * Current version required.
   * `PUT /api/fleets/deployments/{id}` · requires administrator.
   */
  updateFleetDeployment(id: string, body: FleetDeployment): Promise<FleetDeployment>;
  /**
   * Delete a fleet deployment.
   * Forgets the deployment. Saved stacks and running services on its environments are left as they are.
   * `DELETE /api/fleets/deployments/{id}` · requires administrator.
   */
  deleteFleetDeployment(id: string): Promise<OK>;
  /**
   * Plan a fleet deployment.
   * Administrators, or operators of every targeted environment. Renders the definition for each environment and compares it with the saved stack: create, update (with a diff), unchanged or blocked (a Kubernetes cluster, another fleet deployment of the same project, a substitution error or an enforced governance policy). missing lists variables left for Compose. Changes nothing.
   * `GET /api/fleets/deployments/{id}/plan` · requires any role.
   */
  planFleetDeployment(id: string, query?: Query): Promise<FleetPlan>;
  /**
   * Deploy a fleet deployment.
   * Administrators, or operators of every targeted environment. Saves each environment's rendered definition as its Compose stack and queues a deploy there, one execution per environment. environmentIds limits it to some targets; redeploy includes unchanged ones; commit pins a Git commit. Blocked targets are skipped with their reason.
   * `POST /api/fleets/deployments/{id}/deploy` · requires any role.
   */
  deployFleetDeployment(id: string, body: FleetDeployInput): Promise<Job>;
  /**
   * List governance policies.
   * Each with its last report: findings per environment, fleet deployment drift and problems.
   * `GET /api/fleets/policies` · requires administrator.
   */
  listGovernancePolicies(query?: Query): Promise<FleetPolicy[]>;
  /**
   * Create a governance policy.
   * Rules for every environment in groupIds: registries (allowed hosts, digests, no latest), docker setup (privileged, host namespaces, bind mounts outside allowed paths, devices, capabilities, sysctls, restart policy, memory limit, labels), kubernetes setup (namespaces, privileged, host namespaces, hostPath, resource limits, non-root, service types, labels) and selfService guardrails for the application catalog. enforce blocks Compose deployments, container pulls and catalog deployments that break it; otherwise it only reports. autoRemediate redeploys drifted fleet deployment targets when checked. Several policies combine, the strictest winning.
   * `POST /api/fleets/policies` · requires administrator.
   */
  createGovernancePolicy(body: FleetPolicy): Promise<FleetPolicy>;
  /**
   * Update a governance policy.
   * Current version required. Clears the last report.
   * `PUT /api/fleets/policies/{id}` · requires administrator.
   */
  updateGovernancePolicy(id: string, body: FleetPolicy): Promise<FleetPolicy>;
  /**
   * Delete a governance policy.
   * Nothing deployed changes.
   * `DELETE /api/fleets/policies/{id}` · requires administrator.
   */
  deleteGovernancePolicy(id: string): Promise<OK>;
  /**
   * Check a governance policy.
   * Checks the saved stacks of the groups' Docker environments and the workloads and Services of their Kubernetes clusters (outside kube-* namespaces) against the rules, and compares fleet deployments with what is saved on their targets: changed, missing or pending. Policies are also checked every 5 minutes.
   * `POST /api/fleets/policies/{id}/check` · requires administrator.
   */
  checkGovernancePolicy(id: string): Promise<FleetReport>;
  /**
   * Remediate drift.
   * Deploys the expected definitions again on the groups' environments that drifted from their fleet deployments. Rule findings need a change to the definition and are not remediated.
   * `POST /api/fleets/policies/{id}/remediate` · requires administrator.
   */
  remediateDrift(id: string): Promise<Job>;
  /**
   * Test policy rules.
   * Checks a Compose file (kind compose) or Kubernetes manifest (kind kubernetes) against draft rules. Changes nothing.
   * `POST /api/fleets/policies/test` · requires administrator.
   */
  testPolicyRules(body: FleetRulesTest): Promise<FleetFinding[]>;
  /**
   * List Edge jobs.
   * Administrators see every job; others the jobs on servers they can access. lastRun is the latest run with each server's execution state.
   * `GET /api/fleets/edge-jobs` · requires any role.
   */
  listEdgeJobs(query?: Query): Promise<FleetEdgeJob[]>;
  /**
   * Create an Edge job.
   * A shell script (up to 64 KiB) run with sh -c on every Docker server of groupIds plus environmentIds, in a short-lived container of image (default alpine:3.22). hostAccess runs it privileged with the host's PID and network namespaces, chrooted into the host's root filesystem. schedule is an optional five-field cron expression in timezone; enabled pauses it. timeoutSeconds 10–86400.
   * `POST /api/fleets/edge-jobs` · requires administrator.
   */
  createEdgeJob(body: FleetEdgeJob): Promise<FleetEdgeJob>;
  /**
   * Update an Edge job.
   * Current version required. Saving recalculates the next run.
   * `PUT /api/fleets/edge-jobs/{id}` · requires administrator.
   */
  updateEdgeJob(id: string, body: FleetEdgeJob): Promise<FleetEdgeJob>;
  /**
   * Delete an Edge job.
   * Deletes its run history; executions already queued continue.
   * `DELETE /api/fleets/edge-jobs/{id}` · requires administrator.
   */
  deleteEdgeJob(id: string): Promise<OK>;
  /**
   * Run an Edge job.
   * Administrators, or operators of every targeted server. Queues one execution per server; asynchronous agents run it at their next check-in. A server still running the job from an earlier run, or a Kubernetes cluster, is recorded as skipped with the reason.
   * `POST /api/fleets/edge-jobs/{id}/run` · requires any role.
   */
  runEdgeJob(id: string): Promise<Job>;
  /**
   * List Edge job runs.
   * The 50 latest runs, newest first, each with its servers' execution states; output is in Executions.
   * `GET /api/fleets/edge-jobs/{id}/runs` · requires any role.
   */
  listEdgeJobRuns(id: string, query?: Query): Promise<FleetEdgeRun[]>;
  /**
   * Cancel an Edge job run.
   * Cancels the run's executions that have not finished.
   * `POST /api/fleets/edge-runs/{id}/cancel` · requires any role.
   */
  cancelEdgeJobRun(id: string): Promise<FleetCancelled>;
  /**
   * List application templates.
   * Built-in templates (IDs builtin:<name>, read-only), community templates imported from template lists, and custom templates, by title. kind compose or kubernetes. Parameters have a type (text, number, boolean, select or password), a default, options and preset: a predefined value people deploying cannot change or see.
   * `GET /api/templates` · requires administrator.
   */
  listApplicationTemplates(query?: Query): Promise<AppTemplate[]>;
  /**
   * Create an application template.
   * name is a unique slug that no built-in template uses. The definition is a Compose file or Kubernetes manifest; ${PARAMETER} references are substituted inside YAML values after parsing, so a value never changes the file's structure, and references to other names stay for Compose. The definition must render and parse with the defaults.
   * `POST /api/templates` · requires administrator.
   */
  createApplicationTemplate(body: AppTemplate): Promise<AppTemplate>;
  /**
   * Update an application template.
   * Current version required. Built-in templates cannot be changed.
   * `PUT /api/templates/{id}` · requires administrator.
   */
  updateApplicationTemplate(id: string, body: AppTemplate): Promise<AppTemplate>;
  /**
   * Delete an application template.
   * Deployments made from it are unaffected. Built-in templates cannot be deleted.
   * `DELETE /api/templates/{id}` · requires administrator.
   */
  deleteApplicationTemplate(id: string): Promise<OK>;
  /**
   * Preview a rendered template.
   * Renders the definition with the values over the defaults. Changes nothing.
   * `POST /api/templates/{id}/preview` · requires administrator.
   */
  previewRenderedTemplate(id: string, body: AppTemplateValues): Promise<AppTemplateRendered>;
  /**
   * Import community templates.
   * Reads a Portainer-format template list (versions 2 and 3) from an https url or pasted json. Container templates become Compose templates named community-<title>, with their environment variables as parameters; importing again replaces them. Stack templates that read their Compose file from Git are skipped with the reason.
   * `POST /api/templates/import` · requires administrator.
   */
  importCommunityTemplates(body: AppTemplateImport): Promise<AppTemplateImported>;
  /**
   * List catalogs.
   * Administrators see every catalog with its templates and predefined values; others see published catalogs, with the templates' definitions and predefined values hidden.
   * `GET /api/templates/catalogs` · requires any role.
   */
  listCatalogs(query?: Query): Promise<AppCatalog[]>;
  /**
   * Create a catalog.
   * entries are templates with presets: predefined parameter values people deploying cannot change or see. groupIds limits where the catalog deploys (empty: any environment the person operates through a group). Published catalogs are visible to everyone; self-service deployments from them run as the administrator who last saved the catalog.
   * `POST /api/templates/catalogs` · requires administrator.
   */
  createCatalog(body: AppCatalog): Promise<AppCatalog>;
  /**
   * Update a catalog.
   * Current version required.
   * `PUT /api/templates/catalogs/{id}` · requires administrator.
   */
  updateCatalog(id: string, body: AppCatalog): Promise<AppCatalog>;
  /**
   * Delete a catalog.
   * Deployments made from it are kept.
   * `DELETE /api/templates/catalogs/{id}` · requires administrator.
   */
  deleteCatalog(id: string): Promise<OK>;
  /**
   * Deploy an application.
   * Administrators deploy any template anywhere. Operators deploy from a published catalog (catalogId) to environments they operate through group access, within the catalog's groups and the guardrails of the environment's policies: disabled, allowed catalogs, a name prefix, a per-person limit and approval (the deployment is then pending until an administrator approves it). Values are checked against the parameters; presets cannot be changed. Enforced policies check the rendered definition. Compose templates become a stack named name; Kubernetes templates are applied with server-side apply in namespace (default: name), created when missing, on clusters connected with credentials.
   * `POST /api/templates/deploy` · requires any role.
   */
  deployApplication(body: AppDeployInput): Promise<Job>;
  /**
   * List application deployments.
   * Your own deployments; administrators see everyone's. Removed deployments are kept for 7 days. execution is the state of the latest execution.
   * `GET /api/templates/deployments` · requires any role.
   */
  listApplicationDeployments(query?: Query): Promise<AppDeployment[]>;
  /**
   * Remove an application.
   * The requester or an administrator. Withdraws a pending request, or takes the application down: Compose down (volumes are kept) and the stack forgotten, or the Kubernetes objects deleted.
   * `DELETE /api/templates/deployments/{id}` · requires any role.
   */
  removeApplication(id: string): Promise<AppDeployment>;
  /**
   * Approve an application deployment.
   * Deploys a pending self-service request as the approving administrator.
   * `POST /api/templates/deployments/{id}/approve` · requires administrator.
   */
  approveApplicationDeployment(id: string): Promise<Job>;
  /**
   * Reject an application deployment.
   * note tells the requester why.
   * `POST /api/templates/deployments/{id}/reject` · requires administrator.
   */
  rejectApplicationDeployment(id: string, body: AppReject): Promise<AppDeployment>;
  /**
   * List Core add-ons.
   * The add-on catalog (version changes with any entry): optional services WeManageIt deploys and uses itself, unlike plugins, which manage an outside product. Each entry has what it improves, its footprint, upstream links, images pinned by digest, its Compose definition and parameters, integration (state available, partial, planned or none; usedBy lists the Core features that consume it; design is the repository path of a planned integration's design), and its installations. status is not-installed or the most pressing installation status: unhealthy, installing, pending, installed or running, from the deployment's execution and its stack's containers (read from each server for at most 5 seconds).
   * `GET /api/addons` · requires administrator.
   */
  listCoreAddOns(query?: Query): Promise<AddonList>;
  /**
   * Get a Core add-on.
   * One catalog entry with its installations and their status.
   * `GET /api/addons/{id}` · requires administrator.
   */
  getCoreAddOn(id: string, query?: Query): Promise<Addon>;
  /**
   * Install a Core add-on.
   * Deploys the add-on's pinned Compose definition as a stack named name (default wmi-<id>) on a Docker environment, as an application deployment: values are checked against the parameters and sealed, enforced governance policies check the rendered definition, and the deploy runs as an execution. Generated secrets left empty are generated (hex) and never returned; entered ones need 16 characters without $, quotes or backslashes. Values are redacted in the audit trail. 409 when a stack of that name exists.
   * `POST /api/addons/{id}/install` · requires administrator.
   */
  installCoreAddOn(id: string, body: AddonInstallInput): Promise<Job>;
  /**
   * Get Core's use of Valkey.
   * Whether Core uses the Valkey add-on for state its replicas share (sign-in rate limits, live-update events, execution wake-ups) and this Core's connection: state is off, not-installed, connecting, connected or unreachable. While connected it carries the server's version, memory used and limit (bytes), memory policy, append-only persistence, client count, and the Cores connected to it. Without Valkey, or while it is unreachable, Core keeps that state in process and in Postgres.
   * `GET /api/addons/valkey/core` · requires administrator.
   */
  getCoreSUseOfValkey(query?: Query): Promise<ValkeyStatus>;
  /**
   * Set Core's use of Valkey.
   * Turns Core's use of the Valkey add-on on or off. installation picks the installation (default: the first); address (host:port) overrides its address for replicas that reach it another way. Every Core applies it within 10 seconds, this one at once. Audited as addon.valkey.configure.
   * `PUT /api/addons/valkey/core` · requires administrator.
   */
  setCoreSUseOfValkey(body: ValkeyInput): Promise<ValkeyStatus>;
  /**
   * Uninstall a Core add-on.
   * Takes the stack down (Compose down; volumes are kept) and forgets it, or withdraws a pending deployment. jobId is the execution taking it down.
   * `DELETE /api/addons/{id}/installations/{installation}` · requires administrator.
   */
  uninstallCoreAddOn(id: string, installation: string): Promise<AddonUninstall>;
  /**
   * List agent trust anchors.
   * The authorities whose agent certificates Core accepts (built-in, and step-ca's root and intermediates once the step-ca add-on issues them), with how many Servers hold an unexpired certificate from each, how far Servers have moved to step-ca (migration), which authority issues now (built-in, step-ca, or step-ca-pending while a live Core has not loaded step-ca's anchors) and renewGraceDays.
   * `GET /api/agents/trust-anchors` · requires administrator.
   */
  listAgentTrustAnchors(query?: Query): Promise<AgentTrustAnchors>;
  /**
   * Retire or reactivate an agent trust anchor.
   * action is retire or reactivate. Retiring is refused (409, naming them) while a Server holds an unexpired certificate from the anchor, and for the last active root. After the built-in authority is retired, a renewal while step-ca is unreachable fails and alerts. Needs a recent sign-in (step-up). Audited (agent.trust.anchor.retire, agent.trust.anchor.reactivate).
   * `POST /api/agents/trust-anchors/{id}/{action}` · requires administrator.
   */
  retireOrReactivateAgentTrustAnchor(id: string, action: string): Promise<OK>;
  /**
   * Ask Servers to renew their agent certificates.
   * Servers (by ids, all with tag, or all) renew at their next trust check, within an hour, from the authority that issues now: how Servers move to step-ca. Agents older than this release renew only in their certificate's last 7 days. servers is how many were asked.
   * `POST /api/agents/renewals` · requires administrator.
   */
  askServersToRenewTheirAgentCertificates(body: AgentRenewalInput): Promise<AgentRenewal>;
  /**
   * Set the agent renewal grace period.
   * days (0–365, default 0 = off): a non-revoked Server whose newest certificate expired at most this many days ago may still renew with it, as when it was switched off. Needs a recent sign-in (step-up). Audited.
   * `PUT /api/agents/renew-grace` · requires administrator.
   */
  setAgentRenewalGracePeriod(body: AgentRenewGrace): Promise<AgentRenewGrace>;
  /**
   * Read the step-ca add-on.
   * state is not-installed, not-initialised, ready or unreachable (checked now, at most 5 seconds). Its authorities, Use For switches, how Core reaches it, agent migration progress, issuerReady (false while a live Core has not loaded step-ca's anchors), SSH host counts and revocations not yet reported.
   * `GET /api/addons/step-ca/status` · requires administrator.
   */
  readStepCaAddOn(query?: Query): Promise<StepCAStatus>;
  /**
   * Initialise the step-ca add-on.
   * Reads the installation's root, intermediate and SSH authority keys from its container, writes ca.json with Core's own provisioners (wmi-agents, wmi-ssh; their keys are sealed in Core) and restarts step-ca. On the first initialisation of an installation the recovery kit (password, root fingerprint, SSH authority keys) is returned once; it is redacted in the audit trail. warning is set when step-ca did not answer within a minute. Needs a recent sign-in (step-up). Audited (addon.stepca.init).
   * `POST /api/addons/step-ca/initialise` · requires administrator.
   */
  initialiseStepCaAddOn(body: StepCAInitInput): Promise<StepCAInit>;
  /**
   * Configure the step-ca add-on.
   * useAgents first trusts step-ca's root and intermediate for agent certificates; Servers move once every live Core has loaded them, as they renew or are asked to. useSsh turns on SSH Logins. agentLifetimeDays 14–30 (default 30) rewrites ca.json and restarts step-ca. access is direct (address, default the installation's) or agent (through the Server's agent tunnel). Needs a recent sign-in (step-up). Audited (addon.stepca.configure).
   * `PUT /api/addons/step-ca/settings` · requires administrator.
   */
  configureStepCaAddOn(body: StepCASettings): Promise<StepCAStatus>;
  /**
   * Trust step-ca's new intermediate.
   * After rotating the intermediate in step-ca: reads it from the container, checks it is signed by the root Core trusts, and trusts it alongside the old one. Needs a recent sign-in (step-up). Audited.
   * `POST /api/addons/step-ca/intermediate` · requires administrator.
   */
  trustStepCaSNewIntermediate(): Promise<StepCAStatus>;
  /**
   * Read a Server's SSH certificates.
   * state is none, pending, ready, failed or removed; enabled reports step-ca is used for SSH Logins.
   * `GET /api/servers/{id}/ssh` · requires any role.
   */
  readServerSSSHCertificates(id: string, query?: Query): Promise<SSHHost>;
  /**
   * Set up SSH certificates on a Server.
   * The Server must have run install.sh --ssh-certificates (its agent runs with -tunnel). Core signs a host certificate for the Server's host key (pinned on first setup), and its agent writes it with step-ca's user authority and the logins the SSH Login rules allow there, then reloads sshd. Core renews it with a third of its 30 days left. Needs a recent sign-in (step-up). Audited (ssh.host.setup).
   * `POST /api/servers/{id}/ssh` · requires administrator.
   */
  setUpSSHCertificatesOnServer(id: string): Promise<SSHHost>;
  /**
   * Configure a Server's SSH certificates.
   * requireSsh allows only SSH Login terminals on the Server (Host Shell terminals are refused and open ones close). Needs a recent sign-in (step-up). Audited.
   * `PUT /api/servers/{id}/ssh` · requires administrator.
   */
  configureServerSSSHCertificates(id: string, body: SSHHostInput): Promise<SSHHost>;
  /**
   * Remove SSH certificates from a Server.
   * The agent empties the user authorities and principals, so certificates log in no more; the record stays, marked removed. Needs a recent sign-in (step-up). Audited (ssh.host.remove).
   * `DELETE /api/servers/{id}/ssh` · requires administrator.
   */
  removeSSHCertificatesFromServer(id: string): Promise<SSHHost>;
  /**
   * List SSH Login rules.
   * Who (a user, a group or a role) may log in as which Unix logins, on Servers with any of serverTags (none: every Server).
   * `GET /api/ssh-logins` · requires administrator.
   */
  listSSHLoginRules(query?: Query): Promise<SSHLoginRule[]>;
  /**
   * Create an SSH Login rule.
   * logins are 1–32 Unix login names; root is allowed only where a rule names it. stepUp asks for a recent sign-in before such a login. Servers' principals follow within a minute. Needs a recent sign-in (step-up). Audited (ssh.login.rule.create).
   * `POST /api/ssh-logins` · requires administrator.
   */
  createSSHLoginRule(body: SSHLoginRuleInput): Promise<SSHLoginRule>;
  /**
   * Update an SSH Login rule.
   * Needs a recent sign-in (step-up). Audited (ssh.login.rule.update).
   * `PUT /api/ssh-logins/{id}` · requires administrator.
   */
  updateSSHLoginRule(id: string, body: SSHLoginRuleInput): Promise<SSHLoginRule>;
  /**
   * Remove an SSH Login rule.
   * Servers' principals follow within a minute. Needs a recent sign-in (step-up). Audited (ssh.login.rule.delete).
   * `DELETE /api/ssh-logins/{id}` · requires administrator.
   */
  removeSSHLoginRule(id: string): Promise<OK>;
  /**
   * List my SSH Logins on a Server.
   * server is the Server's ID. The logins the caller may use there, whether SSH Logins are enabled and the Server is set up, and requireSsh.
   * `GET /api/ssh-logins/mine` · requires any role.
   */
  listMySSHLoginsOnServer(query?: Query): Promise<SSHLoginsMine>;
  /**
   * List container registries.
   * Passwords, tokens and CA certificates are never returned; secretFile shows only the path on Core.
   * `GET /api/registries` · requires administrator.
   */
  listContainerRegistries(query?: Query): Promise<ContainerRegistry[]>;
  /**
   * Create a container registry.
   * provider dockerhub, ghcr, quay, gitlab, google, azure, ecr or custom. Give secret (stored encrypted) or secretFile (read on Core when used). environmentIds and groupIds (environment groups) limit the registry to those environments; both empty applies everywhere. An environment's own registry wins over a group's, which wins over a global one. One registry per address and scope.
   * `POST /api/registries` · requires administrator.
   */
  createContainerRegistry(body: ContainerRegistryInput): Promise<ContainerRegistry>;
  /**
   * Update a container registry.
   * Current version required. Omit secret or ca to keep them; an empty ca removes it. Send secretFile again to keep a file-based secret.
   * `PUT /api/registries/{id}` · requires administrator.
   */
  updateContainerRegistry(id: string, body: ContainerRegistryInput): Promise<ContainerRegistry>;
  /**
   * Delete a container registry.
   * Current version required. Later pulls of matching images go without credentials.
   * `DELETE /api/registries/{id}` · requires administrator.
   */
  deleteContainerRegistry(id: string, body: Version): Promise<OK>;
  /**
   * Test a container registry.
   * Signs in to the registry API from Core with the stored credentials; returns 502 with the reason when sign-in fails.
   * `POST /api/registries/{id}/test` · requires administrator.
   */
  testContainerRegistry(id: string): Promise<RegistryMessage>;
  /**
   * List registry repositories.
   * Uses the registry catalog, the Docker Hub account or Amazon ECR. Registries that do not list repositories return browsable=false; read tags for a known repository instead.
   * `GET /api/registries/{id}/repositories` · requires administrator.
   */
  listRegistryRepositories(id: string, query?: Query): Promise<RegistryRepositories>;
  /**
   * List repository tags.
   * Query repository=team/app. image is the reference to pull. At most 10 pages of 1000 tags.
   * `GET /api/registries/{id}/tags` · requires administrator.
   */
  listRepositoryTags(id: string, query?: Query): Promise<RegistryTags>;
  /**
   * List Procedures.
   * workspace filters by workspace ID.
   * `GET /api/procedures` · requires administrator.
   */
  listProcedures(query?: Query): Promise<Procedure[]>;
  /**
   * List Procedure targets.
   * `GET /api/procedures/targets` · requires administrator.
   */
  listProcedureTargets(query?: Query): Promise<ProcedureTarget[]>;
  /**
   * Create a Procedure.
   * Stages run sequentially; steps in a stage run in parallel. workspaceId places it (the default workspace when empty); names are unique per workspace.
   * `POST /api/procedures` · requires administrator.
   */
  createProcedure(body: Procedure): Promise<Procedure>;
  /**
   * Update a Procedure.
   * Current version required.
   * `PUT /api/procedures/{id}` · requires administrator.
   */
  updateProcedure(id: string, body: Procedure): Promise<Procedure>;
  /**
   * Delete a Procedure.
   * Current version required. Moves it to its workspace's trash; 409 while Schedules run it.
   * `DELETE /api/procedures/{id}` · requires administrator.
   */
  deleteProcedure(id: string, body: Version): Promise<OK>;
  /**
   * Queue a Procedure.
   * Current version required. Resolves immutable target snapshots at submission.
   * `POST /api/procedures/{id}/run` · requires administrator.
   */
  queueProcedure(id: string, body: Version): Promise<Job>;
  /**
   * Rotate a Procedure webhook secret.
   * Returned once.
   * `POST /api/procedures/{id}/webhook-secret` · requires administrator.
   */
  rotateProcedureWebhookSecret(id: string): Promise<Secret>;
  /**
   * Read Procedure child executions.
   * id is the parent job ID.
   * `GET /api/procedures/runs/{id}/children` · requires administrator.
   */
  readProcedureChildExecutions(id: string, query?: Query): Promise<Job[]>;
  /**
   * List Runbooks.
   * Runbooks in workspaces you belong to that you may read. workspace filters by workspace ID; deleted=true lists deleted Runbooks instead. Definitions are left out; each has its links, last run, open run count and can (run, edit).
   * `GET /api/runbooks` · requires any role.
   */
  listRunbooks(query?: Query): Promise<Runbook[]>;
  /**
   * Create a Runbook.
   * Workspace developers. name (unique per workspace), description, folderId, workspaceId (the default workspace when empty) and draft (steps). It starts as a draft; publish it to run it.
   * `POST /api/runbooks` · requires any role.
   */
  createRunbook(body: RunbookInput): Promise<Runbook>;
  /**
   * Suggest Runbooks.
   * incident (ID or number), stack or environment. Published Runbooks linked to it, best match first: alert type, then the Server, Stack or asset, then tags; with its runs. At most 10.
   * `GET /api/runbooks/suggest` · requires any role.
   */
  suggestRunbooks(query?: Query): Promise<RunbookSuggestions>;
  /**
   * Read a Runbook.
   * With the published definition, the draft and the links.
   * `GET /api/runbooks/{id}` · requires any role.
   */
  readRunbook(id: string, query?: Query): Promise<Runbook>;
  /**
   * Save a Runbook.
   * Workspace developers. name, description, folderId and draft (null keeps the draft). Current version required; 409 when it changed.
   * `PUT /api/runbooks/{id}` · requires any role.
   */
  saveRunbook(id: string, body: RunbookInput): Promise<Runbook>;
  /**
   * Delete a Runbook.
   * Marks it deleted: it, its versions and its runs are kept, and it can be restored. Current version required.
   * `DELETE /api/runbooks/{id}` · requires any role.
   */
  deleteRunbook(id: string, body: RunbookVersionRef): Promise<Runbook>;
  /**
   * Restore a Runbook.
   * Current version required.
   * `POST /api/runbooks/{id}/restore` · requires any role.
   */
  restoreRunbook(id: string, body: RunbookVersionRef): Promise<Runbook>;
  /**
   * Discard a Runbook's draft.
   * Current version required.
   * `DELETE /api/runbooks/{id}/draft` · requires any role.
   */
  discardRunbookSDraft(id: string, body: RunbookVersionRef): Promise<Runbook>;
  /**
   * Publish a Runbook's draft.
   * Workspace developers. The draft becomes the next version, with changeNote. Runs keep the version they started on. Current version required.
   * `POST /api/runbooks/{id}/publish` · requires any role.
   */
  publishRunbookSDraft(id: string, body: RunbookPublish): Promise<Runbook>;
  /**
   * List a Runbook's versions.
   * Newest first, without definitions.
   * `GET /api/runbooks/{id}/versions` · requires any role.
   */
  listRunbookSVersions(id: string, query?: Query): Promise<RunbookVersion[]>;
  /**
   * Read a Runbook version.
   * `GET /api/runbooks/{id}/versions/{version}` · requires any role.
   */
  readRunbookVersion(id: string, version: string, query?: Query): Promise<RunbookVersion>;
  /**
   * Replace a Runbook's links.
   * Workspace developers. links [{kind, ref}]: environment (a Server ID) and stack (IDs you can read), asset, tag, alert-type and alerter. At most 50. Links say where it is offered and what Alerter notifications link to.
   * `PUT /api/runbooks/{id}/links` · requires any role.
   */
  replaceRunbookSLinks(id: string, body: RunbookLinks): Promise<Runbook>;
  /**
   * Start a Runbook run.
   * Workspace operators. title (defaults to the Runbook, subject and incident), subjectKind environment or stack with subjectId (readable to you), incident (ID or number, readable to you). draft=true test-runs the draft (developers; never attached to an incident). 409 when nothing is published or the change calendar freezes it.
   * `POST /api/runbooks/{id}/runs` · requires any role.
   */
  startRunbookRun(id: string, body: RunbookStart): Promise<RunbookRun>;
  /**
   * List Runbook runs.
   * runbook, incident, subjectKind and subjectId, state (running, completed, failed, abandoned), workspace, limit (1–200, default 50). Newest first; test runs only with runbook.
   * `GET /api/runbook-runs` · requires any role.
   */
  listRunbookRuns(query?: Query): Promise<RunbookRunList>;
  /**
   * Read a Runbook run.
   * id is the UUID or the number (RUN-12 or 12). With the definition it runs, every step's state, attempts, participants and can (act, run).
   * `GET /api/runbook-runs/{id}` · requires any role.
   */
  readRunbookRun(id: string, query?: Query): Promise<RunbookRun>;
  /**
   * Read a Run step's output.
   * The masked output of the step's execution: live while it runs, the last 64 KiB afterwards. For those who may read the item it ran, or ran it.
   * `GET /api/runbook-runs/{id}/steps/{step}/output` · requires any role.
   */
  readRunStepSOutput(id: string, step: string, query?: Query): Promise<RunbookOutput>;
  /**
   * Act on a Runbook step.
   * action done (Instructions), answer (Checks: answer, note), input (Inputs: values; secret fields take a shared value's name), run (Run steps, as you, with your access; the change calendar may refuse), approval (ask for an Approval step's approval), retry (a failed step; the attempt is kept), cancel (a running step or a waiting approval), skip (note required unless optional) or assign (user). rev guards against stale writes (409). Responders on the run's incident may do manual steps as viewers.
   * `POST /api/runbook-runs/{id}/steps/{step}/{action}` · requires any role.
   */
  actOnRunbookStep(id: string, step: string, action: string, body: RunbookStepInput): Promise<RunbookRun>;
  /**
   * Finish a Runbook run.
   * Completed when every step is done or skipped; failed=true finishes it as failed. note is kept.
   * `POST /api/runbook-runs/{id}/finish` · requires any role.
   */
  finishRunbookRun(id: string, body: RunbookFinish): Promise<RunbookRun>;
  /**
   * Abandon a Runbook run.
   * Workspace operators. note (the reason) required. Cancels running steps and waiting approvals.
   * `POST /api/runbook-runs/{id}/abandon` · requires any role.
   */
  abandonRunbookRun(id: string, body: RunbookFinish): Promise<RunbookRun>;
  /**
   * List freeze windows.
   * archived=true lists archived ones instead. Each has on, the current occurrence and the next.
   * `GET /api/changes/freezes` · requires any role.
   */
  listFreezeWindows(query?: Query): Promise<Freeze[]>;
  /**
   * Create a freeze window.
   * Administrators and the Change management right. title, schedule (strategy manual, single, recurring-interval, recurring-weekday, recurring-day-of-month or cron, as planned maintenance), scope (everything, or servers, stacks, tags, environments: Server tags env:<name>), classes (deploys, updates, remediation, restores, automation, runbooks, other; empty is all; new freezes leave restores out), appliesTo (all or automatic), mode (block, approval or warn), deferred (wait or skip, for automatic changes), approval (workspace, groups, roles, allowSelf, expiresHours, passMinutes) and override (allowed, maxMinutes, requireIncident).
   * `POST /api/changes/freezes` · requires administrator.
   */
  createFreezeWindow(body: FreezeInput): Promise<Freeze>;
  /**
   * List the freeze windows on now.
   * For banners. Others than administrators see only the Servers and Stacks they may read.
   * `GET /api/changes/freezes/active` · requires any role.
   */
  listFreezeWindowsOnNow(query?: Query): Promise<Freeze[]>;
  /**
   * Read a freeze window.
   * `GET /api/changes/freezes/{id}` · requires any role.
   */
  readFreezeWindow(id: string, query?: Query): Promise<Freeze>;
  /**
   * Save a freeze window.
   * Administrators and the Change management right. As creating; version required, 409 when it changed or was archived.
   * `PUT /api/changes/freezes/{id}` · requires administrator.
   */
  saveFreezeWindow(id: string, body: FreezeInput): Promise<Freeze>;
  /**
   * Archive a freeze window.
   * Administrators and the Change management right. Freezes are never deleted, so the ledger keeps naming them.
   * `POST /api/changes/freezes/{id}/archive` · requires administrator.
   */
  archiveFreezeWindow(id: string): Promise<Freeze>;
  /**
   * Restore a freeze window.
   * Administrators and the Change management right.
   * `POST /api/changes/freezes/{id}/restore` · requires administrator.
   */
  restoreFreezeWindow(id: string): Promise<Freeze>;
  /**
   * Check a change against freeze windows.
   * kind (an execution kind such as compose.deploy) or class, with the servers and stacks it touches. outcome is allow, warn, block or approval, with the freezes, until, reason, canOverride and, for approval, change (the body of a change request). Nothing is recorded. Refused executions answer 423 (blocked) or 409 (approval-required) with the same decision.
   * `POST /api/changes/check` · requires any role.
   */
  checkChangeAgainstFreezeWindows(body: ChangeCheck): Promise<ChangeDecision>;
  /**
   * Read the change calendar.
   * from and to (dates or RFC 3339 times, at most 92 days; the last and next week by default), servers, stacks and classes filter (comma-separated), sources (events, planned, bands). Past changes from the ledger, planned changes (Schedules, runs waiting for a window, waiting GitOps automations, open Runbook runs) with what a freeze will do to them, freeze occurrences, maintenance and allow windows, change requests and overrides. Changes touching what you cannot read are left out.
   * `GET /api/changes/calendar` · requires any role.
   */
  readChangeCalendar(query?: Query): Promise<ChangeCalendar>;
  /**
   * List changes.
   * The ledger, newest first: allowed, warned, approved, overridden, blocked, deferred and skipped changes. before (the at of the last one seen), limit (1–500, default 100), decision, servers, stacks, classes.
   * `GET /api/changes/events` · requires any role.
   */
  listChanges(query?: Query): Promise<ChangeEvent[]>;
  /**
   * List change requests.
   * state filters. Yours, and those touching only what you may read.
   * `GET /api/changes/requests` · requires any role.
   */
  listChangeRequests(query?: Query): Promise<ChangeRequest[]>;
  /**
   * Ask to make a change during a freeze.
   * The change a refusal described (its decision.change) and reason (10 to 2000 characters). Opens an approval of kind change with the freeze's approvers; once approved, the same change may be started once within the freeze's pass time. 409 when no freeze holds it for approval now.
   * `POST /api/changes/requests` · requires any role.
   */
  askToMakeChangeDuringFreeze(body: ChangeRequestInput): Promise<ChangeRequest>;
  /**
   * Cancel a change request.
   * The requester or an administrator; closes its approval.
   * `POST /api/changes/requests/{id}/cancel` · requires any role.
   */
  cancelChangeRequest(id: string): Promise<ChangeRequest>;
  /**
   * List freeze overrides.
   * active=true lists those on now.
   * `GET /api/changes/overrides` · requires any role.
   */
  listFreezeOverrides(query?: Query): Promise<ChangeOverride[]>;
  /**
   * Override freeze windows.
   * Emergency override: administrators (unless duties are separated) and the Freeze override right. freezeIds (empty: every blocking freeze on now that overlaps scope), scope, classes, minutes (up to the freezes' maximum, default 60), reason (10 to 2000 characters) and incident (ID or number; required when a freeze says so). Audited, sent to Alerters (alert type change_freeze) and the incident's timeline.
   * `POST /api/changes/overrides` · requires administrator.
   */
  overrideFreezeWindows(body: ChangeOverrideInput): Promise<ChangeOverride>;
  /**
   * Revoke a freeze override.
   * Administrators and the Freeze override right. Ends it now.
   * `POST /api/changes/overrides/{id}/revoke` · requires administrator.
   */
  revokeFreezeOverride(id: string): Promise<ChangeOverride>;
  /**
   * Say whether an Action makes changes.
   * makesChanges (true by default). Runs of Actions that do not make changes are never held by freeze windows.
   * `PUT /api/changes/actions/{id}` · requires administrator.
   */
  sayWhetherActionMakesChanges(id: string, body: ChangeAction): Promise<ChangeAction>;
  /**
   * List Flows.
   * workspace filters by workspace ID. Definitions are omitted; each Flow has its latest run.
   * `GET /api/flows` · requires administrator.
   */
  listFlows(query?: Query): Promise<Flow[]>;
  /**
   * Create a Flow.
   * definition is an OpenFlow document. Saving checks it and resolves its Actions, subflows and inline scripts' runtime settings; 400 lists every problem. workspaceId places it; names are unique per workspace.
   * `POST /api/flows` · requires administrator.
   */
  createFlow(body: FlowInput): Promise<Flow>;
  /**
   * List Flow step languages.
   * OpenFlow languages and the Action runtimes they run on.
   * `GET /api/flows/languages` · requires administrator.
   */
  listFlowStepLanguages(query?: Query): Promise<FlowLanguage[]>;
  /**
   * Check a Flow definition.
   * Problems that would stop it saving or running; empty when there are none.
   * `POST /api/flows/check` · requires administrator.
   */
  checkFlowDefinition(body: FlowCheck): Promise<FlowProblems>;
  /**
   * Test a Flow definition.
   * Runs a definition without saving it, as a test run: mocked steps return their pinned results. flowId names the saved Flow it belongs to, if any.
   * `POST /api/flows/test` · requires administrator.
   */
  testFlowDefinition(body: FlowTest): Promise<Job>;
  /**
   * Read an OpenFlow document.
   * Parses OpenFlow JSON or YAML for importing, with the problems found.
   * `POST /api/flows/openflow` · requires administrator.
   */
  readOpenFlowDocument(body: FlowText): Promise<FlowParsed>;
  /**
   * Read a Flow.
   * With its definition; inline scripts are encrypted at rest.
   * `GET /api/flows/{id}` · requires administrator.
   */
  readFlow(id: string, query?: Query): Promise<Flow>;
  /**
   * Update a Flow.
   * Current version required.
   * `PUT /api/flows/{id}` · requires administrator.
   */
  updateFlow(id: string, body: FlowInput): Promise<Flow>;
  /**
   * Delete a Flow.
   * Current version required. Moves it to its workspace's trash; 409 while Schedules run it.
   * `DELETE /api/flows/{id}` · requires administrator.
   */
  deleteFlow(id: string, body: Version): Promise<OK>;
  /**
   * Export a Flow.
   * The OpenFlow document; ?format=yaml returns YAML.
   * `GET /api/flows/{id}/openflow` · requires administrator.
   */
  exportFlow(id: string, query?: Query): Promise<OpenFlow>;
  /**
   * Run a Flow.
   * Current version required. input is checked against the Flow's schema (400 lists what is wrong). Script and Action steps run as child executions; one run per Flow at a time.
   * `POST /api/flows/{id}/run` · requires administrator.
   */
  runFlow(id: string, body: FlowRunInput): Promise<Job>;
  /**
   * Run a Flow and wait for its result.
   * Waits up to timeoutSeconds (default 60, at most 300): 200 with the result when the run finished, or with the early result (early true) when its early-return step finished; 202 with the job otherwise.
   * `POST /api/flows/{id}/call` · requires administrator.
   */
  runFlowAndWaitForItsResult(id: string, body: FlowCall): Promise<FlowCallResult>;
  /**
   * List Flow runs.
   * Latest 50 runs and test runs.
   * `GET /api/flows/{id}/runs` · requires administrator.
   */
  listFlowRuns(id: string, query?: Query): Promise<FlowRunInfo[]>;
  /**
   * Read a Flow run.
   * Its steps (loop iterations as id[n]/step, subflow steps as sub>step) with states, attempts, child executions and results, the result and early result, and the definition it ran.
   * `GET /api/flow-runs/{job}` · requires administrator.
   */
  readFlowRun(job: string, query?: Query): Promise<FlowRun>;
  /**
   * List schedules.
   * workspace filters by workspace ID; target=action:<id>, flow:<id> or procedure:<id> lists one item's Schedules, the primary one first.
   * `GET /api/schedules` · requires administrator.
   */
  listSchedules(query?: Query): Promise<Schedule[]>;
  /**
   * Create a schedule.
   * kind cron (five-field expression in an IANA timezone) or once (at runAt); missedPolicy skip or once. Give procedureId, flowId or actionId; Flows and Actions take args. primary makes it the item's primary Schedule. checkActionId runs first: false skips, a list (or {items, state}) starts one run per item with the item's fields as arguments, and its state comes back next time. errorHandlerId runs after a failed occurrence, recoveryHandlerId after the next success. A schedule lives in its target's workspace; names are unique per workspace.
   * `POST /api/schedules` · requires administrator.
   */
  createSchedule(body: ScheduleInput): Promise<IDVersion>;
  /**
   * Update a schedule.
   * Current version required. Saving resets the next-run cursor.
   * `PUT /api/schedules/{id}` · requires administrator.
   */
  updateSchedule(id: string, body: ScheduleInput): Promise<IDVersion>;
  /**
   * Delete a schedule.
   * Current version required. Moves it to its workspace's trash.
   * `DELETE /api/schedules/{id}` · requires administrator.
   */
  deleteSchedule(id: string, body: Version): Promise<OK>;
  /**
   * List workspaces.
   * Administrators see every workspace (role owner); others see the workspaces they are members of, with their role.
   * `GET /api/workspaces` · requires any role.
   */
  listWorkspaces(query?: Query): Promise<Workspace[]>;
  /**
   * Read every workspace's settings.
   * Every workspace with its colour, trash retention, items, members and workspace admins; the defaults new workspaces start with; and whether the caller is a super administrator, who alone changes them.
   * `GET /api/instance/workspaces` · requires administrator.
   */
  readEveryWorkspaceSSettings(query?: Query): Promise<InstanceWorkspaces>;
  /**
   * Change settings across workspaces.
   * Super administrators. In every workspace listed (ids, 1–500), in one transaction: set color and trashDays (1–365) when given, add or re-role addMembers (people who are not administrators), and remove removeMembers (who also leave its groups and stop owning its folders). One audit record per workspace (instance.workspaces.change).
   * `PUT /api/instance/workspaces` · requires administrator.
   */
  changeSettingsAcrossWorkspaces(body: InstanceWorkspacesChange): Promise<InstanceWorkspacesChanged>;
  /**
   * Change the defaults of new workspaces.
   * Super administrators. The colour, trash retention and members (with their roles) a new workspace starts with, when its creator leaves them out. Current version required (0 before any were set; 409 otherwise). Audited.
   * `PUT /api/instance/workspace-defaults` · requires administrator.
   */
  changeDefaultsOfNewWorkspaces(body: WorkspaceDefaults): Promise<InstanceWorkspaces>;
  /**
   * Create a workspace.
   * Names are unique, 1–80 characters, without a slash. color is one of cyan, magenta, green, amber, blue, violet, red or gray. trashDays 1–365 (default 30).
   * `POST /api/workspaces` · requires administrator.
   */
  createWorkspace(body: WorkspaceInput): Promise<Workspace>;
  /**
   * Search workspace content.
   * q (2–200 characters) matches names, descriptions, tags, folders, Action scripts and arguments, Procedure definitions and Schedule timing in the workspaces you can see. workspace narrows it to one ID; kind to action, procedure or schedule. Up to 200 items, five matches each, with line numbers in scripts.
   * `GET /api/workspaces/search` · requires any role.
   */
  searchWorkspaceContent(query?: Query): Promise<WorkspaceSearchResult[]>;
  /**
   * Read a workspace.
   * Members and administrators; others get 404.
   * `GET /api/workspaces/{id}` · requires any role.
   */
  readWorkspace(id: string, query?: Query): Promise<Workspace>;
  /**
   * Update a workspace.
   * Workspace administrators and administrators. Current version required.
   * `PUT /api/workspaces/{id}` · requires any role.
   */
  updateWorkspace(id: string, body: WorkspaceInput): Promise<Workspace>;
  /**
   * Delete a workspace.
   * Only empty workspaces; their folders, members, invitations and trash go with them. The default workspace stays.
   * `DELETE /api/workspaces/{id}` · requires administrator.
   */
  deleteWorkspace(id: string, body: Version): Promise<OK>;
  /**
   * List workspace members.
   * Members and administrators. Pending invitations are listed for those who manage the workspace.
   * `GET /api/workspaces/{id}/members` · requires any role.
   */
  listWorkspaceMembers(id: string, query?: Query): Promise<WorkspaceMembers>;
  /**
   * Change a member's role.
   * Workspace administrators and administrators. role is admin (manages members, invitations, settings, folders and permissions, and every item), developer (creates, edits, tests, deploys and runs items), operator (runs items and reads their runs) or viewer (reads).
   * `PUT /api/workspaces/{id}/members/{user}` · requires any role.
   */
  changeMemberSRole(id: string, user: string, body: WorkspaceRole): Promise<OK>;
  /**
   * Remove a workspace member.
   * Workspace administrators and administrators; members can remove themselves to leave.
   * `DELETE /api/workspaces/{id}/members/{user}` · requires any role.
   */
  removeWorkspaceMember(id: string, user: string): Promise<OK>;
  /**
   * Invite an account to a workspace.
   * Workspace administrators and administrators. username is an existing active account's exact user name; administrators already have every workspace. Expires after 14 days; inviting again renews it.
   * `POST /api/workspaces/{id}/invitations` · requires any role.
   */
  inviteAccountToWorkspace(id: string, body: WorkspaceInvitationInput): Promise<WorkspaceInvitation>;
  /**
   * Revoke a workspace invitation.
   * Workspace administrators and administrators.
   * `DELETE /api/workspaces/{id}/invitations/{invitation}` · requires any role.
   */
  revokeWorkspaceInvitation(id: string, invitation: string): Promise<OK>;
  /**
   * List your workspace invitations.
   * Pending, unexpired invitations for the signed-in account.
   * `GET /api/invitations` · requires any role.
   */
  listYourWorkspaceInvitations(query?: Query): Promise<WorkspaceInvitation[]>;
  /**
   * Accept a workspace invitation.
   * Makes you a member with the invited role.
   * `POST /api/invitations/{invitation}/accept` · requires any role.
   */
  acceptWorkspaceInvitation(invitation: string): Promise<WorkspaceJoined>;
  /**
   * Decline a workspace invitation.
   * `POST /api/invitations/{invitation}/decline` · requires any role.
   */
  declineWorkspaceInvitation(invitation: string): Promise<WorkspaceJoined>;
  /**
   * List folders.
   * Members and administrators. canManage reports whether you may change each folder.
   * `GET /api/workspaces/{id}/folders` · requires any role.
   */
  listFolders(id: string, query?: Query): Promise<WorkspaceFolder[]>;
  /**
   * Create a folder.
   * Workspace administrators and administrators. owners are member user IDs who manage the folder, edit its items and share it with the workspace administrators. restricted hides its items from members who are not workspace administrators, owners or named in its permissions.
   * `POST /api/workspaces/{id}/folders` · requires any role.
   */
  createFolder(id: string, body: WorkspaceFolderInput): Promise<WorkspaceFolder>;
  /**
   * Update a folder.
   * Workspace administrators, administrators and the folder's owners. Current version required.
   * `PUT /api/workspaces/{id}/folders/{folder}` · requires any role.
   */
  updateFolder(id: string, folder: string, body: WorkspaceFolderInput): Promise<WorkspaceFolder>;
  /**
   * Delete a folder.
   * Workspace administrators, administrators and the folder's owners; only empty folders.
   * `DELETE /api/workspaces/{id}/folders/{folder}` · requires any role.
   */
  deleteFolder(id: string, folder: string, body: Version): Promise<OK>;
  /**
   * List workspace items.
   * Members and administrators. Actions, Procedures and Schedules with folder, tags, modification time and last run. Filters: kind, folder (an ID or none), tag, q (names and descriptions).
   * `GET /api/workspaces/{id}/items` · requires any role.
   */
  listWorkspaceItems(id: string, query?: Query): Promise<WorkspaceItem[]>;
  /**
   * Read a workspace item.
   * Members and administrators: the definition (an Action's script and default arguments, a Flow's OpenFlow document, a Procedure's stages, a Schedule's timing) and its latest 20 runs. Webhook secrets are never included.
   * `GET /api/workspaces/{id}/items/{kind}/{item}` · requires any role.
   */
  readWorkspaceItem(id: string, kind: string, item: string, query?: Query): Promise<WorkspaceItemDetail>;
  /**
   * Put an item in a folder.
   * Workspace administrators, administrators and people who may edit the item. folderId null takes it out of its folder.
   * `PUT /api/workspaces/{id}/items/{kind}/{item}/folder` · requires any role.
   */
  putItemInFolder(id: string, kind: string, item: string, body: WorkspaceFolderAssignment): Promise<OK>;
  /**
   * Read a workspace's error handler.
   * Workspace administrators and administrators. The Action that runs when an Action or Flow of the workspace fails, whether test runs count, the items left out, who set it and since when, and the last 20 failures it handled with the handler run each started (or why none started).
   * `GET /api/workspaces/{id}/error-handler` · requires any role.
   */
  readWorkspaceSErrorHandler(id: string, query?: Query): Promise<WorkspaceErrorHandler>;
  /**
   * Set a workspace's error handler.
   * Administrators: the handler runs as whoever sets it. actionId must be an Action of the workspace; "" removes the handler. skip lists action:<id> and flow:<id> items whose failures are not handled. The handler gets workspace, workspaceId, kind, itemId, item, job, startedBy, startedAt, finishedAt and error (the end of the run's output). Each failed run (not Flow steps or Procedure stages, not the handler's own runs, not test runs unless includeTests) starts it once. Current version required (0 when none is set). Audited.
   * `PUT /api/workspaces/{id}/error-handler` · requires administrator.
   */
  setWorkspaceSErrorHandler(id: string, body: WorkspaceErrorHandlerInput): Promise<WorkspaceErrorHandler>;
  /**
   * List folder and item permissions.
   * Members. target limits it to one folder or item.
   * `GET /api/workspaces/{id}/permissions` · requires any role.
   */
  listFolderAndItemPermissions(id: string, query?: Query): Promise<WorkspacePermission[]>;
  /**
   * Share a folder or item.
   * Workspace administrators and the owners of the folder (or of the item's folder). principal is a member (user:<id>) or a workspace group (group:<id>); level read, run or write. Permissions raise a member's role on the folder's items or the item, and open restricted folders. Sharing again changes the level.
   * `POST /api/workspaces/{id}/permissions` · requires any role.
   */
  shareFolderOrItem(id: string, body: WorkspacePermissionInput): Promise<OK>;
  /**
   * Remove a folder or item permission.
   * Workspace administrators and the folder's owners.
   * `DELETE /api/workspaces/{id}/permissions/{permission}` · requires any role.
   */
  removeFolderOrItemPermission(id: string, permission: string): Promise<OK>;
  /**
   * List a workspace's shared values.
   * Members. The shared variables and secrets the workspace's developers may bind in Actions, Flow steps and app tables; never their values.
   * `GET /api/workspaces/{id}/shared-values` · requires any role.
   */
  listWorkspaceSSharedValues(id: string, query?: Query): Promise<WorkspaceSharedValues>;
  /**
   * Choose a workspace's shared values.
   * Administrators acting with their own role. Replaces the list; version is the workspace's (409 when it changed).
   * `PUT /api/workspaces/{id}/shared-values` · requires administrator.
   */
  chooseWorkspaceSSharedValues(id: string, body: WorkspaceSharedValuesInput): Promise<WorkspaceSharedValues>;
  /**
   * Move an item to another workspace.
   * Leaves its folder behind. A Procedure takes its Schedules along; a Schedule moves with its Procedure (409). 409 when a name is taken in the destination.
   * `POST /api/workspaces/{id}/items/{kind}/{item}/move` · requires administrator.
   */
  moveItemToAnotherWorkspace(id: string, kind: string, item: string, body: WorkspaceMove): Promise<WorkspaceMoveResult>;
  /**
   * Read a workspace run.
   * Members and administrators: an execution of one of the workspace's Actions or Procedures, with its output.
   * `GET /api/workspaces/{id}/runs/{job}` · requires any role.
   */
  readWorkspaceRun(id: string, job: string, query?: Query): Promise<Job>;
  /**
   * List the trash.
   * Members and administrators. Deleted items, newest first, with when each is removed for good.
   * `GET /api/workspaces/{id}/trash` · requires any role.
   */
  listTrash(id: string, query?: Query): Promise<WorkspaceTrashEntry[]>;
  /**
   * Restore a deleted item.
   * Restores it with its ID, tags and run history. A folder that no longer exists is dropped; Schedules come back disabled and need their Procedure (409). 409 when its name is taken.
   * `POST /api/workspaces/{id}/trash/{entry}/restore` · requires administrator.
   */
  restoreDeletedItem(id: string, entry: string): Promise<WorkspaceItem>;
  /**
   * Delete an item for good.
   * Also removes its tags.
   * `DELETE /api/workspaces/{id}/trash/{entry}` · requires administrator.
   */
  deleteItemForGood(id: string, entry: string): Promise<OK>;
  /**
   * Preview schedule occurrences.
   * Returns the next five occurrences.
   * `POST /api/schedules/preview` · requires administrator.
   */
  previewScheduleOccurrences(body: SchedulePreview): Promise<Timestamp[]>;
  /**
   * Read schedule history.
   * Latest 100 recorded occurrences.
   * `GET /api/schedules/{id}/history` · requires administrator.
   */
  readScheduleHistory(id: string, query?: Query): Promise<Occurrence[]>;
  /**
   * List executions.
   * Newest first, 50 per page; nextCursor=0 ends pagination.
   * `GET /api/jobs` · requires administrator.
   */
  listExecutions(query?: Query): Promise<JobPage>;
  /**
   * Read an execution and output.
   * Output is bounded and may contain workload secrets.
   * `GET /api/jobs/{id}` · requires administrator.
   */
  readExecutionAndOutput(id: string, query?: Query): Promise<Job>;
  /**
   * Cancel an execution.
   * Running work receives a cancellation request; terminal jobs return 409.
   * `POST /api/jobs/{id}/cancel` · requires administrator.
   */
  cancelExecution(id: string): Promise<Job>;
  /**
   * Read telemetry settings.
   * Whether anonymous telemetry is on (off by default), the collector, when it last sent and the last report.
   * `GET /api/telemetry` · requires administrator.
   */
  readTelemetrySettings(query?: Query): Promise<Telemetry>;
  /**
   * Turn telemetry on or off.
   * collector must be https. Turning it on makes a random installation ID; turning it off forgets it. Current version required.
   * `PUT /api/telemetry` · requires administrator.
   */
  turnTelemetryOnOrOff(body: TelemetryInput): Promise<Telemetry>;
  /**
   * Preview the telemetry report.
   * Exactly what would be sent: the installation ID, version, OS, architecture, database major version, bucketed counts, agent platforms and features in use.
   * `GET /api/telemetry/preview` · requires administrator.
   */
  previewTelemetryReport(query?: Query): Promise<TelemetryReport>;
  /**
   * Send a telemetry report now.
   * Does nothing while telemetry is off; 502 with why when the collector refuses it.
   * `POST /api/telemetry/send` · requires administrator.
   */
  sendTelemetryReportNow(): Promise<Telemetry>;
  /**
   * Read OpenTelemetry export settings.
   * Whether traces and service logs go to an OpenTelemetry collector (off by default), its OTLP/HTTP endpoint, the names of the headers sent to it (values are never shown), the service name, the sample ratio, and this Core's exported and dropped spans and log records with the last export and error.
   * `GET /api/opentelemetry` · requires administrator.
   */
  readOpenTelemetryExportSettings(query?: Query): Promise<OpenTelemetry>;
  /**
   * Change OpenTelemetry export.
   * endpoint is the collector's OTLP/HTTP base address (traces to /v1/traces, logs to /v1/logs, JSON encoding). headers (up to 20) are sealed; an empty value keeps the stored one, and leaving a header out removes it. sampleRatio 0–1 applies to traces Core starts; traces with a sampled traceparent follow their caller. Current version required (409). Audited.
   * `PUT /api/opentelemetry` · requires administrator.
   */
  changeOpenTelemetryExport(body: OpenTelemetryInput): Promise<OpenTelemetry>;
  /**
   * Send a test trace and log.
   * Sends a span and a log record now, whatever the sample ratio; 502 with the collector's answer when it refuses, 409 while export is off.
   * `POST /api/opentelemetry/test` · requires administrator.
   */
  sendTestTraceAndLog(): Promise<OpenTelemetry>;
  /**
   * Read Prometheus metrics settings.
   * Whether GET /metrics answers (off by default), whether a scrape token was issued and when, whether scrapes from this machine need no token, the networks scrapes may come from, and this Core's last scrape.
   * `GET /api/metrics/settings` · requires administrator.
   */
  readPrometheusMetricsSettings(query?: Query): Promise<MetricsSettings>;
  /**
   * Change Prometheus metrics settings.
   * Turning metrics on needs a scrape token or loopback scrapes. networks are CIDR ranges or addresses (at most 32); when set, scrapes from elsewhere are refused even with the token. Current version required (409 otherwise). Audited.
   * `PUT /api/metrics/settings` · requires administrator.
   */
  changePrometheusMetricsSettings(body: MetricsSettingsInput): Promise<MetricsSettings>;
  /**
   * Issue a scrape token.
   * Returns a new wmm_ token once, replacing any earlier one; scrapers send it as Authorization: Bearer. Only its SHA-256 digest is stored. Audited.
   * `POST /api/metrics/token` · requires administrator.
   */
  issueScrapeToken(): Promise<MetricsToken>;
  /**
   * Revoke the scrape token.
   * Scrapes with the token stop; metrics turn off unless scrapes from this machine are allowed. Audited.
   * `DELETE /api/metrics/token` · requires administrator.
   */
  revokeScrapeToken(): Promise<MetricsSettings>;
  /**
   * Preview the metrics.
   * Exactly what GET /metrics returns now, in the Prometheus text format.
   * `GET /api/metrics/preview` · requires administrator.
   */
  previewMetrics(query?: Query): Promise<MetricsText>;
  /**
   * Export the instance configuration.
   * The instance and worker configuration as a YAML document (apiVersion wemanageit.io/v1, kind Instance): general, executions, serviceLogs and monitoring settings, and every worker group. Secrets and tokens are never in it. format=yaml returns the YAML itself instead of {document}.
   * `GET /api/instance/config` · requires administrator.
   */
  exportInstanceConfiguration(query?: Query): Promise<InstanceConfig>;
  /**
   * Plan an instance configuration.
   * What applying document would change, field by field, without changing anything. Sections left out are not managed; listed worker groups are created or updated, others kept, or deleted with prune. 400 with problems for an invalid document (unknown sections or fields, wrong apiVersion or kind, unnamed or repeated groups).
   * `POST /api/instance/config/plan` · requires administrator.
   */
  planInstanceConfiguration(body: InstanceConfigInput): Promise<InstanceConfigPlan>;
  /**
   * Apply an instance configuration.
   * Makes the planned changes through the same operations as the UI (validated and audited each), settings first, then worker groups created, updated and (with prune) deleted. 422 with each refused change's error when any failed; the others still apply. Audited as instance.config.apply.
   * `POST /api/instance/config/apply` · requires administrator.
   */
  applyInstanceConfiguration(body: InstanceConfigInput): Promise<InstanceConfigPlan>;
  /**
   * Read versions.
   * Core's version, the newest release from the release feed (update available, current or unknown for development builds and before a check), and each agent's reported version and platform (current, behind, ahead or unknown).
   * `GET /api/versions` · requires administrator.
   */
  readVersions(query?: Query): Promise<Versions>;
  /**
   * Save the release feed.
   * feed is an https latest-release API in GitLab's or GitHub's format; autoCheck checks it daily. token (write-only, sealed) is sent to the feed as a bearer token, for a private project; clearToken removes it, and moving the feed to another host without a new token forgets it. Current version required.
   * `PUT /api/versions/settings` · requires administrator.
   */
  saveReleaseFeed(body: VersionSettings): Promise<Versions>;
  /**
   * Check for a new release.
   * Asks the release feed once, sending nothing about this installation but its access token when one is set. A feed that fails is recorded: 200 with latest.error saying what came back (HTTP status, not JSON, empty, redirected). 400 when no feed is set.
   * `POST /api/versions/check` · requires administrator.
   */
  checkForNewRelease(): Promise<Versions>;
  /**
   * Upgrade Core in place.
   * When a newer release is known and Core runs in a container on the :latest (or untagged) image with the Docker socket mounted (409 with why otherwise, or while another upgrade runs). Backs up the database first when backup is set, pulls the image with the Registries credentials that apply everywhere, and starts a helper container from it that replaces Core, waits until it is healthy, and restores the previous container when it is not. Poll the upgrade, then /readyz, until the new version answers. Audited.
   * `POST /api/versions/upgrade/core` · requires administrator.
   */
  upgradeCoreInPlace(body: VersionUpgradeCore): Promise<Job>;
  /**
   * Upgrade agents in place.
   * Agents on the :latest image, and agents that run as the systemd service (upgrade.method native), one at a time, through each agent: pulls the image on its server and starts a helper that replaces the agent, or sends the binary the signed release names, which the agent checks against the release key it carries and swaps with a helper that rolls back if the new agent does not reach Core within 5 minutes; then waits for it to reconnect with the new version, and stops at the first that does not upgrade (rolled-back when the previous version runs again). 409 while Core is older than the newest release, for an agent that cannot be upgraded here (with why), or while another upgrade runs. Audited.
   * `POST /api/versions/upgrade/agents` · requires administrator.
   */
  upgradeAgentsInPlace(body: VersionUpgradeAgents): Promise<Job>;
  /**
   * Read an upgrade.
   * Its status (running, succeeded, failed, rolled-back or skipped), stage (queued, backup, pull, restart, reconnect, done) and log.
   * `GET /api/versions/upgrades/{id}` · requires administrator.
   */
  readUpgrade(id: string, query?: Query): Promise<VersionUpgrade>;
  /**
   * Read the jobs dispatcher's status.
   * Whether this Core leads the dispatcher and is starting executions: state (starting, running, standby, failing or stopped), the session holding its lock in standby, restarts, running executions, stopped handlers that have not returned, and running executions found with nothing running them; ok, problem and action say what is wrong and what to do.
   * `GET /api/jobs/health` · requires administrator.
   */
  readJobsDispatcherSStatus(query?: Query): Promise<JobDispatcher>;
  /**
   * Summarize the execution queue.
   * Running and pending counts, shared slot use, the last 24 hours (outcomes, success rate, 95th percentile duration), unresolved failures, the dispatcher's status (as GET /api/jobs/health), why each of the first 25 pending executions in line waits, and the kinds, people and tags of the last 30 days.
   * `GET /api/jobs/summary` · requires administrator.
   */
  summarizeExecutionQueue(query?: Query): Promise<JobSummary>;
  /**
   * Read execution settings.
   * `GET /api/jobs/settings` · requires administrator.
   */
  readExecutionSettings(query?: Query): Promise<JobSettings>;
  /**
   * Prune run history now.
   * Deletes finished runs past their retention periods, as the hourly pruning does, and returns how many.
   * `POST /api/jobs/prune` · requires administrator.
   */
  pruneRunHistoryNow(): Promise<PruneCount>;
  /**
   * Save execution settings.
   * concurrency 1–32; timeoutMinutes 1–1440; retentionDays keeps runs that succeeded without interruption and problemRetentionDays keeps failed, cancelled and interrupted runs, 0–3650 days each (0 keeps them forever; problemRetentionDays unset follows retentionDays); coreTags are the worker tags Core itself runs. Pausing prevents new dispatch.
   * `PUT /api/jobs/settings` · requires administrator.
   */
  saveExecutionSettings(body: JobSettings): Promise<JobSettings>;
  /**
   * Read execution details.
   * Inputs with secret arguments shown as [secret], and the structured result, of Action runs.
   * `GET /api/jobs/{id}/details` · requires administrator.
   */
  readExecutionDetails(id: string, query?: Query): Promise<JobDetails>;
  /**
   * Mark a failed run resolved.
   * Only failed or cancelled runs; resolved=false reopens it. The run's outcome is unchanged.
   * `POST /api/jobs/{id}/resolve` · requires administrator.
   */
  markFailedRunResolved(id: string, body: JobResolve): Promise<Job>;
  /**
   * List a run's public links.
   * Active links only; the tokens are never shown again.
   * `GET /api/jobs/{id}/links` · requires administrator.
   */
  listRunSPublicLinks(id: string, query?: Query): Promise<RunLink[]>;
  /**
   * Share a run with a public link.
   * hours 1–720 (24 by default). Refused when the run's workspace restricts public links, unless you bypass its rules.
   * `POST /api/jobs/{id}/links` · requires administrator.
   */
  shareRunWithPublicLink(id: string, body: RunLinkInput): Promise<RunLink>;
  /**
   * Revoke a run's public links.
   * `DELETE /api/jobs/{id}/links` · requires administrator.
   */
  revokeRunSPublicLinks(id: string): Promise<Revoked>;
  /**
   * Restart a Flow run from a step.
   * from is a top-level step; the steps before it keep their results. latest runs the Flow's saved version.
   * `POST /api/flow-runs/{job}/restart` · requires administrator.
   */
  restartFlowRunFromStep(job: string, body: FlowRestart): Promise<Job>;
  /**
   * Read service logs.
   * Core's and workers' log lines, newest first, 200 per page. Filter by source, level, q (text), from and to (RFC 3339); before pages by id.
   * `GET /api/service-logs` · requires administrator.
   */
  readServiceLogs(query?: Query): Promise<ServiceLogLine[]>;
  /**
   * List service log sources.
   * core and one per worker.
   * `GET /api/service-logs/sources` · requires administrator.
   */
  listServiceLogSources(query?: Query): Promise<Names>;
  /**
   * Read service log settings.
   * `GET /api/service-logs/settings` · requires administrator.
   */
  readServiceLogSettings(query?: Query): Promise<ServiceLogSettings>;
  /**
   * Save service log settings.
   * retentionDays 1–365.
   * `PUT /api/service-logs/settings` · requires administrator.
   */
  saveServiceLogSettings(body: ServiceLogSettings): Promise<ServiceLogSettings>;
  /**
   * Read the service log archive.
   * Where service logs are archived (S3-compatible storage), whether a secret key is stored (never shown), the end of the last archived hour, the last run, objects written and the last error.
   * `GET /api/service-logs/archive` · requires administrator.
   */
  readServiceLogArchive(query?: Query): Promise<ServiceLogArchive>;
  /**
   * Change the service log archive.
   * Turning it on writes and deletes a probe object first; 400 with the storage's answer when it refuses. An empty secretKey keeps the stored one (sealed); clearSecret removes it. Archiving starts from the oldest line kept. Current version required (409). Audited.
   * `PUT /api/service-logs/archive` · requires administrator.
   */
  changeServiceLogArchive(body: ServiceLogArchiveInput): Promise<ServiceLogArchive>;
  /**
   * Archive service logs now.
   * Writes every complete hour not archived yet (up to 48) as <prefix>/service-logs/YYYY/MM/DD/HH.jsonl.gz (UTC, gzip-compressed JSON lines of at, source, level and message). Core also does this every ten minutes. 502 when the storage refuses.
   * `POST /api/service-logs/archive/run` · requires administrator.
   */
  archiveServiceLogsNow(): Promise<ServiceLogArchive>;
  /**
   * List worker groups.
   * With their workers, and the pending and running work for their tags.
   * `GET /api/worker-groups` · requires administrator.
   */
  listWorkerGroups(query?: Query): Promise<WorkerGroup[]>;
  /**
   * Create a worker group.
   * Tags route Actions and Flow steps to its workers; dedicated limits it to one Action.
   * `POST /api/worker-groups` · requires administrator.
   */
  createWorkerGroup(body: WorkerGroup): Promise<WorkerGroup>;
  /**
   * Update a worker group.
   * Current version required.
   * `PUT /api/worker-groups/{name}` · requires administrator.
   */
  updateWorkerGroup(name: string, body: WorkerGroup): Promise<WorkerGroup>;
  /**
   * Delete a worker group.
   * Its workers stop being able to claim work.
   * `DELETE /api/worker-groups/{name}` · requires administrator.
   */
  deleteWorkerGroup(name: string, body: Version): Promise<OK>;
  /**
   * Issue a worker group token.
   * Shown once; replaces the previous token.
   * `POST /api/worker-groups/{name}/token` · requires administrator.
   */
  issueWorkerGroupToken(name: string): Promise<WorkerToken>;
  /**
   * Read a worker group's events.
   * Starts, losses, scaling and script results, newest first.
   * `GET /api/worker-groups/{name}/events` · requires administrator.
   */
  readWorkerGroupSEvents(name: string, query?: Query): Promise<WorkerEvent[]>;
  /**
   * Read the execution queue.
   * Every pool (Core and each worker group): executions it could start now, how long the oldest has waited, how many it runs and its slots, live and lost workers; executions waiting per tag; tags no pool runs (unserved); and start delays over the last hour (p50, p95 and max seconds, on Core and on workers).
   * `GET /api/queue` · requires administrator.
   */
  readExecutionQueue(query?: Query): Promise<Queue>;
  /**
   * Read queue and concurrency history.
   * range=1h, 6h, 24h (default), 7d or 30d. Per pool: pending and slots averaged, running at its peak, and the oldest wait per bucket (1, 2, 5, 30 or 120 minutes), from samples kept 30 days; start delay percentiles per bucket, on Core and on workers.
   * `GET /api/queue/history` · requires administrator.
   */
  readQueueAndConcurrencyHistory(query?: Query): Promise<QueueHistory>;
  /**
   * List event triggers.
   * workspace limits the list. Each shows its status, last error and event count.
   * `GET /api/triggers` · requires administrator.
   */
  listEventTriggers(query?: Query): Promise<Trigger[]>;
  /**
   * Create an event trigger.
   * Kinds: email (smtp or imap), websocket, postgres, mqtt, kafka, nats, amqp, sqs, pubsub, eventgrid, nextcloud, gdrive, gcalendar, plugin (config plugin, event and optionally connection: an installed API 4 plugin event). See docs/TRIGGERS.md for each kind's config.
   * `POST /api/triggers` · requires administrator.
   */
  createEventTrigger(body: TriggerInput): Promise<Trigger>;
  /**
   * Read an event trigger.
   * SMTP triggers show their address and Event Grid triggers their endpoint, each with its token.
   * `GET /api/triggers/{id}` · requires administrator.
   */
  readEventTrigger(id: string, query?: Query): Promise<Trigger>;
  /**
   * Update an event trigger.
   * Current version required. A changed source starts over from its newest events.
   * `PUT /api/triggers/{id}` · requires administrator.
   */
  updateEventTrigger(id: string, body: TriggerInput): Promise<Trigger>;
  /**
   * Rotate an event trigger's token.
   * Event Grid and SMTP email triggers only. Returns the trigger with its new endpoint or address; the old token stops working at once.
   * `POST /api/triggers/{id}/token` · requires administrator.
   */
  rotateEventTriggerSToken(id: string): Promise<Trigger>;
  /**
   * Delete an event trigger.
   * PostgreSQL triggers also drop their replication slot.
   * `DELETE /api/triggers/{id}` · requires administrator.
   */
  deleteEventTrigger(id: string, body: Version): Promise<OK>;
  /**
   * List item versions.
   * Filter by workspace, kind (action, flow, app, route, schedule, trigger, variable), id or name. Newest first.
   * `GET /api/item-versions` · requires administrator.
   */
  listItemVersions(query?: Query): Promise<ItemVersion[]>;
  /**
   * Read an item version.
   * With its definition; secret variable values are never shown.
   * `GET /api/item-versions/{id}` · requires administrator.
   */
  readItemVersion(id: string, query?: Query): Promise<ItemVersion>;
  /**
   * Compare an item version.
   * against=previous (default), current, or another version's ID of the same item.
   * `GET /api/item-versions/{id}/diff` · requires administrator.
   */
  compareItemVersion(id: string, query?: Query): Promise<ItemDiff>;
  /**
   * Redeploy an item version.
   * Deploys it as a new version, under the workspace's protection rules.
   * `POST /api/item-versions/{id}/redeploy` · requires administrator.
   */
  redeployItemVersion(id: string, body: Message): Promise<OK>;
  /**
   * Read a workspace's delivery settings.
   * Pairing, protection rules, path prefix and Git sync (with its webhook).
   * `GET /api/workspaces/{id}/delivery` · requires administrator.
   */
  readWorkspaceSDeliverySettings(id: string, query?: Query): Promise<DeliveryRules>;
  /**
   * Save a workspace's delivery settings.
   * Current version required. When protected, only its bypass users and groups change it.
   * `PUT /api/workspaces/{id}/delivery` · requires administrator.
   */
  saveWorkspaceSDeliverySettings(id: string, body: DeliveryRules): Promise<DeliveryRules>;
  /**
   * Export a workspace's definitions.
   * format=files returns the file format ({path: content}); kinds limits it.
   * `GET /api/workspaces/{id}/definitions` · requires administrator.
   */
  exportWorkspaceSDefinitions(id: string, query?: Query): Promise<DefinitionBundle>;
  /**
   * Import definitions into a workspace.
   * A bundle or files. dryRun only plans; prune deletes what they lack. Protected workspaces take it only from bypass users.
   * `POST /api/workspaces/{id}/definitions` · requires administrator.
   */
  importDefinitionsIntoWorkspace(id: string, body: DefinitionImport): Promise<DefinitionChanges>;
  /**
   * Commit a workspace to Git now.
   * Needs Git push on.
   * `POST /api/workspaces/{id}/git/push` · requires administrator.
   */
  commitWorkspaceToGitNow(id: string): Promise<SyncResult>;
  /**
   * Deploy a workspace from Git now.
   * Even when the commit is unchanged. 207 when some items failed.
   * `POST /api/workspaces/{id}/git/pull` · requires administrator.
   */
  deployWorkspaceFromGitNow(id: string): Promise<SyncResult>;
  /**
   * Preview a Git pull.
   * `GET /api/workspaces/{id}/git/plan` · requires administrator.
   */
  previewGitPull(id: string, query?: Query): Promise<SyncResult>;
  /**
   * Rotate the workspace Git webhook secret.
   * Returns {secret, path, webhook} once; the old secret stops working at once. 404 until delivery settings are saved.
   * `POST /api/workspaces/{id}/git/secret` · requires administrator.
   */
  rotateWorkspaceGitWebhookSecret(id: string): Promise<WorkspaceGitSecret>;
  /**
   * Fork a workspace.
   * Copies its items; Routes, Schedules and Triggers start disabled and paths carry the fork's prefix. Refused when the workspace restricts forks.
   * `POST /api/workspaces/{id}/fork` · requires administrator.
   */
  forkWorkspace(id: string, body: ForkInput): Promise<ForkCreated>;
  /**
   * Compare a fork with its parent.
   * How each item changed in the fork and in the parent since forking, with conflicts.
   * `GET /api/workspaces/{id}/fork` · requires administrator.
   */
  compareForkWithItsParent(id: string, query?: Query): Promise<Fork>;
  /**
   * Update a fork from its parent.
   * Takes the parent's changes the fork did not make; conflicts are listed for you to resolve.
   * `POST /api/workspaces/{id}/fork/update` · requires administrator.
   */
  updateForkFromItsParent(id: string): Promise<ForkUpdate>;
  /**
   * List remote instances.
   * `GET /api/remote-instances` · requires administrator.
   */
  listRemoteInstances(query?: Query): Promise<RemoteInstance[]>;
  /**
   * Add a remote instance.
   * With an administrator's API key there, checked before saving.
   * `POST /api/remote-instances` · requires administrator.
   */
  addRemoteInstance(body: RemoteInstance): Promise<RemoteInstance>;
  /**
   * Remove a remote instance.
   * `DELETE /api/remote-instances/{id}` · requires administrator.
   */
  removeRemoteInstance(id: string): Promise<OK>;
  /**
   * List a remote instance's workspaces.
   * `GET /api/remote-instances/{id}/workspaces` · requires administrator.
   */
  listRemoteInstanceSWorkspaces(id: string, query?: Query): Promise<WorkspaceList>;
  /**
   * Preview a promotion.
   * What would change in the target, with the items' dependencies, tests and gates.
   * `POST /api/promotions/preview` · requires administrator.
   */
  previewPromotion(body: PromotionInput): Promise<Promotion>;
  /**
   * List promotions.
   * workspace (source or target) and status filter it.
   * `GET /api/promotions` · requires administrator.
   */
  listPromotions(query?: Query): Promise<Promotion[]>;
  /**
   * Request a promotion.
   * Snapshots the items and the target's state for review.
   * `POST /api/promotions` · requires administrator.
   */
  requestPromotion(body: PromotionInput): Promise<Promotion>;
  /**
   * Read a promotion.
   * Changes against the target now, drift since the request, tests and what still blocks it.
   * `GET /api/promotions/{id}` · requires administrator.
   */
  readPromotion(id: string, query?: Query): Promise<Promotion>;
  /**
   * Review a promotion.
   * Someone other than the requester.
   * `POST /api/promotions/{id}/review` · requires administrator.
   */
  reviewPromotion(id: string, body: PromotionReview): Promise<Promotion>;
  /**
   * Refresh a promotion.
   * Takes the current source and target; reviews start over.
   * `POST /api/promotions/{id}/refresh` · requires administrator.
   */
  refreshPromotion(id: string): Promise<Promotion>;
  /**
   * Apply a promotion.
   * Once approved, tested and without drift (bypass users skip approvals and tests). Runs as the chosen identity.
   * `POST /api/promotions/{id}/apply` · requires administrator.
   */
  applyPromotion(id: string): Promise<Promotion>;
  /**
   * Close a promotion.
   * `POST /api/promotions/{id}/close` · requires administrator.
   */
  closePromotion(id: string): Promise<Promotion>;
  /**
   * List CI tests.
   * Test Actions and the items they test; a // wmi:test kind/name comment in a test Action adds it.
   * `GET /api/ci-tests` · requires administrator.
   */
  listCITests(query?: Query): Promise<CITest[]>;
  /**
   * Associate a CI test.
   * `PUT /api/ci-tests` · requires administrator.
   */
  associateCITest(body: CITest): Promise<OK>;
  /**
   * Remove a CI test.
   * `DELETE /api/ci-tests` · requires administrator.
   */
  removeCITest(body: CITest): Promise<OK>;
  /**
   * Read CI results.
   * The latest run of each test, by workspace, kind and name.
   * `GET /api/ci-results` · requires administrator.
   */
  readCIResults(query?: Query): Promise<CIRun[]>;
  /**
   * Model Context Protocol.
   * JSON-RPC 2.0 (MCP 2025-06-18): run deployed Actions and Flows as tools, and list, read, validate, save and delete items. workspace limits the tools.
   * `POST /api/mcp` · requires administrator.
   */
  modelContextProtocol(body: MCPMessage): Promise<MCPMessage>;
  /**
   * MCP server stream.
   * Not offered: the server answers each POST.
   * `GET /api/mcp` · requires administrator.
   */
  mCPServerStream(query?: Query): Promise<OK>;
  /**
   * Read workspace settings.
   * `GET /api/settings` · requires any role.
   */
  readWorkspaceSettings(query?: Query): Promise<Settings>;
  /**
   * List Core's replicas.
   * The Cores sharing this database, active first: each one's ID, the URL the others reach it on, role (active or standby), version, start time and last heartbeat (every 5 seconds; stale after 20). current is the Core that answered, which is the active one, since standbys forward requests to it. Without WMI_HA=on, the one Core is listed as active. See docs/HIGH-AVAILABILITY.md.
   * `GET /api/instance/replicas` · requires administrator.
   */
  listCoreSReplicas(query?: Query): Promise<ReplicaList>;
  /**
   * Read Core's HTTPS certificate.
   * Whether Core serves HTTPS (the default; TLS=off serves plain HTTP behind a proxy), where its certificate comes from (files, custom, generated or none), the certificate and the local certificate authority, with warnings such as expiry within 14 days or hostnames it does not cover. Private keys are never returned.
   * `GET /api/tls` · requires administrator.
   */
  readCoreSHTTPSCertificate(query?: Query): Promise<TLSStatus>;
  /**
   * Upload a certificate.
   * PEM certificate (server certificate first, then intermediates in order) and its unencrypted PEM key: RSA of at least 2048 bits, ECDSA or Ed25519. Expired or not yet valid certificates are refused. Served to new connections at once. 409 when the version is stale or Core reads certificate files. Audited.
   * `PUT /api/tls/certificate` · requires administrator.
   */
  uploadCertificate(body: TLSUpload): Promise<TLSStatus>;
  /**
   * Generate a certificate.
   * Issues a certificate for hostnames (1–20 DNS names, wildcards or IP addresses) valid for days (1–825, default 365) from the local certificate authority, created on first use and kept, so devices that trust it keep trusting new certificates. Generated certificates renew themselves 30 days before expiry. 409 when the version is stale or Core reads certificate files. Audited.
   * `POST /api/tls/generate` · requires administrator.
   */
  generateCertificate(body: TLSGenerate): Promise<TLSStatus>;
  /**
   * Download the local certificate authority.
   * The CA certificate (application/x-pem-file) to trust on devices. 404 before one exists.
   * `GET /api/tls/authority` · requires any role.
   */
  downloadLocalCertificateAuthority(query?: Query): Promise<PEMFile>;
  /**
   * Rotate the local certificate authority.
   * stage creates a new authority, name-constrained to Core's names, registered internal names and private names, and trusts it next to the current one (the authority download and agents carry both; agents pick it up within a day). activate issues the served certificate from it and drops the old authority. cancel discards a staged authority. 409 when the version is stale or Core reads certificate files; 400 for an unknown action, staging twice or activating with nothing staged. Audited.
   * `POST /api/tls/authority/rotate` · requires administrator.
   */
  rotateLocalCertificateAuthority(body: TLSRotate): Promise<TLSStatus>;
  /**
   * Set automatic certificates.
   * Turns certificates from Let's Encrypt (or the ACME directory in TLS_ACME_DIRECTORY) on or off for 1–10 public DNS names. Turning them on needs acceptTerms. Core asks for them in the background, answers the authority's challenges on its HTTPS port (tls-alpn-01) and plain HTTP (http-01), keeps serving its current certificate until one arrives, and retries failures after an hour, doubling to a day. 409 when the version is stale or TLS_ACME_DOMAINS sets them. Audited.
   * `PUT /api/tls/acme` · requires administrator.
   */
  setAutomaticCertificates(body: TLSACME): Promise<TLSACMEStatus>;
  /**
   * Read the encryption status.
   * How each network path of this installation is protected: browsers and clients to Core (HTTPS, certificate trust, HSTS, plain HTTP redirected or forwarded by a proxy), agents and workers (mutual TLS, TLS, through a proxy or plain), Core to PostgreSQL (socket, TLS verified or not, plain), callbacks and the public URL, and outbound destinations (audit forwarding, alert destinations, plugin connections). Each check has a state (encrypted, local, warning or plain), what protects it and, when it is not encrypted, the fix; counts per state. The overview's attention queue lists plain paths.
   * `GET /api/security/encryption` · requires administrator.
   */
  readEncryptionStatus(query?: Query): Promise<EncryptionReport>;
  /**
   * Save workspace settings.
   * refreshSeconds 5–300. logsRole and inspectRole (viewer, operator or admin) choose who reads logs and inspections; maskEnvironment stops administrators from revealing environment values.
   * `PUT /api/settings` · requires administrator.
   */
  saveWorkspaceSettings(body: Settings): Promise<Settings>;
  /**
   * List database backups.
   * Snapshots in Core's backup directory, newest first, with their size, contents and how they were taken; the retention setting; and the Schedules whose Procedure includes a database backup step.
   * `GET /api/backups` · requires administrator.
   */
  listDatabaseBackups(query?: Query): Promise<BackupOverview>;
  /**
   * Back up the database now.
   * Queues a database.backup execution: a gzip-compressed SQL snapshot of Core's database is written to the backup directory, then snapshots beyond the retention count are removed. One backup runs at a time.
   * `POST /api/backups` · requires administrator.
   */
  backUpDatabaseNow(): Promise<Job>;
  /**
   * Save backup settings.
   * retention keeps 1–365 snapshots. Current version required.
   * `PUT /api/backups/settings` · requires administrator.
   */
  saveBackupSettings(body: BackupSettings): Promise<BackupSettings>;
  /**
   * Delete a database backup.
   * Removes the snapshot from Core. Audited.
   * `DELETE /api/backups/{name}` · requires administrator.
   */
  deleteDatabaseBackup(name: string): Promise<OK>;
  /**
   * List backup repositories.
   * restic repositories backup policies save to, with the number of policies using each. Passwords and variable values are never returned; envKeys lists the variables that are set.
   * `GET /api/backup-repositories` · requires administrator.
   */
  listBackupRepositories(query?: Query): Promise<BackupRepository[]>;
  /**
   * Add a backup repository.
   * kind is local (config.path), s3 (config provider aws, minio, b2, r2 or other, endpoint, bucket, prefix and region, with AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY in env), sftp (config host, port, user, path, hostKey as ssh-keyscan prints it, and auth key or password, with SFTP_PRIVATE_KEY or SFTP_PASSWORD in env), rest (config url, ca in PEM and appendOnly, with RESTIC_REST_USERNAME and RESTIC_REST_PASSWORD in env), rclone (config backend, path and options as key = value lines; secret options as lowercase variables in env) or restic (url as restic takes it: an absolute path on the policy's server, or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address). password encrypts the repository and is required; restic needs it to restore. env holds backend credentials such as AWS_ACCESS_KEY_ID, given only to restic. passwordSecret and sharedEnv (variable → name) take the password and variables from shared values instead. A repository that does not exist yet is created by the first backup. 409 when another repository is the same location.
   * `POST /api/backup-repositories` · requires administrator.
   */
  addBackupRepository(body: BackupRepositoryInput): Promise<BackupRepositorySaved>;
  /**
   * Update a backup repository.
   * Current version required. An empty password keeps the saved one; a variable sent with an empty value keeps its saved value, and variables left out are removed.
   * `PUT /api/backup-repositories/{id}` · requires administrator.
   */
  updateBackupRepository(id: string, body: BackupRepositoryInput): Promise<BackupRepositorySaved>;
  /**
   * Get the backup repository queue settings.
   * deadlineSeconds bounds how long a backup, retention, check, measurement or restore waits for a repository other work holds. syncHours synchronizes every enabled repository's catalog that often (0: never); syncError says why it could not.
   * `GET /api/backup-repositories/settings` · requires administrator.
   */
  getBackupRepositoryQueueSettings(query?: Query): Promise<BackupQueueSettings>;
  /**
   * Update the backup repository queue settings.
   * deadlineSeconds between 5 seconds and 7 days; syncHours 0–168, run as the administrator saving it. Current version required.
   * `PUT /api/backup-repositories/settings` · requires administrator.
   */
  updateBackupRepositoryQueueSettings(body: BackupQueueSettings): Promise<BackupQueueSettings>;
  /**
   * Test a backup repository.
   * Opens a repository from a server's agent without changing it: ready, uninitialized (the first backup creates it), wrong-password or unreachable (after at most 30 seconds). id tests a saved repository and keeps the result; repository tests one being edited, with the saved secrets of id where it leaves them empty.
   * `POST /api/backup-repositories/test` · requires administrator.
   */
  testBackupRepository(body: BackupRepositoryTest): Promise<BackupRepositoryCheck>;
  /**
   * Import a repository's snapshots.
   * Lists the repository's snapshots from any agent-managed server that can reach it and adds them to the snapshot catalog as imported, with who imported them; nothing in the repository changes. Importing again adds only new snapshots.
   * `POST /api/backup-repositories/{id}/import` · requires administrator.
   */
  importRepositorySSnapshots(id: string, body: BackupRepositoryImport): Promise<BackupImportResult>;
  /**
   * Measure a backup repository.
   * Queues backup.maintenance measuring what the repository stores (after deduplication and compression, and before compression) and its snapshot count from a server's agent, without locking it. Maintenance of one repository runs one at a time; the repository shows the last measurement and maintenance running or waiting.
   * `POST /api/backup-repositories/{id}/measure` · requires administrator.
   */
  measureBackupRepository(id: string, body: BackupMaintenance): Promise<Job>;
  /**
   * Check a backup repository's integrity.
   * Queues backup.maintenance running restic check from a server's agent: mode metadata (default), sampled (reading sample percent of the data, 1–100) or full (reading all data). The repository records the result (verify), with the packs restic named and repair guidance; the execution fails when it is damaged.
   * `POST /api/backup-repositories/{id}/verify` · requires administrator.
   */
  checkBackupRepositorySIntegrity(id: string, body: BackupMaintenance): Promise<Job>;
  /**
   * Set a backup repository's check schedule.
   * Checks the repository on a cron schedule (schedule, timezone) in mode and sample from environmentId, through a managed Procedure (Repository check: name, one backup.verify step) and Schedule. An empty schedule removes them.
   * `PUT /api/backup-repositories/{id}/verify-schedule` · requires administrator.
   */
  setBackupRepositorySCheckSchedule(id: string, body: BackupVerifySchedule): Promise<OK>;
  /**
   * Synchronize a backup repository's catalog.
   * Queues backup.maintenance listing the repository's snapshots from a server: snapshots not in the catalog are added as imported, records of snapshots no longer there are removed. The repository does not change.
   * `POST /api/backup-repositories/{id}/sync` · requires administrator.
   */
  synchronizeBackupRepositorySCatalog(id: string, body: BackupMaintenance): Promise<Job>;
  /**
   * Synchronize every catalog.
   * Queues synchronizing the catalog of every enabled repository, from the server of a policy using it or of its last test; skipped lists those it could not, with why.
   * `POST /api/backup-repositories/sync` · requires administrator.
   */
  synchronizeEveryCatalog(): Promise<Job>;
  /**
   * Restore from a backup repository.
   * Queues backup.restore: restores a snapshot (an ID or latest), or only a directory of it (path), into target, an empty or new absolute directory on the server, through its agent and backup mounts. Read-only, missing and non-empty targets fail before restic writes. Audited.
   * `POST /api/backup-repositories/{id}/restore` · requires administrator.
   */
  restoreFromBackupRepository(id: string, body: BackupRestore): Promise<Job>;
  /**
   * Delete a backup repository.
   * Removes the repository from WeManageIt, not its data. 409 while a policy saves to it. The catalog keeps its snapshots (snapshotsKept); adding a repository at the same location attaches them again.
   * `DELETE /api/backup-repositories/{id}` · requires administrator.
   */
  deleteBackupRepository(id: string): Promise<OK>;
  /**
   * Read the backup dashboard.
   * Totals (policies, servers, repositories, catalog snapshots, measured stored size), runs per UTC day over the last 30 days by outcome with bytes added, the 10 most recent runs with their executions, and enabled policies needing attention: last run not succeeded, no success for 2 days, or never run.
   * `GET /api/backup-dashboard` · requires administrator.
   */
  readBackupDashboard(query?: Query): Promise<BackupDashboard>;
  /**
   * Read each policy's recovery points.
   * Per policy: server, schedule and next run, the last run's status and error, the last restore test, and for each destination repository in order the newest snapshot, the snapshot count, the repository's immutability and its last integrity check. Each copy has its own freshness; integrity checks do not prove an application restores.
   * `GET /api/backup-recovery-points` · requires administrator.
   */
  readEachPolicySRecoveryPoints(query?: Query): Promise<BackupRecoveryPoints>;
  /**
   * Read a repository's replication.
   * The repository this one copies from, the server that runs the copy, and the last copy's status, message and time.
   * `GET /api/backup-repositories/{id}/replication` · requires administrator.
   */
  readRepositorySReplication(id: string, query?: Query): Promise<BackupReplication>;
  /**
   * Set a repository's replication.
   * from is the repository to copy from (empty stops replicating) and environmentId the agent-managed server that reaches both. Both must be enabled and distinct. Copies add what this repository lacks and never delete. Audited. Schedule copies with the Procedure step backup.replicate.
   * `PUT /api/backup-repositories/{id}/replication` · requires administrator.
   */
  setRepositorySReplication(id: string, body: BackupReplication): Promise<BackupReplication>;
  /**
   * Copy snapshots into a repository now.
   * Copies with restic copy from the configured source, or from in the body, through environmentId; then synchronizes this repository's catalog. Refused when the two repositories need different values of the same backend variable. A canceled copy keeps what it copied; the next continues.
   * `POST /api/backup-repositories/{id}/copy` · requires administrator.
   */
  copySnapshotsIntoRepositoryNow(id: string, body: BackupReplication): Promise<Job>;
  /**
   * List held snapshots.
   * Snapshots held through retention, with the reason, who held them and when the hold expires. Expired holds are left out.
   * `GET /api/backup-holds` · requires administrator.
   */
  listHeldSnapshots(query?: Query): Promise<BackupHolds>;
  /**
   * Hold a snapshot.
   * Keeps a catalog snapshot through its policy's retention until released or until expiresAt. reason (up to 300 characters) is required. A hold is WeManageIt's protection, not storage immutability. Audited.
   * `PUT /api/backup-snapshots/{id}/hold` · requires administrator.
   */
  holdSnapshot(id: string, body: BackupHoldInput): Promise<Held>;
  /**
   * Release a held snapshot.
   * Its policy's retention may forget it on the next run. Audited.
   * `DELETE /api/backup-snapshots/{id}/hold` · requires administrator.
   */
  releaseHeldSnapshot(id: string): Promise<Held>;
  /**
   * Preview a policy's retention.
   * Asks the server's agent what retention would keep and forget in each destination now (restic forget --dry-run), changing nothing. A retention in the body previews a change before saving it. Held snapshots are kept; immutable repositories forget nothing.
   * `POST /api/backup-policies/{id}/retention-preview` · requires administrator.
   */
  previewPolicySRetention(id: string, body: BackupRetentionPreviewInput): Promise<BackupRetentionPreview>;
  /**
   * Read a repository's keys.
   * Password versions (never the passwords) and the last 20 reveals. With environmentId, the restic keys the repository holds, read through that server's agent (error says why they could not be read). shared marks a password that is a shared value.
   * `GET /api/backup-repositories/{id}/keys` · requires administrator.
   */
  readRepositorySKeys(id: string, query?: Query): Promise<BackupRepositoryKeys>;
  /**
   * Rotate a repository's key.
   * Through environmentId's agent: adds a restic key for newPassword (12–1024 characters; empty generates one), checks it opens the repository, removes the old key and makes the new password the one in use. 409 for shared-value passwords or a rotation in progress; 502 with why when the agent could not finish (the new password is kept as a failed version).
   * `POST /api/backup-repositories/{id}/keys/rotate` · requires administrator.
   */
  rotateRepositorySKey(id: string, body: BackupKeyRotation): Promise<BackupKeyRotated>;
  /**
   * Revoke a repository key.
   * Removes the restic key whose ID starts with key, through environmentId's agent. 409 for the key in use or one the repository does not hold.
   * `POST /api/backup-repositories/{id}/keys/{key}/remove` · requires administrator.
   */
  revokeRepositoryKey(id: string, key: string, body: BackupKeyServer): Promise<BackupKeysResult>;
  /**
   * Reveal a repository's password.
   * For recovery without Core: the repository and the password in use. Needs a browser session signed in within five minutes and a reason (5–500 characters); each reveal is recorded and audited.
   * `POST /api/backup-repositories/{id}/keys/reveal` · requires administrator.
   */
  revealRepositorySPassword(id: string, body: BackupKeyReveal): Promise<BackupKeyRevealed>;
  /**
   * Set a policy's health check.
   * url is a Healthchecks.io-compatible ping URL (http or https, without /start, /fail, /log or a query); empty removes it. Stored encrypted, never returned. Runs ping /start, /log for interruptions tried again, then success or /fail (failed, partial, cancelled), with rid set to the execution ID and a summary body.
   * `PUT /api/backup-policies/{id}/healthcheck` · requires administrator.
   */
  setPolicySHealthCheck(id: string, body: BackupHealthcheckInput): Promise<BackupHealthcheck>;
  /**
   * Send a test ping.
   * Sends a /log ping, which does not change the check's state; 502 with the host when it fails.
   * `POST /api/backup-policies/{id}/healthcheck/test` · requires administrator.
   */
  sendTestPing(id: string): Promise<BackupHealthcheck>;
  /**
   * Read bandwidth limits.
   * limits set for servers, policies and repositories (KiB/s; 0 is none). With environmentId, effective lists each repository's lowest upload and download limit for that server (and policyId's backups, limited to its repositories) with where each comes from.
   * `GET /api/backup-limits` · requires administrator.
   */
  readBandwidthLimits(query?: Query): Promise<BackupLimits>;
  /**
   * Set a bandwidth limit.
   * scope server, policy or repository; target its ID; uploadKiB and downloadKiB 0–10000000. Both 0 removes the limit. Agents apply them as restic's --limit-upload and --limit-download.
   * `PUT /api/backup-limits` · requires administrator.
   */
  setBandwidthLimit(body: BackupLimit): Promise<BackupLimit>;
  /**
   * Read the backup gate.
   * mode off, warn or block; maxAgeHours, copies (repositories) and verifyDays updates require of the data they change.
   * `GET /api/backup-gate` · requires administrator.
   */
  readBackupGate(query?: Query): Promise<BackupGate>;
  /**
   * Update the backup gate.
   * Current version required. Image updates (on request and automatic) and vulnerability fixes check it.
   * `PUT /api/backup-gate` · requires administrator.
   */
  updateBackupGate(body: BackupGate): Promise<BackupGate>;
  /**
   * Check the backup gate.
   * The gate's verdict for updating a container (target: its name), a saved stack (its ID) or the server's packages (kind host): each piece of data it changes, with its latest copy, copies within the limit, latest passed restore test, and why it fails. An unverified or unknown backup fails.
   * `POST /api/backup-gate/check` · requires administrator.
   */
  checkBackupGate(body: BackupGateInput): Promise<BackupGateResult>;
  /**
   * Read backup coverage.
   * For each agent server: the server, its Docker volumes and containers (through their volume and bind mounts), the enabled policies covering each, the latest successful copy and passed restore test, and a status: protected, unverified (no passed restore test within verifyDays, default 30), stale (no copy within staleHours, default 48), unprotected, or stateless. totals counts them.
   * `GET /api/backup-coverage` · requires administrator.
   */
  readBackupCoverage(query?: Query): Promise<BackupCoverage>;
  /**
   * List backup snapshots.
   * The snapshot catalog of every repository, newest first. Filters: policy, repository (IDs), host, from and to (RFC 3339; from inclusive), provenance (backup or imported). limit 1–200 (default 50); nextCursor continues the list as cursor, empty at the end. hosts lists every host in the catalog.
   * `GET /api/backup-snapshots` · requires administrator.
   */
  listBackupSnapshots(query?: Query): Promise<BackupSnapshotPage>;
  /**
   * Remove a snapshot's catalog record.
   * Removes the record from WeManageIt's catalog when confirm is the snapshot's short ID (first 8 characters); audited. The snapshot stays in its repository, and synchronizing the catalog records it again while it is there. Snapshots leave repositories through retention.
   * `DELETE /api/backup-snapshots/{id}` · requires administrator.
   */
  removeSnapshotSCatalogRecord(id: string, body: BackupRemoveRecord): Promise<OK>;
  /**
   * Browse a backup snapshot.
   * Lists the directory path (default /, as restic names snapshot paths) of a catalog snapshot through the server that made it while online, or environmentId's agent; another server (origin false) also needs confirmServer set to its name, since it receives the repository's credentials. Never chosen automatically. Entries carry type, size, mode, modification time, owner and link target; at most 5000 (truncated). 404 when the snapshot has no such directory; 409 when its repository was removed or no agent is online. The repository is not locked or changed.
   * `GET /api/backup-snapshots/{id}/browse` · requires administrator.
   */
  browseBackupSnapshot(id: string, query?: Query): Promise<BackupListing>;
  /**
   * Issue a backup download ticket.
   * Issues a ticket for path (absolute, without .. parts) in the snapshot: a file, or with archive a directory as ZIP, through the server browsing would use (environmentId, plus confirmServer for a server that did not make the snapshot); the audit entry records whether the stream completed. url works once, for the same user, until expiresAt (one minute).
   * `POST /api/backup-snapshots/{id}/download` · requires administrator.
   */
  issueBackupDownloadTicket(id: string, body: BackupDownloadInput): Promise<BackupDownloadTicket>;
  /**
   * Test restoring a backup snapshot.
   * Queues backup.restoretest: restores the snapshot (or paths of it) into a temporary directory on the server (environmentId, or as browsing chooses), has restic verify it, reads every file back against the snapshot's listing, removes the directory, and records the outcome. Fails unless the data came back intact.
   * `POST /api/backup-snapshots/{id}/restore-test` · requires administrator.
   */
  testRestoringBackupSnapshot(id: string, body: BackupRestoreTestInput): Promise<Job>;
  /**
   * List backup restore tests.
   * Newest first, by snapshot or policy (IDs); limit 1–200 (default 50). Each has its recovery checks (the policy's check hooks, run on the restored data) and evidence: manifest digest of every file read back and the measured recovery time.
   * `GET /api/backup-restore-tests` · requires administrator.
   */
  listBackupRestoreTests(query?: Query): Promise<BackupRestoreTest[]>;
  /**
   * Download restore test evidence.
   * The restore test as a JSON attachment named after the snapshot and time: the exact snapshot, files read back, problems, checks with their output, manifest digest and recovery time.
   * `GET /api/backup-restore-tests/{id}/evidence` · requires administrator.
   */
  downloadRestoreTestEvidence(id: string, query?: Query): Promise<BackupRestoreTest>;
  /**
   * List protected containers and machines.
   * Every container and machine with recovery points in the catalog (container and machine sources), with its server, policies, number of points, newest point (latestId) and last restore test.
   * `GET /api/backup-recovery/items` · requires administrator.
   */
  listProtectedContainersAndMachines(query?: Query): Promise<BackupRecoveryItems>;
  /**
   * List a container's or machine's recovery points.
   * kind container with name and host, or kind machine with name (its host). Newest first, with repository, policy, size, whether the capture saved the image, holds and the last restore test. With at (RFC 3339), selected is the point to restore for that time: the newest at or before it.
   * `GET /api/backup-recovery/timeline` · requires administrator.
   */
  listContainerSOrMachineSRecoveryPoints(query?: Query): Promise<BackupRecoveryPointList>;
  /**
   * List a server's disks for a bare-metal restore.
   * The disks environmentId's agent sees, with size, model, serial, partitions and what is mounted from them. The agent must run in a recovery environment (-recovery) or with -machine-backups.
   * `GET /api/backup-recovery/disks` · requires administrator.
   */
  listServerSDisksForBareMetalRestore(query?: Query): Promise<RecoveryDisk[]>;
  /**
   * Plan a container restore.
   * Plans restoring a container capture (snapshotId of its data snapshot) with a dry run on environmentId (default: the server that made it). mode alongside creates it as name (default the original) with new volumes <volume>-restored-<id> and bind mounts' data under bindRoot (empty or new directories; original bind paths are never written); replace (its own server only) stops the original, renames it <name>-replaced-<id> and keeps it. The plan says how the image arrives (present, load from the capture, pull by digest), each volume, bind mount, network and published port, and the conflicts that stop it (name or port in use, existing volumes, missing host paths). dropPorts leaves published ports out; start starts it. Expires after an hour.
   * `POST /api/backup-recovery/container/plan` · requires administrator.
   */
  planContainerRestore(body: BackupContainerPlanInput): Promise<BackupRecoveryPlan>;
  /**
   * Plan a bare-metal restore.
   * Plans rebuilding a machine from its image (snapshotId of its files or layout snapshot) on environmentId, a server booted into a recovery environment, with disks mapping each of the machine's disks to a disk there (at least as large, nothing mounted from it). The plan lists the disks it erases, every step (partition tables, LVM, file systems with their UUIDs, the restore, the bootloader and initramfs) and why it cannot run (unsupported layouts such as RAID, ZFS, Btrfs or LUKS). newIdentity removes the restored agent identity. Expires after an hour.
   * `POST /api/backup-recovery/machine/plan` · requires administrator.
   */
  planBareMetalRestore(body: BackupMachinePlanInput): Promise<BackupRecoveryPlan>;
  /**
   * Read a container or machine restore plan.
   * status is planned, queued, restored, failed or changed (the server or snapshot changed after review; nothing was written). result is the agent's result once it ran: its steps and what it created.
   * `GET /api/backup-recovery/plans/{id}` · requires administrator.
   */
  readContainerOrMachineRestorePlan(id: string, query?: Query): Promise<BackupRecoveryPlan>;
  /**
   * Run a reviewed container or machine restore.
   * Queues backup.recovery for the reviewed plan, once: digest must match and the plan must have no conflicts; replacing a container needs confirm, its name, and a bare-metal restore the machine's host name, since its disks are erased. The execution plans again and restores only if nothing changed since the review. Audited.
   * `POST /api/backup-recovery/plans/{id}/run` · requires administrator.
   */
  runReviewedContainerOrMachineRestore(id: string, body: BackupRunPlan): Promise<Job>;
  /**
   * Read a capture's manifest.
   * The manifest a container or machine capture saved with its data: for a container its image, mounts, networks and Compose project (the inspect document is left out), for a machine its disks, partition tables, LVM groups, mounts, boot mode, loader and anything a bare-metal restore cannot rebuild. Read through environmentId's agent or as browsing chooses.
   * `GET /api/backup-snapshots/{id}/manifest` · requires administrator.
   */
  readCaptureSManifest(id: string, query?: Query): Promise<BackupCaptureManifest>;
  /**
   * Test restoring a container.
   * Queues backup.recoverytest: restores the container capture into temporary volumes on environmentId (default its own server), runs it without a network or published ports for window seconds (5–600, default 30), passes when it stays running and, with a health check, is healthy, then removes the container and its data. Recorded with the restore tests.
   * `POST /api/backup-snapshots/{id}/container-test` · requires administrator.
   */
  testRestoringContainer(id: string, body: BackupContainerTestInput): Promise<Job>;
  /**
   * Test a machine image.
   * Queues backup.recoverytest: restores /boot and /etc of a filesystem machine image into a temporary directory on environmentId (default the server that made it) and checks it could boot: a kernel and initramfs, the bootloader's configuration, fstab's file systems among those recorded, and a layout a bare-metal restore can rebuild. Recorded with the restore tests.
   * `POST /api/backup-snapshots/{id}/machine-test` · requires administrator.
   */
  testMachineImage(id: string, body: BackupMachineTestInput): Promise<Job>;
  /**
   * Plan a backup restore.
   * Plans restoring a catalog snapshot, or paths of it, to the original location (destination original, overwrite never, if-changed, if-newer or always) or into an empty or new directory (destination directory, target) with a dry run on the server browsing would use (environmentId, plus confirmServer for another server). A plan onto another server has confirm set to that server's name. Nothing is written. The plan lists what is new, overwritten and unchanged; it expires after an hour.
   * `POST /api/backup-restores/plan` · requires administrator.
   */
  planBackupRestore(body: BackupRestorePlanInput): Promise<BackupRestorePlan>;
  /**
   * Read a backup restore plan.
   * status is planned, queued, restored, incomplete, partial (some paths skipped or failed), failed or changed (the destination changed after review, nothing written). sources lists each path: planned, restored, incomplete, failed or skipped, such as in use by running containers, with why.
   * `GET /api/backup-restores/{id}` · requires administrator.
   */
  readBackupRestorePlan(id: string, query?: Query): Promise<BackupRestorePlan>;
  /**
   * Run a reviewed backup restore.
   * Queues backup.restore for the reviewed plan, once: digest must match; an original-location restore needs confirm, the snapshot's short ID. The execution plans again and restores only if nothing changed since the review. Audited.
   * `POST /api/backup-restores/{id}/run` · requires administrator.
   */
  runReviewedBackupRestore(id: string, body: BackupRunPlan): Promise<Job>;
  /**
   * List backup policies.
   * Policies with their server, sources, hooks, repositories in priority order, schedule, next run (from its Schedule) and last run. Variable values are never returned.
   * `GET /api/backup-policies` · requires administrator.
   */
  listBackupPolicies(query?: Query): Promise<BackupPolicy[]>;
  /**
   * Create a backup policy.
   * environmentId must be a server running the agent with -backups; hooks and command sources also need -backup-commands. Sources: path (absolute paths), volume, volumes (every Docker volume when it runs, except skip) and command (its output saved as filename). excludes are restic patterns. destinations are 1–8 repositories, saved to in order, each independently. env holds variables for hooks and commands, redacted from output. schedule is a five-field cron expression in timezone; it creates a Procedure and Schedule named after the policy.
   * `POST /api/backup-policies` · requires administrator.
   */
  createBackupPolicy(body: BackupPolicyInput): Promise<IDVersion>;
  /**
   * Preview a backup policy's sources.
   * Asks the server which sources it can back up now: each path, volume (the volumes source expanded to every volume) and command, protected or skipped with the reason. Runs nothing. 400 with the server's error when it cannot answer.
   * `POST /api/backup-policies/preview` · requires administrator.
   */
  previewBackupPolicySSources(body: BackupPreviewInput): Promise<BackupItem[]>;
  /**
   * Read a backup policy.
   * The policy and its last 50 runs with their per-destination and per-source results, hooks, and the volumes added or removed since the run before.
   * `GET /api/backup-policies/{id}` · requires administrator.
   */
  readBackupPolicy(id: string, query?: Query): Promise<BackupPolicyDetail>;
  /**
   * Update a backup policy.
   * Current version required. Variables follow the repositories' write-only rules. Changing or clearing schedule updates or removes its Procedure and Schedule; disabling the policy disables its Schedule.
   * `PUT /api/backup-policies/{id}` · requires administrator.
   */
  updateBackupPolicy(id: string, body: BackupPolicyInput): Promise<IDVersion>;
  /**
   * Delete a backup policy.
   * Removes the policy, its run history, Procedure and Schedule. Snapshots stay in the repositories.
   * `DELETE /api/backup-policies/{id}` · requires administrator.
   */
  deleteBackupPolicy(id: string): Promise<OK>;
  /**
   * Back up now.
   * Queues a backup.run execution, also for a disabled policy: pre hooks, each source to each repository in order, post hooks. It fails when any source or repository failed, and records the run.
   * `POST /api/backup-policies/{id}/run` · requires administrator.
   */
  backUpNow(id: string): Promise<Job>;
  /**
   * List imports.
   * The last 100 scans of Komodo or Portainer, newest first; items counts applied items.
   * `GET /api/imports` · requires administrator.
   */
  listImports(query?: Query): Promise<ImportSummary[]>;
  /**
   * Scan Komodo or Portainer.
   * Reads the source once and saves what it found, encrypted, with a plan. Komodo: address with an API key and secret (an administrator's, so secrets and accounts are included), or resource TOML files. Portainer: address with an access token. Credentials are not stored. 400 reports why the source could not be read.
   * `POST /api/imports` · requires administrator.
   */
  scanKomodoOrPortainer(body: ImportSource): Promise<Import>;
  /**
   * Read an import plan.
   * Servers with their environment mapping (saved, or by matching name), and every item with its status: new, exists (skipped), unmapped (its server is not mapped) or unsupported, notes and the result of earlier applies. Secrets are never returned.
   * `GET /api/imports/{id}` · requires administrator.
   */
  readImportPlan(id: string, query?: Query): Promise<Import>;
  /**
   * Map source servers to environments.
   * servers maps source server names to Docker environment IDs; an empty ID leaves a server unmapped. Current version required.
   * `PUT /api/imports/{id}/mapping` · requires administrator.
   */
  mapSourceServersToEnvironments(id: string, body: ImportMapping): Promise<Import>;
  /**
   * Apply an import.
   * Creates the selected items in dependency order through the API as you, and records each result. Existing resources are never changed. deploy starts containers and deploys stacks that ran at the source. Importing users needs a recent browser sign-in. Current version required.
   * `POST /api/imports/{id}/apply` · requires administrator.
   */
  applyImport(id: string, body: ImportApply): Promise<Job>;
  /**
   * Delete an import.
   * Removes the saved scan and its secrets; imported resources stay.
   * `DELETE /api/imports/{id}` · requires administrator.
   */
  deleteImport(id: string): Promise<OK>;
  /**
   * Plan moving a workload.
   * Checks moving a saved Compose stack (kind stack, id), a Git deployment (kind git, the repository id) or a standalone container (kind container, environmentId and container name) to the destination environment, against both engines now: its containers, the volumes and directory bind mounts whose data is copied (and those that are not, with reasons), the networks created, published ports, warnings and blockers. Changes nothing.
   * `POST /api/moves/plan` · requires administrator.
   */
  planMovingWorkload(body: MoveRequest): Promise<MovePlan>;
  /**
   * Move a workload.
   * Queues a workload.move execution: stop on the source, create on the destination without starting, copy volume and directory bind mount data with owners and permissions, start, and check it runs and is healthy, then remove the source's containers (removeSource) or keep them stopped without restarting. Source volumes are kept. Saved stacks and deployments keep their IDs. A failure rolls back. 409 when the plan has blockers.
   * `POST /api/moves` · requires administrator.
   */
  moveWorkload(body: MoveRequest): Promise<Job>;
  /**
   * Vulnerability overview.
   * Open findings by severity (not resolved or disputed), uncertain and disputed counts, the scanner and its advisory database (version, update time, next update, source, stale against maxAgeHours), the settings, and every SBOM with its last scan, open findings and where it is used.
   * `GET /api/vulnerabilities` · requires any role.
   */
  vulnerabilityOverview(query?: Query): Promise<VulnerabilityOverview>;
  /**
   * Save vulnerability settings.
   * autoScan scans servers whose images changed (checked every five minutes and after pulls, deployments and builds). scope is containers (images used by containers) or images (every image). maxAgeHours (1–8760) marks results stale when the database is older. autoRefresh downloads the database when it is due; turn it off for offline installations. dbRepository is an optional registry mirror. Current version required.
   * `PUT /api/vulnerabilities/settings` · requires administrator.
   */
  saveVulnerabilitySettings(body: VulnerabilitySettings): Promise<VulnerabilitySettings>;
  /**
   * Scan a server.
   * Queues a vulnerability.scan execution: an SBOM is made once per image ID and platform (docker save, then Trivy), agent servers with -host-root also send their package databases for a host SBOM, and every SBOM is matched against the advisory database. host=true reports servers without an agent as failures.
   * `POST /api/vulnerabilities/scan` · requires administrator.
   */
  scanServer(body: VulnerabilityScanRequest): Promise<Job>;
  /**
   * Refresh the advisory database.
   * Queues a vulnerability.refresh execution: downloads the database (from dbRepository when set), then matches every stored SBOM again, so new advisories show without scanning servers.
   * `POST /api/vulnerabilities/refresh` · requires administrator.
   */
  refreshAdvisoryDatabase(): Promise<Job>;
  /**
   * List findings.
   * Most severe first. Query: state open (default; not resolved or disputed), uncertain, disputed, resolved or all; severity (comma-separated); environment; artifact; fixable=true; fix (a fix state: available, likely, update-insufficient, no-fix, no-candidate or unchecked); ingress public (unauthenticated or authenticated), unauthenticated, authenticated or private, from the evidence of installed plugins that report exposure (such as Pangolin) for the workloads using it; q (advisory, alias, package or SBOM name); limit (1–500, default 100) and offset. Each finding lists the resources using its SBOM. image (repeatable) keeps findings in those image references.
   * `GET /api/vulnerabilities/findings` · requires any role.
   */
  listFindings(query?: Query): Promise<FindingPage>;
  /**
   * Read a finding.
   * Adds each scanner's evidence (scanner and adapter version, advisory database, status, fixed version, severity, data source) and the history: detected, changed, resolved, reopened, disputed.
   * `GET /api/vulnerabilities/findings/{id}` · requires any role.
   */
  readFinding(id: string, query?: Query): Promise<FindingDetail>;
  /**
   * Read whether updates fix a finding.
   * The finding's fix state (available, likely, update-insufficient, no-fix, no-candidate or unchecked), its recheck date when it has no fix, and every update checked for it: the same tag at a newer digest (image-digest) or a newer tag on the same track (image-tag), with its risk, the image's change (digest, patch, minor or major), findings it would add, and a verdict for each finding of the image it replaces (clears, still-affected or unknown) with the evidence.
   * `GET /api/vulnerabilities/findings/{id}/fixes` · requires any role.
   */
  readWhetherUpdatesFixFinding(id: string, query?: Query): Promise<FixInfo>;
  /**
   * List fix candidates.
   * Updates checked for open findings, lowest risk first; environment and artifact filter. Limited to the servers the user may see.
   * `GET /api/vulnerabilities/candidates` · requires any role.
   */
  listFixCandidates(query?: Query): Promise<FixCandidate[]>;
  /**
   * Check for fixes.
   * Queues a vulnerability.candidates execution for a server (environmentId), an SBOM (artifactId, on every server running it) or a finding (findingId). For each vulnerable image a container runs it asks the registry for the tag's current digest and for newer tags on the same track (within the policy's patching.tags reach, at most maxPerImage), pulls each candidate by digest (so the running tag does not move), makes its SBOM, matches it and records which findings it clears. Candidate images pulled only for the check are removed again unless patching.keepPulled is set; their findings are not counted until they run. With patching.autoCheck, servers are also checked after each scan.
   * `POST /api/vulnerabilities/candidates/check` · requires operator or administrator.
   */
  checkForFixes(body: CandidateCheck): Promise<Job>;
  /**
   * Dispute a finding.
   * disputed=true with a note marks it disputed (such as a false positive); it keeps its evidence and leaves the open counts. disputed=false withdraws the dispute. Recorded in its history and audited.
   * `PUT /api/vulnerabilities/findings/{id}/dispute` · requires administrator.
   */
  disputeFinding(id: string, body: Dispute): Promise<OK>;
  /**
   * Import an SBOM.
   * content is a CycloneDX or SPDX JSON SBOM (up to 32 MiB), kept by its content hash, then scanned in a queued vulnerability.rescan execution.
   * `POST /api/vulnerabilities/sboms` · requires administrator.
   */
  importSBOM(body: SBOMImport): Promise<Job>;
  /**
   * Read an SBOM.
   * The SBOM's identity (image ID and platform, server, or content hash), digests, components, operating system, coverage and notes, where it is used, and its last 50 scans.
   * `GET /api/vulnerabilities/artifacts/{id}` · requires any role.
   */
  readSBOM(id: string, query?: Query): Promise<ArtifactDetail>;
  /**
   * Download an SBOM.
   * format cyclonedx (default for generated SBOMs) or spdx (converted by Trivy); imported SBOMs download in their own format.
   * `GET /api/vulnerabilities/artifacts/{id}/sbom` · requires any role.
   */
  downloadSBOM(id: string, query?: Query): Promise<SBOMDocument>;
  /**
   * Search the software inventory.
   * Packages of the SBOMs vulnerability scans keep, grouped by name, version and ecosystem, across the Servers in the caller's vulnerability scope, with how many Servers and Stacks run each and up to 25 places it runs. Query: q (words in the name, source package or purl), name (exact, also matching the source package, so openssl finds libssl3), version (a prefix such as 3.0 or 3.0.*, or a comparison such as >=3.0.0 or <3.1), ecosystem (deb, apk, rpm, npm, pypi, golang…), license, server, stack, limit (1–5000, default 100) and offset.
   * `GET /api/vulnerabilities/software` · requires any role.
   */
  searchSoftwareInventory(query?: Query): Promise<SoftwareFleetPage>;
  /**
   * Read a Server's software.
   * The Server's host packages and each image its containers run, with their packages (a page: limit, default 100, and offset; filters q, name, version, ecosystem, license, artifact). host is the last scan's host coverage: covered, failed or not-agent. 404 outside the caller's scope.
   * `GET /api/vulnerabilities/software/servers/{id}` · requires any role.
   */
  readServerSSoftware(id: string, query?: Query): Promise<SoftwareInventory>;
  /**
   * Export a Server's software.
   * One document for the whole Server: format cyclonedx (CycloneDX 1.6, default; a component per SBOM with its packages nested) or spdx (SPDX 2.3 JSON; the Server CONTAINS each SBOM, which CONTAINS its packages). Audited.
   * `GET /api/vulnerabilities/software/servers/{id}/export` · requires any role.
   */
  exportServerSSoftware(id: string, query?: Query): Promise<SBOMDocument>;
  /**
   * Read a Stack's software.
   * The images the Stack's containers run on its Server, with their packages; the same query as a Server's software.
   * `GET /api/vulnerabilities/software/stacks/{id}` · requires any role.
   */
  readStackSSoftware(id: string, query?: Query): Promise<SoftwareInventory>;
  /**
   * Export a Stack's software.
   * As the Server export, for the Stack's images. Audited.
   * `GET /api/vulnerabilities/software/stacks/{id}/export` · requires any role.
   */
  exportStackSSoftware(id: string, query?: Query): Promise<SBOMDocument>;
  /**
   * Delete an SBOM.
   * Deletes the SBOM with its findings and history. An image or server still in use gets a new SBOM at its next scan.
   * `DELETE /api/vulnerabilities/artifacts/{id}` · requires administrator.
   */
  deleteSBOM(id: string): Promise<OK>;
  /**
   * Read the vulnerability policy.
   * Server criticality, remediation targets in days per priority, threat intelligence feeds, whether exceptions need a second approver, and the build and deployment gates.
   * `GET /api/vulnerabilities/policy` · requires any role.
   */
  readVulnerabilityPolicy(query?: Query): Promise<VulnerabilityPolicy>;
  /**
   * Save the vulnerability policy.
   * criticality maps environment IDs to low, medium, high or critical (medium when unset). sla gives days to remediate for P1–P4 (1–3650). gate.deployments and gate.builds are off, warn or block; gate.priority blocks findings at or above P1–P4; gate.kev blocks known exploited ones; gate.stale, gate.unsupported and gate.failed (allow, warn or block) handle images whose scan is stale, unsupported or impossible. Recomputes priorities and due dates. Shares the settings version.
   * `PUT /api/vulnerabilities/policy` · requires administrator.
   */
  saveVulnerabilityPolicy(body: VulnerabilityPolicy): Promise<VulnerabilityPolicy>;
  /**
   * Refresh exploitation data.
   * Queues a vulnerability.intel execution: downloads the CISA Known Exploited Vulnerabilities catalog and FIRST EPSS scores from the policy's feeds, then recomputes priorities and re-evaluates exceptions. Also runs daily when automatic downloads are on.
   * `POST /api/vulnerabilities/intel/refresh` · requires administrator.
   */
  refreshExploitationData(): Promise<Job>;
  /**
   * Update a finding's workflow.
   * state is new, investigating, fix_pending, mitigated (needs a note describing the mitigation) or verified (only once a scan no longer reports it); accepted comes from an approved risk acceptance. ownerId assigns an active user ('' clears it). dueAt sets a due date; resetDue returns it to the priority's remediation target. Recorded in the finding's history.
   * `PUT /api/vulnerabilities/findings/{id}/workflow` · requires operator or administrator.
   */
  updateFindingSWorkflow(id: string, body: WorkflowUpdate): Promise<OK>;
  /**
   * List exceptions.
   * Risk acceptances, suppressions and gate exceptions, pending first, with their scope, justification, requester, decision, expiry, the findings they cover now, what they were approved for (snapshot) and why they need review when covered findings changed.
   * `GET /api/vulnerabilities/exceptions` · requires any role.
   */
  listExceptions(query?: Query): Promise<VulnerabilityException[]>;
  /**
   * Request an exception.
   * kind accept (risk accepted) or suppress (not applicable) needs an advisory, optionally a package, scoped to all, an environment or an artifact (scopeId). kind gate lets deployments to an environment or of an image (artifact) through the gate. justification up to 2000 characters; expiresAt within a year. Takes effect once an administrator approves it. A restrict-network mitigation may add containment {plugin, connection, values}: an installed plugin that contributes containment (such as Pangolin) checks the values and restricts access from approval until the mitigation ends or, with restoreWhen fixed, until rescans resolve its findings.
   * `POST /api/vulnerabilities/exceptions` · requires operator or administrator.
   */
  requestException(body: ExceptionRequest): Promise<IDResponse>;
  /**
   * Approve or reject an exception.
   * Approving records the matching findings' versions, fixed versions, highest severity and exploitation as the exception's snapshot; findings that later differ are no longer covered. With secondApprover in the policy, nobody approves their own request. 400 when no finding matches. Approving a mitigation with a containment has its plugin apply it first; 502 leaves the mitigation pending when the plugin cannot.
   * `PUT /api/vulnerabilities/exceptions/{id}/decision` · requires administrator.
   */
  approveOrRejectException(id: string, body: ExceptionDecision): Promise<ExceptionStatus>;
  /**
   * Revoke an exception.
   * Administrators revoke approved or pending exceptions; operators withdraw their own pending requests. Covered findings become open again.
   * `DELETE /api/vulnerabilities/exceptions/{id}` · requires operator or administrator.
   */
  revokeException(id: string): Promise<OK>;
  /**
   * List gate decisions.
   * The last decisions (limit 1–500, default 100), newest first: build or deployment, server, subject, execution, passed, warned or blocked, the reasons and the exceptions used. Every decision is also audited.
   * `GET /api/vulnerabilities/gate` · requires any role.
   */
  listGateDecisions(query?: Query): Promise<GateDecision[]>;
  /**
   * List remediation plans.
   * Newest first (up to 500), with their items, review and lastRun (the latest run's status and times). Archived plans are left out; archived=true lists only them.
   * `GET /api/vulnerabilities/plans` · requires any role.
   */
  listRemediationPlans(query?: Query): Promise<RemediationPlan[]>;
  /**
   * Archive remediation plans.
   * Archives up to 500 plans by ID: they leave the list, keep their runs, approvals and audit history, and are not changed, dry-run, approved or run until restored. Plans waiting in Approvals or with a run scheduled, queued or running are skipped, with the reason, and the rest are archived. Each plan is recorded in the audit log (vulnerability.plan.archive; refused for skipped plans). Also done by the policy's retention.planArchiveDays.
   * `POST /api/vulnerabilities/plans/archive` · requires administrator.
   */
  archiveRemediationPlans(body: PlanSelection): Promise<PlanBatch>;
  /**
   * Restore archived remediation plans.
   * Returns archived plans to the list with the status they had; plans not archived are skipped with the reason. Recorded in the audit log (vulnerability.plan.restore).
   * `POST /api/vulnerabilities/plans/restore` · requires administrator.
   */
  restoreArchivedRemediationPlans(body: PlanSelection): Promise<PlanBatch>;
  /**
   * Generate a remediation plan.
   * Groups the open findings matching filter (environment, artifact, priority, severity, or findings: a list of finding IDs) into steps, saved as a version 2 plan with a summary (what it clears with checked updates, what it probably clears, what remains and why, its risk and an estimated downtime) and each step's inputs digest, so runs skip steps whose findings or update changed (stale). Steps: upgrade-packages on servers with a suggested command, update-image when a checked fix candidate clears them (the lowest-risk update that clears the most; tag changes of Compose services excepted), use-fixed-image when a newer scanned image of the repository no longer has them, rebuild with a saved build of the repository, rebuild-image, mitigated (recorded mitigations) and no-fix (no fixed version exists). Saved as a draft.
   * `POST /api/vulnerabilities/plans` · requires operator or administrator.
   */
  generateRemediationPlan(body: PlanRequest): Promise<RemediationPlan>;
  /**
   * Read a remediation plan.
   * `GET /api/vulnerabilities/plans/{id}` · requires any role.
   */
  readRemediationPlan(id: string, query?: Query): Promise<RemediationPlan>;
  /**
   * Review a remediation plan.
   * Marks a draft (or rejected) plan reviewed, with an optional note. 409 when the policy approves plans in Approvals (patching.approval.mode approvals), and with patching.approval.noSelfApproval when the reviewer set the plan's override or Procedure substitutions.
   * `PUT /api/vulnerabilities/plans/{id}/review` · requires administrator.
   */
  reviewRemediationPlan(id: string, body: PlanReview): Promise<OK>;
  /**
   * Set a remediation plan's substitutions and override.
   * procedures maps the plan's step numbers (from 0) to Procedures run instead; override is the reason it may run outside the required maintenance windows. Both are approved with the plan: the plan returns to draft (an open approval no longer counts) and is reviewed or approved again, by another administrator with noSelfApproval. Not for stale or automatic plans.
   * `PUT /api/vulnerabilities/plans/{id}/amendment` · requires administrator.
   */
  setRemediationPlanSSubstitutionsAndOverride(id: string, body: PlanAmendment): Promise<RemediationPlan>;
  /**
   * Exclude steps of a remediation plan.
   * Excludes the steps listed (from 0), or without steps every executable step on environmentId, for the Compose project project or the container container; those narrow a listed step to part of it. reason is required. Excluded steps, servers and containers never run and a run records them as excluded or manual, not failed. Excluding only shrinks the plan, so it keeps its review or approval (a waiting approval's description is updated). Audited as vulnerability.plan.exclude. Plans list automatic exclusions too: containers of Compose projects that are not saved Stacks (auto true), which give way to a substituted Procedure.
   * `PUT /api/vulnerabilities/plans/{id}/exclusions` · requires administrator.
   */
  excludeStepsOfRemediationPlan(id: string, body: ExcludeRequest): Promise<RemediationPlan>;
  /**
   * Undo an exclusion.
   * index is the exclusion's position in exclusions. The plan covers more than was approved, so it returns to draft and is reviewed or approved again, by another administrator with noSelfApproval. 409 for automatic exclusions, stale or automatic plans, and while a run of the plan is scheduled, queued or running.
   * `DELETE /api/vulnerabilities/plans/{id}/exclusions/{index}` · requires administrator.
   */
  undoExclusion(id: string, index: string): Promise<RemediationPlan>;
  /**
   * Dry-run a remediation plan.
   * Queues a vulnerability.dryrun execution that checks every step without changing anything: whether it still matches what it was planned from, the maintenance window, the backup gate, that the registry still serves the checked image, the Compose and Git lines it would change, and for packages the package manager's simulation (removals flagged) and the services that would restart. The result is saved on the plan as dryRun.
   * `POST /api/vulnerabilities/plans/{id}/dry-run` · requires operator or administrator.
   */
  dryRunRemediationPlan(id: string): Promise<Job>;
  /**
   * Request approval of a remediation plan.
   * With patching.approval.mode approvals: opens an approval of kind remediation in Approvals, in the policy's workspace (the default workspace when unset), answerable only by signed-in administrators who are members (of the policy's groups when set; not the requester with noSelfApproval), waiting expiresHours. Its description is the plan's summary and dry run. The plan is pending until it is answered: approved makes it reviewed, rejected rejected, expired draft again. 409 in review mode or when the plan is not a draft or rejected.
   * `POST /api/vulnerabilities/plans/{id}/approval` · requires operator or administrator.
   */
  requestApprovalOfRemediationPlan(id: string): Promise<Approval>;
  /**
   * List findings due for a fix check.
   * Open findings without a fix (no-fix, no-candidate, update-insufficient) whose recheck date has come, soonest first. With patching.autoCheck their servers are checked again automatically.
   * `GET /api/vulnerabilities/rechecks` · requires any role.
   */
  listFindingsDueForFixCheck(query?: Query): Promise<Finding[]>;
  /**
   * Delete a remediation plan.
   * Deletes an archived plan and its runs; 409 when the plan is not archived. Needs a step-up by default. The audit log keeps the plan's history (vulnerability.plan.delete, with its name and how many runs went). Also done by the policy's retention.planDeleteDays.
   * `DELETE /api/vulnerabilities/plans/{id}` · requires administrator.
   */
  deleteRemediationPlan(id: string): Promise<OK>;
  /**
   * Run a remediation plan.
   * Runs a reviewed plan: when now (202 Job; 409 outside the maintenance windows when they are required, unless the plan has an approved override; a request override or procedures other than the plan's is 409) or window (200 with the scheduled run, started when the next window opens). Each step needs a recent backup of its servers (backup gate), runs package upgrades through the agent (-os-updates), builds and redeploys, or a Procedure mapped to its step number, then checks the workloads are healthy, rolls images back when they are not, rescans and marks the findings that are gone verified. The first step is a canary; the rest run in batches and stop after the failure limit.
   * `POST /api/vulnerabilities/plans/{id}/runs` · requires administrator.
   */
  runRemediationPlan(id: string, body: RunRequest): Promise<Job>;
  /**
   * List remediation runs.
   * Newest first; plan filters by plan. Each run lists its steps with before and after evidence, backups, rollback conditions and results.
   * `GET /api/vulnerabilities/runs` · requires any role.
   */
  listRemediationRuns(query?: Query): Promise<RemediationRun[]>;
  /**
   * Read a remediation run.
   * `GET /api/vulnerabilities/runs/{id}` · requires any role.
   */
  readRemediationRun(id: string, query?: Query): Promise<RemediationRun>;
  /**
   * Cancel a scheduled remediation run.
   * Only runs still waiting for their window; cancel a running one from its execution.
   * `DELETE /api/vulnerabilities/runs/{id}` · requires administrator.
   */
  cancelScheduledRemediationRun(id: string): Promise<OK>;
  /**
   * List sent reports.
   * Reports sent to the Alerters, newest first.
   * `GET /api/vulnerabilities/reports` · requires any role.
   */
  listSentReports(query?: Query): Promise<ReportDelivery[]>;
  /**
   * Read a report.
   * kind is summary, vulnerabilities, sboms, backups (operators and administrators) or remediation. format json (default), csv (the table) or md. Every report has evidence freshness (advisory database, KEV, EPSS, last scan per server), unresolved risk (open by priority, exploited, overdue, accepted, mitigated with residual risk, suppressed, exceptions expiring) and recovery readiness per server. Limited to the servers the user may see; audited.
   * `GET /api/vulnerabilities/reports/{kind}` · requires any role.
   */
  readReport(kind: string, query?: Query): Promise<VulnerabilityReport>;
  /**
   * Send a report to the Alerters.
   * Delivers the report in Markdown as a vulnerability_report alert to the Alerters that select that type. The weekly summary is sent the same way when scheduled.
   * `POST /api/vulnerabilities/reports/{kind}/send` · requires administrator.
   */
  sendReportToAlerters(kind: string): Promise<ReportSent>;
  /**
   * List AI drafts.
   * AI-written drafts, newest first (subject filters), with the evidence each was grounded in and its review.
   * `GET /api/vulnerabilities/drafts` · requires operator or administrator.
   */
  listAIDrafts(query?: Query): Promise<AIDraft[]>;
  /**
   * Ask for an AI draft.
   * kind weekly, triage (subject is a finding), update-risk or runbook (subject is a plan). Needs AI turned on with an API key in the policy, and access to every server. The evidence is built from findings, plans, coverage and readiness only, with credentials removed, and sent to the Claude API in a vulnerability.ai execution. Drafts are advice to review; nothing runs from them.
   * `POST /api/vulnerabilities/drafts` · requires operator or administrator.
   */
  askForAIDraft(body: DraftRequest): Promise<Job>;
  /**
   * Review an AI draft.
   * approve marks it reviewed; otherwise rejected. Audited.
   * `PUT /api/vulnerabilities/drafts/{id}/review` · requires administrator.
   */
  reviewAIDraft(id: string, body: DraftReview): Promise<ExceptionStatus>;
  /**
   * Compliance overview.
   * Effective and raw scores for the visible assets, per framework, server and project, with open findings by severity, drift counts, waivers expiring within 14 days, blocked admissions and the last scans. Scores are recomputed on the assets the caller may see.
   * `GET /api/compliance/overview` · requires any role.
   */
  complianceOverview(query?: Query): Promise<ComplianceOverview>;
  /**
   * Score history.
   * Daily snapshots for scope (global, asset:<key>, environment:<id>, project:<name>) and framework, from–to (at most two years). Global and project history is for unrestricted readers only.
   * `GET /api/compliance/scores` · requires any role.
   */
  scoreHistory(query?: Query): Promise<ComplianceScorePoint[]>;
  /**
   * Compliance of one asset.
   * asset is an inventory key (server:<id>, container:<env>/<name>, stack:<id>, cluster:<id>, k8s-object:<env>/<ns>/<kind>/<name>, endpoint:<host>:<port>). Latest scan per benchmark with results and evidence, open findings, drift and waivers.
   * `GET /api/compliance/assets/{asset}` · requires any role.
   */
  complianceOfOneAsset(asset: string, query?: Query): Promise<ComplianceAsset>;
  /**
   * List frameworks.
   * Built-in and imported frameworks with their controls.
   * `GET /api/compliance/frameworks` · requires any role.
   */
  listFrameworks(query?: Query): Promise<ComplianceFramework[]>;
  /**
   * Read a framework.
   * Each control's state over the visible assets (passing, supported, failing, manual, unknown), its checks and policies, pass and failure counts and manual evidence.
   * `GET /api/compliance/frameworks/{id}` · requires any role.
   */
  readFramework(id: string, query?: Query): Promise<ComplianceFramework>;
  /**
   * Import or replace a custom framework.
   * Custom frameworks only; built-ins are read-only. Validates control IDs and mappings to existing checks.
   * `PUT /api/compliance/frameworks/{id}` · requires administrator.
   */
  importOrReplaceCustomFramework(id: string, body: ComplianceFrameworkImport): Promise<ComplianceFramework>;
  /**
   * Delete a custom framework.
   * `DELETE /api/compliance/frameworks/{id}` · requires administrator.
   */
  deleteCustomFramework(id: string): Promise<OK>;
  /**
   * Record evidence for a manual control.
   * For organisational controls no check covers: evidence and an optional https link per period (2026, 2026-Q3, 2026-H2 or 2026-10). Audited.
   * `PUT /api/compliance/frameworks/{id}/controls/{control}/evidence` · requires operator or administrator.
   */
  recordEvidenceForManualControl(id: string, control: string, body: ComplianceEvidence): Promise<OK>;
  /**
   * List checks.
   * Built-in, tool and drift checks with their CEL, facts, fix and mappings; filter by source, asset, framework and control.
   * `GET /api/compliance/checks` · requires any role.
   */
  listChecks(query?: Query): Promise<ComplianceCheck[]>;
  /**
   * List benchmarks.
   * `GET /api/compliance/benchmarks` · requires any role.
   */
  listBenchmarks(query?: Query): Promise<ComplianceBenchmark[]>;
  /**
   * List benchmark assignments.
   * `GET /api/compliance/assignments` · requires any role.
   */
  listBenchmarkAssignments(query?: Query): Promise<ComplianceAssignment[]>;
  /**
   * Assign a benchmark.
   * A benchmark on a selector of assets (kinds, environments, groups, tags, projects, assets) with params and a schedule (hourly, daily, weekly or manual). kube-bench, Lynis and OpenSCAP need step-up.
   * `POST /api/compliance/assignments` · requires administrator.
   */
  assignBenchmark(body: ComplianceAssignmentInput): Promise<ComplianceAssignment>;
  /**
   * Change an assignment.
   * Version-checked.
   * `PUT /api/compliance/assignments/{id}` · requires administrator.
   */
  changeAssignment(id: string, body: ComplianceAssignmentInput): Promise<ComplianceAssignment>;
  /**
   * Remove an assignment.
   * Results and findings stay until they age out or resolve.
   * `DELETE /api/compliance/assignments/{id}` · requires administrator.
   */
  removeAssignment(id: string): Promise<OK>;
  /**
   * Scan now.
   * {asset | assignmentId, benchmarks?, checks?}; execution compliance.scan. Servers waiting for approval are refused (409). Tool benchmarks are for administrators.
   * `POST /api/compliance/scans` · requires operator or administrator.
   */
  scanNow(body: ComplianceScanRequest): Promise<Job>;
  /**
   * List scans.
   * Newest first; asset, assignment and status filters (limit 1–500).
   * `GET /api/compliance/scans` · requires any role.
   */
  listScans(query?: Query): Promise<ComplianceScan[]>;
  /**
   * Read a scan.
   * With its results and evidence.
   * `GET /api/compliance/scans/{id}` · requires any role.
   */
  readScan(id: string, query?: Query): Promise<ComplianceScan>;
  /**
   * Download a scan's raw tool report.
   * OpenSCAP ARF, Lynis report or kube-bench JSON, unsealed for the download; audited.
   * `GET /api/compliance/scans/{id}/raw` · requires administrator.
   */
  downloadScanSRawToolReport(id: string, query?: Query): Promise<ComplianceRawReport>;
  /**
   * List findings.
   * Filter by state (open by default, all, resolved, waived, muted), severity, source, check, asset, key, environment, framework and control, q; limit 1–500 and offset.
   * `GET /api/compliance/findings` · requires any role.
   */
  listFindings2(query?: Query): Promise<ComplianceFindingPage>;
  /**
   * Read a finding.
   * With evidence, history, mapped controls, the fix, the waiver and the compliance alert.
   * `GET /api/compliance/findings/{id}` · requires any role.
   */
  readFinding2(id: string, query?: Query): Promise<ComplianceFinding>;
  /**
   * List policies.
   * Compliance policies and, read-only, Fleets governance policies as sources (origin fleets), with open finding counts.
   * `GET /api/compliance/policies` · requires any role.
   */
  listPolicies(query?: Query): Promise<CompliancePolicy[]>;
  /**
   * Create a policy.
   * CEL compiled and run on a sample input of every subject; 400 with positions on errors. A template fills what is empty. Administrators write instance policies; workspace administrators their workspace's flow, action and promotion policies. Step-up when admission is enforce or approve.
   * `POST /api/compliance/policies` · requires operator or administrator.
   */
  createPolicy(body: CompliancePolicyInput): Promise<CompliancePolicy>;
  /**
   * List policy templates.
   * The design's examples and one template per Fleets and Kubernetes rule.
   * `GET /api/compliance/policies/templates` · requires any role.
   */
  listPolicyTemplates(query?: Query): Promise<CompliancePolicyTemplate[]>;
  /**
   * Test a policy.
   * Evaluates draft CEL against a pasted input, Compose file or manifest, or (inventory=true) every visible asset of the subject. Changes nothing.
   * `POST /api/compliance/policies/test` · requires operator or administrator.
   */
  testPolicy(body: CompliancePolicyTest): Promise<CompliancePolicyTestResult>;
  /**
   * Convert a Fleets policy.
   * The equivalent CEL policies and a side-by-side check on current stacks; apply=true creates them and switches the Fleets policy to report only (refused, 409, when they disagree).
   * `POST /api/compliance/policies/convert` · requires administrator.
   */
  convertFleetsPolicy(body: CompliancePolicyConvert): Promise<CompliancePolicyConversion>;
  /**
   * Read a policy.
   * With its versions and open finding count.
   * `GET /api/compliance/policies/{id}` · requires any role.
   */
  readPolicy(id: string, query?: Query): Promise<CompliancePolicy>;
  /**
   * Change a policy.
   * Version-checked; refused for policies a Resource Sync owns. Step-up when admission is enforce or approve.
   * `PUT /api/compliance/policies/{id}` · requires operator or administrator.
   */
  changePolicy(id: string, body: CompliancePolicyInput): Promise<CompliancePolicy>;
  /**
   * Delete a policy.
   * Its findings resolve. Step-up.
   * `DELETE /api/compliance/policies/{id}` · requires operator or administrator.
   */
  deletePolicy(id: string): Promise<OK>;
  /**
   * List admission decisions.
   * Newest first (limit 1–500), outcome filter: hook, server, subject, content digest, outcome, breaches, waivers, approval and approval validity (24 hours, that server only).
   * `GET /api/compliance/admissions` · requires any role.
   */
  listAdmissionDecisions(query?: Query): Promise<ComplianceAdmission[]>;
  /**
   * List waivers.
   * With owner (and whether still active), expiry and status; vulnerability exceptions are included read-only (source vulnerabilities).
   * `GET /api/compliance/waivers` · requires any role.
   */
  listWaivers(query?: Query): Promise<ComplianceWaiver[]>;
  /**
   * Request a waiver.
   * Reason, kind, owner and expiry are required; at most 365 days, 90 for critical findings. High and critical waivers wait for an approval. Admission waivers are for administrators.
   * `POST /api/compliance/waivers` · requires operator or administrator.
   */
  requestWaiver(body: ComplianceWaiverInput): Promise<ComplianceWaiver>;
  /**
   * Renew a waiver.
   * A new waiver linked to the old one, which ends when the new one is active.
   * `POST /api/compliance/waivers/{id}/renew` · requires operator or administrator.
   */
  renewWaiver(id: string, body: ComplianceWaiverInput): Promise<ComplianceWaiver>;
  /**
   * Approve or reject a waiver.
   * For pending waivers; not by the requester. Under separation of duties it needs the Compliance approval right.
   * `POST /api/compliance/waivers/{id}/decision` · requires administrator.
   */
  approveOrRejectWaiver(id: string, body: ComplianceWaiverDecision): Promise<ComplianceWaiver>;
  /**
   * Revoke a waiver.
   * Administrators and the owner revoke; the requester withdraws a pending request. Covered findings reopen.
   * `DELETE /api/compliance/waivers/{id}` · requires operator or administrator.
   */
  revokeWaiver(id: string): Promise<OK>;
  /**
   * List drift.
   * Filter by asset, detector and state (open, resolved, all). Diffs are redacted.
   * `GET /api/compliance/drift` · requires any role.
   */
  listDrift(query?: Query): Promise<ComplianceDrift[]>;
  /**
   * Check for drift now.
   * {asset?, detector?}; execution compliance.drift. Everything needs unrestricted access.
   * `POST /api/compliance/drift/check` · requires operator or administrator.
   */
  checkForDriftNow(body: ComplianceDriftCheck): Promise<Job>;
  /**
   * List host baselines.
   * `GET /api/compliance/baselines` · requires any role.
   */
  listHostBaselines(query?: Query): Promise<ComplianceBaseline[]>;
  /**
   * Create a baseline.
   * From a server's latest facts (scan it first); pending until an administrator approves it.
   * `POST /api/compliance/baselines` · requires operator or administrator.
   */
  createBaseline(body: ComplianceBaselineInput): Promise<ComplianceBaseline>;
  /**
   * Approve a baseline.
   * Not by its creator under separation of duties.
   * `POST /api/compliance/baselines/{id}/approve` · requires administrator.
   */
  approveBaseline(id: string): Promise<ComplianceBaseline>;
  /**
   * Accept drift into a baseline.
   * {drift: [ids]}; a new version, pending approval unless an administrator accepts without separation of duties.
   * `POST /api/compliance/baselines/{id}/accept` · requires operator or administrator.
   */
  acceptDriftIntoBaseline(id: string, body: ComplianceBaselineAccept): Promise<ComplianceBaseline>;
  /**
   * Delete a baseline.
   * Step-up.
   * `DELETE /api/compliance/baselines/{id}` · requires administrator.
   */
  deleteBaseline(id: string): Promise<OK>;
  /**
   * List TLS endpoints.
   * Discovered (Core, HTTPS monitors, websites) and added endpoints with their latest posture and certificate days left.
   * `GET /api/compliance/endpoints` · requires any role.
   */
  listTLSEndpoints(query?: Query): Promise<ComplianceEndpoint[]>;
  /**
   * Add a TLS endpoint.
   * host and port (443); internal (private addresses) needs an administrator.
   * `POST /api/compliance/endpoints` · requires operator or administrator.
   */
  addTLSEndpoint(body: ComplianceEndpointInput): Promise<ComplianceEndpoint>;
  /**
   * Remove an added endpoint.
   * Discovered endpoints are excluded in the settings instead.
   * `DELETE /api/compliance/endpoints/{id}` · requires operator or administrator.
   */
  removeAddedEndpoint(id: string): Promise<OK>;
  /**
   * Build a remediation plan.
   * {findings} or a filter (severity, check, asset); one step per asset and fix binding: a Procedure, an Action, a reconcile action, adopting into a baseline, or by hand.
   * `POST /api/compliance/plans` · requires operator or administrator.
   */
  buildRemediationPlan(body: CompliancePlanInput): Promise<CompliancePlan>;
  /**
   * List remediation plans.
   * `GET /api/compliance/plans` · requires any role.
   */
  listRemediationPlans2(query?: Query): Promise<CompliancePlan[]>;
  /**
   * Read a remediation plan.
   * stale is set when a scan changed its findings since it was built.
   * `GET /api/compliance/plans/{id}` · requires any role.
   */
  readRemediationPlan2(id: string, query?: Query): Promise<CompliancePlan>;
  /**
   * Dry-run a plan.
   * Execution compliance.dryrun; the result is saved on the plan.
   * `POST /api/compliance/plans/{id}/dry-run` · requires operator or administrator.
   */
  dryRunPlan(id: string): Promise<Job>;
  /**
   * Request approval for a plan.
   * 409 when it is not a draft or rejected.
   * `POST /api/compliance/plans/{id}/approval` · requires operator or administrator.
   */
  requestApprovalForPlan(id: string): Promise<Approval>;
  /**
   * Run an approved plan.
   * {when: now|window}. Step-up; under separation of duties the Compliance remediation right. Stale steps are skipped; each step is verified by a targeted rescan.
   * `POST /api/compliance/plans/{id}/run` · requires administrator.
   */
  runApprovedPlan(id: string, body: CompliancePlanRun): Promise<Job>;
  /**
   * Delete a plan.
   * Refused while it runs.
   * `DELETE /api/compliance/plans/{id}` · requires administrator.
   */
  deletePlan(id: string): Promise<OK>;
  /**
   * List generated reports.
   * The caller's own, or every report for administrators: kind, format, parameters, SHA-256 and size.
   * `GET /api/compliance/reports` · requires any role.
   */
  listGeneratedReports(query?: Query): Promise<ComplianceReportRecord[]>;
  /**
   * Download a compliance report.
   * kind framework|asset|waivers|drift|admissions|executive; format pdf|csv|json; framework, asset, from, to. Generated as the caller; CSV is a ZIP for several tables. The file's SHA-256 is recorded (X-WMI-Report-SHA256) and the download audited.
   * `GET /api/compliance/reports/{kind}` · requires any role.
   */
  downloadComplianceReport(kind: string, query?: Query): Promise<ComplianceReport>;
  /**
   * Read compliance settings.
   * `GET /api/compliance/settings` · requires any role.
   */
  readComplianceSettings(query?: Query): Promise<ComplianceSettings>;
  /**
   * Change compliance settings.
   * Version-checked. Step-up.
   * `PUT /api/compliance/settings` · requires administrator.
   */
  changeComplianceSettings(body: ComplianceSettings): Promise<ComplianceSettings>;
  /**
   * List alert deliveries.
   * state unsent (default: pending, failed and exhausted), pending, failed (retrying with exponential backoff from 30 seconds, doubling up to an hour), exhausted (all 8 attempts failed) or sent; newest 200, with the count of each unsent state.
   * `GET /api/alert-deliveries` · requires administrator.
   */
  listAlertDeliveries(query?: Query): Promise<AlertDeliveries>;
  /**
   * Retry an alert delivery.
   * A failed or exhausted delivery is sent again now with a fresh set of attempts; 409 otherwise.
   * `POST /api/alert-deliveries/{id}/retry` · requires administrator.
   */
  retryAlertDelivery(id: string): Promise<OK>;
  /**
   * Read your notification inbox.
   * Your notifications of alerts opened or resolved, newest first, with the unread count. unread=true lists only unread ones; limit 0–200 (default 30).
   * `GET /api/notifications` · requires any role.
   */
  readYourNotificationInbox(query?: Query): Promise<Inbox>;
  /**
   * Mark a notification read.
   * Yours only; 404 otherwise.
   * `POST /api/notifications/{id}/read` · requires any role.
   */
  markNotificationRead(id: string): Promise<OK>;
  /**
   * Mark all your notifications read.
   * `POST /api/notifications/read` · requires any role.
   */
  markAllYourNotificationsRead(): Promise<ReadCount>;
  /**
   * Read your notification settings.
   * minLevel (default warning) and types (empty: every type) of the alerts that reach your inbox.
   * `GET /api/notifications/settings` · requires any role.
   */
  readYourNotificationSettings(query?: Query): Promise<InboxSettings>;
  /**
   * Save your notification settings.
   * minLevel info, warning or critical; types from the alert types.
   * `PUT /api/notifications/settings` · requires any role.
   */
  saveYourNotificationSettings(body: InboxSettings): Promise<InboxSettings>;
  /**
   * List alerts.
   * Open alerts first, then the most recent, with their deliveries. state=open returns only open alerts; limit 1–1000 (default 200). Image updates are one-time events recorded as already resolved.
   * `GET /api/alerts` · requires any role.
   */
  listAlerts(query?: Query): Promise<Alert[]>;
  /**
   * Read instance health.
   * Critical failures of Core and its workers as this Core last checked them (every 30 seconds): the database pool, the execution dispatcher, the data volume, each worker group, and tags no pool runs; with the open Instance health alerts, whether the caller acknowledged each and who did.
   * `GET /api/health/instance` · requires administrator.
   */
  readInstanceHealth(query?: Query): Promise<InstanceHealth>;
  /**
   * Acknowledge an instance health alert.
   * Hides an open Instance health alert from the caller's banner. It stays open, and in Alerts, until its condition clears. 404 when it is resolved or not an Instance health alert. Audited.
   * `POST /api/health/instance/alerts/{id}/acknowledge` · requires administrator.
   */
  acknowledgeInstanceHealthAlert(id: string): Promise<InstanceHealth>;
  /**
   * Resolve an alert.
   * Closes an open alert and notifies Alerters that send resolutions. A condition that persists opens a new alert at the next check.
   * `POST /api/alerts/{id}/resolve` · requires operator or administrator.
   */
  resolveAlert(id: string): Promise<OK>;
  /**
   * List incidents.
   * state open (default), resolved or all; severity 1–4; asset; team; mine=true (you are a responder or were paged); q (title or number); from and to (RFC 3339); before (a number, the cursor) and limit (1–200, default 50). Only incidents you may read: every resource they name must be readable to you, unless you are a responder or on the owning team.
   * `GET /api/incidents` · requires any role.
   */
  listIncidents2(query?: Query): Promise<IncidentPage>;
  /**
   * Open an incident.
   * title (1–200), severity 1–4, optional summary (Markdown), resources ([{kind,id}], each readable to you), assetIds, escalationPolicyId (pages at once), responders ([{userId,role}]). source is manual.
   * `POST /api/incidents` · requires operator or administrator.
   */
  openIncident2(body: IncidentInput): Promise<Incident>;
  /**
   * Read incident settings.
   * `GET /api/incidents/settings` · requires administrator.
   */
  readIncidentSettings(query?: Query): Promise<IncidentSettings>;
  /**
   * Save incident settings.
   * groupMinutes and reopenMinutes 0–1440, linkHours 1–168, retentionDays 90–3650 (default 730), timelineAuditDetails. Current version required.
   * `PUT /api/incidents/settings` · requires administrator.
   */
  saveIncidentSettings(body: IncidentSettings): Promise<IncidentSettings>;
  /**
   * Read an incident.
   * id is the UUID or the number (INC-142 or 142). Includes responders, resources, runbooks, the pages summary and can (acknowledge, resolve, edit, note, merge, review, manage). 404 when you may not read it.
   * `GET /api/incidents/{id}` · requires any role.
   */
  readIncident(id: string, query?: Query): Promise<Incident>;
  /**
   * Change an incident.
   * Responders, operators, team managers and Incident management. title, summary, severity, urgency, assetIds, escalationPolicyId. Current version required; 409 when it changed.
   * `PATCH /api/incidents/{id}` · requires any role.
   */
  changeIncident(id: string, body: IncidentPatch): Promise<Incident>;
  /**
   * Acknowledge an incident.
   * Stops escalation and cancels scheduled pages. Responders, people paged for it, operators. 409 when resolved.
   * `POST /api/incidents/{id}/acknowledge` · requires any role.
   */
  acknowledgeIncident(id: string, body: IncidentTransition): Promise<Incident>;
  /**
   * Mark an incident investigating.
   * `POST /api/incidents/{id}/investigate` · requires any role.
   */
  markIncidentInvestigating(id: string, body: IncidentTransition): Promise<Incident>;
  /**
   * Mark an incident mitigated.
   * Impact has stopped; the cause may remain.
   * `POST /api/incidents/{id}/mitigate` · requires any role.
   */
  markIncidentMitigated(id: string, body: IncidentTransition): Promise<Incident>;
  /**
   * Resolve an incident.
   * Cancels pending pages, notifies channels, and opens a draft review for SEV1–2.
   * `POST /api/incidents/{id}/resolve` · requires any role.
   */
  resolveIncident(id: string, body: IncidentTransition): Promise<Incident>;
  /**
   * Reopen an incident.
   * Within 7 days of resolving. Escalation restarts at step 0.
   * `POST /api/incidents/{id}/reopen` · requires any role.
   */
  reopenIncident(id: string, body: IncidentTransition): Promise<Incident>;
  /**
   * Add a responder.
   * userId, role commander, responder or subscriber; page=true pages them by their high-urgency rules. 422 when the person cannot read what the incident names.
   * `POST /api/incidents/{id}/responders` · requires any role.
   */
  addResponder(id: string, body: ResponderInput): Promise<Incident>;
  /**
   * Remove a responder.
   * `DELETE /api/incidents/{id}/responders/{user}` · requires any role.
   */
  removeResponder(id: string, user: string): Promise<Incident>;
  /**
   * Add a note.
   * body Markdown (1–20,000), pinned optional.
   * `POST /api/incidents/{id}/notes` · requires any role.
   */
  addNote(id: string, body: NoteInput): Promise<IncidentEvent>;
  /**
   * Edit a note.
   * Author only, within 24 hours.
   * `PATCH /api/incidents/{id}/notes/{event}` · requires any role.
   */
  editNote(id: string, event: string, body: NoteInput): Promise<IncidentEvent>;
  /**
   * Delete a note.
   * Author or Incident management; leaves a tombstone on the timeline.
   * `DELETE /api/incidents/{id}/notes/{event}` · requires any role.
   */
  deleteNote(id: string, event: string): Promise<OK>;
  /**
   * Pin a timeline event.
   * pinned true or false. Pinned events seed the review.
   * `POST /api/incidents/{id}/events/{event}/pin` · requires any role.
   */
  pinTimelineEvent(id: string, event: string, body: PinInput): Promise<OK>;
  /**
   * Read an incident's timeline.
   * Newest first, at most 200; before (RFC 3339, the cursor); sources (events, signals, executions, changes, uptime, drift, services). Each related entry is filtered by your access to it; change details need the Auditing right.
   * `GET /api/incidents/{id}/timeline` · requires any role.
   */
  readIncidentSTimeline(id: string, query?: Query): Promise<TimelinePage>;
  /**
   * Merge an incident into another.
   * into is the incident that remains; both must be readable and open. Signals, resources and responders move; this one resolves as merged. Operators, team managers and Incident management.
   * `POST /api/incidents/{id}/merge` · requires any role.
   */
  mergeIncidentIntoAnother(id: string, body: MergeInput): Promise<Incident>;
  /**
   * Attach an alert.
   * alertId; an alert belongs to one incident (409 when it is attached elsewhere).
   * `POST /api/incidents/{id}/signals` · requires any role.
   */
  attachAlert(id: string, body: SignalInput): Promise<Incident>;
  /**
   * Detach a signal.
   * `DELETE /api/incidents/{id}/signals/{signal}` · requires any role.
   */
  detachSignal(id: string, signal: string): Promise<Incident>;
  /**
   * List incident rules.
   * In evaluation order. Also the Incident management right.
   * `GET /api/incident-rules` · requires administrator.
   */
  listIncidentRules(query?: Query): Promise<IncidentRule[]>;
  /**
   * Create an incident rule.
   * source alert, execution, vulnerability, event or compliance; conditions (types, minLevel, environments, stacks, monitors, monitorTags, assets, projects, stages, owners, labelMatchers [{label, op =|!=|=~|!~, value}], workspace, items, folders, tags, minCvss, kev, fixAvailable, integrations, minSeverity, sourceMatches, detailEquals); action incident, suppress or ignore; severity, assetId, escalationPolicyId, groupKey and title (placeholders such as {{.Title}} and {{.Details.name}}), groupMinutes, autoResolve, stop.
   * `POST /api/incident-rules` · requires administrator.
   */
  createIncidentRule(body: IncidentRule): Promise<IncidentRule>;
  /**
   * Update an incident rule.
   * Current version required.
   * `PUT /api/incident-rules/{id}` · requires administrator.
   */
  updateIncidentRule(id: string, body: IncidentRule): Promise<IncidentRule>;
  /**
   * Delete an incident rule.
   * Open incidents it made stay.
   * `DELETE /api/incident-rules/{id}` · requires administrator.
   */
  deleteIncidentRule(id: string, body: Version): Promise<OK>;
  /**
   * Reorder incident rules.
   * Every rule's ID, in the new order.
   * `POST /api/incident-rules/reorder` · requires administrator.
   */
  reorderIncidentRules(body: IDList): Promise<IncidentRule[]>;
  /**
   * Test incident rules.
   * alertId or a sample signal (source, type, level, title, details); returns the matching rule, the incident it would open or join, its severity and policy. Nothing is changed or sent.
   * `POST /api/incident-rules/test` · requires administrator.
   */
  testIncidentRules(body: RuleTest): Promise<RuleTestResult>;
  /**
   * List API key scopes.
   * Every scope the catalog uses (group:verb, read for GET and write otherwise, or a finer verb a route declares) with how many routes it covers; explicit scopes are allowed only by their exact entry. Keys take scopes, group:* or *:read; a key without scopes keeps its role as its only limit.
   * `GET /api/auth/scopes` · requires any role.
   */
  listAPIKeyScopes(query?: Query): Promise<ApiScope[]>;
  /**
   * List inbound integrations.
   * Tokens are never returned; tokenHint is the last four characters. Also the Incident management right.
   * `GET /api/incident-integrations` · requires administrator.
   */
  listInboundIntegrations(query?: Query): Promise<IncidentIntegration[]>;
  /**
   * Create an inbound integration.
   * format events_v2, alertmanager, grafana or generic; defaultSeverity 1–4; assetId and escalationPolicyId route triggers no event rule matches. The token and endpoint are returned once.
   * `POST /api/incident-integrations` · requires administrator.
   */
  createInboundIntegration(body: IncidentIntegration): Promise<IncidentIntegrationCreated>;
  /**
   * Update an inbound integration.
   * Current version required.
   * `PUT /api/incident-integrations/{id}` · requires administrator.
   */
  updateInboundIntegration(id: string, body: IncidentIntegration): Promise<IncidentIntegration>;
  /**
   * Delete an inbound integration.
   * `DELETE /api/incident-integrations/{id}` · requires administrator.
   */
  deleteInboundIntegration(id: string): Promise<OK>;
  /**
   * Rotate an integration token.
   * The old token stops at once; the new one is returned once.
   * `POST /api/incident-integrations/{id}/token` · requires administrator.
   */
  rotateIntegrationToken(id: string): Promise<IncidentIntegrationCreated>;
  /**
   * Read an asset's incident settings.
   * Escalation policy, default severity and runbooks of an inventory asset.
   * `GET /api/incident-assets/{asset}` · requires any role.
   */
  readAssetSIncidentSettings(asset: string, query?: Query): Promise<IncidentAssetSettings>;
  /**
   * Save an asset's incident settings.
   * Incident management, administrators, or a manager of the asset's owner group. Current version required.
   * `PUT /api/incident-assets/{asset}` · requires any role.
   */
  saveAssetSIncidentSettings(asset: string, body: IncidentAssetSettings): Promise<IncidentAssetSettings>;
  /**
   * List an asset's runbooks.
   * `GET /api/incident-assets/{asset}/runbooks` · requires any role.
   */
  listAssetSRunbooks(asset: string, query?: Query): Promise<AssetRunbook[]>;
  /**
   * Replace an asset's runbooks.
   * kind url (https or this instance), wiki, action, flow, procedure or runbook (refId); alertTypes put a runbook first for incidents from those alert types. At most 30.
   * `PUT /api/incident-assets/{asset}/runbooks` · requires any role.
   */
  replaceAssetSRunbooks(asset: string, body: AssetRunbookList): Promise<AssetRunbook[]>;
  /**
   * Read a review.
   * With the incident's pinned timeline entries; 404 when none exists yet.
   * `GET /api/incidents/{id}/review` · requires any role.
   */
  readReview(id: string, query?: Query): Promise<IncidentReview>;
  /**
   * Save a review.
   * sections summary, impact, rootCause, trigger, resolution, wentWell, wentBadly and lucky (Markdown); ownerId; state draft or in_review. Current version required; published reviews are read-only.
   * `PUT /api/incidents/{id}/review` · requires any role.
   */
  saveReview(id: string, body: IncidentReview): Promise<IncidentReview>;
  /**
   * Publish a review.
   * The commander, the review's owner or Incident management.
   * `POST /api/incidents/{id}/review/publish` · requires any role.
   */
  publishReview(id: string): Promise<IncidentReview>;
  /**
   * Reopen a review.
   * `POST /api/incidents/{id}/review/reopen` · requires any role.
   */
  reopenReview(id: string): Promise<IncidentReview>;
  /**
   * List action items.
   * `GET /api/incidents/{id}/action-items` · requires any role.
   */
  listActionItems(id: string, query?: Query): Promise<ActionItem[]>;
  /**
   * Add an action item.
   * title, ownerId, dueOn (YYYY-MM-DD), priority high, normal or low, externalUrl (https).
   * `POST /api/incidents/{id}/action-items` · requires any role.
   */
  addActionItem(id: string, body: ActionItemInput): Promise<ActionItem>;
  /**
   * Change an action item.
   * Current version required; state open, done or wontfix.
   * `PATCH /api/incidents/{id}/action-items/{item}` · requires any role.
   */
  changeActionItem(id: string, item: string, body: ActionItemInput): Promise<ActionItem>;
  /**
   * Delete an action item.
   * `DELETE /api/incidents/{id}/action-items/{item}` · requires any role.
   */
  deleteActionItem(id: string, item: string): Promise<OK>;
  /**
   * List action items across incidents.
   * owner (me or a user ID), state open (default), done, wontfix or all; only items of incidents you may read.
   * `GET /api/action-items` · requires any role.
   */
  listActionItemsAcrossIncidents(query?: Query): Promise<ActionItem[]>;
  /**
   * Link a status page incident.
   * uptimeIncidentId links an existing one; otherwise title, body, state, pageIds (write access needed) and monitorIds create one. The public text is what you send, never the internal title or notes.
   * `POST /api/incidents/{id}/status-page` · requires any role.
   */
  linkStatusPageIncident(id: string, body: StatusPageLink): Promise<Incident>;
  /**
   * Incident metrics.
   * from and to (RFC 3339, at most 400 days; default 30 days), groupBy severity, source, team, week or asset. MTTA, MTTR and time to mitigate (mean, median, p90) in seconds, the share acknowledged within 5 minutes, and pages per person with off-hours pages, over incidents you may read. Merged, wholly suppressed and retroactive incidents are left out.
   * `GET /api/incidents/reports` · requires any role.
   */
  incidentMetrics(query?: Query): Promise<IncidentReport>;
  /**
   * List proposals.
   * `GET /api/incidents/{id}/proposals` · requires any role.
   */
  listProposals(id: string, query?: Query): Promise<IncidentProposal[]>;
  /**
   * Propose an action.
   * kind run (target {kind action|flow, id}, arguments), transition (target {state mitigated|resolved}), severity (target {severity}) or merge (target {id}); rationale required; expiresMinutes 5–120 (30). Opens an approval (kind incident, sign-in, no self-approval, operators and administrators); approving carries it out as the approver, under their own permissions. At most 10 open per incident.
   * `POST /api/incidents/{id}/proposals` · requires any role.
   */
  proposeAction(id: string, body: ProposalInput): Promise<IncidentProposal>;
  /**
   * Withdraw a proposal.
   * The proposer only; closes its approval.
   * `POST /api/incidents/{id}/proposals/{proposal}/withdraw` · requires any role.
   */
  withdrawProposal(id: string, proposal: string): Promise<IncidentProposal>;
  /**
   * Read an incident's responder context.
   * One bundle for responders and automated agents: the incident with resources, responders and runbooks; attached alerts with details; who each policy step pages now; the last 100 timeline entries; similar incidents of 90 days with their published review summaries; proposals; and blast radius when the inventory provides it. Filtered like the separate reads; never secrets or contact methods.
   * `GET /api/incidents/{id}/context` · requires any role.
   */
  readIncidentSResponderContext(id: string, query?: Query): Promise<IncidentContext>;
  /**
   * List an incident's pages.
   * Each page's person or Alerter, contact kind, provider, step, state, attempts and last error (addresses scrubbed). Only the paged person sees their own method's hint.
   * `GET /api/incidents/{id}/pages` · requires any role.
   */
  listIncidentSPages(id: string, query?: Query): Promise<IncidentPageDelivery[]>;
  /**
   * Retry a page.
   * A failed or exhausted page, with a fresh set of attempts; 409 when the incident no longer waits for an acknowledgement.
   * `POST /api/incident-pages/{id}/retry` · requires administrator.
   */
  retryPage(id: string): Promise<OK>;
  /**
   * List on-call schedules.
   * With who is on call now, the next handoff and gap warnings for 14 days.
   * `GET /api/oncall/schedules` · requires any role.
   */
  listOnCallSchedules(query?: Query): Promise<OnCallSchedule[]>;
  /**
   * Create an on-call schedule.
   * Incident management, administrators, or a manager of teamId. name, timezone (IANA), layers [{name, rotation daily|weekly|custom, shiftMinutes (custom, 60–525600), handoff, participants (user IDs in order), restrictions [{days 1–7, from HH:MM, to HH:MM}], starts, ends}] (1–10). Daily and weekly shifts follow the wall clock across daylight saving changes.
   * `POST /api/oncall/schedules` · requires any role.
   */
  createOnCallSchedule(body: OnCallSchedule): Promise<OnCallSchedule>;
  /**
   * Read an on-call schedule.
   * Includes overrides and gap warnings for the next 14 days.
   * `GET /api/oncall/schedules/{id}` · requires any role.
   */
  readOnCallSchedule(id: string, query?: Query): Promise<OnCallSchedule>;
  /**
   * Update an on-call schedule.
   * Current version required; layers are replaced.
   * `PUT /api/oncall/schedules/{id}` · requires any role.
   */
  updateOnCallSchedule(id: string, body: OnCallSchedule): Promise<OnCallSchedule>;
  /**
   * Delete an on-call schedule.
   * 409 while an escalation policy uses it.
   * `DELETE /api/oncall/schedules/{id}` · requires any role.
   */
  deleteOnCallSchedule(id: string): Promise<OK>;
  /**
   * List shifts.
   * from and to (RFC 3339, at most 93 days apart; default the next 14 days): each layer's shifts and the final schedule with overrides applied.
   * `GET /api/oncall/schedules/{id}/shifts` · requires any role.
   */
  listShifts(id: string, query?: Query): Promise<ShiftList>;
  /**
   * List overrides.
   * `GET /api/oncall/schedules/{id}/overrides` · requires any role.
   */
  listOverrides(id: string, query?: Query): Promise<Override[]>;
  /**
   * Add an override.
   * userId (default you), starts, ends (future, at most 93 days), reason. Participants may cover shifts themselves; managers and Incident management for anyone.
   * `POST /api/oncall/schedules/{id}/overrides` · requires any role.
   */
  addOverride(id: string, body: OverrideInput): Promise<Override>;
  /**
   * Remove an override.
   * Its creator, the people it concerns, managers or Incident management.
   * `DELETE /api/oncall/schedules/{id}/overrides/{override}` · requires any role.
   */
  removeOverride(id: string, override: string): Promise<OK>;
  /**
   * Turn on the ICS feed.
   * Returns the feed URL with its token once; again rotates it.
   * `POST /api/oncall/schedules/{id}/ics` · requires any role.
   */
  turnOnICSFeed(id: string): Promise<ICSFeed>;
  /**
   * Turn off the ICS feed.
   * `DELETE /api/oncall/schedules/{id}/ics` · requires any role.
   */
  turnOffICSFeed(id: string): Promise<OK>;
  /**
   * Who is on call.
   * schedule, policy or asset: each step's people now, and problems (nobody on call, no verified contact method).
   * `GET /api/oncall/now` · requires any role.
   */
  whoIsOnCall(query?: Query): Promise<OnCallNow>;
  /**
   * Your on-call.
   * Your shifts for 30 days, open incidents you are on, and your open action items.
   * `GET /api/me/oncall` · requires any role.
   */
  yourOnCall(query?: Query): Promise<MyOnCall>;
  /**
   * List escalation policies.
   * `GET /api/escalation-policies` · requires any role.
   */
  listEscalationPolicies(query?: Query): Promise<EscalationPolicy[]>;
  /**
   * Create an escalation policy.
   * Incident management, administrators, or a manager of teamId. steps [{delayMinutes 1–1440, targets [{kind user|schedule|group, id}] (1–10)}] (1–20), repeats 0–9, ackTimeoutMinutes 0–1440, alerterIds (channel posts; administrators choose them), fallback admins or none.
   * `POST /api/escalation-policies` · requires any role.
   */
  createEscalationPolicy(body: EscalationPolicy): Promise<EscalationPolicy>;
  /**
   * Read an escalation policy.
   * With who each step would page now, and warnings (a step nobody can be paged on).
   * `GET /api/escalation-policies/{id}` · requires any role.
   */
  readEscalationPolicy(id: string, query?: Query): Promise<EscalationPolicy>;
  /**
   * Update an escalation policy.
   * Current version required. Open incidents continue from their current step.
   * `PUT /api/escalation-policies/{id}` · requires any role.
   */
  updateEscalationPolicy(id: string, body: EscalationPolicy): Promise<EscalationPolicy>;
  /**
   * Delete an escalation policy.
   * 409 while rules, integrations or assets use it.
   * `DELETE /api/escalation-policies/{id}` · requires any role.
   */
  deleteEscalationPolicy(id: string): Promise<OK>;
  /**
   * Read whether a person can be paged.
   * Kinds, verification and last result only.
   * `GET /api/users/{id}/contact-summary` · requires administrator.
   */
  readWhetherPersonCanBePaged(id: string, query?: Query): Promise<ContactSummary>;
  /**
   * List paging providers.
   * The instance, team and workspace providers you may manage: administrators and Incident management see all, team managers their teams', workspace admins their workspaces'. Secrets are never returned.
   * `GET /api/incident-providers` · requires any role.
   */
  listPagingProviders(query?: Query): Promise<PagingProvider[]>;
  /**
   * Add a paging provider.
   * scope instance, team or workspace with scopeId; channel email or sms; kind (email for SMTP, an email kind such as sendgrid, or an SMS kind such as twilio) and its destination without recipients. One enabled provider per scope and channel. Addresses pass the SSRF guard for non-administrators.
   * `POST /api/incident-providers` · requires any role.
   */
  addPagingProvider(body: PagingProviderInput): Promise<PagingProvider>;
  /**
   * Update a paging provider.
   * Current version required. Empty secret fields keep the stored values; the scope cannot change.
   * `PUT /api/incident-providers/{id}` · requires any role.
   */
  updatePagingProvider(id: string, body: PagingProviderInput): Promise<PagingProvider>;
  /**
   * Delete a paging provider.
   * `DELETE /api/incident-providers/{id}` · requires any role.
   */
  deletePagingProvider(id: string): Promise<OK>;
  /**
   * Test a paging provider.
   * Sends one message to your own verified method of its channel; at most 5 an hour.
   * `POST /api/incident-providers/{id}/test` · requires any role.
   */
  testPagingProvider(id: string): Promise<IncidentTestResult>;
  /**
   * List Alerter destination kinds.
   * Every destination: the eight built-in kinds (builtin, with their own fields) and the registered ones with their settings (key, label, type text, url, secret, textarea, select, number or bool, required, options, hint, placeholder, default), group (chat, incident, push, sms, email, automation, other), a link to the provider's setup page, and whether it is a template webhook preset. Registered kinds keep their settings in destination.fields; secret ones are write-only like other secrets.
   * `GET /api/alerters/kinds` · requires administrator.
   */
  listAlerterDestinationKinds(query?: Query): Promise<AlerterKind[]>;
  /**
   * List Alerters.
   * Secret destination fields are never returned; configured lists those that are set.
   * `GET /api/alerters` · requires administrator.
   */
  listAlerters(query?: Query): Promise<Alerter[]>;
  /**
   * Create an Alerter.
   * kind is slack (also Mattermost), discord, telegram, ntfy, gotify, apprise (destination.url an Apprise API /notify/<key> address, or /notify with destination.targets; optionally destination.tag), email or webhook, or a registered kind from /api/alerters/kinds with its settings in destination.fields. Empty types selects every alert type; minLevel is info, warning or critical; allow and block list environments and stacks by ID, containers as <environment ID>/<name>, uptime monitors (monitor) and monitor tags (monitor-tag) by ID. uptimeDefault ticks the Alerter on new uptime monitors.
   * `POST /api/alerters` · requires administrator.
   */
  createAlerter(body: AlerterInput): Promise<Alerter>;
  /**
   * Update an Alerter.
   * Current version required. Empty secret fields keep their saved values while the kind is unchanged.
   * `PUT /api/alerters/{id}` · requires administrator.
   */
  updateAlerter(id: string, body: AlerterInput): Promise<Alerter>;
  /**
   * Delete an Alerter.
   * Also removes its delivery history.
   * `DELETE /api/alerters/{id}` · requires administrator.
   */
  deleteAlerter(id: string): Promise<OK>;
  /**
   * Send a test notification.
   * Sends immediately; 502 reports the destination's error.
   * `POST /api/alerters/{id}/test` · requires administrator.
   */
  sendTestNotification(id: string): Promise<OK>;
  /**
   * Read activity history.
   * Newest first, 200 per page (limit 1–500). before=<id> continues after the last entry shown. Filters: actor (exact), action (exact, or a prefix ending in . or *), resource (substring), outcome (exact, or failure for anything but success), category (change, identity, execution, request, access, authentication, authorization), q (text in any field or the details), from and to (RFC 3339 or YYYY-MM-DD).
   * `GET /api/audit` · requires administrator.
   */
  readActivityHistory(query?: Query): Promise<AuditEvent[]>;
  /**
   * List audit filter values.
   * Actors and actions that appear in the trail, and the categories.
   * `GET /api/audit/facets` · requires administrator.
   */
  listAuditFilterValues(query?: Query): Promise<AuditFacets>;
  /**
   * Export activity history.
   * The entries matching the same filters as GET /api/audit, oldest first, up to 100000 (limit), as format=jsonl (default) or csv, with sequence numbers and digests. Audited.
   * `GET /api/audit/export` · requires administrator.
   */
  exportActivityHistory(query?: Query): Promise<AuditExport>;
  /**
   * Verify the audit chain.
   * Seals finished entries, then recomputes every digest from the anchor: removed entries show as missing sequence numbers, changed ones as digests that do not match. Audited.
   * `GET /api/audit/verify` · requires administrator.
   */
  verifyAuditChain(query?: Query): Promise<AuditVerification>;
  /**
   * Read audit settings.
   * `GET /api/audit/settings` · requires administrator.
   */
  readAuditSettings(query?: Query): Promise<AuditSettings>;
  /**
   * Save audit settings.
   * retentionDays 30–3650, or 0 to keep everything; entries are pruned only after every enabled destination forwarded them, and the chain continues from the last pruned digest. recordReads records reads of logs, inspections, sources, file contents, exports and terminals. Current version required.
   * `PUT /api/audit/settings` · requires administrator.
   */
  saveAuditSettings(body: AuditSettings): Promise<AuditSettings>;
  /**
   * List audit destinations.
   * Syslog servers and HTTP collectors that receive the trail, with their position, lag and last error. Header values are never returned.
   * `GET /api/audit/destinations` · requires administrator.
   */
  listAuditDestinations(query?: Query): Promise<AuditDestination[]>;
  /**
   * Create an audit destination.
   * kind syslog (address host:port, transport udp, tcp or tls with RFC 6587 octet counting, format rfc5424, cef or json) or http (an http(s) URL, format json lines or splunk HEC, optional header such as Authorization, write-only). categories limits what is sent; sources are audit and service (Core and worker logs). New destinations start at the newest entry unless backfill is set. Delivery is at least once: the position moves only after the destination accepts a batch.
   * `POST /api/audit/destinations` · requires administrator.
   */
  createAuditDestination(body: AuditDestinationInput): Promise<AuditDestination>;
  /**
   * Update an audit destination.
   * Current version required. An empty headerValue keeps the saved one unless clearHeader is set.
   * `PUT /api/audit/destinations/{id}` · requires administrator.
   */
  updateAuditDestination(id: string, body: AuditDestinationInput): Promise<AuditDestination>;
  /**
   * Delete an audit destination.
   * `DELETE /api/audit/destinations/{id}` · requires administrator.
   */
  deleteAuditDestination(id: string): Promise<OK>;
  /**
   * Send a test entry.
   * 502 with the destination's error when it does not accept it.
   * `POST /api/audit/destinations/{id}/test` · requires administrator.
   */
  sendTestEntry(id: string): Promise<OK>;
  /**
   * List resources.
   * The catalog of environments, stacks, repositories, resource syncs, GitOps automations, procedures, Actions, schedules, registries and Git webhooks with their tags, descriptions and quick links. Viewers and operators see environments only. Filter with kind, tag and q (name, context, description, tags, links); sort name, kind or context; order asc or desc; limit 1–500 (default 50); offset. kinds counts matches per kind; tags lists every tag in use.
   * `GET /api/resources` · requires any role.
   */
  listResources(query?: Query): Promise<ResourcePage>;
  /**
   * Update resource details.
   * Replaces the description (500 characters), tags (20 of 40 characters) and quick links (10 http or https addresses). Environment tags are the same tags servers and onboarding keys use.
   * `PUT /api/resources/{kind}/{id}` · requires administrator.
   */
  updateResourceDetails(kind: string, id: string, body: ResourceDetails): Promise<ResourceDetails>;
  /**
   * List inventory assets.
   * Assets the caller may read (resource mode, Automation workspaces, website membership and plugin asset rules apply); merged facets are shown once. Filters: kind (repeatable), q (name, key, identifiers, tags, description), tag, project, owner, criticality, effectiveCriticality, stage, lifecycle, health, source, warrantyBefore, state (present by default; missing, removed or any), automation=hide. groupBy returns counts per kind, project, owner, stage, server, workspace, site or tag:<key>. sort name, kind, criticality, health or location; order desc. offset; limit up to 500. attention counts what needs a look among readable assets.
   * `GET /api/inventory/assets` · requires any role.
   */
  listInventoryAssets(query?: Query): Promise<InventoryPage>;
  /**
   * Create a manual asset.
   * kind service, hardware or external; name 1–120 characters; attributes as in PUT …/attributes. Needs the Inventory management right, or for a service, being a manager of its owner group. Audited.
   * `POST /api/inventory/assets` · requires any role.
   */
  createManualAsset(body: InventoryManualInput): Promise<InventoryAsset>;
  /**
   * Read an inventory asset.
   * By ID or key. 404 when the caller may not read it. Facets the caller may not read are left out (a merged server shows its Proxmox facet only with Infrastructure administration). Facts never contain secrets.
   * `GET /api/inventory/assets/{id}` · requires any role.
   */
  readInventoryAsset(id: string, query?: Query): Promise<InventoryAsset>;
  /**
   * Remove a manual asset.
   * Manual assets only (409 for discovered ones); needs the Inventory management right. Its edges go with it; history stays for the audit trail's retention. Audited.
   * `DELETE /api/inventory/assets/{id}` · requires any role.
   */
  removeManualAsset(id: string): Promise<OK>;
  /**
   * Update an asset's attributes.
   * Owner, project, criticality, stage, lifecycle, hardware and warranty fields, notes, tags, description and quick links. Needs write on the asset's resource, the right for its area (Infrastructure administration, Backup operations), the Inventory management right, or for criticality and stage being a manager of its owner group. version is required; 409 when it changed. A hardware field that differs from what discovery reports is kept as an override. Audited as inventory.attributes with the diff.
   * `PUT /api/inventory/assets/{id}/attributes` · requires any role.
   */
  updateAssetSAttributes(id: string, body: InventoryAttributes): Promise<InventoryAttributes>;
  /**
   * List an asset's relationships.
   * direction in, out or both (default); depth 1–4 (default 1); types filters edge types (comma-separated); state active (default), suggested or stale. Edges to assets the caller may not read are left out.
   * `GET /api/inventory/assets/{id}/relationships` · requires any role.
   */
  listAssetSRelationships(id: string, query?: Query): Promise<InventoryRelationships>;
  /**
   * Read an asset's change history.
   * Newest first, 200 at a time; before (a change ID) pages. Diffs cover tracked facts, attributes and edges.
   * `GET /api/inventory/assets/{id}/history` · requires any role.
   */
  readAssetSChangeHistory(id: string, query?: Query): Promise<InventoryChange[]>;
  /**
   * Read an asset's timeline.
   * History merged with the asset's alerts and open incidents, newest first. from and to (RFC 3339) bound it; the last 30 days by default.
   * `GET /api/inventory/assets/{id}/timeline` · requires any role.
   */
  readAssetSTimeline(id: string, query?: Query): Promise<InventoryTimelineEntry[]>;
  /**
   * Add a note to an asset.
   * kind note or maintenance; text up to 4,000 characters. Needs the same access as attributes. Audited.
   * `POST /api/inventory/assets/{id}/notes` · requires any role.
   */
  addNoteToAsset(id: string, body: InventoryNoteInput): Promise<InventoryChange>;
  /**
   * Split a merged asset.
   * Separates the named facets; the pairs are never merged again automatically. Needs the Inventory management or Infrastructure administration right. Audited.
   * `POST /api/inventory/assets/{id}/split` · requires any role.
   */
  splitMergedAsset(id: string, body: InventorySplitInput): Promise<OK>;
  /**
   * Change several assets.
   * Up to 500 asset IDs; sets owner group, project, criticality or stage, and adds or removes tags, on each asset the caller may change. refused says why the others were left. Audited.
   * `PUT /api/inventory/bulk` · requires any role.
   */
  changeSeveralAssets(body: InventoryBulkInput): Promise<InventoryBulkResult>;
  /**
   * Find an asset by key or identifier.
   * key (also environment:<id> and Compliance's stack:<environment>/<project>), or identifier as scheme:value (serial, mac, smbios-uuid, machine-id, cloud-instance:<provider>:<id>, fqdn, ip, s3-bucket …). 404 when none the caller may read matches.
   * `GET /api/inventory/lookup` · requires any role.
   */
  findAssetByKeyOrIdentifier(query?: Query): Promise<InventoryAsset>;
  /**
   * Add a relationship.
   * from and to are asset IDs or keys; type runs-on, part-of, depends-on, routes-to, backed-up-by, monitored-by, stores-on or provisions; via optional; reason required. Needs write (or the Inventory management right) on from and read on to. 409 for a runs-on or part-of cycle or a duplicate. Audited.
   * `POST /api/inventory/edges` · requires any role.
   */
  addRelationship(body: InventoryEdgeInput): Promise<InventoryEdge>;
  /**
   * Remove a relationship.
   * Manual and imported relationships only; discovered and plugin ones go with their evidence. Same access as adding. Audited.
   * `DELETE /api/inventory/edges/{id}` · requires any role.
   */
  removeRelationship(id: string): Promise<OK>;
  /**
   * Confirm or reject a suggested relationship.
   * decision confirm (it becomes manual, keeping its evidence) or reject (never suggested again); for a stale relationship, confirm keeps it and reject removes it. Same access as adding. Audited.
   * `POST /api/inventory/edges/{id}/decision` · requires any role.
   */
  confirmOrRejectSuggestedRelationship(id: string, body: InventoryDecision): Promise<InventoryEdge>;
  /**
   * List identity matches.
   * Pairs of assets that may be the same machine (weak identifiers), and conflicting claims of strong ones (conflict). state suggested (default), accepted, rejected or all. Needs the Inventory management or Infrastructure administration right.
   * `GET /api/inventory/matches` · requires any role.
   */
  listIdentityMatches(query?: Query): Promise<InventoryMatch[]>;
  /**
   * Accept or reject an identity match.
   * decision accept (merges, the primary facet chosen by precedence) or reject. Same right as listing. Audited as inventory.merge.accept or inventory.merge.reject.
   * `POST /api/inventory/matches/{id}/decision` · requires any role.
   */
  acceptOrRejectIdentityMatch(id: string, body: InventoryDecision): Promise<OK>;
  /**
   * Read the service map.
   * focus (an asset ID or key) with depth 1–4 (default 2) and direction, or the whole readable inventory. The list's filters, types (edge types) and automation=show (Automation and delivery kinds are hidden by default). Over 400 assets without a focus (or grouped=1) returns groups by groupBy (kind by default) with counts, health and edges between groups; expand names groups to open. layers adds incidents, findings or changes (last 24 hours); suggested=1 adds suggested edges. At most 1,500 assets (truncated).
   * `GET /api/inventory/graph` · requires any role.
   */
  readServiceMap(query?: Query): Promise<InventoryGraph>;
  /**
   * Read asset health.
   * ids (up to 500, comma-separated or repeated). State down, degraded, maintenance, ok or unknown with its reasons, and the atRisk, unprotected and unwatched markers. Assets the caller may not read are left out.
   * `GET /api/inventory/health` · requires any role.
   */
  readAssetHealth(query?: Query): Promise<InventoryHealth[]>;
  /**
   * Analyse the impact of an operation.
   * targets (asset IDs or keys) with operation (stop, restart, reboot, upgrade, delete, restore, scale-down, disconnect, down), or route (a catalog method and actual path) resolved through the operation registry (404 when the route has no impact analysis). Down, interrupted, reduced capacity, at risk, unprotected and will-alert groups; owners and on-call; incidents, maintenance and recent changes. hidden counts affected assets the caller may not read, without naming them. incomplete when the depth or size cap was reached. policy says what the impact policy asks of the confirmation. Reads only; nothing is recorded.
   * `POST /api/inventory/impact` · requires any role.
   */
  analyseImpactOfOperation(body: InventoryImpactInput): Promise<InventoryImpact>;
  /**
   * Export the inventory.
   * format csv (default) or json; what assets (default) or graph (json: nodes and edges). The list's filters. Only assets the caller may read; facts as collected; never secrets. Up to 100,000 rows. Audited as inventory.export with the filters and the row count.
   * `GET /api/inventory/export` · requires any role.
   */
  exportInventory(query?: Query): Promise<InventoryExport>;
  /**
   * Import manual assets from CSV.
   * csv (2 MiB, 5,000 rows) with a header row naming name and attribute fields (kind, manufacturer, model, serial, assetTag, supplier, orderRef, purchaseDate, cost, currency, warrantyEnd, supportEnd, endOfLife, site, location, rack, rackUnit, lifecycle, stage, criticality, notes, tags (;-separated), description). Rows update the manual asset with the same asset tag or serial, else create one. dryRun reports what would happen. Needs the Inventory management right. Audited.
   * `POST /api/inventory/import` · requires any role.
   */
  importManualAssetsFromCSV(body: InventoryImportInput): Promise<InventoryImportResult>;
  /**
   * List asset kinds.
   * Core's and installed plugins' asset kinds with their category, icon, fact fields and whether the map hides them by default, and the edge types.
   * `GET /api/inventory/kinds` · requires any role.
   */
  listAssetKinds(query?: Query): Promise<InventoryKinds>;
  /**
   * List inventory sources.
   * Each collector's last run, duration, asset and edge counts, error and unreachable scopes (environments, clusters, repositories).
   * `GET /api/inventory/sources` · requires administrator.
   */
  listInventorySources(query?: Query): Promise<InventorySource[]>;
  /**
   * Collect an inventory source now.
   * Runs the collector (up to 2 minutes), then correlation. 502 with why when it fails. Audited.
   * `POST /api/inventory/sources/{source}/collect` · requires administrator.
   */
  collectInventorySourceNow(source: string): Promise<InventorySource>;
  /**
   * List saved inventory views.
   * The caller's own views and those shared with their groups or the organization. Data in a view is always read as the viewer.
   * `GET /api/inventory/views` · requires any role.
   */
  listSavedInventoryViews(query?: Query): Promise<InventoryView[]>;
  /**
   * Save an inventory view.
   * kind map or list; ownerKind user (default), group (its managers) or organization (administrators); query and positions are JSON objects (256 KiB together). Up to 100 views per person. Sharing is audited.
   * `POST /api/inventory/views` · requires any role.
   */
  saveInventoryView(body: InventoryViewInput): Promise<InventoryView>;
  /**
   * Update a saved inventory view.
   * Its owner, a manager of its group, or an administrator; version required, 409 when it changed.
   * `PUT /api/inventory/views/{id}` · requires any role.
   */
  updateSavedInventoryView(id: string, body: InventoryViewInput): Promise<InventoryView>;
  /**
   * Delete a saved inventory view.
   * Its owner, a manager of its group, or an administrator.
   * `DELETE /api/inventory/views/{id}` · requires any role.
   */
  deleteSavedInventoryView(id: string): Promise<OK>;
  /**
   * List projects.
   * Every project with the number of readable assets in it (their effective project). Projects group and scope assets; they grant no access.
   * `GET /api/inventory/projects` · requires any role.
   */
  listProjects(query?: Query): Promise<InventoryProject[]>;
  /**
   * Create a project.
   * Needs the Inventory management right. name 1–80 characters, unique ignoring case. Audited.
   * `POST /api/inventory/projects` · requires any role.
   */
  createProject(body: InventoryProjectInput): Promise<InventoryProject>;
  /**
   * Update a project.
   * Needs the Inventory management right. Audited.
   * `PUT /api/inventory/projects/{id}` · requires any role.
   */
  updateProject(id: string, body: InventoryProjectInput): Promise<InventoryProject>;
  /**
   * Delete a project.
   * Needs the Inventory management right. Assets keep everything else; their project is cleared. Audited.
   * `DELETE /api/inventory/projects/{id}` · requires any role.
   */
  deleteProject(id: string): Promise<OK>;
  /**
   * Read the Backstage import settings.
   * Repositories whose catalog-info.yaml files are imported, their paths and the last import's entity count and errors.
   * `GET /api/inventory/backstage` · requires administrator.
   */
  readBackstageImportSettings(query?: Query): Promise<InventoryBackstage>;
  /**
   * Update the Backstage import settings.
   * repositories: [{repositoryId, paths}] (up to 100 repositories and 50 YAML paths each, inside the repository). A read-only import: Component and System become services, Resource an external asset (or the asset its wemanageit.io/asset annotation names), Domain a project, dependsOn and partOf edges; nothing is written to the repositories and no location URL is followed. Audited.
   * `PUT /api/inventory/backstage` · requires administrator.
   */
  updateBackstageImportSettings(body: InventoryBackstage): Promise<InventoryBackstage>;
  /**
   * Read inventory settings.
   * Collection interval, inference (network inference separately), DNS enrichment (on by default), warranty alert days, owner requirement and the impact policy. History retention follows the audit trail's.
   * `GET /api/inventory/settings` · requires administrator.
   */
  readInventorySettings(query?: Query): Promise<InventorySettings>;
  /**
   * Update inventory settings.
   * collectSeconds 60–3600; warrantyAlertDays up to four of 1–730; requireOwnerFor and impactPolicy.typedConfirmation 0–4. DNS enrichment resolves domains through the probe guard's resolver and never connects. Audited.
   * `PUT /api/inventory/settings` · requires administrator.
   */
  updateInventorySettings(body: InventorySettings): Promise<InventorySettings>;
  /**
   * Search everything.
   * q of 1–200 characters in the search query language (docs/SEARCH.md); kinds limits it to types (comma-separated). Up to 8 matches per type from the caller's scope, ranked, with matching commands; a one-character query searches the caller's recent items. Results never include what the caller cannot open, and more is computed in their scope. While the index is first built, answers come from the previous search.
   * `GET /api/search` · requires any role.
   */
  searchEverything(query?: Query): Promise<SearchResults>;
  /**
   * Search resources.
   * q, kinds, cursor, limit (1–100, default 25) and facets=1 for facet counts. Totals and facets count only what is in the caller's scope; a reference facet (server, workspace) names only what the caller can see.
   * `GET /api/search/results` · requires any role.
   */
  searchResources(query?: Query): Promise<SearchPage>;
  /**
   * Search logs, executions, audit and alert history.
   * q with in: (logs, executions, scripts, audit, alerts, incidents; several are merged by time), from and to (RFC 3339, a date or relative such as -24h; the last 24 hours by default), cursor, limit (1–500, default 100), histogram=1. Newest first. Time-boxed to 3 seconds: partial is set when time ran out, and nextCursor continues. A source the caller may not search is reported as unknown. Executions and scripts are matched by whole words.
   * `GET /api/search/text` · requires any role.
   */
  searchLogsExecutionsAuditAndAlertHistory(query?: Query): Promise<TextSearchPage>;
  /**
   * List searchable types and fields.
   * Types, their fields, and the text sources (in:) the caller may search.
   * `GET /api/search/types` · requires any role.
   */
  listSearchableTypesAndFields(query?: Query): Promise<SearchTypes>;
  /**
   * Suggest field values.
   * field and prefix; up to 20 values from the caller's scope.
   * `GET /api/search/suggest` · requires any role.
   */
  suggestFieldValues(query?: Query): Promise<SearchSuggestions>;
  /**
   * List commands.
   * Commands the caller may run, for the command palette; type and id add the commands on that result. Running one calls its own endpoint, with its own checks, step-up and approvals.
   * `GET /api/search/commands` · requires any role.
   */
  listCommands(query?: Query): Promise<SearchCommands>;
  /**
   * List saved searches.
   * The caller's saved searches and those shared with their groups and workspaces. Results are always computed as the person viewing them.
   * `GET /api/search/saved` · requires any role.
   */
  listSavedSearches(query?: Query): Promise<SavedSearchList>;
  /**
   * Save a search.
   * name, query, scope (all, entities, records or logs), pinned, sharedWith (group:<id> or workspace:<id> the caller belongs to; not individuals, not Everyone).
   * `POST /api/search/saved` · requires any role.
   */
  saveSearch(body: SavedSearchInput): Promise<SavedSearch>;
  /**
   * Update a saved search.
   * Owner only. version must match (409 otherwise).
   * `PUT /api/search/saved/{id}` · requires any role.
   */
  updateSavedSearch(id: string, body: SavedSearchInput): Promise<SavedSearch>;
  /**
   * Delete a saved search.
   * Owner only.
   * `DELETE /api/search/saved/{id}` · requires any role.
   */
  deleteSavedSearch(id: string): Promise<OK>;
  /**
   * Record an opened result.
   * type and id of a result the caller opened; ranks the caller's own results. Results the caller cannot see are ignored.
   * `POST /api/search/recent` · requires any role.
   */
  recordOpenedResult(body: SearchRecentInput): Promise<OK>;
  /**
   * Search index status.
   * Generation, rebuild progress, documents per type, queued changes and their lag, the indexes search builds on other tables, and whether pg_trgm is available (with a warning when it is not).
   * `GET /api/search/status` · requires administrator.
   */
  searchIndexStatus(query?: Query): Promise<SearchStatus>;
  /**
   * Rebuild the search index.
   * Rebuilds every type on the active Core; search keeps answering from the current index. At most once an hour.
   * `POST /api/search/rebuild` · requires administrator.
   */
  rebuildSearchIndex(): Promise<Job>;
  /**
   * Read search settings.
   * auditQueryText: whether search queries are recorded in the audit trail (redacted).
   * `GET /api/search/settings` · requires administrator.
   */
  readSearchSettings(query?: Query): Promise<SearchSettings>;
  /**
   * Save search settings.
   * `PUT /api/search/settings` · requires administrator.
   */
  saveSearchSettings(body: SearchSettings): Promise<SearchSettings>;
  /**
   * Read the dashboard summary.
   * Environment, server and open alert counts for everyone. Administrators also get backups (enabled policies, those needing attention, those failing), executions (running, queued; failed and succeeded in the last 24 hours), GitOps automations failing or waiting, enabled schedules with failed or blocked runs in the last 24 hours, and servers whose certificates expire within 14 days.
   * `GET /api/summary` · requires any role.
   */
  readDashboardSummary(query?: Query): Promise<Summary>;
  /**
   * Read what needs attention.
   * The dashboard's attention queue: open warning and critical alerts, approvals the caller may answer, and the caller's actionable vulnerabilities (P1 and P2, known exploited, overdue); administrators also get failed executions in the last 24 hours and server certificates expiring within 14 days. Critical items first, then newest. Each item names the page and resource where it is handled. unavailable lists sources that could not be read.
   * `GET /api/attention` · requires any role.
   */
  readWhatNeedsAttention(query?: Query): Promise<Attention>;
  /**
   * Download the OpenAPI specification.
   * OpenAPI 3.1.0 contract for this checkout's management HTTP API. Agent transport and signed provider webhooks are separate protocols documented in AGENT-SETUP.md, GIT.md and PROCEDURES.md.
   * `GET /api/openapi.json` · requires any role.
   */
  downloadOpenAPISpecification(query?: Query): Promise<OpenAPI>;
}

/** name: [method, path, path parameters, has body] */
export const routes: Record<keyof Operations, [string, string, string[], boolean]> = {
  abandonRunbookRun: ["POST","/api/runbook-runs/{id}/abandon",["id"],true],
  acceptDriftIntoBaseline: ["POST","/api/compliance/baselines/{id}/accept",["id"],true],
  acceptOrRejectIdentityMatch: ["POST","/api/inventory/matches/{id}/decision",["id"],true],
  acceptWorkspaceInvitation: ["POST","/api/invitations/{invitation}/accept",["invitation"],false],
  acknowledgeIncident: ["POST","/api/incidents/{id}/acknowledge",["id"],true],
  acknowledgeInstanceHealthAlert: ["POST","/api/health/instance/alerts/{id}/acknowledge",["id"],false],
  actOnRunbookStep: ["POST","/api/runbook-runs/{id}/steps/{step}/{action}",["id","step","action"],true],
  actOnUptimeMonitor: ["POST","/api/uptime/monitors/{id}/{action}",["id","action"],true],
  addActionItem: ["POST","/api/incidents/{id}/action-items",["id"],true],
  addAlerterToEveryMonitor: ["POST","/api/uptime/alerters/{id}/apply",["id"],false],
  addBackupRepository: ["POST","/api/backup-repositories",[],true],
  addDataSource: ["POST","/api/observe/datasources",[],true],
  addDockerSocketHost: ["POST","/api/uptime/docker-hosts",[],true],
  addHelmRepository: ["POST","/api/kubernetes/helm/repositories",[],true],
  addNote: ["POST","/api/incidents/{id}/notes",["id"],true],
  addNoteToAsset: ["POST","/api/inventory/assets/{id}/notes",["id"],true],
  addOrReplaceWebsiteImage: ["PUT","/api/websites/sites/{id}/assets/file",["id"],true],
  addOverride: ["POST","/api/oncall/schedules/{id}/overrides",["id"],true],
  addPagingProvider: ["POST","/api/incident-providers",[],true],
  addPluginCatalog: ["POST","/api/marketplace/catalogs",[],true],
  addPluginConnection: ["POST","/api/plugins/{id}/connections",["id"],true],
  addProposalToWebsiteDraft: ["POST","/api/websites/sites/{id}/extractions/{extraction}/apply",["id","extraction"],false],
  addProxmoxCluster: ["POST","/api/proxmox",[],true],
  addRelationship: ["POST","/api/inventory/edges",[],true],
  addRemoteInstance: ["POST","/api/remote-instances",[],true],
  addResponder: ["POST","/api/incidents/{id}/responders",["id"],true],
  addStatusPageDomain: ["POST","/api/uptime/pages/{id}/domains",["id"],true],
  addTLSEndpoint: ["POST","/api/compliance/endpoints",[],true],
  adoptGitStacksRunningDirectories: ["POST","/api/stacks/working-directories",[],true],
  analyseImpactOfOperation: ["POST","/api/inventory/impact",[],true],
  applyImport: ["POST","/api/imports/{id}/apply",["id"],true],
  applyInstanceConfiguration: ["POST","/api/instance/config/apply",[],true],
  applyKubernetesManifests: ["POST","/api/environments/{id}/kubernetes/apply",["id"],true],
  applyKubernetesRoleBindings: ["POST","/api/environments/{id}/kubernetes/access/sync",["id"],false],
  applyMigration: ["POST","/api/observe/migrations/{id}/apply",["id"],true],
  applyPluginImport: ["POST","/api/plugins/{id}/imports/{imp}/{importId}/apply",["id","imp","importId"],true],
  applyPromotion: ["POST","/api/promotions/{id}/apply",["id"],false],
  applyReviewedResourceSyncPlan: ["POST","/api/gitops/syncs/{id}/apply",["id"],true],
  applyUptimeKumaImport: ["POST","/api/uptime/imports/{id}/apply",["id"],true],
  approve: ["POST","/api/approvals/{id}/approve",["id"],true],
  approveApplicationDeployment: ["POST","/api/templates/deployments/{id}/approve",["id"],false],
  approveBaseline: ["POST","/api/compliance/baselines/{id}/approve",["id"],false],
  approveOrRejectException: ["PUT","/api/vulnerabilities/exceptions/{id}/decision",["id"],true],
  approveOrRejectGuestUpdatePlan: ["POST","/api/proxmox-update-plans/{id}/decision",["id"],true],
  approveOrRejectWaiver: ["POST","/api/compliance/waivers/{id}/decision",["id"],true],
  approveOrTrustUptimeVantagePoint: ["PUT","/api/uptime/vantage/agents/{id}",["id"],true],
  approveServerWaitingForApproval: ["POST","/api/agents/{id}/approve",["id"],true],
  archiveFreezeWindow: ["POST","/api/changes/freezes/{id}/archive",["id"],false],
  archiveRemediationPlans: ["POST","/api/vulnerabilities/plans/archive",[],true],
  archiveServiceLogsNow: ["POST","/api/service-logs/archive/run",[],false],
  askForAIDraft: ["POST","/api/vulnerabilities/drafts",[],true],
  askForPodConsole: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/exec",["id","ns","pod"],true],
  askServersToRenewTheirAgentCertificates: ["POST","/api/agents/renewals",[],true],
  askToMakeChangeDuringFreeze: ["POST","/api/changes/requests",[],true],
  assignBenchmark: ["POST","/api/compliance/assignments",[],true],
  associateCITest: ["PUT","/api/ci-tests",[],true],
  attachAlert: ["POST","/api/incidents/{id}/signals",["id"],true],
  attachVolumeClaimToWorkload: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims",["id","ns","kind","name"],true],
  attachVolumeToContainer: ["POST","/api/environments/{id}/volumes/{volume}/attach",["id","volume"],true],
  backUpDatabaseNow: ["POST","/api/backups",[],false],
  backUpNow: ["POST","/api/backup-policies/{id}/run",["id"],false],
  backUpProxmoxGuest: ["POST","/api/proxmox/{id}/backups",["id"],true],
  backfillPipeline: ["POST","/api/pipelines/{id}/backfill",["id"],true],
  banAddressOnSeveralServers: ["POST","/api/fail2ban/ban",[],true],
  banAddressWithFail2ban: ["POST","/api/environments/{id}/fail2ban/ban",["id"],true],
  bindConnectionSScopesToWorkspaces: ["PUT","/api/plugins/{id}/connections/{conn}/scopes",["id","conn"],true],
  browseBackupSnapshot: ["GET","/api/backup-snapshots/{id}/browse",["id"],false],
  browseHostDirectory: ["GET","/api/environments/{id}/host/files",["id"],false],
  browseOpenBaoSecrets: ["GET","/api/secret-references/browse",[],false],
  browseTable: ["GET","/api/workspaces/{id}/datatables/rows",["id"],false],
  buildRemediationPlan: ["POST","/api/compliance/plans",[],true],
  callPluginHandler: ["POST","/api/plugins/{id}/call/{handler}",["id","handler"],true],
  cancelChangeRequest: ["POST","/api/changes/requests/{id}/cancel",["id"],false],
  cancelEdgeJobRun: ["POST","/api/fleets/edge-runs/{id}/cancel",["id"],false],
  cancelExecution: ["POST","/api/jobs/{id}/cancel",["id"],false],
  cancelFlowRun: ["POST","/api/flow-runs/{job}/cancel",["job"],false],
  cancelScheduledPackageUpdate: ["POST","/api/host-update-runs/{id}/cancel",["id"],false],
  cancelScheduledRemediationRun: ["DELETE","/api/vulnerabilities/runs/{id}",["id"],false],
  cancelWorkflowRun: ["POST","/api/workflow-runs/{id}/cancel",["id"],false],
  changeActionItem: ["PATCH","/api/incidents/{id}/action-items/{item}",["id","item"],true],
  changeAdmissionPolicy: ["PUT","/api/environments/{id}/kubernetes/policies/{policy}",["id","policy"],true],
  changeAssignment: ["PUT","/api/compliance/assignments/{id}",["id"],true],
  changeClusterVolumeSAvailability: ["PUT","/api/swarms/{id}/volumes/{volume}",["id","volume"],true],
  changeComplianceSettings: ["PUT","/api/compliance/settings",[],true],
  changeConfigMap: ["PATCH","/api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}",["id","ns","name"],true],
  changeDataTablesSchema: ["POST","/api/workspaces/{id}/datatables/change",["id"],true],
  changeDefaultsOfNewWorkspaces: ["PUT","/api/instance/workspace-defaults",[],true],
  changeDockerSwarm: ["PUT","/api/swarms/{id}",["id"],true],
  changeGitOpsDeployment: ["PUT","/api/environments/{id}/kubernetes/gitops/{sync}",["id","sync"],true],
  changeHelmRepository: ["PUT","/api/kubernetes/helm/repositories/{repo}",["repo"],true],
  changeHowHelmReleaseFollowsItsSource: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/source",["id","ns","name"],true],
  changeIncident: ["PATCH","/api/incidents/{id}",["id"],true],
  changeIngress: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}",["id","ns","name"],true],
  changeKubernetesApplication: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}",["id","ns","name"],true],
  changeKubernetesClusterSettings: ["PUT","/api/environments/{id}/kubernetes/settings",["id"],true],
  changeMemberSRole: ["PUT","/api/workspaces/{id}/members/{user}",["id","user"],true],
  changeOpenTelemetryExport: ["PUT","/api/opentelemetry",[],true],
  changePluginConnection: ["PUT","/api/plugins/{id}/connections/{conn}",["id","conn"],true],
  changePolicy: ["PUT","/api/compliance/policies/{id}",["id"],true],
  changePrometheusMetricsSettings: ["PUT","/api/metrics/settings",[],true],
  changeProxmoxGuestSPowerState: ["POST","/api/proxmox/{id}/guests/{vmid}/power",["id","vmid"],true],
  changeSecret: ["PATCH","/api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}",["id","ns","name"],true],
  changeService: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}",["id","ns","name"],true],
  changeServiceLogArchive: ["PUT","/api/service-logs/archive",[],true],
  changeSettingsAcrossWorkspaces: ["PUT","/api/instance/workspaces",[],true],
  changeSeveralAssets: ["PUT","/api/inventory/bulk",[],true],
  changeSeveralMonitors: ["POST","/api/uptime/monitors/bulk",[],true],
  changeStatusPageDomain: ["PUT","/api/uptime/pages/{id}/domains/{domain}",["id","domain"],true],
  changeSwarmConfigSLabels: ["PUT","/api/swarms/{id}/configs/{object}",["id","object"],true],
  changeSwarmNode: ["PUT","/api/swarms/{id}/nodes/{node}",["id","node"],true],
  changeSwarmSecretSLabels: ["PUT","/api/swarms/{id}/secrets/{object}",["id","object"],true],
  changeSwarmService: ["PUT","/api/swarms/{id}/services/{service}",["id","service"],true],
  changeVolumeProtectionPlan: ["PUT","/api/kubernetes-protection/{plan}",["plan"],true],
  changeWebsiteRepositoryFile: ["PUT","/api/websites/sites/{id}/code/file",["id"],true],
  checkAzureConnection: ["POST","/api/aci/connections/{id}/check",["id"],false],
  checkBackupGate: ["POST","/api/backup-gate/check",[],true],
  checkBackupRepositorySIntegrity: ["POST","/api/backup-repositories/{id}/verify",["id"],true],
  checkBuilder: ["POST","/api/builders/{id}/check",["id"],false],
  checkChangeAgainstFreezeWindows: ["POST","/api/changes/check",[],true],
  checkFlowDefinition: ["POST","/api/flows/check",[],true],
  checkForDriftNow: ["POST","/api/compliance/drift/check",[],true],
  checkForFixes: ["POST","/api/vulnerabilities/candidates/check",[],true],
  checkForNewRelease: ["POST","/api/versions/check",[],false],
  checkGovernancePolicy: ["POST","/api/fleets/policies/{id}/check",["id"],false],
  checkHelmReleaseAgainstItsSource: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/drift",["id","ns","name"],false],
  checkImagesForUpdates: ["POST","/api/environments/{id}/images/updates",["id"],false],
  checkPageForEmbedding: ["POST","/api/web-views/probe",[],true],
  checkPendingPackageUpdates: ["POST","/api/environments/{id}/host/updates/check",["id"],false],
  checkProviderSConnection: ["POST","/api/authentication/providers/{id}/check",["id"],false],
  checkStackForDriftNow: ["POST","/api/stacks/{id}/drift/check",["id"],false],
  checkStatusPageDomain: ["POST","/api/uptime/pages/{id}/domains/{domain}/check",["id","domain"],false],
  checkSwarmSHealth: ["GET","/api/swarms/{id}/health",["id"],false],
  checkTalosClusterNow: ["POST","/api/kubernetes/omni/clusters/{cluster}/check",["cluster"],false],
  checkWhereProxmoxGuestCanMove: ["GET","/api/proxmox/{id}/guests/{vmid}/migrate",["id","vmid"],false],
  chooseDataTablesDatabase: ["PUT","/api/workspaces/{id}/datatables",["id"],true],
  chooseStorageEngine: ["POST","/api/observe/storage/backends/{signal}",["signal"],true],
  chooseWorkspaceSObjectStorage: ["PUT","/api/workspaces/{id}/storage",["id"],true],
  chooseWorkspaceSSharedValues: ["PUT","/api/workspaces/{id}/shared-values",["id"],true],
  clearMonitorSHistory: ["DELETE","/api/uptime/monitors/{id}/beats",["id"],false],
  closePromotion: ["POST","/api/promotions/{id}/close",["id"],false],
  closeTerminal: ["DELETE","/api/terminals/{id}",["id"],false],
  collectInventorySourceNow: ["POST","/api/inventory/sources/{source}/collect",["source"],false],
  commitWorkspaceToGitNow: ["POST","/api/workspaces/{id}/git/push",["id"],false],
  compareForkWithItsParent: ["GET","/api/workspaces/{id}/fork",["id"],false],
  compareItemVersion: ["GET","/api/item-versions/{id}/diff",["id"],false],
  complianceOfOneAsset: ["GET","/api/compliance/assets/{asset}",["asset"],false],
  complianceOverview: ["GET","/api/compliance/overview",[],false],
  configureServerSSSHCertificates: ["PUT","/api/servers/{id}/ssh",["id"],true],
  configureStepCaAddOn: ["PUT","/api/addons/step-ca/settings",[],true],
  confirmOrRejectSuggestedRelationship: ["POST","/api/inventory/edges/{id}/decision",["id"],true],
  connectDockerSwarm: ["POST","/api/swarms",[],true],
  connectManagedCluster: ["POST","/api/kubernetes/cloud",[],true],
  connectOrDisconnectContainer: ["POST","/api/environments/{id}/networks/{network}/{action}",["id","network","action"],true],
  connectPrometheusToKubernetesCluster: ["PUT","/api/environments/{id}/kubernetes/prometheus",["id"],true],
  connectSideroOmni: ["PUT","/api/kubernetes/omni",[],true],
  connectWebsite: ["POST","/api/websites/sites",[],true],
  convertFleetsPolicy: ["POST","/api/compliance/policies/convert",[],true],
  convertRepositoryDeploymentToGitStack: ["POST","/api/git/repositories/{id}/convert",["id"],true],
  copySnapshotsIntoRepositoryNow: ["POST","/api/backup-repositories/{id}/copy",["id"],true],
  cordonUncordonOrDrainNode: ["POST","/api/environments/{id}/kubernetes/nodes/{node}/{action}",["id","node","action"],false],
  createAction: ["POST","/api/actions",[],true],
  createAdmissionPolicy: ["POST","/api/environments/{id}/kubernetes/policies",["id"],true],
  createAgentInstallCommand: ["POST","/api/agents/install",[],true],
  createAlerter: ["POST","/api/alerters",[],true],
  createAnnotation: ["POST","/api/observe/annotations",[],true],
  createApp: ["POST","/api/apps",[],true],
  createApplicationTemplate: ["POST","/api/templates",[],true],
  createApplicationWebhook: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks",["id","ns","name"],true],
  createAuditDestination: ["POST","/api/audit/destinations",[],true],
  createAzureConnection: ["POST","/api/aci/connections",[],true],
  createBackupPolicy: ["POST","/api/backup-policies",[],true],
  createBaseline: ["POST","/api/compliance/baselines",[],true],
  createBuilder: ["POST","/api/builders",[],true],
  createCatalog: ["POST","/api/templates/catalogs",[],true],
  createCheckout: ["POST","/api/checkouts",[],true],
  createClusterVolume: ["POST","/api/swarms/{id}/volumes",["id"],true],
  createConfigMap: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/configmaps",["id","ns"],true],
  createConnectionResource: ["POST","/api/connection-resources",[],true],
  createContainerGroup: ["POST","/api/aci/connections/{id}/groups",["id"],true],
  createContainerRegistry: ["POST","/api/registries",[],true],
  createCorrelation: ["POST","/api/observe/correlations",[],true],
  createDashboard: ["POST","/api/dashboards",[],true],
  createDashboardFolder: ["POST","/api/dashboard-folders",[],true],
  createDependencySet: ["POST","/api/action-dependency-sets",[],true],
  createDockerNetwork: ["POST","/api/environments/{id}/networks",["id"],true],
  createDockerVolume: ["POST","/api/environments/{id}/volumes",["id"],true],
  createEdgeJob: ["POST","/api/fleets/edge-jobs",[],true],
  createEnvironment: ["POST","/api/environments",[],true],
  createEnvironmentGroup: ["POST","/api/fleets/groups",[],true],
  createEscalationPolicy: ["POST","/api/escalation-policies",[],true],
  createEventTrigger: ["POST","/api/triggers",[],true],
  createFleetDeployment: ["POST","/api/fleets/deployments",[],true],
  createFlow: ["POST","/api/flows",[],true],
  createFolder: ["POST","/api/workspaces/{id}/folders",["id"],true],
  createFreezeWindow: ["POST","/api/changes/freezes",[],true],
  createGitAccount: ["POST","/api/git/accounts",[],true],
  createGitOpsDeployment: ["POST","/api/environments/{id}/kubernetes/gitops",["id"],true],
  createGitRepository: ["POST","/api/git/repositories",[],true],
  createGitWebhookTrigger: ["POST","/api/webhooks",[],true],
  createGovernancePolicy: ["POST","/api/fleets/policies",[],true],
  createGroup: ["POST","/api/workspaces/{id}/groups",["id"],true],
  createHTTPRoute: ["POST","/api/http-routes",[],true],
  createImageBuild: ["POST","/api/builds",[],true],
  createInboundIntegration: ["POST","/api/incident-integrations",[],true],
  createIncidentRule: ["POST","/api/incident-rules",[],true],
  createIngestToken: ["POST","/api/observe/ingest-tokens",[],true],
  createIngress: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/ingresses",["id","ns"],true],
  createKubernetesApplication: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/applications",["id","ns"],true],
  createKubernetesNamespace: ["POST","/api/environments/{id}/kubernetes/namespaces",["id"],true],
  createLibraryPanel: ["POST","/api/dashboard-library-panels",[],true],
  createMaintenanceWindow: ["POST","/api/uptime/maintenance",[],true],
  createManualAsset: ["POST","/api/inventory/assets",[],true],
  createOnCallSchedule: ["POST","/api/oncall/schedules",[],true],
  createOnboardingKey: ["POST","/api/agent-keys",[],true],
  createOpenBaoSecret: ["POST","/api/secret-references",[],true],
  createOrImportStack: ["POST","/api/stacks",[],true],
  createOrUpdateSharedValue: ["PUT","/api/stack-values/{name}",["name"],true],
  createOverlayNetwork: ["POST","/api/swarms/{id}/networks",["id"],true],
  createPipeline: ["POST","/api/pipelines",[],true],
  createPolicy: ["POST","/api/compliance/policies",[],true],
  createProcedure: ["POST","/api/procedures",[],true],
  createProject: ["POST","/api/inventory/projects",[],true],
  createResourceSync: ["POST","/api/gitops/syncs",[],true],
  createResourceType: ["POST","/api/resource-types",[],true],
  createRule: ["POST","/api/observe/rules",[],true],
  createRuleFromThreshold: ["POST","/api/observe/rules/from-threshold",[],true],
  createRunbook: ["POST","/api/runbooks",[],true],
  createSLO: ["POST","/api/observe/slos",[],true],
  createSSHLoginRule: ["POST","/api/ssh-logins",[],true],
  createSchedule: ["POST","/api/schedules",[],true],
  createScheduledReport: ["POST","/api/observe/reports",[],true],
  createScrapeJob: ["POST","/api/observe/scrape-jobs",[],true],
  createSecret: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/secrets",["id","ns"],true],
  createSecretBackend: ["POST","/api/secret-backends",[],true],
  createService: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/services",["id","ns"],true],
  createSilence: ["POST","/api/observe/silences",[],true],
  createSnapshot: ["POST","/api/observe/snapshots",[],true],
  createStatusPage: ["POST","/api/uptime/pages",[],true],
  createSwarmConfig: ["POST","/api/swarms/{id}/configs",["id"],true],
  createSwarmSecret: ["POST","/api/swarms/{id}/secrets",["id"],true],
  createSwarmService: ["POST","/api/swarms/{id}/services",["id"],true],
  createUptimeMonitor: ["POST","/api/uptime/monitors",[],true],
  createUptimeProxy: ["POST","/api/uptime/proxies",[],true],
  createUptimeTag: ["POST","/api/uptime/tags",[],true],
  createVolumeClaim: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/claims",["id","ns"],true],
  createVolumeProtectionPlan: ["POST","/api/environments/{id}/kubernetes/protection",["id"],true],
  createWebViewBoard: ["POST","/api/web-views/boards",[],true],
  createWebhookToken: ["POST","/api/webhook-tokens",[],true],
  createWorkerGroup: ["POST","/api/worker-groups",[],true],
  createWorkspace: ["POST","/api/workspaces",[],true],
  decideAboutDataAfterRollback: ["POST","/api/image-updates/decisions/{id}",["id"],true],
  decideReviewItem: ["PUT","/api/authentication/reviews/{id}/items/{user}",["id","user"],true],
  declineWorkspaceInvitation: ["POST","/api/invitations/{invitation}/decline",["invitation"],false],
  deleteAction: ["DELETE","/api/actions/{id}",["id"],true],
  deleteActionItem: ["DELETE","/api/incidents/{id}/action-items/{item}",["id","item"],false],
  deleteAdmissionPolicy: ["DELETE","/api/environments/{id}/kubernetes/policies/{policy}",["id","policy"],false],
  deleteAlerter: ["DELETE","/api/alerters/{id}",["id"],false],
  deleteAnnotation: ["DELETE","/api/observe/annotations/{id}",["id"],false],
  deleteApp: ["DELETE","/api/apps/{id}",["id"],true],
  deleteApplicationTemplate: ["DELETE","/api/templates/{id}",["id"],false],
  deleteApplicationWebhook: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks/{hook}",["id","ns","name","hook"],false],
  deleteAuditDestination: ["DELETE","/api/audit/destinations/{id}",["id"],false],
  deleteAzureConnection: ["DELETE","/api/aci/connections/{id}",["id"],false],
  deleteBackupPolicy: ["DELETE","/api/backup-policies/{id}",["id"],false],
  deleteBackupRepository: ["DELETE","/api/backup-repositories/{id}",["id"],false],
  deleteBaseline: ["DELETE","/api/compliance/baselines/{id}",["id"],false],
  deleteBuilder: ["DELETE","/api/builders/{id}",["id"],false],
  deleteCatalog: ["DELETE","/api/templates/catalogs/{id}",["id"],false],
  deleteCheckout: ["DELETE","/api/checkouts/{id}",["id"],false],
  deleteConnectionResource: ["DELETE","/api/connection-resources/{id}",["id"],false],
  deleteContainerGroup: ["DELETE","/api/aci/connections/{id}/groups/{rg}/{name}",["id","rg","name"],false],
  deleteContainerRegistry: ["DELETE","/api/registries/{id}",["id"],true],
  deleteCorrelation: ["DELETE","/api/observe/correlations/{id}",["id"],false],
  deleteCustomFramework: ["DELETE","/api/compliance/frameworks/{id}",["id"],false],
  deleteDashboard: ["DELETE","/api/dashboards/{id}",["id"],false],
  deleteDashboardFolder: ["DELETE","/api/dashboard-folders/{id}",["id"],false],
  deleteDataSource: ["DELETE","/api/observe/datasources/{uid}",["uid"],false],
  deleteDatabaseBackup: ["DELETE","/api/backups/{name}",["name"],false],
  deleteDependencySet: ["DELETE","/api/action-dependency-sets/{id}",["id"],false],
  deleteDockerSocketHost: ["DELETE","/api/uptime/docker-hosts/{id}",["id"],false],
  deleteEdgeJob: ["DELETE","/api/fleets/edge-jobs/{id}",["id"],false],
  deleteEnvironmentGroup: ["DELETE","/api/fleets/groups/{id}",["id"],false],
  deleteEscalationPolicy: ["DELETE","/api/escalation-policies/{id}",["id"],false],
  deleteEventTrigger: ["DELETE","/api/triggers/{id}",["id"],true],
  deleteFleetDeployment: ["DELETE","/api/fleets/deployments/{id}",["id"],false],
  deleteFlow: ["DELETE","/api/flows/{id}",["id"],true],
  deleteFolder: ["DELETE","/api/workspaces/{id}/folders/{folder}",["id","folder"],true],
  deleteGitAccount: ["DELETE","/api/git/accounts/{id}",["id"],false],
  deleteGitOpsAutomation: ["DELETE","/api/gitops/automations/{kind}/{id}",["kind","id"],true],
  deleteGitRepository: ["DELETE","/api/git/repositories/{id}",["id"],false],
  deleteGitWebhookTrigger: ["DELETE","/api/webhooks/{id}",["id"],true],
  deleteGovernancePolicy: ["DELETE","/api/fleets/policies/{id}",["id"],false],
  deleteGroup: ["DELETE","/api/workspaces/{id}/groups/{group}",["id","group"],true],
  deleteHTTPRoute: ["DELETE","/api/http-routes/{id}",["id"],true],
  deleteHistoryEntry: ["DELETE","/api/observe/history/{id}",["id"],false],
  deleteImageBuild: ["DELETE","/api/builds/{id}",["id"],false],
  deleteImport: ["DELETE","/api/imports/{id}",["id"],false],
  deleteInboundIntegration: ["DELETE","/api/incident-integrations/{id}",["id"],false],
  deleteIncident: ["DELETE","/api/uptime/incidents/{id}",["id"],false],
  deleteIncidentRule: ["DELETE","/api/incident-rules/{id}",["id"],true],
  deleteItemForGood: ["DELETE","/api/workspaces/{id}/trash/{entry}",["id","entry"],false],
  deleteKubernetesNamespace: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}",["id","ns"],false],
  deleteKubernetesObject: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}",["id","ns","kind","name"],false],
  deleteLibraryPanel: ["DELETE","/api/dashboard-library-panels/{uid}",["uid"],false],
  deleteMaintenanceWindow: ["DELETE","/api/uptime/maintenance/{id}",["id"],false],
  deleteNote: ["DELETE","/api/incidents/{id}/notes/{event}",["id","event"],false],
  deleteOnCallSchedule: ["DELETE","/api/oncall/schedules/{id}",["id"],false],
  deletePagingProvider: ["DELETE","/api/incident-providers/{id}",["id"],false],
  deletePipeline: ["DELETE","/api/pipelines/{id}",["id"],false],
  deletePlan: ["DELETE","/api/compliance/plans/{id}",["id"],false],
  deletePolicy: ["DELETE","/api/compliance/policies/{id}",["id"],false],
  deleteProcedure: ["DELETE","/api/procedures/{id}",["id"],true],
  deleteProject: ["DELETE","/api/inventory/projects/{id}",["id"],false],
  deleteProxmoxSnapshot: ["DELETE","/api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}",["id","vmid","snapshot"],true],
  deleteRemediationPlan: ["DELETE","/api/vulnerabilities/plans/{id}",["id"],false],
  deleteResourceSync: ["DELETE","/api/gitops/syncs/{id}",["id"],false],
  deleteResourceType: ["DELETE","/api/resource-types/{id}",["id"],false],
  deleteRow: ["DELETE","/api/workspaces/{id}/datatables/rows",["id"],true],
  deleteRule: ["DELETE","/api/observe/rules/{uid}",["uid"],false],
  deleteRunbook: ["DELETE","/api/runbooks/{id}",["id"],true],
  deleteSBOM: ["DELETE","/api/vulnerabilities/artifacts/{id}",["id"],false],
  deleteSLO: ["DELETE","/api/observe/slos/{id}",["id"],false],
  deleteSavedInventoryView: ["DELETE","/api/inventory/views/{id}",["id"],false],
  deleteSavedSearch: ["DELETE","/api/search/saved/{id}",["id"],false],
  deleteSchedule: ["DELETE","/api/schedules/{id}",["id"],true],
  deleteScheduledReport: ["DELETE","/api/observe/reports/{id}",["id"],false],
  deleteScrapeJob: ["DELETE","/api/observe/scrape-jobs/{id}",["id"],false],
  deleteSecretBackend: ["DELETE","/api/secret-backends/{id}",["id"],false],
  deleteSharedConfigurationValue: ["DELETE","/api/shared-values/{name}",["name"],true],
  deleteSharedValue: ["DELETE","/api/stack-values/{name}",["name"],true],
  deleteSnapshot: ["DELETE","/api/observe/snapshots/{id}",["id"],false],
  deleteStatusPage: ["DELETE","/api/uptime/pages/{id}",["id"],false],
  deleteStatusPageFile: ["DELETE","/api/uptime/pages/{id}/assets/{asset}",["id","asset"],false],
  deleteStoredFile: ["DELETE","/api/workspaces/{id}/storage/file",["id"],false],
  deleteTalosCluster: ["DELETE","/api/kubernetes/omni/clusters/{cluster}",["cluster"],false],
  deleteThroughKubernetesAPIProxy: ["DELETE","/api/environments/{id}/kubernetes/proxy/{path}",["id","path"],false],
  deleteUptimeKumaImport: ["DELETE","/api/uptime/imports/{id}",["id"],false],
  deleteUptimeMonitor: ["DELETE","/api/uptime/monitors/{id}",["id"],false],
  deleteUptimeProxy: ["DELETE","/api/uptime/proxies/{id}",["id"],false],
  deleteUptimeTag: ["DELETE","/api/uptime/tags/{id}",["id"],false],
  deleteWebViewBoard: ["DELETE","/api/web-views/boards/{id}",["id"],false],
  deleteWorkerGroup: ["DELETE","/api/worker-groups/{name}",["name"],true],
  deleteWorkspace: ["DELETE","/api/workspaces/{id}",["id"],true],
  deployApp: ["POST","/api/apps/{id}/deploy",["id"],true],
  deployApplication: ["POST","/api/templates/deploy",[],true],
  deployContainerAsSwarmService: ["POST","/api/swarms/{id}/services/from-container",["id"],true],
  deployDraft: ["POST","/api/actions/{id}/deploy",["id"],true],
  deployFleetDeployment: ["POST","/api/fleets/deployments/{id}/deploy",["id"],true],
  deploySwarmStack: ["POST","/api/swarms/{id}/stacks",["id"],true],
  deployWebsiteRelease: ["POST","/api/websites/sites/{id}/releases/{release}/deploy",["id","release"],false],
  deployWorkspaceFromGitNow: ["POST","/api/workspaces/{id}/git/pull",["id"],false],
  detachSignal: ["DELETE","/api/incidents/{id}/signals/{signal}",["id","signal"],false],
  detachVolumeClaimFromWorkload: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims/{claim}",["id","ns","kind","name","claim"],false],
  diffDriftedFile: ["GET","/api/stacks/{id}/drift/file",["id"],false],
  disablePluginForWorkspace: ["DELETE","/api/plugins/{id}/workspaces/{ws}",["id","ws"],false],
  discardDraft: ["DELETE","/api/actions/{id}/draft",["id"],false],
  discardRunbookSDraft: ["DELETE","/api/runbooks/{id}/draft",["id"],true],
  discardStatusPageSDesignDraft: ["DELETE","/api/uptime/pages/{id}/design/draft",["id"],false],
  discardWebsiteDraft: ["DELETE","/api/websites/sites/{id}/draft",["id"],false],
  discardWebsiteFileChange: ["DELETE","/api/websites/sites/{id}/code/file",["id"],false],
  disconnectDockerSwarm: ["DELETE","/api/swarms/{id}",["id"],false],
  disconnectSideroOmni: ["DELETE","/api/kubernetes/omni",[],false],
  disconnectWebsite: ["DELETE","/api/websites/sites/{id}",["id"],false],
  discoverComposeProjects: ["GET","/api/environments/{id}/compose-projects",["id"],false],
  discoverProxmoxCluster: ["POST","/api/proxmox/{id}/discover",["id"],false],
  dismissUptimeVantageRequest: ["DELETE","/api/uptime/vantage/requests/{id}",["id"],false],
  disputeFinding: ["PUT","/api/vulnerabilities/findings/{id}/dispute",["id"],true],
  downloadComplianceReport: ["GET","/api/compliance/reports/{kind}",["kind"],false],
  downloadHostFile: ["GET","/api/environments/{id}/host/files/content",["id"],false],
  downloadLocalCertificateAuthority: ["GET","/api/tls/authority",[],false],
  downloadOpenAPISpecification: ["GET","/api/openapi.json",[],false],
  downloadRestoreTestEvidence: ["GET","/api/backup-restore-tests/{id}/evidence",["id"],false],
  downloadSBOM: ["GET","/api/vulnerabilities/artifacts/{id}/sbom",["id"],false],
  downloadScanSRawToolReport: ["GET","/api/compliance/scans/{id}/raw",["id"],false],
  drawPluginSContainerPanel: ["POST","/api/environments/{id}/plugin-panels/{plugin}",["id","plugin"],true],
  drawPluginSIdentityAccessTab: ["POST","/api/plugins/{id}/identity-tab",["id"],true],
  dryRunPlan: ["POST","/api/compliance/plans/{id}/dry-run",["id"],false],
  dryRunRemediationPlan: ["POST","/api/vulnerabilities/plans/{id}/dry-run",["id"],false],
  duplicateContainer: ["POST","/api/environments/{id}/containers/{container}/duplicate",["id","container"],true],
  editNote: ["PATCH","/api/incidents/{id}/notes/{event}",["id","event"],true],
  enableOrDisableHostManagement: ["PUT","/api/environments/{id}/host/settings",["id"],true],
  enablePluginForWorkspace: ["PUT","/api/plugins/{id}/workspaces/{ws}",["id","ws"],true],
  excludeStepsOfRemediationPlan: ["PUT","/api/vulnerabilities/plans/{id}/exclusions",["id"],true],
  expireSilence: ["DELETE","/api/observe/silences/{id}",["id"],false],
  explainUserSAccess: ["GET","/api/authentication/users/{id}/access",["id"],false],
  exportActivityHistory: ["GET","/api/audit/export",[],false],
  exportDashboardAsGrafanaJSON: ["GET","/api/dashboards/{id}/export",["id"],false],
  exportDeclarativeConfiguration: ["GET","/api/gitops/export",[],false],
  exportFlow: ["GET","/api/flows/{id}/openflow",["id"],false],
  exportInstanceConfiguration: ["GET","/api/instance/config",[],false],
  exportInventory: ["GET","/api/inventory/export",[],false],
  exportMonitorsInUptimeKumaSFormat: ["GET","/api/uptime/export",[],false],
  exportServerSSoftware: ["GET","/api/vulnerabilities/software/servers/{id}/export",["id"],false],
  exportStackSSoftware: ["GET","/api/vulnerabilities/software/stacks/{id}/export",["id"],false],
  exportWorkspaceSDefinitions: ["GET","/api/workspaces/{id}/definitions",["id"],false],
  fetchDashboardFromGrafanaCom: ["GET","/api/observe/grafana-com/{id}",["id"],false],
  findAssetByKeyOrIdentifier: ["GET","/api/inventory/lookup",[],false],
  findServerSWebInterfaces: ["GET","/api/environments/{id}/web-apps",["id"],false],
  finishRunbookRun: ["POST","/api/runbook-runs/{id}/finish",["id"],true],
  followLogsLive: ["GET","/api/observe/tail",[],false],
  forgetComposeStack: ["DELETE","/api/stacks/{id}",["id"],false],
  forgetEnvironment: ["DELETE","/api/environments/{id}",["id"],false],
  forkWorkspace: ["POST","/api/workspaces/{id}/fork",["id"],true],
  generateAppSTypes: ["POST","/api/apps/types",[],true],
  generateCertificate: ["POST","/api/tls/generate",[],true],
  generateRemediationPlan: ["POST","/api/vulnerabilities/plans",[],true],
  getBackupRepositoryQueueSettings: ["GET","/api/backup-repositories/settings",[],false],
  getCoreAddOn: ["GET","/api/addons/{id}",["id"],false],
  getCoreSUseOfValkey: ["GET","/api/addons/valkey/core",[],false],
  getDefaultOpenBaoBackend: ["GET","/api/secret-references/backend",[],false],
  getOpenBaoInstallationSState: ["GET","/api/addons/openbao/installations/{installation}/status",["installation"],false],
  giveKubernetesAccess: ["POST","/api/environments/{id}/kubernetes/access",["id"],true],
  holdSnapshot: ["PUT","/api/backup-snapshots/{id}/hold",["id"],true],
  importCommunityTemplates: ["POST","/api/templates/import",[],true],
  importDefinitionsIntoWorkspace: ["POST","/api/workspaces/{id}/definitions",["id"],true],
  importGrafanaDashboard: ["POST","/api/dashboard-import/grafana",[],true],
  importKubeconfigContext: ["POST","/api/kubeconfig/import",[],true],
  importManualAssetsFromCSV: ["POST","/api/inventory/import",[],true],
  importOrReplaceCustomFramework: ["PUT","/api/compliance/frameworks/{id}",["id"],true],
  importRepositorySSnapshots: ["POST","/api/backup-repositories/{id}/import",["id"],true],
  importRules: ["POST","/api/observe/rules/import",[],true],
  importSBOM: ["POST","/api/vulnerabilities/sboms",[],true],
  incidentMetrics: ["GET","/api/incidents/reports",[],false],
  initialiseOpenBaoInstallation: ["POST","/api/addons/openbao/installations/{installation}/init",["installation"],false],
  initialiseStepCaAddOn: ["POST","/api/addons/step-ca/initialise",[],true],
  insertRow: ["POST","/api/workspaces/{id}/datatables/rows",["id"],true],
  inspectContainer: ["GET","/api/environments/{id}/containers/{container}/inspect",["id","container"],false],
  inspectDockerNetwork: ["GET","/api/environments/{id}/networks/{network}",["id","network"],false],
  inspectDockerVolume: ["GET","/api/environments/{id}/volumes/{volume}",["id","volume"],false],
  inspectImage: ["GET","/api/environments/{id}/images/{image}/inspect",["id","image"],false],
  inspectSwarmNetwork: ["GET","/api/swarms/{id}/networks/{network}",["id","network"],false],
  inspectSwarmNode: ["GET","/api/swarms/{id}/nodes/{node}",["id","node"],false],
  inspectSwarmService: ["GET","/api/swarms/{id}/services/{service}/inspect",["id","service"],false],
  inspectWhoCanUseResource: ["GET","/api/authentication/access",[],false],
  installCoreAddOn: ["POST","/api/addons/{id}/install",["id"],true],
  installHelmRelease: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases",["id","ns"],true],
  installOrUpdatePlugin: ["POST","/api/plugins/install",[],true],
  installOrUpgradeGatekeeper: ["POST","/api/environments/{id}/kubernetes/gatekeeper",["id"],false],
  inviteAccountToWorkspace: ["POST","/api/workspaces/{id}/invitations",["id"],true],
  issueBackupDownloadTicket: ["POST","/api/backup-snapshots/{id}/download",["id"],true],
  issueScrapeToken: ["POST","/api/metrics/token",[],false],
  issueWorkerGroupToken: ["POST","/api/worker-groups/{name}/token",["name"],false],
  keepWebsiteImageAsItIs: ["DELETE","/api/websites/sites/{id}/assets/file",["id"],false],
  linkStatusPageIncident: ["POST","/api/incidents/{id}/status-page",["id"],true],
  listAIDrafts: ["GET","/api/vulnerabilities/drafts",[],false],
  listAPIKeyScopes: ["GET","/api/auth/scopes",[],false],
  listAccessReviews: ["GET","/api/authentication/reviews",[],false],
  listActionItems: ["GET","/api/incidents/{id}/action-items",["id"],false],
  listActionItemsAcrossIncidents: ["GET","/api/action-items",[],false],
  listActionRuns: ["GET","/api/actions/{id}/runs",["id"],false],
  listActions: ["GET","/api/actions",[],false],
  listAddressesFail2banBansAcrossFleet: ["GET","/api/fail2ban/addresses",[],false],
  listAdmissionDecisions: ["GET","/api/compliance/admissions",[],false],
  listAdmissionPolicies: ["GET","/api/environments/{id}/kubernetes/policies",["id"],false],
  listAgentLogCollection: ["GET","/api/observe/agent-logs",[],false],
  listAgentTrustAnchors: ["GET","/api/agents/trust-anchors",[],false],
  listAlertAndRecordingRules: ["GET","/api/observe/rules",[],false],
  listAlertDeliveries: ["GET","/api/alert-deliveries",[],false],
  listAlerterDestinationKinds: ["GET","/api/alerters/kinds",[],false],
  listAlerters: ["GET","/api/alerters",[],false],
  listAlerts: ["GET","/api/alerts",[],false],
  listAnnotations: ["GET","/api/observe/annotations",[],false],
  listAppSBuilds: ["GET","/api/apps/{id}/builds",["id"],false],
  listApplicationDeployments: ["GET","/api/templates/deployments",[],false],
  listApplicationTemplates: ["GET","/api/templates",[],false],
  listApprovals: ["GET","/api/approvals",[],false],
  listApps: ["GET","/api/apps",[],false],
  listAssetKinds: ["GET","/api/inventory/kinds",[],false],
  listAssetSRelationships: ["GET","/api/inventory/assets/{id}/relationships",["id"],false],
  listAssetSRunbooks: ["GET","/api/incident-assets/{asset}/runbooks",["asset"],false],
  listAuditDestinations: ["GET","/api/audit/destinations",[],false],
  listAuditFilterValues: ["GET","/api/audit/facets",[],false],
  listAzureConnections: ["GET","/api/aci/connections",[],false],
  listBackupPolicies: ["GET","/api/backup-policies",[],false],
  listBackupRepositories: ["GET","/api/backup-repositories",[],false],
  listBackupRestoreTests: ["GET","/api/backup-restore-tests",[],false],
  listBackupSnapshots: ["GET","/api/backup-snapshots",[],false],
  listBenchmarkAssignments: ["GET","/api/compliance/assignments",[],false],
  listBenchmarks: ["GET","/api/compliance/benchmarks",[],false],
  listBuilders: ["GET","/api/builders",[],false],
  listCITests: ["GET","/api/ci-tests",[],false],
  listCatalogs: ["GET","/api/templates/catalogs",[],false],
  listChangeRequests: ["GET","/api/changes/requests",[],false],
  listChanges: ["GET","/api/changes/events",[],false],
  listChartVersions: ["GET","/api/kubernetes/helm/repositories/{repo}/charts/{chart}",["repo","chart"],false],
  listCheckouts: ["GET","/api/checkouts",[],false],
  listChecks: ["GET","/api/compliance/checks",[],false],
  listCollectors: ["GET","/api/observe/collectors",[],false],
  listCommands: ["GET","/api/search/commands",[],false],
  listConnectionResources: ["GET","/api/connection-resources",[],false],
  listConnectionSScopes: ["GET","/api/plugins/{id}/connections/{conn}/scopes",["id","conn"],false],
  listContainerGroups: ["GET","/api/aci/connections/{id}/groups",["id"],false],
  listContainerRegistries: ["GET","/api/registries",[],false],
  listContainerSOrMachineSRecoveryPoints: ["GET","/api/backup-recovery/timeline",[],false],
  listContainerSProcesses: ["GET","/api/environments/{id}/containers/{container}/processes",["id","container"],false],
  listContentExtractionProposals: ["GET","/api/websites/sites/{id}/extractions",["id"],false],
  listCoreAddOns: ["GET","/api/addons",[],false],
  listCoreDownWatchers: ["GET","/api/uptime/watchers",[],false],
  listCoreSReplicas: ["GET","/api/instance/replicas",[],false],
  listCorrelations: ["GET","/api/observe/correlations",[],false],
  listDashboardFolders: ["GET","/api/dashboard-folders",[],false],
  listDashboardSVersions: ["GET","/api/dashboards/{id}/versions",["id"],false],
  listDashboardTemplates: ["GET","/api/dashboards/templates",[],false],
  listDashboardWidgets: ["GET","/api/dashboards/widgets",[],false],
  listDashboardsUsingLibraryPanel: ["GET","/api/dashboard-library-panels/{uid}/connections",["uid"],false],
  listDataSourceKinds: ["GET","/api/observe/datasource-kinds",[],false],
  listDataSources: ["GET","/api/observe/datasources",[],false],
  listDataTableSchemas: ["GET","/api/workspaces/{id}/datatables/schema",["id"],false],
  listDatabaseBackups: ["GET","/api/backups",[],false],
  listDependencyCaches: ["GET","/api/action-dependencies/caches",[],false],
  listDependencySets: ["GET","/api/action-dependency-sets",[],false],
  listDeployedVersions: ["GET","/api/actions/{id}/versions",["id"],false],
  listDockerContainers: ["GET","/api/environments/{id}/containers",["id"],false],
  listDockerNetworks: ["GET","/api/environments/{id}/networks",["id"],false],
  listDockerSocketHostSContainers: ["GET","/api/uptime/docker-hosts/{id}/containers",["id"],false],
  listDockerSocketHosts: ["GET","/api/uptime/docker-hosts",[],false],
  listDockerSwarms: ["GET","/api/swarms",[],false],
  listDockerVolumes: ["GET","/api/environments/{id}/volumes",["id"],false],
  listDrift: ["GET","/api/compliance/drift",[],false],
  listEdgeJobRuns: ["GET","/api/fleets/edge-jobs/{id}/runs",["id"],false],
  listEdgeJobs: ["GET","/api/fleets/edge-jobs",[],false],
  listElevationRequests: ["GET","/api/authentication/elevations",[],false],
  listEnvironmentGroups: ["GET","/api/fleets/groups",[],false],
  listEnvironments: ["GET","/api/environments",[],false],
  listEscalationPolicies: ["GET","/api/escalation-policies",[],false],
  listEventTriggers: ["GET","/api/triggers",[],false],
  listEverySession: ["GET","/api/authentication/sessions",[],false],
  listExceptions: ["GET","/api/vulnerabilities/exceptions",[],false],
  listExecutions: ["GET","/api/jobs",[],false],
  listFail2banBanAndUnbanRequests: ["GET","/api/fail2ban/requests",[],false],
  listFindings: ["GET","/api/vulnerabilities/findings",[],false],
  listFindings2: ["GET","/api/compliance/findings",[],false],
  listFindingsDueForFixCheck: ["GET","/api/vulnerabilities/rechecks",[],false],
  listFixCandidates: ["GET","/api/vulnerabilities/candidates",[],false],
  listFleetDeployments: ["GET","/api/fleets/deployments",[],false],
  listFlowRuns: ["GET","/api/flows/{id}/runs",["id"],false],
  listFlowStepLanguages: ["GET","/api/flows/languages",[],false],
  listFlows: ["GET","/api/flows",[],false],
  listFolderAndItemPermissions: ["GET","/api/workspaces/{id}/permissions",["id"],false],
  listFolders: ["GET","/api/workspaces/{id}/folders",["id"],false],
  listFrameworks: ["GET","/api/compliance/frameworks",[],false],
  listFreezeOverrides: ["GET","/api/changes/overrides",[],false],
  listFreezeWindows: ["GET","/api/changes/freezes",[],false],
  listFreezeWindowsOnNow: ["GET","/api/changes/freezes/active",[],false],
  listGateDecisions: ["GET","/api/vulnerabilities/gate",[],false],
  listGeneratedReports: ["GET","/api/compliance/reports",[],false],
  listGitAccounts: ["GET","/api/git/accounts",[],false],
  listGitOpsAutomation: ["GET","/api/gitops/automations",[],false],
  listGitOpsDeployments: ["GET","/api/environments/{id}/kubernetes/gitops",["id"],false],
  listGitRepositories: ["GET","/api/git/repositories",[],false],
  listGitWebhookTriggers: ["GET","/api/webhooks",[],false],
  listGovernancePolicies: ["GET","/api/fleets/policies",[],false],
  listGroups: ["GET","/api/workspaces/{id}/groups",["id"],false],
  listGuestUpdatePlans: ["GET","/api/proxmox/{id}/update-plans",["id"],false],
  listHTTPRoutes: ["GET","/api/http-routes",[],false],
  listHeldSnapshots: ["GET","/api/backup-holds",[],false],
  listHelmReleases: ["GET","/api/environments/{id}/kubernetes/helm/releases",["id"],false],
  listHelmRepositories: ["GET","/api/kubernetes/helm/repositories",[],false],
  listHostBaselines: ["GET","/api/compliance/baselines",[],false],
  listHostPCIDevices: ["GET","/api/environments/{id}/host/devices",["id"],false],
  listIdentityMatches: ["GET","/api/inventory/matches",[],false],
  listImageBuilds: ["GET","/api/builds",[],false],
  listImports: ["GET","/api/imports",[],false],
  listInboundIntegrations: ["GET","/api/incident-integrations",[],false],
  listIncidentRules: ["GET","/api/incident-rules",[],false],
  listIncidentSPages: ["GET","/api/incidents/{id}/pages",["id"],false],
  listIncidents: ["GET","/api/uptime/incidents",[],false],
  listIncidents2: ["GET","/api/incidents",[],false],
  listIngestTokens: ["GET","/api/observe/ingest-tokens",[],false],
  listIngressClasses: ["GET","/api/environments/{id}/kubernetes/ingressclasses",["id"],false],
  listInstalledPlugins: ["GET","/api/plugins",[],false],
  listIntegrationsWaitingForTheirPlugin: ["GET","/api/plugins/legacy",[],false],
  listInventoryAssets: ["GET","/api/inventory/assets",[],false],
  listInventorySources: ["GET","/api/inventory/sources",[],false],
  listInvitations: ["GET","/api/authentication/invitations",[],false],
  listItemVersions: ["GET","/api/item-versions",[],false],
  listKubeconfigContexts: ["POST","/api/kubeconfig/contexts",[],true],
  listKubernetesApplications: ["GET","/api/environments/{id}/kubernetes/applications",["id"],false],
  listKubernetesConfigMaps: ["GET","/api/environments/{id}/kubernetes/configmaps",["id"],false],
  listKubernetesIngresses: ["GET","/api/environments/{id}/kubernetes/ingresses",["id"],false],
  listKubernetesNamespaces: ["GET","/api/environments/{id}/kubernetes/namespaces",["id"],false],
  listKubernetesSecrets: ["GET","/api/environments/{id}/kubernetes/secrets",["id"],false],
  listKubernetesServices: ["GET","/api/environments/{id}/kubernetes/services",["id"],false],
  listKubernetesVolumes: ["GET","/api/environments/{id}/kubernetes/storage",["id"],false],
  listKubernetesWorkloads: ["GET","/api/environments/{id}/kubernetes/workloads",["id"],false],
  listLibraryPanels: ["GET","/api/dashboard-library-panels",[],false],
  listLocalImages: ["GET","/api/environments/{id}/images",["id"],false],
  listMaintenanceWindows: ["GET","/api/uptime/maintenance",[],false],
  listManagedServers: ["GET","/api/agents",[],false],
  listMonitorSBeats: ["GET","/api/uptime/monitors/{id}/beats",["id"],false],
  listMonitorSEvents: ["GET","/api/uptime/monitors/{id}/events",["id"],false],
  listMonitorTypes: ["GET","/api/uptime/types",[],false],
  listMySSHLoginsOnServer: ["GET","/api/ssh-logins/mine",[],false],
  listOnCallSchedules: ["GET","/api/oncall/schedules",[],false],
  listOnboardingKeyMetadata: ["GET","/api/agent-keys",[],false],
  listOverrides: ["GET","/api/oncall/schedules/{id}/overrides",["id"],false],
  listPackageUpdatePlans: ["GET","/api/environments/{id}/host/update-plans",["id"],false],
  listPagingProviders: ["GET","/api/incident-providers",[],false],
  listPhysicalDisks: ["GET","/api/environments/{id}/host/disks",["id"],false],
  listPipelines: ["GET","/api/pipelines",[],false],
  listPluginCatalogs: ["GET","/api/marketplace/catalogs",[],false],
  listPluginConnectionsDataSourceMayUse: ["GET","/api/plugins/shared-connections",[],false],
  listPluginProvisioners: ["GET","/api/plugins/provisioners",[],false],
  listPluginSConnections: ["GET","/api/plugins/{id}/connections",["id"],false],
  listPluginSEventSources: ["GET","/api/plugins/{id}/sources",["id"],false],
  listPluginSEvents: ["GET","/api/plugins/{id}/events",["id"],false],
  listPluginSGatedCalls: ["GET","/api/plugins/{id}/approvals",["id"],false],
  listPluginSScheduleRuns: ["GET","/api/plugins/{id}/schedules",["id"],false],
  listPolicies: ["GET","/api/compliance/policies",[],false],
  listPolicyTemplates: ["GET","/api/compliance/policies/templates",[],false],
  listProcedureTargets: ["GET","/api/procedures/targets",[],false],
  listProcedures: ["GET","/api/procedures",[],false],
  listProjects: ["GET","/api/inventory/projects",[],false],
  listPromotions: ["GET","/api/promotions",[],false],
  listProposals: ["GET","/api/incidents/{id}/proposals",["id"],false],
  listProtectedContainersAndMachines: ["GET","/api/backup-recovery/items",[],false],
  listProviderMigrations: ["GET","/api/authentication/providers/{id}/migrations",["id"],false],
  listProxmoxBackups: ["GET","/api/proxmox/{id}/backups",["id"],false],
  listProxmoxClusters: ["GET","/api/proxmox",[],false],
  listProxmoxGuestOperations: ["GET","/api/proxmox/{id}/operations",["id"],false],
  listRegistryRepositories: ["GET","/api/registries/{id}/repositories",["id"],false],
  listRemediationPlans: ["GET","/api/vulnerabilities/plans",[],false],
  listRemediationPlans2: ["GET","/api/compliance/plans",[],false],
  listRemediationRuns: ["GET","/api/vulnerabilities/runs",[],false],
  listRemoteInstanceSWorkspaces: ["GET","/api/remote-instances/{id}/workspaces",["id"],false],
  listRemoteInstances: ["GET","/api/remote-instances",[],false],
  listRepositoryTags: ["GET","/api/registries/{id}/tags",["id"],false],
  listResourceSyncs: ["GET","/api/gitops/syncs",[],false],
  listResourceTypes: ["GET","/api/resource-types",[],false],
  listResources: ["GET","/api/resources",[],false],
  listRoleMappingHistory: ["GET","/api/authentication/mappings/versions",[],false],
  listRoleMappings: ["GET","/api/authentication/mappings",[],false],
  listRunSPublicLinks: ["GET","/api/jobs/{id}/links",["id"],false],
  listRunbookRuns: ["GET","/api/runbook-runs",[],false],
  listRunbookSVersions: ["GET","/api/runbooks/{id}/versions",["id"],false],
  listRunbooks: ["GET","/api/runbooks",[],false],
  listSLOs: ["GET","/api/observe/slos",[],false],
  listSSHLoginRules: ["GET","/api/ssh-logins",[],false],
  listSavedComposeStacks: ["GET","/api/stacks",[],false],
  listSavedInventoryViews: ["GET","/api/inventory/views",[],false],
  listSavedSearches: ["GET","/api/search/saved",[],false],
  listScans: ["GET","/api/compliance/scans",[],false],
  listScheduledReports: ["GET","/api/observe/reports",[],false],
  listSchedules: ["GET","/api/schedules",[],false],
  listScrapeJobs: ["GET","/api/observe/scrape-jobs",[],false],
  listSearchableTypesAndFields: ["GET","/api/search/types",[],false],
  listSecretBackends: ["GET","/api/secret-backends",[],false],
  listSecretSKeys: ["GET","/api/secret-references/keys",[],false],
  listSecurityPolicyChanges: ["GET","/api/authentication/policy/history",[],false],
  listSentReports: ["GET","/api/vulnerabilities/reports",[],false],
  listServerSDisksForBareMetalRestore: ["GET","/api/backup-recovery/disks",[],false],
  listServerSFail2banHistory: ["GET","/api/environments/{id}/fail2ban/events",["id"],false],
  listServiceLogSources: ["GET","/api/service-logs/sources",[],false],
  listSharedConfigurationValues: ["GET","/api/shared-values",[],false],
  listSharedStackValues: ["GET","/api/stack-values",[],false],
  listShifts: ["GET","/api/oncall/schedules/{id}/shifts",["id"],false],
  listSilences: ["GET","/api/observe/silences",[],false],
  listSnapshots: ["GET","/api/observe/snapshots",[],false],
  listStaticRouteSFiles: ["GET","/api/http-routes/{id}/files",["id"],false],
  listStatusPageSDesignVersions: ["GET","/api/uptime/pages/{id}/design/versions",["id"],false],
  listStatusPageSDomains: ["GET","/api/uptime/pages/{id}/domains",["id"],false],
  listStatusPages: ["GET","/api/uptime/pages",[],false],
  listStorageClasses: ["GET","/api/environments/{id}/kubernetes/storageclasses",["id"],false],
  listStoredFiles: ["GET","/api/workspaces/{id}/storage/objects",["id"],false],
  listSwarmConfigs: ["GET","/api/swarms/{id}/configs",["id"],false],
  listSwarmNetworks: ["GET","/api/swarms/{id}/networks",["id"],false],
  listSwarmNodes: ["GET","/api/swarms/{id}/nodes",["id"],false],
  listSwarmSecrets: ["GET","/api/swarms/{id}/secrets",["id"],false],
  listSwarmServices: ["GET","/api/swarms/{id}/services",["id"],false],
  listSwarmStacks: ["GET","/api/swarms/{id}/stacks",["id"],false],
  listSwarmTasks: ["GET","/api/swarms/{id}/tasks",["id"],false],
  listSwarmVolumes: ["GET","/api/swarms/{id}/volumes",["id"],false],
  listTLSEndpoints: ["GET","/api/compliance/endpoints",[],false],
  listTableVersions: ["GET","/api/pipelines/{id}/snapshots",["id"],false],
  listTerminals: ["GET","/api/terminals",[],false],
  listThresholdAlerts: ["GET","/api/monitoring/alerts",[],false],
  listTrash: ["GET","/api/workspaces/{id}/trash",["id"],false],
  listUptimeKumaImports: ["GET","/api/uptime/imports",[],false],
  listUptimeMonitors: ["GET","/api/uptime/monitors",[],false],
  listUptimeProxies: ["GET","/api/uptime/proxies",[],false],
  listUptimeTags: ["GET","/api/uptime/tags",[],false],
  listVolumeProtectionPlans: ["GET","/api/environments/{id}/kubernetes/protection",["id"],false],
  listWaivers: ["GET","/api/compliance/waivers",[],false],
  listWebhookTokens: ["GET","/api/webhook-tokens",[],false],
  listWebsiteImages: ["GET","/api/websites/sites/{id}/assets",["id"],false],
  listWebsiteMembers: ["GET","/api/websites/sites/{id}/members",["id"],false],
  listWebsitePreviews: ["GET","/api/websites/sites/{id}/previews",["id"],false],
  listWebsiteReleases: ["GET","/api/websites/sites/{id}/releases",["id"],false],
  listWebsiteRepositoryFiles: ["GET","/api/websites/sites/{id}/code",["id"],false],
  listWebsites: ["GET","/api/websites/sites",[],false],
  listWhatPluginsAddOutsideTheirPages: ["GET","/api/plugins/contributions",[],false],
  listWorkerGroups: ["GET","/api/worker-groups",[],false],
  listWorkflowRuns: ["GET","/api/actions/{id}/workflow-runs",["id"],false],
  listWorkspaceItems: ["GET","/api/workspaces/{id}/items",["id"],false],
  listWorkspaceMembers: ["GET","/api/workspaces/{id}/members",["id"],false],
  listWorkspaceSSharedValues: ["GET","/api/workspaces/{id}/shared-values",["id"],false],
  listWorkspaces: ["GET","/api/workspaces",[],false],
  listWorkspacesPluginIsEnabledFor: ["GET","/api/plugins/{id}/workspaces",["id"],false],
  listYourDashboards: ["GET","/api/dashboards",[],false],
  listYourQueryHistory: ["GET","/api/observe/history",[],false],
  listYourWebViewBoards: ["GET","/api/web-views/boards",[],false],
  listYourWorkspaceInvitations: ["GET","/api/invitations",[],false],
  lokiCompatibleInstantQuery: ["GET","/api/loki/loki/api/v1/query",[],false],
  lokiCompatibleLabelNames: ["GET","/api/loki/loki/api/v1/labels",[],false],
  lokiCompatibleLabelValues: ["GET","/api/loki/loki/api/v1/label/{name}/values",["name"],false],
  lokiCompatibleRangeQuery: ["GET","/api/loki/loki/api/v1/query_range",[],false],
  mCPServerStream: ["GET","/api/mcp",[],false],
  makePluginWebhookSecret: ["POST","/api/plugins/{id}/sources/{source}/secret",["id","source"],true],
  mapSourceServersToEnvironments: ["PUT","/api/imports/{id}/mapping",["id"],true],
  mapUptimeKumaImport: ["PUT","/api/uptime/imports/{id}/mapping",["id"],true],
  markAllYourNotificationsRead: ["POST","/api/notifications/read",[],false],
  markFailedRunResolved: ["POST","/api/jobs/{id}/resolve",["id"],true],
  markIncidentInvestigating: ["POST","/api/incidents/{id}/investigate",["id"],true],
  markIncidentMitigated: ["POST","/api/incidents/{id}/mitigate",["id"],true],
  markNotificationRead: ["POST","/api/notifications/{id}/read",["id"],false],
  measureBackupRepository: ["POST","/api/backup-repositories/{id}/measure",["id"],true],
  mergeIncidentIntoAnother: ["POST","/api/incidents/{id}/merge",["id"],true],
  migrateProxmoxGuest: ["POST","/api/proxmox/{id}/guests/{vmid}/migrate",["id","vmid"],true],
  modelContextProtocol: ["POST","/api/mcp",[],true],
  moveDraftToBranchHead: ["POST","/api/websites/sites/{id}/draft/rebase",["id"],true],
  moveItemToAnotherWorkspace: ["POST","/api/workspaces/{id}/items/{kind}/{item}/move",["id","kind","item"],true],
  moveWorkload: ["POST","/api/moves",[],true],
  openIncident: ["POST","/api/uptime/incidents",[],true],
  openIncident2: ["POST","/api/incidents",[],true],
  openTerminal: ["POST","/api/terminals",[],true],
  overrideFreezeWindows: ["POST","/api/changes/overrides",[],true],
  pageDockerContainers: ["GET","/api/environments/{id}/containers/page",["id"],false],
  patchThroughKubernetesAPIProxy: ["PATCH","/api/environments/{id}/kubernetes/proxy/{path}",["id","path"],false],
  pauseRule: ["POST","/api/observe/rules/{uid}/pause",["uid"],false],
  pinTimelineEvent: ["POST","/api/incidents/{id}/events/{event}/pin",["id","event"],true],
  planBackupRestore: ["POST","/api/backup-restores/plan",[],true],
  planBareMetalRestore: ["POST","/api/backup-recovery/machine/plan",[],true],
  planContainerRestore: ["POST","/api/backup-recovery/container/plan",[],true],
  planFleetDeployment: ["GET","/api/fleets/deployments/{id}/plan",["id"],false],
  planGuestUpdate: ["POST","/api/proxmox/{id}/update-plans",["id"],true],
  planInstanceConfiguration: ["POST","/api/instance/config/plan",[],true],
  planMovingWorkload: ["POST","/api/moves/plan",[],true],
  postThroughKubernetesAPIProxy: ["POST","/api/environments/{id}/kubernetes/proxy/{path}",["id","path"],false],
  previewApp: ["POST","/api/apps/{id}/preview",["id"],true],
  previewBackupPolicySSources: ["POST","/api/backup-policies/preview",[],true],
  previewGitOpsDeployment: ["POST","/api/environments/{id}/kubernetes/gitops/preview",["id"],true],
  previewGitPull: ["GET","/api/workspaces/{id}/git/plan",["id"],false],
  previewGroupMembers: ["POST","/api/fleets/preview",[],true],
  previewHelmRelease: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview",["id","ns"],true],
  previewKubernetesRoleBindings: ["GET","/api/environments/{id}/kubernetes/access/bindings",["id"],false],
  previewMetrics: ["GET","/api/metrics/preview",[],false],
  previewMovingPeopleToAnotherProvider: ["POST","/api/authentication/providers/{id}/migrations/preview",["id"],true],
  previewOffboarding: ["POST","/api/authentication/offboarding/preview",[],true],
  previewPolicySRetention: ["POST","/api/backup-policies/{id}/retention-preview",["id"],true],
  previewPromotion: ["POST","/api/promotions/preview",[],true],
  previewRenamingGeneratedAccountNames: ["GET","/api/authentication/providers/{id}/renames",["id"],false],
  previewRenderedTemplate: ["POST","/api/templates/{id}/preview",["id"],true],
  previewRule: ["POST","/api/observe/rules/preview",[],true],
  previewScheduleOccurrences: ["POST","/api/schedules/preview",[],true],
  previewStatusPageDesign: ["POST","/api/uptime/pages/{id}/design/preview",["id"],true],
  previewTelemetryReport: ["GET","/api/telemetry/preview",[],false],
  previewWebsite: ["POST","/api/websites/sites/{id}/previews",["id"],true],
  prometheusCompatibleBuildInformation: ["GET","/api/prom/api/v1/status/buildinfo",[],false],
  prometheusCompatibleExemplarQuery: ["GET","/api/prom/api/v1/query_exemplars",[],false],
  prometheusCompatibleExemplarQueryForm: ["POST","/api/prom/api/v1/query_exemplars",[],false],
  prometheusCompatibleInstantQuery: ["GET","/api/prom/api/v1/query",[],false],
  prometheusCompatibleInstantQueryForm: ["POST","/api/prom/api/v1/query",[],false],
  prometheusCompatibleLabelNames: ["GET","/api/prom/api/v1/labels",[],false],
  prometheusCompatibleLabelNamesForm: ["POST","/api/prom/api/v1/labels",[],false],
  prometheusCompatibleLabelValues: ["GET","/api/prom/api/v1/label/{name}/values",["name"],false],
  prometheusCompatibleRangeQuery: ["GET","/api/prom/api/v1/query_range",[],false],
  prometheusCompatibleRangeQueryForm: ["POST","/api/prom/api/v1/query_range",[],false],
  prometheusCompatibleSeries: ["GET","/api/prom/api/v1/series",[],false],
  prometheusCompatibleSeriesForm: ["POST","/api/prom/api/v1/series",[],false],
  proposeAction: ["POST","/api/incidents/{id}/proposals",["id"],true],
  proposeContentFilesWithAI: ["POST","/api/websites/sites/{id}/extractions",["id"],false],
  provisionStorageThroughPlugin: ["POST","/api/plugins/{id}/provisioners/{prov}",["id","prov"],true],
  provisionTalosClusterWithOmni: ["POST","/api/kubernetes/omni/clusters",[],true],
  pruneRunHistoryNow: ["POST","/api/jobs/prune",[],false],
  publishReview: ["POST","/api/incidents/{id}/review/publish",["id"],false],
  publishRunbookSDraft: ["POST","/api/runbooks/{id}/publish",["id"],true],
  publishStatusPageSDesignDraft: ["POST","/api/uptime/pages/{id}/design/publish",["id"],true],
  publishWebsiteDraft: ["POST","/api/websites/sites/{id}/publish",["id"],true],
  putItemInFolder: ["PUT","/api/workspaces/{id}/items/{kind}/{item}/folder",["id","kind","item"],true],
  putThroughKubernetesAPIProxy: ["PUT","/api/environments/{id}/kubernetes/proxy/{path}",["id","path"],false],
  queryDataTables: ["POST","/api/workspaces/{id}/datatables/query",["id"],true],
  queryMeasures: ["POST","/api/pipelines/{id}/metrics",["id"],true],
  queryTableVersion: ["GET","/api/pipelines/{id}/snapshots/rows",["id"],false],
  queueCheckoutOperation: ["POST","/api/checkouts/{id}/{action}",["id","action"],true],
  queueComposeAction: ["POST","/api/stacks/{id}/{action}",["id","action"],true],
  queueContainerCreation: ["POST","/api/environments/{id}/containers",["id"],true],
  queueContainerReplacement: ["POST","/api/environments/{id}/containers/{container}/replace",["id","container"],true],
  queueGitSyncOrDeployment: ["POST","/api/git/repositories/{id}/{action}",["id","action"],false],
  queueImageBuild: ["POST","/api/builds/{id}/run",["id"],false],
  queueImagePrune: ["POST","/api/environments/{id}/images/prune",["id"],true],
  queueImageUpdateCheck: ["POST","/api/image-updates/check",[],true],
  queueProcedure: ["POST","/api/procedures/{id}/run",["id"],true],
  queuePublicImagePull: ["POST","/api/environments/{id}/images/pull",["id"],true],
  queueResourceSyncPlan: ["POST","/api/gitops/syncs/{id}/refresh",["id"],false],
  readAccessReview: ["GET","/api/authentication/reviews/{id}",["id"],false],
  readAction: ["GET","/api/actions/{id}",["id"],false],
  readActionRunSResult: ["GET","/api/actions/{id}/runs/{job}/result",["id","job"],false],
  readActionSDependencies: ["POST","/api/action-dependencies",[],true],
  readActionSInputsFromItsScript: ["POST","/api/actions/infer",[],true],
  readActionsRuntime: ["GET","/api/actions/runtime",[],false],
  readActivityHistory: ["GET","/api/audit",[],false],
  readAgentTrust: ["GET","/api/agents/trust",[],false],
  readAllRunningContainersStatistics: ["GET","/api/environments/{id}/stats",["id"],false],
  readAndSearchServiceSLogs: ["GET","/api/swarms/{id}/services/{service}/logs",["id","service"],false],
  readApp: ["GET","/api/apps/{id}",["id"],false],
  readAppSettings: ["GET","/api/apps/settings",[],false],
  readAppTemplates: ["GET","/api/apps/templates",[],false],
  readApproval: ["GET","/api/approvals/{id}",["id"],false],
  readAssetHealth: ["GET","/api/inventory/health",[],false],
  readAssetSChangeHistory: ["GET","/api/inventory/assets/{id}/history",["id"],false],
  readAssetSIncidentSettings: ["GET","/api/incident-assets/{asset}",["asset"],false],
  readAssetSTimeline: ["GET","/api/inventory/assets/{id}/timeline",["id"],false],
  readAuditSettings: ["GET","/api/audit/settings",[],false],
  readBackstageImportSettings: ["GET","/api/inventory/backstage",[],false],
  readBackupCoverage: ["GET","/api/backup-coverage",[],false],
  readBackupDashboard: ["GET","/api/backup-dashboard",[],false],
  readBackupGate: ["GET","/api/backup-gate",[],false],
  readBackupPolicy: ["GET","/api/backup-policies/{id}",["id"],false],
  readBackupRestorePlan: ["GET","/api/backup-restores/{id}",["id"],false],
  readBandwidthLimits: ["GET","/api/backup-limits",[],false],
  readBoundedContainerLogs: ["GET","/api/environments/{id}/containers/{container}/logs",["id","container"],false],
  readCIResults: ["GET","/api/ci-results",[],false],
  readCaptureSManifest: ["GET","/api/backup-snapshots/{id}/manifest",["id"],false],
  readChangeCalendar: ["GET","/api/changes/calendar",[],false],
  readChartSDefaultValues: ["GET","/api/kubernetes/helm/repositories/{repo}/charts/{chart}/values",["repo","chart"],false],
  readClusterSPlatformAndLifecycle: ["GET","/api/environments/{id}/kubernetes/lifecycle",["id"],false],
  readCodebase: ["GET","/api/action-codebases/{hash}",["hash"],false],
  readCollectorSConfiguration: ["GET","/api/observe/collectors/{id}/config",["id"],false],
  readComplianceSettings: ["GET","/api/compliance/settings",[],false],
  readComposeServiceLogs: ["GET","/api/stacks/{id}/logs",["id"],false],
  readConfigMap: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}",["id","ns","name"],false],
  readConnectionResource: ["GET","/api/connection-resources/{id}",["id"],false],
  readConnectionSScopesAgain: ["POST","/api/plugins/{id}/connections/{conn}/scopes/refresh",["id","conn"],false],
  readContainerGroup: ["GET","/api/aci/connections/{id}/groups/{rg}/{name}",["id","rg","name"],false],
  readContainerGroupSLogs: ["GET","/api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs",["id","rg","name","container"],false],
  readContainerOrMachineRestorePlan: ["GET","/api/backup-recovery/plans/{id}",["id"],false],
  readContainerSRuntimeIdentity: ["GET","/api/environments/{id}/containers/{container}/summary",["id","container"],false],
  readContainerSStatistics: ["GET","/api/environments/{id}/containers/{container}/stats",["id","container"],false],
  readCoreSHTTPSCertificate: ["GET","/api/tls",[],false],
  readCurrentIdentity: ["GET","/api/me",[],false],
  readDashboard: ["GET","/api/dashboards/{id}",["id"],false],
  readDashboardSData: ["GET","/api/dashboards/{id}/data",["id"],false],
  readDashboardSummary: ["GET","/api/summary",[],false],
  readDashboardVersion: ["GET","/api/dashboards/{id}/versions/{version}",["id","version"],false],
  readDataSource: ["GET","/api/observe/datasources/{uid}",["uid"],false],
  readDataSourceMetadata: ["GET","/api/observe/datasources/{uid}/metadata",["uid"],false],
  readDependencyLock: ["GET","/api/action-dependencies/locks/{key}",["key"],false],
  readDependencySettings: ["GET","/api/action-dependencies/settings",[],false],
  readDeployedVersion: ["GET","/api/actions/{id}/versions/{version}",["id","version"],false],
  readDeviceVariables: ["GET","/api/fleets/devices/{id}/variables",["id"],false],
  readDockerEngineHealth: ["GET","/api/environments/{id}/health",["id"],false],
  readDockerSwarm: ["GET","/api/swarms/{id}",["id"],false],
  readEachPolicySRecoveryPoints: ["GET","/api/backup-recovery-points",[],false],
  readEditableContainerDefinition: ["GET","/api/environments/{id}/containers/{container}/definition",["id","container"],false],
  readEmbedPolicy: ["GET","/api/web-views/settings",[],false],
  readEncryptionStatus: ["GET","/api/security/encryption",[],false],
  readEngineHostDetails: ["GET","/api/environments/{id}/host",["id"],false],
  readEscalationPolicy: ["GET","/api/escalation-policies/{id}",["id"],false],
  readEventTrigger: ["GET","/api/triggers/{id}",["id"],false],
  readEveryStackSState: ["GET","/api/stacks/status",[],false],
  readEveryWorkspaceSSettings: ["GET","/api/instance/workspaces",[],false],
  readExecutionAndOutput: ["GET","/api/jobs/{id}",["id"],false],
  readExecutionDetails: ["GET","/api/jobs/{id}/details",["id"],false],
  readExecutionQueue: ["GET","/api/queue",[],false],
  readExecutionSettings: ["GET","/api/jobs/settings",[],false],
  readFail2banSettings: ["GET","/api/fail2ban/settings",[],false],
  readFetchedComposeSnapshot: ["GET","/api/git/repositories/{id}/snapshot",["id"],false],
  readFinding: ["GET","/api/vulnerabilities/findings/{id}",["id"],false],
  readFinding2: ["GET","/api/compliance/findings/{id}",["id"],false],
  readFleetSFail2ban: ["GET","/api/fail2ban",[],false],
  readFlow: ["GET","/api/flows/{id}",["id"],false],
  readFlowRun: ["GET","/api/flow-runs/{job}",["job"],false],
  readFolderPermissions: ["GET","/api/dashboard-folders/{id}/permissions",["id"],false],
  readFramework: ["GET","/api/compliance/frameworks/{id}",["id"],false],
  readFreezeWindow: ["GET","/api/changes/freezes/{id}",["id"],false],
  readGatekeeperSState: ["GET","/api/environments/{id}/kubernetes/gatekeeper",["id"],false],
  readGitOpsDeploymentWebhook: ["GET","/api/environments/{id}/kubernetes/gitops/{sync}/hook",["id","sync"],false],
  readGitStackSCommitsAndFiles: ["GET","/api/stacks/{id}/git",["id"],false],
  readGitStackSDrift: ["GET","/api/stacks/{id}/drift",["id"],false],
  readGuestUpdateRules: ["GET","/api/proxmox-updates/settings",[],false],
  readHTTPRoute: ["GET","/api/http-routes/{id}",["id"],false],
  readHelmRelease: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}",["id","ns","name"],false],
  readHelmReleaseWebhook: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/hook",["id","ns","name"],false],
  readHistoricalServerMetrics: ["GET","/api/monitoring/history",[],false],
  readHostUptimeAndRestartNeeds: ["GET","/api/environments/{id}/host/status",["id"],false],
  readImageLayers: ["GET","/api/environments/{id}/images/{image}/history",["id","image"],false],
  readImageUpdateStatus: ["GET","/api/image-updates",[],false],
  readImportPlan: ["GET","/api/imports/{id}",["id"],false],
  readIncident: ["GET","/api/incidents/{id}",["id"],false],
  readIncidentSResponderContext: ["GET","/api/incidents/{id}/context",["id"],false],
  readIncidentSTimeline: ["GET","/api/incidents/{id}/timeline",["id"],false],
  readIncidentSettings: ["GET","/api/incidents/settings",[],false],
  readInfrastructureOverview: ["GET","/api/infrastructure/overview",[],false],
  readIngestionStatistics: ["GET","/api/observe/ingest/stats",[],false],
  readIngressForm: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}",["id","ns","name"],false],
  readInstalledPlugin: ["GET","/api/plugins/{id}",["id"],false],
  readInstanceHealth: ["GET","/api/health/instance",[],false],
  readInventoryAsset: ["GET","/api/inventory/assets/{id}",["id"],false],
  readInventorySettings: ["GET","/api/inventory/settings",[],false],
  readItemVersion: ["GET","/api/item-versions/{id}",["id"],false],
  readJobsDispatcherSStatus: ["GET","/api/jobs/health",[],false],
  readKubernetesAccess: ["GET","/api/environments/{id}/kubernetes/access",["id"],false],
  readKubernetesApplication: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}",["id","ns","name"],false],
  readKubernetesCPUAndMemoryHistory: ["GET","/api/environments/{id}/kubernetes/metrics",["id"],false],
  readKubernetesClusterOverview: ["GET","/api/environments/{id}/kubernetes",["id"],false],
  readKubernetesNamespace: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}",["id","ns"],false],
  readKubernetesNodeResources: ["GET","/api/environments/{id}/kubernetes/resources",["id"],false],
  readKubernetesObject: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}",["id","ns","kind","name"],false],
  readKubernetesPod: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}",["id","ns","pod"],false],
  readKubernetesWorkload: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}",["id","ns","kind","name"],false],
  readLastPackageUpdateCheck: ["GET","/api/environments/{id}/host/updates",["id"],false],
  readLastSavedResponse: ["GET","/api/uptime/monitors/{id}/response",["id"],false],
  readLastScreenshot: ["GET","/api/uptime/monitors/{id}/screenshot",["id"],false],
  readLibraryPanel: ["GET","/api/dashboard-library-panels/{uid}",["uid"],false],
  readMailServer: ["GET","/api/authentication/mail",[],false],
  readMarketplace: ["GET","/api/marketplace",[],false],
  readMigration: ["GET","/api/observe/migrations/{id}",["id"],false],
  readMonitorSHistory: ["GET","/api/uptime/monitors/{id}/stats",["id"],false],
  readMonitorSVantagePoints: ["GET","/api/uptime/monitors/{id}/vantage",["id"],false],
  readMonitoringSettings: ["GET","/api/monitoring/settings",[],false],
  readObservabilitySettings: ["GET","/api/observe/settings",[],false],
  readOnCallSchedule: ["GET","/api/oncall/schedules/{id}",["id"],false],
  readOneWidgetSData: ["GET","/api/dashboards/data",[],false],
  readOpenFlowDocument: ["POST","/api/flows/openflow",[],true],
  readOpenTelemetryExportSettings: ["GET","/api/opentelemetry",[],false],
  readPackageUpdateSettings: ["GET","/api/host-updates/settings",[],false],
  readPipeline: ["GET","/api/pipelines/{id}",["id"],false],
  readPipelineRun: ["GET","/api/pipelines/{id}/runs/{run}",["id","run"],false],
  readPluginImportPlan: ["GET","/api/plugins/{id}/imports/{imp}/{importId}",["id","imp","importId"],false],
  readPodContainerSLogs: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/logs",["id","ns","pod"],false],
  readPodSecurityLevels: ["GET","/api/environments/{id}/kubernetes/podsecurity",["id"],false],
  readPolicy: ["GET","/api/compliance/policies/{id}",["id"],false],
  readProcedureChildExecutions: ["GET","/api/procedures/runs/{id}/children",["id"],false],
  readPrometheusMetricsSettings: ["GET","/api/metrics/settings",[],false],
  readPromotion: ["GET","/api/promotions/{id}",["id"],false],
  readProxmoxClusterSHealth: ["GET","/api/proxmox/{id}/status",["id"],false],
  readProxmoxClusterSInventory: ["GET","/api/proxmox/{id}/inventory",["id"],false],
  readProxmoxGuest: ["GET","/api/proxmox/{id}/guests/{vmid}",["id","vmid"],false],
  readQueueAndConcurrencyHistory: ["GET","/api/queue/history",[],false],
  readRemediationPlan: ["GET","/api/vulnerabilities/plans/{id}",["id"],false],
  readRemediationPlan2: ["GET","/api/compliance/plans/{id}",["id"],false],
  readRemediationRun: ["GET","/api/vulnerabilities/runs/{id}",["id"],false],
  readReport: ["GET","/api/vulnerabilities/reports/{kind}",["kind"],false],
  readRepositorySKeys: ["GET","/api/backup-repositories/{id}/keys",["id"],false],
  readRepositorySReplication: ["GET","/api/backup-repositories/{id}/replication",["id"],false],
  readResourceSyncPlan: ["GET","/api/gitops/syncs/{id}/plan",["id"],false],
  readReview: ["GET","/api/incidents/{id}/review",["id"],false],
  readRule: ["GET","/api/observe/rules/{uid}",["uid"],false],
  readRuleSInstances: ["GET","/api/observe/rules/{uid}/state",["uid"],false],
  readRuleSStateHistory: ["GET","/api/observe/rules/{uid}/history",["uid"],false],
  readRunStepSOutput: ["GET","/api/runbook-runs/{id}/steps/{step}/output",["id","step"],false],
  readRunbook: ["GET","/api/runbooks/{id}",["id"],false],
  readRunbookRun: ["GET","/api/runbook-runs/{id}",["id"],false],
  readRunbookVersion: ["GET","/api/runbooks/{id}/versions/{version}",["id","version"],false],
  readSBOM: ["GET","/api/vulnerabilities/artifacts/{id}",["id"],false],
  readSLO: ["GET","/api/observe/slos/{id}",["id"],false],
  readSLOSReport: ["GET","/api/observe/slos/{id}/report",["id"],false],
  readScan: ["GET","/api/compliance/scans/{id}",["id"],false],
  readScheduleHistory: ["GET","/api/schedules/{id}/history",["id"],false],
  readScheduleTimeline: ["GET","/api/schedules/timeline",[],false],
  readScrapeTargets: ["GET","/api/observe/scrape-jobs/{id}/targets",["id"],false],
  readScriptIsolation: ["GET","/api/actions/isolation",[],false],
  readSearchSettings: ["GET","/api/search/settings",[],false],
  readSecret: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}",["id","ns","name"],false],
  readSecurityPolicy: ["GET","/api/authentication/policy",[],false],
  readSeriesCardinality: ["GET","/api/observe/cardinality",[],false],
  readServerMonitoringStatus: ["GET","/api/monitoring",[],false],
  readServerSFail2ban: ["GET","/api/environments/{id}/fail2ban",["id"],false],
  readServerSFail2banNow: ["POST","/api/environments/{id}/fail2ban/refresh",["id"],false],
  readServerSSSHCertificates: ["GET","/api/servers/{id}/ssh",["id"],false],
  readServerSSoftware: ["GET","/api/vulnerabilities/software/servers/{id}",["id"],false],
  readServiceForm: ["GET","/api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}",["id","ns","name"],false],
  readServiceLogArchive: ["GET","/api/service-logs/archive",[],false],
  readServiceLogSettings: ["GET","/api/service-logs/settings",[],false],
  readServiceLogs: ["GET","/api/service-logs",[],false],
  readServiceMap: ["GET","/api/inventory/graph",[],false],
  readSideroOmniConnection: ["GET","/api/kubernetes/omni",[],false],
  readSnapshot: ["GET","/api/observe/snapshots/{key}",["key"],false],
  readStackSSoftware: ["GET","/api/vulnerabilities/software/stacks/{id}",["id"],false],
  readStackServicesAndHealth: ["GET","/api/stacks/{id}/services",["id"],false],
  readStatusOverview: ["GET","/api/uptime/overview",[],false],
  readStatusPage: ["GET","/api/uptime/pages/{id}",["id"],false],
  readStatusPageSDesign: ["GET","/api/uptime/pages/{id}/design",["id"],false],
  readStatusSettings: ["GET","/api/uptime/settings",[],false],
  readStepCaAddOn: ["GET","/api/addons/step-ca/status",[],false],
  readSupportedLanguageMatrix: ["GET","/api/actions/languages",[],false],
  readSwarmConfig: ["GET","/api/swarms/{id}/configs/{object}",["id","object"],false],
  readSwarmJoinCommands: ["GET","/api/swarms/{id}/join",["id"],false],
  readSwarmSecret: ["GET","/api/swarms/{id}/secrets/{object}",["id","object"],false],
  readSwarmService: ["GET","/api/swarms/{id}/services/{service}",["id","service"],false],
  readSwarmStack: ["GET","/api/swarms/{id}/stacks/{stack}",["id","stack"],false],
  readTablesHistory: ["GET","/api/workspaces/{id}/datatables/assets",["id"],false],
  readTelemetrySettings: ["GET","/api/telemetry",[],false],
  readTelemetryStorage: ["GET","/api/observe/storage",[],false],
  readTerminal: ["GET","/api/terminals/{id}",["id"],false],
  readTerminalSettings: ["GET","/api/terminals/settings",[],false],
  readThroughKubernetesAPIProxy: ["GET","/api/environments/{id}/kubernetes/proxy/{path}",["id","path"],false],
  readTrace: ["GET","/api/observe/traces/{traceId}",["traceId"],false],
  readUpgrade: ["GET","/api/versions/upgrades/{id}",["id"],false],
  readUptimeKuma: ["POST","/api/uptime/imports",[],true],
  readUptimeKumaImportPlan: ["GET","/api/uptime/imports/{id}",["id"],false],
  readUptimeMetricsForPrometheus: ["GET","/api/uptime/metrics",[],false],
  readUptimeMonitor: ["GET","/api/uptime/monitors/{id}",["id"],false],
  readVantagePoints: ["GET","/api/uptime/vantage",[],false],
  readVersions: ["GET","/api/versions",[],false],
  readVulnerabilityPolicy: ["GET","/api/vulnerabilities/policy",[],false],
  readWebViewBoard: ["GET","/api/web-views/boards/{id}",["id"],false],
  readWebhookDeliveries: ["GET","/api/webhooks/{id}/deliveries",["id"],false],
  readWebsite: ["GET","/api/websites/sites/{id}",["id"],false],
  readWebsiteContent: ["GET","/api/websites/sites/{id}/content",["id"],false],
  readWebsiteDraft: ["GET","/api/websites/sites/{id}/draft",["id"],false],
  readWebsiteImage: ["GET","/api/websites/sites/{id}/assets/file",["id"],false],
  readWebsiteOnboardingReport: ["GET","/api/websites/sites/{id}/report",["id"],false],
  readWebsitePreviewSettings: ["GET","/api/websites/preview-settings",[],false],
  readWebsiteRepositoryFile: ["GET","/api/websites/sites/{id}/code/file",["id"],false],
  readWebsitesSettings: ["GET","/api/websites/settings",[],false],
  readWhatNeedsAttention: ["GET","/api/attention",[],false],
  readWhereStackSDefinitionComesFrom: ["GET","/api/stacks/{id}/source",["id"],false],
  readWhetherPersonCanBePaged: ["GET","/api/users/{id}/contact-summary",["id"],false],
  readWhetherUpdatesFixFinding: ["GET","/api/vulnerabilities/findings/{id}/fixes",["id"],false],
  readWindmillScriptsForImporting: ["POST","/api/actions/import/windmill",[],true],
  readWorkerGroupSEvents: ["GET","/api/worker-groups/{name}/events",["name"],false],
  readWorkflowRun: ["GET","/api/workflow-runs/{id}",["id"],false],
  readWorkspace: ["GET","/api/workspaces/{id}",["id"],false],
  readWorkspaceItem: ["GET","/api/workspaces/{id}/items/{kind}/{item}",["id","kind","item"],false],
  readWorkspaceKeySStatus: ["GET","/api/workspaces/{id}/encryption-key",["id"],false],
  readWorkspaceRun: ["GET","/api/workspaces/{id}/runs/{job}",["id","job"],false],
  readWorkspaceSDataTables: ["GET","/api/workspaces/{id}/datatables",["id"],false],
  readWorkspaceSDeliverySettings: ["GET","/api/workspaces/{id}/delivery",["id"],false],
  readWorkspaceSErrorHandler: ["GET","/api/workspaces/{id}/error-handler",["id"],false],
  readWorkspaceSObjectStorage: ["GET","/api/workspaces/{id}/storage",["id"],false],
  readWorkspaceSettings: ["GET","/api/settings",[],false],
  readYourDashboardPreferences: ["GET","/api/dashboards/preferences",[],false],
  readYourNotificationInbox: ["GET","/api/notifications",[],false],
  readYourNotificationSettings: ["GET","/api/notifications/settings",[],false],
  rebuildSearchIndex: ["POST","/api/search/rebuild",[],false],
  reconcileAdmissionPoliciesNow: ["POST","/api/environments/{id}/kubernetes/policies/reconcile",["id"],false],
  recordEvidenceForManualControl: ["PUT","/api/compliance/frameworks/{id}/controls/{control}/evidence",["id","control"],true],
  recordOpenedResult: ["POST","/api/search/recent",[],true],
  redeployItemVersion: ["POST","/api/item-versions/{id}/redeploy",["id"],true],
  refreshAdvisoryDatabase: ["POST","/api/vulnerabilities/refresh",[],false],
  refreshExploitationData: ["POST","/api/vulnerabilities/intel/refresh",[],false],
  refreshPluginCatalog: ["POST","/api/marketplace/catalogs/{id}/refresh",["id"],false],
  refreshPromotion: ["POST","/api/promotions/{id}/refresh",["id"],false],
  reject: ["POST","/api/approvals/{id}/reject",["id"],true],
  rejectApplicationDeployment: ["POST","/api/templates/deployments/{id}/reject",["id"],true],
  relayPluginRequestThroughAgent: ["POST","/api/plugin-runtime/relay",[],true],
  releaseHeldSnapshot: ["DELETE","/api/backup-snapshots/{id}/hold",["id"],false],
  remediateDrift: ["POST","/api/fleets/policies/{id}/remediate",["id"],false],
  removeAddedEndpoint: ["DELETE","/api/compliance/endpoints/{id}",["id"],false],
  removeApplication: ["DELETE","/api/templates/deployments/{id}",["id"],false],
  removeAssignment: ["DELETE","/api/compliance/assignments/{id}",["id"],false],
  removeCITest: ["DELETE","/api/ci-tests",[],true],
  removeClusterVolume: ["DELETE","/api/swarms/{id}/volumes/{volume}",["id","volume"],false],
  removeDependencyCache: ["DELETE","/api/action-dependencies/caches/{environment}/{key}",["environment","key"],false],
  removeDockerNetwork: ["DELETE","/api/environments/{id}/networks/{network}",["id","network"],false],
  removeDockerVolume: ["DELETE","/api/environments/{id}/volumes/{volume}",["id","volume"],false],
  removeFolderOrItemPermission: ["DELETE","/api/workspaces/{id}/permissions/{permission}",["id","permission"],false],
  removeGatekeeper: ["DELETE","/api/environments/{id}/kubernetes/gatekeeper",["id"],false],
  removeGitOpsDeployment: ["DELETE","/api/environments/{id}/kubernetes/gitops/{sync}",["id","sync"],false],
  removeHelmRepository: ["DELETE","/api/kubernetes/helm/repositories/{repo}",["repo"],false],
  removeImage: ["DELETE","/api/environments/{id}/images/{image}",["id","image"],true],
  removeKubernetesAccess: ["DELETE","/api/environments/{id}/kubernetes/access/{entry}",["id","entry"],false],
  removeKubernetesApplication: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}",["id","ns","name"],false],
  removeKubernetesStack: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}/stacks/{stack}",["id","ns","stack"],false],
  removeManualAsset: ["DELETE","/api/inventory/assets/{id}",["id"],false],
  removeOverride: ["DELETE","/api/oncall/schedules/{id}/overrides/{override}",["id","override"],false],
  removePluginCatalog: ["DELETE","/api/marketplace/catalogs/{id}",["id"],false],
  removePluginConnection: ["DELETE","/api/plugins/{id}/connections/{conn}",["id","conn"],false],
  removeProxmoxCluster: ["DELETE","/api/proxmox/{id}",["id"],false],
  removeRelationship: ["DELETE","/api/inventory/edges/{id}",["id"],false],
  removeRemoteInstance: ["DELETE","/api/remote-instances/{id}",["id"],false],
  removeResponder: ["DELETE","/api/incidents/{id}/responders/{user}",["id","user"],false],
  removeSSHCertificatesFromServer: ["DELETE","/api/servers/{id}/ssh",["id"],false],
  removeSSHLoginRule: ["DELETE","/api/ssh-logins/{id}",["id"],false],
  removeSnapshotSCatalogRecord: ["DELETE","/api/backup-snapshots/{id}",["id"],true],
  removeStatusPageDomain: ["DELETE","/api/uptime/pages/{id}/domains/{domain}",["id","domain"],false],
  removeSwarmConfig: ["DELETE","/api/swarms/{id}/configs/{object}",["id","object"],false],
  removeSwarmNetwork: ["DELETE","/api/swarms/{id}/networks/{network}",["id","network"],false],
  removeSwarmNode: ["DELETE","/api/swarms/{id}/nodes/{node}",["id","node"],false],
  removeSwarmSecret: ["DELETE","/api/swarms/{id}/secrets/{object}",["id","object"],false],
  removeSwarmService: ["DELETE","/api/swarms/{id}/services/{service}",["id","service"],false],
  removeSwarmStack: ["DELETE","/api/swarms/{id}/stacks/{stack}",["id","stack"],false],
  removeUnusedDockerNetworks: ["POST","/api/environments/{id}/networks/prune",["id"],false],
  removeUnusedDockerVolumes: ["POST","/api/environments/{id}/volumes/prune",["id"],true],
  removeVolumeProtectionPlan: ["DELETE","/api/kubernetes-protection/{plan}",["plan"],false],
  removeWorkspaceMember: ["DELETE","/api/workspaces/{id}/members/{user}",["id","user"],false],
  renderCollectorConfiguration: ["POST","/api/observe/collectors/render",[],true],
  renewWaiver: ["POST","/api/compliance/waivers/{id}/renew",["id"],true],
  reopenIncident: ["POST","/api/incidents/{id}/reopen",["id"],true],
  reopenReview: ["POST","/api/incidents/{id}/review/reopen",["id"],false],
  reorderIncidentRules: ["POST","/api/incident-rules/reorder",[],true],
  reorderYourDashboards: ["PUT","/api/dashboards/order",[],true],
  reorderYourWebViewBoards: ["PUT","/api/web-views/board-order",[],true],
  replaceAssetSRunbooks: ["PUT","/api/incident-assets/{asset}/runbooks",["asset"],true],
  replaceCoreDownWatchers: ["PUT","/api/uptime/watchers",[],true],
  replaceFolderPermissions: ["PUT","/api/dashboard-folders/{id}/permissions",["id"],true],
  replaceRunbookSLinks: ["PUT","/api/runbooks/{id}/links",["id"],true],
  replaceStaticRouteSFiles: ["PUT","/api/http-routes/{id}/files",["id"],true],
  replaceWebsiteMembers: ["PUT","/api/websites/sites/{id}/members",["id"],true],
  reportAccountLifecycle: ["GET","/api/authentication/lifecycle",[],false],
  requestApprovalForPlan: ["POST","/api/compliance/plans/{id}/approval",["id"],false],
  requestApprovalOfRemediationPlan: ["POST","/api/vulnerabilities/plans/{id}/approval",["id"],false],
  requestException: ["POST","/api/vulnerabilities/exceptions",[],true],
  requestPromotion: ["POST","/api/promotions",[],true],
  requestWaiver: ["POST","/api/compliance/waivers",[],true],
  resetPersonSSecondFactors: ["POST","/api/users/{id}/mfa/reset",["id"],true],
  resizeVolumeClaim: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/claims/{name}/size",["id","ns","name"],true],
  resolveAlert: ["POST","/api/alerts/{id}/resolve",["id"],false],
  resolveConnectionResource: ["GET","/api/connection-resources/value",[],false],
  resolveIncident: ["POST","/api/incidents/{id}/resolve",["id"],true],
  restartFlowRunFromStep: ["POST","/api/flow-runs/{job}/restart",["job"],true],
  restartOrScaleWorkload: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/{action}",["id","ns","kind","name","action"],true],
  restartSwarmService: ["POST","/api/swarms/{id}/services/{service}/restart",["id","service"],false],
  restoreArchivedRemediationPlans: ["POST","/api/vulnerabilities/plans/restore",[],true],
  restoreDashboardVersion: ["POST","/api/dashboards/{id}/versions/{version}/restore",["id","version"],false],
  restoreDeletedItem: ["POST","/api/workspaces/{id}/trash/{entry}/restore",["id","entry"],false],
  restoreFreezeWindow: ["POST","/api/changes/freezes/{id}/restore",["id"],false],
  restoreFromBackupRepository: ["POST","/api/backup-repositories/{id}/restore",["id"],true],
  restoreProxmoxBackup: ["POST","/api/proxmox/{id}/backups/restore",["id"],true],
  restoreRunbook: ["POST","/api/runbooks/{id}/restore",["id"],true],
  restoreSnapshotSet: ["POST","/api/kubernetes-protection/{plan}/restore",["plan"],true],
  restoreStatusPageDesignVersion: ["POST","/api/uptime/pages/{id}/design/versions/{version}/restore",["id","version"],false],
  resumeRule: ["POST","/api/observe/rules/{uid}/resume",["uid"],false],
  retireOrReactivateAgentTrustAnchor: ["POST","/api/agents/trust-anchors/{id}/{action}",["id","action"],false],
  retryAlertDelivery: ["POST","/api/alert-deliveries/{id}/retry",["id"],false],
  retryPage: ["POST","/api/incident-pages/{id}/retry",["id"],false],
  revealRepositorySPassword: ["POST","/api/backup-repositories/{id}/keys/reveal",["id"],true],
  reviewAIDraft: ["PUT","/api/vulnerabilities/drafts/{id}/review",["id"],true],
  reviewPackageUpdatePlan: ["POST","/api/environments/{id}/host/update-plans",["id"],true],
  reviewPromotion: ["POST","/api/promotions/{id}/review",["id"],true],
  reviewRemediationPlan: ["PUT","/api/vulnerabilities/plans/{id}/review",["id"],true],
  reviewWebsiteDraft: ["POST","/api/websites/sites/{id}/draft/review",["id"],true],
  revokeException: ["DELETE","/api/vulnerabilities/exceptions/{id}",["id"],false],
  revokeFreezeOverride: ["POST","/api/changes/overrides/{id}/revoke",["id"],false],
  revokeIngestToken: ["DELETE","/api/observe/ingest-tokens/{id}",["id"],false],
  revokeOnboardingKey: ["DELETE","/api/agent-keys/{id}",["id"],false],
  revokeRepositoryKey: ["POST","/api/backup-repositories/{id}/keys/{key}/remove",["id","key"],true],
  revokeRunSPublicLinks: ["DELETE","/api/jobs/{id}/links",["id"],false],
  revokeScrapeToken: ["DELETE","/api/metrics/token",[],false],
  revokeServerIdentity: ["POST","/api/agents/{id}/revoke",["id"],false],
  revokeWaiver: ["DELETE","/api/compliance/waivers/{id}",["id"],false],
  revokeWebhookToken: ["DELETE","/api/webhook-tokens/{id}",["id"],false],
  revokeWorkspaceInvitation: ["DELETE","/api/workspaces/{id}/invitations/{invitation}",["id","invitation"],false],
  rollBackSwarmService: ["POST","/api/swarms/{id}/services/{service}/rollback",["id","service"],false],
  rollProxmoxGuestBackToSnapshot: ["POST","/api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}/rollback",["id","vmid","snapshot"],true],
  rollTableBack: ["POST","/api/pipelines/{id}/rollback",["id"],true],
  rotateEventTriggerSToken: ["POST","/api/triggers/{id}/token",["id"],false],
  rotateGitWebhookSecret: ["POST","/api/git/repositories/{id}/webhook-secret",["id"],false],
  rotateIntegrationToken: ["POST","/api/incident-integrations/{id}/token",["id"],false],
  rotateLocalCertificateAuthority: ["POST","/api/tls/authority/rotate",[],true],
  rotateProcedureWebhookSecret: ["POST","/api/procedures/{id}/webhook-secret",["id"],false],
  rotateRepositorySKey: ["POST","/api/backup-repositories/{id}/keys/rotate",["id"],true],
  rotateRouteSSigningSecret: ["POST","/api/http-routes/{id}/secret",["id"],false],
  rotateSwarmConfig: ["POST","/api/swarms/{id}/configs/{object}/rotate",["id","object"],true],
  rotateSwarmSecret: ["POST","/api/swarms/{id}/secrets/{object}/rotate",["id","object"],true],
  rotateWebhookSecret: ["POST","/api/webhooks/{id}/secret",["id"],true],
  rotateWorkspaceGitWebhookSecret: ["POST","/api/workspaces/{id}/git/secret",["id"],false],
  rotateWorkspaceKey: ["POST","/api/workspaces/{id}/encryption-key",["id"],true],
  runAction: ["POST","/api/actions/{id}/run",["id"],true],
  runActionAndWaitForItsResult: ["POST","/api/actions/{id}/call",["id"],true],
  runApprovedPlan: ["POST","/api/compliance/plans/{id}/run",["id"],true],
  runBackendFromSource: ["POST","/api/apps/{id}/backends/{name}/test",["id","name"],true],
  runCommandInContainer: ["POST","/api/environments/{id}/containers/{container}/exec",["id","container"],true],
  runCommandInTerminal: ["POST","/api/terminals/{id}/execute",["id"],true],
  runContainerLifecycleAction: ["POST","/api/environments/{id}/containers/{container}/{action}",["id","container","action"],false],
  runEdgeJob: ["POST","/api/fleets/edge-jobs/{id}/run",["id"],false],
  runFlow: ["POST","/api/flows/{id}/run",["id"],true],
  runFlowAndWaitForItsResult: ["POST","/api/flows/{id}/call",["id"],true],
  runGitOpsAutomationNow: ["POST","/api/gitops/automations/{kind}/{id}/run",["kind","id"],false],
  runKubectlCommand: ["POST","/api/environments/{id}/kubernetes/kubectl",["id"],true],
  runObservabilityQueries: ["POST","/api/observe/query",[],true],
  runPackageUpdatePlan: ["POST","/api/host-update-plans/{id}/run",["id"],true],
  runPipeline: ["POST","/api/pipelines/{id}/run",["id"],true],
  runRemediationPlan: ["POST","/api/vulnerabilities/plans/{id}/runs",["id"],true],
  runReportNow: ["POST","/api/observe/reports/{id}/run",["id"],false],
  runRestoreDrill: ["POST","/api/kubernetes-protection/{plan}/drill",["plan"],true],
  runReviewedBackupRestore: ["POST","/api/backup-restores/{id}/run",["id"],true],
  runReviewedContainerOrMachineRestore: ["POST","/api/backup-recovery/plans/{id}/run",["id"],true],
  saveAppSettings: ["PUT","/api/apps/settings",[],true],
  saveAssetSIncidentSettings: ["PUT","/api/incident-assets/{asset}",["asset"],true],
  saveAuditSettings: ["PUT","/api/audit/settings",[],true],
  saveBackupSettings: ["PUT","/api/backups/settings",[],true],
  saveDraft: ["PUT","/api/actions/{id}/draft",["id"],true],
  saveExecutionSettings: ["PUT","/api/jobs/settings",[],true],
  saveFail2banSettings: ["PUT","/api/fail2ban/settings",[],true],
  saveFreezeWindow: ["PUT","/api/changes/freezes/{id}",["id"],true],
  saveGitOpsAutomation: ["PUT","/api/gitops/automations/{kind}/{id}",["kind","id"],true],
  saveGuestUpdateRules: ["PUT","/api/proxmox-updates/settings",[],true],
  saveImageUpdateSettings: ["PUT","/api/image-updates/settings",[],true],
  saveIncidentSettings: ["PUT","/api/incidents/settings",[],true],
  saveInventoryView: ["POST","/api/inventory/views",[],true],
  saveMailServer: ["PUT","/api/authentication/mail",[],true],
  saveMonitoringSettings: ["PUT","/api/monitoring/settings",[],true],
  savePackageUpdateSettings: ["PUT","/api/host-updates/settings",[],true],
  savePluginSConnection: ["PUT","/api/plugins/{id}/connection",["id"],true],
  saveQueryToYourHistory: ["POST","/api/observe/history",[],true],
  saveReleaseFeed: ["PUT","/api/versions/settings",[],true],
  saveReview: ["PUT","/api/incidents/{id}/review",["id"],true],
  saveRunbook: ["PUT","/api/runbooks/{id}",["id"],true],
  saveSearch: ["POST","/api/search/saved",[],true],
  saveSearchSettings: ["PUT","/api/search/settings",[],true],
  saveServerAlertThresholds: ["PUT","/api/monitoring/{id}/thresholds",["id"],true],
  saveServiceLogSettings: ["PUT","/api/service-logs/settings",[],true],
  saveSharedConfigurationValue: ["PUT","/api/shared-values/{name}",["name"],true],
  saveStatusPageSDesignDraft: ["PUT","/api/uptime/pages/{id}/design/draft",["id"],true],
  saveTerminalSettings: ["PUT","/api/terminals/settings",[],true],
  saveVulnerabilityPolicy: ["PUT","/api/vulnerabilities/policy",[],true],
  saveVulnerabilitySettings: ["PUT","/api/vulnerabilities/settings",[],true],
  saveWebsiteDraft: ["PUT","/api/websites/sites/{id}/draft",["id"],true],
  saveWorkspaceSDeliverySettings: ["PUT","/api/workspaces/{id}/delivery",["id"],true],
  saveWorkspaceSettings: ["PUT","/api/settings",[],true],
  saveYourNotificationSettings: ["PUT","/api/notifications/settings",[],true],
  sayWhetherActionMakesChanges: ["PUT","/api/changes/actions/{id}",["id"],true],
  scaleSwarmService: ["POST","/api/swarms/{id}/services/{service}/scale",["id","service"],true],
  scanAnotherSystemThroughPlugin: ["POST","/api/plugins/{id}/imports/{imp}",["id","imp"],true],
  scanKomodoOrPortainer: ["POST","/api/imports",[],true],
  scanNow: ["POST","/api/compliance/scans",[],true],
  scanServer: ["POST","/api/vulnerabilities/scan",[],true],
  scoreHistory: ["GET","/api/compliance/scores",[],false],
  searchEverything: ["GET","/api/search",[],false],
  searchHelmCharts: ["GET","/api/kubernetes/helm/charts",[],false],
  searchIndexStatus: ["GET","/api/search/status",[],false],
  searchLogsExecutionsAuditAndAlertHistory: ["GET","/api/search/text",[],false],
  searchResources: ["GET","/api/search/results",[],false],
  searchSoftwareInventory: ["GET","/api/vulnerabilities/software",[],false],
  searchWorkspaceContent: ["GET","/api/workspaces/search",[],false],
  sendReportToAlerters: ["POST","/api/vulnerabilities/reports/{kind}/send",["kind"],false],
  sendTelemetryReportNow: ["POST","/api/telemetry/send",[],false],
  sendTestEntry: ["POST","/api/audit/destinations/{id}/test",["id"],false],
  sendTestMessage: ["POST","/api/authentication/mail/test",[],true],
  sendTestNotification: ["POST","/api/alerters/{id}/test",["id"],false],
  sendTestPing: ["POST","/api/backup-policies/{id}/healthcheck/test",["id"],false],
  sendTestTraceAndLog: ["POST","/api/opentelemetry/test",[],false],
  setAgentRenewalGracePeriod: ["PUT","/api/agents/renew-grace",[],true],
  setAgentTrust: ["PUT","/api/agents/trust",[],true],
  setAutomaticCertificates: ["PUT","/api/tls/acme",[],true],
  setBackupRepositorySCheckSchedule: ["PUT","/api/backup-repositories/{id}/verify-schedule",["id"],true],
  setBandwidthLimit: ["PUT","/api/backup-limits",[],true],
  setCoreSUseOfValkey: ["PUT","/api/addons/valkey/core",[],true],
  setDeviceVariables: ["PUT","/api/fleets/devices/{id}/variables",["id"],true],
  setGitStackSWebhookSecret: ["POST","/api/stacks/{id}/webhook/secret",["id"],true],
  setGroupWideAccess: ["PUT","/api/fleets/groups/{id}/access",["id"],true],
  setNamespaceQuotaAndContainerDefaults: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/limits",["id","ns"],true],
  setPersonSEmailAddress: ["PUT","/api/users/{id}/email",["id"],true],
  setPluginCatalogSReadToken: ["PUT","/api/marketplace/catalogs/{id}/token",["id"],true],
  setPodSecurityLevels: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/podsecurity",["id","ns"],true],
  setPolicySHealthCheck: ["PUT","/api/backup-policies/{id}/healthcheck",["id"],true],
  setRemediationPlanSSubstitutionsAndOverride: ["PUT","/api/vulnerabilities/plans/{id}/amendment",["id"],true],
  setRepositorySReplication: ["PUT","/api/backup-repositories/{id}/replication",["id"],true],
  setScriptIsolation: ["PUT","/api/actions/isolation",[],true],
  setSecurityRestrictions: ["PUT","/api/environments/{id}/security",["id"],true],
  setServerSLogCollection: ["PUT","/api/observe/agent-logs/{environmentId}",["environmentId"],true],
  setServerSWebAddress: ["PUT","/api/environments/{id}/web-address",["id"],true],
  setUpSSHCertificatesOnServer: ["POST","/api/servers/{id}/ssh",["id"],false],
  setWhoMayUseNamespace: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/access",["id","ns"],true],
  setWorkspaceSErrorHandler: ["PUT","/api/workspaces/{id}/error-handler",["id"],true],
  shareFolderOrItem: ["POST","/api/workspaces/{id}/permissions",["id"],true],
  shareRunWithPublicLink: ["POST","/api/jobs/{id}/links",["id"],true],
  simulateRoleMappings: ["POST","/api/authentication/mappings/simulate",[],true],
  snapshotPlanSClaims: ["POST","/api/kubernetes-protection/{plan}/snapshot",["plan"],false],
  splitMergedAsset: ["POST","/api/inventory/assets/{id}/split",["id"],true],
  starOrCommentHistoryEntry: ["PUT","/api/observe/history/{id}",["id"],true],
  startMigrationFromGrafana: ["POST","/api/observe/migrations/grafana",[],true],
  startRunbookRun: ["POST","/api/runbooks/{id}/runs",["id"],true],
  startStopOrRestartContainerGroup: ["POST","/api/aci/connections/{id}/groups/{rg}/{name}/{action}",["id","rg","name","action"],false],
  stopUsingDataTables: ["DELETE","/api/workspaces/{id}/datatables",["id"],false],
  stopUsingObjectStorage: ["DELETE","/api/workspaces/{id}/storage",["id"],false],
  stopWebsitePreview: ["DELETE","/api/websites/sites/{id}/previews/{preview}",["id","preview"],false],
  suggestFieldValues: ["GET","/api/search/suggest",[],false],
  suggestRunbooks: ["GET","/api/runbooks/suggest",[],false],
  suggestValuesForAccessRules: ["GET","/api/authentication/providers/{id}/access-hints",["id"],false],
  summarizeExecutionQueue: ["GET","/api/jobs/summary",[],false],
  summarizeIdentitySecurity: ["GET","/api/authentication/security-summary",[],false],
  syncGitOpsDeployment: ["POST","/api/environments/{id}/kubernetes/gitops/{sync}/sync",["id","sync"],false],
  synchronizeBackupRepositorySCatalog: ["POST","/api/backup-repositories/{id}/sync",["id"],true],
  synchronizeEveryCatalog: ["POST","/api/backup-repositories/sync",[],false],
  takeProxmoxSnapshot: ["POST","/api/proxmox/{id}/guests/{vmid}/snapshots",["id","vmid"],true],
  testBackupRepository: ["POST","/api/backup-repositories/test",[],true],
  testBaoReference: ["POST","/api/secret-references/test",[],true],
  testConnectionResource: ["POST","/api/connection-resources/{id}/test",["id"],false],
  testContainerRegistry: ["POST","/api/registries/{id}/test",["id"],false],
  testDataSource: ["POST","/api/observe/datasources/{uid}/test",["uid"],false],
  testDockerSocketHost: ["POST","/api/uptime/docker-hosts/{id}/test",["id"],false],
  testDraft: ["POST","/api/actions/{id}/test",["id"],true],
  testFlowDefinition: ["POST","/api/flows/test",[],true],
  testIncidentRules: ["POST","/api/incident-rules/test",[],true],
  testMachineImage: ["POST","/api/backup-snapshots/{id}/machine-test",["id"],true],
  testPagingProvider: ["POST","/api/incident-providers/{id}/test",["id"],false],
  testPluginConnection: ["POST","/api/plugins/{id}/connections/{conn}/test",["id","conn"],false],
  testPluginSConnection: ["POST","/api/plugins/{id}/connection/test",["id"],false],
  testPolicy: ["POST","/api/compliance/policies/test",[],true],
  testPolicyRules: ["POST","/api/fleets/policies/test",[],true],
  testRestoringBackupSnapshot: ["POST","/api/backup-snapshots/{id}/restore-test",["id"],true],
  testRestoringContainer: ["POST","/api/backup-snapshots/{id}/container-test",["id"],true],
  testSecretBackend: ["POST","/api/secret-backends/{id}/test",["id"],true],
  trustStepCaSNewIntermediate: ["POST","/api/addons/step-ca/intermediate",[],false],
  turnOffAutomaticImageUpdates: ["DELETE","/api/image-updates/policies/{id}",["id"],false],
  turnOffICSFeed: ["DELETE","/api/oncall/schedules/{id}/ics",["id"],false],
  turnOnAutomaticImageUpdates: ["PUT","/api/image-updates/policies",[],true],
  turnOnICSFeed: ["POST","/api/oncall/schedules/{id}/ics",["id"],false],
  turnTelemetryOnOrOff: ["PUT","/api/telemetry",[],true],
  unbanAddressOnSeveralServers: ["POST","/api/fail2ban/unban",[],true],
  unbanAddressWithFail2ban: ["POST","/api/environments/{id}/fail2ban/unban",["id"],true],
  undoExclusion: ["DELETE","/api/vulnerabilities/plans/{id}/exclusions/{index}",["id","index"],false],
  uninstallCoreAddOn: ["DELETE","/api/addons/{id}/installations/{installation}",["id","installation"],false],
  uninstallHelmRelease: ["DELETE","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}",["id","ns","name"],false],
  uninstallPlugin: ["DELETE","/api/plugins/{id}",["id"],false],
  unsealOpenBao: ["POST","/api/addons/openbao/installations/{installation}/unseal",["installation"],true],
  updateAction: ["PUT","/api/actions/{id}",["id"],true],
  updateAlerter: ["PUT","/api/alerters/{id}",["id"],true],
  updateAnnotation: ["PUT","/api/observe/annotations/{id}",["id"],true],
  updateApp: ["PUT","/api/apps/{id}",["id"],true],
  updateApplicationTemplate: ["PUT","/api/templates/{id}",["id"],true],
  updateAssetSAttributes: ["PUT","/api/inventory/assets/{id}/attributes",["id"],true],
  updateAuditDestination: ["PUT","/api/audit/destinations/{id}",["id"],true],
  updateAzureConnection: ["PUT","/api/aci/connections/{id}",["id"],true],
  updateBackstageImportSettings: ["PUT","/api/inventory/backstage",[],true],
  updateBackupGate: ["PUT","/api/backup-gate",[],true],
  updateBackupPolicy: ["PUT","/api/backup-policies/{id}",["id"],true],
  updateBackupRepository: ["PUT","/api/backup-repositories/{id}",["id"],true],
  updateBackupRepositoryQueueSettings: ["PUT","/api/backup-repositories/settings",[],true],
  updateBuilder: ["PUT","/api/builders/{id}",["id"],true],
  updateCatalog: ["PUT","/api/templates/catalogs/{id}",["id"],true],
  updateCheckout: ["PUT","/api/checkouts/{id}",["id"],true],
  updateComposeStack: ["PUT","/api/stacks/{id}",["id"],true],
  updateConnectionResource: ["PUT","/api/connection-resources/{id}",["id"],true],
  updateContainerRegistry: ["PUT","/api/registries/{id}",["id"],true],
  updateCorrelation: ["PUT","/api/observe/correlations/{id}",["id"],true],
  updateDashboard: ["PUT","/api/dashboards/{id}",["id"],true],
  updateDashboardFolder: ["PUT","/api/dashboard-folders/{id}",["id"],true],
  updateDataSource: ["PUT","/api/observe/datasources/{uid}",["uid"],true],
  updateDependencySet: ["PUT","/api/action-dependency-sets/{id}",["id"],true],
  updateDependencySettings: ["PUT","/api/action-dependencies/settings",[],true],
  updateDockerSocketHost: ["PUT","/api/uptime/docker-hosts/{id}",["id"],true],
  updateEdgeJob: ["PUT","/api/fleets/edge-jobs/{id}",["id"],true],
  updateEmbedPolicy: ["PUT","/api/web-views/settings",[],true],
  updateEnvironment: ["PUT","/api/environments/{id}",["id"],true],
  updateEnvironmentGroup: ["PUT","/api/fleets/groups/{id}",["id"],true],
  updateEscalationPolicy: ["PUT","/api/escalation-policies/{id}",["id"],true],
  updateEventTrigger: ["PUT","/api/triggers/{id}",["id"],true],
  updateFindingSWorkflow: ["PUT","/api/vulnerabilities/findings/{id}/workflow",["id"],true],
  updateFleetDeployment: ["PUT","/api/fleets/deployments/{id}",["id"],true],
  updateFlow: ["PUT","/api/flows/{id}",["id"],true],
  updateFolder: ["PUT","/api/workspaces/{id}/folders/{folder}",["id","folder"],true],
  updateForkFromItsParent: ["POST","/api/workspaces/{id}/fork/update",["id"],false],
  updateGitAccount: ["PUT","/api/git/accounts/{id}",["id"],true],
  updateGitRepository: ["PUT","/api/git/repositories/{id}",["id"],true],
  updateGitWebhookTrigger: ["PUT","/api/webhooks/{id}",["id"],true],
  updateGovernancePolicy: ["PUT","/api/fleets/policies/{id}",["id"],true],
  updateGroup: ["PUT","/api/workspaces/{id}/groups/{group}",["id","group"],true],
  updateGuest: ["POST","/api/proxmox-update-plans/{id}/run",["id"],true],
  updateHTTPRoute: ["PUT","/api/http-routes/{id}",["id"],true],
  updateImageBuild: ["PUT","/api/builds/{id}",["id"],true],
  updateInboundIntegration: ["PUT","/api/incident-integrations/{id}",["id"],true],
  updateIncident: ["PUT","/api/uptime/incidents/{id}",["id"],true],
  updateIncidentRule: ["PUT","/api/incident-rules/{id}",["id"],true],
  updateInventorySettings: ["PUT","/api/inventory/settings",[],true],
  updateLibraryPanel: ["PUT","/api/dashboard-library-panels/{uid}",["uid"],true],
  updateMaintenanceWindow: ["PUT","/api/uptime/maintenance/{id}",["id"],true],
  updateObservabilitySettings: ["PUT","/api/observe/settings",[],true],
  updateOnCallSchedule: ["PUT","/api/oncall/schedules/{id}",["id"],true],
  updatePagingProvider: ["PUT","/api/incident-providers/{id}",["id"],true],
  updatePipeline: ["PUT","/api/pipelines/{id}",["id"],true],
  updateProcedure: ["PUT","/api/procedures/{id}",["id"],true],
  updateProject: ["PUT","/api/inventory/projects/{id}",["id"],true],
  updateProxmoxCluster: ["PUT","/api/proxmox/{id}",["id"],true],
  updateResourceDetails: ["PUT","/api/resources/{kind}/{id}",["kind","id"],true],
  updateResourceSync: ["PUT","/api/gitops/syncs/{id}",["id"],true],
  updateResourceType: ["PUT","/api/resource-types/{id}",["id"],true],
  updateRow: ["PUT","/api/workspaces/{id}/datatables/rows",["id"],true],
  updateRule: ["PUT","/api/observe/rules/{uid}",["uid"],true],
  updateSLO: ["PUT","/api/observe/slos/{id}",["id"],true],
  updateSSHLoginRule: ["PUT","/api/ssh-logins/{id}",["id"],true],
  updateSavedInventoryView: ["PUT","/api/inventory/views/{id}",["id"],true],
  updateSavedSearch: ["PUT","/api/search/saved/{id}",["id"],true],
  updateSchedule: ["PUT","/api/schedules/{id}",["id"],true],
  updateScheduledReport: ["PUT","/api/observe/reports/{id}",["id"],true],
  updateScrapeJob: ["PUT","/api/observe/scrape-jobs/{id}",["id"],true],
  updateSecretBackend: ["PUT","/api/secret-backends/{id}",["id"],true],
  updateServerNameAndTags: ["PUT","/api/agents/{id}",["id"],true],
  updateSilence: ["PUT","/api/observe/silences/{id}",["id"],true],
  updateStatusPage: ["PUT","/api/uptime/pages/{id}",["id"],true],
  updateStatusSettings: ["PUT","/api/uptime/settings",[],true],
  updateUptimeMonitor: ["PUT","/api/uptime/monitors/{id}",["id"],true],
  updateUptimeProxy: ["PUT","/api/uptime/proxies/{id}",["id"],true],
  updateUptimeTag: ["PUT","/api/uptime/tags/{id}",["id"],true],
  updateVantageDefaults: ["PUT","/api/uptime/vantage",[],true],
  updateWebViewBoard: ["PUT","/api/web-views/boards/{id}",["id"],true],
  updateWebsite: ["PUT","/api/websites/sites/{id}",["id"],true],
  updateWebsitePreviewSettings: ["PUT","/api/websites/preview-settings",[],true],
  updateWebsitesSettings: ["PUT","/api/websites/settings",[],true],
  updateWithFreshImagesNow: ["POST","/api/image-updates/apply",[],true],
  updateWorkerGroup: ["PUT","/api/worker-groups/{name}",["name"],true],
  updateWorkspace: ["PUT","/api/workspaces/{id}",["id"],true],
  updateYourDashboardPreferences: ["PUT","/api/dashboards/preferences",[],true],
  upgradeAgentsInPlace: ["POST","/api/versions/upgrade/agents",[],true],
  upgradeCoreInPlace: ["POST","/api/versions/upgrade/core",[],true],
  upgradeHelmRelease: ["PUT","/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}",["id","ns","name"],true],
  upgradeManagedCluster: ["POST","/api/environments/{id}/kubernetes/lifecycle/upgrade",["id"],true],
  uploadCertificate: ["PUT","/api/tls/certificate",[],true],
  uploadCodebase: ["POST","/api/action-codebases",[],true],
  uploadFile: ["PUT","/api/workspaces/{id}/storage/file",["id"],false],
  uploadPluginBundle: ["POST","/api/plugins/uploads",[],true],
  uploadStatusPageFile: ["POST","/api/uptime/pages/{id}/assets",["id"],true],
  useConfigMapOrSecretInWorkload: ["POST","/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/attach",["id","ns","kind","name"],true],
  verifyAuditChain: ["GET","/api/audit/verify",[],false],
  verifyProxmoxBackup: ["POST","/api/proxmox/{id}/backups/verify",["id"],true],
  vulnerabilityOverview: ["GET","/api/vulnerabilities",[],false],
  wakeAsynchronousServer: ["POST","/api/agents/{id}/wake",["id"],false],
  whoIsOnCall: ["GET","/api/oncall/now",[],false],
  withdrawProposal: ["POST","/api/incidents/{id}/proposals/{proposal}/withdraw",["id","proposal"],false],
  yourOnCall: ["GET","/api/me/oncall",[],false],
};
