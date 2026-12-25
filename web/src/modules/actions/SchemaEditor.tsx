import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import SchemaForm, { defaults, names, type InputSchema } from "./SchemaForm";
import { HelpTip } from "../../components/HelpTip";

const kinds = ["string", "number", "integer", "boolean", "object", "array"];
const formats: [string, string][] = [
  ["", "Plain"],
  ["textarea", "Long text"],
  ["code", "Code"],
  ["password", "Hidden"],
  ["date", "Date"],
  ["date-time", "Date and time"],
  ["time", "Time"],
  ["email", "Email"],
  ["uri", "URL"],
  ["file", "File (uploaded to the workspace's storage; an object)"],
];
const pickers: [string, string][] = [
  ["", "None"],
  ["secret", "Shared secret (its value is passed)"],
  ["environment", "Server"],
  ["stack", "Compose Stack"],
  ["repository", "Git repository"],
  ["checkout", "Checkout"],
  ["build", "Image build"],
  ["procedure", "Procedure"],
  ["action", "Action"],
  ["schedule", "Schedule"],
  ["registry", "Registry"],
  ["connection:postgresql", "PostgreSQL resource (its fields are passed)"],
  ["connection:mysql", "MySQL resource"],
  ["connection:mssql", "SQL Server resource"],
  ["connection:s3", "S3 bucket resource"],
  ["connection:http", "HTTP API resource"],
  ["connection:aws", "AWS credentials resource"],
];

