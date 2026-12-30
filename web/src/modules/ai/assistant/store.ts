// The assistant's state for the whole app: one conversation shared by the
// floating panel and the AI Assistant page, and the reply being written,
// which keeps streaming while the person moves between pages.
import { api, message } from "../../../lib/api";
import type { Memory, MemoryUse } from "../memory/memory-model";

export type ToolUse = {
  name: string;
  title?: string;
  outcome: string;
  note?: string;
};
export type AIRequest = {
  id: string;
  kind: "propose" | "act";
  tool: string;
  title: string;
  summary: string;
  client: string;
  state: string;
  approvalId: string;
  error?: string;
  /** unasked says YOLO Mode ran it without asking. */
  unasked?: boolean;
  /** why says why it waits even in YOLO Mode. */
  why?: string;
  createdAt: string;
};
export type ChatMessage = {
  id: number;
  role: "user" | "assistant";
  text: string;
  tools?: ToolUse[];
  requests?: string[];
  page?: string;
  /** shared says the message carried what the person previewed for help. */
  shared?: boolean;
  /** helper names the AI helper a reply answers for; sources what it read. */
  helper?: string;
  sources?: HelpSource[];
  provider?: string;
  model?: string;
  locality?: string;
  state?: string;
  error?: string;
  /** memories are what the reply read and saved, by ID (docs/AI-MEMORY.md). */
  memories?: MemoryUse[];
  masked?: number;
  tokens?: number;
  /** costUsd is missing when the model has no price. */
  costUsd?: number;
  createdAt: string;
};
export type ConversationSummary = {
  id: string;
  title: string;
  provider: string;
  model: string;
  messages: number;
  running: boolean;
  /** temporary keeps nothing and is deleted when it is left. */
  temporary?: boolean;
  createdAt: string;
  updatedAt: string;
};
export type Conversation = Omit<ConversationSummary, "messages"> & {
  messages: ChatMessage[];
  requests: AIRequest[];
  memories: Memory[];
};
export type AssistantProvider = {
  name: string;
  title: string;
  locality: "local" | "cloud";
  usable: boolean;
  why?: string;
  defaultModel: string;
  models: string[];
};
export type AssistantSettings = {
  buttonMode: "off" | "all" | "groups";
  buttonGroups: string[];
  turnTokens: number;
  turnTools: number;
  replyTokens: number;
  redactLocal: boolean;
  maxRunningPerson: number;
  maxRunningTotal: number;
  version: number;
  updatedBy?: string;
};
export type AssistantPrefs = {
  showButton: boolean;
  position: "bottom-right" | "bottom-left";
  hiddenPages: string[];
  shareContext: boolean;
  provider: string;
  model: string;
  /** finishInBackground lets a reply go on when the page closes. */
  finishInBackground: boolean;
  /** errorHelpOff turns Error Help off for the person (AI4). */
  errorHelpOff?: boolean;
};
export type GroupLimit = {
  groupId: string;
  groupName?: string;
  capUsd: number | null;
  tokens: number | null;
};
export type AssistantState = {
  canUse: boolean;
  why?: string;
  killSwitch: boolean;
  buttonEnabled: boolean;
  settings: AssistantSettings;
  prefs: AssistantPrefs;
  providers: AssistantProvider[];
  provider: string;
  model: string;
  actEnabled: boolean;
  canAct: boolean;
  retentionDays: number;
  digests?: boolean;
  knowledge?: boolean;
  /** temporary says temporary conversations are allowed. */
  temporary?: boolean;
  admin: boolean;
  limits?: GroupLimit[];
  groups?: { id: string; name: string }[];
};
export type Here = {
  node: string;
  available: boolean;
  can: Record<string, boolean>;
  line: string;
  reason?: string;
};
export type PageContext = {
  node: string;
  title: string;
  item?: { kind: string; id: string; name: string };
  filters?: Record<string, string>;
  share: boolean;
};

/** What a page shares beyond its key and title: the item it shows and its
 * filters (WMI-1913). Pages set it while they are open; the assistant
 * sends it only when the person shares the page. */
export type PageExtra = Pick<PageContext, "item" | "filters">;
const extras = new Map<string, PageExtra>();
const extraListeners = new Set<() => void>();
export function setPageExtra(node: string, extra: PageExtra | null) {
  if (extra) extras.set(node, extra);
  else extras.delete(node);
  extraListeners.forEach((l) => l());
}
export const pageExtra = (node: string) => extras.get(node);
export function subscribePageExtra(l: () => void) {
  extraListeners.add(l);
  return () => {
    extraListeners.delete(l);
  };
}

