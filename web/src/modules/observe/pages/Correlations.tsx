// Correlations (#observe/correlations, administrators): links from a field
// in one source's results to a query on another, such as from a log
// line's trace ID to the trace.
import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message, type User } from "../../../lib/api";
import { currentEdition } from "../../../lib/edition";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Panel, ResourceHeader } from "../../../components/workspace";
import { exploreHash, loadSources, type Datasource } from "./api";
import { LiveForm, useLiveForm, useLoad } from "./common";

type Transform = {
  type: "regex" | "logfmt";
  field: string;
  expression?: string;
  mapValue?: string;
};
type Correlation = {
  id: string;
  sourceUid: string;
  label: string;
  description: string;
  target: { datasourceUid: string; query: Record<string, unknown> };
  transform: Transform[] | null;
  field: string;
  version: number;
};

export default function Correlations(_props: { user: User }) {
  const list = useLoad(() => api<Correlation[]>("/observe/correlations"), [], {
    keys: ["api:/observe/correlations"],
  });
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources"],
  });
  const [editing, setEditing] = useState<Correlation | "new" | null>(null);
  const [error, setError] = useState("");
  const name = (uid: string) =>
    sources.data?.find((s) => s.uid === uid)?.name ?? uid;
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Correlations" }]}
        title="Correlations"
        meta="Links from a field in results to a query on another data source"
        actions={
          <button
            type="button"
            className="primary"
            onClick={() => setEditing("new")}
          >
            <Plus size={16} aria-hidden="true" /> New Correlation
          </button>
        }
      />
      <ErrorBox error={error || list.error} />
      {list.data && list.data.length === 0 && (
        <Empty
          title="No Correlations"
          action={
            <button type="button" onClick={() => setEditing("new")}>
              New Correlation
            </button>
          }
        >
          For example: from the traceId field of {currentEdition().product} logs
          to the trace in {currentEdition().product} traces.
        </Empty>
      )}
      {list.data && list.data.length > 0 && (
        <Panel title="Correlations" meta={String(list.data.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Correlations"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Label</th>
                  <th scope="col">From</th>
                  <th scope="col">Field</th>
                  <th scope="col">To</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.data.map((c) => (
                  <tr key={c.id}>
                    <th scope="row">
                      {c.label}
                      {c.description && (
                        <span className="ox-detail">{c.description}</span>
                      )}
                    </th>
                    <td>{name(c.sourceUid)}</td>
                    <td>
                      <code>{c.field}</code>
                    </td>
                    <td>
                      {name(c.target.datasourceUid)}
                      <span className="ox-detail">
                        <code>{JSON.stringify(c.target.query)}</code>
                      </span>
                    </td>
                    <td>
                      <div className="button-row">
                        <button type="button" onClick={() => setEditing(c)}>
                          Edit
                        </button>
                        <button
                          type="button"
                          onClick={async () => {
                            if (
                              await confirmAction({
                                title: `Delete Correlation “${c.label}”?`,
                                confirmLabel: "Delete Correlation",
                                danger: true,
                              })
                            )
                              api(`/observe/correlations/${c.id}`, "DELETE")
                                .then(() => list.reload())
                                .catch((e) => setError(message(e)));
                          }}
                        >
                          Delete
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <CorrelationForm
          c={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : list.data?.find((x) => x.id === editing.id)
          }
          sources={sources.data ?? []}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void list.reload();
          }}
        />
      )}
    </div>
  );
}

