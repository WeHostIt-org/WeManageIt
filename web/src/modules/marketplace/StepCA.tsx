import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Copy, KeyRound, ShieldCheck } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, LiveNotice, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import type { Migration } from "../settings/AgentCertificates";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

type Authority = { subject: string; fingerprint: string; notAfter: string };

export type StepCAStatus = {
  state: "not-installed" | "not-initialised" | "ready" | "unreachable";
  detail?: string;
  installations: {
    id: string;
    environment: string;
    status: string;
    address: string;
  }[];
  installation?: string;
  environment?: string;
  access?: "direct" | "agent";
  address?: string;
  root?: Authority;
  intermediate?: Authority;
  sshUserCa?: string;
  sshHostCa?: string;
  useAgents: boolean;
  useSsh: boolean;
  agentLifetimeDays: number;
  checkedAt?: string;
  healthyAt?: string;
  migration?: Migration;
  issuerReady: boolean;
  builtInActive: boolean;
  sshHosts: number;
  sshFailed: number;
  pendingRevocations: number;
  initializedBy?: string;
  initializedAt?: string;
  updatedBy?: string;
  updatedAt?: string;
};

type RecoveryKit = {
  password: string;
  rootFingerprint: string;
  sshUserCa: string;
  sshHostCa: string;
};

type Settings = {
  useAgents: boolean;
  useSsh: boolean;
  agentLifetimeDays: number;
  access: "direct" | "agent";
  address: string;
};

const states: Record<
  StepCAStatus["state"],
  [string, "good" | "warn" | "bad" | "neutral"]
> = {
  "not-installed": ["Not installed", "neutral"],
  "not-initialised": ["Installed, not initialised", "warn"],
  ready: ["Ready", "good"],
  unreachable: ["Unreachable", "bad"],
};

