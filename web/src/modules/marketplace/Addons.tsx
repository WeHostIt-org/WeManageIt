import { LoadingPlaceholder } from "../../components/Skeleton";
// Core add-ons: optional services WeManageIt deploys and uses itself, such
// as VictoriaMetrics or ntfy. They are not plugins: a plugin manages an
// outside product, an add-on extends Core. They install as a stack on a
// server through the application deployment path.
import { useEffect, useState, type FormEvent } from "react";
import {
  Boxes,
  Cpu,
  Download,
  ExternalLink,
  FileText,
  HardDrive,
  MemoryStick,
  Server,
  Trash2,
  SlidersHorizontal,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import { useLive } from "../../lib/live";
import type { Read } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { ParameterField } from "../templates/Browse";
import { OpenBaoPanel } from "./OpenBao";
import { StepCAPanel } from "./StepCA";
import type { Parameter } from "../templates/types";
import { HelpTip } from "../../components/HelpTip";

export type AddonStatus =
  | "not-installed"
  | "pending"
  | "installing"
  | "installed"
  | "running"
  | "unhealthy";

export type AddonInstallation = {
  id: string;
  environmentId: string;
  environment: string;
  name: string;
  status: Exclude<AddonStatus, "not-installed">;
  detail?: string;
  running: number;
  containers: number;
  jobId?: string;
  execution?: string;
  requestedBy: string;
  createdAt: string;
};

export type Addon = {
  id: string;
  name: string;
  category: string;
  summary: string;
  improves: string;
  upstream: string;
  source: string;
  license: string;
  version: string;
  heavy: boolean;
  optIn: boolean;
  // Why a retired add-on is no longer offered, such as "Built into Core".
  // It cannot be installed; installations made before can be removed.
  retired?: string;
  footprint: { cpu: string; memory: string; disk: string; note?: string };
  integration: {
    state: "available" | "partial" | "planned" | "none";
    summary: string;
    design?: string;
    usedBy: { feature: string; state: "available" | "planned" }[];
  };
  connect: string[];
  note: string;
  generated: string[];
  lifecycle?: string;
  parameters: Parameter[];
  images: string[];
  definition: string;
  status: AddonStatus;
  installations: AddonInstallation[];
};

export type AddonList = { version: number; addons: Addon[] };

// Designs live in the repository; link to them on the main branch.
const repository =
  "https://git.wehostit.org/wehostit_staff/WeManageIt/-/blob/main/";

export const addonExplainer =
  "Services WeManageIt can deploy and use directly. Unlike plugins, they don't manage an outside product; they extend Core.";

const statusText: Record<AddonStatus, [string, Tone]> = {
  "not-installed": ["Not installed", "neutral"],
  pending: ["Waiting for approval", "warn"],
  installing: ["Installing", "warn"],
  installed: ["Installed", "neutral"],
  running: ["Running", "good"],
  unhealthy: ["Unhealthy", "bad"],
};

export function AddonState({ status }: { status: AddonStatus }) {
  const [label, tone] = statusText[status] ?? statusText.installed;
  return <Status tone={tone}>{label}</Status>;
}

const integrationText = {
  available: "Used by Core today",
  partial: "Partly used by Core · more planned",
  planned: "Core integration planned",
  none: "Not used by Core",
};

// Retired marks an add-on that is no longer offered, with the reason.
export function Retired({ addon }: { addon: Addon }) {
  if (!addon.retired) return null;
  return <Status tone="warn">Retired: {addon.retired}</Status>;
}

export function Integration({ addon }: { addon: Addon }) {
  const i = addon.integration;
  const label = integrationText[i.state];
  return (
    <span className={"addon-integration " + i.state}>
      {i.design && i.state !== "available" ? (
        <a
          href={repository + i.design}
          target="_blank"
          rel="noopener noreferrer"
          title={`Design: ${i.design}`}
        >
          {label}
        </a>
      ) : (
        label
      )}
    </span>
  );
}

function CoreBadge() {
  return (
    <span className="addon-badge">
      <Boxes size={14} aria-hidden="true" />
      Core add-on
    </span>
  );
}

export function matchesAddon(a: Addon, q: string) {
  const text = [
    a.name,
    a.summary,
    a.improves,
    a.category,
    "add-on addon core",
    ...a.integration.usedBy.map((u) => u.feature),
  ]
    .join(" ")
    .toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => text.includes(w));
}

