// A tenant's own links and announcements, on its Overview
// (docs/START-PAGE.md "Tenants"). Its Admins and Owners keep them.
import { useState } from "react";
import { ErrorBox, Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { widgetsOf } from "./dialogs";
import Editor from "./Editor";
import { emptyDefinition, type Definition, type Live } from "./types";
import PageView from "./view";
import "./start.css";

type TenantPage = { definition: Definition; version: number };

export default function TenantStart({ canEdit }: { canEdit: boolean }) {
  const read = useList<TenantPage>("/tenant/start", { isEmpty: () => false });
  const [draft, setDraft] = useState<Definition | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const page = read.data;
  if (!page) return null;
  const d = page.definition;
  const nothing =
    d.widgets.length === 0 && d.groups.every((g) => g.tiles.length === 0);
  if (nothing && !canEdit) return null;
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api("/tenant/start", "PUT", {
        definition: draft,
        version: page?.version,
      });
      await read.retry();
      setDraft(null);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  // Announcements are the only widgets a tenant has, and need no reading.
  const live: Live = {
    version: page.version,
    statuses: {},
    auto: [],
    at: "",
    widgets: d.widgets.map((w) => ({
      kind: w.kind,
      title: w.title,
      state: "ok",
      tone: "neutral",
      summary: w.text,
      items: [],
      servers: [],
      events: [],
    })),
  };
  return (
    <Panel
      title="Links"
      className="start-page"
      action={
        draft ? (
          <>
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setDraft(null);
                setError("");
              }}
            >
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy}
              onClick={() => void save()}
            >
              {busy ? "Saving…" : "Save"}
            </button>
          </>
        ) : canEdit ? (
          <button
            type="button"
            onClick={() => setDraft(nothing ? emptyDefinition() : d)}
          >
            Edit Links
          </button>
        ) : undefined
      }
    >
      <ErrorBox error={error} />
      {draft ? (
        <>
          <Field label="Announcement">
            <textarea
              rows={3}
              maxLength={1000}
              value={draft.widgets[0]?.text ?? ""}
              onChange={(e) =>
                setDraft({
                  ...draft,
                  widgets: e.target.value
                    ? [
                        {
                          kind: "announcement",
                          title: "",
                          text: e.target.value,
                        },
                      ]
                    : widgetsOf([], [], ""),
                })
              }
            />
          </Field>
          <Editor definition={draft} onChange={setDraft} tenant />
        </>
      ) : nothing ? (
        <p>Add the links your members open every day.</p>
      ) : (
        <PageView definition={d} live={live} />
      )}
    </Panel>
  );
}