// StepCAPanel sets up the step-ca add-on: Core initialises it with its own
// provisioners, then uses it for agent certificates and SSH Logins
// (docs/design/step-ca.md).
export function StepCAPanel() {
  const [s, setS] = useState<StepCAStatus | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [kit, setKit] = useState<RecoveryKit | null>(null),
    [draft, setDraft] = useState<Settings | null>(null),
    [installation, setInstallation] = useState(""),
    [tag, setTag] = useState("");
  const load = useCallback(
    () =>
      api<StepCAStatus>("/addons/step-ca/status")
        .then((x) => {
          setS(x);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => void load(), [load]);
  const { stale, reload } = useLive(
    ["api:/addons/step-ca", "api:/addons", "api:/agents", "api:/servers"],
    load,
    { dirty: () => draft !== null },
  );
  async function run(f: () => Promise<unknown>, done: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await f();
      setNotice(done);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!s)
    return (
      <Panel title="Set Up step-ca">
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" />
        )}
      </Panel>
    );
  const [label, tone] = states[s.state];
  const settings: Settings = draft ?? {
    useAgents: s.useAgents,
    useSsh: s.useSsh,
    agentLifetimeDays: s.agentLifetimeDays || 30,
    access: s.access ?? "direct",
    address: s.address ?? "",
  };
  const edit = (p: Partial<Settings>) => setDraft({ ...settings, ...p });
  const m = s.migration;
  return (
    <Panel title="Set Up step-ca" meta={<Status tone={tone}>{label}</Status>}>
      <LiveNotice
        stale={stale}
        onReload={() => {
          setDraft(null);
          void reload();
        }}
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {s.state === "unreachable" && s.detail && (
        <p>
          <Status tone="bad">
            Core cannot reach step-ca: {s.detail}
            {s.healthyAt && (
              <>
                {" "}
                (last answered <Ago at={s.healthyAt} />)
              </>
            )}
          </Status>
        </p>
      )}
      {s.state === "not-installed" && (
        <p className="muted">Install step-ca on a Server first.</p>
      )}
      {s.state === "not-initialised" && (
        <form
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void run(async () => {
              const out = await api<{
                recoveryKit?: RecoveryKit;
                warning?: string;
              }>("/addons/step-ca/initialise", "POST", {
                installation: installation || s.installations[0]?.id,
              });
              if (out.recoveryKit) setKit(out.recoveryKit);
              if (out.warning) throw new Error(out.warning);
            }, "step-ca is initialised. Turn on what it is used for below.");
          }}
        >
          <p className="muted">
            Initialising gives step-ca Core&rsquo;s own provisioners and
            restarts it. Core then shows the recovery kit once.
          </p>
          {s.installations.length > 1 && (
            <Field label="Installation">
              <select
                value={installation}
                onChange={(e) => setInstallation(e.target.value)}
              >
                {s.installations.map((i) => (
                  <option key={i.id} value={i.id}>
                    {i.environment} ({i.status})
                  </option>
                ))}
              </select>
            </Field>
          )}
          <button type="submit" className="primary" disabled={busy}>
            <KeyRound size={16} aria-hidden="true" />
            Initialise
          </button>
        </form>
      )}
      {(s.state === "ready" || s.state === "unreachable") && (
        <>
          <Facts
            items={[
              ["Server", s.environment],
              [
                "Root",
                s.root &&
                  `${s.root.subject} · SHA-256 ${s.root.fingerprint.slice(0, 16)}…`,
              ],
              [
                "Intermediate",
                s.intermediate &&
                  `${s.intermediate.subject}, expires ${formatDate(s.intermediate.notAfter)}`,
              ],
              [
                "SSH Hosts",
                `${s.sshHosts} set up${s.sshFailed ? `, ${s.sshFailed} failed` : ""}`,
              ],
              [
                "Revocations to Report",
                s.pendingRevocations ? String(s.pendingRevocations) : undefined,
              ],
              ["Checked", s.checkedAt ? <Ago at={s.checkedAt} /> : undefined],
            ]}
          />
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                await api("/addons/step-ca/settings", "PUT", settings);
                setDraft(null);
              }, "Saved.");
            }}
          >
            <SettingScope scope="instance" changed={draft !== null} />

            <fieldset>
              <legend>Use For</legend>
              <label className="check">
                <input
                  type="checkbox"
                  checked={settings.useAgents}
                  onChange={(e) => edit({ useAgents: e.target.checked })}
                />
                <span>
                  <strong>Agent certificates</strong> · Servers&rsquo; agents
                  get their certificates from step-ca as they renew; Core trusts
                  both authorities until the built-in one is retired
                </span>
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={settings.useSsh}
                  onChange={(e) => edit({ useSsh: e.target.checked })}
                />
                <span>
                  <strong>SSH Logins</strong> · Terminals log in to
                  Servers&rsquo; sshd with certificates that last 5 minutes
                </span>
              </label>
            </fieldset>
            <Field
              helpDoc="marketplace"
              label="Agent Certificate Lifetime (Days)"
              hint="14 to 30. Agents renew with a third left."
            >
              <input
                type="number"
                min={14}
                max={30}
                value={settings.agentLifetimeDays}
                onChange={(e) =>
                  edit({ agentLifetimeDays: Number(e.target.value) })
                }
              />
            </Field>
            <Field label="Core Reaches step-ca">
              <select
                value={settings.access}
                onChange={(e) =>
                  edit({ access: e.target.value as Settings["access"] })
                }
              >
                <option value="direct">Directly, at its address</option>
                <option value="agent">Through the Server&rsquo;s agent</option>
              </select>
            </Field>
            {settings.access === "direct" && (
              <Field
                helpDoc="marketplace"
                label="Address"
                hint="Host name or address, with an optional port. Empty uses the installation's address."
              >
                <input
                  value={settings.address}
                  onChange={(e) => edit({ address: e.target.value })}
                />
              </Field>
            )}
            <div className="form-actions">
              {draft && (
                <button type="button" onClick={() => setDraft(null)}>
                  Discard
                </button>
              )}
              <button className="primary" disabled={busy || !draft}>
                Save
              </button>
            </div>
          </form>
          {s.useAgents && m && (
            <div className="stepca-migration">
              <h3>
                <ShieldCheck size={16} aria-hidden="true" /> Moving Servers
              </h3>
              {!s.issuerReady ? (
                <p>
                  <Status tone="warn">
                    Waiting for every Core to trust step-ca (within a minute).
                  </Status>
                </p>
              ) : (
                <p>
                  <Status tone={m.builtIn === 0 ? "good" : "neutral"}>
                    {m.stepCa} of {m.servers} Servers have a step-ca certificate
                    {m.requested > 0 && `; ${m.requested} asked to renew`}.
                  </Status>
                </p>
              )}
              <HelpTip doc="marketplace" className="muted small">
                Servers move as they renew. To move them sooner, ask them to
                renew at their next hourly check.
              </HelpTip>
              <div className="button-row">
                <button
                  type="button"
                  disabled={busy || !s.issuerReady}
                  onClick={() =>
                    void run(
                      () => api("/agents/renewals", "POST", { all: true }),
                      "Asked every Server to renew within an hour.",
                    )
                  }
                >
                  Move All Servers
                </button>
                <input
                  aria-label="Server tag"
                  placeholder="Tag"
                  value={tag}
                  onChange={(e) => setTag(e.target.value)}
                />
                <button
                  type="button"
                  disabled={busy || !s.issuerReady || !tag.trim()}
                  onClick={() =>
                    void run(
                      () =>
                        api("/agents/renewals", "POST", { tag: tag.trim() }),
                      `Asked Servers tagged ${tag.trim()} to renew within an hour.`,
                    )
                  }
                >
                  Move Servers by Tag
                </button>
              </div>
              {s.builtInActive && m.builtIn === 0 && m.servers > 0 && (
                <p className="muted small">
                  Every Server has moved. Retire the built-in authority in
                  Settings › Security › Agent Certificates.
                </p>
              )}
            </div>
          )}
          <p className="muted small">
            Rotated the intermediate in step-ca?{" "}
            <button
              type="button"
              className="link-button"
              disabled={busy}
              onClick={() =>
                void run(
                  () => api("/addons/step-ca/intermediate", "POST", {}),
                  "Core trusts step-ca's new intermediate alongside the old one.",
                )
              }
            >
              Trust the New Intermediate
            </button>
          </p>
          {s.initializedAt && (
            <p className="muted small">
              Initialised <Ago at={s.initializedAt} /> by {s.initializedBy}.
            </p>
          )}
        </>
      )}
      {kit && <RecoveryKitDialog kit={kit} onClose={() => setKit(null)} />}
    </Panel>
  );
}

