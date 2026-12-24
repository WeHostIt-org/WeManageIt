import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { savePreferences, usePreferences } from "./store";
import {
  shortcutList,
  shortcutsEvent,
  stepIssue,
  toSearch,
  useShortcuts,
} from "./shortcuts";

/** WorkShortcuts runs the keys that work on every page of Work and shows
 * the list of them. */
export function WorkShortcuts({ onCreate }: { onCreate?: () => void }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const show = () => setOpen(true);
    window.addEventListener(shortcutsEvent, show);
    return () => window.removeEventListener(shortcutsEvent, show);
  }, []);
  useShortcuts({
    c: onCreate,
    "/": toSearch,
    j: () => stepIssue(1),
    k: () => stepIssue(-1),
    "?": () => setOpen(true),
  });
  return open ? <ShortcutList onClose={() => setOpen(false)} /> : null;
}

function ShortcutList({ onClose }: { onClose: () => void }) {
  const prefs = usePreferences();
  const [error, setError] = useState("");
  return (
    <Modal title="Keyboard Shortcuts" onClose={onClose}>
      <dl className="work-keys">
        {shortcutList.map(([key, does]) => (
          <div key={key}>
            <dt>
              <kbd>{key}</kbd>
            </dt>
            <dd>{does}</dd>
          </div>
        ))}
      </dl>
      <label className="check">
        <input
          type="checkbox"
          checked={prefs.shortcuts}
          onChange={async (e) => {
            setError("");
            try {
              await savePreferences({ ...prefs, shortcuts: e.target.checked });
            } catch (err) {
              setError(message(err));
            }
          }}
        />
        Use Single-Key Shortcuts
      </label>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
