// SaveToLibrary keeps an AI Agent's settings and tools as a configuration
// that other Flows can use.
import { useState } from "react";
import { createPortal } from "react-dom";
import { BookmarkPlus } from "lucide-react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { api, message } from "../../lib/api";
import type { Graph, GraphNode } from "../flows/builder/graph";
import type { SavedAgent } from "./library";

export function SaveToLibrary({
  graph,
  node,
  workspaceId,
}: {
  graph: Graph;
  node: GraphNode;
  workspaceId: string;
}) {
  const [open, setOpen] = useState(false),
    [name, setName] = useState(node.name),
    [description, setDescription] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState("");
  return (
    <div className="field">
      <button
        type="button"
        onClick={() => {
          setName(node.name);
          setSaved("");
          setError("");
          setOpen(true);
        }}
      >
        <BookmarkPlus size={15} aria-hidden="true" /> Save to Agent Library
      </button>
      {saved && (
        <p className="success small" role="status">
          Saved as {saved}. Other Flows choose it under Configuration.
        </p>
      )}
      {/* Outside the Flow's own form, which a form cannot be inside. */}
      {open &&
        createPortal(
          <Modal title="Save to Agent Library" onClose={() => setOpen(false)}>
            <form
              className="cn-form"
              onSubmit={(e) => {
                e.preventDefault();
                e.stopPropagation();
                setBusy(true);
                api<SavedAgent>("/agent-library/configurations", "POST", {
                  workspaceId,
                  name,
                  description,
                  graph,
                  node: node.id,
                })
                  .then((a) => {
                    setSaved(a.name);
                    setOpen(false);
                  })
                  .catch((err) => setError(message(err)))
                  .finally(() => setBusy(false));
              }}
            >
              <ErrorBox error={error} />
              <p className="muted small">
                Keeps the model, system prompt, limits and tools. The prompt and
                the memory stay with each Flow.
              </p>
              <Field label="Name">
                <input
                  value={name}
                  maxLength={80}
                  required
                  onChange={(e) => setName(e.target.value)}
                />
              </Field>
              <Field label="Description">
                <input
                  value={description}
                  maxLength={300}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </Field>
              <div className="form-actions">
                <button type="button" onClick={() => setOpen(false)}>
                  Cancel
                </button>
                <button className="primary" disabled={busy || !name.trim()}>
                  {busy ? "Saving…" : "Save"}
                </button>
              </div>
            </form>
          </Modal>,
          document.body,
        )}
    </div>
  );
}
