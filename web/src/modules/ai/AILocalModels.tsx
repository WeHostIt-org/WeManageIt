// AI Local Models (docs/AI-LOCAL-MODELS.md): model servers on your own
// network (Ollama, vLLM, LM Studio, llama.cpp) with their health, latency,
// models, what is loaded, GPU memory and speed; pulling and removing
// Ollama models; deploying Ollama on a Server; and pointing a provider at a
// server. Administrators change them; Manage AI holders see them.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel, bytes } from "../../components/workspace";

type ServerModel = {
  name: string;
  size: number;
  family: string;
  parameters: string;
  quantization: string;
};
type LoadedModel = { name: string; size: number; vram: number };
export type ModelServer = {
  id: string;
  name: string;
  kind: string;
  kindTitle: string;
  endpoint: string;
  enabled: boolean;
  gpuMemoryMb: number;
  gpuAlertPercent: number;
  environmentId: string;
  pendingPulls: string[];
  version: number;
  checkedAt?: string;
  up: boolean;
  error: string;
  latencyMs: number;
  models: ServerModel[];
  loaded: LoadedModel[];
  vramUsed: number;
  tokensPerSec: number;
  tpsModel: string;
  tpsAt?: string;
  pulling: string;
  pullError: string;
  pullStartedAt?: string;
  pullStatus: string;
  pullTotal: number;
  pullDone: number;
  canManageModels: boolean;
  provider: string;
};
type Environment = { id: string; name: string };

const kinds: [string, string][] = [
  ["ollama", "Ollama"],
  ["vllm", "vLLM"],
  ["lmstudio", "LM Studio"],
  ["llamacpp", "llama.cpp"],
];

/** pullProgress describes a pull under way: Ollama's status and, when
 * it gave sizes, the share done. */
export function pullProgress(
  s: Pick<ModelServer, "pullStatus" | "pullTotal" | "pullDone">,
) {
  const parts: string[] = [];
  if (s.pullStatus) parts.push(s.pullStatus);
  if (s.pullTotal > 0)
    parts.push(
      `${Math.min(100, Math.floor((s.pullDone * 100) / s.pullTotal))}%`,
    );
  return parts.join(", ");
}

/** gpuShare is the loaded models' share of the GPU memory given, or null
 * when the server's GPU memory is not set. */
export function gpuShare(s: Pick<ModelServer, "vramUsed" | "gpuMemoryMb">) {
  if (!s.gpuMemoryMb) return null;
  return Math.round((s.vramUsed / (s.gpuMemoryMb * 1024 * 1024)) * 100);
}

/** providerFor is the provider a server's kind is used through. */
export function providerFor(kind: string) {
  return kind === "ollama" ? "ai_ollama" : "ai_openai_compatible";
}

/** providerEndpoint is the OpenAI-compatible address of a model server. */
export function providerEndpoint(endpoint: string) {
  return endpoint.replace(/\/+$/, "").replace(/\/v1$/, "") + "/v1";
}

