import { useEffect, useState, type FormEvent } from "react";
import RowMenu from "../../components/RowMenu";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import {
  domainTlsLabel,
  type DomainTls,
  type Proxy,
  type Settings,
  type Tag,
} from "./model";
import { currentEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

export default function StatusSettings({ role }: { role: Role }) {
  const admin = allows(role, "admin");
  const [s, setS] = useState<Settings | null>(null);
  const [days, setDays] = useState("");
  const [targets, setTargets] = useState("");
  const [canaries, setCanaries] = useState("");
  const [tags, setTags] = useState<Tag[]>([]);
  const [proxies, setProxies] = useState<Proxy[]>([]);
  const [tag, setTag] = useState<Partial<Tag> | null>(null);
  const [proxy, setProxy] = useState<Partial<Proxy> | null>(null);
  const [error, setError] = useState("");
  const [alerterList, setAlerterList] = useState<
    { id: string; name: string; kind: string; uptimeDefault: boolean }[]
  >([]);
  const [applied, setApplied] = useState<Record<string, number>>({});
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const load = () => {
    api<Settings>("/uptime/settings")
      .then((x) => {
        setS(x);
        setDays(x.certDays.join(", "));
        setTargets((x.domainTargets ?? []).join(", "));
        setCanaries((x.canaries ?? []).join(", "));
      })
      .catch((e) => setError(message(e)));
    api<Tag[]>("/uptime/tags")
      .then(setTags)
      .catch(() => {});
    api<Proxy[]>("/uptime/proxies")
      .then(setProxies)
      .catch(() => {});
    if (admin)
      api<{ id: string; name: string; kind: string; uptimeDefault: boolean }[]>(
        "/alerters",
      )
        .then(setAlerterList)
        .catch(() => {});
  };
  useEffect(load, []);
  if (!s)
    return (
      <div className="workspace-page st-page">
        <ResourceHeader title="Status Settings" />
        <ErrorBox error={error} />
      </div>
    );
  const set = (patch: Partial<Settings>) => {
    setSaved(false);
    setS({ ...s, ...patch });
  };
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const next = await api<Settings>("/uptime/settings", "PUT", {
        ...s,
        certDays: days
          .split(/[\s,]+/)
          .filter(Boolean)
          .map(Number),
        baseDomain: (s?.baseDomain ?? "").trim().toLowerCase(),
        baseTls: s?.baseTls || "acme",
        domainTargets: targets.split(/[\s,]+/).filter(Boolean),
        canaries: canaries.split(/[\s,]+/).filter(Boolean),
      });
      setS(next);
      setDays(next.certDays.join(", "));
      setTargets((next.domainTargets ?? []).join(", "));
      setCanaries((next.canaries ?? []).join(", "));
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function applyAll(id: string, name: string) {
    if (
      !(await confirmAction({
        title: `Tick “${name}” on Every Monitor?`,
        confirmLabel: "Tick on Every Monitor",
      }))
    )
      return;
    try {
      const out = await api<{ monitors: number }>(
        `/uptime/alerters/${id}/apply`,
        "POST",
      );
      setApplied((a) => ({ ...a, [id]: out.monitors }));
    } catch (e) {
      setError(message(e));
    }
  }
  async function removeTag(t: Tag) {
    if (
      !(await confirmAction({
        title: `Delete Tag “${t.name}”?`,
        body: `It is removed from ${t.monitors} monitors.`,
        confirmLabel: "Delete Tag",
        danger: true,
      }))
    )
      return;
    await api("/uptime/tags/" + t.id, "DELETE").catch((e) =>
      setError(message(e)),
    );
    load();
  }
  async function removeProxy(p: Proxy) {
    if (
      !(await confirmAction({
        title: `Delete Proxy “${p.name}”?`,
        body: `${p.monitors} monitors will connect directly.`,
        confirmLabel: "Delete Proxy",
        danger: true,
      }))
    )
      return;
    await api("/uptime/proxies/" + p.id, "DELETE").catch((e) =>
      setError(message(e)),
    );
    load();
  }
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Status Settings"
        meta={<Ago at={s.updatedAt} prefix="Changed " />}
      />
      <ErrorBox error={error} />
      <SettingScope
        scope="instance"
        value={[s, days, targets, canaries]}
        version={s.version}
      />
      <form className="st-settings st-settings-form" onSubmit={save}>
        <Panel title="Checks and History">
          <fieldset disabled={!admin} className="st-fieldset">
            <div className="form-grid">
              <Field
                label="Keep every check for (days)"
                hint="1–365. Uptime statistics are kept longer."
              >
                <input
                  type="number"
                  min={1}
                  max={365}
                  value={s.retentionDays}
                  onChange={(e) =>
                    set({ retentionDays: Number(e.target.value) })
                  }
                />
              </Field>
              <Field
                label="Warn before certificates expire (days)"
                hint="Comma separated, such as 7, 14, 21."
              >
                <input
                  value={days}
                  onChange={(e) => {
                    setSaved(false);
                    setDays(e.target.value);
                  }}
                />
              </Field>
              <Field
                label="Checks at once"
                hint="8–4096. Applies when the scheduler next starts."
              >
                <input
                  type="number"
                  min={8}
                  max={4096}
                  value={s.concurrency}
                  onChange={(e) => set({ concurrency: Number(e.target.value) })}
                />
              </Field>
              <Field
                label="Mark status pages as out of date after (minutes)"
                hint="1–10080. Counted from the last check of any service on the page."
              >
                <input
                  type="number"
                  min={1}
                  max={10080}
                  required
                  value={s.staleMinutes}
                  onChange={(e) =>
                    set({ staleMinutes: Number(e.target.value) })
                  }
                />
              </Field>
              <Field label="Keep Passed Journey Runs for (Days)">
                <input
                  type="number"
                  min={1}
                  max={365}
                  required
                  value={s.journeyPassedDays}
                  onChange={(e) =>
                    set({ journeyPassedDays: Number(e.target.value) })
                  }
                />
              </Field>
              <Field label="Keep Failed Journey Runs for (Days)">
                <input
                  type="number"
                  min={1}
                  max={365}
                  required
                  value={s.journeyFailedDays}
                  onChange={(e) =>
                    set({ journeyFailedDays: Number(e.target.value) })
                  }
                />
              </Field>
              <Field
                helpDoc="status"
                label="Chromium for real-browser checks"
                hint="An absolute path on Core. Empty uses UPTIME_CHROMIUM, or a monitor's remote browser."
              >
                <input
                  value={s.chromium}
                  placeholder="/usr/bin/chromium"
                  onChange={(e) => set({ chromium: e.target.value })}
                />
              </Field>
            </div>
            <h3 className="st-subhead">
              {currentEdition().product}'s Own Network
            </h3>
            <HelpTip doc="status" className="st-quiet">
              {currentEdition().product} checks these canaries every 30 seconds.
              When most of them fail, its network counts as degraded and one
              alert says so.
            </HelpTip>
            <div className="form-grid">
              <Field
                label="Canaries"
                keepHint
                hint="Comma separated, up to 10: gateway, public, host:port or an http(s) address."
              >
                <input
                  value={canaries}
                  spellCheck={false}
                  autoCapitalize="off"
                  placeholder="gateway, 1.1.1.1:53, 9.9.9.9:53, public"
                  onChange={(e) => {
                    setSaved(false);
                    setCanaries(e.target.value);
                  }}
                />
              </Field>
            </div>
            <h3 className="st-subhead">Dead-Man's Switch</h3>
            <HelpTip doc="status" className="st-quiet">
              {currentEdition().product} requests this address while it checks
              monitors, so an outside service can tell you when it stops.
            </HelpTip>
            <div className="form-grid">
              <Field label="Heartbeat URL">
                <input
                  type="password"
                  autoComplete="off"
                  value={s.deadmanUrl ?? ""}
                  placeholder={
                    s.hasDeadman
                      ? "Stored; leave empty to keep it"
                      : "https://hc-ping.com/…"
                  }
                  onChange={(e) => set({ deadmanUrl: e.target.value })}
                />
              </Field>
              <Field label="Every (seconds)" hint="30–3600.">
                <input
                  type="number"
                  min={30}
                  max={3600}
                  value={s.deadmanSeconds}
                  onChange={(e) =>
                    set({ deadmanSeconds: Number(e.target.value) })
                  }
                />
              </Field>
            </div>
            {s.hasDeadman && (
              <>
                <p className="st-quiet" role="status">
                  {s.deadmanAt ? (
                    s.deadmanError ? (
                      <Status tone="bad">{s.deadmanError}</Status>
                    ) : (
                      <Status tone="good">
                        Last request answered <Ago at={s.deadmanAt} />
                      </Status>
                    )
                  ) : (
                    "Not requested yet"
                  )}
                </p>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!s.clearDeadman}
                    onChange={(e) => set({ clearDeadman: e.target.checked })}
                  />
                  Remove the stored heartbeat URL
                </label>
              </>
            )}
          </fieldset>
        </Panel>
        <Panel title="Custom Domains">
          <fieldset disabled={!admin} className="st-fieldset">
            <HelpTip doc="status" className="st-quiet">
              A base domain gives every published page a name of its own.
            </HelpTip>
            <div className="form-grid">
              <Field
                helpDoc="status"
                label="Status base domain"
                hint={`Each published page is also served at <slug>.${
                  s.baseDomain?.trim() || "<base domain>"
                }; point a wildcard DNS record *.${
                  s.baseDomain?.trim() || "<base>"
                } at ${currentEdition().product}.`}
              >
                <input
                  value={s.baseDomain ?? ""}
                  maxLength={253}
                  placeholder="status.example.org"
                  spellCheck={false}
                  autoCapitalize="off"
                  onChange={(e) => set({ baseDomain: e.target.value })}
                />
              </Field>
              <Field label="Certificates for base-domain names">
                <select
                  value={s.baseTls || "acme"}
                  onChange={(e) =>
                    set({ baseTls: e.target.value as DomainTls })
                  }
                >
                  {(
                    Object.entries(domainTlsLabel) as [DomainTls, string][]
                  ).map(([v, l]) => (
                    <option key={v} value={v}>
                      {l}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                helpDoc="status"
                label="Domains should point at"
                hint={`Comma-separated addresses, or one host for a CNAME. Empty uses ${currentEdition().product}'s public address.`}
              >
                <input
                  value={targets}
                  spellCheck={false}
                  autoCapitalize="off"
                  placeholder="203.0.113.10, 2001:db8::10"
                  onChange={(e) => {
                    setSaved(false);
                    setTargets(e.target.value);
                  }}
                />
              </Field>
            </div>
          </fieldset>
          {admin && (
            <div className="form-actions">
              <span className="st-quiet" role="status">
                {saved ? "Saved" : ""}
              </span>
              <button type="submit" className="primary" disabled={busy}>
                {busy ? "Saving…" : "Save Settings"}
              </button>
            </div>
          )}
        </Panel>
      </form>
      <Panel
        title="Notifications"
        flush
        meta="Alerters live under Overview → Alerts"
      >
        {alerterList.length === 0 ? (
          <p className="st-quiet st-pad">No Alerters yet.</p>
        ) : (
          <ul className="st-list">
            {alerterList.map((a) => (
              <li key={a.id}>
                <strong>{a.name}</strong>
                <small>
                  {a.kind}
                  {a.uptimeDefault ? " · ticked on new monitors" : ""}
                  {applied[a.id] !== undefined
                    ? ` · added to ${applied[a.id]} monitors`
                    : ""}
                </small>
                {admin && (
                  <button type="button" onClick={() => applyAll(a.id, a.name)}>
                    Add to Every Monitor
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        <HelpTip doc="status" className="st-quiet st-pad">
          Prometheus can scrape <code>/api/uptime/metrics</code> with an API
          key, using Uptime Kuma's metric names.
        </HelpTip>
      </Panel>
      <div className="workspace-columns st-even">
        <Panel
          title="Tags"
          flush
          action={
            admin && (
              <button
                type="button"
                onClick={() => setTag({ name: "", color: "#00cbea" })}
              >
                New Tag
              </button>
            )
          }
        >
          {tags.length === 0 ? (
            <p className="st-quiet st-pad">No tags yet.</p>
          ) : (
            <ul className="st-list">
              {tags.map((t) => (
                <li key={t.id}>
                  <span
                    className="st-tag"
                    style={{ ["--tag" as string]: t.color }}
                  >
                    {t.name}
                  </span>
                  <small>{t.monitors} monitors</small>
                  {admin && (
                    <RowMenu
                      label={"Actions for " + t.name}
                      actions={[
                        { label: "Edit", onSelect: () => setTag(t) },
                        {
                          label: "Delete",
                          danger: true,
                          onSelect: () => removeTag(t),
                        },
                      ]}
                    />
                  )}
                </li>
              ))}
            </ul>
          )}
        </Panel>
        <Panel
          title="Proxies"
          flush
          action={
            admin && (
              <button
                type="button"
                onClick={() =>
                  setProxy({ name: "", protocol: "http", host: "", port: 3128 })
                }
              >
                New Proxy
              </button>
            )
          }
        >
          {proxies.length === 0 ? (
            <p className="st-quiet st-pad">
              No proxies. HTTP monitors connect directly.
            </p>
          ) : (
            <ul className="st-list">
              {proxies.map((p) => (
                <li key={p.id}>
                  <strong>{p.name}</strong>
                  <small>
                    {p.protocol}://{p.host}:{p.port}
                    {p.default ? " · default" : ""} · {p.monitors} monitors
                  </small>
                  {admin && (
                    <RowMenu
                      label={"Actions for " + p.name}
                      actions={[
                        { label: "Edit", onSelect: () => setProxy(p) },
                        {
                          label: "Delete",
                          danger: true,
                          onSelect: () => removeProxy(p),
                        },
                      ]}
                    />
                  )}
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>
      {tag && (
        <TagEditor
          tag={tag}
          onClose={() => setTag(null)}
          onSaved={() => (setTag(null), load())}
        />
      )}
      {proxy && (
        <ProxyEditor
          proxy={proxy}
          onClose={() => setProxy(null)}
          onSaved={() => (setProxy(null), load())}
        />
      )}
    </div>
  );
}

function TagEditor({
  tag,
  onClose,
  onSaved,
}: {
  tag: Partial<Tag>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(tag.name ?? "");
  const [color, setColor] = useState(tag.color ?? "#00cbea");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        tag.id ? "/uptime/tags/" + tag.id : "/uptime/tags",
        tag.id ? "PUT" : "POST",
        { name, color },
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={tag.id ? "Edit Tag" : "New Tag"} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={name}
              required
              maxLength={60}
              onChange={(e) => setName(e.target.value)}
              placeholder="production"
            />
          </Field>
          <Field label="Colour">
            <input
              type="color"
              value={color}
              onChange={(e) => setColor(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save Tag
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ProxyEditor({
  proxy,
  onClose,
  onSaved,
}: {
  proxy: Partial<Proxy>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [p, setP] = useState<Partial<Proxy>>({ ...proxy, password: "" });
  const [error, setError] = useState("");
  const set = (patch: Partial<Proxy>) => setP((x) => ({ ...x, ...patch }));
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        proxy.id ? "/uptime/proxies/" + proxy.id : "/uptime/proxies",
        proxy.id ? "PUT" : "POST",
        {
          name: p.name,
          protocol: p.protocol,
          host: p.host,
          port: p.port,
          username: p.username ?? "",
          password: p.password ?? "",
          default: !!p.default,
          applyToAll: !!p.applyToAll,
          version: p.version ?? 0,
        },
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={proxy.id ? "Edit Proxy" : "New Proxy"} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={p.name ?? ""}
              required
              maxLength={60}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Protocol">
            <select
              value={p.protocol}
              onChange={(e) => set({ protocol: e.target.value })}
            >
              <option value="http">HTTP</option>
              <option value="https">HTTPS</option>
              <option value="socks4">SOCKS4</option>
              <option value="socks5">SOCKS5</option>
              <option value="socks5h">
                SOCKS5 (names resolved by the proxy)
              </option>
            </select>
          </Field>
          <Field label="Host">
            <input
              value={p.host ?? ""}
              required
              onChange={(e) => set({ host: e.target.value })}
            />
          </Field>
          <Field label="Port">
            <input
              type="number"
              min={1}
              max={65535}
              value={p.port ?? ""}
              required
              onChange={(e) => set({ port: Number(e.target.value) })}
            />
          </Field>
          <Field label="User name">
            <input
              value={p.username ?? ""}
              autoComplete="off"
              onChange={(e) => set({ username: e.target.value })}
            />
          </Field>
          <Field label="Password">
            <input
              type="password"
              autoComplete="new-password"
              value={p.password ?? ""}
              placeholder={
                proxy.hasPassword ? "Stored; leave empty to keep it" : ""
              }
              onChange={(e) => set({ password: e.target.value })}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={!!p.default}
            onChange={(e) => set({ default: e.target.checked })}
          />
          Choose it for new HTTP monitors
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!p.applyToAll}
            onChange={(e) => set({ applyToAll: e.target.checked })}
          />
          Use it on every existing HTTP, keyword and JSON query monitor now
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save Proxy
          </button>
        </div>
      </form>
    </Modal>
  );
}
