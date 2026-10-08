import { useEffect, useRef } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

export type ConnectionState = "connecting" | "connected" | "ended" | "closed";

// Loaded lazily by the Terminals page so xterm.js stays out of the main bundle.
export default function TerminalView({
  id,
  attempt,
  onState,
}: {
  id: string;
  attempt: number;
  onState: (state: ConnectionState, detail?: string) => void;
}) {
  const host = useRef<HTMLDivElement>(null),
    latest = useRef(onState);
  latest.current = onState;
  useEffect(() => {
    if (!host.current) return;
    const term = new Terminal({
      cursorBlink: true,
      fontFamily: '"Cascadia Code", Consolas, "DejaVu Sans Mono", monospace',
      fontSize: 13,
      scrollback: 5000,
      theme: {
        background: "#142c2b",
        foreground: "#e8efe9",
        cursor: "#9fd9b4",
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host.current);
    const scheme = location.protocol === "https:" ? "wss" : "ws";
    const socket = new WebSocket(
      `${scheme}://${location.host}/api/terminals/${encodeURIComponent(id)}/attach`,
      "wmi.terminal.v1",
    );
    socket.binaryType = "arraybuffer";
    let ended = false;
    const resize = () => {
      try {
        fit.fit();
      } catch {
        return;
      }
      if (socket.readyState === WebSocket.OPEN)
        socket.send(
          JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }),
        );
    };
    latest.current("connecting");
    socket.onopen = () => {
      latest.current("connected");
      resize();
      term.focus();
    };
    socket.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(event.data));
        return;
      }
      try {
        const control = JSON.parse(event.data as string);
        if (control.type === "exit") {
          ended = true;
          term.write(
            `\r\n\x1b[2m[Session ended with exit code ${control.code}]\x1b[0m\r\n`,
          );
          latest.current("ended", String(control.code));
        }
      } catch {
        /* ignore malformed control frames */
      }
    };
    socket.onclose = (event) => {
      if (!ended) latest.current("closed", event.reason);
    };
    const encoder = new TextEncoder();
    const input = term.onData((data) => {
      if (socket.readyState === WebSocket.OPEN)
        socket.send(encoder.encode(data));
    });
    const observer = new ResizeObserver(resize);
    observer.observe(host.current);
    return () => {
      observer.disconnect();
      input.dispose();
      socket.onclose = null;
      socket.close();
      term.dispose();
    };
  }, [id, attempt]);
  return (
    <div
      className="terminal-host"
      ref={host}
      data-testid="terminal"
      aria-label="Terminal"
    />
  );
}
