// Types for the Marketplace and installed plugins, mirroring
// internal/pluginkit and internal/modules/plugins.

export type Field = {
  id: string;
  label: string;
  type:
    | "text"
    | "url"
    | "secret"
    | "number"
    | "select"
    | "textarea"
    | "boolean"
    | "email"
    | "agent"
    | "certificate"
    | "sharedValue"
    | "fingerprint"
    | "list"
    | "code"
    | "file";
  required?: boolean;
  hint?: string;
  placeholder?: string;
  options?: { value: string; label: string }[];
  // optionsFrom is a read handler giving a select's options.
  optionsFrom?: string;
  default?: unknown;
  // API 5: a select taking several values, searched by its optionsFrom
  // handler with fixed optionsArgs; when the field shows (field id to the
  // values it shows for); a list's item fields and bounds; a code field's
  // language; a file field's types and size.
  multiple?: boolean;
  search?: boolean;
  optionsArgs?: Record<string, unknown>;
  when?: Record<string, Scalar | Scalar[]>;
  fields?: Field[];
  // API 15: on a connection field, the write handlers whose guards a
  // change to it needs (Core asks for the name typed and may hold it for
  // an approval).
  guards?: string[];
  min?: number;
  max?: number;
  language?: string;
  accept?: string;
  maxBytes?: number;
};

type Scalar = string | number | boolean;

export type Column = {
  key: string;
  label: string;
  format?:
    | "text"
    | "mono"
    | "number"
    | "bytes"
    | "date"
    | "status"
    | "bool"
    | "list"
    | "link"
    // API 24: { value, max, text }, a bar with its words.
    | "meter";
  tones?: Record<string, "good" | "warn" | "bad" | "neutral">;
};

export type Action = {
  label: string;
  handler: string;
  fields?: Field[];
  args?: Record<string, unknown>;
  bind?: Record<string, string>;
  when?: Record<string, string>;
  confirm?: string;
  danger?: boolean;
  // API 5: field id to the row key it starts at, and what follows.
  values?: Record<string, string>;
  then?: "refresh" | "open" | "replace" | "none";
  // API 6: what the person types before a danger action runs, such as
  // "{name}" for the bound name. Core checks it.
  confirmText?: string;
};

// Series is one series of a chart: the row key holding its values.
export type Series = { key: string; label: string };

// Detail opens one row of a table (API 4): bind copies row values into
// every section's input (input name to row key).
export type Detail = {
  title?: string;
  bind: Record<string, string>;
  sections: View[];
  // API 24: the row opens as a page in place of the table, its sections
  // in tabs and the table's row actions as buttons.
  page?: boolean;
};

export type View = {
  type:
    | "table"
    | "facts"
    | "form"
    | "view"
    | "chart"
    | "console"
    | "frame"
    // API 26: when Servers are left alone, drawn by Core.
    | "quiet";
  title?: string;
  source?: string;
  args?: Record<string, unknown>;
  filters?: Field[];
  columns?: Column[];
  key?: string;
  // API 5: "server" sends the query to the source.
  search?: boolean | "server";
  toolbar?: Action[];
  actions?: Action[];
  empty?: string;
  items?: Column[];
  fields?: Field[];
  handler?: string;
  submit?: string;
  help?: string;
  // API 4: a chart (line or bar) of the rows its source returns, and a
  // table's row detail.
  chart?: "line" | "bar";
  x?: string;
  series?: Series[];
  unit?: string;
  detail?: Detail;
  // API 5: a table paged by its source; a form's starting values (a read
  // handler), danger and confirm; the capability a section requires.
  paging?: "server";
  pageSize?: number;
  values?: string;
  danger?: boolean;
  confirm?: string;
  requires?: string;
  // API 12: the declared console a console section shows.
  console?: string;
  // API 25: the connection's url field whose pages a frame shows.
  address?: string;
  // API 17: a table with rows from every connection of the plugin.
  connections?: "all";
  // API 24: a table's rows as cards, seconds between two reads while the
  // page is open, and the tab of a detail page the section is on.
  card?: { title: string; text?: string; status?: string };
  refresh?: number;
  tab?: string;
};

