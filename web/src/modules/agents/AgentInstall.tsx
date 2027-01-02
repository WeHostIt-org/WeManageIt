import { useEffect, useRef, useState, type FormEvent } from "react";
import { Check, Copy } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { useFormErrors } from "../../lib/formErrors";
import { AgentOptionList } from "./AgentOptionList";
import {
  agentOptions,
  available,
  presetOf,
  presets,
  windowsPresets,
} from "./agentOptions";
import WindowsInstall, { type AgentInstaller } from "./WindowsInstall";
import {
  ReviewStep,
  StepHeading,
  useReview,
} from "../../components/ReviewStep";
import type { Review } from "../../lib/review";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// installOptions are the options a new Server can start with.
const installOptions = agentOptions.filter((o) => o.install);

type Host = { id: string; name: string; online: boolean };

// AgentInstall generates the one-line command that installs and enrols an
// agent on a Linux server or a Windows computer, then waits for that server to connect. It is the
// Connection, Capabilities and Review steps (1 to 3) of Connect an
// Environment, which keeps the step.
export default function AgentInstall({
  windows = false,
  step,
  onStep,
  onClose,
  onSaved,
  onGenerated,
}: {
  windows?: boolean;
  step: number;
  onStep: (step: number) => void;
  onClose: () => void;
  onSaved: () => void;
  // onGenerated runs once the command is shown, which happens only once.
  onGenerated?: () => void;
}) {
  const [linux, setLinux] = useState<"systemd" | "docker">("systemd"),
    [profile, setProfile] = useState("server"),
    [install, setInstall] = useState<AgentInstaller | null>(null),
    [connected, setConnected] = useState<Host | null>(null),
    [copied, setCopied] = useState(false),
    [busy, setBusy] = useState(false),
    // New installs restrict Docker unless unticked (Security 18); nothing
    // else is on by default, except that a Windows computer shows itself.
    [ticked, setTicked] = useState<Set<string>>(
      () => new Set(windows ? ["host-root"] : ["docker-restricted"]),
    );
  const method = windows ? "windows" : linux;
  // Errors from Core show under the field they name.
  const errs = useFormErrors({
      name: ["name", "server name"],
      tags: ["tag", "tags"],
      hours: ["hours", "valid for"],
    }),
    error = errs.error,
    setError = errs.setForm;
  const review = useReview<Record<string, unknown>>();
  // An error that names a field shows on the step that has it.
  const named = Object.values(errs.fields).some(Boolean);
  useEffect(() => {
    if (named) onStep(1);
  }, [named]);
  // Servers enrolled before the command was made; a new one is ours.
  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!install || connected) return;
    const check = async () => {
      try {
        const hosts = await api<Host[]>("/agents");
        const added = hosts.find((h) => !known.current?.has(h.id));
        if (added) {
          setConnected(added);
          onSaved();
        }
      } catch {
        // Keep waiting; the next check may succeed.
      }
    };
    return poll(check, 3000);
  }, [install, connected]);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (step === 1) {
      onStep(2);
      return;
    }
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await review.open(
        {
          name: String(f.get("name") ?? "").trim(),
          tags: String(f.get("tags") ?? "")
            .split(",")
            .map((t) => t.trim())
            .filter(Boolean),
          core: window.location.origin,
          method,
          hours: Number(f.get("hours")),
          ...(windows ? { profile } : {}),
          ...Object.fromEntries(
            installOptions.map((o) => [
              o.install!,
              ticked.has(o.id) && available(o, method),
            ]),
          ),
        },
        (body) => api<Review>("/agents/install/review", "POST", body),
      );
      onStep(3);
    } catch (e) {
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  async function generate() {
    if (!review.step) return;
    setBusy(true);
    setError("");
    try {
      known.current = new Set((await api<Host[]>("/agents")).map((h) => h.id));
      setInstall(
        await api<AgentInstaller>("/agents/install", "POST", review.step.body),
      );
      onGenerated?.();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function copy() {
    if (!install) return;
    try {
      await navigator.clipboard.writeText(install.command);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setError("Copy failed; select the command and copy it yourself.");
    }
  }
  if (install)
    return (
      <div className="agent-install">
        <ErrorBox error={error} />
        {windows ? (
          <WindowsInstall install={install} onError={setError} />
        ) : (
          <>
            <p>
              Run this on the Linux Server as a user who can use sudo.{" "}
              <HelpTip as="span" doc="agents">
                It installs the agent{" "}
                {method === "docker"
                  ? "as a Docker container"
                  : "as a system service"}
                , enrols it and connects it here.
              </HelpTip>
            </p>
            <Field
              label="Install command"
              keepHint
              hint={`Contains a single-use onboarding key, valid until ${formatDateTime(install.expiresAt)}. It is shown once.`}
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
              <button type="button" onClick={() => void copy()}>
                {copied ? <Check size={16} /> : <Copy size={16} />}
                {copied ? "Copied" : "Copy Command"}
              </button>
            </div>
          </>
        )}
        {install.pinnedAuthority && (
          <HelpTip doc="agents" className="muted">
            Core uses its own certificate authority, so the command first
            fetches it and checks its fingerprint.
          </HelpTip>
        )}
        {method === "docker" && (
          <HelpTip doc="agents" className="muted">
            If the agent image's registry is private, run{" "}
            <code>docker login</code> for it on the Server first.
          </HelpTip>
        )}
        <p role="status" className={connected ? "notice" : "muted"}>
          {connected
            ? `${connected.name} is connected. It appears in Servers and the environment list.`
            : "Waiting for the Server to connect…"}
        </p>
        <div className="form-actions">
          <button
            type="button"
            className={connected ? "primary" : undefined}
            onClick={onClose}
          >
            {connected ? "Done" : "Close"}
          </button>
        </div>
      </div>
    );
  const list = windows ? windowsPresets : presets;
  const preset = presetOf(ticked, list);
  return (
    <>
      {review.step && step === 3 && (
        <ReviewStep
          review={review.step.review}
          confirmLabel="Generate Install Command"
          busyLabel="Generating…"
          busy={busy}
          error={error}
          onBack={() => {
            setError("");
            review.close();
            onStep(2);
          }}
          onConfirm={() => void generate()}
        />
      )}
      <form
        ref={errs.formRef}
        onSubmit={submit}
        hidden={step !== 1 && step !== 2}
      >
        <ErrorBox error={step === 3 ? "" : error} stay />
        <div hidden={step !== 1}>
          {step === 1 && <StepHeading>Connection</StepHeading>}
          <ul className="review-effects">
            <li>
              An agent on the Server connects out to{" "}
              <strong>{location.origin}</strong> over HTTPS; no port is opened
              on the Server.
            </li>
            <li>
              {windows
                ? "You need Windows 10 (version 1809), 11, or Server 2019 or newer, and an administrator of the computer."
                : "You need Linux and a user who can use sudo."}
            </li>
            {!windows && (
              <li>
                {method === "docker"
                  ? "Docker must be running on the Server."
                  : "The Server must use systemd."}
              </li>
            )}
          </ul>
          <Field
            label="Server name"
            keepHint
            {...errs.field("name")}
            hint="Optional; defaults to the Server's hostname. Names must be unique."
          >
            <input
              name="name"
              placeholder={windows ? "win-app-02" : "production-toronto-01"}
              maxLength={80}
            />
          </Field>
          <Field
            label="Tags"
            hint="Separate tags with commas."
            {...errs.field("tags")}
          >
            <input name="tags" placeholder="production, toronto" />
          </Field>
          {windows && (
            <Field
              label="Profile"
              hint="A workstation reports less, and its files are never open from here."
            >
              <select
                value={profile}
                onChange={(e) => setProfile(e.target.value)}
              >
                <option value="server">Server</option>
                <option value="workstation">Workstation</option>
              </select>
            </Field>
          )}
          {!windows && (
            <fieldset className="terminal-choice">
              <legend>Install as</legend>
              <label>
                <input
                  type="radio"
                  checked={method === "systemd"}
                  onChange={() => setLinux("systemd")}
                />
                System service (systemd)
              </label>
              <label>
                <input
                  type="radio"
                  checked={method === "docker"}
                  onChange={() => setLinux("docker")}
                />
                Docker container
              </label>
            </fieldset>
          )}
          <Field label="Command valid for" {...errs.field("hours")}>
            <select name="hours" defaultValue={24}>
              <option value={1}>1 hour</option>
              <option value={24}>24 hours</option>
              <option value={168}>7 days</option>
            </select>
          </Field>
        </div>
        <section
          hidden={step !== 2}
          className="agent-options-section"
          aria-labelledby="agent-allow-title"
        >
          {step === 2 && (
            <StepHeading id="agent-allow-title">Capabilities</StepHeading>
          )}
          <HelpTip doc="agents" className="muted small">
            These are set on the Server, not from {currentEdition().product}:
            change them later with Change Agent Options on the Server.
          </HelpTip>
          <fieldset className="choice-list">
            <legend>What Should This Server Allow?</legend>
            {list.map((p) => (
              <label key={p.id}>
                <input
                  type="radio"
                  name="preset"
                  checked={preset?.id === p.id}
                  onChange={() => setTicked(new Set(p.options))}
                />
                <span>
                  <strong>{p.name}</strong>
                  <small>{p.about}</small>
                </span>
              </label>
            ))}
            {!preset && (
              <label>
                <input type="radio" name="preset" checked readOnly />
                <span>
                  <strong>Custom</strong>
                  <small>{ticked.size} chosen under Advanced.</small>
                </span>
              </label>
            )}
          </fieldset>
          <details className="review-more">
            <summary>Advanced: Choose Each Capability</summary>
            <AgentOptionList
              ticked={ticked}
              onChange={setTicked}
              current={null}
              method={method}
              onboarding
              options={
                windows
                  ? installOptions.filter((o) => available(o, method))
                  : installOptions
              }
              label="What should this Server allow"
            />
          </details>
          {!windows &&
            ticked.has("builds") &&
            ticked.has("docker-restricted") && (
              <small className="context-problem">
                Image builds are refused while Docker is restricted; untick
                Restrict Docker for a build server.
              </small>
            )}
        </section>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button
            type="button"
            onClick={() => onStep(step - 1)}
            disabled={busy}
          >
            Back
          </button>
          <button className="primary" disabled={busy}>
            {step === 1 ? "Next" : busy ? "Checking…" : "Review Connection"}
          </button>
        </div>
      </form>
    </>
  );
}
