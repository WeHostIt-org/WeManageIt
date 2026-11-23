import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useRef, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { setLeaveGuard } from "../../lib/leave-guard";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, ResourceHeader } from "../../components/workspace";
import { digestWindows } from "./routesModel";
import { settingsProblem, type NotifySettings } from "./subscribersModel";
import "./notify.css";

// NotificationSettings is the workspace's own settings
// (docs/NOTIFICATIONS.md#settings): retention, digests, inbound limits and
// the sender name. Administrators change them; others read them.

export function NotificationSettings({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [saved, setSaved] = useState<NotifySettings | null>(null),
    [draft, setDraft] = useState<NotifySettings | null>(null),
    [leaving, setLeaving] = useState<{
      proceed: () => void;
      stay: () => void;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    api<NotifySettings>("/notify/settings")
      .then((s) => {
        setSaved(s);
        setDraft(s);
      })
      .catch((e) => setError(message(e)));
  }, []);
  const dirty =
    !!saved && !!draft && JSON.stringify(saved) !== JSON.stringify(draft);
  const dirtyRef = useRef(false);
  dirtyRef.current = dirty;
  useEffect(() => {
    if (!admin) return;
    return setLeaveGuard({
      dirty: () => (dirtyRef.current ? ["Notification Settings"] : []),
      ask: (_n, proceed, stay) => setLeaving({ proceed, stay }),
    });
  }, [admin]);
  async function save() {
    if (!draft) return;
    const problem = settingsProblem(draft);
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    try {
      const s = await api<NotifySettings>("/notify/settings", "PUT", draft);
      setSaved(s);
      setDraft(s);
      setError("");
      setNotice("Changes saved.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const set = (p: Partial<NotifySettings>) => {
    setNotice("");
    setDraft((d) => (d ? { ...d, ...p } : d));
  };
  const num = (v: string) => (v === "" ? 0 : Number(v));
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="Notification Settings"
        meta="Retention, digest windows, inbound limits and the sender name."
        actions={
          admin && (
            <Button
              busyLabel="Saving…"
              className="primary"
              disabled={!dirty || busy}
              onClick={() => save()}
            >
              Save
            </Button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {!admin && (
        <p className="muted">Only administrators change these settings.</p>
      )}
      {dirty && (
        <p className="muted notify-small">
          Unsaved changes. Nothing applies until Save.
        </p>
      )}
      {!draft ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : (
        <fieldset className="notify-settings" disabled={!admin}>
          <Panel title="Retention">
            <div className="notify-form">
              <Field
                label="Keep Events And Their Traces (Days)"
                hint="7 to 90 days. Alerts are kept separately, as before."
              >
                <input
                  type="number"
                  min={7}
                  max={90}
                  value={draft.eventDays || ""}
                  onChange={(e) => set({ eventDays: num(e.target.value) })}
                />
              </Field>
              <Field
                label="Keep Sent Messages (Days)"
                hint="The rendered text of each delivery, for its expandable row. 1 to 30 days."
              >
                <input
                  type="number"
                  min={1}
                  max={30}
                  value={draft.messageDays || ""}
                  onChange={(e) => set({ messageDays: num(e.target.value) })}
                />
              </Field>
              <Field
                label="Keep Delivery Records (Days)"
                hint="Who was sent what, when, and whether it arrived. 30 to 365 days."
              >
                <input
                  type="number"
                  min={30}
                  max={365}
                  value={draft.deliveryDays || ""}
                  onChange={(e) => set({ deliveryDays: num(e.target.value) })}
                />
              </Field>
            </div>
          </Panel>
          <Panel title="Digests And Inbound">
            <div className="notify-form">
              <Field
                label="New Digest Steps Start At"
                hint="The window a newly added Digest step has. Existing steps keep theirs."
              >
                <select
                  value={draft.digestSeconds}
                  onChange={(e) =>
                    set({ digestSeconds: Number(e.target.value) })
                  }
                >
                  {digestWindows.map(([s, l]) => (
                    <option key={s} value={s}>
                      {l}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                label="Daily Digests Go Out At"
                hint="In each subscriber's own time zone."
              >
                <input
                  type="time"
                  value={draft.dailyDigestAt}
                  onChange={(e) => set({ dailyDigestAt: e.target.value })}
                />
              </Field>
              <Field
                label="New Sources Accept Up To (Requests a Minute)"
                hint="For a newly added source. Each source can change its own. 1 to 6000."
              >
                <input
                  type="number"
                  min={1}
                  max={6000}
                  value={draft.sourceRatePerMin || ""}
                  onChange={(e) =>
                    set({ sourceRatePerMin: num(e.target.value) })
                  }
                />
              </Field>
            </div>
          </Panel>
          <Panel title="Sender">
            <div className="notify-form">
              <Field
                label="Public Sender Name"
                hint="Shown to external subscribers: the email From name and the Unsubscribe page's title. Default WeManageIt."
              >
                <input
                  maxLength={80}
                  placeholder="WeManageIt"
                  value={draft.senderName}
                  onChange={(e) => set({ senderName: e.target.value })}
                />
              </Field>
              <p className="muted notify-small">
                Email and SMS to subscribers go out through the instance's Mail
                Server and the SMS provider in{" "}
                <a href="#Incident%20settings">Incident Settings</a>.
              </p>
            </div>
          </Panel>
        </fieldset>
      )}
      {leaving && (
        <Modal
          title="Discard Changes?"
          onClose={() => {
            leaving.stay();
            setLeaving(null);
          }}
        >
          <p>Notification Settings have changes that are not saved.</p>
          <div className="form-actions">
            <button
              onClick={() => {
                leaving.stay();
                setLeaving(null);
              }}
            >
              Keep Editing
            </button>
            <button
              className="danger"
              onClick={() => {
                const go = leaving.proceed;
                setLeaving(null);
                dirtyRef.current = false;
                go();
              }}
            >
              Discard Changes
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
