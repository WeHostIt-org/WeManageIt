// AI Sessions (docs/AI-SESSIONS.md): what the page, the editors' AI panel
// and the workspace's AI settings read and send.
import { useCallback, useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import type { Graph } from "../flows/builder/graph";

export type Kind = "script" | "flow" | "app";
export type State = "working" | "ready" | "asks" | "saved" | "failed";
export type Draft = {
  name: string;
  description: string;
  files?: Record<string, string>;
  runtime?: string;
  settings?: Record<string, unknown>;
  arguments?: Record<string, unknown>;
  framework?: string;
  path?: string;
  graph?: Graph;
};
export type Session = {
  id: string;
  workspaceId: string;
  workspaceName: string;
  forkOf?: string;
  title: string;
  kind: Kind;
  itemId?: string;
  baseVersion: number;
  state: State;
  doing?: string;
  error?: string;
  credential: string;
  model: string;
  skills: string[];
  tokens: number;
  createdAt: string;
  updatedAt: string;
};
export type Attachment = {
  id: string;
  name: string;
  mediaType: string;
  size: number;
};
export type ChatMessage = {
  id: number;
  role: "user" | "assistant" | "step";
  text: string;
  attachments?: Attachment[];
  tool?: string;
  failed?: boolean;
  ms?: number;
  options?: string[];
  sources?: { title: string; url: string }[];
  at: string;
};
export type Change = {
  kind: "added" | "changed" | "removed";
  path: string;
  before: string;
  after: string;
  fields?: string[];
};
export type SessionRun = {
  jobId: string;
  what: "script" | "flow" | "build" | "backend";
  label: string;
  byAi: boolean;
  state: string;
  arguments: Record<string, unknown> | null;
  result?: unknown;
  output: string;
  createdAt: string;
  finishedAt: string | null;
};
export type Detail = Session & {
  draft: Draft;
  base: Draft;
  changed: boolean;
  changes: Change[];
  messages: ChatMessage[];
  runs: SessionRun[];
  typing?: string;
  preview?: string;
  tokenLimit: number;
  mayPreview: boolean;
  savedChange?: string;
};
export type Upload = { name: string; data: string };
export type Server = {
  name: string;
  url: string;
  credential?: string;
  tools: string[];
  exclude: string[];
  count: number;
};
export type Skill = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  applies: "always" | "asked" | Kind;
  content: string;
  version: number;
  updatedBy: string;
  updatedAt: string;
};
export type Model = {
  id: string;
  name: string;
  provider: string;
  model: string;
  models: string[] | null;
};
export type AISettings = {
  workspaceId: string;
  follows?: string;
  shown: boolean;
  credentials: string[];
  tokens: number;
  preview: boolean;
  readWorkspace: boolean;
  webSearch: boolean;
  servers: Server[];
  version: number;
  mayChange: boolean;
  models: Model[];
  skills: Skill[];
};

export const kindNames: Record<Kind, string> = {
  script: "Script",
  flow: "Flow",
  app: "App",
};

