import { useState, type FormEvent } from "react";
import ActionGroup from "../../components/ActionGroup";
import type { RowAction } from "../../components/RowMenu";
import { Badge, Field, Modal, TableWrap } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { LiveList, useChange, useLive } from "./LiveParts";
import type { Detail } from "./model";

// The local accounts of a Windows device (docs/WINDOWS.md), and the dialogs
// that the accounts of a domain share with them.

type User = {
  name: string;
  fullName: string;
  description: string;
  enabled: boolean;
  locked: boolean;
  builtIn: boolean;
  lastSignIn: string;
  passwordSet: string;
  groups: string[] | null;
};
type Group = { name: string; description: string; members: string[] | null };
type Users = { users?: User[]; groups?: Group[] };

// Asking is the dialog that is open, and for which account.
type Asking = { kind: "create" | "password" | "join"; name: string };
type Change = ReturnType<typeof useChange>;

export type Account = {
  name: string;
  enabled: boolean;
  locked: boolean;
  groups: string[] | null;
};

// accountActions are what can be done with an account of a computer or a
// domain.
export function accountActions(
  a: Account,
  say: Change,
  ask: (x: Asking) => void,
): RowAction[] {
  const at = { name: a.name, title: a.name };
  return [
    ...(a.locked
      ? [
          {
            label: "Unlock",
            onSelect: () => say.change(at, "unlock", "unlocked"),
          },
        ]
      : []),
    {
      label: "Set Password",
      onSelect: () => ask({ kind: "password", name: a.name }),
    },
    {
      label: "Add to Group",
      onSelect: () => ask({ kind: "join", name: a.name }),
    },
    ...(a.groups ?? []).map((g): RowAction => ({
      label: "Remove from " + g,
      danger: true,
      onSelect: () =>
        say.change({ ...at, value: g }, "leave", `no longer in ${g}`, {
          title: `Remove “${a.name}” from ${g}?`,
          body: "The account loses what this group allows, at its next sign-in.",
          confirmLabel: "Remove from Group",
        }),
    })),
    a.enabled
      ? {
          label: "Disable",
          danger: true,
          onSelect: () =>
            say.change(at, "disable", "disabled", {
              title: `Disable “${a.name}”?`,
              body: "Nobody can sign in with this account until it is enabled. Who is signed in now stays signed in.",
              confirmLabel: "Disable Account",
            }),
        }
      : {
          label: "Enable",
          onSelect: () => say.change(at, "enable", "enabled"),
        },
  ];
}