// eventsTab is the tab Core adds for an API 4 plugin's events. In an area of
// the plugin's own (API 25) it has a name no page of the product has.
export const eventsTab = "wmi-events";
export const ownEventsLabel = "Event Log";

/** ownPages are the sidebar's entries for a plugin's own area: its tabs, those
 * the connection offers once it has said so, and the events Core keeps. */
export function ownPages(
  m: Manifest | undefined,
  offered?: string[],
): Pick<Tab, "id" | "label" | "icon">[] {
  if (!m) return [];
  return [
    ...(m.page?.tabs ?? []).filter(
      (t) => !t.tenantsOnly && (offered ? offered.includes(t.id) : !t.requires),
    ),
    ...((m.sources?.length ?? 0) > 0
      ? [{ id: eventsTab, label: ownEventsLabel, icon: "lucide:activity" }]
      : []),
  ];
}

// Tab is one tab of a plugin's page; requires names a capability (API 5).
export type Tab = {
  id: string;
  label: string;
  sections: View[];
  requires?: string;
  // API 24: shown inside tenants only.
  tenantsOnly?: boolean;
  // API 25: lucide:<name>, beside the tab in the plugin's own area.
  icon?: string;
};

// Output is a typed value a Flow step returns or an event carries.
export type Output = {
  key: string;
  label: string;
  type: "string" | "number" | "boolean" | "object" | "list";
};

// PluginEvent is something an API 4 plugin reports happening, and Source
// where Core gets it: a polling handler or a webhook Core verifies.
export type PluginEvent = {
  id: string;
  label: string;
  fields?: Output[] | null;
  // API 5 may read the level from the event's data (levelFrom), through
  // map; level is then the fallback.
  alert?: {
    level?: "info" | "warning" | "critical";
    levelFrom?: string;
    map?: Record<string, string>;
  } | null;
};

// alertLevel describes the level of an event's alert for the review.
export const alertLevel = (a: NonNullable<PluginEvent["alert"]>) =>
  a.levelFrom ? `level from ${a.levelFrom}` : (a.level ?? "warning");
export type Source = {
  id: string;
  label?: string;
  poll?: string;
  every?: string;
  webhook?: { handler: string; verify: string; header?: string } | null;
};

// NodeOperation is a Flow node's operation (API 7) with its API 12 guards
// and its own approval.
export type NodeOperation = {
  id: string;
  title?: string;
  action?: string;
  handler?: string;
  request?: { method?: string } | null;
  right?: string;
  enabledBy?: string;
  change?: boolean;
  approval?: unknown;
};

export type Manifest = {
  id: string;
  name: string;
  version: string;
  publisher: string;
  summary: string;
  description?: string;
  category: string;
  license: string;
  homepage?: string;
  api: number;
  // area: the workspace area the plugin suggests, and keywords: other
  // words people search for (plugin API 9).
  area?: string;
  // API 25: the plugin's page as a workspace area of its own (area "own").
  ownArea?: { title: string; line: string } | null;
  keywords?: string[] | null;
  // icon (an .svg in the bundle or lucide:<name>) and Flow Builder nodes
  // (plugin API 7).
  icon?: string;
  nodes?:
    | {
        id: string;
        title: string;
        description?: string;
        trigger?: { webhook?: unknown } | null;
        operations?: NodeOperation[] | null;
      }[]
    | null;
  // Credential types (API 7) and the hosts each is sent to.
  credentials?: { id: string; hosts?: string[] | null }[] | null;
  connection: {
    fields: Field[] | null;
    test?: string;
    multiple?: boolean;
    // API 20: folders or files on a server handlers read and write.
    folders?:
      | {
          id: string;
          label: string;
          // The connection fields that say which server and where.
          server: string;
          path: string;
          extensions: string[];
          file?: boolean;
          write?: string;
          prefix?: string;
        }[]
      | null;
  };
  egress: string[] | null;
  // API 24: how tenants use the plugin; without it, it is the platform's only.
  tenancy?: { mode: "instanced" | "scoped" } | null;
  permissions?: { operations?: string[] | null } | null;
  page?: {
    title: string;
    tabs: Tab[];
    // API 5: a read handler returning { flag: boolean } per connection.
    capabilities?: string;
    // API 21: a tour of the page (docs/ONBOARDING.md).
    tour?: {
      version: number;
      steps: { target?: string; title: string; text: string }[];
    } | null;
  } | null;
  handlers: Record<
    string,
    {
      file: string;
      export: string;
      mode: "read" | "write" | "job" | "node";
      label?: string;
      timeout?: number;
      stepUp?: boolean;
      // API 11 guards: a right, a connection switch and the Change Calendar.
      right?: string;
      enabledBy?: string;
      change?: boolean;
      // API 15: the action gets the caller's own email address.
      callerEmail?: boolean;
      // API 24: the least tenant role that may call it from a tenant.
      tenantRole?: "viewer" | "operator" | "admin";
    }
  >;
  // API 3: what the plugin may use in Core, what it runs on its own and
  // the places outside its page it adds to.
  host?: string[] | null;
  schedules?: { handler: string; every: string }[] | null;
  startup?: string;
  // A hook acts for nobody unless it asks to: for the service's own
  // Authorization header, host function groups, or to act as the
  // installing administrator.
  hooks?:
    | {
        id: string;
        handler: string;
        authorization?: boolean;
        host?: string[] | null;
        actAs?: string;
      }[]
    | null;
  contributes?: Contributes | null;
  // API 4: events and their sources.
  events?: PluginEvent[] | null;
  sources?: Source[] | null;
  // API 12: live consoles Core relays; input is who may type a line.
  consoles?: PluginConsoleDecl[] | null;
};

