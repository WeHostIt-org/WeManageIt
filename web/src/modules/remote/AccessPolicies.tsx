import { useEffect, useState, type FormEvent } from "react";
import { Plus, Settings2 } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import RowMenu from "../../components/RowMenu";
import { confirmAction } from "../../components/ConfirmDialog";
import { timeZones } from "../../lib/datetime";
import { usePrincipals } from "../kubernetes/Namespaces";
import {
  loadCatalogue,
  parseTags,
  protocolLabel,
  protocols,
  serversFolder,
  type Catalogue,
} from "./api";
import {
  controlsText,
  emptyPolicy,
  hoursText,
  loadAccessSettings,
  loadChangeWindows,
  loadPolicies,
  policyProblems,
  removePolicy,
  saveAccessSettings,
  savePolicy,
  weekdays,
  type AccessPolicy,
  type AccessSettings,
  type ChangeWindow,
  type CommandRule,
} from "./access-api";
import "./remote.css";
import { SettingScope } from "../../components/SettingsSection";

/** AccessPolicies (administrators): who may open which connections,
 * when, how and with which controls, and the access request settings. */
export default function AccessPolicies() {
  const [list, setList] = useState<AccessPolicy[] | null>(null),
    [cat, setCat] = useState<Catalogue | null>(null),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<AccessPolicy | null>(null),
    [settings, setSettings] = useState(false);
  async function load() {
    try {
      const [p, c] = await Promise.all([loadPolicies(), loadCatalogue()]);
      setList(p);
      setCat(c);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function remove(p: AccessPolicy) {
    if (
      !(await confirmAction({
        title: "Remove Policy",
        body: `Remove ${p.name}? Its controls stop applying at once.`,
        confirmLabel: "Remove Policy",
        danger: true,
      }))
    )
      return;
    try {
      await removePolicy(p.id);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  const scopeText = (p: AccessPolicy) => {
    if (!cat) return "";
    const parts = [
      ...p.connections.map(
        (id) => cat.connections.find((c) => c.id === id)?.name ?? id,
      ),
      ...p.folders.map(
        (id) => "Folder " + (cat.folders.find((f) => f.id === id)?.name ?? id),
      ),
      ...p.tags.map((t) => "Tag " + t),
    ];
    return parts.length ? parts.join(", ") : "Every connection";
  };

  return (
    <section className="remote-page">
      <SectionTitle
        helpDoc="remote-access"
        eyebrow="REMOTE ACCESS"
        title="Access Policies"
        description="Policies narrow who may open which connections, when and how. They never give access on their own."
        action={
          <span className="remote-actions-row">
            <button onClick={() => setSettings(true)}>
              <Settings2 size={16} />
              Access Settings
            </button>
            <button
              className="primary"
              onClick={() => setEditing(emptyPolicy())}
            >
              <Plus size={16} />
              New Policy
            </button>
          </span>
        }
      />
      <ErrorBox error={error} />
      {list === null ? (
        !error && <p className="muted">Loading policies…</p>
      ) : list.length === 0 ? (
        <Empty title="No Access Policies">
          Without policies, Connect access alone decides who opens what.
        </Empty>
      ) : (
        <TableWrap label="Access policies">
          <table className="remote-table">
            <thead>
              <tr>
                <th scope="col">Policy</th>
                <th scope="col">Applies To</th>
                <th scope="col">When</th>
                <th scope="col">Controls</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((p) => (
                <tr key={p.id}>
                  <td>
                    <strong className="remote-name">{p.name}</strong>
                    <small className="remote-sub">{scopeText(p)}</small>
                    {!p.enabled && <Badge tone="neutral">Off</Badge>}
                    {(p.missing ?? []).length > 0 && (
                      <small className="remote-warning">
                        Names what no longer exists:{" "}
                        {(p.missing ?? []).join(", ").toLowerCase()}.
                        {(p.missing ?? []).includes("An approver group") &&
                          " Requests it covers are refused until it is fixed."}
                      </small>
                    )}
                  </td>
                  <td>
                    {p.principals
                      .map((x) => p.principalNames?.[x] || x)
                      .join(", ")}
                  </td>
                  <td>{hoursText(p)}</td>
                  <td>
                    <span className="remote-tags">
                      {controlsText(p).map((c) => (
                        <Badge key={c} tone="neutral">
                          {c}
                        </Badge>
                      ))}
                      {p.protocols.length > 0 && (
                        <Badge tone="neutral">
                          {p.protocols.map(protocolLabel).join(", ")} Only
                        </Badge>
                      )}
                    </span>
                  </td>
                  <td className="remote-actions">
                    <RowMenu
                      label={"Actions for " + p.name}
                      actions={[
                        { label: "Edit Policy", onSelect: () => setEditing(p) },
                        {
                          label: "Remove Policy",
                          danger: true,
                          onSelect: () => void remove(p),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing && cat && (
        <PolicyDialog
          policy={editing}
          cat={cat}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {settings && <SettingsDialog onClose={() => setSettings(false)} />}
    </section>
  );
}

function toggle<T>(list: T[], value: T, on: boolean) {
  return on
    ? [...list.filter((x) => x !== value), value]
    : list.filter((x) => x !== value);
}

/** CommandRules edits a policy's command rules: RE2 patterns checked
 * against each line typed in a terminal session. */
function CommandRules({
  rules,
  onChange,
}: {
  rules: CommandRule[];
  onChange: (rules: CommandRule[]) => void;
}) {
  const update = (i: number, patch: Partial<CommandRule>) =>
    onChange(rules.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  return (
    <div className="remote-command-rules">
      <p className="help-text">
        Command rules check each line typed in a terminal session. Deny stops
        the line before it runs, Alert lets it run and records it in the audit
        log, and Allow lets through only lines that match. They are a guard
        rail, not a security boundary: scripts, pasted editors and history are
        not seen.
      </p>
      {rules.map((r, i) => (
        <div className="remote-command-rule" key={i}>
          <Field label={`Pattern ${i + 1}`}>
            <input
              value={r.pattern}
              maxLength={300}
              spellCheck={false}
              placeholder="^rm\s+-rf\s+/"
              onChange={(e) => update(i, { pattern: e.target.value })}
            />
          </Field>
          <Field label="Action">
            <select
              value={r.action}
              onChange={(e) =>
                update(i, { action: e.target.value as CommandRule["action"] })
              }
            >
              <option value="deny">Deny</option>
              <option value="alert">Alert</option>
              <option value="allow">Allow</option>
            </select>
          </Field>
          <button
            type="button"
            onClick={() => onChange(rules.filter((_, j) => j !== i))}
            aria-label={`Remove Pattern ${i + 1}`}
          >
            Remove
          </button>
        </div>
      ))}
      {rules.length < 50 && (
        <button
          type="button"
          onClick={() => onChange([...rules, { pattern: "", action: "deny" }])}
        >
          Add Command Rule
        </button>
      )}
    </div>
  );
}

function PolicyDialog({
  policy,
  cat,
  onClose,
  onDone,
}: {
  policy: AccessPolicy;
  cat: Catalogue;
  onClose: () => void;
  onDone: () => void;
}) {
  const principals = usePrincipals();
  const [p, setP] = useState<AccessPolicy>({
      ...policy,
      commands: policy.commands ?? [],
      blockedExtensions: policy.blockedExtensions ?? [],
      changeWindows: policy.changeWindows ?? [],
    }),
    [blocked, setBlocked] = useState(
      (policy.blockedExtensions ?? []).join(", "),
    ),
    [windows, setWindows] = useState<ChangeWindow[]>([]),
    [tags, setTags] = useState(policy.tags.join(", ")),
    [groups, setGroups] = useState<{ value: string; label: string }[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<AccessPolicy>) => setP({ ...p, ...patch });
  useEffect(() => {
    loadChangeWindows()
      .then(setWindows)
      .catch(() => setWindows([]));
  }, []);
  // Approver groups are chosen by ID from the approval workspace's groups.
  useEffect(() => {
    loadAccessSettings()
      .then((s) =>
        s.approvalWorkspace
          ? api<{ id: string; name: string }[]>(
              `/workspaces/${s.approvalWorkspace}/groups`,
            )
          : [],
      )
      .then((list) =>
        setGroups(list.map((g) => ({ value: g.id, label: g.name }))),
      )
      .catch(() => setGroups([]));
  }, []);
  // A chosen group that no longer exists stays listed, marked missing, so
  // it can be taken out.
  const groupOptions = [
    ...groups,
    ...p.approverGroups
      .filter((id) => !groups.some((g) => g.value === id))
      .map((id) => ({
        value: id,
        label: (policy.approverNames?.[id] || "Unknown group") + " (Missing)",
      })),
  ];
  async function submit(e: FormEvent) {
    e.preventDefault();
    const next = {
      ...p,
      tags: parseTags(tags),
      blockedExtensions: blocked
        .split(/[\s,]+/)
        .map((x) => x.replace(/^\./, "").toLowerCase())
        .filter(Boolean),
    };
    const problems = policyProblems(next);
    if (problems.length) {
      setError(problems.join(" "));
      return;
    }
    setBusy(true);
    try {
      await savePolicy(next);
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const multi = (
    label: string,
    value: string[],
    options: { value: string; label: string }[],
    onChange: (v: string[]) => void,
    hint?: string,
  ) => (
    <Field label={label} hint={hint}>
      <select
        multiple
        size={Math.min(6, Math.max(3, options.length))}
        value={value}
        onChange={(e) =>
          onChange(Array.from(e.target.selectedOptions, (o) => o.value))
        }
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </Field>
  );
  const check = (key: keyof AccessPolicy, label: string) => (
    <label className="check">
      <input
        type="checkbox"
        checked={Boolean(p[key])}
        onChange={(e) =>
          set({ [key]: e.target.checked } as Partial<AccessPolicy>)
        }
      />
      {label}
    </label>
  );
  const num = (
    key: "maxMinutes" | "idleMinutes" | "clipboardKb" | "transferMb",
    label: string,
    max: number,
    hint?: string,
  ) => (
    <Field label={label} hint={hint}>
      <input
        type="number"
        min={0}
        max={max}
        value={p[key]}
        onChange={(e) => set({ [key]: Number(e.target.value) })}
      />
    </Field>
  );
  return (
    <Modal
      title={policy.id ? "Edit Policy" : "New Policy"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="remote-policy-form">
        <Field label="Name" required>
          <input
            value={p.name}
            required
            maxLength={80}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={p.description}
            maxLength={500}
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        {check("enabled", "Policy On")}
        <fieldset>
          <legend>Who</legend>
          {multi(
            "Applies To",
            p.principals,
            [...principals.groups, ...principals.people],
            (v) => set({ principals: v }),
            "Hold Ctrl or Cmd to choose several.",
          )}
        </fieldset>
        <fieldset>
          <legend>What</legend>
          <p className="help-text">
            Leave all three empty to cover every connection.
          </p>
          {multi(
            "Connections",
            p.connections,
            cat.connections.map((c) => ({ value: c.id, label: c.name })),
            (v) => set({ connections: v }),
          )}
          {multi(
            "Folders",
            p.folders,
            cat.folders.map((f) => ({
              value: f.id,
              label: f.name + (f.id === serversFolder ? " (Every Server)" : ""),
            })),
            (v) => set({ folders: v }),
            "Covers the folders below too.",
          )}
          <Field label="Tags" hint="Separate tags with commas.">
            <input value={tags} onChange={(e) => setTags(e.target.value)} />
          </Field>
        </fieldset>
        <fieldset>
          <legend>When</legend>
          <div className="remote-days" role="group" aria-label="Days">
            {weekdays.map((d, i) => (
              <label key={d} className="check">
                <input
                  type="checkbox"
                  checked={p.days.includes(i)}
                  onChange={(e) =>
                    set({
                      days: toggle(p.days, i, e.target.checked).sort(
                        (a, b) => a - b,
                      ),
                    })
                  }
                />
                {d}
              </label>
            ))}
          </div>
          <p className="help-text">
            No days ticked means any time. An end before the start runs past
            midnight; the same start and end means the whole day.
          </p>
          {p.days.length > 0 && (
            <div className="remote-hours">
              <Field label="From">
                <input
                  type="time"
                  value={p.start}
                  onChange={(e) => set({ start: e.target.value })}
                />
              </Field>
              <Field label="Until">
                <input
                  type="time"
                  value={p.end}
                  onChange={(e) => set({ end: e.target.value })}
                />
              </Field>
              <Field label="Time Zone">
                <input
                  value={p.timeZone}
                  maxLength={64}
                  list="remote-policy-zones"
                  autoComplete="off"
                  onChange={(e) => set({ timeZone: e.target.value })}
                />
                <datalist id="remote-policy-zones">
                  {timeZones().map((z) => (
                    <option key={z} value={z} />
                  ))}
                </datalist>
              </Field>
            </div>
          )}
        </fieldset>
        <fieldset>
          <legend>How</legend>
          <div className="remote-days" role="group" aria-label="Protocols">
            {protocols.map(({ id: pr }) => (
              <label key={pr} className="check">
                <input
                  type="checkbox"
                  checked={p.protocols.includes(pr)}
                  onChange={(e) =>
                    set({
                      protocols: toggle(p.protocols, pr, e.target.checked),
                    })
                  }
                />
                {protocolLabel(pr)}
              </label>
            ))}
          </div>
          <p className="muted">No protocol ticked allows every protocol.</p>
          {check("clipboard", "Allow Clipboard")}
          {p.clipboard && num("clipboardKb", "Clipboard Limit (KB)", 1024)}
          {check("fileTransfer", "Allow File Transfer")}
          {p.fileTransfer && num("transferMb", "Largest File (MB)", 10240)}
          {p.fileTransfer && check("drive", "Map A Drive (RDP)")}
          {check("audio", "Play The Desktop's Sound")}
          {check("fixedSize", "Keep The Desktop Size Fixed")}
          {check("vncWithoutCredential", "Allow VNC Without A Credential")}
          <p className="help-text">
            The clipboard, files, a mapped drive and sound apply to RDP and VNC
            desktops, which have each only when every policy that covers them
            allows it. Terminal sessions have no clipboard or file channel: text
            pasted into a terminal is typed input. Microphones are never passed
            on. A VNC desktop without a Credential is open to whoever reaches
            it, so it opens only when every policy that covers it allows that.
          </p>
          {p.fileTransfer && (
            <>
              <Field
                label="Blocked File Types"
                hint="Extensions SFTP transfers refuse, such as exe, ps1. Separate them with commas."
              >
                <input
                  value={blocked}
                  onChange={(e) => setBlocked(e.target.value)}
                  placeholder="exe, ps1"
                  spellCheck={false}
                />
              </Field>
              {check("scanFiles", "Scan Files For Malware")}
              <p className="help-text">
                Scanned files go through the malware scanner of Docs settings
                before download. A file it cannot scan, or larger than it takes,
                is refused.
              </p>
            </>
          )}
        </fieldset>
        <fieldset>
          <legend>Shared Sessions And Commands</legend>
          {check("sharedTyping", "Allow Shared Typing")}
          <p className="help-text">
            The person who opens a terminal session may let others with Watch
            access type in it, when every policy that covers both of them allows
            it. Everyone sees who may type, the recording marks who typed, and
            the owner can take it back at once.
          </p>
          <CommandRules
            rules={p.commands}
            onChange={(commands) => set({ commands })}
          />
        </fieldset>
        <fieldset>
          <legend>Change Calendar</legend>
          {multi(
            "Open During These Windows",
            p.changeWindows,
            windows.map((w) => ({ value: w.id, label: w.title })),
            (v) => set({ changeWindows: v }),
            windows.length
              ? "The connections open only while one of these windows is on (and within the days above, if set). Hold Ctrl or Cmd to choose several."
              : "No Change Calendar windows yet.",
          )}
          {check("changeFreezes", "Close Connections During Change Freezes")}
          <p className="help-text">
            While a freeze that blocks, asks for approval or defers covers a
            connection's Server, its connections do not open and open sessions
            end at the next check. Break-glass still opens them.
          </p>
        </fieldset>
        <fieldset>
          <legend>Controls</legend>
          {check("approvalRequired", "Approval Required")}
          <p className="help-text">
            The people it names open the covered connections only with an
            approved access request, standing access or not.
          </p>
          {p.approvalRequired && (
            <>
              <p className="remote-warning">
                This can widen access: people it names by name or group (not
                through Everyone) see the connections, folders or tags it
                chooses and may ask for them without Connect access. An approval
                then opens them.
              </p>
              {multi(
                "Approver Groups",
                p.approverGroups,
                groupOptions,
                (v) => set({ approverGroups: v }),
                "Groups of the approval workspace. None leaves approval to administrators. Each policy's approvers must all answer.",
              )}
            </>
          )}
          {check("breakGlass", "Allow Break-Glass")}
          {p.breakGlass && (
            <p className="remote-warning">
              This widens access: break-glass opens a covered connection at once
              with a reason, without approval or hours, also for people without
              Connect access. It needs a recent sign-in in a browser or the
              desktop app, is never for Everyone and never for every connection.
              Every use alerts administrators and waits for a review.
            </p>
          )}
          {check("recordingRequired", "Recording Required")}
          {check("stepUp", "Recent Sign-In Required")}
          {num(
            "maxMinutes",
            "Longest Session (Minutes)",
            1440,
            "0 means no limit.",
          )}
          {num(
            "idleMinutes",
            "End After Idle (Minutes)",
            1440,
            "0 means no limit.",
          )}
        </fieldset>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Policy
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SettingsDialog({ onClose }: { onClose: () => void }) {
  const [s, setS] = useState<AccessSettings | null>(null),
    [spaces, setSpaces] = useState<{ id: string; name: string }[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    Promise.all([
      loadAccessSettings(),
      api<{ id: string; name: string }[]>("/workspaces"),
    ])
      .then(([settings, list]) => {
        setS(settings);
        setSpaces(list);
      })
      .catch((e) => setError(message(e)));
  }, []);
  const num = (
    key:
      | "requestMaxMinutes"
      | "requestWaitHours"
      | "breakGlassMinutes"
      | "reviewDays",
    label: string,
    min: number,
    max: number,
  ) =>
    s && (
      <Field label={label}>
        <input
          type="number"
          min={min}
          max={max}
          required
          value={s[key]}
          onChange={(e) => setS({ ...s, [key]: Number(e.target.value) })}
        />
      </Field>
    );
  return (
    <Modal title="Access Settings" onClose={onClose}>
      {!s ? (
        error ? (
          <ErrorBox error={error} />
        ) : (
          <p className="muted">Loading…</p>
        )
      ) : (
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            try {
              await saveAccessSettings(s);
              onClose();
            } catch (err) {
              setError(message(err));
              setBusy(false);
            }
          }}
        >
          <SettingScope scope="workspace" value={s} />
          <Field label="Approval Workspace">
            <select
              value={s.approvalWorkspace}
              onChange={(e) =>
                setS({ ...s, approvalWorkspace: e.target.value })
              }
            >
              <option value="">None (Requests Off)</option>
              {spaces.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <p className="help-text">
            Access requests are answered in this workspace&rsquo;s Approvals.
          </p>
          {num("requestMaxMinutes", "Longest Request (Minutes)", 5, 1440)}
          {num("requestWaitHours", "Requests Wait (Hours)", 1, 168)}
          {num("breakGlassMinutes", "Break-Glass Lasts (Minutes)", 5, 480)}
          {num("reviewDays", "Review Standing Access Every (Days)", 7, 365)}
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy}>
              Save Settings
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}
