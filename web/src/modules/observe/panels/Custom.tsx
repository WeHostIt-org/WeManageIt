// Custom panel: the editor's own HTML, CSS and script, run in Core's
// sandbox frame (docs/design/observe-custom-panels.md). The frame is an
// opaque origin without the viewer's session or any network access; it
// gets the panel's data by message, and may only send back a height, a
// text summary and an error.
import { useEffect, useRef, useState } from "react";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";

export const FRAME_URL = "/panel-frame/v1";

// frameMessage reads a message from the panel's frame, or null when it is
// not one the host accepts.
export function frameMessage(
  data: unknown,
):
  | { type: "ready" }
  | { type: "size"; height: number }
  | { type: "summary"; text: string }
  | { type: "error"; message: string }
  | null {
  if (!data || typeof data !== "object") return null;
  const m = data as Record<string, unknown>;
  switch (m.type) {
    case "ready":
      return { type: "ready" };
    case "size": {
      const h = Number(m.height);
      if (!Number.isFinite(h)) return null;
      return {
        type: "size",
        height: Math.max(40, Math.min(2000, Math.round(h))),
      };
    }
    case "summary":
      return { type: "summary", text: String(m.text ?? "").slice(0, 2000) };
    case "error":
      return { type: "error", message: String(m.message ?? "").slice(0, 500) };
  }
  return null;
}

const theme = () =>
  document.documentElement.dataset.theme === "dark" ? "dark" : "light";

export default function CustomPanel(props: PanelProps) {
  const { frames, options = {}, width, height, title, timeZone } = props;
  const ref = useRef<HTMLIFrameElement>(null);
  const [ready, setReady] = useState(false);
  const [asked, setAsked] = useState<number | null>(null);
  const [summary, setSummary] = useState("");
  const [error, setError] = useState("");
  const hasCode = !!(options.html || options.script);

  useEffect(() => {
    const on = (ev: MessageEvent) => {
      // Only this panel's own frame is listened to.
      if (!ref.current || ev.source !== ref.current.contentWindow) return;
      const m = frameMessage(ev.data);
      if (!m) return;
      if (m.type === "ready") setReady(true);
      else if (m.type === "size") setAsked(m.height);
      else if (m.type === "summary") setSummary(m.text);
      else setError(m.message);
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, []);

  const h = Math.min(asked ?? height, Math.max(height, 40));
  useEffect(() => {
    if (!ready || !ref.current?.contentWindow) return;
    setError("");
    // The frame's origin is opaque, so "*" is the only target that reaches
    // it; the frame checks that the message comes from its parent.
    ref.current.contentWindow.postMessage(
      {
        type: "render",
        html: options.html ?? "",
        css: options.css ?? "",
        script: options.script ?? "",
        options: options.settings ?? {},
        frames: frames.map((f) => ({
          name: f.name,
          refId: f.refId,
          fields: f.fields.map((x) => ({
            name: x.name,
            type: x.type,
            labels: x.labels,
            config: {
              unit: x.config?.unit,
              displayName: x.config?.displayName,
            },
            values: x.values,
          })),
        })),
        width,
        height: h,
        theme: theme(),
        // The panel's own text colour, so text reads on its background.
        textColor: getComputedStyle(ref.current).color,
        timeZone: timeZone ?? "",
      },
      "*",
    );
  }, [ready, frames, options, width, h, timeZone]);

  const rows = frames.reduce(
    (n, f) => n + (f.fields[0]?.values.length ?? 0),
    0,
  );
  return (
    <PanelFigure
      title={title}
      summary={
        summary
          ? `${title}: ${summary}`
          : `${title}: a custom panel with ${frames.length} result${frames.length === 1 ? "" : "s"} and ${rows} rows.`
      }
      frames={frames}
      timeZone={timeZone}
      className="obs-custom"
    >
      {!hasCode ? (
        <p className="obs-empty">
          No code yet. Add HTML and a script in the panel options.
        </p>
      ) : (
        <iframe
          ref={ref}
          className="obs-custom-frame"
          src={FRAME_URL}
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          title={title}
          width={width}
          height={h}
        />
      )}
      {error && (
        <p className="obs-note" role="status">
          The panel's script failed: {error}
        </p>
      )}
    </PanelFigure>
  );
}
