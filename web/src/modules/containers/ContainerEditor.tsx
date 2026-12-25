import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { Modal, Field, ErrorBox } from "../../components/ui";
import { serves, useEdition } from "../../lib/edition";
import type { Job } from "../jobs/Executions";
import type { Review } from "../../lib/review";
import { ReviewStep, useReview } from "../../components/ReviewStep";
import { PullHint } from "./PullHint";
import { HelpTip } from "../../components/HelpTip";

type Port = { host: number; container: number; protocol: string; bind: string };
type Mount = {
  type: string;
  source: string;
  target: string;
  readOnly: boolean;
};
export type ContainerInput = {
  name: string;
  image: string;
  restart: string;
  network: string;
  env: string[] | null;
  bindings?: Record<string, string>;
  command: string[] | null;
  labels: Record<string, string> | null;
  ports: Port[] | null;
  mounts: Mount[] | null;
  start: boolean;
  pull: boolean;
  args?: string[];
  build?: string;
};
type Build = {
  id: string;
  name: string;
  environmentId: string;
  environment: string;
  push: boolean;
  lastImages: string[] | null;
};

// splitArgs splits docker run options like a shell: whitespace separates
// arguments, and single or double quotes keep spaces.
export function splitArgs(text: string): string[] {
  const out: string[] = [];
  let current = "",
    quote = "",
    started = false;
  for (const ch of text) {
    if (quote) {
      if (ch === quote) quote = "";
      else current += ch;
    } else if (ch === "'" || ch === '"') {
      quote = ch;
      started = true;
    } else if (/\s/.test(ch)) {
      if (started || current) out.push(current);
      current = "";
      started = false;
    } else {
      current += ch;
    }
  }
  if (started || current) out.push(current);
  return out;
}
const joinArgs = (args: string[]) =>
  args
    .map((a) => (/^[\w.:/=,+@-]+$/.test(a) ? a : JSON.stringify(a)))
    .join(" ");
export type Definition = {
  input: ContainerInput;
  revision: string;
  /** unconfirmed are the variables whose shared value only the container's
   * label names: saving confirms them. */
  unconfirmed?: string[];
};

/** bindingLine reads ENV_KEY=SHARED_NAME, or a backend's address instead of
 * the name. */
export function bindingLine(line: string): [string, string] | null {
  const at = line.indexOf("="),
    key = line.slice(0, at).trim(),
    name = line.slice(at + 1).trim(),
    plain = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;
  if (at < 1 || !plain.test(key)) return null;
  return plain.test(name) || /^[a-z][a-z0-9-]*:\/\/\S+$/.test(name)
    ? [key, name]
    : null;
}

