// A tenant's own secrets (docs/TENANTS.md "Secrets"): names for every
// member, values only through a reveal by an Owner or Admin with a recent
// sign-in and a reason. The list never holds a value.
import { useState } from "react";
import { Eye, Pencil, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { confirmAction, TargetScope } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import RevealDialog from "../secrets/RevealDialog";
import { requestState } from "../secrets/model";

export type TenantSecret = {
  id: string;
  name: string;
  purpose: string;
  version: number;
  changedAt: string;
  changedBy: string;
  usedAt: string | null;
  stacks: string[];
};

export type TenantSecretRequest = {
  id: string;
  secretId: string;
  secretName: string;
  username: string;
  reason: string;
  state: "waiting" | "approved" | "done" | "rejected" | "expired";
  approver: string;
  createdAt: string;
  mine: boolean;
};

export type TenantSecrets = {
  items: TenantSecret[];
  secondApprover: boolean;
  requests: TenantSecretRequest[];
};

export function TenantSecretsTable({
  items,
  manage,
  onReveal,
  onEdit,
  onDelete,
}: {
  items: TenantSecret[];
  manage: boolean;
  onReveal: (s: TenantSecret) => void;
  onEdit: (s: TenantSecret) => void;
  onDelete: (s: TenantSecret) => void;
}) {
  return (
    <TableWrap label="Secrets">
      <table>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Used By</th>
            <th scope="col">Last Changed</th>
            <th scope="col">Last Used</th>
            {manage && <th scope="col">Actions</th>}
          </tr>
        </thead>
        <tbody>
          {items.map((s) => (
            <tr key={s.id}>
              <th scope="row">
                <span className="mono">{s.name}</span>
                {s.purpose && <div className="muted small">{s.purpose}</div>}
              </th>
              <td>
                {s.stacks.join(", ") || <span className="muted">Nothing</span>}
              </td>
              <td>
                <Ago at={s.changedAt} />
                {s.changedBy && (
                  <div className="muted small">by {s.changedBy}</div>
                )}
              </td>
              <td>
                {s.usedAt ? (
                  <Ago at={s.usedAt} />
                ) : (
                  <span className="muted">Never</span>
                )}
              </td>
              {manage && (
                <td>
                  <ActionGroup
                    target={s.name}
                    main={[
                      {
                        label: "Reveal",
                        icon: Eye,
                        onSelect: () => onReveal(s),
                      },
                    ]}
                    more={[
                      {
                        label: "Edit Secret",
                        icon: Pencil,
                        onSelect: () => onEdit(s),
                      },
                      {
                        label: "Delete Secret",
                        icon: Trash2,
                        danger: true,
                        disabled: s.stacks.length > 0,
                        reason: s.stacks.length
                          ? "A Stack still uses it."
                          : undefined,
                        showReason: true,
                        onSelect: () => onDelete(s),
                      },
                    ]}
                  />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** TenantRequests lists asked reveals: another Admin answers, the person who
 * asked opens. */
export function TenantRequests({
  requests,
  onAnswer,
  onOpen,
}: {
  requests: TenantSecretRequest[];
  onAnswer: (r: TenantSecretRequest, action: "approve" | "reject") => void;
  onOpen: (r: TenantSecretRequest) => void;
}) {
  return (
    <TableWrap label="Reveal requests">
      <table>
        <thead>
          <tr>
            <th scope="col">When</th>
            <th scope="col">Secret</th>
            <th scope="col">Who</th>
            <th scope="col">Reason</th>
            <th scope="col">State</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {requests.map((r) => {
            const st = requestState(r);
            return (
              <tr key={r.id}>
                <td>
                  <Ago at={r.createdAt} />
                </td>
                <td className="mono">{r.secretName}</td>
                <td>{r.username}</td>
                <td>{r.reason}</td>
                <td>
                  <Status tone={st.tone}>{st.text}</Status>
                  {r.approver && (
                    <div className="muted small">by {r.approver}</div>
                  )}
                </td>
                <td>
                  <div className="tenancy-row-actions">
                    {r.state === "waiting" && !r.mine && (
                      <>
                        <button
                          type="button"
                          onClick={() => onAnswer(r, "approve")}
                        >
                          Approve
                          <span className="sr-only">
                            {" "}
                            the reveal of {r.secretName} for {r.username}
                          </span>
                        </button>
                        <button
                          type="button"
                          onClick={() => onAnswer(r, "reject")}
                        >
                          Reject
                          <span className="sr-only">
                            {" "}
                            the reveal of {r.secretName} for {r.username}
                          </span>
                        </button>
                      </>
                    )}
                    {r.state === "approved" && r.mine && (
                      <button type="button" onClick={() => onOpen(r)}>
                        Open Value
                        <span className="sr-only"> of {r.secretName}</span>
                      </button>
                    )}
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableWrap>
  );
}

function SecretDialog({
  secret,
  onClose,
  onSaved,
}: {
  secret?: TenantSecret;
  onClose: () => void;
  onSaved: (notice: string) => void;
}) {
  const [name, setName] = useState(secret?.name ?? ""),
    [purpose, setPurpose] = useState(secret?.purpose ?? ""),
    [how, setHow] = useState<"keep" | "generate" | "value">(
      secret ? "keep" : "generate",
    ),
    [value, setValue] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    try {
      await api(
        "/tenant/secrets" + (secret ? "/" + secret.id : ""),
        secret ? "PUT" : "POST",
        {
          name,
          purpose,
          ...(how === "generate" ? { generate: true } : {}),
          ...(how === "value" ? { value } : {}),
          version: secret?.version ?? 0,
        },
      );
      onSaved(
        !secret
          ? `Secret “${name}” created.`
          : how === "keep"
            ? "Secret saved."
            : "Secret saved. Deploy the Stacks that use it to give them the new value.",
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={secret ? `Edit “${secret.name}”` : "Create Secret"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        {!secret && (
          <Field label="Name" hint="Letters, digits and underscores.">
            <input
              required
              maxLength={128}
              pattern="[A-Za-z_][A-Za-z0-9_]*"
              autoComplete="off"
              spellCheck={false}
              className="mono"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        )}
        <Field label="Purpose" hint="Never write the value here." keepHint>
          <input
            maxLength={500}
            value={purpose}
            onChange={(e) => setPurpose(e.target.value)}
          />
        </Field>
        <Field label="Value">
          <select
            value={how}
            onChange={(e) => {
              setHow(e.target.value as typeof how);
              setValue("");
            }}
          >
            {secret && <option value="keep">Keep the Current Value</option>}
            <option value="generate">Generate a Random Value</option>
            <option value="value">Enter a Value</option>
          </select>
        </Field>
        {how === "value" && (
          <Field label="New Value">
            <input
              type="password"
              required
              autoComplete="new-password"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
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
          >
            {secret ? "Save Secret" : "Create Secret"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function DeleteDialog({
  secret,
  onClose,
  onDone,
}: {
  secret: TenantSecret;
  onClose: () => void;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function remove() {
    setBusy(true);
    try {
      await api(`/tenant/secrets/${secret.id}`, "DELETE", { confirm });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Delete Secret “${secret.name}”?`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void remove();
        }}
      >
        <ErrorBox error={error} />
        <TargetScope target={{ kind: "Secret", names: [secret.name] }} />
        <p>No Stack uses it. It cannot be restored.</p>
        <Field label={`Type ${secret.name} to Confirm`}>
          <input
            required
            autoComplete="off"
            spellCheck={false}
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="danger"
            busy={busy}
            disabled={confirm !== secret.name}
          >
            Delete Secret
          </Button>
        </div>
      </form>
    </Modal>
  );
}

type Dialog =
  | { kind: "create" }
  | { kind: "edit" | "delete" | "reveal"; secret: TenantSecret }
  | { kind: "open"; request: TenantSecretRequest };

/** SecretsPanel is the tenant view's Secrets tab. manage shows what only
 * Owners and Admins may do (the server checks the same). */
export function SecretsPanel({ manage }: { manage: boolean }) {
  const read = useList<TenantSecrets>("/tenant/secrets"),
    [dialog, setDialog] = useState<Dialog | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const done = (text = "") => {
    setDialog(null);
    setNotice(text);
    void read.reload();
  };
  async function send(path: string, method: string, body?: unknown) {
    try {
      await api(path, method, body);
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void read.reload();
  }
  async function approver(on: boolean) {
    if (
      await confirmAction({
        title: on
          ? "Require a Second Admin?"
          : "Stop Requiring a Second Admin?",
        body: on
          ? "Every reveal then waits until another Owner or Admin of this tenant approves it. With only one, nobody can reveal a secret."
          : "An Owner or Admin can then reveal a secret alone.",
        confirmLabel: on ? "Require a Second Admin" : "Stop Requiring",
      })
    )
      await send("/tenant/secret-settings", "PUT", { secondApprover: on });
  }
  const data = read.data;
  return (
    <section
      className="panel tenancy-panel"
      aria-labelledby="tenant-secrets-title"
    >
      <div className="tenancy-panel-head">
        <h2 id="tenant-secrets-title">Secrets</h2>
        {manage && (
          <button
            type="button"
            className="primary"
            onClick={() => setDialog({ kind: "create" })}
          >
            <Plus size={15} aria-hidden="true" /> Create Secret
          </button>
        )}
      </div>
      <p className="help-text">
        Use a secret in a Stack by writing <code>{"${secret:NAME}"}</code> as
        the value of an environment variable. The value is filled in when the
        Stack is deployed.
      </p>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <ListState
        read={read}
        loading="Loading secrets…"
        empty={
          <Empty title="No Secrets">
            {manage
              ? "Select Create Secret to add the first one."
              : "Your tenant has no secrets yet."}
          </Empty>
        }
      >
        {data && (
          <TenantSecretsTable
            items={data.items}
            manage={manage}
            onReveal={(secret) => setDialog({ kind: "reveal", secret })}
            onEdit={(secret) => setDialog({ kind: "edit", secret })}
            onDelete={(secret) => setDialog({ kind: "delete", secret })}
          />
        )}
      </ListState>
      {manage && data && (
        <label className="check">
          <input
            type="checkbox"
            checked={data.secondApprover}
            onChange={(e) => void approver(e.target.checked)}
          />{" "}
          Require a Second Admin to Reveal
        </label>
      )}
      {manage && !!data?.requests.length && (
        <>
          <h3>Reveal Requests</h3>
          <TenantRequests
            requests={data.requests}
            onAnswer={(r, action) =>
              void send(`/tenant/secret-requests/${r.id}/${action}`, "POST")
            }
            onOpen={(request) => setDialog({ kind: "open", request })}
          />
        </>
      )}
      {(dialog?.kind === "create" || dialog?.kind === "edit") && (
        <SecretDialog
          secret={dialog.kind === "edit" ? dialog.secret : undefined}
          onClose={() => setDialog(null)}
          onSaved={done}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteDialog
          secret={dialog.secret}
          onClose={() => setDialog(null)}
          onDone={() => done("Secret deleted.")}
        />
      )}
      {dialog?.kind === "reveal" && (
        <RevealDialog
          tenant
          id={dialog.secret.id}
          name={dialog.secret.name}
          secondApprover={!!data?.secondApprover}
          onClose={() => done()}
        />
      )}
      {dialog?.kind === "open" && (
        <RevealDialog
          tenant
          id={dialog.request.secretId}
          request={dialog.request.id}
          name={dialog.request.secretName}
          secondApprover
          onClose={() => done()}
        />
      )}
    </section>
  );
}
