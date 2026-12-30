// Shares a script, Flow, app or connection type of the workspace with the
// others. Administrators approve it first.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Item, Workspace } from "../workspaces/shared";
import {
  kindNames,
  kinds,
  type Card,
  type Kind,
  type ResourceType,
} from "./shared";

type Choice = { id: string; name: string; description: string };
const itemKind = { script: "action", flow: "flow", app: "app" } as const;

export function ShareComponent({
  workspace,
  onClose,
  onShared,
}: {
  workspace: Workspace;
  onClose: () => void;
  onShared: (card: Card) => void;
}) {
  const [kind, setKind] = useState<Kind>("script"),
    [items, setItems] = useState<Choice[] | null>(null),
    [itemId, setItemId] = useState(""),
    [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [fill, setFill] = useState(""),
    [note, setNote] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setItems(null);
    setItemId("");
    const list: Promise<Choice[]> =
      kind === "resource_type"
        ? api<ResourceType[]>(
            `/resource-types?workspaceId=${workspace.id}`,
          ).then((l) =>
            l
              .filter((t) => !t.builtin && !t.plugin)
              .map((t) => ({ ...t, name: t.title || t.name })),
          )
        : api<Item[]>(
            `/workspaces/${workspace.id}/items?kind=${itemKind[kind]}`,
          );
    list
      .then((l) => live && setItems(l))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [kind, workspace.id]);
  const choose = (id: string) => {
    setItemId(id);
    const i = items?.find((x) => x.id === id);
    setName(i?.name ?? "");
    setDescription(i?.description ?? "");
  };
  const share = () => {
    setBusy(true);
    setError("");
    api<Card>(`/workspaces/${workspace.id}/components`, "POST", {
      kind,
      itemId,
      name,
      description,
      note,
      fill: fill.split("\n").filter((l) => l.trim()),
    })
      .then(onShared)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title="Share a Component" onClose={onClose} wide>
      <form
        className="cn-form cc-form"
        onSubmit={(e) => {
          e.preventDefault();
          share();
        }}
      >
        <ErrorBox error={error} />
        <p className="muted cc-about">
          Every workspace can add it once an administrator approves it.
          Connections, credentials and environment values stay here.
        </p>
        <div className="cn-row">
          <Field label="Kind">
            <select
              value={kind}
              onChange={(e) => setKind(e.target.value as Kind)}
            >
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {kindNames[k]}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Component"
            hint={
              items?.length === 0
                ? "This workspace has none of this kind."
                : undefined
            }
          >
            <select
              value={itemId}
              required
              onChange={(e) => choose(e.target.value)}
            >
              <option value="">{items ? "Choose one" : "Loading…"}</option>
              {items?.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        {kind !== "resource_type" && (
          <Field
            label="Name in the Catalog"
            hint="Sharing the same component again makes its next version."
          >
            <input
              value={name}
              required
              maxLength={80}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        )}
        <Field label="What It Does">
          <textarea
            value={description}
            required
            rows={2}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field
          label="What to Set After Adding"
          hint="Optional, one on each line, such as the channel a message goes to."
        >
          <textarea
            value={fill}
            rows={2}
            onChange={(e) => setFill(e.target.value)}
          />
        </Field>
        <Field label="Note to the Reviewer">
          <textarea
            value={note}
            rows={2}
            maxLength={2000}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !itemId}>
            Share for Review
          </button>
        </div>
      </form>
    </Modal>
  );
}
