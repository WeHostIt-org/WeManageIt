// Versions waiting for a review: administrators see all, others their own.
// An opened one is compared with the approved version.
import { lazy, Suspense, useState } from "react";
import { Check } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago, Status } from "../../components/workspace";
import type { Workspace } from "../workspaces/shared";
import { useDetail } from "./ComponentDialog";
import { compared, kindNames, type Card, type Catalog } from "./shared";

const DiffView = lazy(() => import("../actions/DiffView"));

export function ReviewList({
  workspace,
  catalog,
  onChanged,
}: {
  workspace: Workspace;
  catalog: Catalog;
  onChanged: (text: string) => void;
}) {
  const [openId, setOpenId] = useState("");
  const list = catalog.waiting,
    keyOf = (c: Card) => c.id + ":" + c.version,
    open = list.find((c) => keyOf(c) === openId);
  if (list.length === 0)
    return (
      <Empty title="Nothing Is Waiting">
        {catalog.reviewer
          ? "Components people share appear here for you to approve."
          : "Components you share appear here until an administrator approves them."}
      </Empty>
    );
  return (
    <div className={open ? "cc-review open" : "cc-review"}>
      <TableWrap label="Waiting for Review">
        <table>
          <thead>
            <tr>
              <th>Component</th>
              <th>From</th>
              <th>Asks For</th>
              <th>State</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((c) => (
              <tr
                key={keyOf(c)}
                className={keyOf(c) === openId ? "selected" : undefined}
              >
                <td data-label="Component">
                  <strong>{c.title}</strong>
                  <small className="pl-under">
                    {kindNames[c.kind]}, version {c.version}
                  </small>
                </td>
                <td data-label="From">
                  {c.sharedBy}, {c.workspace}
                  <small className="pl-under">
                    {c.sharedAt && <Ago at={c.sharedAt} />}
                  </small>
                </td>
                <td data-label="Asks For">{c.asks.join(", ") || "Nothing"}</td>
                <td data-label="State">
                  {c.state === "sent_back" ? (
                    <Status tone="warn">Sent Back</Status>
                  ) : (
                    <Status tone="neutral">Waiting</Status>
                  )}
                </td>
                <td data-label="Actions" className="row-actions">
                  <button
                    className="text-button"
                    aria-label={`${catalog.reviewer && c.state === "waiting" ? "Review" : "View"} ${c.title}`}
                    onClick={() =>
                      setOpenId(keyOf(c) === openId ? "" : keyOf(c))
                    }
                  >
                    {catalog.reviewer && c.state === "waiting"
                      ? "Review"
                      : "View"}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {open && (
        <ReviewPanel
          key={openId}
          workspace={workspace}
          card={open}
          reviewer={catalog.reviewer}
          onDone={(text) => {
            setOpenId("");
            onChanged(text);
          }}
        />
      )}
    </div>
  );
}

function ReviewPanel({
  workspace,
  card,
  reviewer,
  onDone,
}: {
  workspace: Workspace;
  card: Card;
  reviewer: boolean;
  onDone: (text: string) => void;
}) {
  const { detail, error: loadError } = useDetail(
    workspace.id,
    card.id,
    card.version,
  );
  const [file, setFile] = useState(""),
    [note, setNote] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const pairs = detail ? compared(detail) : [],
    shown = pairs.find((p) => p.name === file) ?? pairs[0],
    path = `/workspaces/${workspace.id}/components/${card.id}`;
  const send = (call: Promise<unknown>, done: string) => {
    setBusy(true);
    setError("");
    call
      .then(() => onDone(done))
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const review = (approve: boolean) =>
    send(
      api(path + "/review", "POST", { version: card.version, approve, note }),
      approve
        ? `${card.title} is in the catalog. Every workspace can add it.`
        : `${card.title} was sent back to ${card.sharedBy}.`,
    );
  const withdraw = async () => {
    if (
      await confirmAction({
        title: `Withdraw ${card.title}?`,
        body: "This version leaves the list. You can share the component again.",
        confirmLabel: "Withdraw",
        danger: true,
      })
    )
      send(
        api(`${path}?version=${card.version}`, "DELETE"),
        `${card.title} was withdrawn.`,
      );
  };
  return (
    <section className="panel cc-panel" aria-label={"Review " + card.title}>
      <header>
        <h2>{card.title}</h2>
        <p className="muted">
          {detail?.previousVersion
            ? `Version ${card.version}, compared with the approved version ${detail.previousVersion}`
            : `Version ${card.version}, the first one`}
        </p>
      </header>
      <ErrorBox error={loadError || error} />
      <p>{card.description}</p>
      {card.note && (
        <p>
          <strong>{card.sharedBy}:</strong> {card.note}
        </p>
      )}
      {card.state === "sent_back" && (
        <p>
          <strong>{card.reviewedBy} sent it back:</strong> {card.reviewNote}
        </p>
      )}
      {!detail || !shown ? (
        !loadError && <LoadingPlaceholder label="Opening the code…" />
      ) : (
        <>
          {pairs.length > 1 && (
            <Field label="File">
              <select
                value={shown.name}
                onChange={(e) => setFile(e.target.value)}
              >
                {pairs.map((p) => (
                  <option key={p.name} value={p.name}>
                    {p.name}
                    {detail.previousVersion &&
                      {
                        added: " (new)",
                        removed: " (removed)",
                        changed: " (changed)",
                        same: "",
                      }[p.state]}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <div className="pl-editor">
            <Suspense
              fallback={<LoadingPlaceholder label="Opening the code…" />}
            >
              <DiffView
                original={shown.before}
                modified={shown.after}
                language={shown.language}
                label={`Changes in ${shown.name}`}
              />
            </Suspense>
          </div>
          {detail.fill.length > 0 && (
            <div>
              <h3 className="cc-heading">Set After Adding</h3>
              <ul className="cc-list">
                {detail.fill.map((f) => (
                  <li key={f}>{f}</li>
                ))}
              </ul>
            </div>
          )}
        </>
      )}
      {reviewer && card.state === "waiting" ? (
        <>
          <Field label={"Note to " + card.sharedBy}>
            <textarea
              rows={3}
              value={note}
              maxLength={2000}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button
              className="secondary"
              disabled={busy || !detail || !note.trim()}
              title={note.trim() ? undefined : "Say what should change first"}
              onClick={() => review(false)}
            >
              Send Back
            </button>
            <button
              className="primary"
              disabled={busy || !detail}
              onClick={() => review(true)}
            >
              <Check size={16} aria-hidden="true" />
              Approve
            </button>
          </div>
        </>
      ) : (
        <div className="form-actions">
          <button
            className="secondary"
            disabled={busy}
            onClick={() => void withdraw()}
          >
            Withdraw
          </button>
        </div>
      )}
    </section>
  );
}
