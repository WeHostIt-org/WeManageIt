// AI clients (docs/MCP.md): AI keys, OAuth clients a person approved, the
// tools a client would get, and the setup each kind of client needs. Pure
// helpers, unit tested in access.test.ts.

export type Tier = "read" | "propose" | "act";
export const tiers: Tier[] = ["read", "propose", "act"];

export interface AccessSettings {
  oauthEnabled: boolean;
  registration: boolean;
  metadataClients: boolean;
  accessMinutes: number;
  grantDays: number;
  keyMaxDays: number;
  clientRate: number;
  userRate: number;
  maxResults: number;
  version: number;
  updatedBy?: string;
}

interface Scoped {
  id: string;
  userId: string;
  username?: string;
  client: string;
  tier: Tier;
  workspaces: string[];
  domains: string[];
  /** With workspaces set: whether the tools outside workspaces are allowed. */
  otherAreas: boolean;
  expiresAt: string;
  createdAt: string;
  lastUsedAt: string | null;
  lastIp: string;
  state: "active" | "expired" | "revoked";
  revokedBy?: string;
  revokeReason?: string;
}
export interface AccessKey extends Scoped {
  name: string;
  hint: string;
  ipAllow: string[];
  lastClient: string;
}
export interface Grant extends Scoped {
  clientId: string;
  clientKind: "registered" | "metadata";
  /** The client chose its own name: no one checked it. */
  clientNamed: boolean;
}
/** A registered or metadata OAuth client (administrators). */
export interface OAuthClient {
  id: string;
  kind: "registered" | "metadata";
  name: string;
  uri: string;
  redirectUris: string[];
  createdAt: string;
  lastUsedAt: string | null;
  grants: number;
}
export interface AccessView {
  keys: AccessKey[];
  grants: Grant[];
  clients: OAuthClient[];
  /** The caller lacks Use AI or Connect AI Clients: their clients are
   * paused, not deleted. */
  paused: boolean;
  all: boolean;
  canConnect: boolean;
  canAct: boolean;
  actEnabled: boolean;
  killSwitch: boolean;
  settings: AccessSettings;
  canEdit: boolean;
  endpoint: string;
  issuer: string;
}
export interface KeyCreated {
  id: string;
  key: string;
  endpoint: string;
}
export interface Domain {
  Name: string;
  Title: string;
}
export interface PreviewTool {
  name: string;
  title: string;
  description: string;
  domain: string;
  tier: Tier;
  node: string;
  /** The AI capability the tool needs. */
  capability?: string;
  allowed: boolean;
  reason?: string;
}
export interface ToolPreview {
  tier: Tier;
  tools: PreviewTool[];
  domains: Domain[];
  versions: string[];
}
export interface AIRequest {
  id: string;
  kind: "propose" | "act";
  tool: string;
  title: string;
  summary: string;
  client: string;
  username?: string;
  state: string;
  approvalId: string;
  createdAt: string;
  finishedAt?: string;
  error?: string;
}
export interface ConsentRequest {
  client: string;
  clientKind: "registered" | "metadata";
  clientId: string;
  clientUri: string;
  redirectHost: string;
  tier: Tier;
  maxTier: Tier | "";
  refusal?: string;
  actEnabled: boolean;
  grantDays: number;
  username: string;
}

/** What a tier lets a client do, in words. */
export function tierText(t: Tier): string {
  switch (t) {
    case "read":
      return "Read: the client only reads what you may read.";
    case "propose":
      return "Propose: the client also drafts plans, alert rules, dashboards and items, which wait for your approval.";
    case "act":
      return "Act: the client may also ask to run operations (restart a container, run a backup or a Flow); each one waits for an Approval before it runs, as you.";
  }
}

export const tierTitle = (t: Tier) =>
  ({ read: "Read", propose: "Propose", act: "Act" })[t];

/** The tiers a person may give: act only with Act With AI and the
 * policy's act tier. */
export function tiersFor(canAct: boolean, actEnabled: boolean): Tier[] {
  return canAct && actEnabled ? tiers : ["read", "propose"];
}

/** A key or grant's state as a status. */
export function clientState(s: Scoped["state"]): {
  tone: "good" | "warn" | "bad" | "neutral";
  text: string;
} {
  if (s === "active") return { tone: "good", text: "Active" };
  if (s === "expired") return { tone: "warn", text: "Expired" };
  return { tone: "neutral", text: "Revoked" };
}

/** Scopes in words: "All you may use" when none were chosen. */
export function scopeText(list: string[], all: string, titles?: Domain[]) {
  if (list.length === 0) return all;
  return list
    .map((n) => titles?.find((d) => d.Name === n)?.Title ?? n)
    .join(", ");
}

/** How an OAuth client is described: a registered client named itself. */
export function grantSource(g: Pick<Grant, "clientNamed">): string {
  return g.clientNamed ? "OAuth · name chosen by the client" : "OAuth";
}

