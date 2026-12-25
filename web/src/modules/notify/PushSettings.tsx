import { useEffect, useState } from "react";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ErrorBox, Field } from "../../components/ui";
import { Ago, Panel } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { SettingScope } from "../../components/SettingsSection";

export type PushSettings = {
  enabled: boolean;
  contact: string;
  publicKey: string;
  keysAt: string | null;
  devices: number;
  version: number;
};

/** PushSettingsPanel is the install's own push settings, for
 * administrators (docs/NOTIFICATIONS.md, "Push notifications"). */
export function PushSettingsPanel() {
  const [saved, setSaved] = useState<PushSettings | null>(null),
    [draft, setDraft] = useState<PushSettings | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const show = (s: PushSettings) => {
    setSaved(s);
    setDraft(s);
  };
  useEffect(() => {
    api<PushSettings>("/web-push/settings")
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  async function run(what: () => Promise<PushSettings>, done: string) {
    setNotice("");
    setError("");
    try {
      show(await what());
      setNotice(done);
    } catch (e) {
      setError(message(e));
    }
  }
  const dirty =
    !!saved &&
    !!draft &&
    (saved.enabled !== draft.enabled || saved.contact !== draft.contact);
  return (
    <Panel title="Push Notifications">
      <SettingScope scope="instance" changed={dirty} />

      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {draft && (
        <div className="notify-form">
          <label>
            <input
              type="checkbox"
              checked={draft.enabled}
              onChange={(e) =>
                setDraft({ ...draft, enabled: e.target.checked })
              }
            />{" "}
            Let People Turn On Push in Their Browsers
          </label>
          <Field
            helpDoc="notify"
            label="Contact for Push Services (Email)"
            hint="A browser vendor's push service may write here about this install's messages. Empty gives this install's address."
          >
            <input
              type="email"
              maxLength={254}
              value={draft.contact}
              onChange={(e) => setDraft({ ...draft, contact: e.target.value })}
            />
          </Field>
          <p className="muted notify-small">
            {draft.devices.toLocaleString()}{" "}
            {draft.devices === 1 ? "device" : "devices"}
            {draft.keysAt && (
              <>
                {" · keys made "}
                <Ago at={draft.keysAt} />
              </>
            )}
          </p>
          <div className="form-actions">
            <button
              type="button"
              className="danger"
              onClick={async () => {
                if (
                  !(await confirmAction({
                    title: "Replace the Push Keys?",
                    body: `Every device stops getting push notifications (${draft.devices} now) until its person turns them on again. Incident pages go out through their other methods.`,
                    confirmLabel: "Replace Keys",
                    danger: true,
                  }))
                )
                  return;
                await run(
                  () =>
                    api<PushSettings>("/web-push/settings/keys", "POST", {}),
                  "Keys replaced.",
                );
              }}
            >
              Replace Keys
            </button>
            <Button
              busyLabel="Saving…"
              type="button"
              disabled={!dirty}
              onClick={() =>
                run(
                  () => api<PushSettings>("/web-push/settings", "PUT", draft),
                  "Push settings saved.",
                )
              }
            >
              Save Push Settings
            </Button>
          </div>
        </div>
      )}
      <HelpTip doc="notify" className="muted notify-small">
        Messages are sealed for each browser, so a push service carries them
        without reading them. The private key never leaves Core.
      </HelpTip>
    </Panel>
  );
}
