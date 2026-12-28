import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { Ago } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { poll } from "../../lib/poll";
import { assistStates, type Assist, type Detail, type Settings } from "./model";

const GraphicalView = lazy(() => import("../remote/GraphicalView"));

type Screen = { assist: string; terminal: string; name: string };

// AssistPanel asks the person at the device to share their screen, and shows
// it here once they agree. Everybody who manages the device sees that a
// session is open; only whoever asked can open its screen.
export default function AssistPanel({
  device,
  settings,
  onChanged,
}: {
  device: Detail;
  settings: Settings | null;
  onChanged: () => void;
}) {
  const [asking, setAsking] = useState(false),
    [screen, setScreen] = useState<Screen | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const current = device.assists.find(
    (a) => a.status === "asking" || a.status === "active",
  );
  // The answer comes from a person, so look for it while one is awaited, and
  // for the end while a session runs.
  useEffect(() => {
    if (!current) return;
    return poll(onChanged, current.status === "asking" ? 2000 : 5000);
  }, [current?.id, current?.status]);
  useEffect(() => {
    if (screen && current?.id !== screen.assist) setScreen(null);
  }, [current?.id]);
  async function open(a: Assist) {
    setBusy(true);
    setError("");
    try {
      const t = await api<{ id: string; name: string }>("/terminals", "POST", {
        connectionId: a.connection,
        environmentId: device.id,
        target: "server",
        width: Math.max(640, Math.min(window.innerWidth - 64, 3840)),
        height: Math.max(480, Math.min(window.innerHeight - 220, 2160)),
      });
      setScreen({ assist: a.id, terminal: t.id, name: t.name });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function end(a: Assist) {
    if (
      a.status === "active" &&
      !(await confirmAction({
        title: `End Assistance on “${device.name}”?`,
        body: "The screen is no longer shared. Seeing it again needs a new question.",
        confirmLabel: "End Session",
      }))
    )
      return;
    setBusy(true);
    try {
      await api("/devices/assist/" + a.id + "/end", "POST");
      setError("");
      setScreen(null);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      onChanged();
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {asking && settings && (
        <AskDialog
          device={device}
          settings={settings}
          onClose={() => setAsking(false)}
          onAsked={() => {
            setAsking(false);
            onChanged();
          }}
        />
      )}
      <section className="panel" aria-label="Remote assistance">
        <div className="panel-heading">
          <h2>Remote Assistance</h2>
          {!current && !device.assistProblem && (
            <button className="primary" onClick={() => setAsking(true)}>
              Ask to Help
            </button>
          )}
        </div>
        <HelpTip doc="devices" section="Remote Assistance">
          The person at the device is asked first, sees who asks and why, and
          can stop it at any time.
        </HelpTip>
        {!current && device.assistProblem && (
          <p className="notice" role="status">
            {device.assistProblem}.
          </p>
        )}
        {current && (
          <div role="status">
            <p>
              <Badge tone={assistStates[current.status].tone}>
                {assistStates[current.status].label}
              </Badge>{" "}
              {current.status === "asking"
                ? `${current.requestedBy} asked. The person at the device has not answered yet.`
                : `${current.person || "Somebody"} shares the screen with ${current.requestedBy}` +
                  (current.endsAt
                    ? ` until ${formatDateTime(current.endsAt)}.`
                    : ".")}
              {current.recorded && " The session is recorded."}
              {current.connection &&
                " The screen opens once. Leaving it ends the session."}
            </p>
          </div>
        )}
        {current && (
          <div className="button-row">
            {current.connection && !screen && (
              <button
                className="primary"
                disabled={busy}
                onClick={() => void open(current)}
              >
                Open Screen
              </button>
            )}
            <button disabled={busy} onClick={() => void end(current)}>
              {current.status === "asking"
                ? "Withdraw Question"
                : "End Session"}
            </button>
          </div>
        )}
        {screen && current && (
          <div className="device-screen">
            <Suspense fallback={<p role="status">Opening the screen</p>}>
              <GraphicalView
                id={screen.terminal}
                name={screen.name}
                readOnly={!current.control}
                onState={(state, detail) => {
                  if (state === "closed" || state === "ended") {
                    if (detail) setError(detail);
                    onChanged();
                  }
                }}
              />
            </Suspense>
          </div>
        )}
      </section>
      <section className="panel" aria-label="Earlier sessions">
        <h2>Earlier Sessions</h2>
        {device.assists.some((a) => a !== current) ? (
          <TableWrap>
            <table aria-label="Earlier sessions">
              <thead>
                <tr>
                  <th>Asked By</th>
                  <th>Reason</th>
                  <th>Result</th>
                  <th>When</th>
                </tr>
              </thead>
              <tbody>
                {device.assists
                  .filter((a) => a !== current)
                  .map((a) => (
                    <tr key={a.id}>
                      <td>{a.requestedBy}</td>
                      <td>
                        {a.reason}
                        <small>
                          {a.control ? "Look and control" : "Look only"}
                          {a.recorded && ", recorded"}
                        </small>
                      </td>
                      <td>
                        <Badge tone={assistStates[a.status].tone}>
                          {assistStates[a.status].label}
                        </Badge>
                        {a.message && <small>{a.message}</small>}
                      </td>
                      <td>
                        <Ago at={a.createdAt} />
                      </td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          <Empty title="No Sessions Yet">
            Who asked, why, and what the answer was is kept here.
          </Empty>
        )}
      </section>
    </>
  );
}

function AskDialog({
  device,
  settings,
  onClose,
  onAsked,
}: {
  device: Detail;
  settings: Settings;
  onClose: () => void;
  onAsked: () => void;
}) {
  const [reason, setReason] = useState(""),
    [control, setControl] = useState(false),
    [record, setRecord] = useState(settings.assistRecording === "always"),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/devices/" + device.id + "/assist", "POST", {
        reason: reason.trim(),
        control,
        record,
      });
      onAsked();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Ask to Help on " + device.name} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <p>
          The question shows your name and this reason. It waits{" "}
          {settings.consentSeconds} seconds for an answer; without one, nothing
          is shared.
        </p>
        <Field label="Reason">
          <input
            required
            maxLength={200}
            placeholder="The printer you called about"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        {settings.assistControl && (
          <label className="check">
            <input
              type="checkbox"
              checked={control}
              onChange={(e) => setControl(e.target.checked)}
            />
            Also use the mouse and keyboard
          </label>
        )}
        {settings.assistRecording !== "never" && (
          <label className="check">
            <input
              type="checkbox"
              checked={record}
              disabled={settings.assistRecording === "always"}
              onChange={(e) => setRecord(e.target.checked)}
            />
            Record the session
          </label>
        )}
        <p className="muted">
          A session ends after {settings.assistMinutes} minutes at the latest.
        </p>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Ask Now
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