/** A preview of what Error Help or a log explanation would share (AI4). */
export type HelpPart = {
  id: string;
  title: string;
  text: string;
  masked: number;
  cut: boolean;
};
export type HelpPreview = {
  shareId: string;
  /** error, logs or a helper's key. */
  kind: string;
  title: string;
  parts: HelpPart[];
  provider: string;
  providerTitle?: string;
  sources?: HelpSource[];
  skipped?: string[];
  model: string;
  locality: string;
  redacted: boolean;
  expiresAt: string;
  question: string;
};
/** HelpSource is one place a helper read, as the person. */
export type HelpSource = { title: string; ref: string };
export type HelpShare = { shareId: string; parts: string[] };

/** One server-sent event. */
export type StreamEvent = { event: string; data: unknown };

/** parseEvents splits a buffer of server-sent events into whole events and
 * the rest, which waits for more bytes. */
export function parseEvents(buffer: string): {
  events: StreamEvent[];
  rest: string;
} {
  const events: StreamEvent[] = [];
  const parts = buffer.replace(/\r\n/g, "\n").split("\n\n");
  const rest = parts.pop() ?? "";
  for (const part of parts) {
    let event = "message";
    const data: string[] = [];
    for (const line of part.split("\n")) {
      if (line.startsWith("event:")) event = line.slice(6).trim();
      else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
    }
    if (!data.length) continue;
    try {
      events.push({ event, data: JSON.parse(data.join("\n")) });
    } catch {
      // A broken event is skipped; the reply's end reloads the conversation.
    }
  }
  return { events, rest };
}

export type Live = {
  /** The conversation the panel and page show. */
  conversation: Conversation | null;
  /** The reply being written, while a turn runs. */
  draft: {
    text: string;
    tools: { name: string; title?: string; state: string; note?: string }[];
    provider: string;
    model: string;
    locality: string;
    redacted: boolean;
    notice?: string;
  } | null;
  running: boolean;
  error: string;
  /** Announcements for the live region: short, one at a time. */
  announce: string;
};

let live: Live = {
  conversation: null,
  draft: null,
  running: false,
  error: "",
  announce: "",
};
const listeners = new Set<() => void>();
function set(next: Partial<Live>) {
  live = { ...live, ...next };
  listeners.forEach((l) => l());
}
export const snapshot = () => live;
export function subscribe(l: () => void) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

let abort: AbortController | null = null;
/** generation changes when the store is reset, so a reply from before the
 * reset writes nothing into it. */
let generation = 0;
/** owner is the person the store belongs to. */
let owner = "";

/** resetAssistant forgets the conversation and ends the reply being read:
 * on sign-out, when the session expires and when another person signs in.
 * The server ends the turn itself when the session or the access ends. */
export function resetAssistant() {
  generation++;
  abort?.abort();
  abort = null;
  set({
    conversation: null,
    draft: null,
    running: false,
    error: "",
    announce: "",
  });
}

/** bindAssistantUser gives the store to a person; a different person (or
 * no one) starts from an empty store. */
export function bindAssistantUser(id: string) {
  if (id !== owner) {
    if (owner !== "" || live.conversation || live.running) resetAssistant();
    owner = id;
  }
}

if (typeof window !== "undefined")
  window.addEventListener("session-expired", () => {
    owner = "";
    resetAssistant();
  });

/** leaveTemporary deletes the temporary conversation being left; Core does
 * it too, when the next one starts or after a day. */
function leaveTemporary(next = "") {
  const c = live.conversation;
  if (c?.temporary && c.id !== next)
    void api(`/ai/assistant/conversations/${c.id}/clear`, "POST").catch(
      () => undefined,
    );
}

export async function openConversation(id: string) {
  leaveTemporary(id);
  const gen = generation;
  try {
    const c = await api<Conversation>(`/ai/assistant/conversations/${id}`);
    if (gen === generation) set({ conversation: c, error: "" });
  } catch (e) {
    if (gen === generation) set({ error: message(e) });
  }
}

export async function newConversation(temporary = false) {
  if (live.running) return;
  try {
    const c = await api<ConversationSummary>(
      "/ai/assistant/conversations",
      "POST",
      { temporary },
    );
    set({
      conversation: { ...c, messages: [], requests: [], memories: [] },
      draft: null,
      error: "",
    });
  } catch (e) {
    set({ error: message(e) });
  }
}

export function closeConversation() {
  if (live.running) return;
  leaveTemporary();
  set({ conversation: null, draft: null, error: "" });
}

/** send streams one turn. The reply goes on when the panel closes or the
 * page changes; only Stop, the kill switch or leaving the app ends it. */