export default function AILocalModels({ admin }: { admin: boolean }) {
  const [list, setList] = useState<ModelServer[] | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<ModelServer | "new" | null>(null);
  const [deploying, setDeploying] = useState(false);
  const [open, setOpen] = useState("");
  const load = useCallback(async () => {
    try {
      setList(await api<ModelServer[]>("/ai/model-servers"));
      setError("");
    } catch (e) {
      setError(message(e));
      setList([]);
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai/model-servers"], load);
  // A pull's progress is read every few seconds while one runs.
  const pulling = (list ?? []).some((s) => s.pulling !== "");
  useEffect(() => {
    if (!pulling) return;
    const t = window.setInterval(() => void load(), 3000);
    return () => window.clearInterval(t);
  }, [pulling, load]);

  async function act(fn: () => Promise<unknown>) {
    try {
      await fn();
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }

  async function useAsProvider(s: ModelServer) {
    const name = providerFor(s.kind);
    const ok = await confirmAction({
      title: `Use “${s.name}” for ${s.kind === "ollama" ? "Ollama" : "OpenAI-Compatible"}?`,
      body: "The provider's address changes to this server and its models become the allowed ones. Keys saved for the old address stop working.",
      confirmLabel: "Use as Provider",
    });
    if (!ok) return;
    await act(async () => {
      const pol = await api<{
        providers: {
          name: string;
          policy: {
            cloudMode: string;
            groups: string[];
            keyMode: string;
            redaction: unknown;
            allowTenants: boolean;
            defaultModel: string;
            version: number;
          };
        }[];
      }>("/ai/policy");
      const p = pol.providers.find((x) => x.name === name);
      if (!p) throw new Error("That provider is not available");
      const models = s.models.map((m) => m.name).slice(0, 100);
      await api(`/ai/policy/providers/${name}`, "PUT", {
        cloudMode: p.policy.cloudMode,
        groups: p.policy.groups,
        keyMode: p.policy.keyMode,
        redaction: p.policy.redaction,
        allowTenants: p.policy.allowTenants,
        version: p.policy.version,
        endpoint: providerEndpoint(s.endpoint),
        models,
        defaultModel: models.includes(p.policy.defaultModel)
          ? p.policy.defaultModel
          : (models[0] ?? ""),
      });
    });
  }

  return (
    <section className="page ai-local-models">
      <SectionTitle
        helpDoc="ai.local-models"
        eyebrow="Artificial Intelligence"
        title="AI Local Models"
        description="Model servers on your own network: their health, models, GPU memory and speed."
      />
      <ErrorBox error={error} />
      {admin && (
        <div className="toolbar">
          <button
            type="button"
            className="primary"
            onClick={() => setEditing("new")}
          >
            Add Model Server
          </button>
          <button type="button" onClick={() => setDeploying(true)}>
            Deploy Ollama
          </button>
        </div>
      )}
      {list && list.length === 0 && (
        <Empty title="No Model Servers">
          Add an Ollama, vLLM, LM Studio or llama.cpp server on your network, or
          deploy Ollama on one of your Servers.
        </Empty>
      )}
      {list && list.length > 0 && (
        <TableWrap label="Model servers">
          <table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Status</th>
                <th scope="col">Models</th>
                <th scope="col">GPU Memory</th>
                <th scope="col">Speed</th>
                <th scope="col">Provider</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => {
                const share = gpuShare(s);
                return (
                  <tr key={s.id}>
                    <td data-label="Server">
                      <strong>{s.name}</strong>
                      <div className="muted small">
                        {s.kindTitle} ·{" "}
                        <span className="mono">{s.endpoint}</span>
                      </div>
                    </td>
                    <td data-label="Status">
                      {!s.enabled ? (
                        <Badge>Off</Badge>
                      ) : !s.checkedAt ? (
                        <Badge>Not Checked</Badge>
                      ) : s.up ? (
                        <Badge tone="good">Up, {s.latencyMs} ms</Badge>
                      ) : (
                        <Badge tone="bad">Down</Badge>
                      )}
                      {s.error && !s.up && (
                        <div className="muted small">{s.error}</div>
                      )}
                      {s.checkedAt && (
                        <div className="muted small">
                          Checked {formatDateTime(s.checkedAt)}
                        </div>
                      )}
                    </td>
                    <td data-label="Models">
                      {s.models.length} ({s.loaded.length} loaded)
                      {s.pulling && (
                        <div className="muted small" aria-live="polite">
                          Pulling {s.pulling}
                          {pullProgress(s) && `: ${pullProgress(s)}`}
                          {s.pullStartedAt &&
                            `, started ${formatDateTime(s.pullStartedAt)}`}
                        </div>
                      )}
                      {s.pullError && (
                        <div className="small error-text">
                          Pull failed: {s.pullError}
                        </div>
                      )}
                    </td>
                    <td data-label="GPU Memory">
                      {bytes(s.vramUsed)}
                      {share !== null && (
                        <span
                          className={
                            share >= s.gpuAlertPercent ? "error-text" : "muted"
                          }
                        >
                          {" "}
                          ({share}% of {s.gpuMemoryMb} MB)
                        </span>
                      )}
                    </td>
                    <td data-label="Speed">
                      {s.tpsModel
                        ? `${s.tokensPerSec} tokens/s (${s.tpsModel})`
                        : "Not tested"}
                    </td>
                    <td data-label="Provider">{s.provider || "None"}</td>
                    <td data-label="Actions" className="row-actions">
                      <button
                        type="button"
                        aria-expanded={open === s.id}
                        onClick={() => setOpen(open === s.id ? "" : s.id)}
                      >
                        {open === s.id ? "Hide Models" : "Models"}
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          act(() =>
                            api(`/ai/model-servers/${s.id}/check`, "POST"),
                          )
                        }
                      >
                        Check Now
                      </button>
                      {admin && (
                        <>
                          <button type="button" onClick={() => setEditing(s)}>
                            Edit
                          </button>
                          <button
                            type="button"
                            disabled={!s.up || s.models.length === 0}
                            onClick={() => useAsProvider(s)}
                          >
                            Use as Provider
                          </button>
                          <button
                            type="button"
                            className="danger"
                            onClick={async () => {
                              if (
                                await confirmAction({
                                  title: `Remove Model Server “${s.name}”?`,
                                  body: "WeManageIt stops checking it. The server and its models are not changed.",
                                  confirmLabel: "Remove Model Server",
                                  danger: true,
                                })
                              )
                                await act(() =>
                                  api(`/ai/model-servers/${s.id}`, "DELETE"),
                                );
                            }}
                          >
                            Remove
                          </button>
                        </>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {list
        ?.filter((s) => s.id === open)
        .map((s) => (
          <ServerModels key={s.id} server={s} admin={admin} onDone={load} />
        ))}
      {editing && (
        <ServerForm
          server={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null);
            await load();
          }}
        />
      )}
      {deploying && (
        <DeployForm
          onClose={() => setDeploying(false)}
          onDeployed={async () => {
            setDeploying(false);
            await load();
          }}
        />
      )}
    </section>
  );
}

function ServerModels({
  server,
  admin,
  onDone,
}: {
  server: ModelServer;
  admin: boolean;
  onDone: () => Promise<void>;
}) {
  const [pull, setPull] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  async function run(label: string, fn: () => Promise<unknown>) {
    setBusy(label);
    try {
      await fn();
      setError("");
      await onDone();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const loaded = new Map(server.loaded.map((l) => [l.name, l]));
  return (
    <Panel title={`Models on ${server.name}`}>
      <ErrorBox error={error} />
      {server.models.length === 0 ? (
        <p className="muted">The server has no models yet.</p>
      ) : (
        <TableWrap label={`Models on ${server.name}`}>
          <table>
            <thead>
              <tr>
                <th scope="col">Model</th>
                <th scope="col">Size</th>
                <th scope="col">Loaded</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {server.models.map((m) => (
                <tr key={m.name}>
                  <td data-label="Model">
                    <span className="mono">{m.name}</span>
                    {(m.parameters || m.quantization) && (
                      <div className="muted small">
                        {[m.family, m.parameters, m.quantization]
                          .filter(Boolean)
                          .join(" · ")}
                      </div>
                    )}
                  </td>
                  <td data-label="Size">
                    {m.size ? bytes(m.size) : "Unknown"}
                  </td>
                  <td data-label="Loaded">
                    {loaded.has(m.name)
                      ? `Yes${loaded.get(m.name)?.vram ? `, ${bytes(loaded.get(m.name)?.vram ?? 0)} GPU` : ""}`
                      : "No"}
                  </td>
                  <td data-label="Actions" className="row-actions">
                    {admin && (
                      <button
                        type="button"
                        disabled={busy !== ""}
                        onClick={() =>
                          run("speed", () =>
                            api(
                              `/ai/model-servers/${server.id}/speed`,
                              "POST",
                              {
                                model: m.name,
                              },
                            ),
                          )
                        }
                      >
                        {busy === "speed" ? "Testing" : "Test Speed"}
                      </button>
                    )}
                    {admin && server.canManageModels && (
                      <button
                        type="button"
                        className="danger"
                        disabled={busy !== ""}
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: `Remove Model “${m.name}”?`,
                              body: `It is deleted from ${server.name} and must be pulled again to use it.`,
                              confirmLabel: "Remove Model",
                              danger: true,
                            })
                          )
                            await run("remove", () =>
                              api(
                                `/ai/model-servers/${server.id}/remove-model`,
                                "POST",
                                { model: m.name },
                              ),
                            );
                        }}
                      >
                        Remove
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {admin && server.canManageModels && (
        <form
          className="toolbar"
          onSubmit={(e) => {
            e.preventDefault();
            void run("pull", () =>
              api(`/ai/model-servers/${server.id}/pull`, "POST", {
                model: pull.trim(),
              }),
            ).then(() => setPull(""));
          }}
        >
          <Field
            label="Pull a Model"
            hint="As Ollama names it, such as llama3.1:8b."
          >
            <input
              value={pull}
              maxLength={200}
              onChange={(e) => setPull(e.target.value)}
            />
          </Field>
          <button
            type="submit"
            disabled={!pull.trim() || busy !== "" || server.pulling !== ""}
          >
            Pull Model
          </button>
          {server.pulling !== "" && (
            <button
              type="button"
              className="danger"
              disabled={busy !== ""}
              onClick={() =>
                void run("cancel", () =>
                  api(`/ai/model-servers/${server.id}/pull/cancel`, "POST"),
                )
              }
            >
              {busy === "cancel" ? "Cancelling" : "Cancel Pull"}
            </button>
          )}
        </form>
      )}
      {server.tpsAt && (
        <p className="muted small">
          Last speed test {formatDateTime(server.tpsAt)}: {server.tokensPerSec}{" "}
          tokens per second on {server.tpsModel}. The test sends a fixed
          sentence, never your data.
        </p>
      )}
    </Panel>
  );
}

function ServerForm({
  server,
  onClose,
  onSaved,
}: {
  server: ModelServer | null;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [form, setForm] = useState({
    name: server?.name ?? "",
    kind: server?.kind ?? "ollama",
    endpoint: server?.endpoint ?? "",
    enabled: server?.enabled ?? true,
    gpuMemoryMb: server?.gpuMemoryMb ?? 0,
    gpuAlertPercent: server?.gpuAlertPercent ?? 90,
  });
  const [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      if (server)
        await api(`/ai/model-servers/${server.id}`, "PUT", {
          ...form,
          version: server.version,
        });
      else await api("/ai/model-servers", "POST", form);
      await onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={server ? `Edit ${server.name}` : "Add Model Server"}
      onClose={onClose}
    >
      <form onSubmit={submit} className="ai-model-form">
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={60}
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Kind">
          <select
            value={form.kind}
            onChange={(e) => setForm({ ...form, kind: e.target.value })}
          >
            {kinds.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Address"
          hint="On your own network, such as http://10.0.0.5:11434."
        >
          <input
            required
            type="url"
            value={form.endpoint}
            onChange={(e) => setForm({ ...form, endpoint: e.target.value })}
          />
        </Field>
        <Field
          label="GPU Memory (MB)"
          hint="0 when it has no GPU or you do not want GPU alerts."
        >
          <input
            type="number"
            min={0}
            value={form.gpuMemoryMb}
            onChange={(e) =>
              setForm({ ...form, gpuMemoryMb: Number(e.target.value) })
            }
          />
        </Field>
        <Field label="GPU Memory Alert (%)">
          <input
            type="number"
            min={50}
            max={100}
            value={form.gpuAlertPercent}
            onChange={(e) =>
              setForm({ ...form, gpuAlertPercent: Number(e.target.value) })
            }
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
          />
          Check it every minute
        </label>
        <div className="form-actions">
          <button type="submit" className="primary">
            {server ? "Save Model Server" : "Add Model Server"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function DeployForm({
  onClose,
  onDeployed,
}: {
  onClose: () => void;
  onDeployed: () => Promise<void>;
}) {
  const [envs, setEnvs] = useState<Environment[]>([]);
  const [gpuFound, setGpuFound] = useState<boolean | null>(null);
  const [form, setForm] = useState({
    environmentId: "",
    name: "Ollama",
    bindAddress: "",
    port: 11434,
    gpu: false,
    gpuMemoryMb: 0,
    memory: "16g",
    cpus: "4",
    keepAlive: "5m",
    models: "",
  });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Environment[]>("/environments")
      .then(setEnvs)
      .catch((e) => setError(message(e)));
  }, []);
  // GPU detection: the Server's Docker has the NVIDIA runtime.
  useEffect(() => {
    if (!form.environmentId) return setGpuFound(null);
    api<{ runtimes: string[] | null }>(
      `/environments/${form.environmentId}/host`,
    )
      .then((h) => {
        const found = (h.runtimes ?? []).includes("nvidia");
        setGpuFound(found);
        setForm((f) => ({ ...f, gpu: found }));
      })
      .catch(() => setGpuFound(null));
  }, [form.environmentId]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/ai/model-servers/deploy", "POST", {
        ...form,
        models: form.models
          .split(/[\s,]+/)
          .map((m) => m.trim())
          .filter(Boolean),
      });
      await onDeployed();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Deploy Ollama" onClose={onClose}>
      <form onSubmit={submit} className="ai-model-form">
        <p className="muted">
          Installs the Ollama add-on on a Server, publishes it only on a private
          address, registers it here and pulls the models you choose once it
          answers. Its API has no authentication, so keep it off the internet.
        </p>
        <ErrorBox error={error} />
        <Field label="Server">
          <select
            required
            value={form.environmentId}
            onChange={(e) =>
              setForm({ ...form, environmentId: e.target.value })
            }
          >
            <option value="">Choose a Server</option>
            {envs.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Name">
          <input
            required
            maxLength={60}
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field
          label="Private Address"
          hint="An address the Server has on your private network, such as 10.0.0.5, or 127.0.0.1 on the Server WeManageIt runs on. WeManageIt reaches Ollama there."
        >
          <input
            required
            value={form.bindAddress}
            onChange={(e) => setForm({ ...form, bindAddress: e.target.value })}
          />
        </Field>
        <Field label="Port">
          <input
            type="number"
            min={1024}
            max={65535}
            value={form.port}
            onChange={(e) => setForm({ ...form, port: Number(e.target.value) })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.gpu}
            onChange={(e) => setForm({ ...form, gpu: e.target.checked })}
          />
          Use the Server's NVIDIA GPUs
        </label>
        {gpuFound !== null && (
          <p className="muted small" role="status">
            {gpuFound
              ? "The Server's Docker has the NVIDIA runtime."
              : "The Server's Docker has no NVIDIA runtime; Ollama will use the CPU."}
          </p>
        )}
        {form.gpu && (
          <Field label="GPU Memory (MB)" hint="For the GPU memory alert.">
            <input
              type="number"
              min={0}
              value={form.gpuMemoryMb}
              onChange={(e) =>
                setForm({ ...form, gpuMemoryMb: Number(e.target.value) })
              }
            />
          </Field>
        )}
        <Field label="Memory Limit" hint="Such as 16g.">
          <input
            value={form.memory}
            onChange={(e) => setForm({ ...form, memory: e.target.value })}
          />
        </Field>
        <Field label="CPU Limit" hint="Such as 4.">
          <input
            value={form.cpus}
            onChange={(e) => setForm({ ...form, cpus: e.target.value })}
          />
        </Field>
        <Field label="Keep Models Loaded For">
          <select
            value={form.keepAlive}
            onChange={(e) => setForm({ ...form, keepAlive: e.target.value })}
          >
            <option value="5m">5 Minutes</option>
            <option value="1h">1 Hour</option>
            <option value="-1">Always</option>
          </select>
        </Field>
        <Field
          label="Models to Pull"
          hint="Up to 5, separated by commas, such as llama3.1:8b."
        >
          <input
            value={form.models}
            onChange={(e) => setForm({ ...form, models: e.target.value })}
          />
        </Field>
        <div className="form-actions">
          <button type="submit" className="primary" disabled={busy}>
            Deploy Ollama
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
