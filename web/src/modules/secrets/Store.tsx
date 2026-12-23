// Where a secret is kept: in Core, or in the default OpenBao or Vault
// backend with only its bao:// reference in Core. Moving one out shows its
// value to whoever may read that path there, so the dialog says so and asks
// what a reveal asks.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { ReasonField } from "./Rotation";
import { reasonProblem, type Secret, type Store } from "./model";

/** PathField is where in the backend the value goes. */
export function PathField({
  value,
  onChange,
}: {
  value: string;
  onChange: (path: string) => void;
}) {
  return (
    <Field
      label="Path in the Backend"
      hint="mount/path#key, such as secret/shop/api#token."
      keepHint
    >
      <input
        required
        maxLength={512}
        autoComplete="off"
        spellCheck={false}
        placeholder="secret/shop/api#token"
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  );
}

/** ValueFields give a value or have one generated. */
export function ValueFields({
  generate,
  length,
  value,
  onChange,
}: {
  generate: boolean;
  length: number;
  value: string;
  onChange: (v: { generate: boolean; length: number; value: string }) => void;
}) {
  return (
    <>
      <label className="check">
        <input
          type="checkbox"
          checked={generate}
          onChange={(e) =>
            onChange({ generate: e.target.checked, length, value: "" })
          }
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
            onChange={(e) =>
              onChange({ generate, length: Number(e.target.value), value })
            }
          />
        </Field>
      ) : (
        <Field label="Value">
          <input
            type="password"
            required
            autoComplete="new-password"
            value={value}
            onChange={(e) =>
              onChange({ generate, length, value: e.target.value })
            }
          />
        </Field>
      )}
    </>
  );
}

/** MoveView is the question before a secret changes its place. */
export function MoveView({
  secret,
  store,
  secondApprover,
  path,
  onPath,
}: {
  secret: Pick<Secret, "name" | "reference" | "detail">;
  store: Store;
  secondApprover: boolean;
  path: string;
  onPath: (path: string) => void;
}) {
  if (secret.reference)
    return (
      <p>
        Core reads the value from {secret.detail} and keeps it encrypted in
        Shared Configuration. The copy in the backend stays there: delete it in
        the backend if you no longer need it.
      </p>
    );
  if (!store.available)
    return (
      <p className="notice warning" role="status">
        {store.message}
      </p>
    );
  return (
    <>
      <p>
        Core writes the value to {store.name} and keeps only a reference to it.
        The name and everything that uses it stay the same.
      </p>
      <p className="notice warning" role="status">
        Whoever may read this path in {store.name} can then see the value.
        {secondApprover &&
          " Another administrator has to approve it under Approvals first."}
      </p>
      <PathField value={path} onChange={onPath} />
    </>
  );
}

export function MoveDialog({
  secret,
  secondApprover,
  onClose,
  onDone,
}: {
  secret: Secret;
  secondApprover: boolean;
  onClose: () => void;
  onDone: (state: "moved" | "waiting") => void;
}) {
  const read = useList<Store>("/secret-stores");
  const [path, setPath] = useState(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const store = read.data,
    out = !secret.reference;
  async function move() {
    setBusy(true);
    try {
      const got = await api<{ state: "moved" | "waiting" }>(
        `/secrets/${secret.id}/store`,
        "POST",
        out ? { store: "backend", path, reason } : { store: "core", reason },
      );
      onDone(got.state);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        out
          ? `Move “${secret.name}” to a Backend`
          : `Move “${secret.name}” to Core`
      }
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void move();
        }}
      >
        <ErrorBox error={error || (read.error ? message(read.error) : "")} />
        {store && (
          <MoveView
            secret={secret}
            store={store}
            secondApprover={secondApprover}
            path={path}
            onPath={setPath}
          />
        )}
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Moving…"
            disabled={
              !store || (out && !store.available) || !!reasonProblem(reason)
            }
          >
            {out && secondApprover ? "Ask to Move Secret" : "Move Secret"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** ValueDialog gives a secret that is kept in a backend a new value. */
export function ValueDialog({
  secret,
  onClose,
  onDone,
}: {
  secret: Secret;
  onClose: () => void;
  onDone: (waiting: boolean) => void;
}) {
  const [input, setInput] = useState({ generate: true, length: 32, value: "" }),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    try {
      const got = await api<{ state?: string }>(
        `/secrets/${secret.id}/value`,
        "POST",
        { ...input, reason },
      );
      onDone(got.state === "waiting");
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`New Value for “${secret.name}”`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <p className="notice warning">
          {secret.uses > 0
            ? "What uses this secret reads the new value at its next deployment or run. The old value stops working where its provider replaces it."
            : "Nothing WeManageIt knows of uses this secret."}
        </p>
        <ValueFields {...input} onChange={setInput} />
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Saving…"
            disabled={!!reasonProblem(reason)}
          >
            Save New Value
          </Button>
        </div>
      </form>
    </Modal>
  );
}