export type PluginConsoleDecl = {
  id: string;
  label: string;
  open: string;
  right: string;
  enabledBy: string;
  // API 24: the least tenant role that may watch it inside a tenant.
  tenantRole?: "viewer" | "operator" | "admin";
  // Ports its socket may use on hosts other than the connection's own.
  ports?: number[] | null;
  input?: {
    right: string;
    enabledBy: string;
    max?: number;
    perMinute?: number;
    change?: boolean;
  };
};

export type Contributes = {
  alerts?: { type: string; label: string }[] | null;
  containerPanel?: { label: string; source: string } | null;
  identityTab?: { label: string; source: string } | null;
  /** API 28: a panel on a person's page, for administrators. */
  personPanel?: { label: string; source: string } | null;
  workIssuePanel?: { label: string; source: string } | null;
  procedureSteps?:
    { id: string; label: string; targets: string; run: string }[] | null;
  syncKinds?:
    | {
        kind: string;
        label: string;
        plan: string;
        apply: string;
        release: string;
      }[]
    | null;
  exposure?: { source: string } | null;
  /** API 12: DNS or route cutover for recovery plans. */
  cutover?: { label: string } | null;
  /** API 17: routes for Docs public sites' own host names. */
  siteRoute?: {
    label: string;
    apply: string;
    remove: string;
    purge?: string;
    protect?: boolean;
  } | null;
  /** API 22: DHCP leases and DNS records for the network inventory. */
  network?: { label: string; leases?: string; records?: string } | null;
  /** API 23: ways to rotate a provider's token. */
  secretRotators?: { id: string; label: string }[] | null;
  /** API 24: registers apps with an identity provider. */
  signOn?: { label: string } | null;
  /** API 24: tells agents about a request's customer. */
  workCustomer?: { label: string } | null;
  /** API 20: read-only tools the assistant, MCP clients and the CLI run. */
  tools?: { id: string; label: string; description: string }[] | null;
  containment?: {
    label: string;
    fields: Field[] | null;
    validate: string;
    apply: string;
    release: string;
  } | null;
  flowSteps?:
    | {
        id: string;
        label: string;
        description?: string;
        handler: string;
        inputs?: Field[] | null;
        outputs?: Output[] | null;
      }[]
    | null;
};

// hostLabels describe what each host function lets a plugin do in Core.
export const hostLabels: Record<string, string> = {
  alerts: "Raise and resolve its alerts through your Alerters",
  audit: "Write entries to the audit log",
  "backups.restore": "Read and run reviewed backup restore plans",
  containers:
    "Deploy, replace and remove containers on Servers, as the administrator using it",
  files:
    "Read, and with its own right write, files in the folders its connection names on a server",
  exposure: "Tell vulnerability priorities how workloads are reached",
  "identity.read":
    "Read people, their status, identity-provider subjects and groups",
  "identity.roles":
    "Grant and revoke viewer or operator roles (never administrator)",
  legacy: "Read its settings from an earlier WeManageIt that had it built in",
};

