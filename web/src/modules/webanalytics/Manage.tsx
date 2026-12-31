// Web Analytics' site settings, install steps, share links and import.
import { useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  count,
  listOf,
  serverExample,
  settingsOf,
  snippet,
  type Funnel,
  type Goal,
  type Share,
  type Site,
  type SiteList,
  type SiteSecret,
  type SiteSettings,
} from "./model";

const zones: string[] =
  typeof Intl.supportedValuesOf === "function"
    ? ["UTC", ...Intl.supportedValuesOf("timeZone").filter((z) => z !== "UTC")]
    : ["UTC"];

const noGoal: Goal = { name: "", kind: "page", match: "" };

// GoalFields are a goal, or a step of a funnel.
function GoalFields({
  goal: g,
  what,
  number,
  onChange,
  onRemove,
}: {
  goal: Goal;
  what: "Goal" | "Step";
  number: number;
  onChange: (next: Partial<Goal>) => void;
  onRemove?: () => void;
}) {
  return (
    <div className="wa-goal">
      <label>
        <span>{what} Name</span>
        <input
          required
          maxLength={80}
          value={g.name}
          onChange={(e) => onChange({ name: e.target.value })}
        />
      </label>
      <label>
        <span>Reached By</span>
        <select
          value={g.kind}
          onChange={(e) => onChange({ kind: e.target.value as Goal["kind"] })}
        >
          <option value="page">Page</option>
          <option value="event">Event</option>
        </select>
      </label>
      <label>
        <span>{g.kind === "page" ? "Path" : "Event Name"}</span>
        <input
          required
          maxLength={300}
          value={g.match}
          onChange={(e) => onChange({ match: e.target.value })}
        />
      </label>
      {onRemove && (
        <button
          type="button"
          aria-label={`Remove ${what} ${g.name || number}`}
          onClick={onRemove}
        >
          Remove
        </button>
      )}
    </div>
  );
}

