// Fixture Mesh: an example plugin API 5 integration. Its "service" is the
// plugin's own storage, so it runs offline in Core's tests, the browser
// suite and previews. A real integration (such as NetBird) keeps these
// handler shapes and calls its service instead.

type Peer = {
  id: string;
  name: string;
  ip: string;
  groups: string[];
  status: string;
  ssh: boolean;
  sshUsers: string;
  expiry: string;
  approved: boolean;
};
type Rule = {
  sources: string[];
  destinations: string[];
  protocol: string;
  ports?: string;
};
type Policy = { name: string; rules: Rule[] };
type Resource = { id: string; name: string; kind: string; address: string };
type Key = {
  id: string;
  name: string;
  groups: string[];
  ephemeral: boolean;
  uses: number;
};
type Mesh = {
  peers: Peer[];
  policies: Policy[];
  resources: Resource[];
  keys: Key[];
  groups: string[];
  idps: string[];
  seq: number;
};
type Store = {
  get(key: string): Promise<{ value: unknown; version: number } | null>;
  put(
    key: string,
    value: unknown,
    o?: { version?: number },
  ): Promise<{ version: number }>;
};
type Ctx = { connection: Record<string, unknown>; store: Store };
type FileInput = { name: string; type: string; size: number; base64: string };

const empty = (): Mesh => ({
  peers: [],
  policies: [],
  resources: [],
  keys: [],
  groups: [],
  idps: [],
  seq: 0,
});

async function load(ctx: Ctx): Promise<{ mesh: Mesh; version: number }> {
  const item = await ctx.store.get("mesh");
  return item
    ? { mesh: item.value as Mesh, version: item.version }
    : { mesh: empty(), version: 0 };
}

async function change<T>(ctx: Ctx, fn: (m: Mesh) => T): Promise<T> {
  for (let i = 0; ; i++) {
    const { mesh, version } = await load(ctx);
    const out = fn(mesh);
    try {
      await ctx.store.put("mesh", mesh, { version });
      return out;
    } catch (e) {
      if (i > 4) throw e;
    }
  }
}

const findPeer = (m: Mesh, id: string) => {
  const p = m.peers.find((x) => x.id === id);
  if (!p) throw new Error("There is no peer " + id);
  return p;
};
const knownGroups = (m: Mesh, list: unknown) => {
  if (!Array.isArray(list) || !list.every((g) => typeof g === "string"))
    throw new Error("Groups must be a list");
  for (const g of list)
    if (!m.groups.includes(g)) throw new Error("There is no group " + g);
  return list as string[];
};

export const status = async (_: unknown, ctx: Ctx) => ({
  ok: true,
  instance: ctx.connection.instance,
});

// capabilities says what the connected edition offers: traffic events on
// Cloud, identity providers when self-hosted.
export const capabilities = (_: unknown, ctx: Ctx) => ({
  cloud: ctx.connection.edition === "cloud",
});

// seed loads 25 peers, so the table has three pages, and 30 groups, so the
// group picker searches.
export async function seed(_: unknown, ctx: Ctx) {
  await change(ctx, (m) => {
    Object.assign(m, empty());
    m.groups = ["all", "servers", "staff", "ops"];
    for (let i = 1; i <= 26; i++)
      m.groups.push("team-" + String(i).padStart(2, "0"));
    for (let i = 1; i <= 25; i++) {
      const n = String(i).padStart(2, "0");
      m.peers.push({
        id: "p" + i,
        name: "web-" + n,
        ip: "100.64.0." + i,
        groups: i % 2 ? ["all", "servers"] : ["all", "staff"],
        status: i === 7 ? "Login expired" : i % 3 ? "Connected" : "Offline",
        ssh: i === 1,
        sshUsers: i === 1 ? "root" : "",
        expiry: "7d",
        approved: i !== 3,
      });
    }
    m.policies = [
      {
        name: "Default",
        rules: [{ sources: ["all"], destinations: ["all"], protocol: "all" }],
      },
    ];
    m.seq = 25;
  });
  return { message: "Loaded demo data for " + ctx.connection.instance };
}

// groupOptions searches the groups: optionsFrom with search sends query.
export async function groupOptions(args: { query?: string }, ctx: Ctx) {
  const { mesh } = await load(ctx);
  const q = (args.query ?? "").toLowerCase();
  return mesh.groups
    .filter((g) => g.includes(q))
    .slice(0, 20)
    .map((g) => ({ value: g, label: g }));
}

const peerRow = (p: Peer) => ({
  ...p,
  dashboard: `https://mesh.example/peers/${p.id}`,
});

// peers is paged and searched by the "service": page and pageSize in,
// rows and total out.
export async function peers(
  args: { page?: number; pageSize?: number; query?: string },
  ctx: Ctx,
) {
  const { mesh } = await load(ctx);
  const q = (args.query ?? "").toLowerCase();
  const all = mesh.peers.filter(
    (p) => !q || p.name.includes(q) || p.ip.includes(q),
  );
  const size = args.pageSize ?? 50,
    page = args.page ?? 1;
  return {
    rows: all.slice((page - 1) * size, page * size).map(peerRow),
    total: all.length,
  };
}

