import { Enlargeable } from "../../components/DiagramViewer";
import { pickerWorkspaceId } from "./SchemaForm";
import { Fragment, type ReactNode } from "react";
import { Download } from "lucide-react";
import { TableWrap } from "../../components/ui";

// Rich results: what a script's main function returned.
//   [{...}, ...]                      a table, one row per object
//   {"table-row": [[cols], [..]]}     a table from rows
//   {"table-col": {col: [..]}}        a table from columns
//   {"html": "..."}                   HTML, sandboxed: no scripts or network
//   {"markdown": "..."}               Markdown
//   {"png"|"jpeg"|"gif"|"webp": b64}  an image; {"svg": "<svg..."} too
//   {"file": {"content": b64, "filename": "x"}}  a download
//   {"error": {"message": "..."}}     an error
//   {"render_all": [...]}             several of these
// Anything else shows as JSON.

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj =>
  !!v && typeof v === "object" && !Array.isArray(v);
const cellText = (v: unknown) =>
  v === null || v === undefined
    ? ""
    : typeof v === "object"
      ? JSON.stringify(v)
      : String(v);

function Table({ columns, rows }: { columns: string[]; rows: unknown[][] }) {
  return (
    <TableWrap className="result-table">
      <table aria-label="Result table">
        <thead>
          <tr>
            {columns.map((c, i) => (
              <th key={i}>{c}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              {columns.map((_, j) => (
                <td key={j}>{cellText(r[j])}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      <small className="muted">
        {rows.length} row{rows.length === 1 ? "" : "s"}
      </small>
    </TableWrap>
  );
}

// Inline Markdown: code, bold, italic and http(s) links.
function inline(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  const pattern =
    /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*]+\*|_[^_]+_)|\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g;
  let last = 0,
    m: RegExpExecArray | null,
    k = 0;
  while ((m = pattern.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    if (m[1]) out.push(<code key={k++}>{m[1].slice(1, -1)}</code>);
    else if (m[2]) out.push(<strong key={k++}>{m[2].slice(2, -2)}</strong>);
    else if (m[3]) out.push(<em key={k++}>{m[3].slice(1, -1)}</em>);
    else
      out.push(
        <a key={k++} href={m[5]} target="_blank" rel="noreferrer noopener">
          {m[4]}
        </a>,
      );
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

// Markdown renders headings, paragraphs, lists, quotes and code blocks as
// React elements, never as HTML.
export function Markdown({ source }: { source: string }) {
  const blocks: ReactNode[] = [];
  const lines = source.replace(/\r/g, "").split("\n");
  for (let i = 0; i < lines.length;) {
    const line = lines[i];
    if (line.startsWith("```")) {
      const code: string[] = [];
      for (i++; i < lines.length && !lines[i].startsWith("```"); i++)
        code.push(lines[i]);
      i++;
      blocks.push(<pre key={i}>{code.join("\n")}</pre>);
      continue;
    }
    const heading = /^(#{1,4})\s+(.*)$/.exec(line);
    if (heading) {
      const level = Math.min(heading[1].length + 2, 6);
      const H = ("h" + level) as "h3";
      blocks.push(<H key={i}>{inline(heading[2])}</H>);
      i++;
      continue;
    }
    if (/^\s*([-*]|\d+\.)\s+/.test(line)) {
      const ordered = /^\s*\d+\./.test(line);
      const items: string[] = [];
      for (; i < lines.length && /^\s*([-*]|\d+\.)\s+/.test(lines[i]); i++)
        items.push(lines[i].replace(/^\s*([-*]|\d+\.)\s+/, ""));
      const L = ordered ? "ol" : "ul";
      blocks.push(
        <L key={i}>
          {items.map((t, j) => (
            <li key={j}>{inline(t)}</li>
          ))}
        </L>,
      );
      continue;
    }
    if (line.startsWith(">")) {
      const quote: string[] = [];
      for (; i < lines.length && lines[i].startsWith(">"); i++)
        quote.push(lines[i].replace(/^>\s?/, ""));
      blocks.push(<blockquote key={i}>{inline(quote.join(" "))}</blockquote>);
      continue;
    }
    if (!line.trim()) {
      i++;
      continue;
    }
    const para: string[] = [];
    for (
      ;
      i < lines.length &&
      lines[i].trim() &&
      !/^(#|```|>|\s*([-*]|\d+\.)\s)/.test(lines[i]);
      i++
    )
      para.push(lines[i]);
    blocks.push(<p key={i}>{inline(para.join(" "))}</p>);
  }
  return <div className="result-markdown">{blocks}</div>;
}

// The HTML runs in a sandbox without scripts, forms, navigation or
// network access; it cannot reach the app or its session.
function Html({ html }: { html: string }) {
  const doc =
    `<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src data:">` +
    `<style>html{color-scheme:light;background:Canvas;color:CanvasText}body{font-family:system-ui,sans-serif;margin:8px}</style>` +
    html;
  return (
    <iframe
      className="result-html"
      title="HTML result"
      sandbox=""
      srcDoc={doc}
      referrerPolicy="no-referrer"
    />
  );
}

const images: Record<string, string> = {
  png: "image/png",
  jpeg: "image/jpeg",
  jpg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
};

function Display({ value }: { value: unknown }): ReactNode {
  if (value === null || value === undefined)
    return <p className="muted">No result.</p>;
  if (typeof value === "string")
    return <pre className="result-text">{value}</pre>;
  if (typeof value !== "object")
    return <p className="result-scalar">{String(value)}</p>;
  if (Array.isArray(value)) {
    if (value.length > 0 && value.every(isObj)) {
      const columns: string[] = [];
      for (const row of value as Obj[])
        for (const k of Object.keys(row))
          if (!columns.includes(k)) columns.push(k);
      return (
        <Table
          columns={columns}
          rows={(value as Obj[]).map((r) => columns.map((c) => r[c]))}
        />
      );
    }
    return <pre className="result-text">{JSON.stringify(value, null, 2)}</pre>;
  }
  const o = value as Obj;
  const keys = Object.keys(o);
  // A file reference in the workspace's storage.
  if (
    typeof o.s3 === "string" &&
    keys.every((k) => ["s3", "size", "contentType", "filename"].includes(k))
  )
    return (
      <a
        className="icon-link"
        download
        href={`/api/workspaces/${pickerWorkspaceId()}/storage/file?key=${encodeURIComponent(o.s3)}`}
      >
        <Download size={16} />
        {o.s3}
      </a>
    );
  if (keys.length === 1) {
    const [k] = keys,
      v = o[k];
    if (k === "table-row" && Array.isArray(v) && Array.isArray(v[0]))
      return (
        <Table
          columns={(v[0] as unknown[]).map(String)}
          rows={v.slice(1) as unknown[][]}
        />
      );
    if (k === "table-col" && isObj(v)) {
      const columns = Object.keys(v);
      const length = Math.max(
        0,
        ...columns.map((c) =>
          Array.isArray(v[c]) ? (v[c] as unknown[]).length : 0,
        ),
      );
      return (
        <Table
          columns={columns}
          rows={Array.from({ length }, (_, i) =>
            columns.map((c) =>
              Array.isArray(v[c]) ? (v[c] as unknown[])[i] : undefined,
            ),
          )}
        />
      );
    }
    if (k === "html" && typeof v === "string") return <Html html={v} />;
    if (k === "markdown" && typeof v === "string")
      return <Markdown source={v} />;
    if (images[k] && typeof v === "string")
      return (
        <Enlargeable
          className="result-image"
          alt="Result"
          decoding="async"
          src={`data:${images[k]};base64,${v}`}
        />
      );
    if (k === "svg" && typeof v === "string")
      return (
        <Enlargeable
          className="result-image"
          alt="Result"
          decoding="async"
          src={"data:image/svg+xml;charset=utf-8," + encodeURIComponent(v)}
        />
      );
    if (k === "file" && isObj(v) && typeof v.content === "string") {
      const name = typeof v.filename === "string" ? v.filename : "result";
      return (
        <a
          className="icon-link"
          download={name}
          href={"data:application/octet-stream;base64," + v.content}
        >
          <Download size={16} />
          {name}
        </a>
      );
    }
    if (k === "error")
      return (
        <div className="error" role="alert">
          {isObj(v) && typeof v.message === "string" ? v.message : cellText(v)}
        </div>
      );
    if (k === "render_all" && Array.isArray(v))
      return (
        <>
          {v.map((part, i) => (
            <Fragment key={i}>
              <Display value={part} />
            </Fragment>
          ))}
        </>
      );
  }
  return <pre className="result-text">{JSON.stringify(value, null, 2)}</pre>;
}

export default function ResultView({ result }: { result: unknown }) {
  return (
    <section className="result-view" aria-label="Result">
      <Display value={result} />
    </section>
  );
}
