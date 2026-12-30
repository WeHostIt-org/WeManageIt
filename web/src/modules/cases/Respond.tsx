// What a Case can have done: ban an address, isolate a Server, rotate a
// secret, close an account (docs/CASES.md#responses). Each goes through its
// own module's dialog, with that module's preview, rights and approval; the
// Case records the request.
import { useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { serves, useEdition } from "../../lib/edition";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ChangeDialog } from "../firewall/Managed";
import type { ManagedView } from "../firewall/rulesets";
import type { Secret } from "../secrets/model";
import { RotateDialog } from "../secrets/Rotation";
import type { Rotation } from "../secrets/rotationModel";
import type { Case, CasePerson } from "./model";

type Action = "ban" | "isolate" | "secret" | "account";

type Props = {
  c: Case;
  onClose: () => void;
  onRecorded: (c: Case) => void;
};

/** RespondPanel offers the responses this person and edition have. */
export function RespondPanel({
  c,
  user,
  people,
  onBan,
  onRecorded,
}: {
  c: Case;
  user: User;
  people: CasePerson[];
  /** onBan opens the ban dialog; absent when no tool can ban. */
  onBan?: () => void;
  onRecorded: (c: Case, notice: string) => void;
}) {
  const edition = useEdition(),
    admin = user.role === "admin",
    [action, setAction] = useState<Action | null>(null);
  const isolate = serves(edition, "firewall"),
    secret = admin && serves(edition, "secrets");
  if (!onBan && !isolate && !admin) return null;
  const close = () => setAction(null);
  return (
    <Panel
      title="Respond"
      detail="Each action keeps its own preview, rights and approval. Its state shows on the timeline."
    >
      <div className="toolbar">
        {onBan && (
          <button type="button" onClick={onBan}>
            Ban Address
          </button>
        )}
        {isolate && (
          <button type="button" onClick={() => setAction("isolate")}>
            Isolate Server
          </button>
        )}
        {secret && (
          <button type="button" onClick={() => setAction("secret")}>
            Rotate Secret
          </button>
        )}
        {admin && (
          <button type="button" onClick={() => setAction("account")}>
            Close Account
          </button>
        )}
      </div>
      {action === "isolate" && (
        <IsolateDialog
          c={c}
          onClose={close}
          onRecorded={(out) =>
            onRecorded(out, "Asked for; its state shows on the timeline.")
          }
        />
      )}
      {action === "secret" && (
        <SecretDialog
          c={c}
          onClose={close}
          onRecorded={(out) =>
            onRecorded(
              out,
              "Rotation asked for; its state shows on the timeline.",
            )
          }
        />
      )}
      {action === "account" && (
        <AccountDialog
          c={c}
          people={people.filter((p) => p.id !== user.id)}
          onClose={close}
          onRecorded={(out) =>
            onRecorded(out, "Waiting for another administrator's approval.")
          }
        />
      )}
    </Panel>
  );
}

/** record writes a request another module took onto the Case. The request
 * stands even when that fails, so the message says so. */
async function record(c: Case, tool: string, request: string): Promise<Case> {
  try {
    return await api<Case>(`/cases/${c.id}/responses`, "POST", {
      tool,
      request,
    });
  } catch (e) {
    throw new Error(
      `It was asked for, but the Case could not record it: ${message(e)}`,
    );
  }
}

