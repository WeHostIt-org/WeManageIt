import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { RotateCcw } from "lucide-react";
import { message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { ChatView } from "./ChatView";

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
  const [info, setInfo] = useState<ChatInfo | null>(null),
    [needsSignIn, setNeedsSignIn] = useState(false),
    [error, setError] = useState("");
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
        !error && <LoadingPlaceholder label="Loading…" />
      ) : (
        <section className="panel chat-panel" aria-label={info.title}>
          <ChatView
            endpoint={`/chat/${path}/messages`}
            headers={headers}
            storeKey={key}
            welcome={info.welcome}
            placeholder={info.placeholder}
            onSignIn={() => setNeedsSignIn(true)}
            head={({ clear, busy, empty }) => (
              <>
                <header className="chat-head">
                  <h1>{info.title}</h1>
                  <button
                    type="button"
                    disabled={busy || empty}
                    onClick={clear}
                  >
                    <RotateCcw size={15} /> Clear Conversation
                  </button>
                </header>
                {(info.signIn || needsSignIn) && (
                  <p className="muted small">
                    You chat as yourself. <a href="/">Sign in to WeManageIt</a>{" "}
                    if you have not, then open this link again.
                  </p>
                )}
              </>
            )}
          />
        </section>
      )}
    </main>
  );
}
