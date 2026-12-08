import { useState, type FormEvent } from "react";
import { Field, Modal } from "../../components/ui";
import { message } from "../../lib/api";
import {
  asURL,
  probe,
  refreshes,
  ownHost,
  widths,
  type Item,
  type Policy,
} from "./model";
import { HelpTip } from "../../components/HelpTip";

// EditPage changes one page: its title and address, how much of the board
// it takes, its zoom, how often it reloads and its sandbox.
export default function EditPage({
  item,
  policy,
  onSave,
  onClose,
}: {
  item: Item;
  policy: Policy | null;
  onSave: (item: Item) => Promise<void>;
  onClose: () => void;
}) {
  const [form, setForm] = useState(item);
  const [address, setAddress] = useState(item.url);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<Item>) => setForm((f) => ({ ...f, ...patch }));
  const own = ownHost(asURL(address) ?? address);
  async function save(e: FormEvent) {
    e.preventDefault();
    const url = asURL(address);
    if (!url) {
      setError("Enter an http:// or https:// address");
      return;
    }
    setBusy(true);
    setError("");
    try {
      let next = { ...form, url, title: form.title.trim() };
      if (url !== item.url) {
        // A new address gets its own icon, and loses the container it
        // was found on.
        const checked = policy?.probe ? await probe(url, true) : null;
        next = {
          ...next,
          icon: checked?.icon || "",
          title: next.title || checked?.title || "",
          source: undefined,
        };
      }
      await onSave(next);
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Edit ${item.title}`} onClose={onClose}>
      <form className="wv-edit" onSubmit={save}>
        <Field label="Title">
          <input
            value={form.title}
            maxLength={120}
            onChange={(e) => set({ title: e.target.value })}
          />
        </Field>
        <Field
          helpDoc="webviews"
          label="Address"
          hint={
            item.source
              ? "Found on a container. Changing the address keeps the page but stops following the container's state."
              : undefined
          }
        >
          <input
            value={address}
            onChange={(e) => setAddress(e.target.value)}
            inputMode="url"
            spellCheck={false}
            required
          />
        </Field>
        <div className="wv-edit-row">
          <Field label="Width">
            <select
              value={form.w}
              onChange={(e) => set({ w: Number(e.target.value) })}
            >
              {!widths.some(([n]) => n === form.w) && (
                <option value={form.w}>{form.w} columns</option>
              )}
              {widths.map(([n, label]) => (
                <option key={n} value={n}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Height in rows">
            <input
              type="number"
              min={3}
              max={20}
              value={form.h}
              onChange={(e) => set({ h: Number(e.target.value) })}
            />
          </Field>
          <Field label="Zoom">
            <select
              value={form.zoom}
              onChange={(e) => set({ zoom: Number(e.target.value) })}
            >
              {[100, 90, 80, 75, 67, 50].map((z) => (
                <option key={z} value={z}>
                  {z}%
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field label="Reload">
          <select
            value={form.refresh}
            onChange={(e) => set({ refresh: Number(e.target.value) })}
          >
            {refreshes.map(([n, label]) => (
              <option key={n} value={n}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <fieldset className="wv-sandbox">
          <legend>Sandbox</legend>
          <label>
            <input
              type="radio"
              name="sandbox"
              checked={form.sandbox === "standard" && !own}
              disabled={own}
              onChange={() => set({ sandbox: "standard" })}
            />
            <span>
              <strong>Standard</strong>
              <HelpTip as="small" doc="webviews">
                The page keeps its own sign-in and storage, and may open pop-ups
                and downloads. It cannot reach WeManageIt.
              </HelpTip>
            </span>
          </label>
          <label>
            <input
              type="radio"
              name="sandbox"
              checked={form.sandbox === "isolated" || own}
              onChange={() => set({ sandbox: "isolated" })}
            />
            <span>
              <strong>Isolated</strong>
              <HelpTip as="small" doc="webviews">
                No cookies, storage, pop-ups or downloads. For pages you do not
                trust; many apps cannot sign in this way.
                {own &&
                  " Pages on WeManageIt's own host always run isolated, so they cannot act as you."}
              </HelpTip>
            </span>
          </label>
        </fieldset>
        {error && (
          <p className="wv-inline-error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Page"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
