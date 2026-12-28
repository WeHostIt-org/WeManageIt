import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Copy, Plus } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";
import { eventStatus, type NotifyEvent } from "./Notifications";
import { Markdown } from "../actions/ResultView";
import {
  describeVerification,
  methods,
  presetOf,
  replayGuard,
  slugFrom,
  sourceState,
  type Mapping,
  type PluginSetting,
  type Source,
  type SourceState,
  type Verification,
} from "./sourcesModel";
import {
  initialSettings,
  PollSetupTab,
  pluginTag,
  SettingFields,
} from "./PluginSources";
import "./notify.css";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// Sources (docs/NOTIFICATIONS.md#sources): where events come from. The list,
// the Add Source dialog and each source's page, as approved in the N6
// mockups. #Sources?source=<id>&tab=<tab> opens a source.

type Preset = {
  key: string;
  name: string;
  description: string;
  verification: Verification;
  mapping: Mapping;
  payload?: string;
  guide: string[];
  // Plugin presets (plugin API 8).
  mode?: "webhook" | "poll";
  eventTypes?: { key: string; label: string }[];
  plugin?: string;
  pluginName?: string;
  pluginVersion?: string;
  settings?: PluginSetting[];
  setup?: string;
  problem?: string;
  intervalSec?: number;
};
type SourceSecret = { source: Source; secret: string; endpoint: string };
type Sample = {
  id: number;
  receivedAt: string;
  headers: Record<string, unknown>;
  body: unknown;
};
type Reject = { at: string; reason: string; address: string };
type Mapped = {
  type: string;
  severity: string;
  title: string;
  body: string;
  link: string;
  subject: { kind: string; id: string; name: string };
  fields: Record<string, string>;
  dedupKey: string;
  resolve: boolean;
};
type MapPreview = { dropped: boolean; event: Mapped | null; error: string };
type EventType = {
  key: string;
  label: string;
  sourceId: string;
  defaultSeverity: string;
  confirmed: boolean;
};

const stateTones: Record<SourceState, Tone> = {
  Receiving: "good",
  Idle: "neutral",
  Rejecting: "warn",
  Failing: "bad",
  "Plugin Not Installed": "warn",
  Paused: "neutral",
  "In Trash": "unknown",
};
function StateText({ s }: { s: Source }) {
  const st = sourceState(s);
  return <Status tone={stateTones[st]}>{st}</Status>;
}

function modeName(s: Source) {
  return s.mode === "internal"
    ? "Internal"
    : s.mode === "poll"
      ? "Poll"
      : "Webhook";
}
function kindName(s: Source, presets: Preset[]) {
  if (s.mode === "internal") return "Built In";
  const p = presetOf(s, presets);
  if (p) return p.pluginName ?? p.name;
  // A plugin that is not installed: plugin:<plugin>:<source>.
  return s.kind.startsWith("plugin:") ? s.kind.split(":")[1] : s.kind;
}
// KindTags is a source's kind, tagged Plugin when a plugin provides it.
function KindTags({ s, presets }: { s: Source; presets: Preset[] }) {
  return (
    <span className="notify-tags">
      <span className="kind-tag">{kindName(s, presets)}</span>
      {s.kind.startsWith("plugin:") && <span className="kind-tag">Plugin</span>}
    </span>
  );
}
// pollWords says how often a poll source is checked.
function pollWords(p?: Preset) {
  return p?.intervalSec ? `Poll, every ${p.intervalSec} s` : "Poll";
}

type Route = { source: string; tab: string };
function routeFromHash(): Route {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return { source: q.get("source") ?? "", tab: q.get("tab") ?? "" };
}
function openSource(id: string, tab = "") {
  location.hash =
    "#Sources" +
    (id ? `?source=${encodeURIComponent(id)}${tab ? "&tab=" + tab : ""}` : "");
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className="small"
      aria-label={`Copy ${label}`}
      onClick={() =>
        void navigator.clipboard?.writeText(text).then(() => {
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        })
      }
    >
      <Copy size={14} />
      {done ? "Copied" : "Copy"}
    </button>
  );
}

function usePresets() {
  const [presets, setPresets] = useState<Preset[]>([]);
  useEffect(() => {
    api<Preset[]>("/notify/source-presets")
      .then(setPresets)
      .catch(() => setPresets([]));
  }, []);
  return presets;
}

