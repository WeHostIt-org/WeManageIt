// The Secrets page's forms: create, edit details and delete.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { targetTitle } from "../../lib/target";
import { Button } from "../../components/Button";
import { TargetScope } from "../../components/ConfirmDialog";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  dateInput,
  fromDateInput,
  reasonProblem,
  sensitivities,
  usageKind,
  type Impact,
  type Secret,
  type Sensitivity,
} from "./model";

type Meta = {
  owner: string;
  purpose: string;
  sensitivity: Sensitivity;
  expiresOn: string;
};

function MetaFields({
  value,
  onChange,
}: {
  value: Meta;
  onChange: (value: Meta) => void;
}) {
  return (
    <>
      <Field label="Owner" hint="A person or a team.">
        <input
          maxLength={100}
          value={value.owner}
          onChange={(e) => onChange({ ...value, owner: e.target.value })}
        />
      </Field>
      <Field label="Purpose" hint="Never paste the value here." keepHint>
        <textarea
          rows={2}
          maxLength={500}
          value={value.purpose}
          onChange={(e) => onChange({ ...value, purpose: e.target.value })}
        />
      </Field>
      <Field label="Sensitivity">
        <select
          value={value.sensitivity}
          onChange={(e) =>
            onChange({ ...value, sensitivity: e.target.value as Sensitivity })
          }
        >
          {sensitivities.map((s) => (
            <option key={s.value} value={s.value}>
              {s.label}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Expires On" hint="Optional.">
        <input
          type="date"
          value={value.expiresOn}
          onChange={(e) => onChange({ ...value, expiresOn: e.target.value })}
        />
      </Field>
    </>
  );
}

const body = (m: Meta) => ({ ...m, expiresOn: fromDateInput(m.expiresOn) });

export function CreateDialog({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: (name: string) => void;
}) {
  const [name, setName] = useState(""),
    [generate, setGenerate] = useState(true),
    [length, setLength] = useState(32),
    [value, setValue] = useState(""),
    [meta, setMeta] = useState<Meta>({
      owner: "",
      purpose: "",
      sensitivity: "normal",
      expiresOn: "",
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    try {
      await api("/secrets", "POST", {
        name,
        ...(generate ? { generate, length } : { value }),
        ...body(meta),
      });
      onSaved(name);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Secret" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <p className="help-text">
          The secret is kept in Shared Configuration, encrypted. Stacks,
          containers and automation use it by name.
        </p>
        <Field label="Name" hint="Letters, digits and underscores.">
          <input
            required
            maxLength={128}
            pattern="[A-Za-z_][A-Za-z0-9_]*"
            autoComplete="off"
            spellCheck={false}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={generate}
            onChange={(e) => {
              setGenerate(e.target.checked);
              setValue("");
            }}
          />{" "}
          Generate a Random Value
        </label>
        {generate ? (
          <Field label="Length" hint="16 to 256 characters.">
            <input
              type="number"
              required
              min={16}
              max={256}
              value={length}
              onChange={(e) => setLength(Number(e.target.value))}
            />
          </Field>
        ) : (
          <Field label="Value">
            <input
              type="password"
              required
              autoComplete="new-password"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
        )}
        <MetaFields value={meta} onChange={setMeta} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Creating…"
          >
            Create Secret
          </Button>
        </div>
      </form>
    </Modal>
  );
}

export function EditDialog({
  secret,
  onClose,
  onSaved,
}: {
  secret: Secret;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [meta, setMeta] = useState<Meta>({
      owner: secret.owner,
      purpose: secret.purpose,
      sensitivity: secret.sensitivity,
      expiresOn: dateInput(secret.expiresOn),
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    try {
      await api(`/secrets/${secret.id}`, "PUT", {
        ...body(meta),
        version: secret.version,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Edit “${secret.name}”`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <MetaFields value={meta} onChange={setMeta} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Saving…"
          >
            Save Details
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** DeleteView is the delete question: what still uses the secret, and with
 * uses left, that another administrator has to approve it. */
export function DeleteView({
  secret,
  impact,
}: {
  secret: Pick<Secret, "name">;
  impact: Impact;
}) {
  const servers = [
    ...new Set(impact.usages.map((u) => u.server).filter(Boolean)),
  ];
  return (
    <>
      <TargetScope
        target={{
          kind: "Secret",
          names: [secret.name],
          within: "Shared Configuration",
        }}
      />
      {!impact.fresh && (
        <p className="notice warning">
          A new scan did not finish, so this may be out of date.
        </p>
      )}
      {impact.usages.length === 0 ? (
        <p>Nothing WeManageIt knows of uses it. It cannot be restored.</p>
      ) : (
        <>
          <p className="notice warning">
            {impact.usages.length === 1
              ? "1 thing still uses"
              : `${impact.usages.length} things still use`}{" "}
            it{servers.length > 0 && ` on ${servers.join(", ")}`}, and fails at
            its next deployment or run. Another administrator has to approve the
            delete.
          </p>
          <ul>
            {impact.usages.slice(0, 20).map((u) => (
              <li key={u.kind + u.ref}>
                {u.name} ({usageKind(u.kind)}
                {u.server && `, ${u.server}`})
              </li>
            ))}
            {impact.usages.length > 20 && (
              <li>{impact.usages.length - 20} more</li>
            )}
          </ul>
        </>
      )}
    </>
  );
}

export function DeleteDialog({
  secret,
  onClose,
  onDone,
}: {
  secret: Secret;
  onClose: () => void;
  onDone: (state: "deleted" | "waiting") => void;
}) {
  const [impact, setImpact] = useState<Impact | null>(null),
    [confirm, setConfirm] = useState(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Impact>(`/secrets/${secret.id}/impact`)
      .then(setImpact)
      .catch((e) => setError(message(e)));
  }, [secret.id]);
  const used = !!impact?.usages.length;
  async function remove() {
    setBusy(true);
    try {
      const got = await api<{ state: "deleted" | "waiting" }>(
        `/secrets/${secret.id}/delete`,
        "POST",
        { confirm, reason, force: used },
      );
      onDone(got.state);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={targetTitle("Delete", { kind: "Secret", names: [secret.name] })}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void remove();
        }}
      >
        <ErrorBox error={error} />
        {!impact ? (
          !error && (
            <LoadingPlaceholder label="Checking what uses it…" kind="card" />
          )
        ) : (
          <>
            <DeleteView secret={secret} impact={impact} />
            <Field label="Reason" hint="5 to 500 characters.">
              <textarea
                rows={2}
                required
                minLength={5}
                maxLength={500}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
            <Field label={`Type ${secret.name} to Confirm`}>
              <input
                required
                autoComplete="off"
                spellCheck={false}
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="danger"
            busy={busy}
            disabled={
              !impact || confirm !== secret.name || !!reasonProblem(reason)
            }
          >
            {used ? "Ask to Delete Secret" : "Delete Secret"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
