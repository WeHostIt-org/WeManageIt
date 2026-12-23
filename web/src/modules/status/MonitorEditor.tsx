import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ErrorBox, Field } from "../../components/ui";
import { api, message, type Environment, type Role } from "../../lib/api";
import {
  getPath,
  setPath,
  typeFields,
  typeGroups,
  typeLabel,
  webTypes,
  type FieldDef,
  type Monitor,
  type Proxy,
  type Resource,
  type Tag,
  type Tagged,
  type Vantage,
  type VantageAgent,
  type VantagePoints,
} from "./model";
import VantageFields, { defaultVantage } from "./VantageFields";
import JourneyFields from "./JourneyFields";
import {
  forType,
  isJourney,
  journeyOf,
  leastInterval,
  storedSecrets,
} from "./journey";
import { NotIncluded } from "../../components/Edition";
import {
  currentEdition,
  isStandalone,
  serves,
  useEdition,
} from "../../lib/edition";
import { wikiHash } from "../../lib/wiki";
import { HelpTip } from "../../components/HelpTip";
import { ReviewStep, useReview } from "../../components/ReviewStep";
import type { Review } from "../../lib/review";

type AlerterRow = {
  id: string;
  name: string;
  kind: string;
  enabled: boolean;
  uptimeDefault: boolean;
};

const resourceTypes = ["docker", "stack", "server", "kubernetes", "swarm"];

// Monitor types that check what only the full WeManageIt manages, by the
// module that manages it (docs/EDITIONS.md), with their names.
const typeModules: Record<string, [string, string]> = {
  stack: ["stacks", "Stack"],
  kubernetes: ["kubernetes", "Kubernetes"],
  swarm: ["swarm", "Swarm"],
};

/** leftOut names, in a sentence, the monitor types an edition leaves out:
 * "Stack, Kubernetes and Swarm". */
export function leftOut(types: string[]) {
  const names = types.map((t) => typeModules[t]?.[1] ?? t);
  return names.length < 2
    ? (names[0] ?? "")
    : names.slice(0, -1).join(", ") + " and " + names[names.length - 1];
}

