import { useCallback, useEffect, useId, useRef, useState } from "react";
import { CalendarPlus, Copy } from "lucide-react";
import { api, message, type Role } from "../../lib/api";
import { ErrorBox, Field, Modal, StateIcon } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  classes,
  feedAddress,
  feedKinds,
  type FeedFilter,
  type ICalToken,
  type ICalTokenCreated,
  type ICalTokenStatus,
} from "./model";

type Named = { id: string; name: string };

// SubscribeButton opens the iCal feed dialog on the Change Calendar page.
export function SubscribeButton(props: {
  role: Role;
  servers: Named[];
  stacks: Named[];
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        <CalendarPlus size={16} aria-hidden="true" /> Subscribe
      </button>
      {open && <SubscribeDialog {...props} onClose={() => setOpen(false)} />}
    </>
  );
}

// SubscribeDialog makes, copies, regenerates and revokes your secret
// calendar address, and builds its filters (docs/CHANGE-CALENDAR.md).
export function SubscribeDialog({
  role,
  servers,
  stacks,
  onClose,
}: {
  role: Role;
  servers: Named[];
  stacks: Named[];
  onClose: () => void;
}) {
  const [status, setStatus] = useState<ICalTokenStatus | null>(null);
  const [created, setCreated] = useState<ICalTokenCreated | null>(null);
  const [filter, setFilter] = useState<FeedFilter>({
    kinds: feedKinds.map(([k]) => k),
    classes: classes.map(([c]) => c),
    servers: [],
    stacks: [],
  });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  const address = useRef<HTMLInputElement>(null);
  const warningId = useId();
  const load = useCallback(
    () =>
      api<ICalTokenStatus>("/changes/ical-token")
        .then(setStatus)
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => {
    void load();
  }, [load]);

  async function make() {
    if (
      status?.active &&
      !(await confirmAction({
        title: "Regenerate Calendar Address?",
        body: "Calendar apps using the current address stop updating until you give them the new one.",
        confirmLabel: "Regenerate",
        danger: true,
      }))
    )
      return;
    setBusy(true);
    setError("");
    setCopied(false);
    try {
      setCreated(await api<ICalTokenCreated>("/changes/ical-token", "POST"));
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function revoke() {
    if (
      !(await confirmAction({
        title: "Revoke Calendar Address?",
        body: "Calendar apps using it stop updating at once. This cannot be undone.",
        confirmLabel: "Revoke",
        danger: true,
      }))
    )
      return;
    setBusy(true);
    setError("");
    try {
      await api("/changes/ical-token/revoke", "POST");
      setCreated(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function copy() {
    if (!created) return;
    const text = feedAddress(created.url, filter);
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      // The clipboard was refused: select the address to copy by hand.
      address.current?.select();
    }
  }
  const toggle = (key: "kinds" | "classes", v: string, on: boolean) => {
    setCopied(false);
    setFilter((f) => ({
      ...f,
      [key]: on ? [...f[key], v] : f[key].filter((x) => x !== v),
    }));
  };
  const pick = (label: string, all: Named[], key: "servers" | "stacks") => (
    <Field label={label} hint="None chosen means all.">
      <select
        multiple
        value={filter[key]}
        size={Math.min(5, Math.max(3, all.length))}
        onChange={(e) => {
          setCopied(false);
          const ids = [...e.target.selectedOptions].map((o) => o.value);
          setFilter((f) => ({ ...f, [key]: ids }));
        }}
      >
        {all.map((x) => (
          <option key={x.id} value={x.id}>
            {x.name}
          </option>
        ))}
      </select>
    </Field>
  );
  const token = status?.token;
  const noKinds = filter.kinds.length === 0;
  return (
    <Modal
      closeOnBackdrop={false}
      title="Subscribe to the Change Calendar"
      onClose={onClose}
      wide
      describedBy={warningId}
    >
      <div className="change-subscribe">
        <div className="state-surface state-warn change-secret" id={warningId}>
          <StateIcon state="warn" />
          <span>
            <strong>Warning: keep this address secret.</strong> Anyone who has
            it can read this calendar as you, without signing in. It can appear
            in calendar app and proxy logs; revoke it if it leaks.
          </span>
        </div>
        <HelpTip doc="changes">
          Add the address in your calendar app as a subscription from a URL. The
          feed shows freeze windows from 30 days back to 180 days ahead, with
          what you may read now, and updates every 15 minutes or so.
        </HelpTip>
        <ErrorBox error={error} />
        <dl className="change-subscribe-status">
          <dt>Address</dt>
          <dd>
            {!status ? (
              "Loading…"
            ) : token ? (
              <>
                Active, ending <code className="mono">…{token.hint}</code>
              </>
            ) : (
              "None"
            )}
          </dd>
          {token && (
            <>
              <dt>Made</dt>
              <dd>
                <Ago at={token.createdAt} />
              </dd>
              <dt>Last Used</dt>
              <dd>
                {token.lastUsedAt ? <Ago at={token.lastUsedAt} /> : "Never"}
              </dd>
            </>
          )}
        </dl>
        <fieldset className="change-fieldset change-subscribe-kinds">
          <legend>Show</legend>
          {feedKinds.map(([v, l]) => (
            <label key={v} className="check">
              <input
                type="checkbox"
                checked={filter.kinds.includes(v)}
                onChange={(e) => toggle("kinds", v, e.target.checked)}
              />
              {l}
            </label>
          ))}
        </fieldset>
        <fieldset className="change-fieldset change-subscribe-kinds">
          <legend>Classes</legend>
          {classes.map(([v, l]) => (
            <label key={v} className="check">
              <input
                type="checkbox"
                checked={filter.classes.includes(v)}
                onChange={(e) => toggle("classes", v, e.target.checked)}
              />
              {l}
            </label>
          ))}
        </fieldset>
        <div className="form-grid">
          {pick("Servers", servers, "servers")}
          {pick("Stacks", stacks, "stacks")}
        </div>
        {noKinds && (
          <p className="error" role="alert">
            Choose at least one thing to show.
          </p>
        )}
        {created && (
          <div className="change-subscribe-address">
            <p className="notice">
              <strong>Shown once.</strong> Copy it now: WeManageIt keeps only a
              hash. Filters you change now are added to it.
            </p>
            <Field label="Calendar Address">
              <input
                ref={address}
                readOnly
                className="mono"
                value={feedAddress(created.url, filter)}
                onFocus={(e) => e.currentTarget.select()}
              />
            </Field>
          </div>
        )}
        {!created && token && (
          <HelpTip doc="changes">
            The address was shown when it was made. Regenerate to get a new one
            with these filters.
          </HelpTip>
        )}
        <div className="form-actions">
          {token && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => void revoke()}
            >
              Revoke
            </button>
          )}
          <span className="change-subscribe-spacer" />
          {created && (
            <button
              type="button"
              disabled={noKinds}
              onClick={() => void copy()}
              aria-live="polite"
            >
              <Copy size={16} aria-hidden="true" />
              {copied ? " Copied" : " Copy"}
            </button>
          )}
          <button
            type="button"
            className={created ? "" : "primary"}
            disabled={busy || !status || noKinds}
            onClick={() => void make()}
          >
            {busy ? "Working…" : token ? "Regenerate" : "Create Address"}
          </button>
          <button
            type="button"
            className={created ? "primary" : ""}
            onClick={onClose}
          >
            Done
          </button>
        </div>
        {role === "admin" && <Subscriptions />}
      </div>
    </Modal>
  );
}

// Subscriptions lists everyone's calendar addresses for administrators,
// who may revoke any of them.
function Subscriptions() {
  const [list, setList] = useState<ICalToken[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(
    () =>
      api<ICalToken[]>("/changes/ical-tokens")
        .then(setList)
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => {
    void load();
  }, [load]);
  async function revoke(t: ICalToken) {
    if (
      !(await confirmAction({
        title: `Revoke ${t.username}'s Calendar Address?`,
        body: "Their calendar apps stop updating at once. They can make a new one.",
        confirmLabel: "Revoke",
        danger: true,
      }))
    )
      return;
    setError("");
    try {
      await api(`/changes/ical-tokens/${t.id}/revoke`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="change-subscriptions" aria-labelledby="change-subs">
      <h3 id="change-subs">Everyone's Subscriptions</h3>
      <ErrorBox error={error} />
      {list && !list.length && <p className="muted">No subscriptions.</p>}
      {list && list.length > 0 && (
        <div className="table-scroll">
          <table className="table">
            <thead>
              <tr>
                <th>Person</th>
                <th>Address</th>
                <th>Made</th>
                <th>Last Used</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((t) => (
                <tr key={t.id}>
                  <td>{t.username || t.userId}</td>
                  <td>
                    <code className="mono">…{t.hint}</code>
                  </td>
                  <td>
                    <Ago at={t.createdAt} />
                  </td>
                  <td>{t.lastUsedAt ? <Ago at={t.lastUsedAt} /> : "Never"}</td>
                  <td>
                    <button
                      type="button"
                      className="danger"
                      aria-label={`Revoke ${t.username}'s calendar address`}
                      onClick={() => void revoke(t)}
                    >
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
