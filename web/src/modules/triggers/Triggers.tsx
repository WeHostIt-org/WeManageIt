import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw, Radio } from "lucide-react";
import { api, message } from "../../lib/api";
import type { Contribution } from "../marketplace/types";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { poll } from "../../lib/poll";
import { confirmAction } from "../../components/ConfirmDialog";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Trigger = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  kind: string;
  config: Record<string, unknown>;
  secret: string;
  actionId: string;
  flowId: string;
  argument: string;
  enabled: boolean;
  version: number;
  owner?: string;
  status?: string;
  lastError?: string;
  lastEventAt?: string | null;
  events?: number;
  address?: string;
  endpoint?: string;
};
type Setting = {
  key: string;
  label: string;
  hint?: string;
  type?: "list" | "number" | "bool" | "select";
  options?: string[];
  required?: boolean;
};
type Kind = {
  label: string;
  settings: Setting[];
  secret?: string;
  secretRequired?: boolean;
};

// What each source needs; docs/TRIGGERS.md has the details.
export const kinds: Record<string, Kind> = {
  email: {
    label: "Email",
    settings: [
      {
        key: "mode",
        label: "Receive",
        type: "select",
        options: ["smtp", "imap"],
        hint: "smtp: Core receives mail at its own address (WMI_SMTP_ADDR). imap: Core polls a mailbox.",
        required: true,
      },
      {
        key: "address",
        label: "Address (smtp)",
        hint: "The local part, such as orders; the full address with its token appears once saved.",
      },
      {
        key: "host",
        label: "IMAP server (imap)",
        hint: "host:port, such as imap.example.com:993",
      },
      {
        key: "security",
        label: "IMAP security",
        type: "select",
        options: ["tls", "starttls", "none"],
      },
      { key: "mailbox", label: "Mailbox", hint: "INBOX by default." },
      { key: "markSeen", label: "Mark messages read", type: "bool" },
      { key: "intervalSeconds", label: "Poll every (seconds)", type: "number" },
    ],
    secret: "IMAP user:password",
  },
  websocket: {
    label: "WebSocket",
    settings: [
      { key: "url", label: "URL", hint: "ws:// or wss://", required: true },
      {
        key: "initialMessages",
        label: "Messages to send on connect",
        type: "list",
        hint: "One per line, such as a subscription.",
      },
    ],
    secret: "Authorization header value",
  },
  postgres: {
    label: "PostgreSQL changes",
    settings: [
      {
        key: "publication",
        label: "Publication",
        required: true,
        hint: "Created for the tables below when missing.",
      },
      {
        key: "tables",
        label: "Tables",
        type: "list",
        hint: "schema.table, one per line.",
      },
      {
        key: "slot",
        label: "Replication slot",
        hint: "Named after the trigger by default; dropped when it is deleted.",
      },
    ],
    secret: "Connection string (postgres://…), with wal_level=logical",
    secretRequired: true,
  },
  mqtt: {
    label: "MQTT",
    settings: [
      {
        key: "broker",
        label: "Broker",
        hint: "tcp://host:1883 or ssl://host:8883",
        required: true,
      },
      {
        key: "topics",
        label: "Topics",
        type: "list",
        hint: "Wildcards + and # allowed.",
        required: true,
      },
      { key: "qos", label: "QoS", type: "select", options: ["1", "0", "2"] },
    ],
    secret: "user:password",
  },
  kafka: {
    label: "Kafka",
    settings: [
      { key: "brokers", label: "Brokers", type: "list", required: true },
      { key: "topics", label: "Topics", type: "list", required: true },
      { key: "group", label: "Consumer group", required: true },
      {
        key: "fromBeginning",
        label: "Start from the oldest records",
        type: "bool",
      },
      { key: "tls", label: "TLS", type: "bool" },
    ],
    secret: "SASL user:password",
  },
  nats: {
    label: "NATS",
    settings: [
      { key: "url", label: "URL", hint: "nats://host:4222", required: true },
      {
        key: "subject",
        label: "Subject",
        hint: "Wildcards * and > allowed.",
        required: true,
      },
      {
        key: "queue",
        label: "Queue group",
        hint: "Shares messages between several Cores.",
      },
    ],
    secret: "user:password or a token",
  },
  amqp: {
    label: "AMQP / RabbitMQ",
    settings: [
      {
        key: "url",
        label: "URL",
        hint: "amqp://host:5672/vhost or amqps://…",
        required: true,
      },
      { key: "queue", label: "Queue", required: true },
    ],
    secret: "user:password",
  },
  sqs: {
    label: "AWS SQS",
    settings: [
      { key: "queueUrl", label: "Queue URL", required: true },
      { key: "region", label: "Region", required: true },
      {
        key: "endpoint",
        label: "Endpoint",
        hint: "For SQS-compatible services.",
      },
    ],
    secret: "access key ID:secret key",
    secretRequired: true,
  },
  pubsub: {
    label: "Google Pub/Sub",
    settings: [
      { key: "project", label: "Project", required: true },
      { key: "subscription", label: "Subscription", required: true },
    ],
    secret: "Service account key JSON",
    secretRequired: true,
  },
  eventgrid: { label: "Azure Event Grid", settings: [] },
  // An installed plugin's event (plugin API 4), chosen below.
  plugin: { label: "Plugin event", settings: [] },
  nextcloud: {
    label: "Nextcloud",
    settings: [
      {
        key: "url",
        label: "Server",
        hint: "https://cloud.example.com",
        required: true,
      },
      {
        key: "types",
        label: "Activity types",
        type: "list",
        hint: "Such as file_created, file_changed; all when empty.",
      },
      { key: "intervalSeconds", label: "Poll every (seconds)", type: "number" },
    ],
    secret: "user:app password",
    secretRequired: true,
  },
  gdrive: {
    label: "Google Drive",
    settings: [
      {
        key: "driveId",
        label: "Shared drive ID",
        hint: "Your drive when empty.",
      },
      { key: "intervalSeconds", label: "Poll every (seconds)", type: "number" },
    ],
    secret: "Service account key or authorized user JSON",
    secretRequired: true,
  },
  gcalendar: {
    label: "Google Calendar",
    settings: [
      {
        key: "calendar",
        label: "Calendar ID",
        hint: "Such as team@example.com or primary.",
        required: true,
      },
      { key: "intervalSeconds", label: "Poll every (seconds)", type: "number" },
    ],
    secret: "Service account key or authorized user JSON",
    secretRequired: true,
  },
};