// folders are the server folders a plugin's connection names (API 20). Most
// plugins have none, and Core leaves the field out then; a manifest without
// a connection has none either.
export function folders(m: Manifest) {
  return (m.connection as Manifest["connection"] | undefined)?.folders ?? [];
}

// contributionLabels describe where an API 3 plugin shows up outside its
// page.
export function contributionLabels(m: Manifest) {
  const c = m.contributes;
  const out: string[] = [];
  for (const f of folders(m))
    out.push(
      `Servers › ${f.label}: reads ${f.file ? "this file" : `the ${f.extensions.join(", ")} files in this folder`}${
        f.write
          ? f.file
            ? " and replaces it in actions that need its right"
            : `, and writes files named ${f.prefix}… in actions that need its right`
          : ""
      }`,
    );
  if (!c) return out;
  if (c.containerPanel)
    out.push(`Containers › ${c.containerPanel.label} on every container`);
  if (c.workIssuePanel)
    out.push(
      `Work › ${c.workIssuePanel.label} on issues (reads issue keys, summaries, types, statuses and labels, once an administrator allows it)`,
    );
  if (c.identityTab) out.push(`Identity & access › ${c.identityTab.label}`);
  if (c.personPanel)
    out.push(
      `Identity & access › ${c.personPanel.label} on each person's page (gets their user ID when an administrator opens it)`,
    );
  for (const s of c.procedureSteps ?? [])
    out.push(`Procedures › step “${s.label}”`);
  for (const k of c.syncKinds ?? [])
    out.push(`Resource syncs › [[${k.kind}]] (${k.label})`);
  if (c.exposure) out.push("Vulnerabilities › how workloads are reached");
  if (c.containment)
    out.push(`Vulnerabilities › mitigation “${c.containment.label}”`);
  for (const a of c.alerts ?? []) out.push(`Alerts › ${a.label}`);
  for (const s of c.flowSteps ?? []) out.push(`Flows › step “${s.label}”`);
  if (c.cutover)
    out.push(
      `Recovery › DNS or route cutover “${c.cutover.label}” (records an administrator chooses in a plan)`,
    );
  if (c.siteRoute)
    out.push(
      `Docs › public sites (${c.siteRoute.label}): makes and removes the route for a site's verified host name, when an administrator chooses this connection${c.siteRoute.purge ? "; may cache the site and clear its cache" : ""}${c.siteRoute.protect ? "; may put a bot check and a rate limit in front of it" : ""}`,
    );
  if (c.network)
    out.push(
      `Network Inventory › ${c.network.label}: ${[c.network.leases && "lists DHCP leases", c.network.records && "reads and changes DNS records an administrator asks for"].filter(Boolean).join(", ")}`,
    );
  for (const r of c.secretRotators ?? [])
    out.push(
      `Secrets › rotate “${r.label}”: gets the secrets an administrator rotates this way`,
    );
  if (c.signOn)
    out.push(
      `App Catalog › single sign-on (${c.signOn.label}): makes, changes and removes the client of an app you install, when an administrator chooses this connection`,
    );
  if (c.workCustomer)
    out.push(
      `Work › customer context (${c.workCustomer.label}): gets the name, email address and organisation of a service desk's customers and a request's summary, once granted in Work Settings`,
    );
  for (const t of c.tools ?? [])
    out.push(`Assistant, MCP clients and CLI › ${t.label} (reads only)`);
  return out;
}

// eventLabels describe what an API 4 plugin's events can do: raise
// alerts and start Flows and Actions through triggers.
export function eventLabels(m: Manifest) {
  const out: string[] = [];
  for (const e of m.events ?? []) {
    out.push(`Triggers › event “${e.label}”`);
    if (e.alert) out.push(`Alerts › ${e.label} (${alertLevel(e.alert)})`);
  }
  return out;
}

