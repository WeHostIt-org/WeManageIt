import { useEffect, useState } from "react";
import type { Environment } from "../../lib/api";
import { api } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { Badge, Field, TableWrap } from "../../components/ui";
import type { App, Build, Table } from "./types";

const tone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed"
      ? "bad"
      : state === "building"
        ? "warn"
        : "neutral";

// GuestAccess chooses the providers whose guests an app admits, and
// optionally the groups they must be in.
function GuestAccess({
  settings,
  onChange,
}: {
  settings: App["settings"];
  onChange: (s: Partial<App["settings"]>) => void;
}) {
  const [providers, setProviders] = useState<{ id: string; name: string }[]>(
      [],
    ),
    [loaded, setLoaded] = useState(false),
    [groups, setGroups] = useState((settings.guestGroups ?? []).join("\n"));
  useEffect(() => {
    void api<{ providers: { id: string; name: string; guests?: boolean }[] }>(
      "/auth/status",
    )
      .then((s) => setProviders(s.providers.filter((p) => p.guests)))
      .finally(() => setLoaded(true));
  }, []);
  const chosen = settings.guestProviders ?? [];
  return (
    <>
      <Field
        helpDoc="apps"
        label="Guest providers"
        hint="Turn on Guests in a provider's sign-in policy to list it here."
      >
        {loaded && providers.length === 0 ? (
          <p className="muted">No identity provider admits guests yet.</p>
        ) : (
          providers.map((p) => (
            <label className="check" key={p.id}>
              <input
                type="checkbox"
                checked={chosen.includes(p.id)}
                onChange={(e) =>
                  onChange({
                    guestProviders: e.target.checked
                      ? [...chosen, p.id]
                      : chosen.filter((id) => id !== p.id),
                  })
                }
              />{" "}
              {p.name}
            </label>
          ))
        )}
      </Field>
      <Field
        label="Only guests in these groups"
        keepHint
        hint="One group per line, as the provider reports it. Empty admits every guest."
      >
        <textarea
          rows={3}
          value={groups}
          onChange={(e) => {
            setGroups(e.target.value);
            onChange({
              guestGroups: e.target.value
                .split("\n")
                .map((g) => g.trim())
                .filter(Boolean),
            });
          }}
        />
      </Field>
    </>
  );
}