export async function peer(args: { peerId: string }, ctx: Ctx) {
  const { mesh } = await load(ctx);
  return peerRow(findPeer(mesh, args.peerId));
}

// editPeer gets groups as a list, and sshUsers only while ssh is on.
export async function editPeer(
  args: {
    peerId: string;
    name: string;
    groups: string[];
    ssh: boolean;
    sshUsers?: string;
  },
  ctx: Ctx,
) {
  return await change(ctx, (m) => {
    const p = findPeer(m, args.peerId);
    if ("sshUsers" in args && !args.ssh)
      throw new Error("SSH users are only sent with SSH on");
    p.name = args.name;
    p.groups = knownGroups(m, args.groups);
    p.ssh = args.ssh;
    p.sshUsers = args.ssh ? (args.sshUsers ?? "") : "";
    return { message: `Changed ${p.name}: ${p.groups.join(", ")}` };
  });
}

export async function deletePeer(args: { peerId: string }, ctx: Ctx) {
  return await change(ctx, (m) => {
    const p = findPeer(m, args.peerId);
    m.peers = m.peers.filter((x) => x !== p);
    return { message: "Deleted " + p.name };
  });
}

// peerSettings starts the detail's Login form (a form's values).
export async function peerSettings(args: { peerId: string }, ctx: Ctx) {
  const { mesh } = await load(ctx);
  const p = findPeer(mesh, args.peerId);
  return { expiry: p.expiry, approved: p.approved };
}

export async function savePeerSettings(
  args: { peerId: string; expiry: string; approved: boolean },
  ctx: Ctx,
) {
  return await change(ctx, (m) => {
    const p = findPeer(m, args.peerId);
    p.expiry = args.expiry;
    p.approved = args.approved;
    return { message: `Saved ${p.name}: expires ${p.expiry}` };
  });
}

const describe = (r: Rule) =>
  `${r.sources.join("+")} → ${r.destinations.join("+")} ${r.protocol}${r.ports ? " " + r.ports : ""}`;

export async function policies(_: unknown, ctx: Ctx) {
  const { mesh } = await load(ctx);
  return mesh.policies.map((p) => ({
    name: p.name,
    rules: p.rules.length,
    summary: p.rules.map(describe).join("; "),
  }));
}

// createPolicy gets its rules as a list of objects; ports only for TCP
// and UDP, as their when says.
export async function createPolicy(
  args: { name: string; rules: Rule[] },
  ctx: Ctx,
) {
  return await change(ctx, (m) => {
    if (!Array.isArray(args.rules) || args.rules.length === 0)
      throw new Error("A policy needs a rule");
    for (const r of args.rules) {
      knownGroups(m, r.sources);
      knownGroups(m, r.destinations);
      if ((r.protocol === "tcp" || r.protocol === "udp") !== "ports" in r)
        throw new Error("Ports go with TCP and UDP only");
    }
    m.policies.push({ name: args.name, rules: args.rules });
    return {
      message: `Created ${args.name} with ${args.rules.length} rule${args.rules.length === 1 ? "" : "s"}`,
    };
  });
}

// importPolicy reads a small YAML document from a code field: "name: x"
// and "- from to protocol" rule lines.
export async function importPolicy(args: { document: string }, ctx: Ctx) {
  const name = /^name:\s*(.+)$/m.exec(args.document)?.[1]?.trim();
  if (!name) throw new Error("The policy needs a name: line");
  const rules = [
    ...args.document.matchAll(/^\s*-\s*(\S+)\s+(\S+)\s+(\S+)\s*$/gm),
  ].map((x) => ({ sources: [x[1]], destinations: [x[2]], protocol: x[3] }));
  return await change(ctx, (m) => {
    m.policies.push({ name, rules });
    return { message: `Imported ${name}` };
  });
}

export async function resources(_: unknown, ctx: Ctx) {
  return (await load(ctx)).mesh.resources;
}

// resourceForm is the typed New flow's second step: the form for the kind
// chosen, as blocks the toolbar action opens.
export function resourceForm(args: { kind: string }) {
  const address: Record<
    string,
    {
      id: string;
      label: string;
      type: string;
      required: boolean;
      placeholder: string;
    }
  > = {
    host: {
      id: "address",
      label: "IP address",
      type: "text",
      required: true,
      placeholder: "10.0.0.5",
    },
    subnet: {
      id: "address",
      label: "Subnet",
      type: "text",
      required: true,
      placeholder: "10.0.0.0/24",
    },
    domain: {
      id: "address",
      label: "Domain",
      type: "text",
      required: true,
      placeholder: "*.internal.example",
    },
  };
  if (!address[args.kind]) throw new Error("Unknown kind " + args.kind);
  return {
    title: `New ${args.kind} resource`,
    blocks: [
      {
        type: "form",
        handler: "createResource",
        args: { kind: args.kind },
        submit: "Create resource",
        fields: [
          { id: "name", label: "Name", type: "text", required: true },
          address[args.kind],
        ],
      },
    ],
  };
}

