import { useState, type FormEvent } from "react";
import { Check, Copy } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import WindowsInstall, { type AgentInstaller } from "../agents/WindowsInstall";
import {
  defaultShares,
  neverPersonal,
  shares,
  type Code,
  type Settings,
} from "./model";

export type Person = { id: string; username: string };

const toggled = (list: string[], id: string, on: boolean) =>
  on ? [...list, id] : list.filter((x) => x !== id);

// AddDevice makes the install command that enrols one device. Somebody who
// is not an administrator adds only a workstation of their own.
export default function AddDevice({
  admin,
  settings,
  onClose,
}: {
  admin: boolean;
  settings: Settings;
  onClose: () => void;
}) {
  const [name, setName] = useState(""),
    [system, setSystem] = useState("linux"),
    [profile, setProfile] = useState("workstation"),
    [ownership, setOwnership] = useState("company"),
    [userId, setUserId] = useState(""),
    [place, setPlace] = useState(""),
    [tags, setTags] = useState(""),
    [share, setShare] = useState(defaultShares),
    [allow, setAllow] = useState(["updates"]),
    [install, setInstall] = useState<AgentInstaller | null>(null),
    [copied, setCopied] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const people = useList<Person[]>(admin ? "/users" : null);
  const workstation = profile === "workstation",
    personal = ownership === "personal",
    windows = system === "windows";
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setInstall(
        await api<AgentInstaller>("/devices/codes", "POST", {
          name: name.trim(),
          system,
          profile,
          ownership,
          userId,
          location: place.trim(),
          tags: tags
            .split(",")
            .map((t) => t.trim())
            .filter(Boolean),
          shares: workstation
            ? share.filter((s) => !personal || !neverPersonal.includes(s))
            : [],
          updates: allow.includes("updates"),
          scripts: allow.includes("scripts"),
          terminal: allow.includes("terminal"),
          assist: workstation && !windows && allow.includes("assist"),
          core: window.location.origin,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function copy() {
    try {
      await navigator.clipboard.writeText(install!.command);
      setCopied(true);
    } catch {
      setError("Copy failed. Select the command and copy it yourself.");
    }
  }
  const option = (id: string, label: string, text: string) => (
    <div key={id}>
      <label className="check">
        <input
          type="checkbox"
          checked={allow.includes(id)}
          onChange={(e) => setAllow(toggled(allow, id, e.target.checked))}
        />
        {label}
      </label>
      <p className="muted">{text}</p>
    </div>
  );
  if (install)
    return (
      <Modal
        closeOnBackdrop={false}
        title={"Install on " + name}
        onClose={onClose}
        medium
      >
        <ErrorBox error={error} />
        {windows && (
          <>
            <p>An administrator approves the device after it connects.</p>
            <WindowsInstall install={install} onError={setError}>
              <button type="button" onClick={onClose}>
                Close
              </button>
            </WindowsInstall>
          </>
        )}
        {!windows && (
          <>
            <p>
              Run this on the device as a user who can use sudo. An
              administrator then approves the device.
            </p>
            <Field
              label="Install Command"
              keepHint
              hint={`Works once, until ${formatDateTime(install.expiresAt)}. It is not shown again.`}
            >
              <textarea
                readOnly
                rows={5}
                spellCheck={false}
                className="actions-arguments"
                value={install.command}
                onFocus={(e) => e.currentTarget.select()}
              />
            </Field>
            <div className="button-row">
              <button
                className="primary"
                type="button"
                onClick={() => void copy()}
              >
                {copied ? (
                  <Check size={16} aria-hidden="true" />
                ) : (
                  <Copy size={16} aria-hidden="true" />
                )}
                {copied ? "Copied" : "Copy Command"}
              </button>
              <button type="button" onClick={onClose}>
                Close
              </button>
            </div>
          </>
        )}
      </Modal>
    );
  return (
    <Modal title="Add Device" onClose={onClose} medium>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <HelpTip doc="devices" section="Add a Device">
          You get an install command, and for Windows an installer too. Its code
          works once and lasts {settings.codeHours} hours.
        </HelpTip>
        <Field label="System">
          <select value={system} onChange={(e) => setSystem(e.target.value)}>
            <option value="linux">Linux</option>
            <option value="windows">Windows</option>
          </select>
        </Field>
        <Field label="Name">
          <input
            required
            maxLength={80}
            placeholder="laptop-07"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {admin && (
          <Field label="Profile">
            <select
              value={profile}
              onChange={(e) => setProfile(e.target.value)}
            >
              <option value="workstation">Workstation</option>
              <option value="server">Server</option>
            </select>
          </Field>
        )}
        <Field label="Belongs To">
          <select
            value={ownership}
            onChange={(e) => setOwnership(e.target.value)}
          >
            <option value="company">The Company</option>
            <option value="personal">
              {admin ? "The Person Using It" : "Me"}
            </option>
          </select>
        </Field>
        {admin && !!people.data?.length && (
          <Field label="Used By">
            <select value={userId} onChange={(e) => setUserId(e.target.value)}>
              <option value="">Nobody</option>
              {people.data.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.username}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Location">
          <input
            maxLength={120}
            placeholder="Second floor"
            value={place}
            onChange={(e) => setPlace(e.target.value)}
          />
        </Field>
        {admin && (
          <Field label="Tags" hint="Separate tags with commas.">
            <input
              placeholder="office, sales"
              value={tags}
              onChange={(e) => setTags(e.target.value)}
            />
          </Field>
        )}
        <fieldset>
          <legend>What the Agent May Do</legend>
          {option(
            "updates",
            "Install Updates",
            windows
              ? "Lists Windows updates, and installs those somebody reviewed."
              : "Lists package updates, and installs those somebody reviewed.",
          )}
          {admin && !personal && (
            <>
              {option("scripts", "Run Scripts", "Runs approved Actions.")}
              {option(
                "terminal",
                "Open Terminals",
                "People with Terminal access open a shell.",
              )}
            </>
          )}
          {workstation &&
            !windows &&
            option(
              "assist",
              "Remote Assistance",
              "The person at the device is asked each time, and can stop it.",
            )}
        </fieldset>
        {workstation && (
          <fieldset>
            <legend>What the Agent Reports</legend>
            <p className="muted">
              Hardware, system version and security state are always reported.
              {personal &&
                " Services, sign-ins and addresses of a personal device are never kept."}
            </p>
            {shares
              .filter((s) => !personal || !neverPersonal.includes(s.id))
              .map((s) => (
                <label className="check" key={s.id}>
                  <input
                    type="checkbox"
                    checked={share.includes(s.id)}
                    onChange={(e) =>
                      setShare(toggled(share, s.id, e.target.checked))
                    }
                  />
                  {s.label}
                </label>
              ))}
          </fieldset>
        )}
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            {busy ? "Creating…" : "Create Command"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

// OpenCodes lists install codes nobody used yet; it shows nothing when there
// are none.
export function OpenCodes() {
  const read = useList<Code[]>("/devices/codes");
  const [error, setError] = useState("");
  if (!read.data?.length) return null;
  async function remove(c: Code) {
    if (
      !(await confirmAction({
        title: targetTitle("Remove", { kind: "Install Code", names: [c.name] }),
        body: "Its command stops working.",
        confirmLabel: "Remove Code",
        danger: true,
      }))
    )
      return;
    try {
      await api("/devices/codes/" + c.id, "DELETE");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void read.retry();
  }
  return (
    <section className="panel" aria-label="Unused install codes">
      <div className="panel-heading">
        <h2>Unused Install Codes</h2>
      </div>
      <ErrorBox error={error} />
      <TableWrap>
        <table aria-label="Unused install codes">
          <thead>
            <tr>
              <th>Device</th>
              <th>For</th>
              <th>Made By</th>
              <th>Expires</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {read.data.map((c) => (
              <tr key={c.id}>
                <td>
                  <strong>{c.name}</strong>{" "}
                  {c.ownership === "personal" && <Badge>Personal</Badge>}
                </td>
                <td>{c.user || <span className="muted">Nobody</span>}</td>
                <td>{c.createdBy}</td>
                <td>
                  <Ago at={c.expiresAt} />
                </td>
                <td>
                  <ActionGroup
                    target={c.name}
                    main={[]}
                    more={[
                      {
                        label: "Remove",
                        danger: true,
                        onSelect: () => void remove(c),
                      },
                    ]}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </section>
  );
}