export function AccountDialog({
  asking,
  groups,
  domain,
  say,
  onClose,
}: {
  asking: Asking;
  // groups are those to choose from; none asks for a name.
  groups?: string[];
  domain?: boolean;
  say: Change;
  onClose: () => void;
}) {
  const [name, setName] = useState(asking.name),
    [full, setFull] = useState(""),
    [secret, setSecret] = useState(""),
    [group, setGroup] = useState("");
  const titles = {
    create: "New Account",
    password: "Set Password of " + asking.name,
    join: `Add ${asking.name} to a Group`,
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    const at = { name: name.trim(), title: name.trim() };
    const said = {
      create: "created",
      password: "password changed",
      join: "added to " + group,
    }[asking.kind];
    const value = asking.kind === "join" ? group.trim() : full.trim();
    onClose();
    await say.change({ ...at, value, secret }, asking.kind, said);
  }
  return (
    <Modal title={titles[asking.kind]} onClose={onClose}>
      <form onSubmit={submit}>
        {asking.kind === "create" && (
          <>
            <Field label="Name">
              <input
                required
                maxLength={20}
                autoComplete="off"
                spellCheck={false}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field label="Full Name">
              <input
                maxLength={256}
                autoComplete="off"
                value={full}
                onChange={(e) => setFull(e.target.value)}
              />
            </Field>
          </>
        )}
        {asking.kind === "join" ? (
          <Field label="Group">
            {groups ? (
              <select
                required
                value={group}
                onChange={(e) => setGroup(e.target.value)}
              >
                <option value="">Choose a group</option>
                {groups.map((g) => (
                  <option key={g}>{g}</option>
                ))}
              </select>
            ) : (
              <input
                required
                maxLength={256}
                spellCheck={false}
                value={group}
                onChange={(e) => setGroup(e.target.value)}
              />
            )}
          </Field>
        ) : (
          <Field label="Password">
            <input
              required
              type="password"
              maxLength={127}
              autoComplete="new-password"
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
            />
          </Field>
        )}
        <p className="muted">
          {asking.kind === "join"
            ? "The account has what the group allows from its next sign-in."
            : asking.kind === "create"
              ? "The account joins the group Users. WeManageIt does not keep the password."
              : domain
                ? "The person chooses a new one at the next sign-in. WeManageIt does not keep the password."
                : "The person loses what Windows encrypted with the old password, such as encrypted files and saved passwords. WeManageIt does not keep the new one."}
        </p>
        <div className="button-row">
          <button className="primary" type="submit">
            {
              {
                create: "Create Account",
                password: "Set Password",
                join: "Add to Group",
              }[asking.kind]
            }
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function UsersLive({ d, admin }: { d: Detail; admin: boolean }) {
  const read = useLive<Users>(d, "users");
  const say = useChange(d, "users", () => void read.retry());
  const [asking, ask] = useState<Asking | null>(null);
  const groups = read.data?.groups ?? [];
  return (
    <>
      <LiveList
        d={d}
        title="Local Accounts"
        noun="accounts"
        read={read}
        rows={read.data?.users ?? []}
        text={(u) =>
          `${u.name} ${u.fullName} ${u.description} ${(u.groups ?? []).join(" ")}`
        }
        say={say}
        head={["Account", "State", "Groups", "Last Sign-In"]}
        actions={admin}
        tools={
          admin && (
            <button
              type="button"
              className="primary"
              disabled={!!say.busy || !read.data}
              onClick={() => ask({ kind: "create", name: "" })}
            >
              New Account
            </button>
          )
        }
        row={(u) => (
          <tr key={u.name}>
            <td>
              <strong>{u.name}</strong>
              {(u.fullName || u.description) && (
                <small>{u.fullName || u.description}</small>
              )}
            </td>
            <td>
              {u.locked ? (
                <Badge tone="warn">Locked Out</Badge>
              ) : u.enabled ? (
                <Badge tone="good">Enabled</Badge>
              ) : (
                <Badge>Disabled</Badge>
              )}
            </td>
            <td>{(u.groups ?? []).join(", ") || "None"}</td>
            <td>{u.lastSignIn ? <Ago at={u.lastSignIn} /> : "Never"}</td>
            {admin && (
              <td>
                <ActionGroup
                  target={u.name}
                  main={[]}
                  more={[
                    ...accountActions(u, say, ask),
                    ...(u.builtIn
                      ? []
                      : [
                          {
                            label: "Delete",
                            danger: true,
                            onSelect: () =>
                              say.change(
                                { name: u.name, title: u.name },
                                "delete",
                                "deleted",
                                {
                                  title: `Delete “${u.name}”?`,
                                  body: "This cannot be undone: a new account with the same name does not get its rights back. Its files stay on the computer.",
                                  confirmLabel: "Delete Account",
                                },
                              ),
                          },
                        ]),
                  ]}
                />
              </td>
            )}
          </tr>
        )}
      />
      {groups.some((g) => g.members?.length) && (
        <section className="panel" aria-label="Local groups">
          <h2>Local Groups</h2>
          <TableWrap>
            <table aria-label="Local groups">
              <thead>
                <tr>
                  <th>Group</th>
                  <th>Members</th>
                </tr>
              </thead>
              <tbody>
                {groups
                  .filter((g) => g.members?.length)
                  .map((g) => (
                    <tr key={g.name}>
                      <td>
                        {g.name}
                        {g.description && <small>{g.description}</small>}
                      </td>
                      <td>{g.members!.join(", ")}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </TableWrap>
        </section>
      )}
      {asking && (
        <AccountDialog
          asking={asking}
          groups={groups.map((g) => g.name)}
          say={say}
          onClose={() => ask(null)}
        />
      )}
    </>
  );
}