function CorrelationForm({
  c,
  latest,
  sources,
  onClose,
  onSaved,
}: {
  c: Correlation | null;
  latest: Correlation | null | undefined;
  sources: Datasource[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [sourceUid, setSource] = useState(
    c?.sourceUid ?? sources[0]?.uid ?? "",
  );
  const [label, setLabel] = useState(c?.label ?? "");
  const [description, setDescription] = useState(c?.description ?? "");
  const [field, setField] = useState(c?.field ?? "traceId");
  const [targetUid, setTarget] = useState(
    c?.target.datasourceUid ?? "wmi-traces",
  );
  const [query, setQuery] = useState(
    JSON.stringify(c?.target.query ?? { query: "${traceId}" }, null, 2),
  );
  const [transform, setTransform] = useState<Transform[]>(c?.transform ?? []);
  const [sample, setSample] = useState("");
  const [error, setError] = useState("");
  const live = useLiveForm(latest, {
    values: {
      sourceUid,
      label,
      description,
      field,
      targetUid,
      query,
      transform,
    },
    init: (x: Correlation) => ({
      sourceUid: x.sourceUid,
      label: x.label,
      description: x.description,
      field: x.field,
      targetUid: x.target.datasourceUid,
      query: JSON.stringify(x.target.query, null, 2),
      transform: x.transform ?? [],
    }),
    apply: (v) => {
      setSource(v.sourceUid);
      setLabel(v.label);
      setDescription(v.description);
      setField(v.field);
      setTarget(v.targetUid);
      setQuery(v.query);
      setTransform(v.transform);
    },
    version: (x) => x.version,
  });
  let parsed: Record<string, unknown> | null = null;
  try {
    parsed = JSON.parse(query);
  } catch {
    parsed = null;
  }
  // The test pane fills the target query with a sample value.
  let filled: Record<string, unknown> | null = null;
  if (parsed && sample) {
    const v = sample.replace(/["\\]/g, "\\$&");
    try {
      filled = JSON.parse(
        JSON.stringify(parsed)
          .split("${" + field + "}")
          .join(v)
          .split("${__value.raw}")
          .join(v),
      );
    } catch {
      filled = null;
    }
  }
  const save = () => {
    if (!parsed) {
      setError("The target query is not valid JSON.");
      return;
    }
    const body = {
      sourceUid,
      label,
      description,
      field,
      target: { datasourceUid: targetUid, query: parsed },
      transform,
      version: live.base?.version,
    };
    (c
      ? api(`/observe/correlations/${c.id}`, "PUT", body)
      : api("/observe/correlations", "POST", body)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)));
  };
  return (
    <Modal
      title={c ? `Edit ${c.label}` : "New Correlation"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <div className="ox-grid">
          <Field label="Label">
            <input
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              required
              placeholder="Open the trace"
            />
          </Field>
          <Field label="From data source">
            <select
              value={sourceUid}
              onChange={(e) => setSource(e.target.value)}
            >
              {sources.map((s) => (
                <option key={s.uid} value={s.uid}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="On the field">
            <input
              value={field}
              onChange={(e) => setField(e.target.value)}
              required
            />
          </Field>
          <Field label="To data source">
            <select
              value={targetUid}
              onChange={(e) => setTarget(e.target.value)}
            >
              {sources.map((s) => (
                <option key={s.uid} value={s.uid}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field label="Description">
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field
          label="Target query (JSON; ${field} is the value)"
          hint='For example {"expr": "{service=\"${service}\"}"} for logs.'
        >
          <textarea
            rows={4}
            className="ox-mono"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            aria-invalid={!parsed}
          />
        </Field>
        {!parsed && <p className="ox-field-error">Not valid JSON.</p>}
        <fieldset className="ox-pairs">
          <legend>Transformations (extract variables from the field)</legend>
          {transform.map((t, i) => (
            <div className="ox-pair" key={i}>
              <select
                aria-label={`Type of transformation ${i + 1}`}
                value={t.type}
                onChange={(e) =>
                  setTransform(
                    transform.map((x, j) =>
                      j === i
                        ? { ...x, type: e.target.value as Transform["type"] }
                        : x,
                    ),
                  )
                }
              >
                <option value="regex">Regular expression</option>
                <option value="logfmt">logfmt</option>
              </select>
              <input
                aria-label={`Field of transformation ${i + 1}`}
                placeholder="field"
                value={t.field}
                onChange={(e) =>
                  setTransform(
                    transform.map((x, j) =>
                      j === i ? { ...x, field: e.target.value } : x,
                    ),
                  )
                }
              />
              {t.type === "regex" && (
                <input
                  aria-label={`Expression of transformation ${i + 1}`}
                  placeholder="expression"
                  value={t.expression ?? ""}
                  onChange={(e) =>
                    setTransform(
                      transform.map((x, j) =>
                        j === i ? { ...x, expression: e.target.value } : x,
                      ),
                    )
                  }
                />
              )}
              <input
                aria-label={`Variable name of transformation ${i + 1}`}
                placeholder="variable"
                value={t.mapValue ?? ""}
                onChange={(e) =>
                  setTransform(
                    transform.map((x, j) =>
                      j === i ? { ...x, mapValue: e.target.value } : x,
                    ),
                  )
                }
              />
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove transformation ${i + 1}`}
                onClick={() =>
                  setTransform(transform.filter((_, j) => j !== i))
                }
              >
                <Trash2 size={16} />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setTransform([
                ...transform,
                { type: "regex", field, expression: "", mapValue: "" },
              ])
            }
          >
            <Plus size={16} aria-hidden="true" /> Add a Transformation
          </button>
        </fieldset>
        <fieldset className="ox-pairs">
          <legend>Test</legend>
          <Field label={`A sample value of ${field || "the field"}`}>
            <input value={sample} onChange={(e) => setSample(e.target.value)} />
          </Field>
          {filled && (
            <p>
              <code>{JSON.stringify(filled)}</code>{" "}
              <a
                href={exploreHash({
                  ds: targetUid,
                  queries: [
                    { refId: "A", datasource: { uid: targetUid }, ...filled },
                  ],
                })}
                target="_blank"
                rel="noreferrer"
              >
                Try it in Explore
              </a>
            </p>
          )}
        </fieldset>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary">
            {c ? "Save" : "Create the Correlation"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
