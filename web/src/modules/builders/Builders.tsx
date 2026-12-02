import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { Cloud, Plus, Server } from "lucide-react";
import { api, message, type Environment, type Resource } from "../../lib/api";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import { poll } from "../../lib/poll";

export type AWSConfig = {
  region: string;
  accessKeyId: string;
  secretAccessKey?: string;
  hasSecret: boolean;
  imageId: string;
  instanceType: string;
  subnetId: string;
  securityGroupIds: string[];
  keyName: string;
  instanceProfile: string;
  spot: boolean;
  spotMaxPrice: string;
  onDemandFallback: boolean;
  maxInstances: number;
  coreUrl: string;
  coreCa: string;
  agentImage: string;
  setup: string;
  bootMinutes: number;
  maxMinutes: number;
};
export type Builder = {
  id: string;
  name: string;
  kind: "servers" | "aws";
  environmentIds: string[];
  slots: number;
  aws?: AWSConfig;
  version: number;
  updatedAt: string;
  updatedBy: string;
  servers?: {
    environmentId: string;
    name: string;
    agent: boolean;
    online: boolean | null;
    busy: number;
  }[];
  instances?: {
    id: string;
    instanceId: string;
    spot: boolean;
    state: string;
    detail: string;
    jobId: string;
    launchedAt: string;
    endedAt: string | null;
  }[];
};

const blankAWS = (): AWSConfig => ({
  region: "",
  accessKeyId: "",
  secretAccessKey: "",
  hasSecret: false,
  imageId: "",
  instanceType: "c7i.large",
  subnetId: "",
  securityGroupIds: [],
  keyName: "",
  instanceProfile: "",
  spot: true,
  spotMaxPrice: "",
  onDemandFallback: true,
  maxInstances: 2,
  coreUrl: "",
  coreCa: "",
  agentImage: "",
  setup: "",
  bootMinutes: 10,
  maxMinutes: 360,
});

// useBuilders loads the Builders for pickers in other forms. Only
// administrators can read them; others get an empty list.
export function useBuilders() {
  const [builders, setBuilders] = useState<Builder[]>([]);
  useEffect(() => {
    void api<Builder[]>("/builders")
      .then(setBuilders)
      .catch(() => setBuilders([]));
  }, []);
  return builders;
}

// RunsOn picks a server or a Builder. Its value is an environment ID or
// "builder:<id>".
export function RunsOn({
  label,
  hint,
  environments,
  builders,
  environmentId,
  builderId,
  onChange,
}: {
  label: string;
  hint: string;
  environments: { id: string; name: string }[];
  builders: Builder[];
  environmentId: string;
  builderId: string;
  onChange: (environmentId: string, builderId: string) => void;
}) {
  return (
    <Field label={label} hint={hint}>
      <select
        value={builderId ? "builder:" + builderId : environmentId}
        onChange={(e) => {
          const v = e.target.value;
          if (v.startsWith("builder:")) onChange("", v.slice(8));
          else onChange(v, "");
        }}
      >
        <optgroup label="Servers and engines">
          {environments.map((e) => (
            <option key={e.id} value={e.id}>
              {e.name}
            </option>
          ))}
        </optgroup>
        {builders.length > 0 && (
          <optgroup label="Build runners">
            {builders.map((b) => (
              <option key={b.id} value={"builder:" + b.id}>
                {b.name} · {b.kind === "aws" ? "AWS instances" : "Server pool"}
              </option>
            ))}
          </optgroup>
        )}
      </select>
    </Field>
  );
}

const ids = (text: string) =>
  text
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean);

