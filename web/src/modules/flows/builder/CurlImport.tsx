import { useMemo, useState } from "react";
import { FileInput } from "lucide-react";
import { Modal } from "../../../components/ui";
import { CURL_PARAMS, parseCurl } from "./curl";
import type { GraphNode } from "./graph";

export const CURL_TYPE = "core.http";

// ImportCurl fills an HTTP Request node from a pasted cURL command, as one
// change to undo. Credentials in the command are left out (curl.ts).
export function ImportCurl({
  node,
  onChange,
}: {
  node: GraphNode;
  onChange: (n: GraphNode, key?: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const result = useMemo(() => {
    if (!text.trim()) return null;
    try {
      return { ok: parseCurl(text) };
    } catch (e) {
      return { error: e instanceof Error ? e.message : String(e) };
    }
  }, [text]);
  const ok = result && "ok" in result ? result.ok : null;
  function apply() {
    if (!ok) return;
    const parameters = { ...(node.parameters ?? {}) };
    for (const k of CURL_PARAMS) delete parameters[k];
    Object.assign(parameters, ok.parameters);
    onChange({ ...node, parameters }, "curl:" + node.id + ":" + Date.now());
    setOpen(false);
    setText("");
  }
  const p = ok?.parameters;
  const count = (v: unknown) => (Array.isArray(v) ? v.length : 0);
  return (
    <>
      <button
        type="button"
        className="ghost nd-curl"
        title="Fill the method, URL, query, headers and body from a cURL command"
        onClick={() => setOpen(true)}
      >
        <FileInput size={14} /> Import cURL
      </button>
      {open && (
        <Modal title="Import cURL" onClose={() => setOpen(false)}>
          {/* Not a form: the Flow editor around it is one. */}
          <div>
            <div className="field">
              <label htmlFor={"curl-" + node.id}>cURL command</label>
              <textarea
                id={"curl-" + node.id}
                className="mono"
                rows={8}
                spellCheck={false}
                autoFocus
                placeholder={`curl https://api.example.com/orders -H 'Accept: application/json'`}
                value={text}
                aria-invalid={!!result && !ok}
                onChange={(e) => setText(e.target.value)}
              />
              <small>
                Replaces this node's method, URL, query parameters, headers and
                body. Secrets in the command are left out; use a Credential for
                them.
              </small>
            </div>
            {result && !ok && (
              <p className="error small" role="alert">
                {"error" in result ? result.error : ""}
              </p>
            )}
            {p && (
              <div className="nd-curl-preview small" role="status">
                <p className="mono">
                  <strong>{String(p.method)}</strong> {String(p.url)}
                </p>
                <p className="muted">
                  {count(p.query)} query{" "}
                  {count(p.query) === 1 ? "parameter" : "parameters"} ·{" "}
                  {count(p.headers)}{" "}
                  {count(p.headers) === 1 ? "header" : "headers"} · body:{" "}
                  {String(p.bodyType)}
                </p>
                {ok.notices.map((n) => (
                  <p key={n} className="warn">
                    {n}
                  </p>
                ))}
              </div>
            )}
            <div className="form-actions">
              <button type="button" onClick={() => setOpen(false)}>
                Cancel
              </button>
              <button
                type="button"
                className="primary"
                disabled={!ok}
                onClick={apply}
              >
                <FileInput size={16} /> Import
              </button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}
