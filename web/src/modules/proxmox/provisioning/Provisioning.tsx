import { useEffect, useState, type ReactNode } from "react";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import {
  Badge,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Panel, Tabs } from "../../../components/workspace";
import { JobDialog, type Job } from "../../jobs/Executions";
import { formatDateTime } from "../../../lib/datetime";
import type { Inventory } from "../model";
import {
  ExposeFields,
  exposeProblem,
  internalOnly,
  type ExposeInput,
} from "../Expose";
import {
  blankNetwork,
  blankProfile,
  bootstrapWarning,
  builtins,
  createProblem,
  lines,
  moveStep,
  networkProblem,
  paramBlocks,
  previewName,
  statusTone,
  stepKinds,
  toggleWord,
  undefinedVariables,
  words,
  type AddressList,
  type Bootstrap,
  type CreateInput,
  type CreatePlan,
  type DiffLine,
  type DryRun,
  type GuestNetwork,
  type Profile,
  type ProfileVersion,
  type Provision,
  type Settings,
  type Step,
  type StepParam,
  type Template,
  type TemplateInput,
  type UnmanagedGuest,
  type Variable,
} from "./model";
import "../proxmox.css";
import { SettingScope } from "../../../components/SettingsSection";

const base = "/proxmox-provisioning";

// Provisioning creates guests from profiles and keeps the Step Library,
// templates and the address registry they use. Administrators only.
export function Provisioning({
  cluster,
  inventory,
}: {
  cluster: string;
  inventory: Inventory;
}) {
  const [tab, setTab] = useState("create"),
    [steps, setSteps] = useState<Step[]>([]),
    [profiles, setProfiles] = useState<Profile[]>([]),
    [networks, setNetworks] = useState<GuestNetwork[]>([]),
    [settings, setSettings] = useState<Settings | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      const [s, p, n, st] = await Promise.all([
        api<Step[]>(`${base}/steps`),
        api<Profile[]>(`${base}/profiles`),
        api<GuestNetwork[]>(`${base}/networks`),
        api<Settings>(`${base}/settings`),
      ]);
      setSteps(s);
      setProfiles(p);
      setNetworks(n);
      setSettings(st);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useLive([`api:${base}`], load);
  return (
    <section aria-label="Provisioning">
      <ErrorBox error={error} />
      <Tabs
        label="Provisioning sections"
        tabs={[
          { id: "create", label: "Create" },
          { id: "profiles", label: "Profiles", badge: profiles.length },
          { id: "steps", label: "Step Library", badge: steps.length },
          { id: "templates", label: "Templates" },
          { id: "networks", label: "Networks", badge: networks.length },
          { id: "bootstrap", label: "Bootstrap" },
          { id: "unmanaged", label: "Unmanaged" },
          { id: "settings", label: "Settings" },
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "create" && (
          <CreateWizard
            cluster={cluster}
            inventory={inventory}
            profiles={profiles}
            networks={networks}
            settings={settings}
          />
        )}
        {tab === "profiles" && (
          <Profiles
            profiles={profiles}
            steps={steps}
            settings={settings}
            onChange={load}
          />
        )}
        {tab === "steps" && <StepLibrary steps={steps} onChange={load} />}
        {tab === "templates" && (
          <Templates cluster={cluster} inventory={inventory} />
        )}
        {tab === "networks" && <Networks networks={networks} onChange={load} />}
        {tab === "bootstrap" && (
          <BootstrapPanel cluster={cluster} profiles={profiles} />
        )}
        {tab === "unmanaged" && <Unmanaged cluster={cluster} />}
        {tab === "settings" && settings && (
          <SettingsForm
            cluster={cluster}
            settings={settings}
            nodes={inventory.nodes.map((n) => n.name)}
            onChange={load}
          />
        )}
      </Tabs>
    </section>
  );
}

// useAct runs a change with a busy flag and keeps its error.
function useAct() {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  async function act(fn: () => Promise<unknown>, done = "") {
    setBusy(true);
    try {
      await fn();
      setError("");
      setNotice(done);
      return true;
    } catch (e) {
      setError(message(e));
      setNotice("");
      return false;
    } finally {
      setBusy(false);
    }
  }
  const status = (
    <>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
    </>
  );
  return { busy, act, setError, status };
}

function Script({ text, label }: { text: string; label: string }) {
  return (
    <pre className="log-output" aria-label={label} tabIndex={0}>
      {text}
    </pre>
  );
}

function CreateWizard({
  cluster,
  inventory,
  profiles,
  networks,
  settings,
}: {
  cluster: string;
  inventory: Inventory;
  profiles: Profile[];
  networks: GuestNetwork[];
  settings: Settings | null;
}) {
  const online = inventory.nodes.filter((n) => n.status === "online");
  const templates = inventory.guests.filter(
    (g) => g.type === "qemu" && g.template,
  );
  const [input, setInput] = useState<CreateInput>({
      kind: "qemu",
      profile: "",
      template: templates[0]?.vmid ?? 0,
      osTemplate: "",
      node: online[0]?.name ?? "",
      storage: "",
      bridge: "vmbr0",
      vlan: 0,
      cores: 2,
      memoryMiB: 2048,
      diskGiB: 20,
      tags: [],
      name: "",
      ipMode: "dhcp",
      network: "",
      address: "",
      cidr: "",
      gateway: "",
      sshKeys: [],
      cloudInit: "",
      start: true,
      consoleLogin: false,
    }),
    [tags, setTags] = useState(""),
    [keys, setKeys] = useState(""),
    [plan, setPlan] = useState<CreatePlan | null>(null),
    [expose, setExpose] = useState<ExposeInput>(internalOnly),
    [confirm, setConfirm] = useState(""),
    [job, setJob] = useState(""),
    [history, setHistory] = useState<Provision[]>([]),
    [backupJobs, setBackupJobs] = useState<
      {
        id: string;
        schedule: string;
        storage: string;
        all: boolean;
        pool: string;
      }[]
    >([]),
    { busy, act, setError, status } = useAct();
  useEffect(() => {
    // Backup jobs are read for administrators; anyone else sees no field.
    api<typeof backupJobs>(`/proxmox/${cluster}/backup-jobs`)
      .then(setBackupJobs)
      .catch(() => setBackupJobs([]));
  }, [cluster]);
  const storages = inventory.storage.filter(
    (s) =>
      s.node === input.node &&
      s.content
        .split(",")
        .includes(input.kind === "qemu" ? "images" : "rootdir"),
  );
  const set = (p: Partial<CreateInput>) => {
    setInput({ ...input, ...p });
    setPlan(null);
  };
  const body = (): CreateInput => ({
    ...input,
    tags: words(tags),
    sshKeys: lines(keys),
    storage: input.storage || storages[0]?.name || "",
    expose,
  });
  async function loadHistory() {
    try {
      setHistory(await api<Provision[]>(`/proxmox/${cluster}/provisions`));
    } catch {
      setHistory([]);
    }
  }
  useEffect(() => {
    void loadHistory();
  }, [cluster]);
  useLive(
    [`api:/proxmox/${cluster}`, ...(job ? [`job:${job}`] : [])],
    loadHistory,
  );
  const preview = previewName(settings?.namingPattern || "", {
    node: input.node,
    role: input.kind,
  });
  async function dryRun() {
    const b = body();
    const p = createProblem(b) || exposeProblem(expose);
    if (p) return setError(p);
    await act(async () => {
      const result = await api<CreatePlan>(
        `/proxmox/${cluster}/provision`,
        "POST",
        { ...b, dryRun: true },
      );
      setPlan(result);
      setConfirm("");
    });
  }
  async function create() {
    if (!plan) return;
    await act(async () => {
      const j = await api<Job>(`/proxmox/${cluster}/provision`, "POST", {
        ...body(),
        confirm,
      });
      setJob(j.id);
      setPlan(null);
      void loadHistory();
    }, "Creating the guest. Its progress is in the execution.");
  }
  return (
    <>
      <Panel title="Create a Guest">
        <p className="help-text">
          Every value is checked again by Core. The dry run shows what will
          happen, with secrets masked, before anything is made.
        </p>
        {status}
        <div className="form-grid">
          <Field label="Kind">
            <select
              value={input.kind}
              onChange={(e) =>
                set({
                  kind: e.target.value as CreateInput["kind"],
                  installAgent: undefined,
                })
              }
            >
              <option value="qemu">Virtual Machine</option>
              <option value="lxc">Container (LXC)</option>
            </select>
          </Field>
          <Field
            helpDoc="proxmox.provisioning"
            label="Profile"
            hint="Steps run on first boot."
          >
            <select
              value={input.profile}
              onChange={(e) =>
                set({ profile: e.target.value, installAgent: undefined })
              }
            >
              <option value="">None</option>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} (version {p.version})
                </option>
              ))}
            </select>
          </Field>
          {input.kind === "qemu" ? (
            <Field label="Template">
              <select
                value={input.template}
                onChange={(e) => set({ template: Number(e.target.value) })}
              >
                {templates.length === 0 && (
                  <option value={0}>No templates yet</option>
                )}
                {templates.map((t) => (
                  <option key={t.vmid} value={t.vmid}>
                    {t.vmid} {t.name} on {t.node}
                  </option>
                ))}
              </select>
            </Field>
          ) : (
            <Field
              label="Container Template"
              hint="Such as local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst"
            >
              <input
                value={input.osTemplate}
                onChange={(e) => set({ osTemplate: e.target.value.trim() })}
              />
            </Field>
          )}
          <Field label="Node">
            <select
              value={input.node}
              onChange={(e) => set({ node: e.target.value, storage: "" })}
            >
              {online.map((n) => (
                <option key={n.name}>{n.name}</option>
              ))}
            </select>
          </Field>
          <Field label="Storage">
            <select
              value={input.storage || storages[0]?.name || ""}
              onChange={(e) => set({ storage: e.target.value })}
            >
              {storages.map((s) => (
                <option key={s.name}>{s.name}</option>
              ))}
            </select>
          </Field>
          <Field label="Bridge" hint="Or an SDN VNet name.">
            <input
              value={input.bridge}
              onChange={(e) => set({ bridge: e.target.value.trim() })}
            />
          </Field>
          <Field label="VLAN Tag" hint="0 for none.">
            <input
              type="number"
              min={0}
              max={4094}
              value={input.vlan}
              onChange={(e) => set({ vlan: Number(e.target.value) })}
            />
          </Field>
          <Field label="Cores">
            <input
              type="number"
              min={1}
              max={128}
              value={input.cores}
              onChange={(e) => set({ cores: Number(e.target.value) })}
            />
          </Field>
          <Field label="Memory (MiB)">
            <input
              type="number"
              min={128}
              step={128}
              value={input.memoryMiB}
              onChange={(e) => set({ memoryMiB: Number(e.target.value) })}
            />
          </Field>
          <Field label="Disk (GiB)" hint="0 keeps the template's size.">
            <input
              type="number"
              min={0}
              value={input.diskGiB}
              onChange={(e) => set({ diskGiB: Number(e.target.value) })}
            />
          </Field>
          <Field
            label="Name"
            hint={
              settings?.namingPattern
                ? `Empty follows the pattern: ${preview.name || settings.namingPattern}`
                : "A host name: lower-case letters, digits and -"
            }
          >
            <input
              value={input.name}
              onChange={(e) => set({ name: e.target.value.trim() })}
            />
          </Field>
          <Field label="Tags" hint="Separated by commas.">
            <input value={tags} onChange={(e) => setTags(e.target.value)} />
          </Field>
          {backupJobs.length > 0 && (
            <Field
              label="Backup Job"
              hint="The guest is added to it once it exists. A job for every guest covers it already; for a pool, add the guest to the pool in Proxmox."
            >
              <select
                value={input.backupJob ?? ""}
                onChange={(e) => set({ backupJob: e.target.value })}
              >
                <option value="">None</option>
                {backupJobs.map((j) => (
                  <option key={j.id} value={j.id}>
                    {j.id} ({j.schedule} to {j.storage}
                    {j.all ? ", every guest" : j.pool ? `, pool ${j.pool}` : ""}
                    )
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Address">
            <select
              value={input.ipMode}
              onChange={(e) =>
                set({ ipMode: e.target.value as CreateInput["ipMode"] })
              }
            >
              <option value="dhcp">DHCP</option>
              <option value="static">Static</option>
              <option value="pool">Next Free From a Pool</option>
            </select>
          </Field>
          {input.ipMode !== "dhcp" && (
            <Field label="Network">
              <select
                value={input.network}
                onChange={(e) => set({ network: e.target.value })}
              >
                <option value="">
                  {input.ipMode === "pool" ? "Choose…" : "Not in the registry"}
                </option>
                {networks.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.name} ({n.cidr})
                  </option>
                ))}
              </select>
            </Field>
          )}
          {input.ipMode === "static" && (
            <>
              <Field label="IP Address">
                <input
                  value={input.address}
                  placeholder="10.0.0.20"
                  onChange={(e) => set({ address: e.target.value.trim() })}
                />
              </Field>
              {!input.network && (
                <>
                  <Field label="Network CIDR">
                    <input
                      value={input.cidr}
                      placeholder="10.0.0.0/24"
                      onChange={(e) => set({ cidr: e.target.value.trim() })}
                    />
                  </Field>
                  <Field label="Gateway">
                    <input
                      value={input.gateway}
                      placeholder="10.0.0.1"
                      onChange={(e) => set({ gateway: e.target.value.trim() })}
                    />
                  </Field>
                </>
              )}
            </>
          )}
        </div>
        <Field label="SSH Keys" hint="One public key per line.">
          <textarea
            rows={3}
            value={keys}
            onChange={(e) => setKeys(e.target.value)}
          />
        </Field>
        {input.kind === "qemu" && (
          <Field
            label="Extra Cloud-Init"
            hint="Cloud-config merged into the guest's user-data."
          >
            <textarea
              rows={4}
              value={input.cloudInit}
              onChange={(e) => set({ cloudInit: e.target.value })}
            />
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={input.start}
            onChange={(e) => set({ start: e.target.checked })}
          />
          Start the guest when it is made
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={input.consoleLogin}
            aria-describedby="console-login-hint"
            onChange={(e) => set({ consoleLogin: e.target.checked })}
          />
          Console Login
        </label>
        <p className="help-text" id="console-login-hint">
          Sets a random password for the guest's console and keeps it as its
          break-glass password. An administrator reveals it on the guest's
          Onboarding tab, with a reason. It does not turn on password sign-in
          over SSH. On Windows it is the password of the built-in administrator.
        </p>
        {input.kind === "qemu" && !input.profile && (
          <>
            <label className="check">
              <input
                type="checkbox"
                checked={!!input.installAgent}
                aria-describedby="install-agent-hint"
                onChange={(e) =>
                  set({ installAgent: e.target.checked || undefined })
                }
              />
              Install the WeManageIt Agent
            </label>
            <p className="help-text" id="install-agent-hint">
              For a Windows template: installed once Windows is up. You approve
              the guest in Servers. For Linux, choose a profile with the
              WeManageIt agent step.
            </p>
          </>
        )}
        <fieldset>
          <legend>Expose</legend>
          <ExposeFields
            value={expose}
            onChange={(v) => {
              setExpose(v);
              setPlan(null);
            }}
          />
        </fieldset>
        <div className="toolbar">
          <button disabled={busy} onClick={() => void dryRun()}>
            Dry Run
          </button>
        </div>
      </Panel>
      {plan && (
        <Panel title={`Plan for ${plan.name}`}>
          <p className="help-text">
            Address {plan.address}
            {plan.gateway ? `, gateway ${plan.gateway}` : ""}, on {plan.node}.
          </p>
          <ol>
            {plan.actions.map((a) => (
              <li key={a}>{a}</li>
            ))}
          </ol>
          {plan.warnings.map((w) => (
            <p key={w} className="notice" role="note">
              {w}
            </p>
          ))}
          {plan.steps.length > 0 && (
            <TableWrap label="Profile steps">
              <table>
                <thead>
                  <tr>
                    <th>Step</th>
                    <th>Runs On</th>
                    <th>Result</th>
                  </tr>
                </thead>
                <tbody>
                  {plan.steps.map((s) => (
                    <tr key={s.index}>
                      <td>{s.name}</td>
                      <td>{s.runsOn === "core" ? "WeManageIt" : "Guest"}</td>
                      <td>
                        {s.atCreate ? (
                          <>
                            <Badge tone="good">Runs at Create</Badge>
                            <div className="help-text">
                              WeManageIt runs it when the guest fetches its
                              script.
                            </div>
                          </>
                        ) : s.skip ? (
                          <>
                            <Badge tone="warn">Skipped</Badge>
                            <div className="help-text">{s.skip}</div>
                          </>
                        ) : (
                          <Badge tone="good">Runs</Badge>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {plan.script && (
            <details>
              <summary>Bootstrap Script (Secrets Masked)</summary>
              <Script text={plan.script} label="Bootstrap script" />
            </details>
          )}
          <Field label={`Type ${plan.name} to confirm`}>
            <input
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
          <div className="toolbar">
            <button
              className="primary"
              disabled={busy || confirm.trim() !== plan.name}
              onClick={() => void create()}
            >
              Create Guest
            </button>
          </div>
        </Panel>
      )}
      <Panel title="Recent Creations" flush>
        <TableWrap label="Recent creations">
          <table>
            <thead>
              <tr>
                <th>Guest</th>
                <th>Node</th>
                <th>Status</th>
                <th>Requested</th>
              </tr>
            </thead>
            <tbody>
              {history.map((p) => (
                <tr key={p.id}>
                  <td>
                    {p.vmid ? `${p.vmid} ` : ""}
                    {p.name}
                  </td>
                  <td>{p.node}</td>
                  <td>
                    <Badge tone={statusTone(p.status)}>{p.status}</Badge>
                    {bootstrapWarning(p.bootstrap) && (
                      <>
                        {" "}
                        <Badge tone="bad">
                          {bootstrapWarning(p.bootstrap)?.label}
                        </Badge>
                        <div className="help-text">
                          {bootstrapWarning(p.bootstrap)?.text}
                        </div>
                      </>
                    )}
                    {p.jobId && (
                      <button
                        className="link-button"
                        onClick={() => setJob(p.jobId)}
                      >
                        Execution
                      </button>
                    )}
                  </td>
                  <td>
                    {p.requestedBy}, {formatDateTime(p.createdAt)}
                  </td>
                </tr>
              ))}
              {history.length === 0 && (
                <tr>
                  <td colSpan={4} className="muted">
                    No guests created here yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}

function VariablesEditor({
  value,
  onChange,
  label,
}: {
  value: Variable[];
  onChange: (v: Variable[]) => void;
  label: string;
}) {
  const update = (i: number, p: Partial<Variable>) =>
    onChange(value.map((v, j) => (j === i ? { ...v, ...p } : v)));
  return (
    <fieldset>
      <legend>{label}</legend>
      {value.map((v, i) => (
        <div className="form-grid" key={i}>
          <Field label="Name">
            <input
              value={v.name}
              onChange={(e) => update(i, { name: e.target.value.trim() })}
            />
          </Field>
          <Field
            label="Value"
            hint={
              v.secret && v.set && !v.value
                ? "Saved. Empty keeps it."
                : undefined
            }
          >
            <input
              type={v.secret ? "password" : "text"}
              autoComplete="off"
              value={v.value}
              onChange={(e) => update(i, { value: e.target.value })}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={!!v.secret}
              onChange={(e) => update(i, { secret: e.target.checked })}
            />
            Secret
          </label>
          <button
            className="icon-button"
            aria-label={`Remove ${v.name || "variable"}`}
            onClick={() => onChange(value.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} />
          </button>
        </div>
      ))}
      <button onClick={() => onChange([...value, { name: "", value: "" }])}>
        <Plus size={16} />
        Add Variable
      </button>
    </fieldset>
  );
}

function Profiles({
  profiles,
  steps,
  settings,
  onChange,
}: {
  profiles: Profile[];
  steps: Step[];
  settings: Settings | null;
  onChange: () => Promise<void>;
}) {
  const [editing, setEditing] = useState<Profile | null>(null),
    [importing, setImporting] = useState(false),
    [dry, setDry] = useState<{ profile: Profile; result: DryRun } | null>(null),
    [versions, setVersions] = useState<{
      profile: Profile;
      list: ProfileVersion[];
    } | null>(null),
    { busy, act, status } = useAct();
  async function exportProfile(p: Profile) {
    await act(async () => {
      const res = await fetch(`/api${base}/profiles/${p.id}/export`, {
        credentials: "same-origin",
        headers: { "X-WMI-Request": "1" },
      });
      if (!res.ok) throw new Error("Could not export the profile");
      const url = URL.createObjectURL(
        new Blob([await res.text()], { type: "application/yaml" }),
      );
      const a = document.createElement("a");
      a.href = url;
      a.download = `${p.name}.yaml`;
      a.click();
      URL.revokeObjectURL(url);
    });
  }
  return (
    <>
      <Panel
        title="Profiles"
        action={
          <div className="toolbar">
            <button onClick={() => setImporting(true)}>Import YAML</button>
            <button
              className="primary"
              onClick={() => setEditing(blankProfile())}
            >
              <Plus size={16} />
              Add Profile
            </button>
          </div>
        }
        flush
      >
        {status}
        <TableWrap label="Profiles">
          <table>
            <thead>
              <tr>
                <th>Profile</th>
                <th>Steps</th>
                <th>Version</th>
                <th>Changed</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {profiles.map((p) => {
                const missing = undefinedVariables(
                  p,
                  steps,
                  settings?.variables ?? [],
                );
                return (
                  <tr key={p.id}>
                    <td>
                      {p.name}
                      {p.description && (
                        <div className="help-text">{p.description}</div>
                      )}
                      {missing.length > 0 && (
                        <div className="help-text">
                          No value: {missing.join(", ")}
                        </div>
                      )}
                    </td>
                    <td>{p.steps.length}</td>
                    <td>{p.version}</td>
                    <td>
                      {p.updatedBy}, {formatDateTime(p.updatedAt)}
                    </td>
                    <td className="toolbar">
                      <button onClick={() => setEditing(p)}>Edit</button>
                      <button
                        disabled={busy}
                        onClick={() =>
                          void act(async () =>
                            setDry({
                              profile: p,
                              result: await api<DryRun>(
                                `${base}/profiles/${p.id}/dry-run`,
                                "POST",
                                {
                                  guest: {
                                    name: "example",
                                    ip: "10.0.0.20",
                                    vmid: 100,
                                    node: "pve1",
                                    role: "qemu",
                                  },
                                  overrides: [],
                                },
                              ),
                            }),
                          )
                        }
                      >
                        Dry Run
                      </button>
                      <button
                        onClick={() =>
                          void act(async () =>
                            setVersions({
                              profile: p,
                              list: await api<ProfileVersion[]>(
                                `${base}/profiles/${p.id}/versions`,
                              ),
                            }),
                          )
                        }
                      >
                        Versions
                      </button>
                      <button onClick={() => void exportProfile(p)}>
                        Export
                      </button>
                      <button
                        className="icon-button"
                        aria-label={`Remove ${p.name}`}
                        onClick={async () => {
                          if (
                            !(await confirmAction({
                              title: `Remove Profile “${p.name}”?`,
                              body: "Guests made with it keep their record; its versions are kept.",
                              confirmLabel: "Remove Profile",
                              danger: true,
                            }))
                          )
                            return;
                          if (
                            await act(() =>
                              api(`${base}/profiles/${p.id}`, "DELETE"),
                            )
                          )
                            await onChange();
                        }}
                      >
                        <Trash2 size={16} />
                      </button>
                    </td>
                  </tr>
                );
              })}
              {profiles.length === 0 && (
                <tr>
                  <td colSpan={5} className="muted">
                    No profiles yet. A profile lists steps in order; the
                    documentation has a Debian baseline example to start from.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      {editing && (
        <ProfileEditor
          profile={editing}
          profiles={profiles}
          steps={steps}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null);
            await onChange();
          }}
        />
      )}
      {importing && (
        <ImportDialog
          onClose={() => setImporting(false)}
          onDone={async () => {
            setImporting(false);
            await onChange();
          }}
        />
      )}
      {dry && (
        <Modal
          title={`Dry Run: ${dry.profile.name}`}
          onClose={() => setDry(null)}
        >
          <p className="help-text">
            For an example guest, with secrets masked. Nothing ran.
          </p>
          {(dry.result.missing ?? []).length > 0 && (
            <p className="notice" role="note">
              No value for {(dry.result.missing ?? []).join(", ")}: those steps
              are skipped.
            </p>
          )}
          <Script text={dry.result.script} label="Rendered script" />
        </Modal>
      )}
      {versions && (
        <Modal
          title={`Versions of ${versions.profile.name}`}
          onClose={() => setVersions(null)}
        >
          <ul>
            {versions.list.map((v) => (
              <li key={v.version}>
                Version {v.version}, {v.savedBy}, {formatDateTime(v.savedAt)}
              </li>
            ))}
          </ul>
        </Modal>
      )}
    </>
  );
}

function ProfileEditor({
  profile,
  profiles,
  steps,
  onClose,
  onSaved,
}: {
  profile: Profile;
  profiles: Profile[];
  steps: Step[];
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [p, setP] = useState<Profile>({
      ...profile,
      variables: profile.variables ?? [],
      includes: profile.includes ?? [],
    }),
    [adding, setAdding] = useState(""),
    [diff, setDiff] = useState<DiffLine[] | null>(null),
    { busy, act, status } = useAct();
  const stepOf = (id: string) => steps.find((s) => s.id === id);
  const setValue = (i: number, name: string, value: string, secret: boolean) =>
    setP({
      ...p,
      steps: p.steps.map((ps, j) => {
        if (j !== i) return ps;
        const vals = (ps.values ?? []).filter((v) => v.name !== name);
        return { ...ps, values: [...vals, { name, value, secret }] };
      }),
    });
  async function save() {
    const path = p.id ? `${base}/profiles/${p.id}` : `${base}/profiles`;
    if (await act(() => api(path, p.id ? "PUT" : "POST", p))) await onSaved();
  }
  return (
    <Modal
      title={p.id ? `Edit ${profile.name}` : "Add Profile"}
      onClose={onClose}
    >
      {status}
      <div className="form-grid">
        <Field label="Name" required>
          <input
            value={p.name}
            onChange={(e) => setP({ ...p, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={p.description}
            onChange={(e) => setP({ ...p, description: e.target.value })}
          />
        </Field>
        <Field
          label="Outbound Path"
          hint="Network Paths reports a guest whose way out differs."
        >
          <select
            value={p.egress ?? ""}
            onChange={(e) => setP({ ...p, egress: e.target.value })}
          >
            <option value="">No Expectation</option>
            <option value="uplink">Through an Uplink</option>
            <option value="internal">Internal Only</option>
          </select>
        </Field>
      </div>
      <Field label="Includes" hint="Their steps run first.">
        <select
          multiple
          value={p.includes ?? []}
          onChange={(e) =>
            setP({
              ...p,
              includes: [...e.target.selectedOptions].map((o) => o.value),
            })
          }
        >
          {profiles
            .filter((o) => o.id !== p.id)
            .map((o) => (
              <option key={o.id} value={o.id}>
                {o.name}
              </option>
            ))}
        </select>
      </Field>
      <VariablesEditor
        label="Variables"
        value={p.variables ?? []}
        onChange={(variables) => setP({ ...p, variables })}
      />
      <p className="help-text">
        Steps use variables as {"{{name}}"}. Built in: {builtins.join(", ")}.
      </p>
      <fieldset>
        <legend>Steps</legend>
        <ol className="plain-list">
          {p.steps.map((ps, i) => {
            const step = stepOf(ps.step);
            return (
              <li key={`${ps.step}-${i}`}>
                <div className="toolbar">
                  <strong>{step?.name ?? "Missing step"}</strong>
                  {step && !step.available && (
                    <span className="help-text">Disabled: {step.reason}</span>
                  )}
                  <button
                    className="icon-button"
                    aria-label={`Move ${step?.name ?? "step"} up`}
                    onClick={() =>
                      setP({ ...p, steps: moveStep(p.steps, i, -1) })
                    }
                  >
                    <ArrowUp size={16} />
                  </button>
                  <button
                    className="icon-button"
                    aria-label={`Move ${step?.name ?? "step"} down`}
                    onClick={() =>
                      setP({ ...p, steps: moveStep(p.steps, i, 1) })
                    }
                  >
                    <ArrowDown size={16} />
                  </button>
                  <button
                    className="icon-button"
                    aria-label={`Remove ${step?.name ?? "step"}`}
                    onClick={() =>
                      setP({ ...p, steps: p.steps.filter((_, j) => j !== i) })
                    }
                  >
                    <Trash2 size={16} />
                  </button>
                </div>
                {step?.builtIn && <p className="muted">{step.description}</p>}
                <StepValues
                  name={step?.name ?? "Missing step"}
                  params={step?.params ?? []}
                  values={ps.values ?? []}
                  onChange={(name, value, secret) =>
                    setValue(i, name, value, secret)
                  }
                />
              </li>
            );
          })}
        </ol>
        <div className="toolbar">
          <select
            aria-label="Step to add"
            value={adding}
            onChange={(e) => setAdding(e.target.value)}
          >
            <option value="">Choose a step…</option>
            {steps.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
                {s.available ? "" : " (disabled)"}
              </option>
            ))}
          </select>
          <button
            disabled={!adding}
            onClick={() => {
              setP({ ...p, steps: [...p.steps, { step: adding, values: [] }] });
              setAdding("");
            }}
          >
            <Plus size={16} />
            Add Step
          </button>
        </div>
      </fieldset>
      {diff && (
        <pre className="log-output" aria-label="Changes" tabIndex={0}>
          {diff.map((l) => `${l.op || " "} ${l.text}`).join("\n")}
        </pre>
      )}
      <div className="toolbar">
        {p.id && (
          <button
            disabled={busy}
            onClick={() =>
              void act(async () =>
                setDiff(
                  (
                    await api<{ lines: DiffLine[] }>(
                      `${base}/profiles/${p.id}/diff`,
                      "POST",
                      p,
                    )
                  ).lines,
                ),
              )
            }
          >
            Show Changes
          </button>
        )}
        <button onClick={onClose}>Cancel</button>
        <button className="primary" disabled={busy} onClick={() => void save()}>
          Save Profile
        </button>
      </div>
    </Modal>
  );
}

// StepValues asks for a profile step's parameters.
function StepValues({
  name,
  params,
  values,
  onChange,
}: {
  name: string;
  params: StepParam[];
  values: Variable[];
  onChange: (name: string, value: string, secret: boolean) => void;
}) {
  const given = (p: StepParam) => values.find((v) => v.name === p.name);
  const valueOf = (p: StepParam) => given(p)?.value ?? p.default ?? "";
  return paramBlocks(params).map((block) => {
    if (block.kind === "fields")
      return (
        <div className="form-grid" key={block.params[0].name}>
          {block.params.map((param) => {
            const v = given(param);
            const secret = param.type === "secret";
            return (
              <Field
                key={param.name}
                label={param.label || param.name}
                hint={
                  secret && v?.set && !v.value
                    ? "Saved. Empty keeps it."
                    : param.hint
                }
                required={param.required}
              >
                {param.options?.length ? (
                  <select
                    value={valueOf(param)}
                    onChange={(e) =>
                      onChange(param.name, e.target.value, false)
                    }
                  >
                    {param.options.map((o) => (
                      <option key={o}>{o}</option>
                    ))}
                  </select>
                ) : (
                  <input
                    type={secret ? "password" : "text"}
                    autoComplete="off"
                    placeholder={param.default}
                    value={v?.value ?? ""}
                    onChange={(e) =>
                      onChange(param.name, e.target.value, secret)
                    }
                  />
                )}
              </Field>
            );
          })}
        </div>
      );
    if (block.kind === "checks")
      return (
        <fieldset className="px-choices" key={block.params[0].name}>
          <legend className={block.title ? undefined : "sr-only"}>
            {block.title || name}
          </legend>
          <div className="px-choice-row">
            {block.params.map((p) => (
              <label key={p.name} className="check">
                <input
                  type="checkbox"
                  checked={valueOf(p) === "yes"}
                  onChange={(e) =>
                    onChange(p.name, e.target.checked ? "yes" : "no", false)
                  }
                />
                {p.label || p.name}
              </label>
            ))}
          </div>
        </fieldset>
      );
    const { param } = block;
    return (
      <fieldset className="px-choices" key={param.name}>
        <legend>{block.title}</legend>
        <div className="px-choice-grid">
          {(param.options ?? []).map((o) => (
            <label key={o} className="check">
              <input
                type="checkbox"
                checked={words(valueOf(param)).includes(o)}
                onChange={(e) =>
                  onChange(
                    param.name,
                    toggleWord(
                      valueOf(param),
                      o,
                      e.target.checked,
                      param.options ?? [],
                    ),
                    false,
                  )
                }
              />
              {o}
            </label>
          ))}
        </div>
      </fieldset>
    );
  });
}

type ImportChange = { step: string; version: number; diff: DiffLine[] };

function ImportDialog({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: () => Promise<void>;
}) {
  const [yaml, setYaml] = useState(""),
    [replace, setReplace] = useState(false),
    [changes, setChanges] = useState<ImportChange[] | null>(null),
    { busy, act, status } = useAct();
  async function run() {
    if (replace && !changes) {
      // Replacing shows each step it would change first.
      await act(async () => {
        const r = await api<{ changes: ImportChange[] }>(
          `${base}/import`,
          "POST",
          { yaml, replace, preview: true },
        );
        setChanges(r.changes);
      });
      return;
    }
    const versions = Object.fromEntries(
      (changes ?? []).map((c) => [c.step, c.version]),
    );
    if (
      await act(() =>
        api(`${base}/import`, "POST", { yaml, replace, versions }),
      )
    )
      await onDone();
  }
  return (
    <Modal title="Import Profile" onClose={onClose}>
      {status}
      <p className="help-text">
        YAML from Export. Secret values are never in an export: enter them again
        after importing.
      </p>
      <Field label="YAML">
        <textarea
          rows={12}
          value={yaml}
          onChange={(e) => {
            setYaml(e.target.value);
            setChanges(null);
          }}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={replace}
          onChange={(e) => {
            setReplace(e.target.checked);
            setChanges(null);
          }}
        />
        Replace a profile and steps of the same name
      </label>
      {changes && (
        <section aria-label="Steps This Import Replaces">
          {changes.length === 0 ? (
            <p className="muted">No saved step changes.</p>
          ) : (
            changes.map((c) => (
              <div key={c.step}>
                <h3>
                  {c.step} (version {c.version})
                </h3>
                <pre className="log-output" tabIndex={0}>
                  {c.diff.map((l) => `${l.op || " "} ${l.text}`).join("\n")}
                </pre>
              </div>
            ))
          )}
        </section>
      )}
      <div className="toolbar">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy || !yaml.trim()}
          onClick={() => void run()}
        >
          {replace && !changes ? "Review Changes" : "Import Profile"}
        </button>
      </div>
    </Modal>
  );
}
function StepLibrary({
  steps,
  onChange,
}: {
  steps: Step[];
  onChange: () => Promise<void>;
}) {
  const [editing, setEditing] = useState<Step | null>(null),
    [blanks, setBlanks] = useState<Step[]>([]),
    { act, status } = useAct();
  useEffect(() => {
    void api<Step[]>(`${base}/step-templates`)
      .then(setBlanks)
      .catch(() => setBlanks([]));
  }, []);
  const fresh = (t?: Step): Step => ({
    id: "",
    name: t?.name ?? "",
    kind: t?.kind ?? "custom",
    description: t?.description ?? "",
    params: t?.params ?? [],
    apply: t?.apply ?? "",
    check: t?.check ?? "",
    os: t?.os ?? [],
    roles: t?.roles ?? [],
    runsOn: t?.runsOn ?? "guest",
    hook: t?.hook ?? "",
    template: t?.template ?? "",
    version: 0,
    updatedBy: "",
    updatedAt: "",
    available: true,
  });
  return (
    <>
      <Panel
        title="Step Library"
        action={
          <div className="toolbar">
            <select
              aria-label="Start from a template"
              value=""
              onChange={(e) => {
                const t = blanks.find((b) => b.template === e.target.value);
                if (t) setEditing(fresh(t));
              }}
            >
              <option value="">Start From a Template…</option>
              {blanks.map((b) => (
                <option key={b.template} value={b.template}>
                  {b.name}
                </option>
              ))}
            </select>
            <button className="primary" onClick={() => setEditing(fresh())}>
              <Plus size={16} />
              Add Step
            </button>
          </div>
        }
        flush
      >
        {status}
        <TableWrap label="Steps">
          <table>
            <thead>
              <tr>
                <th>Step</th>
                <th>Kind</th>
                <th>Runs On</th>
                <th>State</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {steps.map((s) => (
                <tr key={s.id}>
                  <td>
                    {s.name}
                    {s.description && (
                      <div className="help-text">{s.description}</div>
                    )}
                  </td>
                  <td>{stepKinds[s.kind] ?? s.kind}</td>
                  <td>{s.runsOn === "core" ? "WeManageIt" : "Guest"}</td>
                  <td>
                    {s.available ? (
                      <Badge tone="good">Available</Badge>
                    ) : (
                      <>
                        <Badge tone="warn">Disabled</Badge>
                        <div className="help-text">{s.reason}</div>
                      </>
                    )}
                  </td>
                  <td className={s.builtIn ? undefined : "toolbar"}>
                    {s.builtIn ? (
                      <Badge>Built In</Badge>
                    ) : (
                      <>
                        <button onClick={() => setEditing(s)}>Edit</button>
                        <button
                          className="icon-button"
                          aria-label={`Remove ${s.name}`}
                          onClick={async () => {
                            if (
                              !(await confirmAction({
                                title: `Remove Step “${s.name}”?`,
                                body: "Profiles that use it must drop it first.",
                                confirmLabel: "Remove Step",
                                danger: true,
                              }))
                            )
                              return;
                            if (
                              await act(() =>
                                api(`${base}/steps/${s.id}`, "DELETE"),
                              )
                            )
                              await onChange();
                          }}
                        >
                          <Trash2 size={16} />
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
              {steps.length === 0 && (
                <tr>
                  <td colSpan={5} className="muted">
                    No steps yet. Start from a template, or add your own.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      {editing && (
        <StepEditor
          step={editing}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null);
            await onChange();
          }}
        />
      )}
    </>
  );
}

function StepEditor({
  step,
  onClose,
  onSaved,
}: {
  step: Step;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [s, setS] = useState<Step>(step),
    [params, setParams] = useState(JSON.stringify(step.params ?? [], null, 2)),
    { busy, act, setError, status } = useAct();
  async function save() {
    let parsed: Step["params"];
    try {
      parsed = JSON.parse(params || "[]");
    } catch {
      return setError("Parameters are a JSON list");
    }
    const body = { ...s, params: parsed };
    const path = s.id ? `${base}/steps/${s.id}` : `${base}/steps`;
    if (await act(() => api(path, s.id ? "PUT" : "POST", body)))
      await onSaved();
  }
  const field = (label: string, key: "apply" | "check", hint: string) => (
    <Field label={label} hint={hint}>
      <textarea
        rows={6}
        spellCheck={false}
        value={s[key]}
        onChange={(e) => setS({ ...s, [key]: e.target.value })}
      />
    </Field>
  );
  return (
    <Modal title={s.id ? `Edit ${step.name}` : "Add Step"} onClose={onClose}>
      {status}
      <div className="form-grid">
        <Field label="Name" required>
          <input
            value={s.name}
            onChange={(e) => setS({ ...s, name: e.target.value })}
          />
        </Field>
        <Field label="Kind">
          <select
            value={s.kind}
            onChange={(e) => setS({ ...s, kind: e.target.value })}
          >
            {Object.entries(stepKinds).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Runs On">
          <select
            value={s.runsOn}
            onChange={(e) => setS({ ...s, runsOn: e.target.value })}
          >
            <option value="guest">Guest</option>
            <option value="core">WeManageIt</option>
          </select>
        </Field>
        {s.runsOn === "core" && (
          <Field label="Hook" hint="The WeManageIt module the step uses.">
            <input
              value={s.hook}
              onChange={(e) => setS({ ...s, hook: e.target.value.trim() })}
            />
          </Field>
        )}
      </div>
      <Field label="Description">
        <input
          value={s.description}
          onChange={(e) => setS({ ...s, description: e.target.value })}
        />
      </Field>
      {s.runsOn === "guest" &&
        field(
          s.kind === "cloudinit" ? "Cloud-Config" : "Apply",
          "apply",
          s.kind === "cloudinit"
            ? "Merged into the guest's user-data."
            : "POSIX shell, run as root. {{name}} inserts a variable, {{name|q}} quotes it.",
        )}
      {s.runsOn === "guest" &&
        field(
          "Check",
          "check",
          "Exits 0 when the step is already in place; drives onboarding and drift.",
        )}
      <Field
        label="Parameters"
        hint='A JSON list, such as [{"name": "port", "label": "Port", "type": "number", "default": "22"}]. Type secret keeps a value sealed.'
      >
        <textarea
          rows={5}
          spellCheck={false}
          value={params}
          onChange={(e) => setParams(e.target.value)}
        />
      </Field>
      <div className="form-grid">
        <Field
          label="Operating Systems"
          hint="Empty for any, such as debian, ubuntu."
        >
          <input
            value={(s.os ?? []).join(", ")}
            onChange={(e) => setS({ ...s, os: words(e.target.value) })}
          />
        </Field>
        <Field label="Roles" hint="Empty for every role.">
          <input
            value={(s.roles ?? []).join(", ")}
            onChange={(e) => setS({ ...s, roles: words(e.target.value) })}
          />
        </Field>
      </div>
      <div className="toolbar">
        <button onClick={onClose}>Cancel</button>
        <button className="primary" disabled={busy} onClick={() => void save()}>
          Save Step
        </button>
      </div>
    </Modal>
  );
}

function Templates({
  cluster,
  inventory,
}: {
  cluster: string;
  inventory: Inventory;
}) {
  const nodes = inventory.nodes.map((n) => n.name);
  const [list, setList] = useState<Template[]>([]),
    [form, setForm] = useState<TemplateInput>({
      node: nodes[0] ?? "",
      name: "",
      vmid: 0,
      imageUrl: "",
      checksum: "",
      checksumAlgorithm: "sha256",
      imageStorage: "local",
      storage: "local-lvm",
      bridge: "vmbr0",
      memoryMiB: 1024,
    }),
    [job, setJob] = useState(""),
    { busy, act, status } = useAct();
  async function load() {
    try {
      setList(await api<Template[]>(`/proxmox/${cluster}/templates`));
    } catch {
      setList([]);
    }
  }
  useEffect(() => {
    void load();
  }, [cluster]);
  useLive([`api:/proxmox/${cluster}`, ...(job ? [`job:${job}`] : [])], load);
  const set = (p: Partial<TemplateInput>) => setForm({ ...form, ...p });
  const build = (input: TemplateInput) =>
    act(async () => {
      const j = await api<Job>(`/proxmox/${cluster}/templates`, "POST", input);
      setJob(j.id);
      await load();
    }, "Building the template. Its progress is in the execution.");
  return (
    <>
      <Panel title="Build a Template">
        <p className="help-text">
          The node downloads a cloud image, checks it against the checksum,
          imports it as the disk of a new virtual machine with a cloud-init
          drive, and makes it a template.
        </p>
        {status}
        <div className="form-grid">
          <Field label="Node">
            <select
              value={form.node}
              onChange={(e) => set({ node: e.target.value })}
            >
              {nodes.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </Field>
          <Field label="Name" hint="Such as debian-13-cloud.">
            <input
              value={form.name}
              onChange={(e) => set({ name: e.target.value.trim() })}
            />
          </Field>
          <Field label="Guest ID" hint="0 takes the next free one.">
            <input
              type="number"
              min={0}
              value={form.vmid}
              onChange={(e) => set({ vmid: Number(e.target.value) })}
            />
          </Field>
          <Field
            label="Image Address"
            hint="The https address of the cloud image."
          >
            <input
              value={form.imageUrl}
              placeholder="https://cloud.example.org/debian-13-generic-amd64.qcow2"
              onChange={(e) => set({ imageUrl: e.target.value.trim() })}
            />
          </Field>
          <Field label="Checksum Algorithm">
            <select
              value={form.checksumAlgorithm}
              onChange={(e) => set({ checksumAlgorithm: e.target.value })}
            >
              <option value="sha256">SHA-256</option>
              <option value="sha512">SHA-512</option>
            </select>
          </Field>
          <Field label="Checksum" hint="As the image's publisher lists it.">
            <input
              value={form.checksum}
              spellCheck={false}
              onChange={(e) => set({ checksum: e.target.value.trim() })}
            />
          </Field>
          <Field
            label="Image Storage"
            hint="Storage that holds imports, such as local."
          >
            <input
              value={form.imageStorage}
              onChange={(e) => set({ imageStorage: e.target.value.trim() })}
            />
          </Field>
          <Field label="Disk Storage">
            <input
              value={form.storage}
              onChange={(e) => set({ storage: e.target.value.trim() })}
            />
          </Field>
          <Field label="Bridge">
            <input
              value={form.bridge}
              onChange={(e) => set({ bridge: e.target.value.trim() })}
            />
          </Field>
        </div>
        <div className="toolbar">
          <button
            className="primary"
            disabled={busy}
            onClick={() => void build(form)}
          >
            Build Template
          </button>
        </div>
      </Panel>
      <Panel title="Templates" flush>
        <TableWrap label="Templates">
          <table>
            <thead>
              <tr>
                <th>Template</th>
                <th>Image</th>
                <th>Status</th>
                <th>Age</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((t) => (
                <tr key={t.id}>
                  <td>
                    {t.vmid > 0 ? `${t.vmid} ` : ""}
                    {t.name} on {t.node}
                  </td>
                  <td className="wrap-anywhere">{t.imageUrl}</td>
                  <td>
                    <Badge tone={statusTone(t.status)}>{t.status}</Badge>
                  </td>
                  <td>
                    {t.ageDays} days
                    {t.ageDays >= 30 && <Badge tone="warn">Rebuild Due</Badge>}
                  </td>
                  <td className="toolbar">
                    {t.jobId && (
                      <button onClick={() => setJob(t.jobId)}>Execution</button>
                    )}
                    <button
                      disabled={busy}
                      onClick={() =>
                        void build({
                          ...form,
                          node: t.node,
                          name: t.name,
                          vmid: 0,
                          imageUrl: t.imageUrl,
                          checksum: t.checksum,
                          storage: t.storage,
                        })
                      }
                    >
                      Rebuild
                    </button>
                  </td>
                </tr>
              ))}
              {list.length === 0 && (
                <tr>
                  <td colSpan={5} className="muted">
                    No templates built here yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}

function Networks({
  networks,
  onChange,
}: {
  networks: GuestNetwork[];
  onChange: () => Promise<void>;
}) {
  const [editing, setEditing] = useState<GuestNetwork | null>(null),
    [open, setOpen] = useState<AddressList | null>(null),
    [address, setAddress] = useState(""),
    [note, setNote] = useState(""),
    { busy, act, setError, status } = useAct();
  async function show(n: GuestNetwork) {
    await act(async () =>
      setOpen(await api<AddressList>(`${base}/networks/${n.id}/addresses`)),
    );
  }
  async function save(n: GuestNetwork) {
    const p = networkProblem(n);
    if (p) return setError(p);
    const path = n.id ? `${base}/networks/${n.id}` : `${base}/networks`;
    if (await act(() => api(path, n.id ? "PUT" : "POST", n))) {
      setEditing(null);
      await onChange();
    }
  }
  const list = (v: string[] | null) => (v ?? []).join(", ");
  return (
    <>
      <Panel
        title="Address Registry"
        action={
          <button
            className="primary"
            onClick={() => setEditing(blankNetwork())}
          >
            <Plus size={16} />
            Add Network
          </button>
        }
        flush
      >
        {status}
        <TableWrap label="Networks">
          <table>
            <thead>
              <tr>
                <th>Network</th>
                <th>Gateway</th>
                <th>Pools</th>
                <th>Use</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {networks.map((n) => (
                <tr key={n.id}>
                  <td>
                    {n.name}
                    <div className="help-text">
                      {n.cidr}
                      {n.vlan ? `, VLAN ${n.vlan}` : ""}
                      {n.bridge ? `, ${n.bridge}` : ""}
                    </div>
                  </td>
                  <td>{n.gateway || "—"}</td>
                  <td>{list(n.pools) || "—"}</td>
                  <td>
                    {n.used ?? 0} used, {n.free ?? 0} free
                  </td>
                  <td className="toolbar">
                    <button onClick={() => void show(n)}>Addresses</button>
                    <button onClick={() => setEditing(n)}>Edit</button>
                    <button
                      className="icon-button"
                      aria-label={`Remove ${n.name}`}
                      onClick={async () => {
                        if (
                          !(await confirmAction({
                            title: `Remove Network “${n.name}”?`,
                            body: "Only a network without recorded addresses can be removed.",
                            confirmLabel: "Remove Network",
                            danger: true,
                          }))
                        )
                          return;
                        if (
                          await act(() =>
                            api(`${base}/networks/${n.id}`, "DELETE"),
                          )
                        )
                          await onChange();
                      }}
                    >
                      <Trash2 size={16} />
                    </button>
                  </td>
                </tr>
              ))}
              {networks.length === 0 && (
                <tr>
                  <td colSpan={5} className="muted">
                    No networks yet. Add one to give guests addresses from a
                    pool, such as 10.0.0.0/24.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      {editing && (
        <NetworkEditor
          network={editing}
          busy={busy}
          status={status}
          onClose={() => setEditing(null)}
          onSave={save}
        />
      )}
      {open && (
        <Modal
          title={`Addresses in ${open.network.name}`}
          onClose={() => setOpen(null)}
        >
          {status}
          <p className="help-text">
            Next free: {open.nextFree || "none, every pool is full"}.
          </p>
          <TableWrap label="Addresses">
            <table>
              <thead>
                <tr>
                  <th>Address</th>
                  <th>Guest</th>
                  <th>Source</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {open.addresses.map((a) => (
                  <tr key={a.id}>
                    <td>{a.address}</td>
                    <td>{a.guest || a.note || "—"}</td>
                    <td>{a.source}</td>
                    <td>
                      <button
                        className="icon-button"
                        aria-label={`Release ${a.address}`}
                        onClick={async () => {
                          if (
                            await act(() =>
                              api(
                                `${base}/networks/${open.network.id}/addresses/${a.id}`,
                                "DELETE",
                              ),
                            )
                          )
                            await show(open.network);
                        }}
                      >
                        <Trash2 size={16} />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          <div className="form-grid">
            <Field label="Address" hint="Empty takes the next free one.">
              <input
                value={address}
                onChange={(e) => setAddress(e.target.value.trim())}
              />
            </Field>
            <Field label="Note">
              <input value={note} onChange={(e) => setNote(e.target.value)} />
            </Field>
          </div>
          <div className="toolbar">
            <button
              disabled={busy}
              onClick={async () => {
                if (
                  await act(() =>
                    api(
                      `${base}/networks/${open.network.id}/addresses`,
                      "POST",
                      {
                        address,
                        note,
                      },
                    ),
                  )
                ) {
                  setAddress("");
                  setNote("");
                  await show(open.network);
                }
              }}
            >
              Record Address
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

function NetworkEditor({
  network,
  busy,
  status,
  onClose,
  onSave,
}: {
  network: GuestNetwork;
  busy: boolean;
  status: ReactNode;
  onClose: () => void;
  onSave: (n: GuestNetwork) => Promise<void>;
}) {
  const [n, setN] = useState(network),
    [text, setText] = useState({
      dns: (network.dns ?? []).join(", "),
      reserved: (network.reserved ?? []).join(", "),
      pools: (network.pools ?? []).join(", "),
    });
  const value = (): GuestNetwork => ({
    ...n,
    dns: words(text.dns),
    reserved: words(text.reserved),
    pools: words(text.pools),
  });
  return (
    <Modal
      title={n.id ? `Edit ${network.name}` : "Add Network"}
      onClose={onClose}
    >
      {status}
      <div className="form-grid">
        <Field label="Name" required>
          <input
            value={n.name}
            onChange={(e) => setN({ ...n, name: e.target.value })}
          />
        </Field>
        <Field label="Network CIDR" required>
          <input
            value={n.cidr}
            placeholder="10.0.0.0/24"
            onChange={(e) => setN({ ...n, cidr: e.target.value.trim() })}
          />
        </Field>
        <Field label="Gateway">
          <input
            value={n.gateway}
            placeholder="10.0.0.1"
            onChange={(e) => setN({ ...n, gateway: e.target.value.trim() })}
          />
        </Field>
        <Field label="DNS Servers" hint="Separated by commas.">
          <input
            value={text.dns}
            onChange={(e) => setText({ ...text, dns: e.target.value })}
          />
        </Field>
        <Field label="Search Domain" hint="Such as example.org.">
          <input
            value={n.searchDomain}
            onChange={(e) =>
              setN({ ...n, searchDomain: e.target.value.trim() })
            }
          />
        </Field>
        <Field
          label="Reserved"
          hint="Ranges never given out, such as 10.0.0.1-10.0.0.9."
        >
          <input
            value={text.reserved}
            onChange={(e) => setText({ ...text, reserved: e.target.value })}
          />
        </Field>
        <Field
          label="Pools"
          hint="Ranges guests get addresses from, such as 10.0.0.100-10.0.0.199."
        >
          <input
            value={text.pools}
            onChange={(e) => setText({ ...text, pools: e.target.value })}
          />
        </Field>
        <Field label="Bridge" hint="The bridge or SDN VNet guests join.">
          <input
            value={n.bridge}
            onChange={(e) => setN({ ...n, bridge: e.target.value.trim() })}
          />
        </Field>
        <Field label="VLAN Tag" hint="0 for none.">
          <input
            type="number"
            min={0}
            max={4094}
            value={n.vlan}
            onChange={(e) => setN({ ...n, vlan: Number(e.target.value) })}
          />
        </Field>
      </div>
      <div className="toolbar">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => void onSave(value())}
        >
          Save Network
        </button>
      </div>
    </Modal>
  );
}

function BootstrapPanel({
  cluster,
  profiles,
}: {
  cluster: string;
  profiles: Profile[];
}) {
  const [profile, setProfile] = useState(profiles[0]?.id ?? ""),
    [name, setName] = useState(""),
    [ip, setIp] = useState(""),
    [role, setRole] = useState(""),
    [checksOnly, setChecksOnly] = useState(false),
    [made, setMade] = useState<Bootstrap | null>(null),
    { busy, act, status } = useAct();
  return (
    <Panel title="Bootstrap a Server">
      <p className="help-text">
        Makes a one-time command that fetches the profile's bootstrap script
        once, within 24 hours. It works on any Linux server, in Proxmox or not,
        reports each step to WeManageIt and can run again safely.
      </p>
      {status}
      <div className="form-grid">
        <Field label="Profile">
          <select value={profile} onChange={(e) => setProfile(e.target.value)}>
            {profiles.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Server Name" required>
          <input
            value={name}
            onChange={(e) => setName(e.target.value.trim())}
          />
        </Field>
        <Field label="IP Address">
          <input value={ip} onChange={(e) => setIp(e.target.value.trim())} />
        </Field>
        <Field label="Role">
          <input
            value={role}
            onChange={(e) => setRole(e.target.value.trim())}
          />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={checksOnly}
          onChange={(e) => setChecksOnly(e.target.checked)}
        />
        Checks only: report what is in place, change nothing
      </label>
      <div className="toolbar">
        <button
          className="primary"
          disabled={busy || !profile || !name}
          onClick={() =>
            void act(async () =>
              setMade(
                await api<Bootstrap>(`${base}/bootstrap`, "POST", {
                  profile,
                  integration: cluster,
                  guest: { name, ip, role, vmid: 0, node: "" },
                  overrides: [],
                  checksOnly,
                }),
              ),
            )
          }
        >
          Make Command
        </button>
      </div>
      {made && (
        <>
          <p className="help-text">
            Run as root on the server before {formatDateTime(made.expiresAt)}.
            It is shown once.
          </p>
          <Script text={made.command} label="Bootstrap command" />
        </>
      )}
    </Panel>
  );
}

function Unmanaged({ cluster }: { cluster: string }) {
  const [list, setList] = useState<UnmanagedGuest[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    void api<UnmanagedGuest[]>(`/proxmox/${cluster}/unmanaged`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [cluster]);
  return (
    <Panel title="Unmanaged Guests" flush>
      <ErrorBox error={error} />
      <p className="help-text">
        Guests no profile created or adopted. Open one and use its Onboarding
        tab to check it against a profile and adopt it.
      </p>
      <TableWrap label="Unmanaged guests">
        <table>
          <thead>
            <tr>
              <th>Guest</th>
              <th>Kind</th>
              <th>Node</th>
            </tr>
          </thead>
          <tbody>
            {(list ?? []).map((g) => (
              <tr key={g.vmid}>
                <td>
                  {g.vmid} {g.name}
                </td>
                <td>{g.type === "qemu" ? "Virtual Machine" : "Container"}</td>
                <td>{g.node}</td>
              </tr>
            ))}
            {list?.length === 0 && (
              <tr>
                <td colSpan={3} className="muted">
                  Every guest is managed.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function SettingsForm({
  cluster,
  settings,
  nodes,
  onChange,
}: {
  cluster: string;
  settings: Settings;
  nodes: string[];
  onChange: () => Promise<void>;
}) {
  const [s, setS] = useState<Settings>({
      ...settings,
      variables: settings.variables ?? [],
      nodeServers: settings.nodeServers ?? {},
    }),
    [servers, setServers] = useState<Environment[]>([]),
    { busy, act, status } = useAct();
  useEffect(() => {
    void api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => {});
  }, []);
  return (
    <Panel title="Provisioning Settings">
      {status}
      <SettingScope scope="workspace" detail="for this cluster" value={s} />
      <div className="form-grid">
        <Field
          label="Naming Pattern"
          hint="Names new guests, such as {{role}}-{{node}}-{{guest.vmid}}."
        >
          <input
            value={s.namingPattern}
            onChange={(e) => setS({ ...s, namingPattern: e.target.value })}
          />
        </Field>
        <Field
          label="WeManageIt Address"
          hint="Where guests report, such as https://wmi.example.org."
        >
          <input
            value={s.coreUrl}
            onChange={(e) => setS({ ...s, coreUrl: e.target.value.trim() })}
          />
        </Field>
        <Field
          label="WeManageIt IP Address"
          hint="Optional: used when a new guest cannot resolve the address yet."
        >
          <input
            value={s.coreAddress}
            onChange={(e) => setS({ ...s, coreAddress: e.target.value.trim() })}
          />
        </Field>
        <Field
          label="Snippet Storage"
          hint="Proxmox storage with snippets, such as local."
        >
          <input
            value={s.snippetStorage}
            onChange={(e) =>
              setS({ ...s, snippetStorage: e.target.value.trim() })
            }
          />
        </Field>
        <Field
          label="Snippet Directory"
          hint="Its path on the nodes, such as /var/lib/vz/snippets."
        >
          <input
            value={s.snippetDir}
            onChange={(e) => setS({ ...s, snippetDir: e.target.value.trim() })}
          />
        </Field>
      </div>
      <fieldset>
        <legend>Node Agents</legend>
        <p className="help-text">
          The Server whose WeManageIt agent runs on each node of this cluster,
          for cloud-init snippets and pct exec.
        </p>
        <p>
          Before running anything as root, WeManageIt checks that the agent runs
          on that node: its host name and the node certificate must match.
        </p>
        <div className="form-grid">
          {nodes.map((n) => (
            <Field key={n} label={n}>
              <select
                value={s.nodeServers?.[`${cluster}/${n}`] ?? ""}
                onChange={(e) =>
                  setS({
                    ...s,
                    nodeServers: {
                      ...(s.nodeServers ?? {}),
                      [`${cluster}/${n}`]: e.target.value,
                    },
                  })
                }
              >
                <option value="">None</option>
                {servers.map((v) => (
                  <option key={v.id} value={v.id}>
                    {v.name}
                  </option>
                ))}
              </select>
            </Field>
          ))}
        </div>
      </fieldset>
      <VariablesEditor
        label="Shared Variables"
        value={s.variables ?? []}
        onChange={(variables) => setS({ ...s, variables })}
      />
      <label className="check">
        <input
          type="checkbox"
          checked={s.driftAlerts}
          onChange={(e) => setS({ ...s, driftAlerts: e.target.checked })}
        />
        Alert when a managed guest drifts from its profile
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={s.unmanagedAlerts}
          onChange={(e) => setS({ ...s, unmanagedAlerts: e.target.checked })}
        />
        Alert when a guest is unmanaged
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={s.privateDownloads ?? false}
          onChange={(e) => setS({ ...s, privateDownloads: e.target.checked })}
        />
        Allow private download sources, such as a local mirror
      </label>
      <div className="toolbar">
        <button
          className="primary"
          disabled={busy}
          onClick={async () => {
            if (
              await act(
                () => api(`${base}/settings`, "PUT", s),
                "Settings saved.",
              )
            )
              await onChange();
          }}
        >
          Save Settings
        </button>
      </div>
    </Panel>
  );
}