function BuilderForm({
  builder,
  environments,
  onClose,
  onSaved,
}: {
  builder: Builder;
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState(builder),
    [aws, setAWS] = useState<AWSConfig>({
      ...blankAWS(),
      ...builder.aws,
      secretAccessKey: "",
    }),
    [groups, setGroups] = useState(
      (builder.aws?.securityGroupIds ?? []).join(", "),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const docker = environments.filter((e) => e.kind === "docker");
  const setA = (patch: Partial<AWSConfig>) => setAWS({ ...aws, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body =
        form.kind === "aws"
          ? {
              ...form,
              environmentIds: [],
              aws: { ...aws, securityGroupIds: ids(groups) },
            }
          : { ...form, aws: undefined };
      await api(
        builder.id ? "/builders/" + builder.id : "/builders",
        builder.id ? "PUT" : "POST",
        body,
      );
      onSaved();
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={builder.id ? "Edit Build Runner" : "New Build Runner"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name" hint="Lowercase letters, digits, ., - and _.">
          <input
            required
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <fieldset className="segmented">
          <legend>Runs on</legend>
          {(
            [
              ["servers", "Servers you manage"],
              ["aws", "Temporary AWS instances"],
            ] as const
          ).map(([value, label]) => (
            <label key={value}>
              <input
                type="radio"
                name="kind"
                checked={form.kind === value}
                onChange={() => setForm({ ...form, kind: value })}
              />
              {label}
            </label>
          ))}
        </fieldset>
        {form.kind === "servers" ? (
          <>
            <fieldset className="registry-scope">
              <legend>Servers</legend>
              <p>
                Each build or checkout takes the least busy online Server with a
                free slot, and waits while all are busy. Checkouts need Servers
                that run the agent.
              </p>
              {docker.map((e) => (
                <label className="check" key={e.id}>
                  <input
                    type="checkbox"
                    checked={form.environmentIds.includes(e.id)}
                    onChange={(ev) =>
                      setForm({
                        ...form,
                        environmentIds: ev.target.checked
                          ? [...form.environmentIds, e.id]
                          : form.environmentIds.filter((x) => x !== e.id),
                      })
                    }
                  />
                  {e.name}
                  {e.endpoint.startsWith("agent://")
                    ? " · agent"
                    : " · Docker engine"}
                </label>
              ))}
            </fieldset>
            <Field
              label="Runs per Server at once"
              hint="1–16. Builds are CPU and disk heavy; start with 1."
            >
              <input
                type="number"
                min={1}
                max={16}
                value={form.slots || 1}
                onChange={(e) =>
                  setForm({ ...form, slots: Number(e.target.value) })
                }
              />
            </Field>
          </>
        ) : (
          <>
            <p className="muted">
              Each run launches one instance with a one-time onboarding key. It
              installs Docker if the image lacks it, starts the agent with
              builds and checkouts, does the work, and is terminated and removed
              from Servers afterwards. Instances also shut themselves down after
              the time limit, in case Core cannot reach AWS.
            </p>
            <div className="form-grid">
              <Field label="Region">
                <input
                  required
                  placeholder="us-east-1"
                  value={aws.region}
                  onChange={(e) => setA({ region: e.target.value })}
                />
              </Field>
              <Field label="Access key ID">
                <input
                  required
                  autoComplete="off"
                  value={aws.accessKeyId}
                  onChange={(e) => setA({ accessKeyId: e.target.value })}
                />
              </Field>
              <Field
                label="Secret access key"
                hint={
                  aws.hasSecret
                    ? "Saved; leave empty to keep it."
                    : "Stored encrypted and never shown again."
                }
              >
                <input
                  type="password"
                  autoComplete="new-password"
                  required={!aws.hasSecret}
                  value={aws.secretAccessKey ?? ""}
                  onChange={(e) => setA({ secretAccessKey: e.target.value })}
                />
              </Field>
              <Field
                label="Image (AMI)"
                hint="Amazon Linux, Ubuntu or Debian work; Docker is installed when missing."
              >
                <input
                  required
                  className="mono"
                  placeholder="ami-0abcdef1234567890"
                  value={aws.imageId}
                  onChange={(e) => setA({ imageId: e.target.value })}
                />
              </Field>
              <Field label="Instance type">
                <input
                  required
                  value={aws.instanceType}
                  onChange={(e) => setA({ instanceType: e.target.value })}
                />
              </Field>
              <Field label="Subnet" hint="Empty uses the default VPC.">
                <input
                  className="mono"
                  value={aws.subnetId}
                  onChange={(e) => setA({ subnetId: e.target.value })}
                />
              </Field>
              <Field
                label="Security groups"
                hint="Comma separated. Instances only need outbound HTTPS to Core and registries."
              >
                <input
                  className="mono"
                  value={groups}
                  onChange={(e) => setGroups(e.target.value)}
                />
              </Field>
              <Field label="Key pair" hint="Optional, for SSH while debugging.">
                <input
                  value={aws.keyName}
                  onChange={(e) => setA({ keyName: e.target.value })}
                />
              </Field>
              <Field
                label="Instance profile"
                hint="Optional IAM role, such as for pushing to ECR."
              >
                <input
                  value={aws.instanceProfile}
                  onChange={(e) => setA({ instanceProfile: e.target.value })}
                />
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={aws.spot}
                onChange={(e) => setA({ spot: e.target.checked })}
              />
              Use Spot instances
            </label>
            {aws.spot && (
              <div className="form-grid">
                <Field
                  label="Spot maximum price"
                  hint="USD per hour; empty pays up to the on-demand price."
                >
                  <input
                    inputMode="decimal"
                    value={aws.spotMaxPrice}
                    onChange={(e) => setA({ spotMaxPrice: e.target.value })}
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={aws.onDemandFallback}
                    onChange={(e) =>
                      setA({ onDemandFallback: e.target.checked })
                    }
                  />
                  Launch on-demand when Spot capacity is refused
                </label>
              </div>
            )}
            <div className="form-grid">
              <Field
                label="Instances at once"
                hint="1–50. Later runs wait for one to finish."
              >
                <input
                  type="number"
                  min={1}
                  max={50}
                  value={aws.maxInstances}
                  onChange={(e) =>
                    setA({ maxInstances: Number(e.target.value) })
                  }
                />
              </Field>
              <Field label="Minutes to start" hint="2–60.">
                <input
                  type="number"
                  min={2}
                  max={60}
                  value={aws.bootMinutes}
                  onChange={(e) =>
                    setA({ bootMinutes: Number(e.target.value) })
                  }
                />
              </Field>
              <Field
                label="Time limit (minutes)"
                hint="10–1440; the instance shuts itself down after this."
              >
                <input
                  type="number"
                  min={10}
                  max={1440}
                  value={aws.maxMinutes}
                  onChange={(e) => setA({ maxMinutes: Number(e.target.value) })}
                />
              </Field>
              <Field
                label="Core address for instances"
                hint="An https origin. Empty uses the public URL in Settings."
              >
                <input
                  value={aws.coreUrl}
                  onChange={(e) => setA({ coreUrl: e.target.value })}
                />
              </Field>
              <Field
                label="Agent image"
                hint="Empty uses WeManageIt's registry image."
              >
                <input
                  className="mono"
                  value={aws.agentImage}
                  onChange={(e) => setA({ agentImage: e.target.value })}
                />
              </Field>
            </div>
            <Field
              label="Core CA (PEM)"
              hint="For a private or generated certificate on Core."
            >
              <textarea
                className="mono"
                rows={3}
                value={aws.coreCa}
                onChange={(e) => setA({ coreCa: e.target.value })}
              />
            </Field>
            <Field
              label="Setup script"
              hint="Runs as root before the agent starts, such as docker login for a private agent image."
            >
              <textarea
                className="mono"
                rows={3}
                value={aws.setup}
                onChange={(e) => setA({ setup: e.target.value })}
              />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Build Runner
          </button>
        </div>
      </form>
    </Modal>
  );
}

const states: Record<string, "good" | "warn" | "bad" | "neutral"> = {
  ready: "good",
  starting: "neutral",
  launching: "neutral",
  terminating: "warn",
  terminated: "neutral",
  failed: "bad",
};

// Builders lists server pools and AWS Builders, with their current work.
export default function Builders({
  environments,
}: {
  environments: Environment[];
}) {
  const [builders, setBuilders] = useState<Builder[]>([]),
    [editing, setEditing] = useState<Builder | null>(null),
    [removing, setRemoving] = useState<Builder | null>(null),
    [describing, setDescribing] = useState<Resource | null>(null),
    [checks, setChecks] = useState<
      Record<string, { ok: boolean; message: string }>
    >({}),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [loaded, setLoaded] = useState(false);
  const { details, reload } = useResourceDetails(
    "builder",
    builders.map((b) => b.id).join(),
  );
  async function load() {
    try {
      setBuilders(await api<Builder[]>("/builders"));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoaded(true);
    }
  }
  useEffect(() => {
    void load();
    return poll(() => void load(), 15000);
  }, []);
  async function check(b: Builder) {
    setBusy(true);
    try {
      const r = await api<{ ok: boolean; message: string }>(
        `/builders/${b.id}/check`,
        "POST",
      );
      setChecks({ ...checks, [b.id]: r });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(b: Builder) {
    setBusy(true);
    try {
      await api("/builders/" + b.id, "DELETE");
      setRemoving(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function newRunner() {
    setEditing({
      id: "",
      name: "",
      kind: "servers",
      environmentIds: [],
      slots: 1,
      version: 0,
      updatedAt: "",
      updatedBy: "",
    });
  }
  return (
    <>
      <SectionTitle
        eyebrow="BUILD CAPACITY"
        title="Build Runners"
        description="Run image builds and checkouts on a pool of your Servers, or on temporary AWS instances that are removed afterwards."
        action={
          <button className="primary" onClick={newRunner}>
            <Plus size={18} />
            New Build Runner
          </button>
        }
      />
      <ErrorBox error={error} />
      {!loaded ? (
        <LoadingPlaceholder label="Loading Build Runners…" />
      ) : builders.length === 0 ? (
        <Empty
          title="No Build Runners Yet"
          action={
            <button type="button" onClick={newRunner}>
              New Build Runner
            </button>
          }
        >
          A Build Runner spreads builds and checkouts across several Servers, or
          launches a temporary AWS instance for each run. Choose it as the place
          to run in Image builds and Checkouts.
        </Empty>
      ) : (
        <div className="git-grid">
          {builders.map((b) => (
            <article className="git-card" key={b.id} aria-label={b.name}>
              <div className="git-card-heading">
                {b.kind === "aws" ? <Cloud size={23} /> : <Server size={23} />}
                <div>
                  <h2>{b.name}</h2>
                  <small>
                    {b.kind === "aws"
                      ? `${b.aws?.spot ? "Spot" : "On-demand"} ${b.aws?.instanceType} in ${b.aws?.region} · up to ${b.aws?.maxInstances} at once`
                      : `${b.environmentIds.length} Server${b.environmentIds.length === 1 ? "" : "s"} · ${b.slots} run${b.slots === 1 ? "" : "s"} each`}
                  </small>
                </div>
              </div>
              <Details
                resource={details[b.id]}
                onEdit={
                  details[b.id] ? () => setDescribing(details[b.id]) : undefined
                }
              />
              {b.kind === "servers" && (
                <ul className="builder-servers">
                  {(b.servers ?? []).map((s) => (
                    <li key={s.environmentId}>
                      <span>{s.name}</span>
                      {s.online === false ? (
                        <Status tone="bad">Offline</Status>
                      ) : s.busy > 0 ? (
                        <Status tone="warn">
                          {s.busy} of {b.slots} busy
                        </Status>
                      ) : (
                        <Status tone="good">Idle</Status>
                      )}
                    </li>
                  ))}
                </ul>
              )}
              {b.kind === "aws" &&
                ((b.instances ?? []).length === 0 ? (
                  <p className="muted small">
                    No instances in the last 7 days.
                  </p>
                ) : (
                  <ul className="builder-servers">
                    {(b.instances ?? []).slice(0, 5).map((i) => (
                      <li key={i.id}>
                        <span className="mono">
                          {i.instanceId || "Launching"}
                          {i.spot ? " · Spot" : ""}
                        </span>
                        <span>
                          <Status tone={states[i.state] ?? "unknown"}>
                            {i.state[0].toUpperCase() + i.state.slice(1)}
                          </Status>{" "}
                          <small className="muted">
                            <Ago at={i.launchedAt} />
                          </small>
                        </span>
                        {i.detail && (
                          <small className="builder-detail">{i.detail}</small>
                        )}
                      </li>
                    ))}
                  </ul>
                ))}
              {checks[b.id] && (
                <p role="status">
                  <Status tone={checks[b.id].ok ? "good" : "bad"}>
                    {checks[b.id].message}
                  </Status>
                </p>
              )}
              <div className="button-row">
                <button disabled={busy} onClick={() => void check(b)}>
                  {b.kind === "aws" ? "Check AWS Access" : "Check Servers"}
                </button>
                <button onClick={() => setEditing(b)}>Edit</button>
                <button onClick={() => setRemoving(b)}>Delete</button>
              </div>
            </article>
          ))}
        </div>
      )}
      {editing && (
        <BuilderForm
          builder={editing}
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={() => void load()}
        />
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}?`}
          onClose={() => setRemoving(null)}
        >
          <p>
            Builds and checkouts that use this Build Runner must move first.
            Servers in a pool are not changed.
          </p>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <Button
              busyLabel="Deleting…"
              className="danger"
              disabled={busy}
              onClick={() => remove(removing)}
            >
              Delete
            </Button>
          </div>
        </Modal>
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => void reload()}
        />
      )}
    </>
  );
}
