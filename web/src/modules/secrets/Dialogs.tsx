// The Secrets page's forms: create, edit details and delete.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { targetTitle } from "../../lib/target";
import { Button } from "../../components/Button";
import { TargetScope } from "../../components/ConfirmDialog";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { useList } from "../../lib/liststate";
import { ReasonField } from "./Rotation";
import { PathField, ValueFields } from "./Store";
import {
  choicesOf,
  dateInput,
  fromDateInput,
  ownerKinds,
  reasonProblem,
  sensitivities,
  usageKind,
  type Choices,
  type Impact,
  type OwnerKind,
  type Secret,
  type Sensitivity,
  type Store,
} from "./model";

type Meta = {
  owner: string;
  ownerKind: OwnerKind;
  ownerRef: string;
  production: boolean;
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
  const read = useList<Choices>("/secret-access/choices");
  return (
    <>
      <div className="form-grid">
        <Field label="Owner Is">
          <select
            value={value.ownerKind}
            onChange={(e) =>
              onChange({
                ...value,
                ownerKind: e.target.value as OwnerKind,
                ownerRef: "",
                owner: "",
              })
            }
          >
            {ownerKinds.map((k) => (
              <option key={k.value} value={k.value}>
                {k.label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Owner">
          {value.ownerKind === "" ? (
            <input
              maxLength={100}
              value={value.owner}
              onChange={(e) => onChange({ ...value, owner: e.target.value })}
            />
          ) : (
            <select
              required
              value={value.ownerRef}
              onChange={(e) => onChange({ ...value, ownerRef: e.target.value })}
            >
              <option value="">Choose…</option>
              {choicesOf(read.data, value.ownerKind).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          )}
        </Field>
      </div>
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
      <label className="check">
        <input
          type="checkbox"
          checked={value.production}
          onChange={(e) => onChange({ ...value, production: e.target.checked })}
        />
        <span className="secret-option">
          Used in Production
          <small className="help-text">
            The settings can require a second administrator for these only.
          </small>
        </span>
      </label>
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
  onSaved: (name: string, waiting: boolean) => void;
}) {
  const [name, setName] = useState(""),
    [input, setInput] = useState({ generate: true, length: 32, value: "" }),
    // The backend's name with a colon before it, or core.
    [store, setStore] = useState("core"),
    [path, setPath] = useState(""),
    [meta, setMeta] = useState<Meta>({
      owner: "",
      ownerKind: "",
      ownerRef: "",
      production: false,
      purpose: "",
      sensitivity: "normal",
      expiresOn: "",
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const choices = (useList<Store>("/secret-stores").data?.choices ?? []).filter(
    (c) => c.available,
  );
  const kept = choices.find((c) => ":" + c.backend === store);
  async function save() {
    setBusy(true);
    try {
      const got = await api<{ state?: string }>("/secrets", "POST", {
        name,
        ...input,
        store: kept ? "backend" : "core",
        ...(kept && { backend: kept.backend, path }),
        ...body(meta),
      });
      onSaved(name, got.state === "waiting");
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
          Stacks, containers and automation use the secret by its name.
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
        {choices.length > 0 && (
          <Field label="Keep It In">
            <select value={store} onChange={(e) => setStore(e.target.value)}>
              <option value="core">Core, Encrypted</option>
              {choices.map((c) => (
                <option key={c.backend} value={":" + c.backend}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {kept && <PathField kind={kept.kind} value={path} onChange={setPath} />}
        <ValueFields {...input} onChange={setInput} />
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
  secondApprover,
  onClose,
  onSaved,
}: {
  secret: Secret;
  /** secondApprover: production secrets need a second administrator, who
   * then agrees to taking that mark off too. */
  secondApprover: boolean;
  onClose: () => void;
  onSaved: (waiting: boolean) => void;
}) {
  const [meta, setMeta] = useState<Meta>({
      owner: secret.owner,
      ownerKind: secret.ownerKind,
      ownerRef: secret.ownerRef,
      production: secret.production,
      purpose: secret.purpose,
      sensitivity: secret.sensitivity,
      expiresOn: dateInput(secret.expiresOn),
    }),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const unmark = secondApprover && secret.production && !meta.production;
  async function save() {
    setBusy(true);
    try {
      const got = await api<Secret>(`/secrets/${secret.id}`, "PUT", {
        ...body(meta),
        version: secret.version,
        ...(unmark && { reason }),
      });
      onSaved(got.production && !meta.production);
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
        {unmark && (
          <>
            <p className="notice warning" role="status">
              Another administrator has to agree that this secret is not used in
              production. Your other changes are saved at once.
            </p>
            <ReasonField value={reason} onChange={setReason} />
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Saving…"
            disabled={unmark && !!reasonProblem(reason)}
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
    [backend, setBackend] = useState(false),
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
        { confirm, reason, force: used, backend },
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
            {secret.reference && secret.managed && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={backend}
                  onChange={(e) => setBackend(e.target.checked)}
                />{" "}
                Also Delete the Value in the Backend
              </label>
            )}
            {secret.reference && !secret.managed && (
              <p>
                The value stays in the backend, because Core did not create it.
              </p>
            )}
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
