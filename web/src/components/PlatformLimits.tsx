// The limits of an endpoint that takes data from outside (Errors, Web
// Analytics). Only the platform's administrators read and change them.
import { useState, type FormEvent } from "react";
import { api, message } from "../lib/api";
import { useList } from "../lib/liststate";
import { invalidateCached } from "../lib/pagecache";
import { ListState } from "./ListState";
import { ErrorBox, Field, Modal } from "./ui";

type Limits = Record<string, number | string[]>;
type Saved = { limits: Limits; revision: number };

export type LimitField = {
  key: string;
  label: string;
  hint: string;
  /** A number has min and max, in the unit shown: scale of them are one. */
  min?: number;
  max?: number;
  scale?: number;
  /** words is a list, written with commas or new lines between. */
  words?: boolean;
};

export default function PlatformLimits({
  path,
  title,
  fields,
}: {
  path: string;
  title: string;
  fields: LimitField[];
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Platform Limits
      </button>
      {open && (
        <Modal title={title} onClose={() => setOpen(false)}>
          <LimitsForm
            path={path}
            fields={fields}
            onClose={() => setOpen(false)}
          />
        </Modal>
      )}
    </>
  );
}

function LimitsForm({
  path,
  fields,
  onClose,
}: {
  path: string;
  fields: LimitField[];
  onClose: () => void;
}) {
  const read = useList<Saved>(path, { isEmpty: () => false });
  const [edited, setEdited] = useState<Record<string, string>>({}),
    [error, setError] = useState("");
  const saved = read.data;
  const text = (f: LimitField) => {
    if (edited[f.key] !== undefined) return edited[f.key];
    const v = saved!.limits[f.key];
    return Array.isArray(v) ? v.join(", ") : String(v / (f.scale ?? 1));
  };
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!saved) return;
    const limits = { ...saved.limits };
    for (const f of fields)
      if (edited[f.key] !== undefined)
        limits[f.key] = f.words
          ? edited[f.key].split(/[\s,]+/).filter(Boolean)
          : Math.round(Number(edited[f.key]) * (f.scale ?? 1));
    try {
      await api(path, "PUT", { limits, revision: saved.revision });
      // The lists show what applies, such as how much may be kept.
      invalidateCached(path.slice(0, path.lastIndexOf("/")));
      onClose();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <ListState read={read} loading="Loading limits…" empty={null}>
      {saved && (
        <form onSubmit={(e) => void save(e)}>
          {fields.map((f) => (
            <Field key={f.key} label={f.label} hint={f.hint}>
              {f.words ? (
                <textarea
                  rows={4}
                  spellCheck={false}
                  value={text(f)}
                  onChange={(e) =>
                    setEdited({ ...edited, [f.key]: e.target.value })
                  }
                />
              ) : (
                <input
                  required
                  type="number"
                  step={f.scale ? "any" : 1}
                  min={f.min}
                  max={f.max}
                  value={text(f)}
                  onChange={(e) =>
                    setEdited({ ...edited, [f.key]: e.target.value })
                  }
                />
              )}
            </Field>
          ))}
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button type="submit" className="primary">
              Save Limits
            </button>
          </div>
        </form>
      )}
    </ListState>
  );
}