type Item = { id: string; name: string; workspaceId: string; version?: number };
type Value = { name: string; secret: boolean };

// inputOf is what the API takes back: no ID or read-only fields.
function inputOf(t: Trigger) {
  const body: Partial<Trigger> = { ...t };
  for (const k of [
    "id",
    "owner",
    "status",
    "lastError",
    "lastEventAt",
    "events",
    "address",
    "endpoint",
  ] as const)
    delete body[k];
  return body;
}
const tone = (t: Trigger) =>
  !t.enabled
    ? "neutral"
    : t.status === "listening"
      ? "good"
      : t.status === "error"
        ? "bad"
        : "warn";

/** Event triggers of a workspace: messages, changes and email that start runs. */
export default function Triggers({ workspaceId }: { workspaceId: string }) {
  const [list, setList] = useState<Trigger[]>([]),
    [actions, setActions] = useState<Item[]>([]),
    [flows, setFlows] = useState<Item[]>([]),
    [values, setValues] = useState<Value[]>([]),
    [events, setEvents] = useState<Contribution[]>([]),
    [edit, setEdit] = useState<Trigger | null>(null),
    [error, setError] = useState(""),
    [formError, setFormError] = useState(""),
    [busy, setBusy] = useState(false);
  const scope = "?workspace=" + encodeURIComponent(workspaceId);
  async function load() {
    try {
      setList(await api<Trigger[]>("/triggers" + scope));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Item[]>("/actions" + scope)
      .then(setActions)
      .catch(() => {});
    void api<Item[]>("/flows" + scope)
      .then(setFlows)
      .catch(() => {});
    void api<Value[]>("/stack-values")
      .then(setValues)
      .catch(() => {});
    void api<Contribution[]>("/plugins/contributions")
      .then((c) => setEvents(c.filter((x) => x.kind === "event")))
      .catch(() => {});
    return poll(load, 5000);
  }, [workspaceId]);
  function blank(): Trigger {
    return {
      id: "",
      workspaceId,
      name: "",
      description: "",
      kind: "eventgrid",
      config: {},
      secret: "",
      actionId: actions[0]?.id ?? "",
      flowId: "",
      argument: "event",
      enabled: true,
      version: 0,
    };
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!edit) return;
    setBusy(true);
    try {
      const body = inputOf(edit);
      const saved = await api<Trigger>(
        edit.id ? "/triggers/" + edit.id : "/triggers",
        edit.id ? "PUT" : "POST",
        body,
      );
      setEdit(saved);
      setFormError("");
      await load();
    } catch (e) {
      setFormError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(t: Trigger) {
    if (
      !(await confirmAction({
        title: `Delete Trigger “${t.name}”?`,
        confirmLabel: "Delete Trigger",
        danger: true,
      }))
    )
      return;
    try {
      await api("/triggers/" + t.id, "DELETE", { version: t.version });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function toggle(t: Trigger) {
    try {
      await api("/triggers/" + t.id, "PUT", {
        ...inputOf(t),
        enabled: !t.enabled,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const kind = edit ? kinds[edit.kind] : undefined;
  const event = edit
    ? events.find(
        (e) => e.plugin === edit.config.plugin && e.id === edit.config.event,
      )
    : undefined;
  const setConfig = (k: string, v: unknown) =>
    edit && setEdit({ ...edit, config: { ...edit.config, [k]: v } });
  return (
    <>
      <SectionTitle
        helpDoc="triggers"
        eyebrow="TRIGGERS"
        title="Triggers"
        description="Start Actions and Flows from email, queues, database changes and other events."
        action={
          <div className="button-row">
            <button onClick={load}>
              <RefreshCw size={17} />
              Refresh
            </button>
            <button className="primary" onClick={() => setEdit(blank())}>
              <Plus size={17} />
              New Trigger
            </button>
          </div>
        }
      />
      <ErrorBox error={error} />
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>Trigger</th>
              <th>Source</th>
              <th>Runs</th>
              <th>Status</th>
              <th>Events</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {list.map((t) => (
              <tr key={t.id}>
                <td>
                  <strong>
                    <Radio size={14} /> {t.name}
                  </strong>
                  <small>{t.description}</small>
                </td>
                <td>{kinds[t.kind]?.label ?? t.kind}</td>
                <td>
                  {actions.find((a) => a.id === t.actionId)?.name ??
                    flows.find((f) => f.id === t.flowId)?.name ??
                    "—"}
                </td>
                <td>
                  <Badge tone={tone(t)}>
                    {t.enabled ? t.status : "disabled"}
                  </Badge>
                  {t.lastError && t.enabled && (
                    <small className="error-text">{t.lastError}</small>
                  )}
                </td>
                <td>
                  {t.events ?? 0}
                  {t.lastEventAt && (
                    <small>last {formatDateTime(t.lastEventAt)}</small>
                  )}
                </td>
                <td className="button-row">
                  <button onClick={() => setEdit(t)}>Edit</button>
                  <button onClick={() => toggle(t)}>
                    {t.enabled ? "Disable" : "Enable"}
                  </button>
                  <button className="danger" onClick={() => remove(t)}>
                    Delete
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {list.length === 0 && (
          <Empty
            title="No Triggers in This Workspace"
            action={
              <button type="button" onClick={() => setEdit(blank())}>
                New Trigger
              </button>
            }
          >
            <HelpTip as="span" doc="triggers">
              A trigger starts its Action or Flow with each event from a source.
            </HelpTip>
          </Empty>
        )}
      </TableWrap>
      {edit && kind && (
        <Modal
          title={edit.id ? "Edit " + edit.name : "New Trigger"}
          onClose={() => setEdit(null)}
          wide
        >
          <form onSubmit={save}>
            <ErrorBox error={formError} />
            <div className="form-grid">
              <Field label="Name">
                <input
                  required
                  value={edit.name}
                  onChange={(e) => setEdit({ ...edit, name: e.target.value })}
                />
              </Field>
              <Field label="Source">
                <select
                  value={edit.kind}
                  onChange={(e) =>
                    setEdit({ ...edit, kind: e.target.value, config: {} })
                  }
                >
                  {Object.entries(kinds).map(([k, v]) => (
                    <option key={k} value={k}>
                      {v.label}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Runs">
                <select
                  value={
                    edit.actionId
                      ? "action:" + edit.actionId
                      : edit.flowId
                        ? "flow:" + edit.flowId
                        : ""
                  }
                  onChange={(e) => {
                    const [k, id] = e.target.value.split(":");
                    setEdit({
                      ...edit,
                      actionId: k === "action" ? id : "",
                      flowId: k === "flow" ? id : "",
                    });
                  }}
                >
                  <option value="">Choose an Action or Flow</option>
                  <optgroup label="Actions">
                    {actions.map((a) => (
                      <option key={a.id} value={"action:" + a.id}>
                        {a.name}
                      </option>
                    ))}
                  </optgroup>
                  <optgroup label="Flows">
                    {flows.map((f) => (
                      <option key={f.id} value={"flow:" + f.id}>
                        {f.name}
                      </option>
                    ))}
                  </optgroup>
                </select>
              </Field>
              <Field
                helpDoc="triggers"
                label="Pass the event as"
                hint="An argument name; empty passes the event's fields as the arguments."
              >
                <input
                  value={edit.argument}
                  onChange={(e) =>
                    setEdit({ ...edit, argument: e.target.value })
                  }
                />
              </Field>
              {kind.secret && (
                <Field
                  helpDoc="triggers"
                  label={"Credentials: " + kind.secret}
                  hint={
                    kind.secretRequired
                      ? "A shared secret (Shared configuration)."
                      : "Optional shared secret."
                  }
                >
                  <select
                    value={edit.secret}
                    onChange={(e) =>
                      setEdit({ ...edit, secret: e.target.value })
                    }
                  >
                    <option value="">
                      {kind.secretRequired ? "Choose a shared secret" : "None"}
                    </option>
                    {values.map((v) => (
                      <option key={v.name} value={v.name}>
                        {v.name}
                        {v.secret ? "" : " (visible)"}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {edit.kind === "plugin" && (
                <>
                  <Field
                    helpDoc="triggers"
                    label="Event"
                    hint={
                      event
                        ? `Carries ${["plugin", "connection", "key", "title", "message", "data"].join(", ")}${(event.outputs ?? []).length ? "; data has " + (event.outputs ?? []).map((o) => o.key).join(", ") : ""}.`
                        : "Events installed plugins report, such as a new ticket."
                    }
                  >
                    <select
                      required
                      value={
                        edit.config.plugin
                          ? `${edit.config.plugin}|${edit.config.event}`
                          : ""
                      }
                      onChange={(e) => {
                        const [plugin, ev] = e.target.value.split("|");
                        setEdit({
                          ...edit,
                          config: plugin ? { plugin, event: ev } : {},
                        });
                      }}
                    >
                      <option value="">Choose an event</option>
                      {events.map((e) => (
                        <option
                          key={e.plugin + e.id}
                          value={`${e.plugin}|${e.id}`}
                        >
                          {e.name}: {e.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {event && event.connections.some((c) => c.id) && (
                    <Field label="Connection">
                      <select
                        value={String(edit.config.connection ?? "")}
                        onChange={(e) =>
                          setConfig("connection", e.target.value || undefined)
                        }
                      >
                        <option value="">Any connection</option>
                        {event.connections.map((c) => (
                          <option key={c.id} value={c.id}>
                            {c.name}
                          </option>
                        ))}
                      </select>
                    </Field>
                  )}
                </>
              )}
              {kind.settings.map((s) => {
                const v = edit.config[s.key];
                if (s.type === "bool")
                  return (
                    <label className="check" key={s.key}>
                      <input
                        type="checkbox"
                        checked={!!v}
                        onChange={(e) => setConfig(s.key, e.target.checked)}
                      />
                      {s.label}
                    </label>
                  );
                return (
                  <Field
                    helpDoc="triggers"
                    key={s.key}
                    label={s.label}
                    hint={s.hint}
                  >
                    {s.type === "select" ? (
                      <select
                        value={String(v ?? "")}
                        onChange={(e) =>
                          setConfig(
                            s.key,
                            s.key === "qos"
                              ? Number(e.target.value)
                              : e.target.value,
                          )
                        }
                      >
                        {!s.required && <option value="">Default</option>}
                        {s.options!.map((o) => (
                          <option key={o}>{o}</option>
                        ))}
                      </select>
                    ) : s.type === "list" ? (
                      <textarea
                        rows={3}
                        required={s.required}
                        value={
                          Array.isArray(v)
                            ? (v as string[]).join("\n")
                            : String(v ?? "")
                        }
                        onChange={(e) =>
                          setConfig(
                            s.key,
                            e.target.value
                              .split("\n")
                              .map((x) => x.trim())
                              .filter(Boolean),
                          )
                        }
                      />
                    ) : (
                      <input
                        type={s.type === "number" ? "number" : "text"}
                        required={s.required}
                        value={String(v ?? "")}
                        onChange={(e) =>
                          setConfig(
                            s.key,
                            s.type === "number"
                              ? e.target.value
                                ? Number(e.target.value)
                                : undefined
                              : e.target.value,
                          )
                        }
                      />
                    )}
                  </Field>
                );
              })}
              <Field label="Description">
                <input
                  value={edit.description}
                  onChange={(e) =>
                    setEdit({ ...edit, description: e.target.value })
                  }
                />
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={edit.enabled}
                onChange={(e) =>
                  setEdit({ ...edit, enabled: e.target.checked })
                }
              />
              Enabled
            </label>
            {edit.address && (
              <p className="notice">
                Send email to <code>{edit.address}</code>. The part after + is
                the trigger's token; keep the address private.
              </p>
            )}
            {edit.endpoint && (
              <p className="notice">
                Event Grid subscription endpoint (webhook):{" "}
                <input
                  readOnly
                  aria-label="Endpoint"
                  value={edit.endpoint}
                  onFocus={(e) => e.target.select()}
                />
              </p>
            )}
            {edit.lastError && (
              <ErrorBox error={"Last error: " + edit.lastError} />
            )}
            <div className="form-actions">
              <button type="button" onClick={() => setEdit(null)}>
                Close
              </button>
              <button className="primary" disabled={busy}>
                Save Trigger
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
