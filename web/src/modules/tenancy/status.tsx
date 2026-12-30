// The tenant's public status page (docs/STATUS-PAGES.md, "Inside a Tenant"): what
// visitors read, the services Core checks for it, updates and domains.
import { useState, type FormEvent } from "react";
import {
  ExternalLink,
  Megaphone,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { CopyValue } from "./brand";

export type StatusService = {
  id: string;
  name: string;
  address: string;
  keyword: string;
  showAddress: boolean;
  paused: boolean;
  version: number;
  status: string;
  problem: string;
  lastCheck: string | null;
  latencyMs: number | null;
  uptime90: number | null;
  days: { day: string; up: number; down: number }[];
};
export type StatusUpdate = {
  id: string;
  title: string;
  state: string;
  monitorIds: string[];
  startedAt: string;
  resolvedAt: string | null;
  version: number;
  updates: { id: number; state: string; body: string; at: string }[];
};
export type StatusDomain = {
  id: string;
  hostname: string;
  auto: boolean;
  state: string;
  record: string;
  token: string;
  target: string;
  proved: boolean;
  reached: boolean;
  checkedAt: string | null;
};
export type StatusPage = {
  address: string;
  title: string;
  description: string;
  published: boolean;
  noIndex: boolean;
  version: number;
  services: StatusService[];
  updates: StatusUpdate[];
  domains: StatusDomain[];
};

const base = "/tenant/status-page";

/** serviceState is a service's state in words. */
export function serviceState(s: Pick<StatusService, "status" | "problem">): {
  tone: "good" | "bad" | "warn" | "neutral";
  text: string;
} {
  const why = s.problem ? `: ${s.problem}` : "";
  switch (s.status) {
    case "up":
      return { tone: "good", text: "Working" };
    case "down":
      return { tone: "bad", text: "Down" + why };
    case "pending":
      return { tone: "warn", text: "Failing" + why };
    case "paused":
      return { tone: "neutral", text: "Paused" };
  }
  return { tone: "neutral", text: "Not Checked Yet" };
}

/** uptimeText never rounds a failure up to 100 %. */
export function uptimeText(share: number | null) {
  if (share === null) return "No checks yet";
  const p = Math.floor(share * 10000) / 100;
  return `${p.toFixed(2)}%`;
}

const states: Record<string, string> = {
  investigating: "Investigating",
  identified: "Identified",
  monitoring: "Monitoring",
  resolved: "Resolved",
};

/** nextStep says what a domain still needs, "" when it works. */
export function nextStep(d: StatusDomain) {
  if (d.state === "verified") return "";
  if (!d.checkedAt)
    return "Create the two records at your DNS provider, then select Check Now.";
  if (!d.proved && !d.reached)
    return "Neither record was found yet. DNS changes can take an hour.";
  if (!d.proved) return "The TXT record was not found yet.";
  return "The TXT record is right, but requests for the name do not arrive here yet. Check the CNAME record.";
}

type Dialog =
  | { kind: "service"; service?: StatusService }
  | { kind: "update"; update?: StatusUpdate }
  | { kind: "domain" };

/** manage shows what only Owners and Admins may do, write what Operators
 * may (the server checks the same). */
export default function TenantStatusPage({
  manage,
  write,
}: {
  manage: boolean;
  write: boolean;
}) {
  const read = useList<StatusPage>(base),
    [dialog, setDialog] = useState<Dialog | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [checking, setChecking] = useState("");
  const done = (text = "") => {
    setDialog(null);
    setNotice(text);
    void read.reload();
  };
  async function send(path: string, method: string, text = "") {
    try {
      await api(base + path, method);
      setError("");
      done(text);
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(
    what: string,
    name: string,
    path: string,
    body: string,
  ) {
    if (
      await confirmAction({
        title: `Remove “${name}”?`,
        body,
        confirmLabel: `Remove ${what}`,
        danger: true,
      })
    )
      await send(path, "DELETE");
  }
  const data = read.data;
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <ListState read={read} loading="Loading the status page…" empty={null}>
        {data && (
          <>
            <div className="tenancy-actions tenancy-status-head">
              <p className="muted">
                A public page for your customers, with your logo and colors.
              </p>
              {data.published && (
                <a
                  className="button"
                  href={data.address}
                  target="_blank"
                  rel="noreferrer"
                >
                  <ExternalLink size={16} aria-hidden="true" /> View Page
                </a>
              )}
              {write && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setDialog({ kind: "update" })}
                >
                  <Megaphone size={16} aria-hidden="true" /> Post an Update
                </button>
              )}
            </div>
            <PagePanel
              key={data.version}
              page={data}
              manage={manage}
              onSaved={done}
            />
            <section
              className="panel tenancy-panel"
              aria-labelledby="status-services"
            >
              <div className="tenancy-panel-head">
                <h2 id="status-services">Services</h2>
                {write && (
                  <button
                    type="button"
                    onClick={() => setDialog({ kind: "service" })}
                  >
                    <Plus size={16} aria-hidden="true" /> Add Service
                  </button>
                )}
              </div>
              <p className="muted">Checked from the platform every minute.</p>
              {data.services.length === 0 ? (
                <Empty title="No Services">
                  {write
                    ? "Select Add Service to check your first website or port."
                    : "Nothing is checked yet."}
                </Empty>
              ) : (
                <TableWrap label="Services">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Service</th>
                        <th scope="col">Checks</th>
                        <th scope="col">Now</th>
                        <th scope="col">Last 90 Days</th>
                        {write && <th scope="col">Actions</th>}
                      </tr>
                    </thead>
                    <tbody>
                      {data.services.map((s) => {
                        const st = serviceState(s);
                        return (
                          <tr key={s.id}>
                            <th scope="row">{s.name}</th>
                            <td>
                              <span className="tenancy-status-address">
                                {s.address}
                              </span>
                              {s.keyword && (
                                <div className="muted small">
                                  Looks for “{s.keyword}”
                                </div>
                              )}
                            </td>
                            <td>
                              <Status tone={st.tone}>{st.text}</Status>
                              {s.lastCheck && !s.paused && (
                                <div className="muted small">
                                  <Ago at={s.lastCheck} />
                                </div>
                              )}
                            </td>
                            <td>{uptimeText(s.uptime90)}</td>
                            {write && (
                              <td>
                                <ActionGroup
                                  target={s.name}
                                  main={[
                                    {
                                      label: "Edit",
                                      icon: Pencil,
                                      onSelect: () =>
                                        setDialog({
                                          kind: "service",
                                          service: s,
                                        }),
                                    },
                                  ]}
                                  more={[
                                    {
                                      label: "Remove Service",
                                      icon: Trash2,
                                      danger: true,
                                      onSelect: () =>
                                        void remove(
                                          "Service",
                                          s.name,
                                          "/services/" + s.id,
                                          "Its checks stop and its history is deleted. This cannot be undone.",
                                        ),
                                    },
                                  ]}
                                />
                              </td>
                            )}
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </section>
            <section
              className="panel tenancy-panel"
              aria-labelledby="status-updates"
            >
              <h2 id="status-updates">Updates</h2>
              {data.updates.length === 0 ? (
                <p className="muted">
                  No updates in the last 90 days. Post one when something is
                  wrong, or before planned work.
                </p>
              ) : (
                <TableWrap label="Updates">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Update</th>
                        <th scope="col">State</th>
                        <th scope="col">Started</th>
                        {write && <th scope="col">Actions</th>}
                      </tr>
                    </thead>
                    <tbody>
                      {data.updates.map((u) => (
                        <tr key={u.id}>
                          <th scope="row">
                            {u.title}
                            {u.updates[0] && (
                              <div className="muted small tenancy-status-last">
                                {u.updates[0].body}
                              </div>
                            )}
                          </th>
                          <td>
                            <Status
                              tone={u.state === "resolved" ? "good" : "warn"}
                            >
                              {states[u.state] ?? u.state}
                            </Status>
                          </td>
                          <td>
                            <Ago at={u.startedAt} />
                          </td>
                          {write && (
                            <td>
                              <ActionGroup
                                target={u.title}
                                main={[
                                  {
                                    label: "Update",
                                    icon: Pencil,
                                    onSelect: () =>
                                      setDialog({ kind: "update", update: u }),
                                  },
                                ]}
                                more={[
                                  {
                                    label: "Remove Update",
                                    icon: Trash2,
                                    danger: true,
                                    onSelect: () =>
                                      void remove(
                                        "Update",
                                        u.title,
                                        "/updates/" + u.id,
                                        "Visitors no longer see it or its timeline.",
                                      ),
                                  },
                                ]}
                              />
                            </td>
                          )}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </section>
            <section
              className="panel tenancy-panel"
              aria-labelledby="status-domains"
            >
              <div className="tenancy-panel-head">
                <h2 id="status-domains">Domains</h2>
                {manage && (
                  <button
                    type="button"
                    onClick={() => setDialog({ kind: "domain" })}
                  >
                    <Plus size={16} aria-hidden="true" /> Add Domain
                  </button>
                )}
              </div>
              {data.domains.length === 0 && (
                <p className="muted">
                  Serve the page on a name of your own, such as
                  status.example.com.
                </p>
              )}
              {data.domains.map((d) => (
                <article key={d.id} className="tenancy-domain">
                  <div className="tenancy-panel-head">
                    <h3>{d.hostname}</h3>
                    <Status
                      tone={
                        d.state === "verified"
                          ? "good"
                          : d.state === "failed"
                            ? "bad"
                            : "warn"
                      }
                    >
                      {d.state === "verified"
                        ? "Working"
                        : d.state === "failed"
                          ? "Not Working"
                          : "Waiting for DNS"}
                    </Status>
                  </div>
                  {nextStep(d) && !d.auto && <p>{nextStep(d)}</p>}
                  {manage && !d.auto && (
                    <>
                      {d.state !== "verified" && (
                        <>
                          {d.target ? (
                            <CopyValue
                              label="CNAME record value"
                              value={d.target}
                            />
                          ) : (
                            <p className="muted">
                              CNAME record: point {d.hostname} at the address
                              you open WeManageIt with.
                            </p>
                          )}
                          <CopyValue label="TXT record name" value={d.record} />
                          <CopyValue label="TXT record value" value={d.token} />
                        </>
                      )}
                      <div className="tenancy-actions">
                        <Button
                          type="button"
                          busy={checking === d.id}
                          busyLabel="Checking…"
                          onClick={() => {
                            setChecking(d.id);
                            void send(`/domains/${d.id}/check`, "POST").finally(
                              () => setChecking(""),
                            );
                          }}
                        >
                          <RefreshCw size={16} aria-hidden="true" /> Check Now
                        </Button>
                        <button
                          type="button"
                          className="danger"
                          onClick={() =>
                            void remove(
                              "Domain",
                              d.hostname,
                              "/domains/" + d.id,
                              "The page is no longer served there. Its other addresses stay.",
                            )
                          }
                        >
                          <Trash2 size={16} aria-hidden="true" /> Remove
                          <span className="sr-only"> {d.hostname}</span>
                        </button>
                      </div>
                    </>
                  )}
                </article>
              ))}
            </section>
            {dialog?.kind === "service" && (
              <ServiceDialog
                service={dialog.service}
                onClose={() => setDialog(null)}
                onSaved={done}
              />
            )}
            {dialog?.kind === "update" && (
              <UpdateDialog
                update={dialog.update}
                services={data.services}
                onClose={() => setDialog(null)}
                onSaved={done}
              />
            )}
            {dialog?.kind === "domain" && (
              <DomainDialog onClose={() => setDialog(null)} onSaved={done} />
            )}
          </>
        )}
      </ListState>
    </>
  );
}

function PagePanel({
  page,
  manage,
  onSaved,
}: {
  page: StatusPage;
  manage: boolean;
  onSaved: (text: string) => void;
}) {
  const [title, setTitle] = useState(page.title),
    [description, setDescription] = useState(page.description),
    [published, setPublished] = useState(page.published),
    [listed, setListed] = useState(!page.noIndex),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(base, "PUT", {
        title,
        description,
        published,
        noIndex: !listed,
        version: page.version,
      });
      onSaved(
        published
          ? "Saved. Visitors see it within seconds."
          : "Status page saved.",
      );
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section
      className="panel tenancy-panel"
      aria-labelledby="status-page-panel"
    >
      <h2 id="status-page-panel">Page</h2>
      <form onSubmit={(e) => void save(e)}>
        <ErrorBox error={error} />
        <fieldset disabled={!manage || busy}>
          <legend className="sr-only">Page</legend>
          <Field label="Title">
            <input
              required
              maxLength={150}
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </Field>
          <Field label="Description" hint="Markdown works here.">
            <textarea
              rows={3}
              maxLength={5000}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={published}
              onChange={(e) => setPublished(e.target.checked)}
            />{" "}
            Published
          </label>
          <p className="muted">
            Anyone with the address can read it
            {page.address ? `: ${page.address}` : ""}.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={listed}
              onChange={(e) => setListed(e.target.checked)}
            />{" "}
            Let Search Engines List It
          </label>
          {manage && (
            <div className="form-actions">
              <Button
                type="submit"
                className="primary"
                busy={busy}
                busyLabel="Saving…"
              >
                Save Page
              </Button>
            </div>
          )}
        </fieldset>
      </form>
    </section>
  );
}

/** useSend is a dialog's save: its error, and whether it is busy. */
function useSend(onSaved: (text: string) => void) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const send = async (
    path: string,
    method: string,
    body: unknown,
    text: string,
  ) => {
    setBusy(true);
    try {
      await api(base + path, method, body);
      onSaved(text);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  };
  return { error, busy, send };
}

function DialogActions({
  busy,
  label,
  onClose,
}: {
  busy: boolean;
  label: string;
  onClose: () => void;
}) {
  return (
    <div className="form-actions">
      <button type="button" onClick={onClose}>
        Cancel
      </button>
      <Button type="submit" className="primary" busy={busy} busyLabel="Saving…">
        {label}
      </Button>
    </div>
  );
}

function ServiceDialog({
  service,
  onClose,
  onSaved,
}: {
  service?: StatusService;
  onClose: () => void;
  onSaved: (text: string) => void;
}) {
  const [name, setName] = useState(service?.name ?? ""),
    [address, setAddress] = useState(service?.address ?? ""),
    [keyword, setKeyword] = useState(service?.keyword ?? ""),
    [showAddress, setShow] = useState(service?.showAddress ?? false),
    [paused, setPaused] = useState(service?.paused ?? false),
    { error, busy, send } = useSend(onSaved),
    port = address.trim().startsWith("tcp:");
  return (
    <Modal
      title={service ? `Edit “${service.name}”` : "Add Service"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(
            "/services" + (service ? "/" + service.id : ""),
            service ? "PUT" : "POST",
            {
              name,
              address,
              keyword: port ? "" : keyword,
              showAddress,
              paused,
              version: service?.version ?? 0,
            },
            service
              ? "Service saved."
              : "Service added. Its first check runs in a few seconds.",
          );
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={150}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          label="Address"
          hint="A web address, or tcp://host:port. It must be on the public internet."
          keepHint
        >
          <input
            required
            maxLength={2000}
            spellCheck={false}
            autoComplete="off"
            placeholder="https://shop.example.com"
            value={address}
            onChange={(e) => setAddress(e.target.value)}
          />
        </Field>
        {!port && (
          <Field
            label="Text to Look For"
            hint="Optional. The service counts as down when the page does not hold it."
            keepHint
          >
            <input
              maxLength={500}
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
            />
          </Field>
        )}
        {!port && (
          <label className="check">
            <input
              type="checkbox"
              checked={showAddress}
              onChange={(e) => setShow(e.target.checked)}
            />{" "}
            Link to the Address on the Page
          </label>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={paused}
            onChange={(e) => setPaused(e.target.checked)}
          />{" "}
          Pause Checks
        </label>
        <DialogActions
          busy={busy}
          label={service ? "Save Service" : "Add Service"}
          onClose={onClose}
        />
      </form>
    </Modal>
  );
}

function UpdateDialog({
  update,
  services,
  onClose,
  onSaved,
}: {
  update?: StatusUpdate;
  services: StatusService[];
  onClose: () => void;
  onSaved: (text: string) => void;
}) {
  const known = new Set(services.map((s) => s.id));
  const [title, setTitle] = useState(update?.title ?? ""),
    [state, setState] = useState(update?.state ?? "investigating"),
    [body, setBody] = useState(""),
    [chosen, setChosen] = useState<string[]>(
      (update?.monitorIds ?? []).filter((id) => known.has(id)),
    ),
    { error, busy, send } = useSend(onSaved);
  return (
    <Modal
      title={update ? `Update “${update.title}”` : "Post an Update"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(
            "/updates" + (update ? "/" + update.id : ""),
            update ? "PUT" : "POST",
            {
              title,
              state,
              body,
              services: chosen,
              version: update?.version ?? 0,
            },
            "Update posted.",
          );
        }}
      >
        <ErrorBox error={error} />
        <Field label="Title">
          <input
            required
            maxLength={200}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field label="State">
          <select value={state} onChange={(e) => setState(e.target.value)}>
            {Object.entries(states).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label={update ? "What Is New" : "What Is Happening"}
          hint="Your customers read this. Markdown works here."
          keepHint
        >
          <textarea
            required={!update}
            rows={4}
            maxLength={10000}
            value={body}
            onChange={(e) => setBody(e.target.value)}
          />
        </Field>
        {services.length > 0 && (
          <fieldset>
            <legend>Affected Services</legend>
            {services.map((s) => (
              <label className="check" key={s.id}>
                <input
                  type="checkbox"
                  checked={chosen.includes(s.id)}
                  onChange={(e) =>
                    setChosen(
                      e.target.checked
                        ? [...chosen, s.id]
                        : chosen.filter((id) => id !== s.id),
                    )
                  }
                />{" "}
                {s.name}
              </label>
            ))}
          </fieldset>
        )}
        <DialogActions busy={busy} label="Post Update" onClose={onClose} />
      </form>
    </Modal>
  );
}

function DomainDialog({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: (text: string) => void;
}) {
  const [hostname, setHostname] = useState(""),
    { error, busy, send } = useSend(onSaved);
  return (
    <Modal title="Add Domain" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(
            "/domains",
            "POST",
            { hostname },
            "Domain added. Create its records, then select Check Now.",
          );
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={253}
            spellCheck={false}
            autoComplete="off"
            placeholder="status.example.com"
            value={hostname}
            onChange={(e) => setHostname(e.target.value)}
          />
        </Field>
        <DialogActions busy={busy} label="Add Domain" onClose={onClose} />
      </form>
    </Modal>
  );
}
