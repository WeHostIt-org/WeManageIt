// Moved here from web/src/modules/marketplace/ValkeyCore.tsx in December
// 2026, kept rather than deleted. The Valkey add-on is retired (Valkey is
// built into Core, which always uses its own), so the Use for Core panel
// had nothing left to set; Databases shows Core's Valkey. Nothing imports
// this folder, so the build never bundles it. Its CSS is in
// removed-css-2026-12.css.
//
// Core's use of the Valkey add-on: whether Core shares sign-in rate
// limits, live-update events and execution wake-ups through it, this
// Core's connection, the server's memory and the Cores connected to it.
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  bytes,
  type Tone,
} from "../../components/workspace";
import type { AddonInstallation } from "./Addons";
import { poll } from "../../lib/poll";
import { HelpTip } from "../../components/HelpTip";
import { Activity } from "lucide-react";
import { currentEdition, pageServed } from "../../lib/edition";
import { coreValkeyID, databaseHash } from "../databases/model";

type ValkeyState =
  "off" | "not-installed" | "connecting" | "connected" | "unreachable";

export type ValkeyStatus = {
  settings: {
    enabled: boolean;
    installation: string;
    address: string;
    updatedBy?: string;
    updatedAt?: string;
  };
  state: ValkeyState;
  detail?: string;
  address?: string;
  since?: string;
  version?: string;
  uptimeSeconds?: number;
  memoryUsed: number;
  memoryLimit: number;
  memoryPolicy?: string;
  appendOnly: boolean;
  clients: number;
  cores: { id: string; url?: string; role?: string }[];
  current: string;
};

const stateText: Record<ValkeyState, [string, Tone]> = {
  off: ["Not used by Core", "neutral"],
  "not-installed": ["Not installed", "warn"],
  connecting: ["Connecting", "warn"],
  connected: ["Connected", "good"],
  unreachable: ["Unreachable: Core keeps state in process", "bad"],
};

export function ValkeyCore({
  installations,
}: {
  installations: AddonInstallation[];
}) {
  const [status, setStatus] = useState<ValkeyStatus | null>(null),
    [form, setForm] = useState({
      enabled: false,
      installation: "",
      address: "",
    }),
    [edited, setEdited] = useState(false),
    [saving, setSaving] = useState(false),
    [error, setError] = useState("");
  const editedRef = useRef(edited);
  editedRef.current = edited;

  const load = useCallback(async () => {
    try {
      const next = await api<ValkeyStatus>("/addons/valkey/core");
      setStatus(next);
      if (!editedRef.current) {
        setForm({
          enabled: next.settings.enabled,
          installation: next.settings.installation,
          address: next.settings.address,
        });
      }
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  // The setting changes through the API; memory and connections change on
  // the server, so they are read again every few seconds.
  const { stale } = useLive(["api:/addons*"], load, { dirty: () => edited });
  const settling =
    status?.state === "connecting" || status?.state === "unreachable";
  useEffect(() => {
    if (!status?.settings.enabled) return;
    return poll(() => void load(), settling ? 3000 : 10000);
  }, [status?.settings.enabled, settling, load]);

  async function save(e: FormEvent) {
    e.preventDefault();
    setSaving(true);
    setError("");
    try {
      const next = await api<ValkeyStatus>("/addons/valkey/core", "PUT", form);
      setEdited(false);
      editedRef.current = false;
      setStatus(next);
    } catch (err) {
      setError(message(err));
    } finally {
      setSaving(false);
    }
  }

  function change(patch: Partial<typeof form>) {
    setForm({ ...form, ...patch });
    setEdited(true);
  }

  const [label, tone] = stateText[status?.state ?? "off"];
  const share =
    status && status.memoryLimit > 0
      ? Math.min(
          100,
          Math.round((status.memoryUsed / status.memoryLimit) * 100),
        )
      : 0;
  return (
    <Panel
      title="Use for Core"
      meta={status && <Status tone={tone}>{label}</Status>}
      className="valkey-core"
    >
      <HelpTip doc="marketplace" className="muted">
        Core replicas share sign-in rate limits, live updates and execution
        wake-ups through Valkey.
      </HelpTip>
      <LiveNotice
        stale={stale}
        onReload={() => {
          setEdited(false);
          editedRef.current = false;
          void load();
        }}
      />
      <ErrorBox error={error} />
      {status?.detail && <p className="muted">{status.detail}</p>}
      {status?.state === "connected" &&
        pageServed(currentEdition(), "Databases") && (
          <p>
            <a className="button" href={databaseHash(coreValkeyID)}>
              <Activity size={16} aria-hidden="true" />
              Open Live View
            </a>
          </p>
        )}
      {status?.state === "connected" && (
        <>
          <Facts
            items={[
              ["Address", <code key="a">{status.address}</code>],
              [
                "Memory",
                <span key="m" className="valkey-memory">
                  {bytes(status.memoryUsed)}
                  {status.memoryLimit > 0 &&
                    ` of ${bytes(status.memoryLimit)} (${share}%)`}
                  {status.memoryLimit > 0 && (
                    <meter
                      min={0}
                      max={100}
                      high={80}
                      optimum={0}
                      value={share}
                      aria-label="Memory used"
                    />
                  )}
                </span>,
              ],
              [
                "When full",
                status.memoryPolicy === "noeviction"
                  ? "Refuses writes; Core falls back to in-process state"
                  : status.memoryPolicy,
              ],
              ["Persistence", status.appendOnly ? "Append-only file" : "None"],
              ["Version", status.version],
              [
                "Started",
                status.uptimeSeconds ? (
                  <Ago at={Date.now() - status.uptimeSeconds * 1000} />
                ) : undefined,
              ],
              ["Clients", String(status.clients)],
              [
                "Connected since",
                status.since ? <Ago key="s" at={status.since} /> : undefined,
              ],
            ]}
          />
          <h3 className="valkey-cores-title">Connected Cores</h3>
          {status.cores.length === 0 ? (
            <p className="muted">No Core is connected.</p>
          ) : (
            <ul className="valkey-cores">
              {status.cores.map((c) => (
                <li key={c.id}>
                  <code>{c.id}</code>
                  {c.role && <span className="muted">{c.role}</span>}
                  {c.url && <span className="muted">{c.url}</span>}
                  {c.id === status.current && (
                    <Status tone="good">This Core</Status>
                  )}
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      <form className="valkey-form" onSubmit={save}>
        <label className="check">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => change({ enabled: e.target.checked })}
          />
          Use Valkey for state Core replicas share
        </label>
        {installations.length > 1 && (
          <Field label="Installation">
            <select
              value={form.installation}
              onChange={(e) => change({ installation: e.target.value })}
            >
              <option value="">The first one</option>
              {installations.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.environment} · {i.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field
          helpDoc="marketplace"
          label="Address override"
          hint="host:port every Core reaches, when it differs from the installation's own listen address."
        >
          <input
            value={form.address}
            placeholder="Use the installation's address"
            onChange={(e) => change({ address: e.target.value })}
          />
        </Field>
        <div className="valkey-actions">
          <button
            className="primary"
            type="submit"
            disabled={saving || !edited}
          >
            {saving ? "Saving…" : "Save"}
          </button>
          {status?.settings.updatedBy && status.settings.updatedAt && (
            <span className="muted">
              Changed by {status.settings.updatedBy},{" "}
              <Ago at={status.settings.updatedAt} />
            </span>
          )}
        </div>
      </form>
    </Panel>
  );
}
