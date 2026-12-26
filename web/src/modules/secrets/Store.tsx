// Where a secret is kept: in Core, or in a backend with only its reference
// in Core. Moving one out shows its value to whoever may read that path
// there, so the dialog says so and asks what a reveal asks.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { ReasonField } from "./Rotation";
import {
  pathHelp,
  reasonProblem,
  type Secret,
  type Store,
  type StoreChoice,
} from "./model";

/** PathField is where in the backend the value goes. */
export function PathField({
  kind,
  value,
  onChange,
}: {
  kind: string;
  value: string;
  onChange: (path: string) => void;
}) {
  const help = pathHelp(kind);
  return (
    <Field label={help.label} hint={help.hint} keepHint>
      <input
        required
        maxLength={512}
        autoComplete="off"
        spellCheck={false}
        placeholder={help.example}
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
  choices,
  message: none,
  backend,
  onBackend,
  secondApprover,
  path,
  onPath,
}: {
  secret: Pick<Secret, "name" | "reference" | "detail">;
  choices: StoreChoice[];
  message: string;
  backend: string;
  onBackend: (backend: string) => void;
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
  const store = choices.find((c) => c.backend === backend) ?? choices[0];
  if (!store)
    return (
      <p className="notice warning" role="status">
        {none}
      </p>
    );
  const choose = choices.length > 1 && (
    <Field label="Backend">
      <select value={store.backend} onChange={(e) => onBackend(e.target.value)}>
        {choices.map((c) => (
          <option key={c.backend} value={c.backend}>
            {c.name}
          </option>
        ))}
      </select>
    </Field>
  );
  if (!store.available)
    return (
      <>
        {choose}
        <p className="notice warning" role="status">
          {store.message}
        </p>
      </>
    );
  return (
    <>
      {choose}
      <p>
        Core writes the value to {store.name} and keeps only a reference to it.
        The name and everything that uses it stay the same.
      </p>
      <p className="notice warning" role="status">
        Whoever may read it in {store.name} can then see the value.
        {secondApprover &&
          " Another administrator has to approve it under Approvals first."}
      </p>
      <PathField kind={store.kind} value={path} onChange={onPath} />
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
    [backend, setBackend] = useState<string | null>(null),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const choices = read.data?.choices ?? [],
    store =
      choices.find((c) => c.backend === backend) ??
      choices.find((c) => c.available) ??
      choices[0],
    out = !secret.reference;
  async function move() {
    setBusy(true);
    try {
      const got = await api<{ state: "moved" | "waiting" }>(
        `/secrets/${secret.id}/store`,
        "POST",
        out
          ? { store: "backend", backend: store?.backend ?? "", path, reason }
          : { store: "core", reason },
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
        {read.data && (
          <MoveView
            secret={secret}
            choices={choices}
            message={read.data.message}
            backend={store?.backend ?? ""}
            onBackend={setBackend}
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
              !read.data ||
              (out && !store?.available) ||
              !!reasonProblem(reason)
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

/** AdoptView says what changes when Core may write to a value that somebody
 * else made. */
export function AdoptView({
  secret,
}: {
  secret: Pick<Secret, "name" | "detail">;
}) {
  return (
    <>
      <p>
        Core did not create the value at {secret.detail}, so it only reads it.
        Once you allow it, administrators can give it a new value and delete it
        there.
      </p>
      <p className="notice warning" role="status">
        Check that nothing outside WeManageIt depends on this value. Another
        administrator has to approve it under Approvals first.
      </p>
    </>
  );
}

/** AdoptDialog lets Core change a value it did not create. */
export function AdoptDialog({
  secret,
  onClose,
  onDone,
}: {
  secret: Secret;
  onClose: () => void;
  onDone: (waiting: boolean) => void;
}) {
  const [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function adopt() {
    setBusy(true);
    try {
      const got = await api<{ state: string }>(
        `/secrets/${secret.id}/adopt`,
        "POST",
        { reason },
      );
      onDone(got.state === "waiting");
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Let Core Change “${secret.name}”`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void adopt();
        }}
      >
        <ErrorBox error={error} />
        <AdoptView secret={secret} />
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Asking…"
            disabled={!!reasonProblem(reason)}
          >
            Let Core Change It
          </Button>
        </div>
      </form>
    </Modal>
  );
}
