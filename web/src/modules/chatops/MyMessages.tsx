// Messages to You: what the bot tells a person privately. Everyone sets this
// for their own linked accounts only.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import type { ChatLink } from "./model";
import { noticeNames } from "./posts";

export default function MyMessages({
  links,
  reload,
}: {
  links: ChatLink[];
  reload: () => Promise<unknown> | void;
}) {
  const mine = links.filter((l) => l.mine);
  if (mine.length === 0) return null;
  return (
    <Panel title="Messages to You">
      {mine.map((l) => (
        <Account key={l.id} link={l} reload={reload} />
      ))}
      <p className="muted chatops-note">
        Only you can change this, and only for your own account. The bot does
        not repeat what happened before you turned it on.
      </p>
    </Panel>
  );
}

function Account({
  link: l,
  reload,
}: {
  link: ChatLink;
  reload: () => Promise<unknown> | void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const turn = async (id: string, on: boolean) => {
    setBusy(true);
    try {
      await api(`/chatops/links/${l.id}/notify`, "PUT", {
        notify: on ? [...l.notify, id] : l.notify.filter((x) => x !== id),
      });
      setError("");
      await reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <fieldset className="chatops-checks chatops-picks">
      <legend>
        {l.connection}, as {l.chatName || l.chatUser}
      </legend>
      {noticeNames.map(([id, label]) => (
        <label className="check" key={id}>
          <input
            type="checkbox"
            checked={l.notify.includes(id)}
            disabled={busy}
            onChange={(e) => void turn(id, e.target.checked)}
          />
          <span>{label}</span>
        </label>
      ))}
      <ErrorBox error={error} />
      {l.problem && l.notify.length > 0 && (
        <Status tone="warn">
          The last message did not arrive: {l.problem}
          {l.provider === "telegram" &&
            " On Telegram, send the bot a message first."}
        </Status>
      )}
    </fieldset>
  );
}