/** A client's workspace scope in words, with the Other Areas switch. */
export function workspaceScope(
  s: Pick<Scoped, "workspaces" | "otherAreas">,
  names?: Map<string, string>,
): string {
  if (s.workspaces.length === 0) return "All";
  const list = s.workspaces.map((id) => names?.get(id) ?? id).join(", ");
  return s.otherAreas ? `${list}, and other areas` : `${list} only`;
}

/** Splits an allow-list typed one per line or comma-separated. */
export function parseList(text: string): string[] {
  return [
    ...new Set(
      text
        .split(/[\s,]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  ];
}

/** Tools grouped by domain, in the domains' order. */
export function byDomain(tools: PreviewTool[], domains: Domain[]) {
  const out: { domain: Domain; tools: PreviewTool[] }[] = [];
  for (const d of domains) {
    const list = tools.filter((t) => t.domain === d.Name);
    if (list.length > 0) out.push({ domain: d, tools: list });
  }
  return out;
}

export type ClientKind = "config" | "command" | "oauth" | "generic";
export interface ClientGuide {
  id: string;
  title: string;
  kind: ClientKind;
  /** Where the configuration goes. */
  where: string;
  /** Steps in words, after the configuration. */
  steps: string[];
  /** Whether the client signs in with OAuth instead of a key. */
  oauth: boolean;
}

// The clients the wizard knows. The steps follow each client's own
// documented setup; WeManageIt does not test them against every client
// version (docs/MCP.md#clients).
export const clientGuides: ClientGuide[] = [
  {
    id: "claude-code",
    title: "Claude Code",
    kind: "command",
    where: "Run in a terminal",
    steps: [
      "Run the command; it adds WeManageIt to Claude Code's MCP servers.",
      "Start Claude Code and run /mcp to check that WeManageIt is connected.",
    ],
    oauth: false,
  },
  {
    id: "cursor",
    title: "Cursor",
    kind: "config",
    where: "~/.cursor/mcp.json (or .cursor/mcp.json in a project)",
    steps: [
      "Add the server to the file, then open Cursor's MCP settings to check that it is connected.",
    ],
    oauth: false,
  },
  {
    id: "vscode",
    title: "VS Code",
    kind: "config",
    where: ".vscode/mcp.json in your workspace",
    steps: [
      "Add the server to the file, then start it from the MCP servers list.",
    ],
    oauth: false,
  },
  {
    id: "gemini-cli",
    title: "Gemini CLI",
    kind: "config",
    where: "~/.gemini/settings.json",
    steps: ["Add the server, then run /mcp in Gemini CLI to list its tools."],
    oauth: false,
  },
  {
    id: "hosted",
    title: "Hosted Connector (Claude, ChatGPT, Gemini and Others)",
    kind: "oauth",
    where: "The client's connector or app settings",
    steps: [
      "Add a custom connector and paste the address below.",
      "The client sends you to WeManageIt to sign in. Check the client's name, the tier and the scopes, then approve.",
      "Your instance must be reachable from the internet for a hosted client.",
    ],
    oauth: true,
  },
  {
    id: "generic",
    title: "Other MCP Client",
    kind: "generic",
    where: "The client's MCP server settings",
    steps: [
      "Use Streamable HTTP with the address and header below. Clients that only call a model API (and cannot speak MCP) cannot use WeManageIt's tools.",
    ],
    oauth: false,
  },
];

const KEY = "<your AI key>";

/** The configuration a client needs, with the key when there is one. */
export function clientConfig(id: string, endpoint: string, key = ""): string {
  const auth = `Bearer ${key || KEY}`;
  switch (id) {
    case "claude-code":
      return `claude mcp add --transport http wemanageit ${endpoint} --header "Authorization: ${auth}"`;
    case "cursor":
      return JSON.stringify(
        {
          mcpServers: {
            wemanageit: { url: endpoint, headers: { Authorization: auth } },
          },
        },
        null,
        2,
      );
    case "vscode":
      return JSON.stringify(
        {
          servers: {
            wemanageit: {
              type: "http",
              url: endpoint,
              headers: { Authorization: auth },
            },
          },
        },
        null,
        2,
      );
    case "gemini-cli":
      return JSON.stringify(
        {
          mcpServers: {
            wemanageit: { httpUrl: endpoint, headers: { Authorization: auth } },
          },
        },
        null,
        2,
      );
    case "hosted":
      return endpoint;
    default:
      return `URL: ${endpoint}\nTransport: Streamable HTTP\nHeader: Authorization: ${auth}`;
  }
}

/** The MCP request a key test sends: list the tools. */
export const testMessage = {
  jsonrpc: "2.0",
  id: 1,
  method: "tools/list",
};

/** Where the consent page keeps its address while the person signs in. */
export const consentReturnKey = "wmi-oauth-consent";

/** The consent page to go back to after signing in, once: only this
 * instance's own consent page. */
export function takeConsentReturn(): string {
  const back = sessionStorage.getItem(consentReturnKey) ?? "";
  sessionStorage.removeItem(consentReturnKey);
  return back.startsWith(location.origin + "/oauth/consent?") ? back : "";
}
