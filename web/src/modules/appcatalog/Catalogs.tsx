import { useState, type FormEvent } from "react";
import { FileInput, Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList, type Read } from "../../lib/liststate";
import { Signed } from "./fields";
import type { Card, Format, ImportedApp, Source } from "./types";

type Dialog =
  | { kind: "source"; source?: Source }
  | { kind: "remove"; source: Source }
  | { kind: "removeApp"; app: Card }
  | { kind: "add"; app?: Card }
  | null;

// Catalogs is where apps come from: catalogs read from Git or an address,
// and the apps added on this instance.
export default function Catalogs({
  read,
  formats,
  own,
  onChanged,
}: {
  read: Read<Source[]>;
  formats: Format[];
  own: Card[];
  onChanged: () => void;
}) {
  const [dialog, setDialog] = useState<Dialog>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  function done(text: string) {
    setDialog(null);
    setNotice(text);
    onChanged();
  }
  async function sync(s: Source) {
    setError("");
    try {
      const r = await api<Source>(
        `/app-catalog/sources/${encodeURIComponent(s.id)}/sync`,
        "POST",
      );
      setNotice(
        r.error
          ? `${s.name} could not be read.`
          : `${s.name} has ${r.apps} apps.`,
      );
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <p className="panel-note" role="status">
          {notice}
        </p>
      )}
      <section className="rpanel" aria-labelledby="catalog-sources-title">
        <header>
          <h2 id="catalog-sources-title">Catalogs</h2>
          <button type="button" onClick={() => setDialog({ kind: "source" })}>
            <Plus size={16} aria-hidden="true" /> Add Catalog
          </button>
        </header>
        <ListState
          read={read}
          loading="Loading catalogs…"
          empty={
            <Empty title="No Catalogs Added">
              The official catalog is always there. Add your own from a Git
              repository or an https address.
            </Empty>
          }
        >
          <TableWrap label="Catalogs">
            <table>
              <thead>
                <tr>
                  <th scope="col">Catalog</th>
                  <th scope="col">Apps</th>
                  <th scope="col">Signature</th>
                  <th scope="col">Last Read</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {(read.data ?? []).map((s) => (
                  <tr key={s.id}>
                    <th scope="row">
                      {s.name}
                      <span className="row-detail">
                        {s.kind === "git" ? "Git repository" : s.url}
                        {!s.enabled && ", turned off"}
                      </span>
                    </th>
                    <td>
                      {s.apps}
                      {s.skipped.length > 0 && (
                        <details className="row-detail">
                          <summary>{s.skipped.length} left out</summary>
                          <ul>
                            {s.skipped.map((x) => (
                              <li key={x.id}>
                                {x.id}: {x.reason}
                              </li>
                            ))}
                          </ul>
                        </details>
                      )}
                    </td>
                    <td>
                      <Signed signed={!!s.publicKey} />
                      {s.serial > 0 && (
                        <span className="row-detail">
                          Serial {s.serial}
                          {s.publishedAt &&
                            `, ${formatDateTime(s.publishedAt)}`}
                        </span>
                      )}
                    </td>
                    <td>
                      {s.syncedAt ? formatDateTime(s.syncedAt) : "Never"}
                      {s.error && (
                        <span className="row-detail status-text bad">
                          {s.error}
                        </span>
                      )}
                    </td>
                    <td>
                      <ActionGroup
                        target={s.name}
                        main={[
                          { label: "Read Now", onSelect: () => sync(s) },
                          {
                            label: "Edit",
                            onSelect: () =>
                              setDialog({ kind: "source", source: s }),
                          },
                        ]}
                        more={[
                          {
                            label: "Remove",
                            danger: true,
                            onSelect: () =>
                              setDialog({ kind: "remove", source: s }),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </ListState>
      </section>
      <section className="rpanel" aria-labelledby="catalog-own-title">
        <header>
          <h2 id="catalog-own-title">Added Here</h2>
          <button type="button" onClick={() => setDialog({ kind: "add" })}>
            <FileInput size={16} aria-hidden="true" /> Add App
          </button>
        </header>
        {own.length === 0 ? (
          <Empty title="No Apps Added">
            Write a manifest, or convert an app from another format.
          </Empty>
        ) : (
          <TableWrap label="Apps added here">
            <table>
              <thead>
                <tr>
                  <th scope="col">App</th>
                  <th scope="col">Version</th>
                  <th scope="col">Installed</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {own.map((a) => (
                  <tr key={a.id}>
                    <th scope="row">
                      {a.name}
                      <span className="row-detail mono">{a.id}</span>
                    </th>
                    <td>{a.version}</td>
                    <td>{a.installed}</td>
                    <td>
                      <ActionGroup
                        target={a.name}
                        main={[
                          {
                            label: "Edit",
                            onSelect: () => setDialog({ kind: "add", app: a }),
                          },
                        ]}
                        more={[
                          {
                            label: "Remove",
                            danger: true,
                            onSelect: () =>
                              setDialog({ kind: "removeApp", app: a }),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </section>
      {dialog?.kind === "source" && (
        <SourceDialog
          source={dialog.source}
          onClose={() => setDialog(null)}
          onSaved={(s) =>
            done(
              s.error
                ? `Saved ${s.name}. It could not be read: ${s.error}`
                : `Saved ${s.name}. It has ${s.apps} apps.`,
            )
          }
        />
      )}
      {dialog?.kind === "remove" && (
        <RemoveDialog
          name={dialog.source.name}
          path={"/app-catalog/sources/" + encodeURIComponent(dialog.source.id)}
          onClose={() => setDialog(null)}
          onDone={() => done(`Removed ${dialog.source.name}.`)}
        />
      )}
      {dialog?.kind === "removeApp" && (
        <RemoveDialog
          name={dialog.app.name}
          path={
            "/app-catalog/apps/imported/" + encodeURIComponent(dialog.app.id)
          }
          onClose={() => setDialog(null)}
          onDone={() => done(`Removed ${dialog.app.name}.`)}
        />
      )}
      {dialog?.kind === "add" && (
        <AddDialog
          app={dialog.app}
          formats={formats}
          onClose={() => setDialog(null)}
          onSaved={(id) => done(`Saved ${id}.`)}
        />
      )}
    </>
  );
}

function RemoveDialog({
  name,
  path,
  onClose,
  onDone,
}: {
  name: string;
  path: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal title={"Remove " + name} onClose={onClose}>
      <p>Apps already installed keep running and can still be managed.</p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await api(path, "DELETE");
              onDone();
            } catch (e) {
              setError(message(e));
              setBusy(false);
            }
          }}
        >
          {busy ? "Removing…" : "Remove"}
        </button>
      </div>
    </Modal>
  );
}

function SourceDialog({
  source,
  onClose,
  onSaved,
}: {
  source?: Source;
  onClose: () => void;
  onSaved: (s: Source) => void;
}) {
  const [form, setForm] = useState({
      name: source?.name ?? "",
      kind: source?.kind ?? ("git" as Source["kind"]),
      url: source?.url ?? "",
      repositoryId: source?.repositoryId ?? "",
      path: source?.path ?? "",
      publicKey: source?.publicKey ?? "",
      allowPrivate: source?.allowPrivate ?? false,
      enabled: source?.enabled ?? true,
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const repositories = useList<{ id: string; name: string }[]>(
    form.kind === "git" ? "/git/repositories" : null,
  );
  const set = (x: Partial<typeof form>) => setForm({ ...form, ...x });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onSaved(
        await api<Source>(
          "/app-catalog/sources" +
            (source ? "/" + encodeURIComponent(source.id) : ""),
          source ? "PUT" : "POST",
          { ...form, version: source?.version ?? 0 },
        ),
      );
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={source ? "Edit Catalog" : "Add Catalog"} onClose={onClose}>
      <form className="fleet-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={form.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="Read From">
          <select
            value={form.kind}
            onChange={(e) => set({ kind: e.target.value as Source["kind"] })}
          >
            <option value="git">Git Repository</option>
            <option value="url">Https Address</option>
          </select>
        </Field>
        {form.kind === "git" ? (
          <>
            <Field
              label="Repository"
              hint="One you added under Git. Private ones work too."
              helpDoc="appcatalog"
            >
              <select
                required
                value={form.repositoryId}
                onChange={(e) => set({ repositoryId: e.target.value })}
              >
                <option value="">Choose a repository</option>
                {(repositories.data ?? []).map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Directory"
              hint="Where catalog.yaml is. Leave empty for the top of the repository."
              helpDoc="appcatalog"
            >
              <input
                value={form.path}
                onChange={(e) => set({ path: e.target.value })}
              />
            </Field>
          </>
        ) : (
          <>
            <Field label="Address">
              <input
                required
                type="url"
                placeholder="https://apps.example.com/catalog.yaml"
                value={form.url}
                onChange={(e) => set({ url: e.target.value })}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={form.allowPrivate}
                onChange={(e) => set({ allowPrivate: e.target.checked })}
              />
              Allow an address on the private network
            </label>
          </>
        )}
        <Field
          label="Public Key"
          hint="With a key, the catalog is refused unless it is signed with it."
          helpDoc="appcatalog"
        >
          <input
            placeholder="ed25519:…"
            value={form.publicKey}
            onChange={(e) => set({ publicKey: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Offer its apps
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Reading…" : "Save"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const fidelity: Record<string, [string, string]> = {
  kept: ["good", "Kept"],
  changed: ["warn", "Changed"],
  lost: ["bad", "Lost"],
};

/** AddDialog writes a manifest, or converts another format into one and
 * shows what the conversion kept, changed and lost. */
function AddDialog({
  app,
  formats,
  onClose,
  onSaved,
}: {
  app?: Card;
  formats: Format[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const current = useList<{ text: string }>(
    app ? "/app-catalog/apps/imported/" + encodeURIComponent(app.id) : null,
    { isEmpty: () => false },
  );
  const [format, setFormat] = useState(""),
    [files, setFiles] = useState({
      main: "",
      compose: "",
      mainUrl: "",
      composeUrl: "",
    }),
    [converted, setConverted] = useState<ImportedApp[] | null>(null),
    [pick, setPick] = useState(0),
    [text, setText] = useState<string | null>(null),
    [replace, setReplace] = useState(!!app),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const f = formats.find((x) => x.id === format);
  const result = converted?.[pick];
  const manifest = text ?? result?.manifest ?? current.data?.text ?? "";
  async function convert() {
    setBusy(true);
    setError("");
    try {
      const r = await api<{
        apps: ImportedApp[];
        skipped: { id: string; reason: string }[];
      }>("/app-catalog/import", "POST", { format, ...files });
      setConverted(r.apps);
      setPick(0);
      setText(null);
      if (!r.apps.length)
        setError(r.skipped[0]?.reason ?? "The file has no app to convert");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api<{ id: string }>("/app-catalog/apps", "PUT", {
        text: manifest,
        origin: f ? "Converted from " + f.name : "",
        replace,
      });
      onSaved(r.id);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const file = (name: string, key: "main" | "compose") =>
    name && (
      <>
        <Field label={name} hint="Paste the file, or give its https address.">
          <textarea
            rows={4}
            className="mono"
            value={files[key]}
            onChange={(e) => setFiles({ ...files, [key]: e.target.value })}
          />
        </Field>
        <Field label={name + " Address"}>
          <input
            type="url"
            value={files[`${key}Url`]}
            onChange={(e) =>
              setFiles({ ...files, [`${key}Url`]: e.target.value })
            }
          />
        </Field>
      </>
    );
  return (
    <Modal title={app ? "Edit " + app.name : "Add App"} onClose={onClose} wide>
      <form className="fleet-form" onSubmit={save}>
        <ErrorBox error={error} />
        {!app && (
          <Field
            label="Start From"
            hint="Check that the app's licence lets you use its definition."
            keepHint
          >
            <select
              value={format}
              onChange={(e) => {
                setFormat(e.target.value);
                setConverted(null);
                setText(null);
              }}
            >
              <option value="">A Manifest</option>
              {formats.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {f && !converted?.length && (
          <>
            {file(f.main, "main")}
            {file(f.compose, "compose")}
          </>
        )}
        {converted && converted.length > 1 && (
          <Field label="App">
            <select
              value={pick}
              onChange={(e) => {
                setPick(Number(e.target.value));
                setText(null);
              }}
            >
              {converted.map((x, i) => (
                <option key={x.id} value={i}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {result && (
          <TableWrap label="What the conversion did">
            <table>
              <thead>
                <tr>
                  <th scope="col">What</th>
                  <th scope="col">Result</th>
                  <th scope="col">Detail</th>
                </tr>
              </thead>
              <tbody>
                {(result.problems ?? []).map((p, i) => (
                  <tr key={"p" + i}>
                    <th scope="row" className="mono">
                      {p.field}
                    </th>
                    <td>
                      <span className="status-text bad">Fix This</span>
                    </td>
                    <td>{p.message}</td>
                  </tr>
                ))}
                {(result.report ?? []).map((r, i) => {
                  const [tone, label] = fidelity[r.state] ?? [
                    "neutral",
                    r.state,
                  ];
                  return (
                    <tr key={i}>
                      <th scope="row">{r.what}</th>
                      <td>
                        <span className={"status-text " + tone}>{label}</span>
                      </td>
                      <td>{r.detail}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
        {(!f || result) && (
          <Field label="Manifest">
            <textarea
              required
              rows={18}
              className="mono"
              spellCheck={false}
              value={manifest}
              onChange={(e) => setText(e.target.value)}
            />
          </Field>
        )}
        {!app && (!f || result) && (
          <label className="check">
            <input
              type="checkbox"
              checked={replace}
              onChange={(e) => setReplace(e.target.checked)}
            />
            Replace an app with the same id
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          {f && !result ? (
            <button
              type="button"
              className="primary"
              disabled={busy}
              onClick={() => void convert()}
            >
              {busy ? "Converting…" : "Convert"}
            </button>
          ) : (
            <button className="primary" disabled={busy}>
              {busy ? "Saving…" : "Save App"}
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}
