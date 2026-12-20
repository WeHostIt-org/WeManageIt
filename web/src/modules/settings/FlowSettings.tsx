import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { HardDrive, Network } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import { Facts, bytes } from "../../components/workspace";
import { useSettingsCard } from "./shell";
import { HelpTip } from "../../components/HelpTip";

type Binary = {
  store: "local" | "s3";
  repository?: string;
  prefix?: string;
  maxFileMiB?: number;
  maxRunMiB?: number;
};
type Repository = {
  id: string;
  name: string;
  provider: string;
  bucket: string;
};
type Settings = {
  privateHosts: string[];
  binary: Binary;
  binaryUsage?: { files: number; bytes: number };
  s3Repositories?: Repository[];
};

const path = "/flows/settings";
const keys = ["api:/flows/settings", "api:/backup-repositories"];
const defaults = {
  prefix: "wmi-flow-binary",
  maxFileMiB: 256,
  maxRunMiB: 1024,
};

// Both cards save the whole of the Flow settings, so each sends the other
// card's part as saved now, not as it was loaded.
async function saveSettings(change: (s: Settings) => Settings) {
  const now = await api<Settings>(path);
  const next = change(now);
  return api<Settings>(path, "PUT", {
    privateHosts: next.privateHosts,
    binary: next.binary,
  });
}

// FlowBinaryData is where graph Flows keep the files in their items, and
// how large they may be.
export function FlowBinaryData() {
  const [s, setS] = useState<Settings | null>(null),
    [store, setStore] = useState<"local" | "s3">("local"),
    [repository, setRepository] = useState(""),
    [prefix, setPrefix] = useState(defaults.prefix),
    [maxFile, setMaxFile] = useState(defaults.maxFileMiB),
    [maxRun, setMaxRun] = useState(defaults.maxRunMiB),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function show(v: Settings) {
    setS(v);
    setStore(v.binary.store === "s3" ? "s3" : "local");
    setRepository(v.binary.repository ?? "");
    setPrefix(v.binary.prefix || defaults.prefix);
    setMaxFile(v.binary.maxFileMiB || defaults.maxFileMiB);
    setMaxRun(v.binary.maxRunMiB || defaults.maxRunMiB);
  }
  const load = () => api<Settings>(path).then(show);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const saved = s?.binary;
  const live = useSettingsCard(
    "flow-binary",
    keys,
    load,
    !!saved &&
      (store !== (saved.store === "s3" ? "s3" : "local") ||
        (store === "s3" &&
          (repository !== (saved.repository ?? "") ||
            prefix !== (saved.prefix || defaults.prefix))) ||
        maxFile !== (saved.maxFileMiB || defaults.maxFileMiB) ||
        maxRun !== (saved.maxRunMiB || defaults.maxRunMiB)),
  );
  const title = (
    <h3>
      <HardDrive size={20} />
      Binary Data
    </h3>
  );
  if (!s)
    return (
      <section className="panel" aria-label="Binary Data">
        {title}
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  const repos = s.s3Repositories ?? [];
  const binary = (): Binary =>
    store === "s3"
      ? {
          store,
          repository,
          prefix: prefix.trim(),
          maxFileMiB: maxFile,
          maxRunMiB: maxRun,
        }
      : { store, maxFileMiB: maxFile, maxRunMiB: maxRun };
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await fn();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const test = () =>
    act(async () => {
      const r = await api<{ ok: boolean; message: string }>(
        path + "/binary/test",
        "POST",
        binary(),
      );
      if (r.ok) setNotice(r.message + ".");
      else setError(r.message);
    });
  function submit(e: FormEvent) {
    e.preventDefault();
    void act(async () => {
      show(await saveSettings((now) => ({ ...now, binary: binary() })));
      // What changed meanwhile is in what the save returned.
      if (live.stale) await live.reload();
      setNotice(
        "Saved. New files go to the store chosen; files already kept stay where they are.",
      );
    });
  }
  const repo = repos.find((r) => r.id === repository);
  const usage = s.binaryUsage ?? { files: 0, bytes: 0 };
  return (
    <section className="panel flow-binary" aria-label="Binary Data">
      {title}
      <HelpTip doc="settings.flows" className="muted">
        Files in Flow items are kept encrypted, once for each distinct content,
        and removed when the runs that hold them are pruned.
      </HelpTip>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Facts
        items={[
          ["Files", usage.files.toLocaleString()],
          ["Stored", bytes(usage.bytes)],
          [
            "Store now",
            saved?.store === "s3"
              ? "S3: " +
                (repos.find((r) => r.id === saved.repository)?.name ??
                  "a Backup Repository")
              : "Core's disk",
          ],
        ]}
      />
      <form onSubmit={submit}>
        <div className="seg" role="group" aria-label="Store">
          {(
            [
              ["local", "Core's Disk"],
              ["s3", "S3 Backup Repository"],
            ] as const
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              aria-pressed={store === id}
              className={store === id ? "active" : ""}
              onClick={() => setStore(id)}
            >
              {label}
            </button>
          ))}
        </div>
        {store === "local" ? (
          <HelpTip doc="settings.flows" className="muted small">
            In the flow-binary folder of Core&apos;s data directory.
          </HelpTip>
        ) : (
          <div className="form-grid">
            <Field
              label="Backup Repository"
              keepHint
              hint={
                repos.length
                  ? "Its bucket and access keys are used; rotating its keys rotates them here too."
                  : "Add a Backup Repository of kind S3 first, under Backups."
              }
            >
              <select
                value={repository}
                onChange={(e) => setRepository(e.target.value)}
                disabled={!repos.length}
              >
                <option value="">Choose a repository</option>
                {repos.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name} ({r.bucket})
                  </option>
                ))}
              </select>
            </Field>
            <Field
              helpDoc="settings.flows"
              label="Prefix"
              hint={
                "Files go under this prefix in " +
                (repo ? "the bucket " + repo.bucket : "the bucket") +
                ", beside the repository's own data."
              }
            >
              <input
                value={prefix}
                onChange={(e) => setPrefix(e.target.value)}
                spellCheck={false}
              />
            </Field>
          </div>
        )}
        <div className="form-grid">
          <Field label="Largest File (MiB)" hint="From 1 to 512.">
            <input
              type="number"
              min={1}
              max={512}
              value={maxFile}
              onChange={(e) => setMaxFile(Number(e.target.value))}
            />
          </Field>
          <Field
            label="Files One Run May Write (MiB)"
            hint="From 16 to 8192, in total."
          >
            <input
              type="number"
              min={16}
              max={8192}
              value={maxRun}
              onChange={(e) => setMaxRun(Number(e.target.value))}
            />
          </Field>
        </div>
        <div className="button-row">
          <button
            type="submit"
            disabled={busy || (store === "s3" && !repository)}
          >
            Save
          </button>
          <Button
            busyLabel="Testing…"
            type="button"
            disabled={busy || (store === "s3" && !repository)}
            onClick={() => test()}
          >
            Test Store
          </Button>
        </div>
      </form>
    </section>
  );
}