// sourceLabels describe how an API 4 plugin learns of events.
export const sourceLabels = (m: Manifest) =>
  (m.sources ?? []).map((s) =>
    s.webhook
      ? `accepts webhooks at a public address per connection, which WeManageIt verifies (${s.webhook.verify})`
      : `checks for events every ${s.every}`,
  );

// HandlerRead is what one read handler last did with a connection's current
// settings; its explicit test is not one of them.
export type HandlerRead = {
  handler: string;
  okAt: string | null;
  failedAt: string | null;
  error: string;
};

// NamedConnection is one of a plugin's connections (connection.multiple).
export type NamedConnection = {
  id: string;
  name: string;
  configured: boolean;
  values: Record<string, string>;
  saved: string[];
  revision: number;
  testedAt: string | null;
  testOk: boolean | null;
  testError: string;
  testExplained?: import("../../lib/errorSummary").Explanation;
  lastReadAt?: string | null;
  reads?: HandlerRead[];
  // workspace owns the connection; absent for an instance connection.
  workspace?: string;
};

// Contribution is a place an installed plugin adds to outside its page.
export type Contribution = {
  plugin: string;
  name: string;
  kind:
    | "containerPanel"
    | "workIssuePanel"
    | "identityTab"
    | "personPanel"
    | "procedureStep"
    | "syncKind"
    | "containment"
    | "alert"
    | "flowStep"
    | "workCustomer"
    | "event";
  id?: string;
  label: string;
  fields?: Field[] | null;
  // API 4: what a Flow step returns or an event carries, and the alert
  // level an event raises.
  outputs?: Output[] | null;
  description?: string;
  level?: string;
  connections: { id: string; name: string }[];
};

// Operation is a WeManageIt API operation a plugin asks to call. Access is
// "unavailable" when this WeManageIt does not offer it to plugins.
export type Operation = {
  name: string;
  method: string;
  path: string;
  title: string;
  access: string;
};

export type Tier = "official" | "community" | "private" | "local";

export type Offer = {
  manifest: Manifest;
  digest: string;
  tier: Tier;
  source: string;
  sourceName: string;
  size: number;
  operations: Operation[] | null;
  // Why the catalog retired the plugin, such as "Built into Core", and what
  // to do instead. Core lists a retired plugin only while it is installed;
  // it can be updated and uninstalled, not installed anew.
  retired?: string;
  retiredNote?: string;
};

export type Installed = {
  id: string;
  version: string;
  tier: Tier;
  source: string;
  sourceName: string;
  manifest: Manifest;
  digest: string;
  sha256: string;
  installedBy: string;
  installedAt: string;
  updatedAt: string;
  configured: boolean;
  values: Record<string, string>;
  saved: string[];
  testedAt: string | null;
  testOk: boolean | null;
  testError: string;
  testExplained?: import("../../lib/errorSummary").Explanation;
  lastReadAt?: string | null;
  reads?: HandlerRead[];
  revision: number;
  operations: Operation[] | null;
  // Where the page is listed besides Integrations: area (areaChosen, an
  // administrator's choice, else suggestedArea, the manifest's).
  area?: string;
  areaChosen?: string;
  suggestedArea?: string;
};

export type Catalog = {
  id: string;
  name: string;
  url: string;
  publicKey: string;
  tier: Tier;
  official: boolean;
  tokenSaved: boolean;
  tokenType: string;
  fetchedAt: string | null;
  error: string;
  plugins: number;
};

export type Market = {
  offers: Offer[];
  installed: Installed[];
  catalogs: Catalog[];
  notes: string[];
  // categories are the shelves, in the rail's order.
  categories: Category[];
};

export type Upload = {
  id: string;
  source: string;
  manifest: Manifest;
  digest: string;
  sha256: string;
  size: number;
  operations: Operation[] | null;
};

export type Job = { id: string; state: string; output?: string; label: string };

// FileOut is a file a handler returned (API 4), as Core checked it.
export type FileOut = {
  name: string;
  type: string;
  base64: string;
  size: number;
};

// SourceState is an event source for one connection (API 4).
export type SourceState = {
  source: string;
  label: string;
  kind: "poll" | "webhook";
  every?: string;
  verify?: string;
  header?: string;
  connection: string;
  connectionName: string;
  url?: string;
  secretSet: boolean;
  lastAt: string | null;
  ok: boolean | null;
  error: string;
  events: number;
  lastEventAt: string | null;
  rejected: number;
  lastRejectedAt: string | null;
};