// MonitorEditor creates or changes a monitor. Secret settings already
// stored are never shown; leaving one empty keeps it.
export default function MonitorEditor({
  monitor,
  environments,
  monitors,
  tags,
  readOnly = false,
  onCancel,
  onSaved,
}: {
  monitor: Monitor | null;
  role: Role;
  environments: Environment[];
  monitors: Monitor[];
  tags: Tag[];
  readOnly?: boolean;
  onCancel: () => void;
  onSaved: (m: Monitor) => void;
}) {
  const [name, setName] = useState(monitor?.name ?? "");
  const [type, setType] = useState(monitor?.type ?? "http");
  const [spec, setSpec] = useState<Record<string, any>>(monitor?.spec ?? {});
  const [resource, setResource] = useState<Resource | null>(
    monitor?.resource ?? null,
  );
  const [interval, setInterval_] = useState(monitor?.intervalSeconds ?? 60);
  const [retryInterval, setRetryInterval] = useState(
    monitor?.retryIntervalSeconds ?? 60,
  );
  const [retries, setRetries] = useState(monitor?.maxRetries ?? 1);
  const [resend, setResend] = useState(monitor?.resendEvery ?? 0);
  const [parent, setParent] = useState(monitor?.parentId ?? "");
  const [description, setDescription] = useState(monitor?.description ?? "");
  const [picked, setPicked] = useState<Tagged[]>(
    monitor?.tags.map(({ id, value }) => ({ id, value })) ?? [],
  );
  const [proxyId, setProxyId] = useState(monitor?.proxyId ?? "");
  const [certExpiry, setCertExpiry] = useState(monitor?.certExpiry ?? true);
  const [domainExpiry, setDomainExpiry] = useState(
    monitor?.domainExpiry ?? false,
  );
  const [clear, setClear] = useState<string[]>([]);
  const [vantage, setVantage] = useState<Vantage>(
    monitor?.vantage ?? defaultVantage,
  );
  const [uptimeAgents, setUptimeAgents] = useState<VantageAgent[] | null>(null);
  const [proxies, setProxies] = useState<Proxy[]>([]);
  const [alerterList, setAlerterList] = useState<AlerterRow[] | null>(null);
  const [alerters, setAlerters] = useState<string[] | null>(
    monitor?.alerters ?? null,
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // A new monitor ends with a review; a saved one keeps its Save button.
  const review = useReview<Record<string, unknown>>();
  const stored = new Set(monitor?.secrets ?? []);
  const web = webTypes.includes(type);
  const journey = isJourney(type);
  const browser = type === "browser-journey";
  const proxied = web || type === "journey";
  const least = leastInterval(type);
  const pickType = (next: string) => {
    setType(next);
    setResource(null);
    const to = next === "browser-journey";
    set("journey", isJourney(next) ? forType(journeyOf(spec, to), to) : "");
    if (isJourney(next)) {
      setInterval_((x) => Math.max(x, leastInterval(next)));
      setRetryInterval((x) => Math.max(x, 60));
    }
  };
  // A standalone app leaves out the types that check what it does not
  // manage; a monitor saved as one keeps its type.
  const edition = useEdition();
  const missing = Object.keys(typeModules).filter(
    (t) => !serves(edition, typeModules[t][0]),
  );
  const typeShown = (t: string) => t === monitor?.type || !missing.includes(t);

  useEffect(() => {
    api<AlerterRow[]>("/alerters")
      .then((list) => {
        setAlerterList(list);
        // New monitors start with the Alerters ticked by default.
        if (!monitor)
          setAlerters(
            list.filter((a) => a.uptimeDefault && a.enabled).map((a) => a.id),
          );
      })
      .catch(() => setAlerterList([]));
    api<VantagePoints>("/uptime/vantage")
      .then((v) => setUptimeAgents(v.agents))
      .catch(() => setUptimeAgents([]));
    api<Proxy[]>("/uptime/proxies")
      .then((p) => {
        setProxies(p);
        if (!monitor && !proxyId)
          setProxyId(p.find((x) => x.default)?.id ?? "");
      })
      .catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const set = (path: string, value: unknown) =>
    setSpec((s) => setPath(s, path, value));
  const groups = monitors.filter(
    (x) => x.type === "group" && x.id !== monitor?.id,
  );
  const sections: [string, string][] = [
    ["mon-what", "What to Check"],
    ...(journey ? ([["mon-steps", "Steps"]] as [string, string][]) : []),
    ...((typeFields[type]?.length ?? 0) > 0
      ? ([["mon-settings", "Settings"]] as [string, string][])
      : []),
    ["mon-timing", "Timing"],
    ["mon-vantage", "Vantage Points"],
    ...(web ? ([["mon-http", "Request"]] as [string, string][]) : []),
    ["mon-notify", "Notifications"],
    ["mon-organize", "Organize"],
  ];

  async function save(e: FormEvent) {
    e.preventDefault();
    if (readOnly) return;
    setBusy(true);
    setError("");
    try {
      const body = {
        name,
        type,
        spec: journey ? { ...spec, journey: journeyOf(spec, browser) } : spec,
        resource: resourceTypes.includes(type) ? resource : null,
        intervalSeconds: interval,
        retryIntervalSeconds: retryInterval,
        maxRetries: retries,
        resendEvery: resend,
        parentId: parent || null,
        description,
        tags: picked,
        proxyId: proxied && proxyId ? proxyId : null,
        alerters: alerters ?? monitor?.alerters ?? [],
        certExpiry,
        domainExpiry,
        vantage: { ...vantage, tag: vantage.tag.trim() },
        active: monitor?.active ?? true,
        clearSecrets: clear,
        version: monitor?.version ?? 0,
      };
      if (monitor)
        onSaved(
          await api<Monitor>("/uptime/monitors/" + monitor.id, "PUT", body),
        );
      else {
        await review.open(body, (b) =>
          api<Review>("/uptime/monitors/review", "POST", b),
        );
        setBusy(false);
      }
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  async function create() {
    if (!review.step) return;
    setBusy(true);
    setError("");
    try {
      onSaved(await api<Monitor>("/uptime/monitors", "POST", review.step.body));
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }

  return (
    <>
      {review.step && (
        <div className="rpanel">
          <div className="rpanel-body">
            <ReviewStep
              title="Review the Monitor"
              review={review.step.review}
              confirmLabel="Create Monitor"
              busyLabel="Creating…"
              busy={busy}
              error={error}
              onBack={() => {
                setError("");
                review.close();
              }}
              onConfirm={() => void create()}
            />
          </div>
        </div>
      )}
      <div hidden={!!review.step}>
        <div className="sectioned">
          <nav className="section-index" aria-label="Monitor sections">
            <ol>
              {sections.map(([id, label]) => (
                <li key={id}>
                  <a
                    href={"#" + id}
                    onClick={(e) => {
                      e.preventDefault();
                      const el = document.getElementById(id);
                      el?.scrollIntoView({ block: "start" });
                      (
                        el?.querySelector(
                          "input, select, textarea",
                        ) as HTMLElement | null
                      )?.focus({ preventScroll: true });
                    }}
                  >
                    {label}
                  </a>
                </li>
              ))}
            </ol>
          </nav>
          <form
            className="sectioned-form st-editor"
            onSubmit={save}
            aria-label="Monitor"
          >
            <ErrorBox error={review.step ? "" : error} />
            <fieldset disabled={readOnly} className="st-fieldset">
              <Section id="mon-what" title="What to Check">
                <div className="form-grid">
                  <Field label="Name">
                    <input
                      value={name}
                      maxLength={150}
                      required
                      onChange={(e) => setName(e.target.value)}
                      placeholder="Shop checkout"
                    />
                  </Field>
                  <Field
                    helpDoc="status"
                    label="Type"
                    hint={
                      typeGroups
                        .flatMap((g) => g.types)
                        .find((t) => t.type === type)?.hint
                    }
                  >
                    <select
                      value={type}
                      onChange={(e) => pickType(e.target.value)}
                    >
                      {typeGroups.map((g) => (
                        <optgroup
                          key={g.group}
                          label={
                            isStandalone(edition) && g.group === "In WeManageIt"
                              ? "In " + edition.product
                              : g.group
                          }
                        >
                          {g.types
                            .filter((t) => typeShown(t.type))
                            .map((t) => (
                              <option key={t.type} value={t.type}>
                                {t.label}
                              </option>
                            ))}
                        </optgroup>
                      ))}
                    </select>
                  </Field>
                </div>
                {missing.length > 0 && resourceTypes.includes(type) && (
                  <NotIncluded
                    edition={edition}
                    action={
                      <button
                        type="button"
                        onClick={() => {
                          location.hash = wikiHash("status", "monitor-types");
                        }}
                      >
                        See Monitor Types
                      </button>
                    }
                  >
                    {leftOut(missing)} monitors need the full {edition.family},
                    which manages those resources.
                    {!serves(edition, "containers") &&
                      " Container monitors work here through a Docker connection."}
                  </NotIncluded>
                )}
                {/* A type the app leaves out (a monitor saved in the full
                WeManageIt) cannot be changed here: Core refuses it. */}
                {resourceTypes.includes(type) && !missing.includes(type) && (
                  <ResourcePicker
                    type={type}
                    environments={environments}
                    value={resource}
                    onChange={setResource}
                  />
                )}
                {type === "push" && (
                  <HelpTip doc="status" className="st-quiet">
                    The service reports in by requesting a push URL, which
                    appears once you save. Without a push within the interval,
                    the monitor is down.
                  </HelpTip>
                )}
                {type === "group" && (
                  <HelpTip doc="status" className="st-quiet">
                    A group is down when any monitor in it is down. Put monitors
                    in it from their own Organize section.
                  </HelpTip>
                )}
                {type === "manual" && (
                  <HelpTip doc="status" className="st-quiet">
                    Nothing is checked: operators set the state by hand, with a
                    note.
                  </HelpTip>
                )}
                {["system-service", "pm2", "tailscale-ping"].includes(type) && (
                  <p className="st-quiet">
                    This check needs an agent started with <code>-uptime</code>.
                  </p>
                )}
              </Section>
              {journey && (
                <Section id="mon-steps" title="Steps">
                  <JourneyFields
                    key={type}
                    type={type}
                    spec={spec}
                    stored={
                      monitor?.type === type
                        ? storedSecrets(monitor.secrets)
                        : []
                    }
                    monitorId={monitor?.id}
                    proxyId={proxied ? proxyId : ""}
                    clearSecrets={clear}
                    readOnly={readOnly}
                    onChange={set}
                  />
                  {proxied && proxies.length > 0 && (
                    <Field label="Proxy">
                      <select
                        value={proxyId}
                        onChange={(e) => setProxyId(e.target.value)}
                      >
                        <option value="">None, Connect Directly</option>
                        {proxies.map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.name}
                          </option>
                        ))}
                      </select>
                    </Field>
                  )}
                </Section>
              )}
              {(typeFields[type]?.length ?? 0) > 0 && (
                <Section
                  id="mon-settings"
                  title={typeLabel(type) + " settings"}
                >
                  <div className="form-grid">
                    {typeFields[type].map((f) => (
                      <SpecField
                        key={f.path}
                        def={f}
                        value={getPath(spec, f.path)}
                        stored={stored.has(f.path)}
                        cleared={clear.includes(f.path)}
                        onClear={(on) =>
                          setClear((c) =>
                            on ? [...c, f.path] : c.filter((x) => x !== f.path),
                          )
                        }
                        onChange={(v) => set(f.path, v)}
                      />
                    ))}
                  </div>
                </Section>
              )}
              <Section id="mon-timing" title="Timing">
                <div className="form-grid">
                  <Field
                    label="Check every (seconds)"
                    keepHint
                    hint={
                      type === "push"
                        ? "How often the service must report in; up to 30 days."
                        : journey
                          ? `${least / 60 === 1 ? "1 minute" : least / 60 + " minutes"} to 24 hours.`
                          : "20 seconds to 24 hours."
                    }
                  >
                    <input
                      type="number"
                      min={least}
                      max={type === "push" ? 2592000 : 86400}
                      value={interval}
                      onChange={(e) => setInterval_(Number(e.target.value))}
                    />
                  </Field>
                  <Field
                    helpDoc="status"
                    label="Retries before down"
                    hint="Failures in a row that stay pending before the monitor is down."
                  >
                    <input
                      type="number"
                      min={0}
                      max={100}
                      value={retries}
                      onChange={(e) => setRetries(Number(e.target.value))}
                    />
                  </Field>
                  <Field label="Retry every (seconds)" hint="While pending.">
                    <input
                      type="number"
                      min={journey ? 60 : 20}
                      max={86400}
                      value={retryInterval}
                      onChange={(e) => setRetryInterval(Number(e.target.value))}
                    />
                  </Field>
                  <Field
                    label="Timeout (seconds)"
                    keepHint
                    hint="At most 80% of the interval. Empty uses 80%, capped at 48 seconds."
                  >
                    <input
                      type="number"
                      min={1}
                      step="any"
                      value={spec.timeoutMs ? spec.timeoutMs / 1000 : ""}
                      onChange={(e) =>
                        set(
                          "timeoutMs",
                          e.target.value
                            ? Math.round(Number(e.target.value) * 1000)
                            : "",
                        )
                      }
                    />
                  </Field>
                  <Field
                    label="Remind while down, every (checks)"
                    hint="0 notifies once."
                  >
                    <input
                      type="number"
                      min={0}
                      max={10000}
                      value={resend}
                      onChange={(e) => setResend(Number(e.target.value))}
                    />
                  </Field>
                </div>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!spec.upsideDown}
                    onChange={(e) => set("upsideDown", e.target.checked)}
                  />
                  Upside down: up when the check fails
                </label>
              </Section>
              <VantageFields
                type={type}
                value={vantage}
                agents={uptimeAgents}
                onChange={setVantage}
                section={(children) => (
                  <Section id="mon-vantage" title="Vantage Points">
                    {children}
                  </Section>
                )}
              />
              {web && (
                <Section id="mon-http" title="Request">
                  <div className="form-grid">
                    <Field
                      label="Accepted status codes"
                      hint="Codes and ranges, comma separated."
                    >
                      <input
                        value={(spec.acceptedStatusCodes ?? ["200-299"]).join(
                          ", ",
                        )}
                        onChange={(e) =>
                          set(
                            "acceptedStatusCodes",
                            e.target.value
                              .split(",")
                              .map((x) => x.trim())
                              .filter(Boolean),
                          )
                        }
                      />
                    </Field>
                    <Field
                      label="Follow redirects"
                      hint="0 judges the redirect itself."
                    >
                      <input
                        type="number"
                        min={0}
                        max={20}
                        value={spec.maxRedirects ?? 10}
                        onChange={(e) =>
                          set("maxRedirects", Number(e.target.value))
                        }
                      />
                    </Field>
                    <Field label="IP version">
                      <select
                        value={spec.ipFamily ?? ""}
                        onChange={(e) => set("ipFamily", e.target.value)}
                      >
                        <option value="">Either</option>
                        <option value="4">IPv4 only</option>
                        <option value="6">IPv6 only</option>
                      </select>
                    </Field>
                    <Field label="Proxy">
                      <select
                        value={proxyId}
                        onChange={(e) => setProxyId(e.target.value)}
                      >
                        <option value="">None, connect directly</option>
                        {proxies.map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.name} ({p.protocol}://{p.host}:{p.port})
                          </option>
                        ))}
                      </select>
                    </Field>
                    <Field label="Authentication">
                      <select
                        value={spec.auth?.method ?? ""}
                        onChange={(e) => set("auth.method", e.target.value)}
                      >
                        <option value="">None</option>
                        <option value="basic">Basic</option>
                        <option value="bearer">Bearer token</option>
                        <option value="ntlm">NTLM</option>
                        <option value="oauth2-cc">
                          OAuth 2 client credentials
                        </option>
                        <option value="mtls">Client certificate (mTLS)</option>
                      </select>
                    </Field>
                  </div>
                  {spec.auth?.method && (
                    <div className="form-grid">
                      {authFields(spec.auth.method).map((f) => (
                        <SpecField
                          key={f.path}
                          def={f}
                          value={getPath(spec, f.path)}
                          stored={stored.has(f.path)}
                          cleared={clear.includes(f.path)}
                          onClear={(on) =>
                            setClear((c) =>
                              on
                                ? [...c, f.path]
                                : c.filter((x) => x !== f.path),
                            )
                          }
                          onChange={(v) => set(f.path, v)}
                        />
                      ))}
                    </div>
                  )}
                  <div className="st-checks">
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={!!spec.ignoreTls}
                        onChange={(e) => set("ignoreTls", e.target.checked)}
                      />
                      Ignore certificate errors
                    </label>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={certExpiry}
                        onChange={(e) => setCertExpiry(e.target.checked)}
                      />
                      Warn before the certificate expires
                    </label>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={!!spec.cacheBust}
                        onChange={(e) => set("cacheBust", e.target.checked)}
                      />
                      Add a random query parameter so caches are skipped
                    </label>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={!!spec.saveErrorResponse}
                        onChange={(e) =>
                          set("saveErrorResponse", e.target.checked)
                        }
                      />
                      Keep the response body when the check fails
                    </label>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={!!spec.retryOnlyOnStatusCodeFailure}
                        onChange={(e) =>
                          set("retryOnlyOnStatusCodeFailure", e.target.checked)
                        }
                      />
                      Go straight to down when the keyword or query fails
                    </label>
                  </div>
                </Section>
              )}
              <Section id="mon-notify" title="Notifications">
                <HelpTip doc="status" className="st-quiet">
                  Tick the Alerters this monitor tells when it goes down or
                  comes back up. With none ticked, Alerters whose rules select
                  uptime alerts still receive them.
                </HelpTip>
                {alerterList === null ? (
                  <LoadingPlaceholder label="Loading Alerters…" />
                ) : alerterList.length === 0 ? (
                  <p className="st-quiet">
                    No Alerters yet. Add them under Overview → Alerts.
                  </p>
                ) : (
                  <fieldset className="st-tag-pick">
                    <legend className="sr-only">Alerters</legend>
                    {alerterList.map((a) => (
                      <label key={a.id} className="check st-alerter">
                        <input
                          type="checkbox"
                          checked={(alerters ?? []).includes(a.id)}
                          onChange={(e) =>
                            setAlerters(
                              e.target.checked
                                ? [...(alerters ?? []), a.id]
                                : (alerters ?? []).filter((x) => x !== a.id),
                            )
                          }
                        />
                        <span>
                          {a.name}
                          <small>
                            {a.kind}
                            {a.enabled ? "" : " · paused"}
                            {a.uptimeDefault ? " · ticked on new monitors" : ""}
                          </small>
                        </span>
                      </label>
                    ))}
                  </fieldset>
                )}
                <div className="form-grid">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={domainExpiry}
                      onChange={(e) => setDomainExpiry(e.target.checked)}
                    />
                    Warn before the domain registration expires (checked daily
                    through RDAP)
                  </label>
                </div>
              </Section>
              <Section id="mon-organize" title="Organize">
                <div className="form-grid">
                  <Field label="Group">
                    <select
                      value={parent}
                      onChange={(e) => setParent(e.target.value)}
                    >
                      <option value="">No group</option>
                      {groups.map((g) => (
                        <option key={g.id} value={g.id}>
                          {g.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field label="Description">
                    <input
                      value={description}
                      maxLength={2000}
                      onChange={(e) => setDescription(e.target.value)}
                    />
                  </Field>
                </div>
                {tags.length > 0 ? (
                  <fieldset className="st-tag-pick">
                    <legend>Tags</legend>
                    {tags.map((t) => {
                      const on = picked.find((p) => p.id === t.id);
                      return (
                        <div key={t.id} className="st-tag-row">
                          <label className="check">
                            <input
                              type="checkbox"
                              checked={!!on}
                              onChange={(e) =>
                                setPicked(
                                  e.target.checked
                                    ? [...picked, { id: t.id, value: "" }]
                                    : picked.filter((p) => p.id !== t.id),
                                )
                              }
                            />
                            <span
                              className="st-tag"
                              style={{ ["--tag" as string]: t.color }}
                            >
                              {t.name}
                            </span>
                          </label>
                          {on && (
                            <input
                              aria-label={`Value for ${t.name}`}
                              placeholder="Value (optional)"
                              maxLength={100}
                              value={on.value}
                              onChange={(e) =>
                                setPicked(
                                  picked.map((p) =>
                                    p.id === t.id
                                      ? { ...p, value: e.target.value }
                                      : p,
                                  ),
                                )
                              }
                            />
                          )}
                        </div>
                      );
                    })}
                  </fieldset>
                ) : (
                  <p className="st-quiet">
                    Tags are created under Status settings.
                  </p>
                )}
              </Section>
            </fieldset>
            <div className="sticky-actions form-actions">
              <button type="button" onClick={onCancel}>
                {readOnly ? "Back" : "Cancel"}
              </button>
              {!readOnly && (
                <button type="submit" className="primary" disabled={busy}>
                  {monitor
                    ? busy
                      ? "Saving…"
                      : "Save Monitor"
                    : busy
                      ? "Checking…"
                      : "Review Monitor"}
                </button>
              )}
            </div>
          </form>
        </div>
      </div>
    </>
  );
}

function authFields(method: string): FieldDef[] {
  switch (method) {
    case "basic":
      return [
        { path: "auth.username", label: "User name" },
        { path: "auth.password", label: "Password", kind: "secret" },
      ];
    case "ntlm":
      return [
        { path: "auth.username", label: "User name" },
        { path: "auth.password", label: "Password", kind: "secret" },
        { path: "auth.domain", label: "Domain" },
        { path: "auth.workstation", label: "Workstation" },
      ];
    case "bearer":
      return [{ path: "auth.token", label: "Token", kind: "secret" }];
    case "oauth2-cc":
      return [
        {
          path: "auth.tokenUrl",
          label: "Token URL",
          placeholder: "https://login.example.org/oauth/token",
        },
        { path: "auth.clientId", label: "Client ID" },
        { path: "auth.clientSecret", label: "Client secret", kind: "secret" },
        { path: "auth.scopes", label: "Scopes", placeholder: "read:status" },
        { path: "auth.audience", label: "Audience" },
        {
          path: "auth.clientAuthMode",
          label: "Send the secret",
          kind: "select",
          options: [
            ["client_secret_basic", "In the Authorization header"],
            ["client_secret_post", "In the request body"],
          ],
        },
      ];
    case "mtls":
      return [
        {
          path: "auth.tlsCert",
          label: "Client certificate (PEM)",
          kind: "textarea",
        },
        { path: "auth.tlsKey", label: "Private key (PEM)", kind: "secret" },
        {
          path: "auth.tlsCa",
          label: "CA certificate (PEM)",
          kind: "textarea",
          hint: "Optional; replaces the system's authorities.",
        },
      ];
  }
  return [];
}

function Section({
  id,
  title,
  children,
}: {
  id: string;
  title: string;
  children: ReactNode;
}) {
  return (
    <section
      className="rpanel form-section"
      id={id}
      aria-labelledby={id + "-title"}
    >
      <header>
        <h2 id={id + "-title"}>{title}</h2>
      </header>
      <div className="rpanel-body">{children}</div>
    </section>
  );
}

function SpecField({
  def,
  value,
  stored,
  cleared,
  onClear,
  onChange,
}: {
  def: FieldDef;
  value: any;
  stored: boolean;
  cleared: boolean;
  onClear: (on: boolean) => void;
  onChange: (v: unknown) => void;
}) {
  const kind = def.kind ?? "text";
  if (kind === "bool")
    return (
      <label className="check st-wide">
        <input
          type="checkbox"
          checked={!!value}
          onChange={(e) => onChange(e.target.checked)}
        />
        {def.label}
      </label>
    );
  let control: ReactNode;
  const hint = def.hint;
  if (kind === "select")
    control = (
      <select
        value={value ?? def.options?.[0]?.[0] ?? ""}
        onChange={(e) => onChange(e.target.value)}
      >
        {def.options?.map(([v, l]) => (
          <option key={v} value={v}>
            {l}
          </option>
        ))}
      </select>
    );
  else if (kind === "number")
    control = (
      <input
        type="number"
        value={value ?? ""}
        placeholder={def.placeholder}
        onChange={(e) =>
          onChange(e.target.value === "" ? "" : Number(e.target.value))
        }
      />
    );
  else if (kind === "list")
    control = (
      <input
        value={Array.isArray(value) ? value.join(", ") : ""}
        placeholder={def.placeholder}
        onChange={(e) =>
          onChange(
            e.target.value
              .split(",")
              .map((x) => x.trim())
              .filter(Boolean),
          )
        }
      />
    );
  else if (kind === "headers") {
    const text =
      value && typeof value === "object"
        ? Object.entries(value)
            .map(([k, v]) => `${k}: ${v}`)
            .join("\n")
        : "";
    control = (
      <textarea
        rows={3}
        spellCheck={false}
        value={text}
        placeholder={
          stored
            ? "Stored headers are kept; type to replace them"
            : "X-Api-Key: …"
        }
        onChange={(e) => {
          const out: Record<string, string> = {};
          e.target.value.split("\n").forEach((line) => {
            const i = line.indexOf(":");
            if (i > 0) out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
          });
          onChange(Object.keys(out).length ? out : "");
        }}
      />
    );
  } else if (kind === "textarea" || kind === "code")
    control = (
      <textarea
        rows={kind === "code" ? 3 : 4}
        className={kind === "code" ? "mono" : ""}
        spellCheck={false}
        value={value ?? ""}
        placeholder={def.placeholder}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  else if (kind === "secret") {
    const long =
      def.path.endsWith("Key") ||
      def.path.endsWith("privateKey") ||
      def.path === "body" ||
      def.path === "auth.tlsKey";
    control = long ? (
      <textarea
        rows={3}
        spellCheck={false}
        value={value ?? ""}
        placeholder={
          stored ? "Stored; leave empty to keep it" : def.placeholder
        }
        onChange={(e) => onChange(e.target.value)}
      />
    ) : (
      <input
        type="password"
        autoComplete="new-password"
        value={value ?? ""}
        placeholder={
          stored ? "Stored; leave empty to keep it" : def.placeholder
        }
        onChange={(e) => onChange(e.target.value)}
      />
    );
  } else
    control = (
      <input
        value={value ?? ""}
        placeholder={def.placeholder}
        required={def.required}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  return (
    <div
      className={
        kind === "textarea" ||
        kind === "code" ||
        kind === "headers" ||
        def.path === "url"
          ? "st-wide"
          : ""
      }
    >
      <Field helpDoc="status" label={def.label} hint={hint}>
        {control as any}
      </Field>
      {stored && (kind === "secret" || kind === "headers") && (
        <label className="check st-clear">
          <input
            type="checkbox"
            checked={cleared}
            onChange={(e) => onClear(e.target.checked)}
          />
          Remove the stored value
        </label>
      )}
    </div>
  );
}

type Option = { value: string; label: string; detail?: string };

// ResourcePicker chooses what WeManageIt already runs, from lists the
// person may read.
function ResourcePicker({
  type,
  environments,
  value,
  onChange,
}: {
  type: string;
  environments: Environment[];
  value: Resource | null;
  onChange: (r: Resource | null) => void;
}) {
  // A Docker socket host's scope is "socket:<id>".
  const [scope, setScope] = useState(
    value?.dockerHostId
      ? "socket:" + value.dockerHostId
      : (value?.environmentId ?? value?.id ?? ""),
  );
  const [sockets, setSockets] = useState<{ id: string; name: string }[]>([]);
  useEffect(() => {
    // Administrators only; others simply see their servers.
    if (type === "docker")
      api<{ id: string; name: string }[]>("/uptime/docker-hosts")
        .then(setSockets)
        .catch(() => setSockets([]));
  }, [type]);
  const socketId = scope.startsWith("socket:") ? scope.slice(7) : "";
  const [options, setOptions] = useState<Option[] | null>(null);
  const [error, setError] = useState("");
  // Without the containers module (a standalone app), containers are read
  // through Docker socket hosts only.
  const readsContainers = serves(useEdition(), "containers");
  const docker = readsContainers
    ? environments.filter((e) => e.kind !== "kubernetes")
    : [];
  const clusters = environments.filter((e) => e.kind === "kubernetes");
  const [swarms, setSwarms] = useState<{ id: string; name: string }[]>([]);
  useEffect(() => {
    if (type === "swarm")
      api<{ id: string; name: string }[]>("/swarms")
        .then(setSwarms)
        .catch((e) => setError(message(e)));
  }, [type]);
  useEffect(() => {
    setOptions(null);
    setError("");
    const fail = (e: unknown) => {
      setError(message(e));
      setOptions([]);
    };
    if (type === "server") {
      setOptions(
        environments.map((e) => ({
          value: e.id,
          label: e.name,
          detail:
            e.kind === "kubernetes"
              ? "Kubernetes"
              : e.endpoint.startsWith("agent://")
                ? "Agent"
                : "Docker",
        })),
      );
      return;
    }
    if (type === "stack") {
      api<{ id: string; name: string; environmentId: string }[]>("/stacks")
        .then((list) =>
          setOptions(
            list.map((s) => ({
              value: s.id,
              label: s.name,
              detail: environments.find((e) => e.id === s.environmentId)?.name,
            })),
          ),
        )
        .catch(fail);
      return;
    }
    if (!scope) return setOptions([]);
    if (type === "docker" && socketId)
      api<{ name: string; image: string; state: string; status: string }[]>(
        `/uptime/docker-hosts/${socketId}/containers`,
      )
        .then((list) =>
          setOptions(
            list
              .map((c) => ({
                value: c.name,
                label: c.name,
                detail: `${c.image} · ${c.status || c.state}`,
              }))
              .sort((a, b) => a.label.localeCompare(b.label)),
          ),
        )
        .catch(fail);
    // A container on a Server is read through containers, which a
    // standalone app may leave out (only Docker socket hosts then).
    else if (type === "docker" && readsContainers)
      api<
        { Names?: string[]; State?: string; Status?: string; Image?: string }[]
      >(`/environments/${scope}/containers`)
        .then((list) =>
          setOptions(
            list
              .map((c) => ({
                value: (c.Names?.[0] ?? "").replace(/^\//, ""),
                label: (c.Names?.[0] ?? "").replace(/^\//, ""),
                detail: `${c.Image ?? ""} · ${c.Status ?? c.State ?? ""}`,
              }))
              .filter((o) => o.value)
              .sort((a, b) => a.label.localeCompare(b.label)),
          ),
        )
        .catch(fail);
    if (type === "kubernetes")
      api<{
        workloads: {
          kind: string;
          name: string;
          namespace: string;
          ready: number;
          desired: number;
        }[];
      }>(`/environments/${scope}/kubernetes/workloads`)
        .then((list) =>
          setOptions(
            list.workloads.map((w) => ({
              value: `${w.namespace}/${w.kind}/${w.name}`,
              label: `${w.namespace} / ${w.name}`,
              detail: `${w.kind} · ${w.ready} of ${w.desired} ready`,
            })),
          ),
        )
        .catch(fail);
    if (type === "swarm")
      api<
        { name: string; image?: string; running?: number; desired?: number }[]
      >(`/swarms/${scope}/services`)
        .then((list) =>
          setOptions(
            list.map((s) => ({
              value: s.name,
              label: s.name,
              detail: s.image,
            })),
          ),
        )
        .catch(fail);
  }, [type, scope, environments]);

  const scoped = type === "docker" || type === "kubernetes" || type === "swarm";
  const scopes =
    type === "docker"
      ? docker.map((e) => ({ id: e.id, name: e.name }))
      : type === "kubernetes"
        ? clusters.map((e) => ({ id: e.id, name: e.name }))
        : swarms;
  const selected =
    type === "server"
      ? value?.environmentId
      : type === "stack"
        ? value?.id
        : value?.name;
  const choose = (v: string) => {
    const o = options?.find((x) => x.value === v);
    if (!v || !o) return onChange(null);
    if (type === "server")
      onChange({ kind: "server", environmentId: v, label: o.label });
    else if (type === "stack")
      onChange({ kind: "stack", id: v, label: o.label });
    else if (type === "docker" && socketId)
      onChange({
        kind: "container",
        dockerHostId: socketId,
        name: v,
        label: `${o.label} on ${sockets.find((s) => s.id === socketId)?.name ?? "Docker host"}`,
      });
    else if (type === "docker")
      onChange({
        kind: "container",
        environmentId: scope,
        name: v,
        label: `${o.label} on ${scopes.find((s) => s.id === scope)?.name ?? "Server"}`,
      });
    else if (type === "kubernetes")
      onChange({
        kind: "kubernetes",
        environmentId: scope,
        name: v,
        label: o.label,
      });
    else
      onChange({
        kind: "swarm",
        id: scope,
        name: v,
        label: `${o.label} on ${scopes.find((s) => s.id === scope)?.name ?? "Swarm"}`,
      });
  };
  const words = {
    docker: "Server",
    kubernetes: "Cluster",
    swarm: "Swarm",
  } as Record<string, string>;
  const thing =
    {
      docker: "Container",
      stack: "Stack",
      server: "Server",
      kubernetes: "Workload",
      swarm: "Service",
    }[type] ?? "Resource";
  return (
    <div className="form-grid st-picker">
      {scoped && (
        <Field label={words[type]}>
          <select
            value={scope}
            onChange={(e) => {
              setScope(e.target.value);
              onChange(null);
            }}
          >
            <option value="">Choose…</option>
            {type === "docker" && sockets.length > 0 ? (
              <>
                {scopes.length > 0 && (
                  <optgroup label={`${currentEdition().product} Servers`}>
                    {scopes.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </optgroup>
                )}
                <optgroup label="Docker socket hosts (read-only)">
                  {sockets.map((s) => (
                    <option key={s.id} value={"socket:" + s.id}>
                      {s.name}
                    </option>
                  ))}
                </optgroup>
              </>
            ) : (
              scopes.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))
            )}
          </select>
        </Field>
      )}
      <Field
        label={thing}
        keepHint
        hint={
          error ||
          (options && options.length === 0 && (!scoped || scope)
            ? "Nothing you can read is here."
            : undefined)
        }
      >
        <select
          value={selected ?? ""}
          disabled={!options || (scoped && !scope)}
          onChange={(e) => choose(e.target.value)}
        >
          <option value="">
            {options
              ? "Choose…"
              : scoped && !scope
                ? `Choose a ${type === "kubernetes" ? "cluster" : words[type]} first`
                : "Loading…"}
          </option>
          {options?.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
              {o.detail ? ` — ${o.detail}` : ""}
            </option>
          ))}
          {selected &&
            options &&
            !options.some((o) => o.value === selected) && (
              <option value={selected}>
                {value?.label ?? selected} (not found now)
              </option>
            )}
        </select>
      </Field>
    </div>
  );
}
