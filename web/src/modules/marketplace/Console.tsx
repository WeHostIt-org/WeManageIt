// A plugin's live console (plugin API 12). Core holds the service's
// credential, dials its WebSocket and sends this page plain lines with
// terminal control sequences already removed; the page shows them as text.
// A line typed here is checked by Core each time: the input's right, its
// switch, the Change Calendar, length and rate.
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Button } from "../../components/Button";
import { ErrorBox } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { api, message } from "../../lib/api";

import { pluginPath } from "./parts";
import {
  KEEP,
  apply,
  start,
  statusTone,
  type ConsoleFrame,
  type State,
} from "./consoleState";

export function PluginConsole({
  plugin,
  console: id,
  label,
  connection,
  args,
}: {
  plugin: string;
  console: string;
  label: string;
  connection: string;
  args: Record<string, unknown>;
}) {
  const [s, setS] = useState<State>(start);
  const [paused, setPaused] = useState(false);
  const [line, setLine] = useState("");
  const [err, setErr] = useState("");
  const socket = useRef<WebSocket | null>(null);
  const pausedRef = useRef(false);
  const log = useRef<HTMLPreElement>(null);
  pausedRef.current = paused;

  useEffect(() => () => socket.current?.close(), []);
  useEffect(() => {
    // Keep the newest line in view unless the person scrolled up.
    const el = log.current;
    if (el && el.scrollHeight - el.scrollTop - el.clientHeight < 80)
      el.scrollTop = el.scrollHeight;
  }, [s.lines]);

  const open = async () => {
    setErr("");
    setS({ ...start, phase: "opening" });
    try {
      const t = await api<{ path: string }>(
        `${pluginPath(plugin)}/consoles/${encodeURIComponent(id)}/tickets`,
        "POST",
        { connection, args },
      );
      const scheme = location.protocol === "https:" ? "wss" : "ws";
      const ws = new WebSocket(
        `${scheme}://${location.host}${t.path}`,
        "wmi.plugin-console.v1",
      );
      socket.current = ws;
      ws.onmessage = (e) => {
        let f: ConsoleFrame;
        try {
          f = JSON.parse(String(e.data));
        } catch {
          return;
        }
        setS((cur) => apply(cur, f, pausedRef.current));
      };
      ws.onclose = () =>
        setS((cur) =>
          cur.phase === "closed"
            ? cur
            : apply(cur, { type: "closed" }, pausedRef.current),
        );
    } catch (e) {
      setS(start);
      setErr(message(e));
    }
  };
  const close = () => socket.current?.close();
  const resume = () => {
    setPaused(false);
    setS((cur) => ({
      ...cur,
      lines: [...cur.lines, ...cur.held].slice(-KEEP),
      held: [],
    }));
  };
  const send = (e: FormEvent) => {
    e.preventDefault();
    const text = line.trim();
    if (!text || socket.current?.readyState !== WebSocket.OPEN) return;
    socket.current.send(JSON.stringify({ type: "input", line: text }));
    setLine("");
  };

  const live = s.phase === "open";
  return (
    <Panel
      title={label}
      meta={
        live ? (
          <Status tone={statusTone(s.status)}>
            {s.status ? `Server ${s.status}` : "Connected"}
          </Status>
        ) : s.phase === "closed" ? (
          <Status tone="neutral">Closed</Status>
        ) : undefined
      }
      action={
        <div className="plugin-console-actions">
          {live ? (
            <>
              {paused ? (
                <Button onClick={resume}>
                  Resume{s.held.length ? ` (${s.held.length} New)` : ""}
                </Button>
              ) : (
                <Button onClick={() => setPaused(true)}>Pause</Button>
              )}
              <Button
                onClick={() => setS((cur) => ({ ...cur, lines: [], held: [] }))}
              >
                Clear
              </Button>
              <Button onClick={close}>Close Console</Button>
            </>
          ) : (
            <Button
              className="primary"
              onClick={open}
              disabled={s.phase === "opening"}
            >
              {s.phase === "opening" ? "Opening…" : "Open Console"}
            </Button>
          )}
        </div>
      }
    >
      {err && <ErrorBox error={err} />}
      {s.phase === "idle" && !err && (
        <p className="muted">
          Opens a live view of the server's console. WeManageIt connects for you
          and shows the output as plain text.
        </p>
      )}
      {(live || s.lines.length > 0) && (
        <pre
          ref={log}
          className="plugin-console-log"
          role="log"
          aria-live={paused ? "off" : "polite"}
          aria-label={`${label} output`}
          tabIndex={0}
        >
          {s.lines.join("\n")}
        </pre>
      )}
      {s.note && (
        <p className="plugin-console-note" role="status">
          {s.note}
        </p>
      )}
      {live && s.input && (
        <form className="plugin-console-input" onSubmit={send}>
          <label htmlFor={`console-${id}-line`}>Command</label>
          <input
            id={`console-${id}-line`}
            value={line}
            onChange={(e) => setLine(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            maxLength={1000}
          />
          <Button type="submit" className="primary" disabled={!line.trim()}>
            Send
          </Button>
        </form>
      )}
      {live && !s.input && (
        <p className="muted">
          You can watch this console. Sending commands needs its own right and
          must be turned on for the connection.
        </p>
      )}
    </Panel>
  );
}