export async function send(
  text: string,
  provider: string,
  model: string,
  context?: PageContext,
  help?: HelpShare,
) {
  if (live.running) return;
  if (!live.conversation) await newConversation();
  const conv = live.conversation;
  if (!conv) return;
  const mine: ChatMessage = {
    id: -Date.now(),
    role: "user",
    text,
    page: context?.share ? context.title : undefined,
    shared: !!help,
    createdAt: new Date().toISOString(),
  };
  set({
    conversation: { ...conv, messages: [...conv.messages, mine] },
    running: true,
    error: "",
    draft: {
      text: "",
      tools: [],
      provider,
      model,
      locality: "",
      redacted: false,
    },
    announce: "Writing a reply",
  });
  const gen = generation;
  const mineAbort = new AbortController();
  abort = mineAbort;
  try {
    const response = await fetch(
      `/api/ai/assistant/conversations/${conv.id}/messages`,
      {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify({ text, provider, model, context, help }),
        signal: mineAbort.signal,
      },
    );
    if (!response.ok || !response.body) {
      const data = await response.json().catch(() => ({}));
      if (response.status === 401)
        window.dispatchEvent(new Event("session-expired"));
      throw new Error(
        (data as { error?: string }).error ||
          `The reply could not start (HTTP ${response.status})`,
      );
    }
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      if (gen !== generation) break;
      const { events, rest } = parseEvents(buffer);
      buffer = rest;
      events.forEach(apply);
    }
  } catch (e) {
    if ((e as Error).name !== "AbortError" && gen === generation)
      set({ error: message(e), announce: "The reply failed" });
  } finally {
    // After a reset (sign-out, another person) nothing of this reply is
    // written back.
    if (gen === generation) {
      abort = null;
      set({ running: false, draft: null });
      await openConversation(conv.id);
    }
  }
}

function apply(e: StreamEvent) {
  const d = e.data as Record<string, unknown>;
  const draft = live.draft;
  if (!draft) return;
  switch (e.event) {
    case "turn":
      set({
        draft: {
          ...draft,
          provider: String(d.providerTitle ?? d.provider ?? ""),
          model: String(d.model ?? ""),
          locality: String(d.locality ?? ""),
          redacted: Boolean(d.redacted),
        },
      });
      break;
    case "text":
      set({ draft: { ...draft, text: draft.text + String(d.text ?? "") } });
      break;
    case "tool": {
      const name = String(d.name ?? "");
      const tools = draft.tools.filter(
        (t) => !(t.name === name && t.state === "running"),
      );
      tools.push({
        name,
        title: d.title ? String(d.title) : undefined,
        state: String(d.state ?? ""),
        note: d.note ? String(d.note) : undefined,
      });
      set({
        draft: { ...draft, tools },
        announce:
          d.state === "running"
            ? `Using ${d.title ?? name}`
            : d.state === "requested"
              ? ""
              : live.announce,
      });
      break;
    }
    case "request": {
      const r = (d.request ?? {}) as AIRequest;
      const conv = live.conversation;
      if (conv)
        set({
          conversation: { ...conv, requests: [...conv.requests, r] },
          announce: r.unasked
            ? `${stateLabel(r.state)} without asking: ${r.title}`
            : `Waiting for approval: ${r.title}`,
        });
      break;
    }
    case "notice":
      set({ draft: { ...draft, notice: String(d.text ?? "") } });
      break;
    case "error":
      set({ error: String(d.error ?? ""), announce: String(d.error ?? "") });
      break;
    case "done":
      set({ announce: "Reply finished" });
      break;
  }
}

/** stop asks the server to end the reply (any replica), then stops reading. */
export async function stop() {
  const conv = live.conversation;
  if (!conv || !live.running) return;
  try {
    await api(`/ai/assistant/conversations/${conv.id}/stop`, "POST");
  } catch {
    // The reader is stopped below either way.
  }
  window.setTimeout(() => abort?.abort(), 1500);
}

export function stateLabel(state: string) {
  switch (state) {
    case "waiting":
      return "Waiting for Approval";
    case "running":
      return "Running";
    case "done":
      return "Done";
    case "failed":
      return "Failed";
    case "rejected":
      return "Rejected";
    case "expired":
      return "Expired";
    case "cancelled":
      return "Cancelled";
    case "stopped":
      return "Stopped";
    default:
      return state;
  }
}

export function stateTone(state: string): "good" | "warn" | "bad" | "neutral" {
  if (state === "done") return "good";
  if (state === "waiting" || state === "running") return "warn";
  if (state === "failed" || state === "rejected") return "bad";
  return "neutral";
}

/** hiddenHere says the person hid the button on this page. */
export const hiddenHere = (prefs: AssistantPrefs, node: string) =>
  prefs.hiddenPages.includes(node);
