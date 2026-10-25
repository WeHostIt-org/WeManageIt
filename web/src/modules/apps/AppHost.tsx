import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";
import Auth from "../auth/Auth";

type Info = {
  id: string;
  name: string;
  path: string;
  build: string;
  preview: boolean;
  version: number;
  backends: string[];
  tables: string[];
  user: {
    username: string;
    anonymous: boolean;
    guest?: boolean;
    displayName?: string;
  };
};
type GuestProvider = { id: string; name: string };

// AppHost is the page an app opens in: the app runs in a sandboxed frame
// with an opaque origin, and this page relays its calls to Core with the
// viewer's session, so app code never holds it.
export default function AppHost() {
  const path = location.pathname.split("/")[2] ?? "";
  const preview = new URLSearchParams(location.search).get("preview") ?? "";
  const frame = useRef<HTMLIFrameElement>(null);
  const [info, setInfo] = useState<Info | null>(null),
    [signIn, setSignIn] = useState(false),
    [guestProviders, setGuestProviders] = useState<GuestProvider[]>([]),
    [memberSignIn, setMemberSignIn] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    setError("");
    try {
      const res = await fetch(
        `/app-api/${encodeURIComponent(path)}/info` +
          (preview ? "?preview=" + encodeURIComponent(preview) : ""),
      );
      const body = await res.json();
      if (res.status === 401) {
        setGuestProviders(body.guestProviders ?? []);
        return setSignIn(true);
      }
      if (!res.ok) throw new Error(body.error ?? res.statusText);
      setSignIn(false);
      setInfo(body);
      document.title = body.name;
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => void load(), []);
  useEffect(() => {
    if (!info) return;
    const post = (url: string, body: unknown) =>
      fetch(url, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify(body),
      });
    const listener = async (e: MessageEvent) => {
      const d = e.data;
      if (e.source !== frame.current?.contentWindow || !d || d.wmi !== 1)
        return;
      let reply: { ok: boolean; result?: unknown; error?: string };
      try {
        if (d.op === "user") reply = { ok: true, result: info.user };
        else {
          const base = `/app-api/${encodeURIComponent(info.path)}`;
          const res =
            d.op === "backend"
              ? await post(`${base}/backends/${encodeURIComponent(d.name)}`, {
                  args: d.args ?? {},
                  preview: info.preview ? info.build : "",
                })
              : d.op === "table"
                ? await post(`${base}/tables/${encodeURIComponent(d.table)}`, {
                    action: d.action,
                    query: d.query ?? {},
                  })
                : null;
          if (!res) throw new Error("Unknown request " + d.op);
          const out = await res.json();
          reply = res.ok
            ? { ok: true, result: out.result }
            : { ok: false, error: out.error ?? res.statusText };
        }
      } catch (err) {
        reply = { ok: false, error: message(err) };
      }
      frame.current?.contentWindow?.postMessage(
        { wmi: 1, id: d.id, ...reply },
        "*",
      );
    };
    addEventListener("message", listener);
    return () => removeEventListener("message", listener);
  }, [info]);
  // Guests sign in with the app's providers and come back here.
  async function guestSignIn(id: string) {
    setBusy(true);
    setError("");
    try {
      const result = await api<{ url: string }>(
        "/auth/providers/" +
          encodeURIComponent(id) +
          "/start?app=" +
          encodeURIComponent(path),
        "POST",
        {},
      );
      location.assign(result.url);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  if (signIn && guestProviders.length > 0 && !memberSignIn)
    return (
      <div className="app-guest-signin">
        <h1>Sign In to Use This App</h1>
        <ErrorBox error={error} />
        {guestProviders.map((p) => (
          <button
            key={p.id}
            className="primary full"
            disabled={busy}
            onClick={() => void guestSignIn(p.id)}
          >
            Sign In with {p.name}
          </button>
        ))}
        <button
          className="text-button"
          type="button"
          onClick={() => setMemberSignIn(true)}
        >
          Members of This Organization: Sign In Here
        </button>
      </div>
    );
  if (signIn)
    return (
      <Auth
        setup={false}
        onLogin={() => {
          void load();
        }}
      />
    );
  return (
    <div className="app-host">
      <header className="app-host-bar">
        <a href="/" className="app-host-home">
          WeManageIt
        </a>
        <strong>{info?.name ?? "App"}</strong>
        {info?.preview && <Badge tone="warn">preview</Badge>}
        <span className="muted">
          {info?.user.anonymous
            ? "Not signed in"
            : info?.user.guest
              ? (info.user.displayName || "Guest") + " (guest)"
              : info?.user.username}
        </span>
      </header>
      <ErrorBox error={error} />
      {info && (
        <iframe
          ref={frame}
          className="app-host-frame"
          title={info.name}
          src={`/app-files/${encodeURIComponent(info.path)}/${info.build}/`}
          sandbox="allow-scripts allow-forms allow-popups allow-modals allow-downloads"
        />
      )}
    </div>
  );
}