// RecoveryKitDialog shows the password protecting step-ca's keys once:
// with a backup of the add-on's volume it restores the authority.
function RecoveryKitDialog({
  kit,
  onClose,
}: {
  kit: RecoveryKit;
  onClose: () => void;
}) {
  const [copied, setCopied] = useState(false);
  const text = [
    "step-ca recovery kit (WeManageIt)",
    "Password: " + kit.password,
    "Root fingerprint (SHA-256): " + kit.rootFingerprint,
    "SSH user CA: " + kit.sshUserCa,
    "SSH host CA: " + kit.sshHostCa,
  ].join("\n");
  return (
    <Modal title="Recovery Kit" onClose={onClose} wide>
      <p>
        Keep this somewhere safe, apart from WeManageIt. The password unlocks
        step-ca&rsquo;s keys in its volume backup. It is shown only now.
      </p>
      <pre className="recovery-kit">{text}</pre>
      <div className="form-actions">
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              .writeText(text)
              .then(() => setCopied(true))
              .catch(() => undefined)
          }
        >
          <Copy size={16} aria-hidden="true" />
          {copied ? "Copied" : "Copy"}
        </button>
        <button type="button" className="primary" onClick={onClose}>
          I Have Saved It
        </button>
      </div>
    </Modal>
  );
}