// RecordedEvent is an event a source reported, with what Core did.
export type RecordedEvent = {
  id: string;
  connection: string;
  connectionName: string;
  source: string;
  type: string;
  label: string;
  key: string;
  title: string;
  resolve: boolean;
  data: unknown;
  outcome: string;
  at: string;
};

// Category is a Marketplace shelf as Core lists it with the Marketplace
// (pluginkit.CategoryList): Core is the one source of ids, labels,
// definitions and rail headings.
export type Category = {
  id: string;
  label: string;
  definition: string;
  // group is the rail's heading; "" for Other.
  group: string;
  deprecated?: boolean;
  replacement?: string;
};

// shelfOf is the category a plugin is listed under: a deprecated one's
// replacement (access is shown as identity), and other for one Core does
// not list.
export function shelfOf(category: string, list: Category[]) {
  const c = list.find((x) => x.id === category);
  if (!c) return "other";
  return c.deprecated && c.replacement ? c.replacement : c.id;
}

export const tiers: { id: Tier; label: string; detail: string }[] = [
  {
    id: "official",
    label: "Official",
    detail:
      "Published and signed by the WeManageIt project in its official catalog.",
  },
  {
    id: "private",
    label: "Private catalog",
    detail: "From a signed catalog your organization runs.",
  },
  {
    id: "community",
    label: "Community",
    detail:
      "From a signed catalog you added; not reviewed by the WeManageIt project.",
  },
  {
    id: "local",
    label: "Uploaded",
    detail: "Installed from a bundle file an administrator uploaded.",
  },
];

export const tierLabel = (t: Tier) => tiers.find((x) => x.id === t)?.label ?? t;
export const categoryLabel = (c: string, list: Category[]) =>
  list.find((x) => x.id === shelfOf(c, list))?.label ?? "Other";

export const writes = (m: Manifest) =>
  Object.values(m.handlers).filter((h) => h.mode !== "read").length;

// lands names where a plugin shows up in WeManageIt.
export const lands = (m: Manifest) =>
  m.ownArea
    ? `Products › ${m.ownArea.title}`
    : m.page
      ? `Integrations › ${m.page.title}`
      : "Flow Nodes Only";

// adds summarizes what a plugin contributes.
export function adds(m: Manifest) {
  const parts: string[] = [];
  if (m.page)
    parts.push(
      `${m.page.tabs.length} tab${m.page.tabs.length === 1 ? "" : "s"}`,
    );
  const w = writes(m);
  if (w) parts.push(`${w} action${w === 1 ? "" : "s"}`);
  const c = contributionLabels(m).length;
  if (c) parts.push(`${c} place${c === 1 ? "" : "s"} outside its page`);
  return parts;
}

// reaches describes the hosts a plugin's handlers may reach, noting those
// reached through a server's agent.
/** tenantUse says in words how tenants use a plugin (API 24). */
export function tenantUse(m: Manifest) {
  if (m.api < 24 || !m.tenancy) return "";
  const names = Object.entries(m.handlers)
    .filter(([, h]) => h.tenantRole && h.mode !== "read")
    .map(([name, h]) => h.label ?? name);
  return (
    (m.tenancy.mode === "scoped"
      ? "Tenants you turn it on for see the parts of your connection you give them."
      : "Tenants you turn it on for keep connections of their own.") +
    (names.length > 0 ? ` They may run ${names.join(", ")}.` : "")
  );
}

/** frames are the connection's address fields whose pages the plugin's page
 * shows in a frame (API 25), as pluginkit Frames lists them. */
export function frames(m: Manifest): string[] {
  const out = new Set<string>();
  const walk = (list: View[]) => {
    for (const v of list) {
      if (v.type === "frame" && v.address) out.add(v.address);
      if (v.detail) walk(v.detail.sections);
    }
  };
  if (m.api >= 25) for (const t of m.page?.tabs ?? []) walk(t.sections);
  return [...out];
}

