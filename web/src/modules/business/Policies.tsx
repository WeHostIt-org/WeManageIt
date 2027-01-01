// Reading a policy and accepting it, and news: on My Page and on Policies
// and News.
import { useState } from "react";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Modal } from "../../components/ui";
import { DocsMarkdown } from "../docs/render";
import { day } from "./model";
import { forText, type News, type Policy } from "./staff";
import { Check, sendTo, useAct } from "./staffparts";

export function PolicyDialog({
  id,
  accept,
  onDone,
  onClose,
}: {
  id: string;
  /** accept also asks for a yes, of someone it is for. */
  accept: boolean;
  onDone?: (said: string) => void;
  onClose: () => void;
}) {
  const read = useList<Policy>("/business/policies/" + id, {
      maxAge: 0,
      isEmpty: () => false,
    }),
    [yes, setYes] = useState(false),
    act = useAct(),
    p = read.data,
    asks = accept && p && !p.acceptedAt;
  return (
    <Modal title={p?.title ?? "Policy"} onClose={onClose} wide>
      <ListState read={read} loading="Loading the policy…" empty={null}>
        {p && (
          <>
            <p className="muted small">
              Version {p.version}, {formatDate(p.askedAt)}
              {p.dueOn && `. Please read it by ${day(p.dueOn)}`}
            </p>
            <div
              className="bz-read"
              tabIndex={0}
              role="region"
              aria-label="Text"
            >
              <DocsMarkdown source={p.body} view={{ space: "", path: "" }} />
            </div>
          </>
        )}
      </ListState>
      {accept && p?.acceptedAt && (
        <p className="muted small">
          You accepted this version on {formatDateTime(p.acceptedAt)}.
        </p>
      )}
      {asks && (
        <Check
          label="I have read this and accept it"
          checked={yes}
          onChange={setYes}
        />
      )}
      {act.says}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        {asks && (
          <button
            type="button"
            className="primary"
            disabled={!yes || act.busy}
            onClick={() =>
              void act.run(async () => {
                await sendTo(`policies/${id}/accept`, { version: p.version });
                onDone?.(`You accepted ${p.title}.`);
                onClose();
              })
            }
          >
            Accept
          </button>
        )}
      </div>
    </Modal>
  );
}

/** NewsList is news as people read it. */
export function NewsList({
  list,
  action,
  whom,
}: {
  list: News[];
  action?: (n: News) => React.ReactNode;
  /** whom also says whom it is for. */
  whom?: boolean;
}) {
  return (
    <ul className="bz-rows bz-news">
      {list.map((n) => (
        <li key={n.id}>
          <div>
            <h3>{n.title}</h3>
            {n.body && <p className="bz-notes">{n.body}</p>}
            <small>
              {[
                n.by,
                formatDate(n.at),
                whom &&
                  "for " +
                    (forText(n) === "Everyone" ? "everyone" : forText(n)),
                whom && n.untilOn && "until " + day(n.untilOn),
              ]
                .filter(Boolean)
                .join(", ")}
            </small>
          </div>
          {action?.(n)}
        </li>
      ))}
    </ul>
  );
}
