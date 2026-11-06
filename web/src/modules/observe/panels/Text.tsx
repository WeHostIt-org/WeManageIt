// Text (design §2.1): Markdown or HTML, both sanitized with the allowlist
// sanitizer; code shown as code. The caller has already interpolated
// variables (escaped).
import { useMemo } from "react";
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
          dangerouslySetInnerHTML={{ __html: html }}
        />
      )}
    </PanelFigure>
  );
}
