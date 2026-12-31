// ChatOps' data and words (docs/CHATOPS.md, internal/modules/chatops).

export type ChatChannel = {
  id: string;
  channel: string;
  name: string;
  commands: string[];
  runnable: string[];
};

export type ChatConnection = {
  id: string;
  provider: string;
  name: string;
  enabled: boolean;
  settings: Record<string, string>;
  configured: string[];
  confirmIn: "app" | "chat";
  allowPrivate: boolean;
  /** The only addresses the platform's requests are taken from; none means
   * any. */
  addresses: string[];
  channels: ChatChannel[];
  endpoint: string;
  version: number;
  lastEventAt: string | null;
  lastRefusedAt: string | null;
};

export type ChatLink = {
  id: string;
  connection: string;
  provider: string;
  chatUser: string;
  chatName: string;
  username: string;
  mine: boolean;
  createdAt: string;
  lastUsedAt: string | null;
};

export type ChatRequest = {
  id: string;
  connection: string;
  provider: string;
  channel: string;
  command: string;
  summary: string;
  /** second waits for another person, in the channel. */
  confirmIn: "app" | "chat" | "second";
  createdAt: string;
  expiresAt: string;
};

export type ChatProvider = {
  name: string;
  label: string;
  settings: string[];
  secrets: string[];
  /** The platform does not prove who sent a command, so changes are always
   * confirmed in the app. */
  appOnly: boolean;
};

export type ChatOverview = {
  manage: boolean;
  connections: ChatConnection[];
  links: ChatLink[];
  requests: ChatRequest[];
  providers: ChatProvider[];
  groups: string[];
  base: string;
  /** stats count today's commands, for those who manage connections. */
  stats?: { commands: number; refused: number };
};

export type ChatActivity = {
  id: string;
  at: string;
  connection: string;
  provider: string;
  channel: string;
  chatUser: string;
  chatName: string;
  username: string;
  command: string;
  outcome: string;
  detail: string;
};

/** fieldNames label a platform's settings and secrets, with where to find
 * each. */
export const fieldNames: Record<string, [label: string, hint: string]> = {
  applicationId: ["Application ID", "General Information of the application."],
  publicKey: ["Public Key", "General Information of the application."],
  teamId: ["Workspace ID", "Starts with T."],
  server: ["Server Address", "Such as https://chat.example.com."],
  userId: ["Bot User ID", "Such as @wemanageit:example.com."],
  botToken: ["Bot Token", ""],
  signingSecret: ["Signing Secret", "Basic Information of the app."],
  commandToken: ["Command Token", "Shown when the slash command is made."],
  asToken: ["Application Service Token", "as_token of the registration."],
  hsToken: ["Homeserver Token", "hs_token of the registration."],
};

/** groupNames say what a channel may do. */
export const groupNames: Record<string, string> = {
  status: "Read Status",
  alerts: "List Alerts",
  oncall: "Read On Call",
  observe: "Show Charts",
  "alert-actions": "Acknowledge, Silence and Resolve Alerts",
  incidents: "Move Incidents On",
  page: "Page On-Call",
  containers: "Restart Containers",
  power: "Start and Stop Containers",
  logs: "Read Container Logs",
  deploy: "Deploy Stacks",
  backups: "Run Backups",
  run: "Run Allowed Actions and Procedures",
  approvals: "Answer Approvals",
  issues: "Create Work Issues",
  killswitch: "Use Kill Switches",
};

export const groupName = (g: string) => groupNames[g] ?? g;

export const outcomeNames: Record<
  string,
  [label: string, tone: "good" | "warn" | "bad" | "neutral"]
> = {
  done: ["Done", "good"],
  waiting: ["Waiting", "neutral"],
  refused: ["Refused", "warn"],
  failed: ["Failed", "bad"],
};

export const registerLabel = (provider: string) =>
  provider === "discord"
    ? "Register Command"
    : provider === "telegram"
      ? "Register Webhook"
      : "Check Token";

/** setupSteps are what to do on the platform's side once the connection is
 * saved. endpoint is the full address the platform posts to. */
export function setupSteps(provider: string, endpoint: string): string[] {
  switch (provider) {
    case "discord":
      return [
        `In the application's General Information, set Interactions Endpoint URL to ${endpoint}`,
        "Invite the bot to your server with the bot and applications.commands scopes and the Send Messages, Embed Links and Attach Files permissions.",
        "Choose Register Command here. The /wmi command then shows in the server.",
      ];
    case "slack":
      return [
        `Add a slash command /wmi with the Request URL ${endpoint}`,
        "Turn on Interactivity with the same Request URL.",
        "Give the bot the chat:write, commands and files:write scopes, install the app and invite the bot to the channels.",
      ];
    case "telegram":
      return [
        "Add the bot to the chats.",
        "Choose Register Webhook here. Telegram then posts messages to WeManageIt.",
      ];
    case "mattermost":
      return [
        `Add a slash command /wmi with the Request URL ${endpoint} and the method POST.`,
        "Add the bot account to the team and the channels.",
        "The server must be able to reach that address, for commands and for buttons.",
      ];
    case "matrix":
      return [
        `Register an application service whose url is ${endpoint}, with this connection's as_token and hs_token and the bot's name as sender_localpart.`,
        "Restart the homeserver, then invite the bot to the rooms. It joins listed rooms only.",
      ];
  }
  return [];
}

export type ConnectionDraft = {
  provider: string;
  name: string;
  enabled: boolean;
  settings: Record<string, string>;
  secrets: Record<string, string>;
  confirmIn: "app" | "chat";
  allowPrivate: boolean;
  addresses: string;
  channels: Omit<ChatChannel, "id">[];
  version: number;
};

export const draftOf = (c?: ChatConnection): ConnectionDraft => ({
  provider: c?.provider ?? "slack",
  name: c?.name ?? "",
  enabled: c?.enabled ?? true,
  settings: { ...c?.settings },
  secrets: {},
  confirmIn: c?.confirmIn ?? "app",
  allowPrivate: c?.allowPrivate ?? false,
  addresses: (c?.addresses ?? []).join("\n"),
  channels: (c?.channels ?? []).map(
    ({ channel, name, commands, runnable }) => ({
      channel,
      name,
      commands,
      runnable,
    }),
  ),
  version: c?.version ?? 0,
});

/** body is a draft as the API takes it: only the platform's own fields. */
export function body(d: ConnectionDraft, p: ChatProvider) {
  const only = (keys: string[], from: Record<string, string>) =>
    Object.fromEntries(keys.map((k) => [k, (from[k] ?? "").trim()]));
  const secrets = Object.fromEntries(
    Object.entries(only(p.secrets, d.secrets)).filter(([, v]) => v),
  );
  return {
    ...d,
    name: d.name.trim(),
    settings: only(p.settings, d.settings),
    secrets,
    confirmIn: p.appOnly ? "app" : d.confirmIn,
    allowPrivate: d.allowPrivate && p.settings.includes("server"),
    addresses: d.addresses.split(/[\s,]+/).filter(Boolean),
    channels: d.channels.map((c) => ({
      ...c,
      channel: c.channel.trim(),
      runnable: c.commands.includes("run") ? c.runnable : [],
    })),
  };
}

/** requestIn is the request a chat link asks to confirm
 * (#ChatOps?request=<id>), or "". */
export const requestIn = (hash: string) =>
  /^#ChatOps\?/.test(hash)
    ? (new URLSearchParams(hash.split("?")[1]).get("request") ?? "")
    : "";