/** useAISettings follows what a workspace lets sessions use. */
export function useAISettings(workspaceId: string | undefined) {
  const [settings, setSettings] = useState<AISettings | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    if (!workspaceId) return;
    try {
      setSettings(
        await api<AISettings>(
          "/ai-sessions/settings?workspaceId=" +
            encodeURIComponent(workspaceId),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [workspaceId]);
  useEffect(() => {
    setSettings(null);
    void load();
  }, [load]);
  useLive(["api:/ai-sessions/settings"], load);
  return { settings, error, reload: load };
}

/** useSessions lists the caller's sessions of a workspace and its forks,
 * or only one item's. */
export function useSessions(workspaceId: string | undefined, item = "") {
  const [list, setList] = useState<Session[] | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    if (!workspaceId) return;
    try {
      setList(
        await api<Session[]>(
          `/ai-sessions?workspaceId=${encodeURIComponent(workspaceId)}` +
            (item ? "&item=" + encodeURIComponent(item) : ""),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [workspaceId, item]);
  useEffect(() => {
    setList(null);
    void load();
  }, [load]);
  useLive(["api:/ai-sessions"], load);
  return { list, error, reload: load };
}

/** useSession follows one session as it works. */
export function useSession(id: string) {
  const [session, setSession] = useState<Detail | null>(null),
    [error, setError] = useState("");
  // Answers can arrive out of order, and after another session is opened.
  const asked = useRef(0),
    shown = useRef(0);
  const load = useCallback(async () => {
    const mine = ++asked.current;
    if (!id) return;
    try {
      const out = await api<Detail>("/ai-sessions/" + id);
      if (mine < shown.current) return;
      shown.current = mine;
      setSession(out);
      setError("");
    } catch (e) {
      if (mine >= shown.current) setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    shown.current = asked.current + 1;
    setSession(null);
    setError("");
    void load();
  }, [load]);
  useLive(id ? ["api:/ai-sessions/" + id] : [], load);
  const put = useCallback((d: Detail) => {
    shown.current = ++asked.current;
    setSession(d);
  }, []);
  return {
    session: session?.id === id ? session : null,
    error,
    reload: load,
    put,
  };
}

const images = ["image/png", "image/jpeg", "image/gif", "image/webp"];
export const MAX_FILES = 10;

/** uploadOf reads a picture or text file for a message. */
export async function uploadOf(file: File): Promise<Upload> {
  const image = images.includes(file.type);
  const most = image ? 5 << 20 : 256 << 10;
  if (file.type.startsWith("image/") && !image && !/svg/.test(file.type))
    throw new Error(`${file.name}: use a PNG, JPEG, GIF or WebP picture`);
  if (file.size > most)
    throw new Error(
      `${file.name} is too large: ${image ? "a picture is at most 5 MB" : "a text file is at most 256 KB"}`,
    );
  const data = await new Promise<string>((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(new Error("Could not read " + file.name));
    r.readAsDataURL(file);
  });
  return { name: file.name, data };
}

// ordered writes a value with sorted keys, so equal values read the same.
const ordered = (v: unknown): string =>
  Array.isArray(v)
    ? "[" + v.map(ordered).join(",") + "]"
    : v && typeof v === "object"
      ? "{" +
        Object.entries(v)
          .filter(([, x]) => x !== undefined && x !== null)
          .sort(([a], [b]) => (a < b ? -1 : 1))
          .map(([k, x]) => JSON.stringify(k) + ":" + ordered(x))
          .join(",") +
        "}"
      : JSON.stringify(v ?? null);

/** contentOf is what a draft holds, to tell whether two are the same. */
export const contentOf = (d: Draft) =>
  ordered([d.files ?? {}, d.settings ?? {}, d.arguments ?? {}]);

/** draftChanges lists what differs between the editor and a proposal. */
export function draftChanges(before: Draft, after: Draft): Change[] {
  const out: Change[] = [];
  const details = (d: Draft) =>
    JSON.stringify(
      { settings: d.settings ?? {}, arguments: d.arguments ?? {} },
      null,
      2,
    );
  if (
    ordered([before.settings ?? {}, before.arguments ?? {}]) !==
    ordered([after.settings ?? {}, after.arguments ?? {}])
  )
    out.push({
      kind: "changed",
      path: "Settings and Arguments",
      before: details(before),
      after: details(after),
    });
  const a = before.files ?? {},
    b = after.files ?? {};
  for (const path of [
    ...new Set([...Object.keys(a), ...Object.keys(b)]),
  ].sort())
    if (a[path] !== b[path])
      out.push({
        kind: !(path in a) ? "added" : !(path in b) ? "removed" : "changed",
        path,
        before: a[path] ?? "",
        after: b[path] ?? "",
      });
  return out;
}

const extensions: Record<string, string> = {
  deno: "ts",
  bun: "ts",
  node: "ts",
  python: "py",
  bash: "sh",
  shell: "sh",
  sql: "sql",
  go: "go",
  powershell: "ps1",
  php: "php",
  ruby: "rb",
  rust: "rs",
  csharp: "cs",
  java: "java",
};

/** scriptFile names a script's one file as sessions do (devsessions.go). */
export const scriptFile = (runtime: string) =>
  "main." + (extensions[runtime] ?? "txt");

/** took says how long a step took, for a narrow column. */
export function took(ms = 0) {
  const s = Math.round(ms / 1000);
  return s < 1
    ? ""
    : s < 60
      ? `${s} s`
      : `${Math.floor(s / 60)} min ${s % 60} s`;
}
