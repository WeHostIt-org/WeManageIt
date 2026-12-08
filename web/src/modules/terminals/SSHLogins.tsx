import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";

export type SSHLoginRule = {
  id: string;
  subjectKind: "user" | "group" | "role";
  subject: string;
  subjectName: string;
  logins: string[];
  serverTags: string[];
  stepUp: boolean;
};

export type MySSHLogins = {
  enabled: boolean;
  ready: boolean;
  requireSsh?: boolean;
  logins: { login: string; stepUp: boolean }[];
};

const kinds = { role: "Role", group: "Group", user: "User" } as const;
const roles = ["admin", "operator", "viewer"];

const list = (s: string) =>
  s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

// SSHLogins edits who may log in as which Unix user with an SSH Login
// terminal (step-ca add-on): Core writes each Server's principals from
// these rules.
export function SSHLogins({ onClose }: { onClose: () => void }) {
  const [rules, setRules] = useState<SSHLoginRule[] | null>(null),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<SSHLoginRule | "new" | null>(null);
  const load = useCallback(
    () =>
      api<SSHLoginRule[]>("/ssh-logins")
        .then((r) => {
          setRules(r);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => void load(), [load]);
  useLive(["api:/ssh-logins"], load);
  async function remove(r: SSHLoginRule) {
    try {
      await api("/ssh-logins/" + r.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="SSH Logins" onClose={onClose} wide>
      <HelpTip doc="terminals" className="muted">
        These rules say who may log in to a Server&rsquo;s sshd as which Unix
        user, with a certificate that lasts 5 minutes.
      </HelpTip>
      <p className="muted">root is allowed only where a rule names it.</p>
      <ErrorBox error={error} />
      {rules === null ? (
        <LoadingPlaceholder label="Loading…" />
      ) : rules.length === 0 ? (
        <Empty
          title="No SSH Logins"
          action={
            <button type="button" onClick={() => setEditing("new")}>
              Add Rule
            </button>
          }
        >
          Add a rule to let a user, a group or a role log in to Servers.
        </Empty>
      ) : (
        <div className="table-scroll">
          <table aria-label="SSH Login rules">
            <thead>
              <tr>
                <th>Who</th>
                <th>Logins</th>
                <th>Servers</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rules.map((r) => (
                <tr key={r.id}>
                  <td>
                    {kinds[r.subjectKind]} {r.subjectName}
                  </td>
                  <td>
                    {r.logins.join(", ")}{" "}
                    {r.stepUp && <Badge tone="warn">Sign in again</Badge>}
                  </td>
                  <td>
                    {r.serverTags.length
                      ? "Tagged " + r.serverTags.join(", ")
                      : "Every Server"}
                  </td>
                  <td className="row-actions">
                    <button type="button" onClick={() => setEditing(r)}>
                      Edit
                    </button>
                    <button
                      type="button"
                      aria-label={`Remove the rule for ${r.subjectName}`}
                      onClick={() => void remove(r)}
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" />
          Add Rule
        </button>
      </div>
      {editing && (
        <RuleDialog
          rule={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Modal>
  );
}

type Named = { id: string; name?: string; username?: string };

function RuleDialog({
  rule,
  onClose,
  onSaved,
}: {
  rule: SSHLoginRule | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [kind, setKind] = useState<SSHLoginRule["subjectKind"]>(
      rule?.subjectKind ?? "role",
    ),
    [subject, setSubject] = useState(rule?.subject ?? "admin"),
    [logins, setLogins] = useState(rule?.logins.join(", ") ?? ""),
    [tags, setTags] = useState(rule?.serverTags.join(", ") ?? ""),
    [stepUp, setStepUp] = useState(rule?.stepUp ?? false),
    [choices, setChoices] = useState<Named[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    setChoices([]);
    if (kind === "role") return;
    api<Named[]>(kind === "group" ? "/iam/groups" : "/users")
      .then(setChoices)
      .catch((e) => setError(message(e)));
  }, [kind]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const body = {
        subjectKind: kind,
        subject,
        logins: list(logins),
        serverTags: list(tags),
        stepUp,
      };
      if (rule) await api("/ssh-logins/" + rule.id, "PUT", body);
      else await api("/ssh-logins", "POST", body);
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={rule ? "Edit SSH Login Rule" : "Add SSH Login Rule"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Applies To">
          <select
            value={kind}
            onChange={(e) => {
              const k = e.target.value as SSHLoginRule["subjectKind"];
              setKind(k);
              setSubject(k === "role" ? "admin" : "");
            }}
          >
            <option value="role">A role</option>
            <option value="group">A group</option>
            <option value="user">A user</option>
          </select>
        </Field>
        <Field label={kinds[kind]}>
          <select
            value={subject}
            required
            onChange={(e) => setSubject(e.target.value)}
          >
            {kind === "role" ? (
              roles.map((r) => (
                <option key={r} value={r}>
                  {r[0].toUpperCase() + r.slice(1)}
                </option>
              ))
            ) : (
              <>
                <option value="">Choose…</option>
                {choices.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name ?? c.username}
                  </option>
                ))}
              </>
            )}
          </select>
        </Field>
        <Field
          label="Logins"
          hint="Comma-separated Unix users, such as deploy, www-data."
        >
          <input
            value={logins}
            required
            onChange={(e) => setLogins(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="terminals"
          label="Server Tags"
          hint="Only on Servers with any of these tags. Empty: every Server set up for SSH certificates."
        >
          <input value={tags} onChange={(e) => setTags(e.target.value)} />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={stepUp}
            onChange={(e) => setStepUp(e.target.checked)}
          />
          Ask to sign in again before these logins
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Rule
          </button>
        </div>
      </form>
    </Modal>
  );
}