function IsolateDialog({ c, onClose, onRecorded }: Props) {
  const [server, setServer] = useState(c.servers[0]?.id ?? ""),
    [isolated, setIsolated] = useState<boolean | null>(null),
    [open, setOpen] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    if (!server) return;
    let live = true;
    setIsolated(null);
    setError("");
    api<ManagedView>(`/environments/${server}/firewall/managed`)
      .then((v) => live && setIsolated(!!v.isolation))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [server]);
  if (open)
    return (
      <ChangeDialog
        environmentId={server}
        kind={isolated ? "release" : "isolate"}
        onClose={() => setOpen(false)}
        onDone={(change) => {
          record(c, "firewall", change.id)
            .then((out) => {
              onRecorded(out);
              onClose();
            })
            .catch((e) => {
              setOpen(false);
              setError(message(e));
            });
        }}
      />
    );
  return (
    <Modal title="Isolate Server" onClose={onClose}>
      <ErrorBox error={error} stay />
      <p>
        An isolated Server talks to WeManageIt and to nothing else until someone
        ends it. Continue shows exactly what stays reachable.
      </p>
      {c.servers.length === 0 ? (
        <p className="panel-text">Tie a Server to the Case first.</p>
      ) : (
        <Field label="Server">
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            {c.servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {isolated && (
        <p className="notice" role="status">
          This Server is isolated. Continue to end its isolation.
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!server || isolated === null}
          onClick={() => setOpen(true)}
        >
          Continue
        </button>
      </div>
    </Modal>
  );
}

function SecretDialog({ c, onClose, onRecorded }: Props) {
  const [list, setList] = useState<Secret[] | null>(null),
    [find, setFind] = useState(""),
    [id, setId] = useState(""),
    [rotation, setRotation] = useState<Rotation | null>(null),
    [open, setOpen] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Secret[]>("/secrets")
      .then((l) => setList(l.filter((s) => s.canRotate)))
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!id) return;
    let live = true;
    setRotation(null);
    setError("");
    api<Rotation>(`/secrets/${id}/rotation`)
      .then((r) => live && setRotation(r))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [id]);
  const secret = list?.find((s) => s.id === id);
  const shown = (list ?? []).filter(
    (s) =>
      s.id === id ||
      `${s.name} ${s.sourceLabel} ${s.owner}`
        .toLowerCase()
        .includes(find.trim().toLowerCase()),
  );
  if (open && secret && rotation)
    return (
      <RotateDialog
        secret={secret}
        rotation={rotation}
        onClose={() => setOpen(false)}
        onStarted={(run) => {
          record(c, "secret", run.id)
            .then((out) => {
              onRecorded(out);
              onClose();
            })
            .catch((e) => {
              setOpen(false);
              setError(message(e));
            });
        }}
      />
    );
  return (
    <Modal title="Rotate Secret" onClose={onClose}>
      <ErrorBox error={error} stay />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading the secrets…" />
      ) : list.length === 0 ? (
        <p className="panel-text">No secret here can be rotated.</p>
      ) : (
        <>
          <Field label="Find">
            <input
              value={find}
              placeholder="Name, source or owner"
              onChange={(e) => setFind(e.target.value)}
            />
          </Field>
          <Field label="Secret">
            <select value={id} onChange={(e) => setId(e.target.value)}>
              <option value="">Choose a Secret</option>
              {shown.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name} ({s.sourceLabel})
                </option>
              ))}
            </select>
          </Field>
        </>
      )}
      {rotation && !rotation.policy && (
        <p className="notice warning" role="status">
          Nobody has set how this secret is rotated. Set up its rotation under{" "}
          <a href="#Secrets">Secrets</a> first.
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!rotation?.policy}
          onClick={() => setOpen(true)}
        >
          Continue
        </button>
      </div>
    </Modal>
  );
}

function AccountDialog({
  c,
  people,
  onClose,
  onRecorded,
}: Props & { people: CasePerson[] }) {
  const [userId, setUserId] = useState(""),
    [action, setAction] = useState<"suspend" | "disable">("suspend"),
    [reason, setReason] = useState(""),
    [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const person = people.find((p) => p.id === userId);
  async function ask() {
    setBusy(true);
    setError("");
    try {
      onRecorded(
        await api<Case>(`/cases/${c.id}/accounts`, "POST", {
          userId,
          action,
          reason: reason.trim(),
          confirm: confirm.trim(),
        }),
      );
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Close Account" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void ask();
        }}
      >
        <ErrorBox error={error} />
        <p className="help-text">
          Another administrator must approve this before anything happens.
        </p>
        <Field label="Account">
          <select
            value={userId}
            onChange={(e) => {
              setUserId(e.target.value);
              setConfirm("");
            }}
          >
            <option value="">Choose an Account</option>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="What Happens"
          hint={
            action === "suspend"
              ? "Signed out everywhere, and no sign-in until an administrator makes it active again."
              : "Signed out everywhere, no sign-in, and its API keys are deleted for good."
          }
          keepHint
        >
          <select
            value={action}
            onChange={(e) => setAction(e.target.value as "suspend" | "disable")}
          >
            <option value="suspend">Suspend</option>
            <option value="disable">Disable</option>
          </select>
        </Field>
        <Field label="Reason" hint="5 to 250 characters." keepHint>
          <input
            value={reason}
            maxLength={250}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        {person && (
          <Field label={`Type ${person.name} to Confirm`}>
            <input
              value={confirm}
              autoComplete="off"
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="danger"
            disabled={
              busy ||
              !person ||
              reason.trim().length < 5 ||
              confirm.trim() !== person.name
            }
          >
            {busy ? "Asking…" : "Ask for Approval"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