export async function createResource(
  args: { kind: string; name: string; address: string },
  ctx: Ctx,
) {
  return await change(ctx, (m) => {
    m.seq++;
    m.resources.push({
      id: "r" + m.seq,
      name: args.name,
      kind: args.kind,
      address: args.address,
    });
    return { message: "Created " + args.name };
  });
}

export async function keys(_: unknown, ctx: Ctx) {
  return (await load(ctx)).mesh.keys;
}

// createKey shows the new key once: a secret result.
export async function createKey(
  args: { name: string; groups: string[]; ephemeral: boolean },
  ctx: Ctx,
) {
  const value = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, "0"),
  )
    .join("")
    .toUpperCase();
  return await change(ctx, (m) => {
    m.seq++;
    m.keys.push({
      id: "k" + m.seq,
      name: args.name,
      groups: knownGroups(m, args.groups),
      ephemeral: args.ephemeral,
      uses: 0,
    });
    return {
      message: "Created " + args.name,
      secret: { label: "Setup key for " + args.name, value },
    };
  });
}

export async function keyUsage(args: { keyId: string }, ctx: Ctx) {
  const { mesh } = await load(ctx);
  const k = mesh.keys.find((x) => x.id === args.keyId);
  if (!k) throw new Error("There is no key " + args.keyId);
  return {
    title: "Usage: " + k.name,
    blocks: [
      {
        type: "facts",
        items: [
          { label: "Uses", value: k.uses, format: "number" },
          { label: "Ephemeral", value: k.ephemeral, format: "bool" },
        ],
      },
      {
        type: "text",
        text: `Peers that join with ${k.name} are added to ${k.groups.join(", ") || "no groups"}.`,
      },
    ],
  };
}

// exportKeys returns text, shown with Copy and Download.
export async function exportKeys(_: unknown, ctx: Ctx) {
  const { mesh } = await load(ctx);
  return {
    text: [
      "name,groups,uses",
      ...mesh.keys.map((k) => `${k.name},${k.groups.join(" ")},${k.uses}`),
    ].join("\n"),
  };
}

// traffic is paged by cursor: rows and next out, cursor in.
export function traffic(args: { cursor?: string; pageSize?: number }) {
  const start = Number(args.cursor ?? 0),
    size = args.pageSize ?? 10,
    total = 23;
  const rows = [];
  for (let i = start; i < Math.min(start + size, total); i++)
    rows.push({
      id: "ev-" + String(i + 1).padStart(3, "0"),
      peer: "web-0" + ((i % 9) + 1),
      bytes: 1024 * (i + 1),
    });
  return start + size < total ? { rows, next: String(start + size) } : { rows };
}

// importIdp gets the chosen file as { name, type, size, base64 }.
export async function importIdp(
  args: { name: string; metadata: FileInput },
  ctx: Ctx,
) {
  const xml = atob(args.metadata.base64);
  if (!xml.includes("EntityDescriptor"))
    throw new Error(args.metadata.name + " is not SAML metadata");
  return await change(ctx, (m) => {
    m.idps.push(args.name);
    return {
      message: `Imported ${args.name} from ${args.metadata.name} (${args.metadata.size} bytes)`,
    };
  });
}

export async function deleteAccount(args: { domain: string }, ctx: Ctx) {
  if (args.domain !== `${ctx.connection.instance}.example`)
    throw new Error("Type the account's domain to delete it");
  await change(ctx, (m) => Object.assign(m, empty()));
  return { message: "Deleted the account" };
}

// pollNotifications reports notifications whose severity sets the alert
// level (alert.levelFrom).
export function pollNotifications(args: { cursor?: number }) {
  if (args.cursor) return { events: [], cursor: args.cursor };
  return {
    events: [
      {
        type: "notification",
        id: "n1",
        key: "n1",
        title: "Relay down",
        data: { severity: "alert", text: "The relay stopped" },
      },
      {
        type: "notification",
        id: "n2",
        key: "n2",
        title: "Version behind",
        data: { severity: "warn", text: "Update the management service" },
      },
      {
        type: "notification",
        id: "n3",
        key: "n3",
        title: "Peer joined",
        data: { severity: "notice", text: "web-26 joined" },
      },
      {
        type: "notification",
        id: "n4",
        key: "n4",
        title: "Unknown severity",
        data: { severity: "odd", text: "Uses the fallback" },
      },
    ],
    cursor: 1,
  };
}

// addToGroups is a Flow step: groups arrive as a list and routes as a list
// of objects, both checked by Core.
export async function addToGroups(
  args: {
    peerId: string;
    groups: string[];
    routes?: { network: string; metric: number }[];
  },
  ctx: Ctx,
) {
  return await change(ctx, (m) => {
    const p = findPeer(m, args.peerId);
    for (const g of knownGroups(m, args.groups))
      if (!p.groups.includes(g)) p.groups.push(g);
    return {
      peerId: p.id,
      groups: p.groups,
      routes: (args.routes ?? []).length,
    };
  });
}
