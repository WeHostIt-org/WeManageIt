import { useEffect, useRef, useState, type ChangeEvent } from "react";
import { ClipboardCopy, Download, Send, Upload } from "lucide-react";
import "./remote.css";
import type { ConnectionState } from "../terminals/TerminalView";
import {
  Display,
  Parser,
  StreamIndexes,
  chunks,
  encode,
  keysym,
  mouseMask,
  type Offered,
} from "./guac-client";

/** The largest file the page offers to send; Core and the access policies
 * may allow less. */
const maxUpload = 512 << 20;

/** GraphicalView shows an RDP or VNC desktop (Remote Access graphical
 * sessions) and sends mouse and keyboard input to it. The clipboard and
 * files go both ways only as the access policies allow: Core refuses the
 * rest and says so here. Nothing from the desktop is downloaded by itself:
 * a file the desktop sends waits for Save. With readOnly (watching another
 * person's session) the page sends nothing but frame acknowledgements, and
 * offers no clipboard or files. */
export default function GraphicalView({
  id,
  name,
  onState,
  path,
  readOnly = false,
}: {
  id: string;
  name: string;
  onState: (state: ConnectionState, detail?: string) => void;
  /** The WebSocket path; the session's own attach when empty. */
  path?: string;
  readOnly?: boolean;
}) {
  const host = useRef<HTMLDivElement>(null),
    frame = useRef<HTMLDivElement>(null),
    socketRef = useRef<WebSocket | null>(null),
    latest = useRef(onState),
    [desktopText, setDesktopText] = useState(""),
    [toSend, setToSend] = useState(""),
    [files, setFiles] = useState<(Offered & { url: string })[]>([]),
    [notice, setNotice] = useState(""),
    [scale, setScale] = useState(1),
    [panel, setPanel] = useState(false),
    indexes = useRef(new StreamIndexes()),
    urls = useRef<string[]>([]);
  latest.current = onState;
  const send = (text: string) => {
    const s = socketRef.current;
    if (s && s.readyState === WebSocket.OPEN)
      s.send(new TextEncoder().encode(text));
  };
  useEffect(() => {
    const root = host.current,
      outer = frame.current;
    if (!root || !outer) return;
    let scaleNow = 1;
    const display = new Display(root, {
      send,
      audio: true,
      onSize: () => fit(),
      onClipboard: (text) => setDesktopText(text.slice(0, 1 << 20)),
      onFile: (f) => {
        const url = URL.createObjectURL(f.blob);
        urls.current.push(url);
        setFiles((list) => [...list.slice(-4), { ...f, url }]);
      },
      onAborted: (reason) => setNotice("A transfer stopped: " + reason),
      onError: (text) => setNotice(text),
    });
    const parser = new Parser((ins) => {
      // An answer to a stream this page opened: an upload waits for it,
      // and a refusal says why.
      if (ins.opcode === "ack") {
        const ok = !ins.args[2] || ins.args[2] === "0";
        indexes.current.answer(ins.args[0], ok);
        if (!ok) setNotice(ins.args[1] || "Refused");
      } else display.handle(ins);
    });
    const fit = () => {
      if (!display.width || !display.height) return;
      const s = Math.min(
        1,
        outer.clientWidth / display.width,
        Math.max(outer.clientHeight, 240) / display.height,
      );
      scaleNow = s > 0 ? s : 1;
      root.style.transform = `scale(${scaleNow})`;
      root.style.transformOrigin = "0 0";
      outer.style.height = Math.ceil(display.height * scaleNow) + "px";
      setScale(scaleNow);
    };
    const scheme = location.protocol === "https:" ? "wss" : "ws";
    const socket = new WebSocket(
      `${scheme}://${location.host}${path || `/api/terminals/${encodeURIComponent(id)}/attach`}`,
      "wmi.terminal.v1",
    );
    socket.binaryType = "arraybuffer";
    socketRef.current = socket;
    const decoder = new TextDecoder();
    let ended = false;
    latest.current("connecting");
    socket.onopen = () => {
      latest.current("connected");
      // The first instruction tells Core the desktop is shown here.
      send(encode("nop"));
      if (readOnly) return;
      const w = Math.floor(outer.clientWidth),
        h = Math.floor(Math.max(outer.clientHeight, 480));
      if (w >= 320) send(encode("size", w, h, 96));
      root.focus();
    };
    socket.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        try {
          parser.push(
            decoder.decode(new Uint8Array(event.data), { stream: true }),
          );
        } catch (e) {
          setNotice((e as Error).message);
          socket.close();
        }
        return;
      }
      try {
        const control = JSON.parse(event.data as string);
        if (control.type === "exit") {
          ended = true;
          latest.current("ended");
        }
      } catch {
        /* ignore malformed control frames */
      }
    };
    socket.onclose = (event) => {
      if (!ended) latest.current("closed", event.reason);
    };
    const point = (e: PointerEvent) => {
      const r = root.getBoundingClientRect();
      const x = Math.round((e.clientX - r.left) / scaleNow),
        y = Math.round((e.clientY - r.top) / scaleNow);
      send(encode("mouse", x, y, mouseMask(e.buttons)));
    };
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = root.getBoundingClientRect();
      const x = Math.round((e.clientX - r.left) / scaleNow),
        y = Math.round((e.clientY - r.top) / scaleNow);
      const b = e.deltaY < 0 ? 8 : 16;
      send(encode("mouse", x, y, b));
      send(encode("mouse", x, y, 0));
    };
    const key = (down: boolean) => (e: KeyboardEvent) => {
      // Ctrl+Alt+Shift gives the keyboard back to the page.
      if (down && e.ctrlKey && e.altKey && e.shiftKey) {
        send(
          encode("key", 0xffe3, 0) +
            encode("key", 0xffe9, 0) +
            encode("key", 0xffe1, 0),
        );
        root.blur();
        return;
      }
      const k = keysym(e);
      if (!k) return;
      e.preventDefault();
      send(encode("key", k, down ? 1 : 0));
    };
    const keydown = key(true),
      keyup = key(false);
    const menu = (e: Event) => e.preventDefault();
    if (!readOnly) {
      root.addEventListener("pointermove", point);
      root.addEventListener("pointerdown", point);
      root.addEventListener("pointerup", point);
      root.addEventListener("wheel", wheel, { passive: false });
      root.addEventListener("keydown", keydown);
      root.addEventListener("keyup", keyup);
    }
    root.addEventListener("contextmenu", menu);
    let timer = 0;
    const observer = new ResizeObserver(() => {
      fit();
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        const w = Math.floor(outer.clientWidth);
        // Core drops this unless the policies let the desktop resize.
        if (w >= 320 && !readOnly)
          send(
            encode(
              "size",
              w,
              Math.floor(Math.max(outer.clientHeight, 480)),
              96,
            ),
          );
      }, 400);
    });
    observer.observe(outer);
    return () => {
      window.clearTimeout(timer);
      observer.disconnect();
      root.removeEventListener("pointermove", point);
      root.removeEventListener("pointerdown", point);
      root.removeEventListener("pointerup", point);
      root.removeEventListener("wheel", wheel);
      root.removeEventListener("keydown", keydown);
      root.removeEventListener("keyup", keyup);
      root.removeEventListener("contextmenu", menu);
      socket.onclose = null;
      socket.close();
      socketRef.current = null;
      display.dispose();
    };
  }, [id, path, readOnly]);
  useEffect(
    () => () => {
      for (const u of urls.current) URL.revokeObjectURL(u);
    },
    [],
  );

  function sendClipboard() {
    const text = toSend.slice(0, 1 << 20);
    if (!text) return;
    const s = indexes.current.take();
    if (s === null) {
      setNotice("Too many transfers at once; wait for one to finish.");
      return;
    }
    send(encode("clipboard", s, "text/plain"));
    for (const b of chunks(new TextEncoder().encode(text)))
      send(encode("blob", s, b));
    send(encode("end", s));
    indexes.current.release(s);
    setNotice(
      "Sent to the desktop's clipboard, if the access policies allow it.",
    );
  }
  async function upload(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (file.size > maxUpload) {
      setNotice("That file is too large to send from the browser.");
      return;
    }
    const s = indexes.current.take();
    if (s === null) {
      setNotice("Too many transfers at once; wait for one to finish.");
      return;
    }
    const safe = file.name.replace(/[\\/\u0000-\u001f]/g, "_").slice(0, 120);
    // Each part waits for the desktop's answer to the one before, so a
    // refusal or a limit stops the upload, and several run side by side.
    try {
      send(encode("file", s, "application/octet-stream", safe));
      if (!(await indexes.current.wait(s))) return;
      const bytes = new Uint8Array(await file.arrayBuffer());
      for (const b of chunks(bytes)) {
        send(encode("blob", s, b));
        if (!(await indexes.current.wait(s))) return;
      }
      send(encode("end", s));
      setNotice(`Sent ${safe}.`);
    } finally {
      indexes.current.release(s);
    }
  }

  return (
    <div className="graphical">
      <div className="graphical-tools">
        {!readOnly && (
          <button onClick={() => setPanel((p) => !p)} aria-expanded={panel}>
            <ClipboardCopy size={16} aria-hidden="true" />
            Clipboard and Files
          </button>
        )}
        {scale < 1 && (
          <span className="muted">Shown at {Math.round(scale * 100)}%</span>
        )}
        {notice && (
          <span className="graphical-notice" role="status">
            {notice}
          </span>
        )}
      </div>
      {panel && !readOnly && (
        <div className="graphical-panel">
          <label>
            <span>From the Desktop</span>
            <textarea readOnly value={desktopText} rows={3} />
          </label>
          <button
            disabled={!desktopText}
            onClick={() => void navigator.clipboard?.writeText(desktopText)}
          >
            <ClipboardCopy size={16} aria-hidden="true" />
            Copy Text
          </button>
          <label>
            <span>To the Desktop</span>
            <textarea
              value={toSend}
              rows={3}
              onChange={(e) => setToSend(e.target.value)}
            />
          </label>
          <button disabled={!toSend} onClick={sendClipboard}>
            <Send size={16} aria-hidden="true" />
            Send Text
          </button>
          <label className="graphical-upload">
            <Upload size={16} aria-hidden="true" />
            <span>Send a File</span>
            <input type="file" onChange={(e) => void upload(e)} />
          </label>
          {files.length > 0 && (
            <ul className="graphical-files" aria-label="Files the desktop sent">
              {files.map((f) => (
                <li key={f.url}>
                  <span>{f.name}</span>
                  <a className="button" href={f.url} download={f.name}>
                    <Download size={16} aria-hidden="true" />
                    Save
                  </a>
                </li>
              ))}
            </ul>
          )}
          <p className="help-text">
            The clipboard and files pass only when the access policies allow
            them, within their size limits. Each copy and file is recorded in
            the audit trail; recordings never keep them.
          </p>
        </div>
      )}
      <div className="graphical-frame" ref={frame}>
        <div
          className="graphical-desktop"
          ref={host}
          tabIndex={0}
          role="application"
          aria-label={
            readOnly
              ? "Desktop of " + name + ", watched read only"
              : "Desktop of " +
                name +
                ". Keyboard input goes to the desktop while it has focus; press Ctrl+Alt+Shift to leave it."
          }
          data-testid="graphical"
        />
      </div>
    </div>
  );
}