// AppSettings edits who can use an app, how its backends run and the
// tables it may read and write.
export function AppSettings({
  app,
  setApp,
  servers,
  secrets,
}: {
  app: App;
  setApp: (a: App) => void;
  servers: Environment[];
  secrets: string[];
}) {
  const setTable = (i: number, patch: Partial<Table>) =>
    setApp({
      ...app,
      tables: app.tables.map((t, j) => (j === i ? { ...t, ...patch } : t)),
    });
  return (
    <div className="apps-settings">
      <Field label="Who can use it">
        <select
          value={app.access}
          onChange={(e) =>
            setApp({ ...app, access: e.target.value as App["access"] })
          }
        >
          <option value="members">Signed-in members of the workspace</option>
          <option value="anonymous">
            Anyone, without signing in (when anonymous apps are allowed)
          </option>
          <option value="guests">
            Members, and guests from chosen identity providers
          </option>
        </select>
      </Field>
      {app.access === "guests" && (
        <GuestAccess
          settings={app.settings}
          onChange={(s) =>
            setApp({ ...app, settings: { ...app.settings, ...s } })
          }
        />
      )}
      <Field
        label="Backends run as"
        keepHint
        hint="The publisher is whoever deployed the app last; viewers must be administrators."
      >
        <select
          value={app.runAs}
          onChange={(e) =>
            setApp({ ...app, runAs: e.target.value as App["runAs"] })
          }
        >
          <option value="publisher">The publisher</option>
          <option value="viewer">The person using the app</option>
        </select>
      </Field>
      <Field label="Backend timeout (seconds)">
        <input
          type="number"
          min={1}
          max={300}
          value={app.settings.timeoutSeconds || 60}
          onChange={(e) =>
            setApp({
              ...app,
              settings: {
                ...app.settings,
                timeoutSeconds: Number(e.target.value),
              },
            })
          }
        />
      </Field>
      <Field label="Server for Python backends">
        <select
          value={app.settings.environmentId ?? ""}
          onChange={(e) =>
            setApp({
              ...app,
              settings: {
                ...app.settings,
                environmentId: e.target.value || undefined,
              },
            })
          }
        >
          <option value="">None</option>
          {servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      <section className="apps-tables" aria-label="Tables">
        <h3>Tables</h3>
        <HelpTip doc="apps" className="muted small">
          The app reads and writes these with table(name), only as allowed here.
        </HelpTip>
        {app.tables.map((t, i) => (
          <fieldset
            key={i}
            className="apps-table"
            aria-label={"Table " + (t.name || i + 1)}
          >
            <div className="form-grid">
              <Field label="Name in the app">
                <input
                  value={t.name}
                  onChange={(e) => setTable(i, { name: e.target.value })}
                />
              </Field>
              <Field label="Table">
                <input
                  value={t.table}
                  onChange={(e) => setTable(i, { table: e.target.value })}
                  placeholder="public.orders"
                />
              </Field>
              <Field label="Connection">
                <select
                  value={t.connection}
                  onChange={(e) => setTable(i, { connection: e.target.value })}
                >
                  <option value="">Choose a shared secret</option>
                  {secrets.map((s) => (
                    <option key={s}>{s}</option>
                  ))}
                </select>
              </Field>
              <Field label="Database">
                <select
                  value={t.dialect}
                  onChange={(e) => setTable(i, { dialect: e.target.value })}
                >
                  <option value="postgresql">PostgreSQL</option>
                  <option value="mysql">MySQL</option>
                </select>
              </Field>
            </div>
            <div
              className="apps-operations"
              role="group"
              aria-label="Allowed operations"
            >
              {["select", "insert", "update", "delete"].map((op) => (
                <label key={op} className="check">
                  <input
                    type="checkbox"
                    checked={t.operations.includes(op)}
                    onChange={(e) =>
                      setTable(i, {
                        operations: e.target.checked
                          ? [...t.operations, op]
                          : t.operations.filter((x) => x !== op),
                      })
                    }
                  />{" "}
                  {op}
                </label>
              ))}
            </div>
            <Field
              label="Columns"
              hint="Comma-separated; empty for every column."
            >
              <input
                value={t.columns.join(", ")}
                onChange={(e) =>
                  setTable(i, {
                    columns: e.target.value
                      .split(",")
                      .map((x) => x.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
            <button
              type="button"
              className="danger"
              onClick={() =>
                setApp({
                  ...app,
                  tables: app.tables.filter((_, j) => j !== i),
                })
              }
            >
              Remove Table
            </button>
          </fieldset>
        ))}
        <button
          type="button"
          onClick={() =>
            setApp({
              ...app,
              tables: [
                ...app.tables,
                {
                  name: "",
                  connection: "",
                  dialect: "postgresql",
                  table: "",
                  operations: ["select"],
                  columns: [],
                },
              ],
            })
          }
        >
          Add Table
        </button>
      </section>
    </div>
  );
}

// Builds lists an app's builds, the newest first.
export function Builds({
  app,
  builds,
  onOutput,
}: {
  app: App;
  builds: Build[];
  onOutput: (job: string) => void;
}) {
  return (
    <TableWrap>
      <table aria-label="Builds">
        <thead>
          <tr>
            <th>Started</th>
            <th>State</th>
            <th>Version</th>
            <th>By</th>
            <th aria-label="Execution" />
          </tr>
        </thead>
        <tbody>
          {builds.map((b) => (
            <tr key={b.id}>
              <td>{formatDateTime(b.createdAt)}</td>
              <td>
                <Badge tone={tone(b.state)}>{b.state}</Badge>{" "}
                {b.preview && <Badge>preview</Badge>}
                {app.deployed?.id === b.id && (
                  <Badge tone="good">deployed</Badge>
                )}
              </td>
              <td>{b.version}</td>
              <td>{b.createdBy}</td>
              <td>
                {b.jobId && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => onOutput(b.jobId!)}
                  >
                    View Output
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}