export function Sources({ user }: { user: User }) {
  const [route, setRoute] = useState(routeFromHash);
  useEffect(() => {
    const on = () => setRoute(routeFromHash());
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const presets = usePresets();
  if (route.source)
    return (
      <SourcePage
        key={route.source}
        id={route.source}
        tab={route.tab}
        user={user}
        presets={presets}
      />
    );
  return <SourceList user={user} presets={presets} />;
}

// ---- list ------------------------------------------------------------------

const stateFilters = [
  "All",
  "Receiving",
  "Idle",
  "Rejecting",
  "Failing",
  "Plugin Not Installed",
  "Paused",
  "Trash",
] as const;

function SourceList({ user, presets }: { user: User; presets: Preset[] }) {
  const admin = user.role === "admin";
  const [list, setList] = useState<Source[] | null>(null),
    [filter, setFilter] = useState(""),
    [kind, setKind] = useState("All"),
    [state, setState] = useState<(typeof stateFilters)[number]>("All"),
    [adding, setAdding] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const trash = state === "Trash";
  async function load() {
    try {
      setList(
        await api<Source[]>("/notify/sources" + (trash ? "?trash=true" : "")),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setList(null);
    void load();
    return poll(load, 15000);
  }, [trash]);
  const kinds = useMemo(
    () => [...new Set((list ?? []).map((s) => kindName(s, presets)))].sort(),
    [list, presets],
  );
  const shown = (list ?? []).filter(
    (s) =>
      (kind === "All" || kindName(s, presets) === kind) &&
      (state === "All" || trash || sourceState(s) === state) &&
      (filter === "" ||
        (s.name + " " + s.slug + " " + s.description)
          .toLowerCase()
          .includes(filter.toLowerCase())),
  );
  async function restore(s: Source) {
    try {
      await api(`/notify/sources/${s.id}/restore`, "POST");
      setNotice(`${s.name} is restored.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="Sources"
        actions={
          admin && (
            <button className="primary" onClick={() => setAdding(true)}>
              <Plus size={17} />
              Add Source
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="toolbar notify-filters">
        <label>
          Search{" "}
          <input
            type="search"
            placeholder="Filter Sources"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        </label>
        <label>
          Kind{" "}
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option>All</option>
            {kinds.map((k) => (
              <option key={k}>{k}</option>
            ))}
          </select>
        </label>
        <label>
          State{" "}
          <select
            value={state}
            onChange={(e) =>
              setState(e.target.value as (typeof stateFilters)[number])
            }
          >
            {stateFilters.map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </label>
        <span className="muted notify-count">
          {list
            ? `${shown.length} ${shown.length === 1 ? "source" : "sources"}`
            : ""}
        </span>
      </div>
      <Panel title={trash ? "Trash" : "Sources"} flush>
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : shown.length === 0 ? (
          <p className="notify-pad">
            {trash
              ? "Trash is empty."
              : list.length === 0
                ? "No sources yet."
                : "No sources match the filters."}
          </p>
        ) : (
          <TableWrap>
            <table className="notify-table notify-rows" aria-label="Sources">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Kind</th>
                  <th>Mode</th>
                  <th>State</th>
                  <th className="num">Events, 24 H</th>
                  <th>Last Event</th>
                  {trash && admin && (
                    <th>
                      <span className="notify-sr">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => (
                  <tr key={s.id}>
                    <td>
                      <a
                        href={`#Sources?source=${encodeURIComponent(s.id)}`}
                        className="notify-name"
                      >
                        {s.name}
                      </a>
                    </td>
                    <td>
                      <KindTags s={s} presets={presets} />
                    </td>
                    <td>{modeName(s)}</td>
                    <td>
                      <StateText s={s} />
                    </td>
                    <td className="num">{s.events24h}</td>
                    <td className="muted">
                      {s.lastEventAt ? <Ago at={s.lastEventAt} /> : "Never"}
                    </td>
                    {trash && admin && (
                      <td>
                        <Button
                          busyLabel="Restoring…"
                          className="small"
                          onClick={() => restore(s)}
                        >
                          Restore
                        </Button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {adding && (
        <AddSource
          presets={presets}
          onClose={() => setAdding(false)}
          onOpen={(id, tab = "mapping") => {
            setAdding(false);
            openSource(id, tab);
          }}
          onAdded={() => void load()}
        />
      )}
    </div>
  );
}

// ---- add -------------------------------------------------------------------

function VerificationFields({
  v,
  onChange,
}: {
  v: Verification;
  onChange: (v: Verification) => void;
}) {
  return (
    <>
      <Field
        helpDoc="notify"
        label="Verification"
        hint="How the sender proves each request comes from it."
      >
        <select
          value={v.method}
          onChange={(e) =>
            onChange({
              method: e.target.value as Verification["method"],
              deliveryHeader: v.deliveryHeader,
            })
          }
        >
          {methods.map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
      </Field>
      {v.method === "hmac" && (
        <div className="notify-two">
          <Field label="Signature Header">
            <input
              value={v.header ?? ""}
              placeholder="X-Signature"
              onChange={(e) => onChange({ ...v, header: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="notify"
            label="Timestamp Header"
            hint="Optional, recommended. Requests more than 5 minutes off are refused."
          >
            <input
              value={v.timestampHeader ?? ""}
              onChange={(e) =>
                onChange({ ...v, timestampHeader: e.target.value })
              }
            />
          </Field>
        </div>
      )}
      {v.method === "token" && (
        <Field label="Token Header">
          <input
            value={v.header ?? ""}
            placeholder="X-Webhook-Token"
            onChange={(e) => onChange({ ...v, header: e.target.value })}
          />
        </Field>
      )}
      {v.method === "basic" && (
        <Field label="Username" hint="The secret is the password.">
          <input
            value={v.username ?? ""}
            required
            maxLength={128}
            onChange={(e) => onChange({ ...v, username: e.target.value })}
          />
        </Field>
      )}
      <Field
        helpDoc="notify"
        label="Delivery ID Header"
        hint="Optional. A request repeating an ID seen in the last 24 hours is refused."
      >
        <input
          value={v.deliveryHeader ?? ""}
          onChange={(e) => onChange({ ...v, deliveryHeader: e.target.value })}
        />
      </Field>
    </>
  );
}

function AddSource({
  presets,
  onClose,
  onOpen,
  onAdded,
}: {
  presets: Preset[];
  onClose: () => void;
  onOpen: (id: string, tab?: string) => void;
  onAdded: () => void;
}) {
  const [preset, setPreset] = useState<Preset | null>(null),
    [step, setStep] = useState<1 | 2>(1),
    [search, setSearch] = useState(""),
    [name, setName] = useState(""),
    [slug, setSlug] = useState(""),
    [slugEdited, setSlugEdited] = useState(false),
    [description, setDescription] = useState(""),
    [verification, setVerification] = useState<Verification>({
      method: "hmac",
    }),
    [settings, setSettings] = useState<Record<string, string>>({}),
    [ownSecret, setOwnSecret] = useState(false),
    [secret, setSecret] = useState(""),
    [taken, setTaken] = useState<string[]>([]),
    [busy, setBusy] = useState(false),
    [done, setDone] = useState<SourceSecret | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    // Addresses in use, including Trash, so a taken one is flagged early.
    Promise.all([
      api<Source[]>("/notify/sources"),
      api<Source[]>("/notify/sources?trash=true"),
    ])
      .then(([a, b]) => setTaken([...a, ...b].map((s) => s.slug)))
      .catch(() => setTaken([]));
  }, []);
  const generic = preset?.key === "generic",
    poll = preset?.mode === "poll";
  function pick(p: Preset) {
    setPreset(p);
    setVerification(p.verification);
    setSettings(initialSettings(p.settings));
  }
  const shown = presets.filter((p) =>
    (p.name + " " + p.description).toLowerCase().includes(search.toLowerCase()),
  );
  const slugTaken = taken.includes(slug);
  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (!preset) return;
    setBusy(true);
    try {
      const out = await api<SourceSecret>("/notify/sources", "POST", {
        name,
        slug: poll ? undefined : slug,
        description,
        preset: preset.key,
        verification: generic ? verification : undefined,
        secret: ownSecret && !poll ? secret : undefined,
        settings: preset.settings?.length ? settings : undefined,
      });
      setError("");
      onAdded();
      // A polled source has no address or secret to show.
      if (poll) return onOpen(out.source.id, "setup");
      setDone(out);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (done)
    return (
      <Modal title={`${done.source.name} Is Ready`} onClose={onClose} wide>
        <SecretShown out={done} />
        <div className="form-actions">
          <button onClick={onClose}>Close</button>
          <button className="primary" onClick={() => onOpen(done.source.id)}>
            Open Source
          </button>
        </div>
      </Modal>
    );
  if (step === 1 || !preset)
    return (
      <Modal title="Add Source" onClose={onClose} wide>
        <input
          type="search"
          aria-label="Search presets"
          placeholder="Search presets"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <div className="notify-picker" role="radiogroup" aria-label="Preset">
          {shown.map((p) => (
            <button
              key={p.key}
              type="button"
              role="radio"
              aria-checked={preset?.key === p.key}
              className={
                preset?.key === p.key ? "notify-preset on" : "notify-preset"
              }
              disabled={!!p.problem}
              title={p.problem}
              onClick={() => pick(p)}
              onDoubleClick={() => {
                pick(p);
                setStep(2);
              }}
            >
              <strong>
                {p.name}
                {p.plugin && (
                  <>
                    {" "}
                    <span className="kind-tag">Plugin</span>
                  </>
                )}
              </strong>
              <HelpTip as="span" doc="notify" keep={!!p.problem}>
                {p.problem || p.description}
              </HelpTip>
            </button>
          ))}
          {shown.length === 0 && (
            <p className="muted">No presets match the search.</p>
          )}
        </div>
        <div className="form-actions">
          <button onClick={onClose}>Cancel</button>
          <button
            className="primary"
            disabled={!preset}
            onClick={() => setStep(2)}
          >
            Next
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title={`Add Source · ${preset.name}`} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="notify-form">
          {preset.plugin && (
            <p>
              <span className="kind-tag">{pluginTag(preset)}</span>
            </p>
          )}
          <Field label="Name">
            <input
              value={name}
              required
              maxLength={80}
              autoFocus
              onChange={(e) => {
                setName(e.target.value);
                if (!slugEdited) setSlug(slugFrom(e.target.value));
              }}
            />
          </Field>
          {!poll && (
            <Field
              label="Address"
              keepHint
              hint={
                slugTaken
                  ? "Another source (perhaps in Trash) uses this address."
                  : "Lowercase letters, digits and hyphens. Senders post to /hooks/notify/" +
                    (slug || "…") +
                    "."
              }
            >
              <input
                value={slug}
                required
                pattern="[a-z0-9][a-z0-9\-]{1,62}"
                aria-invalid={slugTaken || undefined}
                onChange={(e) => {
                  setSlug(e.target.value);
                  setSlugEdited(true);
                }}
              />
            </Field>
          )}
          <Field label="Description">
            <input
              value={description}
              placeholder="Optional"
              maxLength={500}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
          {preset.settings && preset.settings.length > 0 && (
            <SettingFields
              settings={preset.settings}
              values={settings}
              onChange={setSettings}
              isNew
            />
          )}
          {poll ? (
            <Facts
              items={[
                ["Checks", `Every ${preset.intervalSec ?? 60} seconds`],
                [
                  "Event Types",
                  preset.eventTypes?.length
                    ? preset.eventTypes.map((t) => t.label).join(", ")
                    : undefined,
                ],
              ]}
            />
          ) : generic ? (
            <VerificationFields v={verification} onChange={setVerification} />
          ) : (
            <Facts
              items={[
                ["Verification", describeVerification(preset.verification)],
                ["Replay Guard", replayGuard(preset.verification)],
              ]}
            />
          )}
          {!poll && (
            <fieldset className="notify-choice">
              <legend>Secret</legend>
              <label className="check">
                <input
                  type="radio"
                  name="secret"
                  checked={!ownSecret}
                  onChange={() => setOwnSecret(false)}
                />
                Generate a secret
              </label>
              <label className="check">
                <input
                  type="radio"
                  name="secret"
                  checked={ownSecret}
                  onChange={() => setOwnSecret(true)}
                />
                Use one the sender already has
              </label>
            </fieldset>
          )}
          {ownSecret && !poll && (
            <Field label="Secret" hint="At least 16 characters.">
              <input
                type="password"
                autoComplete="off"
                value={secret}
                required
                minLength={16}
                onChange={(e) => setSecret(e.target.value)}
              />
            </Field>
          )}
          {!poll && (
            <p className="muted small">
              Any address may send, up to 60 requests a minute. Change the
              limits later on the Setup tab.
            </p>
          )}
        </div>
        <div className="form-actions notify-split-actions">
          <button type="button" onClick={() => setStep(1)}>
            Back
          </button>
          <span />
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || (!poll && slugTaken)}>
            Add Source
          </button>
        </div>
      </form>
    </Modal>
  );
}

// SecretShown shows a new secret, once, with the endpoint to post to.
function SecretShown({ out }: { out: SourceSecret }) {
  const [show, setShow] = useState(false);
  const path = out.source.verification.method === "path";
  const hidden = "•".repeat(24);
  return (
    <div className="notify-form">
      <p className="notify-warn" role="status">
        <Status tone="warn">
          Copy the secret now. It will not be shown again.
        </Status>
      </p>
      <Field label="Endpoint">
        <div className="notify-copy">
          <code>{path && !show ? out.source.endpoint : out.endpoint}</code>
          {path && (
            <button
              type="button"
              className="small"
              onClick={() => setShow(!show)}
            >
              {show ? "Hide" : "Show"}
            </button>
          )}
          <CopyButton text={out.endpoint} label="endpoint" />
        </div>
      </Field>
      {!path && (
        <Field label="Secret">
          <div className="notify-copy">
            <code>{show ? out.secret : hidden}</code>
            <button
              type="button"
              className="small"
              onClick={() => setShow(!show)}
            >
              {show ? "Hide" : "Show"}
            </button>
            <CopyButton text={out.secret} label="secret" />
          </div>
        </Field>
      )}
      <p className="muted small">
        {describeVerification(out.source.verification)}.
      </p>
    </div>
  );
}

// ---- source page -------------------------------------------------------------

type Draft = Pick<
  Source,
  | "name"
  | "slug"
  | "description"
  | "verification"
  | "mapping"
  | "allowCidrs"
  | "ratePerMin"
>;
const draftOf = (s: Source): Draft => ({
  name: s.name,
  slug: s.slug,
  description: s.description,
  verification: s.verification,
  mapping: s.mapping,
  allowCidrs: s.allowCidrs,
  ratePerMin: s.ratePerMin,
});

function SourcePage({
  id,
  tab,
  user,
  presets,
}: {
  id: string;
  tab: string;
  user: User;
  presets: Preset[];
}) {
  const admin = user.role === "admin";
  const [source, setSource] = useState<Source | null>(null),
    [draft, setDraft] = useState<Draft | null>(null),
    [samples, setSamples] = useState<Sample[]>([]),
    [sample, setSample] = useState<number>(0),
    [rotating, setRotating] = useState(false),
    [rotated, setRotated] = useState<SourceSecret | null>(null),
    [trashing, setTrashing] = useState(false),
    [conflict, setConflict] = useState(false),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load(reset = false) {
    try {
      const s = await api<Source>(`/notify/sources/${id}`);
      setSource(s);
      setDraft((d) => (d && !reset ? d : draftOf(s)));
      if (s.mode === "webhook") {
        const list = await api<Sample[]>(`/notify/sources/${id}/samples`);
        setSamples(list);
        setSample((cur) =>
          list.some((x) => x.id === cur) ? cur : (list[0]?.id ?? 0),
        );
      }
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load(true);
  }, [id]);
  const internal = source?.mode === "internal",
    polled = source?.mode === "poll";
  const tabs = internal
    ? [
        { id: "types", label: "Event Types" },
        { id: "events", label: "Events" },
      ]
    : polled
      ? [
          { id: "setup", label: "Setup" },
          { id: "types", label: "Event Types" },
          { id: "events", label: "Events" },
        ]
      : [
          { id: "setup", label: "Setup" },
          { id: "mapping", label: "Mapping" },
          { id: "types", label: "Event Types" },
          { id: "events", label: "Events" },
          {
            id: "rejected",
            label: "Rejected",
            badge: source ? source.rejectedCount : undefined,
          },
        ];
  const active = tabs.some((t) => t.id === tab) ? tab : tabs[0].id;
  if (!source || !draft)
    return (
      <div className="workspace-page notify-page">
        <ResourceHeader
          crumbs={[
            { label: "Sources", onClick: () => openSource("") },
            { label: "Source" },
          ]}
          title="Source"
          meta={error ? "" : "Loading…"}
        />
        <ErrorBox error={error} />
      </div>
    );
  const trashed = !!source.deletedAt;
  const editable = admin && !trashed && !internal;
  const dirty = JSON.stringify(draftOf(source)) !== JSON.stringify(draft);
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    setNotice("");
    try {
      await fn();
      setError("");
    } catch (e) {
      const m = message(e);
      setError(m);
      if (/changed since you opened it/.test(m)) setConflict(true);
    } finally {
      setBusy(false);
    }
  }
  const put = (
    body: Draft & { enabled: boolean; settings?: Record<string, string> },
  ) =>
    api<Source>(`/notify/sources/${source.id}`, "PUT", {
      ...body,
      version: source.version,
    });
  const save = () =>
    act(async () => {
      const s = await put({ ...draft, enabled: source.enabled });
      setSource(s);
      setDraft(draftOf(s));
      setConflict(false);
      setNotice("Changes saved.");
    });
  const pause = () =>
    act(async () => {
      const s = await put({ ...draftOf(source), enabled: !source.enabled });
      setSource(s);
      setNotice(
        s.enabled ? `${s.name} is receiving again.` : `${s.name} is paused.`,
      );
    });
  const test = () =>
    act(async () => {
      const r = await api<{ status: string; eventId: number; error: string }>(
        `/notify/sources/${source.id}/test`,
        "POST",
        { sampleId: sample },
      );
      setNotice(
        r.error
          ? `Test failed: ${r.error}`
          : r.status === "accepted"
            ? `Test sent: recorded as event ${r.eventId}.`
            : `Test sent: ${r.status}.`,
      );
      await load();
    });
  const preset = presetOf(source, presets);
  const saveSettings = async (settings: Record<string, string>) => {
    let ok = false;
    await act(async () => {
      const s = await put({
        ...draftOf(source),
        enabled: source.enabled,
        settings,
      });
      setSource(s);
      setDraft(draftOf(s));
      setNotice("Settings saved.");
      ok = true;
    });
    return ok;
  };
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        crumbs={[
          { label: "Sources", onClick: () => openSource("") },
          { label: source.name },
        ]}
        title={source.name}
        meta={
          <>
            {source.kind.startsWith("plugin:") && (
              <>
                <KindTags s={source} presets={presets} />
                {" · "}
                {polled ? pollWords(preset) : "Webhook"}
                {" · "}
              </>
            )}
            <StateText s={source} /> · {source.events24h}{" "}
            {source.events24h === 1 ? "event" : "events"} in 24 h
          </>
        }
        actions={
          admin &&
          !internal &&
          (trashed ? (
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/notify/sources/${source.id}/restore`, "POST");
                  await load(true);
                  setNotice(`${source.name} is restored.`);
                })
              }
            >
              Restore
            </button>
          ) : (
            <>
              {!polled && (
                <Button
                  busyLabel="Sending…"
                  disabled={busy || samples.length === 0}
                  title={
                    samples.length === 0
                      ? "Send a request to the endpoint first"
                      : "Send the selected sample through the source"
                  }
                  onClick={() => test()}
                >
                  Send Test
                </Button>
              )}
              <button disabled={busy || dirty} onClick={() => void pause()}>
                {source.enabled ? "Pause" : "Resume"}
              </button>
              <button disabled={busy} onClick={() => setTrashing(true)}>
                Move to Trash
              </button>
              {!polled && (active === "setup" || active === "mapping") && (
                <button
                  className="primary"
                  disabled={busy || !dirty}
                  onClick={() => void save()}
                >
                  {active === "mapping" ? "Save Mapping" : "Save Changes"}
                </button>
              )}
            </>
          ))
        }
      />
      <ErrorBox error={error} />
      {conflict && (
        <p>
          <button
            onClick={() => {
              setConflict(false);
              void load(true);
            }}
          >
            Reload
          </button>
        </p>
      )}
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {trashed && (
        <p className="notify-warn">
          <Status tone="unknown">
            In Trash. Its endpoint refuses requests; its events are kept.
          </Status>
        </p>
      )}
      <Tabs
        label="Source"
        tabs={tabs}
        active={active}
        onChange={(t) => openSource(source.id, t)}
      >
        {active === "setup" && polled && (
          <PollSetupTab
            source={source}
            preset={preset}
            editable={editable && !source.pluginMissing}
            busy={busy}
            onSave={saveSettings}
          />
        )}
        {active === "setup" && !polled && (
          <SetupTab
            source={source}
            draft={draft}
            setDraft={setDraft}
            editable={editable}
            generic={preset?.key === "generic"}
            preset={preset}
            onRotate={() => setRotating(true)}
          />
        )}
        {active === "mapping" && (
          <MappingTab
            source={source}
            draft={draft}
            setDraft={setDraft}
            editable={editable}
            preset={preset}
            samples={samples}
            sample={sample}
            setSample={setSample}
          />
        )}
        {active === "types" && <TypesTab source={source} />}
        {active === "events" && <EventsTab source={source} />}
        {active === "rejected" && <RejectedTab source={source} />}
      </Tabs>
      {rotating && (
        <Modal
          closeOnBackdrop={false}
          title={rotated ? "New Secret" : "Rotate Secret?"}
          onClose={() => {
            setRotating(false);
            setRotated(null);
          }}
          wide={!!rotated}
        >
          {rotated ? (
            <>
              <SecretShown out={rotated} />
              <div className="form-actions">
                <button
                  className="primary"
                  onClick={() => {
                    setRotating(false);
                    setRotated(null);
                  }}
                >
                  Done
                </button>
              </div>
            </>
          ) : (
            <>
              <p>
                A new secret is made and shown once. The current one keeps
                working for 24 hours, so the sender can be updated without
                losing events.
              </p>
              <p className="muted small">
                Rotating again within those 24 hours ends the old secret at
                once.
              </p>
              <div className="form-actions">
                <button onClick={() => setRotating(false)}>Cancel</button>
                <button
                  className="primary"
                  disabled={busy}
                  onClick={() =>
                    void act(async () => {
                      const out = await api<SourceSecret>(
                        `/notify/sources/${source.id}/rotate-secret`,
                        "POST",
                      );
                      setRotated(out);
                      setSource(out.source);
                    })
                  }
                >
                  Rotate Secret
                </button>
              </div>
            </>
          )}
        </Modal>
      )}
      {trashing && (
        <Modal title="Move to Trash?" onClose={() => setTrashing(false)}>
          <p>
            <strong>{source.name}</strong> stops accepting requests. Its events
            are kept, and Restore in the Sources list's Trash brings it back.
          </p>
          <div className="form-actions">
            <button onClick={() => setTrashing(false)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/notify/sources/${source.id}`, "DELETE");
                  setTrashing(false);
                  openSource("");
                })
              }
            >
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function SetupTab({
  source,
  draft,
  setDraft,
  editable,
  generic,
  preset,
  onRotate,
}: {
  source: Source;
  draft: Draft;
  setDraft: (d: Draft) => void;
  editable: boolean;
  generic: boolean;
  preset?: Preset;
  onRotate: () => void;
}) {
  const [cidrs, setCidrs] = useState(draft.allowCidrs.join("\n"));
  return (
    <div className="notify-stack">
      <div className="notify-two">
        <Panel title="Endpoint and Verification">
          <div className="notify-form">
            <Field label="Endpoint">
              <div className="notify-copy">
                <code>{source.endpoint}</code>
                <CopyButton text={source.endpoint} label="endpoint" />
              </div>
            </Field>
            {editable && generic ? (
              <VerificationFields
                v={draft.verification}
                onChange={(verification) =>
                  setDraft({ ...draft, verification })
                }
              />
            ) : (
              <Facts
                items={[
                  ["Verification", describeVerification(source.verification)],
                  ["Replay Guard", replayGuard(source.verification)],
                ]}
              />
            )}
            {!generic && preset && (
              <p className="muted small">Set by the {preset.name} preset.</p>
            )}
            <div className="field">
              <span className="notify-label">Secret</span>
              <div className="notify-copy">
                <span>{source.hasSecret ? "Set" : "Not set"}</span>
                {editable && (
                  <button type="button" className="small" onClick={onRotate}>
                    Rotate Secret
                  </button>
                )}
              </div>
              {source.previousSecretUntil && (
                <small>
                  The previous secret is accepted until{" "}
                  {formatDateTime(source.previousSecretUntil)}.
                </small>
              )}
            </div>
          </div>
        </Panel>
        <Panel title="Setup Guide">
          {preset?.setup ? (
            <div className="notify-markdown">
              <Markdown source={preset.setup} />
            </div>
          ) : preset?.guide?.length ? (
            <ol className="notify-guide">
              {preset.guide.map((g) => (
                <li key={g}>{g}</li>
              ))}
            </ol>
          ) : (
            <p className="muted">
              Point the sender at the endpoint, with the verification above.
            </p>
          )}
          {preset?.payload && (
            <pre className="notify-code" aria-label="What the sender posts">
              {preset.payload}
            </pre>
          )}
        </Panel>
      </div>
      <Panel title="Limits">
        <div className="notify-two">
          <Field
            label="Allowed Addresses"
            keepHint
            hint="Addresses or CIDR ranges, one per line. Empty allows any."
          >
            <textarea
              rows={3}
              className="mono"
              value={cidrs}
              disabled={!editable}
              onChange={(e) => {
                setCidrs(e.target.value);
                setDraft({
                  ...draft,
                  allowCidrs: e.target.value
                    .split(/\s+/)
                    .map((s) => s.trim())
                    .filter(Boolean),
                });
              }}
            />
          </Field>
          <Field
            label="Rate Limit"
            keepHint
            hint="Requests a minute. More are refused with 429."
          >
            <input
              type="number"
              min={1}
              max={6000}
              value={draft.ratePerMin}
              disabled={!editable}
              onChange={(e) =>
                setDraft({ ...draft, ratePerMin: Number(e.target.value) })
              }
            />
          </Field>
        </div>
      </Panel>
    </div>
  );
}

const mainFields: [keyof Mapping, string][] = [
  ["type", "Event Type"],
  ["title", "Title"],
  ["severity", "Severity"],
  ["dedupKey", "Deduplication Key"],
  ["dropWhen", "Drop When"],
];
const moreFields: [keyof Mapping, string][] = [
  ["body", "Body"],
  ["link", "Link"],
  ["subjectKind", "Subject Kind"],
  ["subjectId", "Subject ID"],
  ["subjectName", "Subject Name"],
  ["resolveWhen", "Resolve When"],
  ["fieldsFrom", "Fields From"],
];

// outcome is what a mapping setting gave in the preview.
function outcome(key: keyof Mapping, p: MapPreview | null): ReactNode {
  if (!p) return null;
  if (key === "dropWhen") return p.dropped ? "Dropped" : "Not dropped";
  if (key === "resolveWhen")
    return p.event ? (p.event.resolve ? "Resolves" : "Does not resolve") : null;
  const e = p.event;
  if (!e) return null;
  const v: Partial<Record<keyof Mapping, string>> = {
    type: e.type,
    title: e.title,
    body: e.body,
    severity: e.severity
      ? e.severity[0].toUpperCase() + e.severity.slice(1)
      : "",
    link: e.link,
    dedupKey: e.dedupKey,
    subjectKind: e.subject.kind,
    subjectId: e.subject.id,
    subjectName: e.subject.name,
  };
  return v[key] ? "→ " + v[key] : null;
}

function MappingTab({
  source,
  draft,
  setDraft,
  editable,
  preset,
  samples,
  sample,
  setSample,
}: {
  source: Source;
  draft: Draft;
  setDraft: (d: Draft) => void;
  editable: boolean;
  preset?: Preset;
  samples: Sample[];
  sample: number;
  setSample: (id: number) => void;
}) {
  const [more, setMore] = useState(false),
    [pasting, setPasting] = useState(false),
    [pasted, setPasted] = useState(""),
    [preview, setPreview] = useState<MapPreview | null>(null),
    [previewError, setPreviewError] = useState("");
  const m = draft.mapping;
  const set = (key: keyof Mapping, value: string) =>
    setDraft({ ...draft, mapping: { ...m, [key]: value } });
  const current = samples.find((s) => s.id === sample);
  const seq = useRef(0);
  // The preview follows every edit, a moment after typing stops.
  useEffect(() => {
    if (!editable) return;
    let body: unknown = undefined;
    if (pasting) {
      if (!pasted.trim()) return setPreview(null);
      try {
        body = JSON.parse(pasted);
      } catch {
        setPreview(null);
        return setPreviewError("The pasted sample is not JSON.");
      }
    } else if (!sample) return setPreview(null);
    const n = ++seq.current;
    const timer = setTimeout(() => {
      api<MapPreview>(`/notify/sources/${source.id}/map-preview`, "POST", {
        sampleId: pasting ? 0 : sample,
        body,
        mapping: m,
      })
        .then((p) => {
          if (n !== seq.current) return;
          setPreview(p);
          setPreviewError("");
        })
        .catch((e) => n === seq.current && setPreviewError(message(e)));
    }, 400);
    return () => clearTimeout(timer);
  }, [JSON.stringify(m), sample, pasting, pasted, editable]);
  const fieldNames = Object.keys(
    preview?.event?.fields ?? m.fields ?? {},
  ).sort();
  const fieldList = Object.entries(m.fields ?? {});
  const setFields = (list: [string, string][]) =>
    setDraft({
      ...draft,
      mapping: { ...m, fields: Object.fromEntries(list) },
    });
  const input = (key: keyof Mapping, label: string) => (
    <Field key={key} label={label}>
      <div className="notify-mapfield">
        <input
          className="mono"
          value={(m[key] as string | undefined) ?? ""}
          disabled={!editable}
          required={key === "type"}
          onChange={(e) => set(key, e.target.value)}
        />
        <small>{outcome(key, preview)}</small>
      </div>
    </Field>
  );
  return (
    <div className="notify-stack">
      <div className="notify-two">
        <Panel
          title="Sample"
          action={
            <div className="button-row">
              {samples.length > 0 && !pasting && (
                <select
                  aria-label="Sample"
                  value={sample}
                  onChange={(e) => setSample(Number(e.target.value))}
                >
                  {samples.map((s) => (
                    <option key={s.id} value={s.id}>
                      {formatDateTime(s.receivedAt)}
                    </option>
                  ))}
                </select>
              )}
              {editable && (
                <button
                  type="button"
                  className="small"
                  onClick={() => setPasting(!pasting)}
                >
                  {pasting ? "Use Captured Samples" : "Paste a Sample"}
                </button>
              )}
            </div>
          }
        >
          {pasting ? (
            <Field label="Sample Payload" hint="JSON, as the sender posts it.">
              <textarea
                className="mono"
                rows={14}
                value={pasted}
                onChange={(e) => setPasted(e.target.value)}
              />
            </Field>
          ) : current ? (
            <pre className="notify-code">
              {JSON.stringify(current.body, null, 2)}
            </pre>
          ) : (
            <p className="muted">
              No samples yet. Send a request to the endpoint
              {editable ? ", or paste a sample payload" : ""}.
            </p>
          )}
          <HelpTip doc="notify" className="muted small">
            Samples are redacted before they are kept, and only the last 5 are
            kept.
          </HelpTip>
        </Panel>
        <Panel
          title="Becomes"
          meta={
            !editable ? undefined : previewError ? (
              <Status tone="bad">Error</Status>
            ) : preview?.error ? (
              <Status tone="bad">Error</Status>
            ) : preview?.dropped ? (
              <Status tone="neutral">Dropped</Status>
            ) : preview?.event ? (
              <Status tone="good">Valid</Status>
            ) : undefined
          }
        >
          <ErrorBox error={previewError || preview?.error || ""} />
          <div className="notify-form">
            {mainFields.map(([k, label]) => input(k, label))}
            <button
              type="button"
              className="small notify-more"
              aria-expanded={more}
              onClick={() => setMore(!more)}
            >
              {more ? "Fewer Settings" : "More Settings"}
            </button>
            {more && (
              <>
                {moreFields.map(([k, label]) => input(k, label))}
                <fieldset className="notify-choice">
                  <legend>Fields</legend>
                  {fieldList.map(([k, v], i) => (
                    <div key={i} className="notify-fieldrow">
                      <input
                        aria-label="Field name"
                        className="mono"
                        value={k}
                        disabled={!editable}
                        onChange={(e) => {
                          const next = [...fieldList];
                          next[i] = [e.target.value, v];
                          setFields(next);
                        }}
                      />
                      <input
                        aria-label={`Template for ${k || "field"}`}
                        className="mono"
                        value={v}
                        disabled={!editable}
                        onChange={(e) => {
                          const next = [...fieldList];
                          next[i] = [k, e.target.value];
                          setFields(next);
                        }}
                      />
                      {editable && (
                        <button
                          type="button"
                          className="small"
                          onClick={() =>
                            setFields(fieldList.filter((_, j) => j !== i))
                          }
                        >
                          Remove
                        </button>
                      )}
                    </div>
                  ))}
                  {editable && fieldList.length < 30 && (
                    <button
                      type="button"
                      className="small"
                      onClick={() =>
                        setFields([
                          ...fieldList,
                          [`field${fieldList.length + 1}`, ""],
                        ])
                      }
                    >
                      Add Field
                    </button>
                  )}
                </fieldset>
              </>
            )}
          </div>
        </Panel>
      </div>
      <Panel title="Facts">
        <Facts
          className="notify-facts"
          items={[
            ["Preset", preset?.name ?? source.kind],
            ["Endpoint", <code key="e">{source.endpoint}</code>],
            ["Verification", describeVerification(source.verification)],
            ["Replay Guard", replayGuard(source.verification)],
            ["Secret", source.hasSecret ? "Set" : "Not set"],
            [
              "Fields",
              fieldNames.length ? (
                <span className="chips">
                  {fieldNames.map((f) => (
                    <span key={f} className="kind-tag mono">
                      {f}
                    </span>
                  ))}
                </span>
              ) : (
                "None"
              ),
            ],
          ]}
        />
      </Panel>
    </div>
  );
}

function useList<T>(path: string) {
  const [list, setList] = useState<T[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    api<T[]>(path)
      .then((l) => live && (setList(l), setError("")))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [path]);
  return { list, error };
}

const word = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s);

function TypesTab({ source }: { source: Source }) {
  const { list, error } = useList<EventType>("/notify/event-types");
  const mine = (list ?? []).filter((t) => t.sourceId === source.id);
  return (
    <Panel title="Event Types" flush>
      <ErrorBox error={error} />
      {!list ? (
        <LoadingPlaceholder label="Loading…" inset />
      ) : mine.length === 0 ? (
        <p className="notify-pad">
          No event types yet. They are learned from the events the source sends.
        </p>
      ) : (
        <TableWrap>
          <table className="notify-table" aria-label="Event types">
            <thead>
              <tr>
                <th>Type</th>
                <th>Default Level</th>
                <th>State</th>
              </tr>
            </thead>
            <tbody>
              {mine.map((t) => (
                <tr key={t.key}>
                  <td className="mono">{t.key}</td>
                  <td>{word(t.defaultSeverity)}</td>
                  <td>
                    {t.confirmed ? (
                      <Status tone="good">Confirmed</Status>
                    ) : (
                      <Status tone="neutral">New</Status>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function EventsTab({ source }: { source: Source }) {
  const [page, setPage] = useState<{ events: NotifyEvent[] } | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ events: NotifyEvent[] }>(
      `/notify/events?source=${encodeURIComponent(source.id)}&limit=50`,
    )
      .then(setPage)
      .catch((e) => setError(message(e)));
  }, [source.id]);
  return (
    <Panel title="Latest Events" flush>
      <ErrorBox error={error} />
      {!page ? (
        !error && (
          <LoadingPlaceholder
            label="Loading events…"
            headers={["When", "Level", "Title", "Type"]}
            rows={3}
            inset
          />
        )
      ) : page.events.length === 0 ? (
        <p className="notify-pad">No events from this source yet.</p>
      ) : (
        <TableWrap>
          <table className="notify-table" aria-label="Latest events">
            <thead>
              <tr>
                <th>When</th>
                <th>Level</th>
                <th>Title</th>
                <th>Type</th>
              </tr>
            </thead>
            <tbody>
              {page.events.map((e) => (
                <tr key={e.id}>
                  <td className="muted">
                    <Ago at={e.receivedAt} />
                  </td>
                  <td>{eventStatus(e)}</td>
                  <td>{e.title}</td>
                  <td className="mono">{e.type}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function RejectedTab({ source }: { source: Source }) {
  const { list, error } = useList<Reject>(
    `/notify/sources/${source.id}/rejects`,
  );
  return (
    <Panel title="Rejected Requests" meta="Last 50 kept" flush>
      <ErrorBox error={error} />
      {!list ? (
        <LoadingPlaceholder label="Loading…" inset />
      ) : list.length === 0 ? (
        <Empty title="Nothing Refused">No requests have been refused.</Empty>
      ) : (
        <TableWrap>
          <table className="notify-table" aria-label="Rejected requests">
            <thead>
              <tr>
                <th>When</th>
                <th>Reason</th>
                <th>From</th>
              </tr>
            </thead>
            <tbody>
              {list.map((r, i) => (
                <tr key={i}>
                  <td className="muted">{formatDateTime(r.at)}</td>
                  <td>
                    <Status tone="warn">{word(r.reason)}</Status>
                  </td>
                  <td className="mono">{r.address}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}