export function reaches(
  m: Manifest,
  values?: Record<string, string>,
): string[] {
  const fields = m.connection.fields ?? [];
  const label = (id: string) => fields.find((x) => x.id === id)?.label ?? id;
  return (m.egress ?? []).map((e) => {
    const [route, via] = e.split(" via ");
    // API 4: "{url} pin {field}" trusts only the certificate pinned there;
    // with "via {server}" too, a connection sets one of the two.
    const [target, pin] = route.split(" pin ");
    if (pin) {
      const [host] = reaches({ ...m, egress: [target] }, values);
      const pinned = `trusting only the certificate whose fingerprint is set as ${label(pin.slice(1, -1))}`;
      return via
        ? `${host}, ${pinned}, or through the Server chosen as ${label(via.slice(1, -1))}`
        : `${host}, ${pinned}`;
    }
    let host = target;
    if (target.startsWith("{")) {
      const id = target.slice(1, -1);
      host = `the ${label(id)} you enter in setup`;
      const v = values?.[id];
      if (v) {
        try {
          host = new URL(v).host;
        } catch {
          /* keep the description */
        }
      }
    }
    if (!via) return host;
    return `${host}, through the Server chosen as ${label(via.slice(1, -1))}`;
  });
}

// relays says whether a plugin may reach hosts through an agent.
export const relays = (m: Manifest) =>
  (m.egress ?? []).some((e) => e.includes(" via "));

// monogram is a plugin's tile until catalogs carry icons.
export function monogram(name: string) {
  const words = name.split(/\s+/).filter(Boolean);
  return (
    words.length > 1 ? words[0][0] + words[1][0] : name.slice(0, 2)
  ).toUpperCase();
}

export function compareVersions(a: string, b: string) {
  const pa = a.split(".").map(Number),
    pb = b.split(".").map(Number);
  for (let i = 0; i < 3; i++) {
    if ((pa[i] ?? 0) !== (pb[i] ?? 0))
      return (pa[i] ?? 0) < (pb[i] ?? 0) ? -1 : 1;
  }
  return 0;
}

// retiredLabel marks a plugin its catalog retired ("Retired: Built into
// Core"), or is empty while it is offered.
export const retiredLabel = (offer?: Pick<Offer, "retired"> | null) =>
  offer?.retired ? `Retired: ${offer.retired}` : "";

// canInstall says whether a plugin can be installed or updated from its
// offer: a retired plugin only when it is already installed.
export const canInstall = (
  offer: Pick<Offer, "retired"> | undefined,
  installed: boolean,
) => !!offer && (!offer.retired || installed);

// pluginsChanged tells the shell to reload installed plugins' pages.
export const pluginsChanged = () =>
  window.dispatchEvent(new Event("wmi-plugins-changed"));

// RailGroup is a heading of the Marketplace rail with its categories that
// have plugins, each with its count.
export type RailGroup = {
  heading: string;
  items: { category: Category; count: number }[];
};

// railGroups lists the categories with plugins under their headings, in
// Core's order; Other comes last under no heading, only when it has
// plugins. Deprecated categories are counted under their replacement.
export function railGroups(
  categories: string[],
  list: Category[],
): RailGroup[] {
  const counts = new Map<string, number>();
  for (const c of categories) {
    const s = shelfOf(c, list);
    counts.set(s, (counts.get(s) ?? 0) + 1);
  }
  const out: RailGroup[] = [];
  for (const c of list) {
    const count = counts.get(c.id) ?? 0;
    if (c.deprecated || !count || c.id === "other") continue;
    let g = out.find((x) => x.heading === c.group);
    if (!g) out.push((g = { heading: c.group, items: [] }));
    g.items.push({ category: c, count });
  }
  const other = list.find((c) => c.id === "other"),
    rest = counts.get("other") ?? 0;
  if (other && rest)
    out.push({ heading: "", items: [{ category: other, count: rest }] });
  return out;
}

// kindOf says what a plugin adds where people look: a page of its own, or
// only Flow Builder nodes (plugin API 7); neither for one that only runs
// handlers.
export const kindOf = (m: Manifest): "page" | "nodes" | "" =>
  m.page ? "page" : (m.nodes?.length ?? 0) > 0 ? "nodes" : "";
