import { nodeGrants, nodeUnguarded } from "./nodegrants";
import { folders, frames, type Manifest } from "./types";
// grants lists what a plugin may do, one key each, as Core does
// (pluginkit.Manifest.Grants): an update that adds one is installed only
// with the administrator's consent, which installing sends.
export function grants(m: Manifest) {
  const out: string[] = [];
  for (const o of m.permissions?.operations ?? []) out.push(`operation:${o}`);
  for (const h of m.host ?? []) out.push(`host:${h}`);
  for (const e of m.egress ?? []) out.push(`egress:${e}`);
  for (const h of m.hooks ?? []) {
    out.push(`hook:${h.id}`);
    if (h.authorization) out.push(`hook:${h.id}:authorization`);
    for (const g of h.host ?? []) out.push(`hook:${h.id}:host:${g}`);
    if (h.actAs) out.push(`hook:${h.id}:actAs:${h.actAs}`);
  }
  // API 6 (pluginkit grants6 and grantsCore).
  const six = m as Omit<Manifest, "connection"> & {
    connection?: Manifest["connection"] & {
      auth?: { host: string; type: string; path?: string }[];
      scopes?: unknown;
      share?: { kind: string; fields: Record<string, string> };
    };
    contributes?: {
      assets?: unknown;
      costs?: unknown;
      provisioners?: { id: string }[];
      imports?: { id: string }[];
      complianceFacts?: { family: string }[];
      complianceChecks?: unknown[];
    };
  };
  for (const a of six.connection?.auth ?? [])
    out.push(`auth:${a.host}${a.path ?? ""}:${a.type}`);
  if (six.connection?.scopes) out.push("scopes");
  for (const [name, h] of Object.entries(m.handlers))
    if ((h as { approval?: unknown }).approval) out.push(`approval:${name}`);
  const c = six.contributes;
  if (c?.assets) out.push("assets");
  if (c?.costs) out.push("costs");
  for (const p of c?.provisioners ?? []) out.push(`provisioner:${p.id}`);
  for (const x of c?.imports ?? []) out.push(`import:${x.id}`);
  const share = six.connection?.share;
  if (share)
    for (const [target, source] of Object.entries(share.fields))
      out.push(`share:${share.kind}:${target}=${source}`);
  for (const f of c?.complianceFacts ?? []) out.push(`compliance:${f.family}`);
  if ((c?.complianceChecks ?? []).length > 0) out.push("compliance:checks");
  out.push(...unguarded(m));
  // API 7 (pluginkit grants7): credential types and Flow node changes.
  out.push(...nodeGrants(m));
  // API 12 (pluginkit grants12): a console reaches the connection's own
  // address, or a host its plugin names on a port it declares; a Flow
  // operation names the guards it goes without.
  if (m.api >= 12)
    for (const c of m.consoles ?? []) {
      out.push(`console:${c.id}`);
      for (const p of c.ports ?? []) out.push(`console:${c.id}:port:${p}`);
    }
  out.push(...nodeUnguarded(m));
  // API 14 (pluginkit grants14): publishing through the plugin and
  // reporting a mesh to Network Paths.
  const later = m as Manifest & {
    contributes?: {
      publish?: unknown;
      mesh?: unknown;
      workFieldTypes?: { id: string }[];
      workCardBadges?: unknown;
      workGadgets?: { id: string }[];
      workRequestForms?: { id: string }[];
      flowTemplates?: { id: string }[];
      siteRoute?: unknown;
      network?: { leases?: string; apply?: string };
      secretRotators?: { id: string }[];
      signOn?: unknown;
      workCustomer?: unknown;
      tools?: { id: string }[];
    };
  };
  const lc = later.contributes;
  if (m.api >= 14 && lc?.publish) out.push("publish");
  if (m.api >= 14 && lc?.mesh) out.push("mesh");
  // API 16 (pluginkit grants16): each Work place the plugin adds.
  if (m.api >= 16) {
    for (const f of lc?.workFieldTypes ?? [])
      out.push(`work-field-type:${f.id}`);
    if (lc?.workCardBadges) out.push("work-card-badges");
    for (const g of lc?.workGadgets ?? []) out.push(`work-gadget:${g.id}`);
    for (const f of lc?.workRequestForms ?? [])
      out.push(`work-request-form:${f.id}`);
  }
  // API 17 (pluginkit grants17): each Flow template the plugin ships, and
  // sending public sites' host names to WeManageIt.
  if (m.api >= 17) {
    for (const t of lc?.flowTemplates ?? []) out.push(`flow-template:${t.id}`);
    if (lc?.siteRoute) out.push("site-route");
  }
  // API 22 (pluginkit grants22): DHCP leases and DNS records for the network
  // inventory.
  if (m.api >= 22) {
    if (lc?.network?.leases) out.push("network:leases");
    if (lc?.network?.apply) out.push("network:dns");
  }
  // API 23 (pluginkit grants23): each way to rotate a secret, which gets it.
  if (m.api >= 23)
    for (const r of lc?.secretRotators ?? [])
      out.push(`secret-rotator:${r.id}`);
  // API 24 (pluginkit grants24): registering apps with the identity provider,
  // and reading who a service desk's customers are.
  if (m.api >= 24 && lc?.signOn) out.push("sign-on");
  if (m.api >= 24 && lc?.workCustomer) out.push("work-customer");
  // API 25 (pluginkit grants25): showing pages of the service in a frame.
  for (const f of frames(m)) out.push(`frame:${f}`);
  // API 26 (pluginkit grants26): it may propose quiet times.
  if (
    m.api >= 26 &&
    (c as { quietTimes?: { source?: string } } | undefined)?.quietTimes?.source
  )
    out.push("quiet-times");
  // API 28 (pluginkit grants28): a panel on each person's page.
  if (m.api >= 28 && c?.personPanel) out.push("person-panel");
  // API 24 (pluginkit tenancyGrants): the plugin, and each handler, a tenant reaches.
  if (m.api >= 24 && m.tenancy) {
    out.push(`tenants:${m.tenancy.mode}`);
    for (const [name, h] of Object.entries(m.handlers))
      if (h.tenantRole) out.push(`tenants:${name}:${h.tenantRole}`);
    for (const c of m.consoles ?? [])
      if (c.tenantRole) out.push(`tenants:console:${c.id}:${c.tenantRole}`);
  }
  // API 20 (pluginkit folderGrants, toolGrants): each folder on a server,
  // writing it, and each tool the assistant and other clients may run.
  if (m.api >= 20) {
    for (const f of folders(m)) {
      const names = [...new Set(f.extensions)].sort().join("+");
      out.push(
        `folder:${f.id}:${f.file ? "file" : "folder"} at=${f.server}/${f.path} names=${names}`,
      );
      if (f.write)
        out.push(
          `folder:${f.id}:write right=${f.write} prefix=${f.prefix ?? ""}`,
        );
    }
    // The defaults a new connection may keep without a guarded field's
    // guards (pluginkit defaultGrants).
    for (const f of six.connection?.fields ?? []) {
      if (!f.guards?.length || f.default === undefined || f.default === null)
        continue;
      const v = String(f.default).trim();
      if (v) out.push(`guarded-default:${f.id}=${v}`);
    }
    for (const t of lc?.tools ?? []) out.push(`tool:${t.id}`);
  }
  // API 15 (pluginkit grants15): each action given the caller's email.
  for (const name of callerEmailHandlers(m)) out.push(`caller-email:${name}`);
  return out.sort();
}

// unguarded names the guards each action of an API 11 plugin goes
// without, as Core does (pluginkit grants11), so an update that drops one
// needs consent.
export function unguarded(m: Manifest) {
  const out: string[] = [];
  if (m.api < 11) return out;
  for (const [name, h] of Object.entries(m.handlers)) {
    if (h.mode !== "write" && h.mode !== "job") continue;
    if (!h.right) out.push(`unguarded:${name}:right`);
    if (!h.enabledBy) out.push(`unguarded:${name}:switch`);
    if (!h.change) out.push(`unguarded:${name}:change`);
  }
  return out;
}

// callerEmailHandlers names the actions that get the email address of the
// person running them (API 15, callerEmail), sorted.
export function callerEmailHandlers(m: Manifest) {
  if (m.api < 15) return [];
  return Object.entries(m.handlers)
    .filter(([, h]) => h.callerEmail)
    .map(([name]) => name)
    .sort();
}