function parseDefault(text: string, type?: string): unknown {
  if (text.trim() === "") return undefined;
  if (type === "string") return text;
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

// SchemaEditor customizes an Action's inputs: labels, descriptions,
// defaults, required fields, formats, choices and pickers. Inputs read
// from main() keep their names and order; others can be added. Nested
// objects and lists are edited as JSON Schema.
export default function SchemaEditor({
  schema,
  inferred,
  onChange,
  context = "action",
}: {
  schema: InputSchema | null;
  inferred: { supported: boolean; main: boolean };
  onChange: (s: InputSchema) => void;
  // context is "flow" for a Flow's inputs, which steps read as flow_input,
  // and "resource" for a resource type's fields.
  context?: "action" | "flow" | "resource";
}) {
  const s: InputSchema = schema ?? { type: "object", properties: {} };
  const [raw, setRaw] = useState(false),
    [text, setText] = useState(""),
    [error, setError] = useState(""),
    [preview, setPreview] = useState<Record<string, unknown>>({}),
    [added, setAdded] = useState("");
  const update = (name: string, patch: Partial<InputSchema>) => {
    const p = { ...s.properties![name], ...patch };
    for (const k of Object.keys(patch) as (keyof InputSchema)[])
      if (patch[k] === undefined || patch[k] === "") delete p[k];
    onChange({ ...s, properties: { ...s.properties, [name]: p } });
  };
  const setRequired = (name: string, on: boolean) =>
    onChange({
      ...s,
      required: on
        ? [...(s.required ?? []), name]
        : (s.required ?? []).filter((r) => r !== name),
    });
  return (
    <div className="schema-editor">
      <HelpTip
        doc="actions"
        keep={context === "resource"}
        className="muted small"
      >
        {/* A saved schema already says whether it came from main(), before
            the editor's own inference answers. */}
        {context === "flow"
          ? "Add the Flow's inputs here."
          : context === "resource"
            ? "Hidden fields are secret: sealed on Core and never shown again."
            : inferred.main || s["x-wmi-main"]
              ? "Inputs are read from the script's parameters as you type; customize them here."
              : inferred.supported
                ? "Add a main function (or parameter block) to read inputs from the script, or add inputs here. Runs get them in WMI_ARGS."
                : "Add inputs here; runs get them in WMI_ARGS and /work/args.json."}
      </HelpTip>
      <div className="segmented" role="group" aria-label="Inputs editor">
        <button
          type="button"
          aria-pressed={!raw}
          onClick={() => {
            if (raw) {
              try {
                onChange(JSON.parse(text));
                setError("");
              } catch {
                setError("Fix the JSON Schema first");
                return;
              }
            }
            setRaw(false);
          }}
        >
          Fields
        </button>
        <button
          type="button"
          aria-pressed={raw}
          onClick={() => {
            setText(JSON.stringify(s, null, 2));
            setRaw(true);
          }}
        >
          JSON Schema
        </button>
      </div>
      {raw ? (
        <label className="field">
          <span className="field-label">Inputs as JSON Schema</span>
          <textarea
            className="actions-arguments"
            rows={14}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              try {
                onChange(JSON.parse(e.target.value));
                setError("");
              } catch {
                setError("Not valid JSON yet");
              }
            }}
          />
        </label>
      ) : (
        <>
          {names(s).length === 0 && <p className="muted">No inputs yet.</p>}
          {names(s).map((name) => {
            const p = s.properties![name];
            const inferredField = p["x-wmi-inferred"];
            return (
              <fieldset
                className="schema-field"
                key={name}
                aria-label={"Input " + name}
              >
                <legend>
                  <code>{name}</code>
                  {inferredField && (
                    <small className="muted"> from the script</small>
                  )}
                </legend>
                <div className="schema-field-grid">
                  <label className="field">
                    <span className="field-label">Type</span>
                    <select
                      value={p.type ?? ""}
                      disabled={inferredField && !!p.type}
                      onChange={(e) =>
                        update(name, {
                          type: (e.target.value ||
                            undefined) as InputSchema["type"],
                        })
                      }
                    >
                      <option value="">Any</option>
                      {kinds.map((k) => (
                        <option key={k}>{k}</option>
                      ))}
                    </select>
                  </label>
                  <label className="field">
                    <span className="field-label">Label</span>
                    <input
                      value={p.title ?? ""}
                      placeholder={name}
                      onChange={(e) => update(name, { title: e.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span className="field-label">Default</span>
                    <input
                      value={
                        p.default === undefined
                          ? ""
                          : typeof p.default === "string"
                            ? p.default
                            : JSON.stringify(p.default)
                      }
                      onChange={(e) =>
                        update(name, {
                          default: parseDefault(e.target.value, p.type),
                        })
                      }
                    />
                  </label>
                  <label className="field">
                    <span className="field-label">Shown as</span>
                    <select
                      value={p.format ?? ""}
                      onChange={(e) => update(name, { format: e.target.value })}
                    >
                      {formats.map(([v, l]) => (
                        <option key={v} value={v}>
                          {l}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className="field">
                    <span className="field-label">Picker</span>
                    <select
                      value={p["x-wmi-resource"] ?? ""}
                      onChange={(e) =>
                        update(name, { "x-wmi-resource": e.target.value })
                      }
                    >
                      {pickers.map(([v, l]) => (
                        <option key={v} value={v}>
                          {l}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className="field">
                    <span className="field-label">Choices</span>
                    <input
                      value={(p.enum ?? []).map(String).join(", ")}
                      placeholder="a, b, c"
                      onChange={(e) =>
                        update(name, {
                          enum: e.target.value.trim()
                            ? e.target.value
                                .split(",")
                                .map((x) => x.trim())
                                .filter(Boolean)
                                .map((x) =>
                                  p.type === "number" || p.type === "integer"
                                    ? Number(x)
                                    : x,
                                )
                            : undefined,
                        })
                      }
                    />
                  </label>
                </div>
                <label className="field">
                  <span className="field-label">Description</span>
                  <input
                    value={p.description ?? ""}
                    onChange={(e) =>
                      update(name, { description: e.target.value })
                    }
                  />
                </label>
                <div className="schema-field-actions">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={s.required?.includes(name) ?? false}
                      onChange={(e) => setRequired(name, e.target.checked)}
                    />
                    Required
                  </label>
                  {!inferredField && (
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Remove input " + name}
                      onClick={() => {
                        const properties = { ...s.properties };
                        delete properties[name];
                        onChange({
                          ...s,
                          properties,
                          required: (s.required ?? []).filter(
                            (r) => r !== name,
                          ),
                          "x-wmi-order": (s["x-wmi-order"] ?? []).filter(
                            (n) => n !== name,
                          ),
                        });
                      }}
                    >
                      <Trash2 size={16} />
                    </button>
                  )}
                </div>
              </fieldset>
            );
          })}
          {!inferred.main && (
            <div className="schema-add">
              <label className="field">
                <span className="field-label">New input name</span>
                <input
                  value={added}
                  placeholder="target"
                  onChange={(e) => setAdded(e.target.value)}
                />
              </label>
              <button
                type="button"
                disabled={
                  !/^[A-Za-z_$][A-Za-z0-9_$-]*$/.test(added) ||
                  !!s.properties?.[added]
                }
                onClick={() => {
                  onChange({
                    ...s,
                    type: "object",
                    properties: {
                      ...s.properties,
                      [added]: { type: "string" },
                    },
                    "x-wmi-order": [...(s["x-wmi-order"] ?? names(s)), added],
                  });
                  setAdded("");
                }}
              >
                <Plus size={16} />
                Add Input
              </button>
            </div>
          )}
        </>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {names(s).length > 0 && (
        <section className="schema-preview" aria-label="Form preview">
          <h4>Form Preview</h4>
          <SchemaForm
            schema={s}
            value={defaults(s, preview)}
            onChange={setPreview}
          />
        </section>
      )}
    </div>
  );
}