// AddonsSection lists add-ons apart from plugins, under its own heading
// and explanation.
export function AddonsSection({
  read,
  query = "",
  onOpen,
  heading = 2,
}: {
  read: Read<AddonList>;
  query?: string;
  onOpen: (id: string) => void;
  heading?: 1 | 2;
}) {
  const list = read.data;
  const H = heading === 1 ? "h1" : "h2";
  const shown = (list?.addons ?? []).filter(
    (a) => !query || matchesAddon(a, query),
  );
  if (query && list && !shown.length) return null;
  return (
    <section className="shelf addons-shelf" aria-labelledby="addons-heading">
      <header>
        <div>
          <H id="addons-heading">
            <Boxes size={20} aria-hidden="true" />
            Core add-ons
          </H>
          <p className="addons-explainer">{addonExplainer}</p>
        </div>
      </header>
      <ListState
        read={read}
        loading={<LoadingPlaceholder label="Loading add-ons…" kind="cards" />}
        empty={null}
      >
        <div className="plugin-grid addon-grid">
          {shown.map((a) => (
            <AddonCard key={a.id} addon={a} onOpen={onOpen} />
          ))}
        </div>
      </ListState>
    </section>
  );
}

// AddonCard opens an add-on's details from anywhere on the card, like a
// plugin card, but reads as part of Core: an accent edge, the "Core add-on"
// badge and what it needs from a server instead of a publisher.
function AddonCard({
  addon: a,
  onOpen,
}: {
  addon: Addon;
  onOpen: (id: string) => void;
}) {
  return (
    <article className="plugin-card addon-card state-surface">
      <div className="plugin-card-top">
        <span className="plugin-icon addon-icon" aria-hidden="true">
          <Boxes size={20} />
        </span>
        <div>
          <h3>
            <button
              type="button"
              className="plugin-card-open"
              aria-label={`${a.name}: Core add-on details, ${a.retired ? `retired, ${a.retired}, ` : ""}${statusText[a.status]?.[0] ?? a.status}`}
              onClick={() => onOpen(a.id)}
            >
              {a.name}
            </button>
          </h3>
          <p className="plugin-by">
            <CoreBadge />
            {a.heavy && <span className="addon-heavy">Heavy · opt-in</span>}
          </p>
        </div>
      </div>
      <p className="plugin-summary">{a.improves}</p>
      <p className="addon-footprint">
        <MemoryStick size={14} aria-hidden="true" />
        RAM {a.footprint.memory} · {a.footprint.cpu}
      </p>
      <p className="plugin-adds">
        <span className="plugin-adds-line">
          {a.retired ? <Retired addon={a} /> : <Integration addon={a} />}
          <AddonState status={a.status} />
        </span>
      </p>
    </article>
  );
}