// FlowPrivateHosts are the hosts on private networks that HTTP Request
// nodes may call without a Credential.
export function FlowPrivateHosts() {
  const [s, setS] = useState<Settings | null>(null),
    [hosts, setHosts] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function show(v: Settings) {
    setS(v);
    setHosts(v.privateHosts.join("\n"));
  }
  const load = () => api<Settings>(path).then(show);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const list = hosts
    .split("\n")
    .map((h) => h.trim())
    .filter(Boolean);
  const live = useSettingsCard(
    "flow-hosts",
    keys,
    load,
    !!s && list.join("\n") !== s.privateHosts.join("\n"),
  );
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      show(await saveSettings((now) => ({ ...now, privateHosts: list })));
      if (live.stale) await live.reload();
      setNotice("Saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel" aria-label="Private Hosts">
      <h3>
        <Network size={20} />
        Private Hosts
      </h3>
      <HelpTip doc="settings.flows" className="muted">
        HTTP Request nodes without a Credential may not call private, loopback
        or link-local addresses, except these hosts. Cloud metadata addresses
        are always refused.
      </HelpTip>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {s ? (
        <form onSubmit={submit}>
          <Field
            label="Allowed Private Hosts"
            keepHint
            hint="One per line, without ports or paths; at most 50."
          >
            <textarea
              rows={4}
              value={hosts}
              spellCheck={false}
              onChange={(e) => setHosts(e.target.value)}
            />
          </Field>
          <div className="button-row">
            <button type="submit" disabled={busy}>
              Save
            </button>
          </div>
        </form>
      ) : (
        !error && <LoadingPlaceholder label="Loading…" kind="card" />
      )}
    </section>
  );
}