export function Settings({
  title,
  settings,
  tenant,
  admin,
  servers,
  onClose,
  onSave,
  onRemove,
}: {
  title: string;
  settings: SiteSettings;
  tenant: boolean;
  admin: boolean;
  servers?: Environment[];
  onClose: () => void;
  onSave: (s: SiteSettings) => Promise<void>;
  onRemove?: () => Promise<void>;
}) {
  const [f, setF] = useState<SiteSettings>(() => settingsOf(settings as Site)),
    [domains, setDomains] = useState(settings.domains.join(", ")),
    [params, setParams] = useState(settings.keepQuery.join(", ")),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (next: Partial<SiteSettings>) => setF({ ...f, ...next });
  const goal = (i: number, next: Partial<Goal>) =>
    set({ goals: f.goals.map((g, n) => (n === i ? { ...g, ...next } : g)) });
  const funnel = (i: number, next: Partial<Funnel>) =>
    set({
      funnels: f.funnels.map((x, n) => (n === i ? { ...x, ...next } : x)),
    });
  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    try {
      await work();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  };
  return (
    <Modal title={title} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void run(() =>
            onSave({
              ...f,
              domains: listOf(domains),
              keepQuery: listOf(params),
            }),
          );
        }}
      >
        <Field label="Name" required>
          <input
            required
            maxLength={80}
            value={f.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field
          label="Domains"
          hint="Such as example.com, separated by commas. Names below a domain, such as www.example.com, count too. Pages anywhere else are refused."
          required
        >
          <input
            required
            value={domains}
            onChange={(e) => setDomains(e.target.value)}
          />
        </Field>
        <Field label="Time Zone" hint="Where the site's days begin.">
          <select
            value={f.timezone}
            onChange={(e) => set({ timezone: e.target.value })}
          >
            {!zones.includes(f.timezone) && (
              <option value={f.timezone}>{f.timezone}</option>
            )}
            {zones.map((z) => (
              <option key={z} value={z}>
                {z}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Keep Visits For (Months)"
          hint="1 to 60. Older visits are deleted."
        >
          <input
            type="number"
            min={1}
            max={60}
            required
            value={f.keepMonths}
            onChange={(e) => set({ keepMonths: Number(e.target.value) })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={f.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Count visits
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={f.respectSignals}
            onChange={(e) => set({ respectSignals: e.target.checked })}
          />
          Do not count browsers that send Do Not Track or Global Privacy Control
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={f.adClicks}
            onChange={(e) => set({ adClicks: e.target.checked })}
          />
          <span>
            Keep Ad Clicks
            <small>
              Keeps the ID an ad network puts on the link that began a visit, so
              Advertising can say which ad led to a goal. The network may be
              able to tell who clicked, so say so in your privacy notice.
            </small>
          </span>
        </label>
        <Field
          label="Query Parameters to Keep (Optional)"
          hint="Such as page, separated by commas. All others are dropped before anything is stored. Parameters that may hold a secret or say who someone is cannot be kept."
        >
          <input value={params} onChange={(e) => setParams(e.target.value)} />
        </Field>
        <fieldset>
          <legend>Goals</legend>
          <p className="muted small">
            A page someone reached, or an event your site sent. A * at the end
            matches whatever follows.
          </p>
          {f.goals.map((g, i) => (
            <GoalFields
              key={i}
              goal={g}
              what="Goal"
              number={i + 1}
              onChange={(next) => goal(i, next)}
              onRemove={() => set({ goals: f.goals.filter((_, n) => n !== i) })}
            />
          ))}
          <button
            type="button"
            onClick={() =>
              set({
                goals: [...f.goals, noGoal],
              })
            }
          >
            <Plus size={16} aria-hidden="true" />
            Add Goal
          </button>
        </fieldset>
        <fieldset>
          <legend>Funnels</legend>
          <p className="muted small">
            Steps that visits go through in order, such as a shop, its cart and
            a payment.
          </p>
          {f.funnels.map((x, i) => {
            const steps = (next: Goal[]) => funnel(i, { steps: next });
            return (
              <div
                className="wa-funnel"
                role="group"
                aria-label={`Funnel ${x.name || i + 1}`}
                key={i}
              >
                <div className="wa-goal">
                  <label>
                    <span>Funnel Name</span>
                    <input
                      required
                      maxLength={80}
                      value={x.name}
                      onChange={(e) => funnel(i, { name: e.target.value })}
                    />
                  </label>
                  <button
                    type="button"
                    aria-label={`Remove Funnel ${x.name || i + 1}`}
                    onClick={() =>
                      set({ funnels: f.funnels.filter((_, n) => n !== i) })
                    }
                  >
                    Remove
                  </button>
                </div>
                {x.steps.map((g, n) => (
                  <GoalFields
                    key={n}
                    goal={g}
                    what="Step"
                    number={n + 1}
                    onChange={(next) =>
                      steps(
                        x.steps.map((o, k) =>
                          k === n ? { ...o, ...next } : o,
                        ),
                      )
                    }
                    onRemove={
                      x.steps.length > 2
                        ? () => steps(x.steps.filter((_, k) => k !== n))
                        : undefined
                    }
                  />
                ))}
                {x.steps.length < 10 && (
                  <button
                    type="button"
                    onClick={() => steps([...x.steps, noGoal])}
                  >
                    <Plus size={16} aria-hidden="true" />
                    Add Step
                  </button>
                )}
              </div>
            );
          })}
          {f.funnels.length < 20 && (
            <button
              type="button"
              onClick={() =>
                set({
                  funnels: [
                    ...f.funnels,
                    { name: "", steps: [noGoal, noGoal] },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" />
              Add Funnel
            </button>
          )}
        </fieldset>
        {!tenant && (
          <Field
            label="Report"
            hint="Sent to the Alerters whose rules take the Web Analytics Report."
          >
            <select
              value={f.report}
              onChange={(e) =>
                set({ report: e.target.value as SiteSettings["report"] })
              }
            >
              <option value="off">Do Not Send</option>
              <option value="weekly">Every Monday</option>
              <option value="monthly">On the First of the Month</option>
            </select>
          </Field>
        )}
        {admin && servers && (
          <>
            <Field
              label="Count Pages From"
              hint="The script counts what browsers do. An access log needs nothing in the pages, but cannot see visits a cache answers."
            >
              <select
                value={f.logServer}
                onChange={(e) =>
                  set({ logServer: e.target.value, logPath: "" })
                }
              >
                <option value="">The Script</option>
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    Access Log on {s.name}
                  </option>
                ))}
              </select>
            </Field>
            {f.logServer && (
              <Field
                label="Access Log File (Optional)"
                hint="Traefik's access log in JSON, below /var/log, /opt or /srv. Empty looks in the usual places."
              >
                <input
                  value={f.logPath}
                  onChange={(e) => set({ logPath: e.target.value })}
                />
              </Field>
            )}
          </>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          {onRemove && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={async () => {
                await run(onRemove);
                setBusy(false);
              }}
            >
              Remove Site
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Save Site
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function Secret({
  site,
  onClose,
}: {
  site: SiteSecret;
  onClose: () => void;
}) {
  return (
    <Modal title="The Site's Server Secret" onClose={onClose}>
      <p>
        Only needed to send events from the site&apos;s own server. The script
        in the pages works without it.
      </p>
      <Field label="Secret" hint="Shown once." keepHint>
        <input
          readOnly
          value={site.secret}
          onFocus={(e) => e.target.select()}
        />
      </Field>
      <div className="form-actions">
        <button type="button" className="primary" onClick={onClose}>
          Done
        </button>
      </div>
    </Modal>
  );
}

export function Install({
  site,
  onRotate,
}: {
  site: Site;
  onRotate: () => Promise<void>;
}) {
  return (
    <div className="wa-stack">
      <Panel title="In the Site's Pages">
        <p>
          Put this line in the head of every page. It sets no cookie and stores
          nothing in the browser.
        </p>
        <pre className="wa-code">
          <code>{snippet(location.origin, site)}</code>
        </pre>
        <p>
          Pages, outbound links and downloads count on their own. Count anything
          else by name:
        </p>
        <pre className="wa-code">
          <code>{`wmiAnalytics("signup")`}</code>
        </pre>
        <p className="muted small">
          A site with a content security policy needs {location.origin} in
          script-src and connect-src. Never put a name, an email address or an
          account number in an event&apos;s name.
        </p>
      </Panel>
      <Panel
        title="From the Site's Server"
        action={
          <button
            type="button"
            onClick={async () => {
              if (
                await confirmAction({
                  title: `Rotate the secret of “${site.name}”?`,
                  body: "The old secret stops working at once. The site's server needs the new one.",
                  confirmLabel: "Rotate Secret",
                })
              )
                await onRotate();
            }}
          >
            Rotate Secret
          </button>
        }
      >
        <p>
          The visitor&apos;s address and user agent are used once, to tell
          visitors apart for a day, and are never stored.
        </p>
        <pre className="wa-code">
          <code>{serverExample(location.origin, site)}</code>
        </pre>
      </Panel>
    </div>
  );
}

export function Sharing({
  base,
  list,
  reload,
}: {
  base: string;
  list: SiteList;
  reload: () => void;
}) {
  const read = useList<Share[]>(base + "/shares");
  const [name, setName] = useState(""),
    [days, setDays] = useState(30),
    [adding, setAdding] = useState(false),
    [link, setLink] = useState(""),
    [error, setError] = useState(""),
    [imported, setImported] = useState("");
  const run = async (work: () => Promise<unknown>) => {
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    }
  };
  const add = (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      <Plus size={17} aria-hidden="true" />
      New Share Link
    </button>
  );
  return (
    <div className="wa-stack">
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading share links…"
        empty={
          <Empty title="No Share Links" action={add}>
            A share link shows this site&apos;s report to anyone who has it,
            without signing in, until it expires.
          </Empty>
        }
      >
        <Panel title="Share Links" action={add} flush>
          <TableWrap label="Share links">
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Expires</th>
                  <th scope="col">Made By</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {read.data?.map((s) => (
                  <tr key={s.id}>
                    <th scope="row">{s.name}</th>
                    <td>
                      {new Date(s.expiresAt) < new Date()
                        ? "Expired"
                        : formatDate(s.expiresAt)}
                    </td>
                    <td>{s.createdBy}</td>
                    <td>
                      <RowMenu
                        label={`Actions for ${s.name}`}
                        actions={[
                          {
                            label: "Remove Link",
                            danger: true,
                            onSelect: async () => {
                              if (
                                await confirmAction({
                                  title: `Remove “${s.name}”?`,
                                  body: "The link stops working at once.",
                                  confirmLabel: "Remove Link",
                                  danger: true,
                                })
                              )
                                await run(async () => {
                                  await api(`${base}/shares/${s.id}`, "DELETE");
                                  void read.reload();
                                });
                            },
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      </ListState>
      <Panel title="Import Earlier Numbers">
        <p>
          Choose a CSV file from another tool with a date column and visitors or
          page views, and optionally a page, source, country or device. Days
          this site already counts itself are skipped.
        </p>
        <Field label="CSV File">
          <input
            type="file"
            accept=".csv,text/csv"
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (file)
                void run(async () => {
                  setImported("");
                  const r = await api<{ rows: number; skipped: number }>(
                    base + "/import",
                    "POST",
                    file,
                  );
                  setImported(
                    `${count(r.rows)} rows imported, ${count(r.skipped)} skipped.`,
                  );
                  reload();
                });
            }}
          />
        </Field>
        <p role="status">{imported}</p>
        <p className="muted small">
          {count(list.imported)} of {count(list.importRows)} rows used by the
          imports of every site here.
        </p>
      </Panel>
      {adding && (
        <Modal title="New Share Link" onClose={() => setAdding(false)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                const s = await api<{ path: string }>(
                  base + "/shares",
                  "POST",
                  { name, days },
                );
                setLink(location.origin + s.path);
                setAdding(false);
                setName("");
                void read.reload();
              });
            }}
          >
            <Field label="Name" hint="Who the link is for." required>
              <input
                required
                maxLength={80}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field label="Works For (Days)" hint="1 to 365.">
              <input
                type="number"
                min={1}
                max={365}
                required
                value={days}
                onChange={(e) => setDays(Number(e.target.value))}
              />
            </Field>
            <ErrorBox error={error} />
            <div className="form-actions">
              <button type="button" onClick={() => setAdding(false)}>
                Cancel
              </button>
              <button type="submit" className="primary">
                Make Link
              </button>
            </div>
          </form>
        </Modal>
      )}
      {link && (
        <Modal title="Your Share Link" onClose={() => setLink("")}>
          <p>Anyone with this link can read the site&apos;s report.</p>
          <Field label="Link" hint="Shown once." keepHint>
            <input readOnly value={link} onFocus={(e) => e.target.select()} />
          </Field>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              onClick={() => setLink("")}
            >
              Done
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
