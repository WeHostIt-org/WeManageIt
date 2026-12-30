import { useEffect, useMemo, useState, type FormEvent } from "react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ReviewStep, useReview } from "../../components/ReviewStep";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { api, message, type Environment } from "../../lib/api";
import { isEngine, useList } from "../../lib/liststate";
import {
  allAccepted,
  defaults,
  RiskList,
  RisksAhead,
  Signed,
  VariableFields,
} from "./fields";
import {
  askedFor,
  noOptions,
  registrable,
  servers as databaseServers,
  stackName,
  type AppDetail,
  type Card,
  type Installation,
  type Manifest,
  type Options,
  type Plan,
  type Wiring,
} from "./types";

type Body = {
  environmentId: string;
  name: string;
  values: Record<string, string>;
  options: Options;
};

// InstallDialog asks where and how to run an app, shows what that would do,
// and installs it.
export default function InstallDialog({
  card,
  environments,
  installed,
  onClose,
  onStarted,
}: {
  card: Card;
  environments: Environment[];
  installed: Installation[];
  onClose: () => void;
  onStarted: (id: string, jobId: string, text: string) => void;
}) {
  const servers = useMemo(() => environments.filter(isEngine), [environments]);
  const [app, setApp] = useState<AppDetail | null>(null),
    [server, setServer] = useState(servers[0]?.id ?? ""),
    [name, setName] = useState(""),
    [values, setValues] = useState<Record<string, string>>({}),
    [accept, setAccept] = useState<string[]>([]),
    [options, setOptions] = useState<Options>(() => noOptions()),
    [wiring, setWiring] = useState<Wiring | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const review = useReview<Body, Plan>();
  const path = `/app-catalog/apps/${encodeURIComponent(card.source)}/${encodeURIComponent(card.id)}`;
  useEffect(() => {
    let live = true;
    api<AppDetail>(path).then(
      (a) => {
        if (!live) return;
        setApp(a);
        setValues(defaults(a.manifest.variables));
        setName(
          stackName(
            a.id,
            installed.map((i) => i.name),
          ),
        );
      },
      (e) => live && setError(message(e)),
    );
    return () => {
      live = false;
    };
    // The app is read once, when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path]);
  useEffect(() => {
    if (!server) return;
    let live = true;
    api<Wiring>(
      "/app-catalog/options?environmentId=" + encodeURIComponent(server),
    ).then(
      (w) => {
        if (!live) return;
        setWiring(w);
        // A database server runs on the server chosen before.
        setOptions((o) => ({
          ...o,
          address: w.address,
          database: noOptions().database,
        }));
      },
      (e) => live && setError(message(e)),
    );
    return () => {
      live = false;
    };
  }, [server]);

  async function ask(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setAccept([]);
    try {
      await review.open({ environmentId: server, name, values, options }, (b) =>
        api<Plan>(path + "/review", "POST", b),
      );
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function install() {
    if (!review.step) return;
    setBusy(true);
    setError("");
    try {
      const r = await api<{ id: string; jobId: string }>(
        path + "/install",
        "POST",
        { ...review.step.body, accept, reviewed: review.step.review.reviewed },
      );
      onStarted(r.id, r.jobId, `Installing ${card.name}.`);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const m = app?.manifest;
  const asked = m
    ? askedFor(m, options.sso.provider, options.database.install)
    : [];
  return (
    <Modal title={"Install " + card.name} onClose={onClose} wide>
      {review.step && (
        <ReviewStep
          review={review.step.review}
          busyLabel="Starting…"
          busy={busy}
          error={error}
          onBack={() => {
            setError("");
            review.close();
          }}
          ready={allAccepted(review.step.review, accept)}
          onConfirm={() => void install()}
        >
          <RiskList
            risks={review.step.review.risks}
            accepted={accept}
            onChange={setAccept}
          />
        </ReviewStep>
      )}
      {!app || !m ? (
        error ? (
          <ErrorBox error={error} stay />
        ) : (
          <LoadingPlaceholder kind="dialog" label="Loading the app…" />
        )
      ) : (
        <form
          onSubmit={ask}
          className="fleet-form"
          hidden={review.step !== null}
        >
          <ErrorBox error={error} />
          <p>{m.description || m.summary}</p>
          <p className="help-text">
            <Signed signed={app.signed} /> {app.catalog}, version {app.version}
          </p>
          <RisksAhead inspection={app.inspection} />
          {servers.length === 0 && <p>Add a Docker server first.</p>}
          <div className="form-grid">
            <Field label="Server">
              <select
                value={server}
                onChange={(e) => setServer(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Name"
              hint="Lower-case letters, digits, dashes and underscores. The Stack gets this name."
              helpDoc="appcatalog"
            >
              <input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          </div>
          {asked.length > 0 && (
            <fieldset className="fleet-rules">
              <legend>Settings</legend>
              <VariableFields
                list={asked}
                values={values}
                onChange={setValues}
              />
            </fieldset>
          )}
          <WiringFields
            manifest={m}
            wiring={wiring}
            options={options}
            onChange={setOptions}
          />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy || !server}>
              {busy ? "Checking…" : "Review"}
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function WiringFields({
  manifest: m,
  wiring,
  options,
  onChange,
}: {
  manifest: Manifest;
  wiring: Wiring | null;
  options: Options;
  onChange: (o: Options) => void;
}) {
  const set = (o: Partial<Options>) => onChange({ ...options, ...o });
  const d = options.domain;
  const domain = (x: Partial<Options["domain"]>) =>
    set({ domain: { ...d, ...x } });
  const hasData =
    (m.backup.volumes ?? []).length + (m.backup.dumps ?? []).length > 0;
  const repositories = useList<{ id: string; name: string }[]>(
    wiring?.backups && hasData ? "/backup-repositories" : null,
  );
  const databases = databaseServers(m, wiring);
  const check = (label: string, on: boolean, change: (on: boolean) => void) => (
    <label className="check">
      <input
        type="checkbox"
        checked={on}
        onChange={(e) => change(e.target.checked)}
      />
      {label}
    </label>
  );
  return (
    <fieldset className="fleet-rules">
      <legend>Set Up Around It</legend>
      {m.web && (
        <div className="form-grid">
          <Field
            label="Server Address"
            hint="The host name or IP address people, and your proxy, reach this server at."
            helpDoc="appcatalog"
          >
            <input
              value={options.address}
              onChange={(e) => set({ address: e.target.value })}
            />
          </Field>
          <Field label="Domain">
            <select
              value={d.mode}
              onChange={(e) =>
                domain({
                  mode: e.target.value as Options["domain"]["mode"],
                  router: d.router || wiring?.routers[0]?.id || "",
                })
              }
            >
              <option value="none">No Domain</option>
              {wiring && wiring.routers.length > 0 && (
                <option value="router">Through a Proxy</option>
              )}
              <option value="labels">Through Traefik Labels</option>
            </select>
          </Field>
          {d.mode !== "none" && (
            <Field label="Host Name">
              <input
                required
                placeholder={m.id + ".example.com"}
                value={d.host}
                onChange={(e) => domain({ host: e.target.value })}
              />
            </Field>
          )}
          {d.mode === "router" && (
            <Field label="Proxy">
              <select
                value={d.router}
                onChange={(e) => domain({ router: e.target.value })}
              >
                {wiring?.routers.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                    {r.label && ` (${r.label})`}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {d.mode === "labels" && (
            <>
              <Field
                label="Proxy Network"
                hint="The Docker network Traefik is on. It must exist on this server."
                helpDoc="appcatalog"
              >
                <input
                  required
                  value={d.network}
                  onChange={(e) => domain({ network: e.target.value })}
                />
              </Field>
              <Field label="Entry Point">
                <input
                  placeholder="websecure"
                  value={d.entryPoint}
                  onChange={(e) => domain({ entryPoint: e.target.value })}
                />
              </Field>
              <Field
                label="Certificate Resolver"
                hint="Leave empty when the entry point has a default certificate."
                helpDoc="appcatalog"
              >
                <input
                  value={d.certResolver}
                  onChange={(e) => domain({ certResolver: e.target.value })}
                />
              </Field>
            </>
          )}
        </div>
      )}
      {registrable(m) && (wiring?.providers ?? []).length > 0 && (
        <div className="form-grid">
          <Field
            label="Single Sign-On"
            hint={
              m.sso?.fills
                ? "The identity provider makes a client for the app, and the app starts with it."
                : "The identity provider makes a client for the app. You enter it in the app afterwards."
            }
            helpDoc="appcatalog"
          >
            <select
              value={options.sso.provider}
              onChange={(e) => set({ sso: { provider: e.target.value } })}
            >
              <option value="">Set It Up Yourself</option>
              {wiring?.providers.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                  {p.label && ` (${p.label})`}
                </option>
              ))}
            </select>
          </Field>
        </div>
      )}
      {databases.length > 0 && (
        <div className="form-grid">
          <Field
            label="Database"
            hint="On a shared server the app gets a database and a user of its own, and cannot reach the others."
            helpDoc="appcatalog"
          >
            <select
              value={options.database.install}
              onChange={(e) =>
                set({
                  database: { ...options.database, install: e.target.value },
                })
              }
            >
              <option value="">Its Own</option>
              {databases.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name} ({s.app})
                </option>
              ))}
            </select>
          </Field>
        </div>
      )}
      {wiring?.backups && hasData && (
        <div className="form-grid">
          <Field
            label="Back Up To"
            hint="Makes a backup policy for the app's volumes and databases."
            helpDoc="appcatalog"
          >
            <select
              value={options.backup.repositoryId}
              onChange={(e) =>
                set({
                  backup: { ...options.backup, repositoryId: e.target.value },
                })
              }
            >
              <option value="">No Backup</option>
              {(repositories.data ?? []).map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
          {options.backup.repositoryId && (
            <Field label="Schedule" hint="Cron, in UTC." helpDoc="appcatalog">
              <input
                value={options.backup.schedule}
                onChange={(e) =>
                  set({
                    backup: { ...options.backup, schedule: e.target.value },
                  })
                }
              />
            </Field>
          )}
        </div>
      )}
      {m.web &&
        wiring?.monitors &&
        check(
          "Monitor its address from Status",
          options.monitor.enabled,
          (enabled) => set({ monitor: { ...options.monitor, enabled } }),
        )}
      {m.web &&
        check("Show it on the Start page", options.tile, (tile) =>
          set({ tile }),
        )}
      {check(
        "Limit the memory and processor of services without limits",
        options.limits,
        (limits) => set({ limits }),
      )}
    </fieldset>
  );
}
