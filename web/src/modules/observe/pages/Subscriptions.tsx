// Subscriptions (Observe › Ingestion › Pull Sources): listening to MQTT,
// Kafka and NATS brokers and keeping their messages as metrics or logs,
// with a preview of what real messages become (broker.ts).
import { useEffect, useRef, useState } from "react";
import { Plus, Radio, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { currentEdition, serves } from "../../../lib/edition";
import { confirmAction } from "../../../components/ConfirmDialog";
import { HelpTip } from "../../../components/HelpTip";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { Ago, Panel, Status } from "../../../components/workspace";
import { fromPairs } from "./api";
import {
  LiveForm,
  Pairs,
  splitList,
  StoredSecret,
  useLiveForm,
  useLoad,
} from "./common";
import {
  brokerChoice,
  kept,
  kindLabel,
  kinds,
  newSubscription,
  rowText,
  topicExample,
  topicLabels,
  topicWords,
  type Broker,
  type Heard,
  type Kind,
  type Mapping,
  type MetricMap,
  type Subscription,
} from "./broker";

const states = {
  off: ["neutral", "Off"],
  connecting: ["unknown", "Connecting"],
  connected: ["good", "Connected"],
  retrying: ["warn", "Connecting Again"],
} as const;

function State({ s }: { s: Subscription["status"] }) {
  const [tone, word] = states[s.state] ?? states.connecting;
  return (
    <>
      <Status tone={tone}>{word}</Status>
      {s.error && (
        <span className="ox-detail">
          {s.error}
          {s.nextTry && (
            <>
              {". Next try "}
              <Ago at={s.nextTry} />
            </>
          )}
        </span>
      )}
      {s.rejected > 0 && (
        <details className="ox-detail">
          <summary>{s.rejected.toLocaleString()} not kept</summary>
          <ul className="ox-list">
            {(s.recent ?? []).map((r, i) => (
              <li key={i}>
                {r.reason} {r.text && <code>{r.text}</code>}
              </li>
            ))}
          </ul>
        </details>
      )}
      {s.dropped > 0 && (
        <span className="ox-detail">
          {s.dropped.toLocaleString()} missed: they came faster than they could
          be stored
        </span>
      )}
    </>
  );
}

export function Subscriptions({
  environments,
}: {
  environments: Environment[];
}) {
  const list = useLoad(
    () => api<Subscription[]>("/observe/subscriptions"),
    [],
    { keys: ["api:/observe/subscriptions"] },
  );
  const [editing, setEditing] = useState<Subscription | "new" | null>(null);
  const [error, setError] = useState("");
  const remove = async (s: Subscription) => {
    if (
      !(await confirmAction({
        title: `Delete Subscription “${s.name}”?`,
        body: "Its messages are no longer kept. What it stored stays until it ages out.",
        confirmLabel: "Delete Subscription",
        danger: true,
      }))
    )
      return;
    api(`/observe/subscriptions/${s.id}`, "DELETE")
      .then(() => list.reload())
      .catch((e) => setError(message(e)));
  };
  return (
    <Panel
      title="Subscriptions"
      detail="Listen to a message broker and keep its messages as metrics or logs."
      action={
        <button type="button" onClick={() => setEditing("new")}>
          <Plus size={16} aria-hidden="true" /> New Subscription
        </button>
      }
      flush
    >
      <ErrorBox error={error || list.error} />
      {list.data && list.data.length === 0 && (
        <p className="panel-note">
          No subscriptions.{" "}
          <HelpTip as="span" doc="observe">
            A subscription listens to MQTT, Kafka or NATS for as long as it is
            on.
          </HelpTip>
        </p>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Subscriptions"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Subscription</th>
                <th scope="col">Broker</th>
                <th scope="col">Kept As</th>
                <th scope="col">State</th>
                <th scope="col">Messages</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((s) => (
                <tr key={s.id}>
                  <th scope="row">
                    {s.name}
                    <span className="ox-detail ox-mono">
                      {s.topics.join(", ")}
                    </span>
                  </th>
                  <td>
                    {s.broker.connectionName || s.broker.addresses}
                    <span className="ox-detail">{kindLabel(s.kind)}</span>
                  </td>
                  <td>
                    {s.config.mapping.signal === "logs" ? "Logs" : "Metrics"}
                  </td>
                  <td>
                    <State s={s.status} />
                  </td>
                  <td>
                    {s.status.perMinute.toLocaleString()} a minute
                    <span className="ox-detail">
                      {s.status.lastMessage ? (
                        <Ago at={s.status.lastMessage} prefix="Last " />
                      ) : (
                        "None yet"
                      )}
                    </span>
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        type="button"
                        aria-label={`Edit ${s.name}`}
                        onClick={() => setEditing(s)}
                      >
                        Edit
                      </button>
                      <button
                        type="button"
                        aria-label={`Delete ${s.name}`}
                        onClick={() => void remove(s)}
                      >
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <SubscriptionForm
          sub={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : list.data?.find((x) => x.id === editing.id)
          }
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void list.reload();
          }}
        />
      )}
    </Panel>
  );
}

type Connection = {
  id: string;
  name: string;
  type: string;
  workspaceId: string;
  workspace: string;
};

// connections are the Kafka and MQTT Connections in every workspace the
// person is in.
async function connections(): Promise<Connection[]> {
  if (!serves(currentEdition(), "connresources")) return [];
  const spaces = await api<{ id: string; name: string }[]>("/workspaces");
  const lists = await Promise.all(
    spaces.map((w) =>
      api<{ id: string; name: string; type: string }[]>(
        `/connection-resources?workspaceId=${encodeURIComponent(w.id)}`,
      )
        .then((l) =>
          l
            .filter((c) => c.type === "kafka" || c.type === "mqtt")
            .map((c) => ({
              id: c.id,
              name: c.name,
              type: c.type,
              workspaceId: w.id,
              workspace: spaces.length > 1 ? w.name : "",
            })),
        )
        .catch(() => []),
    ),
  );
  return lists.flat();
}

const formOf = (s: Subscription) => ({
  s: {
    ...s,
    config: {
      ...s.config,
      mapping: {
        ...s.config.mapping,
        metrics: s.config.mapping.metrics ?? [{ name: "", value: "" }],
        body: s.config.mapping.body ?? "$",
      },
    },
  } as Subscription,
  topics: s.topics.join(", "),
  relabel: s.relabel.length ? JSON.stringify(s.relabel, null, 2) : "",
  password: undefined as string | undefined,
  token: undefined as string | undefined,
});

function SubscriptionForm({
  sub,
  latest,
  environments,
  onClose,
  onSaved,
}: {
  sub: Subscription | null;
  latest: Subscription | null | undefined;
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState(() => formOf(sub ?? newSubscription()));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const saved = useLoad(connections);
  const live = useLiveForm(latest, {
    values: f,
    init: formOf,
    apply: setF,
    version: (x) => x.version,
  });
  const { s } = f;
  const set = (x: Partial<Subscription>) => setF({ ...f, s: { ...s, ...x } });
  const setBroker = (b: Partial<Broker>) =>
    set({ broker: { ...s.broker, ...b } });
  const setConfig = (c: Partial<Subscription["config"]>) =>
    set({ config: { ...s.config, ...c } });
  const mapping = s.config.mapping;
  const setMapping = (m: Partial<Mapping>) =>
    setConfig({ mapping: { ...mapping, ...m } });
  const topics = splitList(f.topics);
  const own = !s.broker.connectionId;
  const choose = (v: string) => {
    if (v.startsWith("own:"))
      setF({
        ...f,
        password: undefined,
        token: undefined,
        s: { ...s, kind: v.slice(4) as Kind, broker: {} },
      });
    else {
      const c = saved.data?.find((x) => `${x.workspaceId}/${x.id}` === v);
      if (c)
        set({
          kind: c.type as Kind,
          broker: {
            workspaceId: c.workspaceId,
            connectionId: c.id,
            connectionName: c.name,
          },
        });
    }
  };
  // body is the subscription to save or preview, or null when its
  // relabelling cannot be read.
  const body = () => {
    let relabel: unknown;
    try {
      relabel = f.relabel.trim() ? JSON.parse(f.relabel) : [];
    } catch {
      relabel = null;
    }
    if (!Array.isArray(relabel)) {
      setError("Relabelling must be a JSON list of rules.");
      return null;
    }
    setError("");
    return {
      name: s.name,
      kind: s.kind,
      broker: s.broker,
      password: f.password,
      token: f.token,
      topics,
      config: { ...s.config, mapping: kept(mapping) },
      relabel,
      environmentId: s.environmentId,
      enabled: s.enabled,
      version: live.base?.version ?? s.version,
    };
  };
  const save = () => {
    const b = body();
    if (!b) return;
    setBusy(true);
    (sub
      ? api(`/observe/subscriptions/${sub.id}`, "PUT", b)
      : api("/observe/subscriptions", "POST", b)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const words = topicWords[s.kind];
  const names = topicLabels(topics);
  return (
    <Modal
      title={sub ? `Edit ${sub.name}` : "New Subscription"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <div className="ox-grid">
          <Field label="Name">
            <input
              value={s.name}
              onChange={(e) => set({ name: e.target.value })}
              maxLength={80}
              required
            />
          </Field>
          <Field label="Broker">
            <select
              value={brokerChoice(s.kind, s.broker)}
              onChange={(e) => choose(e.target.value)}
            >
              {(!!saved.data?.length || !own) && (
                <optgroup label="Connections">
                  {!own &&
                    !saved.data?.some(
                      (c) => c.id === s.broker.connectionId,
                    ) && (
                      <option value={brokerChoice(s.kind, s.broker)}>
                        {s.broker.connectionName} ({kindLabel(s.kind)})
                      </option>
                    )}
                  {(saved.data ?? []).map((c) => (
                    <option key={c.id} value={`${c.workspaceId}/${c.id}`}>
                      {c.name} ({kindLabel(c.type)}
                      {c.workspace ? `, ${c.workspace}` : ""})
                    </option>
                  ))}
                </optgroup>
              )}
              <optgroup label="Enter an Address">
                {kinds.map(([k, label]) => (
                  <option key={k} value={`own:${k}`}>
                    {label}
                  </option>
                ))}
              </optgroup>
            </select>
          </Field>
        </div>
        {own && (
          <BrokerFields
            kind={s.kind}
            broker={s.broker}
            stored={sub?.kind === s.kind ? s.auth : {}}
            password={f.password}
            token={f.token}
            onBroker={setBroker}
            onPassword={(password) => setF({ ...f, password })}
            onToken={(token) => setF({ ...f, token })}
          />
        )}
        <Field
          label={words.label}
          hint={
            words.hint +
            (names.length ? ` Labels here: ${names.join(", ")}.` : "")
          }
          keepHint
        >
          <input
            className="ox-mono"
            value={f.topics}
            placeholder={topicExample[s.kind]}
            onChange={(e) => setF({ ...f, topics: e.target.value })}
            required
          />
        </Field>
        <fieldset className="ox-checks ox-choice">
          <legend>Keep Messages As</legend>
          {(
            [
              ["metrics", "Metrics", "Numbers to chart and alert on"],
              ["logs", "Logs", "Each message is a log line"],
            ] as const
          ).map(([v, label, detail]) => (
            <label key={v}>
              <input
                type="radio"
                name="keep-as"
                checked={mapping.signal === v}
                onChange={() => setMapping({ signal: v })}
              />
              <span>
                {label}
                <small>{detail}</small>
              </span>
            </label>
          ))}
        </fieldset>
        {mapping.signal === "metrics" ? (
          <Values
            metrics={mapping.metrics ?? []}
            onChange={(metrics) => setMapping({ metrics })}
          />
        ) : (
          <LogLine mapping={mapping} onChange={setMapping} />
        )}
        <Preview
          body={body}
          id={sub?.id ?? ""}
          ready={topics.length > 0 && (!own || !!s.broker.addresses)}
          onError={setError}
          // What is heard is mapped again when these change.
          signature={JSON.stringify([kept(mapping), f.relabel, topics])}
          source={brokerChoice(s.kind, s.broker) + (s.broker.addresses ?? "")}
        />
        <details>
          <summary>Labels, Time and Limits</summary>
          <Pairs
            label="Labels From the Message"
            placeholder={["label", "field"]}
            value={Object.entries(mapping.labels ?? {})}
            onChange={(v) => setMapping({ labels: fromPairs(v) })}
          />
          <div className="ox-grid">
            <Field
              label="Time Field"
              hint="Empty uses the time the message came."
            >
              <input
                className="ox-mono"
                value={mapping.time ?? ""}
                onChange={(e) => setMapping({ time: e.target.value })}
              />
            </Field>
            <Field
              label="Label Data With Server"
              hint="Only people who may read this Server see the data."
            >
              <select
                value={s.environmentId}
                onChange={(e) => set({ environmentId: e.target.value })}
              >
                <option value="">None (instance level, administrators)</option>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Most Messages per Second (0 for no limit)">
              <input
                type="number"
                min={0}
                max={100000}
                value={s.config.maxPerSecond ?? 0}
                onChange={(e) =>
                  setConfig({ maxPerSecond: Number(e.target.value) })
                }
              />
            </Field>
            {s.kind === "kafka" && (
              <Field
                label="Consumer Group"
                hint="Empty uses one of this subscription's own."
              >
                <input
                  className="ox-mono"
                  value={s.config.group ?? ""}
                  onChange={(e) => setConfig({ group: e.target.value })}
                />
              </Field>
            )}
          </div>
          {s.kind === "kafka" && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!s.config.fromStart}
                onChange={(e) => setConfig({ fromStart: e.target.checked })}
              />
              Start at the oldest message the broker still has
            </label>
          )}
          <Field
            label="Relabelling Rules (JSON)"
            hint='Prometheus relabel rules, such as [{"source_labels":["site"],"regex":"test","action":"drop"}].'
          >
            <textarea
              rows={3}
              className="ox-mono"
              value={f.relabel}
              spellCheck={false}
              onChange={(e) => setF({ ...f, relabel: e.target.value })}
            />
          </Field>
        </details>
        <label className="check">
          <input
            type="checkbox"
            checked={s.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          On
        </label>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {sub ? "Save Subscription" : "Add Subscription"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function BrokerFields({
  kind,
  broker,
  stored,
  password,
  token,
  onBroker,
  onPassword,
  onToken,
}: {
  kind: Kind;
  broker: Broker;
  stored: Record<string, boolean>;
  password: string | undefined;
  token: string | undefined;
  onBroker: (b: Partial<Broker>) => void;
  onPassword: (v: string | undefined) => void;
  onToken: (v: string | undefined) => void;
}) {
  const port = { mqtt: 1883, kafka: 9092, nats: 4222 }[kind];
  const signIn = kind !== "kafka" || (broker.sasl ?? "none") !== "none";
  return (
    <fieldset className="ox-mapping">
      <legend>{kindLabel(kind)} Broker</legend>
      <div className="ox-grid">
        <Field
          label={kind === "mqtt" ? "Address" : "Addresses"}
          hint={
            `Port ${port} unless you add one, such as broker.example.com:${port}.` +
            (kind === "mqtt" ? "" : " Separate several with commas.")
          }
        >
          <input
            className="ox-mono"
            value={broker.addresses ?? ""}
            onChange={(e) => onBroker({ addresses: e.target.value })}
            required
          />
        </Field>
        {kind === "kafka" && (
          <Field label="Sign-In">
            <select
              value={broker.sasl || "none"}
              onChange={(e) => onBroker({ sasl: e.target.value })}
            >
              <option value="none">None</option>
              <option value="plain">Password (PLAIN)</option>
              <option value="scram-sha-256">Password (SCRAM-SHA-256)</option>
              <option value="scram-sha-512">Password (SCRAM-SHA-512)</option>
            </select>
          </Field>
        )}
        {signIn && (
          <>
            <Field label="User">
              <input
                value={broker.user ?? ""}
                autoComplete="off"
                onChange={(e) => onBroker({ user: e.target.value })}
              />
            </Field>
            <StoredSecret
              label="Password"
              stored={!!stored.password}
              value={password}
              onChange={onPassword}
            />
          </>
        )}
        {kind === "nats" && (
          <StoredSecret
            label="Token"
            stored={!!stored.token}
            value={token}
            onChange={onToken}
          />
        )}
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={!!broker.tls}
          onChange={(e) => onBroker({ tls: e.target.checked })}
        />
        Connect over TLS, checking the broker's certificate
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={!!broker.allowPrivate}
          onChange={(e) => onBroker({ allowPrivate: e.target.checked })}
        />
        Allow private network addresses (needed for a broker on your own
        network)
      </label>
    </fieldset>
  );
}

function Values({
  metrics,
  onChange,
}: {
  metrics: MetricMap[];
  onChange: (m: MetricMap[]) => void;
}) {
  const setRow = (i: number, m: Partial<MetricMap>) =>
    onChange(metrics.map((x, j) => (j === i ? { ...x, ...m } : x)));
  return (
    <fieldset className="ox-mapping">
      <legend>Values to Keep</legend>
      <HelpTip as="p" doc="observe" keep className="ox-detail">
        A field such as temp, or readings.temp inside another. Leave it empty
        when the message is only a number.
      </HelpTip>
      {metrics.map((m, i) => (
        <div className="ox-value" key={i}>
          <Field label="Field in the Message">
            <input
              className="ox-mono"
              value={m.value === "$" ? "" : m.value}
              placeholder="temp"
              onChange={(e) => setRow(i, { value: e.target.value })}
            />
          </Field>
          <Field label="Metric Name">
            <input
              className="ox-mono"
              value={m.name ?? ""}
              placeholder="machine_temperature_celsius"
              onChange={(e) =>
                setRow(i, { name: e.target.value, namePath: undefined })
              }
              required
            />
          </Field>
          <Field label="Type">
            <select
              value={m.counter ? "counter" : "gauge"}
              onChange={(e) =>
                setRow(i, { counter: e.target.value === "counter" })
              }
            >
              <option value="gauge">Gauge</option>
              <option value="counter">Counter</option>
            </select>
          </Field>
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove ${m.name || "value " + (i + 1)}`}
            disabled={metrics.length === 1}
            onClick={() => onChange(metrics.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} />
          </button>
        </div>
      ))}
      <div className="button-row">
        <button
          type="button"
          onClick={() => onChange([...metrics, { name: "", value: "" }])}
        >
          <Plus size={16} aria-hidden="true" /> Add a Value
        </button>
      </div>
    </fieldset>
  );
}

function LogLine({
  mapping,
  onChange,
}: {
  mapping: Mapping;
  onChange: (m: Partial<Mapping>) => void;
}) {
  const whole = !mapping.body || mapping.body === "$";
  const [part, setPart] = useState(!whole);
  return (
    <div className="ox-grid">
      <Field label="Log Line">
        <select
          value={part ? "part" : "whole"}
          onChange={(e) => {
            setPart(e.target.value === "part");
            onChange({ body: e.target.value === "part" ? "message" : "$" });
          }}
        >
          <option value="whole">The Whole Message</option>
          <option value="part">A Field of the Message</option>
        </select>
      </Field>
      {part && (
        <Field
          label="Line Field"
          hint="Such as message, or text with fields: {{user}} signed in."
        >
          <input
            className="ox-mono"
            value={mapping.body ?? ""}
            onChange={(e) => onChange({ body: e.target.value })}
            required
          />
        </Field>
      )}
      <Field label="Level Field" hint="Leave empty to find it in the line.">
        <input
          className="ox-mono"
          value={mapping.level ?? ""}
          placeholder="severity"
          onChange={(e) => onChange({ level: e.target.value })}
        />
      </Field>
    </div>
  );
}

// Preview listens for a moment and shows what each message becomes. When
// the mapping changes, the same messages are mapped again.
function Preview({
  body,
  id,
  ready,
  signature,
  source,
  onError,
}: {
  body: () => object | null;
  id: string;
  ready: boolean;
  signature: string;
  source: string;
  onError: (e: string) => void;
}) {
  const [heard, setHeard] = useState<Heard[] | null>(null);
  const [hearing, setHearing] = useState(false);
  const [problem, setProblem] = useState("");
  const turn = useRef(0);
  const listen = () => {
    const b = body();
    if (!b) return;
    const mine = ++turn.current;
    setHearing(true);
    setHeard(null);
    setProblem("");
    api<{ messages: Heard[] }>("/observe/subscriptions/preview", "POST", {
      ...b,
      id,
    })
      .then((r) => mine === turn.current && setHeard(r.messages))
      .catch((e) => mine === turn.current && onError(message(e)))
      .finally(() => mine === turn.current && setHearing(false));
  };
  // Another broker's messages say nothing about this one.
  useEffect(() => {
    turn.current++;
    setHeard(null);
    setHearing(false);
    setProblem("");
  }, [source]);
  useEffect(() => {
    if (!heard?.length) return;
    const t = setTimeout(() => {
      const b = body();
      if (!b) return;
      const mine = ++turn.current;
      api<{ messages: Heard[] }>("/observe/subscriptions/preview", "POST", {
        ...b,
        password: undefined,
        token: undefined,
        messages: heard.map(({ topic, body, at }) => ({ topic, body, at })),
      })
        .then((r) => {
          if (mine !== turn.current) return;
          setHeard(r.messages);
          setProblem("");
        })
        // Half-typed settings are not worth an alert.
        .catch((e) => mine === turn.current && setProblem(message(e)));
    }, 500);
    return () => clearTimeout(t);
    // Only the settings that change what messages become.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature]);
  const note = hearing
    ? "Waiting for messages"
    : problem
      ? problem
      : heard
        ? heard.length
          ? `${heard.length} ${heard.length === 1 ? "message" : "messages"} heard`
          : "No messages came in 10 seconds"
        : "Nothing heard yet";
  return (
    <Panel
      title="What Will Be Kept"
      className="ox-hear"
      meta={<span role="status">{note}</span>}
      action={
        <button type="button" onClick={listen} disabled={hearing || !ready}>
          <Radio size={16} aria-hidden="true" />{" "}
          {hearing ? "Listening" : heard ? "Listen Again" : "Listen"}
        </button>
      }
      flush
    >
      {heard && heard.length > 0 ? (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Messages heard"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Message</th>
                <th scope="col">Becomes</th>
              </tr>
            </thead>
            <tbody>
              {heard.map((h, i) => (
                <tr key={i}>
                  <td>
                    <code>{h.topic}</code>
                    <span className="ox-detail ox-mono">{h.body}</span>
                  </td>
                  <td>
                    {h.rows.map((r, j) => (
                      <code className="ox-becomes" key={j}>
                        {rowText(r)}
                      </code>
                    ))}
                    {h.error && <Status tone="warn">{h.error}</Status>}
                    {!h.error && !h.rows.length && "Left out"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="panel-note">
          Press Listen to hear real messages for 10 seconds. Nothing is stored.
        </p>
      )}
    </Panel>
  );
}
