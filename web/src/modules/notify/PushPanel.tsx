import { useCallback, useEffect, useState } from "react";
import { BellRing, Send } from "lucide-react";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ErrorBox } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  pushSupport,
  supportText,
  thisDevice,
  turnOn,
  type PushDevice,
  type PushState,
  type PushSupport,
} from "../../lib/push";
import "./notify.css";

/** PushPanel turns push notifications on in this browser and lists the
 * person's devices. onChange runs when a device came or went, since each
 * is a contact method too. */
export function PushPanel({ onChange }: { onChange?: () => void }) {
  const [state, setState] = useState<PushState | null>(null),
    [here, setHere] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setState(await api<PushState>("/me/push"));
      setHere(await thisDevice());
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/me/push"], () => void load());
  async function run(what: () => Promise<string>) {
    setError("");
    setNotice("");
    try {
      setNotice(await what());
    } catch (e) {
      setError(message(e));
    }
    await load();
    onChange?.();
  }
  return (
    <PushDevices
      state={state}
      here={here}
      support={pushSupport()}
      notice={notice}
      error={error}
      onTurnOn={() =>
        run(async () => {
          if (state) await turnOn(state, false);
          return "Push is on in this browser. Send a test to see it arrive.";
        })
      }
      onTest={(d) =>
        run(async () => {
          const r = await api<{ ok: boolean; message: string }>(
            `/me/push/devices/${d.id}/test`,
            "POST",
          );
          if (!r.ok) throw new Error("Test failed: " + r.message);
          return `Test sent to ${d.name}.`;
        })
      }
      onDetail={(d, detail) =>
        run(async () => {
          await api(`/me/push/devices/${d.id}`, "PATCH", { detail });
          return detail
            ? `${d.name} shows titles and text.`
            : `${d.name} shows only that something waits.`;
        })
      }
      onRemove={async (d) => {
        if (
          !(await confirmAction({
            title: `Turn Off Push on “${d.name}”?`,
            body: "The device gets no more notifications, incident pages included.",
            confirmLabel: "Turn Off",
            danger: true,
          }))
        )
          return;
        await run(async () => {
          await api(`/me/push/devices/${d.id}`, "DELETE");
          return `Push is off on ${d.name}.`;
        });
      }}
    />
  );
}

export function PushDevices({
  state,
  here,
  support,
  notice,
  error,
  onTurnOn,
  onTest,
  onDetail,
  onRemove,
}: {
  state: PushState | null;
  /** here is this browser's fingerprint, "" when push is off in it. */
  here: string;
  support: PushSupport;
  notice: string;
  error: string;
  onTurnOn: () => Promise<void>;
  onTest: (d: PushDevice) => Promise<void>;
  onDetail: (d: PushDevice, detail: boolean) => void;
  onRemove: (d: PushDevice) => void;
}) {
  const on = !!here && !!state?.devices.some((d) => d.fingerprint === here);
  return (
    <Panel
      title="Push Notifications"
      action={
        state?.enabled &&
        support === "ready" &&
        !on && (
          <Button
            busyLabel="Turning On…"
            type="button"
            className="small"
            onClick={onTurnOn}
          >
            <BellRing size={14} aria-hidden="true" /> Turn On in This Browser
          </Button>
        )
      }
    >
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {state && !state.enabled && (
        <p>
          <Status tone="warn">
            Push notifications are turned off by an administrator.
          </Status>
        </p>
      )}
      {state?.enabled && support !== "ready" && !on && (
        <p className="muted">{supportText[support]}</p>
      )}
      <ul className="notify-push-devices">
        {state?.devices.length === 0 && (
          <li className="muted">Push is not on in any browser yet.</li>
        )}
        {state?.devices.map((d) => (
          <li key={d.id} className="notify-my-method">
            <span className="notify-my-hint">
              {d.name}
              {d.fingerprint === here && (
                <span className="update-chip">This Browser</span>
              )}
              <small className="muted">
                {" · "}
                {d.lastSentAt ? (
                  <>
                    last message <Ago at={d.lastSentAt} />
                  </>
                ) : (
                  "no message yet"
                )}
              </small>
              {d.lastResult && d.lastResult !== "sent" && (
                <Status tone="bad">{d.lastResult}</Status>
              )}
            </span>
            <label className="notify-push-detail">
              <input
                type="checkbox"
                checked={d.detail}
                onChange={(e) => onDetail(d, e.target.checked)}
                aria-label={`Show details on ${d.name}`}
              />{" "}
              Show Details
            </label>
            <Button
              busyLabel="Testing…"
              type="button"
              className="small"
              onClick={() => onTest(d)}
              aria-label={`Test ${d.name}`}
            >
              <Send size={14} aria-hidden="true" /> Test
            </Button>
            <button
              type="button"
              className="small"
              onClick={() => onRemove(d)}
              aria-label={`Turn off push on ${d.name}`}
            >
              Turn Off
            </button>
          </li>
        ))}
      </ul>
      <HelpTip doc="notify" className="muted notify-small">
        Without Show Details, a lock screen says only what kind of notification
        waits, never a name or a host. Signing out turns push off in that
        browser.
      </HelpTip>
    </Panel>
  );
}
