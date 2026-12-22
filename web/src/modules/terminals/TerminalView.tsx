import { useEffect, useRef } from "react";
import { readingFontSize, resolved } from "../../lib/theme";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { useWorkPane } from "../../lib/workpane";
import "@xterm/xterm/css/xterm.css";

export type ConnectionState = "connecting" | "connected" | "ended" | "closed";

// Loaded lazily so xterm.js stays out of the main bundle. path, when set,
// is the WebSocket to connect instead of the terminal session's own.
// readOnly watches: keystrokes and sizes are not sent.
export default function TerminalView({
  id,
  attempt,
  path,
  readOnly = false,
  onState,
}: {
  id: string;
  attempt: number;
  path?: string;
  readOnly?: boolean;
  onState: (state: ConnectionState, detail?: string) => void;
}) {
  const host = useRef<HTMLDivElement>(null),
    latest = useRef(onState);
  latest.current = onState;
  useWorkPane(host, "fill");
  useEffect(() => {
    if (!host.current) return;
    const term = new Terminal({
      cursorBlink: !readOnly,
      disableStdin: readOnly,
      fontFamily: '"Cascadia Code", Consolas, "DejaVu Sans Mono", monospace',
      fontSize: readingFontSize(),
      scrollback: 5000,
      theme: {
        background: "#0f1215",
        foreground: "#f3f5f7",
        cursor: "#00cbea",
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host.current);
    const scheme = location.protocol === "https:" ? "wss" : "ws";
    const socket = new WebSocket(
      `${scheme}://${location.host}${path ?? `/api/terminals/${encodeURIComponent(id)}/attach`}`,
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
      if (!readOnly && socket.readyState === WebSocket.OPEN)
        socket.send(
          JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }),
        );
    };
    const updateReading = () => {
      term.options.fontSize = readingFontSize();
      term.options.cursorBlink =
        !readOnly && document.documentElement.dataset.reduceMotion !== "true";
      const dark = resolved().theme === "dark";
      term.options.theme = {
        background: dark ? "#0f1215" : "#ffffff",
        foreground: dark ? "#f3f5f7" : "#172027",
        cursor: dark ? "#00cbea" : "#00788c",
      };
      resize();
    };
    updateReading();
    window.addEventListener("wmi-appearance", updateReading);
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
      if (!readOnly && socket.readyState === WebSocket.OPEN)
        socket.send(encoder.encode(data));
    });
    const observer = new ResizeObserver(resize);
    observer.observe(host.current);
    return () => {
      window.removeEventListener("wmi-appearance", updateReading);
      observer.disconnect();
      input.dispose();
      socket.onclose = null;
      socket.close();
      term.dispose();
    };
  }, [id, attempt, path, readOnly]);
  return (
    <div
      className="terminal-host"
      ref={host}
      data-testid="terminal"
      aria-label={readOnly ? "Terminal, read only" : "Terminal"}
    />
  );
}
