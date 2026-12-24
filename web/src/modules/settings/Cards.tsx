// The cards Settings draws itself, rather than a module of their own:
// the workspace's general settings, container access, people, the role
// descriptions, your password and the way to your sign-in settings.
import { useEffect, useState, type FormEvent } from "react";
import {
  Boxes,
  KeyRound,
  ShieldCheck,
  SlidersHorizontal,
  UserCog,
  Users,
} from "lucide-react";
import {
  api,
  message,
  type Role,
  type Settings as General,
  type User,
} from "../../lib/api";
import { Badge, ErrorBox, Field, LiveNotice } from "../../components/ui";
import { pageHash } from "../../lib/workspaces";
import { setSwitcherDefault } from "../../lib/sections";
import { useFormErrors } from "../../lib/formErrors";
import { ResetMFA } from "./ResetMFA";
import { useSettingsCard } from "./shell";
import { HelpTip } from "../../components/HelpTip";

type GeneralProps = {
  settings: General;
  onSaved: (s: General) => void;
};

// useGeneral edits some fields of the general settings (PUT /settings,
// which Workspace and Container Access share). Saving sends the latest
// settings with only these fields changed, so neither card overwrites the
// other's unsaved input or another administrator's change.
function useGeneral<K extends keyof General>(
  card: string,
  keys: K[],
  { settings, onSaved }: GeneralProps,
) {
  const pick = (s: General) =>
    Object.fromEntries(keys.map((k) => [k, s[k]])) as Pick<General, K>;
  const [form, setForm] = useState(() => pick(settings)),
    [base, setBase] = useState(() => pick(settings)),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const dirty = keys.some((k) => form[k] !== base[k]);
  function show(s: General) {
    setForm(pick(s));
    setBase(pick(s));
  }
  const live = useSettingsCard(
    card,
    ["api:/settings"],
    async () => {
      const s = await api<General>("/settings");
      onSaved(s);
      show(s);
    },
    dirty,
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const s = await api<General>("/settings", "PUT", {
        ...settings,
        ...form,
      });
      onSaved(s);
      show(s);
      setNotice("Saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return { form, setForm, dirty, live, save, notice, error, busy };
}

const roleOptions = (
  <>
    <option value="viewer">Everyone (viewers and above)</option>
    <option value="operator">Operators and administrators</option>
    <option value="admin">Administrators only</option>
  </>
);

/** Workspace is the workspace's name and how often lists refresh. */
export function Workspace(props: GeneralProps) {
  const g = useGeneral(
    "workspace",
    [
      "instanceName",
      "refreshSeconds",
      "quickAccessLimit",
      "healthTimeoutSeconds",
      "healthRetrySeconds",
      "healthRetryMaxSeconds",
      "switcher",
    ],
    {
      ...props,
      onSaved: (s) => {
        setSwitcherDefault(s.switcher || "new");
        props.onSaved(s);
      },
    },
  );
  return (
    <section className="panel" aria-label="Workspace">
      <h3>
        <SlidersHorizontal size={20} />
        Workspace
      </h3>
      <LiveNotice stale={g.live.stale} onReload={g.live.reload} />
      <ErrorBox error={g.error} />
      {g.notice && (
        <div className="success" role="status">
          {g.notice}
        </div>
      )}
      <form onSubmit={g.save}>
        <Field label="Workspace Name">
          <input
            value={g.form.instanceName}
            onChange={(e) =>
              g.setForm({ ...g.form, instanceName: e.target.value })
            }
            required
            maxLength={80}
          />
        </Field>
        <Field
          label="Refresh Interval (Seconds)"
          hint="How often lists refresh when live updates are unavailable."
        >
          <input
            type="number"
            min={5}
            max={300}
            value={g.form.refreshSeconds}
            onChange={(e) =>
              g.setForm({ ...g.form, refreshSeconds: Number(e.target.value) })
            }
          />
        </Field>
        <Field
          label="Health Check Timeout (Seconds)"
          hint="How long the background health check waits for one environment, from 2 to 30 (5 by default)."
        >
          <input
            type="number"
            min={2}
            max={30}
            value={g.form.healthTimeoutSeconds || 5}
            onChange={(e) =>
              g.setForm({
                ...g.form,
                healthTimeoutSeconds: Number(e.target.value),
              })
            }
          />
        </Field>
        <Field
          label="First Retry of an Unreachable Environment (Seconds)"
          hint="From 10 to 600 (30 by default). The wait doubles after each failed check."
        >
          <input
            type="number"
            min={10}
            max={600}
            value={g.form.healthRetrySeconds || 30}
            onChange={(e) =>
              g.setForm({
                ...g.form,
                healthRetrySeconds: Number(e.target.value),
              })
            }
          />
        </Field>
        <Field
          label="Longest Retry Wait (Seconds)"
          hint="An unreachable environment is checked at least this often, from 30 to 3600 (300 by default)."
        >
          <input
            type="number"
            min={30}
            max={3600}
            value={g.form.healthRetryMaxSeconds || 300}
            onChange={(e) =>
              g.setForm({
                ...g.form,
                healthRetryMaxSeconds: Number(e.target.value),
              })
            }
          />
        </Field>
        <Field
          label="Workspace Switcher"
          hint="For people who did not choose their own under Your Account."
        >
          <select
            value={g.form.switcher || "new"}
            onChange={(e) => g.setForm({ ...g.form, switcher: e.target.value })}
          >
            <option value="new">New: Full Screen With Search</option>
            <option value="classic">Classic: Menu In The Header</option>
          </select>
        </Field>
        <Field
          label="Quick Access Limit"
          hint="The most favourites one person can keep, from 10 to 1000 (100 by default)."
        >
          <input
            type="number"
            min={10}
            max={1000}
            value={g.form.quickAccessLimit || 100}
            onChange={(e) =>
              g.setForm({ ...g.form, quickAccessLimit: Number(e.target.value) })
            }
          />
        </Field>
        <button className="primary" disabled={g.busy}>
          Save Settings
        </button>
      </form>
    </section>
  );
}

/** ContainerAccess decides who may remove, read the logs of and inspect
 * containers. */
export function ContainerAccess(props: GeneralProps) {
  const g = useGeneral(
    "containers",
    ["allowContainerRemoval", "logsRole", "inspectRole", "maskEnvironment"],
    props,
  );
  return (
    <section className="panel" aria-label="Container access">
      <h3>
        <Boxes size={20} />
        Container Access
      </h3>
      <LiveNotice stale={g.live.stale} onReload={g.live.reload} />
      <ErrorBox error={g.error} />
      {g.notice && (
        <div className="success" role="status">
          {g.notice}
        </div>
      )}
      <form onSubmit={g.save}>
        <label className="check">
          <input
            type="checkbox"
            checked={g.form.allowContainerRemoval}
            onChange={(e) =>
              g.setForm({ ...g.form, allowContainerRemoval: e.target.checked })
            }
          />
          Allow administrators to remove containers
        </label>
        <HelpTip className="muted small">
          Only standalone containers can be removed; Stack, Compose, Swarm and
          Kubernetes containers are removed where they are managed.
        </HelpTip>
        <Field
          label="Who Can Read Logs"
          keepHint
          hint="Container and Compose service logs can contain sensitive output."
        >
          <select
            value={g.form.logsRole ?? "operator"}
            onChange={(e) =>
              g.setForm({ ...g.form, logsRole: e.target.value as Role })
            }
          >
            {roleOptions}
          </select>
        </Field>
        <Field
          label="Who Can Inspect Containers"
          hint="Inspection shows the full container configuration with environment values masked."
        >
          <select
            value={g.form.inspectRole ?? "admin"}
            onChange={(e) =>
              g.setForm({ ...g.form, inspectRole: e.target.value as Role })
            }
          >
            {roleOptions}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={g.form.maskEnvironment ?? false}
            onChange={(e) =>
              g.setForm({ ...g.form, maskEnvironment: e.target.checked })
            }
          />
          Never reveal environment values in inspections
        </label>
        <p className="muted small">
          Otherwise administrators can reveal them; each reveal is recorded in
          Activity.
        </p>
        <button className="primary" disabled={g.busy}>
          Save Settings
        </button>
      </form>
    </section>
  );
}

/** AccessBoundaries describes the three baseline roles. */
export function AccessBoundaries({ admin }: { admin: boolean }) {
  return (
    <section className="panel" aria-label="Access boundaries">
      <h3>
        <ShieldCheck size={20} />
        Access Boundaries
      </h3>
      <HelpTip as="div" className="role-info">
        <strong>Administrator</strong>
        <p>
          Manage every Server, Stack, build, Procedure, user and setting, and
          open terminals.
        </p>
        <strong>Operator</strong>
        <p>
          What viewers can, and start, stop, restart, pause or kill containers,
          check images for updates, resolve alerts and post incidents.
        </p>
        <strong>Viewer</strong>
        <p>
          Read Server health, container inventory, alerts and status pages. Logs
          and inspections follow the roles set under Container Access.
        </p>
      </HelpTip>
      <div className="notice">
        Groups, resource permissions and role templates refine these baseline
        roles per resource.
        {admin && (
          <>
            {" "}
            <a
              className="text-button"
              href={pageHash("Identity & access") + "?tab=access"}
            >
              Open Groups & Permissions
            </a>
          </>
        )}
      </div>
    </section>
  );
}

/** People lists everyone who can sign in and adds people. */
export function People({ user }: { user: User }) {
  const [users, setUsers] = useState<User[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [username, setUsername] = useState(""),
    [resetting, setResetting] = useState<User | null>(null);
  // Add User's errors show under the field they name.
  const add = useFormErrors({
    username: "username",
    password: "password",
    role: "role",
  });
  async function load() {
    try {
      setUsers(await api<User[]>("/users"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  // The list follows other administrators' changes; a half-typed new
  // person is kept.
  useSettingsCard("people", ["api:/users"], load, username !== "", true);
  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const target = e.currentTarget,
      f = new FormData(target);
    setBusy(true);
    add.clear();
    try {
      await api("/users", "POST", {
        username,
        password: f.get("password"),
        role: f.get("role"),
      });
      target.reset();
      setUsername("");
      await load();
      setNotice("User created.");
    } catch (err) {
      add.fail(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel" aria-label="People">
      <h3>
        <Users size={20} />
        People
      </h3>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <div className="user-list">
        {users.map((u) => (
          <div key={u.id}>
            <strong>{u.username}</strong>
            {(u as { displayName?: string }).displayName && (
              <small>{(u as { displayName?: string }).displayName}</small>
            )}
            <Badge>{u.role}</Badge>
            {(u as { mfa?: boolean }).mfa && <Badge tone="good">MFA</Badge>}
            {(u as { mfa?: boolean }).mfa && u.id !== user.id && (
              <button type="button" onClick={() => setResetting(u)}>
                Reset Second Factors
              </button>
            )}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const email = new FormData(e.currentTarget).get("email");
                void api(`/users/${u.id}/email`, "PUT", { email })
                  .then(() => setNotice("Email of " + u.username + " saved."))
                  .catch((err) => setError(message(err)));
              }}
            >
              <input
                name="email"
                type="email"
                aria-label={"Email of " + u.username}
                placeholder="Email for password resets"
                defaultValue={(u as { email?: string }).email ?? ""}
              />
            </form>
          </div>
        ))}
      </div>
      <form ref={add.formRef} onSubmit={create}>
        <ErrorBox error={add.error} stay />
        <Field label="New Username" {...add.field("username")}>
          <input
            name="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            required
            minLength={3}
            maxLength={64}
            autoComplete="off"
          />
        </Field>
        <Field label="Initial Password" {...add.field("password")}>
          <input
            name="password"
            type="password"
            required
            minLength={12}
            maxLength={72}
            autoComplete="new-password"
          />
        </Field>
        <Field label="Role" {...add.field("role")}>
          <select name="role" defaultValue="viewer">
            <option value="viewer">Viewer</option>
            <option value="operator">Operator</option>
            <option value="admin">Administrator</option>
          </select>
        </Field>
        <button className="primary" disabled={busy}>
          Add User
        </button>
      </form>
      {resetting && (
        <ResetMFA
          user={resetting}
          onClose={() => setResetting(null)}
          onDone={(m) => {
            setResetting(null);
            setNotice(m);
            void load();
          }}
        />
      )}
    </section>
  );
}

/** YourPassword changes your own password, which signs you out. */
export function YourPassword() {
  const errs = useFormErrors({
      current: ["current password", "current"],
      new: ["new password", "password"],
    }),
    error = errs.error;
  const [busy, setBusy] = useState(false),
    [typed, setTyped] = useState(false);
  useSettingsCard("password", [], () => {}, typed);
  async function change(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    errs.clear();
    try {
      await api("/me/password", "POST", {
        current: f.get("current"),
        password: f.get("new"),
      });
      setTyped(false);
      window.dispatchEvent(new Event("session-expired"));
    } catch (err) {
      errs.fail(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel" aria-label="Your password">
      <h3>
        <KeyRound size={20} />
        Your Password
      </h3>
      <p className="muted">
        Changing your password signs you out on all devices.
      </p>
      <ErrorBox error={error} stay />
      <form ref={errs.formRef} onSubmit={change} onInput={() => setTyped(true)}>
        <Field label="Current Password" {...errs.field("current")}>
          <input
            type="password"
            name="current"
            autoComplete="current-password"
            required
          />
        </Field>
        <Field label="New Password" {...errs.field("new")}>
          <input
            type="password"
            name="new"
            minLength={12}
            maxLength={72}
            autoComplete="new-password"
            required
          />
        </Field>
        <button disabled={busy}>Change Password</button>
      </form>
    </section>
  );
}

/** SignIn leads to your second factors, passkeys, API keys and sessions,
 * which have their own page. */
export function SignIn({ onOpen }: { onOpen: (hash: string) => void }) {
  return (
    <section className="panel" aria-label="Sign-in and security">
      <h3>
        <UserCog size={20} />
        Sign-In and Security
      </h3>
      <HelpTip className="muted">
        Your authenticator app, passkeys, recovery codes, linked sign-in
        methods, API keys and signed-in sessions.
      </HelpTip>
      <button type="button" onClick={() => onOpen(pageHash("Security"))}>
        Open Sign-In and Security
      </button>
    </section>
  );
}