/** unconfirmedText says what saving an unconfirmed container means. */
export function unconfirmedText(names: string[]): string {
  return `Only this container's label says that it gets shared values for ${names.join(", ")}. An image, or anybody with access to the Server, can set that label, so WeManageIt does not act on it. Check the names under Shared Values and save to confirm them, or remove the lines.`;
}
export default function ContainerEditor({
  environment,
  containerId,
  definition,
  onClose,
  onQueued,
}: {
  environment: string;
  containerId?: string;
  definition?: Definition;
  onClose: () => void;
  onQueued: (id: string) => void;
}) {
  const initial = definition?.input;
  const [ports, setPorts] = useState<Port[]>(initial?.ports ?? []);
  const [mounts, setMounts] = useState<Mount[]>(initial?.mounts ?? []);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [builds, setBuilds] = useState<Build[]>([]);
  const [build, setBuild] = useState(initial?.build ?? "");
  const [understood, setUnderstood] = useState(false);
  const review = useReview<ContainerInput & { revision?: string }>();
  const path =
    "/environments/" +
    environment +
    "/containers" +
    (containerId ? "/" + containerId + "/replace" : "");
  // Saved builds are offered only where the edition runs Image builds.
  const withBuilds = serves(useEdition(), "builds");
  useEffect(() => {
    if (!withBuilds) return;
    api<Build[]>("/builds")
      .then(setBuilds)
      .catch(() => setBuilds([]));
  }, [withBuilds]);
  const chosen = builds.find((b) => b.id === build);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError("");
    const form = new FormData(event.currentTarget);
    const lines = (key: string) =>
      String(form.get(key) ?? "")
        .split("\n")
        .filter((x) => x.length > 0);
    const labels: Record<string, string> = Object.create(null);
    for (const line of lines("labels")) {
      const index = line.indexOf("=");
      if (index < 1) {
        setError("Labels must use KEY=value, one per line.");
        return;
      }
      const key = line.slice(0, index);
      if (Object.hasOwn(labels, key)) {
        setError("Each label key must be unique.");
        return;
      }
      labels[key] = line.slice(index + 1);
    }

    const bindings: Record<string, string> = Object.create(null);
    for (const line of lines("bindings")) {
      const pair = bindingLine(line);
      if (!pair) {
        setError("Shared values must use ENV_KEY=SHARED_NAME, one per line.");
        return;
      }
      const [key, name] = pair;
      if (Object.hasOwn(bindings, key)) {
        setError("Each variable can have one shared value.");
        return;
      }
      bindings[key] = name;
    }
    const command = lines("command");
    const input: ContainerInput = {
      name: String(form.get("name")),
      image: build ? "" : String(form.get("image")),
      build: build || undefined,
      args: splitArgs(String(form.get("args") ?? "")),
      restart: String(form.get("restart")),
      network: String(form.get("network")).trim(),
      env: lines("env"),
      bindings,
      command,
      labels,
      ports,
      mounts,
      start: form.get("start") === "on",
      pull: form.get("pull") === "on",
    };
    // Preserve null inherited command/env values when the form has not changed them.
    if (initial && command.length === 0 && initial.command === null)
      input.command = null;
    if (initial && input.env?.length === 0 && initial.env === null)
      input.env = null;
    if (initial && ports.length === 0 && initial.ports === null)
      input.ports = null;
    if (initial && mounts.length === 0 && initial.mounts === null)
      input.mounts = null;
    setBusy(true);
    try {
      await review.open(
        {
          ...input,
          ...(definition ? { revision: definition.revision } : {}),
        },
        (body) => api<Review>(path + "/review", "POST", body),
      );
      setUnderstood(false);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function apply() {
    if (!review.step) return;
    setBusy(true);
    setError("");
    try {
      const job = await api<Job>(path, "POST", {
        ...review.step.body,
        ...(definition ? { confirm: understood } : {}),
      });
      onQueued(job.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={definition ? "Edit & Redeploy Container" : "Create a Container"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={submit}
        className="container-editor"
        hidden={!!review.step}
      >
        <ErrorBox error={review.step ? "" : error} />
        <div className="notice">
          {definition
            ? "Replacement creates a new container. The old container is retained as a stopped backup. Its writable layer is not copied; attached volumes are preserved. Unchanged advanced settings are carried forward."
            : "Configure a standalone container. Creation runs in the background with progress saved in Executions."}
        </div>
        {!!definition?.unconfirmed?.length && (
          <div className="notice warning" role="status">
            {unconfirmedText(definition.unconfirmed)}
          </div>
        )}
        <fieldset disabled={busy}>
          <legend>Identity & startup</legend>
          <div className="editor-grid">
            <Field label="Name">
              <input
                name="name"
                required
                maxLength={63}
                defaultValue={initial?.name}
                readOnly={!!definition}
                placeholder="my-service"
              />
            </Field>
            {build ? (
              <Field
                helpDoc="containers"
                label="Image"
                hint="Each deployment uses the image the build last produced."
              >
                <input
                  readOnly
                  value={
                    chosen?.lastImages?.[0] ??
                    (chosen
                      ? "Not built yet"
                      : withBuilds
                        ? "Loading…"
                        : "From a saved image build")
                  }
                />
              </Field>
            ) : (
              <Field label="Image">
                <input
                  name="image"
                  required
                  maxLength={512}
                  defaultValue={initial?.image}
                  placeholder="nginx:alpine"
                />
              </Field>
            )}
          </div>
          {(builds.length > 0 || build) && (
            <Field
              helpDoc="containers"
              label="Image source"
              hint="Deploy a saved image build. Redeploying picks up its newest image."
            >
              <select value={build} onChange={(e) => setBuild(e.target.value)}>
                <option value="">Image reference</option>
                {builds.map((b) => (
                  <option key={b.id} value={b.id}>
                    Build: {b.name} ({b.environment})
                  </option>
                ))}
              </select>
            </Field>
          )}
          {chosen && !chosen.push && chosen.environmentId !== environment && (
            <p className="editor-hint">
              {chosen.name} does not push its image, so it only exists on{" "}
              {chosen.environment}. Turn on Push in the build, or deploy there.
            </p>
          )}
          <div className="editor-grid">
            <Field label="Restart policy">
              <select
                name="restart"
                defaultValue={initial?.restart ?? "unless-stopped"}
              >
                {["no", "unless-stopped", "always", "on-failure"].map((x) => (
                  <option key={x}>{x}</option>
                ))}
              </select>
            </Field>
            <Field
              helpDoc="containers"
              label="Network"
              hint="An existing Docker network name. Blank uses the default bridge."
            >
              <input
                name="network"
                defaultValue={initial?.network ?? ""}
                placeholder="bridge"
              />
            </Field>
          </div>
          <label className="check-row">
            <input type="checkbox" name="pull" />
            Pull the image before creating the container
          </label>
          <label className="check-row">
            <input
              type="checkbox"
              name="start"
              defaultChecked={initial?.start ?? false}
            />
            Start the new container
          </label>
          <PullHint />
        </fieldset>
        <fieldset disabled={busy}>
          <legend>Published ports</legend>
          <p className="editor-hint">
            Use 127.0.0.1 for local access or 0.0.0.0 to listen on all IPv4
            interfaces.
          </p>
          {ports.map((p, i) => (
            <div className="editor-port-row" key={i}>
              <Field label={`Host address ${i + 1}`}>
                <input
                  required
                  value={p.bind}
                  onChange={(e) =>
                    setPorts(
                      ports.map((v, j) =>
                        i === j ? { ...v, bind: e.target.value } : v,
                      ),
                    )
                  }
                />
              </Field>
              <Field label={`Host port ${i + 1}`}>
                <input
                  type="number"
                  min={1}
                  max={65535}
                  required
                  value={p.host || ""}
                  onChange={(e) =>
                    setPorts(
                      ports.map((v, j) =>
                        i === j ? { ...v, host: Number(e.target.value) } : v,
                      ),
                    )
                  }
                />
              </Field>
              <Field label={`Container port ${i + 1}`}>
                <input
                  type="number"
                  min={1}
                  max={65535}
                  required
                  value={p.container || ""}
                  onChange={(e) =>
                    setPorts(
                      ports.map((v, j) =>
                        i === j
                          ? { ...v, container: Number(e.target.value) }
                          : v,
                      ),
                    )
                  }
                />
              </Field>
              <Field label={`Protocol ${i + 1}`}>
                <select
                  value={p.protocol}
                  onChange={(e) =>
                    setPorts(
                      ports.map((v, j) =>
                        i === j ? { ...v, protocol: e.target.value } : v,
                      ),
                    )
                  }
                >
                  <option>tcp</option>
                  <option>udp</option>
                </select>
              </Field>
              <button
                type="button"
                aria-label={`Remove port ${i + 1}`}
                onClick={() => setPorts(ports.filter((_, j) => i !== j))}
              >
                Remove
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setPorts([
                ...ports,
                {
                  bind: "127.0.0.1",
                  host: 8080,
                  container: 80,
                  protocol: "tcp",
                },
              ])
            }
          >
            Add Port
          </button>
        </fieldset>
        <fieldset disabled={busy}>
          <legend>Storage</legend>
          <HelpTip doc="containers" className="editor-hint">
            Bind paths refer to the Linux Docker host.
          </HelpTip>
          <p className="editor-hint">
            Changing mount rows replaces their mount options.
          </p>
          {mounts.map((m, i) => (
            <div className="editor-mount-row" key={i}>
              <Field label={`Mount type ${i + 1}`}>
                <select
                  value={m.type || "volume"}
                  onChange={(e) =>
                    setMounts(
                      mounts.map((v, j) =>
                        i === j ? { ...v, type: e.target.value } : v,
                      ),
                    )
                  }
                >
                  <option value="volume">Named volume</option>
                  <option value="bind">Host directory</option>
                </select>
              </Field>
              <Field label={`Source ${i + 1}`}>
                <input
                  required
                  value={m.source}
                  onChange={(e) =>
                    setMounts(
                      mounts.map((v, j) =>
                        i === j ? { ...v, source: e.target.value } : v,
                      ),
                    )
                  }
                />
              </Field>
              <Field label={`Container path ${i + 1}`}>
                <input
                  required
                  value={m.target}
                  onChange={(e) =>
                    setMounts(
                      mounts.map((v, j) =>
                        i === j ? { ...v, target: e.target.value } : v,
                      ),
                    )
                  }
                />
              </Field>
              <label className="check-row">
                <input
                  type="checkbox"
                  checked={m.readOnly}
                  onChange={(e) =>
                    setMounts(
                      mounts.map((v, j) =>
                        i === j ? { ...v, readOnly: e.target.checked } : v,
                      ),
                    )
                  }
                />
                Read only
              </label>
              <button
                type="button"
                aria-label={`Remove mount ${i + 1}`}
                onClick={() => setMounts(mounts.filter((_, j) => i !== j))}
              >
                Remove
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setMounts([
                ...mounts,
                { type: "volume", source: "", target: "", readOnly: false },
              ])
            }
          >
            Add Mount
          </button>
        </fieldset>
        <fieldset disabled={busy}>
          <legend>Environment & configuration</legend>
          <Field label="Environment variables" hint="One KEY=value per line.">
            <textarea
              name="env"
              rows={3}
              defaultValue={initial?.env?.join("\n") ?? ""}
              spellCheck={false}
            />
          </Field>
          <Field
            label="Shared Values"
            keepHint
            hint="One ENV_KEY=SHARED_NAME per line. Bindings override literal environment values."
          >
            <textarea
              name="bindings"
              rows={3}
              placeholder="DATABASE_PASSWORD=PRODUCTION_DB_PASSWORD"
              defaultValue={Object.entries(initial?.bindings ?? {})
                .map(([key, name]) => key + "=" + name)
                .join("\n")}
              spellCheck={false}
            />
          </Field>
          <Field
            label="Command arguments"
            keepHint
            hint="One argument per line. No shell quoting. Blank uses the image default."
          >
            <textarea
              name="command"
              rows={3}
              defaultValue={initial?.command?.join("\n") ?? ""}
              spellCheck={false}
            />
          </Field>
          <Field
            helpDoc="containers"
            label="Additional docker run options"
            hint="For example --memory 512m --cpus 1.5. Ports, storage, environment and labels use their own fields."
          >
            <textarea
              name="args"
              className="mono"
              rows={2}
              defaultValue={joinArgs(initial?.args ?? [])}
              spellCheck={false}
            />
          </Field>
          <Field
            label="Labels"
            keepHint
            hint="One KEY=value per line. Compose and Swarm labels are reserved."
          >
            <textarea
              name="labels"
              rows={3}
              defaultValue={Object.entries(initial?.labels ?? {})
                .filter(([k]) => k !== "io.wemanageit.managed")
                .map(([k, v]) => k + "=" + v)
                .join("\n")}
              spellCheck={false}
            />
          </Field>
        </fieldset>
        <div className="form-actions">
          <button type="button" disabled={busy} onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy
              ? "Checking…"
              : definition
                ? "Review Replacement"
                : "Review Container"}
          </button>
        </div>
      </form>
      {review.step && (
        <ReviewStep
          review={review.step.review}
          confirmLabel={definition ? "Queue Replacement" : "Create Container"}
          busyLabel="Queueing…"
          busy={busy}
          ready={!definition || understood}
          error={error}
          onBack={() => {
            setError("");
            review.close();
          }}
          onConfirm={() => void apply()}
        >
          {definition && (
            <label className="check replacement-confirm">
              <input
                type="checkbox"
                name="confirm"
                checked={understood}
                onChange={(e) => setUnderstood(e.target.checked)}
              />
              I understand this replaces the container and may interrupt
              service. I will verify the application before removing the backup.
            </label>
          )}
        </ReviewStep>
      )}
    </Modal>
  );
}
