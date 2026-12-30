// Text (design §2.1): Markdown or HTML, both sanitized with the allowlist
// sanitizer; code shown as code. The caller has already interpolated
// variables (escaped).
import { useEffect, useMemo, useRef, useState } from "react";
import { PictureViewer } from "../../../components/DiagramViewer";
import { renderMarkdown, sanitizeHtml } from "../lib/sanitize";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";

const plain = (html: string) =>
  html
    .replace(/<[^>]*>/g, " ")
    .replace(/&nbsp;/g, " ")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/\s+/g, " ")
    .trim();

export default function TextPanel(props: PanelProps) {
  const { options = {}, title, height } = props;
  const mode: string = options.mode ?? "markdown";
  const content: string = String(options.content ?? "");
  const html = useMemo(
    () =>
      mode === "html"
        ? sanitizeHtml(content)
        : mode === "markdown"
          ? renderMarkdown(content)
          : "",
    [mode, content],
  );
  // The author's pictures are plain HTML, so they are made into buttons
  // here; one inside a link keeps the link.
  const body = useRef<HTMLDivElement>(null);
  const [picture, setPicture] = useState<{ src: string; alt: string }>();
  useEffect(() => {
    for (const img of body.current?.querySelectorAll("img") ?? []) {
      if (img.closest("a")) continue;
      img.tabIndex = 0;
      img.setAttribute("role", "button");
      img.setAttribute("aria-label", `Enlarge: ${img.alt || "Image"}`);
      img.style.cursor = "zoom-in";
    }
  }, [html]);
  const enlarge = (e: { target: EventTarget; preventDefault(): void }) => {
    const img = e.target;
    if (!(img instanceof HTMLImageElement) || img.closest("a")) return;
    e.preventDefault();
    setPicture({ src: img.src, alt: img.alt || "Image" });
  };
  const text = mode === "code" ? content : plain(html);
  const summary = `${title}: ${text.length > 300 ? text.slice(0, 297) + "…" : text || "no text"}`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[]}
      hideData={false}
      className="obs-text"
    >
      {mode === "code" ? (
        <pre className="obs-text-code" style={{ maxHeight: height }}>
          <code>{content}</code>
        </pre>
      ) : (
        <div
          className="obs-text-body reading"
          style={{ maxHeight: height }}
          ref={body}
          onClick={enlarge}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") enlarge(e);
          }}
          dangerouslySetInnerHTML={{ __html: html }}
        />
      )}
      {picture && (
        <PictureViewer {...picture} onClose={() => setPicture(undefined)} />
      )}
    </PanelFigure>
  );
}
