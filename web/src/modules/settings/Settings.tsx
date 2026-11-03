import { useEffect, useState, type FormEvent } from "react";
import { ShieldCheck, Users, SlidersHorizontal, KeyRound } from "lucide-react";
import ReadingPreferences from "../../components/ReadingPreferences";
import {
  api,
  message,
  type Settings as General,
  type User,
  type Role,
} from "../../lib/api";
import { SectionTitle, Field, ErrorBox, Badge } from "../../components/ui";
import { MailServer } from "./MailServer";
import { Versions } from "./Versions";
import { Telemetry } from "./Telemetry";
import { OpenTelemetry } from "./OpenTelemetry";
import { Metrics } from "./Metrics";
import { InstanceWorkspaces } from "./InstanceWorkspaces";
import { InstanceConfig } from "./InstanceConfig";
import { ResetMFA } from "./ResetMFA";
import { HTTPS } from "./HTTPS";
import { AgentTrust } from "./AgentTrust";
import { AgentCertificates } from "./AgentCertificates";
import { Encryption } from "./Encryption";
import { Replicas } from "./Replicas";
import { TeleportSettings } from "../teleport/TeleportSettings";
import { SearchSettings } from "../search/SearchSettings";
import { pageHash } from "../../lib/workspaces";
export default function Settings({
  settings,
  onSaved,
  user,
}: {
  settings: General;
  onSaved: (s: General) => void;
  user: User;
}) {
  const [form, setForm] = useState(settings),
    [users, setUsers] = useState<User[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [resetting, setResetting] = useState<User | null>(null);
  const admin = user.role === "admin";
  async function loadUsers() {
    try {
      setUsers(await api<User[]>("/users"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    if (admin) void loadUsers();
  }, [admin]);
  // #Settings?focus=container-removal, from a disabled Remove, shows the switch.
  useEffect(() => {
    if (!location.hash.includes("focus=container-removal")) return;
    const input = document.getElementById("allow-container-removal");
    input?.scrollIntoView({ block: "center" });
    input?.focus({ preventScroll: true });
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      onSaved(await api<General>("/settings", "PUT", form));
      setNotice("Workspace settings saved.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function createUser(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const target = e.currentTarget,
      f = new FormData(target);
    setBusy(true);
    setError("");
    try {
      await api("/users", "POST", {
        username: f.get("username"),
        password: f.get("password"),
        role: f.get("role"),
      });
      target.reset();
      await loadUsers();
      setNotice("User created.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function password(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api("/me/password", "POST", {
        current: f.get("current"),
        password: f.get("new"),
      });
      window.dispatchEvent(new Event("session-expired"));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        eyebrow="MAKE IT YOURS"
        title="Settings"
        description="Your workspace, your people, and the boundaries that keep it all in order."
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ReadingPreferences />
      <div className="settings-grid">
        {admin && (
          <section className="panel">
            <h3>
              <SlidersHorizontal size={20} />
              Workspace
            </h3>
            <form onSubmit={save}>
              <Field label="Workspace name">
                <input
                  value={form.instanceName}
                  onChange={(e) =>
                    setForm({ ...form, instanceName: e.target.value })
                  }
                  required
                  maxLength={80}
                />
              </Field>
              <Field label="Refresh interval (seconds)">
                <input
                  type="number"
                  min={5}
                  max={300}
                  value={form.refreshSeconds}
                  onChange={(e) =>
                    setForm({ ...form, refreshSeconds: Number(e.target.value) })
                  }
                />
              </Field>
              <label className="check">
                <input
                  id="allow-container-removal"
                  type="checkbox"
                  checked={form.allowContainerRemoval}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      allowContainerRemoval: e.target.checked,
                    })
                  }
                />
                Allow administrators to remove containers
              </label>
              <p className="muted small">
                Only standalone containers can be removed; Stack, Compose, Swarm
                and Kubernetes containers are removed where they are managed.
                Removal asks for confirmation, and running containers are
                stopped first.
              </p>
              <Field
                label="Who can read logs"
                hint="Container and Compose service logs can contain sensitive output."
              >
                <select
                  value={form.logsRole ?? "operator"}
                  onChange={(e) =>
                    setForm({ ...form, logsRole: e.target.value as Role })
                  }
                >
                  <option value="viewer">Everyone (viewers and above)</option>
                  <option value="operator">Operators and administrators</option>
                  <option value="admin">Administrators only</option>
                </select>
              </Field>
              <Field
                label="Who can inspect containers"
                hint="Inspection shows the full container configuration with environment values masked."
              >
                <select
                  value={form.inspectRole ?? "admin"}
                  onChange={(e) =>
                    setForm({ ...form, inspectRole: e.target.value as Role })
                  }
                >
                  <option value="viewer">Everyone (viewers and above)</option>
                  <option value="operator">Operators and administrators</option>
                  <option value="admin">Administrators only</option>
                </select>
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={form.maskEnvironment ?? false}
                  onChange={(e) =>
                    setForm({ ...form, maskEnvironment: e.target.checked })
                  }
                />
                Never reveal environment values in inspections
              </label>
              <p className="muted small">
                Otherwise administrators can reveal them; each reveal is
                recorded in Activity.
              </p>
              <button className="primary" disabled={busy}>
                Save Settings
              </button>
            </form>
          </section>
        )}
        <section className="panel">
          <h3>
            <ShieldCheck size={20} />
            Access Boundaries
          </h3>
          <div className="role-info">
            <strong>Administrator</strong>
            <p>
              Manage every Server, Stack, build, Procedure, user and setting,
              and open terminals.
            </p>
            <strong>Operator</strong>
            <p>
              What viewers can, and start, stop, restart, pause or kill
              containers, check images for updates, resolve alerts and post
              incidents.
            </p>
            <strong>Viewer</strong>
            <p>
              Read Server health, container inventory, alerts and status pages.
              Logs and inspections follow the roles set in Settings.
            </p>
          </div>
          <div className="notice">
            These are baseline roles. Groups, resource permissions (Read,
            Execute or Write on Servers, Stacks and other resources, plus Logs,
            Inspect and Terminal) and role templates refine them per resource.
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
        {admin && (
          <section className="panel">
            <h3>
              <Users size={20} />
              People
            </h3>
            <div className="user-list">
              {users.map((u) => (
                <div key={u.id}>
                  <strong>{u.username}</strong>
                  {(u as { displayName?: string }).displayName && (
                    <small>{(u as { displayName?: string }).displayName}</small>
                  )}
                  <Badge>{u.role}</Badge>
                  {(u as { mfa?: boolean }).mfa && (
                    <Badge tone="good">MFA</Badge>
                  )}
                  {(u as { mfa?: boolean }).mfa && u.id !== user.id && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setResetting(u)}
                    >
                      Reset Second Factors
                    </button>
                  )}
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      const email = new FormData(e.currentTarget).get("email");
                      void api(`/users/${u.id}/email`, "PUT", { email })
                        .then(() =>
                          setNotice("Email of " + u.username + " saved."),
                        )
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
            <form onSubmit={createUser}>
              <Field label="New username">
                <input
                  name="username"
                  required
                  minLength={3}
                  maxLength={64}
                  autoComplete="off"
                />
              </Field>
              <Field label="Initial password">
                <input
                  name="password"
                  type="password"
                  required
                  minLength={12}
                  maxLength={72}
                  autoComplete="new-password"
                />
              </Field>
              <Field label="Role">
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
          </section>
        )}
        {admin && <Encryption />}
        {admin && <HTTPS />}
        {admin && <AgentTrust />}
        {admin && <AgentCertificates />}
        {admin && <Replicas />}
        {admin && <MailServer />}
        {admin && <Versions />}
        {admin && <OpenTelemetry />}
        {admin && <TeleportSettings />}
        {admin && <Metrics />}
        {admin && <InstanceWorkspaces />}
        {admin && <InstanceConfig />}
        {admin && <Telemetry />}
        {admin && <SearchSettings />}
        <section className="panel">
          <h3>
            <KeyRound size={20} />
            Your Password
          </h3>
          <p className="muted">
            Changing your password signs you out on all devices.
          </p>
          <form onSubmit={password}>
            <Field label="Current password">
              <input
                type="password"
                name="current"
                autoComplete="current-password"
                required
              />
            </Field>
            <Field label="New password">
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
      </div>
      {resetting && (
        <ResetMFA
          user={resetting}
          onClose={() => setResetting(null)}
          onDone={(m) => {
            setResetting(null);
            setNotice(m);
            void loadUsers();
          }}
        />
      )}
    </>
  );
}
