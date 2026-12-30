import { Enlargeable } from "../../../components/DiagramViewer";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { useEffect, useState } from "react";
import { Download, FileText } from "lucide-react";
import { bytes } from "../../../components/workspace";
import { failure, message } from "../../../lib/api";
import { delimitedRows, fileURL, previewKind, type ItemFile } from "./items";

// Text previews read at most this much of a file; tables show at most
// PREVIEW_ROWS rows of a CSV or TSV.
const PREVIEW_BYTES = 256 << 10;
const PREVIEW_ROWS = 100;

type At = { job?: string; flowId?: string };

// FilesView lists the items' files and previews the one chosen: images,
// PDF, audio and video as they are, text as text (CSV and TSV as a table,
// JSON formatted), and anything else by its details, with a download.
export default function FilesView({
  files,
  at,
}: {
  files: ItemFile[];
  at: At;
}) {
  const [chosen, setChosen] = useState(0);
  const file = files[Math.min(chosen, files.length - 1)];
  if (!file) return <p className="muted small">The items have no files.</p>;
  return (
    <div className="nd-files">
      <ul className="nd-file-list" aria-label="Files">
        {files.map((f, i) => (
          <li key={f.item + "/" + f.name}>
            <button
              type="button"
              aria-pressed={f === file}
              className={f === file ? "active" : ""}
              onClick={() => setChosen(i)}
            >
              <FileText size={14} aria-hidden="true" />
              <span className="nd-file-name">{f.ref.fileName || f.name}</span>
              <span className="muted small">
                Item {f.item + 1} · {f.name} · {bytes(f.ref.size)}
              </span>
            </button>
          </li>
        ))}
      </ul>
      <FilePreview key={file.ref.id} file={file} at={at} />
    </div>
  );
}

function FilePreview({ file, at }: { file: ItemFile; at: At }) {
  const { ref } = file;
  const kind = previewKind(ref.mimeType);
  const url = fileURL(ref, at, true);
  return (
    <section className="nd-file" aria-label={"Preview of " + ref.fileName}>
      <header>
        <div>
          <strong>{ref.fileName || file.name}</strong>
          <span className="muted small">
            {ref.mimeType || "Unknown type"} · {bytes(ref.size)}
          </span>
        </div>
        <a className="button" href={fileURL(ref, at)} download={ref.fileName}>
          <Download size={14} aria-hidden="true" /> Download
        </a>
      </header>
      {kind === "image" && (
        <Enlargeable
          className="nd-file-media"
          src={url}
          alt={ref.fileName}
          loading="lazy"
          decoding="async"
        />
      )}
      {kind === "pdf" && (
        <iframe className="nd-file-frame" src={url} title={ref.fileName} />
      )}
      {kind === "audio" && <audio controls src={url} preload="metadata" />}
      {kind === "video" && (
        <video
          className="nd-file-media"
          controls
          src={url}
          preload="metadata"
        />
      )}
      {kind === "text" && <TextPreview url={url} mimeType={ref.mimeType} />}
      {kind === "" && (
        <p className="muted small">
          There is no preview for this type of file. Download it to open it.
        </p>
      )}
    </section>
  );
}

// TextPreview reads the start of a text file.
function TextPreview({ url, mimeType }: { url: string; mimeType: string }) {
  const [text, setText] = useState<string | null>(null);
  const [cut, setCut] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    const abort = new AbortController();
    (async () => {
      try {
        const res = await fetch(url, {
          credentials: "same-origin",
          signal: abort.signal,
        });
        if (!res.ok || !res.body) {
          const body = await res.json().catch(() => ({}));
          throw failure(
            body.error || `The file could not be read (HTTP ${res.status}).`,
            body,
            res.headers,
          );
        }
        const reader = res.body.getReader();
        const parts: Uint8Array[] = [];
        let size = 0;
        let more = false;
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          parts.push(value);
          size += value.length;
          if (size >= PREVIEW_BYTES) {
            more = true;
            await reader.cancel();
            break;
          }
        }
        const all = new Uint8Array(Math.min(size, PREVIEW_BYTES));
        let at = 0;
        for (const p of parts) {
          const n = Math.min(p.length, all.length - at);
          all.set(p.subarray(0, n), at);
          at += n;
        }
        setText(new TextDecoder().decode(all));
        setCut(more);
      } catch (e) {
        if (!abort.signal.aborted)
          setError(e instanceof Error ? message(e) : String(e));
      }
    })();
    return () => abort.abort();
  }, [url]);
  if (error) return <p className="error small">{error}</p>;
  if (text === null)
    return <LoadingPlaceholder label="Loading the preview…" kind="dialog" />;
  const t = mimeType.toLowerCase();
  const note = cut && (
    <p className="muted small">
      Showing the first {bytes(PREVIEW_BYTES)}. Download the file to see all of
      it.
    </p>
  );
  if (t.startsWith("text/csv") || t.startsWith("text/tab-separated-values")) {
    const rows = delimitedRows(
      text,
      t.startsWith("text/csv") ? "," : "\t",
      PREVIEW_ROWS + 1,
    );
    const [head, ...body] = rows;
    return (
      <>
        <div className="nd-table">
          <table>
            <thead>
              <tr>
                {head?.map((h, i) => (
                  <th key={i}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {body.slice(0, PREVIEW_ROWS).map((r, i) => (
                <tr key={i}>
                  {r.map((c, j) => (
                    <td key={j}>{c}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {(body.length > PREVIEW_ROWS || cut) && (
          <p className="muted small">
            Showing the first {Math.min(body.length, PREVIEW_ROWS)} rows.
            Download the file to see all of them.
          </p>
        )}
      </>
    );
  }
  let shown = text;
  if (!cut && (t.startsWith("application/json") || t.endsWith("+json")))
    try {
      shown = JSON.stringify(JSON.parse(text), null, 2);
    } catch {
      // Not valid JSON: shown as it is.
    }
  return (
    <>
      <pre className="nd-json" tabIndex={0} aria-label="File contents">
        {shown}
      </pre>
      {note}
    </>
  );
}
