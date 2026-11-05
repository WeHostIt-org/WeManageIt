import { useEffect, useRef, useState } from "react";
import { RotateCcw, Send } from "lucide-react";
import { message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Markdown } from "../actions/ResultView";

// A Flow's Chat node, at /chat/<path>: signed-in users, or anyone with a
// public chat's link and token, chat with the Flow; each message starts a
// run and its reply streams back (routes/chat.go). Built like the Form
// and approval pages. The conversation so far is kept in this browser.

type ChatInfo = {
  title: string;
  welcome: string;
  placeholder: string;
  public: boolean;
  signIn: boolean;
};
type Line = {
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
const newSession = () =>
  crypto.randomUUID?.() ?? String(Math.random()).slice(2) + Date.now();

export function ChatPage() {
  const path = location.pathname
    .split("/")
    .slice(2)
    .map((p) => encodeURIComponent(decodeURIComponent(p)))
    .join("/");
  const key = "wmi-chat:" + location.origin + "/" + path;
  // A public chat's token comes in the link; it leaves the address bar
  // and stays for this tab.
  const [token] = useState(() => {
    const q = new URLSearchParams(location.search).get("token");
    if (q) {
      try {
        sessionStorage.setItem(key + ":token", q);
      } catch {
        /* Kept in memory instead. */
      }
      history.replaceState(null, "", location.pathname);
      return q;
    }
    try {
      return sessionStorage.getItem(key + ":token") ?? "";
    } catch {
      return "";
    }
  });
  const [session, setSession] = useState(() => {
    const s = store.get(key) || newSession();
    store.set(key, s);
    return s;
  });
  const [lines, setLines] = useState<Line[]>(() => {
    try {
      return JSON.parse(store.get(key + ":lines") ?? "[]") as Line[];
    } catch {
      return [];
    }
  });
  const [info, setInfo] = useState<ChatInfo | null>(null),
    [text, setText] = useState(""),
    [busy, setBusy] = useState(false),
    [needsSignIn, setNeedsSignIn] = useState(false),
    [error, setError] = useState("");
  const log = useRef<HTMLDivElement>(null);
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "X-WMI-Request": "1",
  };
  if (token) headers["X-Chat-Token"] = token;

  useEffect(() => {
    void (async () => {
      try {
        const res = await fetch("/hooks/chat/" + path, { headers });
        const body = await res.json();
        if (!res.ok)
          throw new Error(body.error ?? "This chat is not available");
        setInfo(body);
        document.title = body.title;
      } catch (e) {
        setError(message(e));
      }
    })();
  }, []);
  useEffect(() => {
    store.set(
      key + ":lines",
      JSON.stringify(lines.filter((l) => !l.streaming).slice(-50)),
    );
    log.current?.scrollTo({ top: log.current.scrollHeight });
  }, [lines]);

  const update = (change: (l: Line) => Line) =>
    setLines((ls) => [...ls.slice(0, -1), change(ls[ls.length - 1])]);

  async function send() {
    const msg = text.trim();
    if (!msg || busy) return;
    setText("");
    setError("");
    setBusy(true);
    setLines((ls) => [
      ...ls,
      { from: "me", text: msg },
      { from: "bot", text: "", streaming: true },
    ]);
    try {
      const res = await fetch(`/chat/${path}/messages`, {
        method: "POST",
        headers,
        body: JSON.stringify({ message: msg, sessionId: session }),
      });
      if (res.status === 401) {
        setNeedsSignIn(true);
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
        buf += dec.decode(value, { stream: true });
        const blocks = buf.split("\n\n");
        buf = blocks.pop() ?? "";
        for (const block of blocks) {
          let event = "message",
            data = "";
          for (const l of block.split("\n")) {
            if (l.startsWith("event:")) event = l.slice(6).trim();
            else if (l.startsWith("data:")) data += l.slice(5).trim();
          }
          if (!data) continue;
          const d = JSON.parse(data);
          if (event === "token") {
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
    store.set(key, s);
    setSession(s);
    setLines([]);
  }

  return (
    <main className="approval-page chat-page">
      <div className="brand">
        <span>
          We<span className="brand-manage">Manage</span>
          <span className="brand-it">It</span>
        </span>
      </div>
      <ErrorBox error={error} />
      {!info ? (
        !error && <p>Loading…</p>
      ) : (
        <section className="panel chat-panel" aria-label={info.title}>
          <header className="chat-head">
            <h1>{info.title}</h1>
            <button
              type="button"
              disabled={busy || !lines.length}
              onClick={clear}
            >
              <RotateCcw size={15} /> Clear Conversation
            </button>
          </header>
          {(info.signIn || needsSignIn) && (
            <p className="muted small">
              You chat as yourself. <a href="/">Sign in to WeManageIt</a> if you
              have not, then open this link again.
            </p>
          )}
          <div className="chat-log" ref={log} aria-live="polite">
            {info.welcome && (
              <div className="chat-msg bot">
                <Markdown source={info.welcome} />
              </div>
            )}
            {lines.map((l, i) => (
              <div
                key={i}
                className={
                  "chat-msg " + l.from + (l.error ? " chat-error" : "")
                }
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
          <form
            className="chat-form"
            onSubmit={(e) => {
              e.preventDefault();
              void send();
            }}
          >
            <textarea
              rows={2}
              aria-label="Message"
              placeholder={info.placeholder}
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
              type="submit"
              className="primary"
              disabled={busy || !text.trim()}
            >
              <Send size={16} /> Send
            </button>
          </form>
        </section>
      )}
    </main>
  );
}
