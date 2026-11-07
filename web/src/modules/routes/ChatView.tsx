import { useEffect, useRef, useState, type ReactNode } from "react";
import { Send } from "lucide-react";
import { message } from "../../lib/api";
import { Markdown } from "../actions/ResultView";

// ChatView is a conversation with a Flow's Chat node: each message starts
// a run and its reply streams back as server-sent events (routes/chat.go).
// The hosted chat page (ChatPage.tsx) and the Builder's Test Chat both use
// it. The conversation so far is kept in this browser under storeKey.

export type Line = {
  from: "me" | "bot";
  text: string;
  error?: boolean;
  // note is what the agent is doing: using a tool, waiting for approval.
  note?: string;
  streaming?: boolean;
};

const store = {
  get(key: string): string | null {
    try {
      return localStorage.getItem(key);
    } catch {
      return null;
    }
  },
  set(key: string, value: string) {
    try {
      localStorage.setItem(key, value);
    } catch {
      /* The chat still works without storage. */
    }
  },
};
export const newSession = () =>
  crypto.randomUUID?.() ?? String(Math.random()).slice(2) + Date.now();

// readEvents splits server-sent event text into complete events and what
// is left over for the next chunk.
export function readEvents(buf: string): {
  events: { event: string; data: string }[];
  rest: string;
} {
  const blocks = buf.split("\n\n");
  const rest = blocks.pop() ?? "";
  const events = [];
  for (const block of blocks) {
    let event = "message",
      data = "";
    for (const l of block.split("\n")) {
      if (l.startsWith("event:")) event = l.slice(6).trim();
      else if (l.startsWith("data:")) data += l.slice(5).trim();
    }
    if (data) events.push({ event, data });
  }
  return { events, rest };
}

export function ChatView({
  endpoint,
  headers,
  storeKey,
  welcome,
  placeholder,
  sendLabel = "Send",
  beforeSend,
  onRun,
  onSignIn,
  head,
}: {
  // endpoint is where messages are posted: {message, sessionId}.
  endpoint: string;
  headers: Record<string, string>;
  storeKey: string;
  welcome?: string;
  placeholder?: string;
  sendLabel?: string;
  // beforeSend runs before each message, such as saving the Flow; false
  // stops the message.
  beforeSend?: () => Promise<boolean>;
  // onRun hears the run each message started, when the stream names it.
  onRun?: (jobId: string) => void;
  onSignIn?: () => void;
  head?: (ctx: {
    clear: () => void;
    busy: boolean;
    empty: boolean;
  }) => ReactNode;
}) {
  const [session, setSession] = useState(() => {
    const s = store.get(storeKey) || newSession();
    store.set(storeKey, s);
    return s;
  });
  const [lines, setLines] = useState<Line[]>(() => {
    try {
      return JSON.parse(store.get(storeKey + ":lines") ?? "[]") as Line[];
    } catch {
      return [];
    }
  });
  const [text, setText] = useState(""),
    [busy, setBusy] = useState(false);
  const log = useRef<HTMLDivElement>(null);

  useEffect(() => {
    store.set(
      storeKey + ":lines",
      JSON.stringify(lines.filter((l) => !l.streaming).slice(-50)),
    );
    log.current?.scrollTo({ top: log.current.scrollHeight });
  }, [lines]);

  const update = (change: (l: Line) => Line) =>
    setLines((ls) => [...ls.slice(0, -1), change(ls[ls.length - 1])]);

  async function send() {
    const msg = text.trim();
    if (!msg || busy) return;
    setBusy(true);
    let go = true;
    try {
      if (beforeSend) go = await beforeSend();
    } catch {
      go = false;
    }
    if (!go) {
      setBusy(false);
      return;
    }
    setText("");
    setLines((ls) => [
      ...ls,
      { from: "me", text: msg },
      { from: "bot", text: "", streaming: true },
    ]);
    try {
      const res = await fetch(endpoint, {
        method: "POST",
        credentials: "same-origin",
        headers,
        body: JSON.stringify({ message: msg, sessionId: session }),
      });
      if (res.status === 401) {
        onSignIn?.();
        throw new Error("Sign in to chat");
      }
      if (!res.ok || !res.body) {
        const body = await res.json().catch(() => ({}));
        throw new Error(body.error ?? "The assistant could not answer");
      }
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let buf = "",
        got = "";
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        const r = readEvents(buf + dec.decode(value, { stream: true }));
        buf = r.rest;
        for (const { event, data } of r.events) {
          const d = JSON.parse(data);
          if (event === "run") onRun?.(d.jobId);
          else if (event === "token") {
            got += d.text;
            update((l) => ({ ...l, text: got }));
          } else if (event === "tool")
            update((l) => ({
              ...l,
              note: d.state === "start" ? `Using ${d.tool}…` : undefined,
            }));
          else if (event === "approval")
            update((l) => ({
              ...l,
              note: `Waiting for approval to use ${d.tool}…`,
            }));
          else if (event === "done")
            update(() => ({ from: "bot", text: d.output || got }));
          else if (event === "error")
            update(() => ({ from: "bot", text: d.error, error: true }));
        }
      }
      update((l) => ({ ...l, streaming: false, note: undefined }));
    } catch (e) {
      update(() => ({ from: "bot", text: message(e), error: true }));
    } finally {
      setBusy(false);
    }
  }

  function clear() {
    const s = newSession();
    store.set(storeKey, s);
    setSession(s);
    setLines([]);
  }

  return (
    <>
      {head?.({ clear, busy, empty: !lines.length })}
      <div className="chat-log" ref={log} aria-live="polite">
        {welcome && (
          <div className="chat-msg bot">
            <Markdown source={welcome} />
          </div>
        )}
        {lines.map((l, i) => (
          <div
            key={i}
            className={"chat-msg " + l.from + (l.error ? " chat-error" : "")}
          >
            {l.from === "bot" && !l.streaming && !l.error ? (
              <Markdown source={l.text} />
            ) : (
              l.text || (l.streaming ? "…" : "")
            )}
            {l.note && <small className="chat-note">{l.note}</small>}
          </div>
        ))}
      </div>
      {/* Not a form: in the Builder, the Flow editor around it is one. */}
      <div className="chat-form">
        <textarea
          rows={2}
          aria-label="Message"
          placeholder={placeholder}
          value={text}
          maxLength={32000}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              void send();
            }
          }}
        />
        <button
          type="button"
          className="primary"
          disabled={busy || !text.trim()}
          onClick={() => void send()}
        >
          <Send size={16} /> {sendLabel}
        </button>
      </div>
    </>
  );
}
