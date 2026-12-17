import { useEffect, useState, type FormEvent } from "react";
import { Pencil, Plus, RefreshCw, Search, Trash2 } from "lucide-react";
import { message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  createImage,
  loadImages,
  loadSettings,
  lookUpDigest,
  removeImage,
  saveSettings,
  updateImage,
  type RunnerImage,
  type RunnerImageInput,
  type Settings,
} from "./api";
import "./iac.css";

export type RunnerServer = { id: string; name: string; kind?: string };

const pinned = /@sha256:[0-9a-f]{64}$/;

/** IacRunners keeps the tool images plans run from, each pinned by digest,
 * and the area's limits. Runners themselves are each environment's choice
 * of Docker Server or Build Runner pool. */
export default function IacRunners({
  servers,
  admin,
}: {
  servers: RunnerServer[];
  admin: boolean;
}) {
  const [images, setImages] = useState<RunnerImage[] | null>(null),
    [settings, setSettings] = useState<Settings | null>(null),
    [editing, setEditing] = useState<RunnerImage | "new" | null>(null),
    [saved, setSaved] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [i, s] = await Promise.all([loadImages(), loadSettings()]);
      setImages(i);
      setSettings(s);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function remove(i: RunnerImage) {
    if (
      !(await confirmAction({
        title: `Remove Runner Image “${i.name}”?`,
        body: "Projects that use it must choose another first.",
        confirmLabel: "Remove Image",
        danger: true,
      }))
    )
      return;
    try {
      await removeImage(i.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function submitSettings(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    try {
      setSettings(await saveSettings(settings));
      setSaved("Settings saved.");
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  const number = (key: keyof Settings) => (e: { target: { value: string } }) =>
    settings && setSettings({ ...settings, [key]: Number(e.target.value) });
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Runners"
        description="The tool images plans run from, pinned by digest, and the limits every run keeps to."
        action={
          <span className="iac-actions">
            <button onClick={() => void load()}>
              <RefreshCw size={16} />
              Refresh
            </button>
            <button className="primary" onClick={() => setEditing("new")}>
              <Plus size={16} />
              Add Image
            </button>
          </span>
        }
      />
      <ErrorBox error={error} />
      <p className="help-text">
        Plans run in a disposable container on the Docker Server or Build Runner
        pool each environment chooses, never on Core. OpenTofu (MPL-2.0) is the
        default tool. Terraform 1.6 and later is under the Business Source
        License (BUSL-1.1): WeManageIt does not ship it, but you may add an
        image you obtain yourself where its licence allows your use.
      </p>
      {images === null ? (
        !error && <p className="muted">Loading images…</p>
      ) : images.length === 0 ? (
        <Empty
          title="No Runner Images"
          action={
            <button className="primary" onClick={() => setEditing("new")}>
              <Plus size={16} />
              Add Image
            </button>
          }
        >
          Add an OpenTofu image pinned by its digest, such as
          ghcr.io/opentofu/opentofu:1.9.0@sha256:…, before creating a project.
        </Empty>
      ) : (
        <TableWrap label="Runner images">
          <table className="iac-table">
            <thead>
              <tr>
                <th scope="col">Image</th>
                <th scope="col">Tool</th>
                <th scope="col">Projects</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {images.map((i) => (
                <tr key={i.id}>
                  <td>
                    <strong className="iac-name">{i.name}</strong>
                    <small className="iac-sub">{i.image}</small>
                  </td>
                  <td>
                    <span className="iac-tags">
                      <Badge tone={i.tool === "tofu" ? "good" : "warn"}>
                        {i.tool === "tofu" ? "OpenTofu" : "Terraform"}{" "}
                        {i.version}
                      </Badge>
                      <small className="iac-sub">{i.licence}</small>
                    </span>
                  </td>
                  <td>{i.projects}</td>
                  <td>
                    <span className="iac-actions">
                      <button
                        aria-label={`Edit ${i.name}`}
                        onClick={() => setEditing(i)}
                      >
                        <Pencil size={16} />
                        Edit
                      </button>
                      <button
                        aria-label={`Remove ${i.name}`}
                        onClick={() => void remove(i)}
                      >
                        <Trash2 size={16} />
                        Remove
                      </button>
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {settings && (
        <form className="iac-section iac-form" onSubmit={submitSettings}>
          <header>
            <h3>Limits</h3>
          </header>
          <div className="iac-form-row">
            <Field label="Keep Plan Files (Hours)" hint="1 to 168.">
              <input
                type="number"
                min={1}
                max={168}
                required
                value={settings.planFileHours}
                onChange={number("planFileHours")}
                disabled={!admin}
              />
            </Field>
            <Field label="Repository Size (MB)" hint="1 to 512.">
              <input
                type="number"
                min={1}
                max={512}
                required
                value={settings.maxSourceMb}
                onChange={number("maxSourceMb")}
                disabled={!admin}
              />
            </Field>
            <Field label="File Size (MB)" hint="1 to 256.">
              <input
                type="number"
                min={1}
                max={256}
                required
                value={settings.maxFileMb}
                onChange={number("maxFileMb")}
                disabled={!admin}
              />
            </Field>
            <Field label="Files" hint="10 to 200,000.">
              <input
                type="number"
                min={10}
                max={200000}
                required
                value={settings.maxFiles}
                onChange={number("maxFiles")}
                disabled={!admin}
              />
            </Field>
          </div>
          {admin && (
            <div className="iac-actions">
              <span role="status">{saved}</span>
              <button className="primary" type="submit">
                Save Limits
              </button>
            </div>
          )}
        </form>
      )}
      {editing && (
        <ImageForm
          image={editing === "new" ? null : editing}
          servers={servers}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function ImageForm({
  image,
  servers,
  onClose,
  onSaved,
}: {
  image: RunnerImage | null;
  servers: RunnerServer[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState<RunnerImageInput>(
      image
        ? {
            name: image.name,
            tool: image.tool,
            version: image.version,
            image: image.image,
          }
        : { name: "", tool: "tofu", version: "", image: "" },
    ),
    [server, setServer] = useState(servers[0]?.id ?? ""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function lookUp() {
    setBusy(true);
    try {
      const r = await lookUpDigest(form.image, server);
      setForm({ ...form, image: r.image });
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (image) await updateImage(image.id, form);
      else await createImage(form);
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={image ? "Edit Runner Image" : "Add Runner Image"}
      onClose={onClose}
    >
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            required
            maxLength={100}
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <div className="iac-form-row">
          <Field label="Tool" required>
            <select
              value={form.tool}
              onChange={(e) =>
                setForm({
                  ...form,
                  tool: e.target.value as RunnerImageInput["tool"],
                })
              }
            >
              <option value="tofu">OpenTofu (MPL-2.0)</option>
              <option value="terraform">
                Terraform (BUSL-1.1, Your Own Image)
              </option>
            </select>
          </Field>
          <Field label="Version" hint="For your reference, such as 1.9.0.">
            <input
              maxLength={40}
              value={form.version}
              onChange={(e) => setForm({ ...form, version: e.target.value })}
            />
          </Field>
        </div>
        <Field
          label="Image"
          required
          hint="Pinned by digest: registry/name:tag@sha256:… Look Up Digest asks the registry for a tag's digest."
        >
          <input
            required
            spellCheck={false}
            value={form.image}
            onChange={(e) => setForm({ ...form, image: e.target.value.trim() })}
          />
        </Field>
        {!pinned.test(form.image) && (
          <div className="iac-form-row">
            <Field
              label="Registry Access From"
              hint="Uses that server's registry credentials."
            >
              <select
                value={server}
                onChange={(e) => setServer(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <div className="iac-actions">
              <button
                type="button"
                disabled={busy || !form.image || !server}
                onClick={() => void lookUp()}
              >
                <Search size={16} />
                Look Up Digest
              </button>
            </div>
          </div>
        )}
        {form.tool === "terraform" && (
          <p>
            Terraform 1.6 and later is under BUSL-1.1. Use an image you obtained
            yourself, and check that its licence allows how you use it.
          </p>
        )}
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {image ? "Save Image" : "Add Image"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
