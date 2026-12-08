import { useEffect, useMemo, useState } from "react";
import { Copy, WandSparkles } from "lucide-react";
import { api, message } from "../../../lib/api";
import { Modal } from "../../../components/ui";
import type { OpenFlow } from "../model";
import Builder, { noSelection } from "./Builder";
import { normalizeGraph, type Graph, type NodeSpec } from "./graph";
import { HelpTip } from "../../../components/HelpTip";

type Conversion = { graph: Graph; problems: string[]; warnings: string[] };

// ConvertPreview shows how an Outline Flow looks as a Builder Flow, and
// converts it. Converting saves a new version; Versions → Restore undoes it.
export function ConvertPreview({
  flowId,
  version,
  dirty,
  definition,
  specs,
  onConverted,
}: {
  flowId?: string;
  version: number;
  dirty: boolean;
  definition: OpenFlow;
  specs: NodeSpec[];
  onConverted: (f: { version: number }) => void;
}) {
  const [preview, setPreview] = useState<Conversion | null>(null);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const byType = useMemo(
    () => Object.fromEntries(specs.map((s) => [s.type, s])),
    [specs],
  );
  // The preview follows the editor's document, unsaved changes included.
  useEffect(() => {
    const t = setTimeout(
      () =>
        void api<Conversion>("/flows/convert", "POST", { definition })
          .then((c) => {
            setPreview({ ...c, graph: normalizeGraph(c.graph) });
            setError("");
          })
          .catch((e) => setError(message(e))),
      250,
    );
    return () => clearTimeout(t);
  }, [definition]);
  async function convert() {
    setBusy(true);
    try {
      const out = await api<Conversion & { flow?: { version: number } }>(
        `/flows/${flowId}/convert`,
        "POST",
        { save: true, version },
      );
      setConfirm(false);
      if (out.flow) onConverted(out.flow);
    } catch (e) {
      setConfirm(false);
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const blocked = !flowId
    ? "Save the Flow first; converting saves a new version of it."
    : dirty
      ? "Save your changes first; converting works on the saved version."
      : preview?.problems.length
        ? "Fix the problems below first."
        : "";
  return (
    <section className="bn-convert" aria-label="Builder preview">
      <div className="bn-convert-head">
        <p>
          This is an Outline Flow. Here is how it looks in the Builder.{" "}
          <HelpTip as="span" doc="flows.builder">
            Converting keeps the current version, so Versions → Restore undoes
            it.
          </HelpTip>
        </p>
        <button
          type="button"
          className="primary"
          disabled={!!blocked || !preview}
          title={blocked || undefined}
          onClick={() => setConfirm(true)}
        >
          <WandSparkles size={16} /> Convert to Builder
        </button>
      </div>
      {blocked && <p className="muted small">{blocked}</p>}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {preview?.problems.length ? (
        <div className="error" role="alert" aria-label="Conversion problems">
          <strong>This Flow does not convert yet:</strong>
          <ul>
            {preview.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      ) : null}
      {preview?.warnings.length ? (
        <div className="notice" aria-label="Conversion warnings">
          <strong>Converting changes these:</strong>
          <ul>
            {preview.warnings.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      ) : null}
      {preview && (
        <div className="bn-run-view">
          <Builder
            key={JSON.stringify(preview.graph.nodes.map((n) => n.id))}
            graph={preview.graph}
            specs={byType}
            specList={specs}
            onChange={() => {}}
            selection={noSelection}
            onSelection={() => {}}
            readOnly
          />
        </div>
      )}
      {confirm && (
        <Modal title="Convert to Builder" onClose={() => setConfirm(false)}>
          <p>
            Saves this Flow as a Builder Flow, version {version + 1}. Version{" "}
            {version} stays under Versions, where Restore brings it back.
            Schedules, Triggers and callers keep working with the new version.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy}
              onClick={() => void convert()}
            >
              <WandSparkles size={16} /> Convert
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}

// OpenFlowJson shows an Outline Flow's document, read-only.
export function OpenFlowJson({ definition }: { definition: OpenFlow }) {
  const text = useMemo(() => JSON.stringify(definition, null, 2), [definition]);
  const [copied, setCopied] = useState("");
  return (
    <section className="bn-json" aria-label="JSON">
      <textarea
        className="mono"
        readOnly
        spellCheck={false}
        aria-label="OpenFlow document"
        value={text}
      />
      <div className="form-actions start">
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              ?.writeText(text)
              .then(() => setCopied("Copied."))
              .catch(() =>
                setCopied(
                  "The browser did not allow copying; select the text and copy it instead.",
                ),
              )
          }
        >
          <Copy size={15} /> Copy
        </button>
        <HelpTip
          as="span"
          doc="flows.builder"
          keep={!!copied}
          className="muted small"
        >
          {copied ||
            "Edit an Outline Flow in the Outline view, or import a document with Import."}
        </HelpTip>
      </div>
    </section>
  );
}
