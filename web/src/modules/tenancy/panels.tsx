// Panels both the Tenants page (platform staff) and a tenant's own pages
// use: members, invitations and activity. base is the API path of the
// tenant ("/tenants/2" for staff, "/tenant" inside the tenant); actorRole
// is "platform" for staff, else the person's role in the tenant.
import { RoleOptions, useOwnRoles } from "./roles";
import { PanelTitle } from "./title";
import { useEffect, useState, type FormEvent } from "react";
import { Copy, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import {
  actionLabel,
  inviteLink,
  roleLabel,
  tenantRoles,
  type NewInvitation,
  type TenantEvent,
  type TenantInvitation,
  type TenantMember,
} from "./types";

const owns = (actorRole: string) =>
  actorRole === "owner" || actorRole === "platform";
/** The built-in roles someone may give. */
const givable = (actorRole: string) =>
  tenantRoles.filter((r) => r !== "owner" || owns(actorRole));

/** Members lists a tenant's people; managers change roles and remove. */
export function MembersPanel({
  base,
  actorRole,
  manage,
  selfId,
  onAdd,
}: {
  base: string;
  actorRole: string;
  manage: boolean;
  selfId?: string;
  onAdd?: () => void;
}) {
  const [members, setMembers] = useState<TenantMember[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // The platform's staff give the built-in roles only.
  const own = useOwnRoles(manage && base === "/tenant");
  const load = () =>
    api<TenantMember[]>(base + "/members")
      .then((m) => {
        setMembers(m);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base]);
  async function change(m: TenantMember, role: string) {
    setBusy(true);
    try {
      await api(base + "/members/" + m.userId, "PUT", { role });
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(m: TenantMember) {
    const ok = await confirmAction({
      title: `Remove “${m.username}”?`,
      body: "They leave this tenant on their next click. Someone with no other tenant is signed out everywhere. The record of their membership is kept.",
      confirmLabel: "Remove Member",
      danger: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api(base + "/members/" + m.userId, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!members)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  const active = members.filter((m) => !m.removedAt);
  return (
    <section className="panel tenancy-panel" aria-labelledby="members-title">
      <div className="tenancy-panel-head">
        <PanelTitle id="members-title">Members</PanelTitle>
        {manage && onAdd && (
          <button type="button" onClick={onAdd}>
            <Plus size={16} aria-hidden="true" /> Add Member
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {active.length === 0 ? (
        <Empty title="No Members Yet">
          Invite the first owner from Invitations. Nobody can enter this tenant
          until someone accepts.
        </Empty>
      ) : (
        <TableWrap label="Members">
          <table>
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col">Role</th>
                <th scope="col">Second Factor</th>
                <th scope="col">Added</th>
                {manage && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {members.map((m) => {
                const removed = !!m.removedAt;
                const ownerRow = m.role === "owner";
                const mayChange =
                  manage &&
                  !removed &&
                  (owns(actorRole) || !ownerRow) &&
                  m.userId !== selfId;
                return (
                  <tr key={m.userId} className={removed ? "muted" : undefined}>
                    <td>
                      <strong>{m.displayName || m.username}</strong>
                      {(m.displayName || m.email) && (
                        <div className="muted">
                          {[m.displayName ? m.username : "", m.email]
                            .filter(Boolean)
                            .join(" · ")}
                        </div>
                      )}
                    </td>
                    <td>
                      {mayChange ? (
                        <select
                          aria-label={`Role of ${m.username}`}
                          value={m.role}
                          disabled={busy}
                          onChange={(e) => void change(m, e.target.value)}
                        >
                          <RoleOptions
                            builtIn={givable(actorRole)}
                            own={own}
                            now={{ role: m.role, name: m.roleName }}
                          />
                        </select>
                      ) : removed ? (
                        <Status tone="neutral">
                          Removed {formatDateTime(m.removedAt!)}
                        </Status>
                      ) : (
                        roleLabel(m.role, m.roleName)
                      )}
                    </td>
                    <td>
                      {m.mfa ? (
                        <Status tone="good">Set Up</Status>
                      ) : (
                        <Status tone="warn">Not Set Up</Status>
                      )}
                    </td>
                    <td>
                      <Ago at={m.addedAt} />
                      {m.addedBy && <div className="muted">by {m.addedBy}</div>}
                    </td>
                    {manage && (
                      <td>
                        {mayChange && (
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() => void remove(m)}
                          >
                            Remove
                          </button>
                        )}
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}

/** AddMemberDialog adds an existing account by username (platform staff). */
export function AddMemberDialog({
  base,
  onClose,
  onDone,
}: {
  base: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      await api(base + "/members", "POST", {
        username: f.get("username"),
        role: f.get("role"),
      });
      onDone();
    } catch (err) {
      errs.fail(err, { username: ["username", "account"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Add Member" onClose={onClose}>
      <form onSubmit={submit}>
        <p className="help-text">
          Adds someone who already has an account. Platform staff added to a
          tenant stay platform staff.
        </p>
        <ErrorBox error={errs.error} stay />
        <Field label="Username" {...errs.field("username")}>
          <input name="username" required maxLength={64} autoComplete="off" />
        </Field>
        <Field label="Role">
          <select name="role" defaultValue="viewer">
            {tenantRoles.map((r) => (
              <option key={r} value={r}>
                {roleLabel(r)}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Add Member
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** InvitationLink shows a new invitation's link once, with Copy. */
export function InvitationLink({ invitation }: { invitation: NewInvitation }) {
  const [copied, setCopied] = useState(false);
  const link = inviteLink(invitation.path);
  return (
    <div className="success tenancy-invite-link" role="status">
      {invitation.email && !invitation.mailError ? (
        <p>
          Invitation sent to {invitation.email}, until{" "}
          {formatDateTime(invitation.expiresAt)}. This is the same link; it is
          shown once and works once.
        </p>
      ) : (
        <p>
          Invitation created, until {formatDateTime(invitation.expiresAt)}. This
          link is shown once and works once: send it privately.
        </p>
      )}
      {invitation.mailError && <p>{invitation.mailError}</p>}
      <div className="tenancy-copy">
        <input
          readOnly
          value={link}
          aria-label="Invitation link"
          onFocus={(e) => e.currentTarget.select()}
        />
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              ?.writeText(link)
              .then(() => setCopied(true))
              .catch(() => {})
          }
        >
          <Copy size={16} aria-hidden="true" />{" "}
          {copied ? "Copied" : "Copy Link"}
        </button>
      </div>
    </div>
  );
}

const stateTone = {
  open: "good",
  accepted: "neutral",
  revoked: "neutral",
  expired: "warn",
} as const;
const stateLabel = {
  open: "Open",
  accepted: "Accepted",
  revoked: "Revoked",
  expired: "Expired",
};

/** Invitations lists a tenant's invitations and makes new ones. */
export function InvitationsPanel({
  base,
  actorRole,
  writable = true,
}: {
  base: string;
  actorRole: string;
  writable?: boolean;
}) {
  const [items, setItems] = useState<TenantInvitation[] | null>(null),
    [error, setError] = useState(""),
    [creating, setCreating] = useState(false),
    [made, setMade] = useState<NewInvitation | null>(null);
  const load = () =>
    api<TenantInvitation[]>(base + "/invitations")
      .then((i) => {
        setItems(i);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base]);
  async function revoke(i: TenantInvitation) {
    const ok = await confirmAction({
      title: `Revoke the ${roleLabel(i.role, i.roleName)} Invitation?`,
      body: "Its link stops working at once.",
      confirmLabel: "Revoke Invitation",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(base + "/invitations/" + i.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="invites-title">
      <div className="tenancy-panel-head">
        <PanelTitle id="invites-title">Invitations</PanelTitle>
        {writable && (
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            <Plus size={16} aria-hidden="true" /> Invite Someone
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {made && <InvitationLink invitation={made} />}
      {items === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : items.length === 0 ? (
        <Empty
          title="No Invitations"
          action={
            writable ? (
              <button type="button" onClick={() => setCreating(true)}>
                Invite Someone
              </button>
            ) : undefined
          }
        >
          An invitation link lets one person join this tenant with one role. It
          works once and lasts up to 30 days.
        </Empty>
      ) : (
        <TableWrap label="Invitations">
          <table>
            <thead>
              <tr>
                <th scope="col">Role</th>
                <th scope="col">State</th>
                <th scope="col">Expires</th>
                <th scope="col">Note</th>
                <th scope="col">Created</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {items.map((i) => (
                <tr key={i.id}>
                  <td>{roleLabel(i.role, i.roleName)}</td>
                  <td>
                    <Status tone={stateTone[i.state]}>
                      {stateLabel[i.state]}
                      {i.acceptedBy ? " by " + i.acceptedBy : ""}
                    </Status>
                  </td>
                  <td>{formatDateTime(i.expiresAt)}</td>
                  <td>
                    {i.note || "None"}
                    {i.email && <div className="muted">Sent to {i.email}</div>}
                  </td>
                  <td>
                    <Ago at={i.createdAt} />
                    <div className="muted">by {i.createdBy}</div>
                  </td>
                  <td>
                    {writable &&
                      i.state === "open" &&
                      (i.role !== "owner" || owns(actorRole)) && (
                        <button type="button" onClick={() => void revoke(i)}>
                          Revoke
                        </button>
                      )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {creating && (
        <InviteDialog
          base={base}
          actorRole={actorRole}
          onClose={() => setCreating(false)}
          onDone={(inv) => {
            setCreating(false);
            setMade(inv);
            void load();
          }}
        />
      )}
    </section>
  );
}

function InviteDialog({
  base,
  actorRole,
  onClose,
  onDone,
}: {
  base: string;
  actorRole: string;
  onClose: () => void;
  onDone: (i: NewInvitation) => void;
}) {
  const errs = useFormErrors();
  const own = useOwnRoles(base === "/tenant");
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      onDone(
        await api<NewInvitation>(base + "/invitations", "POST", {
          role: f.get("role"),
          note: f.get("note"),
          email: String(f.get("email") ?? "").trim(),
          days: Number(f.get("days")),
        }),
      );
    } catch (err) {
      errs.fail(err, { note: "note", days: ["days", "last"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Invite Someone" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        <Field label="Role">
          <select name="role" defaultValue="viewer">
            <RoleOptions builtIn={givable(actorRole)} own={own} />
          </select>
        </Field>
        <Field
          label="Note (optional)"
          hint="Shown to the person who opens the link."
          {...errs.field("note")}
        >
          <input name="note" maxLength={200} />
        </Field>
        <Field
          label="Send the link to (optional)"
          hint="Without an address, you send the link yourself."
          keepHint
        >
          <input name="email" type="email" maxLength={254} autoComplete="off" />
        </Field>
        <Field label="Valid for (days)" {...errs.field("days")}>
          <input
            name="days"
            type="number"
            min={1}
            max={30}
            defaultValue={7}
            required
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Invitation
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** Activity is a tenant's own trail, newest first. */
export function ActivityPanel({ base }: { base: string }) {
  const [events, setEvents] = useState<TenantEvent[] | null>(null),
    [error, setError] = useState(""),
    [more, setMore] = useState(false);
  const load = (before?: number) =>
    api<TenantEvent[]>(base + "/activity" + (before ? "?before=" + before : ""))
      .then((page) => {
        setEvents((prev) => (before && prev ? [...prev, ...page] : page));
        setMore(page.length === 100);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base]);
  return (
    <section className="panel tenancy-panel" aria-labelledby="activity-title">
      <PanelTitle id="activity-title">Activity</PanelTitle>
      <p className="help-text">
        Every change to this tenant, its members, invitations and policy, and
        every support access by the platform&apos;s staff.
      </p>
      <ErrorBox error={error} />
      {events === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : events.length === 0 ? (
        <Empty title="No Activity Yet">
          Changes to this tenant appear here as they happen.
        </Empty>
      ) : (
        <>
          <TableWrap label="Activity">
            <table>
              <thead>
                <tr>
                  <th scope="col">When</th>
                  <th scope="col">Who</th>
                  <th scope="col">What</th>
                  <th scope="col">Details</th>
                </tr>
              </thead>
              <tbody>
                {events.map((e) => (
                  <tr key={e.id}>
                    <td>
                      <Ago at={e.at} />
                    </td>
                    <td>{e.actor || "System"}</td>
                    <td>
                      {actionLabel(e.action)}
                      {e.outcome && e.outcome !== "success" && (
                        <div className="muted">{e.outcome}</div>
                      )}
                    </td>
                    <td>{describe(e.details)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          {more && (
            <button
              type="button"
              onClick={() => void load(events[events.length - 1].id)}
            >
              Show Older
            </button>
          )}
        </>
      )}
    </section>
  );
}

// describe turns an entry's details into a short line.
function describe(d?: Record<string, unknown>) {
  if (!d) return "";
  const parts: string[] = [];
  if (typeof d.username === "string") parts.push(d.username);
  if (typeof d.role === "string")
    parts.push(
      roleLabel(d.role.startsWith("custom-") ? "Your Own Role" : d.role),
    );
  if (typeof d.reason === "string") parts.push("Reason: " + d.reason);
  if (typeof d.until === "string")
    parts.push("until " + formatDateTime(d.until));
  if (typeof d.name === "string") parts.push(d.name);
  return parts.join(" · ");
}
