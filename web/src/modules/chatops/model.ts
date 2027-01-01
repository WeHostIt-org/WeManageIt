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
  /** dialOut has WeManageIt connect to the platform, which then needs no
   * way in. dialState is how that goes, and empty when it does not. */
  dialOut: boolean;
  dialState: "" | "connecting" | "connected" | "problem";
  dialProblem: string;
  dialAt: string | null;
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
  /** notify are the notices the bot sends the person privately, and problem
   * why the last one did not arrive; empty for other people's accounts. */
  notify: string[];
  problem: string;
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
  /** WeManageIt can connect to the platform itself, with these fields in
   * place of the others. */
  dials: boolean;
  dialSettings: string[];
  dialSecrets: string[];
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
  /** unknown are words people sent lately that are no command. */
  unknown: { word: string; people: number; times: number }[];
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
  appToken: [
    "App-Level Token",
    "Starts with xapp-. Basic Information of the app, with the connections:write scope.",
  ],
  clientId: ["Application (Client) ID", "Overview of the app registration."],
  tenantId: ["Directory (Tenant) ID", "Overview of the app registration."],
  clientSecret: [
    "Client Secret",
    "The value under Certificates & Secrets, shown once.",
  ],
  projectNumber: ["Project Number", "On the Google Cloud project's dashboard."],
  serviceAccount: [
    "Service Account Key",
    "The whole JSON file that Google Cloud gave.",
  ],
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
  ask: "Ask the AI Assistant",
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

/** fieldsOf are the settings and secrets a connection needs, by which side
 * connects. */
export const fieldsOf = (p: ChatProvider, dialOut: boolean) =>
  dialOut && p.dials
    ? { settings: p.dialSettings, secrets: p.dialSecrets }
    : { settings: p.settings, secrets: p.secrets };

/** setupSteps are what to do on the platform's side once the connection is
 * saved. endpoint is the full address the platform posts to, which nothing
 * needs when WeManageIt connects itself. */
export function setupSteps(
  provider: string,
  endpoint: string,
  dialOut = false,
): string[] {
  switch (provider) {
    case "discord":
      return [
        dialOut
          ? "In the application's General Information, leave Interactions Endpoint URL empty. Discord sends commands to one place only."
          : `In the application's General Information, set Interactions Endpoint URL to ${endpoint}`,
        "Invite the bot to your server with the bot and applications.commands scopes and the Send Messages, Embed Links, Attach Files and Pin Messages permissions.",
        "Choose Register Command here. The /wmi command then shows in the server.",
        "For incident rooms, also give it Create Public Threads and Send Messages in Threads, and Manage Channels for channels of their own.",
      ];
    case "slack":
      return [
        ...(dialOut
          ? [
              "Turn on Socket Mode in the app's settings. The app-level token needs the connections:write scope.",
              "Add a slash command /wmi. With Socket Mode it has no Request URL.",
              "Turn on Interactivity.",
            ]
          : [
              `Add a slash command /wmi with the Request URL ${endpoint}`,
              "Turn on Interactivity with the same Request URL.",
            ]),
        "Under Interactivity, add a message shortcut named Create Work Issue with the Callback ID wmi_issue. This one is optional.",
        "Give the bot the chat:write, commands, files:write and pins:write scopes, install the app and invite the bot to the channels.",
        "For incident rooms with channels of their own, add channels:manage, groups:write, channels:read and groups:read.",
      ];
    case "teams":
      return [
        `In the Azure Bot of this application, set Messaging Endpoint to ${endpoint}`,
        "Under Channels of the Azure Bot, add Microsoft Teams.",
        "Download the app package here and upload it in Teams, under Apps, Manage Your Apps. An organization may need its Teams administrator for this.",
        "Add the app to the teams and chats. In a channel people mention the bot, such as @WeManageIt status. In a chat with the bot they just write.",
      ];
    case "googlechat":
      return [
        "In the Google Cloud project, turn on the Google Chat API and open its Configuration page.",
        "Untick Build This Chat App as a Google Workspace Add-On, turn on Interactive Features, and let the app join spaces and group conversations.",
        `Under Connection Settings choose HTTP endpoint URL and enter ${endpoint}`,
        "Set Authentication Audience to Project Number.",
        "Add a slash command /wmi with the command ID 1.",
        "Add the app to the spaces.",
      ];
    case "telegram":
      return [
        "Add the bot to the chats.",
        "Choose Register Webhook here. Telegram then posts messages to WeManageIt.",
        "To pin status boards, make the bot an administrator with the right to pin messages. For private messages, each person first writes to the bot.",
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
  dialOut: boolean;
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
  dialOut: c?.dialOut ?? false,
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
  const dialOut = d.dialOut && p.dials,
    fields = fieldsOf(p, dialOut);
  const secrets = Object.fromEntries(
    Object.entries(only(fields.secrets, d.secrets)).filter(([, v]) => v),
  );
  return {
    ...d,
    name: d.name.trim(),
    settings: only(fields.settings, d.settings),
    secrets,
    confirmIn: p.appOnly ? "app" : d.confirmIn,
    allowPrivate: d.allowPrivate && p.settings.includes("server"),
    dialOut,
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
