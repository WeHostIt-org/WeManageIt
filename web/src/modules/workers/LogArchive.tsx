import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { Archive as ArchiveIcon } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { Ago, Facts, Status } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Archive = {
  enabled: boolean;
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  pathStyle: boolean;
  accessKey: string;
  hasSecret: boolean;
  through: string | null;
  lastRun: string | null;
  objects: number;
  error: string;
  version: number;
};

// LogArchive copies each complete hour of service logs to S3-compatible
// storage, before retention removes it from the database.
export function LogArchive() {
  const [a, setA] = useState<Archive | null>(null),
    [form, setForm] = useState({
      endpoint: "",
      region: "us-east-1",
      bucket: "",
      prefix: "",
      pathStyle: false,
      accessKey: "",
      secretKey: "",
    }),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function show(v: Archive) {
    setA(v);
    setForm({
      endpoint: v.endpoint,
      region: v.region || "us-east-1",
      bucket: v.bucket,
      prefix: v.prefix,
      pathStyle: v.pathStyle,
      accessKey: v.accessKey,
      secretKey: "",
    });
  }
  useEffect(() => {
    void api<Archive>("/service-logs/archive")
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  if (!a)
    return (
      <section className="panel log-archive" aria-label="Archive">
        <h3>
          <ArchiveIcon size={18} />
          Archive to S3
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" />
        )}
      </section>
    );
  async function act(fn: () => Promise<Archive>, done: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      show(await fn());
      setNotice(done);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = (enabled: boolean) =>
    act(
      () =>
        api<Archive>("/service-logs/archive", "PUT", {
          ...form,
          enabled,
          version: a.version,
        }),
      enabled
        ? "Archiving is on. Complete hours are written within ten minutes."
        : "Archiving is off. Retention deletes old lines as before.",
    );
  function submit(e: FormEvent) {
    e.preventDefault();
    void save(a!.enabled);
  }
  const set = (k: keyof typeof form, v: string | boolean) =>
    setForm({ ...form, [k]: v });
  return (
    <section className="panel log-archive" aria-label="Archive">
      <h3>
        <ArchiveIcon size={18} />
        Archive to S3
      </h3>
      <HelpTip doc="workers" className="muted small">
        Each complete hour becomes one object,{" "}
        <code>
          {(form.prefix ? form.prefix + "/" : "") +
            "service-logs/YYYY/MM/DD/HH.jsonl.gz"}
        </code>{" "}
        (UTC, gzip-compressed JSON lines), written before retention deletes the
        lines here.
      </HelpTip>
      <p>
        {!a.enabled ? (
          <Status tone="neutral">Off</Status>
        ) : a.error ? (
          <Status tone="bad">Failing: {a.error}</Status>
        ) : (
          <Status tone="good">Archiving to {a.bucket}</Status>
        )}
      </p>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {a.enabled && (
        <Facts
          items={[
            ["Archived through", a.through ? formatDateTime(a.through) : "—"],
            ["Last run", a.lastRun ? <Ago at={a.lastRun} /> : "Not yet"],
            ["Objects written", String(a.objects)],
          ]}
        />
      )}
      <form onSubmit={submit}>
        <div className="form-grid">
          <Field
            helpDoc="workers"
            label="Endpoint"
            hint="Such as https://s3.eu-west-1.amazonaws.com, or your MinIO or R2 address."
          >
            <input
              value={form.endpoint}
              onChange={(e) => set("endpoint", e.target.value)}
              spellCheck={false}
            />
          </Field>
          <Field label="Region">
            <input
              value={form.region}
              onChange={(e) => set("region", e.target.value)}
            />
          </Field>
          <Field label="Bucket">
            <input
              value={form.bucket}
              onChange={(e) => set("bucket", e.target.value)}
              spellCheck={false}
            />
          </Field>
          <Field label="Prefix" hint="Optional folder inside the bucket.">
            <input
              value={form.prefix}
              onChange={(e) => set("prefix", e.target.value)}
              spellCheck={false}
            />
          </Field>
          <Field label="Access key">
            <input
              value={form.accessKey}
              onChange={(e) => set("accessKey", e.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <Field
            helpDoc="workers"
            label="Secret key"
            hint={
              a.hasSecret
                ? "Stored encrypted. Leave empty to keep it."
                : "Stored encrypted and never shown again."
            }
          >
            <input
              type="password"
              value={form.secretKey}
              onChange={(e) => set("secretKey", e.target.value)}
              autoComplete="new-password"
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.pathStyle}
            onChange={(e) => set("pathStyle", e.target.checked)}
          />
          Path-style addresses (MinIO and most self-hosted storage)
        </label>
        <div className="form-actions">
          {a.enabled && (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void act(
                  () => api<Archive>("/service-logs/archive/run", "POST"),
                  "Archived every complete hour.",
                )
              }
            >
              Archive Now
            </button>
          )}
          {a.enabled ? (
            <>
              <button
                type="button"
                disabled={busy}
                onClick={() => void save(false)}
              >
                Turn Off
              </button>
              <button type="submit" disabled={busy}>
                Save
              </button>
            </>
          ) : (
            <Button
              busyLabel="Testing…"
              type="button"
              disabled={busy || !form.endpoint || !form.bucket}
              onClick={() => save(true)}
            >
              Test and Turn On
            </Button>
          )}
        </div>
      </form>
    </section>
  );
}
