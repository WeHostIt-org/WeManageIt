import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";
import Auth from "../auth/Auth";
import { appRelay, type Info } from "./relay";

type GuestProvider = { id: string; name: string };

// AppHost is the page an app opens in: the app runs in a sandboxed frame
// with an opaque origin, and this page relays its calls to Core with the
// viewer's session, so app code never holds it.
export default function AppHost() {
  const path = location.pathname.split("/")[2] ?? "";
  const preview = new URLSearchParams(location.search).get("preview") ?? "";
  // Shown inside another page of WeManageIt, an app needs no bar of its own.
  const bare = window.self !== window.top && /[?&]bare=1/.test(location.search);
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
    const relay = appRelay(info);
    const listener = async (e: MessageEvent) => {
      const d = e.data;
      if (e.source !== frame.current?.contentWindow || !d || d.wmi !== 1)
        return;
      if (typeof d.op !== "string") return;
      const reply = await relay(d);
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
        <button type="button" onClick={() => setMemberSignIn(true)}>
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
    <div className={bare ? "app-host bare" : "app-host"}>
      {!bare && (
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
      )}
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
