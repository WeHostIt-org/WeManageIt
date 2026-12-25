// Security Overview is where Security & Access opens: how each part of the
// instance's security stands, with the way to its page. It lists only the
// pages this person's navigation offers, and each line is read as them. A
// person's own sign-in settings are in Settings, Your Account.
import { useCallback, useEffect, useState } from "react";
import { message, type User } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { pageHash, type Page } from "../../lib/workspaces";
import { settingsHash } from "../../lib/settings-catalog";
import { SectionTitle } from "../../components/ui";
import { Panel, Status, type Tone } from "../../components/workspace";
import { parts, summary, type Part } from "./posture";
import "./security-overview.css";

export default function SecurityOverview({
  user,
  shown,
}: {
  user: User;
  shown: (page: Page) => boolean;
}) {
  const admin = user.role === "admin";
  const mine = parts.filter((p) => shown(p.page) && (admin || !p.admin));
  const [tones, setTones] = useState<Record<string, Tone>>({});
  const report = useCallback(
    (page: string, tone: Tone) =>
      setTones((t) => (t[page] === tone ? t : { ...t, [page]: tone })),
    [],
  );
  const all = summary(mine.map((p) => tones[p.page]));
  return (
    <>
      <SectionTitle
        helpDoc="auth"
        eyebrow="SECURITY & ACCESS"
        title="Security Overview"
        description="How the security of this instance stands, and where to act on it."
      />
      {mine.length > 0 && (
        <Panel title="Security Posture" flush>
          <p className="posture-summary" role="status">
            <Status tone={all.tone}>{all.text}</Status>
          </p>
          <ul className="posture-parts">
            {mine.map((p) => (
              <PartLine key={p.page} part={p} onTone={report} />
            ))}
          </ul>
        </Panel>
      )}
      <Panel title="Your Own Sign-In">
        <p className="muted">
          Your password, passkeys, authenticator app, API keys and signed-in
          sessions are in Settings, under Your Account.
        </p>
        <a className="button" href={settingsHash("account", "sign-in")}>
          Open Sign-In And Security
        </a>
      </Panel>
    </>
  );
}

function PartLine({
  part,
  onTone,
}: {
  part: Part;
  onTone: (page: string, tone: Tone) => void;
}) {
  const read = useList<unknown>(part.path, { isEmpty: () => false });
  let line: { tone: Tone; text: string } | null = null;
  if (read.data !== undefined && read.data !== null)
    line = part.read(read.data as never);
  else if (read.phase === "error")
    line = {
      tone: "unknown",
      text: "Could not be read: " + message(read.error),
    };
  const tone = line?.tone;
  useEffect(() => {
    if (tone) onTone(part.page, tone);
  }, [tone, part.page, onTone]);
  return (
    <li>
      <a href={pageHash(part.page) + (part.query ? "?" + part.query : "")}>
        {part.title}
      </a>
      <span>
        {line ? (
          <Status tone={line.tone}>{line.text}</Status>
        ) : (
          <span className="muted">Reading…</span>
        )}
      </span>
      {read.phase === "error" && (
        <button type="button" onClick={() => void read.retry()}>
          Retry
        </button>
      )}
    </li>
  );
}
