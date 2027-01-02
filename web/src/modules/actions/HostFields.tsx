import { useEffect, useState } from "react";
import { X } from "lucide-react";
import { Field } from "../../components/ui";
import { api, message, type Environment } from "../../lib/api";
import {
  hostDefaultRunAs,
  hostDefaultTimeout,
  hostMaxTimeout,
  targetCount,
  targetsSummary,
  toggled,
  type HostSettings,
  type HostTargets,
  type HostTargetsPreview,
} from "./hostTargets";
import { HelpTip } from "../../components/HelpTip";

// HostFields edits a script that runs on Server hosts: the user it runs
// as, its time limit and the Servers it runs on.
export function HostFields({
  value,
  servers,
  onChange,
}: {
  value: HostSettings;
  servers: Environment[];
  onChange: (h: HostSettings) => void;
}) {
  const targets = value.targets ?? {};
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  const [preview, setPreview] = useState<HostTargetsPreview | null>(null);
  const [previewError, setPreviewError] = useState("");
  const [server, setServer] = useState(""),
    [tag, setTag] = useState(""),
    [group, setGroup] = useState("");
  useEffect(() => {
    void api<{ id: string; name: string }[]>("/fleets/groups")
      .then(setGroups)
      .catch(() => {});
  }, []);
  const key = JSON.stringify(targets);
  useEffect(() => {
    setPreview(null);
    setPreviewError("");
    if (targetCount(targets) === 0) return;
    let live = true;
    const timer = setTimeout(() => {
      void api<HostTargetsPreview>("/actions/host-targets", "POST", targets)
        .then((p) => live && setPreview(p))
        .catch((e) => live && setPreviewError(message(e)));
    }, 300);
    return () => {
      live = false;
      clearTimeout(timer);
    };
    // targets is read through key.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  const setTargets = (t: HostTargets) => onChange({ ...value, targets: t });
  const serverName = (id: string) =>
    servers.find((s) => s.id === id)?.name ?? id;
  const groupName = (id: string) => groups.find((g) => g.id === id)?.name ?? id;
  const tags = [...new Set(servers.flatMap((s) => s.tags ?? []))].sort();
  const chips: { label: string; remove: () => void }[] = [
    ...(targets.servers ?? []).map((id) => ({
      label: serverName(id),
      remove: () =>
        setTargets({ ...targets, servers: toggled(targets.servers, id) }),
    })),
    ...(targets.tags ?? []).map((t) => ({
      label: "Tag: " + t,
      remove: () => setTargets({ ...targets, tags: toggled(targets.tags, t) }),
    })),
    ...(targets.fleets ?? []).map((id) => ({
      label: "Fleet: " + groupName(id),
      remove: () =>
        setTargets({ ...targets, fleets: toggled(targets.fleets, id) }),
    })),
  ];
  return (
    <fieldset className="runtime-host">
      <legend>Server Hosts</legend>
      <div className="form-grid">
        <Field
          helpDoc="actions"
          label="Run As"
          hint="The user on each host; the agent switches to it. Default root. On Windows, root is SYSTEM, and localservice and networkservice work too."
        >
          <input
            value={value.runAs ?? ""}
            placeholder={hostDefaultRunAs}
            onChange={(e) =>
              onChange({ ...value, runAs: e.target.value.trim() || undefined })
            }
          />
        </Field>
        <Field
          helpDoc="actions"
          label="Timeout (seconds)"
          hint={`At most ${hostMaxTimeout} (24 hours).`}
        >
          <input
            type="number"
            min={1}
            max={hostMaxTimeout}
            value={value.timeoutSeconds ?? hostDefaultTimeout}
            onChange={(e) =>
              onChange({
                ...value,
                timeoutSeconds: Number(e.target.value) || undefined,
              })
            }
          />
        </Field>
      </div>
      <Field
        helpDoc="actions"
        label="Servers"
        hint="Servers, Server tags and Fleet groups. Runs on each whose agent has Host Scripts turned on."
      >
        <div className="form-grid">
          <select
            aria-label="Add a Server"
            value={server}
            onChange={(e) => {
              const id = e.target.value;
              setServer("");
              if (id && !(targets.servers ?? []).includes(id))
                setTargets({
                  ...targets,
                  servers: toggled(targets.servers, id),
                });
            }}
          >
            <option value="">Add a Server</option>
            {servers
              .filter((s) => s.kind !== "kubernetes")
              .map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
          </select>
          <select
            aria-label="Add a Server Tag"
            value={tag}
            onChange={(e) => {
              const t = e.target.value;
              setTag("");
              if (t && !(targets.tags ?? []).includes(t))
                setTargets({ ...targets, tags: toggled(targets.tags, t) });
            }}
          >
            <option value="">Add a Server Tag</option>
            {tags.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
          <select
            aria-label="Add a Fleet Group"
            value={group}
            onChange={(e) => {
              const id = e.target.value;
              setGroup("");
              if (id && !(targets.fleets ?? []).includes(id))
                setTargets({ ...targets, fleets: toggled(targets.fleets, id) });
            }}
          >
            <option value="">Add a Fleet Group</option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </div>
      </Field>
      {chips.length > 0 && (
        <ul className="chip-list" aria-label="Chosen Servers">
          {chips.map((c) => (
            <li key={c.label}>
              <button
                type="button"
                aria-label={"Remove " + c.label}
                onClick={c.remove}
              >
                {c.label}
                <X size={14} aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      )}
      <p className="muted" role="status">
        {previewError || targetsSummary(targets, preview)}
      </p>
      {preview && preview.skipped.length > 0 && (
        <details>
          <summary>Skipped Servers</summary>
          <ul>
            {preview.skipped.map((s) => (
              <li key={s.id}>
                {s.name}: {s.reason}
              </li>
            ))}
          </ul>
        </details>
      )}
      <Field
        label="Approvers"
        hint="Workspace groups, separated by commas. Empty: the workspace's administrators."
        keepHint
      >
        <input
          value={(value.approvers ?? []).join(", ")}
          onChange={(e) => {
            const approvers = e.target.value
              .split(",")
              .map((s) => s.trim())
              .filter(Boolean);
            onChange({
              ...value,
              approvers: approvers.length ? approvers : undefined,
            });
          }}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={!!value.allowStarterApproval}
          onChange={(e) =>
            onChange({
              ...value,
              allowStarterApproval: e.target.checked || undefined,
            })
          }
        />
        Let Whoever Starts a Run Approve It
      </label>
      <HelpTip doc="actions" className="muted">
        Each run waits for an Approval. Only the deployed version runs on hosts;
        testing a draft needs an instance administrator.
      </HelpTip>
    </fieldset>
  );
}