export function AddonDetail({
  addon: a,
  onBack,
  onChanged,
}: {
  addon: Addon;
  onBack: () => void;
  onChanged: () => Promise<void>;
}) {
  const [installing, setInstalling] = useState(false),
    [removing, setRemoving] = useState<AddonInstallation | null>(null),
    [updating, setUpdating] = useState<AddonInstallation | null>(null),
    [showDefinition, setShowDefinition] = useState(false);
  // Follow installations that are still deploying or starting.
  const settling = a.installations.some(
    (i) => i.status === "installing" || i.status === "pending",
  );
  useEffect(() => {
    if (!settling) return;
    const t = window.setTimeout(() => void onChanged(), 3000);
    return () => window.clearTimeout(t);
  }, [a, settling, onChanged]);
  // Installs, uninstalls and their executions made elsewhere show here.
  useLive(
    [
      "api:/addons*",
      ...a.installations.flatMap((i) => (i.jobId ? [`job:${i.jobId}`] : [])),
    ],
    onChanged,
  );
  return (
    <div className="plugin-page addon-page">
      <ResourceHeader
        crumbs={[
          { label: "Integrations" },
          { label: "Marketplace", onClick: onBack },
          { label: "Core Add-Ons", onClick: onBack },
          { label: a.name },
        ]}
        title={a.name}
        kind="Core add-on"
        meta={
          <>
            v{a.version} · {a.license} · <AddonState status={a.status} />
            {a.retired && (
              <>
                {" "}
                · <Retired addon={a} />
              </>
            )}
          </>
        }
        actions={
          <>
            {!a.retired && (
              <button
                type="button"
                className="primary"
                onClick={() => setInstalling(true)}
              >
                <Download size={16} aria-hidden="true" />
                {a.installations.length
                  ? "Install on Another Server"
                  : "Install"}
              </button>
            )}
            <a
              className="button"
              href={a.upstream}
              target="_blank"
              rel="noopener noreferrer"
            >
              <ExternalLink size={16} aria-hidden="true" />
              Upstream project
            </a>
          </>
        }
      />
      <p className="addon-not-plugin state-surface">
        <Boxes size={16} aria-hidden="true" />
        <span>
          <strong>This is a Core add-on, not a plugin.</strong>{" "}
          <HelpTip as="span" doc="marketplace.addons">
            {addonExplainer}
          </HelpTip>
        </span>
      </p>
      <div className="plugin-overview">
        <div className="plugin-overview-main">
          <p className="plugin-description">{a.summary}</p>
          <p>
            <strong>What it improves in WeManageIt:</strong> {a.improves}
          </p>
          {a.retired && (
            <p className="addon-warning">
              <Status tone="warn">
                Retired: {a.retired}. It can no longer be installed. An
                installation keeps running until you uninstall it, and its data
                volume is kept.
              </Status>
            </p>
          )}
          {a.heavy && (
            <p className="addon-warning">
              <Status tone="warn">
                Heavy and opt-in: {a.footprint.memory} of memory
                {a.footprint.note ? `. ${a.footprint.note}` : ""}
              </Status>
            </p>
          )}
          <Panel title="Used By" meta={<Integration addon={a} />}>
            <p className="addon-integration-summary">{a.integration.summary}</p>
            {a.integration.usedBy.length > 0 ? (
              <ul className="addon-uses">
                {a.integration.usedBy.map((u) => (
                  <li key={u.feature}>
                    <Status tone={u.state === "available" ? "good" : "neutral"}>
                      {u.state === "available" ? "Today" : "Planned"}
                    </Status>
                    <span>{u.feature}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="muted">No Core feature uses it.</p>
            )}
            {a.integration.design && (
              <p className="addon-design">
                <FileText size={14} aria-hidden="true" />
                Design:{" "}
                <a
                  href={repository + a.integration.design}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {a.integration.design}
                </a>
              </p>
            )}
          </Panel>
          {a.id === "step-ca" && <StepCAPanel />}
          <Panel title="Installations" flush={a.installations.length > 0}>
            {a.installations.length === 0 ? (
              <Empty
                title="Not Installed"
                action={
                  !a.retired && (
                    <button type="button" onClick={() => setInstalling(true)}>
                      Install {a.name}
                    </button>
                  )
                }
              >
                {a.retired
                  ? "Nothing is installed."
                  : "Installing deploys it as a Stack on a Server you choose."}
              </Empty>
            ) : (
              <ul className="addon-installs">
                {a.installations.map((i) => (
                  <li key={i.id}>
                    <div>
                      <strong>
                        <Server size={14} aria-hidden="true" /> {i.environment}
                      </strong>
                      <span className="muted">
                        Stack {i.name} · by {i.requestedBy},{" "}
                        <Ago at={i.createdAt} />
                        {i.containers > 0 &&
                          ` · ${i.running} of ${i.containers} containers running`}
                      </span>
                      {i.detail && <span className="muted">{i.detail}</span>}
                    </div>
                    <AddonState status={i.status} />
                    {!a.lifecycle && i.status !== "pending" && (
                      <button
                        type="button"
                        aria-label={`Change settings of ${a.name} on ${i.environment}`}
                        onClick={() => setUpdating(i)}
                      >
                        <SlidersHorizontal size={16} aria-hidden="true" />
                        Change Settings
                      </button>
                    )}
                    <button
                      type="button"
                      aria-label={`Uninstall ${a.name} from ${i.environment}`}
                      onClick={() => setRemoving(i)}
                    >
                      <Trash2 size={16} aria-hidden="true" />
                      Uninstall
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
          {a.id === "openbao" &&
            a.installations
              .filter((i) => i.status !== "pending")
              .map((i) => <OpenBaoPanel key={i.id} installation={i} />)}
          {a.connect.length > 0 && (
            <Panel title={a.retired ? "Before You Uninstall" : "Connect It"}>
              <ol className="addon-connect">
                {a.connect.map((c) => (
                  <li key={c}>{c}</li>
                ))}
              </ol>
              {a.note && <p className="muted addon-note">{a.note}</p>}
            </Panel>
          )}
          <Panel
            title="Definition"
            action={
              <button
                type="button"
                aria-expanded={showDefinition}
                onClick={() => setShowDefinition(!showDefinition)}
              >
                {showDefinition ? "Hide Compose File" : "Show Compose File"}
              </button>
            }
          >
            <ul className="addon-images" aria-label="Pinned images">
              {a.images.map((img) => (
                <li key={img}>
                  <code>{img}</code>
                </li>
              ))}
            </ul>
            {showDefinition && (
              <pre className="addon-definition">{a.definition}</pre>
            )}
          </Panel>
        </div>
        <Panel title="Footprint">
          <Facts
            items={[
              [
                "CPU",
                <>
                  <Cpu size={14} aria-hidden="true" /> {a.footprint.cpu}
                </>,
              ],
              [
                "Memory",
                <>
                  <MemoryStick size={14} aria-hidden="true" />{" "}
                  {a.footprint.memory}
                </>,
              ],
              [
                "Disk",
                <>
                  <HardDrive size={14} aria-hidden="true" /> {a.footprint.disk}
                </>,
              ],
              ["Note", a.footprint.note || undefined],
              ["Version", a.version],
              ["License", a.license],
              [
                "Upstream",
                <a href={a.upstream} target="_blank" rel="noopener noreferrer">
                  {a.upstream}
                </a>,
              ],
              [
                "Source",
                <a href={a.source} target="_blank" rel="noopener noreferrer">
                  {a.source}
                </a>,
              ],
            ]}
          />
        </Panel>
      </div>
      {installing && (
        <InstallAddon
          addon={a}
          onClose={() => setInstalling(false)}
          onInstalled={async () => {
            setInstalling(false);
            await onChanged();
          }}
        />
      )}
      {updating && (
        <UpdateAddon
          addon={a}
          installation={updating}
          onClose={() => setUpdating(null)}
          onDone={async () => {
            setUpdating(null);
            await onChanged();
          }}
        />
      )}
      {removing && (
        <UninstallAddon
          addon={a}
          installation={removing}
          onClose={() => setRemoving(null)}
          onDone={async () => {
            setRemoving(null);
            await onChanged();
          }}
        />
      )}
    </div>
  );
}

function InstallAddon({
  addon: a,
  onClose,
  onInstalled,
}: {
  addon: Addon;
  onClose: () => void;
  onInstalled: () => Promise<void>;
}) {
  const [servers, setServers] = useState<Environment[] | null>(null),
    [env, setEnv] = useState(""),
    [name, setName] = useState("wmi-" + a.id),
    [values, setValues] = useState<Record<string, string>>(() =>
      Object.fromEntries(a.parameters.map((p) => [p.name, p.default ?? ""])),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Environment[]>("/environments")
      .then((list) => {
        const docker = list.filter((e) => e.kind !== "kubernetes");
        setServers(docker);
        setEnv((v) => v || docker[0]?.id || "");
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(`/addons/${a.id}/install`, "POST", {
        environmentId: env,
        name,
        values,
      });
      await onInstalled();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={"Install " + a.name} onClose={onClose} wide>
      <form onSubmit={submit} className="fleet-form">
        <ErrorBox error={error} />
        <p className="muted">
          Deploys {a.name} {a.version} as a Stack, with images pinned by digest.
          It needs about {a.footprint.memory} of memory and {a.footprint.cpu}.
          Settings are stored encrypted; secrets left empty are generated and
          never shown here.
        </p>
        {a.heavy && (
          <p>
            <Status tone="warn">
              Heavy: choose a Server with enough memory
              {a.footprint.note ? `. ${a.footprint.note}` : ""}
            </Status>
          </p>
        )}
        {servers && servers.length === 0 ? (
          <p className="muted">
            Add a Docker Server first: add-ons run as Compose Stacks.
          </p>
        ) : (
          <div className="form-grid">
            <Field label="Server">
              <select
                value={env}
                required
                onChange={(e) => setEnv(e.target.value)}
              >
                {(servers ?? []).map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Stack name"
              hint="Lowercase letters, digits, dashes and underscores."
            >
              <input
                value={name}
                required
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          </div>
        )}
        {a.parameters.length > 0 && (
          <fieldset className="fleet-rules">
            <legend>Settings</legend>
            {a.parameters.map((p) => (
              <ParameterField
                key={p.name}
                p={
                  a.generated.includes(p.name)
                    ? { ...p, description: "Leave empty to generate one." }
                    : p
                }
                value={values[p.name] ?? ""}
                onChange={(v) => setValues({ ...values, [p.name]: v })}
              />
            ))}
          </fieldset>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !servers?.length}>
            <Download size={16} aria-hidden="true" />
            {busy ? "Installing…" : "Install"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function UpdateAddon({
  addon: a,
  installation: i,
  onClose,
  onDone,
}: {
  addon: Addon;
  installation: AddonInstallation;
  onClose: () => void;
  onDone: () => Promise<void>;
}) {
  // Current values are not shown (some are secrets): an empty field keeps
  // what the installation has.
  const shown = a.parameters.filter(
    (p) => !a.generated.includes(p.name) && p.type !== "password",
  );
  const [values, setValues] = useState<Record<string, string>>({}),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const changed = Object.fromEntries(
        Object.entries(values).filter(([, v]) => v !== ""),
      );
      await api(`/addons/${a.id}/installations/${i.id}`, "PUT", {
        values: changed,
      });
      await onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={`Change ${a.name} Settings on ${i.environment}`}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="fleet-form">
        <ErrorBox error={error} />
        <p>
          Redeploys the {i.name} Stack in place with these settings and the
          current {a.name} {a.version} image. Its volumes and generated secrets
          are kept. It restarts, so it misses data for a few seconds.
        </p>
        <fieldset className="fleet-rules">
          <legend>Settings</legend>
          {shown.map((p) => (
            <ParameterField
              key={p.name}
              p={{
                ...p,
                required: false,
                default: undefined,
                description:
                  (p.description ? p.description + " " : "") +
                  "Leave empty to keep it.",
              }}
              value={values[p.name] ?? ""}
              onChange={(v) => setValues({ ...values, [p.name]: v })}
            />
          ))}
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Updating…" : "Update in Place"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function UninstallAddon({
  addon: a,
  installation: i,
  onClose,
  onDone,
}: {
  addon: Addon;
  installation: AddonInstallation;
  onClose: () => void;
  onDone: () => Promise<void>;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function confirm() {
    setBusy(true);
    setError("");
    try {
      await api(`/addons/${a.id}/installations/${i.id}`, "DELETE");
      await onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={`Uninstall ${a.name} From ${i.environment}?`}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <p>
        Stops and removes the {i.name} Stack. Its volumes are kept, so
        installing again with the same Stack name picks up the data. Core
        features pointed at it stop working until you point them elsewhere.
      </p>
      {a.id === "openbao" && (
        <p>
          Its Secret Backend is removed, so bao:// references fail until you
          install it again. Core keeps the unseal keys for this Stack name, and
          the data stays in its volume: installing again with the same name
          brings the secrets back.
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy}
          onClick={confirm}
        >
          <Trash2 size={16} aria-hidden="true" />
          {busy ? "Uninstalling…" : "Uninstall"}
        </button>
      </div>
    </Modal>
  );
}
