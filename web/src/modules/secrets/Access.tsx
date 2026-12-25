// Who else may use, bind, reveal or manage a secret (docs/SECRETS.md
// "Access"): the administrators' list, the form that grants it, and what
// everybody sees and asks for on their own. None of it shows a value.
import { useEffect, useState } from "react";
import { KeyRound, Plus } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  accessState,
  choicesOf,
  fromDateInput,
  itself,
  placeKinds,
  placeText,
  reasonProblem,
  requestState,
  rights,
  rightsText,
  type Access,
  type AppliesKind,
  type Choices,
  type Handover,
  type MyAccess,
  type Right,
  type Secret,
} from "./model";
import { ReasonField } from "./Rotation";
import { PendingTargets } from "./Targets";

/** AccessTable lists grants and requests. onEnd is offered for those still
 * in force. */
export function AccessTable({
  list,
  secret = true,
  who = true,
  onEnd,
  onApproved,
}: {
  list: Access[];
  /** secret and who show the columns of that name. */
  secret?: boolean;
  who?: boolean;
  onEnd?: (a: Access) => void;
  /** onApproved lets an administrator approve what joined later. */
  onApproved?: (text: string) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Access to secrets">
        <thead>
          <tr>
            {secret && <th>SECRET</th>}
            {who && <th>WHO</th>}
            <th>MAY</th>
            <th>APPLIES TO</th>
            <th>UNTIL</th>
            <th>STATE</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((a) => {
            const st = accessState(a);
            const name = who ? a.principalName : a.secretName;
            return (
              <tr key={a.id}>
                {secret && <td>{a.secretName}</td>}
                {who && (
                  <td>
                    {a.principalName}
                    <div className="muted">
                      {a.principalKind === "group" ? "Group" : "Person"}
                    </div>
                  </td>
                )}
                <td>{rightsText(a)}</td>
                <td>
                  {placeText(a)}
                  <PendingTargets
                    kind="grant"
                    id={a.id}
                    name={`the access of ${a.principalName}`}
                    list={a.pending}
                    onDone={onApproved}
                  />
                </td>
                <td>
                  {a.expiresAt ? (
                    formatDateTime(a.expiresAt)
                  ) : (
                    <span className="muted">
                      {a.state === "waiting" ? "Not started" : "No end"}
                    </span>
                  )}
                </td>
                <td>
                  <Status tone={st.tone}>{st.text}</Status>
                  {a.reason && <div className="muted">{a.reason}</div>}
                </td>
                <td>
                  {onEnd && (a.state === "active" || a.state === "waiting") && (
                    <button
                      type="button"
                      aria-label={
                        (a.state === "waiting"
                          ? "Withdraw the request of "
                          : "End access of ") + name
                      }
                      onClick={() => onEnd(a)}
                    >
                      {a.state === "waiting" ? "Withdraw" : "End Access"}
                    </button>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** end asks, then ends a grant. It answers whether it did. */
async function end(a: Access) {
  const waiting = a.state === "waiting";
  if (
    !(await confirmAction({
      title: waiting ? "Withdraw This Request?" : "End This Access?",
      body: waiting
        ? `${a.principalName} no longer asks for ${a.secretName}.`
        : `${a.principalName} may no longer ${a.rights.join(", ")} ${a.secretName}. What is bound already keeps working.`,
      confirmLabel: waiting ? "Withdraw" : "End Access",
    }))
  )
    return false;
  await api(`/secret-access/${a.id}`, "DELETE");
  return true;
}

export function RightsFields({
  value,
  onChange,
  only,
}: {
  value: Right[];
  onChange: (value: Right[]) => void;
  /** only offers these. */
  only?: Right[];
}) {
  return (
    <fieldset className="secret-choices">
      <legend>May</legend>
      {rights
        .filter((r) => !only || only.includes(r.value))
        .map((r) => (
          <label className="check" key={r.value}>
            <input
              type="checkbox"
              checked={value.includes(r.value)}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...value, r.value]
                    : value.filter((x) => x !== r.value),
                )
              }
            />
            <span className="secret-option">
              {r.label}
              <small className="help-text">{r.help}</small>
            </span>
          </label>
        ))}
    </fieldset>
  );
}

/** GrantDialog gives a person or a group access to one secret. */
export function GrantDialog({
  secret,
  onClose,
  onSaved,
}: {
  secret: Pick<Secret, "id" | "name">;
  onClose: () => void;
  onSaved: () => void;
}) {
  const read = useList<Choices>("/secret-access/choices"),
    [kind, setKind] = useState<"user" | "group">("group"),
    [who, setWho] = useState(""),
    [list, setList] = useState<Right[]>(["bind"]),
    [applies, setApplies] = useState<AppliesKind>("server"),
    [ref, setRef] = useState(""),
    [until, setUntil] = useState(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const anywhere = itself(list);
  const where = anywhere ? "any" : applies;
  const place = placeKinds.find((k) => k.value === where);
  async function save() {
    setBusy(true);
    try {
      await api(`/secrets/${secret.id}/access`, "POST", {
        principalKind: kind,
        principalId: who,
        rights: list,
        appliesKind: where,
        appliesRef: where === "any" ? "" : ref,
        expiresAt: fromDateInput(until),
        reason,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Give Access to “${secret.name}”`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error || (read.error ? message(read.error) : "")} />
        <div className="form-grid">
          <Field label="Give Access To">
            <select
              value={kind}
              onChange={(e) => {
                setKind(e.target.value as "user" | "group");
                setWho("");
              }}
            >
              <option value="group">A Group</option>
              <option value="user">A Person</option>
            </select>
          </Field>
          <Field label={kind === "group" ? "Group" : "Person"}>
            <select
              required
              value={who}
              onChange={(e) => setWho(e.target.value)}
            >
              <option value="">Choose…</option>
              {choicesOf(read.data, kind).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <RightsFields value={list} onChange={setList} />
        <div className="form-grid">
          <Field
            label="Applies To"
            hint={anywhere ? "Reveal and manage apply anywhere." : undefined}
          >
            <select
              value={where}
              disabled={anywhere}
              onChange={(e) => {
                setApplies(e.target.value as AppliesKind);
                setRef("");
              }}
            >
              {placeKinds.map((k) => (
                <option key={k.value} value={k.value}>
                  {k.label}
                </option>
              ))}
            </select>
          </Field>
          {where !== "any" && place && (
            <Field label={place.label.replace("One ", "")}>
              <select
                required
                value={ref}
                onChange={(e) => setRef(e.target.value)}
              >
                <option value="">Choose…</option>
                {choicesOf(read.data, where).map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Ends On" hint="Optional.">
            <input
              type="date"
              value={until}
              onChange={(e) => setUntil(e.target.value)}
            />
          </Field>
        </div>
        <Field label="Reason" hint="Optional.">
          <textarea
            rows={2}
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            disabled={list.length === 0}
          >
            Give Access
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** AccessPanel is one secret's access, on its page. */
export function AccessPanel({ secret }: { secret: Secret }) {
  const read = useList<Access[]>(`/secrets/${secret.id}/access`),
    [adding, setAdding] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const approved = (text: string) => {
    setNotice(text);
    void read.reload();
  };
  return (
    <Panel
      title="Access"
      flush={!!read.data?.length}
      action={
        <button type="button" onClick={() => setAdding(true)}>
          <Plus size={16} aria-hidden="true" /> Give Access
        </button>
      }
    >
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading={<LoadingPlaceholder label="Loading access…" kind="table" />}
        empty={<p>Only administrators may use, bind or manage this secret.</p>}
      >
        <AccessTable
          list={read.data ?? []}
          secret={false}
          onApproved={approved}
          onEnd={(a) =>
            void end(a)
              .then((done) => (done ? read.reload() : undefined))
              .catch((e) => setError(message(e)))
          }
        />
      </ListState>
      {adding && (
        <GrantDialog
          secret={secret}
          onClose={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            void read.reload();
          }}
        />
      )}
    </Panel>
  );
}

/** HandoverTable lists the consumers a second administrator agreed to. */
export function HandoverTable({
  list,
  onRevoke,
}: {
  list: Handover[];
  onRevoke: (h: Handover) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Approved uses of secrets">
        <thead>
          <tr>
            <th>SECRET</th>
            <th>GOES TO</th>
            <th>APPROVED</th>
            <th>LAST USED</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((h) => (
            <tr key={h.id}>
              <td>{h.secret}</td>
              <td>{h.consumer}</td>
              <td>
                {formatDateTime(h.agreedAt)}
                <div className="muted">
                  {h.approver}, asked by {h.username}
                </div>
              </td>
              <td>{h.usedAt ? <Ago at={h.usedAt} /> : "Never"}</td>
              <td>
                <button
                  type="button"
                  aria-label={`Revoke ${h.secret} for ${h.consumer}`}
                  onClick={() => onRevoke(h)}
                >
                  Revoke
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Handovers shows them, when there are any. */
function Handovers() {
  const read = useList<Handover[]>("/secret-handovers"),
    [error, setError] = useState("");
  const revoke = async (h: Handover) => {
    if (
      !(await confirmAction({
        title: "Revoke This Use?",
        body: `The next time ${h.consumer} runs, another administrator is asked again whether it gets ${h.secret}.`,
        confirmLabel: "Revoke",
      }))
    )
      return;
    try {
      await api(`/secret-handovers/${h.id}`, "DELETE");
      await read.reload();
    } catch (e) {
      setError(message(e));
    }
  };
  if (read.data && read.data.length === 0 && !read.error) return null;
  return (
    <>
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading={
          <LoadingPlaceholder label="Loading approved uses…" kind="table" />
        }
        empty={null}
      >
        <Panel title="Approved Uses" flush>
          <HandoverTable
            list={read.data ?? []}
            onRevoke={(h) => void revoke(h)}
          />
        </Panel>
      </ListState>
    </>
  );
}

/** AccessTab lists access to every secret, for administrators. */
export function AccessTab() {
  const read = useList<Access[]>("/secret-access"),
    [text, setText] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const q = text.trim().toLowerCase();
  const list = (read.data ?? []).filter(
    (a) =>
      !q ||
      [a.secretName, a.principalName, a.appliesName].some((v) =>
        v.toLowerCase().includes(q),
      ),
  );
  const approved = (text: string) => {
    setNotice(text);
    void read.reload();
  };
  return (
    <>
      <p className="help-text">
        Administrators may use every secret. Everybody else needs access to one
        before they can name it in a Stack, a container or automation. Give it
        on the secret’s own page.
      </p>
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field label="Search">
          <input
            type="search"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
      </div>
      <ListState
        read={read}
        loading={<LoadingPlaceholder label="Loading access…" kind="table" />}
        empty={
          <Empty title="No Access Given">
            Only administrators may use or bind secrets.
          </Empty>
        }
      >
        <Panel title="Access" flush>
          <AccessTable
            list={list}
            onApproved={approved}
            onEnd={(a) =>
              void end(a)
                .then((done) => (done ? read.reload() : undefined))
                .catch((e) => setError(message(e)))
            }
          />
        </Panel>
      </ListState>
      <Handovers />
    </>
  );
}

/** AskDialog asks an administrator for access for a limited time. */
export function AskDialog({
  environments,
  maxHours,
  mayReveal,
  onClose,
  onSaved,
}: {
  environments: Pick<Environment, "id" | "name">[];
  maxHours: number;
  mayReveal: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(""),
    [list, setList] = useState<Right[]>(["bind"]),
    [server, setServer] = useState(""),
    [stack, setStack] = useState(""),
    [hours, setHours] = useState(Math.min(8, maxHours)),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const anywhere = itself(list) || !server;
  const onStack = !anywhere && !!stack.trim();
  async function save() {
    setBusy(true);
    try {
      await api("/secret-access/requests", "POST", {
        name: name.trim(),
        rights: list,
        appliesKind: anywhere ? "any" : onStack ? "stack" : "server",
        appliesRef: anywhere
          ? ""
          : onStack
            ? `${server}/${stack.trim()}`
            : server,
        hours,
        reason,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Ask for Access" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field label="Secret" hint="Its name.">
          <input
            required
            autoComplete="off"
            spellCheck={false}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <RightsFields
          value={list}
          onChange={setList}
          only={mayReveal ? undefined : ["use", "bind", "manage"]}
        />
        <div className="form-grid">
          {!itself(list) && (
            <Field label="Server">
              <select
                value={server}
                onChange={(e) => setServer(e.target.value)}
              >
                <option value="">Anywhere</option>
                {environments.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {!anywhere && (
            <Field label="Stack" hint="Optional. The name of one on it.">
              <input
                autoComplete="off"
                spellCheck={false}
                value={stack}
                onChange={(e) => setStack(e.target.value)}
              />
            </Field>
          )}
          <Field
            label="For (Hours)"
            hint={`1 to ${maxHours.toLocaleString()}.`}
          >
            <input
              type="number"
              required
              min={1}
              max={maxHours}
              value={hours}
              onChange={(e) => setHours(Number(e.target.value))}
            />
          </Field>
        </div>
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            disabled={
              list.length === 0 || !name.trim() || !!reasonProblem(reason)
            }
          >
            Ask for Access
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** MyAccessTab is everybody's own: what they were given and asked for. */
export function MyAccessTab({
  environments,
  onReveal,
  version,
}: {
  environments: Environment[];
  /** onReveal asks for a value, or opens an approved request. */
  onReveal: (id: string, name: string, request?: string) => void;
  /** version changes when the page should read again. */
  version: number;
}) {
  const read = useList<MyAccess>("/secret-access/mine"),
    [asking, setAsking] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const { reload } = read;
  useEffect(() => {
    if (version) void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [version]);
  const v = read.data;
  const revealable = (v?.reveal ? v.access : []).filter(
    (a, i, all) =>
      a.state === "active" &&
      a.rights.includes("reveal") &&
      all.findIndex(
        (b) =>
          b.secretId === a.secretId &&
          b.state === "active" &&
          b.rights.includes("reveal"),
      ) === i,
  );
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <ListState
        read={read}
        loading={
          <LoadingPlaceholder label="Loading your access…" kind="table" />
        }
        empty={null}
      >
        <Panel
          title="Your Access"
          flush={!!v?.access.length}
          action={
            <button
              type="button"
              className="primary"
              onClick={() => setAsking(true)}
            >
              <KeyRound size={16} aria-hidden="true" /> Ask for Access
            </button>
          }
        >
          {v?.access.length ? (
            <AccessTable
              list={v.access}
              who={false}
              onEnd={(a) =>
                void end(a)
                  .then((done) => (done ? read.reload() : undefined))
                  .catch((e) => setError(message(e)))
              }
            />
          ) : (
            <p>
              You have not been given access to a secret. An administrator
              answers what you ask for.
            </p>
          )}
        </Panel>
        {revealable.length > 0 && (
          <Panel title="Secrets You May Ask to See">
            <div className="secret-asks">
              {revealable.map((a) => (
                <button
                  type="button"
                  key={a.secretId}
                  onClick={() => onReveal(a.secretId, a.secretName)}
                >
                  Reveal {a.secretName}
                </button>
              ))}
            </div>
          </Panel>
        )}
        {!!v?.reveals.length && (
          <Panel title="Your Reveals" flush>
            <div className="table-scroll">
              <table aria-label="Your reveals">
                <thead>
                  <tr>
                    <th>WHEN</th>
                    <th>SECRET</th>
                    <th>REASON</th>
                    <th>STATE</th>
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {v.reveals.map((r) => {
                    const st = requestState(r.request);
                    return (
                      <tr key={r.request.id}>
                        <td>
                          <Ago at={r.request.createdAt} />
                        </td>
                        <td>{r.secretName}</td>
                        <td>{r.request.reason}</td>
                        <td>
                          <Status tone={st.tone}>{st.text}</Status>
                        </td>
                        <td>
                          {r.request.canOpen && (
                            <button
                              type="button"
                              onClick={() =>
                                onReveal(r.secretId, r.secretName, r.request.id)
                              }
                            >
                              Open Value
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </Panel>
        )}
      </ListState>
      {asking && v && (
        <AskDialog
          environments={environments}
          maxHours={v.maxHours}
          mayReveal={v.reveal}
          onClose={() => setAsking(false)}
          onSaved={() => {
            setAsking(false);
            setNotice(
              "Asked. If there is a secret of that name, an administrator answers under Approvals.",
            );
            void read.reload();
          }}
        />
      )}
    </>
  );
}
